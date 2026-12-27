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

package smregistrypostgresql

import (
	"errors"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/stretchr/testify/require"
)

func TestBuildSubmodelDescriptorUpsertLockSQLUsesPostgresPlaceholders(t *testing.T) {
	t.Parallel()

	query, args, err := buildSubmodelDescriptorUpsertLockSQL("submodel-1")

	if err != nil {
		t.Fatalf("buildSubmodelDescriptorUpsertLockSQL returned error: %v", err)
	}
	if query != "SELECT pg_advisory_xact_lock(hashtextextended($1, $2))" {
		t.Fatalf("unexpected query: %s", query)
	}
	if len(args) != 2 || args[0] != "submodel_descriptor:submodel-1" || args[1] != int64(0) {
		t.Fatalf("unexpected args: %#v", args)
	}
}

func TestSubmodelRegistryReadPoolSelection(t *testing.T) {
	writer, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("writer sqlmock.New() failed: %v", err)
	}
	defer func() { _ = writer.Close() }()
	reader, _, err := sqlmock.New()
	if err != nil {
		t.Fatalf("reader sqlmock.New() failed: %v", err)
	}
	defer func() { _ = reader.Close() }()

	backend, err := NewPostgreSQLSMBackendFromPools(writer, reader)
	if err != nil {
		t.Fatalf("create backend: %v", err)
	}
	if got := backend.readDB(t.Context()); got != reader {
		t.Fatal("eligible registry read did not select the reader")
	}
	writerCtx := common.WithWriterPostgresReads(t.Context())
	if got := backend.readDB(writerCtx); got != writer {
		t.Fatal("consistency-sensitive registry read did not select the writer")
	}
}

func TestSubmodelDescriptorWritesTakeHistoryLockFirst(t *testing.T) {
	previousConfig := history.ActiveConfig()
	t.Cleanup(func() { history.Configure(previousConfig) })
	history.Configure(history.Config{Mode: history.ModeAPI})

	writes := map[string]func(*PostgreSQLSMDatabase) error{
		"replace": func(backend *PostgreSQLSMDatabase) error {
			_, err := backend.ReplaceSubmodelDescriptor(t.Context(), model.SubmodelDescriptor{Id: "submodel-1"})
			return err
		},
		"delete": func(backend *PostgreSQLSMDatabase) error {
			return backend.DeleteSubmodelDescriptorByID(t.Context(), "submodel-1")
		},
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			backend, err := NewPostgreSQLSMBackendFromPools(db, db)
			require.NoError(t, err)

			lockReached := errors.New("history lock reached")
			mock.ExpectBegin()
			mock.ExpectExec(`SELECT pg_advisory_xact_lock`).
				WithArgs(history.TableSubmodelDescriptor+":submodel-1", int64(0)).
				WillReturnError(lockReached)
			mock.ExpectRollback()

			require.ErrorContains(t, write(backend), lockReached.Error())
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}
