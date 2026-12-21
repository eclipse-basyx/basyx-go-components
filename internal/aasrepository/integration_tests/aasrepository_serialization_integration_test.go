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
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// The standalone repositories share one database; in the AAS environment run
// all three resolve to the environment itself.
var (
	submodelRepositoryBaseURL           = aasRepositoryBaseURL
	conceptDescriptionRepositoryBaseURL = aasRepositoryBaseURL
)

type serializedEnvironment struct {
	AssetAdministrationShells []serializedIdentifiable `json:"assetAdministrationShells"`
	Submodels                 []serializedIdentifiable `json:"submodels"`
	ConceptDescriptions       []serializedIdentifiable `json:"conceptDescriptions"`
}

type serializedIdentifiable struct {
	ID string `json:"id"`
}

func TestSerializationCombinesIdentifiablesOfAllRepositories(t *testing.T) {
	suffix := time.Now().UnixNano()
	cdID := fmt.Sprintf("urn:example:serialization:cd:%d", suffix)
	smID := fmt.Sprintf("urn:example:serialization:sm:%d", suffix)
	aasID := fmt.Sprintf("urn:example:serialization:aas:%d", suffix)

	createIdentifiable(t, conceptDescriptionRepositoryBaseURL+"/concept-descriptions", cdID,
		fmt.Sprintf(`{"modelType":"ConceptDescription","id":%q}`, cdID))
	createIdentifiable(t, submodelRepositoryBaseURL+"/submodels", smID,
		fmt.Sprintf(`{"modelType":"Submodel","id":%q,"semanticId":{"type":"ExternalReference","keys":[{"type":"GlobalReference","value":%q}]}}`, smID, cdID))
	createIdentifiable(t, aasRepositoryBaseURL+"/shells", aasID,
		fmt.Sprintf(`{"modelType":"AssetAdministrationShell","id":%q,"assetInformation":{"assetKind":"Instance","globalAssetId":"urn:example:asset:%d"},"submodels":[{"type":"ModelReference","keys":[{"type":"Submodel","value":%q}]}]}`, aasID, suffix, smID))

	expected := serializedEnvironment{
		AssetAdministrationShells: []serializedIdentifiable{{ID: aasID}},
		Submodels:                 []serializedIdentifiable{{ID: smID}},
		ConceptDescriptions:       []serializedIdentifiable{{ID: cdID}},
	}
	for name, baseURL := range map[string]string{
		"aas-repository":                 aasRepositoryBaseURL,
		"submodel-repository":            submodelRepositoryBaseURL,
		"concept-description-repository": conceptDescriptionRepositoryBaseURL,
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, expected, fetchJSONSerialization(t, baseURL, aasID, smID))
		})
	}
}

func createIdentifiable(t *testing.T, collectionURL string, id string, body string) {
	t.Helper()
	_, status, _, err := postJSONResponse(collectionURL, body)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, status, "creating %s", id)
	t.Cleanup(func() {
		request, requestErr := http.NewRequest(http.MethodDelete, collectionURL+"/"+base64.RawURLEncoding.EncodeToString([]byte(id)), nil)
		require.NoError(t, requestErr)
		response, deleteErr := http.DefaultClient.Do(request)
		require.NoError(t, deleteErr)
		_ = response.Body.Close()
	})
}

func fetchJSONSerialization(t *testing.T, baseURL string, aasID string, smID string) serializedEnvironment {
	t.Helper()
	query := url.Values{}
	query.Set("aasIds", base64.RawURLEncoding.EncodeToString([]byte(aasID)))
	query.Set("submodelIds", base64.RawURLEncoding.EncodeToString([]byte(smID)))
	request, err := http.NewRequest(http.MethodGet, baseURL+"/serialization?"+query.Encode(), nil)
	require.NoError(t, err)
	request.Header.Set("Accept", "application/json")
	response, err := (&http.Client{Timeout: 20 * time.Second}).Do(request)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	require.Equal(t, http.StatusOK, response.StatusCode)
	var environment serializedEnvironment
	require.NoError(t, json.NewDecoder(response.Body).Decode(&environment))
	return environment
}
