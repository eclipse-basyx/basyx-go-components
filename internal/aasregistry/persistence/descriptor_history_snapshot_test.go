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

package aasregistrydatabase

import (
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	"github.com/stretchr/testify/require"
)

func TestSnapshotSubmodelDescriptorMatchesIDSelectsNestedDescriptor(t *testing.T) {
	snapshot := map[string]any{
		descriptorSubmodelsSnapshotField: []any{
			map[string]any{"id": "sm-1", "idShort": "old"},
			map[string]any{"id": "sm-2", "idShort": "untouched"},
		},
	}

	err := history.ReplaceSnapshotArrayItem(
		snapshot,
		descriptorSubmodelsSnapshotField,
		snapshotSubmodelDescriptorMatchesID("sm-1"),
		map[string]any{"id": "sm-1", "idShort": "updated"},
	)

	require.NoError(t, err)
	require.Equal(t, []any{
		map[string]any{"id": "sm-1", "idShort": "updated"},
		map[string]any{"id": "sm-2", "idShort": "untouched"},
	}, snapshot[descriptorSubmodelsSnapshotField])
}

func TestRemoveEmbeddedDescriptorHistoryRequiresUnambiguousMembership(t *testing.T) {
	makeChild := func(id string) map[string]any { return map[string]any{"id": id} }
	unique := map[string]any{descriptorSubmodelsSnapshotField: []any{makeChild("first"), makeChild("second")}}
	require.NoError(t, removeEmbeddedDescriptorFromHistory(unique, "first"))
	require.Equal(t, []any{makeChild("second")}, unique[descriptorSubmodelsSnapshotField])

	duplicate := map[string]any{descriptorSubmodelsSnapshotField: []any{makeChild("same"), makeChild("same")}}
	require.ErrorIs(t, removeEmbeddedDescriptorFromHistory(duplicate, "same"), errAmbiguousEmbeddedDescriptor)
}
