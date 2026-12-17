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
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	wire "github.com/Azure/go-amqp"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/events"
)

// Publisher delivers immutable outbox envelopes to AMQP 1.0 destinations.
type Publisher struct {
	broker          string
	options         *wire.ConnOptions
	ctx             context.Context
	cancel          context.CancelFunc
	gate            chan struct{}
	done            chan struct{}
	cleanup         sync.WaitGroup
	connected       atomic.Pointer[publisherConnection]
	conn            *publisherConnection
	session         *wire.Session
	senders         map[string]*wire.Sender
	connectFailures int
	nextConnect     atomic.Int64
	now             func() time.Time
}

// NewPublisher validates configuration and loads credentials without waiting for a broker.
func NewPublisher(ctx context.Context, cfg Config) (*Publisher, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	opts, err := cfg.connectionOptions()
	if err != nil {
		return nil, err
	}
	// #nosec G118 -- Stop owns cancellation for the publisher lifetime.
	runtimeCtx, cancel := context.WithCancel(ctx)
	p := &Publisher{broker: cfg.Broker, options: opts, ctx: runtimeCtx, cancel: cancel, gate: make(chan struct{}, 1), done: make(chan struct{}), now: time.Now}
	go p.shutdown()
	return p, nil
}
func (p *Publisher) shutdown() {
	defer close(p.done)
	<-p.ctx.Done()
	p.gate <- struct{}{}
	defer func() { <-p.gate }()
	p.disconnect()
	p.cleanup.Wait()
}
func (p *Publisher) disconnect() {
	p.connected.Store(nil)
	if p.conn != nil {
		p.conn.invalidate()
	}
	p.conn, p.session, p.senders = nil, nil, nil
}

// Connected reports the latest connection/delivery status, or false after shutdown.
func (p *Publisher) Connected() bool {
	conn := p.connected.Load()
	return p.ctx.Err() == nil && conn != nil && conn.active()
}

// RetryAfter reports how long connection attempts are deferred; zero means Publish may connect.
func (p *Publisher) RetryAfter() time.Duration {
	next := p.nextConnect.Load()
	if next == 0 {
		return 0
	}
	return max(0, time.Unix(0, next).Sub(p.now()))
}
func (p *Publisher) deferConnect() {
	p.connectFailures++
	p.nextConnect.Store(p.now().Add(events.RetryDelay(p.connectFailures)).UnixNano())
}
func (p *Publisher) resetConnectBackoff() {
	p.connectFailures = 0
	p.nextConnect.Store(0)
}

// Publish returns success only after the broker accepts the unchanged structured CloudEvent.
func (p *Publisher) Publish(ctx context.Context, routing json.RawMessage, envelope []byte) error {
	address, message, err := structuredMessage(routing, envelope)
	if err != nil {
		return err
	}
	publishCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	stop := context.AfterFunc(p.ctx, cancel)
	defer stop()
	if p.ctx.Err() != nil {
		return fmt.Errorf("AMQP-PUBLISH-STOPPED publisher has stopped")
	}
	conn, sender, err := p.sender(publishCtx, address)
	if err != nil {
		return err
	}
	receipt, err := sender.SendWithReceipt(publishCtx, message, nil)
	if err != nil {
		return p.deliveryFailed(publishCtx, conn, address, sender, err)
	}
	outcome, err := receipt.Wait(publishCtx)
	if err == nil {
		return accepted(outcome)
	}
	if conn.trackUnconfirmed(p.ctx, receipt, err) {
		return fmt.Errorf("AMQP-PUBLISH-UNCONFIRMED closing connection with too many unsettled deliveries")
	}
	return p.deliveryFailed(publishCtx, conn, address, sender, err)
}

// go-amqp keeps unsettled deliveries in the session after Wait returns an error.
// Allow 16 rounds of four workers before retiring a non-settling connection.
const maxUnconfirmed = 64

func (c *publisherConnection) trackUnconfirmed(ctx context.Context, receipt wire.SendReceipt, err error) bool {
	if !c.active() || ctx.Err() != nil {
		return false
	}
	if c.unconfirmed.Add(1) >= maxUnconfirmed {
		c.invalidate()
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		go func() {
			// A late disposition frees the session entry. A detached link does not.
			if _, err := receipt.Wait(ctx); err == nil {
				c.unconfirmed.Add(-1)
			}
		}()
	}
	return false
}

// deliveryFailed releases only the AMQP resources that err shows to be broken.
func (p *Publisher) deliveryFailed(ctx context.Context, conn *publisherConnection, address string, sender *wire.Sender, err error) error {
	if p.ctx.Err() != nil {
		return fmt.Errorf("AMQP-PUBLISH-STOPPED publisher has stopped")
	}
	dropConnection, dropLink := classifyDeliveryError(err, conn.active())
	switch {
	case dropConnection:
		conn.invalidate()
		return fmt.Errorf("AMQP-PUBLISH-DELIVERY connection lost during delivery")
	case dropLink:
		p.dropSender(ctx, conn, address, sender)
		return fmt.Errorf("AMQP-PUBLISH-DETACHED destination link was detached")
	}
	return sendError(err)
}

func sendError(err error) error {
	var remote *wire.Error
	if errors.As(err, &remote) {
		switch remote.Condition {
		case wire.ErrCondMessageSizeExceeded:
			return fmt.Errorf("AMQP-PUBLISH-SIZE message exceeds the destination size limit")
		case wire.ErrCondTransferLimitExceeded:
			return fmt.Errorf("AMQP-PUBLISH-TIMEOUT timed out waiting for link credit")
		}
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return fmt.Errorf("AMQP-PUBLISH-TIMEOUT delivery not confirmed in time")
	}
	return fmt.Errorf("AMQP-PUBLISH-DELIVERY delivery failed")
}
func classifyDeliveryError(err error, connActive bool) (dropConnection, dropLink bool) {
	if brokenConnection(err, connActive) {
		return true, false
	}
	var linkErr *wire.LinkError
	return false, errors.As(err, &linkErr)
}

func brokenConnection(err error, active bool) bool {
	var connErr *wire.ConnError
	var sessionErr *wire.SessionError
	return !active || errors.As(err, &connErr) || errors.As(err, &sessionErr)
}
func (p *Publisher) dropSender(ctx context.Context, conn *publisherConnection, address string, sender *wire.Sender) {
	select {
	case p.gate <- struct{}{}:
	case <-ctx.Done():
		return
	}
	defer func() { <-p.gate }()
	if p.ctx.Err() != nil || p.conn != conn || p.senders[address] != sender {
		return
	}
	delete(p.senders, address)
	p.cleanup.Go(func() {
		closeCtx, cancel := context.WithTimeout(p.ctx, time.Second)
		defer cancel()
		_ = sender.Close(closeCtx)
	})
}
func accepted(outcome wire.DeliveryState) error {
	if _, ok := outcome.(*wire.StateAccepted); ok {
		return nil
	}
	return fmt.Errorf("AMQP-PUBLISH-OUTCOME broker did not accept delivery (%T)", outcome)
}
func (p *Publisher) sender(ctx context.Context, address string) (*publisherConnection, *wire.Sender, error) {
	select {
	case p.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, fmt.Errorf("AMQP-PUBLISH-CANCELLED delivery cancelled")
	}
	defer func() { <-p.gate }()
	if ctx.Err() != nil || p.ctx.Err() != nil {
		return nil, nil, fmt.Errorf("AMQP-PUBLISH-CANCELLED delivery cancelled")
	}
	if p.conn != nil && !p.conn.active() {
		p.disconnect()
	}
	if p.conn == nil && p.RetryAfter() > 0 {
		return nil, nil, fmt.Errorf("AMQP-PUBLISH-BACKOFF connection attempt deferred")
	}
	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if p.conn == nil {
		if err := p.connect(connectCtx); err != nil {
			p.deferConnect()
			return nil, nil, err
		}
	}
	sender, err := p.attach(connectCtx, address)
	if err != nil {
		return nil, nil, err
	}
	p.resetConnectBackoff()
	p.connected.Store(p.conn)
	return p.conn, sender, nil
}
func (p *Publisher) attach(ctx context.Context, address string) (*wire.Sender, error) {
	if sender := p.senders[address]; sender != nil {
		return sender, nil
	}
	mode := wire.SenderSettleModeUnsettled
	sender, err := p.session.NewSender(ctx, address, &wire.SenderOptions{SettlementMode: &mode})
	if err != nil {
		if ctx.Err() != nil || brokenConnection(err, p.conn.active()) {
			p.disconnect()
			p.deferConnect()
		}
		return nil, fmt.Errorf("AMQP-PUBLISH-LINK cannot attach destination")
	}
	p.senders[address] = sender
	return sender, nil
}
func (p *Publisher) connect(ctx context.Context) error {
	conn, err := wire.Dial(ctx, p.broker, p.options)
	if err != nil {
		return fmt.Errorf("AMQP-PUBLISH-CONNECT cannot connect or authenticate")
	}
	p.conn = p.trackConnection(conn)
	p.session, err = p.conn.NewSession(ctx, nil)
	if err != nil {
		p.disconnect()
		return fmt.Errorf("AMQP-PUBLISH-SESSION cannot create session")
	}
	p.senders = make(map[string]*wire.Sender)
	return nil
}

type publisherConnection struct {
	*wire.Conn
	closing     chan struct{}
	once        sync.Once
	unconfirmed atomic.Int32
}

func (c *publisherConnection) invalidate() { c.once.Do(func() { close(c.closing) }) }

func (c *publisherConnection) active() bool {
	select {
	case <-c.closing:
		return false
	case <-c.Done():
		return false
	default:
		return true
	}
}

func (p *Publisher) trackConnection(conn *wire.Conn) *publisherConnection {
	c := &publisherConnection{Conn: conn, closing: make(chan struct{})}
	p.cleanup.Go(func() {
		<-c.closing
		_ = conn.Close()
	})
	return c
}

// Stop cancels in-flight operations and closes the connection; repeated calls are safe.
func (p *Publisher) Stop(ctx context.Context) error {
	p.cancel()
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("AMQP-PUBLISHER-STOP shutdown did not complete")
	}
}

type destination struct {
	Address string `json:"address"`
}

// Routing persists the broker address independently of future configuration changes.
func Routing(address string) (json.RawMessage, error) {
	if !validText(address) {
		return nil, fmt.Errorf("AMQP-ROUTING-ADDRESS invalid address")
	}
	raw, err := json.Marshal(destination{Address: address})
	if err != nil {
		return nil, fmt.Errorf("AMQP-ROUTING-JSON cannot encode destination")
	}
	return raw, nil
}
func structuredMessage(routing json.RawMessage, envelope []byte) (string, *wire.Message, error) {
	var target destination
	if err := json.Unmarshal(routing, &target); err != nil || !validText(target.Address) {
		return "", nil, fmt.Errorf("AMQP-PUBLISH-ROUTING invalid stored destination")
	}
	message := wire.NewMessage(envelope)
	message.Header = &wire.MessageHeader{Durable: true}
	contentType := "application/cloudevents+json"
	message.Properties = &wire.MessageProperties{ContentType: &contentType}
	return target.Address, message, nil
}
