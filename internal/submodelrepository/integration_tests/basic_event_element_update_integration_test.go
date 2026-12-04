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
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/stretchr/testify/require"
)

func basicEventElementBody(submodelID string, direction string, state string) map[string]any {
	return map[string]any{
		"modelType":    "BasicEventElement",
		"idShort":      "Ev",
		"messageTopic": "t",
		"observed": map[string]any{
			"type": "ModelReference",
			"keys": []any{
				map[string]any{"type": "Submodel", "value": submodelID},
				map[string]any{"type": "Property", "value": "PropA"},
			},
		},
		"direction": direction,
		"state":     state,
	}
}

func TestBasicEventElementUpdateAcceptsAllDirectionAndStateLiterals(t *testing.T) {
	for name, baseURL := range map[string]func(*testing.T) string{
		"default": func(*testing.T) string { return submodelRepositoryBaseURL },
		"strict":  requireStrictRepository,
	} {
		t.Run(name, func(t *testing.T) {
			submodelID, elementEndpoint := createBasicEventElementSubmodel(t, baseURL(t))
			updates := []struct {
				method    string
				direction string
				state     string
			}{
				{http.MethodPut, "output", "on"},
				{http.MethodPut, "input", "off"},
				{http.MethodPut, "input", "on"},
				{http.MethodPut, "output", "off"},
				{http.MethodPatch, "input", "on"},
				{http.MethodPatch, "input", "off"},
				{http.MethodPatch, "output", "off"},
				{http.MethodPatch, "output", "on"},
			}
			for _, update := range updates {
				status, body, err := requestJSON(update.method, elementEndpoint, basicEventElementBody(submodelID, update.direction, update.state))
				require.NoError(t, err)
				require.Equal(t, http.StatusNoContent, status, "%s %s/%s response: %s", update.method, update.direction, update.state, body)
				requireStoredBasicEventElementState(t, elementEndpoint, update.direction, update.state)
			}
		})
	}
}

func TestBasicEventElementUpdateRejectsMissingDirectionOrState(t *testing.T) {
	submodelID, elementEndpoint := createBasicEventElementSubmodel(t, submodelRepositoryBaseURL)
	for _, field := range []string{"direction", "state"} {
		for _, method := range []string{http.MethodPut, http.MethodPatch} {
			element := basicEventElementBody(submodelID, "input", "on")
			delete(element, field)
			status, body, err := requestJSON(method, elementEndpoint, element)
			require.NoError(t, err)
			require.Equal(t, http.StatusBadRequest, status, "%s without %s response: %s", method, field, body)
		}
	}
	requireStoredBasicEventElementState(t, elementEndpoint, "output", "off")
}

func TestBasicEventElementUpdateRejectsMaxIntervalForInputDirectionInStrictMode(t *testing.T) {
	submodelID, elementEndpoint := createBasicEventElementSubmodel(t, requireStrictRepository(t))
	element := basicEventElementBody(submodelID, "input", "on")
	element["maxInterval"] = "PT10S"
	status, body, err := requestJSON(http.MethodPut, elementEndpoint, element)
	require.NoError(t, err)
	require.Equal(t, http.StatusBadRequest, status, "put response: %s", body)
	requireStoredBasicEventElementState(t, elementEndpoint, "output", "off")
}

func createBasicEventElementSubmodel(t *testing.T, baseURL string) (string, string) {
	t.Helper()
	submodelID := fmt.Sprintf("urn:basyx:integration:bee-update-%d", time.Now().UnixNano())
	endpoint := baseURL + "/submodels/" + common.EncodeString(submodelID)
	status, body, err := requestJSON(http.MethodPost, baseURL+"/submodels", map[string]any{
		"id":        submodelID,
		"idShort":   "BeeUpdate",
		"modelType": "Submodel",
		"submodelElements": []any{
			map[string]any{"modelType": "Property", "idShort": "PropA", "valueType": "xs:string", "value": "v0"},
			basicEventElementBody(submodelID, "output", "off"),
		},
	})
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, status, "create response: %s", body)
	t.Cleanup(func() {
		_, _, _ = requestJSON(http.MethodDelete, endpoint, nil)
	})
	return submodelID, endpoint + "/submodel-elements/Ev"
}

func requireStoredBasicEventElementState(t *testing.T, elementEndpoint string, direction string, state string) {
	t.Helper()
	status, body, err := requestJSON(http.MethodGet, elementEndpoint, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "get response: %s", body)
	var stored struct {
		Direction string `json:"direction"`
		State     string `json:"state"`
	}
	require.NoError(t, json.Unmarshal(body, &stored))
	require.Equal(t, direction, stored.Direction)
	require.Equal(t, state, stored.State)
}

func TestBasicEventElementOptionalAttributesRoundTrip(t *testing.T) {
	for name, baseURL := range map[string]func(*testing.T) string{
		"default": func(*testing.T) string { return submodelRepositoryBaseURL },
		"strict":  requireStrictRepository,
	} {
		t.Run(name, func(t *testing.T) {
			submodelID, elementEndpoint := createBasicEventElementSubmodel(t, baseURL(t))
			submodelEndpoint := strings.TrimSuffix(elementEndpoint, "/submodel-elements/Ev")
			versions := []map[string]any{
				basicEventElementOptionalAttributes(submodelID, "urn:example:broker", "2024-01-01T10:00:00.123456789Z", "PT90M", "P1Y2M3DT4H5M6.789S"),
				basicEventElementOptionalAttributes(submodelID, "urn:example:broker2", "2025-06-30T23:59:59-00:00", "-PT0.5S", "P2D"),
				basicEventElementBody(submodelID, "output", "off"),
			}
			for _, element := range versions {
				status, body, err := requestJSON(http.MethodPut, elementEndpoint, element)
				require.NoError(t, err)
				require.Equal(t, http.StatusNoContent, status, "put response: %s", body)
				requireBasicEventElementAttributes(t, getJSONObject(t, elementEndpoint), element)
				requireBasicEventElementAttributes(t, getJSONObject(t, elementEndpoint+"/$metadata"), element)
				requireBasicEventElementAttributes(t, submodelElementByIDShort(t, getJSONObject(t, submodelEndpoint), "Ev"), element)
			}
		})
	}
}

func basicEventElementOptionalAttributes(submodelID string, broker string, lastUpdate string, minInterval string, maxInterval string) map[string]any {
	element := basicEventElementBody(submodelID, "output", "on")
	element["messageBroker"] = map[string]any{
		"type": "ModelReference",
		"keys": []any{map[string]any{"type": "Submodel", "value": broker}},
	}
	element["lastUpdate"] = lastUpdate
	element["minInterval"] = minInterval
	element["maxInterval"] = maxInterval
	return element
}

func getJSONObject(t *testing.T, endpoint string) map[string]any {
	t.Helper()
	status, body, err := requestJSON(http.MethodGet, endpoint, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "get %s response: %s", endpoint, body)
	var object map[string]any
	require.NoError(t, json.Unmarshal(body, &object))
	return object
}

func submodelElementByIDShort(t *testing.T, submodel map[string]any, idShort string) map[string]any {
	t.Helper()
	elements, ok := submodel["submodelElements"].([]any)
	require.True(t, ok)
	for _, element := range elements {
		if object, isObject := element.(map[string]any); isObject && object["idShort"] == idShort {
			return object
		}
	}
	require.Failf(t, "submodel element not found", "idShort %s", idShort)
	return nil
}

func requireBasicEventElementAttributes(t *testing.T, stored map[string]any, expected map[string]any) {
	t.Helper()
	for _, field := range []string{"messageBroker", "lastUpdate", "minInterval", "maxInterval", "messageTopic", "direction", "state"} {
		require.Equal(t, expected[field], stored[field], field)
	}
}
