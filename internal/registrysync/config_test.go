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

package registrysync

import (
	"testing"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/stretchr/testify/require"
)

func TestChangedDescriptorDetectsEveryField(t *testing.T) {
	reference := func(value string) map[string]any {
		return map[string]any{"type": "ExternalReference", "keys": []any{map[string]any{"type": "GlobalReference", "value": value}}}
	}
	text := func(value string) any { return []any{map[string]any{"language": "en", "text": value}} }
	specificAssetID := func(name string, value string, subject string) map[string]any {
		assetID := map[string]any{"name": name, "value": value, "externalSubjectId": reference(subject)}
		return map[string]any{"assetKind": "Instance", "specificAssetIds": []any{assetID}}
	}
	shared := map[string]func(string) any{
		"idShort":        func(value string) any { return "short" + value },
		"description":    text,
		"displayName":    text,
		"administration": func(value string) any { return map[string]any{"version": value} },
		"extensions":     func(value string) any { return []any{map[string]any{"name": "extension", "value": value}} },
	}
	submodelFields := map[string]func(string) any{
		"semanticId":              func(value string) any { return reference(value) },
		"supplementalSemanticIds": func(value string) any { return []any{reference(value)} },
	}
	shellFields := map[string]func(string) any{
		"specificAssetIds name":              func(value string) any { return specificAssetID("name"+value, "value", "subject") },
		"specificAssetIds value":             func(value string) any { return specificAssetID("name", value, "subject") },
		"specificAssetIds externalSubjectId": func(value string) any { return specificAssetID("name", "value", value) },
	}

	config := Config{ExternalBaseURLs: []string{"https://public.example"}}
	submodelChanged := func(t *testing.T, field string, previous any, submitted any) bool {
		build := func(value any) map[string]any {
			return map[string]any{"modelType": "Submodel", "id": "submodel", "semanticId": reference("base"), field: value}
		}
		previousSubmodel, err := jsonization.SubmodelFromJsonable(build(previous))
		require.NoError(t, err)
		submittedSubmodel, err := jsonization.SubmodelFromJsonable(build(submitted))
		require.NoError(t, err)
		_, changed, err := config.ChangedSubmodelDescriptor(previousSubmodel, submittedSubmodel)
		require.NoError(t, err)
		return changed
	}
	shellChanged := func(t *testing.T, field string, previous any, submitted any) bool {
		build := func(value any) map[string]any {
			return map[string]any{
				"modelType": "AssetAdministrationShell", "id": "shell", "assetInformation": map[string]any{"assetKind": "Instance"}, field: value,
			}
		}
		previousShell, err := jsonization.AssetAdministrationShellFromJsonable(build(previous))
		require.NoError(t, err)
		submittedShell, err := jsonization.AssetAdministrationShellFromJsonable(build(submitted))
		require.NoError(t, err)
		_, changed, err := config.ChangedAASDescriptor(previousShell, submittedShell)
		require.NoError(t, err)
		return changed
	}
	check := func(name string, field string, value func(string) any, changed func(*testing.T, string, any, any) bool) {
		t.Run(name, func(t *testing.T) {
			require.False(t, changed(t, field, value("1"), value("1")))
			require.True(t, changed(t, field, value("1"), value("2")))
		})
	}
	for field, value := range shared {
		check("submodel "+field, field, value, submodelChanged)
		check("shell "+field, field, value, shellChanged)
	}
	for field, value := range submodelFields {
		check("submodel "+field, field, value, submodelChanged)
	}
	for name, value := range shellFields {
		check("shell "+name, "assetInformation", value, shellChanged)
	}
}
