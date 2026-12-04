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

package migrationintegrationtests

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

const basicEventElementMigrationID = "urn:basyx:migration:basic-event-element"

func seedLegacyBasicEventElementMigrationFixture(t *testing.T) {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"id": basicEventElementMigrationID, "idShort": "LegacyEvents", "modelType": "Submodel",
		"submodelElements": []any{map[string]any{
			"modelType": "BasicEventElement",
			"idShort":   "Alarm",
			"observed": map[string]any{"type": "ModelReference", "keys": []any{
				map[string]any{"type": "Submodel", "value": basicEventElementMigrationID},
			}},
			"direction":   "output",
			"state":       "on",
			"lastUpdate":  "2024-01-01T10:00:00.123456+02:00",
			"minInterval": "PT90M",
			"maxInterval": "P1Y2M3DT4H5M6.789S",
			"messageBroker": map[string]any{"type": "ModelReference", "keys": []any{
				map[string]any{"type": "Submodel", "value": "urn:basyx:migration:broker"},
			}},
		}},
	})
	require.NoError(t, err)
	response := testenv.DoHTTP(t, http.MethodPost, migrationBaseURL+"/submodels", body, nil)
	require.Equal(t, http.StatusCreated, response.Status, "%s", response.Body)
}

func assertBasicEventElementMigration(t *testing.T) {
	t.Helper()
	require.Equal(t, map[string]any{
		"last_update":  "2024-01-01T08:00:00.123456+00:00",
		"min_interval": "PT1H30M",
		"max_interval": "P1Y2M3DT4H5M6.789S",
	}, testenv.ReadSubmodelElementRow(t, migrationDSN, basicEventElementMigrationID, "Alarm", "basic_event_element", "last_update", "min_interval", "max_interval"))

	endpoint := migrationBaseURL + "/submodels/" + common.EncodeString(basicEventElementMigrationID) + "/submodel-elements/Alarm"
	response := testenv.DoHTTP(t, http.MethodGet, endpoint, nil, nil)
	require.Equal(t, http.StatusOK, response.Status, "%s", response.Body)
	var element struct {
		LastUpdate, MinInterval, MaxInterval string
		MessageBroker                        struct{ Keys []struct{ Value string } }
	}
	require.NoError(t, json.Unmarshal(response.Body, &element))
	require.Len(t, element.MessageBroker.Keys, 1)
	require.Equal(t, "urn:basyx:migration:broker", element.MessageBroker.Keys[0].Value)
	require.Equal(t, "2024-01-01T08:00:00.123456+00:00", element.LastUpdate)
	require.Equal(t, "PT1H30M", element.MinInterval)
	require.Equal(t, "P1Y2M3DT4H5M6.789S", element.MaxInterval)
}
