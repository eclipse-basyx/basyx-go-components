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

package openapi

import (
	"net/http"
	"strings"
)

// SerializationAPIAPIController binds http requests to an api service and writes the service results to the http response
type SerializationAPIAPIController struct {
	service      SerializationAPIAPIServicer
	errorHandler ErrorHandler
	contextPath  string
}

// SerializationAPIAPIOption for how the controller is set up.
type SerializationAPIAPIOption func(*SerializationAPIAPIController)

// WithSerializationAPIAPIErrorHandler inject ErrorHandler into controller
func WithSerializationAPIAPIErrorHandler(h ErrorHandler) SerializationAPIAPIOption {
	return func(c *SerializationAPIAPIController) {
		c.errorHandler = h
	}
}

// NewSerializationAPIAPIController creates a default api controller
func NewSerializationAPIAPIController(s SerializationAPIAPIServicer, contextPath string, opts ...SerializationAPIAPIOption) *SerializationAPIAPIController {
	controller := &SerializationAPIAPIController{
		service:      s,
		errorHandler: DefaultErrorHandler,
		contextPath:  contextPath,
	}

	for _, opt := range opts {
		opt(controller)
	}

	return controller
}

// Routes returns all the api routes for the SerializationAPIAPIController
func (c *SerializationAPIAPIController) Routes() Routes {
	return Routes{
		"GenerateSerializationByIds": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/serialization",
			c.GenerateSerializationByIds,
		},
	}
}

// GenerateSerializationByIds - Returns an appropriate serialization based on the specified format (see SerializationFormat)
func (c *SerializationAPIAPIController) GenerateSerializationByIds(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	var aasIDsParam []string
	if query.Has("aasIds") {
		aasIDsParam = strings.Split(query.Get("aasIds"), ",")
	}
	var submodelIDsParam []string
	if query.Has("submodelIds") {
		submodelIDsParam = strings.Split(query.Get("submodelIds"), ",")
	}
	var includeConceptDescriptionsParam bool
	if query.Has("includeConceptDescriptions") {
		param, err := parseBoolParameter(
			query.Get("includeConceptDescriptions"),
			WithParse[bool](parseBool),
		)
		if err != nil {
			c.errorHandler(w, r, &ParsingError{Param: "includeConceptDescriptions", Err: err}, nil)
			return
		}

		includeConceptDescriptionsParam = param
	} else {
		var param = true
		includeConceptDescriptionsParam = param
	}
	result, err := c.service.GenerateSerializationByIds(r.Context(), aasIDsParam, submodelIDsParam, includeConceptDescriptionsParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}
