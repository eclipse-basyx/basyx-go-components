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
	"net/http"
	"strings"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	aasrepositoryapi "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/api"
	aasrepositorydb "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/persistence"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	commonmodel "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	"github.com/eclipse-basyx/basyx-go-components/internal/registrysync"
)

// CustomAASRepositoryService is a pass-through stub for future combined logic.
type CustomAASRepositoryService struct {
	*aasrepositoryapi.AssetAdministrationShellRepositoryAPIAPIService
	persistence *Persistence
	syncConfig  RegistrySyncConfig
}

// NewCustomAASRepositoryService creates a new pass-through AAS repository decorator.
func NewCustomAASRepositoryService(
	base *aasrepositoryapi.AssetAdministrationShellRepositoryAPIAPIService,
	persistence *Persistence,
	syncConfig RegistrySyncConfig,
) *CustomAASRepositoryService {
	return &CustomAASRepositoryService{
		AssetAdministrationShellRepositoryAPIAPIService: base,
		persistence: persistence,
		syncConfig:  syncConfig,
	}
}

// ExecuteInTransaction exposes shared transaction execution for future endpoint customizations.
func (s *CustomAASRepositoryService) ExecuteInTransaction(fn func(tx *sql.Tx) error) error {
	if s == nil || s.persistence == nil {
		return common.NewErrBadRequest("AASENV-AASREPO-TX-NILSERVICE service must not be nil")
	}
	return s.persistence.ExecuteInTransaction("AASENV-AASREPO-STARTTX", "AASENV-AASREPO-COMMITTX", fn)
}

func (s *CustomAASRepositoryService) validateSyncDependencies(requireAASRegistry bool, requireSubmodelRepository bool, requireSubmodelRegistry bool) error {
	if s == nil {
		return common.NewInternalServerError("AASENV-AASREPO-CHECKDEPS-NILSERVICE service must not be nil")
	}
	if s.persistence == nil {
		return common.NewInternalServerError("AASENV-AASREPO-CHECKDEPS-NILPERSISTENCE persistence bundle must not be nil")
	}
	if s.persistence.AASRepository == nil {
		return common.NewInternalServerError("AASENV-AASREPO-CHECKDEPS-NILAASREPO AAS repository backend must not be nil")
	}
	if requireAASRegistry && s.persistence.AASRegistry == nil {
		return common.NewInternalServerError("AASENV-AASREPO-CHECKDEPS-NILAASREGISTRY AAS registry backend must not be nil")
	}
	if requireSubmodelRepository && s.persistence.SubmodelRepository == nil {
		return common.NewInternalServerError("AASENV-AASREPO-CHECKDEPS-NILSMREPO Submodel repository backend must not be nil")
	}
	if requireSubmodelRegistry && s.persistence.SubmodelRegistry == nil {
		return common.NewInternalServerError("AASENV-AASREPO-CHECKDEPS-NILSMREGISTRY Submodel registry backend must not be nil")
	}

	return nil
}

// PostAssetAdministrationShell creates a new AAS and synchronizes descriptor writes in the same transaction.
func (s *CustomAASRepositoryService) PostAssetAdministrationShell(ctx context.Context, aas types.IAssetAdministrationShell) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "PostAssetAdministrationShell"
	if !s.syncConfig.AASRegistryIntegration {
		return s.AssetAdministrationShellRepositoryAPIAPIService.PostAssetAdministrationShell(ctx, aas)
	}
	if dependencyErr := s.validateSyncDependencies(true, false, false); dependencyErr != nil {
		return newAASRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if err := s.persistence.AASRepository.CreateAssetAdministrationShellInTransaction(ctx, tx, aas); err != nil {
			return err
		}
		descriptor, descriptorErr := s.syncConfig.BuildAASDescriptor(aas)
		if descriptorErr != nil {
			return descriptorErr
		}

		return s.persistence.AASRegistry.InsertAdministrationShellDescriptorInTransaction(
			aasRegistrySyncContext(ctx, aasRegistrySyncUpsertOperation), tx, descriptor,
		)
	})
	if err != nil {
		if common.IsErrDenied(err) {
			return newAASRepoErrorResponse(err, http.StatusForbidden, operation, "Forbidden"), nil
		}
		if common.IsErrConflict(err) {
			return newAASRepoErrorResponse(err, http.StatusConflict, operation, "IdConflict"), nil
		}
		if common.IsErrBadRequest(err) {
			return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "InvalidAssetAdministrationShellData"), nil
		}
		return newAASRepoErrorResponse(err, http.StatusInternalServerError, operation, "CreateAssetAdministrationShell"), nil
	}

	aasJSON, jsonErr := jsonization.ToJsonable(aas)
	if jsonErr != nil {
		return newAASRepoErrorResponse(jsonErr, http.StatusBadRequest, operation, "InvalidAssetAdministrationShellData"), nil
	}
	return commonmodel.Response(http.StatusCreated, aasJSON), nil
}

// PutAssetAdministrationShellById upserts an AAS and synchronizes descriptor writes in the same transaction.
func (s *CustomAASRepositoryService) PutAssetAdministrationShellById(ctx context.Context, aasIdentifier string, assetAdministrationShell types.IAssetAdministrationShell) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "PutAssetAdministrationShellById"
	if !s.syncConfig.AASRegistryIntegration {
		return s.AssetAdministrationShellRepositoryAPIAPIService.PutAssetAdministrationShellById(ctx, aasIdentifier, assetAdministrationShell)
	}
	if dependencyErr := s.validateSyncDependencies(true, false, false); dependencyErr != nil {
		return newAASRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedIdentifier, decodeErr := common.DecodeAPIIdentifier(aasIdentifier)
	if decodeErr != nil {
		return newAASRepoErrorResponse(decodeErr, http.StatusBadRequest, operation, "MalformedAssetAdministrationShellIdentifier"), nil
	}

	isUpdate := false
	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		putResult, putErr := s.putAASAndSyncDescriptorInTransaction(ctx, tx, decodedIdentifier, assetAdministrationShell)
		isUpdate = putResult.IsUpdate
		return putErr
	})
	if err != nil {
		if common.IsErrDenied(err) {
			return newAASRepoErrorResponse(err, http.StatusForbidden, operation, "Forbidden"), nil
		}
		if common.IsErrBadRequest(err) {
			return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		if common.IsErrConflict(err) {
			return newAASRepoErrorResponse(err, http.StatusConflict, operation, "Conflict"), nil
		}
		return newAASRepoErrorResponse(err, http.StatusInternalServerError, operation, "PutAssetAdministrationShellByID"), nil
	}

	if isUpdate {
		return commonmodel.Response(http.StatusNoContent, nil), nil
	}

	aasJSON, jsonErr := jsonization.ToJsonable(assetAdministrationShell)
	if jsonErr != nil {
		return newAASRepoErrorResponse(jsonErr, http.StatusBadRequest, operation, "InvalidAssetAdministrationShellData"), nil
	}
	return commonmodel.Response(http.StatusCreated, aasJSON), nil
}

// UpsertAssetAdministrationShellInTransaction creates or replaces an AAS within a
// caller-owned transaction and synchronizes its registry descriptor in that
// transaction when AAS registry integration is enabled.
//
// Parameters:
//   - ctx: Request context preserving authorization, history, and cancellation data.
//   - tx: Caller-owned transaction shared with the other writes of the operation.
//   - shell: Asset Administration Shell to store.
//
// Returns:
//   - error: Dependency, validation, authorization, or persistence error.
func (s *CustomAASRepositoryService) UpsertAssetAdministrationShellInTransaction(ctx context.Context, tx *sql.Tx, shell types.IAssetAdministrationShell) error {
	syncEnabled := s != nil && s.syncConfig.AASRegistryIntegration
	if dependencyErr := s.validateSyncDependencies(syncEnabled, false, false); dependencyErr != nil {
		return dependencyErr
	}
	_, err := s.putAASAndSyncDescriptorInTransaction(common.WithWriterPostgresReads(ctx), tx, shell.ID(), shell)
	return err
}

// DescriptorSyncAASIdentifiers returns the identifiers of the given Shells
// whose descriptors an upsert of the Shells may update. It returns none when
// AAS registry synchronization is disabled.
//
// Parameters:
//   - shellIdentifiers: Identifiers of the Shells to upsert.
//
// Returns:
//   - []string: Identifiers of the descriptors the upsert may update.
func (s *CustomAASRepositoryService) DescriptorSyncAASIdentifiers(shellIdentifiers []string) []string {
	if s == nil || !s.syncConfig.AASRegistryIntegration {
		return nil
	}
	return shellIdentifiers
}

func (s *CustomAASRepositoryService) putAASAndSyncDescriptorInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	aasIdentifier string,
	shell types.IAssetAdministrationShell,
) (aasrepositorydb.PutAssetAdministrationShellResult, error) {
	putResult, err := s.persistence.AASRepository.PutAssetAdministrationShellByIDInTransactionWithResult(ctx, tx, aasIdentifier, shell)
	if err != nil || !putResult.Changed || !s.syncConfig.AASRegistryIntegration {
		return putResult, err
	}

	descriptor, descriptorChanged, err := s.syncConfig.ChangedAASDescriptor(putResult.Previous, shell)
	if err != nil || !descriptorChanged {
		return putResult, err
	}
	return putResult, registrysync.UpsertAASDescriptor(
		aasRegistrySyncContext(ctx, aasRegistrySyncUpsertOperation), tx, s.persistence.AASRegistry, descriptor,
	)
}

// DeleteAssetAdministrationShellById deletes an AAS and synchronizes descriptor deletion in the same transaction.
func (s *CustomAASRepositoryService) DeleteAssetAdministrationShellById(ctx context.Context, aasIdentifier string) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "DeleteAssetAdministrationShellById"
	if !s.syncConfig.AASRegistryIntegration {
		return s.AssetAdministrationShellRepositoryAPIAPIService.DeleteAssetAdministrationShellById(ctx, aasIdentifier)
	}
	if dependencyErr := s.validateSyncDependencies(true, false, false); dependencyErr != nil {
		return newAASRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedIdentifier, decodeErr := common.DecodeAPIIdentifier(aasIdentifier)
	if decodeErr != nil {
		return newAASRepoErrorResponse(decodeErr, http.StatusBadRequest, operation, "MalformedAssetAdministrationShellIdentifier"), nil
	}

	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if deleteErr := s.persistence.AASRepository.DeleteAssetAdministrationShellByIDInTransaction(ctx, tx, decodedIdentifier); deleteErr != nil {
			return deleteErr
		}
		return ignoreMissingDescriptorOnDelete(
			s.persistence.AASRegistry.DeleteAssetAdministrationShellDescriptorByIDInTransaction(
				aasRegistrySyncContext(ctx, aasRegistrySyncDeleteOperation), tx, decodedIdentifier,
			),
			"AASENV-DELAAS-DESCRIPTORMISSING", decodedIdentifier,
		)
	})
	if err != nil {
		if common.IsErrDenied(err) {
			return newAASRepoErrorResponse(err, http.StatusForbidden, operation, "Forbidden"), nil
		}
		if common.IsErrNotFound(err) {
			return newAASRepoErrorResponse(err, http.StatusNotFound, operation, "AssetAdministrationShellNotFound"), nil
		}
		return newAASRepoErrorResponse(err, http.StatusInternalServerError, operation, "DeleteAssetAdministrationShellByID"), nil
	}

	return commonmodel.Response(http.StatusNoContent, nil), nil
}

// PutAssetInformationAasRepository updates AAS asset information and synchronizes descriptor writes in the same transaction.
func (s *CustomAASRepositoryService) PutAssetInformationAasRepository(ctx context.Context, aasIdentifier string, assetInformation types.IAssetInformation) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "PutAssetInformationAasRepository"
	if !s.syncConfig.AASRegistryIntegration {
		return s.AssetAdministrationShellRepositoryAPIAPIService.PutAssetInformationAasRepository(ctx, aasIdentifier, assetInformation)
	}
	if dependencyErr := s.validateSyncDependencies(true, false, false); dependencyErr != nil {
		return newAASRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedIdentifier, decodeErr := common.DecodeAPIIdentifier(aasIdentifier)
	if decodeErr != nil {
		return newAASRepoErrorResponse(decodeErr, http.StatusBadRequest, operation, "MalformedAssetAdministrationShellIdentifier"), nil
	}

	existingAASJSON, getErr := s.persistence.AASRepository.GetAssetAdministrationShellByID(ctx, decodedIdentifier)
	if getErr != nil {
		if common.IsErrNotFound(getErr) {
			return newAASRepoErrorResponse(getErr, http.StatusNotFound, operation, "AssetAdministrationShellNotFound"), nil
		}
		return newAASRepoErrorResponse(getErr, http.StatusInternalServerError, operation, "GetAssetAdministrationShellByID"), nil
	}
	idShort := readOptionalString(existingAASJSON.IDShort())

	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if err := s.persistence.AASRepository.PutAssetInformationByAASIDInTransaction(ctx, tx, decodedIdentifier, assetInformation); err != nil {
			return err
		}

		if lockErr := s.persistence.AASRegistry.LockAdministrationShellDescriptorUpsertsInTransaction(ctx, tx, []string{decodedIdentifier}); lockErr != nil {
			return lockErr
		}
		descriptor, found, descriptorErr := s.persistence.loadAASDescriptorForSync(ctx, tx, decodedIdentifier)
		if descriptorErr != nil {
			return descriptorErr
		}
		if !found {
			descriptor.IdShort = idShort
		}
		descriptor.AssetKind = assetKindPointer(assetInformation.AssetKind())
		descriptor.AssetType = readOptionalString(assetInformation.AssetType())
		descriptor.GlobalAssetId = readOptionalString(assetInformation.GlobalAssetID())
		descriptor.SpecificAssetIds = assetInformation.SpecificAssetIDs()

		return s.persistence.upsertSyncedAASDescriptor(ctx, tx, s.syncConfig, aasRegistrySyncUpsertOperation, descriptor)
	})
	if err != nil {
		if common.IsErrDenied(err) {
			return newAASRepoErrorResponse(err, http.StatusForbidden, operation, "Forbidden"), nil
		}
		if common.IsErrNotFound(err) {
			return newAASRepoErrorResponse(err, http.StatusNotFound, operation, "AssetAdministrationShellNotFound"), nil
		}
		if common.IsErrBadRequest(err) {
			return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		return newAASRepoErrorResponse(err, http.StatusInternalServerError, operation, "PutAssetInformationByAASID"), nil
	}

	return commonmodel.Response(http.StatusNoContent, nil), nil
}

// PostSubmodelReferenceAasRepository creates a submodel reference and synchronizes embedded descriptors.
func (s *CustomAASRepositoryService) PostSubmodelReferenceAasRepository(ctx context.Context, aasIdentifier string, reference types.IReference) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "PostSubmodelReferenceAasRepository"
	if !s.syncConfig.AASRegistryIntegration {
		return s.AssetAdministrationShellRepositoryAPIAPIService.PostSubmodelReferenceAasRepository(ctx, aasIdentifier, reference)
	}
	if dependencyErr := s.validateSyncDependencies(true, true, false); dependencyErr != nil {
		return newAASRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedAASIdentifier, decodeErr := common.DecodeAPIIdentifier(aasIdentifier)
	if decodeErr != nil {
		return newAASRepoErrorResponse(decodeErr, http.StatusBadRequest, operation, "MalformedAssetAdministrationShellIdentifier"), nil
	}

	submodelIdentifier, hasSubmodelReference := extractReferencedSubmodelIdentifier(reference)
	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if !hasSubmodelReference {
			return s.persistence.AASRepository.CreateSubmodelReferenceInAssetAdministrationShellInTransaction(ctx, tx, decodedAASIdentifier, reference)
		}
		if lockErr := s.lockShellAndSubmodelInTransaction(ctx, tx, decodedAASIdentifier, submodelIdentifier); lockErr != nil {
			return lockErr
		}
		if createErr := s.persistence.AASRepository.CreateSubmodelReferenceInAssetAdministrationShellInTransaction(ctx, tx, decodedAASIdentifier, reference); createErr != nil {
			return createErr
		}
		submodelDescriptor, descriptorErr := s.buildReferencedSubmodelDescriptorInTransaction(ctx, tx, submodelIdentifier)
		if descriptorErr != nil {
			return descriptorErr
		}
		return s.embeddedDescriptorUpsert(decodedAASIdentifier, submodelDescriptor).syncAddressedShell(ctx, tx)
	})
	if err != nil {
		if common.IsErrDenied(err) {
			return newAASRepoErrorResponse(err, http.StatusForbidden, operation, "Forbidden"), nil
		}
		if common.IsErrNotFound(err) {
			return newAASRepoErrorResponse(err, http.StatusNotFound, operation, "AssetAdministrationShellNotFound"), nil
		}
		if common.IsErrConflict(err) {
			return newAASRepoErrorResponse(err, http.StatusConflict, operation, "Conflict"), nil
		}
		if common.IsErrBadRequest(err) {
			return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		return newAASRepoErrorResponse(err, http.StatusInternalServerError, operation, "CreateSubmodelReferenceInAssetAdministrationShell"), nil
	}

	referenceJSON, jsonErr := jsonization.ToJsonable(reference)
	if jsonErr != nil {
		return newAASRepoErrorResponse(jsonErr, http.StatusBadRequest, operation, "InvalidReferenceData"), nil
	}

	return commonmodel.Response(http.StatusCreated, referenceJSON), nil
}

// DeleteSubmodelReferenceAasRepository deletes a submodel reference and synchronizes embedded descriptors.
func (s *CustomAASRepositoryService) DeleteSubmodelReferenceAasRepository(ctx context.Context, aasIdentifier string, submodelIdentifier string) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "DeleteSubmodelReferenceAasRepository"
	if !s.syncConfig.AASRegistryIntegration {
		return s.AssetAdministrationShellRepositoryAPIAPIService.DeleteSubmodelReferenceAasRepository(ctx, aasIdentifier, submodelIdentifier)
	}
	if dependencyErr := s.validateSyncDependencies(true, false, false); dependencyErr != nil {
		return newAASRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedAASIdentifier, decodeAASErr := common.DecodeAPIIdentifier(aasIdentifier)
	if decodeAASErr != nil {
		return newAASRepoErrorResponse(decodeAASErr, http.StatusBadRequest, operation, "MalformedAssetAdministrationShellIdentifier"), nil
	}

	decodedSubmodelIdentifier, decodeSubmodelErr := common.DecodeAPIIdentifier(submodelIdentifier)
	if decodeSubmodelErr != nil {
		return newAASRepoErrorResponse(decodeSubmodelErr, http.StatusBadRequest, operation, "MalformedSubmodelIdentifier"), nil
	}

	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if deleteErr := s.persistence.AASRepository.DeleteSubmodelReferenceInAssetAdministrationShellInTransaction(ctx, tx, decodedAASIdentifier, decodedSubmodelIdentifier); deleteErr != nil {
			return deleteErr
		}

		return s.embeddedDescriptorRemoval(decodedAASIdentifier, decodedSubmodelIdentifier).syncAddressedShell(ctx, tx)
	})
	if err != nil {
		if common.IsErrDenied(err) {
			return newAASRepoErrorResponse(err, http.StatusForbidden, operation, "Forbidden"), nil
		}
		if common.IsErrNotFound(err) {
			return newAASRepoErrorResponse(err, http.StatusNotFound, operation, "SubmodelReferenceNotFound"), nil
		}
		if common.IsErrBadRequest(err) {
			return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		return newAASRepoErrorResponse(err, http.StatusInternalServerError, operation, "DeleteSubmodelReferenceInAssetAdministrationShell"), nil
	}

	return commonmodel.Response(http.StatusNoContent, nil), nil
}

// PutSubmodelByIdAasRepository creates or updates a submodel through the superpath and synchronizes descriptors.
func (s *CustomAASRepositoryService) PutSubmodelByIdAasRepository(ctx context.Context, aasIdentifier string, submodelIdentifier string, submodel types.ISubmodel) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "PutSubmodelByIdAasRepository"
	if !s.syncConfig.AASRegistryIntegration && !s.syncConfig.SubmodelRegistryIntegration {
		return s.AssetAdministrationShellRepositoryAPIAPIService.PutSubmodelByIdAasRepository(ctx, aasIdentifier, submodelIdentifier, submodel)
	}
	if dependencyErr := s.validateSyncDependencies(s.syncConfig.AASRegistryIntegration, true, s.syncConfig.SubmodelRegistryIntegration); dependencyErr != nil {
		return newAASRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedAASIdentifier, decodeAASErr := common.DecodeAPIIdentifier(aasIdentifier)
	if decodeAASErr != nil {
		return newAASRepoErrorResponse(decodeAASErr, http.StatusBadRequest, operation, "MalformedAssetAdministrationShellIdentifier"), nil
	}

	decodedSubmodelIdentifier, decodeSubmodelErr := common.DecodeAPIIdentifier(submodelIdentifier)
	if decodeSubmodelErr != nil {
		return newAASRepoErrorResponse(decodeSubmodelErr, http.StatusBadRequest, operation, "MalformedSubmodelIdentifier"), nil
	}

	if decodedSubmodelIdentifier != submodel.ID() {
		return newAASRepoErrorResponse(errors.New("submodel ID in path and body do not match"), http.StatusBadRequest, operation, "IdMismatch"), nil
	}

	shellCtx, response, ok := s.LookupSuperpathShell(ctx, operation, decodedAASIdentifier, grammar.RightsEnumUPDATE)
	if !ok {
		return response, nil
	}

	isUpdate, _, err := s.putSubmodelAndSyncDescriptors(ctx, shellCtx, decodedAASIdentifier, decodedSubmodelIdentifier, submodel)
	if err != nil {
		if common.IsErrDenied(err) {
			return newAASRepoErrorResponse(err, http.StatusForbidden, operation, "Forbidden"), nil
		}
		if common.IsErrBadRequest(err) {
			return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		if common.IsErrConflict(err) {
			return newAASRepoErrorResponse(err, http.StatusConflict, operation, "Conflict"), nil
		}
		if common.IsErrNotFound(err) {
			return newAASRepoErrorResponse(err, http.StatusNotFound, operation, "SubmodelNotFound"), nil
		}
		return newAASRepoErrorResponse(err, http.StatusInternalServerError, operation, "PutSubmodel"), nil
	}

	if isUpdate {
		return commonmodel.Response(http.StatusNoContent, nil), nil
	}

	submodelJSON, jsonErr := jsonization.ToJsonable(submodel)
	if jsonErr != nil {
		return newAASRepoErrorResponse(jsonErr, http.StatusBadRequest, operation, "InvalidSubmodelData"), nil
	}

	return commonmodel.Response(http.StatusCreated, submodelJSON), nil
}

func (s *CustomAASRepositoryService) putSubmodelAndSyncDescriptors(
	ctx context.Context,
	shellCtx context.Context,
	aasIdentifier string,
	submodelIdentifier string,
	submodel types.ISubmodel,
) (bool, types.ISubmodel, error) {
	isUpdate := false
	var previousSubmodel types.ISubmodel
	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if lockErr := s.lockShellAndSubmodelInTransaction(ctx, tx, aasIdentifier, submodelIdentifier); lockErr != nil {
			return lockErr
		}
		submodelReference := types.NewReference(
			types.ReferenceTypesModelReference,
			[]types.IKey{types.NewKey(types.KeyTypesSubmodel, submodelIdentifier)},
		)
		createReferenceErr := s.persistence.AASRepository.CreateSubmodelReferenceInAssetAdministrationShellInTransaction(shellCtx, tx, aasIdentifier, submodelReference)
		if createReferenceErr != nil && !common.IsErrConflict(createReferenceErr) {
			return createReferenceErr
		}
		referenceCreated := createReferenceErr == nil

		putResult, putErr := s.persistence.SubmodelRepository.PutSubmodelInTransactionWithResult(ctx, tx, submodelIdentifier, submodel)
		if putErr != nil {
			return putErr
		}
		isUpdate = putResult.IsUpdate
		previousSubmodel = putResult.Previous
		if !putResult.Changed && !referenceCreated {
			return nil
		}

		submodelDescriptor, descriptorChanged, descriptorErr := s.syncConfig.ChangedSubmodelDescriptor(putResult.Previous, submodel)
		if descriptorErr != nil {
			return descriptorErr
		}
		if s.syncConfig.SubmodelRegistryIntegration && descriptorChanged {
			if upsertErr := s.persistence.SubmodelRegistry.UpsertSubmodelDescriptorInTransaction(
				submodelRegistrySyncContext(ctx, submodelRegistrySyncUpsertOperation), tx, submodelDescriptor,
			); upsertErr != nil {
				return upsertErr
			}
		}
		if !s.syncConfig.AASRegistryIntegration || (!descriptorChanged && !referenceCreated) {
			return nil
		}

		upsert := s.embeddedDescriptorUpsert(aasIdentifier, submodelDescriptor)
		if !descriptorChanged {
			return upsert.syncAddressedShell(ctx, tx)
		}
		return upsert.syncReferencingShells(ctx, tx)
	})
	return isUpdate, previousSubmodel, err
}

// DeleteSubmodelByIdAasRepository deletes a submodel through the superpath and synchronizes descriptors.
func (s *CustomAASRepositoryService) DeleteSubmodelByIdAasRepository(ctx context.Context, aasIdentifier string, submodelIdentifier string) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "DeleteSubmodelByIdAasRepository"
	if !s.syncConfig.AASRegistryIntegration && !s.syncConfig.SubmodelRegistryIntegration {
		return s.AssetAdministrationShellRepositoryAPIAPIService.DeleteSubmodelByIdAasRepository(ctx, aasIdentifier, submodelIdentifier)
	}
	if dependencyErr := s.validateSyncDependencies(s.syncConfig.AASRegistryIntegration, true, s.syncConfig.SubmodelRegistryIntegration); dependencyErr != nil {
		return newAASRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedAASIdentifier, decodeAASErr := common.DecodeAPIIdentifier(aasIdentifier)
	if decodeAASErr != nil {
		return newAASRepoErrorResponse(decodeAASErr, http.StatusBadRequest, operation, "MalformedAssetAdministrationShellIdentifier"), nil
	}

	decodedSubmodelIdentifier, decodeSubmodelErr := common.DecodeAPIIdentifier(submodelIdentifier)
	if decodeSubmodelErr != nil {
		return newAASRepoErrorResponse(decodeSubmodelErr, http.StatusBadRequest, operation, "MalformedSubmodelIdentifier"), nil
	}

	shellCtx, response, ok := aasrepositoryapi.SuperpathShellContext(ctx, operation, decodedAASIdentifier, grammar.RightsEnumUPDATE)
	if !ok {
		return response, nil
	}

	err := s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if lockErr := s.lockShellAndSubmodelInTransaction(ctx, tx, decodedAASIdentifier, decodedSubmodelIdentifier); lockErr != nil {
			return lockErr
		}
		if checkErr := s.persistence.AASRepository.CheckSubmodelReferenceForDeletionInTransaction(shellCtx, tx, decodedAASIdentifier, decodedSubmodelIdentifier); checkErr != nil {
			return checkErr
		}

		// Removing the reference locks the ReBAC access revision of the Submodel, which comes after the Submodel itself.
		if lockErr := s.persistence.SubmodelRepository.LockSubmodelForUpdateInTransaction(ctx, tx, decodedSubmodelIdentifier); lockErr != nil {
			return lockErr
		}

		if deleteRefErr := s.persistence.AASRepository.DeleteSubmodelReferenceInAssetAdministrationShellInTransaction(shellCtx, tx, decodedAASIdentifier, decodedSubmodelIdentifier); deleteRefErr != nil {
			return deleteRefErr
		}

		if deleteSubmodelErr := s.persistence.SubmodelRepository.DeleteSubmodelInTransaction(ctx, tx, decodedSubmodelIdentifier); deleteSubmodelErr != nil {
			return deleteSubmodelErr
		}

		if s.syncConfig.SubmodelRegistryIntegration {
			if deleteDescriptorErr := ignoreMissingDescriptorOnDelete(
				s.persistence.SubmodelRegistry.DeleteSubmodelDescriptorByIDInTransaction(
					submodelRegistrySyncContext(ctx, submodelRegistrySyncDeleteOperation), tx, decodedSubmodelIdentifier,
				),
				"AASENV-DELSMSUPERPATH-DESCRIPTORMISSING", decodedSubmodelIdentifier,
			); deleteDescriptorErr != nil {
				return deleteDescriptorErr
			}
		}

		if s.syncConfig.AASRegistryIntegration {
			return s.embeddedDescriptorRemoval(decodedAASIdentifier, decodedSubmodelIdentifier).syncReferencingShells(ctx, tx)
		}

		return nil
	})
	if err != nil {
		if common.IsErrDenied(err) {
			return newAASRepoErrorResponse(err, http.StatusForbidden, operation, "Forbidden"), nil
		}
		if common.IsErrNotFound(err) || errors.Is(err, sql.ErrNoRows) {
			return newAASRepoErrorResponse(err, http.StatusNotFound, operation, "SubmodelNotFound"), nil
		}
		if common.IsErrBadRequest(err) {
			return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		return newAASRepoErrorResponse(err, http.StatusInternalServerError, operation, "DeleteSubmodel"), nil
	}

	return commonmodel.Response(http.StatusNoContent, nil), nil
}

// PatchSubmodelAasRepository updates a submodel through the superpath and synchronizes descriptors.
func (s *CustomAASRepositoryService) PatchSubmodelAasRepository(ctx context.Context, aasIdentifier string, submodelIdentifier string, submodel types.ISubmodel, level string) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	_ = level
	const operation = "PatchSubmodelAasRepository"
	if !s.syncConfig.AASRegistryIntegration && !s.syncConfig.SubmodelRegistryIntegration {
		return s.AssetAdministrationShellRepositoryAPIAPIService.PatchSubmodelAasRepository(ctx, aasIdentifier, submodelIdentifier, submodel, level)
	}
	if dependencyErr := s.validateSyncDependencies(s.syncConfig.AASRegistryIntegration, true, s.syncConfig.SubmodelRegistryIntegration); dependencyErr != nil {
		return newAASRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedAASIdentifier, decodedSubmodelIdentifier, response, ok := s.decodeAndEnsureAASSubmodelReference(ctx, operation, aasIdentifier, submodelIdentifier)
	if !ok {
		return response, nil
	}
	if submodel == nil {
		err := errors.New("submodel payload is required")
		return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "MissingSubmodelPayload"), nil
	}
	if submodel.ID() != "" && decodedSubmodelIdentifier != submodel.ID() {
		err := errors.New("submodel ID in path and body do not match")
		return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "IdMismatch"), nil
	}

	patchJSON, patchJSONErr := jsonization.ToJsonable(submodel)
	if patchJSONErr != nil {
		return newAASRepoErrorResponse(patchJSONErr, http.StatusBadRequest, operation, "InvalidSubmodelData"), nil
	}
	_, patchIncludesSubmodelElements := patchJSON["submodelElements"]

	err := s.patchSubmodelAndSyncDescriptorsInTransaction(ctx, decodedAASIdentifier, decodedSubmodelIdentifier, patchJSON, !patchIncludesSubmodelElements)
	if err != nil {
		if common.IsErrDenied(err) {
			return newAASRepoErrorResponse(err, http.StatusForbidden, operation, "Forbidden"), nil
		}
		if common.IsErrNotFound(err) || errors.Is(err, sql.ErrNoRows) {
			return newAASRepoErrorResponse(err, http.StatusNotFound, operation, "SubmodelNotFound"), nil
		}
		if common.IsErrBadRequest(err) {
			return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		if common.IsErrConflict(err) {
			return newAASRepoErrorResponse(err, http.StatusConflict, operation, "Conflict"), nil
		}
		return newAASRepoErrorResponse(err, http.StatusInternalServerError, operation, "PatchSubmodel"), nil
	}

	return commonmodel.Response(http.StatusNoContent, nil), nil
}

// PatchSubmodelByIdMetadataAasRepository updates submodel metadata through the superpath and synchronizes descriptors.
func (s *CustomAASRepositoryService) PatchSubmodelByIdMetadataAasRepository(ctx context.Context, aasIdentifier string, submodelIdentifier string, submodelMetadata commonmodel.SubmodelMetadata) (commonmodel.ImplResponse, error) {
	ctx = common.WithWriterPostgresReads(ctx)
	const operation = "PatchSubmodelByIdMetadataAasRepository"
	if !s.syncConfig.AASRegistryIntegration && !s.syncConfig.SubmodelRegistryIntegration {
		return s.AssetAdministrationShellRepositoryAPIAPIService.PatchSubmodelByIdMetadataAasRepository(ctx, aasIdentifier, submodelIdentifier, submodelMetadata)
	}
	if dependencyErr := s.validateSyncDependencies(s.syncConfig.AASRegistryIntegration, true, s.syncConfig.SubmodelRegistryIntegration); dependencyErr != nil {
		return newAASRepoErrorResponse(dependencyErr, http.StatusInternalServerError, operation, "ValidateDependencies"), nil
	}

	decodedAASIdentifier, decodedSubmodelIdentifier, response, ok := s.decodeAndEnsureAASSubmodelReference(ctx, operation, aasIdentifier, submodelIdentifier)
	if !ok {
		return response, nil
	}
	if submodelMetadata.ID != "" && decodedSubmodelIdentifier != submodelMetadata.ID {
		err := errors.New("submodel ID in path and body do not match")
		return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "IdMismatch"), nil
	}

	patchJSON, patchJSONErr := submodelMetadataToPatchJSON(submodelMetadata)
	if patchJSONErr != nil {
		return newAASRepoErrorResponse(patchJSONErr, http.StatusBadRequest, operation, "InvalidSubmodelMetadata"), nil
	}
	if rawPatchJSON, hasRawPatch := common.GetSubmodelMetadataPatch(ctx); hasRawPatch {
		patchJSON = rawPatchJSON
	}
	if patchJSON["modelType"] != "Submodel" {
		err := errors.New("modelType for Submodel metadata must be 'Submodel'")
		return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "InvalidSubmodelMetadata"), nil
	}

	err := s.patchSubmodelAndSyncDescriptorsInTransaction(ctx, decodedAASIdentifier, decodedSubmodelIdentifier, patchJSON, true)
	if err != nil {
		if common.IsErrDenied(err) {
			return newAASRepoErrorResponse(err, http.StatusForbidden, operation, "Forbidden"), nil
		}
		if common.IsErrNotFound(err) || errors.Is(err, sql.ErrNoRows) {
			return newAASRepoErrorResponse(err, http.StatusNotFound, operation, "SubmodelNotFound"), nil
		}
		if common.IsErrBadRequest(err) {
			return newAASRepoErrorResponse(err, http.StatusBadRequest, operation, "BadRequest"), nil
		}
		if common.IsErrConflict(err) {
			return newAASRepoErrorResponse(err, http.StatusConflict, operation, "Conflict"), nil
		}
		return newAASRepoErrorResponse(err, http.StatusInternalServerError, operation, "PatchSubmodelMetadata"), nil
	}

	return commonmodel.Response(http.StatusNoContent, nil), nil
}

func (s *CustomAASRepositoryService) decodeAndEnsureAASSubmodelReference(ctx context.Context, operation string, aasIdentifier string, submodelIdentifier string) (string, string, commonmodel.ImplResponse, bool) {
	decodedAASIdentifier, decodeAASErr := common.DecodeAPIIdentifier(aasIdentifier)
	if decodeAASErr != nil {
		return "", "", newAASRepoErrorResponse(decodeAASErr, http.StatusBadRequest, operation, "MalformedAssetAdministrationShellIdentifier"), false
	}

	decodedSubmodelIdentifier, decodeSubmodelErr := common.DecodeAPIIdentifier(submodelIdentifier)
	if decodeSubmodelErr != nil {
		return "", "", newAASRepoErrorResponse(decodeSubmodelErr, http.StatusBadRequest, operation, "MalformedSubmodelIdentifier"), false
	}

	shellCtx, response, ok := s.LookupSuperpathShell(ctx, operation, decodedAASIdentifier, grammar.RightsEnumREAD)
	if !ok {
		return "", "", response, false
	}

	if referenceCheckErr := s.persistence.AASRepository.CheckIfSubmodelReferenceExistsInAssetAdministrationShell(shellCtx, decodedAASIdentifier, decodedSubmodelIdentifier); referenceCheckErr != nil {
		if common.IsErrNotFound(referenceCheckErr) {
			return "", "", newAASRepoErrorResponse(referenceCheckErr, http.StatusNotFound, operation, "SubmodelNotFound"), false
		}
		if common.IsErrBadRequest(referenceCheckErr) {
			return "", "", newAASRepoErrorResponse(referenceCheckErr, http.StatusBadRequest, operation, "BadRequest"), false
		}
		return "", "", newAASRepoErrorResponse(referenceCheckErr, http.StatusInternalServerError, operation, "CheckIfSubmodelReferenceExistsInAssetAdministrationShell"), false
	}

	return decodedAASIdentifier, decodedSubmodelIdentifier, commonmodel.ImplResponse{}, true
}

func (s *CustomAASRepositoryService) patchSubmodelAndSyncDescriptorsInTransaction(ctx context.Context, aasID string, submodelID string, patch map[string]any, metadataOnly bool) error {
	return s.ExecuteInTransaction(func(tx *sql.Tx) error {
		if lockErr := s.lockShellAndSubmodelInTransaction(ctx, tx, aasID, submodelID); lockErr != nil {
			return lockErr
		}
		if checkErr := s.persistence.AASRepository.CheckIfSubmodelReferenceExistsInAssetAdministrationShellInTransaction(tx, aasID, submodelID); checkErr != nil {
			return checkErr
		}

		submodel, patchErr := s.persistence.SubmodelRepository.MergePatchSubmodelInTransaction(ctx, tx, submodelID, patch, metadataOnly)
		if patchErr != nil {
			return patchErr
		}
		submodelDescriptor, descriptorErr := s.syncConfig.BuildSubmodelDescriptor(submodel)
		if descriptorErr != nil {
			return descriptorErr
		}

		if s.syncConfig.SubmodelRegistryIntegration {
			if upsertErr := s.persistence.SubmodelRegistry.UpsertSubmodelDescriptorInTransaction(
				submodelRegistrySyncContext(ctx, submodelRegistrySyncUpsertOperation), tx, submodelDescriptor,
			); upsertErr != nil {
				return upsertErr
			}
		}

		if s.syncConfig.AASRegistryIntegration {
			return s.embeddedDescriptorUpsert(aasID, submodelDescriptor).syncReferencingShells(ctx, tx)
		}

		return nil
	})
}

// lockShellAndSubmodelInTransaction takes the Shell lock before the Submodel lock,
// the order of environment uploads and DPP writes. The Shell therefore cannot be
// deleted or lose a reference until the transaction ends.
func (s *CustomAASRepositoryService) lockShellAndSubmodelInTransaction(ctx context.Context, tx *sql.Tx, aasID string, submodelID string) error {
	if !s.syncConfig.AASRegistryIntegration {
		return nil
	}
	if err := s.persistence.AASRepository.LockAssetAdministrationShellForUpdateInTransaction(ctx, tx, aasID); err != nil {
		return err
	}
	return lockSubmodelForDescriptorSync(ctx, tx, submodelID)
}

func (s *CustomAASRepositoryService) embeddedDescriptorUpsert(aasID string, submodel commonmodel.SubmodelDescriptor) embeddedDescriptorSync {
	return embeddedDescriptorSync{persistence: s.persistence, syncConfig: s.syncConfig, submodel: submodel, addressedAASID: aasID}
}

func (s *CustomAASRepositoryService) embeddedDescriptorRemoval(aasID string, submodelID string) embeddedDescriptorSync {
	removal := s.embeddedDescriptorUpsert(aasID, commonmodel.SubmodelDescriptor{Id: submodelID})
	removal.remove = true
	return removal
}

func (s *CustomAASRepositoryService) buildReferencedSubmodelDescriptorInTransaction(ctx context.Context, tx *sql.Tx, submodelID string) (commonmodel.SubmodelDescriptor, error) {
	submodel, err := s.persistence.SubmodelRepository.GetSubmodelByIDInTransaction(ctx, tx, submodelID, "core", true, true)
	if err == nil {
		return s.syncConfig.BuildSubmodelDescriptor(submodel)
	}
	if !common.IsErrNotFound(err) && !errors.Is(err, sql.ErrNoRows) {
		return commonmodel.SubmodelDescriptor{}, err
	}
	return commonmodel.SubmodelDescriptor{
		Id:        submodelID,
		Endpoints: s.syncConfig.SubmodelDescriptorEndpoints(submodelID),
	}, nil
}

func extractReferencedSubmodelIdentifier(reference types.IReference) (string, bool) {
	if reference == nil {
		return "", false
	}

	for _, key := range reference.Keys() {
		if key == nil {
			continue
		}

		if key.Type() != types.KeyTypesSubmodel {
			continue
		}

		submodelID := strings.TrimSpace(key.Value())
		if submodelID == "" {
			continue
		}

		return submodelID, true
	}

	return "", false
}

func addOrUpdateEmbeddedSubmodelDescriptor(descriptors []commonmodel.SubmodelDescriptor, descriptor commonmodel.SubmodelDescriptor) []commonmodel.SubmodelDescriptor {
	if len(descriptors) == 0 {
		return []commonmodel.SubmodelDescriptor{descriptor}
	}

	for index, current := range descriptors {
		if current.Id != descriptor.Id {
			continue
		}

		descriptors[index] = descriptor
		return descriptors
	}

	return append(descriptors, descriptor)
}

func removeEmbeddedSubmodelDescriptor(descriptors []commonmodel.SubmodelDescriptor, submodelID string) []commonmodel.SubmodelDescriptor {
	if len(descriptors) == 0 {
		return descriptors
	}

	filtered := make([]commonmodel.SubmodelDescriptor, 0, len(descriptors))
	for _, current := range descriptors {
		if current.Id == submodelID {
			continue
		}
		filtered = append(filtered, current)
	}

	return filtered
}

func newAASRepoErrorResponse(err error, status int, operation string, info string) commonmodel.ImplResponse {
	return common.NewErrorResponse(err, status, "AASREPO", operation, info)
}
