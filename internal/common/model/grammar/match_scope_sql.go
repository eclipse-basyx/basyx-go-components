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

const (
	// matchScopeAliasPrefix names the derived table that exposes the list item
	// row of a $match scope to the conditions evaluated inside it.
	matchScopeAliasPrefix = "match_scope_"
	// matchScopeGroupKeyAlias is the projected group key of a scope row.
	matchScopeGroupKeyAlias = "authorization_group_key"
	// smeSubmodelIDColumn and smeIDShortPathColumn are the submodel element
	// columns that correlate a descendant with its list item. A scope row
	// exposes its own values under the same names.
	smeSubmodelIDColumn  = "submodel_id"
	smeIDShortPathColumn = "idshort_path"
	smeListWildcard      = "[]"
)

// matchPathGroup holds the terms of a logical $match that read the same SME
// idShort path. path is empty for terms that read no SME element, such as
// $sm fields or constants.
type matchPathGroup struct {
	path         string
	bindingAlias string
	terms        []resolvedSQLPredicate
}

// matchScope is a list item shared by at least two SME paths of a logical
// $match. path is an idShort path prefix ending in a list wildcard; the root
// scope has an empty path and stands for the evaluated resource itself.
type matchScope struct {
	path         string
	bindingAlias string
	members      []matchScopeMember
}

// matchScopeMember is either a path group or a nested scope.
type matchScopeMember struct {
	group *matchPathGroup
	scope *matchScope
}

// matchScopeRef names the rendered row of an enclosing scope.
type matchScopeRef struct {
	alias string
	path  string
}

// matchScopeRenderer renders a scope tree into correlated EXISTS subqueries.
type matchScopeRenderer struct {
	collector *ResolvedFieldPathCollector
	aliases   int
}

// evaluateLogicalMatch renders a logical $match.
//
// When all terms read at most one SME idShort path, or the collector does not
// render SME fields through EXISTS, the terms are evaluated on one shared row
// exactly as before. Otherwise terms are grouped by their SME path. Paths that
// share a list wildcard prefix are evaluated inside one item of that list: a
// scope EXISTS selects the item row and every path group becomes its own
// EXISTS over the item's descendants. Groups without a shared wildcard and
// terms without an SME path only share the evaluated resource.
func evaluateLogicalMatch(match []MatchExpression, collector *ResolvedFieldPathCollector) (exp.Expression, []ResolvedFieldPath, error) {
	predicate, err := evaluateMatchExpressions(match, collector)
	if err != nil {
		return nil, nil, err
	}
	if !collector.rendersMatchScopes(predicate.fields) {
		return predicate.apply(collector)
	}
	terms, err := flattenMatchTerms(match, collector)
	if err != nil {
		return nil, nil, err
	}
	groups, grouped := groupMatchTermsBySMEPath(terms)
	if !grouped {
		return predicate.apply(collector)
	}
	root := &matchScope{}
	populateMatchScope(root, groups)
	renderer := matchScopeRenderer{collector: collector}
	expression, err := renderer.renderMembers(root, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("GRAMMAR-SQLMATCH-RENDERSCOPE: %w", err)
	}
	return expression, predicate.fields, nil
}

// rendersMatchScopes reports whether a $match over fields reads several SME
// paths through correlated EXISTS subqueries. Row-local collectors, fragment
// collectors and inline evaluation keep their single-row semantics.
func (c *ResolvedFieldPathCollector) rendersMatchScopes(fields []ResolvedFieldPath) bool {
	if c == nil || c.matchFragment != nil || c.smeRowAlias != "" {
		return false
	}
	if len(resolvedSMEIDShortPaths(fields)) < 2 {
		return false
	}
	return !c.canEvaluateInline(fields) && resolvedNeedsCTE(fields)
}

// flattenMatchTerms evaluates the terms of a $match, replacing each nested
// $match by its own terms.
func flattenMatchTerms(match []MatchExpression, collector *ResolvedFieldPathCollector) ([]resolvedSQLPredicate, error) {
	terms := make([]resolvedSQLPredicate, 0, len(match))
	for i, m := range match {
		if isNestedMatchExpression(m) {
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

// isNestedMatchExpression reports whether evaluateMatchExpressionSQL renders
// me as a nested $match.
func isNestedMatchExpression(me MatchExpression) bool {
	if len(me.Match) == 0 || me.Indeterminate || me.Boolean != nil {
		return false
	}
	return len(me.Eq)+len(me.Ne)+len(me.Gt)+len(me.Ge)+len(me.Lt)+len(me.Le) == 0 &&
		len(me.Contains)+len(me.StartsWith)+len(me.EndsWith)+len(me.Regex) == 0
}

// groupMatchTermsBySMEPath groups terms by the SME idShort path they read, in
// the order of first appearance. It reports false when a term reads more
// than one path, which the scope tree cannot place.
func groupMatchTermsBySMEPath(terms []resolvedSQLPredicate) ([]*matchPathGroup, bool) {
	groups := make([]*matchPathGroup, 0, len(terms))
	byPath := make(map[string]*matchPathGroup, len(terms))
	for _, term := range terms {
		path, bindingAlias, ok := matchTermSMEPath(term)
		if !ok {
			return nil, false
		}
		group, exists := byPath[path]
		if !exists {
			group = &matchPathGroup{path: path, bindingAlias: bindingAlias}
			byPath[path] = group
			groups = append(groups, group)
		}
		group.terms = append(group.terms, term)
	}
	return groups, true
}

// matchTermSMEPath returns the SME idShort path a term reads and the alias of
// its binding column, or an empty path for a term that reads no SME path.
func matchTermSMEPath(term resolvedSQLPredicate) (path string, bindingAlias string, ok bool) {
	for _, field := range term.fields {
		for _, binding := range field.ArrayBindings {
			if !strings.HasSuffix(binding.Alias, "."+smeIDShortPathColumn) || binding.Index.stringValue == nil {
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

// populateMatchScope places groups below scope. Groups whose next list
// wildcard prefix after the scope path is shared with another group form a
// nested scope; all other groups are evaluated directly in scope.
func populateMatchScope(scope *matchScope, groups []*matchPathGroup) {
	buckets := make([][]*matchPathGroup, 0, len(groups))
	bucketByPrefix := make(map[string]int, len(groups))
	for _, group := range groups {
		prefix := nextListWildcardPrefix(group.path, len(scope.path))
		index, exists := bucketByPrefix[prefix]
		if prefix == "" || !exists {
			index = len(buckets)
			buckets = append(buckets, nil)
			if prefix != "" {
				bucketByPrefix[prefix] = index
			}
		}
		buckets[index] = append(buckets[index], group)
	}
	for _, bucket := range buckets {
		if len(bucket) == 1 {
			scope.members = append(scope.members, matchScopeMember{group: bucket[0]})
			continue
		}
		child := &matchScope{path: longestSharedListWildcardPrefix(bucket), bindingAlias: bucket[0].bindingAlias}
		populateMatchScope(child, bucket)
		scope.members = append(scope.members, matchScopeMember{scope: child})
	}
}

// nextListWildcardPrefix returns the prefix of path that ends with the first
// list wildcard at or after start, or "" if there is none.
func nextListWildcardPrefix(path string, start int) string {
	if path == "" || start >= len(path) {
		return ""
	}
	index := strings.Index(path[start:], smeListWildcard)
	if index < 0 {
		return ""
	}
	return path[:start+index+len(smeListWildcard)]
}

// longestSharedListWildcardPrefix returns the longest prefix ending in a list
// wildcard that contains the paths of all groups.
func longestSharedListWildcardPrefix(groups []*matchPathGroup) string {
	first := groups[0].path
	shared := ""
	for end := len(nextListWildcardPrefix(first, 0)); end > 0; end = len(nextListWildcardPrefix(first, end)) {
		if !allSMEPathsWithin(groups, first[:end]) {
			break
		}
		shared = first[:end]
	}
	return shared
}

// allSMEPathsWithin reports whether every group path is prefix or one of its
// descendants.
func allSMEPathsWithin(groups []*matchPathGroup, prefix string) bool {
	for _, group := range groups {
		if !smePathWithin(group.path, prefix) {
			return false
		}
	}
	return true
}

// smePathWithin reports whether path is prefix or a descendant of it.
func smePathWithin(path string, prefix string) bool {
	if !strings.HasPrefix(path, prefix) {
		return false
	}
	rest := path[len(prefix):]
	return rest == "" || rest[0] == '.' || rest[0] == '['
}

// mayBeUnknown reports whether any term below the scope can be SQL NULL.
func (s *matchScope) mayBeUnknown() bool {
	for _, member := range s.members {
		if member.scope != nil && member.scope.mayBeUnknown() {
			return true
		}
		if member.group != nil && member.group.predicate().mayBeUnknown {
			return true
		}
	}
	return false
}

// predicate combines the terms of a group into one predicate.
func (g *matchPathGroup) predicate() resolvedSQLPredicate {
	var predicate resolvedSQLPredicate
	expressions := make([]exp.Expression, 0, len(g.terms))
	for _, term := range g.terms {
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

// renderMembers renders the members of scope and combines them with AND.
// parent is nil for the root scope.
func (r *matchScopeRenderer) renderMembers(scope *matchScope, parent *matchScopeRef) (exp.Expression, error) {
	conditions := make([]exp.Expression, 0, len(scope.members))
	for _, member := range scope.members {
		condition, err := r.renderMember(member, parent)
		if err != nil {
			return nil, err
		}
		conditions = append(conditions, condition)
	}
	return goqu.And(conditions...), nil
}

func (r *matchScopeRenderer) renderMember(member matchScopeMember, parent *matchScopeRef) (exp.Expression, error) {
	if member.scope != nil {
		return r.renderScope(member.scope, parent)
	}
	if parent == nil {
		expression, _, err := member.group.predicate().apply(r.collector)
		return expression, err
	}
	return r.renderScopedGroup(member.group, parent)
}

// renderScopedGroup renders a path group as an EXISTS over the element rows
// that are the scope row itself or one of its descendants.
func (r *matchScopeRenderer) renderScopedGroup(group *matchPathGroup, parent *matchScopeRef) (exp.Expression, error) {
	predicate := group.predicate()
	expression := predicate.expression
	if witness := visibilityWitnessForResolved(predicate.fields); witness != nil {
		expression = goqu.And(witness, expression)
	}
	correlation, err := scopedGroupCorrelation(group, parent)
	if err != nil {
		return nil, err
	}
	match, err := buildInlineExistsExpression(predicate.fields, goqu.And(correlation, expression), r.collector)
	if err != nil || !r.preserveUnknown(predicate.mayBeUnknown) {
		return match, err
	}
	unknown, err := buildInlineExistsExpression(predicate.fields, goqu.And(correlation, goqu.L("(?) IS NULL", expression)), r.collector)
	if err != nil {
		return nil, err
	}
	return threeValuedExists(match, unknown), nil
}

// scopedGroupCorrelation binds the element row of group to the scope row:
// a group on the scope path reads the scope row itself, any other group one
// of its descendants.
func scopedGroupCorrelation(group *matchPathGroup, parent *matchScopeRef) (exp.Expression, error) {
	element, ok := leadingAlias(group.bindingAlias)
	if !ok {
		return nil, fmt.Errorf("GRAMMAR-SQLMATCH-GROUPALIAS: cannot extract alias from binding alias %q", group.bindingAlias)
	}
	if group.path != parent.path {
		return buildSMEDescendantCorrelation(element, parent.alias), nil
	}
	return goqu.And(
		goqu.I(element+"."+smeSubmodelIDColumn).Eq(goqu.I(parent.alias+"."+smeSubmodelIDColumn)),
		goqu.I(element+"."+smeIDShortPathColumn).Eq(goqu.I(parent.alias+"."+smeIDShortPathColumn)),
	), nil
}

// renderScope renders a scope as an EXISTS over the list item rows of its
// path whose members all hold. Under preserved unknown conditions the result
// is TRUE if some item satisfies all members, NULL if no item does but some
// item has an unknown member and no false one, and FALSE otherwise.
func (r *matchScopeRenderer) renderScope(scope *matchScope, parent *matchScopeRef) (exp.Expression, error) {
	r.aliases++
	ref := &matchScopeRef{alias: fmt.Sprintf("%s%d", matchScopeAliasPrefix, r.aliases), path: scope.path}
	body, err := r.renderMembers(scope, ref)
	if err != nil {
		return nil, err
	}
	match, err := r.scopeItemExists(scope, parent, ref, body)
	if err != nil || !r.preserveUnknown(scope.mayBeUnknown()) {
		return match, err
	}
	unknown, err := r.scopeItemExists(scope, parent, ref, goqu.L("(?) IS NULL", body))
	if err != nil {
		return nil, err
	}
	return threeValuedExists(match, unknown), nil
}

// scopeItemExists renders EXISTS over the list item rows of scope for which
// condition holds. The item row is selected in a derived table that exposes
// its group key, submodel id and idShort path under ref.alias, so conditions
// can correlate with it while reusing the element alias of the join plan.
func (r *matchScopeRenderer) scopeItemExists(scope *matchScope, parent *matchScopeRef, ref *matchScopeRef, condition exp.Expression) (exp.Expression, error) {
	element, ok := leadingAlias(scope.bindingAlias)
	if !ok {
		return nil, fmt.Errorf("GRAMMAR-SQLMATCH-SCOPEALIAS: cannot extract alias from binding alias %q", scope.bindingAlias)
	}
	resolved := []ResolvedFieldPath{wrapBindingsAsResolvedPath([]ArrayIndexBinding{{Alias: scope.bindingAlias, Index: NewArrayIndexString(scope.path)}})}
	cfg := r.collector.effectiveJoinConfig()
	plan, err := buildJoinPlanForResolvedWithConfig(resolved, cfg)
	if err != nil {
		return nil, fmt.Errorf("GRAMMAR-SQLMATCH-SCOPEPLAN: %w", err)
	}
	ds, err := buildExistsJoinDataset(plan)
	if err != nil {
		return nil, fmt.Errorf("GRAMMAR-SQLMATCH-SCOPEJOIN: %w", err)
	}
	groupKey, err := cfg.GroupKeyForBase(plan.BaseAlias)
	if err != nil {
		return nil, fmt.Errorf("GRAMMAR-SQLMATCH-SCOPEGROUPKEY: %w", err)
	}
	if cfg.RootJoinKey == nil {
		return nil, fmt.Errorf("GRAMMAR-SQLMATCH-SCOPEROOTKEY: missing root join key for EXISTS")
	}
	items := ds.Select(
		groupKey.As(matchScopeGroupKeyAlias),
		goqu.I(element+"."+smeSubmodelIDColumn).As(smeSubmodelIDColumn),
		goqu.I(element+"."+smeIDShortPathColumn).As(smeIDShortPathColumn),
	).Where(andBindingsForResolvedFieldPaths(resolved, nil))
	conditions := []exp.Expression{goqu.I(ref.alias + "." + matchScopeGroupKeyAlias).Eq(cfg.RootJoinKey())}
	if parent != nil {
		conditions = append(conditions, buildSMEDescendantCorrelation(ref.alias, parent.alias))
	}
	conditions = append(conditions, condition)
	return goqu.Exists(
		goqu.Dialect("postgres").
			From(items.As(ref.alias)).
			Select(goqu.L("1")).
			Where(goqu.And(conditions...)),
	), nil
}

func (r *matchScopeRenderer) preserveUnknown(mayBeUnknown bool) bool {
	return mayBeUnknown && r.collector != nil && r.collector.preserveUnknownConditions
}

// threeValuedExists combines an EXISTS for a matching row and an EXISTS for a
// row with an unknown result into TRUE, NULL or FALSE.
func threeValuedExists(match exp.Expression, unknown exp.Expression) exp.Expression {
	return goqu.Case().
		When(match, goqu.L("TRUE")).
		When(unknown, goqu.L("NULL::boolean")).
		Else(goqu.L("FALSE"))
}
