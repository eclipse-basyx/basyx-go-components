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
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

const (
	serializationVisibleSubmodelID = "urn:basyx:security:serialization:visible"
	serializationHiddenSubmodelID  = "urn:basyx:security:serialization:hidden"
	serializationFilteredSemantic  = "urn:basyx:security:serialization:semantic"
)

// The access rules grant userb READ on the visible Submodel only and filter
// its semanticId; usera has no IDENTIFIABLE grant that covers /serialization.
func TestStandaloneSerializationAppliesAccessRules(t *testing.T) {
	provider := testenv.NewPasswordGrantTokenProvider(securityKeycloakTokenURL, "basyx-ui", 10*time.Second)
	admin := serializationToken(t, provider, "admin")
	reader := serializationToken(t, provider, "userb")
	ungranted := serializationToken(t, provider, "usera")
	for _, id := range []string{serializationVisibleSubmodelID, serializationHiddenSubmodelID} {
		createSerializationSubmodel(t, admin, id)
	}

	for _, accept := range []string{"application/json", "application/xml"} {
		t.Run(accept, func(t *testing.T) {
			status, body := serializationRequest(t, reader, accept, serializationVisibleSubmodelID)
			require.Equal(t, http.StatusOK, status, body)
			require.Contains(t, body, serializationVisibleSubmodelID)
			require.NotContains(t, body, serializationFilteredSemantic, "FILTERLIST must remove the semanticId")
			require.NotContains(t, body, serializationHiddenSubmodelID)
		})
	}

	status, body := serializationRequest(t, reader, "application/json", serializationHiddenSubmodelID)
	require.Equal(t, http.StatusNotFound, status, body)
	status, body = serializationRequest(t, reader, "application/json", serializationVisibleSubmodelID, serializationHiddenSubmodelID)
	require.Equal(t, http.StatusNotFound, status, "a partly hidden selection must not export a subset: %s", body)
	status, body = serializationRequest(t, ungranted, "application/json", serializationVisibleSubmodelID)
	require.Equal(t, http.StatusForbidden, status, body)
	status, body = serializationRequest(t, admin, "application/json", serializationVisibleSubmodelID, serializationHiddenSubmodelID)
	require.Equal(t, http.StatusOK, status, body)
	require.Contains(t, body, serializationFilteredSemantic, "the admin ROUTE grant has no filter")
}

func serializationToken(t *testing.T, provider testenv.JSONTokenProvider, user string) string {
	t.Helper()
	token, err := provider.GetAccessToken(&testenv.TokenCredentials{User: user, Password: "pwd"})
	require.NoError(t, err)
	return token
}

func createSerializationSubmodel(t *testing.T, token string, id string) {
	t.Helper()
	body := `{"modelType":"Submodel","id":"` + id + `","semanticId":{"type":"ExternalReference","keys":[{"type":"GlobalReference","value":"` + serializationFilteredSemantic + `"}]}}`
	status, response := serializationDo(t, http.MethodPost, securityBaseURL+"/submodels", token, "application/json", strings.NewReader(body))
	require.Equal(t, http.StatusCreated, status, response)
	t.Cleanup(func() {
		_, _ = serializationDo(t, http.MethodDelete, securityBaseURL+"/submodels/"+common.EncodeString(id), token, "", nil)
	})
}

func serializationRequest(t *testing.T, token string, accept string, submodelIDs ...string) (int, string) {
	t.Helper()
	query := url.Values{}
	for _, id := range submodelIDs {
		query.Add("submodelIds", common.EncodeString(id))
	}
	return serializationDo(t, http.MethodGet, securityBaseURL+"/serialization?"+query.Encode(), token, accept, nil)
}

func serializationDo(t *testing.T, method string, endpoint string, token string, accept string, body io.Reader) (int, string) {
	t.Helper()
	request, err := http.NewRequest(method, endpoint, body)
	require.NoError(t, err)
	request.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if accept != "" {
		request.Header.Set("Accept", accept)
	}
	response, err := (&http.Client{Timeout: 30 * time.Second}).Do(request)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return response.StatusCode, string(payload)
}
