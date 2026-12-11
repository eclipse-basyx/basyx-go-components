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
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	registryservice "github.com/eclipse-basyx/basyx-go-components/internal/aasregistry/api"
	registrystore "github.com/eclipse-basyx/basyx-go-components/internal/aasregistry/persistence"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	registrycontroller "github.com/eclipse-basyx/basyx-go-components/pkg/aasregistryapi"
	"github.com/go-chi/chi/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
)

func TestEmbeddedDescriptorPageRequiresVisibleOwner(t *testing.T) {
	cfg := &common.Config{}
	ctx := common.ContextWithConfig(t.Context(), cfg)
	db, err := sql.Open("pgx", aasRegistryIntegrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	backend, err := registrystore.NewPostgreSQLAASRegistryDatabaseFromDB(db, false)
	require.NoError(t, err)
	owner := fmt.Sprintf("urn:embedded:read:owner:%d", time.Now().UnixNano())
	_, err = backend.InsertAdministrationShellDescriptor(ctx, model.AssetAdministrationShellDescriptor{Id: owner, IdShort: "Owner"})
	require.NoError(t, err)
	defer func() { require.NoError(t, backend.DeleteAssetAdministrationShellDescriptorByID(ctx, owner)) }()

	controller := registrycontroller.NewAssetAdministrationShellRegistryAPIAPIController(
		registryservice.NewAssetAdministrationShellRegistryAPIAPIService(*backend), "",
	)
	const pattern = "/shell-descriptors/{aasIdentifier}/submodel-descriptors"
	router := chi.NewRouter()
	router.Method(http.MethodGet, pattern, common.NewConditionalGuard(cfg).Wrap(pattern, http.HandlerFunc(controller.GetAllSubmodelDescriptorsThroughSuperpath)))
	request := func(id, ownerName, validator string) *httptest.ResponseRecorder {
		formula := descriptorFieldEquals("$aasdesc#idShort", ownerName)
		read := auth.WithQueryFilter(ctx, &auth.QueryFilter{
			Formula: &formula, FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{grammar.RightsEnumREAD: formula},
		})
		req := httptest.NewRequestWithContext(read, http.MethodGet, "/shell-descriptors/"+common.EncodeString(id)+"/submodel-descriptors", nil)
		if validator != "" {
			req.Header.Set("If-None-Match", validator)
		}
		recorder := httptest.NewRecorder()
		router.ServeHTTP(recorder, req)
		return recorder
	}

	visible := request(owner, "Owner", "")
	require.Equal(t, http.StatusOK, visible.Code, visible.Body.String())
	require.JSONEq(t, `{"paging_metadata":{},"result":[]}`, visible.Body.String())
	etag := visible.Header().Get("ETag")
	require.NotEmpty(t, etag)
	require.Equal(t, http.StatusNotModified, request(owner, "Owner", etag).Code)
	for _, validator := range []string{"", etag, "*"} {
		for _, id := range []string{owner, owner + ":missing"} {
			page := request(id, "Other", validator)
			require.Equal(t, http.StatusNotFound, page.Code, page.Body.String())
			require.Empty(t, page.Header().Get("ETag"))
		}
	}
}
