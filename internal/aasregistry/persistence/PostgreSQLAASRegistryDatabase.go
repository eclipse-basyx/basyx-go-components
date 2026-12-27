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

// Package aasregistrydatabase provides a PostgreSQL-backed persistence layer
// for the AAS Registry. It offers creation, retrieval, listing, replacement,
// and deletion of Asset Administration Shell (AAS) descriptors and their
// related entities (endpoints, specific asset IDs, extensions, and submodel
// descriptors). The package uses goqu to build SQL and database/sql for query
// execution, and applies cursor-based pagination where appropriate.
// Author: Martin Stemmer ( Fraunhofer IESE )
package aasregistrydatabase

import (
	"context"
	"database/sql"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/createprecheck"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/descriptors"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/jackc/pgx/v5"
)

// PostgreSQLAASRegistryDatabase is a PostgreSQL-backed implementation of the AAS
// registry database. It is safe for concurrent use by multiple goroutines.
type PostgreSQLAASRegistryDatabase struct {
	writerDB     *sql.DB
	readerDB     *sql.DB
	cacheEnabled bool
}

// NewPostgreSQLAASRegistryDatabaseFromDB creates a new backend instance from an existing DB pool.
func NewPostgreSQLAASRegistryDatabaseFromDB(db *sql.DB, cacheEnabled bool) (*PostgreSQLAASRegistryDatabase, error) {
	if db == nil {
		return nil, common.NewErrBadRequest("AASREG-NEWFROMDB-NILDB database handle must not be nil")
	}
	return NewPostgreSQLAASRegistryDatabaseFromPools(db, db, cacheEnabled)
}

// NewPostgreSQLAASRegistryDatabaseFromPools creates a backend with separate
// writer and reader pools.
func NewPostgreSQLAASRegistryDatabaseFromPools(
	writer *sql.DB,
	reader *sql.DB,
	cacheEnabled bool,
) (*PostgreSQLAASRegistryDatabase, error) {
	if writer == nil {
		return nil, common.NewErrBadRequest("AASREG-NEWFROMPOOLS-NILWRITER writer database handle must not be nil")
	}
	if reader == nil {
		return nil, common.NewErrBadRequest("AASREG-NEWFROMPOOLS-NILREADER reader database handle must not be nil")
	}

	return &PostgreSQLAASRegistryDatabase{
		writerDB:     writer,
		readerDB:     reader,
		cacheEnabled: cacheEnabled,
	}, nil
}

func (p *PostgreSQLAASRegistryDatabase) readDB(ctx context.Context) *sql.DB {
	return common.PostgresReadPool(ctx, p.writerDB, p.readerDB)
}

// ExecuteInTransaction executes fn within a single database transaction.
func (p *PostgreSQLAASRegistryDatabase) ExecuteInTransaction(
	startErrorCode string,
	commitErrorCode string,
	fn func(tx *sql.Tx) error,
) error {
	return common.ExecuteInTransaction(p.writerDB, startErrorCode, commitErrorCode, fn)
}

func appendDescriptorHistoryTx(ctx context.Context, tx *sql.Tx, descriptor model.AssetAdministrationShellDescriptor, previousSnapshot map[string]any, changeType string, deleted bool) error {
	snapshot, err := descriptorHistoryResultSnapshotTx(ctx, tx, descriptor, previousSnapshot, deleted)
	if err != nil {
		return err
	}

	return history.AppendVersionTx(ctx, tx, history.TableDescriptor, descriptor.Id, changeType, previousSnapshot, snapshot, deleted)
}

func descriptorHistoryResultSnapshotTx(ctx context.Context, tx *sql.Tx, descriptor model.AssetAdministrationShellDescriptor, previousSnapshot map[string]any, deleted bool) (map[string]any, error) {
	if history.ActiveConfig().EvidenceEnabled {
		if deleted {
			if previousSnapshot == nil {
				return nil, common.NewInternalServerError("AASREG-HISTORY-PREVIOUS-MISSING complete pre-mutation descriptor is required")
			}
			return previousSnapshot, nil
		}
		complete, err := descriptors.GetAssetAdministrationShellDescriptorByIDTx(auth.ContextWithoutQueryFilter(ctx), tx, descriptor.Id)
		if err != nil {
			return nil, err
		}
		descriptor = complete
	}
	snapshot, err := descriptor.ToJsonable()
	if err != nil {
		return nil, common.NewInternalServerError("AASREG-HISTORY-TOJSONABLE " + err.Error())
	}
	return snapshot, nil
}

func loadDescriptorHistorySnapshotBeforeMutationTx(ctx context.Context, tx *sql.Tx, aasID string) (map[string]any, error) {
	if !history.ActiveConfig().EvidenceEnabled {
		return nil, nil
	}
	if err := history.LockMutationTx(ctx, tx, history.TableDescriptor, aasID); err != nil {
		return nil, err
	}
	return loadDescriptorHistorySnapshotAfterMutationLockTx(ctx, tx, aasID)
}

func loadDescriptorHistorySnapshotAfterMutationLockTx(ctx context.Context, tx *sql.Tx, aasID string) (map[string]any, error) {
	descriptor, err := descriptors.GetAssetAdministrationShellDescriptorByIDTx(auth.ContextWithoutQueryFilter(ctx), tx, aasID)
	if err != nil {
		return nil, err
	}
	snapshot, err := descriptor.ToJsonable()
	if err != nil {
		return nil, common.NewInternalServerError("AASREG-HISTORY-TOJSONABLE " + err.Error())
	}
	return snapshot, nil
}

// InsertAdministrationShellDescriptor inserts the provided AAS descriptor
// and all related nested entities into the database.
func (p *PostgreSQLAASRegistryDatabase) InsertAdministrationShellDescriptor(
	ctx context.Context,
	aasd model.AssetAdministrationShellDescriptor,
) (model.AssetAdministrationShellDescriptor, error) {
	if p.canInsertWithoutTransaction(ctx) {
		return p.insertAdministrationShellDescriptorBatch(ctx, aasd)
	}

	var result model.AssetAdministrationShellDescriptor
	err := common.ExecuteInTransaction(p.writerDB, "AASREG-INSERTAASDESC-STARTTX", "AASREG-INSERTAASDESC-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, txErr = insertAdministrationShellDescriptorTx(ctx, tx, aasd)
		return txErr
	})
	if err != nil {
		return model.AssetAdministrationShellDescriptor{}, mapInsertAASDescriptorError(err)
	}
	return result, nil
}

func insertAdministrationShellDescriptorTx(
	ctx context.Context,
	tx *sql.Tx,
	aasd model.AssetAdministrationShellDescriptor,
) (model.AssetAdministrationShellDescriptor, error) {
	batch, err := descriptors.BuildAdministrationShellDescriptorCreateBatch(ctx, aasd)
	if err != nil {
		return model.AssetAdministrationShellDescriptor{}, err
	}
	if err = history.LockMutationTx(ctx, tx, history.TableDescriptor, aasd.Id); err != nil {
		return model.AssetAdministrationShellDescriptor{}, err
	}
	if err = descriptors.ExecuteCreateBatchTx(ctx, tx, batch, auth.SemanticResourceAASDesc, aasd.Id); err != nil {
		return model.AssetAdministrationShellDescriptor{}, mapInsertAASDescriptorError(err)
	}
	stored, err := descriptors.GetAssetAdministrationShellDescriptorByIDTx(ctx, tx, aasd.Id)
	if err != nil {
		if common.IsErrNotFound(err) {
			return model.AssetAdministrationShellDescriptor{}, common.NewErrDenied("AAS Descriptor access not allowed")
		}
		return model.AssetAdministrationShellDescriptor{}, err
	}
	if err = appendDescriptorHistoryTx(ctx, tx, stored, nil, history.ChangeCreated, false); err != nil {
		return model.AssetAdministrationShellDescriptor{}, err
	}
	return stored, nil
}

// canInsertWithoutTransaction reports whether a descriptor can be inserted
// by one PostgreSQL batch without readback, history or ReBAC state.
func (p *PostgreSQLAASRegistryDatabase) canInsertWithoutTransaction(ctx context.Context) bool {
	return common.SupportsPostgreSQLBatch(p.writerDB) &&
		!history.MutationRecordingEnabled() &&
		auth.ReBACStateFromContext(ctx) == nil &&
		descriptors.CanSkipPostInsertReadback(ctx)
}

func mapInsertAASDescriptorError(err error) error {
	if common.IsPostgresUniqueViolation(err) {
		return common.NewErrConflict("AASREG-INSERTAASDESC-CONFLICT AAS with given id already exists")
	}
	return err
}

func (p *PostgreSQLAASRegistryDatabase) insertAdministrationShellDescriptorBatch(
	ctx context.Context,
	aasd model.AssetAdministrationShellDescriptor,
) (model.AssetAdministrationShellDescriptor, error) {
	batch, err := buildAdministrationShellDescriptorInsertBatch(ctx, aasd)
	if err != nil {
		return model.AssetAdministrationShellDescriptor{}, err
	}

	statements := batch.Statements()
	mutationCount := len(statements) - 2
	result := aasd
	err = common.ExecutePostgreSQLBatchTransaction(ctx, p.writerDB, statements, func(batchResults pgx.BatchResults) error {
		if execErr := execInsertBatchMutations(batchResults, mutationCount); execErr != nil {
			return execErr
		}
		if revisionErr := recordCreatedDescriptorRevision(ctx, batchResults, aasd.Id); revisionErr != nil {
			return revisionErr
		}
		var createdAt time.Time
		if scanErr := batchResults.QueryRow().Scan(&createdAt); scanErr != nil {
			return common.NewInternalServerError("AASREG-PGBATCH-READCREATEDAT " + scanErr.Error())
		}
		result = descriptorWithCreatedAt(ctx, result, createdAt)
		return nil
	})
	if err != nil {
		return model.AssetAdministrationShellDescriptor{}, err
	}
	return result, nil
}

func descriptorWithCreatedAt(ctx context.Context, descriptor model.AssetAdministrationShellDescriptor, createdAt time.Time) model.AssetAdministrationShellDescriptor {
	descriptor.CreatedAt = nil
	if descriptors.IncludeAASDescriptorCreatedAt(ctx) {
		descriptor.CreatedAt = &createdAt
	}
	return descriptor
}

// buildAdministrationShellDescriptorInsertBatch builds the create statements
// of a descriptor, followed by its revision write and its creation time read.
func buildAdministrationShellDescriptorInsertBatch(ctx context.Context, aasd model.AssetAdministrationShellDescriptor) (*common.PostgreSQLBatch, error) {
	batch, err := descriptors.BuildAdministrationShellDescriptorCreateBatch(ctx, aasd)
	if err != nil {
		return nil, err
	}
	if err = batch.AppendDataset(conditional.RevisionUpsertDataset(descriptors.CreatedAdministrationShellDescriptorRevisions(ctx, aasd.Id)...)); err != nil {
		return nil, common.NewInternalServerError("AASREG-PGBATCH-BUILDREVISION " + err.Error())
	}
	createdAtQuery := goqu.
		From(common.TblAASDescriptor).
		Select(common.ColCreatedAt).
		Where(goqu.C(common.ColAASID).Eq(aasd.Id))
	if err = batch.AppendDataset(createdAtQuery); err != nil {
		return nil, common.NewInternalServerError("AASREG-PGBATCH-BUILDCREATEDAT " + err.Error())
	}
	return batch, nil
}

func execInsertBatchMutations(batchResults pgx.BatchResults, mutationCount int) error {
	for statementIndex := 0; statementIndex < mutationCount; statementIndex++ {
		if _, execErr := batchResults.Exec(); execErr != nil {
			if mappedErr := mapInsertAASDescriptorError(execErr); mappedErr != execErr {
				return mappedErr
			}
			return common.NewInternalServerError("AASREG-PGBATCH-EXEC " + execErr.Error())
		}
	}
	return nil
}

// recordCreatedDescriptorRevision reads the revisions assigned by the batch
// and records the created descriptor's entity tag for the response.
func recordCreatedDescriptorRevision(ctx context.Context, batchResults pgx.BatchResults, aasID string) error {
	rows, err := batchResults.Query()
	if err != nil {
		return common.NewInternalServerError("AASREG-PGBATCH-REVISION " + err.Error())
	}
	defer rows.Close()
	for rows.Next() {
		var kind, identifier string
		var revision int64
		if err = rows.Scan(&kind, &identifier, &revision); err != nil {
			return common.NewInternalServerError("AASREG-PGBATCH-SCANREVISION " + err.Error())
		}
		if conditional.Kind(kind) == conditional.KindAASDescriptor && identifier == aasID {
			conditional.RecordCreated(ctx, conditional.Ref(conditional.KindAASDescriptor, aasID), revision)
		}
	}
	if err = rows.Err(); err != nil {
		return common.NewInternalServerError("AASREG-PGBATCH-REVISIONROWS " + err.Error())
	}
	return nil
}

// InsertAdministrationShellDescriptorInTransaction inserts the provided AAS
// descriptor in the provided transaction.
func (p *PostgreSQLAASRegistryDatabase) InsertAdministrationShellDescriptorInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	aasd model.AssetAdministrationShellDescriptor,
) error {
	if tx == nil {
		return common.NewInternalServerError("AASREG-INSERTAASDESC-NILTX transaction must not be nil")
	}
	if err := history.LockMutationTx(ctx, tx, history.TableDescriptor, aasd.Id); err != nil {
		return err
	}
	batch, err := descriptors.BuildAdministrationShellDescriptorCreateBatch(ctx, aasd)
	if err != nil {
		return err
	}
	if err = descriptors.ExecuteCreateBatchTx(ctx, tx, batch, auth.SemanticResourceAASDesc, aasd.Id); err != nil {
		return mapInsertAASDescriptorError(err)
	}

	if descriptors.CanSkipCreateReadback(ctx) && !history.MutationRecordingEnabled() {
		return nil
	}

	stored, err := descriptors.GetAssetAdministrationShellDescriptorByIDTx(ctx, tx, aasd.Id)
	if err != nil {
		return err
	}
	return appendDescriptorHistoryTx(ctx, tx, stored, nil, history.ChangeCreated, false)
}

// InsertAdministrationShellDescriptorsInTransaction inserts multiple AAS descriptors.
//
// The method inserts descriptor graph rows in the provided transaction and
// appends history entries for the created descriptors.
//
// Parameters:
//   - ctx: Request context carrying configuration and security data.
//   - tx: Transaction used for the bulk insert.
//   - aasDescriptors: Asset Administration Shell descriptors to insert.
//
// Returns:
//   - int: Failed descriptor index, or -1 on success.
//   - error: Error when batch creation, insertion, readback, or history writing fails.
func (p *PostgreSQLAASRegistryDatabase) InsertAdministrationShellDescriptorsInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	aasDescriptors []model.AssetAdministrationShellDescriptor,
) (int, error) {
	if tx == nil {
		return 0, common.NewInternalServerError("AASREG-BULKINSERT-NILTX transaction must not be nil")
	}
	if len(aasDescriptors) == 0 {
		return -1, nil
	}
	identifiers := make([]string, 0, len(aasDescriptors))
	for _, descriptor := range aasDescriptors {
		identifiers = append(identifiers, descriptor.Id)
	}
	if err := descriptors.LockAdministrationShellDescriptorsTx(ctx, tx, identifiers...); err != nil {
		return 0, err
	}

	batch, err := descriptors.BuildAdministrationShellDescriptorsCreateBatch(ctx, tx, aasDescriptors)
	if err != nil {
		return 0, err
	}
	if err = descriptors.ExecuteCreateBatchTx(ctx, tx, batch, auth.SemanticResourceAASDesc, identifiers...); err != nil {
		return 0, mapInsertAASDescriptorError(err)
	}

	if descriptors.CanSkipCreateReadback(ctx) && !history.MutationRecordingEnabled() {
		return -1, nil
	}

	for index, descriptor := range aasDescriptors {
		stored, getErr := descriptors.GetAssetAdministrationShellDescriptorByIDTx(ctx, tx, descriptor.Id)
		if getErr != nil {
			if common.IsErrNotFound(getErr) {
				return index, common.NewErrDenied("AAS Descriptor access not allowed")
			}
			return index, getErr
		}
		if historyErr := appendDescriptorHistoryTx(ctx, tx, stored, nil, history.ChangeCreated, false); historyErr != nil {
			return index, historyErr
		}
	}
	return -1, nil
}

// ExistingAASDescriptorIDsInTransaction returns existing AAS descriptor ids.
//
// The result map contains only identifiers that already exist in the AAS
// descriptor table.
//
// Parameters:
//   - ctx: Request context carrying configuration and security data.
//   - tx: Transaction used for the existence lookup.
//   - identifiers: Candidate AAS descriptor identifiers.
//
// Returns:
//   - map[string]struct{}: Set keyed by existing identifier.
//   - error: Error when SQL rendering or database reads fail.
func (p *PostgreSQLAASRegistryDatabase) ExistingAASDescriptorIDsInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	identifiers []string,
) (map[string]struct{}, error) {
	if tx == nil {
		return nil, common.NewInternalServerError("AASREG-BULKEXISTS-NILTX transaction must not be nil")
	}
	if len(identifiers) == 0 {
		return map[string]struct{}{}, nil
	}

	existing := make(map[string]struct{})
	limit := common.BulkBatchLimitFromContext(ctx)
	for start := 0; start < len(identifiers); start += limit {
		end := min(start+limit, len(identifiers))
		if err := collectExistingAASDescriptorIDs(ctx, tx, identifiers[start:end], existing); err != nil {
			return nil, err
		}
	}
	return existing, nil
}

func collectExistingAASDescriptorIDs(
	ctx context.Context,
	tx *sql.Tx,
	identifiers []string,
	existing map[string]struct{},
) error {
	query, args, err := goqu.
		From(common.TblAASDescriptor).
		Select(common.ColAASID).
		Where(goqu.C(common.ColAASID).In(identifiers)).
		ToSQL()
	if err != nil {
		return common.NewInternalServerError("AASREG-BULKEXISTS-BUILDSQL " + err.Error())
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return common.NewInternalServerError("AASREG-BULKEXISTS-EXECQUERY " + err.Error())
	}
	defer func() {
		_ = rows.Close()
	}()

	for rows.Next() {
		var identifier string
		if scanErr := rows.Scan(&identifier); scanErr != nil {
			return common.NewInternalServerError("AASREG-BULKEXISTS-SCANID " + scanErr.Error())
		}
		existing[identifier] = struct{}{}
	}
	if err = rows.Err(); err != nil {
		return common.NewInternalServerError("AASREG-BULKEXISTS-ITERATE " + err.Error())
	}
	return nil
}

// GetAssetAdministrationShellDescriptorByID returns the AAS descriptor
// identified by the given AAS ID.
func (p *PostgreSQLAASRegistryDatabase) GetAssetAdministrationShellDescriptorByID(
	ctx context.Context,
	aasIdentifier string,
) (model.AssetAdministrationShellDescriptor, error) {
	var result model.AssetAdministrationShellDescriptor
	err := common.ExecuteInReadTransaction(ctx, p.readDB(ctx), "AASREG-GETAASDESC-STARTTX", "AASREG-GETAASDESC-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, txErr = descriptors.GetAssetAdministrationShellDescriptorByIDTx(ctx, tx, aasIdentifier)
		return txErr
	})
	return result, err
}

// GetAssetAdministrationShellDescriptorByIDInTransaction returns the AAS descriptor
// identified by the given AAS ID using the provided transaction.
func (p *PostgreSQLAASRegistryDatabase) GetAssetAdministrationShellDescriptorByIDInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	aasIdentifier string,
) (model.AssetAdministrationShellDescriptor, error) {
	if tx == nil {
		return model.AssetAdministrationShellDescriptor{}, common.NewInternalServerError("AASREG-GETAASDESC-NILTX transaction must not be nil")
	}

	return descriptors.GetAssetAdministrationShellDescriptorByIDTx(ctx, tx, aasIdentifier)
}

// DeleteAssetAdministrationShellDescriptorByID deletes the AAS descriptor
// identified by the given AAS ID.
func (p *PostgreSQLAASRegistryDatabase) DeleteAssetAdministrationShellDescriptorByID(
	ctx context.Context,
	aasIdentifier string,
) error {
	return common.ExecuteInTransaction(p.writerDB, "AASREG-DELAASDESC-STARTTX", "AASREG-DELAASDESC-COMMIT", func(tx *sql.Tx) error {
		return p.DeleteAssetAdministrationShellDescriptorByIDInTransaction(ctx, tx, aasIdentifier)
	})
}

func loadAASDescriptorForUpdateTx(
	ctx context.Context,
	tx *sql.Tx,
	aasID string,
) (model.AssetAdministrationShellDescriptor, error) {
	readDescriptor := func() (model.AssetAdministrationShellDescriptor, error) {
		return descriptors.GetAssetAdministrationShellDescriptorByIDTx(ctx, tx, aasID)
	}
	if descriptors.CanSkipUpdateReadback(ctx) {
		return common.WithPostgreSQLGenericPlanTx(ctx, tx, readDescriptor)
	}
	descriptor, err := readDescriptor()
	if err != nil {
		return descriptor, err
	}
	return descriptors.GetAssetAdministrationShellDescriptorByIDTx(auth.ContextWithoutQueryFilter(ctx), tx, aasID)
}

func loadAuthorizedAASDescriptorEvidenceSnapshotTx(
	ctx context.Context,
	tx *sql.Tx,
	aasID string,
) (map[string]any, error) {
	if !history.ActiveConfig().EvidenceEnabled {
		return nil, nil
	}
	if err := history.LockMutationTx(ctx, tx, history.TableDescriptor, aasID); err != nil {
		return nil, err
	}
	if !descriptors.CanSkipUpdateReadback(ctx) {
		if _, err := descriptors.GetAssetAdministrationShellDescriptorByIDTx(ctx, tx, aasID); err != nil {
			if common.IsErrNotFound(err) {
				return nil, nil
			}
			return nil, err
		}
	}
	snapshot, err := loadDescriptorHistorySnapshotAfterMutationLockTx(ctx, tx, aasID)
	if err != nil {
		if common.IsErrNotFound(err) {
			return nil, nil
		}
		return nil, err
	}
	return snapshot, nil
}

func loadAuthorizedEmbeddedDescriptorEvidenceSnapshotTx(
	ctx context.Context,
	tx *sql.Tx,
	aasID string,
	submodelID string,
	canSkipAuthorization bool,
) (map[string]any, error) {
	if !history.ActiveConfig().EvidenceEnabled {
		return nil, nil
	}
	if err := history.LockMutationTx(ctx, tx, history.TableDescriptor, aasID); err != nil {
		return nil, err
	}
	if !canSkipAuthorization {
		if _, err := descriptors.GetSubmodelDescriptorForAASByID(ctx, tx, aasID, submodelID); err != nil {
			return nil, err
		}
	}
	return loadDescriptorHistorySnapshotAfterMutationLockTx(ctx, tx, aasID)
}

// PutAdministrationShellDescriptor creates an AAS descriptor or replaces the
// existing one. It decides under the descriptor lock, so concurrent writers of
// the same identifier cannot change the outcome.
//
// Parameters:
//   - ctx: Request context carrying configuration and security data.
//   - aasd: AAS descriptor to store.
//
// Returns:
//   - model.AssetAdministrationShellDescriptor: Created descriptor; empty after a replacement.
//   - bool: True when the descriptor was created.
//   - error: Not found when access rules hide the existing descriptor, or a write error.
func (p *PostgreSQLAASRegistryDatabase) PutAdministrationShellDescriptor(
	ctx context.Context,
	aasd model.AssetAdministrationShellDescriptor,
) (model.AssetAdministrationShellDescriptor, bool, error) {
	var stored model.AssetAdministrationShellDescriptor
	created := false
	err := common.ExecuteInTransaction(p.writerDB, "AASREG-PUTAASDESC-STARTTX", "AASREG-PUTAASDESC-COMMIT", func(tx *sql.Tx) error {
		if err := descriptors.LockAdministrationShellDescriptorsTx(ctx, tx, aasd.Id); err != nil {
			return err
		}
		existing, err := p.ExistingAASDescriptorIDsInTransaction(ctx, tx, []string{aasd.Id})
		if err != nil {
			return err
		}
		enforceFormula, err := auth.ShouldEnforceFormula(ctx)
		if err != nil {
			return err
		}
		_, exists := existing[aasd.Id]
		writeCtx := ctx
		if enforceFormula {
			writeCtx = auth.SelectPutFormulaByExistence(ctx, exists)
		}
		if exists {
			return p.UpsertAdministrationShellDescriptorInTransaction(writeCtx, tx, aasd)
		}
		created = true
		stored, err = insertAdministrationShellDescriptorTx(writeCtx, tx, aasd)
		return err
	})
	return stored, created, err
}

// LockAdministrationShellDescriptorUpsertsInTransaction takes, for each AAS
// descriptor in sorted order, the locks an upsert of that descriptor takes, in
// the order the upsert takes them. A transaction that upserts several
// descriptors takes them before its first write, so concurrent transactions
// over overlapping descriptors wait for each other instead of deadlocking.
//
// Parameters:
//   - ctx: Context used for the lock statements.
//   - tx: Transaction that holds the locks until it ends.
//   - aasIDs: Identifiers of the AAS descriptors; duplicates are locked once.
//
// Returns:
//   - error: Missing transaction or lock execution error.
func (p *PostgreSQLAASRegistryDatabase) LockAdministrationShellDescriptorUpsertsInTransaction(ctx context.Context, tx *sql.Tx, aasIDs []string) error {
	if tx == nil {
		return common.NewInternalServerError("AASREG-LOCKAASDESCUPSERTS-NILTX transaction must not be nil")
	}
	return descriptors.LockAdministrationShellDescriptorsTx(ctx, tx, aasIDs...)
}

// UpsertAdministrationShellDescriptorInTransaction replaces an existing AAS
// descriptor or inserts it when missing in the provided transaction.
func (p *PostgreSQLAASRegistryDatabase) UpsertAdministrationShellDescriptorInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	aasd model.AssetAdministrationShellDescriptor,
) error {
	if tx == nil {
		return common.NewInternalServerError("AASREG-UPSERTAASDESC-NILTX transaction must not be nil")
	}

	previousSnapshot, err := loadAuthorizedAASDescriptorEvidenceSnapshotTx(ctx, tx, aasd.Id)
	if err != nil {
		return err
	}
	created, changed := false, false
	stored := aasd
	descriptorID, lockErr := descriptors.LockAdministrationShellDescriptorForUpdateTx(ctx, tx, aasd.Id)
	switch {
	case lockErr == nil:
		previous, getErr := loadAASDescriptorForUpdateTx(ctx, tx, aasd.Id)
		if getErr != nil {
			return getErr
		}
		changed, err = descriptors.UpdateAdministrationShellDescriptorTx(ctx, tx, descriptorID, previous, aasd)
		if err != nil {
			return err
		}
		stored = previous
		if changed {
			aasd.CreatedAt = previous.CreatedAt
			stored = aasd
		}
	case common.IsErrNotFound(lockErr):
		created = true
		if insertErr := descriptors.InsertAdministrationShellDescriptorTx(ctx, tx, aasd); insertErr != nil {
			return insertErr
		}
	default:
		return lockErr
	}

	canSkipReadback := descriptors.CanSkipUpdateReadback(ctx)
	if created {
		canSkipReadback = descriptors.CanSkipCreateReadback(ctx)
	}
	if (created || changed) && (!canSkipReadback || history.MutationRecordingEnabled()) {
		stored, err = descriptors.GetAssetAdministrationShellDescriptorByIDTx(ctx, tx, aasd.Id)
		if err != nil {
			return err
		}
	}
	if created {
		if history.MutationRecordingEnabled() {
			return appendDescriptorHistoryTx(ctx, tx, stored, nil, history.ChangeCreated, false)
		}
		return nil
	}
	if history.MutationRecordingEnabled() {
		return appendDescriptorHistoryTx(ctx, tx, stored, previousSnapshot, history.ChangeUpdated, false)
	}
	return nil
}

// DeleteAssetAdministrationShellDescriptorByIDInTransaction deletes an AAS
// descriptor by id in the provided transaction.
func (p *PostgreSQLAASRegistryDatabase) DeleteAssetAdministrationShellDescriptorByIDInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	aasIdentifier string,
) error {
	if tx == nil {
		return common.NewInternalServerError("AASREG-DELAASDESC-NILTX transaction must not be nil")
	}
	if err := descriptors.LockAdministrationShellDescriptorsTx(ctx, tx, aasIdentifier); err != nil {
		return err
	}
	if !history.MutationRecordingEnabled() && descriptors.CanSkipDeleteReadback(ctx) {
		return descriptors.DeleteAssetAdministrationShellDescriptorByIDTx(ctx, tx, aasIdentifier)
	}

	previousSnapshot, err := loadDescriptorHistorySnapshotBeforeMutationTx(ctx, tx, aasIdentifier)
	if err != nil {
		return err
	}
	existing, err := descriptors.GetAssetAdministrationShellDescriptorByIDTx(ctx, tx, aasIdentifier)
	if err != nil {
		return err
	}
	if err := descriptors.DeleteAssetAdministrationShellDescriptorByIDTx(ctx, tx, aasIdentifier); err != nil {
		return err
	}
	return appendDescriptorHistoryTx(ctx, tx, existing, previousSnapshot, history.ChangeDeleted, true)
}

// DeleteAssetAdministrationShellDescriptorsByIDsInTransaction deletes multiple AAS descriptors.
//
// The method reads each descriptor for access and history handling, deletes the
// descriptors in the provided transaction, and appends deletion history.
//
// Parameters:
//   - ctx: Request context carrying configuration and security data.
//   - tx: Transaction used for readback, deletion, and history writes.
//   - aasIdentifiers: AAS descriptor identifiers to delete.
//
// Returns:
//   - int: Failed item index, or -1 on success.
//   - error: Error when readback, deletion, or history writing fails.
func (p *PostgreSQLAASRegistryDatabase) DeleteAssetAdministrationShellDescriptorsByIDsInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	aasIdentifiers []string,
) (int, error) {
	if tx == nil {
		return 0, common.NewInternalServerError("AASREG-BULKDELETE-NILTX transaction must not be nil")
	}
	if len(aasIdentifiers) == 0 {
		return -1, nil
	}
	if err := descriptors.LockAdministrationShellDescriptorsTx(ctx, tx, aasIdentifiers...); err != nil {
		return 0, err
	}

	existingDescriptors := make([]model.AssetAdministrationShellDescriptor, len(aasIdentifiers))
	previousSnapshots := make([]map[string]any, len(aasIdentifiers))
	for index, identifier := range aasIdentifiers {
		previousSnapshot, snapshotErr := loadDescriptorHistorySnapshotBeforeMutationTx(ctx, tx, identifier)
		if snapshotErr != nil {
			return index, snapshotErr
		}
		existing, err := descriptors.GetAssetAdministrationShellDescriptorByIDTx(ctx, tx, identifier)
		if err != nil {
			return index, err
		}
		existingDescriptors[index] = existing
		previousSnapshots[index] = previousSnapshot
	}

	if err := descriptors.DeleteAssetAdministrationShellDescriptorsByIDsTx(ctx, tx, aasIdentifiers); err != nil {
		return 0, err
	}
	for index, existing := range existingDescriptors {
		if err := appendDescriptorHistoryTx(ctx, tx, existing, previousSnapshots[index], history.ChangeDeleted, true); err != nil {
			return index, err
		}
	}
	return -1, nil
}

// ListAssetAdministrationShellDescriptors lists AAS descriptors with optional
// pagination and asset filtering, returning a next-page cursor when present.
func (p *PostgreSQLAASRegistryDatabase) ListAssetAdministrationShellDescriptors(
	ctx context.Context,
	limit int32,
	cursor string,
	assetKind model.AssetKind,
	assetType string,
	createdFrom time.Time,
	updatedFrom time.Time,
) ([]model.AssetAdministrationShellDescriptor, string, error) {
	var result []model.AssetAdministrationShellDescriptor
	var nextCursor string
	err := common.ExecuteInReadTransaction(ctx, p.readDB(ctx), "AASREG-LISTAASDESC-STARTTX", "AASREG-LISTAASDESC-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, nextCursor, txErr = descriptors.ListAssetAdministrationShellDescriptors(ctx, tx, limit, cursor, assetKind, assetType, "", createdFrom, updatedFrom)
		return txErr
	})
	return result, nextCursor, err
}

// ListAssetAdministrationShellDescriptorIdentifiers lists the AAS identifiers
// of the visible descriptors, returning a next-page cursor when present.
func (p *PostgreSQLAASRegistryDatabase) ListAssetAdministrationShellDescriptorIdentifiers(
	ctx context.Context,
	limit int32,
	cursor string,
) ([]string, string, error) {
	return descriptors.ListAssetAdministrationShellDescriptorIdentifiers(ctx, p.readDB(ctx), limit, cursor)
}

// ListSubmodelDescriptorsForAAS lists submodel descriptors for a given AAS ID
// with optional pagination, returning a next-page cursor when present.
func (p *PostgreSQLAASRegistryDatabase) ListSubmodelDescriptorsForAAS(
	ctx context.Context,
	aasID string,
	limit int32,
	cursor string,
) ([]model.SubmodelDescriptor, string, error) {
	var result []model.SubmodelDescriptor
	var nextCursor string
	err := common.ExecuteInReadTransaction(ctx, p.readDB(ctx), "AASREG-LISTSMDESC-STARTTX", "AASREG-LISTSMDESC-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, nextCursor, txErr = descriptors.ListSubmodelDescriptorsForAAS(ctx, tx, aasID, limit, cursor)
		return txErr
	})
	return result, nextCursor, err
}

// InsertSubmodelDescriptorForAAS inserts a submodel descriptor and associates
// it with the specified AAS ID. It rejects an identifier that already exists
// under the AAS as a conflict, or as denied when access rules hide it.
func (p *PostgreSQLAASRegistryDatabase) InsertSubmodelDescriptorForAAS(
	ctx context.Context,
	aasID string,
	submodel model.SubmodelDescriptor,
) (model.SubmodelDescriptor, error) {
	var result model.SubmodelDescriptor
	err := common.ExecuteInTransaction(p.writerDB, "AASREG-INSERTSMDESCFORAAS-STARTTX", "AASREG-INSERTSMDESCFORAAS-COMMIT", func(tx *sql.Tx) error {
		if _, err := descriptors.LockAdministrationShellDescriptorForUpdateTx(ctx, tx, aasID); err != nil {
			return err
		}
		if err := createprecheck.EnsureVisibleCreate(
			ctx,
			func(checkCtx context.Context) (bool, error) {
				return descriptors.ExistsSubmodelForAAS(checkCtx, tx, aasID, submodel.Id)
			},
			func(readCtx context.Context) error {
				_, err := descriptors.GetSubmodelDescriptorForAASByID(readCtx, tx, aasID, submodel.Id)
				return err
			},
			"Submodel with given id already exists for this AAS",
			"Submodel Descriptor access not allowed",
		); err != nil {
			return err
		}
		var err error
		result, err = p.insertSubmodelDescriptorForAASTx(ctx, tx, aasID, submodel)
		return err
	})
	if err != nil {
		return model.SubmodelDescriptor{}, err
	}
	return result, nil
}

func (p *PostgreSQLAASRegistryDatabase) insertSubmodelDescriptorForAASTx(
	ctx context.Context,
	tx *sql.Tx,
	aasID string,
	submodel model.SubmodelDescriptor,
) (model.SubmodelDescriptor, error) {
	previousSnapshot, err := loadDescriptorHistorySnapshotBeforeMutationTx(ctx, tx, aasID)
	if err != nil {
		return model.SubmodelDescriptor{}, err
	}
	stored, err := descriptors.InsertSubmodelDescriptorForAASTx(ctx, tx, aasID, submodel)
	if err != nil {
		return model.SubmodelDescriptor{}, err
	}
	if err = p.appendAddedSubmodelDescriptorHistoryTx(ctx, tx, aasID, previousSnapshot, stored); err != nil {
		return model.SubmodelDescriptor{}, err
	}
	return stored, nil
}

// PutSubmodelDescriptorForAAS creates a submodel descriptor under an AAS
// descriptor or replaces the existing one. It decides under the lock of the
// AAS descriptor, so concurrent writers cannot change the outcome.
//
// Parameters:
//   - ctx: Request context carrying configuration and security data.
//   - aasID: Identifier of the AAS descriptor.
//   - submodel: Submodel descriptor to store.
//
// Returns:
//   - model.SubmodelDescriptor: Created descriptor; empty after a replacement.
//   - bool: True when the descriptor was created.
//   - error: Not found when the AAS descriptor is missing, denied when access rules reject the write, or a write error.
func (p *PostgreSQLAASRegistryDatabase) PutSubmodelDescriptorForAAS(
	ctx context.Context,
	aasID string,
	submodel model.SubmodelDescriptor,
) (model.SubmodelDescriptor, bool, error) {
	var stored model.SubmodelDescriptor
	created := false
	err := common.ExecuteInTransaction(p.writerDB, "AASREG-PUTSMDESCFORAAS-STARTTX", "AASREG-PUTSMDESCFORAAS-COMMIT", func(tx *sql.Tx) error {
		if _, err := descriptors.LockAdministrationShellDescriptorForUpdateTx(ctx, tx, aasID); err != nil {
			return err
		}
		exists, err := descriptors.ExistsSubmodelForAAS(ctx, tx, aasID, submodel.Id)
		if err != nil {
			return err
		}
		conditional.SetAddressedExistence(ctx, conditional.Ref(conditional.KindAASDescriptor, aasID), exists)
		enforceFormula, err := auth.ShouldEnforceFormula(ctx)
		if err != nil {
			return err
		}
		writeCtx := ctx
		if enforceFormula {
			writeCtx = auth.SelectPutFormulaByExistence(ctx, exists)
		}
		if exists {
			err = p.replaceSubmodelDescriptorForAASTx(writeCtx, tx, aasID, submodel)
		} else {
			created = true
			stored, err = p.insertSubmodelDescriptorForAASTx(writeCtx, tx, aasID, submodel)
		}
		if common.IsErrNotFound(err) {
			return common.NewErrDenied("Submodel Descriptor access not allowed")
		}
		return err
	})
	return stored, created, err
}

func loadEmbeddedSubmodelDescriptorForUpdateTx(
	ctx context.Context,
	tx *sql.Tx,
	aasID string,
	submodelID string,
) (model.SubmodelDescriptor, error) {
	descriptor, err := descriptors.GetSubmodelDescriptorForAASByID(ctx, tx, aasID, submodelID)
	if err != nil || descriptors.CanSkipUpdateReadback(ctx) {
		return descriptor, err
	}
	return descriptors.GetSubmodelDescriptorForAASByID(auth.ContextWithoutQueryFilter(ctx), tx, aasID, submodelID)
}

func (p *PostgreSQLAASRegistryDatabase) replaceSubmodelDescriptorForAASTx(
	ctx context.Context,
	tx *sql.Tx,
	aasID string,
	submodel model.SubmodelDescriptor,
) error {
	previousSnapshot, err := loadAuthorizedEmbeddedDescriptorEvidenceSnapshotTx(
		ctx, tx, aasID, submodel.Id, descriptors.CanSkipUpdateReadback(ctx),
	)
	if err != nil {
		return err
	}
	descriptorID, position, err := descriptors.LockSubmodelDescriptorForAASUpdateTx(ctx, tx, aasID, submodel.Id)
	if err != nil {
		return err
	}
	previous, err := loadEmbeddedSubmodelDescriptorForUpdateTx(ctx, tx, aasID, submodel.Id)
	if err != nil {
		return err
	}
	changed, err := descriptors.UpdateEmbeddedSubmodelDescriptorTx(ctx, tx, aasID, descriptorID, previous, submodel, position)
	if err != nil {
		return err
	}
	stored := previous
	if changed && (!descriptors.CanSkipUpdateReadback(ctx) || history.MutationRecordingEnabled()) {
		stored, err = descriptors.GetSubmodelDescriptorForAASByID(ctx, tx, aasID, submodel.Id)
		if err != nil {
			return err
		}
	}
	if history.MutationRecordingEnabled() {
		return p.appendReplacedSubmodelDescriptorHistoryTx(ctx, tx, aasID, previousSnapshot, stored)
	}
	return nil
}

// GetSubmodelDescriptorForAASByID returns the submodel descriptor identified
// by the submodel ID for the specified AAS ID.
func (p *PostgreSQLAASRegistryDatabase) GetSubmodelDescriptorForAASByID(
	ctx context.Context,
	aasID string,
	submodelID string,
) (model.SubmodelDescriptor, error) {
	var result model.SubmodelDescriptor
	err := common.ExecuteInReadTransaction(ctx, p.readDB(ctx), "AASREG-GETSMDESC-STARTTX", "AASREG-GETSMDESC-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, txErr = descriptors.GetSubmodelDescriptorForAASByID(ctx, tx, aasID, submodelID)
		return txErr
	})
	return result, err
}

// DeleteSubmodelDescriptorForAASByID deletes the submodel descriptor identified
// by submodel ID for the specified AAS ID.
func (p *PostgreSQLAASRegistryDatabase) DeleteSubmodelDescriptorForAASByID(
	ctx context.Context,
	aasID string,
	submodelID string,
) error {
	return common.ExecuteInTransaction(p.writerDB, "AASREG-DELSMDESCFORAAS-STARTTX", "AASREG-DELSMDESCFORAAS-COMMIT", func(tx *sql.Tx) error {
		var previousSnapshot map[string]any
		var beforeDelete func() error
		if history.ActiveConfig().EvidenceEnabled {
			if err := history.LockMutationTx(ctx, tx, history.TableDescriptor, aasID); err != nil {
				return err
			}
			beforeDelete = func() error {
				var err error
				previousSnapshot, err = loadDescriptorHistorySnapshotAfterMutationLockTx(ctx, tx, aasID)
				return err
			}
		}
		if err := descriptors.DeleteSubmodelDescriptorForAASByIDTx(ctx, tx, aasID, submodelID, beforeDelete); err != nil {
			return err
		}
		return p.appendRemovedSubmodelDescriptorHistoryTx(ctx, tx, aasID, previousSnapshot, submodelID)
	})
}

// ExistsAASByID reports whether an AAS with the given ID exists.
func (p *PostgreSQLAASRegistryDatabase) ExistsAASByID(
	ctx context.Context,
	aasID string,
) (bool, error) {
	return descriptors.ExistsAASByID(ctx, p.readDB(ctx), aasID)
}
