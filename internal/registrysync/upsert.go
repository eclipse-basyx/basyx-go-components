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

package registrysync

import (
	"context"
	"database/sql"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	commonmodel "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
)

// AASDescriptorStore reads and writes AAS descriptors in a transaction.
type AASDescriptorStore interface {
	LockAdministrationShellDescriptorUpsertsInTransaction(context.Context, *sql.Tx, []string) error
	GetAssetAdministrationShellDescriptorByIDInTransaction(context.Context, *sql.Tx, string) (commonmodel.AssetAdministrationShellDescriptor, error)
	UpsertAdministrationShellDescriptorInTransaction(context.Context, *sql.Tx, commonmodel.AssetAdministrationShellDescriptor) error
}

// UpsertAASDescriptor writes a descriptor built by BuildAASDescriptor. A shell
// holds only references to its Submodels, so the stored content of the embedded
// Submodel descriptors it still references is kept.
func UpsertAASDescriptor(ctx context.Context, tx *sql.Tx, store AASDescriptorStore, descriptor commonmodel.AssetAdministrationShellDescriptor) error {
	if err := store.LockAdministrationShellDescriptorUpsertsInTransaction(ctx, tx, []string{descriptor.Id}); err != nil {
		return err
	}
	stored, err := store.GetAssetAdministrationShellDescriptorByIDInTransaction(auth.ContextWithoutQueryFilter(ctx), tx, descriptor.Id)
	if err != nil && !common.IsErrNotFound(err) {
		return err
	}
	keepEmbeddedSubmodelDescriptors(descriptor.SubmodelDescriptors, stored.SubmodelDescriptors)
	return store.UpsertAdministrationShellDescriptorInTransaction(ctx, tx, descriptor)
}

func keepEmbeddedSubmodelDescriptors(submitted []commonmodel.SubmodelDescriptor, stored []commonmodel.SubmodelDescriptor) {
	storedByID := make(map[string]commonmodel.SubmodelDescriptor, len(stored))
	for _, descriptor := range stored {
		storedByID[descriptor.Id] = descriptor
	}
	for index, descriptor := range submitted {
		if kept, exists := storedByID[descriptor.Id]; exists {
			kept.Endpoints = descriptor.Endpoints
			submitted[index] = kept
		}
	}
}
