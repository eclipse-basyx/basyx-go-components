//go:build ruleguard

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

// Package gorules holds custom gocritic ruleguard checks for golangci-lint.
package gorules

import "github.com/quasilyte/go-ruleguard/dsl"

func plainSQLQuery(m dsl.Matcher) {
	m.Match(
		`$db.Exec($query, $*_)`,
		`$db.ExecContext($_, $query, $*_)`,
		`$db.Query($query, $*_)`,
		`$db.QueryContext($_, $query, $*_)`,
		`$db.QueryRow($query, $*_)`,
		`$db.QueryRowContext($_, $query, $*_)`,
		`$db.Prepare($query)`,
		`$db.PrepareContext($_, $query)`,
	).
		Where(m["query"].Const &&
			(m["db"].Type.Is(`*sql.DB`) || m["db"].Type.Is(`*sql.Tx`) || m["db"].Type.Is(`*sql.Conn`))).
		Report(`plain SQL string passed to $db; build the query with goqu`)
}
