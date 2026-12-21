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

// Package grammar defines the data structures for representing match expressions in the grammar model.
// Author: Aaron Zielstorff ( Fraunhofer IESE ), Jannik Fried ( Fraunhofer IESE )
//
//nolint:all
package grammar

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
)

// MarshalJSON serializes internal indeterminate markers as a valid false
// placeholder. Internal deep-copy code restores the marker after unmarshalling.
func (me MatchExpression) MarshalJSON() ([]byte, error) {
	if me.Indeterminate {
		return []byte(`{"$eq":[{"$boolean":true},{"$boolean":false}]}`), nil
	}
	type plain MatchExpression
	return json.Marshal(plain(me))
}

// MatchExpression represents a pattern matching expression in the AAS access control grammar.
//
// This structure defines various comparison and pattern matching operations that can be used
// in access control rules to match against attribute values. It supports boolean comparisons,
// string operations (contains, starts-with, ends-with, regex), numeric comparisons (eq, ne, gt, ge, lt, le),
// and nested match expressions for complex conditions.
//
// Only one field should be set per MatchExpression instance, defining the type of match to perform.
// Multiple conditions can be combined using the Match field for nested logical expressions.
//
// Examples:
//   - Equality check: {"$eq": ["$aas#idShort", "MyAAS"]}
//   - String contains: {"$contains": ["$sm#id", "sensor"]}
//   - Greater than: {"$gt": ["$sme.temperature#value", "100"]}
//   - Regex match: {"$regex": ["$aas#id", "^https://.*"]}
//   - Nested match: {"$match": [{"$eq": [...]}, {"$gt": [...]}]}
type MatchExpression struct {
	// Indeterminate is an internal runtime marker emitted during partial evaluation.
	Indeterminate bool `json:"-" yaml:"-" mapstructure:"-"`

	// Boolean is used internally by backend simplification. It is not part of
	// the JSON matchExpression grammar.
	Boolean *bool `json:"-" yaml:"-" mapstructure:"-"`

	// Contains corresponds to the JSON schema field "$contains".
	Contains StringItems `json:"$contains,omitempty" yaml:"$contains,omitempty" mapstructure:"$contains,omitempty"`

	// EndsWith corresponds to the JSON schema field "$ends-with".
	EndsWith StringItems `json:"$ends-with,omitempty" yaml:"$ends-with,omitempty" mapstructure:"$ends-with,omitempty"`

	// Eq corresponds to the JSON schema field "$eq".
	Eq ComparisonItems `json:"$eq,omitempty" yaml:"$eq,omitempty" mapstructure:"$eq,omitempty"`

	// Ge corresponds to the JSON schema field "$ge".
	Ge ComparisonItems `json:"$ge,omitempty" yaml:"$ge,omitempty" mapstructure:"$ge,omitempty"`

	// Gt corresponds to the JSON schema field "$gt".
	Gt ComparisonItems `json:"$gt,omitempty" yaml:"$gt,omitempty" mapstructure:"$gt,omitempty"`

	// Le corresponds to the JSON schema field "$le".
	Le ComparisonItems `json:"$le,omitempty" yaml:"$le,omitempty" mapstructure:"$le,omitempty"`

	// Lt corresponds to the JSON schema field "$lt".
	Lt ComparisonItems `json:"$lt,omitempty" yaml:"$lt,omitempty" mapstructure:"$lt,omitempty"`

	// Match corresponds to the JSON schema field "$match".
	Match []MatchExpression `json:"$match,omitempty" yaml:"$match,omitempty" mapstructure:"$match,omitempty"`

	// Ne corresponds to the JSON schema field "$ne".
	Ne ComparisonItems `json:"$ne,omitempty" yaml:"$ne,omitempty" mapstructure:"$ne,omitempty"`

	// Regex corresponds to the JSON schema field "$regex".
	Regex StringItems `json:"$regex,omitempty" yaml:"$regex,omitempty" mapstructure:"$regex,omitempty"`

	// StartsWith corresponds to the JSON schema field "$starts-with".
	StartsWith StringItems `json:"$starts-with,omitempty" yaml:"$starts-with,omitempty" mapstructure:"$starts-with,omitempty"`
}

// UnmarshalJSON implements the json.Unmarshaler interface for MatchExpression.
//
// This custom unmarshaler validates that nested match expressions (the Match field)
// contain at least one element when present. This ensures that empty match arrays
// are rejected during deserialization.
//
// Parameters:
//   - value: JSON byte slice containing the match expression to unmarshal
//
// Returns:
//   - error: An error if the JSON is invalid or if the Match array is present but empty.
//     Returns nil on successful unmarshaling and validation.
func (j *MatchExpression) UnmarshalJSON(value []byte) error {
	if _, err := singleJSONMember(value, "match-expression"); err != nil {
		return err
	}

	type Plain MatchExpression
	var plain Plain

	if err := common.UnmarshalAndDisallowUnknownFields(value, &plain); err != nil {
		return err
	}
	if plain.Match != nil && len(plain.Match) < 1 {
		return fmt.Errorf("field %s length: must be >= %d", "$match", 1)
	}
	if err := validateComparisonItems(plain.Eq, "$eq"); err != nil {
		return err
	}
	if err := validateComparisonItems(plain.Ne, "$ne"); err != nil {
		return err
	}
	if err := validateOrderedComparisonItems(plain.Gt, "$gt"); err != nil {
		return err
	}
	if err := validateOrderedComparisonItems(plain.Ge, "$ge"); err != nil {
		return err
	}
	if err := validateOrderedComparisonItems(plain.Lt, "$lt"); err != nil {
		return err
	}
	if err := validateOrderedComparisonItems(plain.Le, "$le"); err != nil {
		return err
	}
	if err := validateStringItems(plain.Contains, "$contains"); err != nil {
		return err
	}
	if err := validateStringItems(plain.StartsWith, "$starts-with"); err != nil {
		return err
	}
	if err := validateStringItems(plain.EndsWith, "$ends-with"); err != nil {
		return err
	}
	if err := validateStringItems(plain.Regex, "$regex"); err != nil {
		return err
	}
	*j = MatchExpression(plain)
	return nil
}

// AssertMatchExpressionRequired checks if the required fields are not zero-ed
func AssertMatchExpressionRequired(obj MatchExpression) error {
	for _, el := range obj.Match {
		if err := AssertMatchExpressionRequired(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Eq {
		if err := AssertValueRequired(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Ne {
		if err := AssertValueRequired(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Gt {
		if err := AssertValueRequired(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Ge {
		if err := AssertValueRequired(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Lt {
		if err := AssertValueRequired(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Le {
		if err := AssertValueRequired(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Contains {
		if err := AssertStringValueRequired(el); err != nil {
			return err
		}
	}
	for _, el := range obj.StartsWith {
		if err := AssertStringValueRequired(el); err != nil {
			return err
		}
	}
	for _, el := range obj.EndsWith {
		if err := AssertStringValueRequired(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Regex {
		if err := AssertStringValueRequired(el); err != nil {
			return err
		}
	}
	return nil
}

// AssertMatchExpressionConstraints checks if the values respects the defined constraints
func AssertMatchExpressionConstraints(obj MatchExpression) error {
	for _, el := range obj.Match {
		if err := AssertMatchExpressionConstraints(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Eq {
		if err := AssertValueConstraints(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Ne {
		if err := AssertValueConstraints(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Gt {
		if err := AssertValueConstraints(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Ge {
		if err := AssertValueConstraints(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Lt {
		if err := AssertValueConstraints(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Le {
		if err := AssertValueConstraints(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Contains {
		if err := AssertStringValueConstraints(el); err != nil {
			return err
		}
	}
	for _, el := range obj.StartsWith {
		if err := AssertStringValueConstraints(el); err != nil {
			return err
		}
	}
	for _, el := range obj.EndsWith {
		if err := AssertStringValueConstraints(el); err != nil {
			return err
		}
	}
	for _, el := range obj.Regex {
		if err := AssertStringValueConstraints(el); err != nil {
			return err
		}
	}
	return nil
}

type incompatibleMatchPaths struct{}

func (incompatibleMatchPaths) Error() string {
	return "GRAMMAR-MATCH-LIST: $match Submodel Element paths must share a list wildcard and compatible nested indices"
}

func (incompatibleMatchPaths) HTTPStatus() int { return http.StatusUnprocessableEntity }

// Part 2, Match of Elements in Lists. Compare the original field paths before
// simplification or visibility guards can remove or add operands.
func validateMatchPaths(terms []MatchExpression) error {
	if len(terms) == 0 {
		return nil
	}
	var first string
	var otherList bool
	prefixes := make(map[int]string)
	indices := make(map[string]string)
	incompatible := func(field ModelStringPattern) bool {
		// Expand implicit selectors on this copy, just as SQL generation does.
		normalizeSemanticShorthand(&Value{Field: &field})
		// supplementalSemanticIDValuePattern permits an omitted selector.
		identifier := strings.Replace(string(field), "#supplementalSemanticIds.", "#supplementalSemanticIds[].", 1)
		if ModelFieldRoot(field) != "$sme" {
			otherList = otherList || strings.Contains(identifier, smeListWildcard)
			return false
		}
		// Keep the root so an unqualified $sme cannot stand in for a list item.
		path, _, _ := strings.Cut(identifier, "#")
		if first == "" {
			first = path
		}
		if path != first && (!strings.Contains(first, "[]") || !strings.Contains(path, "[]")) {
			return true
		}
		// Attribute lists such as #semanticId.keys[] add another list level.
		return incompatibleMatchIndices(identifier, prefixes, indices)
	}
	for _, term := range terms {
		if _, found := findMatchExpressionField(term, incompatible); found {
			return incompatibleMatchPaths{}
		}
	}
	// A scalar $sm condition can constrain the parent, but a wildcard
	// under a different root cannot refer to this SME list.
	if otherList && len(prefixes) > 0 {
		return incompatibleMatchPaths{}
	}
	return nil
}

// Record the selector used at each list and the list at each wildcard depth.
// A fixed outer selector may precede a shared wildcard, e.g. A[0].B[].
func incompatibleMatchIndices(path string, prefixes map[int]string, indices map[string]string) bool {
	depth := 0
	for i := 0; i < len(path); i++ {
		if path[i] != '[' {
			continue
		}
		end := strings.IndexByte(path[i:], ']')
		if end < 0 {
			return true
		}
		prefix, index := path[:i], path[i:i+end+1]
		if prev, seen := indices[prefix]; seen && conflictingMatchSelectors(prefix, prev, index) {
			return true
		}
		indices[prefix] = index
		i += end
		if index != smeListWildcard {
			continue
		}
		if prev, seen := prefixes[depth]; seen && prev != prefix {
			return true
		}
		prefixes[depth] = prefix
		depth++
	}
	return false
}

// Separate fixed SME paths can read different children of the same parent.
// Attribute selectors after # still bind to a single row within an SME.
func conflictingMatchSelectors(prefix, previous, current string) bool {
	return previous != current && (previous == smeListWildcard || current == smeListWildcard || strings.Contains(prefix, "#"))
}
