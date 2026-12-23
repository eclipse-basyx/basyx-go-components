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

/*
 * DotAAS Part 2 | HTTP/REST | Submodel Repository Service Specification
 *
 * The entire Submodel Repository Service Specification as part of the [Specification of the Asset Administration Shell: Part 2](http://industrialdigitaltwin.org/en/content-hub).   Publisher: Industrial Digital Twin Association (IDTA) 2023
 *
 * API version: V3.2.0
 * Contact: info@idtwin.org
 */
//nolint:all
package model

import (
	"encoding/json"

	"github.com/eclipse-aascw/aas-core3.2-golang/types"
)

// SubmodelValue represents the Value-Only serialization of a Submodel.
// According to spec: A submodel is serialized as an unnamed JSON object with all
// submodel elements serialized according to their respective types.
type SubmodelValue map[string]SubmodelElementValue

// MarshalValueOnly serializes SubmodelValue in Value-Only format
func (s SubmodelValue) MarshalValueOnly() ([]byte, error) {
	result := make(map[string]json.RawMessage)
	for key, value := range s {
		if value != nil {
			data, err := value.MarshalValueOnly()
			if err != nil {
				return nil, err
			}
			result[key] = data
		}
	}
	return json.Marshal(result)
}

// MarshalJSON implements custom JSON marshaling for SubmodelValue
func (s SubmodelValue) MarshalJSON() ([]byte, error) {
	return s.MarshalValueOnly()
}

// GetModelType returns the model type name for Submodel
func (s SubmodelValue) GetModelType() types.ModelType {
	return types.ModelTypeSubmodel
}

// AssertSubmodelValueRequired checks if the required fields are not zero-ed
func AssertSubmodelValueRequired(_ SubmodelValue) error {
	// Submodel value itself is optional, individual elements are validated by their own types
	return nil
}

// AssertSubmodelValueConstraints checks if the values respects the defined constraints
func AssertSubmodelValueConstraints(_ SubmodelValue) error {
	// Constraints are validated by individual element types
	return nil
}
