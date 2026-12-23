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

package bench

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	registrydb "github.com/eclipse-basyx/basyx-go-components/internal/aasregistry/persistence"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/eclipse-basyx/basyx-go-components/internal/digitaltwinregistry"
	"github.com/eclipse-basyx/basyx-go-components/internal/discoveryservice/api"
	discovery "github.com/eclipse-basyx/basyx-go-components/internal/discoveryservice/persistence"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"
)

const discoveryWriteTestPolicy = `{
  "AllAccessPermissionRules": {
    "DEFACLS":[
      {"name":"write","acl":{"ATTRIBUTES":[{"CLAIM":"role"}],"RIGHTS":["CREATE","UPDATE"],"ACCESS":"ALLOW"}},
      {"name":"remove","acl":{"ATTRIBUTES":[{"CLAIM":"role"}],"RIGHTS":["DELETE"],"ACCESS":"ALLOW"}}
    ],
    "rules":[
      {"USEACL":"write","OBJECTS":[{"ROUTE":"/lookup/shells/*"}],"FORMULA":{"$eq":[{"$field":"$bd#specificAssetIds[].externalSubjectId.keys[].value"},{"$strVal":"alpha"}]}},
      {"USEACL":"write","OBJECTS":[{"ROUTE":"/lookup/shells/*"}],"FORMULA":{"$eq":[{"$field":"$bd#specificAssetIds[].externalSubjectId.keys[].value"},{"$strVal":"beta"}]}},
      {"USEACL":"remove","OBJECTS":[{"ROUTE":"/lookup/shells/*"}],"FORMULA":{"$eq":[{"$field":"$bd#specificAssetIds[].externalSubjectId.keys[].value"},{"$strVal":"beta"}]}}
    ]
  }
}`

func discoveryWritePolicyContext(t *testing.T, method, id, policy string) context.Context {
	t.Helper()
	router := chi.NewRouter()
	const pattern = "/lookup/shells/{aasIdentifier}"
	router.MethodFunc(method, pattern, func(http.ResponseWriter, *http.Request) {})
	accessModel, err := auth.ParseAccessModel([]byte(policy), router, "")
	require.NoError(t, err)
	cfg := &common.Config{}
	cfg.ABAC.Enabled = true
	req := httptest.NewRequestWithContext(common.ContextWithConfig(t.Context(), cfg), method, "/lookup/shells/"+common.EncodeString(id), nil)
	req = req.WithContext(context.WithValue(req.Context(), auth.ClaimsKey, auth.Claims{"role": "test"}))
	var ctx context.Context
	middleware := auth.ABACMiddleware(auth.ABACSettings{Enabled: true, Model: accessModel})
	middleware(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { ctx = r.Context() })).ServeHTTP(httptest.NewRecorder(), req)
	require.NotNil(t, ctx, "test policy must admit the route for backend evaluation")
	return ctx
}

func discoveryWriteFixture(t *testing.T) (*sql.DB, *discovery.PostgreSQLDiscoveryDatabase, string) {
	t.Helper()
	db, err := common.NewDatabaseConnection(testenv.PostgresKeywordDSNFromEnv("BASYX_IT_DB_PORT", 5432, "basyxTestDB"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	store, err := discovery.NewPostgreSQLDiscoveryBackendFromDB(db)
	require.NoError(t, err)
	id := fmt.Sprintf("urn:test:discovery-policy:%d", time.Now().UnixNano())
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(t.Context()), 10*time.Second)
		defer cancel()
		err := store.DeleteAllAssetLinks(common.ContextWithConfig(ctx, &common.Config{}), id)
		if !common.IsErrNotFound(err) {
			require.NoError(t, err)
		}
	})
	return db, store, id
}

func TestDiscoveryWriteAuthorization(t *testing.T) {
	db, store, id := discoveryWriteFixture(t)
	service := api.NewAssetAdministrationShellBasicDiscoveryAPIAPIService(*store)
	encoded := common.EncodeString(id)
	inspector := common.ContextWithConfig(t.Context(), &common.Config{})
	write := discoveryWritePolicyContext(t, http.MethodPost, id, discoveryWriteTestPolicy)
	remove := discoveryWritePolicyContext(t, http.MethodDelete, id, discoveryWriteTestPolicy)
	links := func(subject string) []types.ISpecificAssetID {
		link := types.NewSpecificAssetID("part", "123")
		link.SetExternalSubjectID(types.NewReference(types.ReferenceTypesExternalReference, []types.IKey{types.NewKey(types.KeyTypesGlobalReference, subject)}))
		return []types.ISpecificAssetID{link}
	}
	revision := func() int64 {
		q, args, err := goqu.Dialect(common.Dialect).Select(conditional.RevisionExpression(conditional.Ref(conditional.KindDiscoveryEntry, id))).Prepared(true).ToSQL()
		require.NoError(t, err)
		var rev int64
		require.NoError(t, db.QueryRowContext(t.Context(), q, args...).Scan(&rev))
		return rev
	}

	resp, err := service.PostAllAssetLinksByID(write, encoded, links("other"))
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, resp.Code)
	require.Contains(t, model.ErrorText(resp.Body), "DISC-WRITE-DENIED")
	_, err = store.GetAllAssetLinks(inspector, id)
	require.True(t, common.IsErrNotFound(err), "%v", err)

	grants := auth.NewReBACGrantSet()
	require.NoError(t, grants.AllowAllOfKind(auth.SemanticResourceBD, grammar.RightsEnumCREATE, grammar.RightsEnumDELETE))
	require.NoError(t, store.CreateAllAssetLinks(auth.WithReBACGrants(write, grants), id, links("other")))
	outsideRevision := revision()
	for _, incoming := range [][]types.ISpecificAssetID{nil, links("beta")} {
		resp, err = service.AddAllAssetLinksByID(write, encoded, incoming)
		require.NoError(t, err)
		require.Equal(t, http.StatusForbidden, resp.Code)
	}
	require.Equal(t, outsideRevision, revision())
	require.NoError(t, store.DeleteAllAssetLinks(auth.WithReBACGrants(remove, grants), id))

	resp, err = service.PostAllAssetLinksByID(write, encoded, links("alpha"))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resp.Code)
	require.Len(t, resp.Body, 1)
	require.NoError(t, store.CreateAllAssetLinks(write, id, links("alpha")))
	before := revision()
	require.Positive(t, before)
	err = store.CreateAllAssetLinks(write, id, links("beta"))
	require.True(t, common.IsErrDenied(err), "%v", err)
	resp, err = service.DeleteAllAssetLinksByID(remove, encoded)
	require.NoError(t, err)
	require.Equal(t, http.StatusForbidden, resp.Code)
	require.Contains(t, model.ErrorText(resp.Body), "DISC-DELETE-DENIED")
	require.Equal(t, before, revision())
	stored, err := store.GetAllAssetLinks(inspector, id)
	require.NoError(t, err)
	require.Len(t, stored, 1)
	require.Equal(t, "alpha", stored[0].ExternalSubjectID().Keys()[0].Value())

	require.NoError(t, store.AddAllAssetLinks(write, id, links("beta")))
	stored, err = store.GetAllAssetLinks(inspector, id)
	require.NoError(t, err)
	require.Len(t, stored, 2)
	before = revision()
	require.NoError(t, store.AddAllAssetLinks(write, id, nil))
	require.Equal(t, before, revision())
	resp, err = service.DeleteAllAssetLinksByID(remove, encoded)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, resp.Code)
	_, err = store.GetAllAssetLinks(inspector, id)
	require.True(t, common.IsErrNotFound(err), "%v", err)
}

func TestDiscoveryUsesTheRightForTheStoredEntry(t *testing.T) {
	_, store, id := discoveryWriteFixture(t)
	const oneRight = `{"AllAccessPermissionRules":{
		"DEFACLS":[{"name":"writer","acl":{"ATTRIBUTES":[{"CLAIM":"role"}],"RIGHTS":[%q],"ACCESS":"ALLOW"}}],
		"rules":[{"USEACL":"writer","OBJECTS":[{"ROUTE":"/lookup/shells/*"}],"FORMULA":{"$boolean":true}}]
	}}`
	create := discoveryWritePolicyContext(t, http.MethodPost, id, fmt.Sprintf(oneRight, "CREATE"))
	update := discoveryWritePolicyContext(t, http.MethodPost, id, fmt.Sprintf(oneRight, "UPDATE"))
	first := []types.ISpecificAssetID{types.NewSpecificAssetID("part", "first")}
	second := []types.ISpecificAssetID{types.NewSpecificAssetID("part", "second")}
	inspector := common.ContextWithConfig(t.Context(), &common.Config{})

	require.True(t, common.IsErrDenied(store.CreateAllAssetLinks(update, id, first)))
	require.True(t, common.IsErrDenied(store.AddAllAssetLinks(update, id, nil)))
	require.NoError(t, store.AddAllAssetLinks(create, id, nil))
	_, err := store.GetAllAssetLinks(inspector, id)
	require.True(t, common.IsErrNotFound(err))

	require.NoError(t, store.CreateAllAssetLinks(create, id, first))
	require.True(t, common.IsErrDenied(store.CreateAllAssetLinks(create, id, second)))
	require.True(t, common.IsErrDenied(store.AddAllAssetLinks(create, id, nil)))
	stored, err := store.GetAllAssetLinks(inspector, id)
	require.NoError(t, err)
	require.Len(t, stored, 1)
	require.Equal(t, "first", stored[0].Value())
	require.NoError(t, store.AddAllAssetLinks(update, id, nil))
	require.NoError(t, store.CreateAllAssetLinks(update, id, second))
	stored, err = store.GetAllAssetLinks(inspector, id)
	require.NoError(t, err)
	require.Len(t, stored, 1)
	require.Equal(t, "second", stored[0].Value())
}

func TestDTRAppendWaitsForRegistryDeletion(t *testing.T) {
	db, store, id := discoveryWriteFixture(t)
	ctx, cancel := context.WithTimeout(common.ContextWithConfig(t.Context(), &common.Config{}), 15*time.Second)
	defer cancel()
	registry, err := registrydb.NewPostgreSQLAASRegistryDatabaseFromDB(db, false)
	require.NoError(t, err)
	kind := types.AssetKindInstance
	descriptor := model.AssetAdministrationShellDescriptor{Id: id, IdShort: "DiscoveryWriter", AssetKind: &kind}
	_, err = registry.InsertAdministrationShellDescriptor(ctx, descriptor)
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(common.ContextWithConfig(context.WithoutCancel(t.Context()), &common.Config{}), 10*time.Second)
		defer done()
		err := registry.DeleteAssetAdministrationShellDescriptorByID(cleanup, id)
		if !common.IsErrNotFound(err) {
			require.NoError(t, err)
		}
	})

	dtr := digitaltwinregistry.NewCustomDiscoveryService(api.NewAssetAdministrationShellBasicDiscoveryAPIAPIService(*store))
	encoded := common.EncodeString(id)
	links := []types.ISpecificAssetID{types.NewSpecificAssetID("part", "123")}
	resp, err := dtr.PostAllAssetLinksByID(ctx, encoded, links)
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, resp.Code)

	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	var blocker int
	dialect := goqu.Dialect(common.Dialect)
	pidQuery, _, err := dialect.Select(goqu.Func("pg_backend_pid")).ToSQL()
	require.NoError(t, err)
	require.NoError(t, tx.QueryRowContext(ctx, pidQuery).Scan(&blocker))
	failed, err := registry.DeleteAssetAdministrationShellDescriptorsByIDsInTransaction(ctx, tx, []string{id})
	require.NoError(t, err)
	require.Equal(t, -1, failed)

	type outcome struct {
		response model.ImplResponse
		err      error
	}
	done := make(chan outcome, 1)
	go func() {
		response, appendErr := dtr.PostAllAssetLinksByID(ctx, encoded, links)
		done <- outcome{response, appendErr}
	}()
	waiting := dialect.From("pg_locks").Select(goqu.L("1")).Where(
		goqu.C("locktype").Eq("advisory"), goqu.C("granted").IsFalse(),
		goqu.L("? = ANY(?)", blocker, goqu.Func("pg_blocking_pids", goqu.C("pid"))))
	q, args, err := dialect.Select(goqu.Exists(waiting)).Prepared(true).ToSQL()
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		var blocked bool
		if err := db.QueryRowContext(ctx, q, args...).Scan(&blocked); err != nil {
			return false
		}
		return blocked
	}, 8*time.Second, 20*time.Millisecond)
	require.NoError(t, common.CommitTransaction(tx))
	select {
	case result := <-done:
		require.NoError(t, result.err)
		require.Equal(t, http.StatusNotFound, result.response.Code)
		require.Contains(t, model.ErrorText(result.response.Body), id)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	stored, err := store.GetAllAssetLinks(ctx, id)
	require.NoError(t, err)
	require.Empty(t, stored)
}
