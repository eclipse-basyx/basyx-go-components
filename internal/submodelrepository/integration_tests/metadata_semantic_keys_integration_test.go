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
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestMetadataProjectsKeysInStoredReferenceCopy(t *testing.T) {
	h := newIDShortHarness(t, "off", idShortService{})
	id := "urn:semantic:" + uuid.NewString()
	sm := idShortPayload(id, nil)
	key := func(value string) map[string]any { return map[string]any{"type": "GlobalReference", "value": value} }
	independent := map[string]any{"type": "ExternalReference", "keys": []any{key("authored")}}
	sm["semanticId"] = map[string]any{"type": "ExternalReference", "keys": []any{key("first"), key("second"), key("third")}, "referredSemanticId": independent}
	h.create(t, sm, http.StatusCreated)
	raw, err := json.Marshal(sm["semanticId"])
	require.NoError(t, err)
	full := h.json(t, http.MethodGet, h.path(id)+"/$metadata", nil, http.StatusOK)
	fullSemanticID, err := json.Marshal(full["semanticId"])
	require.NoError(t, err)
	require.JSONEq(t, string(raw), string(fullSemanticID))
	deny := false
	ctx := auth.WithQueryFilter(h.ctx, &auth.QueryFilter{Filters: auth.FragmentFilters{"$sm#semanticId.keys[1]": auth.NewFragmentFilterPredicate(grammar.LogicalExpression{Boolean: &deny}, false)}})
	rec := httptest.NewRecorder()
	h.handler.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, h.path(id)+"/$metadata", nil))
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var metadata map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &metadata))
	expectedKeys := []any{key("first"), key("third")}
	expected, err := json.Marshal(map[string]any{"type": "ExternalReference", "keys": expectedKeys, "referredSemanticId": map[string]any{"type": "ExternalReference", "keys": expectedKeys, "referredSemanticId": independent}})
	require.NoError(t, err)
	require.JSONEq(t, string(expected), string(metadata["semanticId"]))
}
