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

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	submodelelements "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/submodelElements"
)

// PatchSubmodelElement applies a JSON Merge Patch to a stored submodel element.
// The Submodel is locked before the stored element is read, so the merge cannot
// miss an overlapping write. When ABAC is enabled, access is checked on the old
// state before the merge and on the new state after the write.
// Before the transaction commits, the persisted element, or the enclosing list of a
// list member, is verified according to the configured verification mode.
func (s *SubmodelDatabase) PatchSubmodelElement(ctx context.Context, submodelID string, path string, patch map[string]any) (err error) {
	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return err
	}
	defer cleanup(&err)

	if err = history.LockMutationTx(ctx, tx, history.TableSubmodel, submodelID); err != nil {
		return err
	}
	submodelDatabaseID, err := lockSubmodelForChildReconciliationTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}
	shouldEnforce, err := shouldEnforceFormula(ctx, "SMREPO-UPDSME-SHOULDENFORCE")
	if err != nil {
		return err
	}
	if shouldEnforce {
		if ctx, err = s.ensureSubmodelElementCanBeUpdated(ctx, tx, submodelID, path); err != nil {
			return err
		}
	}
	merged, err := s.mergeStoredSubmodelElementTx(ctx, tx, submodelID, path, patch)
	if err != nil {
		return err
	}
	previousSnapshot, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}
	updatedPath, err := s.applyPatchedIDShortTx(ctx, tx, submodelID, submodelDatabaseID, path, patch)
	if err != nil {
		return err
	}
	if err = s.writeMergedSubmodelElementTx(ctx, tx, submodelID, updatedPath, merged, patch, shouldEnforce); err != nil {
		return err
	}
	if err = s.appendPatchedSubmodelElementHistoryTx(ctx, tx, submodelID, previousSnapshot, path, updatedPath); err != nil {
		return err
	}
	return common.CommitTransaction(tx)
}

// appendPatchedSubmodelElementHistoryTx reloads the Submodel after a rename,
// because the new name can change the order of the elements in the snapshot.
func (s *SubmodelDatabase) appendPatchedSubmodelElementHistoryTx(ctx context.Context, tx *sql.Tx, submodelID string, previousSnapshot map[string]any, path string, updatedPath string) error {
	if path != updatedPath {
		return s.appendCurrentSubmodelHistoryTx(ctx, tx, submodelID, previousSnapshot, history.ChangeUpdated)
	}
	return s.appendChangedSubmodelElementHistoryTx(ctx, tx, submodelID, previousSnapshot, submodelElementRootMutation{
		previousPath: path,
		currentPath:  updatedPath,
	})
}

func (s *SubmodelDatabase) writeMergedSubmodelElementTx(ctx context.Context, tx *sql.Tx, submodelID string, path string, merged types.ISubmodelElement, patch map[string]any, shouldEnforce bool) error {
	if err := s.updateSubmodelElementInTransaction(ctx, tx, submodelID, path, merged, clearsFields(patch), patchesChildren(merged.ModelType(), patch)); err != nil {
		return err
	}
	if shouldEnforce {
		if err := s.ensureUpdatedSubmodelElementIsVisible(ctx, tx, submodelID, path); err != nil {
			return err
		}
	}
	return s.verifyWrittenSubmodelElementTx(ctx, tx, submodelID, path, isSubmodelElementList(merged), "SMREPO-UPDSME-VERIFY")
}

// mergeStoredSubmodelElementTx merges patch into the complete stored element,
// including fields the caller cannot read, so that they are not lost. A caller
// with a restricted view gets no constraint details.
func (s *SubmodelDatabase) mergeStoredSubmodelElementTx(ctx context.Context, tx *sql.Tx, submodelID string, path string, patch map[string]any) (types.ISubmodelElement, error) {
	mergeCtx, err := auth.ContextWithoutFragmentFilters(ctx)
	if err != nil {
		return nil, err
	}
	existing, err := submodelelements.GetSubmodelElementWithoutChildrenByPathTx(mergeCtx, tx, submodelID, path, clearsFields(patch))
	if err != nil {
		return nil, err
	}
	existingJSON, err := jsonization.ToJsonable(existing)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-PATCHSME-EXISTINGTOJSON " + err.Error())
	}
	if err = requireUnchangedField(patch, "modelType", existingJSON["modelType"]); err != nil {
		return nil, err
	}
	merged, err := jsonization.SubmodelElementFromJsonable(mergeSubmodelElementPatch(existingJSON, patch, existing.ModelType()))
	if err != nil {
		return nil, common.NewErrBadRequest("SMREPO-PATCHSME-MERGEDFROMJSON " + err.Error())
	}
	if err = validatePatchedIDShort(patch, path, "SMREPO-UPDSME"); err != nil {
		return nil, err
	}
	if err = requireChildSubmodelElementIDShorts(merged, "SMREPO-UPDSME"); err != nil {
		return nil, err
	}
	return merged, s.verifySubmodelElement(merged, "SMREPO-UPDSME-VERIFY", auth.GetQueryFilter(ctx) == nil)
}

// mergeSubmodelElementPatch merges patch into base. Child elements are kept only
// when the patch sets them. Unless the patch clears a field, which rewrites the
// complete element, other unpatched values are dropped too, so that stored values
// are neither validated again nor rewritten. A valueType change needs the
// retained values for re-encoding.
func mergeSubmodelElementPatch(base map[string]any, patch map[string]any, modelType types.ModelType) map[string]any {
	merged := common.MergeMetadataPatch(base, patch)
	storedOnly := []string{}
	if field, isContainer := submodelelements.ChildElementField(modelType); isContainer {
		storedOnly = append(storedOnly, field)
	}
	if !clearsFields(patch) {
		storedOnly = append(storedOnly, "inputVariables", "outputVariables", "inoutputVariables")
		if merged["valueType"] == base["valueType"] {
			storedOnly = append(storedOnly, "value", "min", "max")
		}
	}
	for _, field := range storedOnly {
		if _, patched := patch[field]; !patched {
			delete(merged, field)
		}
	}
	return merged
}

// clearsFields reports whether patch removes a field or sets it to an empty
// value, which a partial element update would treat as not set.
func clearsFields(patch map[string]any) bool {
	for _, value := range patch {
		items, isArray := value.([]any)
		if value == nil || value == "" || (isArray && len(items) == 0) {
			return true
		}
	}
	return false
}

func patchesChildren(modelType types.ModelType, patch map[string]any) bool {
	field, isContainer := submodelelements.ChildElementField(modelType)
	_, patched := patch[field]
	return isContainer && patched
}

func requireUnchangedField(patch map[string]any, field string, stored any) error {
	if value, present := patch[field]; present && value != stored {
		return common.NewErrBadRequest("SMREPO-PATCH-IMMUTABLEFIELD a PATCH must not change '" + field + "'")
	}
	return nil
}

// validatePatchedIDShort rejects an invalid idShort in a patch and, except for a
// list member, its removal (AASd-117).
func validatePatchedIDShort(patch map[string]any, path string, errorScope string) error {
	value, present := patch["idShort"]
	if !present {
		return nil
	}
	element := types.NewCapability()
	if value != nil {
		idShort, isString := value.(string)
		if !isString {
			return common.NewErrBadRequest(errorScope + "-IDSHORTTYPE idShort must be a string")
		}
		element.SetIDShort(&idShort)
	}
	_, isListMember := submodelelements.EnclosingListPath(path)
	return requireOwnIDShort(element, isListMember, errorScope)
}

// applyPatchedIDShortTx stores a patched idShort and moves the paths of the
// element and its child elements. It returns the resulting path.
func (s *SubmodelDatabase) applyPatchedIDShortTx(ctx context.Context, tx *sql.Tx, submodelID string, submodelDatabaseID int, path string, patch map[string]any) (string, error) {
	value, present := patch["idShort"]
	if !present {
		return path, nil
	}
	if err := requireRenameAllowedTx(ctx, tx, submodelID, submodelDatabaseID, path, value); err != nil {
		return "", err
	}
	handler := &submodelelements.PostgreSQLSMECrudHandler{Db: s.db}
	if idShort, isString := value.(string); isString {
		return handler.UpdateIdShortPaths(tx, submodelID, path, idShort)
	}
	return path, handler.ClearListMemberIDShort(ctx, tx, submodelDatabaseID, path)
}

// requireRenameAllowedTx rejects a changed idShort when access rules or ReBAC
// grants of the caller depend on element names. The kept data could otherwise
// leave such a rule or get such a grant.
func requireRenameAllowedTx(ctx context.Context, tx *sql.Tx, submodelID string, submodelDatabaseID int, path string, idShort any) error {
	hasElementGrants, err := auth.HasReBACSubmodelElementGrants(ctx, tx, submodelID)
	if err != nil {
		return err
	}
	if !hasElementGrants && auth.CanRenameSubmodelElements(ctx, submodelID) {
		return nil
	}
	query, args, err := goqu.Dialect("postgres").From("submodel_element").Select("id_short").
		Where(goqu.C("submodel_id").Eq(submodelDatabaseID), goqu.C("idshort_path").Eq(path)).
		Prepared(true).ToSQL()
	if err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSME-BUILDIDSHORT " + err.Error())
	}
	var stored sql.NullString
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&stored); err != nil {
		return common.NewInternalServerError("SMREPO-PATCHSME-READIDSHORT " + err.Error())
	}
	if newIDShort, _ := idShort.(string); newIDShort != stored.String {
		return common.NewErrDenied("SMREPO-PATCHSME-RENAMEDENIED access rules that depend on element names do not allow a changed idShort")
	}
	return nil
}
