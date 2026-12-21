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
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestIdentifierCursorUsesVisibleSelection(t *testing.T) {
	h := newIDShortHarness(t, "off", idShortService{})
	prefix := "urn:cursor:" + uuid.NewString()
	a, b, c, missing := prefix+":a", prefix+":b", prefix+":c", prefix+":absent"
	outside := prefix + ":before-c"
	idShort := "Cursor" + strings.ReplaceAll(uuid.NewString(), "-", "")
	semanticID := map[string]any{
		"type": "ExternalReference",
		"keys": []map[string]string{{"type": "GlobalReference", "value": prefix + ":semantic"}},
	}
	semanticJSON, err := json.Marshal(semanticID)
	require.NoError(t, err)
	for _, id := range []string{a, b, c} {
		payload := idShortPayload(id, &idShort)
		payload["semanticId"] = semanticID
		h.create(t, payload, http.StatusCreated)
	}
	h.create(t, idShortPayload(outside, nil), http.StatusCreated)
	var read grammar.LogicalExpression
	require.NoError(t, json.Unmarshal([]byte(`{"$ne":[{"$field":"$sm#id"},{"$strVal":"`+b+`"}]}`), &read))
	ctx := auth.WithQueryFilter(h.ctx, &auth.QueryFilter{Formula: &read, FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{grammar.RightsEnumREAD: read}})
	terms := []any{}
	for _, id := range []string{a, b, c, missing} {
		terms = append(terms, equalsCondition("$sm#id", id))
	}
	query, err := json.Marshal(map[string]any{"$select": "id", "$condition": map[string]any{"$or": terms}})
	require.NoError(t, err)
	for _, tc := range []struct {
		cursor string
		want   []string
		next   string
	}{
		{"", []string{a}, common.EncodeString(c)},
		{c, []string{c}, ""},
		{outside, []string{c}, ""},
		{b, []string{}, ""},
		{missing, []string{}, ""},
	} {
		path := "/query/submodels?limit=1"
		if tc.cursor != "" {
			path += "&cursor=" + common.EncodeString(tc.cursor)
		}
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, path, bytes.NewReader(query))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.handler.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var page common.APIIdentifierQueryResult
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
		require.Equal(t, tc.want, page.Result)
		require.Equal(t, tc.next, page.PagingMetadata.Cursor)

		for _, selector := range []string{"idShort=" + idShort, "semanticId=" + common.EncodeString(string(semanticJSON))} {
			assertSelectedReferencePage(ctx, t, h.handler, selector, tc.cursor, tc.want, tc.next)
		}
	}
}

func assertSelectedReferencePage(ctx context.Context, t *testing.T, handler http.Handler, selector, cursor string, want []string, next string) {
	t.Helper()
	path := "/submodels/$reference?limit=1&" + selector
	if cursor != "" {
		path += "&cursor=" + common.EncodeString(cursor)
	}
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var page model.GetReferencesResult
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
	require.Len(t, page.Result, len(want), "selector=%s cursor=%s", selector, cursor)
	for i, id := range want {
		require.Equal(t, []any{map[string]any{"type": "Submodel", "value": id}}, page.Result[i]["keys"])
	}
	require.Equal(t, next, page.PagingMetadata.Cursor)
}
