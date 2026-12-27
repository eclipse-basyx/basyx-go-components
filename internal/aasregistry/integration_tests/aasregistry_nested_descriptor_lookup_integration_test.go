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
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/descriptors"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/stretchr/testify/require"
)

func createAASWithMoreSubmodelDescriptorsThanOnePage(t *testing.T) (string, func(int) string) {
	t.Helper()
	aasID := fmt.Sprintf("urn:example:aas:nested-lookup:%d", time.Now().UnixNano())
	submodelID := func(number int) string { return fmt.Sprintf("%s:sm:%03d", aasID, number) }
	var payload map[string]any
	require.NoError(t, json.Unmarshal([]byte(buildAASDescriptorPayload(aasID)), &payload))
	children := make([]json.RawMessage, 0, common.DefaultConfig.ServerPaginationDefaultLimit+2)
	for number := range cap(children) {
		children = append(children, json.RawMessage(buildSubmodelDescriptorPayload(submodelID(number), "initial")))
	}
	payload["submodelDescriptors"] = children
	t.Cleanup(func() { cleanupAASDescriptor(t, aasRegistryBaseURL, aasID) })
	createAASDescriptor(t, payload, http.StatusCreated)
	return aasID, submodelID
}

func TestNestedSubmodelDescriptorOperationsBeyondFirstPage(t *testing.T) {
	aasID, submodelID := createAASWithMoreSubmodelDescriptorsThanOnePage(t)
	collection := aasRegistryBaseURL + "/shell-descriptors/" + common.EncodeString(aasID) + "/submodel-descriptors"

	for _, step := range []struct {
		name   string
		method string
		number int
		tag    string
		status int
	}{
		{"GET existing", http.MethodGet, common.DefaultConfig.ServerPaginationDefaultLimit, "initial", http.StatusOK},
		{"POST new", http.MethodPost, 998, "posted", http.StatusCreated},
		{"GET posted", http.MethodGet, 998, "posted", http.StatusOK},
		{"POST duplicate", http.MethodPost, 998, "duplicate", http.StatusConflict},
		{"PUT replaces", http.MethodPut, 998, "replaced", http.StatusNoContent},
		{"GET replaced", http.MethodGet, 998, "replaced", http.StatusOK},
		{"PUT creates", http.MethodPut, 999, "created", http.StatusCreated},
		{"GET created", http.MethodGet, 999, "created", http.StatusOK},
		{"DELETE", http.MethodDelete, 998, "", http.StatusNoContent},
		{"GET deleted between neighbours", http.MethodGet, 998, "", http.StatusNotFound},
		{"DELETE missing", http.MethodDelete, 998, "", http.StatusNotFound},
	} {
		t.Run(step.name, func(t *testing.T) {
			id := submodelID(step.number)
			endpoint := collection
			if step.method != http.MethodPost {
				endpoint += "/" + common.EncodeString(id)
			}
			var payload any
			if step.method == http.MethodPost || step.method == http.MethodPut {
				payload = json.RawMessage(buildSubmodelDescriptorPayload(id, step.tag))
			}
			status, body, _ := doAASRequest(t, aasNoRedirectClient, step.method, endpoint, payload)
			require.Equal(t, step.status, status, string(body))
			if status == http.StatusOK || status == http.StatusCreated {
				var descriptor struct {
					ID         string `json:"id"`
					Extensions []struct {
						Value string `json:"value"`
					} `json:"extensions"`
				}
				require.NoError(t, json.Unmarshal(body, &descriptor))
				require.Equal(t, id, descriptor.ID)
				require.Len(t, descriptor.Extensions, 1)
				require.Equal(t, step.tag, descriptor.Extensions[0].Value)
			}
		})
	}
}

func TestNestedSubmodelDescriptorLookupHonorsAccessRulesBeyondFirstPage(t *testing.T) {
	aasID, submodelID := createAASWithMoreSubmodelDescriptorsThanOnePage(t)
	db, err := sql.Open("pgx", aasRegistryIntegrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	last := submodelID(common.DefaultConfig.ServerPaginationDefaultLimit + 1)
	hidden := submodelID(common.DefaultConfig.ServerPaginationDefaultLimit)
	notHidden := grammar.LogicalExpression{Ne: descriptorFieldEquals("$aasdesc#submodelDescriptors[].id", hidden).Eq}
	ownerVisible := descriptorFieldEquals("$aasdesc#id", aasID)
	ctx := common.ContextWithConfig(t.Context(), &common.Config{})

	for name, filter := range map[string]*auth.QueryFilter{
		"FORMULA": {
			Formula:         &notHidden,
			FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{grammar.RightsEnumREAD: notHidden},
		},
		"FILTER": {
			Formula:         &ownerVisible,
			FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{grammar.RightsEnumREAD: ownerVisible},
			Filters:         auth.FragmentFilters{"$aasdesc#submodelDescriptors[]": {Condition: &notHidden, Match: true}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			scoped := auth.WithQueryFilter(ctx, filter)
			descriptor, err := descriptors.GetSubmodelDescriptorForAASByID(scoped, db, aasID, last)
			require.NoError(t, err)
			require.Equal(t, last, descriptor.Id)
			_, err = descriptors.GetSubmodelDescriptorForAASByID(scoped, db, aasID, hidden)
			require.True(t, common.IsErrNotFound(err), "hidden descriptor must not be found: %v", err)
		})
	}
}
