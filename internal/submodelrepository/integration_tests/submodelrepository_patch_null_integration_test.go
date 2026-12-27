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
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/stretchr/testify/require"
)

// patchRequiredFields cannot be cleared: the metamodel requires them, a PATCH
// never renames an element, and the database requires an entityType.
var patchRequiredFields = []string{"modelType", "id", "idShort", "valueType", "typeValueListElement", "entityType", "observed", "direction", "state"}

func patchNullTestElements() []any {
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
		map[string]any{"modelType": "SubmodelElementList", "idShort": "List", "typeValueListElement": "Property", "valueTypeListElement": "xs:string", "semanticIdListElement": reference("urn:item"), "value": []any{map[string]any{"modelType": "Property", "valueType": "xs:string", "value": "1"}}},
	}
	for _, element := range elements {
		maps.Copy(element.(map[string]any), patchNullTestMetadata())
	}
	return elements
}

func patchNullTestMetadata() map[string]any {
	return map[string]any{
		"category":                "CONSTANT",
		"displayName":             []any{map[string]any{"language": "en", "text": "name"}},
		"description":             []any{map[string]any{"language": "en", "text": "description"}},
		"semanticId":              metadataTestExternalReference("urn:semantic"),
		"supplementalSemanticIds": []any{metadataTestExternalReference("urn:supplemental")},
		"qualifiers":              []any{map[string]any{"type": "qualifier", "valueType": "xs:string", "value": "1"}},
		"extensions":              []any{map[string]any{"name": "extension", "valueType": "xs:string", "value": "1"}},
	}
}

// requireNullClearsEachField patches every optional field to null on its own
// and expects that this field is gone and nothing else changed.
func requireNullClearsEachField(t *testing.T, endpoint string, fields map[string]any) {
	t.Helper()
	read := endpoint + "?extent=withBlobValue"
	stored := getJSONMap(t, read)
	for field := range fields {
		require.Contains(t, stored, field)
		if slices.Contains(patchRequiredFields, field) {
			continue
		}
		t.Run(field, func(t *testing.T) {
			patch := map[string]any{field: nil}
			for _, required := range patchRequiredFields {
				if requiredValue, present := stored[required]; present {
					patch[required] = requiredValue
				}
			}
			sendJSONExpectingStatus(t, http.MethodPatch, endpoint, patch, http.StatusNoContent)

			expected := maps.Clone(stored)
			delete(expected, field)
			require.Equal(t, expected, getJSONMap(t, read))

			sendJSONExpectingStatus(t, http.MethodPut, endpoint, stored, http.StatusNoContent)
			require.Equal(t, stored, getJSONMap(t, read))
		})
	}
}

func TestPatchNullClearsOptionalFields(t *testing.T) {
	for _, baseURL := range propertyPatchEndpoints() {
		submodelFields := patchNullTestMetadata()
		maps.Copy(submodelFields, map[string]any{
			"idShort": "PatchNull", "kind": "Template", "administration": map[string]any{"version": "1", "revision": "2"},
			"submodelElements": patchNullTestElements(),
		})
		submodelID, elementsURL := createMetadataTestSubmodel(t, baseURL, "patch-null", func(submodelID string) map[string]any {
			payload := maps.Clone(submodelFields)
			payload["modelType"], payload["id"] = "Submodel", submodelID
			return payload
		})
		for _, element := range patchNullTestElements() {
			fields := element.(map[string]any)
			t.Run(baseURL+"/"+fields["modelType"].(string), func(t *testing.T) {
				requireNullClearsEachField(t, elementsURL+"/"+fields["idShort"].(string), fields)
			})
		}
		t.Run(baseURL+"/Submodel", func(t *testing.T) {
			submodelURL := baseURL + "/submodels/" + common.EncodeString(submodelID)
			requireNullClearsEachField(t, submodelURL, submodelFields)

			sendJSONExpectingStatus(t, http.MethodPatch, submodelURL, map[string]any{"modelType": "Submodel", "id": submodelID, "idShort": nil}, http.StatusNoContent)
			require.NotContains(t, getJSONMap(t, submodelURL), "idShort")
		})
	}
}

func TestPatchNullKeepsElementNameAndRequiredFields(t *testing.T) {
	_, elementsURL := createMetadataTestSubmodel(t, submodelRepositoryBaseURL, "patch-null-required", func(submodelID string) map[string]any {
		return map[string]any{"modelType": "Submodel", "id": submodelID, "submodelElements": patchNullTestElements()}
	})
	endpoint := elementsURL + "/Prop"
	expected := getJSONMap(t, endpoint)

	sendJSONExpectingStatus(t, http.MethodPatch, endpoint, map[string]any{"modelType": "Property", "idShort": "Prop", "valueType": nil}, http.StatusBadRequest)
	require.Equal(t, expected, getJSONMap(t, endpoint))
	sendJSONExpectingStatus(t, http.MethodPatch, elementsURL+"/Entity", map[string]any{"modelType": "Entity", "idShort": "Entity", "entityType": nil}, http.StatusBadRequest)

	sendJSONExpectingStatus(t, http.MethodPatch, endpoint, map[string]any{"modelType": "Property", "idShort": "Renamed", "valueType": "xs:int", "category": nil}, http.StatusNoContent)
	delete(expected, "category")
	require.Equal(t, expected, getJSONMap(t, endpoint))

	semanticID := metadataTestExternalReference("urn:semantic")
	withReferred := maps.Clone(semanticID)
	withReferred["referredSemanticId"] = metadataTestExternalReference("urn:referred")
	patch := map[string]any{"modelType": "Property", "idShort": "Prop", "valueType": "xs:int", "semanticId": withReferred}
	sendJSONExpectingStatus(t, http.MethodPatch, endpoint, patch, http.StatusNoContent)
	require.Contains(t, getJSONMap(t, endpoint)["semanticId"], "referredSemanticId")
	withReferred["referredSemanticId"] = nil
	sendJSONExpectingStatus(t, http.MethodPatch, endpoint, patch, http.StatusNoContent)
	require.Equal(t, expected, getJSONMap(t, endpoint))
}
