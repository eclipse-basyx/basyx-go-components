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

package descriptors

import (
	"database/sql"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/stretchr/testify/require"
)

func TestDiscoveryDeleteUsesLockedOwnersWriteFormula(t *testing.T) {
	field := grammar.ModelStringPattern("$bd#specificAssetIds[].externalSubjectId.keys[].value")
	value := grammar.StandardString("accounting")
	formula := grammar.LogicalExpression{Eq: grammar.ComparisonItems{{Field: &field}, {StrVal: &value}}}
	ctx := auth.WithQueryFilter(t.Context(), &auth.QueryFilter{Formula: &formula, FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{grammar.RightsEnumDELETE: formula}})
	for _, tc := range []struct {
		name    string
		allowed bool
	}{{"permitted", true}, {"excluded", false}} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			mock.ExpectBegin()
			tx, err := db.BeginTx(ctx, nil)
			require.NoError(t, err)
			mock.ExpectExec(`SELECT pg_advisory_xact_lock`).WithArgs("descriptor_history:entry", int64(0)).WillReturnResult(sqlmock.NewResult(0, 1))
			mock.ExpectQuery(`SELECT .* FROM "aas_identifier" WHERE .* FOR UPDATE`).WithArgs("entry").WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(12))
			mock.ExpectQuery(`SELECT EXISTS .*aas_identifier.*specific_asset_id_external_subject_id_reference_key`).WillReturnRows(sqlmock.NewRows([]string{"allowed"}).AddRow(tc.allowed))
			err = AuthorizeDiscoveryDeleteTx(ctx, tx, "entry")
			if tc.allowed {
				require.NoError(t, err)
			} else {
				require.True(t, common.IsErrDenied(err), "%v", err)
			}
			mock.ExpectRollback()
			require.NoError(t, tx.Rollback())
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestDiscoveryTransactionRollsBackOnInterruptedWrite(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	mock.ExpectRollback()
	require.PanicsWithValue(t, "interrupted", func() {
		_ = WithTx(t.Context(), db, func(*sql.Tx) error { panic("interrupted") })
	})
	require.NoError(t, mock.ExpectationsWereMet())
}
