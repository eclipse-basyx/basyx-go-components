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

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"

	"github.com/eclipse-basyx/basyx-go-components/internal/amqpoutbox"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/eventoutbox"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/events"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

func TestAMQPOutboxRetryAfterAddressCorrection(t *testing.T) {
	db := mqttTestDB(t)
	repo := eventoutbox.NewRepository(db)
	cfg := amqpConfig()
	publisher := amqpPublisher(t, cfg)
	consumer := testenv.SubscribeAMQP(t)
	old := cfg
	old.Address = "/queues/missing"
	first := amqpEnqueue(t, db, old, "recover", true)
	_, err := repo.DeliverOne(t.Context(), cfg.SinkID, publisher)
	require.ErrorContains(t, err, "AMQP-PUBLISH-LINK")
	next := amqpEnqueue(t, db, cfg, "recover", true)
	other := old
	other.SinkID += "-other"
	unrelated := amqpEnqueue(t, db, other, "recover", true)

	var output bytes.Buffer
	preview := []string{"preview", cfg.SinkID, old.Address}
	require.NoError(t, amqpoutbox.Run(t.Context(), db, preview, nil, &output))
	require.Contains(t, output.String(), first.ID)
	require.NotContains(t, output.String(), first.Subject)
	require.NotContains(t, output.String(), next.ID)
	require.NotContains(t, output.String(), unrelated.ID)
	require.EqualValues(t, 2, pendingCount(t, repo, cfg.SinkID))

	_, _, retries, err := repo.Stats(t.Context(), cfg.SinkID)
	require.NoError(t, err)
	require.EqualValues(t, 1, retries)
	retry := []string{"retry", cfg.SinkID, old.Address, cfg.Address}
	require.Error(t, amqpoutbox.Run(t.Context(), db, retry, strings.NewReader("DISCARD 1\n"), &output))
	require.NoError(t, amqpoutbox.Run(t.Context(), db, retry, strings.NewReader("RETRY 1\n"), &output))
	_, _, retries, err = repo.Stats(t.Context(), cfg.SinkID)
	require.NoError(t, err)
	require.Zero(t, retries)
	for _, event := range []events.FeedRecord{first, next} {
		found, err := repo.DeliverOne(t.Context(), cfg.SinkID, publisher)
		require.NoError(t, err)
		require.True(t, found)
		consumer.AssertEvent(t, event)
	}
	require.Less(t, slices.Index(consumer.Order, first.ID), slices.Index(consumer.Order, next.ID))
	require.Zero(t, pendingCount(t, repo, cfg.SinkID))
	output.Reset()
	require.NoError(t, amqpoutbox.Run(t.Context(), db, []string{"preview", other.SinkID, old.Address}, nil, &output))
	require.Contains(t, output.String(), unrelated.ID)
}

func TestAMQPOutboxDiscardRequiresMatchingPreview(t *testing.T) {
	db := mqttTestDB(t)
	repo := eventoutbox.NewRepository(db)
	cfg := amqpConfig()
	cfg.Address = "/queues/old'_%"
	discard := []string{"discard", cfg.SinkID, cfg.Address}
	amqpEnqueue(t, db, cfg, "first", true)
	second := amqpEnqueue(t, db, cfg, "second", true)
	enqueueTestEvent(t, db, cfg.SinkID, "mqtt", true)
	for _, input := range []string{"", "DISCARD 1\n", "RETRY 2\n"} {
		var output bytes.Buffer
		require.Error(t, amqpoutbox.Run(t.Context(), db, discard, strings.NewReader(input), &output))
		require.Contains(t, output.String(), "DISCARD 2")
		require.EqualValues(t, 3, pendingCount(t, repo, cfg.SinkID))
	}

	// A worker delivers one selected row while the operator reads the prompt.
	confirm := confirmAfter(func() {
		found, err := repo.DeliverOne(t.Context(), cfg.SinkID, outboxTestPublisher(func(context.Context, json.RawMessage, []byte) error {
			return nil
		}))
		require.NoError(t, err)
		require.True(t, found)
		amqpEnqueue(t, db, cfg, "replacement", true)
	})
	require.ErrorContains(t, amqpoutbox.Run(t.Context(), db, discard, confirm, io.Discard), "OUTBOX-RECOVER-STALE")
	require.EqualValues(t, 3, pendingCount(t, repo, cfg.SinkID))
	var output bytes.Buffer
	require.NoError(t, amqpoutbox.Run(t.Context(), db, discard, strings.NewReader("DISCARD 2\n"), &output))
	require.Contains(t, output.String(), second.ID)
	require.EqualValues(t, 1, pendingCount(t, repo, cfg.SinkID))
}

func TestAMQPOutboxDiscardRejectsConcurrentReroute(t *testing.T) {
	db := mqttTestDB(t)
	cfg := amqpConfig()
	first := amqpEnqueue(t, db, cfg, "rerouted", true)
	second := amqpEnqueue(t, db, cfg, "rerouted", true)
	discard := []string{"discard", cfg.SinkID, cfg.Address}
	const corrected = "/queues/corrected"
	confirm := confirmAfter(func() {
		retry := []string{"retry", cfg.SinkID, cfg.Address, corrected}
		require.NoError(t, amqpoutbox.Run(t.Context(), db, retry, strings.NewReader("RETRY 2\n"), io.Discard))
	})
	require.ErrorContains(t, amqpoutbox.Run(t.Context(), db, discard, confirm, io.Discard), "OUTBOX-RECOVER-STALE")
	var output bytes.Buffer
	require.NoError(t, amqpoutbox.Run(t.Context(), db, []string{"preview", cfg.SinkID, corrected}, nil, &output))
	require.Contains(t, output.String(), first.ID)
	require.Contains(t, output.String(), second.ID)
}

type confirmAfter func()

func (f confirmAfter) Read(b []byte) (int, error) {
	f()
	return copy(b, "DISCARD 2\n"), io.EOF
}

func TestAMQPOutboxRecoveryBatchLimit(t *testing.T) {
	db := mqttTestDB(t)
	cfg := amqpConfig()
	for range 100 {
		amqpEnqueue(t, db, cfg, "batch", true)
	}
	last := amqpEnqueue(t, db, cfg, "batch", true)
	var output bytes.Buffer
	args := []string{"discard", cfg.SinkID, cfg.Address}
	require.NoError(t, amqpoutbox.Run(t.Context(), db, args, strings.NewReader("DISCARD 100\n"), &output))
	require.Contains(t, output.String(), "More remain")
	require.NotContains(t, output.String(), last.ID)
	require.EqualValues(t, 1, pendingCount(t, eventoutbox.NewRepository(db), cfg.SinkID))
	output.Reset()
	require.NoError(t, amqpoutbox.Run(t.Context(), db, []string{"preview", cfg.SinkID, cfg.Address}, nil, &output))
	require.Contains(t, output.String(), last.ID)
}

func TestAMQPOutboxReleasesPoolWhileWaitingForAcknowledgement(t *testing.T) {
	db := mqttTestDB(t)
	db.SetMaxOpenConns(4)
	cfg := amqpConfig()
	repo := eventoutbox.NewRepository(db)
	for i := range 4 {
		amqpEnqueue(t, db, cfg, fmt.Sprintf("key-%d", i), true)
	}
	started := make(chan struct{}, 4)
	worker, err := eventoutbox.Start(t.Context(), repo, cfg.SinkID, outboxTestPublisher(func(ctx context.Context, _ json.RawMessage, _ []byte) error {
		started <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}))
	require.NoError(t, err)
	defer worker.Stop()
	for range 4 {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("expected four concurrent sends")
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	count, _, _, err := repo.Stats(ctx, cfg.SinkID)
	require.NoError(t, err)
	require.EqualValues(t, 4, count)
	for _, action := range [][]string{{"discard", cfg.SinkID, cfg.Address}, {"retry", cfg.SinkID, cfg.Address, "/queues/corrected"}} {
		input := strings.NewReader(strings.ToUpper(action[0]) + " 4\n")
		require.ErrorContains(t, amqpoutbox.Run(ctx, db, action, input, io.Discard), "OUTBOX-RECOVER-STALE")
	}
}

func TestAMQPOutboxExpiredOwnerCannotFinishReclaimedEvent(t *testing.T) {
	for _, outcome := range []error{nil, errors.New("TEST-REJECTED")} {
		db, other := mqttTestDB(t), mqttTestDB(t)
		cfg := amqpConfig()
		first := amqpEnqueue(t, db, cfg, "a", true)
		second := amqpEnqueue(t, db, cfg, "a", true)
		independent := amqpEnqueue(t, db, cfg, "b", true)

		started, release := make(chan []byte, 1), make(chan struct{})
		finished := make(chan error, 1)
		go func() {
			_, err := eventoutbox.NewRepository(db).DeliverOne(t.Context(), cfg.SinkID, outboxTestPublisher(func(ctx context.Context, _ json.RawMessage, raw []byte) error {
				started <- raw
				select {
				case <-release:
					return outcome
				case <-ctx.Done():
					return ctx.Err()
				}
			}))
			finished <- err
		}()
		var original []byte
		select {
		case original = <-started:
		case <-time.After(5 * time.Second):
			t.Fatal("first replica did not claim the event")
		}

		replica := eventoutbox.NewRepository(other)
		var received events.FeedRecord
		accept := outboxTestPublisher(func(_ context.Context, _ json.RawMessage, raw []byte) error {
			return json.Unmarshal(raw, &received)
		})
		found, err := replica.DeliverOne(t.Context(), cfg.SinkID, accept)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, independent.ID, received.ID)
		found, err = replica.DeliverOne(t.Context(), cfg.SinkID, accept)
		require.NoError(t, err)
		require.False(t, found)

		// Advance the abandoned claim to its expiry without sleeping.
		query, args, err := goqu.Dialect("postgres").Update("event_outbox").
			Set(goqu.Record{"next_attempt_at": goqu.Func("statement_timestamp")}).
			Where(goqu.Ex{"sink_id": cfg.SinkID, "event_id": first.ID}).Prepared(true).ToSQL()
		require.NoError(t, err)
		_, err = other.ExecContext(t.Context(), query, args...)
		require.NoError(t, err)
		found, err = replica.DeliverOne(t.Context(), cfg.SinkID, outboxTestPublisher(func(_ context.Context, _ json.RawMessage, raw []byte) error {
			require.Equal(t, original, raw)
			require.NoError(t, json.Unmarshal(raw, &received))
			require.Equal(t, first.ID, received.ID)
			close(release)
			require.ErrorContains(t, <-finished, "OUTBOX-CLAIM-LOST")
			require.EqualValues(t, 2, pendingCount(t, replica, cfg.SinkID))
			return nil
		}))
		require.NoError(t, err)
		require.True(t, found)
		found, err = replica.DeliverOne(t.Context(), cfg.SinkID, accept)
		require.NoError(t, err)
		require.True(t, found)
		require.Equal(t, second.ID, received.ID)
		require.Zero(t, pendingCount(t, replica, cfg.SinkID))
	}
}
