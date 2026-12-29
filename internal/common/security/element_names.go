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

package auth

import (
	"context"
	"regexp"
	"strings"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
)

// ReadDependsOnElementNames reports whether the READ access of the caller to the
// elements of the Submodel depends on their names. Stored content that a write
// gives another path could then leave a rule that hides it, or get one that
// grants it.
func ReadDependsOnElementNames(ctx context.Context, submodelID string) bool {
	session := AuthorizationSessionFromContext(ctx)
	return session != nil && session.model != nil && session.accessDependsOnElementNames(submodelID, grammar.RightsEnumREAD)
}

// CanRenameSubmodelElements reports whether the caller keeps the same access when
// an element of the Submodel gets another idShort. Otherwise a rename could move
// an element out of a rule that hides it, or into one that grants access.
// The write check on the old and the new state covers only the current route, so
// UPDATE is included for the other routes of the element.
func CanRenameSubmodelElements(ctx context.Context, submodelID string) bool {
	session := AuthorizationSessionFromContext(ctx)
	if session == nil || session.model == nil {
		return true
	}
	for _, right := range []grammar.RightsEnum{
		grammar.RightsEnumREAD, grammar.RightsEnumVIEW, grammar.RightsEnumCREATE,
		grammar.RightsEnumUPDATE, grammar.RightsEnumDELETE, grammar.RightsEnumEXECUTE,
	} {
		if session.accessDependsOnElementNames(submodelID, right) {
			return false
		}
	}
	return true
}

func (s *AuthorizationSession) accessDependsOnElementNames(submodelID string, right grammar.RightsEnum) bool {
	dependsOnNames := false
	for _, rule := range s.model.rules {
		if rule.acl.ACCESS == grammar.ACLACCESSDISABLED || rule.lexpr == nil ||
			!ruleAllowsRight(rule.acl.RIGHTS, right) || !attributesSatisfiedAll(rule.attrs, s.claims) {
			continue
		}
		conditions, fragments, applicable := s.remainingRuleConditions(rule, right)
		if !applicable {
			continue
		}
		if len(conditions) == 0 && len(fragments) == 0 && grantsAllElements(rule, submodelID) {
			return false
		}
		dependsOnNames = dependsOnNames || ruleNamesElement(rule, submodelID, conditions, fragments)
	}
	return dependsOnNames
}

// remainingRuleConditions returns the conditions of rule that still depend on
// stored data or on the time after the claims are applied, and the fragments
// that it hides. FILTERs do not limit CREATE and UPDATE.
func (s *AuthorizationSession) remainingRuleConditions(rule materializedRule, right grammar.RightsEnum) ([]grammar.LogicalExpression, []grammar.FragmentStringPattern, bool) {
	var conditions []grammar.LogicalExpression
	formula, decision := s.simplifyExceptTime(*rule.lexpr)
	switch decision {
	case grammar.SimplifyFalse, grammar.SimplifyIndeterminate:
		return nil, nil, false
	case grammar.SimplifyTrue:
	default:
		conditions = append(conditions, formula)
	}
	if right == grammar.RightsEnumCREATE || right == grammar.RightsEnumUPDATE {
		return conditions, nil, true
	}
	var fragments []grammar.FragmentStringPattern
	for _, filter := range rule.filterList {
		if filter.FRAGMENT == nil || filter.CONDITION == nil {
			continue
		}
		condition, filterDecision := s.simplifyExceptTime(*filter.CONDITION)
		if filterDecision == grammar.SimplifyTrue {
			continue
		}
		conditions = append(conditions, condition)
		fragments = append(fragments, *filter.FRAGMENT)
	}
	return conditions, fragments, true
}

// simplifyExceptTime applies the claims to condition. A condition that uses the
// current time stays undecided, because its result changes later.
func (s *AuthorizationSession) simplifyExceptTime(condition grammar.LogicalExpression) (grammar.LogicalExpression, grammar.SimplifyDecision) {
	usesTime := false
	simplified, decision := condition.SimplifyForBackendFilterWithOptions(func(attribute grammar.AttributeValue) any {
		if values, ok := asStringMap(attribute); ok {
			switch values["GLOBAL"] {
			case "UTCNOW", "LOCALNOW", "CLIENTNOW":
				usesTime = true
			}
		}
		return resolveAttributeValue(attribute, s.claims, s.globals)
	}, s.options)
	if usesTime {
		return condition, grammar.SimplifyUndecided
	}
	return simplified, decision
}

// grantsAllElements reports whether an object of rule covers every operation on
// every element of the Submodel, whatever its name is.
func grantsAllElements(rule materializedRule, submodelID string) bool {
	elementsPath := "/submodels/" + common.EncodeString(submodelID) + "/submodel-elements/"
	for _, object := range rule.objs {
		if object.Kind == grammar.Identifiable && object.Identifiable != nil && object.Identifiable.Scope == "$sm" &&
			(object.Identifiable.ID.IsAll || object.Identifiable.ID.ID == submodelID) {
			return true
		}
		if object.Kind == grammar.Route && object.Route != nil {
			prefix, rest, hasWildcard := strings.Cut("/"+strings.TrimPrefix(object.Route.Route, "/"), "*")
			if hasWildcard && strings.Trim(rest, "*") == "" && strings.HasPrefix(elementsPath, prefix) {
				return true
			}
		}
	}
	return false
}

func ruleNamesElement(rule materializedRule, submodelID string, conditions []grammar.LogicalExpression, fragments []grammar.FragmentStringPattern) bool {
	for _, object := range rule.objs {
		if objectNamesElement(object, submodelID) {
			return true
		}
	}
	for _, fragment := range fragments {
		if hasElementPath(string(fragment)) {
			return true
		}
	}
	for _, condition := range conditions {
		if _, found := grammar.FindLogicalExpressionField(condition, func(field grammar.ModelStringPattern) bool {
			return hasElementPath(string(field)) || strings.HasPrefix(string(field), "$sme#idShort")
		}); found {
			return true
		}
	}
	return false
}

func objectNamesElement(object grammar.ObjectItem, submodelID string) bool {
	switch {
	case object.Kind == grammar.Route && object.Route != nil:
		return routeNamesElement(object.Route.Route)
	case object.Kind == grammar.Referable && object.Referable != nil:
		return object.Referable.Scope == "$sme" && (object.Referable.ID.IsAll || object.Referable.ID.ID == submodelID)
	case object.Kind == grammar.Fragment && object.Fragment != nil:
		return object.Fragment.Scope == "$sme" && (object.Fragment.ID.IsAll || object.Fragment.ID.ID == submodelID)
	default:
		return false
	}
}

// nameIndependentRoute lists the routes with wildcards that match an element
// under any name. "*" also matches parts of a segment and separators.
var nameIndependentRoute = regexp.MustCompile(`^(` +
	`/[^*]*\*+` + // checked for an element name by routeNamesElement
	`|(/shells/(\*+|[^/*]+))?/submodels/(\*+|[^/*]+)/submodel-elements/\*+(/[^*]+)?` +
	`|(/shells/(\*+|[^/*]+))?/submodels/(\*+|[^/*]+)(/submodel-elements)?/(\*+|\$[a-z]+)` +
	`|/shells/(\*+|[^/*]+)/submodels/(\*+|[^/*]+)` +
	`)$`)

// routeNamesElement reports whether a ROUTE can match an element because of its
// name. A route with a wildcard counts as such unless its form is known.
func routeNamesElement(route string) bool {
	route = "/" + strings.Trim(route, "/")
	prefix, _, hasWildcard := strings.Cut(route, "*")
	if _, element, found := strings.Cut(prefix, "/submodel-elements/"); found && element != "" && !strings.HasPrefix(element, "$") {
		return true
	}
	if !hasWildcard || nameIndependentRoute.MatchString(route) {
		return false
	}
	resource, _, isComplete := strings.Cut(strings.TrimPrefix(prefix, "/"), "/")
	return !isComplete || resource == "submodels" || resource == "shells"
}

func hasElementPath(field string) bool {
	return strings.HasPrefix(field, "$sme.")
}
