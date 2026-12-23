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
	"net/http"
	"strings"
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/stretchr/testify/require"
)

func templateListTestList(idShort string, memberCount int) map[string]any {
	list := map[string]any{
		"modelType":            "SubmodelElementList",
		"typeValueListElement": "Property",
		"valueTypeListElement": "xs:int",
	}
	if idShort != "" {
		list["idShort"] = idShort
	}
	if memberCount > 0 {
		members := make([]any, 0, memberCount)
		for range memberCount {
			members = append(members, metadataTestProperty("", "xs:int", "1"))
		}
		list["value"] = members
	}
	return list
}

func templateListTestCollection(idShort string, nestedListMemberCount int) map[string]any {
	return map[string]any{
		"idShort":   idShort,
		"modelType": "SubmodelElementCollection",
		"value":     []any{templateListTestList("Nested", nestedListMemberCount)},
	}
}

func templateListTestSubmodelPayload(kind string, singleListMemberCount int) func(submodelID string) map[string]any {
	return func(submodelID string) map[string]any {
		return map[string]any{
			"id":        submodelID,
			"idShort":   "TemplateListVerification",
			"kind":      kind,
			"modelType": "Submodel",
			"submodelElements": []any{
				templateListTestList("Single", singleListMemberCount),
				templateListTestCollection("Group", 1),
				metadataTestProperty("Untouched", "xs:int", "1"),
			},
		}
	}
}

func submodelURLFromElementsURL(elementsURL string) string {
	return strings.TrimSuffix(elementsURL, "/submodel-elements")
}

func submodelKindPatch(submodelID string, kind string) map[string]any {
	return map[string]any{"id": submodelID, "modelType": "Submodel", "kind": kind}
}

func requireTemplateListAbsent(t *testing.T, endpoint string) {
	t.Helper()
	statusCode, body, err := requestJSON(http.MethodGet, endpoint, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, statusCode, "response=%s", string(body))
}

func deleteExpectingStatus(t *testing.T, endpoint string, expectedStatus int) {
	t.Helper()
	statusCode, body, err := requestJSON(http.MethodDelete, endpoint, nil)
	require.NoError(t, err)
	require.Equal(t, expectedStatus, statusCode, "DELETE %s response=%s", endpoint, string(body))
}

func requireAASd138Rejection(t *testing.T, method string, endpoint string, payload map[string]any) {
	t.Helper()
	statusCode, body, err := requestJSON(method, endpoint, payload)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, statusCode, "%s %s payload=%#v response=%s", method, endpoint, payload, string(body))
	require.Contains(t, string(body), "AASd-138", "response=%s", string(body))
}

func TestTemplateSubmodelElementWritesEnforceAASd138(t *testing.T) {
	skipWithoutStrictVerificationService(t)
	_, elementsURL := createMetadataTestSubmodel(t, submodelRepositoryStrictBaseURL, "aasd138-template", templateListTestSubmodelPayload("Template", 1))
	singleURL := elementsURL + "/Single"
	nestedURL := elementsURL + "/Group.Nested"

	t.Run("rejects a POST of a top-level list without members", func(t *testing.T) {
		requireAASd138Rejection(t, http.MethodPost, elementsURL, templateListTestList("EmptyList", 0))
		requireTemplateListAbsent(t, elementsURL+"/EmptyList")
	})

	t.Run("rejects a POST of a top-level list with two members", func(t *testing.T) {
		requireAASd138Rejection(t, http.MethodPost, elementsURL, templateListTestList("PairList", 2))
		requireTemplateListAbsent(t, elementsURL+"/PairList")
	})

	t.Run("rejects a POST of a collection with a nested list of two members", func(t *testing.T) {
		requireAASd138Rejection(t, http.MethodPost, elementsURL, templateListTestCollection("PairGroup", 2))
		requireTemplateListAbsent(t, elementsURL+"/PairGroup")
	})

	t.Run("rejects a POST of a second member into a list", func(t *testing.T) {
		requireAASd138Rejection(t, http.MethodPost, singleURL, metadataTestProperty("", "xs:int", "2"))
		requireListMemberCount(t, singleURL, 1)
	})

	t.Run("rejects a POST of a list with two members into a collection", func(t *testing.T) {
		requireAASd138Rejection(t, http.MethodPost, elementsURL+"/Group", templateListTestList("PairList", 2))
		requireTemplateListAbsent(t, elementsURL+"/Group.PairList")
	})

	t.Run("rejects a PUT of a list with two members", func(t *testing.T) {
		requireAASd138Rejection(t, http.MethodPut, singleURL, templateListTestList("Single", 2))
		requireListMemberCount(t, singleURL, 1)
	})

	t.Run("rejects a PUT of a list without members", func(t *testing.T) {
		requireAASd138Rejection(t, http.MethodPut, singleURL, templateListTestList("Single", 0))
		requireListMemberCount(t, singleURL, 1)
	})

	t.Run("rejects a PUT that creates a list with two members", func(t *testing.T) {
		requireAASd138Rejection(t, http.MethodPut, elementsURL+"/CreatedPair", templateListTestList("CreatedPair", 2))
		requireTemplateListAbsent(t, elementsURL+"/CreatedPair")
	})

	t.Run("rejects a PUT of a collection with a nested list of two members", func(t *testing.T) {
		requireAASd138Rejection(t, http.MethodPut, elementsURL+"/Group", templateListTestCollection("Group", 2))
		requireListMemberCount(t, nestedURL, 1)
	})

	t.Run("rejects a PATCH of a list with two members", func(t *testing.T) {
		requireAASd138Rejection(t, http.MethodPatch, singleURL, templateListTestList("", 2))
		requireListMemberCount(t, singleURL, 1)
	})

	t.Run("rejects a DELETE of the only member of a list", func(t *testing.T) {
		statusCode, body, err := requestJSON(http.MethodDelete, singleURL+"[0]", nil)
		require.NoError(t, err)
		require.Equal(t, http.StatusBadRequest, statusCode, "response=%s", string(body))
		require.Contains(t, string(body), "AASd-138", "response=%s", string(body))
		requireListMemberCount(t, singleURL, 1)
	})

	t.Run("rejects a DELETE of the only member of a nested list", func(t *testing.T) {
		statusCode, body, err := requestJSON(http.MethodDelete, nestedURL+"[0]", nil)
		require.NoError(t, err)
		require.Equal(t, http.StatusBadRequest, statusCode, "response=%s", string(body))
		requireListMemberCount(t, nestedURL, 1)
	})

	t.Run("accepts writes that keep every list at exactly one member", func(t *testing.T) {
		sendJSONExpectingStatus(t, http.MethodPost, elementsURL, templateListTestList("AddedSingle", 1), http.StatusCreated)
		sendJSONExpectingStatus(t, http.MethodPut, singleURL+"[0]", metadataTestProperty("", "xs:int", "5"), http.StatusNoContent)
		sendJSONExpectingStatus(t, http.MethodPut, elementsURL+"/Group", templateListTestCollection("Group", 1), http.StatusNoContent)
		sendJSONExpectingStatus(t, http.MethodPatch, singleURL, templateListTestList("", 1), http.StatusNoContent)
		sendJSONExpectingStatus(t, http.MethodPut, elementsURL+"/Untouched", metadataTestProperty("Untouched", "xs:int", "2"), http.StatusNoContent)

		requireListMemberCount(t, elementsURL+"/AddedSingle", 1)
		requireListMemberCount(t, singleURL, 1)
		requireListMemberCount(t, nestedURL, 1)
	})

	t.Run("accepts a DELETE of a whole list", func(t *testing.T) {
		deleteExpectingStatus(t, elementsURL+"/AddedSingle", http.StatusNoContent)
		requireTemplateListAbsent(t, elementsURL+"/AddedSingle")
	})
}

func TestInstanceSubmodelElementWritesIgnoreAASd138(t *testing.T) {
	skipWithoutStrictVerificationService(t)
	_, elementsURL := createMetadataTestSubmodel(t, submodelRepositoryStrictBaseURL, "aasd138-instance", templateListTestSubmodelPayload("Instance", 1))
	singleURL := elementsURL + "/Single"

	sendJSONExpectingStatus(t, http.MethodPost, singleURL, metadataTestProperty("", "xs:int", "2"), http.StatusCreated)
	sendJSONExpectingStatus(t, http.MethodPost, elementsURL, templateListTestList("PairList", 2), http.StatusCreated)
	deleteExpectingStatus(t, elementsURL+"/Group.Nested[0]", http.StatusNoContent)

	requireListMemberCount(t, singleURL, 2)
	requireListMemberCount(t, elementsURL+"/PairList", 2)
}

func TestTemplateSubmodelElementWritesSkipAASd138WhenVerificationIsOff(t *testing.T) {
	_, elementsURL := createMetadataTestSubmodel(t, submodelRepositoryBaseURL, "aasd138-off", templateListTestSubmodelPayload("Template", 1))
	singleURL := elementsURL + "/Single"

	sendJSONExpectingStatus(t, http.MethodPost, singleURL, metadataTestProperty("", "xs:int", "2"), http.StatusCreated)
	deleteExpectingStatus(t, elementsURL+"/Group.Nested[0]", http.StatusNoContent)

	requireListMemberCount(t, singleURL, 2)
}

func TestSubmodelKindChangeToTemplateEnforcesAASd138(t *testing.T) {
	skipWithoutStrictVerificationService(t)

	t.Run("rejects a metadata PATCH to Template while a list has two members", func(t *testing.T) {
		submodelID, elementsURL := createMetadataTestSubmodel(t, submodelRepositoryStrictBaseURL, "aasd138-kind-meta", templateListTestSubmodelPayload("Instance", 2))
		submodelURL := submodelURLFromElementsURL(elementsURL)

		requireAASd138Rejection(t, http.MethodPatch, submodelURL+"/$metadata", submodelKindPatch(submodelID, "Template"))
		require.Equal(t, "Instance", getJSONMap(t, submodelURL+"/$metadata")["kind"])
	})

	t.Run("rejects a submodel PATCH without elements to Template while a list has two members", func(t *testing.T) {
		submodelID, elementsURL := createMetadataTestSubmodel(t, submodelRepositoryStrictBaseURL, "aasd138-kind-patch", templateListTestSubmodelPayload("Instance", 2))
		submodelURL := submodelURLFromElementsURL(elementsURL)

		requireAASd138Rejection(t, http.MethodPatch, submodelURL, submodelKindPatch(submodelID, "Template"))
		require.Equal(t, "Instance", getJSONMap(t, submodelURL+"/$metadata")["kind"])
	})

	t.Run("rejects a metadata PATCH to Template while a nested list has no members", func(t *testing.T) {
		submodelID, elementsURL := createMetadataTestSubmodel(t, submodelRepositoryStrictBaseURL, "aasd138-kind-nested", templateListTestSubmodelPayload("Instance", 1))
		submodelURL := submodelURLFromElementsURL(elementsURL)
		deleteExpectingStatus(t, elementsURL+"/Group.Nested[0]", http.StatusNoContent)

		requireAASd138Rejection(t, http.MethodPatch, submodelURL+"/$metadata", submodelKindPatch(submodelID, "Template"))
		require.Equal(t, "Instance", getJSONMap(t, submodelURL+"/$metadata")["kind"])
	})

	for _, role := range []string{"inputVariables", "outputVariables", "inoutputVariables"} {
		t.Run("rejects a metadata PATCH to Template with a two-member list in "+role, func(t *testing.T) {
			submodelID, offElementsURL := createMetadataTestSubmodel(t, submodelRepositoryBaseURL, "aasd138-kind-operation", templateListTestSubmodelPayload("Instance", 1))
			sendJSONExpectingStatus(t, http.MethodPost, offElementsURL+"/Group", map[string]any{
				"idShort":   "Perform",
				"modelType": "Operation",
				role: []any{
					map[string]any{"value": templateListTestCollection("Parameters", 2)},
				},
			}, http.StatusCreated)

			metadataURL := submodelRepositoryStrictBaseURL + "/submodels/" + common.EncodeString(submodelID) + "/$metadata"
			requireAASd138Rejection(t, http.MethodPatch, metadataURL, submodelKindPatch(submodelID, "Template"))
			require.Equal(t, "Instance", getJSONMap(t, metadataURL)["kind"])
		})
	}

	t.Run("rejects a metadata PATCH to Template with a list that omits its value in a nested operation variable", func(t *testing.T) {
		submodelID, offElementsURL := createMetadataTestSubmodel(t, submodelRepositoryBaseURL, "aasd138-kind-empty-operation-list", templateListTestSubmodelPayload("Instance", 1))
		nestedOperation := map[string]any{
			"modelType": "Operation",
			"idShort":   "Nested",
			"outputVariables": []any{
				map[string]any{"value": templateListTestList("Results", 0)},
			},
		}
		sendJSONExpectingStatus(t, http.MethodPost, offElementsURL, map[string]any{
			"modelType": "Operation",
			"idShort":   "Perform",
			"inputVariables": []any{
				map[string]any{"value": nestedOperation},
			},
		}, http.StatusCreated)

		metadataURL := submodelRepositoryStrictBaseURL + "/submodels/" + common.EncodeString(submodelID) + "/$metadata"
		requireAASd138Rejection(t, http.MethodPatch, metadataURL, submodelKindPatch(submodelID, "Template"))
		require.Equal(t, "Instance", getJSONMap(t, metadataURL)["kind"])
	})

	t.Run("accepts a metadata PATCH to Template when every list has one member", func(t *testing.T) {
		submodelID, elementsURL := createMetadataTestSubmodel(t, submodelRepositoryStrictBaseURL, "aasd138-kind-valid", templateListTestSubmodelPayload("Instance", 1))
		submodelURL := submodelURLFromElementsURL(elementsURL)
		sendJSONExpectingStatus(t, http.MethodPost, elementsURL, map[string]any{
			"idShort":   "Perform",
			"modelType": "Operation",
			"outputVariables": []any{
				map[string]any{"value": templateListTestCollection("Results", 1)},
				map[string]any{"value": map[string]any{
					"modelType":   "Blob",
					"idShort":     "Attachment",
					"contentType": "application/octet-stream",
					"value":       "AQID",
				}},
			},
		}, http.StatusCreated)

		sendJSONExpectingStatus(t, http.MethodPatch, submodelURL+"/$metadata", submodelKindPatch(submodelID, "Template"), http.StatusNoContent)
		require.Equal(t, "Template", getJSONMap(t, submodelURL+"/$metadata")["kind"])
	})

	t.Run("accepts a metadata PATCH from Template to Instance", func(t *testing.T) {
		submodelID, elementsURL := createMetadataTestSubmodel(t, submodelRepositoryStrictBaseURL, "aasd138-kind-instance", templateListTestSubmodelPayload("Template", 1))
		submodelURL := submodelURLFromElementsURL(elementsURL)

		sendJSONExpectingStatus(t, http.MethodPatch, submodelURL+"/$metadata", submodelKindPatch(submodelID, "Instance"), http.StatusNoContent)
		require.Equal(t, "Instance", getJSONMap(t, submodelURL+"/$metadata")["kind"])
	})
}

func TestTemplateListViolationOutsideTouchedListsDoesNotBlockWrites(t *testing.T) {
	skipWithoutStrictVerificationService(t)
	submodelID, offElementsURL := createMetadataTestSubmodel(t, submodelRepositoryBaseURL, "aasd138-scope", templateListTestSubmodelPayload("Template", 1))
	sendJSONExpectingStatus(t, http.MethodPost, offElementsURL+"/Single", metadataTestProperty("", "xs:int", "2"), http.StatusCreated)
	sendJSONExpectingStatus(t, http.MethodPost, offElementsURL+"/Single", metadataTestProperty("", "xs:int", "3"), http.StatusCreated)

	strictElementsURL := submodelRepositoryStrictBaseURL + "/submodels/" + common.EncodeString(submodelID) + "/submodel-elements"
	listMetadata := templateListTestList("", 0)
	listMetadata["orderRelevant"] = false
	sendJSONExpectingStatus(t, http.MethodPatch, strictElementsURL+"/Single", listMetadata, http.StatusNoContent)
	require.Equal(t, false, getJSONMap(t, strictElementsURL+"/Single")["orderRelevant"])
	requireListMemberCount(t, strictElementsURL+"/Single", 3)

	sendJSONExpectingStatus(t, http.MethodPut, strictElementsURL+"/Untouched", metadataTestProperty("Untouched", "xs:int", "3"), http.StatusNoContent)
	sendJSONExpectingStatus(t, http.MethodPost, strictElementsURL, templateListTestList("AddedSingle", 1), http.StatusCreated)
	sendJSONExpectingStatus(t, http.MethodPut, strictElementsURL+"/Single[0]", metadataTestProperty("", "xs:int", "4"), http.StatusNoContent)
	sendJSONExpectingStatus(t, http.MethodPatch, strictElementsURL+"/Single[1]", metadataTestProperty("", "xs:int", "5"), http.StatusNoContent)
	deleteExpectingStatus(t, strictElementsURL+"/Single[2]", http.StatusNoContent)

	requireListMemberCount(t, strictElementsURL+"/Single", 2)
}
