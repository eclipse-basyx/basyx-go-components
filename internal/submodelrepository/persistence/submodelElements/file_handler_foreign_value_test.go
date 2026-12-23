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
package submodelelements

import (
	"database/sql"
	"testing"

	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/stretchr/testify/require"
)

func TestClearForeignManagedFileValuesSkipsValuesOutsideManagedNamespace(t *testing.T) {
	t.Parallel()

	failingQuery := func(string, ...any) (*sql.Rows, error) {
		t.Fatal("no ownership statement expected without managed values")
		return nil, nil
	}
	cleared, err := clearForeignManagedFileValues(failingQuery, map[int64]string{1: "https://example.com/a.txt", 2: "", 3: "/aasx/files"})
	require.NoError(t, err)
	require.Empty(t, cleared)
}

func TestValueOnlyFileValuesCollectsManagedFilePathsOnly(t *testing.T) {
	t.Parallel()

	path := "/aasx/files/token/a.txt"
	external := "https://example.com/a.txt"
	contentType := "text/plain"
	values, err := valueOnlyFileValues([]gen.ValueOnlyUpdate{
		{ElementID: 1, ModelType: types.ModelTypeFile, Value: gen.FileValuePatch{Value: &path}},
		{ElementID: 2, ModelType: types.ModelTypeFile, Value: gen.FileValuePatch{ContentType: &contentType}},
		{ElementID: 3, ModelType: types.ModelTypeProperty, Value: gen.PropertyValue{Value: &path, ValueType: types.DataTypeDefXSDString}},
		{ElementID: 4, ModelType: types.ModelTypeFile, Value: gen.FileValuePatch{Value: &external}},
	})
	require.NoError(t, err)
	require.Equal(t, map[int64]string{1: path}, values)
}
