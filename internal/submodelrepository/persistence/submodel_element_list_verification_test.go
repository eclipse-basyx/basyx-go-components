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
* MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT.
* IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY
* CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT,
* TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE
* SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
*
* SPDX-License-Identifier: MIT
******************************************************************************/

package persistence

import (
	"testing"

	"github.com/FriedJannik/aas-go-sdk/types"
	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/stretchr/testify/require"
)

func TestVerifySubmodelElementHidesDetailsFromRestrictedCallers(t *testing.T) {
	t.Parallel()
	sut := &SubmodelDatabase{verificationMode: gen.VerificationModeStrict}
	invalidIDShort := "1invalid"
	element := types.NewProperty(types.DataTypeDefXSDInt)
	element.SetIDShort(&invalidIDShort)

	detailedErr := sut.verifySubmodelElement(element, "SMREPO-TEST-VERIFY", true)
	hiddenErr := sut.verifySubmodelElement(element, "SMREPO-TEST-VERIFY", false)

	require.ErrorContains(t, detailedErr, "ID-short")
	require.ErrorContains(t, hiddenErr, "SMREPO-TEST-VERIFY the resulting submodel element violates metamodel constraints")
	require.NotContains(t, hiddenErr.Error(), "ID-short")
}
