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
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var ownedFileContent = []byte("owned-file-content")

// TestFileCannotTakeManagedValueOfAnotherFile covers write paths outside the
// Submodel reconciliation: a File that sends another File's managed value is
// stored without a value, and the owner keeps its attachment.
func TestFileCannotTakeManagedValueOfAnotherFile(t *testing.T) {
	cases := []struct {
		name   string
		target string
		write  func(t *testing.T, endpoint string, managedValue string) (int, []byte)
	}{
		{"PutLeaf", "Qq", func(t *testing.T, endpoint string, managedValue string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPut, endpoint+"/submodel-elements/Qq", textFileElement("Qq", managedValue))
		}},
		{"PatchLeaf", "Qq", func(t *testing.T, endpoint string, managedValue string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPatch, endpoint+"/submodel-elements/Qq", textFileElement("Qq", managedValue))
		}},
		{"PatchElementValueOnly", "Qq", func(t *testing.T, endpoint string, managedValue string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPatch, endpoint+"/submodel-elements/Qq/$value", textFileValue(managedValue))
		}},
		{"PatchSubmodelValueOnly", "Qq", func(t *testing.T, endpoint string, managedValue string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPatch, endpoint+"/$value", map[string]any{"Qq": textFileValue(managedValue)})
		}},
		{"PostTopLevel", "Rr", func(t *testing.T, endpoint string, managedValue string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPost, endpoint+"/submodel-elements", textFileElement("Rr", managedValue))
		}},
		{"PostByPath", "Coll.Rr", func(t *testing.T, endpoint string, managedValue string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPost, endpoint+"/submodel-elements/Coll", textFileElement("Rr", managedValue))
		}},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			endpoint, managedValue := createSubmodelWithOwnedFile(t)
			status, body := testCase.write(t, endpoint, managedValue)
			require.Contains(t, []int{http.StatusNoContent, http.StatusCreated}, status, "response=%s", string(body))

			require.Empty(t, optionalFileElementValue(t, endpoint+"/submodel-elements/"+testCase.target))
			status, body = mustRequestJSON(t, http.MethodGet, endpoint+"/submodel-elements/"+testCase.target+"/attachment", nil)
			require.Equal(t, http.StatusNotFound, status, "response=%s", string(body))
			assertOwnedFileIntact(t, endpoint, managedValue)
		})
	}
}

func TestFileKeepsItsOwnManagedValueOnLeafWrites(t *testing.T) {
	endpoint, managedValue := createSubmodelWithOwnedFile(t)

	status, body := mustRequestJSON(t, http.MethodPut, endpoint+"/submodel-elements/Pp", textFileElement("Pp", managedValue))
	require.Equal(t, http.StatusNoContent, status, "response=%s", string(body))
	assertOwnedFileIntact(t, endpoint, managedValue)

	status, body = mustRequestJSON(t, http.MethodPatch, endpoint+"/submodel-elements/Pp/$value", textFileValue(managedValue))
	require.Equal(t, http.StatusNoContent, status, "response=%s", string(body))
	assertOwnedFileIntact(t, endpoint, managedValue)
}

func createSubmodelWithOwnedFile(t *testing.T) (string, string) {
	t.Helper()
	submodelID := fmt.Sprintf("urn:basyx:integration:file-owner-%d", time.Now().UnixNano())
	endpoint := submodelRepositoryBaseURL + "/submodels/" + base64.RawURLEncoding.EncodeToString([]byte(submodelID))
	payload := fileReplacementSubmodelPayload(submodelID, []string{"Pp", "Qq"})
	payload["submodelElements"] = append(payload["submodelElements"].([]any), map[string]any{
		"idShort": "Coll", "modelType": "SubmodelElementCollection", "value": []any{},
	})
	status, body := mustRequestJSON(t, http.MethodPost, submodelRepositoryBaseURL+"/submodels", payload)
	require.Equal(t, http.StatusCreated, status, "response=%s", string(body))
	t.Cleanup(func() { _, _, _ = requestJSON(http.MethodDelete, endpoint, nil) })

	filePath := createTemporaryBinaryTestFile(t, "owned.txt", ownedFileContent)
	status, err := uploadFileAttachment(endpoint+"/submodel-elements/Pp/attachment", filePath, "owned.txt")
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, status)
	managedValue := getFileElementValue(t, endpoint+"/submodel-elements/Pp")
	require.Regexp(t, `^/aasx/files/[^/]+/owned\.txt$`, managedValue)
	return endpoint, managedValue
}

func assertOwnedFileIntact(t *testing.T, endpoint string, managedValue string) {
	t.Helper()
	require.Equal(t, managedValue, getFileElementValue(t, endpoint+"/submodel-elements/Pp"))
	content, _, status, err := downloadFileAttachment(endpoint + "/submodel-elements/Pp/attachment")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, ownedFileContent, content)
}

func optionalFileElementValue(t *testing.T, endpoint string) string {
	t.Helper()
	status, body := mustRequestJSON(t, http.MethodGet, endpoint, nil)
	require.Equal(t, http.StatusOK, status, "response=%s", string(body))
	var element map[string]any
	require.NoError(t, json.Unmarshal(body, &element))
	value, _ := element["value"].(string)
	return value
}

func mustRequestJSON(t *testing.T, method string, endpoint string, payload any) (int, []byte) {
	t.Helper()
	status, body, err := requestJSON(method, endpoint, payload)
	require.NoError(t, err)
	return status, body
}

func textFileElement(idShort string, value string) map[string]any {
	return map[string]any{"idShort": idShort, "modelType": "File", "contentType": "text/plain", "value": value}
}

func textFileValue(value string) map[string]any {
	return map[string]any{"contentType": "text/plain", "value": value}
}
