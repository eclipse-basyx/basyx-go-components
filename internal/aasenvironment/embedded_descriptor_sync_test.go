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

package aasenvironment

import (
	"testing"

	"github.com/FriedJannik/aas-go-sdk/types"
	commonmodel "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/stretchr/testify/require"
)

func TestIsInSyncDetectsChangesOfEveryDescriptorField(t *testing.T) {
	externalReference := func(value string) types.IReference {
		return types.NewReference(types.ReferenceTypesExternalReference, []types.IKey{types.NewKey(types.KeyTypesGlobalReference, value)})
	}
	for name, set := range map[string]func(*commonmodel.SubmodelDescriptor, string){
		"idShort": func(d *commonmodel.SubmodelDescriptor, value string) { d.IdShort = value },
		"description": func(d *commonmodel.SubmodelDescriptor, value string) {
			d.Description = []types.ILangStringTextType{types.NewLangStringTextType("en", value)}
		},
		"displayName": func(d *commonmodel.SubmodelDescriptor, value string) {
			d.DisplayName = []types.ILangStringNameType{types.NewLangStringNameType("en", value)}
		},
		"administration": func(d *commonmodel.SubmodelDescriptor, value string) {
			administration := types.NewAdministrativeInformation()
			administration.SetVersion(&value)
			d.Administration = administration
		},
		"semanticId": func(d *commonmodel.SubmodelDescriptor, value string) { d.SemanticId = externalReference(value) },
		"supplementalSemanticId": func(d *commonmodel.SubmodelDescriptor, value string) {
			d.SupplementalSemanticId = []types.IReference{externalReference(value)}
		},
		"extensions": func(d *commonmodel.SubmodelDescriptor, value string) {
			d.Extensions = []types.Extension{*types.NewExtension(value)}
		},
	} {
		t.Run(name, func(t *testing.T) {
			descriptor := func(value string) commonmodel.SubmodelDescriptor {
				result := commonmodel.SubmodelDescriptor{Id: "submodel"}
				set(&result, value)
				return result
			}
			stored := []commonmodel.SubmodelDescriptor{descriptor("1")}

			inSync, err := embeddedDescriptorSync{submodel: descriptor("1")}.isInSync(stored)
			require.NoError(t, err)
			require.True(t, inSync)
			inSync, err = embeddedDescriptorSync{submodel: descriptor("2")}.isInSync(stored)
			require.NoError(t, err)
			require.False(t, inSync)
		})
	}
}
