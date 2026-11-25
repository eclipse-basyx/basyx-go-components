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
	"reflect"
	"strings"
	"testing"
	"time"
)

const nestedCastTestTimeout = 2 * time.Second

func nestedCastJSON(casts []string, leaf string) string {
	return `{"` + strings.Join(casts, `":{"`) + `":` + leaf + strings.Repeat("}", len(casts))
}

func repeatedCasts(cast string, depth int) []string {
	casts := make([]string, depth)
	for index := range casts {
		casts[index] = cast
	}
	return casts
}

func parseNestedCastExpression(t *testing.T, raw string) LogicalExpression {
	t.Helper()
	var expression LogicalExpression
	if err := json.Unmarshal([]byte(raw), &expression); err != nil {
		t.Fatalf("unmarshal %s: %v", raw, err)
	}
	return expression
}

func claimResolver(claims map[string]any, calls *int) AttributeResolver {
	return func(attribute AttributeValue) any {
		*calls++
		fields, _ := attribute.(map[string]any)
		name, _ := fields["CLAIM"].(string)
		value, ok := claims[name]
		if !ok {
			return nil
		}
		return ClaimValue{Value: value}
	}
}

func maxNestedCastDepth(leafContainers int) int {
	const comparisonContainers = 2
	return maxExpressionJSONDepth - comparisonContainers - leafContainers
}

func TestSimplifyForBackendFilter_NestedCastsAtMaximumDepthFinishQuickly(t *testing.T) {
	leaves := map[string]struct {
		json       string
		containers int
	}{
		"literal": {`{"$strVal":"1"}`, 1},
		"claim":   {`{"$attribute":{"CLAIM":"level"}}`, 2},
	}
	for name, leafCase := range leaves {
		t.Run(name, func(t *testing.T) {
			leaf := leafCase.json
			depth := maxNestedCastDepth(leafCase.containers)
			raw := `{"$eq":[` + nestedCastJSON(repeatedCasts("$strCast", depth), leaf) + `,{"$strVal":"1"}]}`
			expression := parseNestedCastExpression(t, raw)
			tooDeep := `{"$eq":[` + nestedCastJSON(repeatedCasts("$strCast", depth+1), leaf) + `,{"$strVal":"1"}]}`
			if err := json.Unmarshal([]byte(tooDeep), &LogicalExpression{}); err == nil {
				t.Fatalf("expected %d nested casts to exceed the JSON depth limit", depth+1)
			}

			done := make(chan SimplifyDecision, 1)
			go func() {
				calls := 0
				_, decision := expression.SimplifyForBackendFilter(claimResolver(map[string]any{"level": "1"}, &calls))
				done <- decision
			}()
			select {
			case decision := <-done:
				if decision != SimplifyTrue {
					t.Fatalf("expected SimplifyTrue, got %v", decision)
				}
			case <-time.After(nestedCastTestTimeout):
				t.Fatalf("simplifying %d nested casts did not finish within %s", depth, nestedCastTestTimeout)
			}
		})
	}
}

func TestSimplifyForBackendFilter_NestedCastsResolveClaimLinearly(t *testing.T) {
	const depth = 20
	const maxResolverCallsPerSimplification = 16
	casts := []string{"$numCast", "$strCast"}
	nested := make([]string, depth)
	for index := range nested {
		nested[index] = casts[index%len(casts)]
	}
	raw := `{"$eq":[` + nestedCastJSON(nested, `{"$attribute":{"CLAIM":"level"}}`) + `,{"$numVal":7}]}`
	expression := parseNestedCastExpression(t, raw)

	calls := 0
	_, decision := expression.SimplifyForBackendFilter(claimResolver(map[string]any{"level": "7"}, &calls))
	if decision != SimplifyTrue {
		t.Fatalf("expected SimplifyTrue, got %v", decision)
	}
	if calls > maxResolverCallsPerSimplification {
		t.Fatalf("expected at most %d resolver calls for %d nested casts, got %d", maxResolverCallsPerSimplification, depth, calls)
	}
}

func TestResolveValue_NestedCastResults(t *testing.T) {
	claims := map[string]any{
		"text":     "42",
		"number":   float64(7),
		"boolean":  true,
		"hex":      "16#0a",
		"time":     "12:30:00Z",
		"dateTime": "2026-01-02T03:04:05Z",
		"array":    []any{"a"},
	}
	dateTime := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name     string
		raw      string
		expected any
	}{
		{"str of num literal", `{"$strCast":{"$numCast":{"$strVal":"1.50"}}}`, "1.5"},
		{"num of str claim", `{"$numCast":{"$strCast":{"$attribute":{"CLAIM":"text"}}}}`, float64(42)},
		{"num of num claim", `{"$numCast":{"$attribute":{"CLAIM":"number"}}}`, float64(7)},
		{"num of invalid text", `{"$numCast":{"$strVal":"abc"}}`, nil},
		{"num of text claim", `{"$numCast":{"$attribute":{"CLAIM":"text"}}}`, nil},
		{"num of missing claim", `{"$numCast":{"$attribute":{"CLAIM":"missing"}}}`, nil},
		{"num of str of num of claim", `{"$numCast":{"$strCast":{"$numCast":{"$attribute":{"CLAIM":"number"}}}}}`, float64(7)},
		{"str of array claim", `{"$strCast":{"$attribute":{"CLAIM":"array"}}}`, nil},
		{"bool of str literal", `{"$boolCast":{"$strCast":{"$strVal":"true"}}}`, true},
		{"bool of claim", `{"$boolCast":{"$attribute":{"CLAIM":"boolean"}}}`, true},
		{"bool of text claim", `{"$boolCast":{"$attribute":{"CLAIM":"text"}}}`, nil},
		{"hex of str literal", `{"$hexCast":{"$strCast":{"$strVal":"16#0a"}}}`, HexLiteralPattern("16#0A")},
		{"hex of claim", `{"$hexCast":{"$attribute":{"CLAIM":"hex"}}}`, "16#0A"},
		{"hex of invalid text", `{"$hexCast":{"$strVal":"zz"}}`, nil},
		{"time of str literal", `{"$timeCast":{"$strCast":{"$strVal":"12:30:00Z"}}}`, TimeLiteralPattern("12:30:00Z")},
		{"time of claim", `{"$timeCast":{"$attribute":{"CLAIM":"time"}}}`, TimeLiteralPattern("12:30:00Z")},
		{"time of date time literal", `{"$timeCast":{"$dateTimeVal":"2026-01-02T03:04:05Z"}}`, TimeLiteralPattern("03:04:05Z")},
		{"date time of str literal", `{"$dateTimeCast":{"$strCast":{"$strVal":"2026-01-02T03:04:05Z"}}}`, dateTime},
		{"date time of claim", `{"$dateTimeCast":{"$attribute":{"CLAIM":"dateTime"}}}`, dateTime},
		{"date time of invalid text", `{"$dateTimeCast":{"$strVal":"tomorrow"}}`, nil},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var value Value
			if err := json.Unmarshal([]byte(test.raw), &value); err != nil {
				t.Fatalf("unmarshal %s: %v", test.raw, err)
			}
			calls := 0
			actual := resolveValue(value, claimResolver(claims, &calls))
			if !reflect.DeepEqual(actual, test.expected) {
				t.Fatalf("expected %#v (%T), got %#v (%T)", test.expected, test.expected, actual, actual)
			}
		})
	}
}

func TestSimplifyForBackendFilter_NestedCastDecisions(t *testing.T) {
	claims := map[string]any{"text": "42", "number": float64(7)}
	tests := []struct {
		name     string
		raw      string
		expected SimplifyDecision
	}{
		{"num of str claim equal", `{"$eq":[{"$numCast":{"$strCast":{"$attribute":{"CLAIM":"text"}}}},{"$numVal":42}]}`, SimplifyTrue},
		{"num of str claim different", `{"$eq":[{"$numCast":{"$strCast":{"$attribute":{"CLAIM":"text"}}}},{"$numVal":43}]}`, SimplifyFalse},
		{"num of text claim", `{"$ge":[{"$numCast":{"$attribute":{"CLAIM":"text"}}},{"$numVal":1}]}`, SimplifyIndeterminate},
		{"str of num literal", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"1.50"}}},{"$strVal":"1.5"}]}`, SimplifyTrue},
		{"bool of str literal", `{"$eq":[{"$boolCast":{"$strCast":{"$strVal":"true"}}},{"$boolean":true}]}`, SimplifyTrue},
		{"hex of str literal", `{"$eq":[{"$hexCast":{"$strCast":{"$strVal":"16#0a"}}},{"$hexVal":"16#0A"}]}`, SimplifyTrue},
		{"nested bool cast", `{"$boolCast":{"$strCast":{"$strVal":"false"}}}`, SimplifyFalse},
		{"field inside casts", `{"$eq":[{"$numCast":{"$strCast":{"$field":"$sm#idShort"}}},{"$numVal":1}]}`, SimplifyUndecided},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			expression := parseNestedCastExpression(t, test.raw)
			calls := 0
			_, decision := expression.SimplifyForBackendFilter(claimResolver(claims, &calls))
			if decision != test.expected {
				t.Fatalf("expected %v, got %v", test.expected, decision)
			}
		})
	}
}
