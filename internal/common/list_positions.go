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

package common

import (
	"context"
	"database/sql"

	"github.com/doug-martin/goqu/v9"
)

// CloseListPositionGaps renumbers the rows of one owner to 0..n-1 in list order.
// Access rules and queries compare a list index with the stored position. The
// caller must hold the lock that serializes changes to the owner's list.
func CloseListPositionGaps(ctx context.Context, tx *sql.Tx, table string, idColumn string, ownerColumn string, ownerID int64) error {
	dialect := goqu.Dialect(Dialect)
	listOrder := goqu.W().OrderBy(goqu.C(ColPosition).Asc(), goqu.C(idColumn).Asc())
	ordered := dialect.From(table).
		Select(goqu.C(idColumn), goqu.L("? - 1", goqu.ROW_NUMBER().Over(listOrder)).As("list_index")).
		Where(goqu.C(ownerColumn).Eq(ownerID))
	query, args, err := dialect.Update(goqu.T(table).As("item")).
		Set(goqu.Record{ColPosition: goqu.I("ordered.list_index")}).
		From(ordered.As("ordered")).
		Where(
			goqu.I("item."+idColumn).Eq(goqu.I("ordered."+idColumn)),
			goqu.I("item."+ColPosition).Neq(goqu.I("ordered.list_index")),
		).
		Prepared(true).
		ToSQL()
	if err != nil {
		return NewInternalServerError("COMMON-CLOSEPOSITIONGAPS-BUILDSQL " + err.Error())
	}
	if _, err = tx.ExecContext(ctx, query, args...); err != nil {
		return NewInternalServerError("COMMON-CLOSEPOSITIONGAPS-EXECSQL " + err.Error())
	}
	return nil
}
