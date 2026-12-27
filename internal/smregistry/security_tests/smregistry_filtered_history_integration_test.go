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

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
)

// TestUnchangedPutKeepsHiddenEndpointsInHistory checks that a PUT that changes
// nothing does not record a value hidden by the caller's FILTER as removed.
func TestUnchangedPutKeepsHiddenEndpointsInHistory(t *testing.T) {
	provider := testenv.NewPasswordGrantTokenProvider(securityKeycloakTokenURL, "basyx-ui", 10*time.Second)
	authorization := func(user string) map[string]string {
		token, err := provider.GetAccessToken(&testenv.TokenCredentials{User: user, Password: "pwd"})
		require.NoError(t, err)
		return map[string]string{"Authorization": "Bearer " + token}
	}
	admin := authorization("admin")
	id := fmt.Sprintf("urn:filtered-history:%d", time.Now().UnixNano())
	body, err := json.Marshal(map[string]any{
		"id": id,
		"semanticId": map[string]any{
			"type": "ExternalReference",
			"keys": []any{map[string]any{"type": "GlobalReference", "value": "WRITTEN_WITH_FILTER"}},
		},
		"endpoints": []any{map[string]any{
			"interface":           "SUBMODEL-3.0",
			"protocolInformation": map[string]any{"href": "https://endpoint.example/hidden"},
		}},
	})
	require.NoError(t, err)

	created := testenv.DoHTTP(t, http.MethodPost, securityBaseURL+"/submodel-descriptors", body, admin)
	require.Equal(t, http.StatusCreated, created.Status, string(created.Body))
	descriptorURL := securityBaseURL + "/submodel-descriptors/" + common.EncodeString(id)
	t.Cleanup(func() { testenv.DoHTTP(t, http.MethodDelete, descriptorURL, nil, admin) })
	unchanged := testenv.DoHTTP(t, http.MethodPut, descriptorURL, body, authorization("userx"))
	require.Equal(t, http.StatusNoContent, unchanged.Status, string(unchanged.Body))

	hashes := submodelDescriptorContentHashes(t, id)
	require.Len(t, hashes, 2)
	require.Equal(t, hashes[0], hashes[1], "an unchanged PUT must record the same content")
}

func submodelDescriptorContentHashes(t *testing.T, id string) []string {
	t.Helper()
	db, err := sql.Open("pgx", securityDatabaseURL)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	query, args, err := goqu.From("submodel_descriptor_history").
		Select("content_hash").
		Where(goqu.C("identifier").Eq(id)).
		Order(goqu.C("history_id").Asc()).
		ToSQL()
	require.NoError(t, err)
	rows, err := db.QueryContext(t.Context(), query, args...)
	require.NoError(t, err)
	defer func() { _ = rows.Close() }()
	var hashes []string
	for rows.Next() {
		var hash string
		require.NoError(t, rows.Scan(&hash))
		hashes = append(hashes, hash)
	}
	require.NoError(t, rows.Err())
	return hashes
}
