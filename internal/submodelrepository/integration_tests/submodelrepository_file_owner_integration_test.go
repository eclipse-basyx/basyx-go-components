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
	"net/http"
	"testing"

	"github.com/stretchr/testify/require"
)

type ownedFileWrite struct {
	name   string
	target string
	write  func(t *testing.T, submodel managedFileSubmodel, value string) (int, []byte)
}

// TestFileCannotTakeManagedValueOfAnotherFile covers write paths outside the
// Submodel reconciliation: a File that sends another File's managed value is
// stored without a value, and the owner keeps its attachment.
func TestFileCannotTakeManagedValueOfAnotherFile(t *testing.T) {
	writes := []ownedFileWrite{
		{"PutLeaf", "Qq", func(t *testing.T, submodel managedFileSubmodel, value string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPut, elementEndpoint(submodel, "Qq"), textFileElement("Qq", value))
		}},
		{"PatchLeaf", "Qq", func(t *testing.T, submodel managedFileSubmodel, value string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPatch, elementEndpoint(submodel, "Qq"), textFileElement("Qq", value))
		}},
		{"PutListItem", "List[0]", func(t *testing.T, submodel managedFileSubmodel, value string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPut, elementEndpoint(submodel, "List[0]"), textFileElement("", value))
		}},
		{"PatchElementValueOnly", "Qq", func(t *testing.T, submodel managedFileSubmodel, value string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPatch, elementEndpoint(submodel, "Qq")+"/$value", textFileValue(value))
		}},
		{"PatchSubmodelValueOnly", "Qq", func(t *testing.T, submodel managedFileSubmodel, value string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPatch, submodel.endpoint+"/$value", map[string]any{"Qq": textFileValue(value)})
		}},
		{"PostTopLevel", "Rr", func(t *testing.T, submodel managedFileSubmodel, value string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPost, submodel.endpoint+"/submodel-elements", textFileElement("Rr", value))
		}},
		{"PostByPath", "Coll.Rr", func(t *testing.T, submodel managedFileSubmodel, value string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPost, elementEndpoint(submodel, "Coll"), textFileElement("Rr", value))
		}},
		{"PostIntoList", "List[1]", func(t *testing.T, submodel managedFileSubmodel, value string) (int, []byte) {
			return mustRequestJSON(t, http.MethodPost, elementEndpoint(submodel, "List"), textFileElement("", value))
		}},
	}
	for _, write := range writes {
		t.Run(write.name, func(t *testing.T) {
			submodel, value, content := newSubmodelWithOwnedFile(t, "foreign-"+write.name)
			status, body := write.write(t, submodel, value)
			require.Contains(t, []int{http.StatusNoContent, http.StatusCreated}, status, "response=%s", string(body))
			if status == http.StatusCreated {
				requireResponseWithoutValue(t, body)
			}

			require.Nil(t, getElementJSON(t, submodel, write.target)["value"])
			status, body = mustRequestJSON(t, http.MethodGet, elementEndpoint(submodel, write.target)+"/attachment", nil)
			require.Equal(t, http.StatusNotFound, status, "response=%s", string(body))
			requireOwnedFileIntact(t, submodel, value, content)
		})
	}
}

func TestFileKeepsManagedValueOfFileInOtherSubmodel(t *testing.T) {
	owner, value, content := newSubmodelWithOwnedFile(t, "other-owner")
	other := newManagedFileSubmodel(t, "other-writer", attachmentFolder("Coll"), textFileElement("Qq", ""))

	status, body := mustRequestJSON(t, http.MethodPut, elementEndpoint(other, "Qq"), textFileElement("Qq", value))
	require.Equal(t, http.StatusNoContent, status, "response=%s", string(body))
	status, body = mustRequestJSON(t, http.MethodPost, elementEndpoint(other, "Coll"), textFileElement("Rr", value))
	require.Equal(t, http.StatusCreated, status, "response=%s", string(body))

	require.Equal(t, value, getFileElementValue(t, elementEndpoint(other, "Qq")))
	require.Equal(t, value, getFileElementValue(t, elementEndpoint(other, "Coll.Rr")))
	requireOwnedFileIntact(t, owner, value, content)
}

func TestFileKeepsItsOwnManagedValue(t *testing.T) {
	submodel, value, content := newSubmodelWithOwnedFile(t, "own-value")

	status, body := mustRequestJSON(t, http.MethodPut, elementEndpoint(submodel, "Pp"), textFileElement("Pp", value))
	require.Equal(t, http.StatusNoContent, status, "response=%s", string(body))
	requireOwnedFileIntact(t, submodel, value, content)

	status, body = mustRequestJSON(t, http.MethodPatch, submodel.endpoint+"/$value", map[string]any{
		"Pp": textFileValue(value),
		"Qq": textFileValue(value),
	})
	require.Equal(t, http.StatusNoContent, status, "response=%s", string(body))
	require.Nil(t, getElementJSON(t, submodel, "Qq")["value"])
	requireOwnedFileIntact(t, submodel, value, content)
}

// TestValueOnlyRoundTripKeepsStoredCopiedValue covers a File that earlier versions stored with
// another File's value: a $value PATCH that sends the stored values back changes nothing.
func TestValueOnlyRoundTripKeepsStoredCopiedValue(t *testing.T) {
	submodel, value, content := newSubmodelWithOwnedFile(t, "value-round-trip")
	setFileElementColumn(t, submodel.id, "Qq", "value", value)

	status, body := mustRequestJSON(t, http.MethodPatch, submodel.endpoint+"/$value", map[string]any{
		"Pp": textFileValue(value),
		"Qq": textFileValue(value),
	})
	require.Equal(t, http.StatusNoContent, status, "response=%s", string(body))
	require.Equal(t, value, getFileElementValue(t, elementEndpoint(submodel, "Qq")))
	requireOwnedFileIntact(t, submodel, value, content)
}

func newSubmodelWithOwnedFile(t *testing.T, name string) (managedFileSubmodel, string, []byte) {
	t.Helper()
	submodel := newManagedFileSubmodel(t, name,
		textFileElement("Pp", ""), textFileElement("Qq", ""), attachmentFolder("Coll"), fileList("List", 1))
	content := uniqueAttachmentContent("owned " + name)
	value := uploadManagedAttachment(t, submodel, "Pp", "owned.txt", content)
	return submodel, value, content
}

func requireOwnedFileIntact(t *testing.T, submodel managedFileSubmodel, value string, content []byte) {
	t.Helper()
	require.Equal(t, value, getFileElementValue(t, elementEndpoint(submodel, "Pp")))
	requireAttachmentContent(t, submodel, "Pp", content)
	require.Equal(t, int64(1), managedReferenceCount(t, submodel))
}

func requireResponseWithoutValue(t *testing.T, body []byte) {
	t.Helper()
	var element map[string]any
	require.NoError(t, json.Unmarshal(body, &element), "response=%s", string(body))
	require.Nil(t, element["value"], "response=%s", string(body))
}

func mustRequestJSON(t *testing.T, method string, endpoint string, payload any) (int, []byte) {
	t.Helper()
	status, body, err := requestJSON(method, endpoint, payload)
	require.NoError(t, err)
	return status, body
}

// textFileElement builds a text File; an empty idShort or value is left out.
func textFileElement(idShort string, value string) map[string]any {
	element := map[string]any{"modelType": "File", "contentType": "text/plain"}
	if idShort != "" {
		element["idShort"] = idShort
	}
	if value != "" {
		element["value"] = value
	}
	return element
}

func textFileValue(value string) map[string]any {
	return map[string]any{"contentType": "text/plain", "value": value}
}
