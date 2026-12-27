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
	"bytes"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestConcurrentPutAndDeleteSubmodelThroughAASDoesNotDeadlock(t *testing.T) {
	testCases := []struct {
		name    string
		baseURL string
		dsn     string
	}{
		{name: "registry synchronization enabled", baseURL: aasEnvBaseURL, dsn: integrationTestDSN},
		{name: "registry synchronization disabled", baseURL: aasEnvSyncOffBaseURL, dsn: uploadSyncDisabledIntegrationDSN},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			resetDatabaseForUploadIT(t, testCase.dsn)
			testConcurrentPutAndDeleteSubmodelThroughAAS(t, testCase.baseURL, testCase.dsn)
		})
	}
}

func testConcurrentPutAndDeleteSubmodelThroughAAS(t *testing.T, baseURL string, dsn string) {
	t.Helper()
	testID := time.Now().UnixNano()
	aasID := fmt.Sprintf("https://example.org/aas/put-delete-%d", testID)
	submodelID := fmt.Sprintf("https://example.org/submodel/put-delete-%d", testID)
	encodedAASID := base64.RawURLEncoding.EncodeToString([]byte(aasID))
	encodedSubmodelID := base64.RawURLEncoding.EncodeToString([]byte(submodelID))
	endpoint := fmt.Sprintf("%s/shells/%s/submodels/%s", baseURL, encodedAASID, encodedSubmodelID)

	aasPayload := map[string]any{
		"id":        aasID,
		"idShort":   "ConcurrentPutDeleteShell",
		"modelType": "AssetAdministrationShell",
		"assetInformation": map[string]any{
			"assetKind": "Instance",
		},
	}
	status, body, _ := doAASEnvRequest(t, aasEnvNoRedirectClient, http.MethodPost, baseURL+"/shells", aasPayload)
	require.Equal(t, http.StatusCreated, status, "response=%s", string(body))

	initialSubmodel := concurrentPutDeleteSubmodelPayload(submodelID, "before")
	status, body, _ = doAASEnvRequest(t, aasEnvNoRedirectClient, http.MethodPut, endpoint, initialSubmodel)
	require.Equal(t, http.StatusCreated, status, "response=%s", string(body))

	db, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	require.Equal(t, 0, databaseLockWaiterCount(t, db))

	blockerTx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	blockerReleased := false
	defer func() {
		if !blockerReleased {
			_ = blockerTx.Rollback()
		}
	}()
	lockConcurrentPutDeleteProperty(t, blockerTx, submodelID)

	type requestResult struct {
		method string
		status int
		body   []byte
		err    error
	}
	results := make(chan requestResult, 2)
	go func() {
		putStatus, putBody, putErr := doAASEnvRawJSONRequest(http.MethodPut, endpoint, concurrentPutDeleteSubmodelPayload(submodelID, "after"))
		results <- requestResult{method: http.MethodPut, status: putStatus, body: putBody, err: putErr}
	}()
	waitForDatabaseLockWaiters(t, db, 1)

	go func() {
		deleteStatus, deleteBody, deleteErr := doAASEnvRawJSONRequest(http.MethodDelete, endpoint, nil)
		results <- requestResult{method: http.MethodDelete, status: deleteStatus, body: deleteBody, err: deleteErr}
	}()
	waitForDatabaseLockWaiters(t, db, 2)

	require.NoError(t, blockerTx.Commit())
	blockerReleased = true

	statuses := make(map[string]int, 2)
	for range 2 {
		select {
		case result := <-results:
			require.NoError(t, result.err)
			require.NotEqual(t, http.StatusInternalServerError, result.status, "%s response=%s", result.method, string(result.body))
			statuses[result.method] = result.status
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for concurrent PUT and DELETE requests")
		}
	}
	require.Equal(t, http.StatusNoContent, statuses[http.MethodPut])
	require.Equal(t, http.StatusNoContent, statuses[http.MethodDelete])

	status, body, _ = doAASEnvRequest(t, aasEnvNoRedirectClient, http.MethodGet, endpoint, nil)
	require.Equal(t, http.StatusNotFound, status, "response=%s", string(body))
}

func TestConcurrentSubmodelPatchesWithRegistrySyncKeepBothChanges(t *testing.T) {
	resetDatabase(t)
	suffix := fmt.Sprintf("patch-%d", time.Now().UnixNano())
	aasID := "https://example.org/aas/" + suffix
	shellEndpoint := aasEnvBaseURL + "/shells/" + base64.RawURLEncoding.EncodeToString([]byte(aasID))
	createRegistrySyncRaceShell(t, aasID, "ConcurrentPatchShell")
	db, err := sql.Open("pgx", integrationTestDSN)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()

	for index, target := range []struct{ parent, suffix string }{
		{aasEnvBaseURL, ""},
		{aasEnvBaseURL, "/$metadata"},
		{shellEndpoint, ""},
		{shellEndpoint, "/$metadata"},
	} {
		t.Run(target.parent+target.suffix, func(t *testing.T) {
			submodelID := registrySyncRaceSubmodelID(suffix, index)
			encodedSubmodelID := base64.RawURLEncoding.EncodeToString([]byte(submodelID))
			status, body, _ := doAASEnvRequest(t, aasEnvNoRedirectClient, http.MethodPut,
				shellEndpoint+"/submodels/"+encodedSubmodelID, concurrentPutDeleteSubmodelPayload(submodelID, "before"))
			require.Equal(t, http.StatusCreated, status, "response=%s", string(body))

			blockerTx, err := db.BeginTx(t.Context(), nil)
			require.NoError(t, err)
			defer func() { _ = blockerTx.Rollback() }()
			lockSubmodelForPatchRace(t, blockerTx, submodelID)

			endpoint := target.parent + "/submodels/" + encodedSubmodelID + target.suffix
			results := make(chan registrySyncRacePostResult, 2)
			for patchIndex, patch := range []map[string]any{
				{"modelType": "Submodel", "id": submodelID, "category": "PARAMETER"},
				{"modelType": "Submodel", "id": submodelID, "description": []any{map[string]any{"language": "en", "text": "patched"}}},
			} {
				go func() {
					patchStatus, patchBody, patchErr := doAASEnvRawJSONRequest(http.MethodPatch, endpoint, patch)
					results <- registrySyncRacePostResult{index: patchIndex, status: patchStatus, body: patchBody, err: patchErr}
				}()
				waitForDatabaseLockWaiters(t, db, patchIndex+1)
			}
			require.NoError(t, blockerTx.Commit())
			for range 2 {
				result := <-results
				require.NoError(t, result.err)
				require.Equal(t, http.StatusNoContent, result.status, "patch=%d response=%s", result.index, string(result.body))
			}

			status, body, _ = doAASEnvRequest(t, aasEnvNoRedirectClient, http.MethodGet, aasEnvBaseURL+"/submodels/"+encodedSubmodelID, nil)
			require.Equal(t, http.StatusOK, status, "response=%s", string(body))
			require.Contains(t, string(body), `"category":"PARAMETER"`)
			require.Contains(t, string(body), `"text":"patched"`)
			require.Contains(t, string(body), `"value":"before"`)
		})
	}
}

func lockSubmodelForPatchRace(t *testing.T, tx *sql.Tx, submodelID string) {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").From("submodel").Select("id").
		Where(goqu.C("submodel_identifier").Eq(submodelID)).ForUpdate(goqu.Wait).Prepared(true).ToSQL()
	require.NoError(t, err)
	var databaseID int64
	require.NoError(t, tx.QueryRowContext(t.Context(), query, args...).Scan(&databaseID))
}

func concurrentPutDeleteSubmodelPayload(submodelID string, value string) map[string]any {
	return map[string]any{
		"id":        submodelID,
		"idShort":   "ConcurrentPutDeleteSubmodel",
		"kind":      "Instance",
		"modelType": "Submodel",
		"submodelElements": []any{
			map[string]any{
				"idShort":   "BlockedProperty",
				"modelType": "Property",
				"valueType": "xs:string",
				"value":     value,
			},
		},
	}
}

func lockConcurrentPutDeleteProperty(t *testing.T, tx *sql.Tx, submodelID string) {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").
		From(goqu.T("property_element").As("pe")).
		Join(goqu.T("submodel_element").As("sme"), goqu.On(goqu.I("sme.id").Eq(goqu.I("pe.id")))).
		Join(goqu.T("submodel").As("sm"), goqu.On(goqu.I("sm.id").Eq(goqu.I("sme.submodel_id")))).
		Select(goqu.I("pe.id")).
		Where(
			goqu.I("sm.submodel_identifier").Eq(submodelID),
			goqu.I("sme.id_short").Eq("BlockedProperty"),
		).
		ForUpdate(goqu.Wait, goqu.I("pe")).
		Prepared(true).
		ToSQL()
	require.NoError(t, err)
	var propertyID int64
	require.NoError(t, tx.QueryRowContext(t.Context(), query, args...).Scan(&propertyID))
}

func waitForDatabaseLockWaiters(t *testing.T, db *sql.DB, expected int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if databaseLockWaiterCount(t, db) >= expected {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %d database lock waiters", expected)
}

func databaseLockWaiterCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").
		From("pg_stat_activity").
		Select(goqu.COUNT("*")).
		Where(
			goqu.C("datname").Eq(goqu.Func("current_database")),
			goqu.C("pid").Neq(goqu.Func("pg_backend_pid")),
			goqu.C("wait_event_type").Eq("Lock"),
		).
		Prepared(true).
		ToSQL()
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), query, args...).Scan(&count))
	return count
}

func TestRegistrySyncConcurrentSubmodelReferenceCreationDoesNotRaceAASDescriptorUpsert(t *testing.T) {
	resetDatabase(t)

	const iterations = 20
	const parallelReferences = 4

	for iteration := 0; iteration < iterations; iteration++ {
		suffix := fmt.Sprintf("race-%d-%d", time.Now().UnixNano(), iteration)
		aasID := fmt.Sprintf("https://example.org/aas/%s", suffix)
		encodedAASID := base64.RawURLEncoding.EncodeToString([]byte(aasID))

		createRegistrySyncRaceSubmodels(t, suffix, parallelReferences)
		createRegistrySyncRaceShell(t, aasID, suffix)

		results := postRegistrySyncRaceSubmodelReferences(t, encodedAASID, suffix, parallelReferences)
		for _, result := range results {
			require.NoError(t, result.err)
			require.Equal(t, http.StatusCreated, result.status, "iteration=%d submodel=%d response=%s", iteration, result.index, string(result.body))
		}

		status, body, _ := doAASEnvRequest(t, aasEnvNoRedirectClient, http.MethodGet, aasEnvBaseURL+"/shells/"+encodedAASID+"/submodel-refs", nil)
		require.Equal(t, http.StatusOK, status, "response=%s", string(body))
		requireRegistrySyncRaceReferenceCount(t, body, parallelReferences)
	}
}

type registrySyncRacePostResult struct {
	index  int
	status int
	body   []byte
	err    error
}

func createRegistrySyncRaceSubmodels(t *testing.T, suffix string, count int) {
	t.Helper()
	for index := 0; index < count; index++ {
		submodelID := registrySyncRaceSubmodelID(suffix, index)
		payload := map[string]any{
			"id":        submodelID,
			"idShort":   fmt.Sprintf("smRace%d", index),
			"modelType": "Submodel",
		}
		status, body, _ := doAASEnvRequest(t, aasEnvNoRedirectClient, http.MethodPost, aasEnvBaseURL+"/submodels", payload)
		require.Equal(t, http.StatusCreated, status, "response=%s", string(body))
	}
}

func createRegistrySyncRaceShell(t *testing.T, aasID string, suffix string) {
	t.Helper()
	payload := map[string]any{
		"id":        aasID,
		"idShort":   suffix,
		"modelType": "AssetAdministrationShell",
		"assetInformation": map[string]any{
			"assetKind":     "Instance",
			"globalAssetId": fmt.Sprintf("https://example.org/asset/%s", suffix),
		},
	}
	status, body, _ := doAASEnvRequest(t, aasEnvNoRedirectClient, http.MethodPost, aasEnvBaseURL+"/shells", payload)
	require.Equal(t, http.StatusCreated, status, "response=%s", string(body))
}

func postRegistrySyncRaceSubmodelReferences(t *testing.T, encodedAASID string, suffix string, count int) []registrySyncRacePostResult {
	t.Helper()
	results := make([]registrySyncRacePostResult, count)
	var wg sync.WaitGroup
	start := make(chan struct{})

	for index := 0; index < count; index++ {
		index := index
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			status, body, err := doAASEnvRawJSONRequest(
				http.MethodPost,
				aasEnvBaseURL+"/shells/"+encodedAASID+"/submodel-refs",
				map[string]any{
					"type": "ModelReference",
					"keys": []map[string]any{
						{
							"type":  "Submodel",
							"value": registrySyncRaceSubmodelID(suffix, index),
						},
					},
				},
			)
			results[index] = registrySyncRacePostResult{
				index:  index,
				status: status,
				body:   body,
				err:    err,
			}
		}()
	}

	close(start)
	wg.Wait()
	return results
}

func registrySyncRaceSubmodelID(suffix string, index int) string {
	return fmt.Sprintf("https://example.org/sm/%s-%d", suffix, index)
}

func doAASEnvRawJSONRequest(method string, endpoint string, payload any) (int, []byte, error) {
	var body io.Reader
	if payload != nil {
		marshaled, err := json.Marshal(payload)
		if err != nil {
			return 0, nil, err
		}
		body = bytes.NewReader(marshaled)
	}

	req, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		return 0, nil, err
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := aasEnvNoRedirectClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, nil, err
	}
	return resp.StatusCode, respBody, nil
}

func requireRegistrySyncRaceReferenceCount(t *testing.T, body []byte, expectedCount int) {
	t.Helper()
	var payload struct {
		Result []any `json:"result"`
	}
	require.NoError(t, json.Unmarshal(body, &payload))
	require.Len(t, payload.Result, expectedCount)
}

type registrySyncRequest struct {
	method  string
	path    string
	payload any
	status  int
}

type registrySyncOverlap struct {
	shell     string
	submodelX string
	submodelY string
}

func (o registrySyncOverlap) shellPath() string {
	return "/shells/" + encodeRegistrySyncID(o.shell)
}

func (o registrySyncOverlap) put(submodelID string) registrySyncRequest {
	return registrySyncRequest{http.MethodPut, "/submodels/" + encodeRegistrySyncID(submodelID), registrySyncSubmodel(submodelID, "new"), http.StatusNoContent}
}

func (o registrySyncOverlap) delete(submodelID string) registrySyncRequest {
	return registrySyncRequest{http.MethodDelete, "/submodels/" + encodeRegistrySyncID(submodelID), nil, http.StatusNoContent}
}

func (o registrySyncOverlap) nested(method string, submodelID string, status int) registrySyncRequest {
	return registrySyncRequest{method, o.shellPath() + "/submodels/" + encodeRegistrySyncID(submodelID), registrySyncSubmodel(submodelID, "new"), status}
}

func (o registrySyncOverlap) postReference(submodelID string) registrySyncRequest {
	reference := map[string]any{"type": "ModelReference", "keys": []any{map[string]any{"type": "Submodel", "value": submodelID}}}
	return registrySyncRequest{http.MethodPost, o.shellPath() + "/submodel-refs", reference, http.StatusCreated}
}

func (o registrySyncOverlap) deleteReference(submodelID string) registrySyncRequest {
	return registrySyncRequest{http.MethodDelete, o.shellPath() + "/submodel-refs/" + encodeRegistrySyncID(submodelID), nil, http.StatusNoContent}
}

func (o registrySyncOverlap) deleteShell() registrySyncRequest {
	return registrySyncRequest{http.MethodDelete, o.shellPath(), nil, http.StatusNoContent}
}

func (o registrySyncOverlap) putAssetInformation() registrySyncRequest {
	assetInformation := map[string]any{"assetKind": "Instance", "globalAssetId": o.shell + "/asset"}
	return registrySyncRequest{http.MethodPut, o.shellPath() + "/asset-information", assetInformation, http.StatusNoContent}
}

func (o registrySyncOverlap) lockDescriptor(t *testing.T, tx *sql.Tx) {
	lockRegistrySyncIdentifier(t, tx, "descriptor_history:"+o.shell)
}

func (o registrySyncOverlap) lockShellRow(t *testing.T, tx *sql.Tx) {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").From("aas").Select("id").
		Where(goqu.C("aas_id").Eq(o.shell)).ForUpdate(goqu.Wait).Prepared(true).ToSQL()
	require.NoError(t, err)
	var databaseID int64
	require.NoError(t, tx.QueryRowContext(t.Context(), query, args...).Scan(&databaseID))
}

// TestRegistrySyncOverlappingWritesKeepDescriptorsInSync covers issue #1028. A
// database lock holds the first request at a chosen point until the second one
// waits too or has finished.
func TestRegistrySyncOverlappingWritesKeepDescriptorsInSync(t *testing.T) {
	testCases := []struct {
		name       string
		references string
		missingX   bool
		lock       func(registrySyncOverlap, *testing.T, *sql.Tx)
		requests   func(registrySyncOverlap) []registrySyncRequest
		expected   map[string]string
	}{
		{name: "PUT and PUT of another submodel", references: "xy", lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.put(o.submodelX), o.put(o.submodelY)}
			}, expected: map[string]string{"x": "new", "y": "new"}},
		{name: "DELETE and DELETE of another submodel", references: "xy", lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.delete(o.submodelX), o.delete(o.submodelY)}
			}, expected: map[string]string{}},
		{name: "nested PATCH and nested PATCH of another submodel", references: "xy", lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.nested(http.MethodPatch, o.submodelX, http.StatusNoContent), o.nested(http.MethodPatch, o.submodelY, http.StatusNoContent)}
			}, expected: map[string]string{"x": "new", "y": "new"}},
		{name: "nested PUT and PUT of another submodel", references: "xy", lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.nested(http.MethodPut, o.submodelX, http.StatusNoContent), o.put(o.submodelY)}
			}, expected: map[string]string{"x": "new", "y": "new"}},
		{name: "PUT of asset information and PUT", references: "xy", lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.put(o.submodelX), o.putAssetInformation()}
			}, expected: map[string]string{"x": "new", "y": "old"}},
		{name: "DELETE of the shell and PUT", references: "xy", lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.deleteShell(), o.put(o.submodelX)}
			}},
		{name: "DELETE of the shell and nested PATCH", references: "xy", lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.deleteShell(), o.nested(http.MethodPatch, o.submodelX, http.StatusNotFound)}
			}},
		{name: "DELETE of the reference and PUT", references: "xy", lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.deleteReference(o.submodelX), o.put(o.submodelX)}
			}, expected: map[string]string{"y": "old"}},
		{name: "DELETE of the reference and nested PATCH", references: "xy", lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.deleteReference(o.submodelX), o.nested(http.MethodPatch, o.submodelX, http.StatusNotFound)}
			}, expected: map[string]string{"y": "old"}},
		{name: "PUT and POST of a reference to another submodel", references: "x", lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.put(o.submodelX), o.postReference(o.submodelY)}
			}, expected: map[string]string{"x": "new", "y": "old"}},
		{name: "POST of a reference and PUT", lock: registrySyncOverlap.lockShellRow,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.postReference(o.submodelX), o.put(o.submodelX)}
			}, expected: map[string]string{"x": "new"}},
		{name: "POST of a reference and DELETE", lock: registrySyncOverlap.lockShellRow,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				return []registrySyncRequest{o.postReference(o.submodelX), o.delete(o.submodelX)}
			}, expected: map[string]string{"x": ""}},
		{name: "POST of a reference and creation of the submodel", missingX: true, lock: registrySyncOverlap.lockDescriptor,
			requests: func(o registrySyncOverlap) []registrySyncRequest {
				create := registrySyncRequest{http.MethodPost, "/submodels", registrySyncSubmodel(o.submodelX, "new"), http.StatusCreated}
				return []registrySyncRequest{o.postReference(o.submodelX), create}
			}, expected: map[string]string{"x": "new"}},
	}

	for history, baseURL := range map[string]string{"history on": aasEnvBaseURL, "history off": aasEnvHistoryOffBaseURL} {
		t.Run(history, func(t *testing.T) {
			resetDatabase(t)
			db, err := sql.Open("pgx", integrationTestDSN)
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			for index, testCase := range testCases {
				t.Run(testCase.name, func(t *testing.T) {
					overlap := newRegistrySyncOverlap(t, fmt.Sprintf("overlap-%d-%d", time.Now().UnixNano(), index), testCase.references, testCase.missingX)
					lock := func(tx *sql.Tx) { testCase.lock(overlap, t, tx) }
					sendOverlappingRegistrySyncRequests(t, db, baseURL, lock, testCase.requests(overlap))
					require.Equal(t, testCase.expected, embeddedSubmodelIDShorts(t, overlap, overlap.shell))
				})
			}
		})
	}
}

func TestRegistrySyncNestedWriteUpdatesAllShellsThatShareTheSubmodel(t *testing.T) {
	resetDatabase(t)
	for _, testCase := range []struct {
		method   string
		expected map[string]string
	}{
		{method: http.MethodPut, expected: map[string]string{"x": "new"}},
		{method: http.MethodPatch, expected: map[string]string{"x": "new"}},
		{method: http.MethodDelete, expected: map[string]string{}},
	} {
		t.Run(testCase.method, func(t *testing.T) {
			overlap := newRegistrySyncOverlap(t, fmt.Sprintf("shared-%d", time.Now().UnixNano()), "x", false)
			otherShell := registrySyncOverlap{shell: overlap.shell + "-other"}
			createRegistrySyncRaceShell(t, otherShell.shell, "OtherShell")
			sendRegistrySyncRequest(t, otherShell.postReference(overlap.submodelX))
			require.Equal(t, map[string]string{"x": "old"}, embeddedSubmodelIDShorts(t, overlap, otherShell.shell))

			sendRegistrySyncRequest(t, overlap.nested(testCase.method, overlap.submodelX, http.StatusNoContent))

			require.Equal(t, testCase.expected, embeddedSubmodelIDShorts(t, overlap, overlap.shell))
			require.Equal(t, testCase.expected, embeddedSubmodelIDShorts(t, overlap, otherShell.shell))
		})
	}
}

func TestRegistrySyncWritesNoDescriptorHistoryWithoutDescriptorChange(t *testing.T) {
	resetDatabase(t)
	db, err := sql.Open("pgx", integrationTestDSN)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	overlap := newRegistrySyncOverlap(t, fmt.Sprintf("unchanged-%d", time.Now().UnixNano()), "x", false)
	otherShell := registrySyncOverlap{shell: overlap.shell + "-other"}
	createRegistrySyncRaceShell(t, otherShell.shell, "OtherShell")
	sendRegistrySyncRequest(t, otherShell.postReference(overlap.submodelX))
	before := descriptorHistoryCount(t, db, overlap.shell, otherShell.shell)

	patch := overlap.nested(http.MethodPatch, overlap.submodelX, http.StatusNoContent)
	patch.payload = map[string]any{"modelType": "Submodel", "id": overlap.submodelX, "idShort": "old", "submodelElements": []any{
		map[string]any{"modelType": "Property", "idShort": "Added", "valueType": "xs:string", "value": "1"},
	}}
	sendRegistrySyncRequest(t, patch)
	require.Equal(t, before, descriptorHistoryCount(t, db, overlap.shell, otherShell.shell))

	patch.payload = map[string]any{"modelType": "Submodel", "id": overlap.submodelX, "idShort": "old", "description": []any{
		map[string]any{"language": "en", "text": "changed description"},
	}}
	sendRegistrySyncRequest(t, patch)
	require.Equal(t, before+2, descriptorHistoryCount(t, db, overlap.shell, otherShell.shell))
	for _, shell := range []string{overlap.shell, otherShell.shell} {
		_, body, _ := doAASEnvRequest(t, aasEnvNoRedirectClient, http.MethodGet, aasEnvBaseURL+"/shell-descriptors/"+encodeRegistrySyncID(shell), nil)
		require.Contains(t, string(body), "changed description")
	}
}

func descriptorHistoryCount(t *testing.T, db *sql.DB, shells ...string) int {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").From("descriptor_history").Select(goqu.COUNT("*")).
		Where(goqu.C("identifier").In(shells)).Prepared(true).ToSQL()
	require.NoError(t, err)
	var count int
	require.NoError(t, db.QueryRowContext(t.Context(), query, args...).Scan(&count))
	return count
}

func newRegistrySyncOverlap(t *testing.T, suffix string, references string, missingX bool) registrySyncOverlap {
	t.Helper()
	overlap := registrySyncOverlap{
		shell:     "https://example.org/aas/" + suffix,
		submodelX: "https://example.org/sm/" + suffix + "/x",
		submodelY: "https://example.org/sm/" + suffix + "/y",
	}
	createRegistrySyncRaceShell(t, overlap.shell, "OverlapShell")
	for name, submodelID := range map[string]string{"x": overlap.submodelX, "y": overlap.submodelY} {
		if name == "x" && missingX {
			continue
		}
		sendRegistrySyncRequest(t, registrySyncRequest{http.MethodPost, "/submodels", registrySyncSubmodel(submodelID, "old"), http.StatusCreated})
		if strings.Contains(references, name) {
			sendRegistrySyncRequest(t, overlap.postReference(submodelID))
		}
	}
	return overlap
}

func sendRegistrySyncRequest(t *testing.T, request registrySyncRequest) {
	t.Helper()
	status, body, err := doAASEnvRawJSONRequest(request.method, aasEnvBaseURL+request.path, request.payload)
	require.NoError(t, err)
	require.Equal(t, request.status, status, "%s %s response=%s", request.method, request.path, string(body))
}

func sendOverlappingRegistrySyncRequests(t *testing.T, db *sql.DB, baseURL string, lock func(*sql.Tx), requests []registrySyncRequest) {
	t.Helper()
	blockerTx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { _ = blockerTx.Rollback() }()
	lock(blockerTx)

	results := make([]registrySyncRacePostResult, len(requests))
	finished := make([]chan struct{}, len(requests))
	for index, request := range requests {
		finished[index] = make(chan struct{})
		go func() {
			defer close(finished[index])
			status, body, requestErr := doAASEnvRawJSONRequest(request.method, baseURL+request.path, request.payload)
			results[index] = registrySyncRacePostResult{index: index, status: status, body: body, err: requestErr}
		}()
		waitUntilFinishedOrLocked(t, db, finished[index], index+1)
	}
	require.NoError(t, blockerTx.Commit())

	for index, request := range requests {
		select {
		case <-finished[index]:
		case <-time.After(10 * time.Second):
			t.Fatalf("timed out waiting for %s %s", request.method, request.path)
		}
		require.NoError(t, results[index].err)
		require.Equal(t, request.status, results[index].status, "%s %s response=%s", request.method, request.path, string(results[index].body))
	}
}

func waitUntilFinishedOrLocked(t *testing.T, db *sql.DB, finished <-chan struct{}, waiters int) {
	t.Helper()
	require.Eventually(t, func() bool {
		select {
		case <-finished:
			return true
		default:
			return databaseLockWaiterCount(t, db) >= waiters
		}
	}, 10*time.Second, 10*time.Millisecond)
}

func lockRegistrySyncIdentifier(t *testing.T, tx *sql.Tx, key string) {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").
		Select(goqu.Func("pg_advisory_xact_lock", goqu.Func("hashtextextended", key, 0))).Prepared(true).ToSQL()
	require.NoError(t, err)
	_, err = tx.ExecContext(t.Context(), query, args...)
	require.NoError(t, err)
}

func registrySyncSubmodel(submodelID string, idShort string) map[string]any {
	return map[string]any{"modelType": "Submodel", "id": submodelID, "idShort": idShort}
}

func encodeRegistrySyncID(identifier string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(identifier))
}

// embeddedSubmodelIDShorts returns the idShorts of the submodel descriptors in the
// AAS descriptor by submodel, or nil when the AAS descriptor does not exist.
func embeddedSubmodelIDShorts(t *testing.T, overlap registrySyncOverlap, shell string) map[string]string {
	t.Helper()
	status, body, _ := doAASEnvRequest(t, aasEnvNoRedirectClient, http.MethodGet, aasEnvBaseURL+"/shell-descriptors/"+encodeRegistrySyncID(shell), nil)
	if status == http.StatusNotFound {
		return nil
	}
	require.Equal(t, http.StatusOK, status, "response=%s", string(body))
	var descriptor struct {
		SubmodelDescriptors []struct {
			ID      string `json:"id"`
			IDShort string `json:"idShort"`
		} `json:"submodelDescriptors"`
	}
	require.NoError(t, json.Unmarshal(body, &descriptor))
	names := map[string]string{overlap.submodelX: "x", overlap.submodelY: "y"}
	idShorts := make(map[string]string, len(descriptor.SubmodelDescriptors))
	for _, submodel := range descriptor.SubmodelDescriptors {
		idShorts[names[submodel.ID]] = submodel.IDShort
	}
	return idShorts
}
