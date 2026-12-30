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
// Author: Aaron Zielstorff ( Fraunhofer IESE )

package rebacintegration

import (
	"database/sql"
	"net/http"
	neturl "net/url"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	"github.com/stretchr/testify/require"
)

func spacedVariants(identifier string) map[string]string {
	return map[string]string{"trailing space": identifier + " ", "leading space": " " + identifier}
}

func getHistory(t *testing.T, url string) response {
	t.Helper()
	date := neturl.QueryEscape(time.Now().Add(time.Second).UTC().Format(time.RFC3339Nano))
	return call(t, "admin", http.MethodGet, url+"/$history?date="+date, nil, nil)
}

func requireHistoryOf(t *testing.T, url string, identifier string) {
	t.Helper()
	result := getHistory(t, url)
	expectStatus(t, http.StatusOK, result, "history")
	require.Equal(t, identifier, result.json(t)["id"])
}

func TestHistoryKeepsIdentifiersWithOuterSpacesApart(t *testing.T) {
	bootstrapCreators(t)
	for name, resource := range map[string]struct {
		collection string
		table      string
		body       func(identifier string) map[string]any
		readable   bool
	}{
		"submodel":            {submodelURL + "/submodels", history.TableSubmodel, func(id string) map[string]any { return submodel(id, "spaces") }, true},
		"shell":               {aasURL + "/shells", history.TableAAS, func(id string) map[string]any { return shell(id) }, true},
		"concept description": {cdURL + "/concept-descriptions", history.TableConcept, conceptDescription, false},
		"shell descriptor":    {environmentURL + "/shell-descriptors", history.TableDescriptor, func(id string) map[string]any { return shellDescriptor(id, id+":sm") }, false},
		"submodel descriptor": {environmentURL + "/submodel-descriptors", history.TableSubmodelDescriptor, func(id string) map[string]any {
			return map[string]any{"id": id, "idShort": "registered", "endpoints": descriptorEndpoint("submodels")}
		}, false},
	} {
		for variant := range spacedVariants("") {
			t.Run(name+"/"+variant, func(t *testing.T) {
				plain := unique("spaces")
				spaced := spacedVariants(plain)[variant]
				plainURL, spacedURL := resource.collection+"/"+enc(plain), resource.collection+"/"+enc(spaced)
				expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, resource.collection, resource.body(plain), nil), "create plain")
				expectStatus(t, http.StatusCreated, call(t, "carol", http.MethodPost, resource.collection, resource.body(spaced), nil), "create spaced")
				if resource.readable {
					requireHistoryOf(t, plainURL, plain)
					requireHistoryOf(t, spacedURL, spaced)
				}
				expectStatus(t, http.StatusNoContent, call(t, "alice", http.MethodPut, plainURL, resource.body(plain), nil), "update plain")
				expectStatus(t, http.StatusNoContent, call(t, "carol", http.MethodDelete, spacedURL, nil, nil), "delete spaced")
				if resource.readable {
					requireHistoryOf(t, plainURL, plain)
				}
				expectStatus(t, http.StatusNoContent, call(t, "alice", http.MethodDelete, plainURL, nil, nil), "delete plain")
				require.Equal(t, 3, countRows(t, goqu.From(resource.table).Where(goqu.C("identifier").Eq(plain))), "rows of the plain identifier")
				require.Equal(t, 2, countRows(t, goqu.From(resource.table).Where(goqu.C("identifier").Eq(spaced))), "rows of the spaced identifier")
			})
		}
	}
}

func TestAttachmentEvidenceForIdentifiersWithOuterSpaces(t *testing.T) {
	bootstrapCreators(t)
	file := map[string]any{"idShort": "Document", "modelType": "File", "contentType": "text/plain"}
	for variant, spaced := range spacedVariants(unique("attachment")) {
		t.Run(variant, func(t *testing.T) {
			url := submodelURL + "/submodels/" + enc(spaced)
			expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, submodelURL+"/submodels", submodel(spaced, "attachment", file), nil), "create")
			uploaded := uploadFile(t, "alice", http.MethodPut, url+"/submodel-elements/Document/attachment", "file.txt", []byte("content"))
			expectStatus(t, http.StatusNoContent, uploaded, "upload attachment")
			requireSubmodelWritable(t, url)
		})
	}
}

// TestSharedHistoryFromEarlierVersions covers rows of an identifier with outer
// spaces that earlier versions stored under the trimmed identifier.
func TestSharedHistoryFromEarlierVersions(t *testing.T) {
	bootstrapCreators(t)
	reference := shell("", unique("sm"))["submodels"].([]any)[0]
	for variant := range spacedVariants("") {
		t.Run("shell/"+variant, func(t *testing.T) {
			plain := unique("shared")
			spaced := spacedVariants(plain)[variant]
			url := aasURL + "/shells/" + enc(plain)
			expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, aasURL+"/shells", shell(plain), nil), "create")
			appendHistory(t, history.TableAAS, plain, shell(spaced))
			expectStatus(t, http.StatusNotFound, getHistory(t, url), "history of the other identifier")

			expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, url+"/submodel-refs", reference, nil), "partial update")
			requireHistoryOf(t, url, plain)
		})
		t.Run("submodel with evidence/"+variant, func(t *testing.T) {
			spaced := spacedVariants(unique("shared"))[variant]
			url := submodelURL + "/submodels/" + enc(spaced)
			expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, submodelURL+"/submodels", submodel(spaced, "shared"), nil), "create")
			for _, table := range []string{history.TableMutationEvidenceState, history.TableMutationEvidenceEvents, history.TableSubmodel} {
				deleteRows(t, table, spaced)
			}
			expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, url+"/submodel-elements", property("Aa", "1"), nil), "partial update")
			requireHistoryOf(t, url, spaced)
			requireSubmodelWritable(t, url)
		})
	}
}

func appendHistory(t *testing.T, table string, identifier string, snapshot map[string]any) {
	t.Helper()
	previous := history.ActiveConfig()
	t.Cleanup(func() { history.Configure(previous) })
	history.Configure(history.Config{Mode: history.ModeAPI})
	tx, err := openDB(t).BeginTx(t.Context(), &sql.TxOptions{})
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	require.NoError(t, history.AppendVersionTx(t.Context(), tx, table, identifier, history.ChangeUpdated, nil, snapshot, false))
	require.NoError(t, tx.Commit())
	waitForDatabaseClock(t, table, identifier)
}

// waitForDatabaseClock waits until the services, which share the clock of the
// database host, date their next history row after the rows of identifier.
func waitForDatabaseClock(t *testing.T, table string, identifier string) {
	t.Helper()
	newerRows := goqu.From(table).Where(goqu.C("identifier").Eq(identifier), goqu.C("valid_from").Gte(goqu.Func("clock_timestamp")))
	require.Eventually(t, func() bool { return countRows(t, newerRows) == 0 }, 10*time.Second, 50*time.Millisecond)
}

func deleteRows(t *testing.T, table string, identifier string) {
	t.Helper()
	query, args, err := goqu.Delete(table).Where(goqu.C("identifier").Eq(identifier)).ToSQL()
	require.NoError(t, err)
	_, err = openDB(t).ExecContext(t.Context(), query, args...)
	require.NoError(t, err)
}
