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
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	aasapi "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/api"
	aasp "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/persistence"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	gen "github.com/eclipse-basyx/basyx-go-components/pkg/aasrepositoryapi/go"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestShellReferencePagesProjectBeforePagination(t *testing.T) {
	db, err := sql.Open("pgx", integrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo, err := aasp.NewAssetAdministrationShellDatabaseFromDB(db, "off")
	require.NoError(t, err)
	previous := history.ActiveConfig()
	history.Configure(history.Config{Mode: history.ModeOff})
	t.Cleanup(func() { history.Configure(previous) })
	cfg := &common.Config{}
	cfg.Server.Pagination.DefaultLimit = 100
	cfg.Server.Pagination.MaxLimit = 1000
	ctx := common.ContextWithConfig(context.WithoutCancel(t.Context()), cfg)
	shell := types.NewAssetAdministrationShell("urn:shell:"+uuid.NewString(), types.NewAssetInformation(types.AssetKindInstance))
	for _, values := range [][]string{{"prefix"}, {"one", "private"}, {"two"}, {"suffix"}} {
		keys := make([]types.IKey, 0, len(values))
		for _, value := range values {
			keys = append(keys, types.NewKey(types.KeyTypesSubmodel, value))
		}
		shell.SetSubmodels(append(shell.Submodels(), types.NewReference(types.ReferenceTypesModelReference, keys)))
	}
	require.NoError(t, repo.CreateAssetAdministrationShell(ctx, shell))
	t.Cleanup(func() { require.NoError(t, repo.DeleteAssetAdministrationShellByID(ctx, shell.ID())) })
	router := chi.NewRouter()
	guard := common.NewConditionalGuard(cfg)
	service := aasapi.NewAssetAdministrationShellRepositoryAPIAPIService(ctx, repo, nil, false)
	for _, route := range gen.NewAssetAdministrationShellRepositoryAPIAPIController(service, "", "off").Routes() {
		router.Method(route.Method, route.Pattern, guard.Wrap(route.Pattern, route.HandlerFunc))
	}
	read := func(ctx context.Context, cursor, etag string) *httptest.ResponseRecorder {
		url := "/shells/" + common.EncodeString(shell.ID()) + "/submodel-refs?limit=1"
		if cursor != "" {
			url += "&cursor=" + cursor
		}
		req := httptest.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		req.Header.Set("If-None-Match", etag)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	page := func(rec *httptest.ResponseRecorder, keys ...string) string {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var data struct {
			Result []struct{ Keys []struct{ Value string } }
			Paging struct{ Cursor string } `json:"paging_metadata"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &data))
		if len(keys) == 0 {
			require.Empty(t, data.Result)
		} else {
			require.Len(t, data.Result, 1)
			var found []string
			for _, key := range data.Result[0].Keys {
				found = append(found, key.Value)
			}
			require.Equal(t, keys, found)
		}
		return data.Paging.Cursor
	}
	firstFull := read(ctx, "", "")
	secondFull := page(firstFull, "prefix")
	thirdFull := page(read(ctx, secondFull, ""), "one", "private")
	lastFull := page(read(ctx, thirdFull, ""), "two")
	require.NotEmpty(t, lastFull)
	var selected grammar.LogicalExpression
	require.NoError(t, json.Unmarshal([]byte(`{"$or":[{"$eq":[{"$field":"$aas#submodels[].keys[].value"},{"$strVal":"one"}]},{"$eq":[{"$field":"$aas#submodels[].keys[].value"},{"$strVal":"two"}]}]}`), &selected))
	for _, fragment := range []grammar.FragmentStringPattern{"$aas#submodels[]", "$aas#submodels[].keys[]"} {
		filtered := auth.WithQueryFilter(ctx, &auth.QueryFilter{Filters: auth.FragmentFilters{fragment: auth.NewFragmentFilterPredicate(selected, true)}})
		unrestrictedMatch := auth.WithQueryFilter(ctx, &auth.QueryFilter{Filters: auth.FragmentFilters{fragment: auth.NewFragmentFilterPredicate(selected, false)}})
		require.Equal(t, secondFull, page(read(unrestrictedMatch, "", ""), "prefix"))
		require.Empty(t, page(read(filtered, lastFull, "")))
		first := read(filtered, "", firstFull.Header().Get("ETag"))
		next := page(first, "one")
		require.NotEmpty(t, next)
		require.Empty(t, page(read(filtered, next, ""), "two"))
		etag := first.Header().Get("ETag")
		require.NotEmpty(t, etag)
		require.Equal(t, http.StatusNotModified, read(filtered, "", etag).Code)
	}
	deny := false
	none := auth.WithQueryFilter(ctx, &auth.QueryFilter{Filters: auth.FragmentFilters{"$aas#submodels[]": auth.NewFragmentFilterPredicate(grammar.LogicalExpression{Boolean: &deny}, false)}})
	require.Empty(t, page(read(none, "", "")))
}
