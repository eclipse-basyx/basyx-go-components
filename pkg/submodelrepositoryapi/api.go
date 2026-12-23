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

// Package openapi Submodel Repository API
package openapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
)

// DescriptionAPIAPIRouter defines the required methods for binding the api requests to a responses for the DescriptionAPIAPI
// The DescriptionAPIAPIRouter implementation should parse necessary information from the http request,
// pass the data to a DescriptionAPIAPIServicer to perform the required actions, then write the service results to the http response.
type DescriptionAPIAPIRouter interface {
	GetSelfDescription(http.ResponseWriter, *http.Request)
}

// SerializationAPIAPIRouter defines the required methods for binding the api requests to a responses for the SerializationAPIAPI
// The SerializationAPIAPIRouter implementation should parse necessary information from the http request,
// pass the data to a SerializationAPIAPIServicer to perform the required actions, then write the service results to the http response.
type SerializationAPIAPIRouter interface {
	GenerateSerializationByIds(http.ResponseWriter, *http.Request)
}

// SubmodelRepositoryAPIAPIRouter defines the required methods for binding the api requests to a responses for the SubmodelRepositoryAPIAPI
// The SubmodelRepositoryAPIAPIRouter implementation should parse necessary information from the http request,
// pass the data to a SubmodelRepositoryAPIAPIServicer to perform the required actions, then write the service results to the http response.
type SubmodelRepositoryAPIAPIRouter interface {
	QuerySubmodels(http.ResponseWriter, *http.Request)
	GetAllSubmodels(http.ResponseWriter, *http.Request)
	PostSubmodel(http.ResponseWriter, *http.Request)
	GetAllSubmodelsMetadata(http.ResponseWriter, *http.Request)
	GetAllSubmodelsValueOnly(http.ResponseWriter, *http.Request)
	GetAllSubmodelsReference(http.ResponseWriter, *http.Request)
	GetAllSubmodelsPath(http.ResponseWriter, *http.Request)
	GetAllSubmodelsRecentChanges(http.ResponseWriter, *http.Request)
	GetSubmodelByID(http.ResponseWriter, *http.Request)
	PutSubmodelByID(http.ResponseWriter, *http.Request)
	DeleteSubmodelByID(http.ResponseWriter, *http.Request)
	PatchSubmodelByID(http.ResponseWriter, *http.Request)
	GetSubmodelByIDMetadata(http.ResponseWriter, *http.Request)
	PatchSubmodelByIDMetadata(http.ResponseWriter, *http.Request)
	GetSubmodelByIDValueOnly(http.ResponseWriter, *http.Request)
	PatchSubmodelByIDValueOnly(http.ResponseWriter, *http.Request)
	GetSubmodelByIDReference(http.ResponseWriter, *http.Request)
	GetSubmodelByIDPath(http.ResponseWriter, *http.Request)
	GetAllSubmodelElements(http.ResponseWriter, *http.Request)
	PostSubmodelElementSubmodelRepo(http.ResponseWriter, *http.Request)
	GetAllSubmodelElementsMetadataSubmodelRepo(http.ResponseWriter, *http.Request)
	GetAllSubmodelElementsValueOnlySubmodelRepo(http.ResponseWriter, *http.Request)
	GetAllSubmodelElementsReferenceSubmodelRepo(http.ResponseWriter, *http.Request)
	GetAllSubmodelElementsPathSubmodelRepo(http.ResponseWriter, *http.Request)
	GetSubmodelElementByPathSubmodelRepo(http.ResponseWriter, *http.Request)
	PutSubmodelElementByPathSubmodelRepo(http.ResponseWriter, *http.Request)
	PostSubmodelElementByPathSubmodelRepo(http.ResponseWriter, *http.Request)
	DeleteSubmodelElementByPathSubmodelRepo(http.ResponseWriter, *http.Request)
	PatchSubmodelElementByPathSubmodelRepo(http.ResponseWriter, *http.Request)
	GetSubmodelElementByPathMetadataSubmodelRepo(http.ResponseWriter, *http.Request)
	PatchSubmodelElementByPathMetadataSubmodelRepo(http.ResponseWriter, *http.Request)
	GetSubmodelElementByPathValueOnlySubmodelRepo(http.ResponseWriter, *http.Request)
	PatchSubmodelElementByPathValueOnlySubmodelRepo(http.ResponseWriter, *http.Request)
	GetSubmodelElementByPathReferenceSubmodelRepo(http.ResponseWriter, *http.Request)
	GetSubmodelElementByPathPathSubmodelRepo(http.ResponseWriter, *http.Request)
	GetFileByPathSubmodelRepo(http.ResponseWriter, *http.Request)
	PutFileByPathSubmodelRepo(http.ResponseWriter, *http.Request)
	DeleteFileByPathSubmodelRepo(http.ResponseWriter, *http.Request)
	InvokeOperationSubmodelRepo(http.ResponseWriter, *http.Request)
	InvokeOperationValueOnly(http.ResponseWriter, *http.Request)
	InvokeOperationAsync(http.ResponseWriter, *http.Request)
	InvokeOperationAsyncValueOnly(http.ResponseWriter, *http.Request)
	GetOperationAsyncStatus(http.ResponseWriter, *http.Request)
	GetOperationAsyncResult(http.ResponseWriter, *http.Request)
	GetOperationAsyncResultValueOnly(http.ResponseWriter, *http.Request)
	GetSubmodelByIdAndDate(http.ResponseWriter, *http.Request)
}

// DescriptionAPIAPIServicer defines the api actions for the DescriptionAPIAPI service
// This interface intended to stay up to date with the openapi yaml used to generate it,
// while the service implementation can be ignored with the .openapi-generator-ignore file
// and updated with the logic required for the API.
type DescriptionAPIAPIServicer interface {
	GetSelfDescription(context.Context) (model.ImplResponse, error)
}

// SerializationAPIAPIServicer defines the api actions for the SerializationAPIAPI service
// This interface intended to stay up to date with the openapi yaml used to generate it,
// while the service implementation can be ignored with the .openapi-generator-ignore file
// and updated with the logic required for the API.
type SerializationAPIAPIServicer interface {
	GenerateSerializationByIds(context.Context, []string, []string, bool) (model.ImplResponse, error)
}

// SubmodelRepositoryAPIAPIServicer defines the api actions for the SubmodelRepositoryAPIAPI service
// This interface intended to stay up to date with the openapi yaml used to generate it,
// while the service implementation can be ignored with the .openapi-generator-ignore file
// and updated with the logic required for the API.
type SubmodelRepositoryAPIAPIServicer interface {
	QuerySubmodels(context.Context, int32, string, grammar.Query) (model.ImplResponse, error)
	GetAllSubmodels(context.Context, string, string, int32, string, string, string, time.Time, time.Time) (model.ImplResponse, error)
	PostSubmodel(context.Context, types.ISubmodel) (model.ImplResponse, error)
	GetAllSubmodelsMetadata(context.Context, string, string, int32, string) (model.ImplResponse, error)
	GetAllSubmodelsValueOnly(context.Context, string, string, int32, string, string, string) (model.ImplResponse, error)
	GetAllSubmodelsReference(context.Context, string, string, int32, string, string) (model.ImplResponse, error)
	GetAllSubmodelsPath(context.Context, string, string, int32, string, string) (model.ImplResponse, error)
	GetSubmodelByID(context.Context, string, string, string) (model.ImplResponse, error)
	GetSignedSubmodelByID(context.Context, string) (model.ImplResponse, error)
	GetSignedSubmodelByIDValueOnly(context.Context, string) (model.ImplResponse, error)
	GetSubmodelByIdAndDate(context.Context, string, string, string, time.Time) (model.ImplResponse, error)
	GetAllSubmodelsRecentChanges(context.Context, string, string, time.Time, time.Time, int32, string) (model.ImplResponse, error)
	PutSubmodelByID(context.Context, string, types.ISubmodel) (model.ImplResponse, error)
	DeleteSubmodelByID(context.Context, string) (model.ImplResponse, error)
	PatchSubmodelByID(context.Context, string, types.ISubmodel, string) (model.ImplResponse, error)
	GetSubmodelByIDMetadata(context.Context, string) (model.ImplResponse, error)
	PatchSubmodelByIDMetadata(context.Context, string, model.SubmodelMetadata) (model.ImplResponse, error)
	GetSubmodelByIDValueOnly(context.Context, string, string, string) (model.ImplResponse, error)
	PatchSubmodelByIDValueOnly(context.Context, string, map[string]json.RawMessage, string) (model.ImplResponse, error)
	GetSubmodelByIDReference(context.Context, string) (model.ImplResponse, error)
	GetSubmodelByIDPath(context.Context, string, string) (model.ImplResponse, error)
	GetAllSubmodelElements(context.Context, string, int32, string, string, string) (model.ImplResponse, error)
	PostSubmodelElementSubmodelRepo(context.Context, string, types.ISubmodelElement) (model.ImplResponse, error)
	GetAllSubmodelElementsMetadataSubmodelRepo(context.Context, string, int32, string) (model.ImplResponse, error)
	GetAllSubmodelElementsValueOnlySubmodelRepo(context.Context, string, int32, string, string, string) (model.ImplResponse, error)
	GetAllSubmodelElementsReferenceSubmodelRepo(context.Context, string, int32, string, string) (model.ImplResponse, error)
	GetAllSubmodelElementsPathSubmodelRepo(context.Context, string, int32, string, string) (model.ImplResponse, error)
	GetSubmodelElementByPathSubmodelRepo(context.Context, string, string, string, string) (model.ImplResponse, error)
	PutSubmodelElementByPathSubmodelRepo(context.Context, string, string, types.ISubmodelElement, string) (model.ImplResponse, error)
	PostSubmodelElementByPathSubmodelRepo(context.Context, string, string, types.ISubmodelElement) (model.ImplResponse, error)
	DeleteSubmodelElementByPathSubmodelRepo(context.Context, string, string) (model.ImplResponse, error)
	PatchSubmodelElementByPathSubmodelRepo(context.Context, string, string, types.ISubmodelElement, string) (model.ImplResponse, error)
	GetSubmodelElementByPathMetadataSubmodelRepo(context.Context, string, string) (model.ImplResponse, error)
	PatchSubmodelElementByPathMetadataSubmodelRepo(context.Context, string, string, model.SubmodelElementMetadata) (model.ImplResponse, error)
	GetSubmodelElementByPathValueOnlySubmodelRepo(context.Context, string, string, string, string) (model.ImplResponse, error)
	PatchSubmodelElementByPathValueOnlySubmodelRepo(context.Context, string, string, json.RawMessage, string) (model.ImplResponse, error)
	GetSubmodelElementByPathReferenceSubmodelRepo(context.Context, string, string) (model.ImplResponse, error)
	GetSubmodelElementByPathPathSubmodelRepo(context.Context, string, string, string) (model.ImplResponse, error)
	GetFileByPathSubmodelRepo(context.Context, string, string) (model.ImplResponse, error)
	PutFileByPathSubmodelRepo(context.Context, string, string, string, string, io.Reader) (model.ImplResponse, error)
	DeleteFileByPathSubmodelRepo(context.Context, string, string) (model.ImplResponse, error)
	InvokeOperationSubmodelRepo(context.Context, string, string, model.OperationRequest, bool) (model.ImplResponse, error)
	InvokeOperationValueOnly(context.Context, string, string, string, model.OperationRequestValueOnly, bool) (model.ImplResponse, error)
	InvokeOperationAsync(context.Context, string, string, model.OperationRequest) (model.ImplResponse, error)
	InvokeOperationAsyncValueOnly(context.Context, string, string, string, model.OperationRequestValueOnly) (model.ImplResponse, error)
	GetOperationAsyncStatus(context.Context, string, string, string) (model.ImplResponse, error)
	GetOperationAsyncResult(context.Context, string, string, string) (model.ImplResponse, error)
	GetOperationAsyncResultValueOnly(context.Context, string, string, string) (model.ImplResponse, error)
}
