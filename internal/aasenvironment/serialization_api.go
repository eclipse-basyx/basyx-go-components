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

package aasenvironment

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/binarycontent"
	commonmodel "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/go-chi/chi/v5"
)

// RegisterSerializationAPI registers GET /serialization on the supplied router.
//
// Parameters:
//   - r: Router receiving the serialization route.
//   - service: Business service used to build serialized environment responses.
func RegisterSerializationAPI(r chi.Router, service SerializationService) {
	api := &serializationAPI{service: service}
	r.Get("/serialization", api.GenerateSerializationByIDs)
}

// NewRepositoryUploadStager creates the stager a standalone repository shares
// between its staged uploads and serializations, so that together they keep
// one database connection free for repository work, as in the AAS Environment.
//
// Parameters:
//   - db: Writer pool of the shared BaSyx database.
//
// Returns:
//   - common.UploadStager: Connection-reserved stager backed by db.
func NewRepositoryUploadStager(db *sql.DB) common.UploadStager {
	return common.NewConnectionReservedUploadStager(binarycontent.NewStager(db), db.Stats().MaxOpenConnections, 1)
}

// RegisterRepositorySerializationAPI registers GET /serialization for a
// standalone repository. The repository reads shells, submodels and concept
// descriptions from the BaSyx database it shares with the other repositories.
//
// Parameters:
//   - r: Router receiving the serialization route.
//   - persistence: Shared database bundle with the AAS, submodel and concept
//     description repository backends set.
//   - stager: Stager from NewRepositoryUploadStager.
func RegisterRepositorySerializationAPI(r chi.Router, persistence *Persistence, stager common.UploadStager) {
	RegisterSerializationAPI(r, NewSerializationAPIService(persistence, stager))
}

// SerializationService defines serialization business logic without HTTP dependencies.
type SerializationService interface {
	GenerateSerializationByIds(ctx context.Context, aasIDs []string, submodelIDs []string, includeConceptDescriptions bool) (commonmodel.ImplResponse, error)
}

type serializationAPI struct {
	service SerializationService
}

func (a *serializationAPI) GenerateSerializationByIDs(w http.ResponseWriter, r *http.Request) {
	if a == nil || a.service == nil {
		writeSerializationError(w, http.StatusInternalServerError, errors.New("serialization service is required"), "AASENV-SERIALIZATIONAPI-NILSERVICE")
		return
	}

	query := r.URL.Query()
	aasIDsParam := parseSerializationStringArrayQueryParam(query["aasIds"])
	submodelIDsParam := parseSerializationStringArrayQueryParam(query["submodelIds"])

	includeConceptDescriptionsParam := true
	if query.Has("includeConceptDescriptions") {
		parsedIncludeConceptDescriptions, parseErr := parseSerializationBoolQueryParam(query.Get("includeConceptDescriptions"))
		if parseErr != nil {
			writeSerializationError(w, http.StatusBadRequest, parseErr, "AASENV-SERIALIZATIONAPI-PARSEINCLUDECDS")
			return
		}
		includeConceptDescriptionsParam = parsedIncludeConceptDescriptions
	}

	requestContext := common.WithAcceptHeader(r.Context(), r.Header.Get("Accept"))
	result, err := a.service.GenerateSerializationByIds(requestContext, aasIDsParam, submodelIDsParam, includeConceptDescriptionsParam)
	if err != nil {
		writeSerializationError(w, http.StatusInternalServerError, err, "AASENV-SERIALIZATIONAPI-HANDLER")
		return
	}

	switch fileDownload := result.Body.(type) {
	case SerializationFileDownload:
		writeSerializationFileDownload(w, result.Code, fileDownload)
		return
	case *SerializationFileDownload:
		if fileDownload != nil {
			writeSerializationFileDownload(w, result.Code, *fileDownload)
			return
		}
	}

	if encodeErr := commonmodel.EncodeJSONResponse(result.Body, &result.Code, w); encodeErr != nil {
		writeSerializationError(w, http.StatusInternalServerError, encodeErr, "AASENV-SERIALIZATIONAPI-ENCODERESPONSE")
	}
}

func writeSerializationFileDownload(w http.ResponseWriter, status int, payload SerializationFileDownload) {
	if payload.Close != nil {
		defer func() {
			if err := payload.Close(); err != nil {
				slog.Error("response cleanup failed", "error.code", "AASENV-SERIALIZATIONAPI-CLOSE", "error", err)
			}
		}()
	}
	commonmodel.SetSafeDownloadHeaders(w.Header(), payload.Filename, payload.ContentType)
	if status <= 0 {
		status = http.StatusOK
	}
	w.WriteHeader(status)
	if payload.WriteTo == nil {
		slog.Error("response stream missing", "error.code", "AASENV-SERIALIZATIONAPI-NILWRITER")
		return
	}
	if err := payload.WriteTo(w); err != nil {
		slog.Error("response stream failed", "error.code", "AASENV-SERIALIZATIONAPI-STREAM", "error", err)
	}
}

func writeSerializationError(w http.ResponseWriter, status int, err error, info string) {
	_ = common.WriteErrorResponse(w, err, status, "AASENV", "SerializationAPI", info)
}

func parseSerializationBoolQueryParam(value string) (bool, error) {
	if value == "" {
		return false, nil
	}

	return strconv.ParseBool(value)
}

func parseSerializationStringArrayQueryParam(values []string) []string {
	if len(values) == 0 {
		return nil
	}

	result := make([]string, 0, len(values))
	for _, value := range values {
		for _, item := range strings.Split(value, ",") {
			trimmed := strings.TrimSpace(item)
			if trimmed == "" {
				continue
			}
			result = append(result, trimmed)
		}
	}

	if len(result) == 0 {
		return nil
	}

	return result
}
