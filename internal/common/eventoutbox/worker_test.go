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
	"testing"
	"testing/synctest"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

type backoffPublisher struct {
	testPublisher
	until time.Time
}

func (p backoffPublisher) RetryAfter() time.Duration { return time.Until(p.until) }

func TestWorkerResumesAfterPublisherBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		db, mock, err := sqlmock.New()
		require.NoError(t, err)
		defer func() { _ = db.Close() }()
		mock.ExpectBegin()
		delay := maxBackoffDelay + time.Second
		publisher := backoffPublisher{until: time.Now().Add(delay)}
		worker, err := Start(t.Context(), NewRepository(db), "amqp", publisher)
		require.NoError(t, err)
		defer worker.Stop()
		time.Sleep(delay - time.Nanosecond)
		synctest.Wait()
		require.Error(t, mock.ExpectationsWereMet(), "workers must not claim during backoff")
		time.Sleep(time.Nanosecond)
		synctest.Wait()
		require.NoError(t, mock.ExpectationsWereMet(), "workers must resume when backoff ends")
	})
}
