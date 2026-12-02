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
	"encoding/json"
	"fmt"
	"math"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	"github.com/stretchr/testify/require"
)

// foldingCase is a condition without fields. Its XPath result is want; nil means the
// condition has no value, so the candidate is excluded.
type foldingCase struct {
	name, condition string
	want            *bool
}

var (
	xpathTrue  = new(true)
	xpathFalse = new(false)
)

// TestConstantFoldingMatchesPostgreSQL checks that Go constant folding and the SQL PostgreSQL
// evaluates for the unfolded condition both yield the XPath result.
func TestConstantFoldingMatchesPostgreSQL(t *testing.T) {
	cases := []foldingCase{
		{"string of a large number", `{"$eq":[{"$strCast":{"$numVal":1000000}},{"$strVal":"1.0E6"}]}`, xpathTrue},
		{"string of a cast large number", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"1000000"}}},{"$strVal":"1.0E6"}]}`, xpathTrue},
		{"string of a small number", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"0.0000001"}}},{"$strVal":"1.0E-7"}]}`, xpathTrue},
		{"string of a decimal", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"123456.50"}}},{"$strVal":"123456.5"}]}`, xpathTrue},
		{"string of an integral number", `{"$eq":[{"$strCast":{"$numVal":100}},{"$strVal":"100"}]}`, xpathTrue},
		{"string of the smallest decimal", `{"$eq":[{"$strCast":{"$numVal":0.000001}},{"$strVal":"0.000001"}]}`, xpathTrue},
		{"string of a negative exponent", `{"$eq":[{"$strCast":{"$numVal":-1.5e20}},{"$strVal":"-1.5E20"}]}`, xpathTrue},
		{"string of the shortest round-trip digits", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"0.30000000000000004"}}},{"$strVal":"0.30000000000000004"}]}`, xpathTrue},
		{"string of the smallest subnormal", `{"$eq":[{"$strCast":{"$numVal":5e-324}},{"$strVal":"4.9E-324"}]}`, xpathFalse},
		{"string of negative zero", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"-0"}}},{"$strVal":"-0"}]}`, xpathTrue},
		{"string of a year", `{"$eq":[{"$strCast":{"$year":{"$dateTimeVal":"2024-01-01T00:00:00Z"}}},{"$strVal":"2024"}]}`, xpathTrue},
		{"string of a negative literal", `{"$eq":[{"$strCast":{"$numVal":-1}},{"$strVal":"-1"}]}`, xpathTrue},
		{"string of a Boolean literal", `{"$eq":[{"$strCast":{"$boolean":false}},{"$strVal":"false"}]}`, xpathTrue},
		{"hex of a Boolean literal", `{"$eq":[{"$hexCast":{"$boolean":true}},{"$hexVal":"16#1"}]}`, nil},
		{"hex of a number literal", `{"$eq":[{"$hexCast":{"$numVal":-1}},{"$hexVal":"16#1"}]}`, nil},
		{"Boolean true", `{"$eq":[{"$boolCast":{"$strVal":"true"}},{"$boolean":true}]}`, xpathTrue},
		{"Boolean one with XSD whitespace", `{"$eq":[{"$boolCast":{"$strVal":"\t1 "}},{"$boolean":true}]}`, xpathTrue},
		{"Boolean zero", `{"$eq":[{"$boolCast":{"$strVal":"0"}},{"$boolean":false}]}`, xpathTrue},
		{"Boolean t is no xs:boolean", `{"$eq":[{"$boolCast":{"$strVal":"t"}},{"$boolean":true}]}`, nil},
		{"Boolean yes is no xs:boolean", `{"$eq":[{"$boolCast":{"$strVal":"yes"}},{"$boolean":true}]}`, nil},
		{"Boolean on is no xs:boolean", `{"$eq":[{"$boolCast":{"$strVal":"on"}},{"$boolean":true}]}`, nil},
		{"Boolean is case-sensitive", `{"$eq":[{"$boolCast":{"$strVal":"TRUE"}},{"$boolean":true}]}`, nil},
		{"Boolean prefix", `{"$eq":[{"$boolCast":{"$strVal":"tr"}},{"$boolean":true}]}`, nil},
		{"no-break space is no XSD whitespace", `{"$eq":[{"$boolCast":{"$strVal":"\u00a0true"}},{"$boolean":true}]}`, nil},
		{"Boolean of a number literal", `{"$eq":[{"$boolCast":{"$numVal":2}},{"$boolean":true}]}`, xpathTrue},
		{"Boolean of zero", `{"$eq":[{"$boolCast":{"$numVal":0}},{"$boolean":false}]}`, xpathTrue},
		{"Boolean of a cast number", `{"$eq":[{"$boolCast":{"$numCast":{"$strVal":"-2.5"}}},{"$boolean":true}]}`, xpathTrue},
		{"Boolean of NaN", `{"$eq":[{"$boolCast":{"$numCast":{"$strVal":"NaN"}}},{"$boolean":false}]}`, xpathTrue},
		{"Boolean of negative zero", `{"$eq":[{"$boolCast":{"$numCast":{"$strVal":"-0"}}},{"$boolean":false}]}`, xpathTrue},
		{"Boolean of a year", `{"$eq":[{"$boolCast":{"$year":{"$dateTimeVal":"2024-01-01T00:00:00Z"}}},{"$boolean":true}]}`, xpathTrue},
		{"number of a Boolean literal", `{"$eq":[{"$numCast":{"$boolean":true}},{"$numVal":1}]}`, xpathTrue},
		{"number of a cast Boolean", `{"$eq":[{"$numCast":{"$boolCast":{"$strVal":"false"}}},{"$numVal":0}]}`, xpathTrue},
		{"number with XSD whitespace", `{"$eq":[{"$numCast":{"$strVal":" 1\t"}},{"$numVal":1}]}`, xpathTrue},
		{"hexadecimal is no xs:double", `{"$eq":[{"$numCast":{"$strVal":"0x10"}},{"$numVal":16}]}`, nil},
		{"inf is no xs:double", `{"$gt":[{"$numCast":{"$strVal":"inf"}},{"$numVal":1}]}`, nil},
		{"Infinity is no xs:double", `{"$gt":[{"$numCast":{"$strVal":"Infinity"}},{"$numVal":1}]}`, nil},
		{"INF", `{"$gt":[{"$numCast":{"$strVal":"INF"}},{"$numVal":1e308}]}`, xpathTrue},
		{"+INF", `{"$eq":[{"$numCast":{"$strVal":"+INF"}},{"$numCast":{"$strVal":"INF"}}]}`, xpathTrue},
		{"-INF", `{"$lt":[{"$numCast":{"$strVal":"-INF"}},{"$numVal":-1e308}]}`, xpathTrue},
		{"string of -INF", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"-INF"}}},{"$strVal":"-INF"}]}`, xpathTrue},
		{"string of NaN", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"NaN"}}},{"$strVal":"NaN"}]}`, xpathTrue},
		{"trailing point", `{"$eq":[{"$numCast":{"$strVal":"1."}},{"$numVal":1}]}`, xpathTrue},
		{"leading point", `{"$eq":[{"$numCast":{"$strVal":"+.5"}},{"$numVal":0.5}]}`, xpathTrue},
		{"exponent without digits", `{"$eq":[{"$numCast":{"$strVal":"1e"}},{"$numVal":1}]}`, nil},
		{"underflow rounds to zero", `{"$eq":[{"$numCast":{"$strVal":"1e-400"}},{"$numVal":0}]}`, xpathTrue},
		{"underflow keeps the sign", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"-1e-400"}}},{"$strVal":"-0"}]}`, xpathTrue},
		{"overflow rounds to INF", `{"$eq":[{"$numCast":{"$strVal":"1e400"}},{"$numCast":{"$strVal":"INF"}}]}`, xpathTrue},
		{"huge exponent", `{"$eq":[{"$numCast":{"$strVal":"1e99999999999999999999"}},{"$numCast":{"$strVal":"INF"}}]}`, xpathTrue},
		{"zero with huge exponent", `{"$eq":[{"$numCast":{"$strVal":"0e99999999999999999999"}},{"$numVal":0}]}`, xpathTrue},
		{"tiny with huge exponent", `{"$eq":[{"$numCast":{"$strVal":"10e-99999999999999999999"}},{"$numVal":0}]}`, xpathTrue},
		{"below half the smallest subnormal", `{"$eq":[{"$numCast":{"$strVal":"2.4703282292062327e-324"}},{"$numVal":0}]}`, xpathTrue},
		{"above half the smallest subnormal", `{"$eq":[{"$numCast":{"$strVal":"2.4703282292062328e-324"}},{"$numVal":5e-324}]}`, xpathTrue},
		{"largest double", `{"$eq":[{"$numCast":{"$strVal":"1.7976931348623158e308"}},{"$numVal":1.7976931348623157e308}]}`, xpathTrue},
		{"beyond the largest double", `{"$eq":[{"$numCast":{"$strVal":"1.7976931348623159e308"}},{"$numCast":{"$strVal":"INF"}}]}`, xpathTrue},
		{"tie rounds to even", `{"$eq":[{"$numCast":{"$strVal":"1.00000000000000011102230246251565404236316680908203125"}},{"$numVal":1}]}`, xpathTrue},
		{"digits beyond 800 break a tie", `{"$eq":[{"$numCast":{"$strVal":"1.00000000000000011102230246251565404236316680908203125` + strings.Repeat("0", 900) + `1"}},{"$numVal":1.0000000000000002}]}`, xpathTrue},
		{"NaN is not greater", `{"$gt":[{"$numCast":{"$strVal":"NaN"}},{"$numVal":1}]}`, xpathFalse},
		{"NaN is not less", `{"$lt":[{"$numCast":{"$strVal":"NaN"}},{"$numVal":1}]}`, xpathFalse},
		{"nothing is greater than NaN", `{"$gt":[{"$numVal":1},{"$numCast":{"$strVal":"NaN"}}]}`, xpathFalse},
		{"nothing is less or equal to NaN", `{"$le":[{"$numVal":1},{"$numCast":{"$strVal":"NaN"}}]}`, xpathFalse},
		{"NaN is not equal to itself", `{"$eq":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"NaN"}}]}`, xpathFalse},
		{"NaN is unequal to itself", `{"$ne":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"NaN"}}]}`, xpathTrue},
		{"NaN is not greater or equal to itself", `{"$ge":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"NaN"}}]}`, xpathFalse},
		{"NaN is unequal to a number", `{"$ne":[{"$numCast":{"$strVal":"NaN"}},{"$numVal":1}]}`, xpathTrue},
		{"negated NaN comparison", `{"$not":{"$gt":[{"$numCast":{"$strVal":"NaN"}},{"$numVal":1}]}}`, xpathTrue},
		{"failed cast against NaN has no value", `{"$gt":[{"$numCast":{"$strVal":"x"}},{"$numCast":{"$strVal":"NaN"}}]}`, nil},
		{"NaN against a failed cast has no value", `{"$ge":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"x"}}]}`, nil},
		{"failed cast unequal to NaN has no value", `{"$ne":[{"$numCast":{"$strVal":"x"}},{"$numCast":{"$strVal":"NaN"}}]}`, nil},
		{"NaN equal to a failed cast has no value", `{"$eq":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"x"}}]}`, nil},
		{"failed cast equal to NaN has no value", `{"$eq":[{"$numCast":{"$strVal":"x"}},{"$numCast":{"$strVal":"NaN"}}]}`, nil},
		{"negated NaN equal to a failed cast has no value", `{"$not":{"$eq":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"x"}}]}}`, nil},
		{"negated failed cast equal to NaN has no value", `{"$not":{"$eq":[{"$numCast":{"$strVal":"x"}},{"$numCast":{"$strVal":"NaN"}}]}}`, nil},
		{"negated NaN unequal to a failed cast has no value", `{"$not":{"$ne":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"x"}}]}}`, nil},
		{"INF is greater than zero", `{"$gt":[{"$numCast":{"$strVal":"INF"}},{"$numVal":0}]}`, xpathTrue},
		{"-INF is less than every number", `{"$lt":[{"$numCast":{"$strVal":"-INF"}},{"$numVal":-1e308}]}`, xpathTrue},
		{"INF equals +INF", `{"$eq":[{"$numCast":{"$strVal":"INF"}},{"$numCast":{"$strVal":"+INF"}}]}`, xpathTrue},
		{"INF is greater than zero in a match", `{"$match":[{"$gt":[{"$numCast":{"$strVal":"INF"}},{"$numVal":0}]}]}`, xpathTrue},
		{"NaN is not greater or equal to itself in a match", `{"$match":[{"$ge":[{"$numCast":{"$strVal":"NaN"}},{"$numCast":{"$strVal":"NaN"}}]}]}`, xpathFalse},
		{"exponent beyond bigint overflows", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"1e999999999999999999999"}}},{"$strVal":"INF"}]}`, xpathTrue},
		{"exponent beyond numeric overflows", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"-0.001e+` + strings.Repeat("9", 140000) + `"}}},{"$strVal":"-INF"}]}`, xpathTrue},
		{"exponent beyond numeric underflows", `{"$eq":[{"$strCast":{"$numCast":{"$strVal":"-1000e-` + strings.Repeat("9", 140000) + `"}}},{"$strVal":"-0"}]}`, xpathTrue},
		{"exponent with leading zeros stays exact", `{"$eq":[{"$numCast":{"$strVal":"15e-` + strings.Repeat("0", 140000) + `1"}},{"$numVal":1.5}]}`, xpathTrue},
		{"comma fraction is no xs:dateTime", `{"$eq":[{"$dateTimeCast":{"$strVal":"2024-01-01T08:00:00,5Z"}},{"$dateTimeVal":"2024-01-01T08:00:00.5Z"}]}`, nil},
		{"mantissa digits offset the exponent", `{"$eq":[{"$numCast":{"$strVal":"1` + strings.Repeat("0", 400) + `e-400"}},{"$numVal":1}]}`, xpathTrue},
		{"code point order of case", `{"$lt":[{"$strVal":"a"},{"$strVal":"M"}]}`, xpathFalse},
		{"code point order of case, reversed", `{"$gt":[{"$strVal":"a"},{"$strVal":"M"}]}`, xpathTrue},
		{"code point order beyond ASCII", `{"$gt":[{"$strVal":"é"},{"$strVal":"f"}]}`, xpathTrue},
		{"character-wise order of digits", `{"$gt":[{"$strVal":"11"},{"$strVal":"2"}]}`, xpathFalse},
		{"code point order of punctuation", `{"$lt":[{"$strVal":"a-b"},{"$strVal":"ab"}]}`, xpathTrue},
		{"hex leading zeros", `{"$eq":[{"$hexVal":"16#0A"},{"$hexVal":"16#A"}]}`, xpathTrue},
		{"hex order is numeric", `{"$gt":[{"$hexVal":"16#10"},{"$hexVal":"16#9"}]}`, xpathTrue},
		{"cast hex order is numeric", `{"$lt":[{"$hexCast":{"$strVal":" 16#00f "}},{"$hexVal":"16#10"}]}`, xpathTrue},
		{"hex zero", `{"$eq":[{"$hexCast":{"$strVal":"16#0"}},{"$hexVal":"16#000"}]}`, xpathTrue},
		{"string of a cast hex", `{"$eq":[{"$strCast":{"$hexCast":{"$strVal":"16#00a"}}},{"$strVal":"16#A"}]}`, xpathTrue},
	}
	db := openConstantFoldingDatabase(t)
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			goResult, sqlResults := evaluateConstantCondition(t, db, testCase.condition)
			require.True(t, goResult.decided, "Go folding decides a condition without fields")
			require.Equal(t, testCase.want, goResult.value, "Go folding")
			for mode, sqlResult := range sqlResults {
				require.Equal(t, testCase.want, sqlResult, "PostgreSQL, %s", mode)
			}
		})
	}
}

// TestTimestampFieldsCompareAsText checks that a TIMESTAMPTZ field, read as its canonical
// xs:dateTime text in UTC, works with string operands and operators regardless of the session TimeZone.
func TestTimestampFieldsCompareAsText(t *testing.T) {
	cases := []foldingCase{
		{"equal text", `{"$eq":[{"$field":"$aasdesc#createdAt"},{"$strVal":"2024-01-01T08:00:00Z"}]}`, xpathTrue},
		{"an explicit zero offset is other text", `{"$eq":[{"$field":"$aasdesc#createdAt"},{"$strVal":"2024-01-01T08:00:00+00:00"}]}`, xpathFalse},
		{"a date is other text", `{"$eq":[{"$field":"$aasdesc#createdAt"},{"$strVal":"2024-01-01"}]}`, xpathFalse},
		{"local text is other text", `{"$eq":[{"$field":"$aasdesc#createdAt"},{"$strVal":"2024-01-01 22:00:00"}]}`, xpathFalse},
		{"text that is no timestamp", `{"$ne":[{"$field":"$aasdesc#createdAt"},{"$strVal":"yesterday"}]}`, xpathTrue},
		{"string order", `{"$gt":[{"$field":"$aasdesc#createdAt"},{"$strVal":"2024-01-01T07"}]}`, xpathTrue},
		{"contains", `{"$contains":[{"$field":"$aasdesc#createdAt"},{"$strVal":"T08:00"}]}`, xpathTrue},
		{"starts with", `{"$starts-with":[{"$field":"$aasdesc#createdAt"},{"$strVal":"2024-01-01T08"}]}`, xpathTrue},
		{"percent is no wildcard", `{"$contains":[{"$field":"$aasdesc#createdAt"},{"$strVal":"%"}]}`, xpathFalse},
		{"underscore is no wildcard", `{"$contains":[{"$field":"$aasdesc#createdAt"},{"$strVal":"2024_01"}]}`, xpathFalse},
		{"starts with a pattern character", `{"$starts-with":[{"$field":"$aasdesc#createdAt"},{"$strVal":"2024%"}]}`, xpathFalse},
		{"ends with", `{"$ends-with":[{"$field":"$aasdesc#createdAt"},{"$strVal":"08:00:00Z"}]}`, xpathTrue},
		{"ends with a pattern character", `{"$ends-with":[{"$field":"$aasdesc#createdAt"},{"$strVal":"_0Z"}]}`, xpathFalse},
		{"regex", `{"$regex":[{"$field":"$aasdesc#createdAt"},{"$strVal":"^2024-01-01T08:00:00"}]}`, xpathTrue},
		{"string cast", `{"$eq":[{"$strCast":{"$field":"$aasdesc#createdAt"}},{"$strVal":"2024-01-01T08:00:00Z"}]}`, xpathTrue},
		{"date-time cast keeps the instant", `{"$eq":[{"$field":"$aasdesc#createdAt"},{"$dateTimeVal":"2024-01-01T10:00:00+02:00"}]}`, xpathTrue},
		{"year in UTC", `{"$eq":[{"$year":{"$dateTimeCast":{"$field":"$aasdesc#createdAt"}}},{"$numVal":2024}]}`, xpathTrue},
	}
	db := openConstantFoldingDatabase(t)
	conn, err := db.Conn(t.Context())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = conn.ExecContext(t.Context(), "SET TIME ZONE 'Pacific/Kiritimati'")
	require.NoError(t, err)
	defer func() { _, _ = conn.ExecContext(t.Context(), "RESET TIME ZONE") }()

	row := goqu.L("(VALUES (?::timestamptz)) AS aas_descriptor(created_at)", "2024-01-01T08:00:00Z")
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var expression grammar.LogicalExpression
			require.NoError(t, json.Unmarshal([]byte(testCase.condition), &expression))
			sqlExpression, _, err := expression.EvaluateToExpression(nil)
			require.NoError(t, err)
			for _, prepared := range []bool{false, true} {
				query, args, err := goqu.Dialect(common.Dialect).From(row).Select(goqu.L("(?)", sqlExpression)).Prepared(prepared).ToSQL()
				require.NoError(t, err)
				var value sql.NullBool
				require.NoError(t, conn.QueryRowContext(t.Context(), query, args...).Scan(&value), query)
				require.Equal(t, testCase.want, nullableBool(value), query)
			}
		})
	}
}

// storedValueCase compares the stored text value of $aas#idShort with a typed operand, which
// casts the field implicitly.
type storedValueCase struct {
	name, stored, condition string
	want                    *bool
}

// TestStoredValuesCastAsXPath checks the implicit casts of a stored text value in SQL.
func TestStoredValuesCastAsXPath(t *testing.T) {
	cases := []storedValueCase{
		{"NaN is not greater than a number", "NaN", `{"$gt":[{"$field":"$aas#idShort"},{"$numVal":100}]}`, xpathFalse},
		{"NaN is not greater or equal to a number", "NaN", `{"$ge":[{"$field":"$aas#idShort"},{"$numVal":-1e308}]}`, xpathFalse},
		{"NaN is unequal to a number", "NaN", `{"$ne":[{"$field":"$aas#idShort"},{"$numVal":1}]}`, xpathTrue},
		{"INF is greater than every finite number", "INF", `{"$gt":[{"$field":"$aas#idShort"},{"$numVal":1.7976931348623157e308}]}`, xpathTrue},
		{"PostgreSQL infinity spelling is no xs:double", "infinity", `{"$gt":[{"$field":"$aas#idShort"},{"$numVal":100}]}`, nil},
		{"hexadecimal number is no xs:double", "0x10", `{"$eq":[{"$field":"$aas#idShort"},{"$numVal":16}]}`, nil},
		{"underflow is zero", " 1e-400 ", `{"$eq":[{"$field":"$aas#idShort"},{"$numVal":0}]}`, xpathTrue},
		{"yes is no xs:boolean", "yes", `{"$eq":[{"$field":"$aas#idShort"},{"$boolean":true}]}`, nil},
		{"t is no xs:boolean", "t", `{"$eq":[{"$field":"$aas#idShort"},{"$boolean":true}]}`, nil},
		{"one is true", "1", `{"$eq":[{"$field":"$aas#idShort"},{"$boolean":true}]}`, xpathTrue},
		{"strings order by code point", "a", `{"$lt":[{"$field":"$aas#idShort"},{"$strVal":"M"}]}`, xpathFalse},
		{"hex orders numerically", "16#9", `{"$gt":[{"$field":"$aas#idShort"},{"$hexVal":"16#10"}]}`, xpathFalse},
		{"hex ignores leading zeros", " 16#00a", `{"$eq":[{"$field":"$aas#idShort"},{"$hexVal":"16#A"}]}`, xpathTrue},
		{"text is no hex", "ten", `{"$ne":[{"$field":"$aas#idShort"},{"$hexVal":"16#A"}]}`, nil},
	}
	db := openConstantFoldingDatabase(t)
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			var expression grammar.LogicalExpression
			require.NoError(t, json.Unmarshal([]byte(testCase.condition), &expression))
			sqlExpression, _, err := expression.EvaluateToExpression(nil)
			require.NoError(t, err)
			row := goqu.L("(VALUES (?::text)) AS aas(id_short)", testCase.stored)
			for _, prepared := range []bool{false, true} {
				query, args, err := goqu.Dialect(common.Dialect).From(row).Select(goqu.L("(?)", sqlExpression)).Prepared(prepared).ToSQL()
				require.NoError(t, err)
				var value sql.NullBool
				require.NoError(t, db.QueryRowContext(t.Context(), query, args...).Scan(&value), query)
				require.Equal(t, testCase.want, nullableBool(value), query)
			}
		})
	}
}

// TestRandomLexicalFormsMatchPostgreSQL compares Go folding and PostgreSQL for $numCast and
// $boolCast of random text near the xs:double and xs:boolean lexical spaces.
func TestRandomLexicalFormsMatchPostgreSQL(t *testing.T) {
	db := openConstantFoldingDatabase(t)
	random := rand.New(rand.NewPCG(1389, 2026)) //nolint:gosec // Reproducible test inputs, not secrets.
	for range 1500 {
		text := randomNumberLexical(random)
		requireCastTextAgrees(t, db, fmt.Sprintf(`{"$strCast":{"$numCast":{"$strVal":%s}}}`, jsonString(t, text)))
		requireCastTextAgrees(t, db, fmt.Sprintf(`{"$strCast":{"$boolCast":{"$strVal":%s}}}`, jsonString(t, randomBooleanLexical(random))))
	}
}

func randomNumberLexical(random *rand.Rand) string {
	pick := func(options ...string) string { return options[random.IntN(len(options))] }
	digits := func(maximum int) string {
		text := make([]byte, random.IntN(maximum+1))
		for index := range text {
			text[index] = "0123456789"[random.IntN(10)]
		}
		return string(text)
	}
	if random.IntN(8) == 0 {
		return pick(" \t", "", "\u00a0", "\v") + pick("INF", "+INF", "-INF", "NaN", "inf", "Infinity", "nan", "-NaN", "+NaN", "0x1p3", "1_0") + pick("", " ", "\r")
	}
	mantissa := pick("", "0", "00") + digits(25) + pick("", ".", "."+digits(25))
	exponent := ""
	if random.IntN(2) == 0 {
		exponent = pick("e", "E") + pick("", "+", "-") + pick(digits(3), digits(25), "0000"+digits(2))
	}
	return pick("", " ", "\t", "\u00a0") + pick("", "+", "-", "--") + mantissa + exponent + pick("", " ", "\r", "x")
}

func randomBooleanLexical(random *rand.Rand) string {
	words := []string{"true", "false", "1", "0", "t", "f", "yes", "no", "on", "off", "TRUE", "True", "tr", "fals", "01", "1.0", "y", "n", ""}
	spaces := []string{"", " ", "\t", "\r", "\u00a0", "\v"}
	return spaces[random.IntN(len(spaces))] + words[random.IntN(len(words))] + spaces[random.IntN(len(spaces))]
}

// requireCastTextAgrees checks that Go folds a string-valued operand to the text PostgreSQL
// computes for it. When PostgreSQL yields NULL, Go must not fold the operand to a value; it
// may leave the condition to the database.
func requireCastTextAgrees(t *testing.T, db rowQuerier, operand string) {
	t.Helper()
	var value grammar.Value
	require.NoError(t, json.Unmarshal([]byte(operand), &value), operand)
	var sqlText sql.NullString
	query, args := constantSelectSQL(t, goqu.L("(?)", stringOperandSQL(t, value)), true)
	require.NoError(t, db.QueryRowContext(t.Context(), query, args...).Scan(&sqlText), operand)
	condition := fmt.Sprintf(`{"$eq":[%s,{"$strVal":%s}]}`, operand, jsonString(t, sqlText.String))
	goResult, _ := evaluateConstantCondition(t, db, condition)
	if !sqlText.Valid {
		require.Nil(t, goResult.value, condition)
		return
	}
	require.True(t, goResult.decided, condition)
	require.Equal(t, xpathTrue, goResult.value, condition)
}

// TestRandomNumberStringsMatchPostgreSQL compares Go folding and PostgreSQL for $strCast of
// random numbers, literal and cast from text.
func TestRandomNumberStringsMatchPostgreSQL(t *testing.T) {
	db := openConstantFoldingDatabase(t)
	random := rand.New(rand.NewPCG(917, 2026)) //nolint:gosec // Reproducible test inputs, not secrets.
	numbers := []float64{1e23, -2047572414866152.75, 2161636471855163.25, 1.2914366338891388e14, -1.529906903274676e17, 9.720726937680768e16, 5e-324, 2.2250738585072014e-308, math.MaxFloat64, 999999.9999999999, 1e6, 1e-6, 9.999999999999999e-7}
	for range 400 {
		numbers = append(numbers, randomFiniteDouble(random))
	}
	for _, number := range numbers {
		literal, err := json.Marshal(number)
		require.NoError(t, err)
		text := strconv.FormatFloat(number, 'g', -1, 64)
		for _, operand := range []string{
			fmt.Sprintf(`{"$numVal":%s}`, literal),
			fmt.Sprintf(`{"$numCast":{"$strVal":%s}}`, jsonString(t, text)),
		} {
			condition := fmt.Sprintf(`{"$strCast":%s}`, operand)
			requireConstantStringsAgree(t, db, condition)
		}
	}
}

func randomFiniteDouble(random *rand.Rand) float64 {
	for {
		var number float64
		switch random.IntN(3) {
		case 0:
			number = math.Float64frombits(random.Uint64())
		case 1:
			number = float64(random.IntN(2_000_000)-1_000_000) * math.Pow10(random.IntN(13)-9)
		default:
			number = (random.Float64() - 0.5) * math.Pow10(random.IntN(40)-20)
		}
		if !math.IsNaN(number) && !math.IsInf(number, 0) {
			return number
		}
	}
}

// TestNumberStringsIgnoreExtraFloatDigits checks that $strCast of a number computed in SQL does
// not depend on the session's extra_float_digits, which shortens the text PostgreSQL prints for
// doubles when it is below 1.
func TestNumberStringsIgnoreExtraFloatDigits(t *testing.T) {
	db := openConstantFoldingDatabase(t)
	conn, err := db.Conn(t.Context())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(t.Context()), "RESET extra_float_digits") }()

	random := rand.New(rand.NewPCG(920, 2026)) //nolint:gosec // Reproducible test inputs, not secrets.
	numbers := []float64{0.30000000000000004, 1.0 / 3, 1e23, 5e-324, math.MaxFloat64, 123456.78901234567}
	for range 100 {
		numbers = append(numbers, randomFiniteDouble(random))
	}
	for _, setting := range []string{"0", "-15"} {
		_, err = conn.ExecContext(t.Context(), "SET extra_float_digits = "+setting)
		require.NoError(t, err)
		for _, number := range numbers {
			text := strconv.FormatFloat(number, 'g', -1, 64)
			requireConstantStringsAgree(t, conn, fmt.Sprintf(`{"$strCast":{"$numCast":{"$strVal":%q}}}`, text))
		}
	}
}

// rowQuerier is a database pool or a single connection with its own session settings.
type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// requireConstantStringsAgree checks that a string-valued operand folds in Go to the text that
// PostgreSQL computes for it.
func requireConstantStringsAgree(t *testing.T, db rowQuerier, operand string) {
	t.Helper()
	requireCastTextAgrees(t, db, operand)
}

func stringOperandSQL(t *testing.T, value grammar.Value) exp.Expression {
	t.Helper()
	condition := grammar.LogicalExpression{Eq: []grammar.Value{value, {StrVal: new(grammar.StandardString(""))}}}
	expression, _, err := condition.EvaluateToExpression(nil)
	require.NoError(t, err)
	literal, ok := expression.(exp.LiteralExpression)
	require.True(t, ok)
	return literal.Args()[0].(exp.Expression)
}

type foldedResult struct {
	decided bool
	value   *bool
}

// evaluateConstantCondition folds a condition in Go and evaluates the unfolded condition in
// PostgreSQL with interpolated and with bound arguments.
func evaluateConstantCondition(t *testing.T, db rowQuerier, condition string) (foldedResult, map[string]*bool) {
	t.Helper()
	var expression grammar.LogicalExpression
	require.NoError(t, json.Unmarshal([]byte(condition), &expression), condition)
	sqlExpression, _, err := expression.EvaluateToExpression(nil)
	require.NoError(t, err, condition)

	results := map[string]*bool{}
	for mode, prepared := range map[string]bool{"interpolated": false, "prepared": true} {
		query, args := constantSelectSQL(t, sqlExpression, prepared)
		var value sql.NullBool
		require.NoError(t, db.QueryRowContext(t.Context(), query, args...).Scan(&value), "%s: %s", mode, query)
		results[mode] = nullableBool(value)
	}
	_, decision := expression.SimplifyForBackendFilterNoResolver()
	return foldedResultOf(decision), results
}

func constantSelectSQL(t *testing.T, expression exp.Expression, prepared bool) (string, []any) {
	t.Helper()
	query, args, err := goqu.Dialect(common.Dialect).Select(goqu.L("(?)", expression)).Prepared(prepared).ToSQL()
	require.NoError(t, err)
	return query, args
}

func foldedResultOf(decision grammar.SimplifyDecision) foldedResult {
	switch decision {
	case grammar.SimplifyTrue:
		return foldedResult{decided: true, value: xpathTrue}
	case grammar.SimplifyFalse:
		return foldedResult{decided: true, value: xpathFalse}
	case grammar.SimplifyIndeterminate:
		return foldedResult{decided: true}
	default:
		return foldedResult{}
	}
}

func nullableBool(value sql.NullBool) *bool {
	if !value.Valid {
		return nil
	}
	return new(value.Bool)
}

func openConstantFoldingDatabase(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("pgx", submodelRepositoryIntegrationTestDSN)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func jsonString(t *testing.T, text string) string {
	t.Helper()
	encoded, err := json.Marshal(text)
	require.NoError(t, err)
	return string(encoded)
}
