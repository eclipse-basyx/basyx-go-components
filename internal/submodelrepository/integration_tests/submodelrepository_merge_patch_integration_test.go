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
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

func mergePatchTestElements() []any {
	reference := metadataTestExternalReference
	texts := func(text string) []any { return []any{map[string]any{"language": "en", "text": text}} }
	variables := func(idShort string) []any {
		return []any{map[string]any{"value": metadataTestProperty(idShort, "xs:string", "1")}}
	}
	elements := []any{
		map[string]any{"modelType": "Property", "idShort": "Prop", "valueType": "xs:int", "value": "5", "valueId": reference("urn:value")},
		map[string]any{"modelType": "MultiLanguageProperty", "idShort": "Mlp", "value": texts("value"), "valueId": reference("urn:value")},
		map[string]any{"modelType": "Range", "idShort": "Limits", "valueType": "xs:int", "min": "1", "max": "9"},
		map[string]any{"modelType": "Blob", "idShort": "Blob", "contentType": "text/plain", "value": "dmFsdWU="},
		map[string]any{"modelType": "File", "idShort": "File", "contentType": "text/plain", "value": "https://example.com/doc.txt"},
		map[string]any{"modelType": "ReferenceElement", "idShort": "Ref", "value": reference("urn:target")},
		map[string]any{"modelType": "RelationshipElement", "idShort": "Rel", "first": reference("urn:first"), "second": reference("urn:second")},
		map[string]any{"modelType": "AnnotatedRelationshipElement", "idShort": "AnnotatedRel", "first": reference("urn:first"), "second": reference("urn:second"), "annotations": []any{metadataTestProperty("Note", "xs:string", "1")}},
		map[string]any{"modelType": "Entity", "idShort": "Entity", "entityType": "SelfManagedEntity", "globalAssetId": "urn:asset", "specificAssetIds": []any{map[string]any{"name": "serial", "value": "1"}}, "statements": []any{metadataTestProperty("Statement", "xs:string", "1")}},
		map[string]any{"modelType": "BasicEventElement", "idShort": "Event", "observed": reference("urn:observed"), "direction": "output", "state": "on", "messageTopic": "topic", "messageBroker": reference("urn:broker"), "lastUpdate": "2026-01-01T00:00:00Z", "minInterval": "PT1S", "maxInterval": "PT9S"},
		map[string]any{"modelType": "Operation", "idShort": "Operation", "inputVariables": variables("In"), "outputVariables": variables("Out"), "inoutputVariables": variables("InOut")},
		map[string]any{"modelType": "Capability", "idShort": "Capability"},
		map[string]any{"modelType": "SubmodelElementCollection", "idShort": "Collection", "value": []any{metadataTestProperty("Child", "xs:string", "1")}},
		map[string]any{"modelType": "SubmodelElementList", "idShort": "List", "orderRelevant": false, "typeValueListElement": "Property", "valueTypeListElement": "xs:string", "semanticIdListElement": reference("urn:item"), "value": []any{map[string]any{"modelType": "Property", "valueType": "xs:string", "value": "1"}}},
	}
	for _, element := range elements {
		maps.Copy(element.(map[string]any), mergePatchTestMetadata())
	}
	return elements
}

func mergePatchTestMetadata() map[string]any {
	return map[string]any{
		"category":                "CONSTANT",
		"displayName":             []any{map[string]any{"language": "en", "text": "name"}},
		"description":             []any{map[string]any{"language": "en", "text": "description"}},
		"semanticId":              metadataTestExternalReference("urn:semantic"),
		"supplementalSemanticIds": []any{metadataTestExternalReference("urn:supplemental")},
		"qualifiers":              []any{map[string]any{"type": "qualifier", "valueType": "xs:string", "value": "1"}},
		"embeddedDataSpecifications": []any{map[string]any{
			"dataSpecification": metadataTestExternalReference("urn:specification"),
			"dataSpecificationContent": map[string]any{
				"modelType": "DataSpecificationIec61360", "preferredName": []any{map[string]any{"language": "en", "text": "name"}},
			},
		}},
		"extensions": []any{map[string]any{"name": "extension", "valueType": "xs:string", "value": "1"}},
	}
}

// mergePatchMandatoryFields lists the fields that null must not remove. The
// database requires entityType, although the metamodel does not.
var mergePatchMandatoryFields = map[string][]string{
	"Property": {"valueType"}, "Range": {"valueType"},
	"SubmodelElementList": {"typeValueListElement"},
	"BasicEventElement":   {"observed", "direction", "state"},
	"Entity":              {"entityType"},
	"Submodel":            {"id"},
}

func createMergePatchTestSubmodel(t *testing.T, baseURL string) (submodelURL string, elementsURL string) {
	t.Helper()
	submodelID, elementsURL := createMetadataTestSubmodel(t, baseURL, "merge-patch", func(submodelID string) map[string]any {
		payload := mergePatchTestMetadata()
		maps.Copy(payload, map[string]any{
			"modelType": "Submodel", "id": submodelID, "idShort": "MergePatch", "kind": "Template",
			"administration": map[string]any{"version": "1", "revision": "2"}, "submodelElements": mergePatchTestElements(),
		})
		return payload
	})
	return baseURL + "/submodels/" + common.EncodeString(submodelID), elementsURL
}

// requireNullRemovesEachField removes every field on its own and restores it.
func requireNullRemovesEachField(t *testing.T, endpoint string, suffix string) {
	t.Helper()
	read := endpoint + "?extent=withBlobValue"
	complete := getJSONMap(t, read)
	modelType := complete["modelType"].(string)
	mandatory := append([]string{"modelType"}, mergePatchMandatoryFields[modelType]...)
	if modelType != "Submodel" {
		mandatory = append(mandatory, "idShort")
	}
	for field := range getJSONMap(t, endpoint+suffix) {
		t.Run(field, func(t *testing.T) {
			expected, status := maps.Clone(complete), http.StatusNoContent
			if slices.Contains(mandatory, field) {
				status = http.StatusBadRequest
			} else {
				delete(expected, field)
			}
			sendJSONExpectingStatus(t, http.MethodPatch, endpoint+suffix, map[string]any{field: nil}, status)
			require.Equal(t, expected, getJSONMap(t, read))
			sendJSONExpectingStatus(t, http.MethodPatch, endpoint+suffix, map[string]any{field: complete[field]}, http.StatusNoContent)
			require.Equal(t, complete, getJSONMap(t, read))
		})
	}
}

func TestMergePatchNullRemovesFields(t *testing.T) {
	for _, baseURL := range propertyPatchEndpoints() {
		submodelURL, elementsURL := createMergePatchTestSubmodel(t, baseURL)
		for _, suffix := range []string{"", "/$metadata"} {
			for _, element := range mergePatchTestElements() {
				idShort := element.(map[string]any)["idShort"].(string)
				t.Run(baseURL+"/"+idShort+suffix, func(t *testing.T) {
					requireNullRemovesEachField(t, elementsURL+"/"+idShort, suffix)
				})
			}
			t.Run(baseURL+"/Submodel"+suffix, func(t *testing.T) {
				requireNullRemovesEachField(t, submodelURL, suffix)
			})
		}
	}
}

func TestMergePatchMergesObjectsAndKeepsOmittedFields(t *testing.T) {
	submodelURL, elementsURL := createMergePatchTestSubmodel(t, submodelRepositoryBaseURL)
	for _, suffix := range []string{"", "/$metadata"} {
		t.Run("Submodel"+suffix, func(t *testing.T) {
			expected := getJSONMap(t, submodelURL)
			sendJSONExpectingStatus(t, http.MethodPatch, submodelURL+suffix, map[string]any{"administration": map[string]any{"version": "1", "revision": "2"}}, http.StatusNoContent)
			sendJSONExpectingStatus(t, http.MethodPatch, submodelURL+suffix, map[string]any{"administration": map[string]any{"revision": "7"}}, http.StatusNoContent)
			expected["administration"] = map[string]any{"version": "1", "revision": "7"}
			require.Equal(t, expected, getJSONMap(t, submodelURL))

			sendJSONExpectingStatus(t, http.MethodPatch, submodelURL+suffix, map[string]any{"administration": nil}, http.StatusNoContent)
			sendJSONExpectingStatus(t, http.MethodPatch, submodelURL+suffix, map[string]any{"administration": map[string]any{"version": "3", "revision": nil}}, http.StatusNoContent)
			expected["administration"] = map[string]any{"version": "3"}
			require.Equal(t, expected, getJSONMap(t, submodelURL))
		})
		t.Run("Element"+suffix, func(t *testing.T) {
			endpoint := elementsURL + "/Prop"
			expected := getJSONMap(t, endpoint)
			referred := metadataTestExternalReference("urn:referred")
			semanticID := expected["semanticId"].(map[string]any)
			sendJSONExpectingStatus(t, http.MethodPatch, endpoint+suffix, map[string]any{"semanticId": map[string]any{"referredSemanticId": referred}}, http.StatusNoContent)
			require.Contains(t, getJSONMap(t, endpoint)["semanticId"], "referredSemanticId")
			require.Equal(t, semanticID["keys"], getJSONMap(t, endpoint)["semanticId"].(map[string]any)["keys"])
			sendJSONExpectingStatus(t, http.MethodPatch, endpoint+suffix, map[string]any{"semanticId": map[string]any{"referredSemanticId": nil}}, http.StatusNoContent)
			require.Equal(t, expected, getJSONMap(t, endpoint))
		})
	}
}

func TestMergePatchRejectsInvalidResults(t *testing.T) {
	for _, baseURL := range propertyPatchEndpoints() {
		submodelURL, elementsURL := createMergePatchTestSubmodel(t, baseURL)
		submodel := getJSONMap(t, submodelURL)
		for name, test := range map[string]struct {
			endpoint string
			patch    map[string]any
		}{
			"submodel id":             {submodelURL, map[string]any{"id": "urn:other"}},
			"submodel modelType":      {submodelURL, map[string]any{"modelType": "Property"}},
			"metadata submodel id":    {submodelURL + "/$metadata", map[string]any{"id": "urn:other"}},
			"metadata submodel type":  {submodelURL + "/$metadata", map[string]any{"modelType": "Property"}},
			"metadata elements":       {submodelURL + "/$metadata", map[string]any{"submodelElements": []any{}}},
			"metadata null elements":  {submodelURL + "/$metadata", map[string]any{"submodelElements": nil}},
			"unknown field":           {submodelURL, map[string]any{"unknown": "1"}},
			"element modelType":       {elementsURL + "/Prop", map[string]any{"modelType": "Capability"}},
			"metadata element type":   {elementsURL + "/Prop/$metadata", map[string]any{"modelType": "Range"}},
			"metadata value":          {elementsURL + "/Prop/$metadata", map[string]any{"value": "1"}},
			"metadata null value":     {elementsURL + "/Prop/$metadata", map[string]any{"value": nil}},
			"valueType without value": {elementsURL + "/Prop", map[string]any{"valueType": "xs:boolean"}},
			"null inside an array":    {elementsURL + "/Prop", map[string]any{"qualifiers": []any{map[string]any{"type": "q", "valueType": "xs:string", "value": nil}}}},
			"invalid child":           {elementsURL + "/Collection", map[string]any{"value": []any{map[string]any{"modelType": "Property", "idShort": "Child"}}}},
			"child without idShort":   {elementsURL + "/Collection", map[string]any{"value": []any{map[string]any{"modelType": "Capability"}}}},
		} {
			t.Run(baseURL+"/"+name, func(t *testing.T) {
				sendJSONExpectingStatus(t, http.MethodPatch, test.endpoint, test.patch, http.StatusBadRequest)
				require.Equal(t, submodel, getJSONMap(t, submodelURL))
			})
		}
	}
}

// TestMergePatchEmptyValues checks that an empty value replaces the stored one.
func TestMergePatchEmptyValues(t *testing.T) {
	for _, baseURL := range propertyPatchEndpoints() {
		_, elementsURL := createMergePatchTestSubmodel(t, baseURL)
		for _, test := range []struct {
			element, field string
			empty          any
		}{
			{"Blob", "value", ""}, {"Blob", "contentType", ""}, {"Prop", "category", ""}, {"Event", "messageTopic", ""},
			{"Mlp", "value", []any{}}, {"Entity", "specificAssetIds", []any{}}, {"Operation", "inputVariables", []any{}}, {"Prop", "qualifiers", []any{}},
		} {
			endpoint := elementsURL + "/" + test.element
			read := endpoint + "?extent=withBlobValue"
			expected := getJSONMap(t, read)
			delete(expected, test.field)
			sendJSONExpectingStatus(t, http.MethodPatch, endpoint, map[string]any{test.field: test.empty}, http.StatusNoContent)
			actual := getJSONMap(t, read)
			require.Empty(t, actual[test.field], test.element+"/"+test.field)
			delete(actual, test.field)
			require.Equal(t, expected, actual)
		}
	}
}

func TestMergePatchRejectsDuplicateElements(t *testing.T) {
	for _, baseURL := range propertyPatchEndpoints() {
		submodelURL, _ := createMergePatchTestSubmodel(t, baseURL)
		submodel := getJSONMap(t, submodelURL)
		duplicates := []any{metadataTestProperty("Same", "xs:string", "1"), metadataTestProperty("Same", "xs:string", "2")}
		sendJSONExpectingStatus(t, http.MethodPatch, submodelURL, map[string]any{"submodelElements": duplicates}, http.StatusConflict)
		require.Equal(t, submodel, getJSONMap(t, submodelURL))
	}
}

// TestMergePatchStrictVerification checks the merged result, not the patch,
// against the constraints of the metamodel.
func TestMergePatchStrictVerification(t *testing.T) {
	skipWithoutStrictVerificationService(t)
	submodelID, elementsURL := createMetadataTestSubmodel(t, submodelRepositoryStrictBaseURL, "merge-patch-strict", func(submodelID string) map[string]any {
		elements := slices.DeleteFunc(mergePatchTestElements(), func(element any) bool {
			return !slices.Contains([]any{"Prop", "Entity", "List"}, element.(map[string]any)["idShort"])
		})
		delete(elements[1].(map[string]any), "specificAssetIds")
		return map[string]any{
			"modelType": "Submodel", "id": submodelID, "idShort": "MergePatch", "kind": "Template",
			"administration": map[string]any{"version": "1", "revision": "2"}, "submodelElements": elements,
		}
	})
	submodelURL := submodelRepositoryStrictBaseURL + "/submodels/" + common.EncodeString(submodelID)
	submodel := getJSONMap(t, submodelURL)
	for _, suffix := range []string{"", "/$metadata"} {
		for endpoint, patch := range map[string]map[string]any{
			submodelURL:           {"administration": map[string]any{"version": nil}},
			elementsURL + "/List": {"valueTypeListElement": nil},
			elementsURL + "/Prop": {"qualifiers": []any{}},
		} {
			sendJSONExpectingStatus(t, http.MethodPatch, endpoint+suffix, patch, http.StatusBadRequest)
			require.Equal(t, submodel, getJSONMap(t, submodelURL))
		}
		sendJSONExpectingStatus(t, http.MethodPatch, submodelURL+suffix, map[string]any{"administration": map[string]any{"revision": nil}}, http.StatusNoContent)
		sendJSONExpectingStatus(t, http.MethodPatch, submodelURL+suffix, map[string]any{"administration": map[string]any{"revision": "2"}}, http.StatusNoContent)
	}
	sendJSONExpectingStatus(t, http.MethodPatch, elementsURL+"/Entity", map[string]any{"globalAssetId": nil}, http.StatusBadRequest)
	require.Equal(t, submodel, getJSONMap(t, submodelURL))
}

func TestMergePatchListMemberIDShort(t *testing.T) {
	_, elementsURL := createMergePatchTestSubmodel(t, submodelRepositoryBaseURL)
	for _, suffix := range []string{"", "/$metadata"} {
		sendJSONExpectingStatus(t, http.MethodPatch, elementsURL+"/List[0]"+suffix, map[string]any{"idShort": "Named"}, http.StatusNoContent)
		require.Equal(t, "Named", getJSONMap(t, elementsURL+"/List[0]")["idShort"])
		sendJSONExpectingStatus(t, http.MethodPatch, elementsURL+"/List[0]"+suffix, map[string]any{"idShort": nil}, http.StatusNoContent)
		require.NotContains(t, getJSONMap(t, elementsURL+"/List[0]"), "idShort")
		require.Equal(t, "1", getJSONMap(t, elementsURL+"/List[0]")["value"])
	}
}

func TestMergePatchChangesElementPath(t *testing.T) {
	for _, suffix := range []string{"", "/$metadata"} {
		t.Run("rename"+suffix, func(t *testing.T) {
			_, elementsURL := createMergePatchTestSubmodel(t, submodelRepositoryBaseURL)
			for _, element := range mergePatchTestElements() {
				idShort := element.(map[string]any)["idShort"].(string)
				expected := getJSONMap(t, elementsURL+"/"+idShort+"?extent=withBlobValue")
				expected["idShort"] = idShort + "Renamed"
				sendJSONExpectingStatus(t, http.MethodPatch, elementsURL+"/"+idShort+suffix, map[string]any{"idShort": idShort + "Renamed"}, http.StatusNoContent)
				require.Equal(t, expected, getJSONMap(t, elementsURL+"/"+idShort+"Renamed?extent=withBlobValue"))
				sendJSONExpectingStatus(t, http.MethodPatch, elementsURL+"/"+idShort+suffix, map[string]any{"category": "PARAMETER"}, http.StatusNotFound)
			}
			for _, child := range []string{"CollectionRenamed.Child", "EntityRenamed.Statement", "AnnotatedRelRenamed.Note", "ListRenamed[0]"} {
				require.Equal(t, "1", getJSONMap(t, elementsURL+"/"+child)["value"])
			}
			sendJSONExpectingStatus(t, http.MethodPatch, elementsURL+"/CollectionRenamed.Child"+suffix, map[string]any{"idShort": "Moved"}, http.StatusNoContent)
			require.Equal(t, "1", getJSONMap(t, elementsURL+"/CollectionRenamed.Moved")["value"])
			sendJSONExpectingStatus(t, http.MethodPatch, elementsURL+"/PropRenamed"+suffix, map[string]any{"idShort": "MlpRenamed"}, http.StatusConflict)
			require.Equal(t, "5", getJSONMap(t, elementsURL+"/PropRenamed")["value"])
		})
	}

	t.Run("rename and replace children", func(t *testing.T) {
		_, elementsURL := createMergePatchTestSubmodel(t, submodelRepositoryBaseURL)
		sendJSONExpectingStatus(t, http.MethodPatch, elementsURL+"/Collection", map[string]any{
			"idShort": "Other", "category": nil, "value": []any{metadataTestProperty("New", "xs:string", "2")},
		}, http.StatusNoContent)
		require.Equal(t, "2", getJSONMap(t, elementsURL+"/Other.New")["value"])
		require.Len(t, getJSONMap(t, elementsURL+"/Other")["value"], 1)
		require.NotContains(t, getJSONMap(t, elementsURL+"/Other"), "category")
	})
}

func TestMergePatchRequestHandling(t *testing.T) {
	submodelURL, elementsURL := createMergePatchTestSubmodel(t, submodelRepositoryBaseURL)
	for _, endpoint := range []string{submodelURL, submodelURL + "/$metadata", elementsURL + "/Prop", elementsURL + "/Prop/$metadata"} {
		read := strings.TrimSuffix(endpoint, "/$metadata")
		for _, contentType := range []string{"application/merge-patch+json", "application/json"} {
			response := testenv.DoHTTP(t, http.MethodPatch, endpoint+"?level=unknown", []byte(`{"category":"`+strings.TrimPrefix(contentType, "application/")+`"}`), map[string]string{"Content-Type": contentType})
			require.Equal(t, http.StatusNoContent, response.Status, "%s %s", endpoint, contentType)
			require.Equal(t, strings.TrimPrefix(contentType, "application/"), getJSONMap(t, read)["category"])
		}
		for _, body := range []string{`null`, `[]`, `"text"`, `{`, ``} {
			response := testenv.DoHTTP(t, http.MethodPatch, endpoint, []byte(body), map[string]string{"Content-Type": "application/merge-patch+json"})
			require.Equal(t, http.StatusBadRequest, response.Status, "%s %q", endpoint, body)
		}
	}
	for _, endpoint := range []string{submodelRepositoryBaseURL + "/submodels/" + common.EncodeString("urn:missing"), elementsURL + "/Missing"} {
		for _, suffix := range []string{"", "/$metadata"} {
			sendJSONExpectingStatus(t, http.MethodPatch, endpoint+suffix, map[string]any{"category": "PARAMETER"}, http.StatusNotFound)
			sendJSONExpectingStatus(t, http.MethodGet, endpoint, nil, http.StatusNotFound)
		}
	}
}
