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
	"encoding/base64"
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestSubmodelHistoryMatchesStoredSubmodel(t *testing.T) {
	id := "urn:basyx:test:history-snapshot:" + uuid.NewString()
	url := submodelRepositoryBaseURL + "/submodels/" + base64.RawURLEncoding.EncodeToString([]byte(id))
	element := func(idShort string) map[string]any {
		return map[string]any{"modelType": "Property", "idShort": idShort, "valueType": "xs:string", "value": "1"}
	}
	t.Cleanup(func() { _, _, _ = requestJSON(http.MethodDelete, url, nil) })

	for _, write := range []struct {
		name   string
		method string
		url    string
		body   map[string]any
		status int
	}{
		{"create with unsorted elements", http.MethodPost, submodelRepositoryBaseURL + "/submodels", map[string]any{
			"modelType": "Submodel", "id": id, "idShort": "Snapshot", "description": []any{},
			"submodelElements": []any{element("Mm"), element("Bb")},
		}, http.StatusCreated},
		{"add first element", http.MethodPost, url + "/submodel-elements", element("Aa"), http.StatusCreated},
		{"rename element", http.MethodPut, url + "/submodel-elements/Aa", element("Zed"), http.StatusNoContent},
		{"replace with unsorted elements", http.MethodPut, url, map[string]any{
			"modelType": "Submodel", "id": id, "idShort": "Snapshot",
			"submodelElements": []any{element("Zed"), element("Bb")},
		}, http.StatusNoContent},
		{"empty metadata array", http.MethodPatch, url + "/$metadata", map[string]any{
			"modelType": "Submodel", "id": id, "idShort": "Snapshot", "qualifiers": []any{},
		}, http.StatusNoContent},
	} {
		status, body, err := requestJSON(write.method, write.url, write.body)
		require.NoError(t, err)
		require.Equal(t, write.status, status, "%s: %s", write.name, string(body))

		stored := emptyElementsRequest(t, http.MethodGet, url, nil, http.StatusOK)
		recorded := emptyElementsRequest(t, http.MethodGet, url+"/$history", nil, http.StatusOK)
		require.Equal(t, stored, recorded, write.name)
	}
}
