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
	"encoding/base64"
	"net/http"
	"net/url"
	"reflect"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/go-chi/chi/v5"
)

// Response return a ImplResponse struct filled
func Response(code int, body interface{}) ImplResponse {
	return ImplResponse{
		Code: code,
		Body: body,
	}
}

// buildSubmodelLocationFromEncodedIdentifier builds the absolute location URL for a submodel resource
// when the identifier already follows the encoded path contract.
func (c *SubmodelRepositoryAPIAPIController) buildSubmodelLocationFromEncodedIdentifier(r *http.Request, encodedSubmodelIdentifier string) string {
	baseLocation := common.APIBaseLocation(r, c.contextPath)
	if baseLocation == "" {
		return ""
	}

	escapedSubmodelID := url.PathEscape(encodedSubmodelIdentifier)

	return baseLocation + "/submodels/" + escapedSubmodelID
}

// buildSubmodelLocationFromRawId builds the absolute location URL for a submodel resource
// from a raw identifier by applying base64url path encoding once.
func (c *SubmodelRepositoryAPIAPIController) buildSubmodelLocationFromRawId(r *http.Request, rawSubmodelID string) string {
	return c.buildSubmodelLocationFromEncodedIdentifier(r, base64.RawURLEncoding.EncodeToString([]byte(rawSubmodelID)))
}

// buildSubmodelElementLocationFromEncodedIdentifier builds the absolute location URL for a submodel element resource
// when the submodel identifier already follows the encoded path contract.
func (c *SubmodelRepositoryAPIAPIController) buildSubmodelElementLocationFromEncodedIdentifier(r *http.Request, encodedSubmodelIdentifier string, idShortPath string) string {
	submodelLocation := c.buildSubmodelLocationFromEncodedIdentifier(r, encodedSubmodelIdentifier)
	if submodelLocation == "" {
		return ""
	}

	return submodelLocation + "/submodel-elements/" + url.PathEscape(idShortPath)
}

func (c *SubmodelRepositoryAPIAPIController) contextualizeOperationRedirect(r *http.Request, body any) any {
	redirect, ok := body.(Redirect)
	if !ok || redirect.Location == "" {
		return body
	}

	redirect.Location = common.ContextualizeAPIResourceLocation(r, redirect.Location, "/submodels/")
	return redirect
}

// IsZeroValue checks if the val is the zero-ed value.
func IsZeroValue(val interface{}) bool {
	return val == nil || reflect.DeepEqual(val, reflect.Zero(reflect.TypeOf(val)).Interface())
}

// AssertRecurseInterfaceRequired recursively checks each struct in a slice against the callback.
// This method traverse nested slices in a preorder fashion.
func AssertRecurseInterfaceRequired[T any](obj interface{}, callback func(T) error) error {
	return AssertRecurseValueRequired(reflect.ValueOf(obj), callback)
}

// AssertRecurseValueRequired checks each struct in the nested slice against the callback.
// This method traverse nested slices in a preorder fashion. ErrTypeAssertionError is thrown if
// the underlying struct does not match type T.
func AssertRecurseValueRequired[T any](value reflect.Value, callback func(T) error) error {
	switch value.Kind() {
	// If it is a struct we check using callback
	case reflect.Struct:
		obj, ok := value.Interface().(T)
		if !ok {
			return ErrTypeAssertionError
		}

		if err := callback(obj); err != nil {
			return err
		}

	// If it is a slice we continue recursion
	case reflect.Slice:
		for i := 0; i < value.Len(); i++ {
			if err := AssertRecurseValueRequired(value.Index(i), callback); err != nil {
				return err
			}
		}
	}
	return nil
}

// routedIDShortPath returns the decoded idShortPath path parameter. It rejects
// a missing value and a value that is not a concrete idShortPath.
func routedIDShortPath(r *http.Request) (string, error) {
	routed := chi.URLParam(r, "idShortPath")
	if routed == "" {
		return "", &RequiredError{"idShortPath"}
	}
	idShortPath, err := common.ParseRoutedIDShortPath(r, routed)
	if err != nil {
		return "", &ParsingError{Param: "idShortPath", Err: err}
	}
	return idShortPath, nil
}
