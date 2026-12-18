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
	"fmt"
	"strings"
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
)

func TestMandatoryFragmentValidationForRequestsAndPolicies(t *testing.T) {
	tests := []struct {
		fragment string
		allowed  bool
	}{
		{"$sm#id", false}, {"$sm#idShort", true},
		{"$sme#idShort", true}, {"$sme.items#idShort", false},
		{"$sme.items[].name#idShort", false}, {"$sme.items[]#idShort", true},
		{"$sme.items[0]#idShort", true}, {"$sme.items[].nested[0]#idShort", true},
		{"$sme.items#value", true},
	}
	for _, test := range tests {
		t.Run(test.fragment, func(t *testing.T) {
			request := fmt.Sprintf(`{"$fragment":%q,"$condition":{"$boolean":false}}`, test.fragment)
			policy := fmt.Sprintf(`{"FRAGMENT":%q,"CONDITION":{"$boolean":false}}`, test.fragment)
			var subfilter grammar.SubFilter
			var ruleFilter grammar.AccessPermissionRuleFILTER
			requestErr := json.Unmarshal([]byte(request), &subfilter)
			policyErr := json.Unmarshal([]byte(policy), &ruleFilter)
			if (requestErr == nil) != test.allowed || (policyErr == nil) != test.allowed {
				t.Fatalf("request error: %v; policy error: %v; allowed: %v", requestErr, policyErr, test.allowed)
			}
		})
	}
}

func TestQueryFilter_FilterExpressionsFor_ExactMatch(t *testing.T) {
	b := true
	expr := grammar.LogicalExpression{Boolean: &b}

	q := QueryFilter{Filters: FragmentFilters{
		"$aasdesc#endpoints[2]": NewFragmentFilterPredicate(expr, false),
	}}

	entries := q.FilterPredicateEntriesFor("$aasdesc#endpoints[2]")
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].Fragment != "$aasdesc#endpoints[2]" {
		t.Fatalf("expected fragment %q, got %q", "$aasdesc#endpoints[2]", entries[0].Fragment)
	}
	jEntry, _ := json.Marshal(entries[0].Predicate.Condition)
	jWantEntry, _ := json.Marshal(expr)
	if string(jEntry) != string(jWantEntry) {
		t.Fatalf("expected %s, got %s", string(jWantEntry), string(jEntry))
	}
}

func TestQueryFilter_FilterExpressionEntriesFor_DoesNotMatchDifferentRoots(t *testing.T) {
	allow := true
	q := QueryFilter{Filters: FragmentFilters{
		"$sm#idShort":  NewFragmentFilterPredicate(grammar.LogicalExpression{Boolean: &allow}, false),
		"$sme#idShort": NewFragmentFilterPredicate(grammar.LogicalExpression{Boolean: &allow}, false),
	}}

	entries := q.FilterPredicateEntriesFor("$sm#idShort")
	if len(entries) != 1 {
		t.Fatalf("expected one $sm entry, got %d", len(entries))
	}
	if entries[0].Fragment != "$sm#idShort" {
		t.Fatalf("expected $sm fragment, got %q", entries[0].Fragment)
	}
}

func TestMaterializeRuleRejectsMandatoryFragmentFilters(t *testing.T) {
	for _, fragment := range []grammar.FragmentStringPattern{"$sm#id", "$sme.items#idShort", "$sme.items[].name#idShort"} {
		t.Run(string(fragment), func(t *testing.T) {
			condition := grammar.LogicalExpression{}
			_, err := materializeRule(definitionIndex{}, grammar.AccessPermissionRule{
				FILTER: &grammar.AccessPermissionRuleFILTER{FRAGMENT: &fragment, CONDITION: &condition},
			})
			if err == nil {
				t.Fatal("expected mandatory fragment rejection")
			}
		})
	}
}

func TestWithoutQueryFilterRemovesStoredFilter(t *testing.T) {
	b := true
	ctx := WithQueryFilter(context.Background(), &QueryFilter{
		Formula: &grammar.LogicalExpression{Boolean: &b},
	})
	if GetQueryFilter(ctx) == nil {
		t.Fatal("expected query filter before stripping")
	}

	stripped := WithoutQueryFilter(ctx)
	if got := GetQueryFilter(stripped); got != nil {
		t.Fatalf("expected stripped query filter to be nil, got %#v", got)
	}
}

func TestQueryFilter_FilterExpressionEntriesFor_WildcardIncludesLiteralAndIndexed(t *testing.T) {
	b1 := true
	b2 := false
	b3 := true

	// literal [] + indexed entries
	exprWildcard := grammar.LogicalExpression{Boolean: &b1}
	expr2 := grammar.LogicalExpression{Boolean: &b2}
	expr10 := grammar.LogicalExpression{Boolean: &b3}

	q := QueryFilter{Filters: FragmentFilters{
		"$aasdesc#specificAssetIds[]":   NewFragmentFilterPredicate(exprWildcard, false),
		"$aasdesc#specificAssetIds[2]":  NewFragmentFilterPredicate(expr2, false),
		"$aasdesc#specificAssetIds[10]": NewFragmentFilterPredicate(expr10, false),
	}}

	entries := q.FilterPredicateEntriesFor("$aasdesc#specificAssetIds[]")
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}
	fragments := map[grammar.FragmentStringPattern]struct{}{}
	for _, e := range entries {
		fragments[e.Fragment] = struct{}{}
	}
	for _, want := range []grammar.FragmentStringPattern{
		"$aasdesc#specificAssetIds[]",
		"$aasdesc#specificAssetIds[2]",
		"$aasdesc#specificAssetIds[10]",
	} {
		if _, ok := fragments[want]; !ok {
			t.Fatalf("expected fragment %q to be present", want)
		}
	}
}

func TestQueryFilter_FilterExpressionEntriesFor_SMEWildcardMatchesIndexedPath(t *testing.T) {
	t.Parallel()

	allow := true
	q := QueryFilter{Filters: FragmentFilters{
		"$sme.List[0]#value": NewFragmentFilterPredicate(grammar.LogicalExpression{Boolean: &allow}, false),
	}}

	entries := q.FilterPredicateEntriesFor("$sme.List[]#value")
	if len(entries) != 1 {
		t.Fatalf("expected indexed SME path to match wildcard, got %d entries", len(entries))
	}
	if entries[0].Fragment != "$sme.List[0]#value" {
		t.Fatalf("expected indexed SME fragment, got %q", entries[0].Fragment)
	}
}

func TestQueryFilter_FilterExpressionsFor_WildcardMatchesIndexedAndSorted(t *testing.T) {
	b1 := true
	b3 := true

	expr2 := grammar.LogicalExpression{Boolean: &b1}
	expr10 := grammar.LogicalExpression{Boolean: &b3}

	q := QueryFilter{Filters: FragmentFilters{
		"$aasdesc#endpoints[10]": NewFragmentFilterPredicate(expr10, false),
		"$aasdesc#endpoints[2]":  NewFragmentFilterPredicate(expr2, false),
		"$aasdesc#other[1]":      NewFragmentFilterPredicate(expr2, false),
	}}

	entries := q.FilterPredicateEntriesFor("$aasdesc#endpoints[]")
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}
	fragments := map[grammar.FragmentStringPattern]struct{}{}
	for _, e := range entries {
		fragments[e.Fragment] = struct{}{}
	}
	if _, ok := fragments["$aasdesc#endpoints[2]"]; !ok {
		t.Fatalf("expected fragment %q to be present", "$aasdesc#endpoints[2]")
	}
	if _, ok := fragments["$aasdesc#endpoints[10]"]; !ok {
		t.Fatalf("expected fragment %q to be present", "$aasdesc#endpoints[10]")
	}
}

func TestQueryFilter_FilterExpressionEntriesFor_WildcardSuffixMustMatchPath(t *testing.T) {
	b1 := true
	b2 := false
	b3 := true

	exprLiteral := grammar.LogicalExpression{Boolean: &b1}
	expr2name := grammar.LogicalExpression{Boolean: &b2}
	expr2 := grammar.LogicalExpression{Boolean: &b3}

	q := QueryFilter{Filters: FragmentFilters{
		"$aasdesc#specificAssetIds[]":       NewFragmentFilterPredicate(exprLiteral, false),
		"$aasdesc#specificAssetIds[2].name": NewFragmentFilterPredicate(expr2name, false),
		"$aasdesc#specificAssetIds[2]":      NewFragmentFilterPredicate(expr2, false),
	}}

	entries := q.FilterPredicateEntriesFor("$aasdesc#specificAssetIds[].name")
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if entries[0].Fragment != "$aasdesc#specificAssetIds[2].name" {
		t.Fatalf("expected fragment %q, got %q", "$aasdesc#specificAssetIds[2].name", entries[0].Fragment)
	}
}

func TestQueryFilter_FilterExpressionFor_WildcardCombinesOr(t *testing.T) {
	// FilterExpressionFor was removed; FilterPredicateEntriesFor returns the matching entries.
	b1 := true
	b2 := false
	exprA := grammar.LogicalExpression{Boolean: &b1}
	exprB := grammar.LogicalExpression{Boolean: &b2}

	q := QueryFilter{Filters: FragmentFilters{
		"$aasdesc#endpoints[0]": NewFragmentFilterPredicate(exprA, false),
		"$aasdesc#endpoints[1]": NewFragmentFilterPredicate(exprB, false),
	}}

	entries := q.FilterPredicateEntriesFor("$aasdesc#endpoints[]")
	if len(entries) != 2 {
		j, _ := json.Marshal(entries)
		t.Fatalf("expected 2 entries, got %d: %s", len(entries), string(j))
	}
}

func TestQueryFilter_FilterExpressionEntriesFor_PropagatesMatchFlag(t *testing.T) {
	b := true
	expr := grammar.LogicalExpression{Boolean: &b}

	q := QueryFilter{
		Filters: FragmentFilters{
			"$aasdesc#specificAssetIds[]": NewFragmentFilterPredicate(expr, true),
		},
	}

	entries := q.FilterPredicateEntriesFor("$aasdesc#specificAssetIds[]")
	if len(entries) != 1 {
		t.Fatalf("expected 1 entry, got %d", len(entries))
	}
	if !entries[0].Predicate.Match {
		t.Fatalf("expected Match=true for fragment entry")
	}
}

func TestPolicyRejectsUnrelatedMatchLists(t *testing.T) {
	t.Parallel()
	const invalid = `{"$match":[
 {"$eq":[{"$field":"$sme.X[].id#value"},{"$strVal":"B-17"}]},
 {"$eq":[{"$field":"$sme.Y[].status#value"},{"$strVal":"ready"}]}]}`
	for _, conditions := range []string{
		`"FORMULA":` + invalid,
		`"FORMULA":{"$boolean":true},"FILTER":{"FRAGMENT":"$sme.X[]","CONDITION":` + invalid + `}`,
	} {
		policy := `{"AllAccessPermissionRules":{"rules":[{
   "ACL":{"ATTRIBUTES":[{"GLOBAL":"ANONYMOUS"}],"RIGHTS":["READ"],"ACCESS":"ALLOW"},
   "OBJECTS":[{"ROUTE":"/submodels"}],` + conditions + `}]}}`
		_, err := ParseAccessModel([]byte(policy), nil, "")
		if err == nil || !strings.Contains(err.Error(), "GRAMMAR-MATCH-LIST") {
			t.Fatalf("expected incompatible $match lists, got %v", err)
		}
	}
}
