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
	"encoding/json"
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	"github.com/stretchr/testify/require"
)

func TestRouteNamesElement(t *testing.T) {
	for _, route := range []string{
		"*", "**", "/*", "/submodels", "/submodels/", "/submodels*", "/submodels/*", "/submodels/**", "/submodels/c20", "/submodels/c20/*",
		"/submodels/*/submodel-elements/*", "/submodels/*/submodel-elements/**", "/submodels/c20/submodel-elements", "/submodels/c20/submodel-elements/*",
		"/submodels/c20/submodel-elements/$value", "/submodels/*/submodel-elements/$value", "/submodels/*/submodel-elements/*/attachment",
		"/submodels/*/$metadata", "/shells/*", "/shells/*/submodels/*", "/shells/*/submodels/c20", "/shells/*/submodels/*/submodel-elements/*",
		"/shell-descriptors/*/submodel-descriptors/*", "/concept-descriptions/*",
	} {
		require.False(t, routeNamesElement(route), route)
	}
	for _, route := range []string{
		"/submodels/c20/submodel-elements/Secret", "/submodels/*/submodel-elements/Secret", "/submodels/*/submodel-elements/Secret/attachment",
		"/shells/*/submodels/*/submodel-elements/Secret.Child", "/submodels/c20/submodel-elements/Sec*", "/submodels/c20/submodel-elements/*Public",
		"/submodels/c20/submodel-elements/*Public*", "/submodels/*Public", "/submodels/c20/*Public", "/submodels/*/Public", "*/Public", "*Public",
		"/submodels/*/*/Secret", "/*/*/submodel-elements/Secret", "/submodels/**/Secret", "/submodels/*/attachment", "/shells/*/submodel-refs",
		"/shells/*/submodels", "/sub*/attachment", "/submodels/c20/submodel-elements/*/*Public",
	} {
		require.True(t, routeNamesElement(route), route)
	}
}

func TestGrantsAllElements(t *testing.T) {
	submodelRoute := "/submodels/" + common.EncodeString("urn:sm")
	for route, expected := range map[string]bool{
		"*": true, "**": true, "/*": true, "/submodels/*": true, "/submodels*": true,
		submodelRoute + "/*": true, submodelRoute + "*": true, submodelRoute + "/submodel-elements/*": true,
		"/submodels": false, submodelRoute: false, submodelRoute + "/submodel-elements": false, "/submodels/*/attachment": false,
		"/submodels/other/*": false, "/shells/*": false, submodelRoute + "/submodel-elements/Public*": false, submodelRoute + "/$value": false,
	} {
		rule := materializedRule{objs: []grammar.ObjectItem{{Kind: grammar.Route, Route: &grammar.RouteValue{Route: route}}}}
		require.Equal(t, expected, grantsAllElements(rule, "urn:sm"), route)
	}
}

func TestAccessDependsOnElementNames(t *testing.T) {
	const (
		all    = "/submodels/*"
		named  = "/submodels/*/submodel-elements/Public"
		always = `{"$boolean": true}`
		timed  = `{"$gt": [{"$attribute": {"GLOBAL": "UTCNOW"}}, {"$dateTimeVal": "2000-01-01T00:00:00Z"}]}`
	)
	for name, test := range map[string]struct {
		rules    []materializedRule
		expected bool
	}{
		"all elements":             {[]materializedRule{conditionalReadRule(t, all, always)}, false},
		"named element":            {[]materializedRule{conditionalReadRule(t, named, always)}, true},
		"idShort condition":        {[]materializedRule{conditionalReadRule(t, all, `{"$eq": [{"$field": "$sme#idShort"}, {"$strVal": "Public"}]}`)}, true},
		"element path condition":   {[]materializedRule{conditionalReadRule(t, all, `{"$eq": [{"$field": "$sme.Public#value"}, {"$strVal": "1"}]}`)}, true},
		"Submodel condition":       {[]materializedRule{conditionalReadRule(t, all, `{"$eq": [{"$field": "$sm#idShort"}, {"$strVal": "Public"}]}`)}, false},
		"named and all elements":   {[]materializedRule{conditionalReadRule(t, named, always), conditionalReadRule(t, all, always)}, false},
		"named and all for a time": {[]materializedRule{conditionalReadRule(t, named, always), conditionalReadRule(t, all, timed)}, true},
	} {
		t.Run(name, func(t *testing.T) {
			session := newAuthorizationSession(&AccessModel{rules: test.rules}, Claims{}, nil, grammar.DefaultSimplifyOptions())
			require.Equal(t, test.expected, session.accessDependsOnElementNames("urn:sm", grammar.RightsEnumREAD))
		})
	}
}

func conditionalReadRule(t *testing.T, route string, condition string) materializedRule {
	t.Helper()
	var expression grammar.LogicalExpression
	require.NoError(t, json.Unmarshal([]byte(condition), &expression))
	return materializedRule{
		acl:   grammar.ACL{ACCESS: grammar.ACLACCESSALLOW, RIGHTS: []grammar.RightsEnum{grammar.RightsEnumREAD}},
		attrs: []grammar.AttributeItem{{Kind: grammar.ATTRGLOBAL, Value: "ANONYMOUS"}},
		lexpr: &expression,
		objs:  []grammar.ObjectItem{{Kind: grammar.Route, Route: &grammar.RouteValue{Route: route}}},
	}
}
