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

// Package amqpoutbox implements operator-initiated recovery of pending AMQP deliveries.
package amqpoutbox

import (
	"bufio"
	"context"
	"database/sql"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/amqp"
)

const batchSize = 100

// Run previews one batch for a sink and stored AMQP address. Retry and discard
// require a matching confirmation after displaying the selected events.
// The caller owns db. No transaction stays open while waiting for input.
func Run(ctx context.Context, db *sql.DB, args []string, in io.Reader, out io.Writer) error {
	if !validArgs(args) {
		return fmt.Errorf("OUTBOX-RECOVER-ARGS usage: amqpoutbox {preview SINK OLD | retry SINK OLD NEW | discard SINK OLD}")
	}
	action, sink, from := args[0], args[1], args[2]
	old, err := amqp.Routing(from)
	if err != nil {
		return err
	}
	var target string
	if action == "retry" {
		route, err := amqp.Routing(args[3])
		if err != nil {
			return err
		}
		target = string(route)
	}
	scope := goqu.Dialect("postgres").From("event_outbox").Where(
		goqu.C("sink_id").Eq(sink), goqu.C("routing").Eq(goqu.L("?::jsonb", string(old))),
	).Prepared(true)
	batch, err := preview(ctx, db, scope)
	if err != nil {
		return err
	}
	batch, err = display(out, sink, from, batch)
	if err != nil || len(batch) == 0 || action == "preview" {
		return err
	}
	if err = confirm(args, len(batch), in, out); err != nil {
		return err
	}
	if err = apply(ctx, db, scope, batch, action, target); err != nil {
		return err
	}
	if _, err = fmt.Fprintf(out, "Committed %s for %d deliveries.\n", action, len(batch)); err != nil {
		return fmt.Errorf("OUTBOX-RECOVER-OUTPUT changes committed, cannot print result")
	}
	return nil
}

func display(out io.Writer, sink, from string, batch []pending) ([]pending, error) {
	var report strings.Builder
	fmt.Fprintf(&report, "Sink %q, stored address %q\n", sink, from)
	if len(batch) > batchSize {
		fmt.Fprintf(&report, "Showing the first %d matches. More remain.\n", batchSize)
		batch = batch[:batchSize]
	}
	for _, row := range batch {
		fmt.Fprintf(&report, "seq=%d event=%q attempts=%d\n", row.seq, row.id, row.attempts)
	}
	fmt.Fprintf(&report, "%d pending deliveries in this batch.\n", len(batch))
	if _, err := io.WriteString(out, report.String()); err != nil {
		return nil, fmt.Errorf("OUTBOX-RECOVER-PREVIEW cannot display batch")
	}
	return batch, nil
}

func validArgs(args []string) bool {
	if len(args) < 3 || strings.TrimSpace(args[1]) == "" {
		return false
	}
	switch args[0] {
	case "preview", "discard":
		return len(args) == 3
	case "retry":
		return len(args) == 4 && args[2] != args[3]
	default:
		return false
	}
}

type pending struct {
	seq      int64
	id       string
	attempts int
}

func preview(ctx context.Context, db *sql.DB, scope *goqu.SelectDataset) ([]pending, error) {
	query, params, err := scope.Select("seq", "event_id", "attempts").Order(goqu.C("seq").Asc()).Limit(batchSize + 1).ToSQL()
	if err != nil {
		return nil, fmt.Errorf("OUTBOX-RECOVER-QUERY: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rows, err := db.QueryContext(ctx, query, params...)
	if err != nil {
		return nil, fmt.Errorf("OUTBOX-RECOVER-READ check PostgreSQL connection and event_outbox permissions")
	}
	defer func() { _ = rows.Close() }()
	var batch []pending
	for rows.Next() {
		var row pending
		if err = rows.Scan(&row.seq, &row.id, &row.attempts); err != nil {
			return nil, fmt.Errorf("OUTBOX-RECOVER-SCAN cannot read outbox metadata")
		}
		batch = append(batch, row)
	}
	if rows.Err() != nil {
		return nil, fmt.Errorf("OUTBOX-RECOVER-ROWS incomplete preview")
	}
	return batch, nil
}

func confirm(args []string, count int, in io.Reader, out io.Writer) error {
	message := fmt.Sprintf("Permanently discard %d pending deliveries. These events will be lost.", count)
	if args[0] == "retry" {
		message = fmt.Sprintf("Schedule %d deliveries to %q.", count, args[3])
	}
	expected := fmt.Sprintf("%s %d", strings.ToUpper(args[0]), count)
	if _, err := fmt.Fprintf(out, "%s\nType %s to confirm: ", message, expected); err != nil {
		return fmt.Errorf("OUTBOX-RECOVER-PROMPT cannot display confirmation")
	}
	line, err := bufio.NewReader(io.LimitReader(in, 64)).ReadString('\n')
	if err != nil || strings.TrimRight(line, "\r\n") != expected {
		return fmt.Errorf("OUTBOX-RECOVER-CANCELLED no changes made")
	}
	return nil
}

func apply(ctx context.Context, db *sql.DB, scope *goqu.SelectDataset, batch []pending, action, target string) error {
	// A concurrent delivery may have completed while the operator was reading.
	keys := make([]goqu.Expression, 0, len(batch))
	for _, row := range batch {
		keys = append(keys, goqu.Ex{"seq": row.seq, "event_id": row.id})
	}
	// Do not reroute or discard an event while a worker awaits its outcome.
	selected := scope.Where(goqu.Or(keys...), goqu.Or(
		goqu.C("claim_id").IsNull(), goqu.C("next_attempt_at").Lte(goqu.Func("statement_timestamp")),
	))
	var query string
	var params []any
	var err error
	if action == "discard" {
		query, params, err = selected.Delete().ToSQL()
	} else {
		query, params, err = selected.Update().Set(goqu.Record{
			"claim_id":        nil,
			"routing":         goqu.L("?::jsonb", target),
			"attempts":        0,
			"next_attempt_at": goqu.Func("statement_timestamp"),
		}).ToSQL()
	}
	if err != nil {
		return fmt.Errorf("OUTBOX-RECOVER-SQL: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("OUTBOX-RECOVER-BEGIN cannot start transaction")
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, query, params...)
	if err != nil {
		return fmt.Errorf("OUTBOX-RECOVER-WRITE cannot change the selected rows")
	}
	n, err := result.RowsAffected()
	if err != nil || n != int64(len(batch)) {
		return fmt.Errorf("OUTBOX-RECOVER-STALE batch changed, nothing applied. Preview again")
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("OUTBOX-RECOVER-COMMIT outcome unknown. Check the outbox before retrying")
	}
	return nil
}
