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

package sequences

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
)

func newSchemaLockTestDB(t *testing.T) (*sql.DB, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	if err != nil {
		t.Fatalf("sqlmock.New() failed: %v", err)
	}
	t.Cleanup(func() {
		_ = db.Close()
	})
	return db, mock
}

func expectSchemaAdvisoryUnlockResult(mock sqlmock.Sqlmock, released bool) {
	mock.ExpectQuery(regexp.QuoteMeta("SELECT pg_advisory_unlock($1)")).
		WithArgs(schemaAdvisoryLockID).
		WillReturnRows(sqlmock.NewRows([]string{"pg_advisory_unlock"}).AddRow(released))
}

func assertSchemaLockExpectationsMet(t *testing.T, mock sqlmock.Sqlmock) {
	t.Helper()
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet SQL expectations: %v", err)
	}
}

func TestLockSchemaRequiresContext(t *testing.T) {
	db, mock := newSchemaLockTestDB(t)

	//nolint:staticcheck // a missing context must be rejected instead of panicking
	if _, _, err := lockSchema(nil, db); err == nil {
		t.Fatal("expected error, got nil")
	}
	assertSchemaLockExpectationsMet(t, mock)
}

func TestLockSchemaReservesOneConnectionUntilReleased(t *testing.T) {
	db, mock := newSchemaLockTestDB(t)
	expectSchemaAdvisoryLock(mock)
	expectSchemaAdvisoryUnlockResult(mock, true)

	_, unlock, err := lockSchema(t.Context(), db)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if inUse := db.Stats().InUse; inUse != 1 {
		t.Fatalf("expected the lock to reserve 1 connection, got %d", inUse)
	}

	unlock()
	if inUse := db.Stats().InUse; inUse != 0 {
		t.Fatalf("expected the connection to be released, got %d in use", inUse)
	}
	if open := db.Stats().OpenConnections; open != 1 {
		t.Fatalf("expected the connection to return to the pool, got %d open", open)
	}
	assertSchemaLockExpectationsMet(t, mock)
}

func TestUnlockSchemaReturnsConnectionWhenLockWasNotHeld(t *testing.T) {
	db, mock := newSchemaLockTestDB(t)
	expectSchemaAdvisoryLock(mock)
	expectSchemaAdvisoryUnlockResult(mock, false)

	_, unlock, err := lockSchema(t.Context(), db)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	unlock()

	if open := db.Stats().OpenConnections; open != 1 {
		t.Fatalf("expected the connection to return to the pool, got %d open", open)
	}
	assertSchemaLockExpectationsMet(t, mock)
}

func TestUnlockSchemaDiscardsConnectionWhenReleaseFails(t *testing.T) {
	db, mock := newSchemaLockTestDB(t)
	expectSchemaAdvisoryLock(mock)
	mock.ExpectQuery(regexp.QuoteMeta("SELECT pg_advisory_unlock($1)")).
		WithArgs(schemaAdvisoryLockID).
		WillReturnError(errors.New("connection reset"))
	mock.ExpectClose()

	_, unlock, err := lockSchema(t.Context(), db)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	unlock()

	if open := db.Stats().OpenConnections; open != 0 {
		t.Fatalf("expected the connection holding the lock to be closed, got %d open", open)
	}
	assertSchemaLockExpectationsMet(t, mock)
}

func TestLockSchemaDiscardsConnectionWhenLockFails(t *testing.T) {
	db, mock := newSchemaLockTestDB(t)
	mock.ExpectExec(regexp.QuoteMeta("SELECT pg_advisory_lock($1)")).
		WithArgs(schemaAdvisoryLockID).
		WillReturnError(errors.New("canceling statement due to user request"))
	mock.ExpectClose()

	if _, _, err := lockSchema(t.Context(), db); err == nil {
		t.Fatal("expected error, got nil")
	}
	if open := db.Stats().OpenConnections; open != 0 {
		t.Fatalf("expected the connection to be closed, got %d open", open)
	}
	assertSchemaLockExpectationsMet(t, mock)
}

func TestUnlockSchemaReleasesLockAfterContextCancellation(t *testing.T) {
	db, mock := newSchemaLockTestDB(t)
	expectSchemaAdvisoryLock(mock)
	expectSchemaAdvisoryUnlockResult(mock, true)

	ctx, cancel := context.WithCancel(t.Context())
	_, unlock, err := lockSchema(ctx, db)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	cancel()
	unlock()

	assertSchemaLockExpectationsMet(t, mock)
}
