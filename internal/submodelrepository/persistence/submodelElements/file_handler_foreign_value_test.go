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
package submodelelements

import (
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

func TestClearForeignManagedFileValuesSkipsValuesOutsideManagedNamespace(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)

	require.NoError(t, clearForeignManagedFileValues(tx, map[int64]string{1: "https://example.com/a.txt", 2: "", 3: "/aasx/files"}))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestClearForeignManagedFileValuesFindsOwnerByTokenWithinSubmodel(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectBegin()
	mock.ExpectExec(`UPDATE "file_element" SET "value"=\$1 FROM "submodel_element" AS "target_sme" `+
		`WHERE \(\("target_sme"."id" = "file_element"."id"\) AND \("file_element"."id" IN \(\$2\)\) AND EXISTS\(\(`+
		`SELECT 1 FROM "file_binary_reference" AS "fr" .*`+
		`"fr"."path_token" = split_part\("file_element"."value", \$3, \$4\)\) AND \("owner"."value" = "file_element"."value"\) `+
		`AND \("owner"."id" != "file_element"."id"\) AND \("owner_sme"."submodel_id" = "target_sme"."submodel_id"\)`).
		WithArgs(nil, int64(7), "/", int64(4)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	tx, err := db.Begin()
	require.NoError(t, err)

	require.NoError(t, clearForeignManagedFileValues(tx, map[int64]string{7: "/aasx/files/token/a.txt", 8: "relative/a.txt"}))
	require.NoError(t, mock.ExpectationsWereMet())
}
