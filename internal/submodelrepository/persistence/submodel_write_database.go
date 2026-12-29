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
// Author: Jannik Fried (Fraunhofer IESE)

package persistence

import (
	"context"
	"database/sql"
	"errors"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/FriedJannik/aas-go-sdk/verification"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/createprecheck"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	submodelqueries "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/queries"
	submodelelements "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/submodelElements"
	persistenceutils "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/utils"
	"github.com/jackc/pgx/v5/pgconn"
)

// CreateSubmodel creates a new submodel and performs an ABAC re-check before commit when ABAC is enabled.
func (s *SubmodelDatabase) CreateSubmodel(ctx context.Context, submodel types.ISubmodel) (err error) {
	if err := s.verifySubmodelWithElements(submodel, "SMREPO-NEWSM", true); err != nil {
		return err
	}

	tx, cu, err := common.StartTransaction(s.db)
	if err != nil {
		return common.NewInternalServerError("SMREPO-NEWSM-STARTTX " + err.Error())
	}
	defer cu(&err)

	if err = s.createSubmodelInTransactionValidated(ctx, tx, submodel); err != nil {
		return err
	}

	if err = s.appendCurrentSubmodelHistoryTx(ctx, tx, submodel.ID(), nil, history.ChangeCreated); err != nil {
		return err
	}

	err = common.CommitTransaction(tx)
	if err != nil {
		return common.CommitError("SMREPO-NEWSM-CREATE-COMMIT", err)
	}

	return nil
}

// CreateSubmodelInTransaction creates a new submodel inside an existing transaction.
func (s *SubmodelDatabase) CreateSubmodelInTransaction(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel) error {
	if tx == nil {
		return common.NewInternalServerError("SMREPO-NEWSM-NILTX transaction must not be nil")
	}

	if err := s.verifySubmodelWithElements(submodel, "SMREPO-NEWSM", true); err != nil {
		return err
	}

	if err := s.createSubmodelInTransactionValidated(ctx, tx, submodel); err != nil {
		return err
	}
	return s.appendCurrentSubmodelHistoryTx(ctx, tx, submodel.ID(), nil, history.ChangeCreated)
}

func (s *SubmodelDatabase) createSubmodelInTransactionValidated(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel) error {
	if err := history.LockMutationTx(ctx, tx, history.TableSubmodel, submodel.ID()); err != nil {
		return err
	}
	if err := s.ensureVisibleSubmodelCreateDoesNotExist(ctx, tx, submodel.ID()); err != nil {
		return err
	}

	err := s.createSubmodelInTransaction(ctx, tx, submodel)
	if err != nil {
		return err
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "SMREPO-NEWSM-SHOULDENFORCE")
	if enforceErr != nil {
		return enforceErr
	}
	if shouldEnforce {
		exists, visible, visErr := s.checkSubmodelVisibilityInTx(ctx, tx, submodel.ID())
		if visErr != nil {
			return visErr
		}
		if !exists {
			return common.NewInternalServerError("SMREPO-NEWSM-ABACCHECKMISSING created submodel not found before commit")
		}
		if !visible {
			return common.NewErrDenied("SMREPO-NEWSM-ABACDENIED Created submodel is not accessible under ABAC constraints")
		}
	}
	return nil
}

func (s *SubmodelDatabase) ensureVisibleSubmodelCreateDoesNotExist(ctx context.Context, tx *sql.Tx, submodelID string) error {
	if createprecheck.CanSkipExistenceCheck(ctx) {
		return nil
	}
	return createprecheck.EnsureVisibleCreate(
		ctx,
		func(context.Context) (bool, error) {
			_, err := persistenceutils.GetSubmodelDatabaseID(tx, submodelID)
			if err == nil {
				return true, nil
			}
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			return false, common.NewInternalServerError("SMREPO-NEWSM-CHKDUP-GETSMDATABASEID " + err.Error())
		},
		func(readCtx context.Context) error {
			exists, visible, err := s.checkSubmodelVisibilityInTx(readCtx, tx, submodelID)
			if err != nil {
				return err
			}
			if !exists {
				return common.NewErrNotFound("SMREPO-NEWSM-CHKDUP-NOTFOUND existing submodel not found")
			}
			if !visible {
				return common.NewErrDenied("SMREPO-NEWSM-CHKDUP-ABACDENIED existing submodel is not accessible under ABAC constraints")
			}
			return nil
		},
		"SMREPO-NEWSM-CREATE-CONFLICT submodel identifier already exists",
		"SMREPO-NEWSM-CHKDUP-ABACDENIED existing submodel is not accessible under ABAC constraints",
	)
}

// createSubmodelInTransaction inserts a new Submodel, fills its missing
// administrative creator and makes an authenticated creator its ReBAC owner.
func (s *SubmodelDatabase) createSubmodelInTransaction(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel) error {
	auth.FillReBACCreator(ctx, submodel)
	if err := s.insertSubmodelInTransaction(ctx, tx, submodel); err != nil {
		return err
	}
	if err := auth.RecordReBACResourceCreated(ctx, tx, auth.SemanticResourceSM, submodel.ID()); err != nil {
		return common.NewInternalServerError("SMREPO-NEWSM-CREATE-REBACOWNER " + err.Error())
	}
	return touchSubmodel(ctx, tx, submodel.ID(), conditional.OpCreate)
}

// insertSubmodelInTransaction inserts the Submodel rows.
func (s *SubmodelDatabase) insertSubmodelInTransaction(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel) error {
	ids, args, err := submodelqueries.BuildInsertSubmodelSQL(submodel)
	if err != nil {
		return common.NewInternalServerError("SMREPO-NEWSM-CREATE-INSERTSQL " + err.Error())
	}

	var submodelDBID int64
	if err := tx.QueryRow(ids, args...).Scan(&submodelDBID); err != nil {
		if mappedErr := mapCreateSubmodelInsertError(err); mappedErr != nil {
			return mappedErr
		}
		return common.NewInternalServerError("SMREPO-NEWSM-CREATE-EXECSQL " + err.Error())
	}

	jsonizedPayload, err := jsonizeSubmodelPayload(submodel)
	if err != nil {
		return common.NewInternalServerError("SMREPO-NEWSM-CREATE-JSON " + err.Error())
	}

	ids, args, err = submodelqueries.BuildInsertSubmodelPayloadSQL(
		submodelDBID,
		jsonizedPayload.description,
		jsonizedPayload.displayName,
		jsonizedPayload.administrativeInformation,
		jsonizedPayload.embeddedDataSpecification,
		jsonizedPayload.supplementalSemanticIDs,
		jsonizedPayload.extensions,
		jsonizedPayload.qualifiers,
	)
	if err != nil {
		return common.NewInternalServerError("SMREPO-NEWSM-CREATE-PAYLOADSQL " + err.Error())
	}
	metadataBatch := &common.PostgreSQLBatch{}
	metadataBatch.AppendStatement(ids, args...)
	if err = metadataBatch.AppendContextReferences(
		submodelDBID,
		submodel.SupplementalSemanticIDs(),
		common.TblSubmodelSuppSemantic,
		common.ColSubmodelID,
	); err != nil {
		return common.NewInternalServerError("SMREPO-NEWSM-CREATE-SUPPSEM " + err.Error())
	}
	if err = appendSubmodelSemanticIDCreate(metadataBatch, submodelDBID, submodel.SemanticID()); err != nil {
		return err
	}
	if len(submodel.SubmodelElements()) > 0 {
		submodelDatabaseID, conversionErr := submodelDatabaseIDAsInt(submodelDBID)
		if conversionErr != nil {
			return conversionErr
		}

		_, err = submodelelements.InsertSubmodelElementsForSubmodelDatabaseIDContext(ctx, s.db, submodelDatabaseID, submodel.SubmodelElements(), tx, nil, metadataBatch)
		if err != nil {
			return err
		}
		return nil
	}

	if err = common.ExecutePostgreSQLBatchInTransaction(ctx, tx, metadataBatch.Statements()); err != nil {
		return common.NewInternalServerError("SMREPO-NEWSM-CREATE-EXECMETADATABATCH " + err.Error())
	}

	return nil
}

func appendSubmodelSemanticIDCreate(batch *common.PostgreSQLBatch, submodelDBID int64, semanticID types.IReference) error {
	if semanticID == nil {
		return nil
	}
	builders := []struct {
		code  string
		build func() (string, []any, error)
	}{
		{"SMREPO-NEWSM-CREATE-SEMIDREFSQL", func() (string, []any, error) {
			return submodelqueries.BuildInsertSubmodelSemanticIDReferenceSQL(submodelDBID, semanticID)
		}},
		{"SMREPO-NEWSM-CREATE-SEMIDKEYSQL", func() (string, []any, error) {
			return submodelqueries.BuildInsertSubmodelSemanticIDReferenceKeysSQL(submodelDBID, semanticID)
		}},
		{"SMREPO-NEWSM-CREATE-SEMIDPAYLOADSQL", func() (string, []any, error) {
			return submodelqueries.BuildInsertSubmodelSemanticIDReferencePayloadSQL(submodelDBID, semanticID)
		}},
	}
	for _, builder := range builders {
		query, args, err := builder.build()
		if err != nil {
			return common.NewInternalServerError(builder.code + " " + err.Error())
		}
		if query != "" {
			batch.AppendStatement(query, args...)
		}
	}
	return nil
}

func submodelDatabaseIDAsInt(submodelDBID int64) (int, error) {
	if submodelDBID <= 0 || submodelDBID > int64(int(^uint(0)>>1)) {
		return 0, common.NewInternalServerError("SMREPO-NEWSM-CREATESM-SMDATABASEIDRANGE Submodel database ID is outside the supported integer range")
	}
	return int(submodelDBID), nil
}

func (s *SubmodelDatabase) verifySubmodel(submodel types.ISubmodel, errorPrefix string, discloseDetails bool) error {
	return s.verifyWithMode(errorPrefix, discloseDetails, func(collector func(*verification.VerificationError) bool) {
		verification.VerifySubmodel(submodel, collector)
	})
}

func (s *SubmodelDatabase) verifySubmodelWithElements(submodel types.ISubmodel, errorScope string, discloseDetails bool) error {
	if err := requireSubmodelIDShorts(submodel, errorScope); err != nil {
		return err
	}
	return s.verifySubmodel(submodel, errorScope+"-VERIFY", discloseDetails)
}

func (s *SubmodelDatabase) verifySubmodelMetadata(submodel types.ISubmodel, discloseDetails bool) error {
	if err := common.ValidateOptionalIDShort("SMREPO-PATCHSMMETA", "Submodel in the request body", submodel.IDShort()); err != nil {
		return err
	}
	return s.verifySubmodel(submodel, "SMREPO-PATCHSMMETA-VERIFY", discloseDetails)
}

func (s *SubmodelDatabase) verificationEnabled() bool {
	return gen.NormalizeVerificationMode(s.verificationMode) != gen.VerificationModeOff
}

func (s *SubmodelDatabase) verifySubmodelElement(submodelElement types.ISubmodelElement, errorPrefix string, discloseDetails bool) error {
	return s.verifyWithMode(errorPrefix, discloseDetails, func(collector func(*verification.VerificationError) bool) {
		verification.Verify(submodelElement, collector)
	})
}

func (s *SubmodelDatabase) verifyWithMode(errorPrefix string, discloseDetails bool, verify func(func(*verification.VerificationError) bool)) error {
	return gen.ValidateWithMode(
		s.verificationMode,
		errorPrefix,
		verify,
		func(message string) error {
			if !discloseDetails {
				return common.NewErrBadRequest(errorPrefix + " the result violates metamodel constraints")
			}
			return common.NewErrBadRequest(errorPrefix + " " + message)
		},
	)
}

// MergePatchSubmodel merges patch into the stored Submodel like
// MergePatchSubmodelInTransaction in its own transaction.
func (s *SubmodelDatabase) MergePatchSubmodel(ctx context.Context, submodelID string, patch map[string]any, metadataOnly bool) error {
	return common.ExecuteInTransaction(s.db, "SMREPO-PATCHSM-STARTTX", "SMREPO-PATCHSM-COMMIT", func(tx *sql.Tx) error {
		_, err := s.MergePatchSubmodelInTransaction(ctx, tx, submodelID, patch, metadataOnly)
		return err
	})
}

// MergePatchSubmodelInTransaction locks the Submodel before it reads the stored
// metadata, so the merge with patch cannot miss an overlapping write. The stored
// elements stay untouched unless patch sets them, which metadataOnly rejects. It
// returns the merged Submodel.
func (s *SubmodelDatabase) MergePatchSubmodelInTransaction(ctx context.Context, tx *sql.Tx, submodelID string, patch map[string]any, metadataOnly bool) (types.ISubmodel, error) {
	if err := validateSubmodelPatch(submodelID, patch, metadataOnly); err != nil {
		return nil, err
	}
	mergeCtx, err := auth.ContextWithoutFragmentFilters(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := s.GetSubmodelByIDForUpdateInTransaction(mergeCtx, tx, submodelID, "", true, true)
	if err != nil {
		return nil, err
	}
	existingJSON, err := jsonization.ToJsonable(existing)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-PATCHSM-EXISTINGTOJSON " + err.Error())
	}
	mergedJSON := common.MergeMetadataPatch(existingJSON, patch)
	_, replacesElements := patch["submodelElements"]
	if !replacesElements {
		delete(mergedJSON, "submodelElements")
	}
	merged, err := jsonization.SubmodelFromJsonable(mergedJSON)
	if err != nil {
		return nil, common.NewErrBadRequest("SMREPO-PATCHSM-MERGEDFROMJSON " + err.Error())
	}
	if !replacesElements {
		return merged, s.PatchSubmodelMetadataInTransaction(ctx, submodelID, tx, merged)
	}
	return merged, s.PatchSubmodelInTransaction(ctx, submodelID, tx, merged)
}

func validateSubmodelPatch(submodelID string, patch map[string]any, metadataOnly bool) error {
	if err := requireUnchangedField(patch, "modelType", "Submodel"); err != nil {
		return err
	}
	if err := requireUnchangedField(patch, "id", submodelID); err != nil {
		return err
	}
	if metadataOnly {
		return common.ValidateSubmodelMetadataPatchFields(patch)
	}
	return nil
}

// PatchSubmodelInTransaction reconciles an existing submodel with the patched state and appends history in an existing transaction.
func (s *SubmodelDatabase) PatchSubmodelInTransaction(ctx context.Context, submodelID string, tx *sql.Tx, submodel types.ISubmodel) error {
	if tx == nil {
		return common.NewInternalServerError("SMREPO-PATCHSM-NILTX transaction must not be nil")
	}
	if submodelID != submodel.ID() {
		return common.NewErrBadRequest("SMREPO-PATCHSM-IDMISMATCH Submodel ID in path and body do not match")
	}

	if err := s.verifySubmodelWithElements(submodel, "SMREPO-PATCHSM", auth.GetQueryFilter(ctx) == nil); err != nil {
		return err
	}
	previousSnapshot, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}

	if err = s.patchSubmodelInTransactionValidated(ctx, submodelID, tx, submodel); err != nil {
		return err
	}
	return s.appendCurrentSubmodelHistoryTx(ctx, tx, submodelID, previousSnapshot, history.ChangeUpdated)
}

func (s *SubmodelDatabase) patchSubmodelInTransactionValidated(ctx context.Context, submodelID string, tx *sql.Tx, submodel types.ISubmodel) error {
	shouldEnforce, err := shouldEnforceFormula(ctx, "SMREPO-PATCHSM-SHOULDENFORCE")
	if err != nil {
		return err
	}
	if shouldEnforce {
		if err = s.ensureSubmodelUpdateStateVisible(ctx, tx, submodelID, "existing"); err != nil {
			return err
		}
	}
	if err = s.reconcileExistingSubmodelForPatchTx(ctx, tx, submodel); err != nil {
		return err
	}
	if shouldEnforce {
		return s.ensureSubmodelUpdateStateVisible(ctx, tx, submodelID, "prospective")
	}
	return nil
}

// reconcileExistingSubmodelForPatchTx writes only the differences between the
// stored Submodel and the patched Submodel, so the Submodel and its unchanged
// elements keep their rows.
func (s *SubmodelDatabase) reconcileExistingSubmodelForPatchTx(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel) error {
	submodelDatabaseID, err := persistenceutils.GetSubmodelDatabaseIDForUpdateContext(ctx, tx, submodel.ID())
	if errors.Is(err, sql.ErrNoRows) {
		return common.NewErrNotFound("SMREPO-PATCHSM-NOTFOUND Submodel with ID '" + submodel.ID() + "' not found")
	}
	if err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSM-LOCKSUBMODEL " + err.Error())
	}
	previous, err := s.readExistingPutSubmodelStateTx(auth.ContextWithoutQueryFilter(ctx), tx, submodelDatabaseID, submodel.ID())
	if err != nil {
		return err
	}
	plan, err := s.buildPersistedSubmodelReconciliationPlanTx(ctx, tx, submodelDatabaseID, previous, submodel)
	if err != nil {
		return err
	}
	return s.writeWithAttachmentPathCheckTx(ctx, tx, submodel.ID(), func() error {
		return s.executeSubmodelReconciliationTx(ctx, tx, submodel.ID(), plan)
	})
}

// PatchSubmodelMetadataInTransaction updates submodel metadata and appends history in an existing transaction.
func (s *SubmodelDatabase) PatchSubmodelMetadataInTransaction(ctx context.Context, submodelID string, tx *sql.Tx, submodel types.ISubmodel) error {
	if tx == nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-NILTX transaction must not be nil")
	}
	if submodelID != submodel.ID() {
		return common.NewErrBadRequest("SMREPO-PATCHSMMETA-IDMISMATCH Submodel ID in path and body do not match")
	}

	if err := s.verifySubmodelMetadata(submodel, auth.GetQueryFilter(ctx) == nil); err != nil {
		return err
	}
	previousSnapshot, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}

	if err = s.patchSubmodelMetadataInTransactionValidated(ctx, submodelID, tx, submodel); err != nil {
		return err
	}
	return s.appendSubmodelMetadataHistoryTx(ctx, tx, submodelID, previousSnapshot)
}

func (s *SubmodelDatabase) patchSubmodelMetadataInTransactionValidated(ctx context.Context, submodelID string, tx *sql.Tx, submodel types.ISubmodel) error {
	shouldEnforce, err := shouldEnforceFormula(ctx, "SMREPO-PATCHSMMETA-SHOULDENFORCE")
	if err != nil {
		return err
	}
	if shouldEnforce {
		if err = s.ensureSubmodelUpdateStateVisible(ctx, tx, submodelID, "existing"); err != nil {
			return err
		}
	}
	if err = s.patchSubmodelMetadataInTransaction(tx, submodelID, submodel); err != nil {
		return err
	}
	if shouldEnforce {
		return s.ensureSubmodelUpdateStateVisible(ctx, tx, submodelID, "prospective")
	}
	return nil
}

func (s *SubmodelDatabase) ensureSubmodelUpdateStateVisible(ctx context.Context, tx *sql.Tx, submodelID string, state string) error {
	exists, visible, err := s.checkSubmodelVisibilityInTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}
	if !exists {
		return common.NewErrNotFound("SMREPO-UPDSM-ABACNOTFOUND " + state + " submodel was not found")
	}
	if !visible {
		return common.NewErrDenied("SMREPO-UPDSM-ABACDENIED " + state + " submodel is not accessible under ABAC constraints")
	}
	return nil
}

// PutSubmodel creates or replaces a submodel and checks ABAC access on old/new state before commit when ABAC is enabled.
func (s *SubmodelDatabase) PutSubmodel(ctx context.Context, submodelID string, submodel types.ISubmodel) (bool, error) {
	if submodelID != submodel.ID() {
		return false, common.NewErrBadRequest("SMREPO-PUTSM-IDMISMATCH Submodel ID in path and body do not match")
	}

	if err := s.verifySubmodelWithElements(submodel, "SMREPO-PUTSM", true); err != nil {
		return false, err
	}

	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return false, common.NewInternalServerError("SMREPO-PUTSM-STARTTX " + err.Error())
	}
	defer cleanup(&err)

	result, err := s.putSubmodelInTransaction(ctx, tx, submodelID, submodel)
	if err != nil {
		return false, err
	}

	err = common.CommitTransaction(tx)
	if err != nil {
		return false, common.CommitError("SMREPO-PUTSM-COMMIT", err)
	}

	return result.IsUpdate, nil
}

// PutSubmodelWithResult creates or replaces a submodel and reports whether persisted
// content changed, including the previous submodel state for diffing.
func (s *SubmodelDatabase) PutSubmodelWithResult(ctx context.Context, submodelID string, submodel types.ISubmodel) (PutSubmodelResult, error) {
	if submodelID != submodel.ID() {
		return PutSubmodelResult{}, common.NewErrBadRequest("SMREPO-PUTSM-IDMISMATCH Submodel ID in path and body do not match")
	}

	if err := s.verifySubmodelWithElements(submodel, "SMREPO-PUTSM", true); err != nil {
		return PutSubmodelResult{}, err
	}

	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return PutSubmodelResult{}, common.NewInternalServerError("SMREPO-PUTSM-STARTTX " + err.Error())
	}
	defer cleanup(&err)

	result, err := s.putSubmodelInTransaction(ctx, tx, submodelID, submodel)
	if err != nil {
		return PutSubmodelResult{}, err
	}

	err = common.CommitTransaction(tx)
	if err != nil {
		return PutSubmodelResult{}, common.CommitError("SMREPO-PUTSM-COMMIT", err)
	}

	return result, nil
}

// PutSubmodelResult describes the repository mutation performed by a PUT.
type PutSubmodelResult struct {
	IsUpdate bool
	Changed  bool
	Previous types.ISubmodel
}

// PutSubmodelInTransaction creates or replaces a submodel within an existing transaction.
func (s *SubmodelDatabase) PutSubmodelInTransaction(ctx context.Context, tx *sql.Tx, submodelID string, submodel types.ISubmodel) (bool, error) {
	result, err := s.PutSubmodelInTransactionWithResult(ctx, tx, submodelID, submodel)
	return result.IsUpdate, err
}

// PutSubmodelInTransactionWithResult creates or replaces a submodel and reports whether persisted content changed.
func (s *SubmodelDatabase) PutSubmodelInTransactionWithResult(ctx context.Context, tx *sql.Tx, submodelID string, submodel types.ISubmodel) (PutSubmodelResult, error) {
	if tx == nil {
		return PutSubmodelResult{}, common.NewInternalServerError("SMREPO-PUTSM-NILTX transaction must not be nil")
	}
	if submodelID != submodel.ID() {
		return PutSubmodelResult{}, common.NewErrBadRequest("SMREPO-PUTSM-IDMISMATCH Submodel ID in path and body do not match")
	}

	if err := s.verifySubmodelWithElements(submodel, "SMREPO-PUTSM", true); err != nil {
		return PutSubmodelResult{}, err
	}

	return s.putSubmodelInTransaction(ctx, tx, submodelID, submodel)
}

func (s *SubmodelDatabase) putSubmodelInTransaction(ctx context.Context, tx *sql.Tx, submodelID string, submodel types.ISubmodel) (PutSubmodelResult, error) {
	if err := history.LockMutationTx(ctx, tx, history.TableSubmodel, submodelID); err != nil {
		return PutSubmodelResult{}, err
	}

	submodelDatabaseID, err := persistenceutils.GetSubmodelDatabaseIDForUpdate(tx, submodelID)
	if errors.Is(err, sql.ErrNoRows) {
		if _, createErr := s.createSubmodelForPutTx(ctx, tx, submodel); createErr != nil {
			return PutSubmodelResult{}, createErr
		}
		return PutSubmodelResult{Changed: true}, nil
	}
	if err != nil {
		return PutSubmodelResult{}, common.NewInternalServerError("SMREPO-PUTSM-LOCKSUBMODEL " + err.Error())
	}
	return s.reconcileExistingSubmodelForPutTx(ctx, tx, submodelDatabaseID, submodel)
}

func (s *SubmodelDatabase) createSubmodelForPutTx(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel) (bool, error) {
	readCtx, shouldEnforce, err := selectPutFormulaContext(ctx, false)
	if err != nil {
		return false, err
	}
	if err = s.createSubmodelInTransaction(ctx, tx, submodel); err != nil {
		return false, err
	}
	recordHistory := history.MutationRecordingEnabled()
	persisted := submodel
	if shouldEnforce || recordHistory {
		submodelDatabaseID, resolveErr := persistenceutils.GetSubmodelDatabaseID(tx, submodel.ID())
		if resolveErr != nil {
			return false, common.NewInternalServerError("SMREPO-PUTSM-RESOLVECREATED " + resolveErr.Error())
		}
		persisted, err = s.readPutSubmodelStateTx(readCtx, tx, submodelDatabaseID, submodel.ID())
		if err != nil {
			return false, mapPutReadbackError(err, shouldEnforce, false)
		}
	}
	if recordHistory {
		if err = s.appendSubmodelHistoryTx(ctx, tx, persisted, nil, history.ChangeCreated, false); err != nil {
			return false, err
		}
	}
	return false, nil
}

func (s *SubmodelDatabase) reconcileExistingSubmodelForPutTx(ctx context.Context, tx *sql.Tx, submodelDatabaseID int, submitted types.ISubmodel) (PutSubmodelResult, error) {
	readCtx, shouldEnforce, err := selectPutFormulaContext(ctx, true)
	if err != nil {
		return PutSubmodelResult{}, err
	}
	previous, err := s.readExistingPutSubmodelStateTx(readCtx, tx, submodelDatabaseID, submitted.ID())
	if err != nil {
		return PutSubmodelResult{}, mapPutReadbackError(err, shouldEnforce, true)
	}
	previousSnapshot, err := s.previousSubmodelSnapshotTx(ctx, tx, previous)
	if err != nil {
		return PutSubmodelResult{}, err
	}
	plan, err := s.buildPersistedSubmodelReconciliationPlanTx(ctx, tx, submodelDatabaseID, previous, submitted)
	if err != nil {
		return PutSubmodelResult{}, err
	}
	if !plan.hasLiveMutation() {
		persisted := previous
		if shouldEnforce {
			persisted, err = s.readExistingPutSubmodelStateTx(readCtx, tx, submodelDatabaseID, submitted.ID())
			if err != nil {
				return PutSubmodelResult{}, mapPutReadbackError(err, true, false)
			}
		}
		if err = s.appendAcknowledgedSubmodelPutHistoryTx(ctx, tx, previousSnapshot, persisted, false); err != nil {
			return PutSubmodelResult{}, err
		}
		return PutSubmodelResult{IsUpdate: true, Previous: previous}, nil
	}
	if err = s.writeWithAttachmentPathCheckTx(ctx, tx, submitted.ID(), func() error {
		return s.executeSubmodelReconciliationTx(ctx, tx, submitted.ID(), plan)
	}); err != nil {
		return PutSubmodelResult{}, err
	}
	recordHistory := history.MutationRecordingEnabled()
	if !shouldEnforce && !recordHistory {
		return PutSubmodelResult{IsUpdate: true, Changed: true, Previous: previous}, nil
	}
	persisted, err := s.readExistingPutSubmodelStateTx(readCtx, tx, submodelDatabaseID, submitted.ID())
	if err != nil {
		return PutSubmodelResult{}, mapPutReadbackError(err, shouldEnforce, false)
	}
	if err = s.appendAcknowledgedSubmodelPutHistoryTx(ctx, tx, previousSnapshot, persisted, true); err != nil {
		return PutSubmodelResult{}, err
	}
	return PutSubmodelResult{IsUpdate: true, Changed: true, Previous: previous}, nil
}

func (s *SubmodelDatabase) appendAcknowledgedSubmodelPutHistoryTx(
	ctx context.Context,
	tx *sql.Tx,
	previousSnapshot map[string]any,
	persisted types.ISubmodel,
	contentChanged bool,
) error {
	if !history.MutationRecordingEnabled() {
		return nil
	}
	if contentChanged {
		return s.appendSubmodelHistoryTx(ctx, tx, persisted, previousSnapshot, history.ChangeUpdated, false)
	}
	return s.appendAcknowledgedSubmodelHistoryTx(ctx, tx, persisted, previousSnapshot, history.ChangeUpdated, false)
}

func (s *SubmodelDatabase) executeSubmodelReconciliationTx(
	ctx context.Context,
	tx *sql.Tx,
	submodelID string,
	plan submodelReconciliationPlan,
) error {
	if !plan.hasLiveMutation() {
		return nil
	}
	deferSiblingConstraints := plan.requiresDeferredSiblingConstraints()
	if deferSiblingConstraints {
		if err := deferSubmodelElementReconciliationConstraints(ctx, tx); err != nil {
			return err
		}
	}
	if _, err := executeSubmodelReconciliationStatement(ctx, tx, submodelID, plan); err != nil {
		return err
	}
	if deferSiblingConstraints {
		return enforceSubmodelElementReconciliationConstraints(ctx, tx)
	}
	return nil
}

func selectPutFormulaContext(ctx context.Context, exists bool) (context.Context, bool, error) {
	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "SMREPO-PUTSM-SHOULDENFORCE")
	if enforceErr != nil {
		return nil, false, enforceErr
	}
	if !shouldEnforce {
		return auth.ContextWithoutQueryFilter(ctx), false, nil
	}
	return auth.SelectPutFormulaByExistence(ctx, exists), true, nil
}

func (s *SubmodelDatabase) readPutSubmodelStateTx(ctx context.Context, tx *sql.Tx, submodelDatabaseID int, submodelID string) (types.ISubmodel, error) {
	return s.readPutSubmodelStateWithElementsTx(
		ctx, tx, submodelDatabaseID, submodelID, readPutSubmodelElementsTx,
	)
}

func (s *SubmodelDatabase) readExistingPutSubmodelStateTx(ctx context.Context, tx *sql.Tx, submodelDatabaseID int, submodelID string) (types.ISubmodel, error) {
	return s.readPutSubmodelStateWithElementsTx(
		ctx, tx, submodelDatabaseID, submodelID, readPutSubmodelElementsWithGenericPlanTx,
	)
}

func (s *SubmodelDatabase) readPutSubmodelStateWithElementsTx(
	ctx context.Context,
	tx *sql.Tx,
	submodelDatabaseID int,
	submodelID string,
	readElements func(context.Context, *sql.Tx, int) ([]types.ISubmodelElement, error),
) (types.ISubmodel, error) {
	metadataCtx, err := auth.ContextWithoutFragmentFilters(ctx)
	if err != nil {
		return nil, err
	}
	submodel, err := s.getSubmodelMetadataByIDInTransaction(metadataCtx, tx, submodelID)
	if err != nil {
		return nil, err
	}
	elements, err := readElements(ctx, tx, submodelDatabaseID)
	if err != nil {
		return nil, err
	}
	submodel.SetSubmodelElements(elements)
	return submodel, nil
}

func readPutSubmodelElementsTx(ctx context.Context, tx *sql.Tx, submodelDatabaseID int) ([]types.ISubmodelElement, error) {
	return submodelelements.GetSubmodelElementsByDatabaseIDTx(
		auth.ContextWithoutQueryFilter(ctx), tx, submodelDatabaseID, true,
	)
}

func readPutSubmodelElementsWithGenericPlanTx(ctx context.Context, tx *sql.Tx, submodelDatabaseID int) ([]types.ISubmodelElement, error) {
	return common.WithPostgreSQLGenericPlanTx(ctx, tx, func() ([]types.ISubmodelElement, error) {
		return readPutSubmodelElementsTx(ctx, tx, submodelDatabaseID)
	})
}

func mapPutReadbackError(err error, shouldEnforce bool, existingState bool) error {
	if !common.IsErrNotFound(err) {
		return err
	}
	if shouldEnforce {
		state := "Written"
		if existingState {
			state = "Existing"
		}
		return common.NewErrDenied("SMREPO-PUTSM-ABACDENIED " + state + " submodel is not accessible under ABAC constraints")
	}
	return common.NewInternalServerError("SMREPO-PUTSM-READBACKMISSING written submodel not found inside transaction")
}

// DeleteSubmodel deletes a submodel and checks ABAC access on the existing submodel before delete when ABAC is enabled.
func (s *SubmodelDatabase) DeleteSubmodel(ctx context.Context, submodelID string) (err error) {
	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return common.NewInternalServerError("SMREPO-DELSM-STARTTX " + err.Error())
	}
	defer cleanup(&err)

	err = s.deleteSubmodelInTransaction(ctx, tx, submodelID)
	if err != nil {
		return err
	}

	err = common.CommitTransaction(tx)
	if err != nil {
		return common.CommitError("SMREPO-DELSM-COMMIT", err)
	}

	return nil
}

// DeleteSubmodelInTransaction deletes a submodel within an existing transaction.
func (s *SubmodelDatabase) DeleteSubmodelInTransaction(ctx context.Context, tx *sql.Tx, submodelID string) error {
	if tx == nil {
		return common.NewInternalServerError("SMREPO-DELSM-NILTX transaction must not be nil")
	}

	return s.deleteSubmodelInTransaction(ctx, tx, submodelID)
}

func (s *SubmodelDatabase) deleteSubmodelInTransaction(ctx context.Context, tx *sql.Tx, submodelID string) error {
	if err := history.LockMutationTx(ctx, tx, history.TableSubmodel, submodelID); err != nil {
		return err
	}
	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "SMREPO-DELSM-SHOULDENFORCE")
	if enforceErr != nil {
		return enforceErr
	}
	if shouldEnforce {
		exists, visible, visErr := s.checkSubmodelVisibilityInTx(ctx, tx, submodelID)
		if visErr != nil {
			return visErr
		}
		if !exists {
			return common.NewErrNotFound("SMREPO-DELSM-NOTFOUND Submodel with ID '" + submodelID + "' not found")
		}
		if !visible {
			return common.NewErrDenied("SMREPO-DELSM-ABACDENIED Deleting this submodel is not allowed")
		}
	}

	submodelDatabaseID, err := persistenceutils.GetSubmodelDatabaseIDForUpdate(tx, submodelID)
	if err != nil {
		if err == sql.ErrNoRows {
			return common.NewErrNotFound("SMREPO-DELSM-NOTFOUND Submodel with ID '" + submodelID + "' not found")
		}
		return common.NewInternalServerError("SMREPO-DELSM-GETSMDATABASEID " + err.Error())
	}
	previousSnapshot, err := s.loadLockedSubmodelHistorySnapshot(ctx, tx, submodelID)
	if err != nil {
		return err
	}

	if err := history.AppendVersionTx(ctx, tx, history.TableSubmodel, submodelID, history.ChangeDeleted, previousSnapshot, map[string]any{"id": submodelID}, true); err != nil {
		return err
	}

	err = deleteSubmodelWithReBACStateTx(ctx, tx, submodelID, int64(submodelDatabaseID))
	if err != nil {
		return err
	}

	return nil
}

// deleteSubmodelWithReBACStateTx removes the ReBAC state of a Submodel and
// then its rows in the same transaction.
func deleteSubmodelWithReBACStateTx(ctx context.Context, tx *sql.Tx, submodelID string, submodelDatabaseID int64) error {
	if err := auth.RecordReBACResourceDeleted(ctx, tx, auth.SemanticResourceSM, submodelID); err != nil {
		return common.NewInternalServerError("SMREPO-DELSM-REBACSTATE " + err.Error())
	}
	if err := touchSubmodel(ctx, tx, submodelID, conditional.OpDelete); err != nil {
		return err
	}
	return cleanupAndDeleteSubmodelByDatabaseID(ctx, tx, submodelDatabaseID)
}

func cleanupAndDeleteSubmodelByDatabaseID(ctx context.Context, tx *sql.Tx, submodelDatabaseID int64) error {
	cleanupQuery, cleanupArgs, err := submodelqueries.BuildCleanupSubmodelLargeObjectsSQL(submodelDatabaseID)
	if err != nil {
		return common.NewInternalServerError("SMREPO-DELSM-BUILDUNLINKQUERY " + err.Error())
	}
	deleteQuery, deleteArgs, err := submodelqueries.BuildDeleteSubmodelByDatabaseIDSQL(submodelDatabaseID)
	if err != nil {
		return common.NewInternalServerError("SMREPO-DELSM-BUILDDELETESM " + err.Error())
	}
	batch := &common.PostgreSQLBatch{}
	batch.AppendStatement(cleanupQuery, cleanupArgs...)
	batch.AppendStatement(deleteQuery, deleteArgs...)
	if err = common.ExecutePostgreSQLBatchInTransaction(ctx, tx, batch.Statements()); err != nil {
		return common.NewInternalServerError("SMREPO-DELSM-EXECBATCH " + err.Error())
	}
	return nil
}

func (s *SubmodelDatabase) patchSubmodelMetadataInTransaction(tx *sql.Tx, submodelID string, submodel types.ISubmodel) error {
	submodelDatabaseID, err := persistenceutils.GetSubmodelDatabaseID(tx, submodelID)
	if err != nil {
		if err == sql.ErrNoRows {
			return common.NewErrNotFound("SMREPO-PATCHSMMETA-NOTFOUND Submodel with ID '" + submodelID + "' not found")
		}

		return common.NewInternalServerError("SMREPO-PATCHSMMETA-GETSMDATABASEID " + err.Error())
	}

	updateSubmodelQuery, updateSubmodelArgs, err := submodelqueries.BuildUpdateSubmodelMetadataSQL(submodelDatabaseID, submodel)
	if err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-BUILDUPDATESM " + err.Error())
	}

	if _, err = tx.Exec(updateSubmodelQuery, updateSubmodelArgs...); err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-UPDATESM " + err.Error())
	}

	jsonizedPayload, err := jsonizeSubmodelPayload(submodel)
	if err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-JSON " + err.Error())
	}

	upsertPayloadQuery, upsertPayloadArgs, err := submodelqueries.BuildUpsertSubmodelPayloadSQL(
		submodelDatabaseID,
		jsonizedPayload.description,
		jsonizedPayload.displayName,
		jsonizedPayload.administrativeInformation,
		jsonizedPayload.embeddedDataSpecification,
		jsonizedPayload.supplementalSemanticIDs,
		jsonizedPayload.extensions,
		jsonizedPayload.qualifiers,
	)
	if err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-BUILDUPSERTPAYLOAD " + err.Error())
	}

	if _, err = tx.Exec(upsertPayloadQuery, upsertPayloadArgs...); err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-UPSERTPAYLOAD " + err.Error())
	}

	if err = common.ReplaceContextReferences1ToMany(
		tx,
		int64(submodelDatabaseID),
		submodel.SupplementalSemanticIDs(),
		common.TblSubmodelSuppSemantic,
		common.ColSubmodelID,
	); err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-SUPPSEM " + err.Error())
	}

	deleteSemanticIDQuery, deleteSemanticIDArgs, err := submodelqueries.BuildDeleteSubmodelSemanticIDSQL(submodelDatabaseID)
	if err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-BUILDDELSEMID " + err.Error())
	}

	if _, err = tx.Exec(deleteSemanticIDQuery, deleteSemanticIDArgs...); err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-DELSEMID " + err.Error())
	}

	semanticID := submodel.SemanticID()
	if semanticID == nil {
		return nil
	}

	insertSemanticIDQuery, insertSemanticIDArgs, err := submodelqueries.BuildInsertSubmodelSemanticIDReferenceSQL(int64(submodelDatabaseID), semanticID)
	if err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-BUILDSEMIDREF " + err.Error())
	}

	if _, err = tx.Exec(insertSemanticIDQuery, insertSemanticIDArgs...); err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-INSERTSEMIDREF " + err.Error())
	}

	insertSemanticKeysQuery, insertSemanticKeysArgs, err := submodelqueries.BuildInsertSubmodelSemanticIDReferenceKeysSQL(int64(submodelDatabaseID), semanticID)
	if err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-BUILDSEMIDKEYS " + err.Error())
	}

	if insertSemanticKeysQuery != "" {
		if _, err = tx.Exec(insertSemanticKeysQuery, insertSemanticKeysArgs...); err != nil {
			return common.NewInternalServerError("SMREPO-PATCHSMMETA-INSERTSEMIDKEYS " + err.Error())
		}
	}

	insertSemanticPayloadQuery, insertSemanticPayloadArgs, err := submodelqueries.BuildInsertSubmodelSemanticIDReferencePayloadSQL(int64(submodelDatabaseID), semanticID)
	if err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-BUILDSEMIDPAYLOAD " + err.Error())
	}

	if _, err = tx.Exec(insertSemanticPayloadQuery, insertSemanticPayloadArgs...); err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSMMETA-INSERTSEMIDPAYLOAD " + err.Error())
	}

	return nil
}

func mapCreateSubmodelInsertError(err error) error {
	var postgresErr *pgconn.PgError
	if errors.As(err, &postgresErr) && postgresErr.Code == "23505" && postgresErr.ConstraintName == "submodel_submodel_identifier_key" {
		return common.NewErrConflict("SMREPO-NEWSM-CREATE-CONFLICT submodel identifier already exists")
	}

	return nil
}
