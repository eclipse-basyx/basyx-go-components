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
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/descriptors"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/stretchr/testify/require"
)

func TestDeleteAuthorizesSelectedEmbeddedDescriptor(t *testing.T) {
	ctx := common.ContextWithConfig(t.Context(), &common.Config{})
	db, err := sql.Open("pgx", aasRegistryIntegrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = common.RollbackTransaction(tx) })

	const owner = "urn:embedded:delete:owner"
	const member = "urn:embedded:delete:member"
	endpoints := []model.Endpoint{{Interface: "SUBMODEL-3.0", ProtocolInformation: model.ProtocolInformation{Href: "https://example.org/submodel"}}}
	require.NoError(t, descriptors.InsertAdministrationShellDescriptorTx(ctx, tx, model.AssetAdministrationShellDescriptor{
		Id: owner, SubmodelDescriptors: []model.SubmodelDescriptor{
			{Id: member, IdShort: "First", Endpoints: endpoints},
			{Id: member, IdShort: "Second", Endpoints: endpoints},
		},
	}))

	snapshots := 0
	authorize := func(idShort string) error {
		formula := descriptorFieldEquals("$aasdesc#submodelDescriptors[].idShort", idShort)
		scoped := auth.WithQueryFilter(ctx, &auth.QueryFilter{
			Formula: &formula, FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{grammar.RightsEnumDELETE: formula},
		})
		return descriptors.DeleteSubmodelDescriptorForAASByIDTx(scoped, tx, owner, member, func() error {
			snapshots++
			return nil
		})
	}
	err = authorize("Second")
	require.Zero(t, snapshots)
	require.True(t, common.IsErrNotFound(err), "selected row must be authorized: %v", err)
	children, _, err := descriptors.ListSubmodelDescriptorsForAAS(ctx, tx, owner, 10, "")
	require.NoError(t, err)
	require.Len(t, children, 2)

	require.NoError(t, authorize("First"))
	require.Equal(t, 1, snapshots)
	children, _, err = descriptors.ListSubmodelDescriptorsForAAS(ctx, tx, owner, 10, "")
	require.NoError(t, err)
	require.Len(t, children, 1)
	require.Equal(t, "Second", children[0].IdShort)
}

func TestIndexedSubmodelDescriptorRulesFollowListAfterDelete(t *testing.T) {
	ctx := common.ContextWithConfig(t.Context(), &common.Config{})
	db, err := sql.Open("pgx", aasRegistryIntegrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	tx, err := db.BeginTx(ctx, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = common.RollbackTransaction(tx) })

	const owner = "urn:embedded:index:owner"
	endpoints := []model.Endpoint{{Interface: "SUBMODEL-3.0", ProtocolInformation: model.ProtocolInformation{Href: "https://example.org/submodel"}}}
	require.NoError(t, descriptors.InsertAdministrationShellDescriptorTx(ctx, tx, model.AssetAdministrationShellDescriptor{
		Id: owner, SubmodelDescriptors: []model.SubmodelDescriptor{
			{Id: "urn:sm:a", Endpoints: endpoints},
			{Id: "urn:sm:b", Endpoints: endpoints},
			{Id: "urn:sm:c", Endpoints: endpoints},
		},
	}))
	require.NoError(t, descriptors.DeleteSubmodelDescriptorForAASByIDTx(ctx, tx, owner, "urn:sm:a", nil))

	cfg := &common.Config{}
	cfg.ABAC.Enabled = true
	enforced := common.ContextWithConfig(ctx, cfg)
	for field, visible := range map[grammar.ModelStringPattern]bool{
		"$aasdesc#submodelDescriptors[0].id": true,
		"$aasdesc#submodelDescriptors[1].id": false,
	} {
		formula := descriptorFieldEquals(field, "urn:sm:b")
		scoped := auth.WithQueryFilter(enforced, &auth.QueryFilter{
			Formula: &formula, FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{grammar.RightsEnumREAD: formula},
		})
		_, err = descriptors.GetAssetAdministrationShellDescriptorByIDTx(scoped, tx, owner)
		if visible {
			require.NoError(t, err, field)
		} else {
			require.True(t, common.IsErrNotFound(err), "%s: %v", field, err)
		}
	}

	deny := false
	hideFirst := auth.WithQueryFilter(ctx, &auth.QueryFilter{Filters: auth.FragmentFilters{
		"$aasdesc#submodelDescriptors[0]": auth.NewFragmentFilterPredicate(grammar.LogicalExpression{Boolean: &deny}, false),
	}})
	children, _, err := descriptors.ListSubmodelDescriptorsForAAS(hideFirst, tx, owner, 10, "")
	require.NoError(t, err)
	require.Len(t, children, 1)
	require.Equal(t, "urn:sm:c", children[0].Id)
}
