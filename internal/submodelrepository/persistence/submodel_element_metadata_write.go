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

package persistence

import (
	"context"
	"database/sql"
	"errors"

	"github.com/FriedJannik/aas-go-sdk/reporting"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/FriedJannik/aas-go-sdk/verification"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	submodelpath "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/path"
	submodelelements "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/submodelElements"
	persistenceutils "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/utils"
)

// PatchSubmodelElementMetadata applies only the supplied metadata fields and
// verifies authorization, stored values, and history in one writer transaction.
func (s *SubmodelDatabase) PatchSubmodelElementMetadata(ctx context.Context, submodelID, path string, patch map[string]any) (err error) {
	if submodelID == "" || path == "" {
		return common.NewErrBadRequest("SMREPO-PATCHSMEMETA-IDENTIFIER Submodel ID and element path are required")
	}
	if _, err = submodelpath.ParseIDShortPathSegments(path); err != nil {
		return common.NewErrBadRequest("SMREPO-PATCHSMEMETA-PATH " + err.Error())
	}
	if err = validatePatchedIDShort(patch, path, "SMREPO-PATCHSMEMETA"); err != nil {
		return err
	}
	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMEMETA-STARTTX " + err.Error())
	}
	defer cleanup(&err)
	shouldEnforce, err := shouldEnforceFormula(ctx, "SMREPO-PATCHSMEMETA-SHOULDENFORCE")
	if err != nil {
		return err
	}
	if shouldEnforce {
		ctx, err = s.ensureSubmodelElementCanBeUpdated(ctx, tx, submodelID, path)
		if err != nil {
			return err
		}
	}
	previousSnapshot, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}
	updatedPath, err := s.patchSubmodelElementMetadataTx(ctx, tx, submodelID, path, patch, shouldEnforce)
	if err != nil {
		return err
	}
	if err = s.appendChangedSubmodelElementHistoryTx(ctx, tx, submodelID, previousSnapshot, submodelElementRootMutation{
		previousPath: path,
		currentPath:  updatedPath,
	}); err != nil {
		return err
	}
	return common.CommitTransaction(tx)
}

// patchSubmodelElementMetadataTx returns the path of the element after the write.
func (s *SubmodelDatabase) patchSubmodelElementMetadataTx(ctx context.Context, tx *sql.Tx, submodelID, path string, patch map[string]any, shouldEnforce bool) (string, error) {
	submodelDatabaseID, target, err := lockMetadataTargetTx(ctx, tx, submodelID, path)
	if err != nil {
		return "", err
	}
	if shouldEnforce {
		if err = s.ensureUpdatedSubmodelElementIsVisible(ctx, tx, submodelID, path); err != nil {
			return "", err
		}
	}
	if err = s.verifyPatchedArraysNotEmpty(patch); err != nil {
		return "", err
	}
	current, err := readMetadataValueTypeStateTx(ctx, tx, submodelID, path, patch)
	if err != nil {
		return "", err
	}
	if err = submodelelements.ApplyMetadataPatchTx(ctx, tx, target, patch, current); err != nil {
		return "", err
	}
	updatedPath, err := s.applyPatchedIDShortTx(ctx, tx, submodelID, submodelDatabaseID, path, patch)
	if err != nil {
		return "", err
	}
	if shouldEnforce {
		if err = s.ensureUpdatedSubmodelElementIsVisible(ctx, tx, submodelID, updatedPath); err != nil {
			return "", err
		}
	}
	return updatedPath, s.verifyWrittenSubmodelElementTx(ctx, tx, submodelID, updatedPath, target.ModelType == types.ModelTypeSubmodelElementList, "SMREPO-PATCHSMEMETA-VERIFY")
}

// verifyPatchedArraysNotEmpty checks the patch itself, because an empty array is
// stored like a missing one and the persisted element no longer shows it.
func (s *SubmodelDatabase) verifyPatchedArraysNotEmpty(patch map[string]any) error {
	return s.verifyWithMode("SMREPO-PATCHSMEMETA-VERIFY", true, func(collector func(*verification.VerificationError) bool) {
		for field, value := range patch {
			if items, isArray := value.([]any); isArray && len(items) == 0 {
				collector(&verification.VerificationError{Path: &reporting.Path{}, Message: field + " must be either not set or have at least one item"})
			}
		}
	})
}

func lockMetadataTargetTx(ctx context.Context, tx *sql.Tx, submodelID, path string) (int, submodelelements.MetadataTarget, error) {
	submodelDatabaseID, err := persistenceutils.GetSubmodelDatabaseIDForNoKeyUpdateContext(ctx, tx, submodelID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, submodelelements.MetadataTarget{}, common.NewErrNotFound("SMREPO-PATCHSMEMETA-SMNOTFOUND " + submodelID)
		}
		return 0, submodelelements.MetadataTarget{}, common.NewInternalServerError("SMREPO-PATCHSMEMETA-LOCKSUBMODEL " + err.Error())
	}
	target, err := submodelelements.LockMetadataTargetTx(ctx, tx, submodelDatabaseID, path)
	return submodelDatabaseID, target, err
}

func readMetadataValueTypeStateTx(ctx context.Context, tx *sql.Tx, submodelID, path string, patch map[string]any) (types.ISubmodelElement, error) {
	if _, present := patch["valueType"]; !present {
		return nil, nil
	}
	return submodelelements.GetSubmodelElementWithoutChildrenByPathTx(auth.ContextWithoutQueryFilter(ctx), tx, submodelID, path, false)
}
