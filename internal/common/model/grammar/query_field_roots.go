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
	"context"
	"strings"
)

type aasHierarchyQueriesContextKey struct{}

// ContextWithAASHierarchyQueries enables referenced Submodel hierarchy fields
// for AAS collectors created while handling ctx.
func ContextWithAASHierarchyQueries(ctx context.Context) context.Context {
	return context.WithValue(ctx, aasHierarchyQueriesContextKey{}, true)
}

// AASHierarchyQueriesEnabled reports whether ctx enables referenced Submodel
// hierarchy fields for AAS queries.
func AASHierarchyQueriesEnabled(ctx context.Context) bool {
	enabled, _ := ctx.Value(aasHierarchyQueriesContextKey{}).(bool)
	return enabled
}

// FindModelFieldByRoot returns the first model field whose root is in roots.
func FindModelFieldByRoot(query Query, roots ...string) (ModelStringPattern, bool) {
	rootSet := make(map[string]struct{}, len(roots))
	for _, root := range roots {
		rootSet[root] = struct{}{}
	}
	hasRoot := func(field ModelStringPattern) bool {
		_, found := rootSet[ModelFieldRoot(field)]
		return found
	}

	if query.Condition != nil {
		if field, found := FindLogicalExpressionField(*query.Condition, hasRoot); found {
			return field, true
		}
	}
	for _, filter := range query.FilterConditions {
		if filter.Condition == nil {
			continue
		}
		if field, found := FindLogicalExpressionField(*filter.Condition, hasRoot); found {
			return field, true
		}
	}
	return "", false
}

// FindLogicalExpressionField returns the first model field of expression for
// which match holds.
func FindLogicalExpressionField(expression LogicalExpression, match func(ModelStringPattern) bool) (ModelStringPattern, bool) {
	return findLogicalExpressionField(expression, match)
}

// ModelFieldRoot returns the root of a model field, such as $sm for
// $sm#idShort, or an empty string for a value without a root.
func ModelFieldRoot(field ModelStringPattern) string {
	fieldString := string(field)
	separator := strings.IndexAny(fieldString, ".#")
	if separator < 0 {
		return ""
	}
	return fieldString[:separator]
}

func findLogicalExpressionField(expression LogicalExpression, match func(ModelStringPattern) bool) (ModelStringPattern, bool) {
	for _, child := range append(expression.And, expression.Or...) {
		if field, found := findLogicalExpressionField(child, match); found {
			return field, true
		}
	}
	if expression.Not != nil {
		if field, found := findLogicalExpressionField(*expression.Not, match); found {
			return field, true
		}
	}
	for _, matchExpression := range expression.Match {
		if field, found := findMatchExpressionField(matchExpression, match); found {
			return field, true
		}
	}
	return findExpressionOperandField(
		[]ComparisonItems{expression.Eq, expression.Ne, expression.Gt, expression.Ge, expression.Lt, expression.Le},
		[]StringItems{expression.Contains, expression.StartsWith, expression.EndsWith, expression.Regex},
		expression.BoolCast,
		match,
	)
}

func findMatchExpressionField(expression MatchExpression, match func(ModelStringPattern) bool) (ModelStringPattern, bool) {
	for _, child := range expression.Match {
		if field, found := findMatchExpressionField(child, match); found {
			return field, true
		}
	}
	return findExpressionOperandField(
		[]ComparisonItems{expression.Eq, expression.Ne, expression.Gt, expression.Ge, expression.Lt, expression.Le},
		[]StringItems{expression.Contains, expression.StartsWith, expression.EndsWith, expression.Regex},
		nil,
		match,
	)
}

func findExpressionOperandField(
	comparisonSets []ComparisonItems,
	stringSets []StringItems,
	standaloneValue *Value,
	match func(ModelStringPattern) bool,
) (ModelStringPattern, bool) {
	if standaloneValue != nil {
		if field, found := findValueField(*standaloneValue, match); found {
			return field, true
		}
	}
	for _, values := range comparisonSets {
		for _, value := range values {
			if field, found := findValueField(value, match); found {
				return field, true
			}
		}
	}
	for _, values := range stringSets {
		for _, value := range values {
			if field, found := findStringValueField(value, match); found {
				return field, true
			}
		}
	}
	return "", false
}

func findValueField(value Value, match func(ModelStringPattern) bool) (ModelStringPattern, bool) {
	if value.Field != nil && match(*value.Field) {
		return *value.Field, true
	}
	children := []*Value{
		value.BoolCast, value.DateTimeCast, value.DayOfMonth, value.DayOfWeek,
		value.HexCast, value.Month, value.NumCast, value.StrCast, value.TimeCast, value.Year,
	}
	for _, child := range children {
		if child == nil {
			continue
		}
		if field, found := findValueField(*child, match); found {
			return field, true
		}
	}
	return "", false
}

func findStringValueField(value StringValue, match func(ModelStringPattern) bool) (ModelStringPattern, bool) {
	if value.Field != nil && match(*value.Field) {
		return *value.Field, true
	}
	if value.StrCast != nil {
		return findValueField(*value.StrCast, match)
	}
	return "", false
}
