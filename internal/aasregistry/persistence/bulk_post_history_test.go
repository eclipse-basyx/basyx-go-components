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

package aasregistrydatabase

import (
	"context"
	"testing"
	"time"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/stretchr/testify/require"
)

func TestBulkAASInsertSkipsReadbackWhenHistoryIsOff(t *testing.T) {
	previousHistoryConfig := history.ActiveConfig()
	t.Cleanup(func() {
		history.Configure(previousHistoryConfig)
	})
	history.Configure(history.Config{
		Mode:              history.ModeOff,
		Immutability:      history.ImmutabilityNone,
		AuditIdentityMode: history.AuditIdentityNone,
	})

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() {
		_ = db.Close()
	}()

	createdAt := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	descriptor := model.AssetAdministrationShellDescriptor{
		Id:        "aas-1",
		IdShort:   "AASOne",
		CreatedAt: &createdAt,
	}

	mock.ExpectBegin()
	mock.ExpectExec(`SELECT pg_advisory_xact_lock`).WithArgs(history.TableDescriptor+":aas-1", int64(0)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(`SELECT nextval`).
		WillReturnRows(sqlmock.NewRows([]string{"nextval"}).AddRow(int64(11)))
	mock.ExpectExec(`INSERT INTO "descriptor"`).
		WillReturnResult(sqlmock.NewResult(0, 3))
	mock.ExpectCommit()

	tx, err := db.Begin()
	require.NoError(t, err)

	failedIndex, err := (&PostgreSQLAASRegistryDatabase{}).InsertAdministrationShellDescriptorsInTransaction(
		context.Background(),
		tx,
		[]model.AssetAdministrationShellDescriptor{descriptor},
	)
	require.NoError(t, err)
	require.Equal(t, -1, failedIndex)
	require.NoError(t, tx.Commit())
	require.NoError(t, mock.ExpectationsWereMet())
}
