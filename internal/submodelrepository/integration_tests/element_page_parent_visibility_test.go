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

//nolint:all
package main

import (
	"database/sql"
	"testing"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	elements "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/submodelElements"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
)

func TestElementPagesRequireVisibleParentOrSubtree(t *testing.T) {
	ctx := common.ContextWithConfig(t.Context(), &common.Config{})
	db, err := sql.Open("pgx", submodelRepositoryIntegrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = common.RollbackTransaction(tx) })

	const id = "urn:element:read:parent"
	dialect := goqu.Dialect(common.Dialect)
	query, args, err := dialect.Insert("submodel").Rows(goqu.Record{
		"submodel_identifier": id, "id_short": "Owner",
	}).Returning("id", "auth_uuid").Prepared(true).ToSQL()
	require.NoError(t, err)
	var parentID int64
	var uuid string
	require.NoError(t, tx.QueryRowContext(ctx, query, args...).Scan(&parentID, &uuid))

	field := grammar.ModelStringPattern("$sm#idShort")
	name := grammar.StandardString("Owner")
	formula := grammar.LogicalExpression{Eq: grammar.ComparisonItems{{Field: &field}, {StrVal: &name}}}
	read := auth.WithQueryFilter(ctx, &auth.QueryFilter{
		Formula: &formula, FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{grammar.RightsEnumREAD: formula},
	})
	pageSize := 10
	for _, tc := range []struct {
		id, name string
		readable bool
	}{
		{id, "Owner", true}, {id, "Other", false}, {id + ":missing", "Owner", false},
	} {
		name = grammar.StandardString(tc.name)
		_, pathErr := elements.GetSubmodelElementPathsBySubmodelID(read, tx, tc.id, "")
		_, _, pageErr := elements.GetSubmodelElementPathsPageBySubmodelID(read, tx, tc.id, &pageSize, "", "")
		_, _, refsErr := elements.GetSubmodelElementReferencesBySubmodelID(read, tx, tc.id, &pageSize, "")
		for _, err := range []error{pathErr, pageErr, refsErr} {
			if tc.readable {
				require.NoError(t, err)
			} else {
				require.True(t, common.IsErrNotFound(err), "parent lookup: %v", err)
			}
		}
	}

	insertElement := func(path string, parentElementID any, kind types.ModelType) int64 {
		query, args, err := dialect.Insert("submodel_element").Rows(goqu.Record{
			"submodel_id": parentID, "idshort_path": path, "parent_sme_id": parentElementID, "model_type": kind,
		}).Returning("id").Prepared(true).ToSQL()
		require.NoError(t, err)
		var elementID int64
		require.NoError(t, tx.QueryRowContext(ctx, query, args...).Scan(&elementID))
		return elementID
	}
	group := insertElement("Group", nil, types.ModelTypeSubmodelElementCollection)
	insertElement("Group.Inner", group, types.ModelTypeProperty)
	insertElement("Other", nil, types.ModelTypeProperty)

	denied := false
	noRoot := grammar.LogicalExpression{Boolean: &denied}
	read = auth.WithQueryFilter(ctx, &auth.QueryFilter{
		Formula: &noRoot, FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{grammar.RightsEnumREAD: noRoot},
	})
	grants := auth.NewReBACGrantSet(grammar.RightsEnumREAD)
	require.NoError(t, grants.AllowSubmodelElement(uuid, "Group.Inner", grammar.RightsEnumREAD))
	read = auth.WithReBACGrants(read, grants)
	_, err = elements.GetSubmodelElementPathsBySubmodelID(read, tx, id, "")
	require.True(t, common.IsErrNotFound(err), "root path needs root access: %v", err)
	paths, _, err := elements.GetSubmodelElementPathsPageBySubmodelID(read, tx, id, &pageSize, "", "deep")
	require.NoError(t, err)
	require.Equal(t, []string{"Group.Inner"}, paths)
	paths, _, err = elements.GetSubmodelElementPathsPageBySubmodelID(read, tx, id, &pageSize, "", "core")
	require.NoError(t, err)
	require.Empty(t, paths)
}
