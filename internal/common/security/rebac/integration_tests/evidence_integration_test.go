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
	"net/http"
	neturl "net/url"
	"testing"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	"github.com/stretchr/testify/require"
)

func TestSubmodelWritesKeepEvidenceChainWritable(t *testing.T) {
	bootstrapCreators(t)
	withField := func(field string) func(string) map[string]any {
		return func(identifier string) map[string]any {
			return map[string]any{"id": identifier, "idShort": "evidence", "modelType": "Submodel", field: []any{}}
		}
	}
	unsorted := func(identifier string) map[string]any {
		return submodel(identifier, "evidence", property("Zed", "1"), property("Aa", "1"))
	}
	element := func(idShort string) func(string) map[string]any {
		return func(string) map[string]any { return property(idShort, "1") }
	}
	for name, write := range map[string]struct {
		method string
		path   string
		body   func(identifier string) map[string]any
	}{
		"element created before others":        {http.MethodPost, "/submodel-elements", element("Aa")},
		"element created before others by PUT": {http.MethodPut, "/submodel-elements/Aa", element("Aa")},
		"element renamed behind others":        {http.MethodPut, "/submodel-elements/Bb", element("Zed")},
		"unsorted elements by PUT":             {http.MethodPut, "", unsorted},
		"unsorted elements by PATCH":           {http.MethodPatch, "", unsorted},
		"empty qualifiers":                     {http.MethodPatch, "", withField("qualifiers")},
		"empty metadata description":           {http.MethodPatch, "/$metadata", withField("description")},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			identifier := createSubmodel(t, submodelURL, "alice", "evidence", property("Bb", "1"), property("cc", "1"))
			url := submodelURL + "/submodels/" + enc(identifier)
			result := call(t, "alice", write.method, url+write.path, write.body(identifier), nil)
			require.Lessf(t, result.status, http.StatusMultipleChoices, "write: %s", string(result.body))
			requireSubmodelWritable(t, url)
		})
	}
	t.Run("only element deleted", func(t *testing.T) {
		t.Parallel()
		identifier := createSubmodel(t, submodelURL, "alice", "evidence", property("Aa", "1"))
		url := submodelURL + "/submodels/" + enc(identifier)
		expectStatus(t, http.StatusNoContent, call(t, "alice", http.MethodDelete, url+"/submodel-elements/Aa", nil, nil), "delete element")
		requireSubmodelWritable(t, url)
	})
	t.Run("unsorted elements by POST", func(t *testing.T) {
		t.Parallel()
		identifier := createSubmodel(t, submodelURL, "alice", "evidence", property("Zed", "1"), property("Aa", "1"))
		requireSubmodelWritable(t, submodelURL+"/submodels/"+enc(identifier))
	})
}

// TestRenamesByPatchKeepEvidenceChainWritable renames elements so that their order
// among their siblings changes.
func TestRenamesByPatchKeepEvidenceChainWritable(t *testing.T) {
	bootstrapCreators(t)
	for name, rename := range map[string]struct{ from, to, idShort, child string }{
		"nested element":            {"Outer.Inner.Bb", "Outer.Inner.Zed", "Zed", ""},
		"nested collection":         {"Outer.Inner", "Outer.Zed", "Zed", ".Bb"},
		"top-level collection":      {"Outer", "Zed", "Zed", ".Inner.Bb"},
		"list":                      {"Items", "Zed", "Zed", "[1].Bb"},
		"element inside a list":     {"Items[1].Bb", "Items[1].Zed", "Zed", ""},
		"collection inside a list":  {"Items[0].Inner", "Items[0].Zed", "Zed", ".Bb"},
		"nested list in collection": {"Outer.Nested", "Outer.Aa", "Aa", "[0].Bb"},
	} {
		for _, suffix := range []string{"", "/$metadata"} {
			t.Run(name+suffix, func(t *testing.T) {
				t.Parallel()
				inner := func() map[string]any { return collection("Inner", property("Bb", "1"), property("cc", "2")) }
				identifier := createSubmodel(t, submodelURL, "alice", "evidence",
					collection("Outer", inner(), collectionList("Nested", inner()), property("Other", "3")),
					collectionList("Items", collection("", inner(), property("Other", "4")), collection("", property("Bb", "5"), property("cc", "6"))),
					property("Sibling", "7"),
				)
				url := submodelURL + "/submodels/" + enc(identifier)
				elements := url + "/submodel-elements/"
				renamed := call(t, "alice", http.MethodPatch, elements+neturl.PathEscape(rename.from)+suffix, map[string]any{"idShort": rename.idShort}, nil)
				expectStatus(t, http.StatusNoContent, renamed, "rename")
				expectStatus(t, http.StatusOK, call(t, "alice", http.MethodGet, elements+neturl.PathEscape(rename.to+rename.child), nil, nil), "new path")
				expectStatus(t, http.StatusNotFound, call(t, "alice", http.MethodGet, elements+neturl.PathEscape(rename.from+rename.child), nil, nil), "old path")
				requireEvidenceHead(t, identifier, snapshotHash(t, call(t, "alice", http.MethodGet, url, nil, nil).json(t)))
				requireSubmodelWritable(t, url)
			})
		}
	}
}

// collectionList returns a list of collections, which have no idShort of their own.
func collectionList(idShort string, items ...map[string]any) map[string]any {
	list := collection(idShort, items...)
	list["modelType"], list["typeValueListElement"] = "SubmodelElementList", "SubmodelElementCollection"
	for _, item := range items {
		delete(item, "idShort")
	}
	return list
}

// requireSubmodelWritable replaces the Submodel, adds an element and deletes the Submodel.
func requireSubmodelWritable(t *testing.T, url string) {
	t.Helper()
	current := call(t, "alice", http.MethodGet, url, nil, nil).json(t)
	expectStatus(t, http.StatusNoContent, call(t, "alice", http.MethodPut, url, current, nil), "replace Submodel")
	expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, url+"/submodel-elements", property("Follow", "1"), nil), "add element")
	expectStatus(t, http.StatusNoContent, call(t, "alice", http.MethodDelete, url, nil, nil), "delete Submodel")
}

// Older releases recorded the elements of a PUT Submodel in request order.
func TestSubmodelWithEvidenceInStoredPositionOrderStaysWritable(t *testing.T) {
	for _, firstWrite := range []string{http.MethodPut, http.MethodPost} {
		t.Run(firstWrite, func(t *testing.T) {
			identifier := createSubmodel(t, submodelURL, "alice", "evidence", property("Zed", "1"), property("Aa", "1"))
			url := submodelURL + "/submodels/" + enc(identifier)
			recorded := call(t, "alice", http.MethodGet, url, nil, nil).json(t)
			elements := recorded["submodelElements"].([]any)
			sortedHash := snapshotHash(t, recorded)
			recorded["submodelElements"] = []any{elements[1], elements[0]}
			replaceEvidenceHead(t, identifier, sortedHash, snapshotHash(t, recorded))

			if firstWrite == http.MethodPost {
				expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, url+"/submodel-elements", property("First", "1"), nil), "add element")
			}
			requireSubmodelWritable(t, url)
		})
	}
}

// Older releases left out the elements after the last one was deleted.
func TestSubmodelWithEvidenceWithoutElementsStaysWritable(t *testing.T) {
	identifier := createSubmodel(t, submodelURL, "alice", "evidence")
	url := submodelURL + "/submodels/" + enc(identifier)
	recorded := call(t, "alice", http.MethodGet, url, nil, nil).json(t)
	delete(recorded, "submodelElements")
	withoutField := snapshotHash(t, recorded)
	recorded["submodelElements"] = []any{}
	replaceEvidenceHead(t, identifier, snapshotHash(t, recorded), withoutField)

	metadata := map[string]any{"id": identifier, "idShort": "evidence", "modelType": "Submodel", "category": "changed"}
	expectStatus(t, http.StatusNoContent, call(t, "alice", http.MethodPatch, url+"/$metadata", metadata, nil), "patch metadata")
	requireSubmodelWritable(t, url)
}

func snapshotHash(t *testing.T, snapshot map[string]any) string {
	t.Helper()
	hash, err := history.CanonicalJSONHash(snapshot)
	require.NoError(t, err)
	return hash
}

// replaceEvidenceHead replaces the content hash of the latest evidence event of a Submodel.
func replaceEvidenceHead(t *testing.T, identifier, current, replacement string) {
	t.Helper()
	update, args, err := goqu.Dialect("postgres").Update(history.TableMutationEvidenceState).
		Set(goqu.Record{"last_content_hash": replacement}).
		Where(goqu.Ex{"entity_type": history.TableSubmodel, "identifier": identifier, "last_content_hash": current}).
		Prepared(true).ToSQL()
	require.NoError(t, err)
	updated, err := openDB(t).ExecContext(t.Context(), update, args...)
	require.NoError(t, err)
	rows, err := updated.RowsAffected()
	require.NoError(t, err)
	require.Equal(t, int64(1), rows)
}

func requireEvidenceHead(t *testing.T, identifier, expected string) {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").From(history.TableMutationEvidenceState).Select("last_content_hash").
		Where(goqu.Ex{"entity_type": history.TableSubmodel, "identifier": identifier}).
		Prepared(true).ToSQL()
	require.NoError(t, err)
	var recorded string
	require.NoError(t, openDB(t).QueryRowContext(t.Context(), query, args...).Scan(&recorded))
	require.Equal(t, expected, recorded, "recorded snapshot differs from the stored Submodel")
}
