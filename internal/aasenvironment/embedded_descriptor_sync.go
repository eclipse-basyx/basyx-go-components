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
	"slices"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	commonmodel "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
)

// embeddedDescriptorSync writes one changed or removed Submodel descriptor into
// the AAS descriptors that embed it. addressedAASID names the Shell of a request
// below /shells; only its descriptor is created when it is missing.
type embeddedDescriptorSync struct {
	persistence    *Persistence
	syncConfig     RegistrySyncConfig
	submodel       commonmodel.SubmodelDescriptor
	remove         bool
	addressedAASID string
}

// syncAddressedShell updates the descriptor of the addressed Shell only. The
// caller holds the lock of that Shell.
func (e embeddedDescriptorSync) syncAddressedShell(ctx context.Context, tx *sql.Tx) error {
	if err := e.lockDescriptors(ctx, tx, []string{e.addressedAASID}); err != nil {
		return err
	}
	return e.syncDescriptor(ctx, tx, e.addressedAASID)
}

// syncReferencingShells updates the descriptors of all Shells that reference the
// Submodel. The caller holds the lock of the Submodel identifier.
func (e embeddedDescriptorSync) syncReferencingShells(ctx context.Context, tx *sql.Tx) error {
	aasIDs, err := e.lockReferencingDescriptors(ctx, tx)
	if err != nil {
		return err
	}
	for _, aasID := range aasIDs {
		if err = e.syncDescriptor(ctx, tx, aasID); err != nil {
			return err
		}
	}
	return nil
}

// lockReferencingDescriptors looks the Shells up again after locking, because a
// Shell or its reference may have been deleted while this transaction waited.
func (e embeddedDescriptorSync) lockReferencingDescriptors(ctx context.Context, tx *sql.Tx) ([]string, error) {
	candidates, err := e.referencingAASIDs(ctx, tx)
	if err != nil || len(candidates) == 0 {
		return nil, err
	}
	if err = e.lockDescriptors(ctx, tx, candidates); err != nil {
		return nil, err
	}
	current, err := e.referencingAASIDs(ctx, tx)
	if err != nil {
		return nil, err
	}
	locked := make(map[string]struct{}, len(candidates))
	for _, aasID := range candidates {
		locked[aasID] = struct{}{}
	}
	return slices.DeleteFunc(current, func(aasID string) bool {
		_, isLocked := locked[aasID]
		return !isLocked
	}), nil
}

func (e embeddedDescriptorSync) lockDescriptors(ctx context.Context, tx *sql.Tx, aasIDs []string) error {
	return e.persistence.AASRegistry.LockAdministrationShellDescriptorUpsertsInTransaction(ctx, tx, aasIDs)
}

func (e embeddedDescriptorSync) referencingAASIDs(ctx context.Context, tx *sql.Tx) ([]string, error) {
	aasIDs, err := e.persistence.AASRepository.ListAASIdentifiersBySubmodelIDInTransaction(ctx, tx, e.submodel.Id)
	if err != nil || e.addressedAASID == "" || slices.Contains(aasIDs, e.addressedAASID) {
		return aasIDs, err
	}
	return append(aasIDs, e.addressedAASID), nil
}

func (e embeddedDescriptorSync) syncDescriptor(ctx context.Context, tx *sql.Tx, aasID string) error {
	descriptor, found, err := e.persistence.loadAASDescriptorForSync(ctx, tx, aasID)
	if err != nil || (!found && aasID != e.addressedAASID) {
		return err
	}
	if len(descriptor.Endpoints) > 0 {
		if inSync, compareErr := e.isInSync(descriptor.SubmodelDescriptors); compareErr != nil || inSync {
			return compareErr
		}
	}

	operation := aasRegistrySyncUpsertEmbeddedOperation
	if e.remove {
		operation = aasRegistrySyncDeleteEmbeddedOperation
		descriptor.SubmodelDescriptors = removeEmbeddedSubmodelDescriptor(descriptor.SubmodelDescriptors, e.submodel.Id)
	} else {
		descriptor.SubmodelDescriptors = addOrUpdateEmbeddedSubmodelDescriptor(descriptor.SubmodelDescriptors, e.submodel)
	}
	return e.persistence.upsertSyncedAASDescriptor(ctx, tx, e.syncConfig, operation, descriptor)
}

// isInSync avoids a history entry for every Shell that shares the Submodel when
// a write does not change its descriptor. It compares ToJsonable results, because
// json.Marshal leaves out the values of the SDK types in a descriptor.
func (e embeddedDescriptorSync) isInSync(embedded []commonmodel.SubmodelDescriptor) (bool, error) {
	index := slices.IndexFunc(embedded, func(descriptor commonmodel.SubmodelDescriptor) bool {
		return descriptor.Id == e.submodel.Id
	})
	if e.remove || index < 0 {
		return e.remove && index < 0, nil
	}
	stored, err := embedded[index].ToJsonable()
	if err != nil {
		return false, common.NewInternalServerError("AASENV-ISINSYNC-STOREDTOJSON " + err.Error())
	}
	submitted, err := e.submodel.ToJsonable()
	if err != nil {
		return false, common.NewInternalServerError("AASENV-ISINSYNC-SUBMITTEDTOJSON " + err.Error())
	}
	return registrySyncDescriptorsEqual(stored, submitted)
}

// loadAASDescriptorForSync reads an AAS descriptor that the caller changes and
// writes back as a whole. The caller must hold the descriptor lock already, else
// it overwrites concurrent changes. For a missing descriptor it returns false and
// a descriptor with only the identifier.
func (p *Persistence) loadAASDescriptorForSync(ctx context.Context, tx *sql.Tx, aasID string) (commonmodel.AssetAdministrationShellDescriptor, bool, error) {
	descriptor, err := p.AASRegistry.GetAssetAdministrationShellDescriptorByIDInTransaction(registrySyncReadContext(ctx), tx, aasID)
	found := !common.IsErrNotFound(err)
	if err != nil && found {
		return commonmodel.AssetAdministrationShellDescriptor{}, false, err
	}
	if !found {
		descriptor = commonmodel.AssetAdministrationShellDescriptor{Id: aasID}
	}
	return descriptor, found, nil
}

func (p *Persistence) upsertSyncedAASDescriptor(ctx context.Context, tx *sql.Tx, syncConfig RegistrySyncConfig, operation string, descriptor commonmodel.AssetAdministrationShellDescriptor) error {
	if len(descriptor.Endpoints) == 0 {
		descriptor.Endpoints = syncConfig.AASDescriptorEndpoints(descriptor.Id)
	}
	return p.AASRegistry.UpsertAdministrationShellDescriptorInTransaction(aasRegistrySyncContext(ctx, operation), tx, descriptor)
}

// lockSubmodelForDescriptorSync serializes writes of a Submodel and of references
// to it. It locks the identifier, because a Submodel that is being created has no
// row yet. Take it before any row lock of the Submodel.
func lockSubmodelForDescriptorSync(ctx context.Context, tx *sql.Tx, submodelID string) error {
	return history.AcquireMutationLocksTx(ctx, tx, history.TableSubmodel, []string{submodelID})
}
