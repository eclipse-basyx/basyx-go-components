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
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

type superpathShellCase struct {
	name             string
	rules            []map[string]any
	superpathStatus  int
	directShellCheck int
}

func TestSuperpathAuthorizesShellAndSubmodelSeparately(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	prefix := fmt.Sprintf("urn:test:superpath:%d:", time.Now().UnixNano())
	id := prefix + "product"
	installEnvironmentRules(t, admin)
	requireEnvironmentUpload(t, admin, environmentFixture(id, "Product"), http.StatusOK)
	submodelRule := superpathFormulaRule("sm", map[string]any{"$regex": []any{map[string]string{"$field": "$sm#id"}, map[string]string{"$strVal": "^" + prefix}}}, "READ")
	openShells := environmentObjectRule("aas", "*", "READ")
	shellRoute := superpathRouteRule("/shells/*", map[string]any{"$regex": []any{map[string]string{"$field": "$aas#id"}, map[string]string{"$strVal": "^" + prefix}}})
	mixedRoute := superpathRouteRule("/shells/*", map[string]any{"$or": []any{superpathIDFormula("aas", id), superpathIDFormula("sm", id)}})

	for _, test := range []superpathShellCase{
		{"open shell and Submodel formula", []map[string]any{openShells, submodelRule}, http.StatusOK, http.StatusOK},
		{"shell formula and Submodel formula", []map[string]any{superpathIDRule("aas", id, "READ"), submodelRule}, http.StatusOK, http.StatusOK},
		{"shell formula and open Submodels", []map[string]any{superpathIDRule("aas", id, "READ"), environmentObjectRule("sm", "*", "READ")}, http.StatusOK, http.StatusOK},
		{"shell hidden by formula", []map[string]any{superpathIDRule("aas", "urn:other", "READ"), submodelRule}, http.StatusNotFound, http.StatusNotFound},
		{"no shell rule", []map[string]any{submodelRule}, http.StatusForbidden, http.StatusForbidden},
		{"Submodel hidden by formula", []map[string]any{openShells, superpathIDRule("sm", "urn:other", "READ")}, http.StatusNotFound, http.StatusOK},
		{"shell ROUTE formula and Submodel formula", []map[string]any{openShells, shellRoute, submodelRule}, http.StatusOK, http.StatusOK},
		{"shell ROUTE supplies the shell grant", []map[string]any{shellRoute, submodelRule}, http.StatusOK, http.StatusOK},
		{"shell ROUTE does not grant Submodel access", []map[string]any{openShells, shellRoute}, http.StatusForbidden, http.StatusOK},
		{"shell ROUTE does not widen hidden Submodel", []map[string]any{openShells, shellRoute, superpathIDRule("sm", "urn:other", "READ")}, http.StatusNotFound, http.StatusOK},
		{"shell excluded by ROUTE formula", []map[string]any{superpathRouteRule("/shells/*", superpathIDFormula("aas", "urn:other")), submodelRule}, http.StatusNotFound, http.StatusNotFound},
		{"mixed-resource route is no Submodel grant", []map[string]any{openShells, mixedRoute}, http.StatusForbidden, http.StatusOK},
		{"mixed-resource route preserves independent grants", []map[string]any{openShells, mixedRoute, submodelRule}, http.StatusOK, http.StatusOK},
		{"explicit Superpath ROUTE grant", []map[string]any{openShells, superpathRouteRule(superpathPath(id)+"*", map[string]bool{"$boolean": true})}, http.StatusOK, http.StatusOK},
	} {
		t.Run(test.name, func(t *testing.T) {
			installEnvironmentRules(t, admin, test.rules...)
			status, body := runSuperpathRequest(t, http.MethodGet, "/shells/"+common.EncodeString(id), "", "", editor)
			require.Equal(t, test.directShellCheck, status, body)
			for _, path := range []string{superpathPath(id), superpathPath(id) + "/submodel-elements/Public"} {
				status, body = runSuperpathRequest(t, http.MethodGet, path, "", "", editor)
				require.Equal(t, test.superpathStatus, status, "GET %s: %s", path, body)
			}
		})
	}

	t.Run("shell ROUTE formula does not widen element masks", func(t *testing.T) {
		maskedSubmodels := superpathIDRule("sm", id, "READ")
		maskedSubmodels["FILTER"] = map[string]any{"FRAGMENT": "$sme.Secret#value", "CONDITION": map[string]bool{"$boolean": false}}
		installEnvironmentRules(t, admin, openShells, shellRoute, maskedSubmodels)
		status, body := runSuperpathRequest(t, http.MethodGet, superpathPath(id), "", "", editor)
		require.Equal(t, http.StatusOK, status, body)
		require.Contains(t, body, "public-value")
		require.NotContains(t, body, "secret-value")
	})

	for _, scope := range []string{"aas", "sm"} {
		t.Run("neutral ROUTE preserves "+scope+" mask", func(t *testing.T) {
			route := superpathRouteRule("/shells/*", map[string]bool{"$boolean": true})
			route["FILTER"] = map[string]any{"FRAGMENT": "$" + scope + "#idShort", "CONDITION": superpathIDFormula(scope, "urn:other")}
			installEnvironmentRules(t, admin, route)
			shellStatus, shellBody := runSuperpathRequest(t, http.MethodGet, "/shells/"+common.EncodeString(id), "", "", editor)
			require.Equal(t, http.StatusOK, shellStatus, shellBody)
			status, body := runSuperpathRequest(t, http.MethodGet, superpathPath(id), "", "", editor)
			require.Equal(t, http.StatusOK, status, body)
			if scope == "aas" {
				require.NotContains(t, shellBody, "Product")
				require.Contains(t, body, "Product")
			} else {
				require.Contains(t, shellBody, "Product")
				require.NotContains(t, body, "Product")
			}
		})
	}

	t.Run("PUT and DELETE require UPDATE on the shell", func(t *testing.T) {
		writeSubmodels := superpathFormulaRule("sm", map[string]any{"$regex": []any{map[string]string{"$field": "$sm#id"}, map[string]string{"$strVal": "^" + prefix}}}, "READ", "UPDATE", "DELETE")
		body := fmt.Sprintf(`{"modelType":"Submodel","id":%q,"idShort":"Renamed"}`, id)

		installEnvironmentRules(t, admin, openShells, writeSubmodels)
		status, response := runSuperpathRequest(t, http.MethodPut, superpathPath(id), body, "", editor)
		require.Equal(t, http.StatusForbidden, status, response)
		status, response = runSuperpathRequest(t, http.MethodDelete, superpathPath(id), "", "", editor)
		require.Equal(t, http.StatusForbidden, status, response)

		installEnvironmentRules(t, admin, environmentObjectRule("aas", "*", "READ", "UPDATE"), writeSubmodels)
		status, response = runSuperpathRequest(t, http.MethodPut, superpathPath(id), body, "", editor)
		require.Equal(t, http.StatusNoContent, status, response)
		status, response = runSuperpathRequest(t, http.MethodDelete, superpathPath(id), "", "", editor)
		require.Equal(t, http.StatusNoContent, status, response)
		status, response = runSuperpathRequest(t, http.MethodGet, "/submodels/"+common.EncodeString(id), "", "", admin)
		require.Equal(t, http.StatusNotFound, status, response)
	})
}

func TestDeleteIgnoresResponseMasks(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	for _, test := range []struct {
		name, target, mask, denial string
	}{
		{name: "unmasked control", target: "superpath"},
		{name: "cross-resource mask", target: "superpath", mask: "foreign"},
		{name: "false mask", target: "superpath", mask: "false"},
		{name: "multiple masks", target: "superpath", mask: "list"},
		{name: "direct Submodel", target: "submodel", mask: "foreign"},
		{name: "direct element", target: "element", mask: "list"},
		{name: "superpath element", target: "superpath-element", mask: "foreign"},
		{name: "direct shell", target: "shell", mask: "foreign"},
		{name: "Submodel reference", target: "reference", mask: "list"},
		{name: "formula still required", target: "superpath", mask: "foreign", denial: "formula"},
		{name: "DELETE still required", target: "superpath", mask: "foreign", denial: "delete"},
		{name: "shell UPDATE still required", target: "superpath", mask: "foreign", denial: "shell"},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := fmt.Sprintf("urn:test:delete-mask:%d", time.Now().UnixNano())
			installEnvironmentRules(t, admin)
			requireEnvironmentUpload(t, admin, environmentFixture(id, "Product"), http.StatusOK)
			installEnvironmentRules(t, admin, deleteResponseMaskRules(id, test.mask, test.denial)...)
			if test.mask == "false" {
				status, body := runSuperpathRequest(t, http.MethodGet, superpathPath(id), "", "", editor)
				require.Equal(t, http.StatusOK, status, body)
				require.NotContains(t, body, "Product")
			}
			status, body := runSuperpathRequest(t, http.MethodDelete, deleteResponseMaskPath(id, test.target), "", "", editor)
			if test.denial != "" {
				require.Equal(t, http.StatusForbidden, status, body)
				status, body = runSuperpathRequest(t, http.MethodGet, "/submodels/"+common.EncodeString(id), "", "", admin)
				require.Equal(t, http.StatusOK, status, body)
				return
			}
			require.Equal(t, http.StatusNoContent, status, body)
			require.Empty(t, body)
			assertResponseMaskDeletion(t, id, test.target, admin)
		})
	}
}

func TestSuperpathValuePatchIgnoresResponseMasks(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	for _, test := range []struct {
		name         string
		maskShell    bool
		maskSubmodel bool
		denyUpdate   bool
	}{
		{name: "unmasked control"},
		{name: "cross-resource Submodel mask", maskSubmodel: true},
		{name: "cross-resource shell mask", maskShell: true},
		{name: "UPDATE still required", maskSubmodel: true, denyUpdate: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			id := fmt.Sprintf("urn:test:patch-mask:%d", time.Now().UnixNano())
			installEnvironmentRules(t, admin)
			requireEnvironmentUpload(t, admin, environmentFixture(id, "Product"), http.StatusOK)

			shell := superpathIDRule("aas", id, "READ")
			rights := []string{"READ", "UPDATE"}
			if test.denyUpdate {
				rights = []string{"READ"}
			}
			submodel := superpathIDRule("sm", id, rights...)
			if test.maskShell {
				addResponseMask(shell, "aas", "sm", id, "foreign")
			}
			if test.maskSubmodel {
				addResponseMask(submodel, "sm", "aas", id, "foreign")
			}
			installEnvironmentRules(t, admin, shell, submodel)

			status, body := runSuperpathRequest(t, http.MethodPatch, superpathPath(id)+"/$value", `{"Public":"updated-value"}`, "", editor)
			if test.denyUpdate {
				require.Equal(t, http.StatusForbidden, status, body)
			} else {
				require.Equal(t, http.StatusNoContent, status, body)
				require.Empty(t, body)
			}

			status, body = runSuperpathRequest(t, http.MethodGet, "/submodels/"+common.EncodeString(id)+"/$value", "", "", admin)
			require.Equal(t, http.StatusOK, status, body)
			if test.denyUpdate {
				require.Contains(t, body, "public-value")
			} else {
				require.Contains(t, body, "updated-value")
			}
		})
	}
}

func TestSubmodelPatchOutsideFormulaIsForbidden(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	id := fmt.Sprintf("urn:test:patch-denied:%d", time.Now().UnixNano())
	installEnvironmentRules(t, admin)
	requireEnvironmentUpload(t, admin, environmentFixture(id, "Product"), http.StatusOK)
	formula := map[string]any{"$eq": []any{map[string]string{"$field": "$sm#idShort"}, map[string]string{"$strVal": "Product"}}}
	installEnvironmentRules(t, admin, environmentObjectRule("aas", "*", "READ"), superpathFormulaRule("sm", formula, "READ", "UPDATE"))

	submodelPath := "/submodels/" + common.EncodeString(id)
	body := fmt.Sprintf(`{"modelType":"Submodel","id":%q,"idShort":"Renamed"}`, id)
	for _, path := range []string{submodelPath, submodelPath + "/$metadata", superpathPath(id), superpathPath(id) + "/$metadata"} {
		t.Run(path, func(t *testing.T) {
			status, response := runSuperpathRequest(t, http.MethodPatch, path, body, "", editor)
			require.Equal(t, http.StatusForbidden, status, response)
			status, response = runSuperpathRequest(t, http.MethodGet, submodelPath, "", "", admin)
			require.Equal(t, http.StatusOK, status, response)
			require.NotContains(t, response, "Renamed")
		})
	}
}

func TestMergePatchOnAllRoutes(t *testing.T) {
	admin, _ := superpathTestTokens(t)
	id := fmt.Sprintf("urn:test:merge-patch:%d", time.Now().UnixNano())
	installEnvironmentRules(t, admin)
	requireEnvironmentUpload(t, admin, environmentFixture(id, "Product"), http.StatusOK)
	submodelPath := "/submodels/" + common.EncodeString(id)
	patch := func(t *testing.T, path, body string, expectedStatus int) {
		t.Helper()
		status, response := runSuperpathRequest(t, http.MethodPatch, path+"?level=ignored", body, "", admin)
		require.Equal(t, expectedStatus, status, response)
	}
	for _, path := range []string{submodelPath, superpathPath(id)} {
		for _, suffix := range []string{"", "/$metadata"} {
			for _, route := range []string{path, path + "/submodel-elements/Public"} {
				t.Run(route+suffix, func(t *testing.T) {
					before := requireJSONObject(t, route, admin)
					patch(t, route+suffix, `{"category":"added","description":[{"language":"en","text":"added"}]}`, http.StatusNoContent)
					patch(t, route+suffix, `{"category":"added","modelType":"Capability"}`, http.StatusBadRequest)
					patch(t, route+suffix, `{"category":null}`, http.StatusNoContent)
					after := requireJSONObject(t, route, admin)
					require.Contains(t, after, "description")
					require.NotContains(t, after, "category")
					patch(t, route+suffix, `{"description":null}`, http.StatusNoContent)
					require.Equal(t, before, requireJSONObject(t, route, admin))
				})
			}
			t.Run("rename "+path+suffix, func(t *testing.T) {
				patch(t, path+"/submodel-elements/Public"+suffix, `{"idShort":"Renamed"}`, http.StatusNoContent)
				require.Equal(t, "public-value", requireJSONObject(t, path+"/submodel-elements/Renamed", admin)["value"])
				patch(t, path+"/submodel-elements/Renamed"+suffix, `{"idShort":"Public"}`, http.StatusNoContent)
			})
		}
	}
}

func TestMergePatchFollowsAccessRules(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	id := fmt.Sprintf("urn:test:merge-patch-rules:%d", time.Now().UnixNano())
	installEnvironmentRules(t, admin)
	environment := environmentFixture(id, "Product")
	environment["submodels"].([]any)[0].(map[string]any)["submodelElements"] = []any{
		map[string]any{"modelType": "Property", "idShort": "Public", "category": "old", "valueType": "xs:string", "value": "hidden-value"},
	}
	requireEnvironmentUpload(t, admin, environment, http.StatusOK)
	shell := superpathIDRule("aas", id, "READ", "UPDATE")
	submodelPath := "/submodels/" + common.EncodeString(id)
	paths := []string{submodelPath, superpathPath(id)}

	t.Run("hidden value is kept and not returned", func(t *testing.T) {
		submodel := superpathIDRule("sm", id, "READ", "UPDATE")
		submodel["FILTER"] = map[string]any{"FRAGMENT": "$sme.Public#value", "CONDITION": map[string]bool{"$boolean": false}}
		installEnvironmentRules(t, admin, shell, submodel)
		for _, path := range paths {
			require.NotContains(t, requireJSONObject(t, path+"/submodel-elements/Public", editor), "value")
			requirePatchesKeepHiddenValue(t, path, submodelPath, editor, admin)
		}
	})

	t.Run("caller without UPDATE learns nothing about the merge", func(t *testing.T) {
		installEnvironmentRules(t, admin, shell, superpathIDRule("sm", id, "READ"))
		for _, path := range paths {
			for _, suffix := range []string{"", "/$metadata"} {
				requirePatchesForbidden(t, path+"/submodel-elements/Public"+suffix, editor)
			}
		}
	})

	t.Run("rename out of the allowed elements is rolled back", func(t *testing.T) {
		formula := map[string]any{"$eq": []any{map[string]string{"$field": "$sme.Public#idShort"}, map[string]string{"$strVal": "Public"}}}
		installEnvironmentRules(t, admin, environmentObjectRule("aas", "*", "READ"), superpathFormulaRule("sm", formula, "READ", "UPDATE"))
		for _, path := range paths {
			for _, suffix := range []string{"", "/$metadata"} {
				status, response := runSuperpathRequest(t, http.MethodPatch, path+"/submodel-elements/Public"+suffix, `{"idShort":"Moved"}`, "", editor)
				require.Equal(t, http.StatusForbidden, status, response)
				require.Equal(t, "hidden-value", requireJSONObject(t, submodelPath+"/submodel-elements/Public", admin)["value"])
			}
		}
	})
}

// TestMergePatchRenameKeepsAccessRules checks that a rename cannot move stored
// data out of a rule that hides an element by name, or into one that grants it.
func TestMergePatchRenameKeepsAccessRules(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	id := fmt.Sprintf("urn:test:merge-patch-rename:%d", time.Now().UnixNano())
	installEnvironmentRules(t, admin)
	requireEnvironmentUpload(t, admin, environmentFixture(id, "Product"), http.StatusOK)
	hidden := map[string]bool{"$boolean": false}
	shell := superpathIDRule("aas", id, "READ", "UPDATE")
	filtered := func(fragment string) map[string]any {
		rule := superpathIDRule("sm", id, "READ", "UPDATE")
		rule["FILTER"] = map[string]any{"FRAGMENT": fragment, "CONDITION": hidden}
		return rule
	}
	readPublic := environmentObjectRule("sm", id, "READ")
	readPublic["OBJECTS"] = []any{map[string]string{"REFERABLE": fmt.Sprintf("$sme(%q).Public", id)}}

	readRoute := func(suffix string) map[string]any {
		return superpathRouteRule("/submodels/"+common.EncodeString(id)+suffix, map[string]any{"$boolean": true})
	}

	route := func(suffix string, rights ...string) map[string]any {
		rule := readRoute("/submodel-elements/" + suffix)
		rule["ACL"] = environmentObjectRule("sm", "*", rights...)["ACL"]
		return rule
	}
	readAll := environmentObjectRule("sm", "*", "READ")
	later := map[string]any{"$ge": []any{map[string]any{"$attribute": map[string]string{"GLOBAL": "UTCNOW"}}, map[string]string{"$dateTimeVal": "2999-01-01T00:00:00Z"}}}
	readPublicLater := maps.Clone(readPublic)
	readPublicLater["FORMULA"] = later
	hiddenLater := superpathIDRule("sm", id, "READ", "UPDATE")
	hiddenLater["FILTER"] = map[string]any{"FRAGMENT": "$sme.Secret#value", "CONDITION": map[string]any{"$not": later}}

	for name, test := range map[string]struct {
		rules  []map[string]any
		status int
	}{
		"value hidden by name":      {[]map[string]any{shell, filtered("$sme.Secret#value")}, http.StatusForbidden},
		"element hidden by name":    {[]map[string]any{shell, filtered("$sme.Secret")}, http.StatusForbidden},
		"read granted by name":      {[]map[string]any{shell, superpathIDRule("sm", id, "UPDATE"), readPublic}, http.StatusForbidden},
		"values hidden for all":     {[]map[string]any{shell, filtered("$sme#value")}, http.StatusNoContent},
		"read granted by name end":  {[]map[string]any{shell, superpathIDRule("sm", id, "UPDATE"), readRoute("/submodel-elements/*Public")}, http.StatusForbidden},
		"attachment read by name":   {[]map[string]any{shell, superpathIDRule("sm", id, "UPDATE"), readRoute(""), readRoute("/submodel-elements/Free/attachment")}, http.StatusForbidden},
		"read of all elements":      {[]map[string]any{shell, superpathIDRule("sm", id, "UPDATE"), readRoute("/*"), readRoute("/submodel-elements/Free")}, http.StatusNoContent},
		"value writable by name":    {[]map[string]any{shell, readAll, superpathIDRule("sm", id, "READ"), route("*/$metadata", "UPDATE"), route("Secret", "UPDATE"), route("Free/$value", "UPDATE")}, http.StatusForbidden},
		"children created by name":  {[]map[string]any{shell, superpathIDRule("sm", id, "READ", "UPDATE"), route("Free", "CREATE")}, http.StatusForbidden},
		"read by name later":        {[]map[string]any{shell, superpathIDRule("sm", id, "UPDATE"), readPublicLater}, http.StatusForbidden},
		"value hidden later":        {[]map[string]any{shell, hiddenLater}, http.StatusForbidden},
		"unrestricted second grant": {[]map[string]any{shell, filtered("$sme.Secret#value"), environmentObjectRule("sm", "*", "READ")}, http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			installEnvironmentRules(t, admin, test.rules...)
			requireRenameStatus(t, id, editor, admin, test.status)
		})
	}
}

func requireRenameStatus(t *testing.T, id, editor, admin string, expected int) {
	t.Helper()
	submodelPath := "/submodels/" + common.EncodeString(id)
	for _, path := range []string{submodelPath, superpathPath(id)} {
		for _, suffix := range []string{"", "/$metadata"} {
			before := requireJSONObject(t, submodelPath, admin)
			status, response := runSuperpathRequest(t, http.MethodPatch, path+"/submodel-elements/Secret"+suffix, `{"idShort":"Free"}`, "", editor)
			require.Equal(t, expected, status, response)
			if expected == http.StatusNoContent {
				status, response = runSuperpathRequest(t, http.MethodPatch, path+"/submodel-elements/Free"+suffix, `{"idShort":"Secret"}`, "", editor)
				require.Equal(t, http.StatusNoContent, status, response)
			}
			require.Equal(t, before, requireJSONObject(t, submodelPath, admin))
		}
	}
}

func requirePatchesKeepHiddenValue(t *testing.T, path, submodelPath, editor, admin string) {
	t.Helper()
	for body, expectedStatus := range map[string]int{
		`{"category":null}`: http.StatusNoContent, `{"category":"new"}`: http.StatusNoContent,
		`{"idShort":"Public","description":null}`: http.StatusNoContent, `{"valueType":null}`: http.StatusBadRequest,
		`{"valueType":"xs:boolean"}`: http.StatusBadRequest,
	} {
		status, response := runSuperpathRequest(t, http.MethodPatch, path+"/submodel-elements/Public", body, "", editor)
		require.Equal(t, expectedStatus, status, response)
		require.NotContains(t, response, "hidden-value")
		require.Equal(t, "hidden-value", requireJSONObject(t, submodelPath+"/submodel-elements/Public", admin)["value"])
	}
}

func requirePatchesForbidden(t *testing.T, path, token string) {
	t.Helper()
	for _, body := range []string{`{"idShort":"Moved"}`, `{"valueType":null}`, `{"valueType":"xs:boolean"}`} {
		status, response := runSuperpathRequest(t, http.MethodPatch, path, body, "", token)
		require.Equal(t, http.StatusForbidden, status, response)
	}
}

func requireJSONObject(t *testing.T, path, token string) map[string]any {
	t.Helper()
	status, body := runSuperpathRequest(t, http.MethodGet, path, "", "", token)
	require.Equal(t, http.StatusOK, status, body)
	var object map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &object))
	return object
}

func TestRangeBoundsFollowAccessRules(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	id := fmt.Sprintf("urn:test:range-bounds:%d", time.Now().UnixNano())
	installEnvironmentRules(t, admin)
	environment := environmentFixture(id, "Product")
	environment["submodels"].([]any)[0].(map[string]any)["submodelElements"] = []any{
		map[string]any{"modelType": "Range", "idShort": "Limits", "valueType": "xs:string", "min": "lower-bound", "max": "upper-bound"},
		map[string]any{"modelType": "Range", "idShort": "Open", "valueType": "xs:string", "min": "open-lower", "max": "open-upper"},
	}
	requireEnvironmentUpload(t, admin, environment, http.StatusOK)
	hidden := func(fragment string) map[string]any {
		return map[string]any{"FRAGMENT": fragment, "CONDITION": map[string]bool{"$boolean": false}}
	}
	shell := superpathIDRule("aas", id, "READ", "UPDATE")
	submodelPath := "/submodels/" + common.EncodeString(id)

	t.Run("value FILTER hides the bounds", func(t *testing.T) {
		submodel := superpathIDRule("sm", id, "READ")
		submodel["FILTER"] = hidden("$sme.Limits#value")
		installEnvironmentRules(t, admin, shell, submodel)
		for _, path := range []string{submodelPath, superpathPath(id)} {
			requireLimitsHidden(t, path, editor)
		}
		query := fmt.Sprintf(`{"$condition":{"$eq":[{"$field":"$sm#id"},{"$strVal":%q}]}}`, id)
		for path, request := range map[string][2]string{"/submodels": {http.MethodGet, ""}, "/query/submodels": {http.MethodPost, query}} {
			status, body := runSuperpathRequest(t, request[0], path, request[1], "", editor)
			require.Equal(t, http.StatusOK, status, body)
			require.Contains(t, body, "open-lower", path)
			require.NotContains(t, body, "er-bound", path)
		}
	})

	hiddenElement := superpathIDRule("sm", id, "READ", "UPDATE")
	hiddenElement["FILTER"] = hidden("$sme.Limits")
	for name, submodel := range map[string]map[string]any{
		"without READ": superpathIDRule("sm", id, "UPDATE"), "hidden element": hiddenElement,
	} {
		t.Run("valueType error omits the stored bounds "+name, func(t *testing.T) {
			installEnvironmentRules(t, admin, shell, submodel)
			for _, path := range []string{submodelPath, superpathPath(id)} {
				requireValueTypeErrorWithoutBounds(t, path, editor)
			}
		})
	}
}

func requireLimitsHidden(t *testing.T, path, token string) {
	t.Helper()
	for suffix, showsOpenRange := range map[string]bool{
		"": true, "/$value": true, "/submodel-elements": true, "/submodel-elements/$value": true,
		"/submodel-elements/Limits": false, "/submodel-elements/Limits/$value": false,
	} {
		status, body := runSuperpathRequest(t, http.MethodGet, path+suffix, "", "", token)
		require.Equal(t, http.StatusOK, status, body)
		require.NotContains(t, body, "er-bound", path+suffix)
		require.Equal(t, showsOpenRange, strings.Contains(body, "open-lower") && strings.Contains(body, "open-upper"), path+suffix)
	}
}

func requireValueTypeErrorWithoutBounds(t *testing.T, path, token string) {
	t.Helper()
	for _, bound := range []string{"", `,"min":"true"`} {
		patch := `{"modelType":"Range","idShort":"Limits","valueType":"xs:boolean"` + bound + `}`
		status, body := runSuperpathRequest(t, http.MethodPatch, path+"/submodel-elements/Limits", patch, "", token)
		require.Equal(t, http.StatusBadRequest, status, body)
		require.Contains(t, body, "not consistent with xs:boolean")
		require.NotContains(t, body, "er-bound")
	}
}

func superpathTestTokens(t *testing.T) (string, string) {
	t.Helper()
	provider := testenv.NewPasswordGrantTokenProvider(testKeycloakTokenURL, "basyx-ui", 10*time.Second)
	admin, err := provider.GetAccessToken(&testenv.TokenCredentials{User: "admin", Password: "pwd"})
	require.NoError(t, err)
	editor, err := provider.GetAccessToken(&testenv.TokenCredentials{User: "userx", Password: "pwd"})
	require.NoError(t, err)
	original := activePolicyVersionID(t, admin)
	t.Cleanup(func() {
		restored := clonePolicyVersion(t, original, admin)
		validatePolicyVersion(t, restored, admin)
		activatePolicyVersion(t, restored, admin)
	})
	return admin, editor
}

func deleteResponseMaskRules(id, mask, denial string) []map[string]any {
	shellRights := []string{"READ", "UPDATE", "DELETE"}
	submodelRights := []string{"READ", "DELETE"}
	if denial == "shell" {
		shellRights = []string{"READ"}
	}
	if denial == "delete" {
		submodelRights = []string{"READ"}
	}
	shell := superpathIDRule("aas", id, shellRights...)
	submodel := superpathIDRule("sm", id, submodelRights...)
	if denial == "formula" {
		submodel["FORMULA"] = map[string]bool{"$boolean": false}
	}
	addResponseMask(shell, "aas", "sm", id, mask)
	addResponseMask(submodel, "sm", "aas", id, mask)
	return []map[string]any{shell, submodel}
}

func addResponseMask(rule map[string]any, scope, other, id, mask string) {
	filter := map[string]any{"FRAGMENT": "$" + scope + "#idShort", "CONDITION": superpathIDFormula(other, id)}
	switch mask {
	case "foreign":
		rule["FILTER"] = filter
	case "false":
		filter["CONDITION"] = map[string]bool{"$boolean": false}
		rule["FILTER"] = filter
	case "list":
		rule["FILTERLIST"] = []any{filter, map[string]any{
			"FRAGMENT": "$sme.Public#value", "CONDITION": map[string]bool{"$boolean": false},
		}}
	}
}

func deleteResponseMaskPath(id, target string) string {
	encoded := common.EncodeString(id)
	switch target {
	case "superpath":
		return superpathPath(id)
	case "superpath-element":
		return superpathPath(id) + "/submodel-elements/Public"
	case "element":
		return "/submodels/" + encoded + "/submodel-elements/Public"
	case "shell":
		return "/shells/" + encoded
	case "reference":
		return "/shells/" + encoded + "/submodel-refs/" + encoded
	default:
		return "/submodels/" + encoded
	}
}

func assertResponseMaskDeletion(t *testing.T, id, target, admin string) {
	t.Helper()
	if target == "reference" {
		status, body := runSuperpathRequest(t, http.MethodGet, "/shells/"+common.EncodeString(id), "", "", admin)
		require.Equal(t, http.StatusOK, status, body)
		var shell map[string]any
		require.NoError(t, json.Unmarshal([]byte(body), &shell))
		require.Empty(t, shell["submodels"])
		return
	}
	if target == "superpath" {
		target = "submodel"
	}
	status, body := runSuperpathRequest(t, http.MethodGet, deleteResponseMaskPath(id, target), "", "", admin)
	require.Equal(t, http.StatusNotFound, status, body)
}

func superpathPath(id string) string {
	return "/shells/" + common.EncodeString(id) + "/submodels/" + common.EncodeString(id)
}

func superpathIDRule(scope, id string, rights ...string) map[string]any {
	return superpathFormulaRule(scope, superpathIDFormula(scope, id), rights...)
}

func superpathIDFormula(scope, id string) map[string]any {
	return map[string]any{"$eq": []any{map[string]string{"$field": "$" + scope + "#id"}, map[string]string{"$strVal": id}}}
}

func superpathRouteRule(route string, formula any) map[string]any {
	rule := environmentObjectRule("aas", "*", "READ")
	rule["OBJECTS"] = []any{map[string]string{"ROUTE": route}}
	rule["FORMULA"] = formula
	return rule
}

func superpathFormulaRule(scope string, formula map[string]any, rights ...string) map[string]any {
	rule := environmentObjectRule(scope, "*", rights...)
	rule["FORMULA"] = formula
	return rule
}
