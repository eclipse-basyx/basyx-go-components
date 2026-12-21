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

package common

import (
	"os"
	"strings"
	"testing"
)

func TestEnvironmentOpenAPIUploadMediaTypesListEveryAASXMediaType(t *testing.T) {
	spec, err := os.ReadFile("../../cmd/aasenvironmentservice/openapi.yaml")
	if err != nil {
		t.Fatal(err)
	}
	uploadParts := 0
	for _, line := range strings.Split(string(spec), "\n") {
		isUploadPart := strings.Contains(line, "contentType:") && strings.Contains(line, "text/xml")
		isUnsupportedExample := strings.Contains(line, "unsupported content type") && strings.Contains(line, "supported: ")
		if !isUploadPart && !isUnsupportedExample {
			continue
		}
		uploadParts++
		for _, mediaType := range AASXMediaTypes() {
			if !strings.Contains(line, " "+mediaType+",") {
				t.Errorf("upload part content types %q miss %s", strings.TrimSpace(line), mediaType)
			}
		}
	}
	if uploadParts != 3 {
		t.Fatalf("expected the /upload and /upload-async file parts and the 415 example, found %d", uploadParts)
	}
}
