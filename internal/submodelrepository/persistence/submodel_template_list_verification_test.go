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
	"database/sql"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	submodelqueries "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/queries"
	"github.com/stretchr/testify/require"
)

const templateListViolationQuery = `SELECT "list"."idshort_path" FROM "submodel" AS "sm"`

func collectionWithNestedList() types.ISubmodelElement {
	collection := types.NewSubmodelElementCollection()
	collection.SetValue([]types.ISubmodelElement{types.NewSubmodelElementList(types.AASSubmodelElementsProperty)})
	return collection
}

func collectionWithSingleMemberList() types.ISubmodelElement {
	list := types.NewSubmodelElementList(types.AASSubmodelElementsProperty)
	list.SetValue([]types.ISubmodelElement{types.NewProperty(types.DataTypeDefXSDInt)})
	collection := types.NewSubmodelElementCollection()
	collection.SetValue([]types.ISubmodelElement{list})
	return collection
}

func beginTemplateListTestTx(t *testing.T) (*sql.Tx, sqlmock.Sqlmock) {
	t.Helper()
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	return tx, mock
}

func expectTemplateListViolation(mock sqlmock.Sqlmock, violatingListPath string) {
	mock.ExpectQuery(templateListViolationQuery).
		WillReturnRows(sqlmock.NewRows([]string{"idshort_path"}).AddRow(violatingListPath))
}

func expectNoTemplateListViolation(mock sqlmock.Sqlmock) {
	mock.ExpectQuery(templateListViolationQuery).
		WillReturnRows(sqlmock.NewRows([]string{"idshort_path"}))
}

func restrictedTemplateListContext(t *testing.T) context.Context {
	t.Helper()
	return auth.WithQueryFilter(contextWithABACDisabled(t), &auth.QueryFilter{})
}

func TestVerifyTemplateListsAppliesVerificationMode(t *testing.T) {
	scope := submodelqueries.TemplateListScope{SubtreePath: "Single"}

	t.Run("off does not query", func(t *testing.T) {
		tx, mock := beginTemplateListTestTx(t)
		sut := &SubmodelDatabase{verificationMode: gen.VerificationModeOff}

		require.NoError(t, sut.verifyTemplateListsTx(contextWithABACDisabled(t), tx, "sm-1", scope, "SMREPO-TEST-VERIFYAASD138"))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("permissive accepts a violation", func(t *testing.T) {
		tx, mock := beginTemplateListTestTx(t)
		expectTemplateListViolation(mock, "Single")
		sut := &SubmodelDatabase{verificationMode: gen.VerificationModePermissive}

		require.NoError(t, sut.verifyTemplateListsTx(contextWithABACDisabled(t), tx, "sm-1", scope, "SMREPO-TEST-VERIFYAASD138"))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("strict rejects a violation and names the list", func(t *testing.T) {
		tx, mock := beginTemplateListTestTx(t)
		expectTemplateListViolation(mock, "Single")
		sut := &SubmodelDatabase{verificationMode: gen.VerificationModeStrict}

		err := sut.verifyTemplateListsTx(contextWithABACDisabled(t), tx, "sm-1", scope, "SMREPO-TEST-VERIFYAASD138")
		require.True(t, common.IsErrBadRequest(err))
		require.ErrorContains(t, err, "SMREPO-TEST-VERIFYAASD138")
		require.ErrorContains(t, err, "Constraint AASd-138")
		require.ErrorContains(t, err, "'Single'")
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("strict hides the list from restricted callers", func(t *testing.T) {
		tx, mock := beginTemplateListTestTx(t)
		expectTemplateListViolation(mock, "Hidden")
		sut := &SubmodelDatabase{verificationMode: gen.VerificationModeStrict}

		err := sut.verifyTemplateListsTx(restrictedTemplateListContext(t), tx, "sm-1", scope, "SMREPO-TEST-VERIFYAASD138")
		require.ErrorContains(t, err, "Constraint AASd-138")
		require.NotContains(t, err.Error(), "Hidden")
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("strict accepts lists with one member", func(t *testing.T) {
		tx, mock := beginTemplateListTestTx(t)
		expectNoTemplateListViolation(mock)
		sut := &SubmodelDatabase{verificationMode: gen.VerificationModeStrict}

		require.NoError(t, sut.verifyTemplateListsTx(contextWithABACDisabled(t), tx, "sm-1", scope, "SMREPO-TEST-VERIFYAASD138"))
		require.NoError(t, mock.ExpectationsWereMet())
	})

	t.Run("an empty scope does not query", func(t *testing.T) {
		tx, mock := beginTemplateListTestTx(t)
		sut := &SubmodelDatabase{verificationMode: gen.VerificationModeStrict}

		require.NoError(t, sut.verifyTemplateListsTx(contextWithABACDisabled(t), tx, "sm-1", submodelqueries.TemplateListScope{}, "SMREPO-TEST-VERIFYAASD138"))
		require.NoError(t, mock.ExpectationsWereMet())
	})
}

func TestTemplateListScopesSelectOnlyListsWhoseMemberCountCanChange(t *testing.T) {
	property := types.NewProperty(types.DataTypeDefXSDInt)
	testCases := []struct {
		name     string
		scope    submodelqueries.TemplateListScope
		expected submodelqueries.TemplateListScope
	}{
		{name: "created list member", scope: writtenTemplateListScope("Group.Readings[3]", property, true), expected: submodelqueries.TemplateListScope{ListPath: "Group.Readings"}},
		{name: "created element without lists", scope: writtenTemplateListScope("Group.Temperature", property, true)},
		{name: "created collection with a list", scope: writtenTemplateListScope("Group", collectionWithNestedList(), true), expected: submodelqueries.TemplateListScope{SubtreePath: "Group"}},
		{name: "created collection with a single-member list", scope: writtenTemplateListScope("Group", collectionWithSingleMemberList(), true)},
		{name: "created list in a list", scope: writtenTemplateListScope("Outer[0]", types.NewSubmodelElementList(types.AASSubmodelElementsProperty), true), expected: submodelqueries.TemplateListScope{SubtreePath: "Outer[0]", ListPath: "Outer"}},
		{name: "replaced list member", scope: writtenTemplateListScope("Group.Readings[3]", property, false)},
		{name: "replaced collection with a list", scope: writtenTemplateListScope("Readings[0]", collectionWithNestedList(), false), expected: submodelqueries.TemplateListScope{SubtreePath: "Readings[0]"}},
		{name: "removed list member", scope: removedTemplateListScope("Readings[0]"), expected: submodelqueries.TemplateListScope{ListPath: "Readings", EmptyOnly: true}},
		{name: "removed element", scope: removedTemplateListScope("Group.Temperature"), expected: submodelqueries.TemplateListScope{EmptyOnly: true}},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			require.Equal(t, testCase.expected, testCase.scope)
		})
	}
}

func TestLockSubmodelForTemplateKindChangeReportsKindTransition(t *testing.T) {
	templateKind := types.ModellingKindTemplate
	instanceKind := types.ModellingKindInstance
	testCases := []struct {
		name             string
		verificationMode gen.VerificationMode
		patchKind        *types.ModellingKind
		persistedKind    any
		expectLock       bool
		expectTransition bool
	}{
		{name: "instance to template", verificationMode: gen.VerificationModeStrict, patchKind: &templateKind, persistedKind: int64(instanceKind), expectLock: true, expectTransition: true},
		{name: "unset to template", verificationMode: gen.VerificationModePermissive, patchKind: &templateKind, persistedKind: nil, expectLock: true, expectTransition: true},
		{name: "template stays template", verificationMode: gen.VerificationModeStrict, patchKind: &templateKind, persistedKind: int64(templateKind), expectLock: true},
		{name: "patch to instance", verificationMode: gen.VerificationModeStrict, patchKind: &instanceKind},
		{name: "verification off", verificationMode: gen.VerificationModeOff, patchKind: &templateKind},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			tx, mock := beginTemplateListTestTx(t)
			if testCase.expectLock {
				mock.ExpectQuery(`SELECT "kind" FROM "submodel" .*FOR NO KEY UPDATE`).
					WithArgs("sm-1").
					WillReturnRows(sqlmock.NewRows([]string{"kind"}).AddRow(testCase.persistedKind))
			}
			if testCase.expectTransition {
				mock.ExpectQuery(`SELECT "id" FROM "submodel" .*FOR UPDATE`).
					WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
			}
			submodel := types.NewSubmodel("sm-1")
			submodel.SetKind(testCase.patchKind)
			sut := &SubmodelDatabase{verificationMode: testCase.verificationMode}

			becomesTemplate, err := sut.lockSubmodelForTemplateKindChangeTx(contextWithABACDisabled(t), tx, "sm-1", submodel)
			require.NoError(t, err)
			require.Equal(t, testCase.expectTransition, becomesTemplate)
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestTemplatePromotionAuthorizesUpdatedMetadataBeforeReadingElements(t *testing.T) {
	tx, mock := beginTemplateListTestTx(t)
	const submodelID = "sm-1"
	const resolveID = `SELECT "id" FROM "submodel" WHERE .* = \$1`
	const checkVisibility = `SELECT "id" FROM "submodel" WHERE .*'sm-1'.* LIMIT 1`

	mock.ExpectQuery(resolveID).WithArgs(submodelID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectQuery(checkVisibility).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectQuery(`SELECT "kind" FROM "submodel" .*FOR NO KEY UPDATE`).WithArgs(submodelID).
		WillReturnRows(sqlmock.NewRows([]string{"kind"}).AddRow(types.ModellingKindInstance))
	mock.ExpectQuery(resolveID + `.*FOR UPDATE`).WithArgs(submodelID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectQuery(resolveID).WithArgs(submodelID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectExec(`UPDATE "submodel"`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`INSERT INTO "submodel_payload"`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`DELETE FROM "submodel_supplemental_semantic_id_reference"`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec(`DELETE FROM "submodel_semantic_id_reference"`).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery(resolveID).WithArgs(submodelID).
		WillReturnRows(sqlmock.NewRows([]string{"id"}).AddRow(1))
	mock.ExpectQuery(checkVisibility).WillReturnRows(sqlmock.NewRows([]string{"id"}))
	mock.ExpectRollback()

	submodel := types.NewSubmodel(submodelID)
	submodel.SetKind(new(types.ModellingKindTemplate))
	sut := &SubmodelDatabase{verificationMode: gen.VerificationModeStrict}
	err := sut.patchSubmodelMetadataInTransactionValidated(contextWithUpdateFormula(t, true), submodelID, tx, submodel)
	require.True(t, common.IsErrDenied(err), "got %v", err)
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestBuildTemplateListCardinalityViolationSQLEscapesSubtreePaths(t *testing.T) {
	query, args, err := submodelqueries.BuildTemplateListCardinalityViolationSQL("sm-1", submodelqueries.TemplateListScope{
		SubtreePath: "My_List%",
		ListPath:    "Outer",
	})
	require.NoError(t, err)

	require.Contains(t, query, `(SELECT COUNT(*) FROM (SELECT 1 FROM "submodel_element" AS "member" WHERE ("member"."parent_sme_id" = "list"."id") LIMIT `)
	require.Contains(t, query, `) != `)
	require.NotContains(t, query, "GROUP BY")
	require.Contains(t, query, `OR ("list"."idshort_path" = `)
	require.Contains(t, args, "My_List%")
	require.Contains(t, args, "My!_List!%")
	require.Contains(t, args, "Outer")
}

func TestBuildTemplateListCardinalityViolationSQLForRemovalReportsOnlyEmptyLists(t *testing.T) {
	query, args, err := submodelqueries.BuildTemplateListCardinalityViolationSQL("sm-1", removedTemplateListScope("Readings[0]"))
	require.NoError(t, err)

	require.Contains(t, query, `"first_members")) = `)
	require.NotContains(t, query, `) != `)
	require.Contains(t, args, "Readings")
}

func TestTemplatePromotionStopsAfterFindingAnInvalidStoredList(t *testing.T) {
	tx, mock := beginTemplateListTestTx(t)
	mock.ExpectQuery(templateListViolationQuery).
		WithArgs("sm-1", int(types.ModellingKindTemplate), int(types.ModelTypeSubmodelElementList), 2, 1, 1).
		WillReturnRows(sqlmock.NewRows([]string{"idshort_path"}).AddRow("Nested.HiddenList"))
	sut := &SubmodelDatabase{verificationMode: gen.VerificationModeStrict}

	err := sut.verifyTemplateListsTx(contextWithABACDisabled(t), tx, "sm-1", submodelqueries.TemplateListScope{AllLists: true}, "SMREPO-TEST-VERIFYAASD138")
	require.True(t, common.IsErrBadRequest(err))
	require.ErrorContains(t, err, "AASd-138")
	require.NotContains(t, err.Error(), "HiddenList")
	require.NoError(t, mock.ExpectationsWereMet())
}
