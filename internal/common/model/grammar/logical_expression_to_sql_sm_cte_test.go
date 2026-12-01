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
// Author: Martin Stemmer ( Fraunhofer IESE )

package grammar

import (
	"strings"
	"testing"

	"github.com/doug-martin/goqu/v9"
)

func buildSMSQL(t *testing.T, expr LogicalExpression) (string, []interface{}) {
	t.Helper()
	collector := mustCollectorForRoot(t, "$sm")
	whereExpr, _, err := expr.EvaluateToExpression(collector)
	if err != nil {
		t.Fatalf("EvaluateToExpression returned error: %v", err)
	}

	d := goqu.Dialect("postgres")
	ds := d.From(goqu.T("submodel")).Select(goqu.V(1)).Where(whereExpr)

	sql, args, err := ds.ToSQL()
	if err != nil {
		t.Fatalf("ToSQL returned error: %v", err)
	}
	return sql, args
}

func TestLogicalExpression_SM_WithCollector_BuildsCTE(t *testing.T) {
	expr := LogicalExpression{
		And: []LogicalExpression{
			{
				Eq: ComparisonItems{
					field("$sm#idShort"),
					strVal("sm-1"),
				},
			},
			{
				Eq: ComparisonItems{
					field("$sm#semanticId.keys[0].value"),
					strVal("urn:sm"),
				},
			},
		},
	}

	sql, _ := buildSMSQL(t, expr)
	t.Logf("SQL: %s", sql)

	if !strings.Contains(sql, "'sm-1'") {
		t.Fatalf("expected SQL to contain %q, got: %s", "'sm-1'", sql)
	}
	if !strings.Contains(sql, "'urn:sm'") {
		t.Fatalf("expected SQL to contain %q, got: %s", "'urn:sm'", sql)
	}
	if !strings.Contains(sql, "position\" = 0") {
		t.Fatalf("expected SQL to contain position binding 0, got: %s", sql)
	}
}

func TestLogicalExpression_SM_NestedAndOr(t *testing.T) {
	expr := LogicalExpression{
		Or: []LogicalExpression{
			{
				And: []LogicalExpression{
					{
						Eq: ComparisonItems{
							field("$sm#idShort"),
							strVal("sm-1"),
						},
					},
					{
						Eq: ComparisonItems{
							field("$sm#semanticId.keys[1].value"),
							strVal("urn:sm"),
						},
					},
				},
			},
			{
				Regex: StringItems{
					strField("$sm#idShort"),
					strString("^sm-.*"),
				},
			},
		},
	}

	sql, _ := buildSMSQL(t, expr)
	if !strings.Contains(sql, " OR ") {
		t.Fatalf("expected OR in SQL, got: %s", sql)
	}
	if !strings.Contains(sql, "'sm-1'") {
		t.Fatalf("expected SQL to contain %q, got: %s", "'sm-1'", sql)
	}
	if !strings.Contains(sql, "'urn:sm'") {
		t.Fatalf("expected SQL to contain %q, got: %s", "'urn:sm'", sql)
	}
	if !strings.Contains(sql, "'^sm-.*'") {
		t.Fatalf("expected SQL to contain %q, got: %s", "'^sm-.*'", sql)
	}
	if !strings.Contains(sql, "position\" = 1") {
		t.Fatalf("expected SQL to contain position binding 1, got: %s", sql)
	}
}

func TestLogicalExpression_SM_NotContains(t *testing.T) {
	expr := LogicalExpression{
		Not: &LogicalExpression{
			Contains: StringItems{
				strField("$sm#idShort"),
				strString("blocked"),
			},
		},
	}

	sql, _ := buildSMSQL(t, expr)
	if !strings.Contains(sql, "NOT") {
		t.Fatalf("expected NOT in SQL, got: %s", sql)
	}
	if !strings.Contains(sql, "'blocked'") {
		t.Fatalf("expected SQL to contain %q, got: %s", "'blocked'", sql)
	}
}

func TestLogicalExpression_SM_WithCasts(t *testing.T) {
	expr := LogicalExpression{
		And: []LogicalExpression{
			{
				Gt: ComparisonItems{
					Value{NumCast: valuePtr(field("$sm#idShort"))},
					Value{NumVal: floatPtr(5)},
				},
			},
			{
				Lt: ComparisonItems{
					Value{TimeCast: valuePtr(field("$sm#idShort"))},
					Value{TimeVal: timePtr("12:00:00Z")},
				},
			},
		},
	}

	sql, _ := buildSMSQL(t, expr)
	if !strings.Contains(sql, "::double precision") {
		t.Fatalf("expected double precision cast in SQL, got: %s", sql)
	}
	if !strings.Contains(sql, "'time without time zone'") && !strings.Contains(sql, "'1972-12-31T' ||") {
		t.Fatalf("expected time cast in SQL, got: %s", sql)
	}
	if !strings.Contains(sql, " 5") {
		t.Fatalf("expected SQL to contain %q, got: %s", " 5", sql)
	}
	if !strings.Contains(sql, "'1972-12-31T12:00:00Z'") {
		t.Fatalf("expected the time literal as an instant on the XPath reference date, got: %s", sql)
	}
}

func TestLogicalExpression_SM_SemanticType(t *testing.T) {
	expr := LogicalExpression{
		Eq: ComparisonItems{
			field("$sm#semanticId.keys[0].type"),
			strVal("GlobalReference"),
		},
	}

	sql, _ := buildSMSQL(t, expr)
	if !strings.Contains(sql, "semantic_id_reference_key") {
		t.Fatalf("expected semantic_id_reference_key in SQL, got: %s", sql)
	}
	if !strings.Contains(sql, "'GlobalReference'") {
		t.Fatalf("expected SQL to contain %q, got: %s", "'GlobalReference'", sql)
	}
	if !strings.Contains(sql, "position\" = 0") {
		t.Fatalf("expected SQL to contain position binding 0, got: %s", sql)
	}
}

func TestLogicalExpression_SM_SemanticValueDifferentIndex(t *testing.T) {
	expr := LogicalExpression{
		Eq: ComparisonItems{
			field("$sm#semanticId.keys[2].value"),
			strVal("urn:other"),
		},
	}

	sql, _ := buildSMSQL(t, expr)
	if !strings.Contains(sql, "'urn:other'") {
		t.Fatalf("expected SQL to contain %q, got: %s", "'urn:other'", sql)
	}
	if !strings.Contains(sql, "position\" = 2") {
		t.Fatalf("expected SQL to contain position binding 2, got: %s", sql)
	}
}

func TestLogicalExpression_SM_SMEPathSemanticValueUsesSMEExistsAndPathBinding(t *testing.T) {
	expr := LogicalExpression{
		Eq: ComparisonItems{
			field("$sme.DemoAnnotatedRelationshipElement#semanticId.keys[].value"),
			strVal("ababa"),
		},
	}

	sql, _ := buildSMSQL(t, expr)

	if !strings.Contains(sql, "EXISTS") {
		t.Fatalf("expected EXISTS SQL for $sme path query, got: %s", sql)
	}
	if !strings.Contains(sql, "sme_semantic_id_reference_key") {
		t.Fatalf("expected SME semantic-id key alias in SQL, got: %s", sql)
	}
	if !strings.Contains(sql, "idshort_path") {
		t.Fatalf("expected idshort_path constraint for path-specific $sme field, got: %s", sql)
	}
	if !strings.Contains(sql, "'DemoAnnotatedRelationshipElement'") {
		t.Fatalf("expected path literal in SQL, got: %s", sql)
	}
	if !strings.Contains(sql, "'ababa'") {
		t.Fatalf("expected semantic-id value literal in SQL, got: %s", sql)
	}
}

func TestLogicalExpression_SM_SMEAnyPathSemanticValueUsesExistentialMatch(t *testing.T) {
	expr := LogicalExpression{
		Eq: ComparisonItems{
			field("$sme#semanticId.keys[].value"),
			strVal("ababa"),
		},
	}

	sql, _ := buildSMSQL(t, expr)

	if !strings.Contains(sql, "EXISTS") {
		t.Fatalf("expected EXISTS SQL for pathless $sme query, got: %s", sql)
	}
	if !strings.Contains(sql, "sme_semantic_id_reference_key") {
		t.Fatalf("expected SME semantic-id key alias in SQL, got: %s", sql)
	}
	if strings.Contains(sql, "idshort_path") {
		t.Fatalf("did not expect idshort_path constraint for pathless $sme field, got: %s", sql)
	}
	if !strings.Contains(sql, "'ababa'") {
		t.Fatalf("expected semantic-id value literal in SQL, got: %s", sql)
	}
}

func TestLogicalExpression_SM_SupplementalSemanticIDs(t *testing.T) {
	testCases := []struct {
		name  string
		field string
		table string
		value string
	}{
		{
			name:  "submodel shorthand",
			field: "$sm#supplementalSemanticIds",
			table: "submodel_supplemental_semantic_id_reference_key",
			value: "urn:sm:supplemental",
		},
		{
			name:  "submodel element shorthand",
			field: "$sme.InstanceId#supplementalSemanticIds",
			table: "submodel_element_supplemental_semantic_id_reference_key",
			value: "urn:sme:supplemental",
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			sql, _ := buildSMSQL(t, LogicalExpression{
				Eq: ComparisonItems{
					field(testCase.field),
					strVal(testCase.value),
				},
			})
			t.Logf("SQL: %s", sql)

			if !strings.Contains(sql, "EXISTS") {
				t.Fatalf("expected EXISTS query, got: %s", sql)
			}
			if !strings.Contains(sql, testCase.table) {
				t.Fatalf("expected table %q, got: %s", testCase.table, sql)
			}
			if !strings.Contains(sql, "'"+testCase.value+"'") {
				t.Fatalf("expected value %q, got: %s", testCase.value, sql)
			}
			if strings.Contains(sql, `FROM "submodel" AS "s"`) || strings.Contains(sql, `JOIN "submodel" AS "s"`) {
				t.Fatalf("did not expect redundant submodel root join in supplemental semantic ID SQL, got: %s", sql)
			}
		})
	}
}

func TestStringOrderingComparesBothOperandsAsText(t *testing.T) {
	expr := LogicalExpression{Gt: ComparisonItems{strVal("1"), field("$sm#semanticId.type")}}
	sql, _ := buildSMSQL(t, expr)
	want := `('1')::text COLLATE "C" > ("semantic_id_reference"."type")::text`
	if !strings.Contains(sql, want) {
		t.Fatalf("string ordering must compare both operands as text, want %q in:\n%s", want, sql)
	}
}
