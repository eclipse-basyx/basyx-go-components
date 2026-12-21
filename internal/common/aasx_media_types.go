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
	"slices"
	"strings"
)

// AASX package media types accepted by /serialization, /upload, /upload-async
// and /verify. application/aas+zip is the IANA-registered type of Part 5 and
// Part 2 V3.2; the others are earlier specification types and BaSyx aliases
// kept for existing clients. Types ending in +json select the JSON model part.
var aasxMediaTypes = []string{
	"application/aas+zip",
	"application/asset-administration-shell-package",
	"application/asset-administration-shell-package+xml",
	"application/asset-administration-shell-package+json",
	"application/aasx+xml",
	"application/aasx+json",
	"application/asset-administration-shell+xml",
	"application/asset-administration-shell+json",
}

// AASXMediaTypes returns the accepted AASX package media types, preferred first.
func AASXMediaTypes() []string {
	return slices.Clone(aasxMediaTypes)
}

// IsAASXMediaType reports whether a lower-case media type without parameters
// names an AASX package.
func IsAASXMediaType(mediaType string) bool {
	return slices.Contains(aasxMediaTypes, mediaType)
}

// IsJSONAASXMediaType reports whether an AASX media type asks for the JSON
// model part instead of the XML one.
func IsJSONAASXMediaType(mediaType string) bool {
	return IsAASXMediaType(mediaType) && strings.HasSuffix(mediaType, "+json")
}
