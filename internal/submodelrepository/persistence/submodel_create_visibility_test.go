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

package persistence

import (
	"context"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/stretchr/testify/require"
)

func TestSubmodelRepositoryCreateExistingUnauthorizedSubmodelDoesNotReturnConflict(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() {
		_ = db.Close()
	}()

	sut := &SubmodelDatabase{db: db}
	submodel := types.NewSubmodel("urn:example:sm:hidden-existing")

	mock.ExpectBegin()
	expectSubmodelMutationLock(mock)
	mock.ExpectQuery(`SELECT "id" FROM "submodel"`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectQuery(`SELECT "id" FROM "submodel"`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectQuery(`SELECT "id" FROM "submodel".*FALSE`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()

	err = sut.CreateSubmodel(contextWithRestrictedCreateSubmodel(t), submodel)
	require.Error(t, err)
	require.True(t, common.IsErrDenied(err))
	require.False(t, common.IsErrConflict(err))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSubmodelRepositoryCreateExistingUnauthorizedSubmodelElementDoesNotReturnConflict(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() {
		_ = db.Close()
	}()

	sut := &SubmodelDatabase{db: db}
	submodelID := "urn:example:sm:element-hidden-existing"
	element := types.NewProperty(types.DataTypeDefXSDString)
	idShort := "HiddenElement"
	element.SetIDShort(&idShort)

	mock.ExpectBegin()
	expectSubmodelMutationLock(mock)
	mock.ExpectQuery(`SELECT "id" FROM "submodel".*FOR NO KEY UPDATE`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectQuery(`SELECT MAX\("position"\) FROM "submodel_element"`).
		WillReturnRows(sqlmock.NewRows([]string{"max"}).AddRow(-1))
	mock.ExpectQuery(`SELECT .*FROM "submodel_element"`).
		WillReturnRows(sqlmock.NewRows([]string{"idshort_path"}).AddRow("HiddenElement"))
	mock.ExpectQuery(`SELECT "id" FROM "submodel"`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectQuery(`SELECT .*"sme"\."id".*FROM "submodel_element" AS "sme".*"sme"\."idshort_path" =`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(7))
	mock.ExpectQuery(`SELECT .*"sme"\."id".*FROM "submodel_element" AS "sme".*FALSE`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()

	err = sut.AddSubmodelElement(contextWithRestrictedCreateSubmodel(t), submodelID, element)
	require.Error(t, err)
	require.Truef(t, common.IsErrDenied(err), "got %v", err)
	require.False(t, common.IsErrConflict(err))
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestAddSubmodelElementWithPathExistingUnauthorizedElementDoesNotReturnConflict(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() {
		_ = db.Close()
	}()

	sut := &SubmodelDatabase{db: db}
	element := types.NewProperty(types.DataTypeDefXSDString)
	idShort := "HiddenElement"
	element.SetIDShort(&idShort)

	mock.ExpectBegin()
	expectSubmodelMutationLock(mock)
	mock.ExpectQuery(`SELECT .*FROM \(SELECT .*FROM "submodel" AS "sm_lock".*FOR KEY SHARE.*\) AS "sm".*JOIN "submodel_element" AS "parent".*FOR UPDATE OF "parent"`).
		WithArgs("sm", "container").
		WillReturnRows(sqlmock.NewRows([]string{
			"submodel_id",
			"parent_id",
			"root_sme_id",
			"model_type",
			"child_depth",
		}).AddRow(42, 7, 7, types.ModelTypeSubmodelElementCollection, 2))
	mock.ExpectQuery(`WITH RECURSIVE visible_sme_path_ancestors.*`).
		WithArgs(42, "container", 42, 42, "container", false, 1).
		WillReturnRows(sqlmock.NewRows([]string{"visible"}).AddRow(7))
	mock.ExpectQuery(`WITH child_insert_state AS .*MAX.*FROM "submodel_element" AS "child".*"collision_path".*SELECT "next_position", "collision_path", CASE.*nextval.*first_node_id`).
		WithArgs(7, 42, 7, "HiddenElement", 1, "submodel_element", "id").
		WillReturnRows(sqlmock.NewRows([]string{"next_position", "collision_path", "first_node_id"}).AddRow(3, "container.HiddenElement", nil))
	mock.ExpectQuery(`SELECT "id" FROM "submodel"`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(42))
	mock.ExpectQuery(`SELECT "sme"\."id" FROM "submodel_element" AS "sme"`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(8))
	mock.ExpectQuery(`SELECT "sme"\."id" FROM "submodel_element" AS "sme".*FALSE`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()

	_, err = sut.AddSubmodelElementWithPath(contextWithRestrictedCreateSubmodel(t), "sm", "container", element)
	require.Error(t, err)
	require.Truef(t, common.IsErrDenied(err), "got %v", err)
	require.False(t, common.IsErrConflict(err))
	require.NoError(t, mock.ExpectationsWereMet())
}

func contextWithRestrictedCreateSubmodel(t *testing.T) context.Context {
	t.Helper()

	return auth.WithQueryFilter(contextWithABACDisabled(t), limitedCreateQueryFilterForRepositoryTests())
}

func limitedCreateQueryFilterForRepositoryTests() *auth.QueryFilter {
	denied := false
	expr := grammar.LogicalExpression{Boolean: &denied}
	return &auth.QueryFilter{
		Formula: &expr,
		FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{
			grammar.RightsEnumCREATE: expr,
		},
	}
}
