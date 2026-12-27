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
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestRegistrySyncUpdatesDescriptorsForChangesInNestedFields changes only fields
// that hold nested objects, which the descriptor comparison once ignored.
func TestRegistrySyncUpdatesDescriptorsForChangesInNestedFields(t *testing.T) {
	resetDatabase(t)
	reference := func(value string) map[string]any {
		return map[string]any{"type": "ExternalReference", "keys": []any{map[string]any{"type": "GlobalReference", "value": value}}}
	}
	send := func(method string, path string, payload any, status int) {
		t.Helper()
		actual, body, err := doAASEnvRawJSONRequest(method, aasEnvBaseURL+path, payload)
		require.NoError(t, err)
		require.Equal(t, status, actual, string(body))
	}
	requireDescriptor := func(path string, outdated string, expected ...string) {
		t.Helper()
		status, body, err := doAASEnvRawJSONRequest(http.MethodGet, aasEnvBaseURL+path, nil)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, status, string(body))
		for _, value := range expected {
			require.Contains(t, string(body), value)
		}
		require.NotContains(t, string(body), outdated)
	}
	id := fmt.Sprintf("https://example.org/nested-fields/%d", time.Now().UnixNano())
	encodedID := encodeAtomicUploadID(id)
	submodelReference := map[string]any{"type": "ModelReference", "keys": []any{map[string]any{"type": "Submodel", "value": id}}}
	submodel := func(semanticID string) map[string]any {
		return map[string]any{"modelType": "Submodel", "id": id, "idShort": "NestedFields", "semanticId": reference(semanticID)}
	}
	shell := func(subject string) map[string]any {
		assetID := map[string]any{"name": "serial", "value": "1", "externalSubjectId": reference(subject)}
		return map[string]any{
			"modelType": "AssetAdministrationShell", "id": id, "idShort": "NestedFields", "submodels": []any{submodelReference},
			"assetInformation": map[string]any{"assetKind": "Instance", "specificAssetIds": []any{assetID}},
		}
	}

	send(http.MethodPost, "/shells", shell("subject-created"), http.StatusCreated)
	send(http.MethodPost, "/submodels", submodel("semantic-created"), http.StatusCreated)
	send(http.MethodPut, "/submodels/"+encodedID, submodel("semantic-put"), http.StatusNoContent)
	requireDescriptor("/submodel-descriptors/"+encodedID, "semantic-created", "semantic-put")
	requireDescriptor("/shell-descriptors/"+encodedID, "semantic-created", "semantic-put")

	send(http.MethodPut, "/shells/"+encodedID, shell("subject-put"), http.StatusNoContent)
	requireDescriptor("/shell-descriptors/"+encodedID, "subject-created", "subject-put", "semantic-put")
	environment, err := json.Marshal(map[string]any{"assetAdministrationShells": []any{shell("subject-uploaded")}})
	require.NoError(t, err)
	uploaded := postConcurrentUpload(concurrentUpload{content: environment, fileName: "nested-fields.json"})
	require.NoError(t, uploaded.err)
	require.Equal(t, http.StatusOK, uploaded.status, uploaded.body)
	requireDescriptor("/shell-descriptors/"+encodedID, "subject-put", "subject-uploaded", "semantic-put")

	withoutReference := shell("subject-uploaded")
	delete(withoutReference, "submodels")
	send(http.MethodPut, "/shells/"+encodedID, withoutReference, http.StatusNoContent)
	requireDescriptor("/shell-descriptors/"+encodedID, "semantic-put", "subject-uploaded")
}
