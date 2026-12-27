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
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/stretchr/testify/require"
)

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
		map[string]any{"modelType": "SubmodelElementList", "idShort": "List", "orderRelevant": false, "typeValueListElement": "Property", "valueTypeListElement": "xs:string", "semanticIdListElement": reference("urn:item"), "value": []any{map[string]any{"modelType": "Property", "valueType": "xs:string", "value": "1"}}},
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
		"embeddedDataSpecifications": []any{map[string]any{
			"dataSpecification": metadataTestExternalReference("urn:specification"),
			"dataSpecificationContent": map[string]any{
				"modelType": "DataSpecificationIec61360", "preferredName": []any{map[string]any{"language": "en", "text": "name"}},
			},
		}},
		"extensions": []any{map[string]any{"name": "extension", "valueType": "xs:string", "value": "1"}},
	}
}

// requireNullRejectedForEachField patches every field to null on its own and
// expects 400 and an unchanged stored state.
func requireNullRejectedForEachField(t *testing.T, endpoint string, fields map[string]any) {
	t.Helper()
	read := endpoint + "?extent=withBlobValue"
	stored := getJSONMap(t, read)
	for field := range fields {
		t.Run(field, func(t *testing.T) {
			require.Contains(t, stored, field)
			patch := maps.Clone(stored)
			patch[field] = nil
			sendJSONExpectingStatus(t, http.MethodPatch, endpoint, patch, http.StatusBadRequest)
			require.Equal(t, stored, getJSONMap(t, read))
		})
	}
	sendJSONExpectingStatus(t, http.MethodPatch, endpoint, stored, http.StatusNoContent)
	require.Equal(t, stored, getJSONMap(t, read))
}

func TestPatchRejectsNullFields(t *testing.T) {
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
				requireNullRejectedForEachField(t, elementsURL+"/"+fields["idShort"].(string), fields)
			})
		}
		t.Run(baseURL+"/Submodel", func(t *testing.T) {
			requireNullRejectedForEachField(t, baseURL+"/submodels/"+common.EncodeString(submodelID), submodelFields)
		})
		t.Run(baseURL+"/nested", func(t *testing.T) {
			for _, nested := range []map[string]any{
				{"semanticId": map[string]any{"type": "ExternalReference", "referredSemanticId": nil}},
				{"qualifiers": []any{map[string]any{"type": "qualifier", "valueType": "xs:string", "value": nil}}},
			} {
				patch := map[string]any{"modelType": "Property", "idShort": "Prop", "valueType": "xs:int"}
				maps.Copy(patch, nested)
				sendJSONExpectingStatus(t, http.MethodPatch, elementsURL+"/Prop", patch, http.StatusBadRequest)
			}
		})
	}
}
