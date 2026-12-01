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
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

// XPath casts an xs:double whose absolute value lies in [xsdDoubleDecimalMin, xsdDoubleDecimalMax)
// to xs:string as an xs:decimal and every other finite, non-zero value in scientific notation.
const (
	xsdDoubleDecimalMin = 1e-6
	xsdDoubleDecimalMax = 1e6
)

// canonicalDoubleString casts an xs:double to xs:string as XPath does, using the shortest
// digits that read back as the same value, for example "1.5", "1.0E6" and "-1.25E-7".
func canonicalDoubleString(value float64) string {
	switch {
	case math.IsNaN(value):
		return "NaN"
	case math.IsInf(value, 1):
		return "INF"
	case math.IsInf(value, -1):
		return "-INF"
	case value == 0 && math.Signbit(value):
		return "-0"
	case value == 0:
		return "0"
	}
	if magnitude := math.Abs(value); magnitude >= xsdDoubleDecimalMin && magnitude < xsdDoubleDecimalMax {
		return strconv.FormatFloat(value, 'f', -1, 64)
	}
	mantissa, exponent, _ := strings.Cut(strconv.FormatFloat(value, 'E', -1, 64), "E")
	if !strings.Contains(mantissa, ".") {
		mantissa += ".0"
	}
	power, _ := strconv.Atoi(exponent)
	return mantissa + "E" + strconv.Itoa(power)
}

// numberToBoolean casts an xs:double to xs:boolean as XPath does: zero and NaN are false.
func numberToBoolean(value float64) bool {
	return value != 0 && !math.IsNaN(value)
}

// numberToBooleanSQLValue casts an SQL number, or the text of a number literal, to boolean the
// way numberToBoolean does. PostgreSQL treats NaN as equal to itself.
func numberToBooleanSQLValue(sqlValue interface{}) exp.Expression {
	return goqu.L("((?)::double precision NOT IN (0, 'NaN'::double precision))", sqlValue)
}

// canonicalDoubleSQLText casts an SQL double precision value to xs:string the way
// canonicalDoubleString does. The exact decimal value of the double is derived from its IEEE 754
// bits, so the result depends neither on extra_float_digits nor on how PostgreSQL prints doubles.
// The shortest digits are searched among the decimals next to that exact value: for each
// precision, the value truncated to it and the next larger decimal. The first that reads back as
// the double wins, the closer one within a precision, and of two equally close ones the one whose
// last digit is even, as strconv.FormatFloat does. The operand, its exact value, and the
// shortest digits are each bound once in a subquery fenced with OFFSET 0, so PostgreSQL neither
// copies nor re-evaluates them.
func canonicalDoubleSQLText(sqlValue interface{}) exp.Expression {
	return goqu.L(canonicalDoubleSQL, xsdDoubleDecimalMin, xsdDoubleDecimalMax, sqlValue)
}

// xsdDoubleOverflowSQL is the smallest decimal that rounds to infinity as a double, and
// xsdDoubleUnderflowSQL tests whether a positive numeric rounds to zero, at most 2^-1075.
// PostgreSQL raises an error instead of rounding a numeric beyond either bound to double
// precision. Numeric powers of two with integer exponents are exact.
const (
	xsdDoubleOverflowSQL  = "(power(2::numeric, 1024) - power(2::numeric, 970))"
	xsdDoubleUnderflowSQL = "%s * power(2::numeric, 1075) <= 1"
)

// xsdDoubleLexicalSQLPattern matches the finite xs:double lexical forms without nested optional
// groups, which PostgreSQL evaluates an order of magnitude slower.
const xsdDoubleLexicalSQLPattern = `^[+-]?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`

var xsdDoubleLexical = regexp.MustCompile(xsdDoubleLexicalSQLPattern)

// xsdDoubleSignificantDigits bounds the digits that decide how a decimal rounds to a double. A
// decimal halfway between two doubles has at most 767 significant digits, so the first 800
// digits and whether any non-zero digit follows round like the complete decimal.
const xsdDoubleSignificantDigits = 800

// xsdDoubleExponentSQL reads the decimal exponent of xs:double text as a numeric no larger in
// magnitude than 10^18. PostgreSQL cannot convert an exponent of more than 131,072 digits to
// numeric. An exponent of more than 18 significant digits is at least 10^18 in magnitude,
// beyond any shift by the digits of a text value, so it decides overflow or underflow by its
// sign alone and is replaced by 10^18 with that sign.
const xsdDoubleExponentSQL = "CASE WHEN length(ltrim(ltrim(exponent_text, '+-'), '0')) > 18" +
	" THEN CASE WHEN exponent_text LIKE '-%' THEN -1e18 ELSE 1e18 END ELSE exponent_text::numeric END"

// parseXSDDouble casts text to xs:double as XPath does: the xs:double lexical space after
// trimming XSD whitespace, rounded to the nearest double, so that "1e-400" is 0 and "1e400" INF.
func parseXSDDouble(text string) (float64, bool) {
	trimmed := strings.Trim(text, xsdWhitespace)
	switch trimmed {
	case "INF", "+INF":
		return math.Inf(1), true
	case "-INF":
		return math.Inf(-1), true
	case "NaN":
		return math.NaN(), true
	}
	if !xsdDoubleLexical.MatchString(trimmed) {
		return 0, false
	}
	value, err := strconv.ParseFloat(trimmed, 64)
	if err != nil && !errors.Is(err, strconv.ErrRange) {
		return 0, false
	}
	return value, true
}

// numberLiteral returns a number as an operand. NaN and the infinities have no JSON number and no
// SQL literal, so they stay the $numCast of their xs:string.
func numberLiteral(value float64) Value {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		text := StandardString(canonicalDoubleString(value))
		return Value{NumCast: &Value{StrVal: &text}}
	}
	return Value{NumVal: &value}
}

// xsdDoubleSQLValue casts SQL text to double precision the way parseXSDDouble does, or NULL. The
// decimal exponent of the first significant digit decides values beyond the range of a double
// before PostgreSQL converts the rest as a numeric. The operand is bound once in a subquery
// fenced with OFFSET 0.
func xsdDoubleSQLValue(sqlValue interface{}) exp.Expression {
	return goqu.L(xsdDoubleSQL,
		xsdDoubleSignificantDigits, xsdDoubleSignificantDigits, xsdDoubleLexicalSQLPattern, xsdTrimmedSQLText(sqlValue))
}

var xsdDoubleSQL = strings.Join([]string{
	"(SELECT CASE",
	"WHEN lexical IN ('INF', '+INF') THEN 'Infinity'::double precision",
	"WHEN lexical = '-INF' THEN '-Infinity'::double precision",
	"WHEN lexical = 'NaN' THEN 'NaN'::double precision",
	"ELSE CASE WHEN lexical LIKE '-%' THEN -1 ELSE 1 END * CASE",
	"WHEN significant = '' OR exponent10 < -324 THEN 0::double precision",
	"WHEN exponent10 > 308 THEN 'Infinity'::double precision",
	"ELSE (SELECT CASE WHEN magnitude >= " + xsdDoubleOverflowSQL + " THEN 'Infinity'::double precision",
	"WHEN " + fmt.Sprintf(xsdDoubleUnderflowSQL, "magnitude") + " THEN 0::double precision ELSE magnitude::double precision END",
	"FROM (SELECT ('0.' || left(significant, ?) || CASE WHEN length(significant) > ? THEN '1' ELSE '' END",
	"|| 'e' || (exponent10 + 1)::text)::numeric AS magnitude) AS xsd_double_magnitude) END",
	"END",
	"FROM (SELECT CASE WHEN trimmed IN ('INF', '+INF', '-INF', 'NaN') THEN trimmed ELSE substring(trimmed from ?) END AS lexical",
	"FROM (SELECT ? AS trimmed) AS xsd_double_input OFFSET 0) AS xsd_double_lexical,",
	"LATERAL (SELECT replace(substring(lexical from '^[+-]?([0-9.]*)'), '.', '') AS digits,",
	"length(substring(lexical from '^[+-]?([0-9]*)')) AS integer_digits,",
	xsdDoubleExponentSQL + " AS exponent",
	"FROM (SELECT COALESCE(substring(lexical from '[eE]([+-]?[0-9]+)$'), '0') AS exponent_text) AS xsd_double_exponent) AS xsd_double_mantissa,",
	"LATERAL (SELECT rtrim(ltrim(digits, '0'), '0') AS significant,",
	"exponent + integer_digits - (length(digits) - length(ltrim(digits, '0'))) - 1 AS exponent10) AS xsd_double_parts)",
}, " ")

var canonicalDoubleSQL = strings.Join([]string{
	"(SELECT CASE",
	"WHEN d = 'NaN'::double precision THEN 'NaN'",
	"WHEN d = 'Infinity'::double precision THEN 'INF'",
	"WHEN d = '-Infinity'::double precision THEN '-INF'",
	"WHEN d = 0 THEN CASE WHEN d::text LIKE '-%' THEN '-0' ELSE '0' END",
	"ELSE CASE WHEN d < 0 THEN '-' ELSE '' END ||",
	"CASE WHEN abs(d) >= ? AND abs(d) < ? THEN shortest_text",
	"ELSE left(shortest_parts.digits, 1) || '.' || COALESCE(NULLIF(substr(shortest_parts.digits, 2), ''), '0')",
	"|| 'E' || shortest_parts.exponent10::text END",
	"END",
	"FROM (SELECT ?::double precision AS d OFFSET 0) AS xsd_double,",
	"LATERAL (SELECT CASE WHEN d IN ('NaN'::double precision, 'Infinity'::double precision, '-Infinity'::double precision) OR d = 0",
	"THEN NULL ELSE " + exactDoubleSQL("abs(d)") + " END AS printed OFFSET 0) AS xsd_double_printed,",
	decimalPartsSQL("printed::text", "printed_parts") + ",",
	"LATERAL (SELECT (SELECT trim_scale(candidate)::text",
	"FROM generate_series(1, 17) AS digit_count,",
	"LATERAL (SELECT trunc(printed, digit_count - 1 - printed_parts.exponent10) AS truncated) AS xsd_double_truncated,",
	"LATERAL (VALUES (truncated), (truncated + ('1e' || (printed_parts.exponent10 - digit_count + 1))::numeric)) AS xsd_double_candidate(candidate)",
	"WHERE candidate > 0 AND candidate < " + xsdDoubleOverflowSQL + " AND candidate::double precision = abs(d)",
	"ORDER BY digit_count, abs(candidate - printed),",
	"mod(candidate * ('1e' || (digit_count - 1 - printed_parts.exponent10))::numeric, 2)",
	"LIMIT 1) AS shortest_text OFFSET 0) AS xsd_double_shortest,",
	decimalPartsSQL("shortest_text", "shortest_parts") + ")",
}, " ")

// exactDoubleSQL renders the exact decimal value of a positive, finite double precision
// expression as numeric. The value is its significand times a power of two, read from the IEEE 754
// bits; a negative power of two is written as a power of five times a power of ten, so every step
// is exact numeric arithmetic.
func exactDoubleSQL(value string) string {
	bits := "('x' || encode(float8send(" + value + "), 'hex'))::bit(64)::bigint"
	return "(SELECT trim_scale(CASE WHEN power2 >= 0 THEN significand * power(2::numeric, power2)" +
		" ELSE significand * power(5::numeric, -power2) * ('1e' || power2)::numeric END)" +
		" FROM (SELECT (CASE WHEN biased = 0 THEN fraction ELSE fraction + 4503599627370496 END)::numeric AS significand," +
		" greatest(biased, 1) - 1075 AS power2" +
		" FROM (SELECT (" + bits + " >> 52)::integer AS biased, " + bits + " & 4503599627370495 AS fraction) AS xsd_double_bits) AS xsd_double_binary)"
}

// decimalPartsSQL splits the text of a positive numeric into its significant digits and the
// decimal exponent of its first significant digit.
func decimalPartsSQL(text, alias string) string {
	return "LATERAL (SELECT rtrim(ltrim(replace(" + text + ", '.', ''), '0'), '0') AS digits," +
		" CASE WHEN " + text + " LIKE '0%' THEN 1 - length(" + text + ") + length(ltrim(" + text + ", '0.'))" +
		" ELSE strpos(" + text + " || '.', '.') - 2 END AS exponent10) AS " + alias
}
