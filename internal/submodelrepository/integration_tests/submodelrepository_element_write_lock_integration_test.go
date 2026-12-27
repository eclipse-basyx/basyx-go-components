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

package main

import (
	"database/sql"
	"net/http"
	"testing"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

type elementWriteResult struct {
	status int
	body   []byte
}

// A Submodel PUT is stopped between reading the Submodel and writing the
// differences. An element write that commits in this window would survive the
// replacement, so every element write has to wait for the PUT.
func TestElementWritesWaitForOverlappingSubmodelPut(t *testing.T) {
	writes := []struct {
		name     string
		method   string
		path     string
		payload  any
		expected int
	}{
		{"PutProperty", http.MethodPut, "/PropX", reconciliationTestProperty("PropX", "9"), http.StatusNoContent},
		{"PutNewProperty", http.MethodPut, "/Added", reconciliationTestProperty("Added", "9"), http.StatusCreated},
		{"PutNestedProperty", http.MethodPut, "/Group.Child", reconciliationTestProperty("Child", "9"), http.StatusNoContent},
		{"PutCollection", http.MethodPut, "/Group", reconciliationTestCollection("Group", reconciliationTestProperty("Child", "9")), http.StatusNoContent},
		{"PatchProperty", http.MethodPatch, "/PropX", reconciliationTestProperty("PropX", "9"), http.StatusNoContent},
		{"PatchPropertyValue", http.MethodPatch, "/PropX/$value", "9", http.StatusNoContent},
		{"PatchPropertyMetadata", http.MethodPatch, "/PropX/$metadata", map[string]any{"modelType": "Property", "category": "PARAMETER"}, http.StatusNoContent},
		{"PostProperty", http.MethodPost, "", reconciliationTestProperty("Added", "9"), http.StatusCreated},
		{"PostNestedProperty", http.MethodPost, "/Group", reconciliationTestProperty("Added", "9"), http.StatusCreated},
		{"DeleteProperty", http.MethodDelete, "/PropX", nil, http.StatusNoContent},
		{"DeleteAttachment", http.MethodDelete, "/Document/attachment", nil, http.StatusOK},
	}
	for _, baseURL := range propertyPatchEndpoints() {
		for _, write := range writes {
			t.Run(baseURL+"/"+write.name, func(t *testing.T) {
				fixture := newElementReconciliationFixture(t, "element-write-lock", elementWriteLockElements("1")...)
				endpoint := baseURL + "/submodels/" + common.EncodeString(fixture.submodelID)
				release := lockPropertyRow(t, fixture, "PropY")

				submodelPut := sendInBackground(http.MethodPut, endpoint, reconciliationTestSubmodel(fixture.submodelID, "Before", elementWriteLockElements("2")...))
				testenv.WaitForLockWaiters(t, fixture.db, 1)
				elementWrite := sendInBackground(write.method, endpoint+"/submodel-elements"+write.path, write.payload)
				testenv.WaitForLockWaiters(t, fixture.db, 2)
				release()

				requireWriteStatus(t, submodelPut, http.StatusNoContent)
				requireWriteStatus(t, elementWrite, write.expected)
				require.Equal(t, "2", fixture.element("PropY")["value"])
			})
		}
	}
}

func TestPutSubmodelElementRecreatesConcurrentlyDeletedElement(t *testing.T) {
	fixture := newElementReconciliationFixture(t, "element-put-delete", reconciliationTestProperty("PropX", "1"))
	endpoint := fixture.elementEndpoint("PropX")
	release := lockPropertyRow(t, fixture, "PropX")

	elementDelete := sendInBackground(http.MethodDelete, endpoint, nil)
	testenv.WaitForLockWaiters(t, fixture.db, 1)
	elementPut := sendInBackground(http.MethodPut, endpoint, reconciliationTestProperty("PropX", "2"))
	testenv.WaitForLockWaiters(t, fixture.db, 2)
	release()

	requireWriteStatus(t, elementDelete, http.StatusNoContent)
	requireWriteStatus(t, elementPut, http.StatusCreated)
	require.Equal(t, "2", fixture.element("PropX")["value"])
}

func TestConcurrentPutsOfNewSubmodelElementCreateAndReplace(t *testing.T) {
	fixture := newElementReconciliationFixture(t, "element-put-put", reconciliationTestCollection("Group"))
	for _, path := range []string{"PropX", "Group.PropX"} {
		t.Run(path, func(t *testing.T) {
			endpoint := fixture.elementEndpoint(path)
			release := lockSubmodelRow(t, fixture)

			first := sendInBackground(http.MethodPut, endpoint, reconciliationTestProperty("PropX", "1"))
			second := sendInBackground(http.MethodPut, endpoint, reconciliationTestProperty("PropX", "1"))
			testenv.WaitForLockWaiters(t, fixture.db, 2)
			release()

			firstResult, secondResult := <-first, <-second
			require.ElementsMatch(t, []int{http.StatusCreated, http.StatusNoContent}, []int{firstResult.status, secondResult.status},
				"responses=%s %s", string(firstResult.body), string(secondResult.body))
		})
	}
}

func TestPutSubmodelElementReplacesConcurrentlyPostedElement(t *testing.T) {
	fixture := newElementReconciliationFixture(t, "element-post-put", reconciliationTestCollection("Group"))
	for _, parent := range []string{"", "Group"} {
		t.Run("parent="+parent, func(t *testing.T) {
			postEndpoint, putEndpoint := fixture.endpoint+"/submodel-elements", fixture.elementEndpoint("PropX")
			if parent != "" {
				postEndpoint, putEndpoint = fixture.elementEndpoint(parent), fixture.elementEndpoint(parent+".PropX")
			}
			release := testenv.LockResourceRevision(t, fixture.db, submodelRevisionKind, fixture.submodelID)
			defer release()

			elementPost := sendInBackground(http.MethodPost, postEndpoint, reconciliationTestProperty("PropX", "1"))
			testenv.WaitForLockWaiters(t, fixture.db, 1)
			elementPut := sendInBackground(http.MethodPut, putEndpoint, reconciliationTestProperty("PropX", "2"))
			testenv.WaitForLockWaiters(t, fixture.db, 2)
			release()

			requireWriteStatus(t, elementPost, http.StatusCreated)
			requireWriteStatus(t, elementPut, http.StatusNoContent)
		})
	}
}

// A PATCH that starts while another element write is uncommitted must merge into
// the committed result of that write, not into the state it replaced.
func TestPatchSubmodelElementKeepsOverlappingElementWrite(t *testing.T) {
	property := reconciliationTestProperty("PropX", "9")
	property["category"] = "PARAMETER"
	writes := []struct {
		name    string
		method  string
		path    string
		payload any
	}{
		{"Put", http.MethodPut, "/PropX", property},
		{"Patch", http.MethodPatch, "/PropX", property},
		{"PatchMetadata", http.MethodPatch, "/PropX/$metadata", map[string]any{"modelType": "Property", "category": "PARAMETER"}},
	}
	for _, baseURL := range propertyPatchEndpoints() {
		for _, write := range writes {
			t.Run(baseURL+"/"+write.name, func(t *testing.T) {
				fixture := newElementReconciliationFixture(t, "element-patch-merge", reconciliationTestProperty("PropX", "1"))
				endpoint := baseURL + "/submodels/" + common.EncodeString(fixture.submodelID) + "/submodel-elements"
				release := lockPropertyRow(t, fixture, "PropX")

				overlappingWrite := sendInBackground(write.method, endpoint+write.path, write.payload)
				testenv.WaitForLockWaiters(t, fixture.db, 1)
				patch := sendInBackground(http.MethodPatch, endpoint+"/PropX", map[string]any{
					"modelType": "Property", "idShort": "PropX", "valueType": "xs:string",
					"description": []any{map[string]any{"language": "en", "text": "patched"}},
				})
				testenv.WaitForLockWaiters(t, fixture.db, 2)
				release()

				requireWriteStatus(t, overlappingWrite, http.StatusNoContent)
				requireWriteStatus(t, patch, http.StatusNoContent)
				element := fixture.element("PropX")
				require.Equal(t, "PARAMETER", element["category"])
				require.NotEmpty(t, element["description"])
				if write.path == "/PropX" {
					require.Equal(t, "9", element["value"])
				}
			})
		}
	}
}

func TestPatchSubmodelKeepsOverlappingPatch(t *testing.T) {
	for _, baseURL := range propertyPatchEndpoints() {
		for _, suffix := range []string{"", "/$metadata"} {
			t.Run(baseURL+suffix, func(t *testing.T) {
				fixture := newElementReconciliationFixture(t, "submodel-patch-merge", reconciliationTestProperty("PropX", "1"))
				endpoint := baseURL + "/submodels/" + common.EncodeString(fixture.submodelID) + suffix
				release := lockSubmodelRow(t, fixture)

				categoryPatch := sendInBackground(http.MethodPatch, endpoint, map[string]any{
					"modelType": "Submodel", "id": fixture.submodelID, "category": "PARAMETER",
				})
				testenv.WaitForLockWaiters(t, fixture.db, 1)
				descriptionPatch := sendInBackground(http.MethodPatch, endpoint, map[string]any{
					"modelType": "Submodel", "id": fixture.submodelID,
					"description": []any{map[string]any{"language": "en", "text": "patched"}},
				})
				testenv.WaitForLockWaiters(t, fixture.db, 2)
				release()

				requireWriteStatus(t, categoryPatch, http.StatusNoContent)
				requireWriteStatus(t, descriptionPatch, http.StatusNoContent)
				status, body := sendReconciliationRequest(t, http.MethodGet, fixture.endpoint, nil)
				require.Equal(t, http.StatusOK, status, "response=%s", string(body))
				require.Contains(t, string(body), `"category":"PARAMETER"`)
				require.Contains(t, string(body), `"text":"patched"`)
				require.Equal(t, "1", fixture.element("PropX")["value"])
			})
		}
	}
}

func elementWriteLockElements(propY string) []any {
	return []any{
		reconciliationTestProperty("PropX", "1"),
		reconciliationTestProperty("PropY", propY),
		reconciliationTestCollection("Group", reconciliationTestProperty("Child", "1")),
		textFileElement("Document", "https://example.org/document.txt"),
	}
}

func lockPropertyRow(t *testing.T, fixture elementReconciliationFixture, path string) func() {
	t.Helper()
	return lockRow(t, fixture.db, goqu.Dialect("postgres").From(goqu.T("property_element").As("property")).
		Join(goqu.T("submodel_element").As("element"), goqu.On(goqu.I("element.id").Eq(goqu.I("property.id")))).
		Join(goqu.T("submodel"), goqu.On(goqu.I("submodel.id").Eq(goqu.I("element.submodel_id")))).
		Select(goqu.I("property.id")).
		Where(goqu.I("submodel.submodel_identifier").Eq(fixture.submodelID), goqu.I("element.idshort_path").Eq(path)).
		ForUpdate(goqu.Wait, goqu.T("property"), goqu.T("element")))
}

func lockSubmodelRow(t *testing.T, fixture elementReconciliationFixture) func() {
	t.Helper()
	return lockRow(t, fixture.db, goqu.Dialect("postgres").From("submodel").Select("id").
		Where(goqu.C("submodel_identifier").Eq(fixture.submodelID)).ForUpdate(goqu.Wait))
}

func lockRow(t *testing.T, db *sql.DB, dataset *goqu.SelectDataset) func() {
	t.Helper()
	query, args, err := dataset.Prepared(true).ToSQL()
	require.NoError(t, err)
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	var id int64
	require.NoError(t, tx.QueryRowContext(t.Context(), query, args...).Scan(&id))
	return func() { require.NoError(t, tx.Commit()) }
}

func sendInBackground(method string, endpoint string, payload any) <-chan elementWriteResult {
	result := make(chan elementWriteResult, 1)
	go func() {
		status, body := sendReconciliationRequestWithoutFailure(method, endpoint, payload)
		result <- elementWriteResult{status: status, body: body}
	}()
	return result
}

func requireWriteStatus(t *testing.T, write <-chan elementWriteResult, expected int) {
	t.Helper()
	result := <-write
	require.Equal(t, expected, result.status, "response=%s", string(result.body))
}
