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

package grammar

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/doug-martin/goqu/v9"
)

const matchScopeCharacterizationGolden = "testdata/match_scope_characterization.json"

// issueMatchRaw is the $match of eclipse-basyx/basyx-go-components#964.
const issueMatchRaw = `{"$match":[
	{"$eq":[{"$field":"$sme.Batches[].id#value"},{"$strVal":"B-17"}]},
	{"$eq":[{"$field":"$sme.Batches[].status#value"},{"$strVal":"ready"}]}]}`

// issueMatchWhere is the expected condition for issueMatchRaw on a Submodel
// root: one EXISTS over the Batches item rows and one EXISTS per path group
// over the descendants of that item.
const issueMatchWhere = `EXISTS (SELECT 1 FROM (SELECT "submodel_element"."submodel_id" AS "authorization_group_key", "submodel_element"."submodel_id" AS "submodel_id", "submodel_element"."idshort_path" AS "idshort_path" FROM "submodel_element" AS "submodel_element" WHERE "submodel_element"."idshort_path" ~ '^Batches\[[0-9]+\]$') AS "match_scope_1" WHERE (("match_scope_1"."authorization_group_key" = "submodel"."id") AND (EXISTS (SELECT 1 FROM "submodel_element" AS "submodel_element" LEFT JOIN "multilanguage_property_value" ON ("multilanguage_property_value"."submodel_element_id" = "submodel_element"."id") LEFT JOIN "property_element" ON ("property_element"."id" = "submodel_element"."id") WHERE (("submodel_element"."submodel_id" = "submodel"."id") AND (((("submodel_element"."submodel_id" = "match_scope_1"."submodel_id") AND ("submodel_element"."idshort_path" LIKE (REPLACE(REPLACE(REPLACE("match_scope_1"."idshort_path", '!', '!!'), '%', '!%'), '_', '!_') || '.%') ESCAPE '!' OR "submodel_element"."idshort_path" LIKE (REPLACE(REPLACE(REPLACE("match_scope_1"."idshort_path", '!', '!!'), '%', '!%'), '_', '!_') || '[%]%') ESCAPE '!')) AND COALESCE(property_element.value_text, property_element.value_num::text, property_element.value_bool::text, multilanguage_property_value.text) = 'B-17') AND "submodel_element"."idshort_path" ~ '^Batches\[[0-9]+\]\.id$'))) AND EXISTS (SELECT 1 FROM "submodel_element" AS "submodel_element" LEFT JOIN "multilanguage_property_value" ON ("multilanguage_property_value"."submodel_element_id" = "submodel_element"."id") LEFT JOIN "property_element" ON ("property_element"."id" = "submodel_element"."id") WHERE (("submodel_element"."submodel_id" = "submodel"."id") AND (((("submodel_element"."submodel_id" = "match_scope_1"."submodel_id") AND ("submodel_element"."idshort_path" LIKE (REPLACE(REPLACE(REPLACE("match_scope_1"."idshort_path", '!', '!!'), '%', '!%'), '_', '!_') || '.%') ESCAPE '!' OR "submodel_element"."idshort_path" LIKE (REPLACE(REPLACE(REPLACE("match_scope_1"."idshort_path", '!', '!!'), '%', '!%'), '_', '!_') || '[%]%') ESCAPE '!')) AND COALESCE(property_element.value_text, property_element.value_num::text, property_element.value_bool::text, multilanguage_property_value.text) = 'ready') AND "submodel_element"."idshort_path" ~ '^Batches\[[0-9]+\]\.status$'))))))`

type matchCharacterizationMode struct {
	name      string
	collector func(t *testing.T) *ResolvedFieldPathCollector
}

type matchCharacterizationExpression struct {
	name string
	raw  string
}

func matchCharacterizationModes() []matchCharacterizationMode {
	return []matchCharacterizationMode{
		{name: "sm-root", collector: func(t *testing.T) *ResolvedFieldPathCollector {
			return mustCollectorForRoot(t, "$sm")
		}},
		{name: "sm-root-policy", collector: func(t *testing.T) *ResolvedFieldPathCollector {
			return mustCollectorForRoot(t, "$sm").ForAuthorizationPolicy()
		}},
		{name: "sme-root", collector: func(t *testing.T) *ResolvedFieldPathCollector {
			return mustCollectorForRoot(t, "$sme")
		}},
		{name: "aas-hierarchy", collector: func(_ *testing.T) *ResolvedFieldPathCollector {
			return NewResolvedFieldPathCollectorForAAS(true)
		}},
		{name: "sme-row-inline", collector: func(t *testing.T) *ResolvedFieldPathCollector {
			collector := mustSMERowCollector(t, "submodel_element")
			collector.AllowInlineAliases("submodel_element", "property_element", "multilanguage_property_value")
			return collector
		}},
		{name: "sme-row-fragment", collector: func(t *testing.T) *ResolvedFieldPathCollector {
			return mustSMERowCollector(t, "sme_row").ForFragmentMatch("$sme.Batches[]")
		}},
		{name: "sme-row-fragment-policy", collector: func(t *testing.T) *ResolvedFieldPathCollector {
			return mustSMERowCollector(t, "sme_row").ForFragmentMatch("$sme.Batches[]").ForAuthorizationPolicy()
		}},
	}
}

func mustSMERowCollector(t *testing.T, alias string) *ResolvedFieldPathCollector {
	t.Helper()
	collector, err := NewResolvedFieldPathCollectorForSMERow(alias)
	if err != nil {
		t.Fatalf("create SME row collector: %v", err)
	}
	return collector
}

func matchCharacterizationExpressions() []matchCharacterizationExpression {
	return []matchCharacterizationExpression{
		{name: "single-path", raw: `{"$match":[
			{"$eq":[{"$field":"$sme.Batches[].status#value"},{"$strVal":"ready"}]},
			{"$eq":[{"$field":"$sme.Batches[].status#semanticId.keys[].value"},{"$strVal":"urn:status"}]}]}`},
		{name: "siblings", raw: `{"$match":[
			{"$eq":[{"$field":"$sme.Batches[].id#value"},{"$strVal":"B-17"}]},
			{"$eq":[{"$field":"$sme.Batches[].status#value"},{"$strVal":"ready"}]}]}`},
		{name: "and-siblings", raw: `{"$and":[
			{"$eq":[{"$field":"$sme.Batches[].id#value"},{"$strVal":"B-17"}]},
			{"$eq":[{"$field":"$sme.Batches[].status#value"},{"$strVal":"ready"}]}]}`},
		{name: "not-single-path-fallible", raw: `{"$not":{"$match":[
			{"$eq":[{"$field":"$sme.Batches[].status#value"},{"$strVal":"ready"}]},
			{"$gt":[{"$dateTimeCast":{"$field":"$sme.Batches[].status#value"}},{"$dateTimeVal":"2024-01-01T00:00:00Z"}]}]}}`},
	}
}

// renderMatchSQL renders expression as the condition of a Submodel query and
// returns the condition without the surrounding SELECT.
func renderMatchSQL(t *testing.T, expression LogicalExpression, collector *ResolvedFieldPathCollector) string {
	t.Helper()
	where, _, err := expression.EvaluateToExpression(collector)
	if err != nil {
		t.Fatalf("evaluate expression: %v", err)
	}
	sql, _, err := goqu.Dialect("postgres").From(goqu.T("submodel")).Select(goqu.V(1)).Where(where).ToSQL()
	if err != nil {
		t.Fatalf("render expression: %v", err)
	}
	return strings.TrimPrefix(sql, `SELECT 1 FROM "submodel" WHERE `)
}

func renderMatchSQLForRoot(t *testing.T, raw string, root string) string {
	t.Helper()
	return renderMatchSQL(t, parseLogicalExpression(t, raw), mustCollectorForRoot(t, root))
}

func loadMatchCharacterizationGolden(t *testing.T) map[string]string {
	t.Helper()
	content, err := os.ReadFile(matchScopeCharacterizationGolden)
	if err != nil {
		t.Fatalf("read golden file: %v", err)
	}
	golden := make(map[string]string)
	if err := json.Unmarshal(content, &golden); err != nil {
		t.Fatalf("parse golden file: %v", err)
	}
	return golden
}

// TestMatchSQLCharacterization compares the SQL of every collector mode with
// the output before sibling scopes were introduced. Only a $match over
// sibling paths in a collector that renders SME fields through EXISTS may
// change; it used to bind both paths to one element row.
func TestMatchSQLCharacterization(t *testing.T) {
	t.Parallel()

	golden := loadMatchCharacterizationGolden(t)
	changed := map[string]bool{
		"sm-root|siblings":        true,
		"sm-root-policy|siblings": true,
		"sme-root|siblings":       true,
		"aas-hierarchy|siblings":  true,
	}
	for _, mode := range matchCharacterizationModes() {
		for _, expression := range matchCharacterizationExpressions() {
			key := mode.name + "|" + expression.name
			want, found := golden[key]
			if !found {
				t.Fatalf("golden file has no entry %q", key)
			}
			got := renderMatchSQL(t, parseLogicalExpression(t, expression.raw), mode.collector(t))
			checkMatchCharacterization(t, key, want, got, changed[key])
		}
	}
}

func checkMatchCharacterization(t *testing.T, key string, want string, got string, changed bool) {
	t.Helper()
	if !changed {
		if got != want {
			t.Errorf("%s changed:\nwant %s\ngot  %s", key, want, got)
		}
		return
	}
	if got == want || !strings.Contains(got, `AS "match_scope_1"`) {
		t.Errorf("%s must evaluate sibling paths in a shared list item scope:\n%s", key, got)
	}
}

func TestMatchSiblingListElementsShareListItem(t *testing.T) {
	t.Parallel()

	got := renderMatchSQLForRoot(t, issueMatchRaw, "$sm")
	if got != issueMatchWhere {
		t.Fatalf("unexpected SQL for sibling list elements:\nwant %s\ngot  %s", issueMatchWhere, got)
	}
}

func TestMatchSiblingScopeRendersInEveryExistsRoot(t *testing.T) {
	t.Parallel()

	for _, root := range []string{"$sme", "$aas"} {
		got := renderMatchSQLForRoot(t, issueMatchRaw, root)
		for _, want := range []string{
			`AS "match_scope_1"`,
			`'^Batches\[[0-9]+\]$'`,
			`("submodel_element"."submodel_id" = "match_scope_1"."submodel_id")`,
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%s: missing %s in:\n%s", root, want, got)
			}
		}
	}
}

func TestMatchNestedListScopes(t *testing.T) {
	t.Parallel()

	got := renderMatchSQLForRoot(t, `{"$match":[
		{"$eq":[{"$field":"$sme.A[].B[].x#value"},{"$strVal":"1"}]},
		{"$eq":[{"$field":"$sme.A[].B[].y#value"},{"$strVal":"2"}]},
		{"$eq":[{"$field":"$sme.A[].z#value"},{"$strVal":"3"}]}]}`, "$sm")

	for want, count := range map[string]int{
		`AS "match_scope_1"`:           1,
		`AS "match_scope_2"`:           1,
		`AS "match_scope_3"`:           0,
		`'^A\[[0-9]+\]$'`:              1,
		`'^A\[[0-9]+\]\.B\[[0-9]+\]$'`: 1,
		`("match_scope_2"."submodel_id" = "match_scope_1"."submodel_id")`: 1,
		// x and y correlate to the inner item, z and the inner item to the outer one.
		`REPLACE(REPLACE(REPLACE("match_scope_2"."idshort_path"`: 4,
		`REPLACE(REPLACE(REPLACE("match_scope_1"."idshort_path"`: 4,
	} {
		if got := strings.Count(got, want); got != count {
			t.Errorf("want %d occurrences of %s, got %d", count, want, got)
		}
	}
	if !strings.Contains(got, `'^A\[[0-9]+\]\.z$'`) {
		t.Errorf("missing z group:\n%s", got)
	}
}

func TestMatchGroupOnScopePathReadsTheItemRow(t *testing.T) {
	t.Parallel()

	got := renderMatchSQLForRoot(t, `{"$match":[
		{"$eq":[{"$field":"$sme.Batches[]#idShort"},{"$strVal":"first"}]},
		{"$eq":[{"$field":"$sme.Batches[].id#value"},{"$strVal":"B-17"}]}]}`, "$sm")

	want := `("submodel_element"."idshort_path" = "match_scope_1"."idshort_path")`
	if strings.Count(got, `AS "match_scope_1"`) != 1 || strings.Count(got, want) != 1 {
		t.Fatalf("a group on the scope path must read the item row itself:\n%s", got)
	}
}

func TestMatchWithoutSharedListWildcardOnlySharesTheSubmodel(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		left  string
		right string
	}{
		{name: "named elements", left: "$sme.A#value", right: "$sme.B#value"},
		{name: "different lists", left: "$sme.X[].a#value", right: "$sme.Y[].b#value"},
		{name: "concrete index and wildcard", left: "$sme.Batches[0].id#value", right: "$sme.Batches[].status#value"},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			raw := fmt.Sprintf(`{"$match":[
				{"$eq":[{"$field":%q},{"$strVal":"1"}]},
				{"$eq":[{"$field":%q},{"$strVal":"2"}]}]}`, test.left, test.right)
			got := renderMatchSQLForRoot(t, raw, "$sm")
			left := renderMatchSQLForRoot(t, fmt.Sprintf(`{"$eq":[{"$field":%q},{"$strVal":"1"}]}`, test.left), "$sm")
			right := renderMatchSQLForRoot(t, fmt.Sprintf(`{"$eq":[{"$field":%q},{"$strVal":"2"}]}`, test.right), "$sm")
			if want := "(" + left + " AND " + right + ")"; got != want {
				t.Fatalf("each path must be evaluated in its own EXISTS:\nwant %s\ngot  %s", want, got)
			}
		})
	}
}

func TestMatchIndependentTermStaysOutsideTheListScope(t *testing.T) {
	t.Parallel()

	got := renderMatchSQLForRoot(t, `{"$match":[
		{"$eq":[{"$field":"$sm#idShort"},{"$strVal":"MatchRepro"}]},
		{"$eq":[{"$field":"$sme.Batches[].id#value"},{"$strVal":"B-17"}]},
		{"$eq":[{"$field":"$sme.Batches[].status#value"},{"$strVal":"ready"}]}]}`, "$sm")
	independent := renderMatchSQLForRoot(t, `{"$match":[{"$eq":[{"$field":"$sm#idShort"},{"$strVal":"MatchRepro"}]}]}`, "$sm")

	if want := "(" + independent + " AND " + issueMatchWhere + ")"; got != want {
		t.Fatalf("an independent term must only share the submodel:\nwant %s\ngot  %s", want, got)
	}
}

func TestMatchThreeTermsGroupBySMEPath(t *testing.T) {
	t.Parallel()

	got := renderMatchSQLForRoot(t, `{"$match":[
		{"$eq":[{"$field":"$sme.Batches[].id#value"},{"$strVal":"B-17"}]},
		{"$eq":[{"$field":"$sme.Batches[].status#value"},{"$strVal":"ready"}]},
		{"$eq":[{"$field":"$sme.Batches[].status#semanticId.keys[].value"},{"$strVal":"urn:status"}]}]}`, "$sm")

	if count := strings.Count(got, "EXISTS ("); count != 3 {
		t.Fatalf("want one item scope and two path groups, got %d EXISTS:\n%s", count, got)
	}
	if !strings.Contains(got, `= 'ready' AND "sme_semantic_id_reference_key"."value" = 'urn:status'`) {
		t.Fatalf("terms on the same path must read the same element row:\n%s", got)
	}
}

func TestMatchNestedMatchIsFlattened(t *testing.T) {
	t.Parallel()

	got := renderMatchSQLForRoot(t, `{"$match":[
		{"$eq":[{"$field":"$sme.Batches[].id#value"},{"$strVal":"B-17"}]},
		{"$match":[{"$eq":[{"$field":"$sme.Batches[].status#value"},{"$strVal":"ready"}]}]}]}`, "$sm")
	if got != issueMatchWhere {
		t.Fatalf("nested $match terms must join the enclosing scope:\nwant %s\ngot  %s", issueMatchWhere, got)
	}
}

func TestNegatedMatchOfSiblingsIsTheExactNegation(t *testing.T) {
	t.Parallel()

	got := renderMatchSQLForRoot(t, `{"$not":`+issueMatchRaw+`}`, "$sm")
	if want := "NOT (" + issueMatchWhere + ")"; got != want {
		t.Fatalf("unexpected negation:\nwant %s\ngot  %s", want, got)
	}
}

func TestNegatedMatchOfSiblingsKeepsUnknownTermsInPolicies(t *testing.T) {
	t.Parallel()

	raw := `{"$not":{"$match":[
		{"$eq":[{"$field":"$sme.Batches[].id#value"},{"$strVal":"B-17"}]},
		{"$gt":[{"$dateTimeCast":{"$field":"$sme.Batches[].status#value"}},{"$dateTimeVal":"2024-01-01T00:00:00Z"}]}]}}`
	policy := renderMatchSQL(t, parseLogicalExpression(t, raw), mustCollectorForRoot(t, "$sm").ForAuthorizationPolicy())

	// The item scope is rendered for its match and for its unknown result; the
	// fallible status group in both copies keeps its own unknown result.
	for want, count := range map[string]int{
		`AS "match_scope_1"`: 2,
		"WHEN EXISTS":        6,
		"NULL::boolean":      3,
	} {
		if got := strings.Count(policy, want); got != count {
			t.Errorf("want %d occurrences of %s, got %d:\n%s", count, want, got, policy)
		}
	}
	if !strings.HasPrefix(policy, "NOT (CASE  WHEN EXISTS (SELECT 1 FROM (SELECT") {
		t.Errorf("the negation must apply to the three-valued item scope:\n%s", policy)
	}

	query := renderMatchSQLForRoot(t, raw, "$sm")
	if strings.Contains(query, "CASE") || strings.Count(query, `AS "match_scope_1"`) != 1 {
		t.Errorf("outside a policy the unknown result needs no CASE:\n%s", query)
	}
}

func TestMatchScopeEscapesIDShortPathMetacharacters(t *testing.T) {
	t.Parallel()

	const list = "L%_!(x"
	expression := LogicalExpression{Match: []MatchExpression{
		{Eq: ComparisonItems{field("$sme." + list + "[].a#value"), strVal("1")}},
		{Eq: ComparisonItems{field("$sme." + list + "[].b#value"), strVal("2")}},
	}}
	where, _, err := expression.EvaluateToExpression(mustCollectorForRoot(t, "$sm"))
	if err != nil {
		t.Fatalf("evaluate expression: %v", err)
	}
	sql, args, err := goqu.Dialect("postgres").From(goqu.T("submodel")).Where(where).Prepared(true).ToSQL()
	if err != nil {
		t.Fatalf("render expression: %v", err)
	}
	if strings.Contains(sql, list) {
		t.Fatalf("idShort path text must not reach the SQL text:\n%s", sql)
	}
	if !strings.Contains(sql, `AS "match_scope_1"`) || !strings.Contains(sql, `ESCAPE '!'`) {
		t.Fatalf("sibling paths must share an escaped item scope:\n%s", sql)
	}
	for _, want := range []string{
		`^L%_!\(x\[[0-9]+\]$`,
		`^L%_!\(x\[[0-9]+\]\.a$`,
		`^L%_!\(x\[[0-9]+\]\.b$`,
	} {
		if !containsArg(args, want) {
			t.Errorf("missing quoted regular expression %s in %v", want, args)
		}
	}
}

func containsArg(args []interface{}, want string) bool {
	for _, arg := range args {
		if arg == want {
			return true
		}
	}
	return false
}

func TestMatchScopeTreeHelpers(t *testing.T) {
	t.Parallel()

	for _, test := range []struct {
		path  string
		start int
		want  string
	}{
		{path: "Batches[].id", start: 0, want: "Batches[]"},
		{path: "A[].B[].x", start: 3, want: "A[].B[]"},
		{path: "A[]", start: 3, want: ""},
		{path: "M[][]", start: 3, want: "M[][]"},
		{path: "Batches[0].id", start: 0, want: ""},
	} {
		if got := nextListWildcardPrefix(test.path, test.start); got != test.want {
			t.Errorf("nextListWildcardPrefix(%q, %d) = %q, want %q", test.path, test.start, got, test.want)
		}
	}
	groups := []*matchPathGroup{{path: "A[].B[].x"}, {path: "A[].B[].y"}}
	if got := longestSharedListWildcardPrefix(groups); got != "A[].B[]" {
		t.Errorf("longestSharedListWildcardPrefix = %q, want A[].B[]", got)
	}
	groups = append(groups, &matchPathGroup{path: "A[].Bx[].y"})
	if got := longestSharedListWildcardPrefix(groups); got != "A[]" {
		t.Errorf("longestSharedListWildcardPrefix = %q, want A[]", got)
	}
}
