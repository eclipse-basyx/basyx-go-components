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
	"fmt"
	"strings"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
)

const smeListWildcard = "[]"

var matchPathPattern = strings.NewReplacer("!", "!!", "%", "!%", "_", "!_", smeListWildcard, "[%]")

// matchPathGroup holds the terms of a logical $match that read the same SME
// idShort path. path is empty for terms that read no SME element, such as
// $sm fields or constants.
type matchPathGroup struct {
	path         string
	bindingAlias string
	terms        []resolvedSQLPredicate
	mayBeUnknown bool
}

// All wildcards at the same depth must name one list (Part 2, Match of
// Elements in Lists). Each level can therefore have at most one nested list.
type matchScope struct {
	path         string
	groups       []*matchPathGroup
	nested       *matchScope
	mayBeUnknown bool
}

// matchScopeRef names the rendered row of an enclosing scope.
type matchScopeRef struct {
	alias string
	path  string
}

// matchScopeRenderer binds each list level to its own item row.
type matchScopeRenderer struct {
	collector      *ResolvedFieldPathCollector
	aliases        int
	visibilityOnly bool
}

// evaluateLogicalMatch resolves each operand once. A single element still uses
// the original shared row, including its language or reference key bindings.
func evaluateLogicalMatch(match []MatchExpression, collector *ResolvedFieldPathCollector) (exp.Expression, []ResolvedFieldPath, error) {
	terms, err := flattenMatchTerms(match, collector)
	if err != nil {
		return nil, nil, err
	}
	predicate := combineMatchTerms(terms)
	if !collector.rendersMatchScopes(predicate.fields) {
		return predicate.apply(collector)
	}
	groups, context, grouped := groupMatchTermsBySMEPath(terms)
	if !grouped {
		return predicate.apply(collector)
	}
	root, err := newMatchScope(groups)
	if err != nil {
		return nil, nil, err
	}
	expression, err := renderMatchRoot(root, context, collector, false)
	if err != nil {
		return nil, nil, fmt.Errorf("GRAMMAR-SQLMATCH-RENDERSCOPE: %w", err)
	}
	if visibilityWitnessForResolved(predicate.fields) == nil {
		return expression, predicate.fields, nil
	}

	// A surrounding $not needs proof that the fields are visible together.
	// Returning their flat bindings would require one row to have both paths.
	visible, err := renderMatchRoot(root, context, collector, true)
	if err != nil {
		return nil, nil, fmt.Errorf("GRAMMAR-SQLMATCH-VISIBILITY: %w", err)
	}
	return expression, []ResolvedFieldPath{{visibilityWitness: visible}}, nil
}

// In shell queries one referenced Submodel must satisfy both the $sm terms
// and every list predicate. The existing AAS join plan binds that Submodel.
func renderMatchRoot(root *matchScope, context *matchPathGroup, collector *ResolvedFieldPathCollector, visibilityOnly bool) (exp.Expression, error) {
	r := matchScopeRenderer{collector: collector, visibilityOnly: visibilityOnly}
	if collector.root == CollectorRootAAS {
		sm, err := NewResolvedFieldPathCollectorForRoot(CollectorRootSM)
		if err != nil {
			return nil, err
		}
		sm.preserveUnknownConditions = collector.preserveUnknownConditions
		r.collector = sm
	}
	body, err := r.renderScope(root, nil)
	if err != nil {
		return nil, err
	}
	if context == nil && collector.root != CollectorRootAAS {
		return body, nil
	}
	var outer resolvedSQLPredicate
	if context != nil {
		outer = r.groupPredicate(context)
	}
	if collector.root == CollectorRootAAS {
		outer.fields = append(outer.fields, ResolvedFieldPath{Column: "submodel.id"})
		outer.mayBeUnknown = outer.mayBeUnknown || root.mayBeUnknown
		if context == nil {
			outer.expression = body
		} else {
			outer.expression = goqu.And(outer.expression, body)
		}
		expression, _, err := outer.apply(collector)
		return expression, err
	}
	condition, _, err := outer.apply(collector)
	if err != nil {
		return nil, err
	}
	return goqu.And(condition, body), nil
}

// rendersMatchScopes reports whether a $match over fields reads several SME
// paths through correlated EXISTS subqueries. Row-local collectors, fragment
// collectors and inline evaluation keep their single-row semantics.
func (c *ResolvedFieldPathCollector) rendersMatchScopes(fields []ResolvedFieldPath) bool {
	if c == nil || c.matchFragment != nil || c.smeRowAlias != "" {
		return false
	}
	switch c.root {
	case CollectorRootAAS, CollectorRootSM, CollectorRootSME:
		return len(resolvedSMEIDShortPaths(fields)) > 1 && !c.canEvaluateInline(fields)
	default:
		return false
	}
}

// flattenMatchTerms evaluates the terms of a $match, replacing each nested
// $match by its own terms.
func flattenMatchTerms(match []MatchExpression, collector *ResolvedFieldPathCollector) ([]resolvedSQLPredicate, error) {
	terms := make([]resolvedSQLPredicate, 0, len(match))
	for i, m := range match {
		if len(m.Match) > 0 && !m.Indeterminate && m.Boolean == nil {
			nested, err := flattenMatchTerms(m.Match, collector)
			if err != nil {
				return nil, err
			}
			terms = append(terms, nested...)
			continue
		}
		term, err := evaluateMatchExpressionSQL(m, collector)
		if err != nil {
			return nil, fmt.Errorf("GRAMMAR-SQLMATCH-FLATTENTERM: error evaluating match expression at index %d: %w", i, err)
		}
		terms = append(terms, term)
	}
	return terms, nil
}

// groupMatchTermsBySMEPath groups terms by the SME idShort path they read, in
// the order of first appearance. It reports false when a term reads more
// than one path, which the scope tree cannot place.
func groupMatchTermsBySMEPath(terms []resolvedSQLPredicate) ([]*matchPathGroup, *matchPathGroup, bool) {
	groups := make([]*matchPathGroup, 0, len(terms))
	byPath := make(map[string]*matchPathGroup, len(terms))
	for _, term := range terms {
		path, bindingAlias, ok := matchTermSMEPath(term)
		if !ok {
			return nil, nil, false
		}
		group, exists := byPath[path]
		if !exists {
			group = &matchPathGroup{path: path, bindingAlias: bindingAlias}
			byPath[path] = group
			if path != "" {
				groups = append(groups, group)
			}
		}
		group.terms = append(group.terms, term)
		group.mayBeUnknown = group.mayBeUnknown || term.mayBeUnknown
	}
	return groups, byPath[""], len(groups) > 1
}

// matchTermSMEPath returns the SME idShort path a term reads and the alias of
// its binding column, or an empty path for a term that reads no SME path.
func matchTermSMEPath(term resolvedSQLPredicate) (path string, bindingAlias string, ok bool) {
	for _, field := range term.fields {
		for _, binding := range field.ArrayBindings {
			if !strings.HasSuffix(binding.Alias, ".idshort_path") || binding.Index.stringValue == nil {
				continue
			}
			value := *binding.Index.stringValue
			if bindingAlias != "" && (value != path || binding.Alias != bindingAlias) {
				return "", "", false
			}
			path, bindingAlias = value, binding.Alias
		}
	}
	return path, bindingAlias, true
}

// newMatchScope starts at the deepest wildcard shared by all groups.
// A single deeper path needs no additional scope because it already reads
// one element row within the current item.
func newMatchScope(groups []*matchPathGroup) (*matchScope, error) {
	scope := &matchScope{}
	for _, group := range groups {
		end := strings.LastIndex(group.path, smeListWildcard)
		if end < 0 {
			return nil, incompatibleMatchPaths{}
		}
		prefix := group.path[:end+len(smeListWildcard)]
		if scope.path == "" || len(prefix) < len(scope.path) {
			scope.path = prefix
		}
		scope.mayBeUnknown = scope.mayBeUnknown || group.mayBeUnknown
	}
	var deeper []*matchPathGroup
	for _, group := range groups {
		suffix, ok := strings.CutPrefix(group.path, scope.path)
		if !ok {
			return nil, incompatibleMatchPaths{}
		}
		if strings.Contains(suffix, smeListWildcard) {
			deeper = append(deeper, group)
		} else {
			scope.groups = append(scope.groups, group)
		}
	}
	if len(deeper) < 2 {
		scope.groups = append(scope.groups, deeper...)
		return scope, nil
	}
	nested, err := newMatchScope(deeper)
	scope.nested = nested
	return scope, err
}

func combineMatchTerms(terms []resolvedSQLPredicate) resolvedSQLPredicate {
	var predicate resolvedSQLPredicate
	expressions := make([]exp.Expression, 0, len(terms))
	for _, term := range terms {
		expressions = append(expressions, term.expression)
		predicate.fields = append(predicate.fields, term.fields...)
		predicate.mayBeUnknown = predicate.mayBeUnknown || term.mayBeUnknown
	}
	predicate.expression = goqu.And(expressions...)
	if len(expressions) == 1 {
		predicate.expression = expressions[0]
	}
	return predicate
}

func (r *matchScopeRenderer) groupPredicate(group *matchPathGroup) resolvedSQLPredicate {
	predicate := combineMatchTerms(group.terms)
	if r.visibilityOnly {
		predicate.expression = goqu.L("TRUE")
		predicate.mayBeUnknown = false
	}
	return predicate
}

func (r *matchScopeRenderer) renderMembers(scope *matchScope, parent *matchScopeRef) (exp.Expression, error) {
	// Give the planner one child path it can filter before looking up
	// siblings. Pick it by path so swapping comparisons keeps the same plan.
	var firstPath string
	for _, group := range scope.groups {
		if firstPath == "" || group.path < firstPath {
			firstPath = group.path
		}
	}
	conditions := make([]exp.Expression, 0, len(scope.groups)+1)
	for _, group := range scope.groups {
		expr, err := r.renderScopedGroup(group, parent, len(scope.groups) > 1 && group.path == firstPath)
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, expr)
	}
	if scope.nested != nil {
		nested, err := r.renderScope(scope.nested, parent)
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, nested)
	}
	return goqu.And(conditions...), nil
}

// renderScopedGroup renders a path group as an EXISTS over the element rows
// that are the scope row itself or one of its descendants.
func (r *matchScopeRenderer) renderScopedGroup(group *matchPathGroup, parent *matchScopeRef, prefilter bool) (exp.Expression, error) {
	predicate := r.groupPredicate(group)
	expression := predicate.expression
	if witness := visibilityWitnessForResolved(predicate.fields); witness != nil {
		expression = goqu.And(witness, expression)
	}
	unknown := r.preserveUnknown(predicate.mayBeUnknown)
	suffix := strings.TrimPrefix(group.path, parent.path)
	if strings.Contains(suffix, smeListWildcard) {
		element, ok := leadingAlias(group.bindingAlias)
		if !ok {
			return nil, fmt.Errorf("GRAMMAR-SQLMATCH-GROUPALIAS: cannot extract alias from binding alias %q", group.bindingAlias)
		}
		descendant := buildSMEDescendantCorrelation(element, parent.alias)
		return resolvedPredicateExists(predicate.fields, goqu.And(descendant, expression), r.collector, unknown)
	}

	// The item already belongs to the outer Submodel. Correlate only to
	// that item so PostgreSQL can probe (submodel_id, idshort_path) and
	// stop at the page limit instead of hashing every child in the table.
	cfg := r.collector.effectiveJoinConfig()
	setJoinPlanRootKey(&cfg, parent.alias, "submodel_id")
	collector := NewResolvedFieldPathCollectorWithConfig(&cfg)
	var target exp.Expression = goqu.I(parent.alias + ".idshort_path")
	if suffix != "" {
		target = goqu.L("(? || ?)", target, suffix)
	}
	// Exact equality replaces the leading SME path pattern. Preserve any
	// subsequent attribute bindings and the original terms for visibility.
	for i, field := range predicate.fields {
		if bindings := field.ArrayBindings; len(bindings) > 0 && bindings[0].Alias == group.bindingAlias {
			predicate.fields[i].ArrayBindings = bindings[1:]
		}
	}
	path := goqu.I(group.bindingAlias)
	if prefilter && suffix != "" {
		// The static pattern can discard unrelated paths even on a miss.
		// The equality below still enforces the exact item and suffix.
		expression = goqu.And(expression, goqu.L("? LIKE ? ESCAPE '!'", path, matchPathPattern.Replace(group.path)))
	}
	return resolvedPredicateExists(predicate.fields, goqu.And(path.Eq(target), expression), collector, unknown)
}

// Each scope scans item rows of its owning Submodel. ANY preserves SQL
// unknown for negated policies without rendering the entire subtree twice.
func (r *matchScopeRenderer) renderScope(scope *matchScope, parent *matchScopeRef) (exp.Expression, error) {
	r.aliases++
	ref := &matchScopeRef{alias: fmt.Sprintf("match_scope_%d", r.aliases), path: scope.path}
	body, err := r.renderMembers(scope, ref)
	if err != nil {
		return nil, err
	}
	cfg := r.collector.effectiveJoinConfig()
	if cfg.RootJoinKey == nil {
		return nil, fmt.Errorf("GRAMMAR-SQLMATCH-SCOPEROOTKEY: missing root join key")
	}
	items := goqu.Dialect("postgres").From(goqu.T("submodel_element").As(ref.alias)).Where(
		goqu.I(ref.alias+".submodel_id").Eq(cfg.RootJoinKey()),
		goqu.L("? ~ ?", goqu.I(ref.alias+".idshort_path"), smeIDShortPathRegex(scope.path)),
	)
	if parent != nil {
		items = items.Where(buildSMEDescendantCorrelation(ref.alias, parent.alias))
	}
	if r.preserveUnknown(scope.mayBeUnknown) {
		return goqu.L("TRUE = ANY ?", items.Select(body)), nil
	}
	return goqu.Exists(items.Select(goqu.L("1")).Where(body)), nil
}

func (r *matchScopeRenderer) preserveUnknown(mayBeUnknown bool) bool {
	return mayBeUnknown && r.collector.preserveUnknownConditions
}
