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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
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
	senders         map[string]*publisherSender
	connectFailures int
	nextConnect     atomic.Pointer[time.Time]
	now             func() time.Time
}

// NewPublisher validates local settings and starts connecting in the background.
// A broker outage does not block startup. Sender links open on first use.
func NewPublisher(ctx context.Context, cfg Config) (*Publisher, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	opts, err := cfg.connectionOptions()
	if err != nil {
		return nil, err
	}
	p := newPublisher(ctx, cfg.Broker, opts)
	p.start()
	return p, nil
}

func newPublisher(ctx context.Context, broker string, opts *wire.ConnOptions) *Publisher {
	// #nosec G118 -- Stop owns cancellation for the publisher lifetime.
	runtimeCtx, cancel := context.WithCancel(ctx)
	return &Publisher{broker: broker, options: opts, ctx: runtimeCtx, cancel: cancel, gate: make(chan struct{}, 1), done: make(chan struct{}), now: time.Now}
}

func (p *Publisher) start() {
	// A concurrent first publish waits for the initial dial under its own deadline.
	p.gate <- struct{}{}
	go p.run()
}

// Only this loop dials. Release the gate while connected or waiting to retry.
func (p *Publisher) run() {
	defer close(p.done)
	for p.ctx.Err() == nil {
		if p.conn == nil {
			p.openSession()
		}
		if p.conn != nil {
			p.waitForDisconnect()
			p.disconnect()
		}
		if p.ctx.Err() == nil {
			p.deferConnect()
			<-p.gate
			select {
			case <-p.ctx.Done():
			case <-time.After(p.RetryAfter()):
			}
			p.gate <- struct{}{}
		}
	}
	p.disconnect()
	<-p.gate
	p.cleanup.Wait()
}

func (p *Publisher) openSession() {
	ctx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
	defer cancel()
	if err := p.connect(ctx); err != nil && p.ctx.Err() == nil {
		slog.WarnContext(p.ctx, "AMQP connection failed", "error.code", "AMQP-CONNECT-RETRY", "error", err)
	}
}

func (p *Publisher) waitForDisconnect() {
	conn := p.conn
	p.connected.Store(conn)
	p.nextConnect.Store(nil)
	connectedAt := p.now()
	<-p.gate
	select {
	case <-p.ctx.Done():
	case <-conn.Done():
	case <-conn.closing:
	}
	p.gate <- struct{}{}
	// A broker repeatedly closing a new session must not cause a tight dial loop.
	if p.now().Sub(connectedAt) >= time.Minute {
		p.resetConnectBackoff()
	}
}

func (p *Publisher) disconnect() {
	p.connected.Store(nil)
	if p.conn != nil {
		p.conn.invalidate()
	}
	p.conn, p.session, p.senders = nil, nil, nil
}

// Connected reports an active broker connection, independent of destination availability.
func (p *Publisher) Connected() bool {
	conn := p.connected.Load()
	return p.ctx.Err() == nil && conn != nil && conn.active()
}

// RetryAfter reports how long connection attempts are deferred; zero means no retry delay is pending.
func (p *Publisher) RetryAfter() time.Duration {
	next := p.nextConnect.Load()
	if next == nil {
		return 0
	}
	return max(0, next.Sub(p.now()))
}
func (p *Publisher) deferConnect() {
	p.connectFailures++
	// Keep the monotonic reading so wall clock corrections cannot extend backoff.
	next := p.now().Add(events.RetryDelay(p.connectFailures))
	p.nextConnect.Store(&next)
}
func (p *Publisher) resetConnectBackoff() {
	p.connectFailures = 0
	p.nextConnect.Store(nil)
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
	receipt, err := sender.send(publishCtx, conn, message)
	if err != nil {
		return p.deliveryFailed(conn, sender, err)
	}
	outcome, err := receipt.Wait(publishCtx)
	if err == nil {
		return accepted(outcome)
	}
	if conn.trackUnconfirmed(receipt, err) {
		return fmt.Errorf("AMQP-PUBLISH-UNCONFIRMED closing connection with too many unsettled deliveries")
	}
	return p.deliveryFailed(conn, sender, err)
}

// go-amqp keeps unsettled deliveries in the session after Wait returns an error.
// Allow 16 rounds of four workers before retiring a non-settling connection.
const maxUnconfirmed = 64

func (c *publisherConnection) recordUnconfirmed() bool {
	if c.unconfirmed.Add(1) < maxUnconfirmed {
		return false
	}
	c.invalidate()
	return true
}

func (c *publisherConnection) trackUnconfirmed(receipt wire.SendReceipt, err error) bool {
	if !c.active() || c.ctx.Err() != nil {
		return false
	}
	if c.recordUnconfirmed() {
		return true
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		go func() {
			// A late disposition frees the session entry. A detached link does not.
			if _, err := receipt.Wait(c.ctx); err == nil {
				c.unconfirmed.Add(-1)
			}
		}()
	}
	return false
}

// deliveryFailed releases only the AMQP resources that err shows to be broken.
func (p *Publisher) deliveryFailed(conn *publisherConnection, sender *publisherSender, err error) error {
	if p.ctx.Err() != nil {
		return fmt.Errorf("AMQP-PUBLISH-STOPPED publisher has stopped")
	}
	dropConnection, dropLink := classifyDeliveryError(err, conn.active())
	switch {
	case dropConnection:
		conn.invalidate()
		return fmt.Errorf("AMQP-PUBLISH-DELIVERY connection lost during delivery")
	case dropLink:
		sender.retire(conn)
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

// A sender serializes transfers, but workers can wait for receipts concurrently.
type publisherSender struct {
	*wire.Sender
	gate     chan struct{}
	retired  atomic.Bool
	detached chan struct{}
}

func newPublisherSender(sender *wire.Sender) *publisherSender {
	return &publisherSender{Sender: sender, gate: make(chan struct{}, 1), detached: make(chan struct{})}
}

func (s *publisherSender) send(ctx context.Context, conn *publisherConnection, message *wire.Message) (wire.SendReceipt, error) {
	select {
	case s.gate <- struct{}{}:
	case <-ctx.Done():
		return wire.SendReceipt{}, ctx.Err()
	}
	defer func() { <-s.gate }()
	if s.retired.Load() || !conn.active() {
		return wire.SendReceipt{}, &wire.LinkError{}
	}
	if err := ctx.Err(); err != nil {
		return wire.SendReceipt{}, err
	}
	return s.transfer(ctx, conn, message)
}

type transferResult struct {
	receipt wire.SendReceipt
	err     error
}

// go-amqp can block past cancellation waiting for the session window.
func (s *publisherSender) transfer(ctx context.Context, conn *publisherConnection, message *wire.Message) (wire.SendReceipt, error) {
	done := make(chan transferResult)
	go func() {
		receipt, err := s.SendWithReceipt(ctx, message, nil)
		if err != nil && mayHaveStartedTransfer(message, err) {
			s.retire(conn)
			conn.recordUnconfirmed()
		}
		select {
		case done <- transferResult{receipt, err}:
		case <-ctx.Done():
			if err == nil {
				conn.trackUnconfirmed(receipt, ctx.Err())
			}
		}
	}()
	select {
	case r := <-done:
		// The peer advertises its size limit only when the link attaches.
		var remote *wire.Error
		oversized := errors.As(r.err, &remote) && remote.Condition == wire.ErrCondMessageSizeExceeded
		if oversized || (r.err != nil && ctx.Err() != nil) {
			s.retire(conn)
		}
		return r.receipt, r.err
	case <-ctx.Done():
		// Even a credit error can occur between frames. Never start a new
		// delivery on a link that might have sent an unfinished transfer.
		s.retire(conn)
		return wire.SendReceipt{}, ctx.Err()
	}
}

// A partial transfer can leave a delivery ID in the session without a receipt.
func mayHaveStartedTransfer(message *wire.Message, err error) bool {
	var detached *wire.LinkError
	if errors.As(err, &detached) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return true
	}
	var remote *wire.Error
	if !errors.As(err, &remote) || remote.Condition != wire.ErrCondTransferLimitExceeded {
		return false
	}
	// go-amqp v1.7 reserves 66 bytes per transfer and does not expose the
	// peer's frame size. Only a message fitting the AMQP minimum is certain
	// to have stalled before its first frame when credit runs out.
	const singleFramePayload = 512 - 66
	if len(message.GetData()) > singleFramePayload {
		return true
	}
	encoded, encodeErr := message.MarshalBinary()
	return encodeErr != nil || len(encoded) > singleFramePayload
}

func (s *publisherSender) retire(conn *publisherConnection) {
	if s.retired.Swap(true) {
		return
	}
	go func() {
		defer close(s.detached)
		closeCtx, cancel := context.WithTimeout(conn.ctx, time.Second)
		defer cancel()
		if err := s.Close(closeCtx); err != nil && closeCtx.Err() != nil {
			conn.invalidate()
		}
	}()
}

func accepted(outcome wire.DeliveryState) error {
	if _, ok := outcome.(*wire.StateAccepted); ok {
		return nil
	}
	return fmt.Errorf("AMQP-PUBLISH-OUTCOME broker did not accept delivery (%T)", outcome)
}
func (p *Publisher) sender(ctx context.Context, address string) (*publisherConnection, *publisherSender, error) {
	select {
	case p.gate <- struct{}{}:
	case <-ctx.Done():
		return nil, nil, fmt.Errorf("AMQP-PUBLISH-CANCELLED delivery cancelled")
	}
	defer func() { <-p.gate }()
	if ctx.Err() != nil || p.ctx.Err() != nil {
		return nil, nil, fmt.Errorf("AMQP-PUBLISH-CANCELLED delivery cancelled")
	}
	if p.conn == nil || !p.conn.active() {
		return nil, nil, fmt.Errorf("AMQP-PUBLISH-BACKOFF waiting for broker connection")
	}
	connectCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	sender, err := p.attach(connectCtx, address)
	if err != nil {
		return nil, nil, err
	}
	p.resetConnectBackoff()
	return p.conn, sender, nil
}
func (p *Publisher) attach(ctx context.Context, address string) (*publisherSender, error) {
	if sender := p.senders[address]; sender != nil {
		if !sender.retired.Load() {
			return sender, nil
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("AMQP-PUBLISH-CANCELLED waiting for sender to detach")
		case <-sender.detached:
		}
	}
	if !p.conn.active() || ctx.Err() != nil {
		return nil, fmt.Errorf("AMQP-PUBLISH-LINK cannot attach destination")
	}
	sender, err := p.conn.newSender(ctx, p.session, address)
	if err != nil {
		if ctx.Err() != nil || brokenConnection(err, p.conn.active()) {
			p.conn.invalidate()
		}
		return nil, fmt.Errorf("AMQP-PUBLISH-LINK cannot attach destination")
	}
	link := newPublisherSender(sender)
	p.senders[address] = link
	return link, nil
}

// go-amqp can wait behind a blocked write on another link even after ctx expires.
// The caller discards the connection on cancellation, including any late sender.
func (c *publisherConnection) newSender(ctx context.Context, session *wire.Session, address string) (*wire.Sender, error) {
	type result struct {
		sender *wire.Sender
		err    error
	}
	done := make(chan result, 1)
	go func() {
		mode := wire.SenderSettleModeUnsettled
		sender, err := session.NewSender(ctx, address, &wire.SenderOptions{SettlementMode: &mode})
		done <- result{sender, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-c.closing:
		return nil, &wire.ConnError{}
	case r := <-done:
		return r.sender, r.err
	}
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
	p.senders = make(map[string]*publisherSender)
	return nil
}

type publisherConnection struct {
	*wire.Conn
	ctx         context.Context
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
	c := &publisherConnection{Conn: conn, ctx: p.ctx, closing: make(chan struct{})}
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
	// The transfer may still be unwinding when the caller regains its buffer.
	message := wire.NewMessage(bytes.Clone(envelope))
	message.Header = &wire.MessageHeader{Durable: true}
	contentType := "application/cloudevents+json"
	message.Properties = &wire.MessageProperties{ContentType: &contentType}
	return target.Address, message, nil
}
