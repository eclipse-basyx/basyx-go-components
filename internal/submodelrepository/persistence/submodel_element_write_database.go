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
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/createprecheck"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	submodelpath "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/path"
	submodelqueries "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/queries"
	submodelelements "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/submodelElements"
	persistenceutils "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/utils"
)

func (s *SubmodelDatabase) addTopLevelSubmodelElementInTransaction(ctx context.Context, tx *sql.Tx, submodelID string, submodelElement types.ISubmodelElement) (string, error) {
	if err := requireOwnIDShort(submodelElement, false, "SMREPO-ADDSME"); err != nil {
		return "", err
	}
	submodelDatabaseID, err := persistenceutils.GetSubmodelDatabaseIDForNoKeyUpdateContext(ctx, tx, submodelID)
	if err != nil {
		if err == sql.ErrNoRows {
			return "", common.NewErrNotFound("SMREPO-ADDSME-SMNOTFOUND Submodel with ID '" + submodelID + "' not found")
		}
		return "", err
	}

	selectQuery, selectArgs, err := submodelqueries.BuildTopLevelSubmodelElementMaxPositionSQL(submodelDatabaseID)
	if err != nil {
		return "", err
	}

	var maxPosition sql.NullInt64
	err = tx.QueryRowContext(ctx, selectQuery, selectArgs...).Scan(&maxPosition)
	if err != nil {
		return "", err
	}

	startPosition := 0
	if maxPosition.Valid {
		startPosition = int(maxPosition.Int64) + 1
	}

	if err = s.ensureVisibleSubmodelElementCreateDoesNotExist(
		ctx,
		tx,
		submodelID,
		submodelDatabaseID,
		nil,
		*submodelElement.IDShort(),
		"SMREPO-ADDSME-COLLISION Duplicate submodel element idShort",
		"SMREPO-ADDSME-CHKDUP-ABACDENIED existing submodel element is not accessible under ABAC constraints",
	); err != nil {
		return "", err
	}

	_, err = submodelelements.InsertSubmodelElementsForSubmodelDatabaseIDContext(
		ctx,
		s.db,
		submodelDatabaseID,
		[]types.ISubmodelElement{submodelElement},
		tx,
		&submodelelements.BatchInsertContext{
			StartPosition:                 startPosition,
			ClearForeignManagedFileValues: true,
		},
		nil,
	)
	if err != nil {
		return "", err
	}

	return *submodelElement.IDShort(), nil
}

func (s *SubmodelDatabase) updateSubmodelElementInTransaction(ctx context.Context, tx *sql.Tx, submodelID string, idShortOrPath string, submodelElement types.ISubmodelElement, isPut bool) error {
	modelType, err := getSMEModelTypeByPathInTx(tx, submodelID, idShortOrPath)
	if err != nil {
		return err
	}

	if modelType == nil {
		return common.NewErrNotFound("SMREPO-UPDSME-NOTFOUND Submodel-Element ID-Short: " + idShortOrPath)
	}

	handler, err := submodelelements.GetSMEHandlerByModelType(*modelType, s.db)
	if err != nil {
		return err
	}

	children, reconcileChildren := submodelElementChildrenToReconcile(*modelType, submodelElement, isPut)
	submodelDatabaseID := 0
	if reconcileChildren {
		if submodelDatabaseID, err = lockSubmodelForChildReconciliationTx(ctx, tx, submodelID); err != nil {
			return err
		}
	}
	if err = handler.Update(submodelID, idShortOrPath, submodelElement, tx, isPut); err != nil {
		return err
	}
	if !reconcileChildren {
		return nil
	}
	updatedPath := submodelelements.ResolveUpdatedPath(idShortOrPath, submodelElement, isPut)
	return s.reconcileSubmodelElementChildrenTx(ctx, tx, submodelID, submodelDatabaseID, updatedPath, children)
}

// GetSubmodelElement retrieves a submodel element by path and applies optional ABAC formula filters from ctx.
func (s *SubmodelDatabase) GetSubmodelElement(ctx context.Context, submodelID string, idShortOrPath string, includeBlobValue bool, level string) (types.ISubmodelElement, error) {
	if submodelID == "" || idShortOrPath == "" || (level != "" && level != "core" && level != "deep") {
		return submodelelements.GetSubmodelElementByIDShortOrPath(ctx, nil, submodelID, idShortOrPath, includeBlobValue, level)
	}
	var result types.ISubmodelElement
	err := common.ExecuteInReadTransaction(ctx, s.readDB(ctx), "SMREPO-GETSME-STARTTX", "SMREPO-GETSME-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, txErr = submodelelements.GetSubmodelElementByIDShortOrPathTx(ctx, tx, submodelID, idShortOrPath, includeBlobValue, level)
		return txErr
	})
	return result, err
}

// GetSubmodelElementWithoutChildren retrieves only the submodel element at path,
// without its child elements, and applies optional ABAC formula filters from ctx.
func (s *SubmodelDatabase) GetSubmodelElementWithoutChildren(ctx context.Context, submodelID string, idShortOrPath string) (types.ISubmodelElement, error) {
	var result types.ISubmodelElement
	err := common.ExecuteInReadTransaction(ctx, s.readDB(ctx), "SMREPO-GETSMENOCHILDREN-STARTTX", "SMREPO-GETSMENOCHILDREN-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, txErr = submodelelements.GetSubmodelElementWithoutChildrenByPathTx(ctx, tx, submodelID, idShortOrPath, false)
		return txErr
	})
	return result, err
}

// GetSubmodelElementReference builds the model reference of the submodel element at path
// and applies optional ABAC formula filters from ctx.
func (s *SubmodelDatabase) GetSubmodelElementReference(ctx context.Context, submodelID string, idShortPath string) (types.IReference, error) {
	var result types.IReference
	err := common.ExecuteInReadTransaction(ctx, s.readDB(ctx), "SMREPO-GETSMEREF-STARTTX", "SMREPO-GETSMEREF-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, txErr = submodelelements.GetSubmodelElementReferenceByPathTx(ctx, tx, submodelID, idShortPath)
		return txErr
	})
	return result, err
}

// GetSubmodelElementsWithoutChildren retrieves a page of top-level submodel
// elements without their child elements and applies optional ABAC formula filters from ctx.
func (s *SubmodelDatabase) GetSubmodelElementsWithoutChildren(ctx context.Context, submodelID string, limit *int, cursor string) ([]types.ISubmodelElement, string, error) {
	var result []types.ISubmodelElement
	var nextCursor string
	err := common.ExecuteInReadTransaction(ctx, s.readDB(ctx), "SMREPO-GETSMESNOCHILDREN-STARTTX", "SMREPO-GETSMESNOCHILDREN-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, nextCursor, txErr = submodelelements.GetSubmodelElementsWithoutChildrenBySubmodelIDTx(ctx, tx, submodelID, limit, cursor, false)
		return txErr
	})
	return result, nextCursor, err
}

// GetSubmodelElements retrieves submodel elements and applies optional ABAC formula filters from ctx.
func (s *SubmodelDatabase) GetSubmodelElements(ctx context.Context, submodelID string, limit *int, cursor string, includeBlobValue bool, level string) ([]types.ISubmodelElement, string, error) {
	if submodelID == "" || (limit != nil && *limit < -1) {
		return submodelelements.GetSubmodelElementsBySubmodelID(ctx, nil, submodelID, limit, cursor, includeBlobValue, level)
	}
	var result []types.ISubmodelElement
	var nextCursor string
	err := common.ExecuteInReadTransaction(ctx, s.readDB(ctx), "SMREPO-GETSMES-STARTTX", "SMREPO-GETSMES-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, nextCursor, txErr = submodelelements.GetSubmodelElementsBySubmodelIDTx(ctx, tx, submodelID, limit, cursor, includeBlobValue, level)
		return txErr
	})
	return result, nextCursor, err
}

// GetSubmodelElementPaths retrieves submodel element paths directly from persisted idshort_path values.
func (s *SubmodelDatabase) GetSubmodelElementPaths(ctx context.Context, submodelID string, level string) ([]string, error) {
	if submodelID == "" || (level != "" && level != "core" && level != "deep") {
		return submodelelements.GetSubmodelElementPathsBySubmodelID(ctx, nil, submodelID, level)
	}
	var result []string
	err := common.ExecuteInReadTransaction(ctx, s.readDB(ctx), "SMREPO-GETSMEPATHS-STARTTX", "SMREPO-GETSMEPATHS-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, txErr = submodelelements.GetSubmodelElementPathsBySubmodelID(ctx, tx, submodelID, level)
		return txErr
	})
	return result, err
}

// GetSubmodelElementPathPage retrieves paged submodel element paths directly from persisted idshort_path values.
func (s *SubmodelDatabase) GetSubmodelElementPathPage(ctx context.Context, submodelID string, limit *int, cursor string, level string) ([]string, string, error) {
	if submodelID == "" || (level != "" && level != "core" && level != "deep") || (limit != nil && *limit < 0) {
		return submodelelements.GetSubmodelElementPathsPageBySubmodelID(ctx, nil, submodelID, limit, cursor, level)
	}
	var result []string
	var nextCursor string
	err := common.ExecuteInReadTransaction(ctx, s.readDB(ctx), "SMREPO-GETSMEPATHSPAGE-STARTTX", "SMREPO-GETSMEPATHSPAGE-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, nextCursor, txErr = submodelelements.GetSubmodelElementPathsPageBySubmodelID(ctx, tx, submodelID, limit, cursor, level)
		return txErr
	})
	return result, nextCursor, err
}

// GetSubmodelElementPathsByPath retrieves path notation for a specific submodel element path.
func (s *SubmodelDatabase) GetSubmodelElementPathsByPath(ctx context.Context, submodelID string, idShortPath string, level string) ([]string, error) {
	if submodelID == "" || idShortPath == "" || (level != "" && level != "core" && level != "deep") {
		return submodelelements.GetSubmodelElementPathsByPath(ctx, nil, submodelID, idShortPath, level)
	}
	var result []string
	err := common.ExecuteInReadTransaction(ctx, s.readDB(ctx), "SMREPO-GETSMEPATHSBYPATH-STARTTX", "SMREPO-GETSMEPATHSBYPATH-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, txErr = submodelelements.GetSubmodelElementPathsByPath(ctx, tx, submodelID, idShortPath, level)
		return txErr
	})
	return result, err
}

// GetSubmodelElementReferences retrieves SME references and applies optional ABAC formula filters from ctx.
func (s *SubmodelDatabase) GetSubmodelElementReferences(ctx context.Context, submodelID string, limit *int, cursor string) ([]types.IReference, string, error) {
	if submodelID == "" || (limit != nil && *limit < -1) {
		return submodelelements.GetSubmodelElementReferencesBySubmodelID(ctx, nil, submodelID, limit, cursor)
	}
	var result []types.IReference
	var nextCursor string
	err := common.ExecuteInReadTransaction(ctx, s.readDB(ctx), "SMREPO-GETSMEREFS-STARTTX", "SMREPO-GETSMEREFS-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, nextCursor, txErr = submodelelements.GetSubmodelElementReferencesBySubmodelID(ctx, tx, submodelID, limit, cursor)
		return txErr
	})
	return result, nextCursor, err
}

// AddSubmodelElement adds a top-level submodel element and performs an ABAC re-check before commit when ABAC is enabled.
func (s *SubmodelDatabase) AddSubmodelElement(ctx context.Context, submodelID string, submodelElement types.ISubmodelElement) (err error) {
	if err = requireSubmodelElementIDShorts(submodelElement, false, "SMREPO-ADDSME"); err != nil {
		return err
	}
	tx, cleanup, err := common.StartTransactionContext(ctx, s.db)
	if err != nil {
		return err
	}
	defer cleanup(&err)
	previousSnapshot, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}

	insertedPath, err := s.addTopLevelSubmodelElementInTransaction(ctx, tx, submodelID, submodelElement)
	if err != nil {
		return err
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "SMREPO-ADDSME-SHOULDENFORCE")
	if enforceErr != nil {
		return enforceErr
	}
	if shouldEnforce {
		if err = s.ensureCreatedSubmodelElementIsVisible(ctx, tx, submodelID, insertedPath); err != nil {
			return err
		}
	}
	if err = s.verifyWrittenListConstraintsTx(ctx, tx, submodelID, insertedPath, submodelElement, true, "SMREPO-ADDSME"); err != nil {
		return err
	}

	if err = s.appendChangedSubmodelElementHistoryTx(ctx, tx, submodelID, previousSnapshot, submodelElementRootMutation{
		currentPath: insertedPath,
	}); err != nil {
		return err
	}

	return common.CommitTransaction(tx)
}

func (s *SubmodelDatabase) addSubmodelElementWithPathInTransaction(ctx context.Context, tx *sql.Tx, submodelID string, parentPath string, submodelElement types.ISubmodelElement) (string, error) {
	parent, err := s.lockSubmodelElementParentForInsert(ctx, tx, submodelID, parentPath)
	if err != nil {
		return "", err
	}
	parentAuthorized, err := submodelelements.IsSubmodelElementPathAuthorized(
		ctx,
		tx,
		int64(parent.submodelDatabaseID),
		parentPath,
	)
	if err != nil {
		return "", err
	}
	if !parentAuthorized {
		return "", newSubmodelElementParentNotFoundError(parentPath)
	}
	isFromList, acceptsChildren := insertParentChildPlacement(parent.modelType)
	if !acceptsChildren {
		return "", common.NewErrBadRequest("SMREPO-ADDSMEBYPATH-BADPARENT Parent element does not support child elements")
	}
	if err = requireOwnIDShort(submodelElement, isFromList, "SMREPO-ADDSMEBYPATH"); err != nil {
		return "", err
	}
	idShort := ""
	if elementIDShort := submodelElement.IDShort(); elementIDShort != nil {
		idShort = *elementIDShort
	}
	var collisionPath string
	parent.nextPosition, collisionPath, parent.firstNodeID, err = submodelElementChildInsertState(
		ctx,
		tx,
		parent.submodelDatabaseID,
		parent.elementID,
		idShort,
	)
	if err != nil {
		return "", err
	}

	if err = s.ensureVisibleSubmodelElementCreateCollisionAllowed(
		ctx,
		tx,
		submodelID,
		collisionPath,
		"SMREPO-ADDSMEBYPATH-COLLISION Duplicate submodel element idShort",
		"SMREPO-ADDSMEBYPATH-CHKDUP-ABACDENIED existing submodel element is not accessible under ABAC constraints",
	); err != nil {
		return "", err
	}

	_, err = submodelelements.InsertSubmodelElementsForSubmodelDatabaseIDContext(
		ctx,
		s.db,
		parent.submodelDatabaseID,
		[]types.ISubmodelElement{submodelElement},
		tx,
		&submodelelements.BatchInsertContext{
			ParentID:                      parent.elementID,
			ParentPath:                    parentPath,
			RootSmeID:                     parent.rootSmeID,
			FirstNodeID:                   parent.firstNodeID,
			IsFromList:                    isFromList,
			StartPosition:                 parent.nextPosition,
			StartDepth:                    parent.childDepth,
			ClearForeignManagedFileValues: true,
		},
		nil,
	)
	if err != nil {
		return "", err
	}
	if isFromList {
		return fmt.Sprintf("%s[%d]", parentPath, parent.nextPosition), nil
	}
	return parentPath + "." + *submodelElement.IDShort(), nil
}

type submodelElementInsertParent struct {
	submodelDatabaseID int
	elementID          int
	rootSmeID          int
	modelType          types.ModelType
	nextPosition       int
	firstNodeID        int
	childDepth         int
}

func (s *SubmodelDatabase) lockSubmodelElementParentForInsert(ctx context.Context, tx *sql.Tx, submodelID string, parentPath string) (submodelElementInsertParent, error) {
	query, args, err := submodelqueries.BuildSubmodelElementParentForInsertSQL(submodelID, parentPath)
	if err != nil {
		return submodelElementInsertParent{}, common.NewInternalServerError("SMREPO-ADDSMEBYPATH-BUILDPARENTQ " + err.Error())
	}

	var parent submodelElementInsertParent
	err = tx.QueryRowContext(ctx, query, args...).Scan(
		&parent.submodelDatabaseID,
		&parent.elementID,
		&parent.rootSmeID,
		&parent.modelType,
		&parent.childDepth,
	)
	if err == nil {
		return parent, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return submodelElementInsertParent{}, common.NewInternalServerError("SMREPO-ADDSMEBYPATH-EXECPARENTQ " + err.Error())
	}
	return submodelElementInsertParent{}, submodelElementParentNotFoundError(ctx, tx, submodelID, parentPath)
}

func submodelElementChildInsertState(ctx context.Context, tx *sql.Tx, submodelDatabaseID int, parentElementID int, idShort string) (int, string, int, error) {
	query, args, err := submodelqueries.BuildSubmodelElementChildInsertStateSQL(submodelDatabaseID, parentElementID, idShort)
	if err != nil {
		return 0, "", 0, common.NewInternalServerError("SMREPO-ADDSMEBYPATH-BUILDSTATEQ " + err.Error())
	}

	var nextPosition int
	var collisionPath sql.NullString
	var firstNodeID sql.NullInt64
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&nextPosition, &collisionPath, &firstNodeID); err != nil {
		return 0, "", 0, common.NewInternalServerError("SMREPO-ADDSMEBYPATH-EXECSTATEQ " + err.Error())
	}
	return nextPosition, collisionPath.String, int(firstNodeID.Int64), nil
}

func submodelElementParentNotFoundError(ctx context.Context, tx *sql.Tx, submodelID string, parentPath string) error {
	query, args, err := submodelqueries.SelectVisibleSubmodelDataset(submodelID).Prepared(true).ToSQL()
	if err != nil {
		return common.NewInternalServerError("SMREPO-ADDSMEBYPATH-BUILDSMEXISTSQ " + err.Error())
	}

	var submodelDatabaseID int
	err = tx.QueryRowContext(ctx, query, args...).Scan(&submodelDatabaseID)
	if errors.Is(err, sql.ErrNoRows) {
		return common.NewErrNotFound("SMREPO-ADDSMEBYPATH-SMNOTFOUND Submodel with ID '" + submodelID + "' not found")
	}
	if err != nil {
		return common.NewInternalServerError("SMREPO-ADDSMEBYPATH-EXECSMEXISTSQ " + err.Error())
	}
	return newSubmodelElementParentNotFoundError(parentPath)
}

func newSubmodelElementParentNotFoundError(parentPath string) error {
	return common.NewErrNotFound("SMREPO-ADDSMEBYPATH-PARENTNOTFOUND Submodel element with path '" + parentPath + "' not found")
}

// AddSubmodelElementWithPath adds a submodel element under an existing container path
// while preserving ABAC visibility checks from ctx and returns its committed path.
func (s *SubmodelDatabase) AddSubmodelElementWithPath(ctx context.Context, submodelID string, parentPath string, submodelElement types.ISubmodelElement) (insertedPath string, err error) {
	if err := requireChildSubmodelElementIDShorts(submodelElement, "SMREPO-ADDSMEBYPATH"); err != nil {
		return "", err
	}
	tx, cleanup, err := common.StartTransactionContext(ctx, s.db)
	if err != nil {
		return "", common.NewInternalServerError("SMREPO-ADDSMEBYPATH-STARTTX " + err.Error())
	}
	defer cleanup(&err)

	previousSnapshot, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
	if err != nil {
		return "", err
	}

	insertedPath, err = s.addSubmodelElementWithPathInTransaction(ctx, tx, submodelID, parentPath, submodelElement)
	if err != nil {
		return "", err
	}
	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "SMREPO-ADDSMEBYPATH-SHOULDENFORCE")
	if enforceErr != nil {
		return "", enforceErr
	}
	if shouldEnforce {
		if err = s.ensureCreatedSubmodelElementIsVisible(ctx, tx, submodelID, insertedPath); err != nil {
			return "", err
		}
	}
	if err = s.verifyWrittenListConstraintsTx(ctx, tx, submodelID, insertedPath, submodelElement, true, "SMREPO-ADDSMEBYPATH"); err != nil {
		return "", err
	}

	if err = s.appendChangedSubmodelElementHistoryTx(ctx, tx, submodelID, previousSnapshot, submodelElementRootMutation{
		previousPath: parentPath,
		currentPath:  parentPath,
	}); err != nil {
		return "", err
	}

	if err = common.CommitTransaction(tx); err != nil {
		return "", err
	}
	return insertedPath, nil
}

// PutSubmodelElement creates or replaces a submodel element at the requested path in a single transaction.
// It returns true when an existing element was updated and false when a new one was created.
func (s *SubmodelDatabase) PutSubmodelElement(
	ctx context.Context,
	submodelID string,
	idShortPath string,
	submodelElement types.ISubmodelElement,
) (isUpdate bool, err error) {
	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return false, err
	}
	defer cleanup(&err)

	elementExists, err := s.PutSubmodelElementInTransaction(ctx, tx, submodelID, idShortPath, submodelElement)
	if err != nil {
		return false, err
	}

	if err = common.CommitTransaction(tx); err != nil {
		return false, err
	}

	return elementExists, nil
}

// PutSubmodelElementInTransaction creates or replaces a submodel element within an existing transaction.
func (s *SubmodelDatabase) PutSubmodelElementInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	submodelID string,
	idShortPath string,
	submodelElement types.ISubmodelElement,
) (bool, error) {
	if err := requireChildSubmodelElementIDShorts(submodelElement, "SMREPO-PUTSME"); err != nil {
		return false, err
	}
	submodelDatabaseID, err := persistenceutils.GetSubmodelDatabaseID(tx, submodelID)
	if err != nil {
		if err == sql.ErrNoRows {
			return false, common.NewErrNotFound("SMREPO-PUTSME-SMNOTFOUND Submodel with ID '" + submodelID + "' not found")
		}
		return false, err
	}

	var elementExists bool
	var historyMutation submodelElementRootMutation
	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "SMREPO-PUTSME-SHOULDENFORCE")
	if enforceErr != nil {
		return false, enforceErr
	}

	ctx, elementExists, err = s.determinePutSubmodelElementExistence(ctx, tx, submodelID, submodelDatabaseID, idShortPath, shouldEnforce)
	if err != nil {
		return false, err
	}
	conditional.SetAddressedExistence(ctx, conditional.Ref(conditional.KindSubmodel, submodelID), elementExists)
	previousSnapshot, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
	if err != nil {
		return false, err
	}

	historyMutation, err = s.writeSubmodelElementForPut(ctx, tx, submodelID, idShortPath, submodelElement, elementExists)
	if err != nil {
		return false, err
	}
	writtenPath := submodelelements.ResolveUpdatedPath(idShortPath, submodelElement, true)
	if err = s.ensurePutResultIsVisibleAndValidTx(ctx, tx, submodelID, writtenPath, submodelElement, elementExists, shouldEnforce); err != nil {
		return false, err
	}

	if err = s.appendChangedSubmodelElementHistoryTx(ctx, tx, submodelID, previousSnapshot, historyMutation); err != nil {
		return false, err
	}

	return elementExists, nil
}

func (s *SubmodelDatabase) writeSubmodelElementForPut(
	ctx context.Context,
	tx *sql.Tx,
	submodelID string,
	idShortPath string,
	submodelElement types.ISubmodelElement,
	elementExists bool,
) (submodelElementRootMutation, error) {
	if err := s.lockSubmodelForListVerificationTx(ctx, tx, submodelID, idShortPath, submodelElement); err != nil {
		return submodelElementRootMutation{}, err
	}
	writeForPut := s.createSubmodelElementForPut
	if elementExists {
		writeForPut = s.replaceSubmodelElementForPut
	}
	return writeForPut(ctx, tx, submodelID, idShortPath, submodelElement)
}

func (s *SubmodelDatabase) ensurePutResultIsVisibleAndValidTx(ctx context.Context, tx *sql.Tx, submodelID string, writtenPath string, submodelElement types.ISubmodelElement, replaced bool, shouldEnforce bool) error {
	if shouldEnforce {
		if err := s.ensurePutSubmodelElementIsVisible(ctx, tx, submodelID, writtenPath); err != nil {
			return err
		}
	}
	return s.verifyWrittenListConstraintsTx(ctx, tx, submodelID, writtenPath, submodelElement, !replaced, "SMREPO-PUTSME")
}

func (s *SubmodelDatabase) ensureCreatedSubmodelElementIsVisible(ctx context.Context, tx *sql.Tx, submodelID string, idShortPath string) error {
	exists, visible, err := s.checkSubmodelElementVisibilityInTx(ctx, tx, submodelID, idShortPath)
	if err != nil {
		return err
	}
	if !exists {
		return common.NewInternalServerError("SMREPO-ADDSME-ABACCHECKMISSING created submodel element not found before commit")
	}
	if !visible {
		return common.NewErrDenied("SMREPO-ADDSME-ABACDENIED Created submodel element is not accessible under ABAC constraints")
	}
	return nil
}

func (s *SubmodelDatabase) determinePutSubmodelElementExistence(
	ctx context.Context,
	tx *sql.Tx,
	submodelID string,
	submodelDatabaseID int,
	idShortPath string,
	shouldEnforce bool,
) (context.Context, bool, error) {
	if !shouldEnforce {
		elementExists, err := submodelElementPathExistsInTx(tx, submodelDatabaseID, idShortPath)
		return ctx, elementExists, err
	}

	elementExists, err := s.putSubmodelElementExistsForCurrentAccess(ctx, tx, submodelID, idShortPath)
	if err != nil {
		return ctx, false, err
	}
	ctx = auth.SelectPutFormulaByExistence(ctx, elementExists)
	if !elementExists {
		return ctx, false, nil
	}
	return ctx, true, s.ensureExistingSubmodelElementCanBeReplaced(ctx, tx, submodelID, idShortPath)
}

func (s *SubmodelDatabase) putSubmodelElementExistsForCurrentAccess(ctx context.Context, tx *sql.Tx, submodelID string, idShortPath string) (bool, error) {
	exists, _, err := s.checkSubmodelElementVisibilityInTx(ctx, tx, submodelID, idShortPath)
	return exists, err
}

func (s *SubmodelDatabase) ensureExistingSubmodelElementCanBeReplaced(ctx context.Context, tx *sql.Tx, submodelID string, idShortPath string) error {
	_, visible, err := s.checkSubmodelElementVisibilityInTx(ctx, tx, submodelID, idShortPath)
	if err != nil {
		return err
	}
	if !visible {
		return common.NewErrDenied("SMREPO-PUTSME-ABACDENIED Existing submodel element is not accessible under ABAC constraints")
	}
	return nil
}

func (s *SubmodelDatabase) replaceSubmodelElementForPut(
	ctx context.Context,
	tx *sql.Tx,
	submodelID string,
	idShortPath string,
	submodelElement types.ISubmodelElement,
) (submodelElementRootMutation, error) {
	if err := s.updateSubmodelElementInTransaction(ctx, tx, submodelID, idShortPath, submodelElement, true); err != nil {
		return submodelElementRootMutation{}, err
	}

	return submodelElementRootMutation{
		previousPath: idShortPath,
		currentPath:  submodelelements.ResolveUpdatedPath(idShortPath, submodelElement, true),
	}, nil
}

func (s *SubmodelDatabase) createSubmodelElementForPut(
	ctx context.Context,
	tx *sql.Tx,
	submodelID string,
	idShortPath string,
	submodelElement types.ISubmodelElement,
) (submodelElementRootMutation, error) {
	parentPath, targetIDShort, err := resolvePutCreateTargetPathParts(idShortPath)
	if err != nil {
		return submodelElementRootMutation{}, err
	}
	if err = ensurePayloadIDShortMatchesTargetPath(submodelElement, targetIDShort); err != nil {
		return submodelElementRootMutation{}, err
	}
	submodelElement.SetIDShort(&targetIDShort)

	if isTopLevelPutCreate(parentPath) {
		if _, err = s.addTopLevelSubmodelElementInTransaction(ctx, tx, submodelID, submodelElement); err != nil {
			return submodelElementRootMutation{}, err
		}
		return submodelElementRootMutation{currentPath: idShortPath}, nil
	}

	if _, err = s.addSubmodelElementWithPathInTransaction(ctx, tx, submodelID, parentPath, submodelElement); err != nil {
		return submodelElementRootMutation{}, err
	}
	return submodelElementRootMutation{
		previousPath: parentPath,
		currentPath:  parentPath,
	}, nil
}

func ensurePayloadIDShortMatchesTargetPath(submodelElement types.ISubmodelElement, targetIDShort string) error {
	if submodelElement == nil {
		return common.NewErrBadRequest("SMREPO-PUTSME-BADREQUEST Missing submodel element payload")
	}

	if submodelElement.IDShort() == nil {
		return nil
	}

	if err := common.ValidateOptionalIDShort("SMREPO-PUTSME", "Submodel element in the request body", submodelElement.IDShort()); err != nil {
		return err
	}
	if *submodelElement.IDShort() != targetIDShort {
		return common.NewErrBadRequest("SMREPO-PUTSME-BADREQUEST Payload idShort must match path idShort when creating")
	}
	return nil
}

func isTopLevelPutCreate(parentPath string) bool {
	return parentPath == ""
}

func (s *SubmodelDatabase) ensurePutSubmodelElementIsVisible(ctx context.Context, tx *sql.Tx, submodelID string, idShortPath string) error {
	exists, visible, err := s.checkSubmodelElementVisibilityInTx(ctx, tx, submodelID, idShortPath)
	if err != nil {
		return err
	}
	if !exists {
		return common.NewInternalServerError("SMREPO-PUTSME-ABACCHECKMISSING Written submodel element not found before commit")
	}
	if !visible {
		return common.NewErrDenied("SMREPO-PUTSME-ABACDENIED Written submodel element is not accessible under ABAC constraints")
	}
	return nil
}

// DeleteSubmodelElementByPath deletes a submodel element and checks ABAC access on the current element when ABAC is enabled.
func (s *SubmodelDatabase) DeleteSubmodelElementByPath(ctx context.Context, submodelID string, idShortPath string) (err error) {
	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return err
	}
	defer cleanup(&err)

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "SMREPO-DELSMEBPATH-SHOULDENFORCE")
	if enforceErr != nil {
		return enforceErr
	}
	if shouldEnforce {
		if err = s.ensureSubmodelElementCanBeDeleted(ctx, tx, submodelID, idShortPath); err != nil {
			return err
		}
	}

	deletedRootPath, err := submodelElementRootPath(idShortPath)
	if err != nil {
		return err
	}
	previousSnapshot, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}

	if err = s.deleteSubmodelElementVerifiedTx(ctx, tx, submodelID, idShortPath); err != nil {
		return err
	}

	currentRootPath := deletedRootPath
	if deletedRootPath == idShortPath {
		currentRootPath = ""
	}
	if err = s.appendChangedSubmodelElementHistoryTx(ctx, tx, submodelID, previousSnapshot, submodelElementRootMutation{
		previousPath: deletedRootPath,
		currentPath:  currentRootPath,
	}); err != nil {
		return err
	}

	return common.CommitTransaction(tx)
}

// deleteSubmodelElementVerifiedTx deletes the element at idShortPath and
// verifies that the deletion does not leave the enclosing list without
// members, as AASd-138 requires. The deletion locks the Submodel first, which
// serializes it with other writes to that list.
func (s *SubmodelDatabase) deleteSubmodelElementVerifiedTx(ctx context.Context, tx *sql.Tx, submodelID string, idShortPath string) error {
	if err := submodelelements.DeleteSubmodelElementByPath(tx, submodelID, idShortPath); err != nil {
		return err
	}
	return s.verifyTemplateListsTx(ctx, tx, submodelID, removedTemplateListScope(idShortPath), "SMREPO-DELSMEBPATH-VERIFYAASD138")
}

func (s *SubmodelDatabase) ensureSubmodelElementCanBeDeleted(ctx context.Context, tx *sql.Tx, submodelID string, idShortPath string) error {
	exists, visible, err := s.checkSubmodelElementVisibilityInTx(ctx, tx, submodelID, idShortPath)
	if err != nil {
		return err
	}
	if !exists {
		return common.NewErrNotFound("SMREPO-DELSMEBPATH-NOTFOUND Submodel-Element ID-Short: " + idShortPath)
	}
	if !visible {
		return common.NewErrDenied("SMREPO-DELSMEBPATH-ABACDENIED Deleting this submodel element is not allowed")
	}
	return nil
}

// UpdateSubmodelElement updates a submodel element and checks ABAC access on old and new state when ABAC is enabled.
// Before the transaction commits, the persisted element, or the enclosing list of a
// list member, is verified according to the configured verification mode.
func (s *SubmodelDatabase) UpdateSubmodelElement(ctx context.Context, submodelID string, idShortOrPath string, submodelElement types.ISubmodelElement, isPut bool) (err error) {
	if err = requireChildSubmodelElementIDShorts(submodelElement, "SMREPO-UPDSME"); err != nil {
		return err
	}
	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return err
	}
	defer cleanup(&err)

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "SMREPO-UPDSME-SHOULDENFORCE")
	if enforceErr != nil {
		return enforceErr
	}
	if shouldEnforce {
		ctx, err = s.ensureSubmodelElementCanBeUpdated(ctx, tx, submodelID, idShortOrPath)
		if err != nil {
			return err
		}
	}
	previousSnapshot, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}

	if err = s.lockSubmodelForListVerificationTx(ctx, tx, submodelID, idShortOrPath, submodelElement); err != nil {
		return err
	}
	err = s.updateSubmodelElementInTransaction(ctx, tx, submodelID, idShortOrPath, submodelElement, isPut)
	if err != nil {
		return err
	}

	updatedPath := submodelelements.ResolveUpdatedPath(idShortOrPath, submodelElement, isPut)
	if shouldEnforce {
		if err = s.ensureUpdatedSubmodelElementIsVisible(ctx, tx, submodelID, updatedPath); err != nil {
			return err
		}
	}

	if err = s.verifyUpdatedSubmodelElementTx(ctx, tx, submodelID, updatedPath, submodelElement, isPut); err != nil {
		return err
	}

	if err = s.appendChangedSubmodelElementHistoryTx(ctx, tx, submodelID, previousSnapshot, submodelElementRootMutation{
		previousPath: idShortOrPath,
		currentPath:  updatedPath,
	}); err != nil {
		return err
	}

	return common.CommitTransaction(tx)
}

func (s *SubmodelDatabase) verifyUpdatedSubmodelElementTx(ctx context.Context, tx *sql.Tx, submodelID string, updatedPath string, submodelElement types.ISubmodelElement, isPut bool) error {
	if !s.verificationEnabled() {
		return nil
	}
	if err := s.verifyWrittenSubmodelElementTx(ctx, tx, submodelID, updatedPath, isSubmodelElementList(submodelElement), "SMREPO-UPDSME-VERIFY"); err != nil {
		return err
	}
	if submodelElement == nil {
		return nil
	}
	if _, replacesChildren := submodelElementChildrenToReconcile(submodelElement.ModelType(), submodelElement, isPut); !replacesChildren {
		return nil
	}
	return s.verifyTemplateListsTx(ctx, tx, submodelID, writtenTemplateListScope(updatedPath, submodelElement, false), "SMREPO-UPDSME-VERIFYAASD138")
}

// verifyWrittenListConstraintsTx checks a written element against its enclosing
// list, then checks the lists whose cardinality the write can change.
func (s *SubmodelDatabase) verifyWrittenListConstraintsTx(ctx context.Context, tx *sql.Tx, submodelID string, writtenPath string, element types.ISubmodelElement, created bool, errorScope string) error {
	if !s.verificationEnabled() {
		return nil
	}
	if err := s.verifyEnclosingListTx(ctx, tx, submodelID, writtenPath, errorScope+"-VERIFYLIST"); err != nil {
		return err
	}
	return s.verifyTemplateListsTx(ctx, tx, submodelID, writtenTemplateListScope(writtenPath, element, created), errorScope+"-VERIFYAASD138")
}

// verifyEnclosingListTx verifies a written list member against its enclosing list,
// because a valid member can still violate the list's constraints.
func (s *SubmodelDatabase) verifyEnclosingListTx(ctx context.Context, tx *sql.Tx, submodelID string, path string, errorPrefix string) error {
	if _, isListMember := submodelelements.EnclosingListPath(path); !isListMember {
		return nil
	}
	return s.verifyWrittenSubmodelElementTx(ctx, tx, submodelID, path, false, errorPrefix)
}

// verifyWrittenSubmodelElementTx verifies the persisted element at path and, for a
// list member, the attributes of the enclosing list against that member only, so
// the cost does not grow with the list. Only a list is read with its members,
// because its constraints span them. It runs after the write was authorized and
// reads the complete persisted state, not the caller's filtered view, so a caller
// with a restricted view gets no constraint details that could reveal hidden data.
func (s *SubmodelDatabase) verifyWrittenSubmodelElementTx(ctx context.Context, tx *sql.Tx, submodelID string, path string, withChildren bool, errorPrefix string) error {
	if !s.verificationEnabled() {
		return nil
	}

	stateCtx := auth.ContextWithoutQueryFilter(ctx)
	persistedElement, err := readPersistedSubmodelElementTx(stateCtx, tx, submodelID, path, withChildren)
	if err != nil {
		return err
	}
	verificationRoot, err := attachToEnclosingListTx(stateCtx, tx, submodelID, path, persistedElement)
	if err != nil {
		return err
	}
	return s.verifySubmodelElement(verificationRoot, errorPrefix, auth.GetQueryFilter(ctx) == nil)
}

func readPersistedSubmodelElementTx(ctx context.Context, tx *sql.Tx, submodelID string, path string, withChildren bool) (types.ISubmodelElement, error) {
	if withChildren {
		return submodelelements.GetSubmodelElementByIDShortOrPathTx(ctx, tx, submodelID, path, false, "")
	}
	return submodelelements.GetSubmodelElementWithoutChildrenByPathTx(ctx, tx, submodelID, path, false)
}

func attachToEnclosingListTx(ctx context.Context, tx *sql.Tx, submodelID string, path string, member types.ISubmodelElement) (types.ISubmodelElement, error) {
	listPath, isListMember := submodelelements.EnclosingListPath(path)
	if !isListMember {
		return member, nil
	}

	enclosingElement, err := submodelelements.GetSubmodelElementWithoutChildrenByPathTx(ctx, tx, submodelID, listPath, false)
	if err != nil {
		return nil, err
	}
	enclosingList, ok := enclosingElement.(types.ISubmodelElementList)
	if !ok {
		return nil, common.NewInternalServerError("SMREPO-VERIFYSME-NOTALIST Element at path '" + listPath + "' is not a SubmodelElementList")
	}
	enclosingList.SetValue([]types.ISubmodelElement{member})
	return enclosingList, nil
}

// lockSubmodelForListVerificationTx serializes writes whose verification relates a
// SubmodelElementList and its members, so neither is verified against the other's
// stale state. It takes the Submodel lock that child reconciliation takes, before
// any element row is locked, to keep the submodel-before-element lock order of
// all element writes.
func (s *SubmodelDatabase) lockSubmodelForListVerificationTx(ctx context.Context, tx *sql.Tx, submodelID string, path string, submodelElement types.ISubmodelElement) error {
	if !s.verificationEnabled() {
		return nil
	}
	if _, isListMember := submodelelements.EnclosingListPath(path); !isListMember && !isSubmodelElementList(submodelElement) {
		return nil
	}
	_, err := lockSubmodelForChildReconciliationTx(ctx, tx, submodelID)
	return err
}

func isSubmodelElementList(submodelElement types.ISubmodelElement) bool {
	return submodelElement != nil && submodelElement.ModelType() == types.ModelTypeSubmodelElementList
}

func (s *SubmodelDatabase) ensureSubmodelElementCanBeUpdated(ctx context.Context, tx *sql.Tx, submodelID string, idShortOrPath string) (context.Context, error) {
	exists, _, err := s.checkSubmodelElementVisibilityInTx(ctx, tx, submodelID, idShortOrPath)
	if err != nil {
		return ctx, err
	}
	if !exists {
		return ctx, common.NewErrNotFound("SMREPO-UPDSME-NOTFOUND Submodel-Element ID-Short: " + idShortOrPath)
	}

	ctx = auth.SelectPutFormulaByExistence(ctx, exists)
	_, visible, err := s.checkSubmodelElementVisibilityInTx(ctx, tx, submodelID, idShortOrPath)
	if err != nil {
		return ctx, err
	}
	if !visible {
		return ctx, common.NewErrDenied("SMREPO-UPDSME-ABACDENIED Existing submodel element is not accessible under ABAC constraints")
	}
	return ctx, nil
}

func (s *SubmodelDatabase) ensureUpdatedSubmodelElementIsVisible(ctx context.Context, tx *sql.Tx, submodelID string, idShortOrPath string) error {
	exists, visible, err := s.checkSubmodelElementVisibilityInTx(ctx, tx, submodelID, idShortOrPath)
	if err != nil {
		return err
	}
	if !exists || !visible {
		return common.NewErrDenied("SMREPO-UPDSME-ABACDENIED Updated submodel element is not accessible under ABAC constraints")
	}
	return nil
}

// UpdateSubmodelElementValueOnly updates a submodel element using value-only representation
// while preserving ABAC visibility checks from ctx.
func (s *SubmodelDatabase) UpdateSubmodelElementValueOnly(ctx context.Context, submodelID string, idShortOrPath string, valueOnly json.RawMessage) error {
	shouldEnforce, err := shouldEnforceFormula(ctx, "SMREPO-UPDSMEVALONLY-SHOULDENFORCE")
	if err != nil {
		return err
	}
	if !shouldEnforce && !history.MutationRecordingEnabled() && !conditional.EvaluatesPreconditions(ctx) {
		applied, patchErr := submodelelements.TryPatchStringProperty(ctx, s.db, submodelID, idShortOrPath, valueOnly)
		if patchErr != nil || applied {
			return patchErr
		}
	}
	return s.patchElementWithSchema(ctx, submodelID, idShortOrPath, valueOnly, shouldEnforce)
}

func (s *SubmodelDatabase) patchElementWithSchema(ctx context.Context, submodelID, idShortOrPath string, valueOnly json.RawMessage, shouldEnforce bool) (err error) {
	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return err
	}
	defer cleanup(&err)
	if shouldEnforce {
		ctx, err = s.ensureSubmodelElementCanBeUpdated(ctx, tx, submodelID, idShortOrPath)
		if err != nil {
			return err
		}
	}
	previousSnapshot, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}

	addressedPaths, err := gen.ValueOnlyAddressedPaths(idShortOrPath, valueOnly)
	if err != nil {
		return common.NewErrBadRequest("SMREPO-UPDSMEVALONLY-PATHS " + err.Error())
	}
	target := valueOnlyTarget{rootPaths: []string{idShortOrPath}, addressedPaths: addressedPaths}
	if err = s.applyValueOnlyTx(ctx, tx, submodelID, nil, target, func(roots map[string]*gen.ValueOnlySchemaNode) ([]gen.ValueOnlyUpdate, error) {
		return gen.DecodeValueOnly(valueOnly, roots[idShortOrPath])
	}); err != nil {
		return err
	}
	if shouldEnforce {
		if err = s.ensureUpdatedSubmodelElementIsVisible(ctx, tx, submodelID, idShortOrPath); err != nil {
			return err
		}
	}
	if err = s.appendChangedSubmodelElementHistoryTx(ctx, tx, submodelID, previousSnapshot, submodelElementRootMutation{
		previousPath: idShortOrPath,
		currentPath:  idShortOrPath,
	}); err != nil {
		return err
	}
	return common.CommitTransaction(tx)
}

// UpdateSubmodelValueOnly updates all included top-level submodel elements using value-only representation
// while preserving ABAC visibility checks from ctx.
func (s *SubmodelDatabase) UpdateSubmodelValueOnly(ctx context.Context, submodelID string, valueOnly map[string]json.RawMessage) (err error) {
	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return err
	}
	defer cleanup(&err)
	shouldEnforce, err := shouldEnforceFormula(ctx, "SMREPO-UPDSMVALONLY-SHOULDENFORCE")
	if err != nil {
		return err
	}
	lockedID, previousSnapshot, err := s.prepareValuePatchTx(ctx, tx, submodelID, shouldEnforce)
	if err != nil {
		return err
	}

	idShorts := slices.Sorted(maps.Keys(valueOnly))
	target, err := submodelValueOnlyTarget(idShorts, valueOnly)
	if err != nil {
		return err
	}
	if err = s.applyValueOnlyTx(ctx, tx, submodelID, lockedID, target, func(roots map[string]*gen.ValueOnlySchemaNode) ([]gen.ValueOnlyUpdate, error) {
		return gen.DecodeSubmodelValueOnly(valueOnly, roots)
	}); err != nil {
		return err
	}
	mutations := make([]submodelElementRootMutation, 0, len(idShorts))
	for _, idShort := range idShorts {
		mutations = append(mutations, submodelElementRootMutation{
			previousPath: idShort,
			currentPath:  idShort,
		})
	}
	if shouldEnforce {
		if err = ensureLockedValuePatchVisible(ctx, tx, submodelID); err != nil {
			return err
		}
	}

	if err = s.appendChangedSubmodelElementHistoryTx(ctx, tx, submodelID, previousSnapshot, mutations...); err != nil {
		return err
	}
	return common.CommitTransaction(tx)
}

const valuePatchDenied = "SMREPO-UPDSMVALONLY-DENIED Submodel value update is not permitted"

func (s *SubmodelDatabase) prepareValuePatchTx(ctx context.Context, tx *sql.Tx, submodelID string, enforce bool) (*int, map[string]any, error) {
	if !enforce {
		previous, err := s.beginSubmodelMutationTx(ctx, tx, submodelID)
		return nil, previous, err
	}
	if err := history.LockMutationTx(ctx, tx, history.TableSubmodel, submodelID); err != nil {
		return nil, nil, err
	}
	id, err := persistenceutils.GetSubmodelDatabaseIDForUpdateContext(ctx, tx, submodelID)
	if errors.Is(err, sql.ErrNoRows) {
		missing := common.NewErrNotFound("SMREPO-UPDSMVALONLY-NOTFOUND submodel not found")
		return nil, nil, auth.MissingWriteTargetError(ctx, tx, auth.SemanticResourceSM, grammar.RightsEnumUPDATE, missing, common.NewErrDenied(valuePatchDenied))
	}
	if err != nil {
		return nil, nil, common.NewInternalServerError("SMREPO-UPDSMVALONLY-LOCK " + err.Error())
	}
	if err := ensureLockedValuePatchVisible(ctx, tx, submodelID); err != nil {
		return nil, nil, err
	}
	previous, err := s.loadLockedSubmodelHistorySnapshot(ctx, tx, submodelID)
	if err != nil {
		return nil, nil, err
	}
	return &id, previous, touchSubmodel(ctx, tx, submodelID, conditional.OpUpdate)
}

func ensureLockedValuePatchVisible(ctx context.Context, tx *sql.Tx, submodelID string) error {
	visible, err := submodelMatchesWriteFormula(ctx, tx, submodelID)
	if err != nil || visible {
		return err
	}
	return common.NewErrDenied(valuePatchDenied)
}

type valueOnlyDecodeFunc func(roots map[string]*gen.ValueOnlySchemaNode) ([]gen.ValueOnlyUpdate, error)

// valueOnlyTarget names the stored elements a ValueOnly update addresses.
type valueOnlyTarget struct {
	rootPaths      []string
	addressedPaths []string
	topLevel       bool
}

func submodelValueOnlyTarget(idShorts []string, valueOnly map[string]json.RawMessage) (valueOnlyTarget, error) {
	target := valueOnlyTarget{rootPaths: idShorts, topLevel: true}
	for _, idShort := range idShorts {
		paths, err := gen.ValueOnlyAddressedPaths(idShort, valueOnly[idShort])
		if err != nil {
			return target, common.NewErrBadRequest("SMREPO-UPDSMVALONLY-PATHS " + err.Error())
		}
		target.addressedPaths = append(target.addressedPaths, paths...)
	}
	return target, nil
}

// applyValueOnlyTx loads the stored schema of the addressed elements once, decodes the complete payload
// against it and applies the resulting updates. Nothing is written when any part of the payload is invalid.
func (s *SubmodelDatabase) applyValueOnlyTx(ctx context.Context, tx *sql.Tx, submodelID string, lockedID *int, target valueOnlyTarget, decode valueOnlyDecodeFunc) error {
	if lockedID == nil {
		id, err := persistenceutils.GetSubmodelDatabaseIDForNoKeyUpdateContext(ctx, tx, submodelID)
		if errors.Is(err, sql.ErrNoRows) {
			return common.NewErrNotFound("SMREPO-UPDVALONLY-SMNOTFOUND Submodel with ID " + submodelID + " not found")
		}
		if err != nil {
			return common.NewInternalServerError("SMREPO-UPDVALONLY-GETSMDBID " + err.Error())
		}
		lockedID = &id
	}
	roots, err := submodelelements.LoadValueOnlySchemaTx(ctx, tx, submodelelements.ValueOnlySchemaRequest{
		SubmodelDatabaseID: int64(*lockedID),
		RootPaths:          target.rootPaths,
		AddressedPaths:     target.addressedPaths,
		TopLevel:           target.topLevel,
	})
	if err != nil {
		return err
	}
	for _, path := range target.rootPaths {
		if _, ok := roots[path]; !ok {
			return common.NewErrNotFound("SMREPO-UPDVALONLY-NOTFOUND Submodel-Element ID-Short: " + path)
		}
	}
	updates, err := decode(roots)
	if err != nil {
		return mapValueOnlyDecodeError(err)
	}
	return submodelelements.ApplyValueOnlyUpdates(ctx, tx, s.db, updates)
}

func mapValueOnlyDecodeError(err error) error {
	if errors.Is(err, gen.ErrValueOnlyUnknownElement) {
		return common.NewErrNotFound("SMREPO-UPDVALONLY-UNKNOWNELEMENT " + err.Error())
	}
	return common.NewErrBadRequest("SMREPO-UPDVALONLY-DECODE " + err.Error())
}

func (s *SubmodelDatabase) ensureVisibleSubmodelElementCreateDoesNotExist(
	ctx context.Context,
	tx *sql.Tx,
	submodelID string,
	submodelDatabaseID int,
	parentElementID *int,
	idShort string,
	conflictMessage string,
	deniedMessage string,
) error {
	duplicatePath := ""
	return createprecheck.EnsureVisibleCreate(
		ctx,
		func(readCtx context.Context) (bool, error) {
			path, exists, err := siblingIDShortCollisionPathInTx(readCtx, tx, submodelDatabaseID, parentElementID, idShort)
			if err != nil {
				return false, err
			}
			duplicatePath = path
			return exists, nil
		},
		func(readCtx context.Context) error {
			if duplicatePath == "" {
				return common.NewInternalServerError("SMREPO-CHKSMEDUP-EMPTYPATH existing submodel element duplicate path is empty")
			}
			exists, visible, err := s.checkSubmodelElementVisibilityInTx(readCtx, tx, submodelID, duplicatePath)
			if err != nil {
				return err
			}
			if !exists {
				return common.NewErrNotFound("SMREPO-CHKSMEDUP-NOTFOUND existing submodel element not found")
			}
			if !visible {
				return common.NewErrDenied(deniedMessage)
			}
			return nil
		},
		conflictMessage,
		deniedMessage,
	)
}

func (s *SubmodelDatabase) ensureVisibleSubmodelElementCreateCollisionAllowed(
	ctx context.Context,
	tx *sql.Tx,
	submodelID string,
	duplicatePath string,
	conflictMessage string,
	deniedMessage string,
) error {
	return createprecheck.EnsureVisibleCreate(
		ctx,
		func(context.Context) (bool, error) {
			return duplicatePath != "", nil
		},
		func(readCtx context.Context) error {
			exists, visible, err := s.checkSubmodelElementVisibilityInTx(readCtx, tx, submodelID, duplicatePath)
			if err != nil {
				return err
			}
			if !exists {
				return common.NewErrNotFound("SMREPO-CHKSMEDUP-NOTFOUND existing submodel element not found")
			}
			if !visible {
				return common.NewErrDenied(deniedMessage)
			}
			return nil
		},
		conflictMessage,
		deniedMessage,
	)
}

func siblingIDShortCollisionPathInTx(ctx context.Context, tx *sql.Tx, submodelDatabaseID int, parentElementID *int, idShort string) (string, bool, error) {
	query, args, err := submodelqueries.BuildSiblingIDShortCollisionPathSQL(submodelDatabaseID, parentElementID, idShort)
	if err != nil {
		return "", false, common.NewInternalServerError("SMREPO-CHKSMEDUP-BUILDPATHQ " + err.Error())
	}

	var idShortPath string
	err = tx.QueryRowContext(ctx, query, args...).Scan(&idShortPath)
	if err == nil {
		return idShortPath, true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}

	return "", false, common.NewInternalServerError("SMREPO-CHKSMEDUP-EXECPATHQ " + err.Error())
}

func getSMEModelTypeByPathInTx(tx *sql.Tx, submodelID string, idShortOrPath string) (*types.ModelType, error) {
	submodelDatabaseID, err := persistenceutils.GetSubmodelDatabaseID(tx, submodelID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, common.NewErrNotFound("SMREPO-GETMODELTYPE-SMNOTFOUND Submodel with ID '" + submodelID + "' not found")
		}
		return nil, err
	}

	query, args, err := submodelqueries.BuildSubmodelElementModelTypeByPathSQL(submodelDatabaseID, idShortOrPath)
	if err != nil {
		return nil, err
	}

	var modelType types.ModelType
	err = tx.QueryRow(query, args...).Scan(&modelType)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, common.NewErrNotFound("SMREPO-GETMODELTYPE-NOTFOUND Submodel-Element ID-Short: " + idShortOrPath)
		}
		return nil, err
	}

	return &modelType, nil
}

func submodelElementPathExistsInTx(tx *sql.Tx, submodelDatabaseID int, idShortPath string) (bool, error) {
	query, args, err := submodelqueries.BuildSubmodelElementPathExistsSQL(submodelDatabaseID, idShortPath)
	if err != nil {
		return false, err
	}

	var elementID int64
	err = tx.QueryRow(query, args...).Scan(&elementID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}

	return true, nil
}

func parsePutIDShortPathSegments(idShortPath string) ([]submodelpath.Segment, error) {
	segments, err := submodelpath.ParseIDShortPathSegments(idShortPath)
	if err != nil {
		if errors.Is(err, submodelpath.ErrEmptyPath) {
			return nil, common.NewErrBadRequest("SMREPO-PUTSME-BADREQUEST Invalid idShortPath")
		}
		if errors.Is(err, submodelpath.ErrEmptyListIndex) {
			return nil, common.NewErrBadRequest("SMREPO-PUTSME-BADREQUEST Empty list index in idShortPath")
		}
		return nil, common.NewErrBadRequest("SMREPO-PUTSME-BADREQUEST Invalid idShortPath syntax")
	}
	return segments, nil
}

func buildPutIDShortPathFromSegments(segments []submodelpath.Segment) string {
	return submodelpath.BuildIDShortPathFromSegments(segments)
}

func resolvePutCreateTargetPathParts(idShortPath string) (string, string, error) {
	segments, parseErr := parsePutIDShortPathSegments(idShortPath)
	if parseErr != nil {
		return "", "", parseErr
	}

	lastSegment := segments[len(segments)-1]
	if lastSegment.IsIndex {
		return "", "", common.NewErrBadRequest("SMREPO-PUTSME-BADREQUEST Creating by list index path is not supported")
	}

	targetIDShort := strings.TrimSpace(lastSegment.Value)
	if targetIDShort == "" {
		return "", "", common.NewErrBadRequest("SMREPO-PUTSME-BADREQUEST Empty idShort segment in path")
	}

	if len(segments) == 1 {
		return "", targetIDShort, nil
	}

	parentPath := buildPutIDShortPathFromSegments(segments[:len(segments)-1])
	if parentPath == "" {
		return "", "", common.NewErrBadRequest("SMREPO-PUTSME-BADREQUEST Invalid parent path")
	}

	return parentPath, targetIDShort, nil
}
