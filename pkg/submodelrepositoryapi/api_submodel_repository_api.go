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
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	aasjsonization "github.com/FriedJannik/aas-go-sdk/jsonization"
	aasverification "github.com/FriedJannik/aas-go-sdk/verification"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	"github.com/go-chi/chi/v5"
)

// SubmodelRepositoryAPIAPIController binds http requests to an api service and writes the service results to the http response
type SubmodelRepositoryAPIAPIController struct {
	service          SubmodelRepositoryAPIAPIServicer
	errorHandler     ErrorHandler
	contextPath      string
	verificationMode model.VerificationMode
}

// SubmodelRepositoryAPIAPIOption for how the controller is set up.
type SubmodelRepositoryAPIAPIOption func(*SubmodelRepositoryAPIAPIController)

// WithSubmodelRepositoryAPIAPIErrorHandler inject ErrorHandler into controller
func WithSubmodelRepositoryAPIAPIErrorHandler(h ErrorHandler) SubmodelRepositoryAPIAPIOption {
	return func(c *SubmodelRepositoryAPIAPIController) {
		c.errorHandler = h
	}
}

// NewSubmodelRepositoryAPIAPIController creates a default api controller
func NewSubmodelRepositoryAPIAPIController(s SubmodelRepositoryAPIAPIServicer, contextPath string, strictVerification string, opts ...SubmodelRepositoryAPIAPIOption) *SubmodelRepositoryAPIAPIController {
	controller := &SubmodelRepositoryAPIAPIController{
		service:          s,
		errorHandler:     DefaultErrorHandler,
		contextPath:      contextPath,
		verificationMode: parseControllerVerificationMode(strictVerification),
	}

	for _, opt := range opts {
		opt(controller)
	}

	return controller
}

func parseControllerVerificationMode(strictVerification string) model.VerificationMode {
	verificationMode, err := model.ParseVerificationMode(strictVerification)
	if err == nil {
		return verificationMode
	}
	return model.NormalizeVerificationMode(model.VerificationMode(strictVerification))
}

// Routes returns all the api routes for the SubmodelRepositoryAPIAPIController
func (c *SubmodelRepositoryAPIAPIController) Routes() Routes {
	return Routes{
		"QuerySubmodels": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/query/submodels",
			c.QuerySubmodels,
		},
		"GetAllSubmodels": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels",
			c.GetAllSubmodels,
		},
		"PostSubmodel": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/submodels",
			c.PostSubmodel,
		},
		"GetAllSubmodelsMetadata": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/$metadata",
			c.GetAllSubmodelsMetadata,
		},
		"GetAllSubmodelsValueOnly": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/$value",
			c.GetAllSubmodelsValueOnly,
		},
		"GetAllSubmodelsReference": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/$reference",
			c.GetAllSubmodelsReference,
		},
		"GetAllSubmodelsPath": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/$path",
			c.GetAllSubmodelsPath,
		},
		"GetAllSubmodelsRecentChanges": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/$recent-changes",
			c.GetAllSubmodelsRecentChanges,
		},
		"GetSubmodelById": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}",
			c.GetSubmodelByID,
		},
		"PutSubmodelById": Route{
			strings.ToUpper("Put"),
			c.contextPath + "/submodels/{submodelIdentifier}",
			c.PutSubmodelByID,
		},
		"DeleteSubmodelById": Route{
			strings.ToUpper("Delete"),
			c.contextPath + "/submodels/{submodelIdentifier}",
			c.DeleteSubmodelByID,
		},
		"PatchSubmodelById": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/submodels/{submodelIdentifier}",
			c.PatchSubmodelByID,
		},
		"GetSubmodelByIDMetadata": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/$metadata",
			c.GetSubmodelByIDMetadata,
		},
		"PatchSubmodelByIDMetadata": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/submodels/{submodelIdentifier}/$metadata",
			c.PatchSubmodelByIDMetadata,
		},
		"GetSubmodelByIDValueOnly": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/$value",
			c.GetSubmodelByIDValueOnly,
		},
		"PatchSubmodelByIDValueOnly": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/submodels/{submodelIdentifier}/$value",
			c.PatchSubmodelByIDValueOnly,
		},
		"GetSubmodelByIDReference": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/$reference",
			c.GetSubmodelByIDReference,
		},
		"GetSubmodelByIDPath": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/$path",
			c.GetSubmodelByIDPath,
		},
		"GetAllSubmodelElements": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements",
			c.GetAllSubmodelElements,
		},
		"PostSubmodelElementSubmodelRepo": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements",
			c.PostSubmodelElementSubmodelRepo,
		},
		"GetAllSubmodelElementsMetadataSubmodelRepo": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/$metadata",
			c.GetAllSubmodelElementsMetadataSubmodelRepo,
		},
		"GetAllSubmodelElementsValueOnlySubmodelRepo": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/$value",
			c.GetAllSubmodelElementsValueOnlySubmodelRepo,
		},
		"GetAllSubmodelElementsReferenceSubmodelRepo": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/$reference",
			c.GetAllSubmodelElementsReferenceSubmodelRepo,
		},
		"GetAllSubmodelElementsPathSubmodelRepo": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/$path",
			c.GetAllSubmodelElementsPathSubmodelRepo,
		},
		"GetSubmodelElementByPathSubmodelRepo": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}",
			c.GetSubmodelElementByPathSubmodelRepo,
		},
		"PutSubmodelElementByPathSubmodelRepo": Route{
			strings.ToUpper("Put"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}",
			c.PutSubmodelElementByPathSubmodelRepo,
		},
		"PostSubmodelElementByPathSubmodelRepo": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}",
			c.PostSubmodelElementByPathSubmodelRepo,
		},
		"DeleteSubmodelElementByPathSubmodelRepo": Route{
			strings.ToUpper("Delete"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}",
			c.DeleteSubmodelElementByPathSubmodelRepo,
		},
		"PatchSubmodelElementByPathSubmodelRepo": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}",
			c.PatchSubmodelElementByPathSubmodelRepo,
		},
		"GetSubmodelElementByPathMetadataSubmodelRepo": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$metadata",
			c.GetSubmodelElementByPathMetadataSubmodelRepo,
		},
		"PatchSubmodelElementByPathMetadataSubmodelRepo": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$metadata",
			c.PatchSubmodelElementByPathMetadataSubmodelRepo,
		},
		"GetSubmodelElementByPathValueOnlySubmodelRepo": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$value",
			c.GetSubmodelElementByPathValueOnlySubmodelRepo,
		},
		"PatchSubmodelElementByPathValueOnlySubmodelRepo": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$value",
			c.PatchSubmodelElementByPathValueOnlySubmodelRepo,
		},
		"GetSubmodelElementByPathReferenceSubmodelRepo": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$reference",
			c.GetSubmodelElementByPathReferenceSubmodelRepo,
		},
		"GetSubmodelElementByPathPathSubmodelRepo": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$path",
			c.GetSubmodelElementByPathPathSubmodelRepo,
		},
		"GetFileByPathSubmodelRepo": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/attachment",
			c.GetFileByPathSubmodelRepo,
		},
		"PutFileByPathSubmodelRepo": Route{
			strings.ToUpper("Put"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/attachment",
			c.PutFileByPathSubmodelRepo,
		},
		"DeleteFileByPathSubmodelRepo": Route{
			strings.ToUpper("Delete"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/attachment",
			c.DeleteFileByPathSubmodelRepo,
		},
		"InvokeOperationSubmodelRepo": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/invoke",
			c.InvokeOperationSubmodelRepo,
		},
		"InvokeOperationValueOnly": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/invoke/$value",
			c.InvokeOperationValueOnly,
		},
		"InvokeOperationAsync": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/invoke-async",
			c.InvokeOperationAsync,
		},
		"InvokeOperationAsyncValueOnly": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/invoke-async/$value",
			c.InvokeOperationAsyncValueOnly,
		},
		"GetOperationAsyncStatus": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/operation-status/{handleId}",
			c.GetOperationAsyncStatus,
		},
		"GetOperationAsyncResult": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/operation-results/{handleId}",
			c.GetOperationAsyncResult,
		},
		"GetOperationAsyncResultValueOnly": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/operation-results/{handleId}/$value",
			c.GetOperationAsyncResultValueOnly,
		},
		"GetSignedSubmodelByID": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/$signed",
			c.GetSignedSubmodelByID,
		},
		"PutSubmodelByIdSigned": Route{
			strings.ToUpper("Put"),
			c.contextPath + "/submodels/{submodelIdentifier}/$signed",
			c.PutSubmodelByID,
		},
		"PatchSubmodelByIdSigned": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/submodels/{submodelIdentifier}/$signed",
			c.PatchSubmodelByID,
		},
		"DeleteSubmodelByIdSigned": Route{
			strings.ToUpper("Delete"),
			c.contextPath + "/submodels/{submodelIdentifier}/$signed",
			c.DeleteSubmodelByID,
		},
		"GetSignedSubmodelByIDValueOnly": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/$value/$signed",
			c.GetSignedSubmodelByIDValueOnly,
		},
		"GetSubmodelByIdAndDate": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/submodels/{submodelIdentifier}/$history",
			c.GetSubmodelByIdAndDate,
		},
	}
}

// GetAllSubmodels - Returns all Submodels
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodels(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	if parameterErr := common.ValidateAPIEncodedQuery(query, "semanticId", 3072); parameterErr != nil {
		result := common.NewErrorResponse(parameterErr, http.StatusBadRequest, componentName, "GetAllSubmodels", "semanticId")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	var semanticIDParam string
	if query.Has("semanticId") {
		param := query.Get("semanticId")

		semanticIDParam = param
	}

	var idShortParam string
	if query.Has("idShort") {
		param := query.Get("idShort")

		idShortParam = param
	}

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodels", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodels", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	var extentParam string
	if query.Has("extent") {
		param := query.Get("extent")

		extentParam = param
	} else {
		param := "withoutBlobValue"
		extentParam = param
	}
	var createdFromParam time.Time
	if query.Has("createdFrom") {
		createdFromParam, err = parseTime(query.Get("createdFrom"))
		if err != nil {
			c.errorHandler(w, r, &ParsingError{Param: "createdFrom", Err: err}, nil)
			return
		}
	}
	var updatedFromParam time.Time
	if query.Has("updatedFrom") {
		updatedFromParam, err = parseTime(query.Get("updatedFrom"))
		if err != nil {
			c.errorHandler(w, r, &ParsingError{Param: "updatedFrom", Err: err}, nil)
			return
		}
	}
	result, err := c.service.GetAllSubmodels(r.Context(), semanticIDParam, idShortParam, limitParam, cursorParam, levelParam, extentParam, createdFromParam, updatedFromParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PostSubmodel - Creates a new Submodel
func (c *SubmodelRepositoryAPIAPIController) PostSubmodel(w http.ResponseWriter, r *http.Request) {
	// Read and unmarshal JSON to interface{} first
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	var jsonable interface{}
	if err := json.Unmarshal(bodyBytes, &jsonable); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	common.NormalizePayloadNullFields(jsonable)
	submodelParam, err := aasjsonization.SubmodelFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	result, err := c.service.PostSubmodel(r.Context(), submodelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		submodelID := submodelParam.ID()
		if submodelID != "" {
			location := c.buildSubmodelLocationFromRawId(r, submodelID)
			if location != "" {
				w.Header().Set("Location", location)
			}
		}
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelsMetadata - Returns the metadata attributes of all Submodels
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodelsMetadata(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	if parameterErr := common.ValidateAPIEncodedQuery(query, "semanticId", 3072); parameterErr != nil {
		result := common.NewErrorResponse(parameterErr, http.StatusBadRequest, componentName, "GetAllSubmodelsMetadata", "semanticId")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	var semanticIDParam string
	if query.Has("semanticId") {
		param := query.Get("semanticId")

		semanticIDParam = param
	}

	var idShortParam string
	if query.Has("idShort") {
		param := query.Get("idShort")

		idShortParam = param
	}

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelsMetadata", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelsMetadata", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	result, err := c.service.GetAllSubmodelsMetadata(r.Context(), semanticIDParam, idShortParam, limitParam, cursorParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelsValueOnly - Returns all Submodels in their ValueOnly representation
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodelsValueOnly(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	if parameterErr := common.ValidateAPIEncodedQuery(query, "semanticId", 3072); parameterErr != nil {
		result := common.NewErrorResponse(parameterErr, http.StatusBadRequest, componentName, "GetAllSubmodelsValueOnly", "semanticId")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	var semanticIDParam string
	if query.Has("semanticId") {
		param := query.Get("semanticId")

		semanticIDParam = param
	}

	var idShortParam string
	if query.Has("idShort") {
		param := query.Get("idShort")

		idShortParam = param
	}

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelsValueOnly", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelsValueOnly", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	var extentParam string
	if query.Has("extent") {
		param := query.Get("extent")

		extentParam = param
	} else {
		param := "withoutBlobValue"
		extentParam = param
	}
	result, err := c.service.GetAllSubmodelsValueOnly(r.Context(), semanticIDParam, idShortParam, limitParam, cursorParam, levelParam, extentParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelsReference - Returns the References for all Submodels
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodelsReference(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	if parameterErr := common.ValidateAPIEncodedQuery(query, "semanticId", 3072); parameterErr != nil {
		result := common.NewErrorResponse(parameterErr, http.StatusBadRequest, componentName, "GetAllSubmodelsReference", "semanticId")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	var semanticIDParam string
	if query.Has("semanticId") {
		param := query.Get("semanticId")

		semanticIDParam = param
	}

	var idShortParam string
	if query.Has("idShort") {
		param := query.Get("idShort")

		idShortParam = param
	}

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelsReference", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelsReference", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "core"
		levelParam = param
	}
	result, err := c.service.GetAllSubmodelsReference(r.Context(), semanticIDParam, idShortParam, limitParam, cursorParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelsPath - Returns all Submodels in the Path notation
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodelsPath(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	if parameterErr := common.ValidateAPIEncodedQuery(query, "semanticId", 3072); parameterErr != nil {
		result := common.NewErrorResponse(parameterErr, http.StatusBadRequest, componentName, "GetAllSubmodelsPath", "semanticId")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	var semanticIDParam string
	if query.Has("semanticId") {
		param := query.Get("semanticId")

		semanticIDParam = param
	}

	var idShortParam string
	if query.Has("idShort") {
		param := query.Get("idShort")

		idShortParam = param
	}

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelsPath", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelsPath", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	result, err := c.service.GetAllSubmodelsPath(r.Context(), semanticIDParam, idShortParam, limitParam, cursorParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByID - Returns a specific Submodel
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelByID(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	var extentParam string
	if query.Has("extent") {
		param := query.Get("extent")

		extentParam = param
	} else {
		param := "withoutBlobValue"
		extentParam = param
	}
	result, err := c.service.GetSubmodelByID(r.Context(), submodelIdentifierParam, levelParam, extentParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSignedSubmodelByID - Returns a specific Submodel
func (c *SubmodelRepositoryAPIAPIController) GetSignedSubmodelByID(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	result, err := c.service.GetSignedSubmodelByID(r.Context(), submodelIdentifierParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSignedSubmodelByIDValueOnly - Returns a specific Submodel in ValueOnly representation
func (c *SubmodelRepositoryAPIAPIController) GetSignedSubmodelByIDValueOnly(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	result, err := c.service.GetSignedSubmodelByIDValueOnly(r.Context(), submodelIdentifierParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelsRecentChanges - Returns information about all Submodels that have been changed recently
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodelsRecentChanges(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	var createdFromParam time.Time
	if query.Has("createdFrom") {
		createdFromParam, err = parseTime(query.Get("createdFrom"))
		if err != nil {
			c.errorHandler(w, r, &ParsingError{Param: "createdFrom", Err: err}, nil)
			return
		}
	}
	var updatedFromParam time.Time
	if query.Has("updatedFrom") {
		updatedFromParam, err = parseTime(query.Get("updatedFrom"))
		if err != nil {
			c.errorHandler(w, r, &ParsingError{Param: "updatedFrom", Err: err}, nil)
			return
		}
	}
	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelsRecentChanges", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelsRecentChanges", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	if parameterErr := common.ValidateAPIEncodedQuery(query, "semanticId", 3072); parameterErr != nil {
		result := common.NewErrorResponse(parameterErr, http.StatusBadRequest, componentName, "GetAllSubmodelsRecentChanges", "semanticId")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	result, err := c.service.GetAllSubmodelsRecentChanges(r.Context(), query.Get("semanticId"), query.Get("idShort"), createdFromParam, updatedFromParam, limitParam, cursorParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByIdAndDate - Returns a specific Submodel valid at a specific point in time
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelByIdAndDate(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	var dateParam time.Time
	if query.Has("date") {
		dateParam, err = parseTime(query.Get("date"))
		if err != nil {
			c.errorHandler(w, r, &ParsingError{Param: "date", Err: err}, nil)
			return
		}
	}
	levelParam := "deep"
	if query.Has("level") {
		levelParam = query.Get("level")
	}
	extentParam := "withoutBlobValue"
	if query.Has("extent") {
		extentParam = query.Get("extent")
	}

	result, err := c.service.GetSubmodelByIdAndDate(r.Context(), submodelIdentifierParam, levelParam, extentParam, dateParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PutSubmodelByID - Updates an existing Submodel
func (c *SubmodelRepositoryAPIAPIController) PutSubmodelByID(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	// Read and unmarshal JSON to interface{} first
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	var jsonable interface{}
	if err := json.Unmarshal(bodyBytes, &jsonable); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelParam, err := aasjsonization.SubmodelFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	result, err := c.service.PutSubmodelByID(r.Context(), submodelIdentifierParam, submodelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		location := c.buildSubmodelLocationFromEncodedIdentifier(r, submodelIdentifierParam)
		if location != "" {
			w.Header().Set("Location", location)
		}
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// DeleteSubmodelByID - Deletes a Submodel
func (c *SubmodelRepositoryAPIAPIController) DeleteSubmodelByID(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	result, err := c.service.DeleteSubmodelByID(r.Context(), submodelIdentifierParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelByID - Updates an existing Submodel
func (c *SubmodelRepositoryAPIAPIController) PatchSubmodelByID(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	// Read and unmarshal JSON to interface{} first
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	var jsonable interface{}
	if err := json.Unmarshal(bodyBytes, &jsonable); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	// Unlike POST and PUT, keep null fields: the SDK rejects them, so they are not ignored silently.
	submodelParam, err := aasjsonization.SubmodelFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "core"
		levelParam = param
	}
	result, err := c.service.PatchSubmodelByID(r.Context(), submodelIdentifierParam, submodelParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByIDMetadata - Returns the metadata attributes of a specific Submodel
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelByIDMetadata(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	result, err := c.service.GetSubmodelByIDMetadata(r.Context(), submodelIdentifierParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelByIDMetadata - Updates the metadata attributes of an existing Submodel
func (c *SubmodelRepositoryAPIAPIController) PatchSubmodelByIDMetadata(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	var jsonable any
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&jsonable); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	submodelMetadataParam, err := common.ParseSubmodelMetadataPayload(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	rawMetadataPayload, ok := jsonable.(map[string]any)
	if !ok {
		c.errorHandler(w, r, &ParsingError{Err: errors.New("metadata payload must be an object")}, nil)
		return
	}
	if err := model.AssertSubmodelMetadataRequired(submodelMetadataParam); err != nil {
		c.errorHandler(w, r, err, nil)
		return
	}
	if err := model.AssertSubmodelMetadataConstraints(submodelMetadataParam); err != nil {
		c.errorHandler(w, r, err, nil)
		return
	}
	ctxWithRawPatch := common.WithSubmodelMetadataPatch(r.Context(), rawMetadataPayload)
	result, err := c.service.PatchSubmodelByIDMetadata(ctxWithRawPatch, submodelIdentifierParam, submodelMetadataParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByIDValueOnly - Returns a specific Submodel in the ValueOnly representation
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelByIDValueOnly(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	var extentParam string
	if query.Has("extent") {
		param := query.Get("extent")

		extentParam = param
	} else {
		param := "withoutBlobValue"
		extentParam = param
	}
	result, err := c.service.GetSubmodelByIDValueOnly(r.Context(), submodelIdentifierParam, levelParam, extentParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelByIDValueOnly - Updates the values of an existing Submodel
func (c *SubmodelRepositoryAPIAPIController) PatchSubmodelByIDValueOnly(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	bodyParam, err := model.ParseSubmodelValueOnlyPayload(body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "core"
		levelParam = param
	}
	result, err := c.service.PatchSubmodelByIDValueOnly(r.Context(), submodelIdentifierParam, bodyParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByIDReference - Returns the Reference of a specific Submodel
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelByIDReference(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	result, err := c.service.GetSubmodelByIDReference(r.Context(), submodelIdentifierParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByIDPath - Returns a specific Submodel in the Path notation
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelByIDPath(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	result, err := c.service.GetSubmodelByIDPath(r.Context(), submodelIdentifierParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelElements - Returns all submodel elements including their hierarchy
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodelElements(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelElements", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelElements", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	var extentParam string
	if query.Has("extent") {
		param := query.Get("extent")

		extentParam = param
	} else {
		param := "withoutBlobValue"
		extentParam = param
	}
	result, err := c.service.GetAllSubmodelElements(r.Context(), submodelIdentifierParam, limitParam, cursorParam, levelParam, extentParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PostSubmodelElementSubmodelRepo - Creates a new submodel element
func (c *SubmodelRepositoryAPIAPIController) PostSubmodelElementSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	// Read and unmarshal JSON to interface{} first
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	// Unmarshal to generic map/interface
	var jsonable interface{}
	if err := json.Unmarshal(bodyBytes, &jsonable); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	// Use SDK's jsonization to deserialize into proper SDK type
	common.NormalizePayloadNullFields(jsonable)
	submodelElementParam, err := aasjsonization.SubmodelElementFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	if err := model.ValidateWithMode(
		c.verificationMode,
		"SMREPO-POSTSME-VERIFY",
		func(collector func(*aasverification.VerificationError) bool) {
			aasverification.Verify(submodelElementParam, collector)
		},
		func(message string) error {
			return &ParsingError{Err: fmt.Errorf("validation failed: %s", message)}
		},
	); err != nil {
		c.errorHandler(w, r, err, nil)
		return
	}
	result, err := c.service.PostSubmodelElementSubmodelRepo(r.Context(), submodelIdentifierParam, submodelElementParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		if idShort := submodelElementParam.IDShort(); idShort != nil && *idShort != "" {
			location := c.buildSubmodelElementLocationFromEncodedIdentifier(r, submodelIdentifierParam, *idShort)
			if location != "" {
				w.Header().Set("Location", location)
			}
		}
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelElementsMetadataSubmodelRepo - Returns the metadata attributes of all submodel elements including their hierarchy
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodelElementsMetadataSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelElementsMetadataSubmodelRepo", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelElementsMetadataSubmodelRepo", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	result, err := c.service.GetAllSubmodelElementsMetadataSubmodelRepo(r.Context(), submodelIdentifierParam, limitParam, cursorParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelElementsValueOnlySubmodelRepo - Returns all submodel elements including their hierarchy in the ValueOnly representation
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodelElementsValueOnlySubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelElementsValueOnlySubmodelRepo", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelElementsValueOnlySubmodelRepo", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	var extentParam string
	if query.Has("extent") {
		param := query.Get("extent")

		extentParam = param
	} else {
		param := "withoutBlobValue"
		extentParam = param
	}
	result, err := c.service.GetAllSubmodelElementsValueOnlySubmodelRepo(r.Context(), submodelIdentifierParam, limitParam, cursorParam, levelParam, extentParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelElementsReferenceSubmodelRepo - Returns the References of all submodel elements
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodelElementsReferenceSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelElementsReferenceSubmodelRepo", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelElementsReferenceSubmodelRepo", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "core"
		levelParam = param
	}
	result, err := c.service.GetAllSubmodelElementsReferenceSubmodelRepo(r.Context(), submodelIdentifierParam, limitParam, cursorParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelElementsPathSubmodelRepo - Returns all submodel elements including their hierarchy in the Path notation
func (c *SubmodelRepositoryAPIAPIController) GetAllSubmodelElementsPathSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelElementsPathSubmodelRepo", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "GetAllSubmodelElementsPathSubmodelRepo", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	result, err := c.service.GetAllSubmodelElementsPathSubmodelRepo(r.Context(), submodelIdentifierParam, limitParam, cursorParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelElementByPathSubmodelRepo - Returns a specific submodel element from the Submodel at a specified path
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelElementByPathSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	var extentParam string
	if query.Has("extent") {
		param := query.Get("extent")

		extentParam = param
	} else {
		param := "withoutBlobValue"
		extentParam = param
	}
	result, err := c.service.GetSubmodelElementByPathSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam, levelParam, extentParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PutSubmodelElementByPathSubmodelRepo - Updates an existing submodel element at a specified path within submodel elements hierarchy
func (c *SubmodelRepositoryAPIAPIController) PutSubmodelElementByPathSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}

	// Read and unmarshal JSON to interface{} first
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	// Unmarshal to generic map/interface
	var jsonable interface{}
	if err := json.Unmarshal(bodyBytes, &jsonable); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	// Use SDK's jsonization to deserialize into proper SDK type
	common.NormalizePayloadNullFields(jsonable)
	submodelElementParam, err := aasjsonization.SubmodelElementFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	if err := model.ValidateWithMode(
		c.verificationMode,
		"SMREPO-PUTSME-VERIFY",
		func(collector func(*aasverification.VerificationError) bool) {
			aasverification.Verify(submodelElementParam, collector)
		},
		func(message string) error {
			return &ParsingError{Err: fmt.Errorf("validation failed: %s", message)}
		},
	); err != nil {
		c.errorHandler(w, r, err, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	result, err := c.service.PutSubmodelElementByPathSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam, submodelElementParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		location := c.buildSubmodelElementLocationFromEncodedIdentifier(r, submodelIdentifierParam, idShortPathParam)
		if location != "" {
			w.Header().Set("Location", location)
		}
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PostSubmodelElementByPathSubmodelRepo - Creates a new submodel element at a specified path within submodel elements hierarchy
func (c *SubmodelRepositoryAPIAPIController) PostSubmodelElementByPathSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}

	// Read and unmarshal JSON to interface{} first
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	// Unmarshal to generic map/interface
	var jsonable interface{}
	if err := json.Unmarshal(bodyBytes, &jsonable); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	// Use SDK's jsonization to deserialize into proper SDK type
	common.NormalizePayloadNullFields(jsonable)
	submodelElementParam, err := aasjsonization.SubmodelElementFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	if err := model.ValidateWithMode(
		c.verificationMode,
		"SMREPO-POSTSMEBYPATH-VERIFY",
		func(collector func(*aasverification.VerificationError) bool) {
			aasverification.Verify(submodelElementParam, collector)
		},
		func(message string) error {
			return &ParsingError{Err: fmt.Errorf("validation failed: %s", message)}
		},
	); err != nil {
		c.errorHandler(w, r, err, nil)
		return
	}
	result, err := c.service.PostSubmodelElementByPathSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam, submodelElementParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		if childPath := result.CreatedSubmodelElementPath(idShortPathParam, submodelElementParam.IDShort()); childPath != "" {
			location := c.buildSubmodelElementLocationFromEncodedIdentifier(r, submodelIdentifierParam, childPath)
			if location != "" {
				w.Header().Set("Location", location)
			}
		}
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// DeleteSubmodelElementByPathSubmodelRepo - Deletes a submodel element at a specified path within the submodel elements hierarchy
func (c *SubmodelRepositoryAPIAPIController) DeleteSubmodelElementByPathSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	result, err := c.service.DeleteSubmodelElementByPathSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelElementByPathSubmodelRepo - Updates an existing SubmodelElement
func (c *SubmodelRepositoryAPIAPIController) PatchSubmodelElementByPathSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}

	// Read and unmarshal JSON to interface{} first
	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	// Unmarshal to generic map/interface
	var jsonable interface{}
	if err := json.Unmarshal(bodyBytes, &jsonable); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	// Use SDK's jsonization to deserialize into proper SDK type
	// Unlike POST and PUT, keep null fields: the SDK rejects them, so they are not ignored silently.
	submodelElementParam, err := aasjsonization.SubmodelElementFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	if err := model.ValidateWithMode(
		c.verificationMode,
		"SMREPO-PATCHSME-VERIFY",
		func(collector func(*aasverification.VerificationError) bool) {
			aasverification.Verify(submodelElementParam, collector)
		},
		func(message string) error {
			return &ParsingError{Err: fmt.Errorf("validation failed: %s", message)}
		},
	); err != nil {
		c.errorHandler(w, r, err, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "core"
		levelParam = param
	}
	result, err := c.service.PatchSubmodelElementByPathSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam, submodelElementParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelElementByPathMetadataSubmodelRepo - Returns the matadata attributes of a specific submodel element from the Submodel at a specified path
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelElementByPathMetadataSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	result, err := c.service.GetSubmodelElementByPathMetadataSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelElementByPathMetadataSubmodelRepo - Updates the metadata attributes an existing SubmodelElement
func (c *SubmodelRepositoryAPIAPIController) PatchSubmodelElementByPathMetadataSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	var jsonable any
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&jsonable); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	submodelElementMetadataParam, err := common.ParseSubmodelElementMetadataPayload(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	rawMetadataPayload, ok := jsonable.(map[string]any)
	if !ok {
		c.errorHandler(w, r, &ParsingError{Err: errors.New("metadata payload must be an object")}, nil)
		return
	}

	ctxWithRawPatch := common.WithSubmodelElementMetadataPatch(r.Context(), rawMetadataPayload)
	result, err := c.service.PatchSubmodelElementByPathMetadataSubmodelRepo(ctxWithRawPatch, submodelIdentifierParam, idShortPathParam, submodelElementMetadataParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelElementByPathValueOnlySubmodelRepo - Returns a specific submodel element from the Submodel at a specified path in the ValueOnly representation
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelElementByPathValueOnlySubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	var extentParam string
	if query.Has("extent") {
		param := query.Get("extent")

		extentParam = param
	} else {
		param := "withoutBlobValue"
		extentParam = param
	}
	result, err := c.service.GetSubmodelElementByPathValueOnlySubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam, levelParam, extentParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelElementByPathValueOnlySubmodelRepo - Updates the value of an existing SubmodelElement
func (c *SubmodelRepositoryAPIAPIController) PatchSubmodelElementByPathValueOnlySubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelElementValueParam, err := model.ParseValueOnlyPayload(body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "core"
		levelParam = param
	}
	result, err := c.service.PatchSubmodelElementByPathValueOnlySubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam, submodelElementValueParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelElementByPathReferenceSubmodelRepo - Returns the Reference of a specific submodel element from the Submodel at a specified path
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelElementByPathReferenceSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	result, err := c.service.GetSubmodelElementByPathReferenceSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelElementByPathPathSubmodelRepo - Returns a specific submodel element from the Submodel at a specified path in the Path notation
func (c *SubmodelRepositoryAPIAPIController) GetSubmodelElementByPathPathSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	var levelParam string
	if query.Has("level") {
		param := query.Get("level")

		levelParam = param
	} else {
		param := "deep"
		levelParam = param
	}
	result, err := c.service.GetSubmodelElementByPathPathSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam, levelParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetFileByPathSubmodelRepo - Downloads file content from a specific submodel element from the Submodel at a specified path
func (c *SubmodelRepositoryAPIAPIController) GetFileByPathSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	result, err := c.service.GetFileByPathSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PutFileByPathSubmodelRepo - Uploads file content to an existing submodel element at a specified path within submodel elements hierarchy
func (c *SubmodelRepositoryAPIAPIController) PutFileByPathSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	maxUploadSizeBytes := uploadMaxSizeFromRequestContext(r)
	r.Body = http.MaxBytesReader(w, r.Body, common.MultipartRequestSizeLimit(maxUploadSizeBytes))

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}

	var result model.ImplResponse
	err := HandleMultipartFileStream(r, "file", func(fileName string, contentType string, file io.Reader) error {
		var uploadErr error
		result, uploadErr = c.service.PutFileByPathSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam, fileName, contentType, file)
		return uploadErr
	})
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

func uploadMaxSizeFromRequestContext(r *http.Request) int64 {
	maxBytes := int64(128 << 20)
	if r == nil {
		return maxBytes
	}

	cfg, ok := common.ConfigFromContext(r.Context())
	if ok && cfg != nil && cfg.General.UploadMaxSizeBytes > 0 {
		return cfg.General.UploadMaxSizeBytes
	}

	return maxBytes
}

// DeleteFileByPathSubmodelRepo - Deletes file content of an existing submodel element at a specified path within submodel elements hierarchy
func (c *SubmodelRepositoryAPIAPIController) DeleteFileByPathSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	result, err := c.service.DeleteFileByPathSubmodelRepo(r.Context(), submodelIdentifierParam, idShortPathParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// InvokeOperationSubmodelRepo - Synchronously or asynchronously invokes an Operation at a specified path
func (c *SubmodelRepositoryAPIAPIController) InvokeOperationSubmodelRepo(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	var operationRequestParam model.OperationRequest
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&operationRequestParam); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	var asyncParam bool
	if query.Has("async") {
		param, err := parseBoolParameter(
			query.Get("async"),
			WithParse[bool](parseBool),
		)
		if err != nil {
			c.errorHandler(w, r, &ParsingError{Param: "async", Err: err}, nil)
			return
		}

		asyncParam = param
	} else {
		var param = false
		asyncParam = param
	}
	requestContext := common.WithAuthorizationHeader(r.Context(), r.Header.Get("Authorization"))
	result, err := c.service.InvokeOperationSubmodelRepo(requestContext, submodelIdentifierParam, idShortPathParam, operationRequestParam, asyncParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	result.Body = c.contextualizeOperationRedirect(r, result.Body)
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// InvokeOperationValueOnly - Synchronously or asynchronously invokes an Operation at a specified path
func (c *SubmodelRepositoryAPIAPIController) InvokeOperationValueOnly(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	var operationRequestValueOnlyParam model.OperationRequestValueOnly
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&operationRequestValueOnlyParam); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	var asyncParam bool
	if query.Has("async") {
		param, err := parseBoolParameter(
			query.Get("async"),
			WithParse[bool](parseBool),
		)
		if err != nil {
			c.errorHandler(w, r, &ParsingError{Param: "async", Err: err}, nil)
			return
		}

		asyncParam = param
	} else {
		var param = false
		asyncParam = param
	}
	requestContext := common.WithAuthorizationHeader(r.Context(), r.Header.Get("Authorization"))
	result, err := c.service.InvokeOperationValueOnly(requestContext, "", submodelIdentifierParam, idShortPathParam, operationRequestValueOnlyParam, asyncParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	result.Body = c.contextualizeOperationRedirect(r, result.Body)
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// InvokeOperationAsync - Asynchronously invokes an Operation at a specified path
func (c *SubmodelRepositoryAPIAPIController) InvokeOperationAsync(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	var operationRequestParam model.OperationRequest
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&operationRequestParam); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	requestContext := common.WithAuthorizationHeader(r.Context(), r.Header.Get("Authorization"))
	result, err := c.service.InvokeOperationAsync(requestContext, submodelIdentifierParam, idShortPathParam, operationRequestParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	result.Body = c.contextualizeOperationRedirect(r, result.Body)
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// InvokeOperationAsyncValueOnly - Asynchronously invokes an Operation at a specified path
func (c *SubmodelRepositoryAPIAPIController) InvokeOperationAsyncValueOnly(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	var operationRequestValueOnlyParam model.OperationRequestValueOnly
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&operationRequestValueOnlyParam); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	if err := model.AssertOperationRequestAsyncValueOnlyRequired(operationRequestValueOnlyParam); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	requestContext := common.WithAuthorizationHeader(r.Context(), r.Header.Get("Authorization"))
	result, err := c.service.InvokeOperationAsyncValueOnly(requestContext, "", submodelIdentifierParam, idShortPathParam, operationRequestValueOnlyParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	result.Body = c.contextualizeOperationRedirect(r, result.Body)
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetOperationAsyncStatus - Returns the status of an asynchronously invoked Operation
func (c *SubmodelRepositoryAPIAPIController) GetOperationAsyncStatus(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	handleIDParam := chi.URLParam(r, "handleId")
	if handleIDParam == "" {
		c.errorHandler(w, r, &RequiredError{"handleId"}, nil)
		return
	}
	result, err := c.service.GetOperationAsyncStatus(r.Context(), submodelIdentifierParam, idShortPathParam, handleIDParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	result.Body = c.contextualizeOperationRedirect(r, result.Body)
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetOperationAsyncResult - Returns the Operation result of an asynchronously invoked Operation
func (c *SubmodelRepositoryAPIAPIController) GetOperationAsyncResult(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	handleIDParam := chi.URLParam(r, "handleId")
	if handleIDParam == "" {
		c.errorHandler(w, r, &RequiredError{"handleId"}, nil)
		return
	}
	result, err := c.service.GetOperationAsyncResult(r.Context(), submodelIdentifierParam, idShortPathParam, handleIDParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetOperationAsyncResultValueOnly - Returns the Operation result of an asynchronously invoked Operation
func (c *SubmodelRepositoryAPIAPIController) GetOperationAsyncResultValueOnly(w http.ResponseWriter, r *http.Request) {
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}
	idShortPathParam, idShortPathErr := routedIDShortPath(r)
	if idShortPathErr != nil {
		c.errorHandler(w, r, idShortPathErr, nil)
		return
	}
	handleIDParam := chi.URLParam(r, "handleId")
	if handleIDParam == "" {
		c.errorHandler(w, r, &RequiredError{"handleId"}, nil)
		return
	}
	result, err := c.service.GetOperationAsyncResultValueOnly(r.Context(), submodelIdentifierParam, idShortPathParam, handleIDParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

const componentName = "SubmodelRepository"

// QuerySubmodels - Returns all Submodels that match the input query
func (c *SubmodelRepositoryAPIAPIController) QuerySubmodels(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		slog.ErrorContext(r.Context(), "submodel query parameter parsing failed", "error.code", "SUBMODELREPOSITORYAPI-QUERYSUBMODELS-PARSEQUERY", "error", err)
		result := common.NewErrorResponse(
			err,
			http.StatusBadRequest,
			componentName,
			"QuerySubmodels",
			"query",
		)
		err := EncodeJSONResponse(result.Body, &result.Code, w)
		if err != nil {
			c.errorHandler(w, r, err, nil)
		}
		return
	}
	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "QuerySubmodels", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, componentName, "QuerySubmodels", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	var queryParam grammar.Query
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&queryParam); err != nil && !errors.Is(err, io.EOF) {
		slog.ErrorContext(r.Context(), "Error in QuerySubmodels: decode body", "error.code", "SUBMODELREPOSITORYAPI-QUERYSUBMODELS-DECODEBODY", "error", err, "component", componentName)
		result := common.NewErrorResponse(
			err,
			http.StatusBadRequest,
			componentName,
			"QuerySubmodels",
			"RequestBody",
		)
		err := EncodeJSONResponse(result.Body, &result.Code, w)
		if err != nil {
			c.errorHandler(w, r, err, nil)
		}
		return
	}
	if err := grammar.AssertQueryRequired(queryParam); err != nil {
		slog.ErrorContext(r.Context(), "Error in QuerySubmodels: required validation failed", "error.code", "SUBMODELREPOSITORYAPI-QUERYSUBMODELS-VALIDATEREQUIRED", "error", err, "component", componentName)
		result := common.NewErrorResponse(
			err,
			http.StatusBadRequest,
			componentName,
			"QuerySubmodels",
			"RequestBody",
		)
		err := EncodeJSONResponse(result.Body, &result.Code, w)
		if err != nil {
			c.errorHandler(w, r, err, nil)
		}
		return
	}
	if err := grammar.AssertQueryConstraints(queryParam); err != nil {
		slog.ErrorContext(r.Context(), "Error in QuerySubmodels: constraints validation failed", "error.code", "SUBMODELREPOSITORYAPI-QUERYSUBMODELS-VALIDATECONSTRAINTS", "error", err, "component", componentName)
		result := common.NewErrorResponse(
			err,
			http.StatusBadRequest,
			componentName,
			"QuerySubmodels",
			"RequestBody",
		)
		err := EncodeJSONResponse(result.Body, &result.Code, w)
		if err != nil {
			c.errorHandler(w, r, err, nil)
		}
		return
	}
	result, err := c.service.QuerySubmodels(r.Context(), limitParam, cursorParam, queryParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		slog.ErrorContext(r.Context(), "submodel query execution failed", "error.code", "SUBMODELREPOSITORYAPI-QUERYSUBMODELS-EXECUTESERVICE", "error", err)
		c.errorHandler(w, r, err, &result)
		return
	}
	// If no error, encode the body and the result code
	err = EncodeJSONResponse(result.Body, &result.Code, w)
	if err != nil {
		slog.ErrorContext(r.Context(), "submodel query response encoding failed", "error.code", "SUBMODELREPOSITORYAPI-QUERYSUBMODELS-ENCODERESPONSE", "error", err)
		c.errorHandler(w, r, err, nil)
		return
	}
}
