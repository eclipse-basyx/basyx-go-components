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

// Package eventoutbox provides durable, independently acknowledged event delivery.
package eventoutbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/events"
	"github.com/google/uuid"
)

const table = "event_outbox"

var dialect = goqu.Dialect("postgres")

// Publisher delivers an immutable CloudEvents envelope using stored routing metadata.
// Publish must honor context cancellation and return nil only after the transport
// accepts delivery. An error leaves the entry pending for another attempt.
type Publisher interface {
	Publish(context.Context, json.RawMessage, []byte) error
}

// Repository persists pending deliveries separately from the HTTP feed.
type Repository struct{ db *sql.DB }

// NewRepository connects an outbox to the model writer database.
//
// Parameters:
//   - db: Database pool owned by the caller; keep open until workers have stopped.
//
// Returns:
//   - *Repository: Outbox repository using db for all reads and writes.
func NewRepository(db *sql.DB) *Repository { return &Repository{db: db} }

// Enqueue stores one REGULAR CloudEvent in the caller's model transaction.
//
// The caller retains commit/rollback ownership and must roll back tx on error.
// A successful enqueue becomes eligible for delivery only after commit.
//
// Parameters:
//   - ctx: Mutation request context, including security metadata.
//   - tx: Active model transaction.
//   - sink: Stable destination ID used by the delivery workers.
//   - key: Mutated entity's ordering key, shared by its derived events.
//   - event: Captured event with its final ID and timestamp.
//   - routing: Valid JSON metadata produced by the transport adapter.
//
// Returns:
//   - error: Coded serialization or insertion error; otherwise nil.
//
// Example:
//
//	routing, err := mqtt.Routing(topicPrefix, event)
//	if err != nil {
//		return err
//	}
//	return repository.Enqueue(ctx, tx, sinkID, mutation.Table+":"+mutation.Identifier, event, routing)
func (r *Repository) Enqueue(ctx context.Context, tx *sql.Tx, sink, key string, event events.FeedEvent, routing json.RawMessage) error {
	record, err := events.Record(event, false)
	if err != nil {
		return err
	}
	envelope, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("OUTBOX-ENQUEUE-JSON: %w", err)
	}
	query, args, err := dialect.Insert(table).Rows(goqu.Record{
		"sink_id": sink, "event_id": event.ID, "ordering_key": key, "envelope": string(envelope),
		"routing": goqu.L("?::jsonb", string(routing)), "created_at": event.Time,
	}).Prepared(true).ToSQL()
	if err != nil {
		return fmt.Errorf("OUTBOX-ENQUEUE-SQL: %w", err)
	}
	if _, err = tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("OUTBOX-ENQUEUE-EXEC: %w", err)
	}
	return nil
}

// asyncPublisher completes each send exactly once, including local rejections.
// Only publishers with this capability receive multiple claims per transaction.
type asyncPublisher interface {
	PublishAsync(context.Context, json.RawMessage, []byte, func(error))
}

const (
	batchSize  = 8
	batchBytes = 1 << 20
)

type delivery struct {
	seq         int64
	envelope    []byte
	routing     []byte
	attempts    int
	orderingKey string
	publishErr  error
}

func claimQuery(sink, afterKey string) (string, []any, error) {
	// A busy sink can skew the planner's estimate for an idle one. Read a
	// bounded set in retry order and use it only if it covers all due rows.
	const probeSize = 8
	now := goqu.Func("statement_timestamp")
	rows := dialect.From(table).Where(goqu.C("sink_id").Eq(sink))
	due := rows.Select("ordering_key").Where(goqu.C("next_attempt_at").Lte(now))
	probe := due.Order(goqu.C("next_attempt_at").Asc(), goqu.C("seq").Asc()).Limit(probeSize + 1)
	sample := dialect.From("due_keys").Select("ordering_key")
	overflow := goqu.Exists(sample.Offset(probeSize))

	// Only the oldest pending event of each key can be claimed. When the
	// probe fills, walk the ordering index once instead of rescanning due rows.
	head := rows.Select("ordering_key", "seq").
		Order(goqu.C("ordering_key").Asc(), goqu.C("seq").Asc()).Limit(1)
	headAfter := func(filters ...goqu.Expression) *goqu.SelectDataset {
		key := sample.Where(filters...).Select(goqu.MIN("ordering_key"))
		sparse := head.Where(goqu.L("NOT ?", overflow), goqu.C("ordering_key").Gte(key))
		return sparse.UnionAll(head.Where(overflow).Where(filters...))
	}
	first := headAfter()
	if afterKey != "" {
		first = headAfter(goqu.C("ordering_key").Gt(afterKey))
	}
	next := headAfter(goqu.C("ordering_key").Gt(goqu.I("heads.ordering_key")))
	step := dialect.From("heads").CrossJoin(goqu.Lateral(next).As("next_head")).
		Select(goqu.I("next_head.ordering_key"), goqu.I("next_head.seq"))
	ready := dialect.From(goqu.T(table).As("pending")).
		Select(goqu.I("pending.seq"), goqu.I("pending.envelope"), goqu.I("pending.routing"), goqu.I("pending.attempts"), goqu.I("pending.ordering_key")).
		Where(goqu.I("pending.seq").Eq(goqu.I("heads.seq")), goqu.I("pending.next_attempt_at").Lte(now)).
		Limit(1).ForUpdate(goqu.SkipLocked, goqu.T("pending"))
	return dialect.From("heads").With("due_keys", probe).WithRecursive("heads", first.UnionAll(step)).
		CrossJoin(goqu.Lateral(ready).As("ready")).Select(goqu.I("ready.*")).Limit(1).Prepared(true).ToSQL()
}

func claim(ctx context.Context, tx *sql.Tx, sink, afterKey string) (delivery, error) {
	item, err := claimAfter(ctx, tx, sink, afterKey)
	if errors.Is(err, sql.ErrNoRows) && afterKey != "" {
		return claimAfter(ctx, tx, sink, "")
	}
	return item, err
}

func claimAfter(ctx context.Context, tx *sql.Tx, sink, afterKey string) (delivery, error) {
	query, args, err := claimQuery(sink, afterKey)
	if err != nil {
		return delivery{}, fmt.Errorf("OUTBOX-CLAIM-SQL: %w", err)
	}
	var item delivery
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&item.seq, &item.envelope, &item.routing, &item.attempts, &item.orderingKey); err != nil {
		return delivery{}, err
	}
	return item, nil
}

// Look only at the next few rows in key order. Filling a batch must not delay
// the first delivery by scanning past an arbitrary number of future retries.
func additionalClaims(sink, afterKey string, remaining int) (string, []any, error) {
	key, seq := goqu.C("ordering_key"), goqu.C("seq")
	size := goqu.L("octet_length(?) + octet_length(?) + octet_length(?::text)", key, goqu.C("envelope"), goqu.C("routing"))
	nearby := dialect.From(table).Select(key, seq, "next_attempt_at", size.As("bytes")).
		Where(goqu.C("sink_id").Eq(sink), key.Gt(afterKey)).
		Order(key.Asc(), seq.Asc()).Limit(batchSize - 1)
	// Pick the oldest row before filtering on retry time or counting bytes.
	heads := dialect.From(nearby.As("nearby")).Distinct(key).Order(key.Asc(), seq.Asc())
	due := goqu.C("next_attempt_at").Lte(goqu.Func("statement_timestamp"))
	sized := dialect.From(heads.As("heads")).Where(due).
		Select(seq, goqu.SUM("bytes").Over(goqu.W().OrderBy(key.Asc())).As("total"))
	fitting := dialect.From(sized.As("sized")).Select(seq).Where(goqu.C("total").Lte(remaining))
	return dialect.From(table).Select(seq, "envelope", "routing", "attempts", key).
		Where(seq.In(fitting), due).
		Order(key.Asc()).ForUpdate(goqu.SkipLocked).Prepared(true).ToSQL()
}

func claimBatch(ctx context.Context, tx *sql.Tx, sink string, first delivery) ([]delivery, error) {
	items := []delivery{first}
	remaining := batchBytes - len(first.envelope) - len(first.routing) - len(first.orderingKey)
	if remaining <= 0 {
		return items, nil
	}
	query, args, err := additionalClaims(sink, first.orderingKey, remaining)
	if err != nil {
		return nil, fmt.Errorf("OUTBOX-BATCH-SQL: %w", err)
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var item delivery
		if err = rows.Scan(&item.seq, &item.envelope, &item.routing, &item.attempts, &item.orderingKey); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// DeliverOne claims and attempts one eligible delivery for a destination.
//
// The claim commits before the ten-second publish attempt. The pending row
// keeps later events for the same sink and key behind it until acknowledged.
// A failed attempt schedules a retry. An abandoned claim expires after 30 seconds.
//
// Parameters:
//   - ctx: Worker context controlling the database transaction and publish deadline.
//   - sink: Destination ID whose pending queue is processed.
//   - publisher: Transport adapter receiving the immutable envelope and routing metadata.
//
// Returns:
//   - bool: True once a row is claimed, including failed attempts; false when no row is ready or claiming fails.
//   - error: Publish or database error; nil if no row is ready or an acknowledged deletion commits.
func (r *Repository) DeliverOne(ctx context.Context, sink string, publisher Publisher) (bool, error) {
	result, err := r.deliverNext(ctx, sink, publisher, "", nil)
	return result.claimed > 0, err
}

type deliveryResult struct {
	nextKey   string
	claimed   int
	delivered int
}

func (r *Repository) deliverNext(ctx context.Context, sink string, publisher Publisher, afterKey string, async asyncPublisher) (deliveryResult, error) {
	batch, err := r.reserve(ctx, sink, afterKey, async != nil)
	if err != nil && len(batch.items) == 0 {
		return deliveryResult{nextKey: afterKey}, err
	}
	if len(batch.items) == 0 {
		return deliveryResult{}, nil
	}
	result := deliveryResult{claimed: len(batch.items), nextKey: batch.items[len(batch.items)-1].orderingKey}
	if err == nil {
		publish(ctx, publisher, async, batch.items)
		err = ctx.Err()
	}
	if err == nil {
		result.delivered, err = batch.finish(ctx, r.db)
		if err == nil || ctx.Err() == nil {
			return result, err
		}
	}
	// Release after a slow claim or interrupted delivery, including cancellation
	// while waiting for a connection to record the broker result.
	return result, errors.Join(err, batch.release(ctx, r.db))
}

type reservation struct {
	id    string
	items []delivery
}

func (b reservation) sequences() []int64 {
	seq := make([]int64, len(b.items))
	for i := range b.items {
		seq[i] = b.items[i].seq
	}
	return seq
}

func (r *Repository) reserve(ctx context.Context, sink, afterKey string, multiple bool) (reservation, error) {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return reservation{}, fmt.Errorf("OUTBOX-DELIVER-BEGIN: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	first, err := claim(ctx, tx, sink, afterKey)
	if errors.Is(err, sql.ErrNoRows) {
		return reservation{}, nil
	}
	if err != nil {
		return reservation{}, fmt.Errorf("OUTBOX-DELIVER-CLAIM: %w", err)
	}
	batch := reservation{id: uuid.NewString(), items: []delivery{first}}
	// Wrapping to the same key means we just checked for later work.
	if multiple && first.orderingKey != afterKey {
		batch.items, err = claimBatch(ctx, tx, sink, first)
		if err != nil {
			return reservation{}, fmt.Errorf("OUTBOX-DELIVER-BATCH: %w", err)
		}
	}
	// Keep the existing due index usable. The pending head still blocks its key.
	started := time.Now()
	rows := dialect.From(table).Where(goqu.C("seq").In(batch.sequences()))
	err = updateDelivery(ctx, tx, rows, len(batch.items), goqu.Record{
		"claim_id":        batch.id,
		"next_attempt_at": goqu.L("? + INTERVAL '30 seconds'", goqu.Func("statement_timestamp")),
	})
	if err != nil {
		return reservation{}, err
	}
	if err = tx.Commit(); err != nil {
		return reservation{}, fmt.Errorf("OUTBOX-CLAIM-COMMIT: %w", err)
	}
	// A stalled commit must not start a publish near the end of the lease.
	if time.Since(started) >= 15*time.Second {
		return batch, fmt.Errorf("OUTBOX-CLAIM-SLOW insufficient time left to publish")
	}
	return batch, nil
}

func (b reservation) owned(seq []int64) *goqu.SelectDataset {
	return dialect.From(table).Where(goqu.C("seq").In(seq), goqu.C("claim_id").Eq(b.id))
}

func (b reservation) release(ctx context.Context, db *sql.DB) error {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
	defer cancel()
	// Some rows may already have been acknowledged or rescheduled.
	query, args, err := b.owned(b.sequences()).Update().Set(goqu.Record{
		"claim_id": nil, "next_attempt_at": goqu.Func("statement_timestamp"),
	}).Prepared(true).ToSQL()
	if err != nil {
		return fmt.Errorf("OUTBOX-RELEASE-SQL: %w", err)
	}
	if _, err = db.ExecContext(cleanup, query, args...); err != nil {
		return fmt.Errorf("OUTBOX-RELEASE-EXEC: %w", err)
	}
	return nil
}

func publish(ctx context.Context, publisher Publisher, async asyncPublisher, items []delivery) {
	publishCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if async == nil {
		items[0].publishErr = publisher.Publish(publishCtx, items[0].routing, items[0].envelope)
		return
	}
	var pending sync.WaitGroup
	pending.Add(len(items))
	for i := range items {
		async.PublishAsync(publishCtx, items[i].routing, items[i].envelope, func(err error) {
			items[i].publishErr = err
			pending.Done()
		})
	}
	pending.Wait()
}

func (b reservation) finish(ctx context.Context, db *sql.DB) (int, error) {
	var acknowledged, rejected []int64
	var publishErr error
	retry := goqu.Case()
	for _, item := range b.items {
		if item.publishErr == nil {
			acknowledged = append(acknowledged, item.seq)
			continue
		}
		if publishErr == nil {
			publishErr = item.publishErr
		}
		rejected = append(rejected, item.seq)
		at := time.Now().UTC().Add(events.RetryDelay(item.attempts + 1))
		retry = retry.When(goqu.C("seq").Eq(item.seq), goqu.Cast(goqu.V(at), "timestamptz"))
	}
	var delivered int
	var ackErr, retryErr error
	if len(acknowledged) > 0 {
		query, args, err := b.owned(acknowledged).Delete().Prepared(true).ToSQL()
		if err != nil {
			return 0, fmt.Errorf("OUTBOX-ACK-SQL: %w", err)
		}
		delivered, ackErr = executeClaim(ctx, db, query, args, len(acknowledged))
	}
	if len(rejected) > 0 {
		retryErr = updateDelivery(ctx, db, b.owned(rejected), len(rejected), goqu.Record{
			"claim_id":        nil,
			"attempts":        goqu.L("LEAST(? + 1, 2147483647)", goqu.C("attempts").Cast("bigint")),
			"next_attempt_at": retry,
		})
	}
	return delivered, errors.Join(ackErr, retryErr, publishErr)
}

type executor interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func updateDelivery(ctx context.Context, db executor, rows *goqu.SelectDataset, expected int, fields goqu.Record) error {
	query, args, err := rows.Update().Set(fields).Prepared(true).ToSQL()
	if err != nil {
		return fmt.Errorf("OUTBOX-UPDATE-SQL: %w", err)
	}
	_, err = executeClaim(ctx, db, query, args, expected)
	return err
}

func executeClaim(ctx context.Context, db executor, query string, args []any, expected int) (int, error) {
	result, err := db.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, fmt.Errorf("OUTBOX-CLAIM-EXEC: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("OUTBOX-CLAIM-COUNT: %w", err)
	}
	if n != int64(expected) {
		return int(n), fmt.Errorf("OUTBOX-CLAIM-LOST delivery ownership changed")
	}
	return expected, nil
}

// Stats reads delivery queue counts and age information for a destination.
//
// Parameters:
//   - ctx: Context controlling the database query.
//   - sink: Destination ID to inspect.
//
// Returns:
//   - int64: Total pending deliveries.
//   - time.Time: Oldest capture time, or zero for an empty queue.
//   - int64: Pending deliveries with at least one failed attempt.
//   - error: Coded database error; otherwise nil.
func (r *Repository) Stats(ctx context.Context, sink string) (int64, time.Time, int64, error) {
	query, args, err := dialect.From(table).Select(goqu.COUNT("*"), goqu.MIN("created_at"), goqu.SUM(goqu.Case().When(goqu.C("attempts").Gt(0), goqu.L("1")).Else(goqu.L("0")))).Where(goqu.C("sink_id").Eq(sink)).Prepared(true).ToSQL()
	if err != nil {
		return 0, time.Time{}, 0, fmt.Errorf("OUTBOX-STATS-SQL: %w", err)
	}
	var count int64
	var oldest sql.NullTime
	var retries sql.NullInt64
	err = r.db.QueryRowContext(ctx, query, args...).Scan(&count, &oldest, &retries)
	if err != nil {
		return 0, time.Time{}, 0, fmt.Errorf("OUTBOX-STATS-QUERY: %w", err)
	}
	return count, oldest.Time, retries.Int64, nil
}
