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
	"math"
	"strings"
	"testing"

	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

func TestCanonicalDoubleString(t *testing.T) {
	cases := []struct {
		value float64
		want  string
	}{
		{0, "0"},
		{math.Copysign(0, -1), "-0"},
		{100, "100"},
		{-1.5, "-1.5"},
		{0.000001, "0.000001"},
		{999999.5, "999999.5"},
		{1e6, "1.0E6"},
		{-1.5e20, "-1.5E20"},
		{1e-7, "1.0E-7"},
		{1e23, "1.0E23"},
		{5e-324, "5.0E-324"},
		{0.30000000000000004, "0.30000000000000004"},
		{math.MaxFloat64, "1.7976931348623157E308"},
		{math.Inf(1), "INF"},
		{math.Inf(-1), "-INF"},
		{-1.529906903274676e17, "-1.529906903274676E17"},
		{1.2345678901234568e+17, "1.2345678901234568E17"},
		{123456.78901234567, "123456.78901234567"},
		{0.0000012345678901234567, "0.0000012345678901234567"},
	}
	for _, testCase := range cases {
		require.Equal(t, testCase.want, canonicalDoubleString(testCase.value), "%v", testCase.value)
	}
	require.Equal(t, "NaN", canonicalDoubleString(math.NaN()))
}

func TestCastOfNumberLiteralBindsText(t *testing.T) {
	condition := LogicalExpression{Eq: []Value{
		{StrCast: &Value{NumVal: new(-1.0)}},
		{StrVal: new(StandardString("-1"))},
	}}
	expression, _, err := condition.EvaluateToExpression(nil)
	require.NoError(t, err)

	interpolated, _, err := goqu.Dialect("postgres").Select(expression).ToSQL()
	require.NoError(t, err)
	require.Contains(t, interpolated, `'-1'::text`)

	_, args, err := goqu.Dialect("postgres").Select(expression).Prepared(true).ToSQL()
	require.NoError(t, err)
	require.Equal(t, []any{"-1", "-1"}, args)
}

func TestParseXSDDouble(t *testing.T) {
	valid := []struct {
		text string
		want float64
	}{
		{"1", 1}, {" 1.5\t", 1.5}, {"+.5", 0.5}, {"1.", 1}, {"-1E3", -1000}, {"1e-400", 0},
		{"1e400", math.Inf(1)}, {"INF", math.Inf(1)}, {"+INF", math.Inf(1)}, {"-INF", math.Inf(-1)}, {"0001e00002", 100},
		{"-0.001e+" + strings.Repeat("9", 140000), math.Inf(-1)}, {"1e-" + strings.Repeat("9", 140000), 0},
		{"15e-" + strings.Repeat("0", 140000) + "1", 1.5}, {"1" + strings.Repeat("0", 400) + "e-400", 1},
	}
	for _, testCase := range valid {
		got, ok := parseXSDDouble(testCase.text)
		require.True(t, ok, testCase.text)
		require.Equal(t, testCase.want, got, testCase.text)
	}
	nan, ok := parseXSDDouble("NaN")
	require.True(t, ok)
	require.True(t, math.IsNaN(nan))
	for _, text := range []string{"", "inf", "Infinity", "nan", "-NaN", "0x10", "1_000", "1e", "--1", "1 2", "\u00a01", "\v1", "."} {
		_, ok := parseXSDDouble(text)
		require.False(t, ok, text)
	}
}

func TestParseXSDBoolean(t *testing.T) {
	for _, testCase := range []struct {
		text string
		want bool
	}{{"true", true}, {" 1\n", true}, {"false", false}, {"\t0", false}} {
		got, ok := parseXSDBoolean(testCase.text)
		require.True(t, ok, testCase.text)
		require.Equal(t, testCase.want, got, testCase.text)
	}
	for _, text := range []string{"t", "yes", "on", "y", "TRUE", "True", "tr", "01", "\u00a0true", ""} {
		_, ok := parseXSDBoolean(text)
		require.False(t, ok, text)
	}
	require.True(t, numberToBoolean(-2.5))
	require.False(t, numberToBoolean(math.Copysign(0, -1)))
	require.False(t, numberToBoolean(math.NaN()))
}

func TestComparisonsOfNonFiniteNumbersAreFolded(t *testing.T) {
	cases := []struct {
		condition string
		want      SimplifyDecision
	}{
		{`{"$gt":[{"$numCast":{"$strVal":"INF"}},{"$numVal":0}]}`, SimplifyTrue},
		{`{"$lt":[{"$numCast":{"$strVal":"-INF"}},{"$numVal":-1e308}]}`, SimplifyTrue},
		{`{"$eq":[{"$numCast":{"$strVal":"INF"}},{"$numCast":{"$strVal":"+INF"}}]}`, SimplifyTrue},
		{`{"$gt":[{"$numCast":{"$strVal":"NaN"}},{"$numVal":1}]}`, SimplifyFalse},
		{`{"$eq":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"NaN"}}]}`, SimplifyFalse},
		{`{"$ne":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"NaN"}}]}`, SimplifyTrue},
		{`{"$eq":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"x"}}]}`, SimplifyIndeterminate},
		{`{"$match":[{"$gt":[{"$numCast":{"$strVal":"INF"}},{"$numVal":0}]}]}`, SimplifyTrue},
		{`{"$match":[{"$ge":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"NaN"}}]}]}`, SimplifyFalse},
	}
	for _, testCase := range cases {
		var expression LogicalExpression
		require.NoError(t, json.Unmarshal([]byte(testCase.condition), &expression), testCase.condition)
		_, decision := expression.SimplifyForBackendFilterNoResolver()
		require.Equal(t, testCase.want, decision, testCase.condition)
	}
}

func TestNonFiniteNumbersStayCasts(t *testing.T) {
	for _, value := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		operand := numberLiteral(value)
		require.Nil(t, operand.NumVal)
		require.NotNil(t, operand.NumCast)
		_, err := json.Marshal(operand)
		require.NoError(t, err)
	}
}
