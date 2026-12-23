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

// SubmodelElementListValue represents the Value-Only serialization of a SubmodelElementList.
// According to spec: Serialized as a named JSON array with ${SubmodelElementList/idShort} as the name.
// The elements in the JSON array are the ValueOnly serializations preserving order.
type SubmodelElementListValue []SubmodelElementValue

// MarshalValueOnly serializes SubmodelElementListValue in Value-Only format
func (s SubmodelElementListValue) MarshalValueOnly() ([]byte, error) {
	result := make([]json.RawMessage, 0, len(s))
	for _, value := range s {
		if value != nil {
			data, err := value.MarshalValueOnly()
			if err != nil {
				return nil, err
			}
			result = append(result, data)
		}
	}
	return json.Marshal(result)
}

// MarshalJSON implements custom JSON marshaling for SubmodelElementListValue
func (s SubmodelElementListValue) MarshalJSON() ([]byte, error) {
	return s.MarshalValueOnly()
}

// GetModelType returns the model type name for SubmodelElementList
func (s SubmodelElementListValue) GetModelType() types.ModelType {
	return types.ModelTypeSubmodelElementList
}

// AssertSubmodelElementListValueRequired checks if the required fields are not zero-ed
func AssertSubmodelElementListValueRequired(_ SubmodelElementListValue) error {
	// List itself is optional, individual elements are validated by their own types
	return nil
}

// AssertSubmodelElementListValueConstraints checks if the values respects the defined constraints
func AssertSubmodelElementListValueConstraints(_ SubmodelElementListValue) error {
	// Constraints are validated by individual element types
	return nil
}
