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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	aasp "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/persistence"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestMaskedContainerPathListing(t *testing.T) {
	h := newIDShortHarness(t, "off", idShortService{})
	id := "urn:paths:" + uuid.NewString()
	property := map[string]any{"modelType": "Property", "idShort": "Child", "valueType": "xs:string"}
	group := map[string]any{"modelType": "SubmodelElementCollection", "idShort": "Group", "value": []any{property}}
	list := map[string]any{"modelType": "SubmodelElementList", "idShort": "List", "typeValueListElement": "Property", "valueTypeListElement": "xs:string", "value": []any{map[string]any{"modelType": "Property", "valueType": "xs:string"}}}
	idShort := "ContainerPaths"
	sm := idShortPayload(id, &idShort)
	sm["submodelElements"] = []any{map[string]any{"modelType": "SubmodelElementCollection", "idShort": "Root", "value": []any{group, list}}}
	h.create(t, sm, http.StatusCreated)
	deny := false
	mask := auth.NewFragmentFilterPredicate(grammar.LogicalExpression{Boolean: &deny}, false)
	ctx := auth.WithQueryFilter(h.ctx, &auth.QueryFilter{Filters: auth.FragmentFilters{"$sme.Root.Group#value": mask, "$sme.Root.List#value": mask}})
	request := func(path string) []byte {
		t.Helper()
		rec := httptest.NewRecorder()
		h.handler.ServeHTTP(rec, httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return rec.Body.Bytes()
	}
	for _, tc := range []struct {
		path string
		want []string
	}{
		{"Root/$path", []string{"Root", "Root.Group", "Root.List"}},
		{"Root.Group/$path", []string{"Root.Group"}},
		{"Root.List/$path?level=core", []string{"Root.List"}},
		{"Root.Group.Child/$path", []string{"Root.Group.Child"}},
		{"Root.List[0]/$path", []string{"Root.List[0]"}},
	} {
		var paths []string
		require.NoError(t, json.Unmarshal(request(h.path(id)+"/submodel-elements/"+tc.path), &paths))
		require.Equal(t, tc.want, paths, tc.path)
	}
	want := []string{"Root", "Root.Group", "Root.List"}
	var direct []string
	require.NoError(t, json.Unmarshal(request(h.path(id)+"/$path"), &direct))
	require.Equal(t, want, direct)
	for _, path := range []string{h.path(id) + "/submodel-elements/$path?limit=3", "/submodels/$path?idShort=ContainerPaths&limit=3"} {
		var page struct {
			Result []string
			Paging struct{ Cursor string } `json:"paging_metadata"`
		}
		require.NoError(t, json.Unmarshal(request(path), &page))
		require.Equal(t, want, page.Result, path)
		require.Empty(t, page.Paging.Cursor, path)
	}
}

func TestReadGrantCoversNestedContainerValues(t *testing.T) {
	h := newIDShortHarness(t, "off", idShortService{})
	id := "urn:nested-values:" + uuid.NewString()
	property := map[string]any{"modelType": "Property", "idShort": "Reading", "valueType": "xs:string", "value": "visible reading"}
	property["semanticId"] = map[string]any{"type": "ExternalReference", "keys": []map[string]string{{"type": "GlobalReference", "value": "urn:sample:reading"}}}

	inner := map[string]any{"modelType": "SubmodelElementCollection", "idShort": "Inner", "value": []any{property}}
	sm := idShortPayload(id, nil)
	sm["submodelElements"] = []any{map[string]any{"modelType": "SubmodelElementCollection", "idShort": "Group", "value": []any{inner}}}
	h.create(t, sm, http.StatusCreated)

	router := chi.NewRouter()
	guard := common.NewConditionalGuard(nil)
	err := chi.Walk(h.handler.(*chi.Mux), func(method, route string, handler http.Handler, _ ...func(http.Handler) http.Handler) error {
		router.Method(method, route, guard.Wrap(route, handler))
		return nil
	})
	require.NoError(t, err)
	full := nestedProjectionReadModel(t, router, "", "/submodels/*", "")
	narrow := nestedProjectionReadModel(t, router, "", "/submodels/*", "$sme.Group#value", "$sme.Group.Inner#value")
	restored := nestedProjectionReadModel(t, router, "", "/submodels/*", "$sme.Group.Inner#value", "$sme.Group#value", "")
	read := func(model *auth.AccessModel, path string, tag string) *httptest.ResponseRecorder {
		return readNestedProjection(h.ctx, router, model, path, tag)
	}
	group := h.path(id) + "/submodel-elements/Group"
	for _, path := range []string{h.path(id), group, group + "/$value", group + "/$path"} {
		t.Run(path, func(t *testing.T) {
			all := read(full, path, "")
			require.Equal(t, http.StatusOK, all.Code, all.Body.String())
			require.Contains(t, all.Body.String(), "Reading")
			fullTag := all.Header().Get("ETag")
			require.NotEmpty(t, fullTag)
			projected := read(narrow, path, fullTag)
			require.Equal(t, http.StatusOK, projected.Code, projected.Body.String())
			require.NotContains(t, projected.Body.String(), "Reading")
			require.Contains(t, projected.Body.String(), "Inner")
			tag := projected.Header().Get("ETag")
			require.NotEmpty(t, tag)
			require.NotEqual(t, fullTag, tag)
			require.Equal(t, http.StatusNotModified, read(narrow, path, tag).Code)
			require.Equal(t, all.Body.String(), read(restored, path, "").Body.String())
		})
	}
	direct := read(narrow, group+".Inner/$value", "")
	require.Equal(t, http.StatusOK, direct.Code, direct.Body.String())
	require.Contains(t, direct.Body.String(), "visible reading")
	checkMountedContainerReads(h.ctx, t, router, h.path(id), direct.Body.String())
	checkSMEValueFieldGrants(h.ctx, t, router, group)
	semantic := nestedProjectionReadModel(t, router, "", "/submodels/*", "$sme.Group#value", "$sme#semanticId")
	nested := read(semantic, group, "")
	require.Equal(t, http.StatusOK, nested.Code, nested.Body.String())
	require.NotContains(t, nested.Body.String(), "urn:sample:reading")
	addressed := read(semantic, group+".Inner.Reading", "")
	require.Equal(t, http.StatusOK, addressed.Code, addressed.Body.String())
	require.Contains(t, addressed.Body.String(), "urn:sample:reading")
	broad := nestedProjectionReadModel(t, router, "", "/submodels/*", "$sme#value", "$sme.Group.Inner#value")
	projected := read(broad, group+"/$path", "")
	require.Equal(t, http.StatusOK, projected.Code, projected.Body.String())
	require.JSONEq(t, `["Group","Group.Inner"]`, projected.Body.String())
}

func checkMountedContainerReads(ctx context.Context, t *testing.T, apiRouter *chi.Mux, submodelPath, directValue string) {
	t.Helper()
	const base = "/environment"
	const route = "/submodels/*"
	root := chi.NewRouter()
	root.Mount(base, apiRouter)
	group := base + submodelPath + "/submodel-elements/Group"
	valueOnly := nestedProjectionReadModel(t, apiRouter, base, route, "$sme.Group#value", "$sme.Group.Inner#value")
	read := func(model *auth.AccessModel, path string) string {
		t.Helper()
		response := readNestedProjection(ctx, root, model, path, "")
		require.Equal(t, http.StatusOK, response.Code, response.Body.String())
		return response.Body.String()
	}
	for _, encoded := range []string{".Inner", "%2EInner", ".%49nner"} {
		require.JSONEq(t, directValue, read(valueOnly, group+encoded+"/$value"))
	}
	const projected = `["Group","Group.Inner"]`
	const complete = `["Group","Group.Inner","Group.Inner.Reading"]`
	structural := nestedProjectionReadModel(t, apiRouter, base, route, "$sme.Group#value", "$sme.Group.Inner.Reading")
	restored := nestedProjectionReadModel(t, apiRouter, base, route, "$sme.Group#value", "$sme.Group.Inner.Reading", "")
	for _, model := range []*auth.AccessModel{valueOnly, structural} {
		require.JSONEq(t, projected, read(model, group+"/$path"))
		var page struct{ Result []string }
		require.NoError(t, json.Unmarshal([]byte(read(model, base+submodelPath+"/submodel-elements/$path?limit=3")), &page))
		require.Equal(t, []string{"Group", "Group.Inner"}, page.Result)
	}
	require.JSONEq(t, `["Group.Inner.Reading"]`, read(structural, group+".Inner.Reading/$path"))
	require.JSONEq(t, complete, read(restored, group+"/$path"))
}

func readNestedProjection(ctx context.Context, router http.Handler, model *auth.AccessModel, path, etag string) *httptest.ResponseRecorder {
	ctx = context.WithValue(ctx, auth.ClaimsKey, auth.Claims{})
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	rec := httptest.NewRecorder()
	auth.ABACMiddleware(auth.ABACSettings{Enabled: true, Model: model})(router).ServeHTTP(rec, req)
	return rec
}

func checkSMEValueFieldGrants(ctx context.Context, t *testing.T, router *chi.Mux, group string) {
	t.Helper()
	const route = "/submodels/*"
	const property = "$sme.Group.Inner.Reading#"
	leaf := group + ".Inner.Reading"
	for _, field := range []string{"valueType", "language"} {
		t.Run(field, func(t *testing.T) {
			project := func(path string, masks ...string) string {
				t.Helper()
				response := readNestedProjection(ctx, router, nestedProjectionReadModel(t, router, "", route, masks...), path, "")
				require.Equal(t, http.StatusOK, response.Code, response.Body.String())
				return response.Body.String()
			}
			value := property + "value"
			require.NotContains(t, project(leaf, value, property+field), "visible reading")
			require.Contains(t, project(leaf, value, property+field, ""), "visible reading")
			container := "$sme.Group#" + field
			semantic := property + "semanticId"
			require.NotContains(t, project(group, container, semantic), "urn:sample:reading")
			require.Contains(t, project(leaf, container, semantic), "urn:sample:reading")
		})
	}
}

func nestedProjectionReadModel(t *testing.T, router *chi.Mux, base, route string, masks ...string) *auth.AccessModel {
	t.Helper()
	var rules []map[string]any
	for _, mask := range masks {
		rule := map[string]any{
			"ACL":     map[string]any{"ATTRIBUTES": []map[string]string{{"GLOBAL": "ANONYMOUS"}}, "RIGHTS": []string{"READ"}, "ACCESS": "ALLOW"},
			"OBJECTS": []map[string]string{{"ROUTE": route}},
			"FORMULA": map[string]bool{"$boolean": true},
		}
		if mask != "" {
			rule["FILTER"] = map[string]any{"FRAGMENT": mask, "CONDITION": map[string]bool{"$boolean": false}}
		}
		rules = append(rules, rule)
	}
	raw, err := json.Marshal(map[string]any{"AllAccessPermissionRules": map[string]any{"rules": rules}})
	require.NoError(t, err)
	model, err := auth.ParseAccessModel(raw, router, base)
	require.NoError(t, err)
	return model
}

func TestShellAndPassportReferencesRespectReadGrants(t *testing.T) {
	h := newIDShortHarness(t, "off", idShortService{})
	id := "urn:nested-passport:" + uuid.NewString()
	shellID, metadataID, productID := id+":shell", id+":metadata", id+":asset"
	ref := func(kind, key, value string) map[string]any {
		return map[string]any{"type": kind, "keys": []map[string]string{{"type": key, "value": value}}}
	}
	sm := idShortPayload(metadataID, nil)
	sm["semanticId"] = ref("ExternalReference", "GlobalReference", id+":sem")
	sm["submodelElements"] = []map[string]any{{"modelType": "Property", "idShort": "digitalProductPassportId", "valueType": "xs:string", "value": id}}
	h.create(t, sm, http.StatusCreated)
	h.json(t, http.MethodPost, "/shells", map[string]any{
		"modelType": "AssetAdministrationShell", "id": shellID,
		"submodels": []any{ref("ModelReference", "Submodel", metadataID)},
		"assetInformation": map[string]any{"assetKind": "Instance", "globalAssetId": productID, "specificAssetIds": []any{
			map[string]any{"name": "serial", "value": "1", "externalSubjectId": ref("ExternalReference", "GlobalReference", id+":subject")},
		}},
	}, http.StatusCreated)
	path := "/shells/" + common.EncodeString(shellID)
	t.Cleanup(func() { h.json(t, http.MethodDelete, path, nil, http.StatusNoContent) })
	repository, err := aasp.NewAssetAdministrationShellDatabaseFromDB(h.db, "off")
	require.NoError(t, err)
	for _, suffix := range []string{"", "/asset-information"} {
		route := "/shells/*" + suffix
		router := h.handler.(*chi.Mux)
		open := nestedProjectionReadModel(t, router, "", route, "")
		full := readNestedProjection(h.ctx, router, open, path+suffix, "")
		require.Equal(t, http.StatusOK, full.Code, full.Body.String())
		require.Contains(t, full.Body.String(), id+":subject")
		shell := nestedProjectionReadModel(t, router, "", route, "$aas#assetInformation.specificAssetIds[]", "$aas#assetInformation.specificAssetIds[].externalSubjectId")
		rec := readNestedProjection(h.ctx, router, shell, path+suffix, "")
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		require.Contains(t, rec.Body.String(), "serial")
		require.NotContains(t, rec.Body.String(), id+":subject")
	}
	router := chi.NewRouter()
	router.Post("/v1/dppsByProductIds", func(http.ResponseWriter, *http.Request) {})
	for _, test := range []struct {
		masks   []string
		visible bool
	}{
		{[]string{"$sme.digitalProductPassportId", "$sme.digitalProductPassportId#value"}, false},
		{[]string{"$sme.digitalProductPassportId#value", "$sme.digitalProductPassportId", ""}, true},
	} {
		model := nestedProjectionReadModel(t, router, "", "/v1/dppsByProductIds", test.masks...)
		decision := model.AuthorizeWithFilterWithOptions(auth.EvalInput{Method: http.MethodPost, Path: "/v1/dppsByProductIds"}, grammar.DefaultSimplifyOptions())
		require.True(t, decision.Allowed)
		ids, _, err := repository.GetDPPIDsByAssetAndMetadataSemanticIDs(auth.WithQueryFilter(h.ctx, decision.QueryFilter), []string{productID}, []string{id + ":sem"}, 10, "")
		require.NoError(t, err)
		if test.visible {
			require.Equal(t, []string{id}, ids)
		} else {
			require.Empty(t, ids)
		}
	}
}
