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
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"

	aastypes "github.com/eclipse-aascw/aas-core3.2-golang/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

// The standalone repositories share one database; in the AAS environment run
// all three resolve to the environment itself.
var (
	submodelRepositoryBaseURL           = aasRepositoryBaseURL
	conceptDescriptionRepositoryBaseURL = aasRepositoryBaseURL
)

const serializationAASXContentType = "application/asset-administration-shell-package+xml"

type serializedIDs struct {
	Shells              []string
	Submodels           []string
	ConceptDescriptions []string
}

func TestSerializationCombinesIdentifiablesOfAllRepositories(t *testing.T) {
	aasID, smID, cdID := createIdentifiablesInAllRepositories(t)
	expected := serializedIDs{Shells: []string{aasID}, Submodels: []string{smID}, ConceptDescriptions: []string{cdID}}
	for name, baseURL := range map[string]string{
		"aas-repository":                 aasRepositoryBaseURL,
		"submodel-repository":            submodelRepositoryBaseURL,
		"concept-description-repository": conceptDescriptionRepositoryBaseURL,
	} {
		for _, accept := range []string{"application/json", "application/xml", serializationAASXContentType} {
			t.Run(name+"/"+accept, func(t *testing.T) {
				payload := fetchSerialization(t, baseURL, accept, aasID, smID)
				environment, err := testenv.EnvironmentFromSerialization(payload, accept)
				require.NoError(t, err)
				require.Equal(t, expected, serializedIDs{
					Shells:              identifiableIDs(environment.AssetAdministrationShells()),
					Submodels:           identifiableIDs(environment.Submodels()),
					ConceptDescriptions: identifiableIDs(environment.ConceptDescriptions()),
				})
			})
		}
	}
}

// The Concept Description Repository of the standalone compose has a pool of
// four connections, so concurrent exports and AASX verifications must share
// the staging slots without starving the reads they perform.
func TestConcurrentSerializationsAndVerificationsComplete(t *testing.T) {
	aasID, smID, _ := createIdentifiablesInAllRepositories(t)
	aasx := fetchSerialization(t, conceptDescriptionRepositoryBaseURL, serializationAASXContentType, aasID, smID)
	const exports, verifications = 16, 8
	failures := make(chan error, exports+verifications)
	var wg sync.WaitGroup
	for i := 0; i < exports+verifications; i++ {
		wg.Add(1)
		go func(verify bool) {
			defer wg.Done()
			failures <- concurrentStagingRequest(verify, aasx, aasID, smID)
		}(i >= exports)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		require.NoError(t, err)
	}
}

func concurrentStagingRequest(verify bool, aasx []byte, aasID string, smID string) error {
	request, err := http.NewRequest(http.MethodGet, serializationURL(conceptDescriptionRepositoryBaseURL, aasID, smID), nil)
	if verify {
		request, err = http.NewRequest(http.MethodPost, conceptDescriptionRepositoryBaseURL+"/verify", bytes.NewReader(aasx))
	}
	if err != nil {
		return err
	}
	request.Header.Set("Accept", serializationAASXContentType)
	request.Header.Set("Content-Type", serializationAASXContentType)
	response, err := (&http.Client{Timeout: 90 * time.Second}).Do(request)
	if err != nil {
		return fmt.Errorf("%s %s did not complete: %w", request.Method, request.URL.Path, err)
	}
	defer func() { _ = response.Body.Close() }()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s returned %d: %s", request.Method, request.URL.Path, response.StatusCode, body)
	}
	return nil
}

func createIdentifiablesInAllRepositories(t *testing.T) (string, string, string) {
	t.Helper()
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

	return aasID, smID, cdID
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

func serializationURL(baseURL string, aasID string, smID string) string {
	query := url.Values{}
	query.Set("aasIds", base64.RawURLEncoding.EncodeToString([]byte(aasID)))
	query.Set("submodelIds", base64.RawURLEncoding.EncodeToString([]byte(smID)))
	return baseURL + "/serialization?" + query.Encode()
}

func fetchSerialization(t *testing.T, baseURL string, accept string, aasID string, smID string) []byte {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, serializationURL(baseURL, aasID, smID), nil)
	require.NoError(t, err)
	request.Header.Set("Accept", accept)
	response, err := (&http.Client{Timeout: 20 * time.Second}).Do(request)
	require.NoError(t, err)
	defer func() { _ = response.Body.Close() }()
	payload, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, response.StatusCode, string(payload))
	return payload
}

func identifiableIDs[T aastypes.IIdentifiable](identifiables []T) []string {
	ids := make([]string, 0, len(identifiables))
	for _, identifiable := range identifiables {
		ids = append(ids, identifiable.ID())
	}
	return ids
}
