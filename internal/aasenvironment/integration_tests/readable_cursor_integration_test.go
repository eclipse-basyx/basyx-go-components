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
	"testing"

	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	aasreg "github.com/eclipse-basyx/basyx-go-components/internal/aasregistry/persistence"
	aasrepo "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/persistence"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	cdrepo "github.com/eclipse-basyx/basyx-go-components/internal/conceptdescriptionrepository/persistence"
	discovery "github.com/eclipse-basyx/basyx-go-components/internal/discoveryservice/persistence"
	smreg "github.com/eclipse-basyx/basyx-go-components/internal/smregistry/persistence"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

type identifierPageReader func(context.Context, int32, string) ([]string, string, error)

func TestReadableIdentifierPageAnchors(t *testing.T) {
	db, err := sql.Open("pgx", integrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	shells, err := aasrepo.NewAssetAdministrationShellDatabaseFromDB(db, "off")
	require.NoError(t, err)
	concepts, err := cdrepo.NewConceptDescriptionBackendFromDB(db, "off")
	require.NoError(t, err)
	shellDescriptors, err := aasreg.NewPostgreSQLAASRegistryDatabaseFromDB(db, false)
	require.NoError(t, err)
	submodelDescriptors, err := smreg.NewPostgreSQLSMBackendFromDB(db)
	require.NoError(t, err)
	links, err := discovery.NewPostgreSQLDiscoveryBackendFromDB(db)
	require.NoError(t, err)

	cases := []struct {
		resource auth.SemanticResourceKind
		field    grammar.ModelStringPattern
		create   func(context.Context, string) error
		remove   func(context.Context, string) error
		page     identifierPageReader
	}{
		{auth.SemanticResourceAAS, "$aas#id", func(ctx context.Context, id string) error {
			return shells.CreateAssetAdministrationShell(ctx, types.NewAssetAdministrationShell(id, types.NewAssetInformation(types.AssetKindInstance)))
		}, shells.DeleteAssetAdministrationShellByID, func(ctx context.Context, limit int32, cursor string) ([]string, string, error) {
			return shells.GetAssetAdministrationShellIdentifiers(ctx, limit, cursor, "", nil, nil, nil)
		}},
		{auth.SemanticResourceCD, "$cd#id", func(ctx context.Context, id string) error {
			return concepts.CreateConceptDescription(ctx, types.NewConceptDescription(id))
		}, concepts.DeleteConceptDescription, func(ctx context.Context, _ int32, cursor string) ([]string, string, error) {
			return concepts.GetConceptDescriptionIdentifiers(ctx, 1, &cursor)
		}},
		{auth.SemanticResourceAASDesc, "$aasdesc#id", func(ctx context.Context, id string) error {
			_, err := shellDescriptors.InsertAdministrationShellDescriptor(ctx, model.AssetAdministrationShellDescriptor{Id: id})
			return err
		}, shellDescriptors.DeleteAssetAdministrationShellDescriptorByID, shellDescriptors.ListAssetAdministrationShellDescriptorIdentifiers},
		{auth.SemanticResourceSMDesc, "$smdesc#id", func(ctx context.Context, id string) error {
			_, err := submodelDescriptors.InsertSubmodelDescriptor(ctx, model.SubmodelDescriptor{
				Id: id,
				Endpoints: []model.Endpoint{{
					Interface:           "SUBMODEL-3.0",
					ProtocolInformation: model.ProtocolInformation{Href: "https://example.org/submodels/" + id},
				}},
			})
			return err
		}, submodelDescriptors.DeleteSubmodelDescriptorByID, submodelDescriptors.ListSubmodelDescriptorIdentifiers},
		{auth.SemanticResourceBD, "$bd#specificAssetIds[].value", func(ctx context.Context, id string) error {
			return links.CreateAllAssetLinks(ctx, id, []types.ISpecificAssetID{types.NewSpecificAssetID("part", id)})
		}, links.DeleteAllAssetLinks, func(ctx context.Context, limit int32, cursor string) ([]string, string, error) {
			return links.SearchAASIDsByAssetLinks(ctx, nil, limit, cursor)
		}},
	}
	for _, tc := range cases {
		t.Run(string(tc.resource), func(t *testing.T) {
			setup := common.ContextWithConfig(t.Context(), &common.Config{})
			prefix := "urn:cursor:" + uuid.NewString()
			first, middle, last := prefix+":a", prefix+":b", prefix+":c"
			for _, id := range []string{first, middle, last} {
				require.NoError(t, tc.create(setup, id))
				t.Cleanup(func() { require.NoError(t, tc.remove(context.WithoutCancel(setup), id)) })
			}
			equal := func(id string) grammar.LogicalExpression {
				value := grammar.StandardString(id)
				return grammar.LogicalExpression{Eq: grammar.ComparisonItems{{Field: &tc.field}, {StrVal: &value}}}
			}
			policy := grammar.LogicalExpression{Or: []grammar.LogicalExpression{equal(first), equal(last)}}
			ctx := auth.WithQueryFilter(setup, &auth.QueryFilter{Formula: &policy, FormulasByRight: map[grammar.RightsEnum]grammar.LogicalExpression{grammar.RightsEnumREAD: policy}})
			selection := equal(last)
			ctx, err := auth.WithAuthorizedQuery(ctx, tc.resource, grammar.Query{Condition: &selection})
			require.NoError(t, err)
			for _, anchor := range []string{first, last, middle, prefix + ":absent"} {
				ids, next, err := tc.page(ctx, 1, anchor)
				require.NoError(t, err)
				require.Empty(t, next)
				if anchor == first || anchor == last {
					require.Equal(t, []string{last}, ids)
				} else {
					require.Empty(t, ids)
				}
			}
		})
	}
}
