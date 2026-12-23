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
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	aasapi "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/api"
	aasp "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/persistence"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	smapi "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/api"
	smp "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence"
	"github.com/stretchr/testify/require"
)

func TestWriteDenialResponses(t *testing.T) {
	db, err := sql.Open("pgx", integrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	aasdb, err := aasp.NewAssetAdministrationShellDatabaseFromDB(db, "off")
	require.NoError(t, err)
	smdb, err := smp.NewSubmodelDatabaseFromDB(db, nil, "off")
	require.NoError(t, err)
	ctx := common.ContextWithConfig(t.Context(), &common.Config{})
	shells := aasapi.NewAssetAdministrationShellRepositoryAPIAPIService(ctx, aasdb, smdb, false)
	submodels := smapi.NewSubmodelRepositoryAPIAPIService(ctx, *smdb)
	id := fmt.Sprintf("urn:basyx:write-contract:%d", time.Now().UnixNano())
	ref := func(key string) types.IReference {
		return types.NewReference(types.ReferenceTypesModelReference, []types.IKey{types.NewKey(types.KeyTypesSubmodel, key)})
	}
	shell := types.NewAssetAdministrationShell(id, types.NewAssetInformation(types.AssetKindInstance))
	reference := ref(id + ":submodel")
	shell.SetSubmodels([]types.IReference{reference})
	otherShell := types.NewAssetAdministrationShell(id+":other", types.NewAssetInformation(types.AssetKindInstance))
	require.NoError(t, aasdb.CreateAssetAdministrationShell(ctx, shell))
	t.Cleanup(func() { _ = aasdb.DeleteAssetAdministrationShellByID(context.WithoutCancel(ctx), shell.ID()) })
	property := types.NewProperty(types.DataTypeDefXSDString)
	name, value := "State", "original"
	property.SetIDShort(&name)
	property.SetValue(&value)
	submodel := types.NewSubmodel(id)
	submodel.SetSubmodelElements([]types.ISubmodelElement{property})
	require.NoError(t, smdb.CreateSubmodel(ctx, submodel))
	t.Cleanup(func() { _ = smdb.DeleteSubmodel(context.WithoutCancel(ctx), id) })

	shellRevision := writeContractRevision(ctx, t, db, conditional.KindAAS, id)
	submodelRevision := writeContractRevision(ctx, t, db, conditional.KindSubmodel, id)
	const shellFilter = `{"$eq":[{"$field":"$aas#idShort"},{"$strVal":"permitted"}]}`
	const submodelFilter = `{"$eq":[{"$field":"$sm#idShort"},{"$strVal":"permitted"}]}`
	t.Run("Shell create", func(t *testing.T) {
		writer := writeRuleContext(ctx, t, grammar.RightsEnumCREATE, shellFilter)
		first, err := shells.PostAssetAdministrationShell(writer, shell)
		require.NoError(t, err)
		second, err := shells.PostAssetAdministrationShell(writer, otherShell)
		require.NoError(t, err)
		requireSameWriteDenial(t, first, second)
		allowed, err := shells.PostAssetAdministrationShell(ctx, shell)
		require.NoError(t, err)
		require.Equal(t, http.StatusConflict, allowed.Code)
		_, err = aasdb.GetAssetAdministrationShellByID(ctx, otherShell.ID())
		require.True(t, common.IsErrNotFound(err))
	})
	t.Run("Shell reference append", func(t *testing.T) {
		writer := writeRuleContext(ctx, t, grammar.RightsEnumUPDATE, shellFilter)
		first, err := shells.PostSubmodelReferenceAasRepository(writer, common.EncodeString(id), reference)
		require.NoError(t, err)
		second, err := shells.PostSubmodelReferenceAasRepository(writer, common.EncodeString(id), ref(id+":other"))
		require.NoError(t, err)
		requireSameWriteDenial(t, first, second)
		allowed, err := shells.PostSubmodelReferenceAasRepository(ctx, common.EncodeString(id), reference)
		require.NoError(t, err)
		require.Equal(t, http.StatusConflict, allowed.Code)
		stored, err := aasdb.GetAssetAdministrationShellByID(ctx, id)
		require.NoError(t, err)
		require.Len(t, stored.Submodels(), 1)
	})
	t.Run("Shell delete", func(t *testing.T) {
		writer := writeRuleContext(ctx, t, grammar.RightsEnumDELETE, shellFilter)
		first, err := shells.DeleteAssetAdministrationShellById(writer, common.EncodeString(id))
		require.NoError(t, err)
		missing := common.EncodeString(otherShell.ID())
		second, err := shells.DeleteAssetAdministrationShellById(writer, missing)
		require.NoError(t, err)
		requireSameWriteDenial(t, first, second)
		allowed, err := shells.DeleteAssetAdministrationShellById(writeRuleContext(ctx, t, grammar.RightsEnumDELETE, `{"$boolean":true}`), missing)
		require.NoError(t, err)
		require.Equal(t, http.StatusNotFound, allowed.Code)
		_, err = aasdb.GetAssetAdministrationShellByID(ctx, id)
		require.NoError(t, err)
	})
	t.Run("Submodel value patch", func(t *testing.T) {
		patch := map[string]json.RawMessage{"State": json.RawMessage(`"updated"`)}
		writer := writeRuleContext(ctx, t, grammar.RightsEnumUPDATE, submodelFilter)
		first, err := submodels.PatchSubmodelByIDValueOnly(writer, common.EncodeString(id), patch, "")
		require.NoError(t, err)
		missing := common.EncodeString(otherShell.ID())
		second, err := submodels.PatchSubmodelByIDValueOnly(writer, missing, patch, "")
		require.NoError(t, err)
		requireSameWriteDenial(t, first, second)
		allowed, err := submodels.PatchSubmodelByIDValueOnly(writeRuleContext(ctx, t, grammar.RightsEnumUPDATE, `{"$boolean":true}`), missing, patch, "")
		require.NoError(t, err)
		require.Equal(t, http.StatusNotFound, allowed.Code)
	})
	require.Equal(t, shellRevision, writeContractRevision(ctx, t, db, conditional.KindAAS, id))
	require.Equal(t, submodelRevision, writeContractRevision(ctx, t, db, conditional.KindSubmodel, id))
	stored, err := smdb.GetSubmodelByID(ctx, id, "deep", false, false)
	require.NoError(t, err)
	require.Len(t, stored.SubmodelElements(), 1)
	storedProperty, ok := stored.SubmodelElements()[0].(types.IProperty)
	require.True(t, ok)
	require.Equal(t, &value, storedProperty.Value())
}

func TestConcurrentAuthorizedShellPutAndPost(t *testing.T) {
	db, err := sql.Open("pgx", integrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repository, err := aasp.NewAssetAdministrationShellDatabaseFromDB(db, "off")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(common.ContextWithConfig(t.Context(), &common.Config{}), 20*time.Second)
	defer cancel()

	id := fmt.Sprintf("urn:basyx:concurrent-shell:%d", time.Now().UnixNano())
	name := "permitted"
	shell := types.NewAssetAdministrationShell(id, types.NewAssetInformation(types.AssetKindInstance))
	shell.SetIDShort(&name)
	t.Cleanup(func() { _ = repository.DeleteAssetAdministrationShellByID(context.WithoutCancel(ctx), id) })

	put, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = put.Rollback() })
	updated, err := repository.PutAssetAdministrationShellByIDInTransaction(ctx, put, id, shell)
	require.NoError(t, err)
	require.False(t, updated)

	post, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = post.Rollback() })
	query, args, err := goqu.Dialect("postgres").Select(goqu.Func("pg_backend_pid")).ToSQL()
	require.NoError(t, err)
	var postPID int
	require.NoError(t, post.QueryRowContext(ctx, query, args...).Scan(&postPID))
	writer := writeRuleContext(ctx, t, grammar.RightsEnumCREATE, `{"$eq":[{"$field":"$aas#idShort"},{"$strVal":"permitted"}]}`)
	done := make(chan error, 1)
	go func() { done <- repository.CreateAssetAdministrationShellInTransaction(writer, post, shell) }()
	waitForShellIdentifierLock(ctx, t, db, postPID)
	require.NoError(t, put.Commit())
	select {
	case err = <-done:
		require.Truef(t, common.IsErrConflict(err), "authorized duplicate: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	require.NoError(t, post.Rollback())
	stored, err := repository.GetAssetAdministrationShellByID(ctx, id)
	require.NoError(t, err)
	require.Equal(t, &name, stored.IDShort())
}

func waitForShellIdentifierLock(ctx context.Context, t *testing.T, db *sql.DB, pid int) {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").From("pg_locks").Select(goqu.COUNT("*")).
		Where(goqu.Ex{"pid": pid, "locktype": "advisory", "granted": false}).Prepared(true).ToSQL()
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		var count int
		return db.QueryRowContext(ctx, query, args...).Scan(&count) == nil && count == 1
	}, 5*time.Second, 10*time.Millisecond, "waiting for the concurrent Shell POST to take its identifier lock")
}

func writeContractRevision(ctx context.Context, t *testing.T, db *sql.DB, kind conditional.Kind, id string) int64 {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").From("resource_revision").Select("revision").
		Where(goqu.Ex{"kind": string(kind), "identifier": id}).Prepared(true).ToSQL()
	require.NoError(t, err)
	var revision int64
	require.NoError(t, db.QueryRowContext(ctx, query, args...).Scan(&revision))
	return revision
}

func writeRuleContext(ctx context.Context, t *testing.T, right grammar.RightsEnum, rule string) context.Context {
	t.Helper()
	var expr grammar.LogicalExpression
	require.NoError(t, json.Unmarshal([]byte(rule), &expr))
	cfg := &common.Config{}
	cfg.ABAC.Enabled = true
	return auth.WithQueryFilter(common.ContextWithConfig(ctx, cfg), &auth.QueryFilter{
		Formula: &expr, FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{right: expr},
	})
}

func requireSameWriteDenial(t *testing.T, first, second model.ImplResponse) {
	t.Helper()
	for _, result := range []model.ImplResponse{first, second} {
		require.Equal(t, http.StatusForbidden, result.Code)
		require.IsType(t, model.Result{}, result.Body)
		require.Len(t, result.Body.(model.Result).Messages, 1)
	}
	a, b := first.Body.(model.Result).Messages[0], second.Body.(model.Result).Messages[0]
	a.Timestamp, b.Timestamp = "", ""
	require.Equal(t, a, b)
}
