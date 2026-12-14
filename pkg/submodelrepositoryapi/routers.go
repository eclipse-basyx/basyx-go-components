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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/cors"
)

// Route defines the parameters for an API endpoint.
//
// It encapsulates the HTTP method, URL pattern, and handler function for a single
// API route in the Submodel Repository Service.
type Route struct {
	Method      string
	Pattern     string
	HandlerFunc http.HandlerFunc
}

// Routes is a map of defined API endpoints.
//
// The map key is a unique identifier for the route, and the value contains
// the route's method, pattern, and handler function.
type Routes map[string]Route

// Router defines the required methods for retrieving API routes.
//
// Implementations of this interface provide the route definitions for their
// respective API controllers in the Submodel Repository Service.
type Router interface {
	Routes() Routes
}

const errMsgRequiredMissing = "required parameter is missing"
const errMsgMinValueConstraint = "provided parameter is not respecting minimum value constraint"
const errMsgMaxValueConstraint = "provided parameter is not respecting maximum value constraint"

// NewRouter creates a new chi router for any number of API routers.
//
// This function initializes a chi router with logging middleware and CORS support,
// then registers all routes from the provided Router implementations.
//
// Parameters:
//   - routers: One or more Router implementations to register
//
// Returns:
//   - chi.Router: A configured chi router with all registered routes
func NewRouter(routers ...Router) chi.Router {
	router := chi.NewRouter()
	router.Use(cors.Handler(cors.Options{}))
	for _, api := range routers {
		for _, route := range api.Routes() {
			var handler http.Handler = route.HandlerFunc
			router.Method(route.Method, route.Pattern, handler)
		}
	}

	return router
}

// Redirect is a helper payload type that signals the response encoder to send an HTTP redirect.
type Redirect struct {
	Location string
}

// FileDownload is a helper payload type for file downloads with custom content type.
type FileDownload struct {
	Content     []byte
	ContentType string
	Filename    string
}

// EncodeJSONResponse encodes a response as JSON and writes it to the HTTP response writer.
//
// This function handles both file responses (detected by *os.File type) and JSON responses.
// For files, it sets appropriate Content-Type and Content-Disposition headers. For other
// types, it encodes the response as JSON with application/json content type.
//
// Parameters:
//   - i: The interface to encode (can be *os.File for file downloads or any JSON-serializable type)
//   - status: Optional HTTP status code (uses 200 OK if nil)
//   - w: The HTTP response writer
//
// Returns:
//   - error: An error if encoding or writing fails, nil on success
func EncodeJSONResponse(i interface{}, status *int, w http.ResponseWriter) error {
	wHeader := w.Header()

	// Handle Redirect payloads: set Location header and write status without a body.
	if i != nil {
		switch r := i.(type) {
		case model.PlainText:
			return model.WritePlainText(w, r, status)
		case Redirect:
			wHeader.Set("Location", r.Location)
			if status != nil {
				w.WriteHeader(*status)
			} else {
				w.WriteHeader(http.StatusFound)
			}
			return nil
		case *Redirect:
			if r != nil {
				wHeader.Set("Location", r.Location)
				if status != nil {
					w.WriteHeader(*status)
				} else {
					w.WriteHeader(http.StatusFound)
				}
				return nil
			}
		case FileDownload:
			model.SetSafeDownloadHeaders(wHeader, r.Filename, r.ContentType)
			if status != nil {
				w.WriteHeader(*status)
			} else {
				w.WriteHeader(http.StatusOK)
			}
			// #nosec G705 -- writing binary attachment payload with Content-Disposition attachment and nosniff header
			_, err := w.Write(r.Content)
			return err
		case *FileDownload:
			if r != nil {
				model.SetSafeDownloadHeaders(wHeader, r.Filename, r.ContentType)
				if status != nil {
					w.WriteHeader(*status)
				} else {
					w.WriteHeader(http.StatusOK)
				}
				// #nosec G705 -- writing binary attachment payload with Content-Disposition attachment and nosniff header
				_, err := w.Write(r.Content)
				return err
			}
		}
	}

	f, ok := i.(*os.File)
	if ok {
		data, err := io.ReadAll(f)
		if err != nil {
			return err
		}
		model.SetSafeDownloadHeaders(wHeader, f.Name(), "application/octet-stream")
		if status != nil {
			w.WriteHeader(*status)
		} else {
			w.WriteHeader(http.StatusOK)
		}
		// #nosec G705 -- writing binary attachment payload with Content-Disposition attachment and nosniff header
		_, err = w.Write(data)
		return err
	}
	wHeader.Set("Content-Type", "application/json; charset=UTF-8")

	if status != nil {
		w.WriteHeader(*status)
	} else {
		w.WriteHeader(http.StatusOK)
	}

	if i != nil {
		return json.NewEncoder(w).Encode(i)
	}

	return nil
}

// HandleMultipartFileStream streams the multipart file part without staging it
// on disk and supplies the file name and content type declared by that part.
func HandleMultipartFileStream(
	r *http.Request,
	fileKey string,
	handleFile func(fileName string, contentType string, file io.Reader) error,
) error {
	err := model.HandleMultipartFileStream(r, fileKey, handleFile)
	return normalizeMultipartFileStreamError(err)
}

func normalizeMultipartFileStreamError(err error) error {
	if err == nil {
		return nil
	}

	var parsingErr *model.ParsingError
	if errors.As(err, &parsingErr) {
		return &ParsingError{Param: parsingErr.Param, Err: parsingErr.Err}
	}

	return err
}

// parseTime will parses a string parameter into a time.Time using the RFC3339 format
func parseTime(param string) (time.Time, error) {
	return common.ParseISO8601DateTime(param)
}

// Number is a constraint interface for numeric types.
//
// This interface restricts type parameters to numeric types (int32, int64, float32, float64)
// for use in generic parsing and validation functions.
type Number interface {
	~int32 | ~int64 | ~float32 | ~float64
}

// ParseString is a generic function type for parsing string values to specific types.
//
// Parameters:
//   - v: The string value to parse
//
// Returns:
//   - T: The parsed value of type T (constrained to Number, string, or bool)
//   - error: An error if parsing fails
type ParseString[T Number | string | bool] func(v string) (T, error)

// parseBool parses a string parameter to an bool.
func parseBool(param string) (bool, error) {
	if param == "" {
		return false, nil
	}

	return strconv.ParseBool(param)
}

// OpenAPIOperation is a generic function type for OpenAPI parameter operations.
//
// This function type encapsulates parsing, validation, and default value handling for
// OpenAPI parameters.
//
// Parameters:
//   - actual: The actual string value from the request
//
// Returns:
//   - T: The parsed value of type T (constrained to Number, string, or bool)
//   - bool: True if a default value was used, false otherwise
//   - error: An error if parsing or validation fails
//
// nolint:all
type OpenAPIOperation[T Number | string | bool] func(actual string) (T, bool, error)

// WithRequire creates an OpenAPIOperation that requires a non-empty value.
//
// If the actual parameter is empty, an error is returned indicating the required parameter is missing.
//
// Parameters:
//   - parse: The parsing function to apply to non-empty values
//
// Returns:
//   - OpenAPIOperation[T]: A function that enforces the required constraint and parses the value
func WithRequire[T Number | string | bool](parse ParseString[T]) OpenAPIOperation[T] {
	var empty T
	return func(actual string) (T, bool, error) {
		if actual == "" {
			return empty, false, errors.New(errMsgRequiredMissing)
		}

		v, err := parse(actual)
		return v, false, err
	}
}

// WithDefaultOrParse creates an OpenAPIOperation that uses a default value if the parameter is empty.
//
// If the actual parameter is empty, the default value is returned. Otherwise, the value is parsed.
//
// Parameters:
//   - def: The default value to use when the parameter is empty
//   - parse: The parsing function to apply to non-empty values
//
// Returns:
//   - OpenAPIOperation[T]: A function that provides default value handling and parses non-empty values
func WithDefaultOrParse[T Number | string | bool](def T, parse ParseString[T]) OpenAPIOperation[T] {
	return func(actual string) (T, bool, error) {
		if actual == "" {
			return def, true, nil
		}

		v, err := parse(actual)
		return v, false, err
	}
}

// WithParse creates an OpenAPIOperation that simply parses the value without defaults or requirements.
//
// Parameters:
//   - parse: The parsing function to apply to the value
//
// Returns:
//   - OpenAPIOperation[T]: A function that parses the value without additional constraints
func WithParse[T Number | string | bool](parse ParseString[T]) OpenAPIOperation[T] {
	return func(actual string) (T, bool, error) {
		v, err := parse(actual)
		return v, false, err
	}
}

// Constraint is a generic function type for validating parameter values.
//
// Parameters:
//   - actual: The value to validate
//
// Returns:
//   - error: An error if validation fails, nil if the constraint is satisfied
type Constraint[T Number | string | bool] func(actual T) error

// WithMinimum creates a Constraint that validates a minimum value.
//
// Parameters:
//   - expected: The minimum allowed value
//
// Returns:
//   - Constraint[T]: A function that validates the actual value is >= the minimum
func WithMinimum[T Number](expected T) Constraint[T] {
	return func(actual T) error {
		if actual < expected {
			return errors.New(errMsgMinValueConstraint)
		}

		return nil
	}
}

// WithMaximum creates a Constraint that validates a maximum value.
//
// Parameters:
//   - expected: The maximum allowed value
//
// Returns:
//   - Constraint[T]: A function that validates the actual value is <= the maximum
func WithMaximum[T Number](expected T) Constraint[T] {
	return func(actual T) error {
		if actual > expected {
			return errors.New(errMsgMaxValueConstraint)
		}

		return nil
	}
}

// parseBoolParameter parses a string parameter to a bool
func parseBoolParameter(param string, fn OpenAPIOperation[bool]) (bool, error) {
	v, _, err := fn(param)
	return v, err
}

// parseQuery parses query parameters and returns an error if any malformed value pairs are encountered.
func parseQuery(rawQuery string) (url.Values, error) {
	return url.ParseQuery(rawQuery)
}
