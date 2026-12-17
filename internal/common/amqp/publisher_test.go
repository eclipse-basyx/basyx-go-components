/*******************************************************************************
 * Copyright (C) 2026 the Eclipse BaSyx Authors and Fraunhofer IESE
 *
 * Permission is hereby granted, free of charge, to any person obtaining
 * a copy of this software and associated documentation files (the
 * "Software"), to deal in the Software without restriction, including
 * without limitation the rights to use, copy, modify, merge, publish,
 * distribute, sublicense, and/or sell copies of the Software, and to
 * permit persons to whom the Software is furnished to do so, subject to
 * the following conditions:
 *
 * The above copyright notice and this permission notice shall be
 * included in all copies or substantial portions of the Software.
 *
 * THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND,
 * EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF
 * MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND
 * NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE
 * LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION
 * OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION
 * WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
 *
 * SPDX-License-Identifier: MIT
 ******************************************************************************/

package amqp

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sync/atomic"
	"testing"
	"time"

	wire "github.com/Azure/go-amqp"
	"github.com/stretchr/testify/require"
)

func TestStructuredMessage(t *testing.T) {
	routing, err := Routing("/queues/original")
	require.NoError(t, err)
	envelope := []byte(`{"specversion":"1.0","id":"same","source":"/test","type":"test","data":{}}`)
	address, message, err := structuredMessage(routing, envelope)
	require.NoError(t, err)
	require.Equal(t, "/queues/original", address)
	require.Equal(t, [][]byte{envelope}, message.Data)
	require.Equal(t, "application/cloudevents+json", *message.Properties.ContentType)
	require.True(t, message.Header.Durable)
	require.Empty(t, message.ApplicationProperties)
	for _, raw := range []string{`{`, `{}`, `{"address":""}`, `{"address":42}`} {
		_, _, err = structuredMessage(json.RawMessage(raw), envelope)
		require.Error(t, err)
	}
}
func TestOnlyAcceptedAcknowledgesDelivery(t *testing.T) {
	require.NoError(t, accepted(&wire.StateAccepted{}))
	for _, state := range []wire.DeliveryState{nil, &wire.StateRejected{}, &wire.StateReleased{}, &wire.StateModified{}} {
		require.Error(t, accepted(state))
	}
}
func TestPublisherStartsOfflineAndStops(t *testing.T) {
	p, err := NewPublisher(t.Context(), Config{Broker: "amqp://127.0.0.1:1", Address: "/queues/test", SinkID: "amqp"})
	require.NoError(t, err)
	require.False(t, p.Connected())
	routing, err := Routing("/queues/test")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.Error(t, p.Publish(ctx, routing, []byte(`{}`)))
	stop, cancelStop := context.WithTimeout(t.Context(), time.Second)
	defer cancelStop()
	require.NoError(t, p.Stop(stop))
	require.NoError(t, p.Stop(stop))
	require.Error(t, p.Publish(t.Context(), routing, []byte(`{}`)))
}

func TestPublisherBacksOffBetweenFailedConnections(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	var accepted atomic.Int64
	go func() {
		for {
			conn, acceptErr := listener.Accept()
			if acceptErr != nil {
				return
			}
			accepted.Add(1)
			_ = conn.Close()
		}
	}()
	p, err := NewPublisher(t.Context(), Config{Broker: "amqp://" + listener.Addr().String(), Address: "test", SinkID: "amqp"})
	require.NoError(t, err)
	t.Cleanup(func() {
		stop, cancelStop := context.WithTimeout(context.WithoutCancel(t.Context()), time.Second)
		defer cancelStop()
		require.NoError(t, p.Stop(stop))
	})
	clock := time.Now()
	p.now = func() time.Time { return clock }
	routing, err := Routing("test")
	require.NoError(t, err)
	publish := func() error { return p.Publish(t.Context(), routing, []byte(`{}`)) }

	require.ErrorContains(t, publish(), "AMQP-PUBLISH-CONNECT")
	require.EqualValues(t, 1, accepted.Load())
	first := p.RetryAfter()
	require.GreaterOrEqual(t, first, time.Second)
	require.LessOrEqual(t, first, 1500*time.Millisecond)
	require.Equal(t, clock.Add(first), *p.nextConnect.Load(), "deadline must preserve the monotonic clock reading")

	require.ErrorContains(t, publish(), "AMQP-PUBLISH-BACKOFF")
	require.EqualValues(t, 1, accepted.Load(), "a deferred attempt must not dial")

	clock = clock.Add(first)
	require.Zero(t, p.RetryAfter())
	require.ErrorContains(t, publish(), "AMQP-PUBLISH-CONNECT")
	require.EqualValues(t, 2, accepted.Load())
	second := p.RetryAfter()
	require.GreaterOrEqual(t, second, 2*time.Second)
	require.LessOrEqual(t, second, 3*time.Second)
}

func TestClassifyDeliveryError(t *testing.T) {
	cases := []struct {
		name                     string
		err                      error
		active                   bool
		dropConnection, dropLink bool
	}{
		{"connection closed", &wire.ConnError{}, true, true, false},
		{"session closed", &wire.SessionError{}, true, true, false},
		{"link detached", &wire.LinkError{}, true, false, true},
		{"wrapped link detached", fmt.Errorf("send: %w", &wire.LinkError{}), true, false, true},
		{"deadline", context.DeadlineExceeded, true, false, false},
		{"cancelled", context.Canceled, true, false, false},
		{"no credit", &wire.Error{Condition: wire.ErrCondTransferLimitExceeded}, true, false, false},
		{"deadline on closed connection", context.DeadlineExceeded, false, true, false},
		{"link detached on closed connection", &wire.LinkError{}, false, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dropConnection, dropLink := classifyDeliveryError(c.err, c.active)
			require.Equal(t, c.dropConnection, dropConnection)
			require.Equal(t, c.dropLink, dropLink)
		})
	}
}

func TestSendError(t *testing.T) {
	for _, tc := range []struct {
		err  error
		code string
	}{
		{context.DeadlineExceeded, "AMQP-PUBLISH-TIMEOUT"},
		{context.Canceled, "AMQP-PUBLISH-TIMEOUT"},
		{&wire.Error{Condition: wire.ErrCondTransferLimitExceeded}, "AMQP-PUBLISH-TIMEOUT"},
		{&wire.Error{Condition: wire.ErrCondMessageSizeExceeded}, "AMQP-PUBLISH-SIZE"},
		{&wire.Error{Condition: wire.ErrCondInternalError}, "AMQP-PUBLISH-DELIVERY"},
	} {
		require.ErrorContains(t, sendError(fmt.Errorf("send: %w", tc.err)), tc.code)
	}
}

func TestCreditLossAtSingleFrameBoundary(t *testing.T) {
	credit := &wire.Error{Condition: wire.ErrCondTransferLimitExceeded}
	message := wire.NewMessage(make([]byte, 400))
	encoded, err := message.MarshalBinary()
	require.NoError(t, err)
	payload := 400 + (512 - 66) - len(encoded)
	require.False(t, mayHaveStartedTransfer(wire.NewMessage(make([]byte, payload)), credit))
	require.True(t, mayHaveStartedTransfer(wire.NewMessage(make([]byte, payload+1)), credit))
	require.False(t, mayHaveStartedTransfer(message, &wire.Error{Condition: wire.ErrCondMessageSizeExceeded}))
}
