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
// Author: Jannik Fried ( Fraunhofer IESE )

package common

import (
	"github.com/eclipse-aascw/aas-core3.2-golang/jsonization"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	jsoniter "github.com/json-iterator/go"
)

var (
	jsonP = jsoniter.ConfigCompatibleWithStandardLibrary
)

// ParseReferenceJSON parses a JSON payload into a single `types.IReference`.
// It accepts either one reference object or an array and returns the first element.
func ParseReferenceJSON(rawPayload []byte) (types.IReference, error) {
	if len(rawPayload) == 0 {
		return nil, nil
	}

	var payload any
	if err := jsonP.Unmarshal(rawPayload, &payload); err != nil {
		return nil, NewInternalServerError("SMREPO-NEWSM-GETBYID-PARSESEMJSON " + err.Error())
	}

	toReference := func(input map[string]any) (types.IReference, error) {
		if len(input) == 0 {
			return nil, nil
		}
		ref, err := jsonization.ReferenceFromJsonable(input)
		if err != nil {
			return nil, NewInternalServerError("SMREPO-NEWSM-GETBYID-PARSESEMREF " + err.Error())
		}
		return ref, nil
	}

	switch v := payload.(type) {
	case map[string]any:
		return toReference(v)
	case []any:
		if len(v) == 0 {
			return nil, nil
		}
		first, ok := v[0].(map[string]any)
		if !ok {
			return nil, NewInternalServerError("SMREPO-NEWSM-GETBYID-PARSESEMJSON unexpected array element type")
		}
		return toReference(first)
	default:
		return nil, NewInternalServerError("SMREPO-NEWSM-GETBYID-PARSESEMJSON unexpected payload type")
	}
}

// ParseQualifiersJSON parses qualifier payload into `[]types.IQualifier`.
func ParseQualifiersJSON(rawPayload []byte) ([]types.IQualifier, error) {
	if len(rawPayload) == 0 {
		return nil, nil
	}

	var payload []map[string]any
	if err := jsonP.Unmarshal(rawPayload, &payload); err != nil {
		return nil, NewInternalServerError("SMREPO-NEWSM-GETBYID-PARSEQUALJSON " + err.Error())
	}

	values := make([]types.IQualifier, 0, len(payload))
	for _, item := range payload {
		value, err := jsonization.QualifierFromJsonable(item)
		if err != nil {
			return nil, NewInternalServerError("SMREPO-NEWSM-GETBYID-PARSEQUALVALUE " + err.Error())
		}
		values = append(values, value)
	}

	return values, nil
}
