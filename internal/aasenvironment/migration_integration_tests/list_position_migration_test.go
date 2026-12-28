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

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

const (
	listPositionMigrationID        = "urn:basyx:migration:list-position"
	listPositionMigrationDeletedID = "urn:basyx:migration:list-position:a"
	listPositionMigrationKeptID    = "urn:basyx:migration:list-position:b"
)

func seedLegacyListPositionGaps(t *testing.T) {
	t.Helper()
	reference := func(id string) any {
		return map[string]any{"type": "ModelReference", "keys": []any{map[string]any{"type": "Submodel", "value": id}}}
	}
	descriptor := func(id string) any {
		return map[string]any{"id": id, "endpoints": []any{map[string]any{
			"interface": "SUBMODEL-3.0", "protocolInformation": map[string]any{"href": "https://example.org/submodel", "endpointProtocol": "HTTP"},
		}}}
	}
	for endpoint, body := range map[string]map[string]any{
		"/shells": {
			"id": listPositionMigrationID, "modelType": "AssetAdministrationShell",
			"assetInformation": map[string]any{"assetKind": "Instance"},
			"submodels":        []any{reference(listPositionMigrationDeletedID), reference(listPositionMigrationKeptID)},
		},
		"/shell-descriptors": {
			"id":                  listPositionMigrationID + ":descriptor",
			"submodelDescriptors": []any{descriptor(listPositionMigrationDeletedID), descriptor(listPositionMigrationKeptID)},
		},
	} {
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		response := testenv.DoHTTP(t, http.MethodPost, migrationBaseURL+endpoint, encoded, nil)
		require.Equal(t, http.StatusCreated, response.Status, "%s", response.Body)
	}
	for _, path := range []string{
		"/shells/" + common.EncodeString(listPositionMigrationID) + "/submodel-refs/",
		"/shell-descriptors/" + common.EncodeString(listPositionMigrationID+":descriptor") + "/submodel-descriptors/",
	} {
		response := testenv.DoHTTP(t, http.MethodDelete, migrationBaseURL+path+common.EncodeString(listPositionMigrationDeletedID), nil, nil)
		require.Equal(t, http.StatusNoContent, response.Status, "%s", response.Body)
	}
	require.Equal(t, [2]int{1, 1}, listPositionsOfKeptItems(t))
}

func assertListPositionGapsClosed(t *testing.T) {
	t.Helper()
	require.Equal(t, [2]int{0, 0}, listPositionsOfKeptItems(t))
}

func listPositionsOfKeptItems(t *testing.T) [2]int {
	t.Helper()
	db := openMigrationDatabase(t)
	defer func() { require.NoError(t, db.Close()) }()
	dialect := goqu.Dialect(common.Dialect)
	var positions [2]int
	for index, dataset := range []*goqu.SelectDataset{
		dialect.From(goqu.T("aas_submodel_reference").As("item")).
			Join(goqu.T("aas_submodel_reference_key").As("key"), goqu.On(goqu.I("key.reference_id").Eq(goqu.I("item.id")))).
			Select(goqu.I("item.position")).Where(goqu.I("key.value").Eq(listPositionMigrationKeptID)),
		dialect.From(goqu.T("submodel_descriptor").As("item")).
			Select(goqu.I("item.position")).
			Where(goqu.I("item.id").Eq(listPositionMigrationKeptID), goqu.I("item.aas_descriptor_id").IsNotNull()),
	} {
		query, args, err := dataset.Prepared(true).ToSQL()
		require.NoError(t, err)
		require.NoError(t, db.QueryRowContext(t.Context(), query, args...).Scan(&positions[index]))
	}
	return positions
}
