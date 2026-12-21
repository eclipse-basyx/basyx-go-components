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
	for _, suffix := range []string{".id", ".status"} {
		want := `"submodel_element"."idshort_path" = ("match_scope_1"."idshort_path" || '` + suffix + `')`
		if !strings.Contains(got, want) {
			t.Errorf("missing indexed equality %s in %s", want, got)
		}
	}
	// A second reference to the outer Submodel can make PostgreSQL hash the
	// entire child table even for the first page. Only the item needs it.
	if strings.Count(got, `"submodel"."id"`) != 1 || strings.Count(got, `= "match_scope_1"."submodel_id"`) != 2 {
		t.Errorf("both siblings must correlate directly to the item: %s", got)
	}
	if strings.Count(got, " ~ ") != 1 {
		t.Errorf("only the list item needs a regex: %s", got)
	}
	reversed := parseLogicalExpression(t, issueMatchRaw)
	reversed.Match[0], reversed.Match[1] = reversed.Match[1], reversed.Match[0]
	for _, sql := range []string{got, renderMatchSQL(t, reversed, mustCollectorForRoot(t, "$sm"))} {
		if strings.Count(sql, " LIKE ") != 1 || !strings.Contains(sql, `LIKE 'Batches[%].id' ESCAPE '!'`) {
			t.Errorf("expected one static child filter in either operand order: %s", sql)
		}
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
		`"match_scope_2"."idshort_path" || '`: 2,
		`"match_scope_1"."idshort_path" || '`: 1,
	} {
		if got := strings.Count(got, want); got != count {
			t.Errorf("want %d occurrences of %s, got %d", count, want, got)
		}
	}
	if !strings.Contains(got, `"match_scope_1"."idshort_path" || '.z'`) {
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

func TestMatchRequiresCompatibleListPaths(t *testing.T) {
	t.Parallel()
	for _, pair := range [][2]string{
		{"A", "B"}, {"X[].a", "Y[].b"}, {"A", "B[].x"}, {"Batches[0].id", "Batches[].status"},
		{"A[].B[].x", "A[].C[].y"}, {"A[].B[1].x", "A[].B[].y"},
		{"A[][].x", "A[][0].y"},
	} {
		for i := range pair {
			raw := fmt.Sprintf(`{"$match":[{"$eq":[{"$field":"$sme.%s#value"},{"$strVal":"1"}]},
    {"$match":[{"$eq":[{"$strCast":{"$field":"$sme.%s#value"}},{"$strVal":"2"}]}]}]}`, pair[i], pair[1-i])
			expr := parseLogicalExpression(t, raw)
			if err := AssertLogicalExpressionConstraints(expr); err == nil {
				t.Errorf("accepted incompatible paths: %s", raw)
			}
		}
	}
}

func TestMatchValidatesCompleteFieldIdentifiers(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		field string
		valid bool
	}{
		{"$sme#value", false},
		{"$sm#idShort", true},
		{"$sm#semanticId.keys[].value", false},
		{"$sme.A[].x#semanticId.keys[].type", true},
		{"$sme.A[].y#value", true},
		{"$sme.A[].y#semanticId.keys[].type", false},
		{"$sme.A[].x#semanticId.keys[0].type", false},
		{"$sme.A[].x#semanticId", false},
		{"$sme.A[].y#supplementalSemanticIds", false},
		{"$sme.A[].y#supplementalSemanticIds[].keys[0].value", false},
		{"$sme.A[].y#supplementalSemanticIds.keys[0].value", false},
		{"$sme.A[].y#supplementalSemanticIds[].type", false},
		{"$sme.A[].y#supplementalSemanticIds.type", false},
		{"$sme.A[].y#supplementalSemanticIds[0].type", true},
		{"$sm#supplementalSemanticIds.type", false},
		{"$sme.A[].y#semanticId", true},
		{"$sme.A[].B[].y#value", false},
	} {
		raw := fmt.Sprintf(`{"$match":[
			{"$eq":[{"$field":"$sme.A[].x#semanticId.keys[].value"},{"$strVal":"urn:id"}]},
			{"$eq":[{"$field":"%s"},{"$strVal":"Property"}]}]}`, tc.field)
		expr := parseLogicalExpression(t, raw)
		for range 2 {
			err := AssertLogicalExpressionConstraints(expr)
			if (err == nil) != tc.valid {
				t.Errorf("field %s: expected valid=%v, got %v", tc.field, tc.valid, err)
			}
			expr.Match[0], expr.Match[1] = expr.Match[1], expr.Match[0]
		}
	}
}

func TestMatchAllowsFixedItemsWithinOneParent(t *testing.T) {
	t.Parallel()
	expr := parseLogicalExpression(t, `{"$match":[
		{"$eq":[{"$field":"$sme.Lots[].Parts[0].serial#value"},{"$strVal":"S1"}]},
		{"$eq":[{"$field":"$sme.Lots[].Parts[1].serial#value"},{"$strVal":"S2"}]}]}`)
	if err := AssertLogicalExpressionConstraints(expr); err != nil {
		t.Fatal(err)
	}
}

func TestMatchIndependentTermStaysOutsideTheListScope(t *testing.T) {
	t.Parallel()

	got := renderMatchSQLForRoot(t, `{"$match":[
		{"$eq":[{"$field":"$sm#idShort"},{"$strVal":"MatchRepro"}]},
		{"$eq":[{"$field":"$sme.Batches[].id#value"},{"$strVal":"B-17"}]},
		{"$eq":[{"$field":"$sme.Batches[].status#value"},{"$strVal":"ready"}]}]}`, "$sm")
	independent := renderMatchSQLForRoot(t, `{"$match":[{"$eq":[{"$field":"$sm#idShort"},{"$strVal":"MatchRepro"}]}]}`, "$sm")

	if want := "(" + independent + " AND " + renderMatchSQLForRoot(t, issueMatchRaw, "$sm") + ")"; got != want {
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
	if got != renderMatchSQLForRoot(t, issueMatchRaw, "$sm") {
		t.Fatalf("nested $match terms must join the enclosing scope:\nwant %s\ngot  %s", renderMatchSQLForRoot(t, issueMatchRaw, "$sm"), got)
	}
}

func TestNegatedMatchOfSiblingsIsTheExactNegation(t *testing.T) {
	t.Parallel()

	got := renderMatchSQLForRoot(t, `{"$not":`+issueMatchRaw+`}`, "$sm")
	if want := "NOT (" + renderMatchSQLForRoot(t, issueMatchRaw, "$sm") + ")"; got != want {
		t.Fatalf("unexpected negation:\nwant %s\ngot  %s", want, got)
	}
}

func TestNegatedMatchOfSiblingsKeepsUnknownTermsInPolicies(t *testing.T) {
	t.Parallel()

	raw := `{"$not":{"$match":[
		{"$eq":[{"$field":"$sme.Batches[].id#value"},{"$strVal":"B-17"}]},
		{"$gt":[{"$dateTimeCast":{"$field":"$sme.Batches[].status#value"}},{"$dateTimeVal":"2024-01-01T00:00:00Z"}]}]}}`
	policy := renderMatchSQL(t, parseLogicalExpression(t, raw), mustCollectorForRoot(t, "$sm").ForAuthorizationPolicy())

	if !strings.Contains(policy, "TRUE = ANY") || strings.Count(policy, `AS "match_scope_1"`) != 1 {
		t.Fatalf("expected one three-valued query per list scope: %s", policy)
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
	if !strings.Contains(sql, `AS "match_scope_1"`) || !containsArg(args, ".a") || !containsArg(args, ".b") || !containsArg(args, "L!%!_!!(x[%].a") {
		t.Fatalf("sibling paths must share an escaped item scope:\n%s", sql)
	}
	if !containsArg(args, `^L%_!\(x\[[0-9]+\]$`) {
		t.Errorf("missing quoted list item pattern in %v", args)
	}
}

func TestMatchKeepsUnboundDescendantAndKeySelectors(t *testing.T) {
	t.Parallel()
	got := renderMatchSQLForRoot(t, `{"$match":[
		{"$eq":[{"$field":"$sme.A[].x#semanticId.keys[1].value"},{"$strVal":"urn:key"}]},
		{"$eq":[{"$field":"$sme.A[].B[].y#value"},{"$strVal":"Y"}]}]}`, "$sm")
	for _, want := range []string{
		`"sme_semantic_id_reference_key"."position" = 1`,
		`'^A\[[0-9]+\]\.B\[[0-9]+\]\.y$'`,
		` LIKE `,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %s in %s", want, got)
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

func TestMatchUsesDeepestSharedList(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"A[].B[]", "A[][]", "A[0].B[]"} {
		raw := strings.ReplaceAll(issueMatchRaw, "Batches[]", path)
		got := renderMatchSQLForRoot(t, raw, "$sm")
		if strings.Count(got, `AS "match_scope_`) != 1 || !strings.Contains(got, smeIDShortPathRegex(path)) {
			t.Errorf("wrong scope for %s: %s", path, got)
		}
	}
}

func TestNestedMatchPolicySQLGrowsOncePerScope(t *testing.T) {
	t.Parallel()
	var path string
	var terms []string
	for depth := 1; depth <= 6; depth++ {
		path += ".A[]"
		terms = append(terms, `{"$eq":[{"$field":"$sme`+path+`.p#value"},{"$strVal":"1"}]}`)
		raw := `{"$not":{"$match":[` + strings.Join(terms, ",") + `,{"$gt":[{"$dateTimeCast":{"$field":"$sme` + path + `.q#value"}},{"$dateTimeVal":"2024-01-01T00:00:00Z"}]}]}}`
		sql := renderMatchSQL(t, parseLogicalExpression(t, raw), mustCollectorForRoot(t, "$sm").ForAuthorizationPolicy())
		if count := strings.Count(sql, `AS "match_scope_`); count != depth {
			t.Fatalf("depth %d rendered %d list scopes", depth, count)
		}
	}
}
