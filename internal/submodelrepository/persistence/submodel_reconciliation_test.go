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
// Author: Jannik Fried (Fraunhofer IESE)

package persistence

import (
	"encoding/json"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	sqlmock "github.com/DATA-DOG/go-sqlmock"
	"github.com/eclipse-aascw/aas-core3.2-golang/jsonization"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	submodelelements "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/submodelElements"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"
)

func TestSubmodelReconciliationQueryHasConstantSingleStatementShape(t *testing.T) {
	oldSubmodel := readReconciliationFixture(t, "../integration_tests/bodies/post/postSubmodel.json")
	newSubmodel := readReconciliationFixture(t, "../integration_tests/bodies/put/putSubmodelUpdate.json")
	sut := &SubmodelDatabase{}
	plan, err := sut.buildSubmodelReconciliationPlan(oldSubmodel, newSubmodel, nil)
	require.NoError(t, err)
	require.True(t, plan.hasLiveMutation())

	planJSON, err := plan.marshal()
	require.NoError(t, err)
	query, args, err := newReconciliationQueryBuilder().build(planJSON, newSubmodel.ID())
	require.NoError(t, err)
	require.NotContains(t, strings.TrimSuffix(query, ";"), ";")
	require.Contains(t, query, "WITH reconciliation_plan")
	require.Contains(t, query, "jsonb_to_recordset")
	require.Contains(t, query, "updated_element_rows AS (UPDATE")
	require.Contains(t, query, "inserted_element_rows AS (INSERT")
	require.Contains(t, query, "deleted_element_rows AS (DELETE")
	require.Len(t, args, 2)
}

func TestReconciliationDeleteTargetsUseEqualityLookups(t *testing.T) {
	query, _, err := newReconciliationQueryBuilder().build([]byte(`{}`), "sm")
	require.NoError(t, err)

	deleteTargets := regexp.MustCompile(`delete_element_targets AS \((.*?)\), changed_file_rows AS`).FindStringSubmatch(query)
	require.Len(t, deleteTargets, 2)
	require.Contains(t, deleteTargets[1], `("sme"."idshort_path" = "d"."path")`)
	require.NotContains(t, deleteTargets[1], "left(")
	require.NotContains(t, deleteTargets[1], " OR ")
}

func TestReconciliationManagedFileTransferRunsAfterReferenceDelete(t *testing.T) {
	query, _, err := newReconciliationQueryBuilder().build([]byte(`{}`), "sm")
	require.NoError(t, err)

	transferInsert := regexp.MustCompile(`inserted_managed_file_transfers AS \((INSERT .*?)\) SELECT \(SELECT COUNT`).FindStringSubmatch(query)
	require.Len(t, transferInsert, 2)
	require.Contains(t, transferInsert[1], `(SELECT COUNT(*) FROM "deleted_file_references")`)
	require.NotContains(t, transferInsert[1], "ON CONFLICT")
	require.NotContains(t, transferInsert[1], "JOIN")
	require.NotContains(t, query, "gen_random_uuid")
}

// The CTEs read from jsonb_to_recordset are estimated at one or two rows, so a
// join between them is planned as a nested loop that grows quadratically with
// the number of Files. The managed file CTEs use hashed IN subplans and a
// one-row jsonb map instead, and claims find the owner through the unique
// path token instead of searching file values of all Submodels.
func TestReconciliationManagedFileCTEsAvoidJoinsBetweenCTEs(t *testing.T) {
	query, _, err := newReconciliationQueryBuilder().build([]byte(`{}`), "sm")
	require.NoError(t, err)

	claims := regexp.MustCompile(`managed_file_claims AS \((.*?)\), managed_file_moves AS`).FindStringSubmatch(query)
	require.Len(t, claims, 2)
	require.Contains(t, claims[1], `INNER JOIN "file_binary_reference" AS "reference" ON ("reference"."path_token" = split_part("request"."value", '/', 4))`)
	require.NotRegexp(t, `JOIN "(managed_file|owned)_`, claims[1])

	fileUpsert := regexp.MustCompile(`upserted_file_element AS \((.*?)\), upserted_range_element AS`).FindStringSubmatch(query)
	require.Len(t, fileUpsert, 2)
	require.NotContains(t, fileUpsert[1], "managed_file_transfers")
	require.Equal(t, 1, strings.Count(fileUpsert[1], "JOIN"))
	require.Contains(t, fileUpsert[1], `LEFT JOIN "file_element" AS "existing"`)
}

func TestExecuteSubmodelReconciliationUsesOneQueryRowStatement(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	plan := submodelReconciliationPlan{
		Updates: []submodelelements.ReconciliationElementRow{{Path: "Property"}},
	}
	mock.ExpectQuery(regexp.QuoteMeta("WITH reconciliation_plan")).
		WillReturnRows(sqlmock.NewRows([]string{"updated_count", "inserted_count", "deleted_count"}).AddRow(1, 0, 0))

	result, err := executeSubmodelReconciliationStatement(t.Context(), tx, "sm", plan)
	require.NoError(t, err)
	require.Equal(t, 1, result.UpdatedElements)
	mock.ExpectRollback()
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestReconciliationPlanMatchesNamedChildrenAndListsPositionally(t *testing.T) {
	oldNamed := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"A","modelType":"Property","valueType":"xs:string","value":"a"},{"idShort":"B","modelType":"Property","valueType":"xs:string","value":"b"}]}`)
	newNamed := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"B","modelType":"Property","valueType":"xs:string","value":"b"},{"idShort":"A","modelType":"Property","valueType":"xs:string","value":"a"}]}`)
	plan := buildReconciliationPlanForTest(t, oldNamed, newNamed)
	require.Len(t, plan.Updates, 2)
	require.Empty(t, plan.Inserts)
	require.Empty(t, plan.Deletes)
	for _, row := range plan.Updates {
		require.True(t, row.Changes.Core)
		require.False(t, row.Changes.TypeData)
	}

	oldList := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"L","modelType":"SubmodelElementList","typeValueListElement":"Property","value":[{"modelType":"Property","valueType":"xs:string","value":"a"},{"modelType":"Property","valueType":"xs:string","value":"b"}]}]}`)
	newList := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"L","modelType":"SubmodelElementList","typeValueListElement":"Property","value":[{"modelType":"Property","valueType":"xs:string","value":"b"},{"modelType":"Property","valueType":"xs:string","value":"a"}]}]}`)
	plan = buildReconciliationPlanForTest(t, oldList, newList)
	require.Len(t, plan.Updates, 2)
	require.Empty(t, plan.Inserts)
	require.Empty(t, plan.Deletes)
	require.Equal(t, "L[0]", plan.Updates[0].Path)
	require.Equal(t, "L[1]", plan.Updates[1].Path)
}

func TestReconciliationPlanRejectsDuplicateElementPaths(t *testing.T) {
	testCases := []struct {
		name     string
		previous string
		target   string
	}{
		{
			name:     "duplicate existing root path",
			previous: `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"old"}]}`,
			target:   `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"first"},{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"second"}]}`,
		},
		{
			name:     "duplicate new nested path",
			previous: `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"Group","modelType":"SubmodelElementCollection","value":[]}]}`,
			target:   `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"Group","modelType":"SubmodelElementCollection","value":[{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"first"},{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"second"}]}]}`,
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			previous := readReconciliationJSON(t, testCase.previous)
			target := readReconciliationJSON(t, testCase.target)

			_, err := (&SubmodelDatabase{}).buildSubmodelReconciliationPlan(previous, target, nil)

			require.Error(t, err)
			require.Truef(t, common.IsErrConflict(err), "got %v", err)
			require.Contains(t, err.Error(), "SMREPO-RECON-DUPLICATEPATH")
		})
	}
}

func TestReconcileSubmodelElementRowsRejectsDuplicateSiblingPositions(t *testing.T) {
	rows := []submodelelements.ReconciliationElementRow{
		{Path: "Group.A", ParentPath: "Group", Position: 0},
		{Path: "Group.B", ParentPath: "Group", Position: 0},
	}

	_, err := reconcileSubmodelElementRows(nil, rows)

	require.Error(t, err)
	require.Truef(t, common.IsErrConflict(err), "got %v", err)
	require.Contains(t, err.Error(), "SMREPO-RECON-DUPLICATEPOSITION")
	_, err = reconcileSubmodelElementRows(nil, []submodelelements.ReconciliationElementRow{
		{Path: "First.A", ParentPath: "First", Position: 0},
		{Path: "Second.B", ParentPath: "Second", Position: 0},
	})
	require.NoError(t, err)
}

func TestReconciliationPlanDeletesOmittedSubtreeAndCompactsSiblingPosition(t *testing.T) {
	previous := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"Group","modelType":"SubmodelElementCollection","value":[{"idShort":"Removed","modelType":"SubmodelElementCollection","value":[{"idShort":"Descendant","modelType":"Property","valueType":"xs:string","value":"delete"}]},{"idShort":"Keep","modelType":"Property","valueType":"xs:string","value":"same"}]}]}`)
	target := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"Group","modelType":"SubmodelElementCollection","value":[{"idShort":"Keep","modelType":"Property","valueType":"xs:string","value":"same"}]}]}`)

	plan := buildReconciliationPlanForTest(t, previous, target)

	require.Equal(t, []string{"Group.Removed", "Group.Removed.Descendant"}, plan.Deletes)
	require.Equal(t, 2, plan.ExpectedDeletedElements)
	require.Len(t, plan.Updates, 1)
	require.Equal(t, "Group.Keep", plan.Updates[0].Path)
	require.Equal(t, 0, plan.Updates[0].Position)
	require.True(t, plan.Updates[0].Changes.Core)
	require.Empty(t, plan.Inserts)
}

func TestReconciliationPlanCountsSubtreeOfTypeChangedElement(t *testing.T) {
	previous := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"Group","modelType":"SubmodelElementCollection","value":[{"idShort":"Child","modelType":"Property","valueType":"xs:string","value":"delete"}]}]}`)
	target := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"Group","modelType":"Property","valueType":"xs:string","value":"new"}]}`)

	plan := buildReconciliationPlanForTest(t, previous, target)

	require.Equal(t, []string{"Group", "Group.Child"}, plan.Deletes)
	require.Equal(t, 2, plan.ExpectedDeletedElements)
	require.Len(t, plan.Inserts, 1)
}

func TestReconcileSubmodelElementRowsClearsLargeContainer(t *testing.T) {
	const childCount = 20000
	plan, err := reconcileSubmodelElementRows(largeContainerChildRows(childCount), nil)

	require.NoError(t, err)
	require.Len(t, plan.Deletes, childCount)
	require.Equal(t, childCount, plan.ExpectedDeletedElements)
}

func BenchmarkReconcileSubmodelElementRowsClearsLargeContainer(b *testing.B) {
	rows := largeContainerChildRows(20000)
	for b.Loop() {
		if _, err := reconcileSubmodelElementRows(rows, nil); err != nil {
			b.Fatal(err)
		}
	}
}

func largeContainerChildRows(count int) []submodelelements.ReconciliationElementRow {
	rows := make([]submodelelements.ReconciliationElementRow, 0, count)
	for index := range count {
		rows = append(rows, submodelelements.ReconciliationElementRow{
			Path:       "Items.Child" + strconv.Itoa(index),
			ParentPath: "Items",
			RootPath:   "Items",
			Position:   index,
		})
	}
	return rows
}

func TestReconciliationPlanCompactsAllSubmodelReferencePositions(t *testing.T) {
	previous := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","semanticId":{"type":"ModelReference","keys":[{"type":"Submodel","value":"root"},{"type":"Property","value":"semantic-survivor"}]},"supplementalSemanticIds":[{"type":"ExternalReference","keys":[{"type":"GlobalReference","value":"removed-reference"}]},{"type":"ExternalReference","keys":[{"type":"GlobalReference","value":"supplemental-survivor"},{"type":"FragmentReference","value":"supplemental-fragment"}]}],"submodelElements":[{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"same","semanticId":{"type":"ModelReference","keys":[{"type":"Submodel","value":"root"},{"type":"Property","value":"element-semantic-survivor"}]},"supplementalSemanticIds":[{"type":"ExternalReference","keys":[{"type":"GlobalReference","value":"element-removed-reference"}]},{"type":"ExternalReference","keys":[{"type":"GlobalReference","value":"element-supplemental-survivor"},{"type":"FragmentReference","value":"element-supplemental-fragment"}]}]}]}`)
	target := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","semanticId":{"type":"ModelReference","keys":[{"type":"Property","value":"semantic-survivor"}]},"supplementalSemanticIds":[{"type":"ExternalReference","keys":[{"type":"FragmentReference","value":"supplemental-fragment"}]}],"submodelElements":[{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"same","semanticId":{"type":"ModelReference","keys":[{"type":"Property","value":"element-semantic-survivor"}]},"supplementalSemanticIds":[{"type":"ExternalReference","keys":[{"type":"FragmentReference","value":"element-supplemental-fragment"}]}]}]}`)

	plan := buildReconciliationPlanForTest(t, previous, target)

	require.True(t, plan.Metadata.SemanticIDChanged)
	require.Equal(t, 0, plan.Metadata.SemanticID.Keys[0].Position)
	require.Equal(t, "semantic-survivor", plan.Metadata.SemanticID.Keys[0].Value)
	require.True(t, plan.Metadata.SupplementalChanged)
	require.Len(t, plan.Metadata.SupplementalRefs, 1)
	require.Equal(t, 0, plan.Metadata.SupplementalRefs[0].Position)
	require.Equal(t, 0, plan.Metadata.SupplementalRefs[0].Keys[0].Position)
	require.Equal(t, "supplemental-fragment", plan.Metadata.SupplementalRefs[0].Keys[0].Value)
	require.Len(t, plan.Updates, 1)
	require.Equal(t, 0, plan.Updates[0].SemanticID.Keys[0].Position)
	require.Equal(t, "element-semantic-survivor", plan.Updates[0].SemanticID.Keys[0].Value)
	require.Len(t, plan.Updates[0].SupplementalSemanticIDs, 1)
	require.Equal(t, 0, plan.Updates[0].SupplementalSemanticIDs[0].Position)
	require.Equal(t, 0, plan.Updates[0].SupplementalSemanticIDs[0].Keys[0].Position)
	require.Equal(t, "element-supplemental-fragment", plan.Updates[0].SupplementalSemanticIDs[0].Keys[0].Value)
}

func TestSubmodelReconciliationMapsDeferredUniqueViolationToConflict(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	mock.ExpectBegin()
	tx, err := db.Begin()
	require.NoError(t, err)
	plan := submodelReconciliationPlan{
		Inserts: []submodelelements.ReconciliationElementRow{{Path: "P"}},
	}
	mock.ExpectExec(regexp.QuoteMeta("SET CONSTRAINTS uq_sibling_idshort, uq_sibling_pos DEFERRED")).
		WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectQuery(regexp.QuoteMeta("WITH reconciliation_plan")).
		WillReturnRows(sqlmock.NewRows([]string{"updated_count", "inserted_count", "deleted_count"}).AddRow(0, 1, 0))
	mock.ExpectExec(regexp.QuoteMeta("SET CONSTRAINTS uq_sibling_idshort, uq_sibling_pos IMMEDIATE")).
		WillReturnError(&pgconn.PgError{Code: "23505"})

	err = (&SubmodelDatabase{}).executeSubmodelReconciliationTx(t.Context(), tx, "sm", plan)

	require.Error(t, err)
	require.Truef(t, common.IsErrConflict(err), "got %v", err)
	mock.ExpectRollback()
	require.NoError(t, tx.Rollback())
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestReconciliationPlanOnlyMarksChangedPersistenceSection(t *testing.T) {
	oldSubmodel := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"old"}]}`)
	newSubmodel := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"new"}]}`)
	plan := buildReconciliationPlanForTest(t, oldSubmodel, newSubmodel)
	require.Len(t, plan.Updates, 1)
	changes := plan.Updates[0].Changes
	require.True(t, changes.TypeData)
	require.False(t, changes.Core)
	require.False(t, changes.Payload)
	require.False(t, changes.SemanticID)
	require.False(t, changes.SupplementalID)
	require.False(t, changes.LanguageValues)
	require.False(t, changes.ValueID)
}

func TestReconciliationPlanDetectsIdenticalSubmodelsAsNoOp(t *testing.T) {
	payload := `{"id":"sm","idShort":"same","modelType":"Submodel","submodelElements":[{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"same"}]}`
	previous := readReconciliationJSON(t, payload)
	target := readReconciliationJSON(t, payload)

	plan := buildReconciliationPlanForTest(t, previous, target)
	require.False(t, plan.hasLiveMutation())
	require.Empty(t, plan.Updates)
	require.Empty(t, plan.Inserts)
	require.Empty(t, plan.Deletes)
}

func TestReconciliationMetadataPreservesIDShortPresence(t *testing.T) {
	for _, testCase := range []struct {
		name     string
		previous *string
		target   *string
		changed  bool
	}{
		{name: "absent unchanged"},
		{name: "empty unchanged", previous: new(""), target: new("")},
		{name: "populated unchanged", previous: new("Name"), target: new("Name")},
		{name: "absent to empty", target: new(""), changed: true},
		{name: "empty to absent", previous: new(""), changed: true},
		{name: "absent to populated", target: new("Name"), changed: true},
		{name: "populated to absent", previous: new("Name"), changed: true},
		{name: "populated to empty", previous: new("Name"), target: new(""), changed: true},
		{name: "populated changed", previous: new("Name"), target: new("Other"), changed: true},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			previous := types.NewSubmodel("sm")
			previous.SetIDShort(testCase.previous)
			target := types.NewSubmodel("sm")
			target.SetIDShort(testCase.target)

			metadata, err := buildSubmodelReconciliationMetadata(previous, target)
			require.NoError(t, err)
			require.Equal(t, testCase.changed, metadata.CoreChanged)
			require.Equal(t, testCase.target, metadata.IDShort)
		})
	}
}

func TestReconciliationPlanDetectsMetadataOnlyChange(t *testing.T) {
	previous := readReconciliationJSON(t, `{"id":"sm","idShort":"old","modelType":"Submodel","submodelElements":[{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"same"}]}`)
	target := readReconciliationJSON(t, `{"id":"sm","idShort":"new","modelType":"Submodel","submodelElements":[{"idShort":"P","modelType":"Property","valueType":"xs:string","value":"same"}]}`)

	plan := buildReconciliationPlanForTest(t, previous, target)
	require.True(t, plan.Metadata.CoreChanged)
	require.False(t, plan.Metadata.PayloadChanged)
	require.False(t, plan.Metadata.SemanticIDChanged)
	require.False(t, plan.Metadata.SupplementalChanged)
	require.Empty(t, plan.Updates)
	require.Empty(t, plan.Inserts)
	require.Empty(t, plan.Deletes)
}

func TestReconciliationPlanOnlyUpdatesChangedNestedElement(t *testing.T) {
	previous := readReconciliationJSON(t, `{"id":"sm","category":"old","modelType":"Submodel","submodelElements":[{"idShort":"Group","modelType":"SubmodelElementCollection","value":[{"idShort":"P0","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P1","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P2","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P3","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P4","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P5","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P6","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P7","modelType":"Property","valueType":"xs:string","value":"old"},{"idShort":"P8","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P9","modelType":"Property","valueType":"xs:string","value":"same"}]}]}`)
	target := readReconciliationJSON(t, `{"id":"sm","category":"new","modelType":"Submodel","submodelElements":[{"idShort":"Group","modelType":"SubmodelElementCollection","value":[{"idShort":"P0","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P1","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P2","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P3","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P4","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P5","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P6","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P7","modelType":"Property","valueType":"xs:string","value":"new"},{"idShort":"P8","modelType":"Property","valueType":"xs:string","value":"same"},{"idShort":"P9","modelType":"Property","valueType":"xs:string","value":"same"}]}]}`)

	plan := buildReconciliationPlanForTest(t, previous, target)
	require.True(t, plan.Metadata.CoreChanged)
	require.Len(t, plan.Updates, 1)
	require.Equal(t, "Group.P7", plan.Updates[0].Path)
	require.True(t, plan.Updates[0].Changes.TypeData)
	require.Empty(t, plan.Inserts)
	require.Empty(t, plan.Deletes)
}

func TestReconciliationPlanDetectsDateTimeLexicalChanges(t *testing.T) {
	submitted := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"lastUpdate","modelType":"Property","valueType":"xs:dateTime","value":"2026-08-07T11:16:26.125183291Z"}]}`)
	persisted := readReconciliationJSON(t, `{"id":"sm","modelType":"Submodel","submodelElements":[{"idShort":"lastUpdate","modelType":"Property","valueType":"xs:dateTime","value":"2026-08-07T11:16:26.125183+00:00"}]}`)

	plan := buildReconciliationPlanForTest(t, persisted, submitted)
	require.Len(t, plan.Updates, 1)
	require.True(t, plan.Updates[0].Changes.TypeData)
	require.False(t, buildReconciliationPlanForTest(t, submitted, submitted).hasLiveMutation())
}

func TestReconciliationQueryParameterCountIsConstantAtScale(t *testing.T) {
	oldSubmodel := types.NewSubmodel("scale")
	newSubmodel := types.NewSubmodel("scale")
	oldElements := make([]types.ISubmodelElement, 2500)
	newElements := make([]types.ISubmodelElement, 2500)
	for index := range oldElements {
		idShort := "P" + strconv.Itoa(index)
		oldValue := "value"
		newValue := oldValue
		if index == len(oldElements)-1 {
			newValue = "changed"
		}
		oldProperty := types.NewProperty(types.DataTypeDefXSDString)
		oldProperty.SetIDShort(&idShort)
		oldProperty.SetValue(&oldValue)
		newProperty := types.NewProperty(types.DataTypeDefXSDString)
		newProperty.SetIDShort(&idShort)
		newProperty.SetValue(&newValue)
		oldElements[index] = oldProperty
		newElements[index] = newProperty
	}
	oldSubmodel.SetSubmodelElements(oldElements)
	newSubmodel.SetSubmodelElements(newElements)
	plan := buildReconciliationPlanForTest(t, oldSubmodel, newSubmodel)
	require.Len(t, plan.Updates, 1)
	planJSON, err := plan.marshal()
	require.NoError(t, err)
	_, args, err := newReconciliationQueryBuilder().build(planJSON, "scale")
	require.NoError(t, err)
	require.Len(t, args, 2)
}

func TestContextWithoutFragmentFiltersPreservesUpdateFormula(t *testing.T) {
	allowed := true
	formula := grammar.LogicalExpression{Boolean: &allowed}
	original := &auth.QueryFilter{
		Formula: &formula,
		Filters: auth.FragmentFilters{
			grammar.FragmentStringPattern("$sm#idShort"): {},
		},
	}
	ctx, err := auth.ContextWithoutFragmentFilters(auth.WithQueryFilter(t.Context(), original))
	require.NoError(t, err)
	filtered := auth.GetQueryFilter(ctx)
	require.NotNil(t, filtered)
	require.Equal(t, original.Formula, filtered.Formula)
	require.Nil(t, filtered.Filters)
	require.NotNil(t, original.Filters)
}

func buildReconciliationPlanForTest(t *testing.T, oldSubmodel types.ISubmodel, newSubmodel types.ISubmodel) submodelReconciliationPlan {
	t.Helper()
	plan, err := (&SubmodelDatabase{}).buildSubmodelReconciliationPlan(oldSubmodel, newSubmodel, nil)
	require.NoError(t, err)
	return plan
}

func readReconciliationJSON(t *testing.T, payload string) types.ISubmodel {
	t.Helper()
	var jsonable map[string]any
	require.NoError(t, json.Unmarshal([]byte(payload), &jsonable))
	submodel, err := jsonization.SubmodelFromJsonable(jsonable)
	require.NoError(t, err)
	return submodel
}

func readReconciliationFixture(t *testing.T, path string) types.ISubmodel {
	t.Helper()
	// #nosec G304 -- paths are repository-owned test fixtures selected by the test.
	payload, err := os.ReadFile(path)
	require.NoError(t, err)
	var jsonable map[string]any
	require.NoError(t, json.Unmarshal(payload, &jsonable))
	submodel, err := jsonization.SubmodelFromJsonable(jsonable)
	require.NoError(t, err)
	return submodel
}
