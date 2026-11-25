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

func environmentRouteRule(route string, formula any) map[string]any {
	return map[string]any{
		"ACL":     map[string]any{"ATTRIBUTES": []any{map[string]string{"CLAIM": "role"}}, "RIGHTS": []string{"READ"}, "ACCESS": "ALLOW"},
		"OBJECTS": []any{map[string]string{"ROUTE": route}},
		"FORMULA": formula,
	}
}

func putSubmodelWithElementsUnderAAS(t *testing.T, aasID, submodelID, idShort, token string, elementIDShorts ...string) {
	t.Helper()
	elements := make([]map[string]string, 0, len(elementIDShorts))
	for _, elementIDShort := range elementIDShorts {
		elements = append(elements, map[string]string{
			"idShort": elementIDShort, "modelType": "Property", "valueType": "xs:string", "value": elementIDShort,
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
