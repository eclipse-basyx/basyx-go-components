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

package testenv

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strings"

	aasx "github.com/aas-core-works/aas-package3-golang/v2"
	aasjsonization "github.com/eclipse-aascw/aas-core3.2-golang/jsonization"
	aastypes "github.com/eclipse-aascw/aas-core3.2-golang/types"
	aasxmlization "github.com/eclipse-aascw/aas-core3.2-golang/xmlization"
)

// EnvironmentFromSerialization parses a GET /serialization payload returned
// for the given Accept value: application/json, application/xml, or an AASX
// package for any other value.
func EnvironmentFromSerialization(payload []byte, acceptHeader string) (aastypes.IEnvironment, error) {
	switch strings.ToLower(strings.TrimSpace(acceptHeader)) {
	case "application/json", "application/xml":
		return EnvironmentFromPlainSerialization(payload, acceptHeader)
	}
	packageReader, err := aasx.NewPackaging().OpenReadFromStream(bytes.NewReader(payload))
	if err != nil {
		return nil, fmt.Errorf("failed to open serialization payload as AASX package: %w", err)
	}
	defer func() { _ = packageReader.Close() }()
	specParts, err := packageReader.Specs()
	if err != nil {
		return nil, fmt.Errorf("failed to read AASX spec parts: %w", err)
	}
	return EnvironmentFromAASXSpecParts(specParts)
}

// EnvironmentFromAASXSpecParts converts AASX XML/JSON spec parts into an AAS
// environment object.
func EnvironmentFromAASXSpecParts(specParts []*aasx.Part) (aastypes.IEnvironment, error) {
	if len(specParts) == 0 {
		return nil, fmt.Errorf("no spec parts provided")
	}

	for _, specPart := range specParts {
		format := specPartFormat(specPart)
		if format == "" {
			continue
		}
		specContent, err := specPart.ReadAllBytes()
		if err != nil {
			return nil, fmt.Errorf("failed to read AASX spec content: %w", err)
		}
		return EnvironmentFromPlainSerialization(specContent, format)
	}

	return nil, fmt.Errorf("no supported AASX XML/JSON spec part found")
}

// EnvironmentFromPlainSerialization parses a JSON or XML environment payload.
func EnvironmentFromPlainSerialization(payload []byte, acceptHeader string) (aastypes.IEnvironment, error) {
	if len(payload) == 0 {
		return nil, fmt.Errorf("payload is empty")
	}

	switch strings.ToLower(strings.TrimSpace(acceptHeader)) {
	case "application/json":
		jsonable := any(nil)
		if unmarshalErr := json.Unmarshal(payload, &jsonable); unmarshalErr != nil {
			return nil, fmt.Errorf("failed to unmarshal JSON payload: %w", unmarshalErr)
		}

		environment, parseErr := aasjsonization.EnvironmentFromJsonable(jsonable)
		if parseErr != nil {
			return nil, fmt.Errorf("failed to parse environment from JSON payload: %w", parseErr)
		}
		return environment, nil

	case "application/xml":
		instance, parseErr := aasxmlization.Unmarshal(xml.NewDecoder(bytes.NewReader(payload)))
		if parseErr != nil {
			return nil, fmt.Errorf("failed to parse XML payload: %w", parseErr)
		}

		environment, ok := instance.(aastypes.IEnvironment)
		if !ok {
			return nil, fmt.Errorf("xml payload root is %T, expected AAS environment", instance)
		}

		return environment, nil
	default:
		return nil, fmt.Errorf("unsupported plain serialization accept header %q", acceptHeader)
	}
}

func specPartFormat(specPart *aasx.Part) string {
	switch {
	case IsJSONSpecPart(specPart):
		return "application/json"
	case IsXMLSpecPart(specPart):
		return "application/xml"
	}
	return ""
}

// IsJSONSpecPart reports whether an AASX spec part holds JSON.
func IsJSONSpecPart(specPart *aasx.Part) bool {
	if specPart == nil {
		return false
	}

	uri := ""
	if specPart.URI != nil {
		uri = strings.ToLower(strings.TrimSpace(specPart.URI.String()))
	}
	contentType := strings.ToLower(strings.TrimSpace(specPart.ContentType))

	return strings.HasSuffix(uri, ".json") || strings.Contains(contentType, "json")
}

// IsXMLSpecPart reports whether an AASX spec part holds XML.
func IsXMLSpecPart(specPart *aasx.Part) bool {
	if specPart == nil {
		return false
	}

	uri := ""
	if specPart.URI != nil {
		uri = strings.ToLower(strings.TrimSpace(specPart.URI.String()))
	}
	contentType := strings.ToLower(strings.TrimSpace(specPart.ContentType))

	return strings.HasSuffix(uri, ".xml") || strings.Contains(contentType, "xml")
}
