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

	"github.com/FriedJannik/aas-go-sdk/types"
	aasp "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/persistence"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
)

const (
	firstReferenceIsB  = `{"$eq":[{"$field":"$aas#submodels[0].keys[0].value"},{"$strVal":"urn:sm:b"}]}`
	secondReferenceIsB = `{"$eq":[{"$field":"$aas#submodels[1].keys[0].value"},{"$strVal":"urn:sm:b"}]}`
)

func TestIndexedSubmodelReferenceRulesFollowListAfterDelete(t *testing.T) {
	db, err := sql.Open("pgx", integrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	repo, err := aasp.NewAssetAdministrationShellDatabaseFromDB(db, "off")
	require.NoError(t, err)
	ctx := common.ContextWithConfig(t.Context(), &common.Config{})
	id := fmt.Sprintf("urn:example:indexed-reference:%d", time.Now().UnixNano())
	shell := types.NewAssetAdministrationShell(id, types.NewAssetInformation(types.AssetKindInstance))
	shell.SetSubmodels([]types.IReference{submodelReference("urn:sm:a"), submodelReference("urn:sm:b"), submodelReference("urn:sm:c")})
	require.NoError(t, repo.CreateAssetAdministrationShell(ctx, shell))
	t.Cleanup(func() { _ = repo.DeleteAssetAdministrationShellByID(context.WithoutCancel(ctx), id) })
	require.NoError(t, repo.DeleteSubmodelReferenceInAssetAdministrationShell(ctx, id, "urn:sm:a"))

	for rule, visible := range map[string]bool{
		firstReferenceIsB:                     true,
		`{"$not":` + firstReferenceIsB + `}`:  false,
		secondReferenceIsB:                    false,
		`{"$not":` + secondReferenceIsB + `}`: true,
	} {
		t.Run(rule, func(t *testing.T) {
			_, readErr := repo.GetAssetAdministrationShellByID(writeRuleContext(ctx, t, grammar.RightsEnumREAD, rule), id)
			if visible {
				require.NoError(t, readErr)
			} else {
				require.True(t, common.IsErrNotFound(readErr), "%v", readErr)
			}
		})
	}

	deny := false
	hideFirst := auth.WithQueryFilter(ctx, &auth.QueryFilter{Filters: auth.FragmentFilters{
		"$aas#submodels[0]": auth.NewFragmentFilterPredicate(grammar.LogicalExpression{Boolean: &deny}, false),
	}})
	read, err := repo.GetAssetAdministrationShellByID(hideFirst, id)
	require.NoError(t, err)
	require.Equal(t, []string{"urn:sm:c"}, submodelReferenceValues(read.Submodels()))
	listed, _, err := repo.GetAllSubmodelReferencesByAASID(hideFirst, id, 10, "")
	require.NoError(t, err)
	require.Equal(t, []string{"urn:sm:c"}, submodelReferenceValues(listed))

	lockedWhenFirstIsB := `{"$not":` + firstReferenceIsB + `}`
	err = repo.DeleteSubmodelReferenceInAssetAdministrationShell(writeRuleContext(ctx, t, grammar.RightsEnumDELETE, lockedWhenFirstIsB), id, "urn:sm:b")
	require.True(t, common.IsErrDenied(err), "%v", err)

	query, err := json.Marshal(map[string]any{"$condition": map[string]any{"$and": []any{
		json.RawMessage(firstReferenceIsB),
		map[string]any{"$eq": []any{map[string]any{"$field": "$aas#id"}, map[string]any{"$strVal": id}}},
	}}})
	require.NoError(t, err)
	payload, status, _, err := postJSONResponse(aasRepositoryBaseURL+"/query/shells", string(query))
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Len(t, payload["result"], 1)
}

func submodelReference(value string) types.IReference {
	return types.NewReference(types.ReferenceTypesModelReference, []types.IKey{types.NewKey(types.KeyTypesSubmodel, value)})
}

func submodelReferenceValues(references []types.IReference) []string {
	values := make([]string, 0, len(references))
	for _, reference := range references {
		values = append(values, reference.Keys()[0].Value())
	}
	return values
}
