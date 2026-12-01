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
	"strings"
	"testing"

	"github.com/doug-martin/goqu/v9"
)

func parseLogicalExpression(t *testing.T, raw string) LogicalExpression {
	t.Helper()
	var expression LogicalExpression
	if err := json.Unmarshal([]byte(raw), &expression); err != nil {
		t.Fatalf("parse expression: %v", err)
	}
	return expression
}

func TestDisjunctionKeepsNegatedChildOutsideSharedExists(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		raw  string
	}{
		{
			name: "negated comparison",
			raw:  `{"$or":[{"$not":{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"secret"}]}},{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"public"}]}]}`,
		},
		{
			name: "negated comparison in nested disjunction",
			raw:  `{"$or":[{"$or":[{"$not":{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"secret"}]}},{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"other"}]}]},{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"public"}]}]}`,
		},
	}

	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			sql, _ := buildSMSQL(t, parseLogicalExpression(t, test.raw))
			if !strings.Contains(sql, "NOT (EXISTS (") {
				t.Fatalf("negation must apply to the existence of a matching element:\n%s", sql)
			}
			if strings.Contains(sql, `NOT ("submodel_element"."id_short" = 'secret')`) {
				t.Fatalf("negation must not be evaluated per element row:\n%s", sql)
			}
		})
	}
}

func TestDisjunctionKeepsConjunctionChildOutsideSharedExists(t *testing.T) {
	t.Parallel()

	raw := `{"$or":[{"$and":[{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"a"}]},{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"b"}]}]},{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"c"}]}]}`
	sql, _ := buildSMSQL(t, parseLogicalExpression(t, raw))
	if got := strings.Count(sql, "EXISTS ("); got != 3 {
		t.Fatalf("each conjunction operand must be evaluated in its own EXISTS, got %d:\n%s", got, sql)
	}
}

func TestDisjunctionOfPositiveComparisonsSharesExists(t *testing.T) {
	t.Parallel()

	raw := `{"$or":[{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"a"}]},{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"b"}]}]}`
	sql, _ := buildSMSQL(t, parseLogicalExpression(t, raw))
	if got := strings.Count(sql, "EXISTS ("); got != 1 {
		t.Fatalf("positive comparisons on one table must share one EXISTS, got %d:\n%s", got, sql)
	}
}

func TestStringOperationsMatchPatternCharactersLiterally(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		pattern string
	}{
		{
			name:    "contains",
			raw:     `{"$contains":[{"$field":"$sm#idShort"},{"$strVal":"100%"}]}`,
			pattern: `LIKE '%' || replace(replace(replace(('100%')::text, '!', '!!'), '%', '!%'), '_', '!_') || '%' ESCAPE '!'`,
		},
		{
			name:    "starts with",
			raw:     `{"$starts-with":[{"$field":"$sm#id"},{"$strVal":"urn:t_a:"}]}`,
			pattern: `LIKE replace(replace(replace(('urn:t_a:')::text, '!', '!!'), '%', '!%'), '_', '!_') || '%' ESCAPE '!'`,
		},
		{
			name:    "ends with",
			raw:     `{"$ends-with":[{"$field":"$sm#id"},{"$strVal":"!_"}]}`,
			pattern: `LIKE '%' || replace(replace(replace(('!_')::text, '!', '!!'), '%', '!%'), '_', '!_') ESCAPE '!'`,
		},
		{
			name:    "field operand as pattern",
			raw:     `{"$contains":[{"$strVal":"abc"},{"$field":"$sm#idShort"}]}`,
			pattern: `'abc' LIKE '%' || replace(replace(replace(("submodel"."id_short")::text, '!', '!!'), '%', '!%'), '_', '!_') || '%' ESCAPE '!'`,
		},
		{
			name:    "integer field operand as pattern",
			raw:     `{"$contains":[{"$strVal":"1"},{"$field":"$sm#semanticId.type"}]}`,
			pattern: `'1' LIKE '%' || replace(replace(replace(("semantic_id_reference"."type")::text, '!', '!!'), '%', '!%'), '_', '!_') || '%' ESCAPE '!'`,
		},
	}

	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			sql, _ := buildSMSQL(t, parseLogicalExpression(t, test.raw))
			if !strings.Contains(sql, test.pattern) {
				t.Fatalf("string operation must escape LIKE pattern characters, want %q in:\n%s", test.pattern, sql)
			}
		})
	}
}

func TestMatchStringOperationsMatchPatternCharactersLiterally(t *testing.T) {
	t.Parallel()

	raw := `{"$match":[{"$starts-with":[{"$field":"$sme#value"},{"$strVal":"a_b"}]},{"$eq":[{"$field":"$sme#idShort"},{"$strVal":"x"}]}]}`
	sql, _ := buildSMSQL(t, parseLogicalExpression(t, raw))
	want := `LIKE replace(replace(replace(('a_b')::text, '!', '!!'), '%', '!%'), '_', '!_') || '%' ESCAPE '!'`
	if !strings.Contains(sql, want) {
		t.Fatalf("match string operation must escape LIKE pattern characters, want %q in:\n%s", want, sql)
	}
}

func TestStringOperationPatternEscapingKeepsPreparedArguments(t *testing.T) {
	t.Parallel()

	expression := parseLogicalExpression(t, `{"$contains":[{"$field":"$sm#idShort"},{"$strVal":"50%_off"}]}`)
	where, _, err := expression.EvaluateToExpression(mustCollectorForRoot(t, "$sm"))
	if err != nil {
		t.Fatalf("evaluate expression: %v", err)
	}
	sql, args, err := goqu.Dialect("postgres").From(goqu.T("submodel")).Select(goqu.V(1)).Where(where).Prepared(true).ToSQL()
	if err != nil {
		t.Fatalf("render expression: %v", err)
	}
	if strings.Contains(sql, "50%_off") || !argListContains(args, "50%_off") {
		t.Fatalf("pattern operand must stay a bound argument: %s %v", sql, args)
	}
}
