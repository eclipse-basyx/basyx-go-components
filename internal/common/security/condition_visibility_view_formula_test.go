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

package auth

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
)

const restrictedElementFormula = `{"$not":{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"Restricted"}]}}`

func TestNegatedRelatedViewFormulaIsEvaluatedPerSubmodel(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		name        string
		root        grammar.CollectorRoot
		outer       SemanticResourceKind
		view        SemanticResourceKind
		table       string
		alias       string
		caller      string
		correlation string
	}{
		{
			name:        "AAS hierarchy query on Submodel field",
			root:        grammar.CollectorRootAAS,
			outer:       SemanticResourceAAS,
			view:        SemanticResourceSM,
			table:       "aas",
			alias:       "aas",
			caller:      `{"$eq":[{"$field":"$sm#idShort"},{"$strVal":"S"}]}`,
			correlation: `"submodel_element"."submodel_id" = "submodel"."id"`,
		},
		{
			name:        "AAS hierarchy query on SubmodelElement field",
			root:        grammar.CollectorRootAAS,
			outer:       SemanticResourceAAS,
			view:        SemanticResourceSM,
			table:       "aas",
			alias:       "aas",
			caller:      `{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"Other"}]}`,
			correlation: `"submodel_element"."submodel_id" = "submodel"."id"`,
		},
		{
			name:        "Submodel query on SubmodelElement field",
			root:        grammar.CollectorRootSM,
			outer:       SemanticResourceSM,
			view:        SemanticResourceSME,
			table:       "submodel",
			alias:       "submodel",
			caller:      `{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"Other"}]}`,
			correlation: `"submodel_element"."submodel_id" = "submodel"."id"`,
		},
		{
			name:        "SubmodelElement query on SubmodelElement field",
			root:        grammar.CollectorRootSME,
			outer:       SemanticResourceSM,
			view:        SemanticResourceSME,
			table:       "submodel_element",
			alias:       "sme",
			caller:      `{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"Other"}]}`,
			correlation: `"submodel_element"."submodel_id" = "sme"."submodel_id"`,
		},
	} {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			caller := parseViewFormulaTestExpression(t, test.caller)
			formula := parseViewFormulaTestExpression(t, restrictedElementFormula)
			ctx := context.WithValue(t.Context(), authorizedQueryContextKey{}, &AuthorizedQuery{
				caller: grammar.Query{Condition: &caller},
				outer:  SemanticAccessView{resource: test.outer, decision: AccessViewUnrestricted},
				relatedViews: map[SemanticResourceKind]SemanticAccessView{
					test.view: {
						resource:    test.view,
						decision:    AccessViewRestricted,
						queryFilter: &QueryFilter{Formula: &formula},
					},
				},
			})
			ctx = grammar.ContextWithAASHierarchyQueries(ctx)
			sql := buildViewFormulaTestSQL(ctx, t, test.root, test.table, test.alias)
			if strings.Contains(sql, `NOT ("submodel_element"."id_short"`) {
				t.Fatalf("related view formula was negated per joined row:\n%s", sql)
			}
			if !strings.Contains(sql, `NOT (EXISTS (SELECT 1 FROM "submodel_element" AS "submodel_element" WHERE ((`+test.correlation) {
				t.Fatalf("related view formula is not negated per Submodel:\n%s", sql)
			}
		})
	}
}

func TestNegatedOuterAlternativeFormulaIsEvaluatedPerResource(t *testing.T) {
	t.Parallel()

	caller := parseViewFormulaTestExpression(t, `{"$eq":[{"$field":"$aas#idShort"},{"$strVal":"S"}]}`)
	formula := parseViewFormulaTestExpression(t,
		`{"$not":{"$eq":[{"$field":"$aas#assetInformation.specificAssetIds[].name"},{"$strVal":"secret"}]}}`)
	ctx := context.WithValue(t.Context(), authorizedQueryContextKey{}, &AuthorizedQuery{
		caller: grammar.Query{Condition: &caller},
		outer: SemanticAccessView{
			resource: SemanticResourceAAS,
			decision: AccessViewRestricted,
			alternatives: []CompiledGrantAlternative{
				{formula: formula},
				{
					formula: boolExpression(true),
					filters: FragmentFilters{
						"$aas#idShort": NewFragmentFilterPredicate(boolExpression(false), false),
					},
				},
			},
		},
	})
	sql := buildAuthorizedAASSelectionSQL(ctx, t)
	if strings.Contains(sql, `NOT ("specific_asset_id"."name"`) {
		t.Fatalf("outer alternative formula was negated per joined row:\n%s", sql)
	}
	if !strings.Contains(sql, `NOT (EXISTS (`) ||
		!strings.Contains(sql, `"aas__exists"."authorization_group_key" = "aas"."id"))) OR`) {
		t.Fatalf("outer alternative formula is not negated per AAS:\n%s", sql)
	}
}

func TestPositiveRelatedViewFormulaKeepsSubmodelColumnsOnCallerRow(t *testing.T) {
	t.Parallel()

	collector, err := grammar.NewResolvedFieldPathCollectorForRoot(grammar.CollectorRootAAS)
	if err != nil {
		t.Fatalf("create collector: %v", err)
	}
	scope, err := newViewFormulaScope(SemanticResourceSM, SemanticResourceAAS, collector)
	if err != nil {
		t.Fatalf("create view formula scope: %v", err)
	}
	formula := parseViewFormulaTestExpression(t, `{"$eq":[{"$field":"$sm#idShort"},{"$strVal":"allowed"}]}`)
	expression, resolved, err := evaluateViewFormula(&formula, scope)
	if err != nil {
		t.Fatalf("evaluate view formula: %v", err)
	}
	sql := renderViewFormulaTestExpression(t, expression)
	if strings.Contains(sql, "EXISTS") || !strings.Contains(sql, `"submodel"."id_short" = 'allowed'`) {
		t.Fatalf("Submodel column of the caller row must stay inline:\n%s", sql)
	}
	if len(resolved) != 0 {
		t.Fatalf("per-resource witness must not add joins to the caller row: %#v", resolved)
	}
}

func TestSubmodelScalarViewFormulaJoinsSubmodelOfElementRow(t *testing.T) {
	t.Parallel()

	collector, err := grammar.NewResolvedFieldPathCollectorForRoot(grammar.CollectorRootSME)
	if err != nil {
		t.Fatalf("create collector: %v", err)
	}
	collector.SetRootJoinKey("sme", "submodel_id")
	scope, err := newViewFormulaScope(SemanticResourceSME, SemanticResourceSM, collector)
	if err != nil {
		t.Fatalf("create view formula scope: %v", err)
	}
	formula := parseViewFormulaTestExpression(t, `{"$not":{"$eq":[{"$field":"$sm#idShort"},{"$strVal":"S"}]}}`)
	expression, _, err := evaluateViewFormula(&formula, scope)
	if err != nil {
		t.Fatalf("evaluate view formula: %v", err)
	}
	sql := renderViewFormulaTestExpression(t, expression)
	if !strings.Contains(sql, `INNER JOIN "submodel" AS "submodel" ON ("submodel"."id" = "submodel_element"."submodel_id")`) ||
		!strings.Contains(sql, `"submodel_element"."submodel_id" = "sme"."submodel_id"`) ||
		strings.Contains(sql, `"submodel" AS "s"`) {
		t.Fatalf("Submodel scalar must be read through the Submodel of the element row:\n%s", sql)
	}
}

func TestUncorrelatedViewFormulaFailsClosedOnRowDependentNegation(t *testing.T) {
	t.Parallel()

	scope := viewFormulaScope{resource: SemanticResourceAASDesc}
	for _, formula := range []string{
		`{"$or":[{"$not":{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"Restricted"}]}},{"$boolean":false}]}`,
		`{"$not":{"$eq":[{"$field":"$aasdesc#specificAssetIds[].name"},{"$strVal":"secret"}]}}`,
	} {
		negated := parseViewFormulaTestExpression(t, formula)
		expression, _, err := evaluateViewFormula(&negated, scope)
		if err != nil {
			t.Fatalf("evaluate negated formula: %v", err)
		}
		if sql := renderViewFormulaTestExpression(t, expression); !strings.Contains(sql, "WHERE FALSE") {
			t.Fatalf("negation over a row-dependent field without resource correlation must deny:\n%s", sql)
		}
	}

	for formula, want := range map[string]string{
		`{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"Public"}]}`:              `"submodel_element"."id_short" = 'Public'`,
		`{"$not":{"$eq":[{"$field":"$aasdesc#idShort"},{"$strVal":"hidden"}]}}`: `NOT ("aas_descriptor"."id_short" = 'hidden')`,
	} {
		rowLocal := parseViewFormulaTestExpression(t, formula)
		expression, _, err := evaluateViewFormula(&rowLocal, scope)
		if err != nil {
			t.Fatalf("evaluate row-local formula: %v", err)
		}
		if sql := renderViewFormulaTestExpression(t, expression); !strings.Contains(sql, want) {
			t.Fatalf("formula must stay a row-local witness:\n%s", sql)
		}
	}
}

func TestSubmodelViewFormulaWithForeignFieldFailsClosedOnRowDependentNegation(t *testing.T) {
	t.Parallel()

	collector, err := grammar.NewResolvedFieldPathCollectorForRoot(grammar.CollectorRootAAS)
	if err != nil {
		t.Fatalf("create collector: %v", err)
	}
	for _, test := range []struct {
		view    SemanticResourceKind
		negated string
	}{
		{view: SemanticResourceSM, negated: `{"$eq":[{"$field":"$sm#supplementalSemanticIds"},{"$strVal":"urn:secret"}]}`},
		{view: SemanticResourceSM, negated: `{"$eq":[{"$field":"$sm#supplementalSemanticIds.keys[0].value"},{"$strVal":"urn:secret"}]}`},
		{view: SemanticResourceSME, negated: `{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"Restricted"}]}`},
		{view: SemanticResourceSME, negated: `{"$eq":[{"$field":"$sme.a.b#value"},{"$strVal":"secret"}]}`},
	} {
		scope, err := newViewFormulaScope(test.view, SemanticResourceAAS, collector)
		if err != nil {
			t.Fatalf("create view formula scope: %v", err)
		}
		formula := parseViewFormulaTestExpression(t,
			`{"$or":[{"$eq":[{"$field":"$aas#idShort"},{"$strVal":"public"}]},{"$not":`+test.negated+`}]}`)
		expression, _, err := evaluateViewFormula(&formula, scope)
		if err != nil {
			t.Fatalf("evaluate view formula: %v", err)
		}
		if sql := renderViewFormulaTestExpression(t, expression); !strings.Contains(sql, "WHERE FALSE") {
			t.Fatalf("%s formula negating %s on the joined row must deny:\n%s", test.view, test.negated, sql)
		}
	}
}

func TestSubmodelViewFormulaOnAASFieldIsRenderedRowLocally(t *testing.T) {
	t.Parallel()

	collector, err := grammar.NewResolvedFieldPathCollectorForRoot(grammar.CollectorRootAAS)
	if err != nil {
		t.Fatalf("create collector: %v", err)
	}
	scope, err := newViewFormulaScope(SemanticResourceSM, SemanticResourceAAS, collector)
	if err != nil {
		t.Fatalf("create view formula scope: %v", err)
	}
	formula := parseViewFormulaTestExpression(t,
		`{"$eq":[{"$field":"$aas#assetInformation.specificAssetIds[].name"},{"$strVal":"x"}]}`)
	expression, _, err := evaluateViewFormula(&formula, scope)
	if err != nil {
		t.Fatalf("evaluate view formula: %v", err)
	}
	if sql := renderViewFormulaTestExpression(t, expression); !strings.Contains(sql, `"specific_asset_id"."name" = 'x'`) {
		t.Fatalf("Submodel formula on an AAS field must stay a row-local witness:\n%s", sql)
	}
}

func parseViewFormulaTestExpression(t *testing.T, raw string) grammar.LogicalExpression {
	t.Helper()
	var expression grammar.LogicalExpression
	if err := json.Unmarshal([]byte(raw), &expression); err != nil {
		t.Fatalf("parse expression %s: %v", raw, err)
	}
	return expression
}

func buildViewFormulaTestSQL(
	ctx context.Context,
	t *testing.T,
	root grammar.CollectorRoot,
	table string,
	alias string,
) string {
	t.Helper()
	collector, err := grammar.NewResolvedFieldPathCollectorForRoot(root)
	if err != nil {
		t.Fatalf("create collector: %v", err)
	}
	dataset := goqu.Dialect("postgres").From(goqu.T(table).As(alias)).Select(goqu.I(alias + ".id"))
	secured, err := AddFormulaQueryFromContext(ctx, dataset, collector)
	if err != nil {
		t.Fatalf("add authorized condition: %v", err)
	}
	sql, _, err := secured.ToSQL()
	if err != nil {
		t.Fatalf("render authorized query: %v", err)
	}
	return sql
}

func renderViewFormulaTestExpression(t *testing.T, expression goqu.Expression) string {
	t.Helper()
	sql, _, err := goqu.Dialect("postgres").From("submodel").Where(expression).ToSQL()
	if err != nil {
		t.Fatalf("render expression: %v", err)
	}
	return sql
}
