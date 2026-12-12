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

package eventoutbox

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

type backoffPublisher struct {
	retryAfter time.Duration
	publishes  atomic.Int64
}

func (p *backoffPublisher) Publish(context.Context, json.RawMessage, []byte) error {
	p.publishes.Add(1)
	return nil
}
func (p *backoffPublisher) RetryAfter() time.Duration { return p.retryAfter }

func runWorkerBriefly(t *testing.T, publisher Publisher) sqlmock.Sqlmock {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	worker, err := Start(t.Context(), NewRepository(db), "amqp", publisher)
	require.NoError(t, err)
	time.Sleep(300 * time.Millisecond)
	worker.Stop()
	return mock
}

func TestWorkerDoesNotClaimWhilePublisherBacksOff(t *testing.T) {
	publisher := &backoffPublisher{retryAfter: time.Minute}
	mock := runWorkerBriefly(t, publisher)
	require.Zero(t, publisher.publishes.Load())
	require.Error(t, mock.ExpectationsWereMet(), "no delivery transaction may begin during publisher backoff")
}

func TestWorkerClaimsWhenPublisherMayConnect(t *testing.T) {
	publishers := map[string]Publisher{
		"ready":      &backoffPublisher{},
		"no backoff": testPublisher(func(context.Context, json.RawMessage, []byte) error { return nil }),
	}
	for name, publisher := range publishers {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, runWorkerBriefly(t, publisher).ExpectationsWereMet())
		})
	}
}
