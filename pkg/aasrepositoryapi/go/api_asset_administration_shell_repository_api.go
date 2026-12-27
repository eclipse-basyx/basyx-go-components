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
 * DotAAS Part 2 | HTTP/REST | Asset Administration Shell Repository Service Specification
 *
 * The Full Profile of the Asset Administration Shell Repository Service Specification as part of the [Specification of the Asset Administration Shell: Part 2](https://industrialdigitaltwin.org/en/content-hub/aasspecifications).   Copyright: Industrial Digital Twin Association (IDTA) 2025
 *
 * API version: V3.2.0
 * Contact: info@idtwin.org
 */

// Package openapi provides the generated HTTP controller and routing bindings
// for the Asset Administration Shell Repository API.
package openapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	aasjsonization "github.com/FriedJannik/aas-go-sdk/jsonization"
	aastypes "github.com/FriedJannik/aas-go-sdk/types"
	aasverification "github.com/FriedJannik/aas-go-sdk/verification"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	"github.com/go-chi/chi/v5"
)

// AssetAdministrationShellRepositoryAPIAPIController binds http requests to an api service and writes the service results to the http response
type AssetAdministrationShellRepositoryAPIAPIController struct {
	service            AssetAdministrationShellRepositoryAPIAPIServicer
	errorHandler       ErrorHandler
	contextPath        string
	strictVerification string
}

// AssetAdministrationShellRepositoryAPIAPIOption for how the controller is set up.
type AssetAdministrationShellRepositoryAPIAPIOption func(*AssetAdministrationShellRepositoryAPIAPIController)

// WithAssetAdministrationShellRepositoryAPIAPIErrorHandler inject ErrorHandler into controller
func WithAssetAdministrationShellRepositoryAPIAPIErrorHandler(h ErrorHandler) AssetAdministrationShellRepositoryAPIAPIOption {
	return func(c *AssetAdministrationShellRepositoryAPIAPIController) {
		c.errorHandler = h
	}
}

// NewAssetAdministrationShellRepositoryAPIAPIController creates a default api controller
func NewAssetAdministrationShellRepositoryAPIAPIController(s AssetAdministrationShellRepositoryAPIAPIServicer, contextPath string, strictVerification string, opts ...AssetAdministrationShellRepositoryAPIAPIOption) *AssetAdministrationShellRepositoryAPIAPIController {
	controller := &AssetAdministrationShellRepositoryAPIAPIController{
		service:            s,
		errorHandler:       DefaultErrorHandler,
		contextPath:        contextPath,
		strictVerification: strictVerification,
	}

	for _, opt := range opts {
		opt(controller)
	}

	return controller
}

// Routes returns all the api routes for the AssetAdministrationShellRepositoryAPIAPIController
func (c *AssetAdministrationShellRepositoryAPIAPIController) Routes() Routes {
	return Routes{
		"QueryAssetAdministrationShells": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/query/shells",
			c.QueryAssetAdministrationShells,
		},
		"GetAllAssetAdministrationShells": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells",
			c.GetAllAssetAdministrationShells,
		},
		"PostAssetAdministrationShell": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/shells",
			c.PostAssetAdministrationShell,
		},
		"GetAllAssetAdministrationShellsReference": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/$reference",
			c.GetAllAssetAdministrationShellsReference,
		},
		"GetAssetAdministrationShellById": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}",
			c.GetAssetAdministrationShellById,
		},
		"PutAssetAdministrationShellById": Route{
			strings.ToUpper("Put"),
			c.contextPath + "/shells/{aasIdentifier}",
			c.PutAssetAdministrationShellById,
		},
		"DeleteAssetAdministrationShellById": Route{
			strings.ToUpper("Delete"),
			c.contextPath + "/shells/{aasIdentifier}",
			c.DeleteAssetAdministrationShellById,
		},
		"GetAssetAdministrationShellByIdReferenceAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/$reference",
			c.GetAssetAdministrationShellByIdReferenceAasRepository,
		},
		"GetAssetInformationAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/asset-information",
			c.GetAssetInformationAasRepository,
		},
		"PutAssetInformationAasRepository": Route{
			strings.ToUpper("Put"),
			c.contextPath + "/shells/{aasIdentifier}/asset-information",
			c.PutAssetInformationAasRepository,
		},
		"GetThumbnailAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/asset-information/thumbnail",
			c.GetThumbnailAasRepository,
		},
		"PutThumbnailAasRepository": Route{
			strings.ToUpper("Put"),
			c.contextPath + "/shells/{aasIdentifier}/asset-information/thumbnail",
			c.PutThumbnailAasRepository,
		},
		"DeleteThumbnailAasRepository": Route{
			strings.ToUpper("Delete"),
			c.contextPath + "/shells/{aasIdentifier}/asset-information/thumbnail",
			c.DeleteThumbnailAasRepository,
		},
		"GetAllSubmodelReferencesAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodel-refs",
			c.GetAllSubmodelReferencesAasRepository,
		},
		"PostSubmodelReferenceAasRepository": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/shells/{aasIdentifier}/submodel-refs",
			c.PostSubmodelReferenceAasRepository,
		},
		"DeleteSubmodelReferenceAasRepository": Route{
			strings.ToUpper("Delete"),
			c.contextPath + "/shells/{aasIdentifier}/submodel-refs/{submodelIdentifier}",
			c.DeleteSubmodelReferenceAasRepository,
		},
		"GetSubmodelByIdAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}",
			c.GetSubmodelByIdAasRepository,
		},
		"PutSubmodelByIdAasRepository": Route{
			strings.ToUpper("Put"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}",
			c.PutSubmodelByIdAasRepository,
		},
		"DeleteSubmodelByIdAasRepository": Route{
			strings.ToUpper("Delete"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}",
			c.DeleteSubmodelByIdAasRepository,
		},
		"PatchSubmodelAasRepository": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}",
			c.PatchSubmodelAasRepository,
		},
		"GetSubmodelByIdMetadataAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/$metadata",
			c.GetSubmodelByIdMetadataAasRepository,
		},
		"PatchSubmodelByIdMetadataAasRepository": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/$metadata",
			c.PatchSubmodelByIdMetadataAasRepository,
		},
		"GetSubmodelByIdValueOnlyAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/$value",
			c.GetSubmodelByIdValueOnlyAasRepository,
		},
		"PatchSubmodelByIdValueOnlyAasRepository": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/$value",
			c.PatchSubmodelByIdValueOnlyAasRepository,
		},
		"GetSubmodelByIdReferenceAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/$reference",
			c.GetSubmodelByIdReferenceAasRepository,
		},
		"GetSubmodelByIdPathAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/$path",
			c.GetSubmodelByIdPathAasRepository,
		},
		"GetAllSubmodelElementsAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements",
			c.GetAllSubmodelElementsAasRepository,
		},
		"PostSubmodelElementAasRepository": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements",
			c.PostSubmodelElementAasRepository,
		},
		"GetAllSubmodelElementsMetadataAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/$metadata",
			c.GetAllSubmodelElementsMetadataAasRepository,
		},
		"GetAllSubmodelElementsValueOnlyAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/$value",
			c.GetAllSubmodelElementsValueOnlyAasRepository,
		},
		"GetAllSubmodelElementsReferenceAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/$reference",
			c.GetAllSubmodelElementsReferenceAasRepository,
		},
		"GetAllSubmodelElementsPathAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/$path",
			c.GetAllSubmodelElementsPathAasRepository,
		},
		"GetSubmodelElementByPathAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}",
			c.GetSubmodelElementByPathAasRepository,
		},
		"PutSubmodelElementByPathAasRepository": Route{
			strings.ToUpper("Put"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}",
			c.PutSubmodelElementByPathAasRepository,
		},
		"PostSubmodelElementByPathAasRepository": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}",
			c.PostSubmodelElementByPathAasRepository,
		},
		"DeleteSubmodelElementByPathAasRepository": Route{
			strings.ToUpper("Delete"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}",
			c.DeleteSubmodelElementByPathAasRepository,
		},
		"PatchSubmodelElementValueByPathAasRepository": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}",
			c.PatchSubmodelElementValueByPathAasRepository,
		},
		"GetSubmodelElementByPathMetadataAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$metadata",
			c.GetSubmodelElementByPathMetadataAasRepository,
		},
		"PatchSubmodelElementValueByPathMetadata": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$metadata",
			c.PatchSubmodelElementValueByPathMetadata,
		},
		"GetSubmodelElementByPathValueOnlyAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$value",
			c.GetSubmodelElementByPathValueOnlyAasRepository,
		},
		"PatchSubmodelElementValueByPathValueOnly": Route{
			strings.ToUpper("Patch"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$value",
			c.PatchSubmodelElementValueByPathValueOnly,
		},
		"GetSubmodelElementByPathReferenceAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$reference",
			c.GetSubmodelElementByPathReferenceAasRepository,
		},
		"GetSubmodelElementByPathPathAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/$path",
			c.GetSubmodelElementByPathPathAasRepository,
		},
		"GetFileByPathAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/attachment",
			c.GetFileByPathAasRepository,
		},
		"PutFileByPathAasRepository": Route{
			strings.ToUpper("Put"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/attachment",
			c.PutFileByPathAasRepository,
		},
		"DeleteFileByPathAasRepository": Route{
			strings.ToUpper("Delete"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/attachment",
			c.DeleteFileByPathAasRepository,
		},
		"InvokeOperationAasRepository": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/invoke",
			c.InvokeOperationAasRepository,
		},
		"InvokeOperationValueOnlyAasRepository": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/invoke/$value",
			c.InvokeOperationValueOnlyAasRepository,
		},
		"InvokeOperationAsyncAasRepository": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/invoke-async",
			c.InvokeOperationAsyncAasRepository,
		},
		"InvokeOperationAsyncValueOnlyAasRepository": Route{
			strings.ToUpper("Post"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/invoke-async/$value",
			c.InvokeOperationAsyncValueOnlyAasRepository,
		},
		"GetOperationAsyncStatusAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/operation-status/{handleId}",
			c.GetOperationAsyncStatusAasRepository,
		},
		"GetOperationAsyncResultAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/operation-results/{handleId}",
			c.GetOperationAsyncResultAasRepository,
		},
		"GetOperationAsyncResultValueOnlyAasRepository": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/{idShortPath}/operation-results/{handleId}/$value",
			c.GetOperationAsyncResultValueOnlyAasRepository,
		},
		"GetAllAssetAdministrationShellsRecentChanges": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/$recent-changes",
			c.GetAllAssetAdministrationShellsRecentChanges,
		},
		"GetAssetAdministrationShellByIdSigned": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/$signed",
			c.GetAssetAdministrationShellByIdSigned,
		},
		"GetAssetAdministrationShellVersionByIdAndDate": Route{
			strings.ToUpper("Get"),
			c.contextPath + "/shells/{aasIdentifier}/$history",
			c.GetAssetAdministrationShellVersionByIdAndDate,
		},
	}
}

// QueryAssetAdministrationShells - Returns all Asset Administration Shells that match the input query
func (c *AssetAdministrationShellRepositoryAPIAPIController) QueryAssetAdministrationShells(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		result := common.NewErrorResponse(err, http.StatusBadRequest, "AASREPO", "QueryAssetAdministrationShells", "query")
		if encodeErr := EncodeJSONResponse(result.Body, &result.Code, w); encodeErr != nil {
			c.errorHandler(w, r, encodeErr, nil)
		}
		return
	}

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "QueryAssetAdministrationShells", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "QueryAssetAdministrationShells", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	var queryParam grammar.Query
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(&queryParam); err != nil && !errors.Is(err, io.EOF) {
		result := common.NewErrorResponse(err, http.StatusBadRequest, "AASREPO", "QueryAssetAdministrationShells", "RequestBody")
		if encodeErr := EncodeJSONResponse(result.Body, &result.Code, w); encodeErr != nil {
			c.errorHandler(w, r, encodeErr, nil)
		}
		return
	}

	if err := grammar.AssertQueryRequired(queryParam); err != nil {
		result := common.NewErrorResponse(err, http.StatusBadRequest, "AASREPO", "QueryAssetAdministrationShells", "RequestBody")
		if encodeErr := EncodeJSONResponse(result.Body, &result.Code, w); encodeErr != nil {
			c.errorHandler(w, r, encodeErr, nil)
		}
		return
	}

	if err := grammar.AssertQueryConstraints(queryParam); err != nil {
		result := common.NewErrorResponse(err, http.StatusBadRequest, "AASREPO", "QueryAssetAdministrationShells", "RequestBody")
		if encodeErr := EncodeJSONResponse(result.Body, &result.Code, w); encodeErr != nil {
			c.errorHandler(w, r, encodeErr, nil)
		}
		return
	}

	result, err := c.service.QueryAssetAdministrationShells(r.Context(), limitParam, cursorParam, queryParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllAssetAdministrationShells - Returns all Asset Administration Shells
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAllAssetAdministrationShells(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	assetIdsParam := query["assetIds"]
	idShortParam := query.Get("idShort")

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllAssetAdministrationShells", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllAssetAdministrationShells", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	createdFromParam, updatedFromParam, timeErr := parseAASListTimes(query)
	if timeErr != nil {
		c.errorHandler(w, r, timeErr, nil)
		return
	}

	result, err := c.listShells(r.Context(), assetIdsParam, idShortParam, limitParam, cursorParam, createdFromParam, updatedFromParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PostAssetAdministrationShell - Creates a new Asset Administration Shell
func (c *AssetAdministrationShellRepositoryAPIAPIController) PostAssetAdministrationShell(w http.ResponseWriter, r *http.Request) {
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
	aasParam, err := aasjsonization.AssetAdministrationShellFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	result, err := c.service.PostAssetAdministrationShell(r.Context(), aasParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		shellID := aasParam.ID()
		if shellID != "" {
			location := c.buildShellLocationFromRawId(r, shellID)
			if location != "" {
				w.Header().Set("Location", location)
			}
		}
	}

	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllAssetAdministrationShellsReference - Returns References to all Asset Administration Shells
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAllAssetAdministrationShellsReference(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	assetIdsParam := query["assetIds"]
	idShortParam := query.Get("idShort")

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllAssetAdministrationShellsReference", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllAssetAdministrationShellsReference", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	createdFromParam, updatedFromParam, timeErr := parseAASListTimes(query)
	if timeErr != nil {
		c.errorHandler(w, r, timeErr, nil)
		return
	}

	result, err := c.service.GetAllAssetAdministrationShellsReference(r.Context(), assetIdsParam, idShortParam, limitParam, cursorParam, createdFromParam, updatedFromParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

type aasListTimeFilterServicer interface {
	GetAllAssetAdministrationShellsWithTimeFilters(context.Context, []string, string, int32, string, *AASListTimeCutoff, *AASListTimeCutoff) (model.ImplResponse, error)
}

func (c *AssetAdministrationShellRepositoryAPIAPIController) listShells(ctx context.Context, assetIDs []string, idShort string, limit int32, cursor string, createdFrom, updatedFrom *AASListTimeCutoff) (model.ImplResponse, error) {
	if service, ok := c.service.(aasListTimeFilterServicer); ok {
		return service.GetAllAssetAdministrationShellsWithTimeFilters(ctx, assetIDs, idShort, limit, cursor, createdFrom, updatedFrom)
	}
	return c.service.GetAllAssetAdministrationShells(ctx, assetIDs, idShort, limit, cursor, timeFilterValue(createdFrom), timeFilterValue(updatedFrom))
}

func timeFilterValue(value *AASListTimeCutoff) time.Time {
	if value == nil {
		return time.Time{}
	}
	return value.Time()
}

func parseAASListTimes(query url.Values) (*AASListTimeCutoff, *AASListTimeCutoff, error) {
	var timestamps [2]*AASListTimeCutoff
	for index, name := range []string{"createdFrom", "updatedFrom"} {
		if !query.Has(name) {
			continue
		}
		value := query.Get(name)
		if strings.TrimSpace(value) == "" {
			return nil, nil, &ParsingError{Param: name, Err: errors.New("expected a date-time value")}
		}
		parsed, err := common.ParsePreciseISO8601DateTime(value)
		if err != nil {
			return nil, nil, &ParsingError{Param: name, Err: err}
		}
		timestamps[index] = &parsed
	}
	return timestamps[0], timestamps[1], nil
}

// GetAssetAdministrationShellById - Returns a specific Asset Administration Shell
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAssetAdministrationShellById(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	result, err := c.service.GetAssetAdministrationShellById(r.Context(), aasIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PutAssetAdministrationShellById - Creates or updates an existing Asset Administration Shell
func (c *AssetAdministrationShellRepositoryAPIAPIController) PutAssetAdministrationShellById(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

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
	aasParam, err := aasjsonization.AssetAdministrationShellFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	result, err := c.service.PutAssetAdministrationShellById(r.Context(), aasIdentifierParam, aasParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		location := c.buildShellLocationFromEncodedIdentifier(r, aasIdentifierParam)
		if location != "" {
			w.Header().Set("Location", location)
		}
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// DeleteAssetAdministrationShellById - Deletes an Asset Administration Shell
func (c *AssetAdministrationShellRepositoryAPIAPIController) DeleteAssetAdministrationShellById(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	result, err := c.service.DeleteAssetAdministrationShellById(r.Context(), aasIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAssetAdministrationShellByIdReferenceAasRepository - Returns a specific Asset Administration Shell as a Reference
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAssetAdministrationShellByIdReferenceAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	result, err := c.service.GetAssetAdministrationShellByIdReferenceAasRepository(r.Context(), aasIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAssetInformationAasRepository - Returns the Asset Information
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAssetInformationAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	result, err := c.service.GetAssetInformationAasRepository(r.Context(), aasIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PutAssetInformationAasRepository - Updates the Asset Information
func (c *AssetAdministrationShellRepositoryAPIAPIController) PutAssetInformationAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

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
	assetInformationParam, err := aasjsonization.AssetInformationFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	result, err := c.service.PutAssetInformationAasRepository(r.Context(), aasIdentifierParam, assetInformationParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetThumbnailAasRepository -
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetThumbnailAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	result, err := c.service.GetThumbnailAasRepository(r.Context(), aasIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PutThumbnailAasRepository -
func (c *AssetAdministrationShellRepositoryAPIAPIController) PutThumbnailAasRepository(w http.ResponseWriter, r *http.Request) {
	maxUploadSizeBytes := uploadMaxSizeFromRequestContext(r)
	r.Body = http.MaxBytesReader(w, r.Body, common.MultipartRequestSizeLimit(maxUploadSizeBytes))

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	var result model.ImplResponse
	err := HandleMultipartFileStream(r, "file", func(fileName string, contentType string, file io.Reader) error {
		var uploadErr error
		result, uploadErr = c.service.PutThumbnailAasRepository(r.Context(), aasIdentifierParam, fileName, contentType, file)
		return uploadErr
	})
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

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

// DeleteThumbnailAasRepository -
func (c *AssetAdministrationShellRepositoryAPIAPIController) DeleteThumbnailAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	result, err := c.service.DeleteThumbnailAasRepository(r.Context(), aasIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelReferencesAasRepository - Returns all submodel references
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAllSubmodelReferencesAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	query := r.URL.Query()
	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelReferencesAasRepository", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelReferencesAasRepository", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	result, err := c.service.GetAllSubmodelReferencesAasRepository(r.Context(), aasIdentifierParam, limitParam, cursorParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PostSubmodelReferenceAasRepository - Creates a submodel reference at the Asset Administration Shell
func (c *AssetAdministrationShellRepositoryAPIAPIController) PostSubmodelReferenceAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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
	common.NormalizePayloadNullFields(jsonable)
	refParam, err := aasjsonization.ReferenceFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	result, err := c.service.PostSubmodelReferenceAasRepository(r.Context(), aasIdentifierParam, refParam)
	// If an error occurred, encode the error with the status code
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		location := c.buildSubmodelReferencesLocation(r, aasIdentifierParam)
		if location != "" {
			w.Header().Set("Location", location)
		}
	}

	// If no error, encode the body and the result code
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// DeleteSubmodelReferenceAasRepository - Deletes the submodel reference from the Asset Administration Shell. Does not delete the submodel itself!
func (c *AssetAdministrationShellRepositoryAPIAPIController) DeleteSubmodelReferenceAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	result, err := c.service.DeleteSubmodelReferenceAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByIdAasRepository - Returns the Submodel
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetSubmodelByIdAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	query := r.URL.Query()
	levelParam := query.Get("level")
	extentParam := query.Get("extent")

	result, err := c.service.GetSubmodelByIdAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		levelParam,
		extentParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PutSubmodelByIdAasRepository - Creates or updates the Submodel
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PutSubmodelByIdAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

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

	result, err := c.service.PutSubmodelByIdAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		submodelParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		location := c.buildSubmodelLocationFromEncodedIdentifier(r, aasIdentifierParam, submodelIdentifierParam)
		if location != "" {
			w.Header().Set("Location", location)
		}
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// DeleteSubmodelByIdAasRepository - Deletes the submodel from the Asset Administration Shell and the Repository.
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) DeleteSubmodelByIdAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	result, err := c.service.DeleteSubmodelByIdAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelAasRepository - Updates the Submodel
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PatchSubmodelAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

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

	levelParam := ""
	if query.Has("level") {
		levelParam = query.Get("level")
	} else {
		levelParam = "core"
	}

	result, err := c.service.PatchSubmodelAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam, submodelParam, levelParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByIdMetadataAasRepository - Returns the Submodel's metadata elements
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetSubmodelByIdMetadataAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	result, err := c.service.GetSubmodelByIdMetadataAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelByIdMetadataAasRepository - Updates the metadata attributes of the Submodel
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PatchSubmodelByIdMetadataAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}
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
	result, err := c.service.PatchSubmodelByIdMetadataAasRepository(ctxWithRawPatch, aasIdentifierParam, submodelIdentifierParam, submodelMetadataParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByIdValueOnlyAasRepository - Returns the Submodel's ValueOnly representation
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetSubmodelByIdValueOnlyAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	levelParam := ""
	if query.Has("level") {
		levelParam = query.Get("level")
	} else {
		levelParam = "deep"
	}

	extentParam := ""
	if query.Has("extent") {
		extentParam = query.Get("extent")
	} else {
		extentParam = "withoutBlobValue"
	}

	result, err := c.service.GetSubmodelByIdValueOnlyAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam, levelParam, extentParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelByIdValueOnlyAasRepository - Updates the values of the Submodel
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PatchSubmodelByIdValueOnlyAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	levelParam := ""
	if query.Has("level") {
		levelParam = query.Get("level")
	} else {
		levelParam = "core"
	}

	result, err := c.service.PatchSubmodelByIdValueOnlyAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam, bodyParam, levelParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByIdReferenceAasRepository - Returns the Submodel as a Reference
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetSubmodelByIdReferenceAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}
	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	result, err := c.service.GetSubmodelByIdReferenceAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelByIdPathAasRepository - Returns the elements of this submodel in path notation.
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetSubmodelByIdPathAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	query := r.URL.Query()
	levelParam := query.Get("level")

	result, err := c.service.GetSubmodelByIdPathAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		levelParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelElementsAasRepository - Returns all submodel elements including their hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAllSubmodelElementsAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelElementsAasRepository", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelElementsAasRepository", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	levelParam := "deep"
	if query.Has("level") {
		levelParam = query.Get("level")
	}

	extentParam := "withoutBlobValue"
	if query.Has("extent") {
		extentParam = query.Get("extent")
	}

	result, err := c.service.GetAllSubmodelElementsAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		limitParam,
		cursorParam,
		levelParam,
		extentParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PostSubmodelElementAasRepository - Creates a new submodel element
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PostSubmodelElementAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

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
	submodelElementParam, err := aasjsonization.SubmodelElementFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	if err = c.validateSubmodelElementWithMode(submodelElementParam, "AASREPO-POSTSME-VERIFY"); err != nil {
		c.errorHandler(w, r, err, nil)
		return
	}

	result, err := c.service.PostSubmodelElementAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam, submodelElementParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		if idShort := submodelElementParam.IDShort(); idShort != nil && *idShort != "" {
			location := c.buildSubmodelElementLocationFromEncodedIdentifier(r, aasIdentifierParam, submodelIdentifierParam, *idShort)
			if location != "" {
				w.Header().Set("Location", location)
			}
		}
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelElementsMetadataAasRepository - Returns all submodel elements including their hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAllSubmodelElementsMetadataAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelElementsMetadataAasRepository", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelElementsMetadataAasRepository", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	result, err := c.service.GetAllSubmodelElementsMetadataAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		limitParam,
		cursorParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelElementsValueOnlyAasRepository - Returns all submodel elements including their hierarchy in the ValueOnly representation
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAllSubmodelElementsValueOnlyAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelElementsValueOnlyAasRepository", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelElementsValueOnlyAasRepository", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	levelParam := "deep"
	if query.Has("level") {
		levelParam = query.Get("level")
	}

	result, err := c.service.GetAllSubmodelElementsValueOnlyAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		limitParam,
		cursorParam,
		levelParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelElementsReferenceAasRepository - Returns all submodel elements as a list of References
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAllSubmodelElementsReferenceAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelElementsReferenceAasRepository", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelElementsReferenceAasRepository", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	levelParam := "core"
	if query.Has("level") {
		levelParam = query.Get("level")
	}

	result, err := c.service.GetAllSubmodelElementsReferenceAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		limitParam,
		cursorParam,
		levelParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllSubmodelElementsPathAasRepository - Returns all submodel elements including their hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAllSubmodelElementsPathAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	submodelIdentifierParam := chi.URLParam(r, "submodelIdentifier")
	if submodelIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"submodelIdentifier"}, nil)
		return
	}

	query := r.URL.Query()

	limitParam, paginationErr := common.ParseAPILimit(r.Context(), query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelElementsPathAasRepository", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllSubmodelElementsPathAasRepository", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	levelParam := query.Get("level")
	extentParam := query.Get("extent")

	result, err := c.service.GetAllSubmodelElementsPathAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		limitParam,
		cursorParam,
		levelParam,
		extentParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelElementByPathAasRepository - Returns a specific submodel element from the Submodel at a specified path
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetSubmodelElementByPathAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	levelParam := "deep"
	if query.Has("level") {
		levelParam = query.Get("level")
	}

	extentParam := "withoutBlobValue"
	if query.Has("extent") {
		extentParam = query.Get("extent")
	}

	result, err := c.service.GetSubmodelElementByPathAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		levelParam,
		extentParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PutSubmodelElementByPathAasRepository - Creates or updates an existing submodel element at a specified path within submodel elements hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PutSubmodelElementByPathAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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
	submodelElementParam, err := aasjsonization.SubmodelElementFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	if err = c.validateSubmodelElementWithMode(submodelElementParam, "AASREPO-PUTSMEBYPATH-VERIFY"); err != nil {
		c.errorHandler(w, r, err, nil)
		return
	}

	result, err := c.service.PutSubmodelElementByPathAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam, idShortPathParam, submodelElementParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		location := c.buildSubmodelElementLocationFromEncodedIdentifier(r, aasIdentifierParam, submodelIdentifierParam, idShortPathParam)
		if location != "" {
			w.Header().Set("Location", location)
		}
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PostSubmodelElementByPathAasRepository - Creates a new submodel element at a specified path within submodel elements hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PostSubmodelElementByPathAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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
	submodelElementParam, err := aasjsonization.SubmodelElementFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	if err = c.validateSubmodelElementWithMode(submodelElementParam, "AASREPO-POSTSMEBYPATH-VERIFY"); err != nil {
		c.errorHandler(w, r, err, nil)
		return
	}

	result, err := c.service.PostSubmodelElementByPathAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam, idShortPathParam, submodelElementParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	if result.Code == http.StatusCreated {
		if childPath := result.CreatedSubmodelElementPath(idShortPathParam, submodelElementParam.IDShort()); childPath != "" {
			location := c.buildSubmodelElementLocationFromEncodedIdentifier(r, aasIdentifierParam, submodelIdentifierParam, childPath)
			if location != "" {
				w.Header().Set("Location", location)
			}
		}
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// DeleteSubmodelElementByPathAasRepository - Deletes a submodel element at a specified path within the submodel elements hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) DeleteSubmodelElementByPathAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	result, err := c.service.DeleteSubmodelElementByPathAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam, idShortPathParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelElementValueByPathAasRepository - Updates an existing submodel element value at a specified path within submodel elements hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PatchSubmodelElementValueByPathAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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
	submodelElementParam, err := aasjsonization.SubmodelElementFromJsonable(jsonable)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	if err = c.validateSubmodelElementWithMode(submodelElementParam, "AASREPO-PATCHSMEVALUEBYPATH-VERIFY"); err != nil {
		c.errorHandler(w, r, err, nil)
		return
	}

	levelParam := "core"
	if query.Has("level") {
		levelParam = query.Get("level")
	}

	result, err := c.service.PatchSubmodelElementValueByPathAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		submodelElementParam,
		levelParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelElementByPathMetadataAasRepository - Returns the metadata attributes if a specific submodel element from the Submodel at a specified path
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetSubmodelElementByPathMetadataAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	result, err := c.service.GetSubmodelElementByPathMetadataAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam, idShortPathParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

func (c *AssetAdministrationShellRepositoryAPIAPIController) validateSubmodelElementWithMode(submodelElementParam aastypes.ISubmodelElement, warningContext string) error {
	return model.ValidateWithMode(
		model.VerificationMode(c.strictVerification),
		warningContext,
		func(collector func(*aasverification.VerificationError) bool) {
			aasverification.Verify(submodelElementParam, collector)
		},
		func(message string) error {
			return &ParsingError{Err: fmt.Errorf("validation failed: %s", message)}
		},
	)
}

// PatchSubmodelElementValueByPathMetadata - Updates the metadata attributes of an existing submodel element value at a specified path within submodel elements hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PatchSubmodelElementValueByPathMetadata(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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
	result, err := c.service.PatchSubmodelElementValueByPathMetadata(
		ctxWithRawPatch,
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		submodelElementMetadataParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelElementByPathValueOnlyAasRepository - Returns a specific submodel element from the Submodel at a specified path in the ValueOnly representation
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetSubmodelElementByPathValueOnlyAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	levelParam := "deep"
	if query.Has("level") {
		levelParam = query.Get("level")
	}

	extentParam := "withoutBlobValue"
	if query.Has("extent") {
		extentParam = query.Get("extent")
	}

	result, err := c.service.GetSubmodelElementByPathValueOnlyAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		levelParam,
		extentParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PatchSubmodelElementValueByPathValueOnly - Updates the value of an existing submodel element value at a specified path within submodel elements hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PatchSubmodelElementValueByPathValueOnly(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	bodyBytes, err := io.ReadAll(r.Body)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	submodelElementValueParam, err := model.ParseValueOnlyPayload(bodyBytes)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	levelParam := "core"
	if query.Has("level") {
		levelParam = query.Get("level")
	}

	result, err := c.service.PatchSubmodelElementValueByPathValueOnly(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		submodelElementValueParam,
		levelParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelElementByPathReferenceAasRepository - Returns the Reference of a specific submodel element from the Submodel at a specified path
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetSubmodelElementByPathReferenceAasRepository(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	levelParam := "core"
	if query.Has("level") {
		levelParam = query.Get("level")
	}

	result, err := c.service.GetSubmodelElementByPathReferenceAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		levelParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetSubmodelElementByPathPathAasRepository - Returns a specific submodel element from the Submodel at a specified path in the Path notation
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetSubmodelElementByPathPathAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	query := r.URL.Query()
	levelParam := query.Get("level")

	result, err := c.service.GetSubmodelElementByPathPathAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		levelParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetFileByPathAasRepository - Downloads file content from a specific submodel element from the Submodel at a specified path
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetFileByPathAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	result, err := c.service.GetFileByPathAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam, idShortPathParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// PutFileByPathAasRepository - Uploads file content to an existing submodel element at a specified path within submodel elements hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) PutFileByPathAasRepository(w http.ResponseWriter, r *http.Request) {
	maxUploadSizeBytes := uploadMaxSizeFromRequestContext(r)
	r.Body = http.MaxBytesReader(w, r.Body, common.MultipartRequestSizeLimit(maxUploadSizeBytes))

	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	var result model.ImplResponse
	err := HandleMultipartFileStream(r, "file", func(fileName string, contentType string, file io.Reader) error {
		var uploadErr error
		result, uploadErr = c.service.PutFileByPathAasRepository(
			r.Context(),
			aasIdentifierParam,
			submodelIdentifierParam,
			idShortPathParam,
			fileName,
			contentType,
			file,
		)
		return uploadErr
	})
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// DeleteFileByPathAasRepository - Deletes file content of an existing submodel element at a specified path within submodel elements hierarchy
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) DeleteFileByPathAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	result, err := c.service.DeleteFileByPathAasRepository(r.Context(), aasIdentifierParam, submodelIdentifierParam, idShortPathParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// InvokeOperationAasRepository - Synchronously invokes an Operation at a specified path
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) InvokeOperationAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	requestContext := common.WithAuthorizationHeader(r.Context(), r.Header.Get("Authorization"))
	result, err := c.service.InvokeOperationAasRepository(
		requestContext,
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		operationRequestParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// InvokeOperationValueOnlyAasRepository - Synchronously invokes an Operation at a specified path
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) InvokeOperationValueOnlyAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	requestContext := common.WithAuthorizationHeader(r.Context(), r.Header.Get("Authorization"))
	result, err := c.service.InvokeOperationValueOnlyAasRepository(
		requestContext,
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		operationRequestValueOnlyParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// InvokeOperationAsyncAasRepository - Asynchronously invokes an Operation at a specified path
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) InvokeOperationAsyncAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	requestContext := common.WithAuthorizationHeader(r.Context(), r.Header.Get("Authorization"))
	result, err := c.service.InvokeOperationAsyncAasRepository(
		requestContext,
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		operationRequestParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	result.Body = c.contextualizeOperationRedirect(r, result.Body)
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// InvokeOperationAsyncValueOnlyAasRepository - Asynchronously invokes an Operation at a specified path
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) InvokeOperationAsyncValueOnlyAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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
	if err := model.AssertOperationRequestAsyncValueOnlyRequired(operationRequestValueOnlyParam); err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}

	requestContext := common.WithAuthorizationHeader(r.Context(), r.Header.Get("Authorization"))
	result, err := c.service.InvokeOperationAsyncValueOnlyAasRepository(
		requestContext,
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		operationRequestValueOnlyParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	result.Body = c.contextualizeOperationRedirect(r, result.Body)
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetOperationAsyncStatusAasRepository - Returns the Operation status of an asynchronous invoked Operation
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetOperationAsyncStatusAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	handleIDParam := chi.URLParam(r, "handleId")
	if handleIDParam == "" {
		c.errorHandler(w, r, &RequiredError{"handleId"}, nil)
		return
	}

	result, err := c.service.GetOperationAsyncStatusAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		handleIDParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	result.Body = c.contextualizeOperationRedirect(r, result.Body)
	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetOperationAsyncResultAasRepository - Returns the Operation result of an asynchronous invoked Operation
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetOperationAsyncResultAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	handleIDParam := chi.URLParam(r, "handleId")
	if handleIDParam == "" {
		c.errorHandler(w, r, &RequiredError{"handleId"}, nil)
		return
	}

	result, err := c.service.GetOperationAsyncResultAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		handleIDParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetOperationAsyncResultValueOnlyAasRepository - Returns the ValueOnly notation of the Operation result of an asynchronous invoked Operation
// nolint:revive
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetOperationAsyncResultValueOnlyAasRepository(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	handleIDParam := chi.URLParam(r, "handleId")
	if handleIDParam == "" {
		c.errorHandler(w, r, &RequiredError{"handleId"}, nil)
		return
	}

	result, err := c.service.GetOperationAsyncResultValueOnlyAasRepository(
		r.Context(),
		aasIdentifierParam,
		submodelIdentifierParam,
		idShortPathParam,
		handleIDParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAllAssetAdministrationShellsRecentChanges - Returns information about all Asset Administration Shells that have been changed recently
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAllAssetAdministrationShellsRecentChanges(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	assetIdsParam := query["assetIds"]
	idShortParam := query.Get("idShort")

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
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllAssetAdministrationShellsRecentChanges", "limit")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}

	cursorParam, paginationErr := common.ParseAPICursor(query)
	if paginationErr != nil {
		result := common.NewErrorResponse(paginationErr, http.StatusBadRequest, "AASREPO", "GetAllAssetAdministrationShellsRecentChanges", "cursor")
		_ = EncodeJSONResponse(result.Body, &result.Code, w)
		return
	}
	result, err := c.service.GetAllAssetAdministrationShellsRecentChanges(
		r.Context(),
		assetIdsParam,
		idShortParam,
		createdFromParam,
		updatedFromParam,
		limitParam,
		cursorParam,
	)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAssetAdministrationShellByIdSigned - Returns a specific Asset Administration Shell as a JWS string
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAssetAdministrationShellByIdSigned(w http.ResponseWriter, r *http.Request) {
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
		return
	}

	result, err := c.service.GetAssetAdministrationShellByIdSigned(r.Context(), aasIdentifierParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}

// GetAssetAdministrationShellVersionByIdAndDate - Returns a specific Asset Administration Shell valid at a specific point in time
func (c *AssetAdministrationShellRepositoryAPIAPIController) GetAssetAdministrationShellVersionByIdAndDate(w http.ResponseWriter, r *http.Request) {
	query, err := parseQuery(r.URL.RawQuery)
	if err != nil {
		c.errorHandler(w, r, &ParsingError{Err: err}, nil)
		return
	}
	aasIdentifierParam := chi.URLParam(r, "aasIdentifier")
	if aasIdentifierParam == "" {
		c.errorHandler(w, r, &RequiredError{"aasIdentifier"}, nil)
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

	result, err := c.service.GetAssetAdministrationShellVersionByIdAndDate(r.Context(), aasIdentifierParam, dateParam)
	if err != nil {
		c.errorHandler(w, r, err, &result)
		return
	}

	_ = EncodeJSONResponse(result.Body, &result.Code, w)
}
