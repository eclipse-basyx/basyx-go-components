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

// Package aas_repository_utils contains utility functions for the Asset Administration Shell Repository component, such as parsing and handling of aas-related data.
package aas_repository_utils

import (
	"context"
	"database/sql"

	"github.com/doug-martin/goqu/v9"
)

// GetAssetAdministrationShellDatabaseID returns the internal database ID for a given AAS identifier.
func GetAssetAdministrationShellDatabaseID(tx *sql.Tx, aasID string) (int64, error) {
	return scanAssetAdministrationShellDatabaseID(tx.QueryRow, aasDatabaseIDQuery(aasID))
}

// GetAssetAdministrationShellDatabaseIDForUpdate returns and locks the internal database ID for a given AAS identifier.
func GetAssetAdministrationShellDatabaseIDForUpdate(tx *sql.Tx, aasID string) (int64, error) {
	return scanAssetAdministrationShellDatabaseID(tx.QueryRow, aasDatabaseIDQuery(aasID).ForUpdate(goqu.Wait))
}

// GetAssetAdministrationShellDatabaseIDForUpdateContext resolves and locks the Shell row until the transaction ends.
func GetAssetAdministrationShellDatabaseIDForUpdateContext(ctx context.Context, tx *sql.Tx, aasID string) (int64, error) {
	return scanAssetAdministrationShellDatabaseID(func(q string, args ...any) *sql.Row {
		return tx.QueryRowContext(ctx, q, args...)
	}, aasDatabaseIDQuery(aasID).ForUpdate(goqu.Wait))
}

func aasDatabaseIDQuery(id string) *goqu.SelectDataset {
	return goqu.Dialect("postgres").From("aas").Select("id").Where(goqu.I("aas_id").Eq(id)).Prepared(true)
}

func scanAssetAdministrationShellDatabaseID(row func(string, ...any) *sql.Row, query *goqu.SelectDataset) (int64, error) {
	statement, args, err := query.ToSQL()
	if err != nil {
		return 0, err
	}
	var id int64
	err = row(statement, args...).Scan(&id)
	return id, err
}
