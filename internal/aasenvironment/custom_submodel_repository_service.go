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
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	commonmodel "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	submodelrepositoryapi "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/api"
	submodelrepositorydb "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence"
)

// CustomSubmodelRepositoryService is a pass-through stub for future combined logic.
type CustomSubmodelRepositoryService struct {
	*submodelrepositoryapi.SubmodelRepositoryAPIAPIService
	persistence                                 *Persistence
	syncConfig                                  RegistrySyncConfig
	enableReferencingAASDescriptorEmbeddingSync bool
}

// NewCustomSubmodelRepositoryService creates a new pass-through submodel repository decorator.
func NewCustomSubmodelRepositoryService(
	base *submodelrepositoryapi.SubmodelRepositoryAPIAPIService,
	persistence *Persistence,
	syncConfig RegistrySyncConfig,
) *CustomSubmodelRepositoryService {
	return NewCustomSubmodelRepositoryServiceWithAASDescriptorEmbeddingSync(
		base,
		persistence,
		syncConfig,
		syncConfig.AASRegistryIntegration,
	)
}

// NewCustomSubmodelRepositoryServiceWithAASDescriptorEmbeddingSync creates a submodel repository decorator with explicit AAS descriptor embedding sync behavior.
func NewCustomSubmodelRepositoryServiceWithAASDescriptorEmbeddingSync(
	base *submodelrepositoryapi.SubmodelRepositoryAPIAPIService,
	persistence *Persistence,
	syncConfig RegistrySyncConfig,
	enableReferencingAASDescriptorEmbeddingSync bool,
) *CustomSubmodelRepositoryService {
	return &CustomSubmodelRepositoryService{
		SubmodelRepositoryAPIAPIService: base,
		persistence:                     persistence,
		syncConfig:                      syncConfig,
		enableReferencingAASDescriptorEmbeddingSync: enableReferencingAASDescriptorEmbeddingSync,
	}
}

// ExecuteInTransaction exposes shared transaction execution for future endpoint customizations.
func (s *CustomSubmodelRepositoryService) ExecuteInTransaction(fn func(tx *sql.Tx) error) error {
	if s == nil || s.persistence == nil {
		return common.NewErrBadRequest("AASENV-SMREPO-TX-NILSERVICE service must not be nil")
	}
	return s.persistence.ExecuteInTransaction("AASENV-SMREPO-STARTTX", "AASENV-SMREPO-COMMITTX", fn)
}

func (s *CustomSubmodelRepositoryService) validateSyncDependencies(requireAASRepository bool, requireAASRegistry bool) error {
	if s == nil {
		return common.NewInternalServerError("AASENV-SMREPO-CHECKDEPS-NILSERVICE service must not be nil")
	}
	if s.persistence == nil {
		return common.NewInternalServerError("AASENV-SMREPO-CHECKDEPS-NILPERSISTENCE persistence bundle must not be nil")
	}
	if s.persistence.SubmodelRepository == nil {
		return common.NewInternalServerError("AASENV-SMREPO-CHECKDEPS-NILSMREPO Submodel repository backend must not be nil")
	}
	if s.persistence.SubmodelRegistry == nil {
		return common.NewInternalServerError("AASENV-SMREPO-CHECKDEPS-NILSMREGISTRY Submodel registry backend must not be nil")
	}
	if requireAASRepository && s.persistence.AASRepository == nil {
		return common.NewInternalServerError("AASENV-SMREPO-CHECKDEPS-NILAASREPO AAS repository backend must not be nil")
	}
	if requireAASRegistry && s.persistence.AASRegistry == nil {
		return common.NewInternalServerError("AASENV-SMREPO-CHECKDEPS-NILAASREGISTRY AAS registry backend must not be nil")
	}

	return nil
}

// PostSubmodel creates a new submodel and synchronizes descriptor writes in the same transaction.
func (s *CustomSubmodelRepositoryService) PostSubmodel(ctx context.Context, submodel types.ISubmodel) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "PostSubmodel"
	if !s.syncConfig.SubmodelRegistryIntegration {
		return s.SubmodelRepositoryAPIAPIService.PostSubmodel(ctx, submodel)
	}
	if dependencyErr := s.validateSyncDependencies(s.enableReferencingAASDescriptorEmbeddingSync, s.enableReferencingAASDescriptorEmbeddingSync); dependencyErr != nil {
		return newSubmodelRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if createErr := s.persistence.SubmodelRepository.CreateSubmodelInTransaction(ctx, tx, submodel); createErr != nil {
			return createErr
		}
		descriptor, descriptorErr := s.syncConfig.BuildSubmodelDescriptor(submodel)
		if descriptorErr != nil {
			return descriptorErr
		}

		if _, insertErr := s.persistence.SubmodelRegistry.InsertSubmodelDescriptorInTransaction(
			submodelRegistrySyncContext(ctx, submodelRegistrySyncUpsertOperation), tx, descriptor,
		); insertErr != nil {
			return insertErr
		}

		return s.syncReferencingAASDescriptorsInTransaction(ctx, tx, descriptor, nil, false)
	})
	if err != nil {
		if common.IsErrDenied(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusForbidden, operation, "Denied"), nil
		}
		if common.IsErrConflict(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusConflict, operation, "IdConflict"), nil
		}
		if common.IsErrBadRequest(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusBadRequest, operation, "InvalidSubmodelData"), nil
		}
		return newSubmodelRepoErrorResponse(err, http.StatusInternalServerError, operation, "CreateSubmodel"), nil
	}

	submodelJSON, jsonErr := jsonization.ToJsonable(submodel)
	if jsonErr != nil {
		return newSubmodelRepoErrorResponse(jsonErr, http.StatusBadRequest, operation, "InvalidSubmodelData"), nil
	}
	return commonmodel.Response(http.StatusCreated, submodelJSON), nil
}

// PutSubmodelByID upserts a submodel and synchronizes descriptor writes in the same transaction.
func (s *CustomSubmodelRepositoryService) PutSubmodelByID(ctx context.Context, submodelIdentifier string, submodel types.ISubmodel) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "PutSubmodelByID"
	if !s.syncConfig.SubmodelRegistryIntegration {
		return s.SubmodelRepositoryAPIAPIService.PutSubmodelByID(ctx, submodelIdentifier, submodel)
	}
	if dependencyErr := s.validateSyncDependencies(s.enableReferencingAASDescriptorEmbeddingSync, s.enableReferencingAASDescriptorEmbeddingSync); dependencyErr != nil {
		return newSubmodelRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedIdentifier, decodeErr := common.DecodeAPIIdentifier(submodelIdentifier)
	if decodeErr != nil {
		return newSubmodelRepoErrorResponse(decodeErr, http.StatusBadRequest, operation, "MalformedSubmodelIdentifier"), nil
	}
	if decodedIdentifier != submodel.ID() {
		return newSubmodelRepoErrorResponse(errors.New("submodel ID in path and body do not match"), http.StatusBadRequest, operation, "IdMismatch"), nil
	}

	isUpdate := false
	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		putResult, putErr := s.putSubmodelAndSyncDescriptorsInTransaction(ctx, tx, decodedIdentifier, submodel)
		isUpdate = putResult.IsUpdate
		return putErr
	})
	if err != nil {
		if common.IsErrDenied(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusForbidden, operation, "Denied"), nil
		}
		if common.IsErrBadRequest(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		if common.IsErrConflict(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusConflict, operation, "Conflict"), nil
		}
		if common.IsErrNotFound(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusNotFound, operation, "SubmodelNotFound"), nil
		}
		return newSubmodelRepoErrorResponse(err, http.StatusInternalServerError, operation, "InternalServerError"), nil
	}

	if isUpdate {
		return commonmodel.Response(http.StatusNoContent, nil), nil
	}

	jsonSubmodel, jsonErr := jsonization.ToJsonable(submodel)
	if jsonErr != nil {
		return newSubmodelRepoErrorResponse(jsonErr, http.StatusBadRequest, operation, "InvalidSubmodelData"), nil
	}
	return commonmodel.Response(http.StatusCreated, jsonSubmodel), nil
}

// UpsertSubmodelInTransaction creates or replaces a submodel within a caller-owned
// transaction and synchronizes its registry descriptors in that transaction when
// submodel registry integration is enabled.
//
// Parameters:
//   - ctx: Request context preserving authorization, history, and cancellation data.
//   - tx: Caller-owned transaction shared with the other writes of the operation.
//   - submodel: Submodel to store.
//
// Returns:
//   - error: Dependency, validation, authorization, or persistence error.
func (s *CustomSubmodelRepositoryService) UpsertSubmodelInTransaction(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel) error {
	if dependencyErr := s.validateUpsertDependencies(); dependencyErr != nil {
		return dependencyErr
	}
	_, err := s.putSubmodelAndSyncDescriptorsInTransaction(common.WithWriterPostgresReads(ctx), tx, submodel.ID(), submodel)
	return err
}

// DescriptorSyncAASIdentifiersInTransaction returns the identifiers of the
// stored Asset Administration Shells whose descriptors an upsert of the given
// Submodels may update to embed their descriptors. It returns none when that
// synchronization is disabled.
//
// Parameters:
//   - ctx: Request context.
//   - tx: Transaction the lookup runs in.
//   - submodelIdentifiers: Identifiers of the Submodels to upsert.
//
// Returns:
//   - []string: Sorted unique identifiers of the referencing Shells.
//   - error: Dependency or lookup error.
func (s *CustomSubmodelRepositoryService) DescriptorSyncAASIdentifiersInTransaction(ctx context.Context, tx *sql.Tx, submodelIdentifiers []string) ([]string, error) {
	if s == nil || !s.syncConfig.SubmodelRegistryIntegration || !s.enableReferencingAASDescriptorEmbeddingSync {
		return nil, nil
	}
	if dependencyErr := s.validateSyncDependencies(true, true); dependencyErr != nil {
		return nil, dependencyErr
	}
	return s.persistence.AASRepository.ListAASIdentifiersBySubmodelIDsInTransaction(ctx, tx, submodelIdentifiers)
}

// LockDescriptorSyncInTransaction takes the write locks of the Submodel
// descriptors that an upsert of the given Submodels may update. It does
// nothing when that synchronization is disabled.
//
// Parameters:
//   - ctx: Request context.
//   - tx: Transaction that holds the locks until it ends.
//   - submodelIdentifiers: Identifiers of the Submodels to upsert.
//
// Returns:
//   - error: Dependency or lock error.
func (s *CustomSubmodelRepositoryService) LockDescriptorSyncInTransaction(ctx context.Context, tx *sql.Tx, submodelIdentifiers []string) error {
	if s == nil || !s.syncConfig.SubmodelRegistryIntegration {
		return nil
	}
	if dependencyErr := s.validateSyncDependencies(false, false); dependencyErr != nil {
		return dependencyErr
	}
	return s.persistence.SubmodelRegistry.LockSubmodelDescriptorsInTransaction(ctx, tx, submodelIdentifiers)
}

func (s *CustomSubmodelRepositoryService) validateUpsertDependencies() error {
	if s != nil && s.syncConfig.SubmodelRegistryIntegration {
		return s.validateSyncDependencies(s.enableReferencingAASDescriptorEmbeddingSync, s.enableReferencingAASDescriptorEmbeddingSync)
	}
	if s == nil || s.persistence == nil || s.persistence.SubmodelRepository == nil {
		return common.NewInternalServerError("AASENV-SMREPO-UPSERTTX-NILSMREPO Submodel repository backend must not be nil")
	}
	return nil
}

func (s *CustomSubmodelRepositoryService) putSubmodelAndSyncDescriptorsInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	submodelIdentifier string,
	submodel types.ISubmodel,
) (submodelrepositorydb.PutSubmodelResult, error) {
	putResult, err := s.persistence.SubmodelRepository.PutSubmodelInTransactionWithResult(ctx, tx, submodelIdentifier, submodel)
	if err != nil || !putResult.Changed || !s.syncConfig.SubmodelRegistryIntegration {
		return putResult, err
	}

	descriptor, descriptorChanged, err := s.syncConfig.ChangedSubmodelDescriptor(putResult.Previous, submodel)
	if err != nil || !descriptorChanged {
		return putResult, err
	}
	if err = s.persistence.SubmodelRegistry.UpsertSubmodelDescriptorInTransaction(
		submodelRegistrySyncContext(ctx, submodelRegistrySyncUpsertOperation), tx, descriptor,
	); err != nil {
		return putResult, err
	}

	return putResult, s.syncReferencingAASDescriptorsInTransaction(ctx, tx, descriptor, nil, false)
}

// DeleteSubmodelByID deletes a submodel and synchronizes descriptor deletion in the same transaction.
func (s *CustomSubmodelRepositoryService) DeleteSubmodelByID(ctx context.Context, id string) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "DeleteSubmodelByID"
	if !s.syncConfig.SubmodelRegistryIntegration {
		return s.SubmodelRepositoryAPIAPIService.DeleteSubmodelByID(ctx, id)
	}
	if dependencyErr := s.validateSyncDependencies(s.enableReferencingAASDescriptorEmbeddingSync, s.enableReferencingAASDescriptorEmbeddingSync); dependencyErr != nil {
		return newSubmodelRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedSubmodelIdentifier, decodeErr := common.DecodeAPIIdentifier(id)
	if decodeErr != nil {
		return newSubmodelRepoErrorResponse(decodeErr, http.StatusBadRequest, operation, "MalformedSubmodelIdentifier"), nil
	}

	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if deleteErr := s.persistence.SubmodelRepository.DeleteSubmodelInTransaction(ctx, tx, decodedSubmodelIdentifier); deleteErr != nil {
			return deleteErr
		}
		if deleteDescriptorErr := ignoreMissingDescriptorOnDelete(
			s.persistence.SubmodelRegistry.DeleteSubmodelDescriptorByIDInTransaction(
				submodelRegistrySyncContext(ctx, submodelRegistrySyncDeleteOperation), tx, decodedSubmodelIdentifier,
			),
			"AASENV-DELSM-DESCRIPTORMISSING", decodedSubmodelIdentifier,
		); deleteDescriptorErr != nil {
			return deleteDescriptorErr
		}

		return s.syncReferencingAASDescriptorsInTransaction(ctx, tx, commonmodel.SubmodelDescriptor{Id: decodedSubmodelIdentifier}, nil, true)
	})
	if err != nil {
		if common.IsErrDenied(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusForbidden, operation, "Denied"), nil
		}
		if common.IsErrNotFound(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusNotFound, operation, "SubmodelNotFound"), nil
		}
		if common.IsErrBadRequest(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		return newSubmodelRepoErrorResponse(err, http.StatusInternalServerError, operation, "InternalServerError"), nil
	}

	return commonmodel.Response(http.StatusNoContent, nil), nil
}

// PatchSubmodelByID updates a submodel and synchronizes descriptor writes in the same transaction.
func (s *CustomSubmodelRepositoryService) PatchSubmodelByID(ctx context.Context, submodelIdentifier string, submodel types.ISubmodel, level string) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	_ = level
	const operation = "PatchSubmodelByID"
	if !s.syncConfig.SubmodelRegistryIntegration {
		return s.SubmodelRepositoryAPIAPIService.PatchSubmodelByID(ctx, submodelIdentifier, submodel, level)
	}
	if dependencyErr := s.validateSyncDependencies(s.enableReferencingAASDescriptorEmbeddingSync, s.enableReferencingAASDescriptorEmbeddingSync); dependencyErr != nil {
		return newSubmodelRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedIdentifier, decodeErr := common.DecodeAPIIdentifier(submodelIdentifier)
	if decodeErr != nil {
		return newSubmodelRepoErrorResponse(decodeErr, http.StatusBadRequest, operation, "MalformedSubmodelIdentifier"), nil
	}
	if submodel == nil {
		return newSubmodelRepoErrorResponse(errors.New("submodel payload is required"), http.StatusBadRequest, operation, "MissingSubmodelPayload"), nil
	}
	if submodel.ID() != "" && decodedIdentifier != submodel.ID() {
		return newSubmodelRepoErrorResponse(errors.New("submodel ID in path and body do not match"), http.StatusBadRequest, operation, "IdMismatch"), nil
	}

	patchJSON, patchJSONErr := jsonization.ToJsonable(submodel)
	if patchJSONErr != nil {
		return newSubmodelRepoErrorResponse(patchJSONErr, http.StatusBadRequest, operation, "InvalidSubmodelData"), nil
	}

	_, patchIncludesSubmodelElements := patchJSON["submodelElements"]
	existingSubmodels, _, getErr := s.persistence.SubmodelRepository.GetSubmodels(ctx, 1, "", decodedIdentifier, "", time.Time{}, time.Time{})
	if getErr != nil {
		if common.IsErrNotFound(getErr) || errors.Is(getErr, sql.ErrNoRows) {
			return newSubmodelRepoErrorResponse(getErr, http.StatusNotFound, operation, "SubmodelNotFound"), nil
		}
		return newSubmodelRepoErrorResponse(getErr, http.StatusInternalServerError, operation, "GetSubmodelByID"), nil
	}
	if len(existingSubmodels) == 0 {
		return newSubmodelRepoErrorResponse(common.NewErrNotFound(decodedIdentifier), http.StatusNotFound, operation, "SubmodelNotFound"), nil
	}

	existingSubmodel := existingSubmodels[0]
	if existingSubmodel == nil {
		nilErr := common.NewInternalServerError("SMREPO-PATCHSM-EXISTINGNIL Existing submodel is nil")
		return newSubmodelRepoErrorResponse(nilErr, http.StatusInternalServerError, operation, "GetSubmodelByID"), nil
	}

	existingJSON, existingJSONErr := jsonization.ToJsonable(existingSubmodel)
	if existingJSONErr != nil {
		return newSubmodelRepoErrorResponse(existingJSONErr, http.StatusInternalServerError, operation, "ToJsonableCurrentSubmodel"), nil
	}
	patchJSON["id"] = decodedIdentifier

	mergedJSON := mergeSubmodelJSON(existingJSON, patchJSON)
	mergedSubmodel, mergedErr := jsonization.SubmodelFromJsonable(mergedJSON)
	if mergedErr != nil {
		return newSubmodelRepoErrorResponse(mergedErr, http.StatusBadRequest, operation, "InvalidPatchedSubmodel"), nil
	}

	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if patchIncludesSubmodelElements {
			if patchErr := s.persistence.SubmodelRepository.PatchSubmodelInTransaction(ctx, decodedIdentifier, tx, mergedSubmodel); patchErr != nil {
				return patchErr
			}
		} else {
			if patchErr := s.persistence.SubmodelRepository.PatchSubmodelMetadataInTransaction(ctx, decodedIdentifier, tx, mergedSubmodel); patchErr != nil {
				return patchErr
			}
		}

		descriptor, descriptorErr := s.syncConfig.BuildSubmodelDescriptor(mergedSubmodel)
		if descriptorErr != nil {
			return descriptorErr
		}
		if upsertErr := s.persistence.SubmodelRegistry.UpsertSubmodelDescriptorInTransaction(
			submodelRegistrySyncContext(ctx, submodelRegistrySyncUpsertOperation), tx, descriptor,
		); upsertErr != nil {
			return upsertErr
		}

		return s.syncReferencingAASDescriptorsInTransaction(ctx, tx, descriptor, nil, false)
	})
	if err != nil {
		if common.IsErrBadRequest(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		if common.IsErrNotFound(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusNotFound, operation, "SubmodelNotFound"), nil
		}
		return newSubmodelRepoErrorResponse(err, http.StatusInternalServerError, operation, "InternalServerError"), nil
	}

	return commonmodel.Response(http.StatusNoContent, nil), nil
}

// PatchSubmodelByIDMetadata updates submodel metadata and synchronizes descriptor writes in the same transaction.
func (s *CustomSubmodelRepositoryService) PatchSubmodelByIDMetadata(ctx context.Context, submodelIdentifier string, submodelMetadata commonmodel.SubmodelMetadata) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "PatchSubmodelByIDMetadata"
	if !s.syncConfig.SubmodelRegistryIntegration {
		return s.SubmodelRepositoryAPIAPIService.PatchSubmodelByIDMetadata(ctx, submodelIdentifier, submodelMetadata)
	}
	if dependencyErr := s.validateSyncDependencies(s.enableReferencingAASDescriptorEmbeddingSync, s.enableReferencingAASDescriptorEmbeddingSync); dependencyErr != nil {
		return newSubmodelRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedIdentifier, decodeErr := common.DecodeAPIIdentifier(submodelIdentifier)
	if decodeErr != nil {
		return newSubmodelRepoErrorResponse(decodeErr, http.StatusBadRequest, operation, "MalformedSubmodelIdentifier"), nil
	}

	if submodelMetadata.ID != "" && decodedIdentifier != submodelMetadata.ID {
		return newSubmodelRepoErrorResponse(errors.New("submodel ID in path and body do not match"), http.StatusBadRequest, operation, "IdMismatch"), nil
	}

	patchJSON, patchJSONErr := submodelMetadataToPatchJSON(submodelMetadata)
	if patchJSONErr != nil {
		return newSubmodelRepoErrorResponse(patchJSONErr, http.StatusBadRequest, operation, "InvalidSubmodelMetadata"), nil
	}
	if rawPatchJSON, hasRawPatch := common.GetSubmodelMetadataPatch(ctx); hasRawPatch {
		patchJSON = rawPatchJSON
	}
	if patchJSON["modelType"] != "Submodel" {
		return newSubmodelRepoErrorResponse(errors.New("modelType for Submodel metadata must be 'Submodel'"), http.StatusBadRequest, operation, "InvalidSubmodelMetadata"), nil
	}
	patchJSON["id"] = decodedIdentifier

	existingSubmodels, _, getErr := s.persistence.SubmodelRepository.GetSubmodels(ctx, 1, "", decodedIdentifier, "", time.Time{}, time.Time{})
	if getErr != nil {
		if common.IsErrNotFound(getErr) || errors.Is(getErr, sql.ErrNoRows) {
			return newSubmodelRepoErrorResponse(getErr, http.StatusNotFound, operation, "SubmodelNotFound"), nil
		}
		return newSubmodelRepoErrorResponse(getErr, http.StatusInternalServerError, operation, "GetSubmodelByID"), nil
	}
	if len(existingSubmodels) == 0 {
		return newSubmodelRepoErrorResponse(common.NewErrNotFound(decodedIdentifier), http.StatusNotFound, operation, "SubmodelNotFound"), nil
	}

	existingSubmodel := existingSubmodels[0]
	if existingSubmodel == nil {
		nilErr := common.NewInternalServerError("SMREPO-PATCHSMMETA-EXISTINGNIL Existing submodel is nil")
		return newSubmodelRepoErrorResponse(nilErr, http.StatusInternalServerError, operation, "GetSubmodelByID"), nil
	}

	existingJSON, existingJSONErr := jsonization.ToJsonable(existingSubmodel)
	if existingJSONErr != nil {
		return newSubmodelRepoErrorResponse(existingJSONErr, http.StatusInternalServerError, operation, "ToJsonableCurrentSubmodel"), nil
	}

	mergedJSON := mergeSubmodelJSON(existingJSON, patchJSON)
	delete(mergedJSON, "submodelElements")
	mergedSubmodel, mergedErr := jsonization.SubmodelFromJsonable(mergedJSON)
	if mergedErr != nil {
		return newSubmodelRepoErrorResponse(mergedErr, http.StatusBadRequest, operation, "InvalidPatchedSubmodel"), nil
	}

	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if patchErr := s.persistence.SubmodelRepository.PatchSubmodelMetadataInTransaction(ctx, decodedIdentifier, tx, mergedSubmodel); patchErr != nil {
			return patchErr
		}

		descriptor, descriptorErr := s.syncConfig.BuildSubmodelDescriptor(mergedSubmodel)
		if descriptorErr != nil {
			return descriptorErr
		}
		if upsertErr := s.persistence.SubmodelRegistry.UpsertSubmodelDescriptorInTransaction(
			submodelRegistrySyncContext(ctx, submodelRegistrySyncUpsertOperation), tx, descriptor,
		); upsertErr != nil {
			return upsertErr
		}

		return s.syncReferencingAASDescriptorsInTransaction(ctx, tx, descriptor, nil, false)
	})
	if err != nil {
		if common.IsErrBadRequest(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		if common.IsErrNotFound(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusNotFound, operation, "SubmodelNotFound"), nil
		}
		if common.IsErrDenied(err) {
			return newSubmodelRepoErrorResponse(err, http.StatusForbidden, operation, "Denied"), nil
		}
		return newSubmodelRepoErrorResponse(err, http.StatusInternalServerError, operation, "PatchSubmodelMetadata"), nil
	}

	return commonmodel.Response(http.StatusNoContent, nil), nil
}

func submodelMetadataToPatchJSON(metadata commonmodel.SubmodelMetadata) (map[string]any, error) {
	rawJSON, marshalErr := json.Marshal(metadata)
	if marshalErr != nil {
		return nil, marshalErr
	}

	result := map[string]any{}
	if unmarshalErr := json.Unmarshal(rawJSON, &result); unmarshalErr != nil {
		return nil, unmarshalErr
	}

	return result, nil
}

func newSubmodelRepoErrorResponse(err error, status int, operation string, info string) commonmodel.ImplResponse {
	return common.NewErrorResponse(err, status, "SMREPO", operation, info)
}

func mergeSubmodelJSON(base map[string]any, patch map[string]any) map[string]any {
	merged := make(map[string]any, len(base))
	for key, value := range base {
		merged[key] = value
	}

	for key, patchValue := range patch {
		if patchValue == nil {
			delete(merged, key)
			continue
		}

		baseValue, baseExists := merged[key]
		baseMap, baseIsMap := baseValue.(map[string]any)
		patchMap, patchIsMap := patchValue.(map[string]any)
		if baseExists && baseIsMap && patchIsMap {
			merged[key] = mergeSubmodelJSON(baseMap, patchMap)
			continue
		}

		merged[key] = patchValue
	}

	return merged
}

func (s *CustomSubmodelRepositoryService) syncReferencingAASDescriptorsInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	submodelDescriptor commonmodel.SubmodelDescriptor,
	referencingAASIDs []string,
	remove bool,
) error {
	if !s.enableReferencingAASDescriptorEmbeddingSync {
		return nil
	}
	if s.persistence == nil {
		return common.NewInternalServerError("AASENV-SMREPO-SYNCAAS-NILPERSISTENCE persistence bundle must not be nil")
	}
	if s.persistence.AASRepository == nil {
		return common.NewInternalServerError("AASENV-SMREPO-SYNCAAS-NILAASREPO AAS repository backend must not be nil")
	}
	if s.persistence.AASRegistry == nil {
		return common.NewInternalServerError("AASENV-SMREPO-SYNCAAS-NILAASREGISTRY AAS registry backend must not be nil")
	}

	if len(referencingAASIDs) == 0 {
		aasIDs, aasLookupErr := s.persistence.AASRepository.ListAASIdentifiersBySubmodelIDInTransaction(ctx, tx, submodelDescriptor.Id)
		if aasLookupErr != nil {
			return aasLookupErr
		}
		referencingAASIDs = aasIDs
	}

	operation := aasRegistrySyncUpsertEmbeddedOperation
	if remove {
		operation = aasRegistrySyncDeleteEmbeddedOperation
	}
	for _, aasID := range referencingAASIDs {
		aasDescriptor, getDescriptorErr := s.persistence.AASRegistry.GetAssetAdministrationShellDescriptorByIDInTransaction(registrySyncReadContext(ctx), tx, aasID)
		if getDescriptorErr != nil {
			if common.IsErrNotFound(getDescriptorErr) {
				continue
			}
			return getDescriptorErr
		}

		if remove {
			aasDescriptor.SubmodelDescriptors = removeEmbeddedSubmodelDescriptor(aasDescriptor.SubmodelDescriptors, submodelDescriptor.Id)
		} else {
			aasDescriptor.SubmodelDescriptors = addOrUpdateEmbeddedSubmodelDescriptor(aasDescriptor.SubmodelDescriptors, submodelDescriptor)
		}

		if len(aasDescriptor.Endpoints) == 0 {
			aasDescriptor.Endpoints = s.syncConfig.AASDescriptorEndpoints(aasID)
		}

		if upsertErr := s.persistence.AASRegistry.UpsertAdministrationShellDescriptorInTransaction(
			aasRegistrySyncContext(ctx, operation), tx, aasDescriptor,
		); upsertErr != nil {
			return upsertErr
		}
	}

	return nil
}
