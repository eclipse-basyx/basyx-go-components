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
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

func TestNegatedSubmodelFormulaHidesSubmodelFromAASQueryConditions(t *testing.T) {
	provider := testenv.NewPasswordGrantTokenProvider(testKeycloakTokenURL, "basyx-ui", 10*time.Second)
	adminToken, err := provider.GetAccessToken(&testenv.TokenCredentials{User: "admin", Password: "pwd"})
	require.NoError(t, err)
	editorToken, err := provider.GetAccessToken(&testenv.TokenCredentials{User: "userx", Password: "pwd"})
	require.NoError(t, err)
	originalVersion := activePolicyVersionID(t, adminToken)
	t.Cleanup(func() {
		restoredVersion := clonePolicyVersion(t, originalVersion, adminToken)
		validatePolicyVersion(t, restoredVersion, adminToken)
		activatePolicyVersion(t, restoredVersion, adminToken)
	})

	suffix := time.Now().UnixNano()
	hiddenAAS := fmt.Sprintf("urn:test:aas:negated-view-hidden:%d", suffix)
	visibleAAS := fmt.Sprintf("urn:test:aas:negated-view-visible:%d", suffix)
	hiddenSubmodel := fmt.Sprintf("NegatedViewHidden%d", suffix)
	visibleSubmodel := fmt.Sprintf("NegatedViewVisible%d", suffix)
	createStoryAAS(t, hiddenAAS, "NegatedViewHidden", adminToken)
	createStoryAAS(t, visibleAAS, "NegatedViewVisible", adminToken)
	putSubmodelWithElementsUnderAAS(t, hiddenAAS, "urn:test:sm:"+hiddenSubmodel, hiddenSubmodel, adminToken, "Restricted", "Other")
	putSubmodelWithElementsUnderAAS(t, visibleAAS, "urn:test:sm:"+visibleSubmodel, visibleSubmodel, adminToken, "Other")

	queryRule := environmentRouteRule("/query/shells", map[string]bool{"$boolean": true})
	submodelRule := environmentRouteRule("/submodels/*", map[string]any{
		"$not": equalsQueryCondition("$sme#idShort", "Restricted"),
	})
	installEnvironmentRules(t, adminToken, queryRule, submodelRule)

	assertAuthorizedAASQueryIDs(t, editorToken, equalsQueryCondition("$sm#idShort", hiddenSubmodel))
	assertAuthorizedAASQueryIDs(t, editorToken, equalsQueryCondition("$sm#idShort", visibleSubmodel), visibleAAS)
	for _, test := range []struct {
		aasID    string
		expected []string
	}{
		{aasID: hiddenAAS},
		{aasID: visibleAAS, expected: []string{visibleAAS}},
	} {
		assertAuthorizedAASQueryIDs(t, editorToken, map[string]any{"$and": []any{
			equalsQueryCondition("$aas#id", test.aasID),
			equalsQueryCondition("$sme#idShort", "Other"),
		}}, test.expected...)
	}
}

func TestNegatedIndeterminateSubmodelFormulaMatchesDirectRead(t *testing.T) {
	provider := testenv.NewPasswordGrantTokenProvider(testKeycloakTokenURL, "basyx-ui", 10*time.Second)
	adminToken, err := provider.GetAccessToken(&testenv.TokenCredentials{User: "admin", Password: "pwd"})
	require.NoError(t, err)
	editorToken, err := provider.GetAccessToken(&testenv.TokenCredentials{User: "userx", Password: "pwd"})
	require.NoError(t, err)
	originalVersion := activePolicyVersionID(t, adminToken)
	t.Cleanup(func() {
		restoredVersion := clonePolicyVersion(t, originalVersion, adminToken)
		validatePolicyVersion(t, restoredVersion, adminToken)
		activatePolicyVersion(t, restoredVersion, adminToken)
	})

	suffix := time.Now().UnixNano()
	hiddenAAS := fmt.Sprintf("urn:test:aas:indeterminate-view-hidden:%d", suffix)
	visibleAAS := fmt.Sprintf("urn:test:aas:indeterminate-view-visible:%d", suffix)
	hiddenSubmodel := fmt.Sprintf("IndeterminateViewHidden%d", suffix)
	visibleSubmodel := fmt.Sprintf("IndeterminateViewVisible%d", suffix)
	createStoryAAS(t, hiddenAAS, "IndeterminateViewHidden", adminToken)
	createStoryAAS(t, visibleAAS, "IndeterminateViewVisible", adminToken)
	putSubmodelWithPropertiesUnderAAS(t, hiddenAAS, "urn:test:sm:"+hiddenSubmodel, hiddenSubmodel, adminToken, stringProperty{idShort: "Level", value: "high"})
	putSubmodelWithPropertiesUnderAAS(t, visibleAAS, "urn:test:sm:"+visibleSubmodel, visibleSubmodel, adminToken, stringProperty{idShort: "Level", value: "1"})

	queryRule := environmentRouteRule("/query/shells", map[string]bool{"$boolean": true})
	submodelRule := environmentRouteRule("/submodels/*", map[string]any{
		"$not": map[string]any{"$gt": []any{
			map[string]any{"$numCast": map[string]string{"$field": "$sme#value"}},
			map[string]float64{"$numVal": 5},
		}},
	})
	installEnvironmentRules(t, adminToken, queryRule, submodelRule)

	submodelEndpoint := func(id string) string {
		return testBaseURL + "/submodels/" + common.EncodeString("urn:test:sm:"+id)
	}
	assertStatus(t, http.MethodGet, submodelEndpoint(hiddenSubmodel), "", editorToken, http.StatusNotFound)
	assertStatus(t, http.MethodGet, submodelEndpoint(visibleSubmodel), "", editorToken, http.StatusOK)
	assertAuthorizedAASQueryIDs(t, editorToken, equalsQueryCondition("$sm#idShort", hiddenSubmodel))
	assertAuthorizedAASQueryIDs(t, editorToken, equalsQueryCondition("$sm#idShort", visibleSubmodel), visibleAAS)
}

func TestSubmodelScalarViewFormulaRendersForSubmodelElementReadsOfQueryResults(t *testing.T) {
	provider := testenv.NewPasswordGrantTokenProvider(testKeycloakTokenURL, "basyx-ui", 10*time.Second)
	adminToken, err := provider.GetAccessToken(&testenv.TokenCredentials{User: "admin", Password: "pwd"})
	require.NoError(t, err)
	editorToken, err := provider.GetAccessToken(&testenv.TokenCredentials{User: "userx", Password: "pwd"})
	require.NoError(t, err)
	originalVersion := activePolicyVersionID(t, adminToken)
	t.Cleanup(func() {
		restoredVersion := clonePolicyVersion(t, originalVersion, adminToken)
		validatePolicyVersion(t, restoredVersion, adminToken)
		activatePolicyVersion(t, restoredVersion, adminToken)
	})

	suffix := time.Now().UnixNano()
	aasID := fmt.Sprintf("urn:test:aas:parent-scalar-view:%d", suffix)
	allowedSubmodel := fmt.Sprintf("ParentScalarAllowed%d", suffix)
	hiddenSubmodel := fmt.Sprintf("ParentScalarHidden%d", suffix)
	createStoryAAS(t, aasID, "ParentScalarView", adminToken)
	putSubmodelWithElementsUnderAAS(t, aasID, "urn:test:sm:"+allowedSubmodel, allowedSubmodel, adminToken, "Shared")
	putSubmodelWithElementsUnderAAS(t, aasID, "urn:test:sm:"+hiddenSubmodel, hiddenSubmodel, adminToken, "Shared")

	queryRule := environmentRouteRule("/query/submodels", map[string]bool{"$boolean": true})
	submodelRule := environmentRouteRule("/submodels/*", equalsQueryCondition("$sm#idShort", allowedSubmodel))
	installEnvironmentRules(t, adminToken, queryRule, submodelRule)

	assertAuthorizedQueryIDs(t, "/query/submodels", editorToken, map[string]any{"$and": []any{
		equalsQueryCondition("$sme#idShort", "Shared"),
		map[string]any{"$or": []any{
			equalsQueryCondition("$sm#id", "urn:test:sm:"+allowedSubmodel),
			equalsQueryCondition("$sm#id", "urn:test:sm:"+hiddenSubmodel),
		}},
	}}, "urn:test:sm:"+allowedSubmodel, "urn:test:sm:"+hiddenSubmodel)
}

func environmentRouteRule(route string, formula any) map[string]any {
	return map[string]any{
		"ACL":     map[string]any{"ATTRIBUTES": []any{map[string]string{"CLAIM": "role"}}, "RIGHTS": []string{"READ"}, "ACCESS": "ALLOW"},
		"OBJECTS": []any{map[string]string{"ROUTE": route}},
		"FORMULA": formula,
	}
}

func putSubmodelWithElementsUnderAAS(t *testing.T, aasID, submodelID, idShort, token string, elementIDShorts ...string) {
	t.Helper()
	properties := make([]stringProperty, 0, len(elementIDShorts))
	for _, elementIDShort := range elementIDShorts {
		properties = append(properties, stringProperty{idShort: elementIDShort, value: elementIDShort})
	}
	putSubmodelWithPropertiesUnderAAS(t, aasID, submodelID, idShort, token, properties...)
}

type stringProperty struct {
	idShort string
	value   string
}

func putSubmodelWithPropertiesUnderAAS(t *testing.T, aasID, submodelID, idShort, token string, properties ...stringProperty) {
	t.Helper()
	elements := make([]map[string]string, 0, len(properties))
	for _, property := range properties {
		elements = append(elements, map[string]string{
			"idShort": property.idShort, "modelType": "Property", "valueType": "xs:string", "value": property.value,
		})
	}
	body, err := json.Marshal(map[string]any{
		"id": submodelID, "idShort": idShort, "modelType": "Submodel", "kind": "Instance",
		"submodelElements": elements,
	})
	require.NoError(t, err)
	endpoint := fmt.Sprintf("%s/shells/%s/submodels/%s", testBaseURL, common.EncodeString(aasID), common.EncodeString(submodelID))
	assertStatus(t, http.MethodPut, endpoint, string(body), token, http.StatusCreated)
}

// Part 2, hierarchical search and Match of Elements in Lists. Adding a second
// SME path must not let a different referenced Submodel supply the list.
func TestSiblingMatchUsesOneVisibleSubmodel(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	suffix := fmt.Sprint(time.Now().UnixNano())
	split, together := "urn:split:"+suffix, "urn:together:"+suffix
	expected := "Expected" + suffix
	createStoryAAS(t, split, "Split", admin)
	createStoryAAS(t, together, "Together", admin)
	putSubmodelWithElementsUnderAAS(t, split, split+":empty", expected, admin, "Other")
	putBatch := func(shell, name string) {
		t.Helper()
		id := shell + ":batches"
		body := fmt.Sprintf(`{"id":%q,"idShort":%q,"modelType":"Submodel","submodelElements":[
			{"modelType":"SubmodelElementList","idShort":"Batches","typeValueListElement":"SubmodelElementCollection","value":[
				{"modelType":"SubmodelElementCollection","value":[
					{"modelType":"Property","idShort":"id","valueType":"xs:string","value":"B-17"},
					{"modelType":"Property","idShort":"status","valueType":"xs:string","value":"ready"}]},
				{"modelType":"SubmodelElementCollection","value":[
					{"modelType":"Property","idShort":"id","valueType":"xs:string","value":"B-18"},
					{"modelType":"Property","idShort":"status","valueType":"xs:string","value":"busy"}]}]}]}`, id, name)
		endpoint := testBaseURL + "/shells/" + common.EncodeString(shell) + "/submodels/" + common.EncodeString(id)
		assertStatus(t, http.MethodPut, endpoint, body, admin, http.StatusCreated)
	}
	putBatch(split, "Other"+suffix)
	putBatch(together, expected)
	match := func(id string) map[string]any {
		return map[string]any{"$match": []any{
			equalsQueryCondition("$sme.Batches[].id#value", id),
			equalsQueryCondition("$sme.Batches[].status#value", "ready"),
		}}
	}
	same := match("B-17")
	name := equalsQueryCondition("$sm#idShort", expected)
	installEnvironmentRules(t, admin)
	assertAuthorizedAASQueryIDs(t, admin, map[string]any{"$match": []any{name, same}}, together)
	installEnvironmentRules(t, admin,
		environmentRouteRule("/query/shells", map[string]bool{"$boolean": true}),
		environmentRouteRule("/submodels/*", name))
	assertAuthorizedAASQueryIDs(t, editor, same, together)
	assertAuthorizedAASQueryIDs(t, editor, map[string]any{"$not": same})
	assertAuthorizedAASQueryIDs(t, editor, map[string]any{"$not": match("B-18")}, together)

	// An invalid cast on a matching batch leaves the policy indeterminate.
	// When the id does not match, false AND unknown is false and $not permits.
	endpoint := testBaseURL + "/submodels/" + common.EncodeString(together+":batches")
	for _, test := range []struct {
		id     string
		status int
	}{{"B-17", http.StatusNotFound}, {"absent", http.StatusOK}} {
		formula := map[string]any{"$not": map[string]any{"$match": []any{
			equalsQueryCondition("$sme.Batches[].id#value", test.id),
			map[string]any{"$gt": []any{
				map[string]any{"$dateTimeCast": map[string]string{"$field": "$sme.Batches[].status#value"}},
				map[string]string{"$dateTimeVal": "2024-01-01T00:00:00Z"},
			}},
		}}}
		installEnvironmentRules(t, admin, environmentRouteRule("/submodels/*", formula))
		assertStatus(t, http.MethodGet, endpoint, "", editor, test.status)
	}
}
