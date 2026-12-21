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

package auth

import (
	"strings"

	"github.com/doug-martin/goqu/v9/exp"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
)

// FragmentFilters groups filter predicates by the fragment they control.
type FragmentFilters map[grammar.FragmentStringPattern]FragmentFilterPredicate

// FragmentFilterPredicate preserves Boolean composition and the evaluation
// scope of each fragment-condition leaf.
type FragmentFilterPredicate struct {
	Condition *grammar.LogicalExpression `json:"$condition,omitempty" yaml:"$condition,omitempty" mapstructure:"$condition,omitempty"`
	Match     bool                       `json:"$match,omitempty" yaml:"$match,omitempty" mapstructure:"$match,omitempty"`
	And       []FragmentFilterPredicate  `json:"$and,omitempty" yaml:"$and,omitempty" mapstructure:"$and,omitempty"`
	Or        []FragmentFilterPredicate  `json:"$or,omitempty" yaml:"$or,omitempty" mapstructure:"$or,omitempty"`
	fragment  *grammar.FragmentStringPattern
	ancestor  *ancestorFragmentScope
	global    bool
	caller    bool
	// reBACGrant widens a policy leaf for rows granted by ReBAC. It is only
	// set on evaluation copies and never on caller-requested leaves.
	reBACGrant exp.Expression
}

type ancestorFragmentScope struct {
	fragment grammar.FragmentStringPattern
	start    string
}

// FragmentFilterEntry associates a concrete fragment with its predicate.
type FragmentFilterEntry struct {
	Fragment  grammar.FragmentStringPattern
	Predicate FragmentFilterPredicate
}

// NewFragmentFilterPredicate creates a leaf with its evaluation scope.
func NewFragmentFilterPredicate(expression grammar.LogicalExpression, match bool) FragmentFilterPredicate {
	return FragmentFilterPredicate{Condition: &expression, Match: match}
}

func newCallerFragmentFilterPredicate(expression grammar.LogicalExpression, match bool) FragmentFilterPredicate {
	return FragmentFilterPredicate{Condition: &expression, Match: match, caller: true}
}

func newGlobalFragmentFilterPredicate(expression grammar.LogicalExpression) FragmentFilterPredicate {
	return FragmentFilterPredicate{Condition: &expression, global: true}
}

func scopeFragmentFilterPredicate(predicate FragmentFilterPredicate, fragment grammar.FragmentStringPattern) FragmentFilterPredicate {
	if predicate.Condition != nil {
		if predicate.global {
			return predicate
		}
		fragmentCopy := fragment
		predicate.fragment = &fragmentCopy
		return predicate
	}
	if len(predicate.And) > 0 {
		predicate.And = scopeFragmentFilterPredicates(predicate.And, fragment)
	}
	if len(predicate.Or) > 0 {
		predicate.Or = scopeFragmentFilterPredicates(predicate.Or, fragment)
	}
	return predicate
}

func scopeFragmentFilterPredicates(predicates []FragmentFilterPredicate, fragment grammar.FragmentStringPattern) []FragmentFilterPredicate {
	scoped := make([]FragmentFilterPredicate, len(predicates))
	for i, predicate := range predicates {
		scoped[i] = scopeFragmentFilterPredicate(predicate, fragment)
	}
	return scoped
}

func (predicate FragmentFilterPredicate) evaluationFragment(fallback grammar.FragmentStringPattern) grammar.FragmentStringPattern {
	if predicate.fragment == nil {
		return fallback
	}
	fragment := *predicate.fragment
	if strings.Contains(string(fragment), "#") {
		return fragment
	}
	fallbackValue := string(fallback)
	fragmentSuffixIndex := strings.LastIndex(fallbackValue, "#")
	if fragmentSuffixIndex < 0 {
		return fragment
	}
	return grammar.FragmentStringPattern(string(fragment) + fallbackValue[fragmentSuffixIndex:])
}

// AndFragmentFilterPredicates combines predicates without changing leaf scope.
func AndFragmentFilterPredicates(predicates ...FragmentFilterPredicate) FragmentFilterPredicate {
	return combineFragmentFilterPredicates(true, predicates)
}

// OrFragmentFilterPredicates combines predicates without changing leaf scope.
func OrFragmentFilterPredicates(predicates ...FragmentFilterPredicate) FragmentFilterPredicate {
	return combineFragmentFilterPredicates(false, predicates)
}

func combineFragmentFilterPredicates(and bool, predicates []FragmentFilterPredicate) FragmentFilterPredicate {
	children := make([]FragmentFilterPredicate, 0, len(predicates))
	for _, predicate := range predicates {
		predicate = simplifyFragmentFilterPredicate(predicate)
		if predicate.isZero() {
			continue
		}
		if value, constant := predicate.globalBooleanValue(); constant {
			shortCircuits := (and && !value) || (!and && value)
			if shortCircuits {
				return predicate
			}
			continue
		}
		if and && predicate.ancestor == nil && len(predicate.And) > 0 && predicate.Condition == nil && len(predicate.Or) == 0 {
			children = append(children, predicate.And...)
			continue
		}
		if !and && predicate.ancestor == nil && len(predicate.Or) > 0 && predicate.Condition == nil && len(predicate.And) == 0 {
			children = append(children, predicate.Or...)
			continue
		}
		children = append(children, predicate)
	}
	if len(children) == 0 {
		return newGlobalFragmentFilterPredicate(boolExpression(and))
	}
	if len(children) == 1 {
		return children[0]
	}
	if and {
		return FragmentFilterPredicate{And: children}
	}
	return FragmentFilterPredicate{Or: children}
}

func simplifyFragmentFilterPredicate(predicate FragmentFilterPredicate) FragmentFilterPredicate {
	if predicate.ancestor != nil || predicate.Condition != nil || predicate.isZero() {
		return predicate
	}
	if len(predicate.And) > 0 {
		return AndFragmentFilterPredicates(predicate.And...)
	}
	return OrFragmentFilterPredicates(predicate.Or...)
}

func (predicate FragmentFilterPredicate) globalBooleanValue() (bool, bool) {
	if predicate.Condition == nil || predicate.Condition.Boolean == nil || !predicate.global || predicate.ancestor != nil {
		return false, false
	}
	return *predicate.Condition.Boolean, true
}

func (predicate FragmentFilterPredicate) isZero() bool {
	return predicate.Condition == nil && len(predicate.And) == 0 && len(predicate.Or) == 0
}

// liftSecurityFragmentPredicate returns an evaluation copy in which every
// policy leaf is widened by grant. Predicates are monotone AND/OR trees, so
// widening each policy leaf equals widening the policy part as a whole while
// caller-requested leaves keep restricting granted rows.
func liftSecurityFragmentPredicate(predicate FragmentFilterPredicate, grant exp.Expression) FragmentFilterPredicate {
	lifted := predicate
	if predicate.Condition != nil {
		if !predicate.caller {
			lifted.reBACGrant = grant
		}
		return lifted
	}
	lifted.And = liftSecurityFragmentPredicates(predicate.And, grant)
	lifted.Or = liftSecurityFragmentPredicates(predicate.Or, grant)
	return lifted
}

func liftSecurityFragmentPredicates(predicates []FragmentFilterPredicate, grant exp.Expression) []FragmentFilterPredicate {
	if predicates == nil {
		return nil
	}
	lifted := make([]FragmentFilterPredicate, len(predicates))
	for index, predicate := range predicates {
		lifted[index] = liftSecurityFragmentPredicate(predicate, grant)
	}
	return lifted
}
