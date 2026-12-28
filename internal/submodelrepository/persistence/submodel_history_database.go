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
	"cmp"
	"context"
	"database/sql"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	submodelelements "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/submodelElements"
	persistenceutils "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/utils"
)

func (s *SubmodelDatabase) appendSubmodelHistoryTx(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel, previousSnapshot map[string]any, changeType string, deleted bool) error {
	snapshot, err := submodelToHistorySnapshot(submodel)
	if err != nil {
		return err
	}
	return history.AppendVersionTx(ctx, tx, history.TableSubmodel, submodel.ID(), changeType, previousSnapshot, snapshot, deleted)
}

func (s *SubmodelDatabase) appendAcknowledgedSubmodelHistoryTx(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel, previousSnapshot map[string]any, changeType string, deleted bool) error {
	snapshot, err := submodelToHistorySnapshot(submodel)
	if err != nil {
		return err
	}
	return history.AppendAcknowledgedVersionTx(ctx, tx, history.TableSubmodel, submodel.ID(), changeType, previousSnapshot, snapshot, deleted)
}

func (s *SubmodelDatabase) appendCurrentSubmodelHistoryTx(ctx context.Context, tx *sql.Tx, submodelIdentifier string, previousSnapshot map[string]any, changeType string) error {
	if !history.MutationRecordingEnabled() {
		return nil
	}
	stateReadCtx := auth.ContextWithoutQueryFilter(ctx)
	submodel, err := s.getSubmodelByIDInTransaction(stateReadCtx, tx, submodelIdentifier, "deep", false, true)
	if err != nil {
		return err
	}
	return s.appendSubmodelHistoryTx(ctx, tx, submodel, previousSnapshot, changeType, false)
}

func (s *SubmodelDatabase) loadSubmodelHistorySnapshotBeforeMutationTx(ctx context.Context, tx *sql.Tx, submodelIdentifier string) (map[string]any, error) {
	if err := history.LockMutationTx(ctx, tx, history.TableSubmodel, submodelIdentifier); err != nil {
		return nil, err
	}
	return s.loadLockedSubmodelHistorySnapshot(ctx, tx, submodelIdentifier)
}

func (s *SubmodelDatabase) loadLockedSubmodelHistorySnapshot(ctx context.Context, tx *sql.Tx, submodelIdentifier string) (map[string]any, error) {
	if !history.LiveSnapshotRequired() {
		return nil, nil
	}
	submodel, err := s.getSubmodelByIDInTransaction(auth.ContextWithoutQueryFilter(ctx), tx, submodelIdentifier, "deep", false, true)
	if err != nil {
		return nil, err
	}
	return s.previousSubmodelSnapshotTx(ctx, tx, submodel)
}

// previousSubmodelSnapshotTx returns the snapshot of the stored submodel before
// a mutation. Older releases could record the top-level elements in the order of
// their stored positions, or leave out the field after the last one was deleted.
// If only that form matches the evidence head, the snapshot uses it, so the
// evidence chain of these Submodels continues.
func (s *SubmodelDatabase) previousSubmodelSnapshotTx(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel) (map[string]any, error) {
	if !history.LiveSnapshotRequired() {
		return nil, nil
	}
	snapshot, err := submodelToHistorySnapshot(submodel)
	if err != nil {
		return nil, err
	}
	matches, err := history.MatchesEvidenceHeadTx(ctx, tx, history.TableSubmodel, submodel.ID(), snapshot)
	if err != nil || matches {
		return snapshot, err
	}
	legacy, err := s.legacySubmodelSnapshotTx(ctx, tx, submodel)
	if err != nil {
		return nil, err
	}
	matches, err = history.MatchesEvidenceHeadTx(ctx, tx, history.TableSubmodel, submodel.ID(), legacy)
	if err != nil {
		return nil, err
	}
	if matches {
		return legacy, nil
	}
	return snapshot, nil
}

func (s *SubmodelDatabase) legacySubmodelSnapshotTx(ctx context.Context, tx *sql.Tx, submodel types.ISubmodel) (map[string]any, error) {
	snapshot, err := submodelToHistorySnapshot(submodel)
	if err != nil {
		return nil, err
	}
	if len(submodel.SubmodelElements()) == 0 {
		delete(snapshot, submodelElementsSnapshotField)
		return snapshot, nil
	}
	submodelDatabaseID, err := persistenceutils.GetSubmodelDatabaseID(tx, submodel.ID())
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-HISTORY-POSITIONORDER-GETSMDATABASEID " + err.Error())
	}
	positions, err := submodelelements.LoadPersistedPositionsTx(ctx, tx, submodelDatabaseID, "")
	if err != nil {
		return nil, err
	}
	sortSnapshotRoots(snapshot, func(left string, right string) int {
		return cmp.Compare(positions[left], positions[right])
	})
	return snapshot, nil
}

func submodelToHistorySnapshot(submodel types.ISubmodel) (map[string]any, error) {
	jsonable, err := jsonization.ToJsonable(submodel)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-HISTORY-TOJSONABLE " + err.Error())
	}
	return jsonable, nil
}
