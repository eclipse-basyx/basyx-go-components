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
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"testing"
	"time"

	wire "github.com/Azure/go-amqp"
	"github.com/stretchr/testify/require"
)

func TestPublishDeadlineWithBlockedConnectionClose(t *testing.T) {
	p, peer := publisherWithBlockedPeer(t)
	conn := p.conn
	requireTimedOutPublish(t, p)
	require.True(t, conn.active(), "a delivery timeout must keep the shared connection")
	require.Zero(t, conn.unconfirmed.Load(), "waiting for credit creates no receipt")
	stop, cancelStop := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancelStop()
	require.ErrorContains(t, p.Stop(stop), "AMQP-PUBLISHER-STOP")
	require.NoError(t, peer.Close())
	finished, cancelFinished := context.WithTimeout(t.Context(), time.Second)
	defer cancelFinished()
	require.NoError(t, p.Stop(finished))
	require.NoError(t, p.Stop(finished))
}

const (
	detachFrame      = "0000001002000000005316c003024341"
	grantCreditFrame = "0000002102000000005313c0140743700000138843700000138843437000001388"
	acceptFirstFrame = "0000001602000000005315c009054143404100532445"
)

func TestPublishDeadlineDuringMultiFrameTransfer(t *testing.T) {
	p, peer := publisherWithBlockedPeer(t)
	require.NoError(t, peer.SetDeadline(time.Now().Add(5*time.Second)))
	// The window permits one full delivery and the first frame of the second.
	writePeerFrame(t, peer, "0000002102000000005313c0140743700000000243700000138843437000001388")
	routing, err := Routing("test")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	first, second := make(chan error, 1), make(chan error, 1)
	go func() { first <- p.Publish(ctx, routing, []byte(`{}`)) }()
	readPeerFrame(t, peer, 0x14)
	old := p.senders["test"]
	go func() { second <- p.Publish(ctx, routing, make([]byte, 100000)) }()
	readPeerFrame(t, peer, 0x14)
	for _, result := range []chan error{first, second} {
		select {
		case err := <-result:
			require.ErrorContains(t, err, "AMQP-PUBLISH-TIMEOUT")
		case <-time.After(time.Second):
			t.Fatal("stalled session held a delivery past its deadline")
		}
	}
	readPeerFrame(t, peer, 0x16)
	writePeerFrame(t, peer, detachFrame)
	requireReplacementSender(t, p, peer, old)
	require.Eventually(t, func() bool { return p.conn.unconfirmed.Load() == 2 }, time.Second, time.Millisecond)
}

func TestCreditWithdrawnBetweenFramesCountsUnconfirmedDelivery(t *testing.T) {
	p, peer := publisherWithBlockedPeer(t)
	require.NoError(t, peer.SetDeadline(time.Now().Add(5*time.Second)))
	writePeerFrame(t, peer, grantCreditFrame)
	routing, err := Routing("test")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 250*time.Millisecond)
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- p.Publish(ctx, routing, make([]byte, 1500000)) }()
	readPeerFrame(t, peer, 0x14)
	// Revoke link credit while leaving the session window open.
	writePeerFrame(t, peer, "0000002102000000005313c0140743700000138843700000138843437000000000")
	// Drain frames already in flight. The complete transfer needs at least 23.
	frames := 1
	for readPeerFrame(t, peer, 0x14, 0x16)[2] == 0x14 {
		frames++
	}
	require.Less(t, frames, 23)
	writePeerFrame(t, peer, detachFrame)
	require.ErrorContains(t, <-result, "AMQP-PUBLISH-TIMEOUT")
	require.Eventually(t, func() bool { return p.conn.unconfirmed.Load() == 1 }, time.Second, time.Millisecond)
	require.True(t, p.Connected())
}

func TestRetryDeadlineWhileDetachWriteIsBlocked(t *testing.T) {
	for _, address := range []string{"test", "another"} {
		t.Run(address, func(t *testing.T) {
			p, peer := publisherWithBlockedPeer(t)
			requireTimedOutPublish(t, p)
			require.NoError(t, peer.SetReadDeadline(time.Now().Add(time.Second)))
			// Leave the detach write in progress on the shared connection.
			_, err := io.ReadFull(peer, make([]byte, 1))
			require.NoError(t, err)
			routing, err := Routing(address)
			require.NoError(t, err)
			ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
			defer cancel()
			result := make(chan error, 1)
			go func() { result <- p.Publish(ctx, routing, []byte(`{}`)) }()
			select {
			case err := <-result:
				require.Error(t, err)
				require.ErrorIs(t, ctx.Err(), context.DeadlineExceeded)
			case <-time.After(750 * time.Millisecond):
				t.Fatal("retry blocked behind detach write")
			}
			if address == "test" {
				require.True(t, p.Connected(), "waiting for detach must not disconnect the publisher")
			}
		})
	}
}

func TestUnansweredDetachRetiresConnection(t *testing.T) {
	p, peer := publisherWithBlockedPeer(t)
	require.NoError(t, peer.SetReadDeadline(time.Now().Add(3*time.Second)))
	requireTimedOutPublish(t, p)
	readPeerFrame(t, peer, 0x16)
	conn := p.connected.Load()
	require.NotNil(t, conn)
	select {
	case <-conn.closing:
	case <-time.After(2 * time.Second):
		t.Fatal("publisher kept a connection with an unanswered detach")
	}
	require.False(t, p.Connected())
}

func TestCreditTimeoutReattachesOnSameConnection(t *testing.T) {
	p, peer := publisherWithBlockedPeer(t)
	require.NoError(t, peer.SetDeadline(time.Now().Add(5*time.Second)))
	old := p.senders["test"]
	requireTimedOutPublish(t, p)
	readPeerFrame(t, peer, 0x16)
	writePeerFrame(t, peer, detachFrame)
	requireReplacementSender(t, p, peer, old)
}

func TestRetryNegotiatesUpdatedMessageSizeLimit(t *testing.T) {
	p, peer := publisherWithPeerLimit(t, 128)
	require.NoError(t, peer.SetDeadline(time.Now().Add(5*time.Second)))
	old := p.senders["test"]
	routing, err := Routing("test")
	require.NoError(t, err)
	send := func() error { return p.Publish(t.Context(), routing, make([]byte, 256)) }
	require.ErrorContains(t, send(), "AMQP-PUBLISH-SIZE")
	require.Zero(t, p.conn.unconfirmed.Load())
	readPeerFrame(t, peer, 0x16)
	writePeerFrame(t, peer, detachFrame)
	requireReplacementSender(t, p, peer, old)
	writePeerFrame(t, peer, grantCreditFrame)
	result := make(chan error, 1)
	go func() { result <- send() }()
	readPeerFrame(t, peer, 0x14)
	writePeerFrame(t, peer, acceptFirstFrame)
	require.NoError(t, <-result)
}

func TestDetachedSenderDoesNotEvictReplacement(t *testing.T) {
	p, peer := publisherWithBlockedPeer(t)
	require.NoError(t, peer.SetDeadline(time.Now().Add(5*time.Second)))
	old := p.senders["test"]
	writePeerFrame(t, peer, detachFrame)
	readPeerFrame(t, peer, 0x16)
	routing, err := Routing("test")
	require.NoError(t, err)
	require.ErrorContains(t, p.Publish(t.Context(), routing, []byte(`{}`)), "AMQP-PUBLISH-DETACHED")
	requireReplacementSender(t, p, peer, old)
}

func requireReplacementSender(t *testing.T, p *Publisher, peer net.Conn, old *publisherSender) {
	t.Helper()
	conn := p.conn
	result := make(chan error, 1)
	go func() {
		_, _, err := p.sender(t.Context(), "test")
		result <- err
	}()
	attach := readPeerFrame(t, peer, 0x12)
	// Echo the sender's generated name in the receiver Attach frame.
	require.GreaterOrEqual(t, len(attach), 14)
	require.Equal(t, byte(0xa1), attach[12])
	require.GreaterOrEqual(t, len(attach), 14+int(attach[13]))
	name := attach[14 : 14+int(attach[13])]
	reply := fmt.Sprintf("000000%02x02000000005312d0000000%02x0000000ba1%02x%x434150004040005329d00000000a00000001a104746573744040408000000000ffffffff", 58+len(name), 42+len(name), len(name), name)
	writePeerFrame(t, peer, reply)
	require.NoError(t, <-result)
	replacement := p.senders["test"]
	require.NotSame(t, old, replacement)
	require.Same(t, conn, p.conn)
	require.True(t, p.Connected())
	require.ErrorContains(t, p.deliveryFailed(conn, old, &wire.LinkError{}), "AMQP-PUBLISH-DETACHED")
	_, current, err := p.sender(t.Context(), "test")
	require.NoError(t, err)
	require.Same(t, replacement, current)
}

func readPeerFrame(t *testing.T, peer net.Conn, performatives ...byte) []byte {
	t.Helper()
	header := make([]byte, 8)
	_, err := io.ReadFull(peer, header)
	require.NoError(t, err)
	size := binary.BigEndian.Uint32(header)
	require.GreaterOrEqual(t, size, uint32(11))
	require.LessOrEqual(t, size, uint32(65536))
	body := make([]byte, size-8)
	_, err = io.ReadFull(peer, body)
	require.NoError(t, err)
	require.Equal(t, []byte{0, 0x53}, body[:2])
	require.Contains(t, performatives, body[2])
	return body
}

func TestPublishBoundsUnconfirmedReceipts(t *testing.T) {
	p, peer := publisherWithBlockedPeer(t)
	// Grant credit but withhold dispositions until the first receipt times out.
	require.NoError(t, peer.SetWriteDeadline(time.Now().Add(5*time.Second)))
	writePeerFrame(t, peer, grantCreditFrame)
	go func() { _, _ = io.Copy(io.Discard, peer) }()
	conn := p.conn
	requireTimedOutPublish(t, p)
	require.EqualValues(t, 1, conn.unconfirmed.Load())
	// Settled, accepted disposition for delivery 0.
	writePeerFrame(t, peer, acceptFirstFrame)
	require.Eventually(t, func() bool { return conn.unconfirmed.Load() == 0 }, time.Second, time.Millisecond)

	conn.unconfirmed.Store(maxUnconfirmed - 2)
	requireTimedOutPublish(t, p)
	require.True(t, p.Connected())
	require.EqualValues(t, maxUnconfirmed-1, conn.unconfirmed.Load())
	routing, err := Routing("test")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	require.ErrorContains(t, p.Publish(ctx, routing, []byte(`{}`)), "AMQP-PUBLISH-UNCONFIRMED")
	require.False(t, conn.active())
	require.False(t, p.Connected())
}

func writePeerFrame(t *testing.T, peer net.Conn, frame string) {
	t.Helper()
	data, err := hex.DecodeString(frame)
	require.NoError(t, err)
	_, err = peer.Write(data)
	require.NoError(t, err)
}

func TestPublisherBacksOffAfterPeerCloses(t *testing.T) {
	p, peer := publisherWithBlockedPeer(t)
	conn := p.conn
	requireTimedOutPublish(t, p)
	require.NoError(t, peer.Close())
	select {
	case <-conn.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("connection did not notice the closed peer")
	}
	routing, err := Routing("test")
	require.NoError(t, err)
	require.Eventually(t, func() bool { return p.RetryAfter() > 0 }, time.Second, time.Millisecond)
	require.ErrorContains(t, p.Publish(t.Context(), routing, []byte(`{}`)), "AMQP-PUBLISH-BACKOFF")
}

func TestIdleConnectionBackoffReset(t *testing.T) {
	for _, tc := range []struct {
		idle     time.Duration
		minDelay time.Duration
	}{
		{time.Minute - time.Nanosecond, 2 * time.Second},
		{time.Minute, time.Second},
	} {
		t.Run(tc.idle.String(), func(t *testing.T) {
			p, peer := unstartedPublisherWithPeerLimit(t, 0xffffffff)
			clock := time.Now()
			p.now = func() time.Time { return clock }
			p.connectFailures = 1
			p.start()

			// The loop releases the gate after recording the session start time.
			p.gate <- struct{}{}
			clock = clock.Add(tc.idle)
			<-p.gate
			require.NoError(t, peer.Close())
			require.Eventually(t, func() bool { return p.RetryAfter() > 0 }, time.Second, time.Millisecond)
			require.GreaterOrEqual(t, p.RetryAfter(), tc.minDelay)
			require.LessOrEqual(t, p.RetryAfter(), tc.minDelay*3/2)
		})
	}
}

func TestSuccessfulSenderResetsBackoff(t *testing.T) {
	p, _ := publisherWithBlockedPeer(t)
	p.connectFailures = 3
	next := time.Now().Add(time.Minute)
	p.nextConnect.Store(&next)
	_, sender, err := p.sender(t.Context(), "test")
	require.NoError(t, err)
	require.NotNil(t, sender)
	require.Zero(t, p.RetryAfter())
	require.Zero(t, p.connectFailures)
}

func requireTimedOutPublish(t *testing.T, p *Publisher) {
	t.Helper()
	routing, err := Routing("test")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	err = p.Publish(ctx, routing, []byte(`{}`))
	require.ErrorContains(t, err, "AMQP-PUBLISH-TIMEOUT")
	require.Less(t, time.Since(started), time.Second, "a blocked peer must not extend the publish deadline")
}

func publisherWithBlockedPeer(t *testing.T) (*Publisher, net.Conn) {
	t.Helper()
	return publisherWithPeerLimit(t, 0xffffffff)
}

func publisherWithPeerLimit(t *testing.T, limit uint64) (*Publisher, net.Conn) {
	t.Helper()
	p, peer := unstartedPublisherWithPeerLimit(t, limit)
	p.start()
	require.Eventually(t, p.Connected, time.Second, time.Millisecond)
	return p, peer
}

func unstartedPublisherWithPeerLimit(t *testing.T, limit uint64) (*Publisher, net.Conn) {
	t.Helper()
	client, peer := net.Pipe()
	t.Cleanup(func() { _ = peer.Close(); _ = client.Close() })
	handshake := make(chan error, 1)
	go func() { handshake <- blockedPeerHandshake(peer, limit) }()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, err := wire.NewConn(ctx, client, &wire.ConnOptions{WriteTimeout: 5 * time.Second})
	require.NoError(t, err)
	t.Cleanup(func() { _ = peer.Close(); _ = conn.Close() })
	session, err := conn.NewSession(ctx, nil)
	require.NoError(t, err)
	sender, err := session.NewSender(ctx, "test", &wire.SenderOptions{Name: "deadline"})
	require.NoError(t, err)
	require.NoError(t, <-handshake)
	p := newPublisher(t.Context(), "amqp://127.0.0.1:1", nil)
	p.conn, p.session = p.trackConnection(conn), session
	p.senders = map[string]*publisherSender{"test": newPublisherSender(sender)}
	t.Cleanup(func() {
		_ = peer.Close()
		stop, cancelStop := context.WithTimeout(context.WithoutCancel(t.Context()), time.Second)
		defer cancelStop()
		require.NoError(t, p.Stop(stop))
	})
	return p, peer
}

func blockedPeerHandshake(peer net.Conn, limit uint64) error {
	header := make([]byte, 8)
	if _, err := io.ReadFull(peer, header); err != nil {
		return err
	}
	if _, err := peer.Write(header); err != nil {
		return err
	}
	replies := []string{
		// AMQP Open, Begin and Attach; deliberately omit link credit and further reads.
		"0000002e02000000005310d00000001e00000005a10c626c6f636b65642d7065657240700001000040700000ea60",
		"0000002802000000005311d000000018000000056000005201700000138870000003e87000007fff",
		fmt.Sprintf("0000004202000000005312d0000000320000000ba108646561646c696e65434150004040005329d00000000a00000001a1047465737440404080%016x", limit),
	}
	for _, reply := range replies {
		if err := exchangeAMQPFrame(peer, reply); err != nil {
			return err
		}
	}
	return nil
}

func exchangeAMQPFrame(peer net.Conn, reply string) error {
	header := make([]byte, 8)
	if _, err := io.ReadFull(peer, header); err != nil {
		return err
	}
	size := int64(binary.BigEndian.Uint32(header))
	if size < 8 || size > 4096 {
		return fmt.Errorf("AMQP-TEST-FRAME unexpected frame size %d", size)
	}
	if _, err := io.CopyN(io.Discard, peer, size-8); err != nil {
		return err
	}
	frame, err := hex.DecodeString(reply)
	if err != nil {
		return err
	}
	_, err = peer.Write(frame)
	return err
}
