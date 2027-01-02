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

package persistence

import (
	"testing"

	"github.com/FriedJannik/aas-go-sdk/stringification"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/stretchr/testify/require"
)

func TestMergeSubmodelElementPatchKeepsStoredOnlyFieldsOutOfUnrelatedPatches(t *testing.T) {
	t.Parallel()
	storedVariables := []any{map[string]any{"value": map[string]any{"modelType": "Property", "valueType": "xs:int"}}}
	patchedVariables := []any{map[string]any{"value": map[string]any{"modelType": "Property", "idShort": "In", "valueType": "xs:int"}}}
	description := []any{map[string]any{"language": "en", "text": "patched"}}
	testCases := []struct {
		name           string
		base           map[string]any
		patch          map[string]any
		droppedFields  []string
		expectedFields map[string]any
	}{
		{
			name:           "operation variables are dropped when not patched",
			base:           map[string]any{"modelType": "Operation", "idShort": "Op", "inputVariables": storedVariables, "outputVariables": storedVariables, "inoutputVariables": storedVariables},
			patch:          map[string]any{"description": description},
			droppedFields:  []string{"inputVariables", "outputVariables", "inoutputVariables"},
			expectedFields: map[string]any{"description": description},
		},
		{
			name:           "patched operation variables are kept",
			base:           map[string]any{"modelType": "Operation", "idShort": "Op", "inputVariables": storedVariables, "outputVariables": storedVariables},
			patch:          map[string]any{"inputVariables": patchedVariables},
			droppedFields:  []string{"outputVariables"},
			expectedFields: map[string]any{"inputVariables": patchedVariables},
		},
		{
			name:          "collection children are dropped when not patched",
			base:          map[string]any{"modelType": "SubmodelElementCollection", "idShort": "Coll", "value": storedVariables},
			patch:         map[string]any{"description": description},
			droppedFields: []string{"value"},
		},
		{
			name:          "entity statements are dropped when not patched",
			base:          map[string]any{"modelType": "Entity", "idShort": "Ent", "statements": storedVariables},
			patch:         map[string]any{"description": description},
			droppedFields: []string{"statements"},
		},
	}

	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			t.Parallel()
			modelType, known := stringification.ModelTypeFromString(testCase.base["modelType"].(string))
			require.True(t, known)
			merged := mergeSubmodelElementPatch(testCase.base, testCase.patch, modelType)
			for _, field := range testCase.droppedFields {
				require.NotContains(t, merged, field)
			}
			for field, value := range testCase.expectedFields {
				require.Equal(t, value, merged[field])
			}
			require.Equal(t, testCase.base["idShort"], merged["idShort"])
		})
	}
}

func TestMergeSubmodelElementPatchPreservesRangeBoundPresence(t *testing.T) {
	t.Parallel()

	base := map[string]any{
		"modelType": "Range", "idShort": "Limits", "valueType": "xs:dateTime",
		"min": "2024-01-01T00:00:00Z", "max": "2024-01-02T00:00:00Z",
	}
	metadataPatch := map[string]any{
		"modelType": "Range", "valueType": "xs:dateTime",
		"description": []any{map[string]any{"language": "en", "text": "Updated"}},
	}

	t.Run("description only", func(t *testing.T) {
		merged := mergeSubmodelElementPatch(base, metadataPatch, types.ModelTypeRange)
		require.Equal(t, metadataPatch["description"], merged["description"])
		require.NotContains(t, merged, "min")
		require.NotContains(t, merged, "max")
	})

	t.Run("min only", func(t *testing.T) {
		merged := mergeSubmodelElementPatch(base, map[string]any{"min": "2024-01-01T12:00:00+02:00"}, types.ModelTypeRange)
		require.Equal(t, "2024-01-01T12:00:00+02:00", merged["min"])
		require.NotContains(t, merged, "max")
	})

	t.Run("max only", func(t *testing.T) {
		merged := mergeSubmodelElementPatch(base, map[string]any{"max": "2024-01-02T12:00:00+02:00"}, types.ModelTypeRange)
		require.NotContains(t, merged, "min")
		require.Equal(t, "2024-01-02T12:00:00+02:00", merged["max"])
	})

	t.Run("removed field", func(t *testing.T) {
		merged := mergeSubmodelElementPatch(base, map[string]any{"min": nil}, types.ModelTypeRange)
		require.NotContains(t, merged, "min")
		require.Equal(t, base["max"], merged["max"])
	})

	t.Run("valueType change", func(t *testing.T) {
		merged := mergeSubmodelElementPatch(base, map[string]any{"valueType": "xs:string"}, types.ModelTypeRange)
		require.Equal(t, "xs:string", merged["valueType"])
		require.Equal(t, base["min"], merged["min"])
		require.Equal(t, base["max"], merged["max"])
	})
}
