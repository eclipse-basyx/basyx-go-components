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

// Package persistence contains the implementation of the AssetAdministrationShellRepositoryDatabase interface using PostgreSQL as the underlying database.
package persistence

import (
	"context"
	"crypto/rsa"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/stringification"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/FriedJannik/aas-go-sdk/verification"
	"github.com/doug-martin/goqu/v9"
	persistenceutils "github.com/eclipse-basyx/basyx-go-components/internal/aasrepository/persistence/utils"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/binarycontent"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/createprecheck"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/descriptors"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/jws"
	commonmodel "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/pagination"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	"github.com/jackc/pgx/v5/pgconn"
)

// AssetAdministrationShellDatabase is the implementation of the AssetAdministrationShellRepositoryDatabase interface using PostgreSQL as the underlying database.
type AssetAdministrationShellDatabase struct {
	db               *sql.DB
	readerDB         *sql.DB
	verificationMode commonmodel.VerificationMode
	privateKey       *rsa.PrivateKey
	signingOptions   jws.SigningOptions
}

type aasDBQueryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// SetJWSPrivateKey configures the key used by signed AAS responses.
func (s *AssetAdministrationShellDatabase) SetJWSPrivateKey(privateKey *rsa.PrivateKey) {
	s.privateKey = privateKey
}

// SetJWSCertificateChain configures the optional certificate chain embedded in
// signed Asset Administration Shell responses.
//
// The provided slice must already be formatted for the JWS "x5c" protected
// header: each entry is a base64 encoded DER certificate, ordered from signer
// certificate to issuer certificates. Passing nil or an empty slice disables the
// "x5c" header while still allowing signed responses when a private key is
// configured.
//
// Parameters:
//   - certificateChain: Base64 encoded DER certificate chain for the JWS "x5c"
//     protected header.
//
// Returns:
//   - None.
func (s *AssetAdministrationShellDatabase) SetJWSCertificateChain(certificateChain []string) {
	s.signingOptions.CertificateChain = certificateChain
}

// ExecuteInReadTransaction runs fn in one read-only snapshot on the read pool
// of this backend.
func (s *AssetAdministrationShellDatabase) ExecuteInReadTransaction(ctx context.Context, startErrorCode string, commitErrorCode string, fn func(tx *sql.Tx) error) error {
	return common.ExecuteInReadTransaction(ctx, s.readDB(ctx), startErrorCode, commitErrorCode, fn)
}

// ExecuteInTransaction runs fn in a database transaction bound to this backend.
func (s *AssetAdministrationShellDatabase) ExecuteInTransaction(startErrorCode string, commitErrorCode string, fn func(tx *sql.Tx) error) error {
	return common.ExecuteInTransaction(s.db, startErrorCode, commitErrorCode, fn)
}

// NewAssetAdministrationShellDatabaseFromDB creates a new repository backend from an existing DB pool.
func NewAssetAdministrationShellDatabaseFromDB(db *sql.DB, strictVerification string) (*AssetAdministrationShellDatabase, error) {
	if db == nil {
		return nil, common.NewErrBadRequest("AASREPO-NEWFROMDB-NILDB database handle must not be nil")
	}
	return NewAssetAdministrationShellDatabaseFromPools(db, db, strictVerification)
}

// NewAssetAdministrationShellDatabaseFromPools creates a repository backend
// from caller-owned writer and reader pools.
func NewAssetAdministrationShellDatabaseFromPools(writer *sql.DB, reader *sql.DB, strictVerification string) (*AssetAdministrationShellDatabase, error) {
	if writer == nil {
		return nil, common.NewErrBadRequest("AASREPO-NEWFROMPOOLS-NILWRITER writer database handle must not be nil")
	}
	if reader == nil {
		return nil, common.NewErrBadRequest("AASREPO-NEWFROMPOOLS-NILREADER reader database handle must not be nil")
	}

	verificationMode, err := commonmodel.ParseVerificationMode(strictVerification)
	if err != nil {
		return nil, common.NewErrBadRequest("AASREPO-NEWFROMDB-INVALIDMODE " + err.Error())
	}

	return &AssetAdministrationShellDatabase{
		db:               writer,
		readerDB:         reader,
		verificationMode: verificationMode,
	}, nil
}

func (s *AssetAdministrationShellDatabase) readDB(ctx context.Context) *sql.DB {
	return common.PostgresReadPool(ctx, s.db, s.readerDB)
}

// verifyAssetAdministrationShell validates the idShort of an AAS in every
// verification mode and the whole AAS when strict verification is enabled.
func (s *AssetAdministrationShellDatabase) verifyAssetAdministrationShell(aas types.IAssetAdministrationShell, errorScope string) error {
	if err := common.ValidateOptionalIDShort(errorScope, "Asset Administration Shell in the request body", aas.IDShort()); err != nil {
		return err
	}
	errorPrefix := errorScope + "-VERIFY"
	return commonmodel.ValidateWithMode(
		s.verificationMode,
		errorPrefix,
		func(collector func(*verification.VerificationError) bool) {
			verification.VerifyAssetAdministrationShell(aas, collector)
		},
		func(message string) error {
			return common.NewErrBadRequest(errorPrefix + " " + message)
		},
	)
}

func (s *AssetAdministrationShellDatabase) verifyAssetInformationReplacement(assetInformation types.IAssetInformation) error {
	const errorPrefix = "AASREPO-PUTASSETINFORMATION-VERIFY"
	if assetInformation == nil {
		return common.NewErrBadRequest(errorPrefix + " asset information is required")
	}
	globalAssetID := assetInformation.GlobalAssetID()
	if (globalAssetID == nil || strings.TrimSpace(*globalAssetID) == "") && len(assetInformation.SpecificAssetIDs()) == 0 {
		return common.NewErrBadRequest(errorPrefix + " AASd-131 requires globalAssetId or at least one specificAssetId")
	}
	return commonmodel.ValidateWithMode(
		s.verificationMode,
		errorPrefix,
		func(collector func(*verification.VerificationError) bool) {
			verification.VerifyAssetInformation(assetInformation, collector)
		},
		func(message string) error {
			return common.NewErrBadRequest(errorPrefix + " " + message)
		},
	)
}

// verifyReference validates a Reference when strict verification is enabled.
func (s *AssetAdministrationShellDatabase) verifyReference(reference types.IReference, errorPrefix string) error {
	return commonmodel.ValidateWithMode(
		s.verificationMode,
		errorPrefix,
		func(collector func(*verification.VerificationError) bool) {
			verification.VerifyReference(reference, collector)
		},
		func(message string) error {
			return common.NewErrBadRequest(errorPrefix + " " + message)
		},
	)
}

func aasToHistorySnapshot(aas types.IAssetAdministrationShell) (map[string]any, error) {
	jsonable, err := jsonization.ToJsonable(aas)
	if err != nil {
		return nil, common.NewInternalServerError("AASREPO-HISTORY-TOJSONABLE " + err.Error())
	}
	return jsonable, nil
}

func (s *AssetAdministrationShellDatabase) appendAASHistoryTx(ctx context.Context, tx *sql.Tx, aas types.IAssetAdministrationShell, previousSnapshot map[string]any, changeType string, deleted bool) error {
	snapshot, err := aasToHistorySnapshot(aas)
	if err != nil {
		return err
	}
	return history.AppendVersionTx(ctx, tx, history.TableAAS, aas.ID(), changeType, previousSnapshot, snapshot, deleted)
}

func (s *AssetAdministrationShellDatabase) appendAcknowledgedAASHistoryTx(ctx context.Context, tx *sql.Tx, aas types.IAssetAdministrationShell, previousSnapshot map[string]any, changeType string, deleted bool) error {
	snapshot, err := aasToHistorySnapshot(aas)
	if err != nil {
		return err
	}
	return history.AppendAcknowledgedVersionTx(ctx, tx, history.TableAAS, aas.ID(), changeType, previousSnapshot, snapshot, deleted)
}

func (s *AssetAdministrationShellDatabase) appendCurrentAASHistoryTx(ctx context.Context, tx *sql.Tx, aasIdentifier string, previousSnapshot map[string]any, changeType string) error {
	if !history.MutationRecordingEnabled() {
		return nil
	}
	aasDBID, err := persistenceutils.GetAssetAdministrationShellDatabaseID(tx, aasIdentifier)
	if err != nil {
		if err == sql.ErrNoRows {
			return common.NewErrNotFound("AASREPO-HISTORY-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		return common.NewInternalServerError("AASREPO-HISTORY-GETAASDBID " + err.Error())
	}

	stateReadCtx := auth.ContextWithoutQueryFilter(ctx)
	aas, err := s.getAssetAdministrationShellMapByDBIDInTransaction(stateReadCtx, tx, aasDBID)
	if err != nil {
		return err
	}
	return s.appendAASHistoryTx(ctx, tx, aas, previousSnapshot, changeType, false)
}

func (s *AssetAdministrationShellDatabase) loadAASHistorySnapshotBeforeMutationTx(ctx context.Context, tx *sql.Tx, aasIdentifier string) (map[string]any, error) {
	if err := history.LockMutationTx(ctx, tx, history.TableAAS, aasIdentifier); err != nil {
		return nil, err
	}
	if !history.LiveSnapshotRequired() {
		return nil, nil
	}
	aasDBID, err := persistenceutils.GetAssetAdministrationShellDatabaseID(tx, aasIdentifier)
	if err != nil {
		if err == sql.ErrNoRows {
			return nil, common.NewErrNotFound("AASREPO-HISTORY-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		return nil, common.NewInternalServerError("AASREPO-HISTORY-GETAASDBID " + err.Error())
	}
	return s.loadAASHistorySnapshotByDBIDBeforeMutationTx(ctx, tx, aasDBID)
}

func (s *AssetAdministrationShellDatabase) loadAASHistorySnapshotByDBIDBeforeMutationTx(ctx context.Context, tx *sql.Tx, aasDBID int64) (map[string]any, error) {
	if !history.LiveSnapshotRequired() {
		return nil, nil
	}
	aas, err := s.getAssetAdministrationShellMapByDBIDInTransaction(auth.ContextWithoutQueryFilter(ctx), tx, aasDBID)
	if err != nil {
		return nil, err
	}
	return aasToHistorySnapshot(aas)
}

// GetSignedAssetAdministrationShell returns a compact JWS for the requested
// Asset Administration Shell.
//
// The method loads the AAS through the normal repository read path, so
// visibility and ABAC rules from ctx are preserved. The model is converted to
// its JSON representation, canonicalized for stable payload bytes, and signed
// with RS256. The compact JWS contains the BaSyx/IDTA protected headers
// generated by the common JWS signer, including "typ", "sigT", "sid", and
// optionally "x5c" when SetJWSCertificateChain was configured.
//
// Parameters:
//   - ctx: Request context carrying configuration, security, and ABAC data.
//   - aasID: Identifier of the Asset Administration Shell to fetch and sign.
//
// Returns:
//   - string: Compact serialized JWS containing the canonical AAS JSON payload.
//   - error: Error when signing is not configured, the AAS cannot be loaded,
//     JSON conversion or canonicalization fails, or JWS signing fails.
func (s *AssetAdministrationShellDatabase) GetSignedAssetAdministrationShell(ctx context.Context, aasID string) (string, error) {
	if s.privateKey == nil {
		return "", errors.New("JWS signing not configured: private key not loaded")
	}
	aas, err := s.GetAssetAdministrationShellByID(ctx, aasID)
	if err != nil {
		return "", err
	}
	jsonAAS, err := jsonization.ToJsonable(aas)
	if err != nil {
		return "", err
	}
	payload, err := common.CanonicalJSON(jsonAAS)
	if err != nil {
		return "", err
	}
	return jws.SignPayloadWithOptions(s.privateKey, payload, s.signingOptions)
}

// GetAssetAdministrationShellByIDAndDate returns the AAS version valid at the requested instant.
// Snapshots cannot be filtered by ABAC formulas or fragment filters, so the
// version is hidden from callers whose access those filters restrict.
func (s *AssetAdministrationShellDatabase) GetAssetAdministrationShellByIDAndDate(ctx context.Context, aasIdentifier string, at time.Time) (types.IAssetAdministrationShell, error) {
	if auth.HistoricalReadRequiresBackendFilter(ctx) {
		return nil, common.NewErrNotFound("AASREPO-HISTORY-FILTERED AAS version is not visible with the active ABAC filter")
	}
	snapshot, err := history.SnapshotByDate(ctx, s.readDB(ctx), history.TableAAS, aasIdentifier, at)
	if err != nil {
		return nil, err
	}
	aas, err := jsonization.AssetAdministrationShellFromJsonable(snapshot)
	if err != nil {
		return nil, common.NewInternalServerError("AASREPO-HISTORY-FROMJSON " + err.Error())
	}
	return aas, nil
}

func buildAASCollector(ctx context.Context) (*grammar.ResolvedFieldPathCollector, error) {
	return grammar.NewResolvedFieldPathCollectorForAAS(grammar.AASHierarchyQueriesEnabled(ctx)), nil
}

func buildCoreAssetAdministrationShellSelectExpressions(
	ctx context.Context,
	collector *grammar.ResolvedFieldPathCollector,
	includeDatabaseID bool,
) ([]interface{}, error) {
	columns := make([]auth.FilterColumnSpec, 0, len(unmaskedCoreAssetAdministrationShellSelectExpressions(includeDatabaseID)))
	if includeDatabaseID {
		columns = append(columns, auth.Column(goqu.I("aas.id")))
	}
	columns = append(columns,
		auth.Column(goqu.I("aas.aas_id")),
		auth.MaskedColumn(goqu.I("aas.id_short"), "$aas#idShort"),
		auth.Column(goqu.I("aas.category")),
		auth.Column(goqu.I("ap.displayname_payload")),
		auth.Column(goqu.I("ap.description_payload")),
		auth.Column(goqu.I("ap.administrative_information_payload")),
		auth.Column(goqu.I("ap.embedded_data_specification_payload")),
		auth.Column(goqu.I("ap.extensions_payload")),
		auth.Column(goqu.I("ap.derived_from_payload")),
		auth.Column(goqu.I("asset_information.asset_kind")),
		auth.MaskedColumn(goqu.I("asset_information.global_asset_id"), "$aas#assetInformation.globalAssetId"),
		auth.MaskedColumn(goqu.I("asset_information.asset_type"), "$aas#assetInformation.assetType"),
		auth.Column(goqu.I("tfe.value")),
		auth.Column(goqu.I("tfe.content_type")),
	)

	expressions, err := auth.GetColumnSelectStatement(ctx, columns, collector)
	if err != nil {
		return nil, err
	}

	selectExpressions := make([]interface{}, 0, len(expressions))
	for _, expression := range expressions {
		selectExpressions = append(selectExpressions, expression)
	}
	return selectExpressions, nil
}

func shouldEnforceFormula(ctx context.Context, step string) (bool, error) {
	shouldEnforce, err := auth.ShouldEnforceFormula(ctx)
	if err != nil {
		return false, common.NewInternalServerError(step + " " + err.Error())
	}
	return shouldEnforce, nil
}

func (s *AssetAdministrationShellDatabase) addAASAuthorizationFormula(
	ctx context.Context,
	selectDS *goqu.SelectDataset,
	operation string,
) (*goqu.SelectDataset, error) {
	collector, err := buildAASCollector(ctx)
	if err != nil {
		return nil, err
	}
	shouldEnforce, err := shouldEnforceFormula(ctx, operation+"-SHOULDENFORCE")
	if err != nil {
		return nil, err
	}
	if !shouldEnforce {
		return selectDS, nil
	}
	selectDS, err = auth.AddFormulaQueryFromContext(ctx, selectDS, collector)
	if err != nil {
		return nil, common.NewInternalServerError(operation + "-ABACFORMULA " + err.Error())
	}
	return selectDS, nil
}

func (s *AssetAdministrationShellDatabase) checkAASVisibilityInTx(ctx context.Context, tx *sql.Tx, aasIdentifier string) (bool, bool, error) {
	_, err := persistenceutils.GetAssetAdministrationShellDatabaseID(tx, aasIdentifier)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, false, nil
		}
		return false, false, common.NewInternalServerError("AASREPO-ABACCHKAAS-GETAASDBID " + err.Error())
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "AASREPO-ABACCHKAAS-SHOULDENFORCE")
	if enforceErr != nil {
		return false, false, enforceErr
	}
	if !shouldEnforce {
		return true, true, nil
	}

	visible, err := aasMatchesWriteFormula(ctx, tx, aasIdentifier)
	return true, visible, err
}

func aasMatchesWriteFormula(ctx context.Context, tx *sql.Tx, aasIdentifier string) (bool, error) {
	dialect := goqu.Dialect("postgres")
	ds := buildGetAssetAdministrationShellDBIDByIdentifierDataset(&dialect, aasIdentifier)

	collector, collectorErr := buildAASCollector(ctx)
	if collectorErr != nil {
		return false, collectorErr
	}

	ds, addFormulaErr := auth.AddFormulaQueryFromContext(ctx, ds, collector)
	if addFormulaErr != nil {
		return false, common.NewInternalServerError("AASREPO-ABACCHKAAS-ADDFORMULA " + addFormulaErr.Error())
	}

	sqlQuery, args, toSQLErr := ds.Prepared(true).ToSQL()
	if toSQLErr != nil {
		return false, common.NewInternalServerError("AASREPO-ABACCHKAAS-BUILDSQL " + toSQLErr.Error())
	}

	var aasDBID int64
	scanErr := tx.QueryRowContext(ctx, sqlQuery, args...).Scan(&aasDBID)
	if scanErr == nil {
		return true, nil
	}
	if errors.Is(scanErr, sql.ErrNoRows) {
		return false, nil
	}

	return false, common.NewInternalServerError("AASREPO-ABACCHKAAS-EXECSQL " + scanErr.Error())
}

const (
	aasDeleteDenied       = "AASREPO-DELAAS-ABACDENIED deleting this AAS is not allowed"
	aasCreateDenied       = "AASREPO-NEWAAS-ABACDENIED Shell creation is not permitted"
	referenceCreateDenied = "AASREPO-NEWSMREFINAAS-ABACDENIED Submodel reference creation is not permitted"
)

func (s *AssetAdministrationShellDatabase) ensureVisibleAASCreateDoesNotExist(ctx context.Context, tx *sql.Tx, aasIdentifier string) error {
	if createprecheck.CanSkipExistenceCheck(ctx) {
		return nil
	}
	return createprecheck.EnsureVisibleCreate(
		ctx,
		func(context.Context) (bool, error) {
			_, err := persistenceutils.GetAssetAdministrationShellDatabaseID(tx, aasIdentifier)
			if err == nil {
				return true, nil
			}
			if errors.Is(err, sql.ErrNoRows) {
				return false, nil
			}
			return false, common.NewInternalServerError("AASREPO-NEWAAS-CHKDUP-GETAASDBID " + err.Error())
		},
		func(readCtx context.Context) error {
			exists, visible, err := s.checkAASVisibilityInTx(readCtx, tx, aasIdentifier)
			if err != nil {
				return err
			}
			if !exists {
				return common.NewErrNotFound("AASREPO-NEWAAS-CHKDUP-NOTFOUND existing AAS not found")
			}
			if !visible {
				return common.NewErrDenied(aasCreateDenied)
			}
			return nil
		},
		"AASREPO-NEWAAS-CONFLICT AAS with given id already exists",
		aasCreateDenied,
	)
}

type shellCreateLocksKey struct{}

type shellCreateLocks struct {
	tx  *sql.Tx
	ids map[string]struct{}
}

// LockShellCreateIdentifiersTx locks the identifiers of an import before its
// history, descriptor and content locks. The returned context lets Shell writes
// in the same transaction reuse those locks.
func LockShellCreateIdentifiersTx(ctx context.Context, tx *sql.Tx, identifiers []string) (context.Context, error) {
	if len(identifiers) == 0 {
		return ctx, nil
	}
	if err := acquireShellCreateLocks(ctx, tx, identifiers...); err != nil {
		return nil, err
	}
	locks := shellCreateLocks{tx: tx, ids: make(map[string]struct{}, len(identifiers))}
	for _, id := range identifiers {
		locks.ids[id] = struct{}{}
	}
	return context.WithValue(ctx, shellCreateLocksKey{}, locks), nil
}

func acquireShellCreateLocks(ctx context.Context, tx *sql.Tx, identifiers ...string) error {
	if tx == nil {
		return common.NewInternalServerError("AASREPO-LOCKCREATE-NILTX transaction must not be nil")
	}
	query, args, err := common.PostgreSQLIdentifierLocks("aas_create", identifiers...).Prepared(true).ToSQL()
	if err != nil {
		return common.NewInternalServerError("AASREPO-LOCKCREATE-BUILDSQL " + err.Error())
	}
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return common.NewInternalServerError("AASREPO-LOCKCREATE-EXECSQL " + err.Error())
	}
	return nil
}

func lockAASForCreateOrPut(ctx context.Context, tx *sql.Tx, id string) error {
	locks, _ := ctx.Value(shellCreateLocksKey{}).(shellCreateLocks)
	if _, held := locks.ids[id]; !held || locks.tx != tx {
		if err := acquireShellCreateLocks(ctx, tx, id); err != nil {
			return err
		}
	}
	return history.LockMutationTx(ctx, tx, history.TableAAS, id)
}

// CreateAssetAdministrationShell persists a new AAS and performs an ABAC re-check before commit when enabled.
func (s *AssetAdministrationShellDatabase) CreateAssetAdministrationShell(ctx context.Context, aas types.IAssetAdministrationShell) error {
	return common.ExecuteInTransaction(
		s.db,
		"AASREPO-NEWAAS-STARTTX",
		"AASREPO-NEWAAS-CREATE-COMMIT",
		func(tx *sql.Tx) error {
			return s.CreateAssetAdministrationShellInTransaction(ctx, tx, aas)
		},
	)
}

// CreateAssetAdministrationShellInTransaction persists a new AAS within an existing transaction.
func (s *AssetAdministrationShellDatabase) CreateAssetAdministrationShellInTransaction(ctx context.Context, tx *sql.Tx, aas types.IAssetAdministrationShell) error {
	if tx == nil {
		return common.NewInternalServerError("AASREPO-NEWAAS-NILTX transaction must not be nil")
	}

	if err := s.verifyAssetAdministrationShell(aas, "AASREPO-NEWAAS"); err != nil {
		return err
	}
	if err := lockAASForCreateOrPut(ctx, tx, aas.ID()); err != nil {
		return err
	}

	if err := s.ensureVisibleAASCreateDoesNotExist(ctx, tx, aas.ID()); err != nil {
		return err
	}

	if err := s.createAssetAdministrationShellInTransaction(ctx, tx, aas); err != nil {
		return err
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "AASREPO-NEWAAS-SHOULDENFORCE")
	if enforceErr != nil {
		return enforceErr
	}
	if shouldEnforce {
		exists, visible, visErr := s.checkAASVisibilityInTx(ctx, tx, aas.ID())
		if visErr != nil {
			return visErr
		}
		if !exists {
			return common.NewInternalServerError("AASREPO-NEWAAS-ABACCHECKMISSING created AAS not found before commit")
		}
		if !visible {
			return common.NewErrDenied(aasCreateDenied)
		}
	}

	if err := touchAAS(ctx, tx, aas.ID(), conditional.OpCreate); err != nil {
		return err
	}
	return s.appendCurrentAASHistoryTx(ctx, tx, aas.ID(), nil, history.ChangeCreated)
}

// createAssetAdministrationShellInTransaction creates an AAS and all dependent records within an existing transaction.
func (s *AssetAdministrationShellDatabase) createAssetAdministrationShellInTransaction(ctx context.Context, tx *sql.Tx, aas types.IAssetAdministrationShell) error {
	dialect := goqu.Dialect("postgres")
	if err := validateAASCreateSubmodelReferences(aas.Submodels()); err != nil {
		return err
	}
	auth.FillReBACCreator(ctx, aas)

	batch := &common.PostgreSQLBatch{}
	if err := appendAASCreateRoot(batch, dialect, aas); err != nil {
		return err
	}
	aasDBID := common.PostgreSQLCurrentSequenceValue("aas", "id")

	jsonizedPayload, err := jsonizeAssetAdministrationShellPayload(aas)
	if err != nil {
		return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-JSON " + err.Error())
	}
	if err = batch.AppendDataset(dialect.Insert("aas_payload").Rows(goqu.Record{
		"aas_id":                              aasDBID,
		"administrative_information_payload":  jsonizedPayload.administrativeInformation,
		"derived_from_payload":                jsonizedPayload.derivedFrom,
		"description_payload":                 jsonizedPayload.description,
		"displayname_payload":                 jsonizedPayload.displayName,
		"embedded_data_specification_payload": jsonizedPayload.embeddedDataSpecification,
		"extensions_payload":                  jsonizedPayload.extensions,
	})); err != nil {
		return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-BUILDPAYLOADSQL " + err.Error())
	}
	assetInformation := aas.AssetInformation()
	if err = batch.AppendDataset(dialect.Insert("asset_information").Rows(goqu.Record{
		"asset_information_id": aasDBID,
		"asset_kind":           assetInformation.AssetKind(),
		"asset_type":           assetInformation.AssetType(),
		"global_asset_id":      assetInformation.GlobalAssetID(),
	})); err != nil {
		return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-BUILDASSETINFORMATIONSQL " + err.Error())
	}
	if err = appendAASCreateThumbnail(batch, dialect, aasDBID, assetInformation); err != nil {
		return err
	}
	if err = batch.AppendAssetInformationSpecificAssetIDs(aasDBID, assetInformation.SpecificAssetIDs()); err != nil {
		return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-CREATESPECIFICASSETIDS " + err.Error())
	}
	if err = appendAASCreateSubmodelReferences(batch, dialect, aasDBID, aas.Submodels()); err != nil {
		return err
	}
	if err = common.ExecutePostgreSQLBatchInTransaction(ctx, tx, batch.Statements()); err != nil {
		if mappedErr := mapCreateAASInsertError(err); mappedErr != nil {
			return mappedErr
		}
		return fmt.Errorf("%s %w", common.NewInternalServerError("AASREPO-NEWAAS-CREATE-EXECBATCH"), err)
	}
	if err = auth.RecordReBACResourceCreated(ctx, tx, auth.SemanticResourceAAS, aas.ID()); err != nil {
		return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-REBACOWNER " + err.Error())
	}
	return nil
}

func appendAASCreateRoot(batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, aas types.IAssetAdministrationShell) error {
	if err := batch.AppendDataset(dialect.Insert("aas").Rows(goqu.Record{
		"aas_id":   aas.ID(),
		"category": aas.Category(),
		"id_short": aas.IDShort(),
	})); err != nil {
		return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-BUILDINSERTSQL " + err.Error())
	}
	return nil
}

func validateAASCreateSubmodelReferences(references []types.IReference) error {
	for _, reference := range references {
		if reference == nil || len(reference.Keys()) == 0 {
			return common.NewErrBadRequest("AASREPO-NEWAAS-CREATE-SUBMODELREFNOKEYS reference must contain at least one key")
		}
	}
	return nil
}

func appendAASCreateThumbnail(batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, aasDBID any, assetInformation types.IAssetInformation) error {
	thumbnail, thumbnailPath := defaultThumbnailWithPath(assetInformation)
	if thumbnail == nil {
		return nil
	}
	if err := batch.AppendDataset(dialect.Insert("thumbnail_file_element").Rows(goqu.Record{
		"content_type": thumbnail.ContentType(),
		"file_name":    nil,
		"id":           aasDBID,
		"value":        thumbnailPath,
	})); err != nil {
		return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-BUILDTHUMBNAILSQL " + err.Error())
	}
	return nil
}

func appendAASCreateSubmodelReferences(batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, aasDBID any, references []types.IReference) error {
	for position, reference := range references {
		if err := batch.AppendDataset(dialect.Insert("aas_submodel_reference").Rows(goqu.Record{
			"aas_id":   aasDBID,
			"position": position,
			"type":     int(reference.Type()),
		})); err != nil {
			return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-BUILDSUBMODELREFSQL " + err.Error())
		}
		referenceID := common.PostgreSQLCurrentSequenceValue("aas_submodel_reference", "id")
		keyRows := make([]goqu.Record, 0, len(reference.Keys()))
		for keyPosition, key := range reference.Keys() {
			keyRows = append(keyRows, goqu.Record{
				"position":     keyPosition,
				"reference_id": referenceID,
				"type":         int(key.Type()),
				"value":        key.Value(),
			})
		}
		if err := batch.AppendDataset(dialect.Insert("aas_submodel_reference_key").Rows(keyRows)); err != nil {
			return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-BUILDSUBMODELREFKEYSSQL " + err.Error())
		}
		jsonable, err := jsonization.ToJsonable(reference)
		if err != nil {
			return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-BUILDSUBMODELREFPAYLOAD " + err.Error())
		}
		payload, err := json.Marshal(jsonable)
		if err != nil {
			return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-MARSHALSUBMODELREFPAYLOAD " + err.Error())
		}
		if err = batch.AppendDataset(dialect.Insert("aas_submodel_reference_payload").Rows(goqu.Record{
			"parent_reference_payload": goqu.L("?::jsonb", string(payload)),
			"reference_id":             referenceID,
		})); err != nil {
			return common.NewInternalServerError("AASREPO-NEWAAS-CREATE-BUILDSUBMODELREFPAYLOADSSQL " + err.Error())
		}
	}
	return nil
}

// mapCreateAASInsertError maps root AAS uniqueness violations to domain-specific conflict errors.
func mapCreateAASInsertError(err error) error {
	var postgresErr *pgconn.PgError
	if errors.As(err, &postgresErr) && postgresErr.Code == "23505" && postgresErr.ConstraintName == "aas_aas_id_key" {
		return common.NewErrConflict("AASREPO-NEWAAS-CONFLICT AAS with given id already exists")
	}

	return nil
}

// CreateSubmodelReferenceInAssetAdministrationShell adds a submodel reference with ABAC checks.
func (s *AssetAdministrationShellDatabase) CreateSubmodelReferenceInAssetAdministrationShell(ctx context.Context, aasIdentifier string, submodelRef types.IReference) error {
	return s.createSubmodelReferenceInAssetAdministrationShellWithTransaction(ctx, nil, aasIdentifier, submodelRef)
}

// CreateSubmodelReferenceInAssetAdministrationShellInTransaction adds a submodel reference within an existing transaction.
func (s *AssetAdministrationShellDatabase) CreateSubmodelReferenceInAssetAdministrationShellInTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelRef types.IReference) error {
	if tx == nil {
		return common.NewInternalServerError("AASREPO-NEWSMREFINAAS-NILTX transaction must not be nil")
	}

	return s.createSubmodelReferenceInAssetAdministrationShellWithTransaction(ctx, tx, aasIdentifier, submodelRef)
}

func (s *AssetAdministrationShellDatabase) createSubmodelReferenceInAssetAdministrationShellWithTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelRef types.IReference) (err error) {
	if err := s.verifyReference(submodelRef, "AASREPO-NEWSMREFINAAS-VERIFY"); err != nil {
		return err
	}

	if tx == nil {
		return s.ExecuteInTransaction(
			"AASREPO-NEWSMREFINAAS-STARTTX",
			"AASREPO-NEWSMREFINAAS-COMMIT",
			func(tx *sql.Tx) error {
				return s.createSubmodelReferenceInAssetAdministrationShellWithinTransaction(ctx, tx, aasIdentifier, submodelRef)
			},
		)
	}

	return s.createSubmodelReferenceInAssetAdministrationShellWithinTransaction(ctx, tx, aasIdentifier, submodelRef)
}

func (s *AssetAdministrationShellDatabase) createSubmodelReferenceInAssetAdministrationShellWithinTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelRef types.IReference) error {
	if tx == nil {
		return common.NewInternalServerError("AASREPO-NEWSMREFINAAS-NILTX transaction must not be nil")
	}
	// A PUT through the Shell locks the Submodel ID next, so it has to start with the same lock as uploads.
	if err := lockAASForCreateOrPut(ctx, tx, aasIdentifier); err != nil {
		return err
	}
	aasDBID, err := lockExistingAASRow(ctx, tx, aasIdentifier, "AASREPO-NEWSMREFINAAS")
	if err != nil {
		return err
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "AASREPO-NEWSMREFINAAS-SHOULDENFORCE")
	if enforceErr != nil {
		return enforceErr
	}
	keys := submodelRef.Keys()
	if len(keys) > 0 && keys[0].Value() != "" {
		if err := s.ensureVisibleSubmodelReferenceCreateDoesNotExist(
			ctx,
			tx,
			aasDBID,
			aasIdentifier,
			keys[0].Value(),
		); err != nil {
			return err
		}
	}
	previousSnapshot, err := s.loadAASHistorySnapshotByDBIDBeforeMutationTx(ctx, tx, aasDBID)
	if err != nil {
		return err
	}
	if err = appendSubmodelReferenceInAssetAdministrationShellTx(ctx, tx, aasDBID, submodelRef); err != nil {
		return err
	}
	if err = s.ensureWrittenAASVisibleTx(ctx, tx, aasIdentifier, shouldEnforce); err != nil {
		return err
	}
	if err = touchAAS(ctx, tx, aasIdentifier, conditional.OpUpdate); err != nil {
		return err
	}
	return s.appendAddedSubmodelReferenceHistoryTx(ctx, tx, aasIdentifier, previousSnapshot, submodelRef)
}

// ensureWrittenAASVisibleTx checks before commit that an AAS written under
// ABAC constraints is still accessible to the caller.
func (s *AssetAdministrationShellDatabase) ensureWrittenAASVisibleTx(ctx context.Context, tx *sql.Tx, aasIdentifier string, shouldEnforce bool) error {
	if !shouldEnforce {
		return nil
	}
	exists, visible, err := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
	if err != nil {
		return err
	}
	if !exists {
		return common.NewInternalServerError("AASREPO-NEWSMREFINAAS-ABACCHECKMISSING AAS not found before commit")
	}
	if !visible {
		return common.NewErrDenied(referenceCreateDenied)
	}
	return nil
}

func (s *AssetAdministrationShellDatabase) ensureVisibleSubmodelReferenceCreateDoesNotExist(
	ctx context.Context,
	tx *sql.Tx,
	aasDBID int64,
	aasIdentifier string,
	submodelIdentifier string,
) error {
	exists, err := submodelReferenceExistsInAssetAdministrationShellInTransaction(
		tx,
		aasDBID,
		submodelIdentifier,
		"AASREPO-NEWSMREFINAAS",
	)
	if err != nil {
		return err
	}

	conflictMessage := "AASREPO-NEWSMREFINAAS-CONFLICT Submodel reference to Submodel with ID '" + submodelIdentifier + "' already exists in Asset Administration Shell with ID '" + aasIdentifier + "'"
	return createprecheck.EnsureVisibleDuplicate(
		ctx,
		exists,
		func(readCtx context.Context) error {
			exists, visible, visibilityErr := s.checkAASVisibilityInTx(readCtx, tx, aasIdentifier)
			if visibilityErr != nil {
				return visibilityErr
			}
			if !exists {
				return common.NewErrNotFound("AASREPO-NEWSMREFINAAS-CHKDUP-NOTFOUND existing AAS not found")
			}
			if !visible {
				return common.NewErrDenied(referenceCreateDenied)
			}
			return nil
		},
		conflictMessage,
		referenceCreateDenied,
	)
}

func appendSubmodelReferenceInAssetAdministrationShellTx(ctx context.Context, tx *sql.Tx, aasDBID int64, submodelRef types.IReference) error {
	dialect := goqu.Dialect("postgres")
	nextPosition, err := getNextSubmodelReferencePositionTx(ctx, tx, &dialect, aasDBID)
	if err != nil {
		return err
	}

	query, args, err := buildAssetAdministrationShellSubmodelReferenceQuery(&dialect, aasDBID, nextPosition, submodelRef)
	if err != nil {
		return common.NewInternalServerError("AASREPO-NEWSMREFINAAS-BUILDREFERENCE " + err.Error())
	}
	var referenceDBID int64
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&referenceDBID); err != nil {
		return common.NewInternalServerError("AASREPO-NEWSMREFINAAS-EXECREFERENCE " + err.Error())
	}

	query, args, err = buildAssetAdministrationShellSubmodelReferenceKeysQuery(&dialect, referenceDBID, submodelRef)
	if err != nil {
		return common.NewInternalServerError("AASREPO-NEWSMREFINAAS-BUILDKEYS " + err.Error())
	}
	if _, err = tx.ExecContext(ctx, query, args...); err != nil {
		return common.NewInternalServerError("AASREPO-NEWSMREFINAAS-EXECKEYS " + err.Error())
	}

	query, args, err = buildAssetAdministrationShellSubmodelReferencePayloadQuery(&dialect, referenceDBID, submodelRef)
	if err != nil {
		return common.NewInternalServerError("AASREPO-NEWSMREFINAAS-BUILDPAYLOAD " + err.Error())
	}
	if _, err = tx.ExecContext(ctx, query, args...); err != nil {
		return common.NewInternalServerError("AASREPO-NEWSMREFINAAS-EXECPAYLOAD " + err.Error())
	}
	return nil
}

func getNextSubmodelReferencePositionTx(ctx context.Context, tx *sql.Tx, dialect *goqu.DialectWrapper, aasDBID int64) (int, error) {
	query, args, err := buildGetNextAssetAdministrationShellSubmodelReferencePositionQuery(dialect, aasDBID)
	if err != nil {
		return 0, common.NewInternalServerError("AASREPO-NEWSMREFINAAS-BUILDNEXTPOSITION " + err.Error())
	}
	var nextPosition int
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&nextPosition); err != nil {
		return 0, common.NewInternalServerError("AASREPO-NEWSMREFINAAS-EXECNEXTPOSITION " + err.Error())
	}
	return nextPosition, nil
}

// CheckIfSubmodelReferenceExistsInAssetAdministrationShell checks whether a submodel reference exists in the specified AAS.
func (s *AssetAdministrationShellDatabase) CheckIfSubmodelReferenceExistsInAssetAdministrationShell(ctx context.Context, aasIdentifier string, submodelIdentifier string) error {
	return common.ExecuteInReadTransaction(
		ctx,
		s.readDB(ctx),
		"AASREPO-CHECKSMREFINAAS-STARTTX",
		"AASREPO-CHECKSMREFINAAS-COMMIT",
		func(tx *sql.Tx) error {
			return s.checkIfSubmodelReferenceExistsInAssetAdministrationShellInTransaction(tx, aasIdentifier, submodelIdentifier)
		},
	)
}

// CheckIfSubmodelReferenceExistsInAssetAdministrationShellInTransaction checks for a submodel reference within an existing transaction.
func (s *AssetAdministrationShellDatabase) CheckIfSubmodelReferenceExistsInAssetAdministrationShellInTransaction(tx *sql.Tx, aasIdentifier string, submodelIdentifier string) error {
	if tx == nil {
		return common.NewInternalServerError("AASREPO-CHECKSMREFINAAS-NILTX transaction must not be nil")
	}
	return s.checkIfSubmodelReferenceExistsInAssetAdministrationShellInTransaction(tx, aasIdentifier, submodelIdentifier)
}

// CheckSubmodelReferenceForDeletionInTransaction hides references in inaccessible AASs.
// ctx must carry the authorization of the AAS, see auth.SuperpathShellContext.
func (s *AssetAdministrationShellDatabase) CheckSubmodelReferenceForDeletionInTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier, submodelIdentifier string) error {
	if tx == nil {
		return common.NewInternalServerError("AASREPO-CHECKDELSMREF-NILTX transaction must not be nil")
	}
	if _, err := lockAssetAdministrationShellMutationTx(ctx, tx, aasIdentifier, "AASREPO-CHECKDELSMREF"); err != nil {
		return err
	}
	exists, visible, err := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
	if err != nil {
		return err
	}
	if !exists || !visible {
		return common.NewErrNotFound("AASREPO-CHECKDELSMREF-NOTFOUND Asset Administration Shell not found")
	}
	return s.checkIfSubmodelReferenceExistsInAssetAdministrationShellInTransaction(tx, aasIdentifier, submodelIdentifier)
}

// checkIfSubmodelReferenceExistsInAssetAdministrationShellInTransaction performs the existence check within an existing transaction.
func (s *AssetAdministrationShellDatabase) checkIfSubmodelReferenceExistsInAssetAdministrationShellInTransaction(tx *sql.Tx, aasIdentifier string, submodelIdentifier string) error {
	aasDBID, err := persistenceutils.GetAssetAdministrationShellDatabaseID(tx, aasIdentifier)
	if err != nil {
		if err == sql.ErrNoRows {
			return common.NewErrNotFound("AASREPO-CHECKSMREFINAAS-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		return common.NewInternalServerError("AASREPO-CHECKSMREFINAAS-GETAASDBID " + err.Error())
	}

	exists, err := submodelReferenceExistsInAssetAdministrationShellInTransaction(
		tx, aasDBID, submodelIdentifier, "AASREPO-CHECKSMREFINAAS",
	)
	if err != nil {
		return err
	}
	if !exists {
		return common.NewErrNotFound("AASREPO-CHECKSMREFINAAS-SMREFNOTFOUND Submodel reference to Submodel with ID '" + submodelIdentifier + "' not found in Asset Administration Shell with ID '" + aasIdentifier + "'")
	}

	return nil
}

func submodelReferenceExistsInAssetAdministrationShellInTransaction(
	tx *sql.Tx,
	aasDBID int64,
	submodelIdentifier string,
	errorPrefix string,
) (bool, error) {
	dialect := goqu.Dialect("postgres")
	sqlQuery, args, err := buildCheckAssetAdministrationShellSubmodelReferenceExistsQuery(&dialect, aasDBID, submodelIdentifier)
	if err != nil {
		return false, common.NewInternalServerError(errorPrefix + "-BUILDEXISTSSQL " + err.Error())
	}

	var submodelReferenceExists int
	if err = tx.QueryRow(sqlQuery, args...).Scan(&submodelReferenceExists); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, common.NewInternalServerError(errorPrefix + "-EXECEXISTSSQL " + err.Error())
	}
	return true, nil
}

// GetAssetAdministrationShells returns a paginated list of AAS objects and the next cursor.
func (s *AssetAdministrationShellDatabase) GetAssetAdministrationShells(ctx context.Context, limit int32, cursor string, idShort string, specificAssetIDs []types.ISpecificAssetID, createdFrom, updatedFrom *common.PreciseDateTime) ([]types.IAssetAdministrationShell, string, error) {
	readDB := s.readDB(ctx)
	if common.SupportsPostgreSQLBatch(readDB) {
		return s.getAssetAdministrationShellsPostgreSQLCombined(
			ctx,
			readDB,
			limit,
			cursor,
			idShort,
			specificAssetIDs,
			createdFrom,
			updatedFrom,
		)
	}
	var result []types.IAssetAdministrationShell
	var nextCursor string
	err := common.ExecuteInReadTransaction(ctx, readDB, "AASREPO-GETAASLIST-STARTTX", "AASREPO-GETAASLIST-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, nextCursor, txErr = s.getAssetAdministrationShellsInTransaction(ctx, tx, limit, cursor, idShort, specificAssetIDs, createdFrom, updatedFrom)
		return txErr
	})
	return result, nextCursor, err
}

func (s *AssetAdministrationShellDatabase) getAssetAdministrationShellsInTransaction(ctx context.Context, tx *sql.Tx, limit int32, cursor string, idShort string, specificAssetIDs []types.ISpecificAssetID, createdFrom, updatedFrom *common.PreciseDateTime) ([]types.IAssetAdministrationShell, string, error) {
	dialect := goqu.Dialect("postgres")

	if limit < 0 {
		return nil, "", common.NewErrBadRequest("AASREPO-GETAASLIST-BADLIMIT Limit " + strconv.FormatInt(int64(limit), 10) + " too small")
	}
	selectDS, err := buildGetAssetAdministrationShellsDataset(ctx, &dialect, limit, cursor, idShort, specificAssetIDs, createdFrom, updatedFrom)
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASLIST-BUILDSQL " + err.Error())
	}

	collector, collectorErr := buildAASCollector(ctx)
	if collectorErr != nil {
		return nil, "", collectorErr
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "AASREPO-GETAASLIST-SHOULDENFORCE")
	if enforceErr != nil {
		return nil, "", enforceErr
	}
	if shouldEnforce {
		selectDS, err = auth.AddFormulaQueryFromContext(ctx, selectDS, collector)
		if err != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETAASLIST-ABACFORMULA " + err.Error())
		}
	}
	sqlQuery, args, toSQLErr := selectDS.Prepared(true).ToSQL()
	if toSQLErr != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASLIST-BUILDSQL " + toSQLErr.Error())
	}

	rows, err := tx.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASLIST-EXECSQL " + err.Error())
	}
	defer func() {
		_ = rows.Close()
	}()

	aasIDs := make([]int64, 0, pagination.BufferCapacity(int(limit)+1))
	for rows.Next() {
		var aasID int64
		if scanErr := rows.Scan(&aasID); scanErr != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETAASLIST-SCANROW " + scanErr.Error())
		}
		aasIDs = append(aasIDs, aasID)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASLIST-ITERROWS " + rowsErr.Error())
	}

	nextCursor := ""
	if limit > 0 && len(aasIDs) > int(limit) {
		nextID := aasIDs[len(aasIDs)-1]
		aasIDs = aasIDs[:len(aasIDs)-1]

		cursorSQL, cursorArgs, cursorBuildErr := buildGetAssetAdministrationShellCursorByDBIDQuery(&dialect, nextID)
		if cursorBuildErr != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETAASLIST-BUILDCURSORSQL " + cursorBuildErr.Error())
		}
		if queryErr := tx.QueryRow(cursorSQL, cursorArgs...).Scan(&nextCursor); queryErr != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETAASLIST-GETCURSOR " + queryErr.Error())
		}
	}

	result := make([]types.IAssetAdministrationShell, 0, len(aasIDs))
	if len(aasIDs) > 0 {
		result, err = s.getAssetAdministrationShellMapsByDBIDs(ctx, tx, aasIDs)
		if err != nil {
			return nil, "", err
		}
	}

	return result, nextCursor, nil
}

// GetAssetAdministrationShellIDsByAssetAndSubmodelSemanticIDs returns AAS identifiers whose global asset ID and a referenced Submodel semantic ID match.
func (s *AssetAdministrationShellDatabase) GetAssetAdministrationShellIDsByAssetAndSubmodelSemanticIDs(
	ctx context.Context,
	globalAssetIDs []string,
	submodelSemanticIDs []string,
	limit int32,
	cursor string,
) ([]string, string, error) {
	readDB := s.readDB(ctx)
	if limit < 0 {
		return nil, "", common.NewErrBadRequest("AASREPO-GETAASIDSBYASSETANDSMSEM-BADLIMIT Limit " + strconv.FormatInt(int64(limit), 10) + " too small")
	}
	if len(globalAssetIDs) == 0 || len(submodelSemanticIDs) == 0 {
		return []string{}, "", nil
	}

	dialect := goqu.Dialect("postgres")
	selectDS, err := buildGetAssetAdministrationShellIDsByAssetAndSubmodelSemanticIDsDataset(
		&dialect,
		globalAssetIDs,
		submodelSemanticIDs,
		limit,
		cursor,
	)
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASIDSBYASSETANDSMSEM-BUILDSQL " + err.Error())
	}

	collector, err := buildAASCollector(ctx)
	if err != nil {
		return nil, "", err
	}
	shouldEnforce, err := shouldEnforceFormula(ctx, "AASREPO-GETAASIDSBYASSETANDSMSEM-SHOULDENFORCE")
	if err != nil {
		return nil, "", err
	}
	if shouldEnforce {
		selectDS, err = auth.AddFormulaQueryFromContext(ctx, selectDS, collector)
		if err != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETAASIDSBYASSETANDSMSEM-ABACFORMULA " + err.Error())
		}
	}

	query, args, err := selectDS.Prepared(true).ToSQL()
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASIDSBYASSETANDSMSEM-BUILDSQL " + err.Error())
	}
	rows, err := readDB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASIDSBYASSETANDSMSEM-EXECSQL " + err.Error())
	}
	defer func() {
		_ = rows.Close()
	}()

	identifiers := make([]string, 0, pagination.BufferCapacity(int(limit)+1))
	for rows.Next() {
		var identifier string
		if err := rows.Scan(&identifier); err != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETAASIDSBYASSETANDSMSEM-SCANROW " + err.Error())
		}
		identifiers = append(identifiers, identifier)
	}
	if err := rows.Err(); err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASIDSBYASSETANDSMSEM-ITERROWS " + err.Error())
	}

	nextCursor := ""
	if limit > 0 && len(identifiers) > int(limit) {
		identifiers = identifiers[:limit]
		nextCursor = identifiers[len(identifiers)-1]
	}
	return identifiers, nextCursor, nil
}

// GetDPPIDsByAssetAndMetadataSemanticIDs returns DPP metadata identifiers for matching assets.
func (s *AssetAdministrationShellDatabase) GetDPPIDsByAssetAndMetadataSemanticIDs(
	ctx context.Context,
	globalAssetIDs []string,
	metadataSemanticIDs []string,
	limit int32,
	cursor string,
) ([]string, string, error) {
	if limit < 0 {
		return nil, "", common.NewErrBadRequest("AASREPO-GETDPPIDSBYASSETANDMETADATA-BADLIMIT Limit " + strconv.FormatInt(int64(limit), 10) + " too small")
	}
	if len(globalAssetIDs) == 0 || len(metadataSemanticIDs) == 0 {
		return []string{}, "", nil
	}
	dialect := goqu.Dialect("postgres")
	selectDS, err := buildGetDPPIDsByAssetAndMetadataSemanticIDsDataset(&dialect, globalAssetIDs, metadataSemanticIDs, limit, cursor)
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETDPPIDSBYASSETANDMETADATA-BUILDSQL " + err.Error())
	}
	selectDS, err = s.addDPPIDLookupAuthorization(ctx, selectDS, "AASREPO-GETDPPIDSBYASSETANDMETADATA")
	if err != nil {
		return nil, "", err
	}
	query, args, err := selectDS.Prepared(true).ToSQL()
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETDPPIDSBYASSETANDMETADATA-BUILDSQL " + err.Error())
	}
	rows, err := s.readDB(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETDPPIDSBYASSETANDMETADATA-EXECSQL " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	identifiers := make([]string, 0, pagination.BufferCapacity(int(limit)+1))
	for rows.Next() {
		var identifier string
		if err = rows.Scan(&identifier); err != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETDPPIDSBYASSETANDMETADATA-SCANROW " + err.Error())
		}
		identifiers = append(identifiers, identifier)
	}
	if err = rows.Err(); err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETDPPIDSBYASSETANDMETADATA-ITERROWS " + err.Error())
	}
	nextCursor := ""
	if limit > 0 && len(identifiers) > int(limit) {
		identifiers = identifiers[:limit]
		nextCursor = identifiers[len(identifiers)-1]
	}
	return identifiers, nextCursor, nil
}

// DPPAssetIdentifiers identifies a DPP and its owning AAS.
type DPPAssetIdentifiers struct {
	AASID string
	DPPID string
}

// GetDPPAssetIdentifiersByAssetAndMetadataSemanticIDs returns visible DPP and owner identifiers for matching assets.
func (s *AssetAdministrationShellDatabase) GetDPPAssetIdentifiersByAssetAndMetadataSemanticIDs(
	ctx context.Context,
	globalAssetIDs []string,
	metadataSemanticIDs []string,
	limit int32,
) ([]DPPAssetIdentifiers, error) {
	if limit < 0 {
		return nil, common.NewErrBadRequest("AASREPO-GETDPPASSETIDS-BADLIMIT Limit " + strconv.FormatInt(int64(limit), 10) + " too small")
	}
	if len(globalAssetIDs) == 0 || len(metadataSemanticIDs) == 0 {
		return []DPPAssetIdentifiers{}, nil
	}
	dialect := goqu.Dialect("postgres")
	selectDS, err := buildGetDPPAssetIdentifiersDataset(&dialect, globalAssetIDs, metadataSemanticIDs, limit)
	if err != nil {
		return nil, common.NewInternalServerError("AASREPO-GETDPPASSETIDS-BUILDSQL " + err.Error())
	}
	selectDS, err = s.addDPPIDLookupAuthorization(ctx, selectDS, "AASREPO-GETDPPASSETIDS")
	if err != nil {
		return nil, err
	}
	query, args, err := selectDS.Prepared(true).ToSQL()
	if err != nil {
		return nil, common.NewInternalServerError("AASREPO-GETDPPASSETIDS-BUILDSQL " + err.Error())
	}
	rows, err := s.readDB(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, common.NewInternalServerError("AASREPO-GETDPPASSETIDS-EXECSQL " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	identifiers := make([]DPPAssetIdentifiers, 0, pagination.BufferCapacity(int(limit)+1))
	for rows.Next() {
		var identifier DPPAssetIdentifiers
		if err = rows.Scan(&identifier.AASID, &identifier.DPPID); err != nil {
			return nil, common.NewInternalServerError("AASREPO-GETDPPASSETIDS-SCANROW " + err.Error())
		}
		identifiers = append(identifiers, identifier)
	}
	if err = rows.Err(); err != nil {
		return nil, common.NewInternalServerError("AASREPO-GETDPPASSETIDS-ITERROWS " + err.Error())
	}
	return identifiers, nil
}

// GetAssetAdministrationShellByID returns an AAS by identifier.
func (s *AssetAdministrationShellDatabase) GetAssetAdministrationShellByID(ctx context.Context, aasIdentifier string) (types.IAssetAdministrationShell, error) {
	var result types.IAssetAdministrationShell
	err := common.ExecuteInReadTransaction(ctx, s.readDB(ctx), "AASREPO-GETAASBYID-STARTTX", "AASREPO-GETAASBYID-COMMIT", func(tx *sql.Tx) error {
		var txErr error
		result, txErr = s.getAssetAdministrationShellByIDInTransaction(ctx, tx, aasIdentifier)
		return txErr
	})
	return result, err
}

// GetAssetAdministrationShellByIDInTransaction returns an AAS by identifier
// using an existing transaction.
func (s *AssetAdministrationShellDatabase) GetAssetAdministrationShellByIDInTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string) (types.IAssetAdministrationShell, error) {
	return s.getAssetAdministrationShellByIDInTransaction(ctx, tx, aasIdentifier)
}

func (s *AssetAdministrationShellDatabase) getAssetAdministrationShellByIDInTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string) (types.IAssetAdministrationShell, error) {
	dialect := goqu.Dialect("postgres")
	selectDS := buildGetAssetAdministrationShellDBIDByIdentifierDataset(&dialect, aasIdentifier)

	collector, collectorErr := buildAASCollector(ctx)
	if collectorErr != nil {
		return nil, collectorErr
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "AASREPO-GETAASBYID-SHOULDENFORCE")
	if enforceErr != nil {
		return nil, enforceErr
	}
	if shouldEnforce {
		var err error
		selectDS, err = auth.AddFormulaQueryFromContext(ctx, selectDS, collector)
		if err != nil {
			return nil, common.NewInternalServerError("AASREPO-GETAASBYID-ABACFORMULA " + err.Error())
		}
	}

	sqlQuery, args, toSQLErr := selectDS.Prepared(true).ToSQL()
	if toSQLErr != nil {
		return nil, common.NewInternalServerError("AASREPO-GETAASBYID-BUILDSQL " + toSQLErr.Error())
	}

	var aasDBID int64
	if queryErr := tx.QueryRowContext(ctx, sqlQuery, args...).Scan(&aasDBID); queryErr != nil {
		if queryErr == sql.ErrNoRows {
			return nil, common.NewErrNotFound("AASREPO-GETAASBYID-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		return nil, common.NewInternalServerError("AASREPO-GETAASBYID-EXECSQL " + queryErr.Error())
	}

	return s.getAssetAdministrationShellMapByDBIDInTransaction(ctx, tx, aasDBID)
}

// GetAssetAdministrationShellByIDForUpdateInTransaction locks and returns an AAS using an existing transaction.
func (s *AssetAdministrationShellDatabase) GetAssetAdministrationShellByIDForUpdateInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	aasIdentifier string,
) (types.IAssetAdministrationShell, error) {
	if tx == nil {
		return nil, common.NewInternalServerError("AASREPO-GETAASBYIDFORUPDATE-NILTX transaction must not be nil")
	}
	if _, err := lockAssetAdministrationShellMutationTx(ctx, tx, aasIdentifier, "AASREPO-GETAASBYIDFORUPDATE"); err != nil {
		return nil, err
	}
	return s.getAssetAdministrationShellByIDInTransaction(ctx, tx, aasIdentifier)
}

// PutAssetAdministrationShellByID upserts an AAS and performs ABAC write checks when enabled.
func (s *AssetAdministrationShellDatabase) PutAssetAdministrationShellByID(ctx context.Context, aasIdentifier string, aas types.IAssetAdministrationShell) (bool, error) {
	if aasIdentifier != aas.ID() {
		return false, common.NewErrBadRequest("AASREPO-PUTAAS-IDMISMATCH Asset Administration Shell ID in path and body do not match")
	}

	if err := s.verifyAssetAdministrationShell(aas, "AASREPO-PUTAAS"); err != nil {
		return false, err
	}

	result := PutAssetAdministrationShellResult{}
	err := common.ExecuteInTransaction(
		s.db,
		"AASREPO-PUTAAS-STARTTX",
		"AASREPO-PUTAAS-COMMIT",
		func(tx *sql.Tx) error {
			var txErr error
			result, txErr = s.putAssetAdministrationShellByIDInTransactionValidated(ctx, tx, aasIdentifier, aas)
			return txErr
		},
	)
	if err != nil {
		return false, err
	}

	return result.IsUpdate, nil
}

// PutAssetAdministrationShellResult describes the repository mutation performed by a PUT.
type PutAssetAdministrationShellResult struct {
	IsUpdate bool
	Changed  bool
	Previous types.IAssetAdministrationShell
}

// PutAssetAdministrationShellByIDInTransaction upserts an AAS using an existing transaction.
func (s *AssetAdministrationShellDatabase) PutAssetAdministrationShellByIDInTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string, aas types.IAssetAdministrationShell) (bool, error) {
	result, err := s.PutAssetAdministrationShellByIDInTransactionWithResult(ctx, tx, aasIdentifier, aas)
	return result.IsUpdate, err
}

// PutAssetAdministrationShellByIDInTransactionWithResult upserts an AAS and reports whether persisted content changed.
func (s *AssetAdministrationShellDatabase) PutAssetAdministrationShellByIDInTransactionWithResult(ctx context.Context, tx *sql.Tx, aasIdentifier string, aas types.IAssetAdministrationShell) (PutAssetAdministrationShellResult, error) {
	if tx == nil {
		return PutAssetAdministrationShellResult{}, common.NewInternalServerError("AASREPO-PUTAAS-NILTX transaction must not be nil")
	}
	if aasIdentifier != aas.ID() {
		return PutAssetAdministrationShellResult{}, common.NewErrBadRequest("AASREPO-PUTAAS-IDMISMATCH Asset Administration Shell ID in path and body do not match")
	}
	if err := s.verifyAssetAdministrationShell(aas, "AASREPO-PUTAAS"); err != nil {
		return PutAssetAdministrationShellResult{}, err
	}

	return s.putAssetAdministrationShellByIDInTransactionValidated(ctx, tx, aasIdentifier, aas)
}

func (s *AssetAdministrationShellDatabase) putAssetAdministrationShellByIDInTransactionValidated(ctx context.Context, tx *sql.Tx, aasIdentifier string, aas types.IAssetAdministrationShell) (PutAssetAdministrationShellResult, error) {
	if err := lockAASForCreateOrPut(ctx, tx, aasIdentifier); err != nil {
		return PutAssetAdministrationShellResult{}, err
	}
	isUpdate := true
	existingID, scanErr := persistenceutils.GetAssetAdministrationShellDatabaseIDForUpdate(tx, aasIdentifier)
	if scanErr != nil {
		if scanErr != sql.ErrNoRows {
			return PutAssetAdministrationShellResult{}, common.NewInternalServerError("AASREPO-PUTAAS-EXECSELECT " + scanErr.Error())
		}
		isUpdate = false
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "AASREPO-PUTAAS-SHOULDENFORCE")
	if enforceErr != nil {
		return PutAssetAdministrationShellResult{}, enforceErr
	}
	if shouldEnforce {
		ctx = auth.SelectPutFormulaByExistence(ctx, isUpdate)
	}

	var previous types.IAssetAdministrationShell
	var reconciliationPlan aasReconciliationPlan
	if isUpdate {
		previous, scanErr = s.loadPreviousAASForPutTx(ctx, tx, aasIdentifier, existingID, shouldEnforce)
		if scanErr != nil {
			return PutAssetAdministrationShellResult{}, scanErr
		}
		reconciliationPlan, scanErr = buildAASReconciliationPlan(previous, aas, aasReconciliationOptions{
			PreserveExistingManagedThumbnail: true,
		})
		if scanErr != nil {
			return PutAssetAdministrationShellResult{}, scanErr
		}
		if !reconciliationPlan.hasLiveMutation() {
			if historyErr := s.appendAcknowledgedAASPutHistoryTx(ctx, tx, previous); historyErr != nil {
				return PutAssetAdministrationShellResult{}, historyErr
			}
			return PutAssetAdministrationShellResult{IsUpdate: true, Previous: previous}, nil
		}
	}
	var previousSnapshot map[string]any
	if isUpdate {
		if history.ActiveConfig().EvidenceEnabled {
			previousSnapshot, scanErr = aasToHistorySnapshot(previous)
			if scanErr != nil {
				return PutAssetAdministrationShellResult{}, scanErr
			}
		}
	}

	if isUpdate {
		if reconciliationErr := reconcileAASUpdateTx(ctx, tx, existingID, aasIdentifier, reconciliationPlan, previous, aas); reconciliationErr != nil {
			return PutAssetAdministrationShellResult{}, reconciliationErr
		}
	} else {
		if err := s.createAssetAdministrationShellInTransaction(ctx, tx, aas); err != nil {
			return PutAssetAdministrationShellResult{}, err
		}
		if err := touchAAS(ctx, tx, aasIdentifier, conditional.OpCreate); err != nil {
			return PutAssetAdministrationShellResult{}, err
		}
	}

	if shouldEnforce {
		exists, visible, visErr := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
		if visErr != nil {
			return PutAssetAdministrationShellResult{}, visErr
		}
		if !exists {
			return PutAssetAdministrationShellResult{}, common.NewInternalServerError("AASREPO-PUTAAS-ABACCHECKMISSING written AAS not found before commit")
		}
		if !visible {
			return PutAssetAdministrationShellResult{}, common.NewErrDenied("AASREPO-PUTAAS-ABACDENIED written AAS is not accessible under ABAC constraints")
		}
	}

	changeType := history.ChangeCreated
	if isUpdate {
		changeType = history.ChangeUpdated
	}
	if err := s.appendCurrentAASHistoryTx(ctx, tx, aasIdentifier, previousSnapshot, changeType); err != nil {
		return PutAssetAdministrationShellResult{}, err
	}

	return PutAssetAdministrationShellResult{IsUpdate: isUpdate, Changed: true, Previous: previous}, nil
}

func (s *AssetAdministrationShellDatabase) appendAcknowledgedAASPutHistoryTx(
	ctx context.Context,
	tx *sql.Tx,
	previous types.IAssetAdministrationShell,
) error {
	if !history.MutationRecordingEnabled() {
		return nil
	}
	previousSnapshot, err := aasToHistorySnapshot(previous)
	if err != nil {
		return err
	}
	return s.appendAcknowledgedAASHistoryTx(ctx, tx, previous, previousSnapshot, history.ChangeUpdated, false)
}

func (s *AssetAdministrationShellDatabase) loadPreviousAASForPutTx(
	ctx context.Context,
	tx *sql.Tx,
	aasIdentifier string,
	aasDatabaseID int64,
	shouldEnforce bool,
) (types.IAssetAdministrationShell, error) {
	if shouldEnforce {
		exists, visible, err := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, common.NewErrNotFound("AASREPO-PUTAAS-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		if !visible {
			return nil, common.NewErrDenied("AASREPO-PUTAAS-ABACDENIED existing AAS is not accessible under ABAC constraints")
		}
	}
	previous, err := s.getAssetAdministrationShellMapByDBIDInTransaction(auth.ContextWithoutQueryFilter(ctx), tx, aasDatabaseID)
	if err != nil {
		return nil, err
	}
	return previous, touchAAS(ctx, tx, aasIdentifier, conditional.OpNoOp)
}

// DeleteAssetAdministrationShellByID removes an AAS and checks ABAC visibility before deletion.
func (s *AssetAdministrationShellDatabase) DeleteAssetAdministrationShellByID(ctx context.Context, aasIdentifier string) error {
	return common.ExecuteInTransaction(
		s.db,
		"AASREPO-DELAAS-STARTTX",
		"AASREPO-DELAAS-COMMIT",
		func(tx *sql.Tx) error {
			return s.DeleteAssetAdministrationShellByIDInTransaction(ctx, tx, aasIdentifier)
		},
	)
}

// DeleteAssetAdministrationShellByIDInTransaction removes an AAS using an existing transaction.
func (s *AssetAdministrationShellDatabase) DeleteAssetAdministrationShellByIDInTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string) error {
	if tx == nil {
		return common.NewInternalServerError("AASREPO-DELAAS-NILTX transaction must not be nil")
	}
	if err := history.LockMutationTx(ctx, tx, history.TableAAS, aasIdentifier); err != nil {
		return err
	}

	previousSnapshot, err := s.prepareAASDeleteTx(ctx, tx, aasIdentifier)
	if err != nil {
		return err
	}

	if err = auth.RecordReBACResourceDeleted(ctx, tx, auth.SemanticResourceAAS, aasIdentifier); err != nil {
		return common.NewInternalServerError("AASREPO-DELAAS-REBACSTATE " + err.Error())
	}
	dialect := goqu.Dialect("postgres")
	deleted, err := cleanupAndDeleteAASByIdentifier(ctx, tx, &dialect, aasIdentifier)
	if err != nil {
		return err
	}
	if !deleted {
		return common.NewErrNotFound("AASREPO-DELAAS-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
	}
	if err = touchAAS(ctx, tx, aasIdentifier, conditional.OpDelete); err != nil {
		return err
	}

	return history.AppendVersionTx(ctx, tx, history.TableAAS, aasIdentifier, history.ChangeDeleted, previousSnapshot, map[string]any{"id": aasIdentifier}, true)
}

func (s *AssetAdministrationShellDatabase) prepareAASDeleteTx(ctx context.Context, tx *sql.Tx, id string) (map[string]any, error) {
	enforce, err := shouldEnforceFormula(ctx, "AASREPO-DELAAS-SHOULDENFORCE")
	if err != nil || (!enforce && !history.LiveSnapshotRequired()) {
		return nil, err
	}
	aasDBID, err := persistenceutils.GetAssetAdministrationShellDatabaseIDForUpdateContext(ctx, tx, id)
	if errors.Is(err, sql.ErrNoRows) {
		missing := common.NewErrNotFound("AASREPO-DELAAS-AASNOTFOUND Asset Administration Shell with ID '" + id + "' not found")
		if enforce {
			return nil, auth.MissingWriteTargetError(ctx, tx, auth.SemanticResourceAAS, grammar.RightsEnumDELETE, missing, common.NewErrDenied(aasDeleteDenied))
		}
		return nil, missing
	}
	if err != nil {
		return nil, common.NewInternalServerError("AASREPO-DELAAS-LOCKAAS " + err.Error())
	}
	if enforce {
		visible, err := aasMatchesWriteFormula(ctx, tx, id)
		if err != nil {
			return nil, err
		}
		if !visible {
			return nil, common.NewErrDenied(aasDeleteDenied)
		}
	}
	return s.loadAASHistorySnapshotByDBIDBeforeMutationTx(ctx, tx, aasDBID)
}

func cleanupAndDeleteAASByIdentifier(ctx context.Context, tx *sql.Tx, dialect *goqu.DialectWrapper, aasIdentifier string) (bool, error) {
	query, args, err := buildCleanupAndDeleteAssetAdministrationShellQuery(dialect, aasIdentifier)
	if err != nil {
		return false, common.NewInternalServerError("AASREPO-DELAAS-BUILDSQL " + err.Error())
	}
	var deletedCount int64
	var unlinkedCount int64
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&deletedCount, &unlinkedCount); err != nil {
		return false, common.NewInternalServerError("AASREPO-DELAAS-EXECQUERY " + err.Error())
	}
	return deletedCount == 1, nil
}

// GetAssetAdministrationShellReferences returns paginated model references while preserving ABAC filters from ctx.
func (s *AssetAdministrationShellDatabase) GetAssetAdministrationShellReferences(ctx context.Context, limit int32, cursor string, idShort string, specificAssetIDs []types.ISpecificAssetID, createdFrom, updatedFrom *common.PreciseDateTime) ([]types.IReference, string, error) {
	identifiers, nextCursor, err := s.GetAssetAdministrationShellIdentifiers(ctx, limit, cursor, idShort, specificAssetIDs, createdFrom, updatedFrom)
	if err != nil {
		return nil, "", err
	}
	references := make([]types.IReference, 0, len(identifiers))
	for _, identifier := range identifiers {
		key := types.NewKey(types.KeyTypesAssetAdministrationShell, identifier)
		references = append(references, types.NewReference(types.ReferenceTypesModelReference, []types.IKey{key}))
	}
	return references, nextCursor, nil
}

// GetAssetAdministrationShellIdentifiers returns paginated AAS identifiers while preserving ABAC filters from ctx.
func (s *AssetAdministrationShellDatabase) GetAssetAdministrationShellIdentifiers(ctx context.Context, limit int32, cursor string, idShort string, specificAssetIDs []types.ISpecificAssetID, createdFrom, updatedFrom *common.PreciseDateTime) ([]string, string, error) {
	if limit < 0 {
		return nil, "", common.NewErrBadRequest("AASREPO-GETAASIDS-BADLIMIT Limit " + strconv.FormatInt(int64(limit), 10) + " too small")
	}
	dialect := goqu.Dialect(common.Dialect)
	queryDS, err := buildGetAssetAdministrationShellIdentifiersDataset(ctx, &dialect, limit, cursor, idShort, specificAssetIDs, createdFrom, updatedFrom)
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASIDS-BUILDSQL " + err.Error())
	}
	collector, err := buildAASCollector(ctx)
	if err != nil {
		return nil, "", err
	}
	shouldEnforce, err := shouldEnforceFormula(ctx, "AASREPO-GETAASIDS-SHOULDENFORCE")
	if err != nil {
		return nil, "", err
	}
	if shouldEnforce {
		queryDS, err = auth.AddFormulaQueryFromContext(ctx, queryDS, collector)
		if err != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETAASIDS-ABACFORMULA " + err.Error())
		}
	}
	query, args, err := queryDS.Prepared(true).ToSQL()
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASIDS-BUILDSQL " + err.Error())
	}
	rows, err := s.readDB(ctx).QueryContext(ctx, query, args...)
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASIDS-EXECSQL " + err.Error())
	}
	defer func() { _ = rows.Close() }()

	identifiers := make([]string, 0, pagination.BufferCapacity(int(limit)+1))
	nextCursor := ""
	for rows.Next() {
		var aasID string
		if err := rows.Scan(&aasID); err != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETAASIDS-SCANROW " + err.Error())
		}
		if limit > 0 && len(identifiers) == int(limit) {
			nextCursor = aasID
			continue
		}
		identifiers = append(identifiers, aasID)
	}
	if err := rows.Err(); err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETAASIDS-ITERROWS " + err.Error())
	}

	return identifiers, nextCursor, nil
}

// GetAssetAdministrationShellReferenceByID returns the model reference for an AAS identifier while preserving ABAC filters from ctx.
func (s *AssetAdministrationShellDatabase) GetAssetAdministrationShellReferenceByID(ctx context.Context, aasIdentifier string) (types.IReference, error) {
	_, err := s.GetAssetAdministrationShellByID(ctx, aasIdentifier)
	if err != nil {
		return nil, err
	}

	key := types.NewKey(types.KeyTypesAssetAdministrationShell, aasIdentifier)
	return types.NewReference(types.ReferenceTypesModelReference, []types.IKey{key}), nil
}

// GetAssetInformationByAASID returns the assetInformation section while preserving ABAC filters from ctx.
func (s *AssetAdministrationShellDatabase) GetAssetInformationByAASID(ctx context.Context, aasIdentifier string) (map[string]any, error) {
	aas, err := s.GetAssetAdministrationShellByID(ctx, aasIdentifier)
	if err != nil {
		return nil, err
	}

	if aas == nil {
		return nil, common.NewInternalServerError("AASREPO-GETASSETINFO-NILAAS loaded AAS is nil")
	}

	assetInformation := aas.AssetInformation()
	if assetInformation == nil {
		return nil, common.NewErrNotFound("AASREPO-GETASSETINFO-NOTFOUND Asset Information for Asset Administration Shell with ID '" + aasIdentifier + "' not found")
	}

	jsonAssetInformation, jsonErr := jsonization.ToJsonable(assetInformation)
	if jsonErr != nil {
		return nil, common.NewInternalServerError("AASREPO-GETASSETINFO-TOJSONABLE " + jsonErr.Error())
	}

	return jsonAssetInformation, nil
}

// PutAssetInformationByAASID replaces the assetInformation section and applies ABAC write checks.
// nolint:revive // cyclomatic complexity (31) is acceptable due to the multiple steps and checks involved in this operation.
func (s *AssetAdministrationShellDatabase) PutAssetInformationByAASID(ctx context.Context, aasIdentifier string, assetInformation types.IAssetInformation) error {
	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return common.NewInternalServerError("AASREPO-PUTASSETINFO-STARTTX " + err.Error())
	}
	defer cleanup(&err)

	if err = s.PutAssetInformationByAASIDInTransaction(ctx, tx, aasIdentifier, assetInformation); err != nil {
		return err
	}

	err = common.CommitTransaction(tx)
	if err != nil {
		return common.CommitError("AASREPO-PUTASSETINFO-COMMIT", err)
	}

	return nil
}

// PutAssetInformationByAASIDInTransaction replaces AAS asset information in an existing transaction.
func (s *AssetAdministrationShellDatabase) PutAssetInformationByAASIDInTransaction(
	ctx context.Context,
	tx *sql.Tx,
	aasIdentifier string,
	assetInformation types.IAssetInformation,
) error {
	if tx == nil {
		return common.NewInternalServerError("AASREPO-PUTASSETINFO-NILTX transaction must not be nil")
	}

	if err := s.verifyAssetInformationReplacement(assetInformation); err != nil {
		return err
	}
	if err := history.LockMutationTx(ctx, tx, history.TableAAS, aasIdentifier); err != nil {
		return err
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "AASREPO-PUTASSETINFO-SHOULDENFORCE")
	if enforceErr != nil {
		return enforceErr
	}
	if err := s.ensureAASWritableForAssetInformationUpdate(ctx, tx, aasIdentifier, shouldEnforce); err != nil {
		return err
	}

	aasDBID, err := getAASDatabaseIDForAssetInformationUpdate(tx, aasIdentifier)
	if err != nil {
		return err
	}

	currentAssetInformation, previousSnapshot, err := s.loadAssetInformationReconciliationStateTx(
		ctx, tx, aasDBID, aasIdentifier,
	)
	if err != nil {
		return err
	}
	plan, err := buildAssetInformationReconciliationPlan(aasIdentifier, currentAssetInformation, assetInformation)
	if err != nil {
		return err
	}
	op := conditional.OpNoOp
	if plan.hasLiveMutation() {
		if _, err = executeAASReconciliationStatement(ctx, tx, aasIdentifier, plan); err != nil {
			return err
		}
		op = conditional.OpUpdate
	}
	if err = touchAAS(ctx, tx, aasIdentifier, op); err != nil {
		return err
	}

	if err := s.ensureAASVisibleAfterAssetInformationUpdate(ctx, tx, aasIdentifier, shouldEnforce); err != nil {
		return err
	}

	return s.appendCurrentAASHistoryTx(ctx, tx, aasIdentifier, previousSnapshot, history.ChangeUpdated)
}

func (s *AssetAdministrationShellDatabase) loadAssetInformationReconciliationStateTx(
	ctx context.Context,
	tx *sql.Tx,
	aasDBID int64,
	aasIdentifier string,
) (types.IAssetInformation, map[string]any, error) {
	unfilteredContext := auth.ContextWithoutQueryFilter(ctx)
	if !history.ActiveConfig().EvidenceEnabled {
		current, err := s.loadAssetInformationForReconciliationTx(
			unfilteredContext, tx, aasDBID, aasIdentifier,
		)
		return current, nil, err
	}

	previous, err := s.getAssetAdministrationShellMapByDBIDInTransaction(unfilteredContext, tx, aasDBID)
	if err != nil {
		return nil, nil, err
	}
	previousSnapshot, err := aasToHistorySnapshot(previous)
	if err != nil {
		return nil, nil, err
	}
	return previous.AssetInformation(), previousSnapshot, nil
}

func (s *AssetAdministrationShellDatabase) ensureAASWritableForAssetInformationUpdate(
	ctx context.Context,
	tx *sql.Tx,
	aasIdentifier string,
	shouldEnforce bool,
) error {
	if !shouldEnforce {
		return nil
	}

	exists, visible, visErr := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
	if visErr != nil {
		return visErr
	}
	if !exists {
		return common.NewErrNotFound("AASREPO-PUTASSETINFO-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
	}
	if !visible {
		return common.NewErrDenied("AASREPO-PUTASSETINFO-ABACDENIED updating this AAS is not allowed")
	}
	return nil
}

func getAASDatabaseIDForAssetInformationUpdate(tx *sql.Tx, aasIdentifier string) (int64, error) {
	aasDBID, err := persistenceutils.GetAssetAdministrationShellDatabaseIDForUpdate(tx, aasIdentifier)
	if err != nil {
		if err == sql.ErrNoRows {
			return 0, common.NewErrNotFound("AASREPO-PUTASSETINFO-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		return 0, common.NewInternalServerError("AASREPO-PUTASSETINFO-GETAASDBID " + err.Error())
	}
	return aasDBID, nil
}

func (s *AssetAdministrationShellDatabase) loadAssetInformationForReconciliationTx(
	ctx context.Context,
	tx *sql.Tx,
	aasDBID int64,
	aasIdentifier string,
) (types.IAssetInformation, error) {
	dialect := goqu.Dialect("postgres")
	query, args, err := buildGetAssetInformationReconciliationStateQuery(&dialect, aasDBID)
	if err != nil {
		return nil, common.NewInternalServerError("AASREPO-PUTASSETINFO-BUILDSTATE " + err.Error())
	}
	var row coreAssetAdministrationShellRow
	if err = tx.QueryRowContext(ctx, query, args...).Scan(
		&row.assetKind,
		&row.globalAssetID,
		&row.assetType,
		&row.thumbnailPath,
		&row.thumbnailContentType,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, common.NewErrNotFound("AASREPO-PUTASSETINFO-ASSETINFONOTFOUND Asset Information for Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		return nil, common.NewInternalServerError("AASREPO-PUTASSETINFO-EXECSTATE " + err.Error())
	}

	specificAssetIDs, err := s.readSpecificAssetIDsByAssetInformationID(ctx, tx, aasDBID)
	if err != nil {
		return nil, err
	}
	return buildAssetInformationFromCoreRow(row, specificAssetIDs), nil
}

func defaultThumbnailWithPath(assetInformation types.IAssetInformation) (types.IResource, string) {
	if assetInformation == nil || assetInformation.DefaultThumbnail() == nil {
		return nil, ""
	}

	thumbnail := assetInformation.DefaultThumbnail()
	thumbnailPath := strings.TrimSpace(thumbnail.Path())
	if thumbnailPath == "" {
		return nil, ""
	}

	if !strings.HasPrefix(thumbnailPath, "http://") && !strings.HasPrefix(thumbnailPath, "https://") {
		return nil, ""
	}

	return thumbnail, thumbnailPath
}

func (s *AssetAdministrationShellDatabase) ensureAASVisibleAfterAssetInformationUpdate(
	ctx context.Context,
	tx *sql.Tx,
	aasIdentifier string,
	shouldEnforce bool,
) error {
	if !shouldEnforce {
		return nil
	}

	exists, visible, visErr := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
	if visErr != nil {
		return visErr
	}
	if !exists {
		return common.NewInternalServerError("AASREPO-PUTASSETINFO-ABACCHECKMISSING AAS not found before commit")
	}
	if !visible {
		return common.NewErrDenied("AASREPO-PUTASSETINFO-ABACDENIED updated AAS is not accessible under ABAC constraints")
	}
	return nil
}

// GetThumbnailByAASID downloads the thumbnail while preserving ABAC visibility from ctx.
func (s *AssetAdministrationShellDatabase) GetThumbnailByAASID(ctx context.Context, aasIdentifier string) ([]byte, string, string, string, error) {
	if _, err := s.GetAssetAdministrationShellByID(ctx, aasIdentifier); err != nil {
		return nil, "", "", "", err
	}

	thumbnailHandler, err := NewPostgreSQLThumbnailFileHandler(s.readDB(ctx))
	if err != nil {
		return nil, "", "", "", common.NewInternalServerError("AASREPO-GETTHUMBNAIL-NEWHANDLER " + err.Error())
	}

	return thumbnailHandler.downloadManagedThumbnail(ctx, aasIdentifier)
}

// StreamThumbnailByAASID streams thumbnail content while preserving ABAC visibility from ctx.
//
// Parameters:
//   - ctx: Request context preserving authorization and cancellation.
//   - aasIdentifier: Identifier of the thumbnail's Asset Administration Shell.
//   - consume: Callback receiving content type, filename, path, known size, and a scoped reader.
//
// Returns:
//   - error: Visibility, lookup, consumer, stream, or transaction error.
func (s *AssetAdministrationShellDatabase) StreamThumbnailByAASID(ctx context.Context, aasIdentifier string, consume func(string, string, string, int64, io.Reader) error) error {
	readDB := s.readDB(ctx)
	thumbnailHandler, err := NewPostgreSQLThumbnailFileHandler(readDB)
	if err != nil {
		return common.NewInternalServerError("AASREPO-STREAMTHUMBNAIL-NEWHANDLER " + err.Error())
	}
	tx, err := common.BeginReadTransaction(ctx, readDB)
	if err != nil {
		return common.NewInternalServerError("AASREPO-STREAMTHUMBNAIL-STARTTX " + err.Error())
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()
	exists, visible, err := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
	if err != nil {
		return err
	}
	if !exists || !visible {
		return common.NewErrNotFound("AASREPO-STREAMTHUMBNAIL-NOTVISIBLE AAS not found")
	}
	if err = thumbnailHandler.streamManagedThumbnailTx(ctx, tx, aasIdentifier, consume); err != nil {
		return err
	}
	if err = common.CommitTransaction(tx); err != nil {
		return common.CommitError("AASREPO-STREAMTHUMBNAIL-COMMIT", err)
	}
	committed = true
	return nil
}

// PutThumbnailByAASIDReader streams a thumbnail into persistence after checking
// the request's ABAC visibility.
//
// Parameters:
//   - ctx: Request context preserving authorization and cancellation.
//   - aasIdentifier: Identifier of the thumbnail's Asset Administration Shell.
//   - file: Thumbnail source consumed before the method returns.
//   - declaration: File name and content types the upload source declares.
//
// Returns:
//   - error: Visibility, validation, transaction, or persistence error.
func (s *AssetAdministrationShellDatabase) PutThumbnailByAASIDReader(ctx context.Context, aasIdentifier string, file io.Reader, declaration binarycontent.UploadDeclaration) error {
	return common.ExecuteInTransaction(s.db, "AASREPO-PUTTHUMBNAIL-STARTTX", "AASREPO-PUTTHUMBNAIL-COMMIT", func(tx *sql.Tx) error {
		return s.PutThumbnailByAASIDReaderInTransaction(ctx, tx, aasIdentifier, file, declaration)
	})
}

// PutThumbnailByAASIDReaderInTransaction streams a thumbnail into persistence
// within an existing transaction after checking the request's ABAC visibility.
//
// Parameters:
//   - ctx: Request context preserving authorization and cancellation.
//   - tx: Caller-owned transaction that receives the content, history, and evidence writes.
//   - aasIdentifier: Identifier of the thumbnail's Asset Administration Shell.
//   - file: Thumbnail source consumed before the method returns.
//   - declaration: File name and content types the upload source declares.
//
// Returns:
//   - error: Visibility, validation, or persistence error.
func (s *AssetAdministrationShellDatabase) PutThumbnailByAASIDReaderInTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string, file io.Reader, declaration binarycontent.UploadDeclaration) error {
	if tx == nil {
		return common.NewInternalServerError("AASREPO-PUTTHUMBNAIL-NILTX transaction must not be nil")
	}
	ctx, shouldEnforce, err := s.authorizeThumbnailPutInTx(ctx, tx, aasIdentifier)
	if err != nil {
		return err
	}
	previousSnapshot, err := s.loadAASHistorySnapshotBeforeMutationTx(ctx, tx, aasIdentifier)
	if err != nil {
		return err
	}

	thumbnailHandler, err := NewPostgreSQLThumbnailFileHandler(s.db)
	if err != nil {
		return common.NewInternalServerError("AASREPO-PUTTHUMBNAIL-NEWHANDLER " + err.Error())
	}

	reference, contentType, err := thumbnailHandler.uploadManagedThumbnailTx(ctx, tx, aasIdentifier, file, declaration)
	if err != nil {
		return err
	}
	if shouldEnforce {
		exists, visible, visErr := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
		if visErr != nil {
			return visErr
		}
		if !exists || !visible {
			return common.NewErrDenied("AASREPO-PUTTHUMBNAIL-ABACDENIED prospective AAS is not accessible under ABAC constraints")
		}
	}
	return s.recordUploadedThumbnailTx(ctx, tx, aasIdentifier, previousSnapshot, reference, contentType)
}

func (s *AssetAdministrationShellDatabase) authorizeThumbnailPutInTx(ctx context.Context, tx *sql.Tx, aasIdentifier string) (context.Context, bool, error) {
	shouldEnforce, err := shouldEnforceFormula(ctx, "AASREPO-PUTTHUMBNAIL-SHOULDENFORCE")
	if err != nil || !shouldEnforce {
		return ctx, false, err
	}
	thumbnailExists, err := managedThumbnailExistsInTx(tx, aasIdentifier)
	if err != nil {
		return ctx, true, err
	}
	ctx = auth.SelectPutFormulaByExistence(ctx, thumbnailExists)
	if !thumbnailExists {
		return ctx, true, nil
	}
	exists, visible, err := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
	if err != nil {
		return ctx, true, err
	}
	if !exists {
		return ctx, true, common.NewErrNotFound("AASREPO-PUTTHUMBNAIL-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
	}
	if !visible {
		return ctx, true, common.NewErrDenied("AASREPO-PUTTHUMBNAIL-ABACDENIED updating this AAS is not allowed")
	}
	return ctx, true, nil
}

func managedThumbnailExistsInTx(tx *sql.Tx, aasIdentifier string) (bool, error) {
	aasDBID, err := persistenceutils.GetAssetAdministrationShellDatabaseID(tx, aasIdentifier)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, common.NewErrNotFound("AASREPO-PUTTHUMBNAIL-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		return false, common.NewInternalServerError("AASREPO-PUTTHUMBNAIL-GETAASDBID " + err.Error())
	}

	fileQuery, fileArgs, err := goqu.Dialect("postgres").
		From(goqu.T("thumbnail_file_element").As("element")).
		LeftJoin(goqu.T("thumbnail_file_data").As("legacy"), goqu.On(goqu.I("legacy.id").Eq(goqu.I("element.id")))).
		LeftJoin(goqu.T(binarycontent.TableThumbnailReference).As("reference"), goqu.On(goqu.I("reference.thumbnail_element_id").Eq(goqu.I("element.id")))).
		Select(goqu.Case().When(
			goqu.Or(goqu.I("legacy.file_oid").IsNotNull(), goqu.I("reference.binary_content_id").IsNotNull()), 1,
		)).
		Where(goqu.I("element.id").Eq(aasDBID)).
		Limit(1).
		ToSQL()
	if err != nil {
		return false, common.NewInternalServerError("AASREPO-PUTTHUMBNAIL-BUILDEXISTSQL " + err.Error())
	}

	var attachmentMarker sql.NullInt64
	if err = tx.QueryRow(fileQuery, fileArgs...).Scan(&attachmentMarker); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, common.NewInternalServerError("AASREPO-PUTTHUMBNAIL-EXECEXISTSQL " + err.Error())
	}
	return attachmentMarker.Valid, nil
}

func (s *AssetAdministrationShellDatabase) recordUploadedThumbnailTx(
	ctx context.Context,
	tx *sql.Tx,
	aasIdentifier string,
	previousSnapshot map[string]any,
	reference binarycontent.Reference,
	contentType string,
) error {
	binaryReceipt, err := history.EnsureBinaryEvidenceTx(ctx, tx, reference.Content, contentType)
	if err != nil {
		return err
	}
	expectation, err := history.NewBinaryReferenceExpectation(
		reference.Content, reference.ManagedPath(), reference.SafeFileName, contentType, binaryReceipt,
	)
	if err != nil {
		return err
	}

	mutationCtx := history.WithBinaryReferenceExpected(ctx, expectation)
	if err = s.appendUploadedThumbnailHistoryTx(mutationCtx, tx, aasIdentifier, previousSnapshot); err != nil {
		return err
	}
	return history.RecordBinaryReferenceEvidenceTx(
		mutationCtx, tx, history.TableAAS, aasIdentifier, expectation,
	)
}

// DeleteThumbnailByAASID removes the thumbnail and checks ABAC visibility.
func (s *AssetAdministrationShellDatabase) DeleteThumbnailByAASID(ctx context.Context, aasIdentifier string) error {
	tx, cleanup, err := common.StartTransaction(s.db)
	if err != nil {
		return common.NewInternalServerError("AASREPO-DELTHUMBNAIL-STARTTX " + err.Error())
	}
	defer cleanup(&err)

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "AASREPO-DELTHUMBNAIL-SHOULDENFORCE")
	if enforceErr != nil {
		return enforceErr
	}
	if shouldEnforce {
		exists, visible, visErr := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
		if visErr != nil {
			return visErr
		}
		if !exists {
			return common.NewErrNotFound("AASREPO-DELTHUMBNAIL-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		if !visible {
			return common.NewErrDenied("AASREPO-DELTHUMBNAIL-ABACDENIED deleting this thumbnail is not allowed")
		}
	}
	previousSnapshot, err := s.loadAASHistorySnapshotBeforeMutationTx(ctx, tx, aasIdentifier)
	if err != nil {
		return err
	}

	thumbnailHandler, err := NewPostgreSQLThumbnailFileHandler(s.db)
	if err != nil {
		return common.NewInternalServerError("AASREPO-DELTHUMBNAIL-NEWHANDLER " + err.Error())
	}

	if deleteErr := thumbnailHandler.deleteManagedThumbnailTx(ctx, tx, aasIdentifier); deleteErr != nil {
		return deleteErr
	}

	if err = s.appendDeletedThumbnailHistoryTx(ctx, tx, aasIdentifier, previousSnapshot); err != nil {
		return err
	}

	err = common.CommitTransaction(tx)
	if err != nil {
		return common.CommitError("AASREPO-DELTHUMBNAIL-COMMIT", err)
	}

	return nil
}

// GetAllSubmodelReferencesByAASID returns paginated submodel references while preserving ABAC visibility from ctx.
func (s *AssetAdministrationShellDatabase) GetAllSubmodelReferencesByAASID(ctx context.Context, aasIdentifier string, limit int32, cursor string) ([]types.IReference, string, error) {
	tx, err := common.BeginReadTransaction(ctx, s.readDB(ctx))
	if err != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETSMREFS-STARTTX " + err.Error())
	}
	defer func() {
		_ = tx.Rollback()
	}()

	if limit < 0 {
		return nil, "", common.NewErrBadRequest("AASREPO-GETSMREFS-BADLIMIT Limit " + strconv.FormatInt(int64(limit), 10) + " too small")
	}

	cursorID := int64(0)
	if cursor != "" {
		parsedCursor, parseErr := strconv.ParseInt(cursor, 10, 64)
		if parseErr != nil {
			return nil, "", common.NewErrBadRequest("AASREPO-GETSMREFS-BADCURSOR Invalid cursor")
		}
		cursorID = parsedCursor
	}

	dialect := goqu.Dialect("postgres")
	selectDS := buildGetAssetAdministrationShellDBIDByIdentifierDataset(&dialect, aasIdentifier)

	collector, collectorErr := buildAASCollector(ctx)
	if collectorErr != nil {
		return nil, "", collectorErr
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "AASREPO-GETSMREFS-SHOULDENFORCE")
	if enforceErr != nil {
		return nil, "", enforceErr
	}
	if shouldEnforce {
		selectDS, err = auth.AddFormulaQueryFromContext(ctx, selectDS, collector)
		if err != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETSMREFS-ABACFORMULA " + err.Error())
		}
	}

	aasDBIDSQL, aasDBIDArgs, aasDBIDBuildErr := selectDS.Prepared(true).ToSQL()
	if aasDBIDBuildErr != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETSMREFS-BUILDAASSQL " + aasDBIDBuildErr.Error())
	}

	var aasDBID int64
	if queryErr := tx.QueryRowContext(ctx, aasDBIDSQL, aasDBIDArgs...).Scan(&aasDBID); queryErr != nil {
		if queryErr == sql.ErrNoRows {
			return nil, "", common.NewErrNotFound("AASREPO-GETSMREFS-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		return nil, "", common.NewInternalServerError("AASREPO-GETSMREFS-EXECAASSQL " + queryErr.Error())
	}
	sqlQuery, args, buildErr := buildGetAllSubmodelReferencesByAASIDQuery(ctx, &dialect, aasDBID, limit, cursorID)
	if buildErr != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETSMREFS-BUILDSQL " + buildErr.Error())
	}

	rows, queryErr := tx.QueryContext(ctx, sqlQuery, args...)
	if queryErr != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETSMREFS-EXECSQL " + queryErr.Error())
	}
	defer func() {
		_ = rows.Close()
	}()

	referenceIDs := make([]int64, 0, pagination.BufferCapacity(int(limit)+1))
	references := make([]types.IReference, 0, pagination.BufferCapacity(int(limit)+1))
	for rows.Next() {
		var referenceID int64
		var payload []byte
		if scanErr := rows.Scan(&referenceID, &payload); scanErr != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETSMREFS-SCANROW " + scanErr.Error())
		}

		var jsonable any
		if unmarshalErr := json.Unmarshal(payload, &jsonable); unmarshalErr != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETSMREFS-UNMARSHALPAYLOAD " + unmarshalErr.Error())
		}

		reference, refErr := jsonization.ReferenceFromJsonable(jsonable)
		if refErr != nil {
			return nil, "", common.NewInternalServerError("AASREPO-GETSMREFS-PARSEREFERENCE " + refErr.Error())
		}
		referenceIDs = append(referenceIDs, referenceID)
		references = append(references, reference)
	}

	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, "", common.NewInternalServerError("AASREPO-GETSMREFS-ITERROWS " + rowsErr.Error())
	}

	nextCursor := ""
	if limit > 0 && len(referenceIDs) > int(limit) {
		nextCursor = strconv.FormatInt(referenceIDs[len(referenceIDs)-1], 10)
		references = references[:len(references)-1]
	}

	err = common.CommitTransaction(tx)
	if err != nil {
		return nil, "", common.CommitError("AASREPO-GETSMREFS-COMMIT", err)
	}

	return references, nextCursor, nil
}

// ListAASIdentifiersBySubmodelID returns all AAS identifiers that reference the given submodel ID.
func (s *AssetAdministrationShellDatabase) ListAASIdentifiersBySubmodelID(ctx context.Context, submodelIdentifier string) ([]string, error) {
	return listAASIdentifiersBySubmodelIDs(ctx, s.readDB(ctx), []string{submodelIdentifier})
}

// ListAASIdentifiersBySubmodelIDInTransaction returns all AAS identifiers that reference the given submodel ID using the provided transaction.
func (s *AssetAdministrationShellDatabase) ListAASIdentifiersBySubmodelIDInTransaction(ctx context.Context, tx *sql.Tx, submodelIdentifier string) ([]string, error) {
	return s.ListAASIdentifiersBySubmodelIDsInTransaction(ctx, tx, []string{submodelIdentifier})
}

// ListAASIdentifiersBySubmodelIDsInTransaction returns the identifiers of all
// AAS that reference any of the given submodel IDs, sorted and without
// duplicates, using the provided transaction.
//
// Parameters:
//   - ctx: Request context.
//   - tx: Transaction the lookup runs in.
//   - submodelIdentifiers: Submodel identifiers to look up.
//
// Returns:
//   - []string: Sorted unique identifiers of the referencing AAS.
//   - error: Missing transaction, query build, or execution error.
func (s *AssetAdministrationShellDatabase) ListAASIdentifiersBySubmodelIDsInTransaction(ctx context.Context, tx *sql.Tx, submodelIdentifiers []string) ([]string, error) {
	if tx == nil {
		return nil, common.NewInternalServerError("AASREPO-LISTAASBYSM-NILTX transaction must not be nil")
	}
	return listAASIdentifiersBySubmodelIDs(ctx, tx, submodelIdentifiers)
}

type aasIdentifierQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func listAASIdentifiersBySubmodelIDs(ctx context.Context, queryer aasIdentifierQueryer, submodelIdentifiers []string) ([]string, error) {
	if len(submodelIdentifiers) == 0 {
		return nil, nil
	}
	dialect := goqu.Dialect("postgres")
	sqlQuery, args, buildErr := buildListAASIdentifiersBySubmodelIdentifierQuery(&dialect, submodelIdentifiers)
	if buildErr != nil {
		return nil, common.NewInternalServerError("AASREPO-LISTAASBYSM-BUILDSQL " + buildErr.Error())
	}

	rows, queryErr := queryer.QueryContext(ctx, sqlQuery, args...)
	if queryErr != nil {
		return nil, common.NewInternalServerError("AASREPO-LISTAASBYSM-EXECSQL " + queryErr.Error())
	}
	defer func() { _ = rows.Close() }()

	aasIDs := make([]string, 0, 16)
	for rows.Next() {
		var aasID string
		if scanErr := rows.Scan(&aasID); scanErr != nil {
			return nil, common.NewInternalServerError("AASREPO-LISTAASBYSM-SCANROW " + scanErr.Error())
		}
		aasIDs = append(aasIDs, aasID)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, common.NewInternalServerError("AASREPO-LISTAASBYSM-ITERROWS " + rowsErr.Error())
	}

	return aasIDs, nil
}

// DeleteSubmodelReferenceInAssetAdministrationShell removes a submodel reference and checks ABAC visibility.
func (s *AssetAdministrationShellDatabase) DeleteSubmodelReferenceInAssetAdministrationShell(ctx context.Context, aasIdentifier string, submodelIdentifier string) error {
	return s.deleteSubmodelReferenceInAssetAdministrationShellWithTransaction(ctx, nil, aasIdentifier, submodelIdentifier)
}

// DeleteSubmodelReferenceInAssetAdministrationShellInTransaction removes a submodel reference within an existing transaction.
func (s *AssetAdministrationShellDatabase) DeleteSubmodelReferenceInAssetAdministrationShellInTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelIdentifier string) error {
	if tx == nil {
		return common.NewInternalServerError("AASREPO-DELSMREF-NILTX transaction must not be nil")
	}

	return s.deleteSubmodelReferenceInAssetAdministrationShellWithTransaction(ctx, tx, aasIdentifier, submodelIdentifier)
}

func (s *AssetAdministrationShellDatabase) deleteSubmodelReferenceInAssetAdministrationShellWithTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelIdentifier string) error {
	if tx == nil {
		return s.ExecuteInTransaction(
			"AASREPO-DELSMREF-STARTTX",
			"AASREPO-DELSMREF-COMMIT",
			func(tx *sql.Tx) error {
				return s.deleteSubmodelReferenceInAssetAdministrationShellWithTransaction(ctx, tx, aasIdentifier, submodelIdentifier)
			},
		)
	}
	aasDBID, err := lockAssetAdministrationShellMutationTx(ctx, tx, aasIdentifier, "AASREPO-DELSMREF")
	if err != nil {
		return err
	}

	shouldEnforce, enforceErr := shouldEnforceFormula(ctx, "AASREPO-DELSMREF-SHOULDENFORCE")
	if enforceErr != nil {
		return enforceErr
	}
	if shouldEnforce {
		exists, visible, visErr := s.checkAASVisibilityInTx(ctx, tx, aasIdentifier)
		if visErr != nil {
			return visErr
		}
		if !exists {
			return common.NewErrNotFound("AASREPO-DELSMREF-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
		}
		if !visible {
			return common.NewErrDenied("AASREPO-DELSMREF-ABACDENIED deleting this submodel reference is not allowed")
		}
	}
	previousSnapshot, err := s.loadAASHistorySnapshotByDBIDBeforeMutationTx(ctx, tx, aasDBID)
	if err != nil {
		return err
	}
	if err = deleteSubmodelReferenceInAssetAdministrationShellTx(ctx, tx, aasDBID, aasIdentifier, submodelIdentifier); err != nil {
		return err
	}
	if err = touchAAS(ctx, tx, aasIdentifier, conditional.OpUpdate); err != nil {
		return err
	}

	return s.appendRemovedSubmodelReferenceHistoryTx(ctx, tx, aasIdentifier, previousSnapshot, submodelIdentifier)
}

// LockAssetAdministrationShellForUpdateInTransaction locks an existing AAS
// for a mutation in tx and fails with not found when it does not exist.
func (s *AssetAdministrationShellDatabase) LockAssetAdministrationShellForUpdateInTransaction(ctx context.Context, tx *sql.Tx, aasIdentifier string) error {
	if err := lockAASForCreateOrPut(ctx, tx, aasIdentifier); err != nil {
		return err
	}
	_, err := lockExistingAASRow(ctx, tx, aasIdentifier, "AASREPO-LOCKAAS")
	return err
}

func lockAssetAdministrationShellMutationTx(ctx context.Context, tx *sql.Tx, aasIdentifier string, errorPrefix string) (int64, error) {
	if err := history.LockMutationTx(ctx, tx, history.TableAAS, aasIdentifier); err != nil {
		return 0, err
	}
	return lockExistingAASRow(ctx, tx, aasIdentifier, errorPrefix)
}

func lockExistingAASRow(ctx context.Context, tx *sql.Tx, aasIdentifier string, errorPrefix string) (int64, error) {
	aasDBID, err := persistenceutils.GetAssetAdministrationShellDatabaseIDForUpdateContext(ctx, tx, aasIdentifier)
	if err == nil {
		return aasDBID, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return 0, common.NewErrNotFound(errorPrefix + "-AASNOTFOUND Asset Administration Shell with ID '" + aasIdentifier + "' not found")
	}
	return 0, common.NewInternalServerError(errorPrefix + "-GETAASDBID " + err.Error())
}

func deleteSubmodelReferenceInAssetAdministrationShellTx(ctx context.Context, tx *sql.Tx, aasDBID int64, aasIdentifier string, submodelIdentifier string) error {
	dialect := goqu.Dialect("postgres")
	query, args, err := buildFindSubmodelReferenceIDByAASIDAndSubmodelIdentifierQuery(&dialect, aasDBID, submodelIdentifier)
	if err != nil {
		return common.NewInternalServerError("AASREPO-DELSMREF-BUILDFINDREFERENCE " + err.Error())
	}
	var referenceDBID int64
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&referenceDBID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return common.NewErrNotFound("AASREPO-DELSMREF-SMREFNOTFOUND Submodel reference to Submodel with ID '" + submodelIdentifier + "' not found in Asset Administration Shell with ID '" + aasIdentifier + "'")
		}
		return common.NewInternalServerError("AASREPO-DELSMREF-EXECFINDREFERENCE " + err.Error())
	}

	query, args, err = buildDeleteSubmodelReferenceByIDQuery(&dialect, referenceDBID)
	if err != nil {
		return common.NewInternalServerError("AASREPO-DELSMREF-BUILDDELETEREFERENCE " + err.Error())
	}
	if _, err = tx.ExecContext(ctx, query, args...); err != nil {
		return common.NewInternalServerError("AASREPO-DELSMREF-EXECDELETEREFERENCE " + err.Error())
	}
	if err = common.CloseListPositionGaps(ctx, tx, "aas_submodel_reference", "id", "aas_id", aasDBID); err != nil {
		return err
	}
	if err = auth.RecordReBACSubmodelReferencesRemoved(ctx, tx, aasIdentifier, []string{submodelIdentifier}); err != nil {
		return common.NewInternalServerError("AASREPO-DELSMREF-REBACLINK " + err.Error())
	}
	return nil
}

// reconcileAASUpdateTx removes the ReBAC inheritance links of Submodel
// references an AAS update drops and applies the update plan. The links come
// first, because the plan may lock the binary content of a removed thumbnail.
// The plan addresses references by list index, so stored gaps are closed before it.
func reconcileAASUpdateTx(
	ctx context.Context,
	tx *sql.Tx,
	aasDBID int64,
	aasIdentifier string,
	plan aasReconciliationPlan,
	previous types.IAssetAdministrationShell,
	current types.IAssetAdministrationShell,
) error {
	if err := recordRemovedSubmodelReferences(ctx, tx, aasIdentifier, previous.Submodels(), current.Submodels()); err != nil {
		return err
	}
	if plan.hasReferenceMutation() {
		if err := common.CloseListPositionGaps(ctx, tx, "aas_submodel_reference", "id", "aas_id", aasDBID); err != nil {
			return err
		}
	}
	if _, err := executeAASReconciliationStatement(ctx, tx, aasIdentifier, plan); err != nil {
		return err
	}
	return touchAAS(ctx, tx, aasIdentifier, conditional.OpUpdate)
}

// recordRemovedSubmodelReferences removes approved ReBAC inheritance links of
// Submodel references that an AAS update dropped.
func recordRemovedSubmodelReferences(ctx context.Context, tx *sql.Tx, aasIdentifier string, previous []types.IReference, current []types.IReference) error {
	if auth.ReBACStateFromContext(ctx) == nil {
		return nil
	}
	removed := removedIdentifiers(referencedSubmodelIdentifiers(previous), referencedSubmodelIdentifiers(current))
	if err := auth.RecordReBACSubmodelReferencesRemoved(ctx, tx, aasIdentifier, removed); err != nil {
		return common.NewInternalServerError("AASREPO-PUTAAS-REBACLINK " + err.Error())
	}
	return nil
}

// LockRemovedSubmodelReferencesTx locks the ReBAC state of the Submodels whose
// references an import of shells drops. Call it after locking the stored shell
// rows, which keep the stored references unchanged, and before binary content
// and descriptor locks, because deleting a Submodel locks in that order.
//
// Parameters:
//   - ctx: Request context carrying the ReBAC state.
//   - tx: Transaction that holds the locks until it ends.
//   - shells: Shells that replace their stored versions.
//
// Returns:
//   - error: Query build or execution error.
func LockRemovedSubmodelReferencesTx(ctx context.Context, tx *sql.Tx, shells []types.IAssetAdministrationShell) error {
	if auth.ReBACStateFromContext(ctx) == nil || len(shells) == 0 {
		return nil
	}
	stored, err := storedSubmodelReferencesTx(ctx, tx, shells)
	if err != nil {
		return err
	}
	var removed []string
	for _, shell := range shells {
		removed = append(removed, removedIdentifiers(stored[shell.ID()], referencedSubmodelIdentifiers(shell.Submodels()))...)
	}
	if err = auth.LockReBACSubmodels(ctx, tx, removed); err != nil {
		return common.NewInternalServerError("AASREPO-LOCKREMOVEDREFS-REBACLOCK " + err.Error())
	}
	return nil
}

// storedSubmodelReferencesTx returns the referenced identifiers of the stored
// versions of shells by AAS identifier.
func storedSubmodelReferencesTx(ctx context.Context, tx *sql.Tx, shells []types.IAssetAdministrationShell) (map[string][]string, error) {
	aasIdentifiers := make([]string, 0, len(shells))
	for _, shell := range shells {
		aasIdentifiers = append(aasIdentifiers, shell.ID())
	}
	dialect := goqu.Dialect("postgres")
	query, args, err := buildListSubmodelIdentifiersByAASIdentifiersQuery(&dialect, aasIdentifiers)
	if err != nil {
		return nil, common.NewInternalServerError("AASREPO-LISTSMBYAAS-BUILDSQL " + err.Error())
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, common.NewInternalServerError("AASREPO-LISTSMBYAAS-EXECSQL " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	stored := make(map[string][]string, len(shells))
	for rows.Next() {
		var aasIdentifier, submodelIdentifier string
		if err = rows.Scan(&aasIdentifier, &submodelIdentifier); err != nil {
			return nil, common.NewInternalServerError("AASREPO-LISTSMBYAAS-SCANROW " + err.Error())
		}
		stored[aasIdentifier] = append(stored[aasIdentifier], submodelIdentifier)
	}
	if err = rows.Err(); err != nil {
		return nil, common.NewInternalServerError("AASREPO-LISTSMBYAAS-ITERROWS " + err.Error())
	}
	return stored, nil
}

func removedIdentifiers(previous []string, current []string) []string {
	kept := make(map[string]struct{}, len(current))
	for _, identifier := range current {
		kept[identifier] = struct{}{}
	}
	var removed []string
	for _, identifier := range previous {
		if _, stillReferenced := kept[identifier]; !stillReferenced {
			removed = append(removed, identifier)
		}
	}
	return removed
}

func referencedSubmodelIdentifiers(references []types.IReference) []string {
	identifiers := make([]string, 0, len(references))
	for _, reference := range references {
		if reference == nil {
			continue
		}
		for _, key := range reference.Keys() {
			if key.Type() == types.KeyTypesSubmodel {
				identifiers = append(identifiers, key.Value())
			}
		}
	}
	return identifiers
}

type coreAssetAdministrationShellRow struct {
	aasID                 string
	idShort               sql.NullString
	category              sql.NullString
	displayNamePayload    []byte
	descriptionPayload    []byte
	administrationPayload []byte
	edsPayload            []byte
	extensionsPayload     []byte
	derivedFromPayload    []byte
	assetKind             sql.NullInt64
	globalAssetID         sql.NullString
	assetType             sql.NullString
	thumbnailPath         sql.NullString
	thumbnailContentType  sql.NullString
}

func (s *AssetAdministrationShellDatabase) getAssetAdministrationShellMapByDBIDInTransaction(ctx context.Context, tx *sql.Tx, aasDBID int64) (types.IAssetAdministrationShell, error) {
	if tx == nil {
		return nil, common.NewInternalServerError("AASREPO-MAPAAS-NILTX transaction must not be nil")
	}
	return s.getAssetAdministrationShellMapByDBIDWithQueryer(ctx, tx, aasDBID)
}

func (s *AssetAdministrationShellDatabase) getAssetAdministrationShellMapByDBIDWithQueryer(ctx context.Context, db aasDBQueryer, aasDBID int64) (types.IAssetAdministrationShell, error) {
	dialect := goqu.Dialect("postgres")
	collector, collectorErr := buildAASCollector(ctx)
	if collectorErr != nil {
		return nil, collectorErr
	}
	selectExpressions, selectErr := buildCoreAssetAdministrationShellSelectExpressions(ctx, collector, false)
	if selectErr != nil {
		return nil, common.NewInternalServerError("AASREPO-MAPAAS-BUILDMASKS " + selectErr.Error())
	}

	querySQL, queryArgs, buildErr := buildGetAssetAdministrationShellMapByDBIDQueryWithSelect(&dialect, aasDBID, selectExpressions)
	if buildErr != nil {
		return nil, common.NewInternalServerError("AASREPO-MAPAAS-BUILDSQL " + buildErr.Error())
	}

	var row coreAssetAdministrationShellRow

	if queryErr := db.QueryRowContext(ctx, querySQL, queryArgs...).Scan(
		&row.aasID,
		&row.idShort,
		&row.category,
		&row.displayNamePayload,
		&row.descriptionPayload,
		&row.administrationPayload,
		&row.edsPayload,
		&row.extensionsPayload,
		&row.derivedFromPayload,
		&row.assetKind,
		&row.globalAssetID,
		&row.assetType,
		&row.thumbnailPath,
		&row.thumbnailContentType,
	); queryErr != nil {
		if queryErr == sql.ErrNoRows {
			return nil, common.NewErrNotFound("AASREPO-MAPAAS-AASNOTFOUND Asset Administration Shell not found")
		}
		return nil, common.NewInternalServerError("AASREPO-MAPAAS-EXECSQL " + queryErr.Error())
	}

	specificAssetIDs, specificErr := s.readSpecificAssetIDsByAssetInformationID(ctx, db, aasDBID)
	if specificErr != nil {
		return nil, common.NewInternalServerError("AASREPO-MAPAAS-READSPECIFICASSETIDS " + specificErr.Error())
	}

	submodelsByAASID, submodelErr := s.readSubmodelReferencePayloadsByAASDBIDs(ctx, db, []int64{aasDBID})
	if submodelErr != nil {
		return nil, submodelErr
	}

	return buildAssetAdministrationShellFromCoreRow(row, submodelsByAASID[aasDBID], specificAssetIDs, "AASREPO-MAPAAS")
}

func (s *AssetAdministrationShellDatabase) getAssetAdministrationShellMapsByDBIDs(ctx context.Context, db aasDBQueryer, aasDBIDs []int64) ([]types.IAssetAdministrationShell, error) {
	if len(aasDBIDs) == 0 {
		return []types.IAssetAdministrationShell{}, nil
	}
	return s.readAASListMaterializationSequential(ctx, db, aasDBIDs)
}

func (s *AssetAdministrationShellDatabase) readSubmodelReferencePayloadsByAASDBIDs(ctx context.Context, db aasDBQueryer, aasDBIDs []int64) (map[int64][]types.IReference, error) {
	if len(aasDBIDs) == 0 {
		return map[int64][]types.IReference{}, nil
	}

	references, err := descriptors.ReadAASSubmodelReferencesByAASIDs(ctx, db, aasDBIDs)
	if err != nil {
		return nil, common.NewInternalServerError("AASREPO-READSMREFBATCH-READREFERENCES " + err.Error())
	}
	return references, nil
}

func buildAssetAdministrationShellFromCoreRow(row coreAssetAdministrationShellRow, submodels []types.IReference, specificAssetIDs []types.ISpecificAssetID, errorPrefix string) (types.IAssetAdministrationShell, error) {
	aas := types.NewAssetAdministrationShell(row.aasID, buildAssetInformationFromCoreRow(row, specificAssetIDs))

	if row.idShort.Valid && row.idShort.String != "" {
		idShort := row.idShort.String
		aas.SetIDShort(&idShort)
	}
	if row.category.Valid && row.category.String != "" {
		category := row.category.String
		aas.SetCategory(&category)
	}

	displayName, displayErr := parseLangStringNameTypesPayload(row.displayNamePayload, errorPrefix+"-PARSEDISPLAYNAME")
	if displayErr != nil {
		return nil, displayErr
	}
	if len(displayName) > 0 {
		aas.SetDisplayName(displayName)
	}

	description, descriptionErr := parseLangStringTextTypesPayload(row.descriptionPayload, errorPrefix+"-PARSEDESCRIPTION")
	if descriptionErr != nil {
		return nil, descriptionErr
	}
	if len(description) > 0 {
		aas.SetDescription(description)
	}

	administration, administrationErr := parseAdministrativeInformationPayload(row.administrationPayload, errorPrefix+"-PARSEADMINISTRATION")
	if administrationErr != nil {
		return nil, administrationErr
	}
	if administration != nil {
		aas.SetAdministration(administration)
	}

	embeddedDataSpecifications, edsErr := parseEmbeddedDataSpecificationsPayload(row.edsPayload, errorPrefix+"-PARSEEDS")
	if edsErr != nil {
		return nil, edsErr
	}
	if len(embeddedDataSpecifications) > 0 {
		aas.SetEmbeddedDataSpecifications(embeddedDataSpecifications)
	}

	extensions, extensionsErr := parseExtensionsPayload(row.extensionsPayload, errorPrefix+"-PARSEEXTENSIONS")
	if extensionsErr != nil {
		return nil, extensionsErr
	}
	if len(extensions) > 0 {
		aas.SetExtensions(extensions)
	}

	derivedFrom, derivedFromErr := parseReferencePayload(row.derivedFromPayload, errorPrefix+"-PARSEDERIVEDFROM")
	if derivedFromErr != nil {
		return nil, derivedFromErr
	}
	if derivedFrom != nil {
		aas.SetDerivedFrom(derivedFrom)
	}

	if len(submodels) > 0 {
		aas.SetSubmodels(submodels)
	}

	return aas, nil
}

func buildAssetInformationFromCoreRow(row coreAssetAdministrationShellRow, specificAssetIDs []types.ISpecificAssetID) types.IAssetInformation {
	assetInformation := types.NewAssetInformation(resolveAssetKind(row.assetKind))

	if row.globalAssetID.Valid && row.globalAssetID.String != "" {
		globalAssetID := row.globalAssetID.String
		assetInformation.SetGlobalAssetID(&globalAssetID)
	}
	if row.assetType.Valid && row.assetType.String != "" {
		assetType := row.assetType.String
		assetInformation.SetAssetType(&assetType)
	}
	if thumbnail := buildThumbnailResource(row.thumbnailPath, row.thumbnailContentType); thumbnail != nil {
		assetInformation.SetDefaultThumbnail(thumbnail)
	}
	if len(specificAssetIDs) > 0 {
		assetInformation.SetSpecificAssetIDs(specificAssetIDs)
	}

	return assetInformation
}

func resolveAssetKind(assetKind sql.NullInt64) types.AssetKind {
	if !assetKind.Valid {
		return types.AssetKindType
	}

	parsed := types.AssetKind(assetKind.Int64)
	if _, ok := stringification.AssetKindToString(parsed); !ok {
		return types.AssetKindType
	}

	return parsed
}

func buildThumbnailResource(path sql.NullString, contentType sql.NullString) types.IResource {
	if !path.Valid || path.String == "" {
		return nil
	}

	thumbnail := types.NewResource(path.String)
	if contentType.Valid && contentType.String != "" {
		contentTypeValue := contentType.String
		thumbnail.SetContentType(&contentTypeValue)
	}

	return thumbnail
}

func parseJSONPayloadAsArrayOfMaps(payload []byte) ([]map[string]any, error) {
	if len(payload) == 0 {
		return nil, nil
	}

	var values []map[string]any
	if err := json.Unmarshal(payload, &values); err != nil {
		return nil, err
	}
	if len(values) == 0 {
		return nil, nil
	}

	return values, nil
}

func parseJSONPayloadAsMap(payload []byte) (map[string]any, error) {
	if len(payload) == 0 {
		return nil, nil
	}

	var value map[string]any
	if err := json.Unmarshal(payload, &value); err != nil {
		return nil, err
	}
	if len(value) == 0 {
		return nil, nil
	}

	return value, nil
}

func parseLangStringTextTypesPayload(payload []byte, errorPrefix string) ([]types.ILangStringTextType, error) {
	jsonable, err := parseJSONPayloadAsArrayOfMaps(payload)
	if err != nil {
		return nil, common.NewInternalServerError(errorPrefix + " " + err.Error())
	}

	values := make([]types.ILangStringTextType, 0, len(jsonable))
	for _, item := range jsonable {
		parsed, parseErr := jsonization.LangStringTextTypeFromJsonable(item)
		if parseErr != nil {
			return nil, common.NewInternalServerError(errorPrefix + " " + parseErr.Error())
		}
		values = append(values, parsed)
	}

	return values, nil
}

func parseLangStringNameTypesPayload(payload []byte, errorPrefix string) ([]types.ILangStringNameType, error) {
	jsonable, err := parseJSONPayloadAsArrayOfMaps(payload)
	if err != nil {
		return nil, common.NewInternalServerError(errorPrefix + " " + err.Error())
	}

	values := make([]types.ILangStringNameType, 0, len(jsonable))
	for _, item := range jsonable {
		parsed, parseErr := jsonization.LangStringNameTypeFromJsonable(item)
		if parseErr != nil {
			return nil, common.NewInternalServerError(errorPrefix + " " + parseErr.Error())
		}
		values = append(values, parsed)
	}

	return values, nil
}

func parseAdministrativeInformationPayload(payload []byte, errorPrefix string) (types.IAdministrativeInformation, error) {
	jsonable, err := parseJSONPayloadAsMap(payload)
	if err != nil {
		return nil, common.NewInternalServerError(errorPrefix + " " + err.Error())
	}
	if jsonable == nil {
		return nil, nil
	}

	parsed, parseErr := jsonization.AdministrativeInformationFromJsonable(jsonable)
	if parseErr != nil {
		return nil, common.NewInternalServerError(errorPrefix + " " + parseErr.Error())
	}

	return parsed, nil
}

func parseEmbeddedDataSpecificationsPayload(payload []byte, errorPrefix string) ([]types.IEmbeddedDataSpecification, error) {
	jsonable, err := parseJSONPayloadAsArrayOfMaps(payload)
	if err != nil {
		return nil, common.NewInternalServerError(errorPrefix + " " + err.Error())
	}

	values := make([]types.IEmbeddedDataSpecification, 0, len(jsonable))
	for _, item := range jsonable {
		parsed, parseErr := jsonization.EmbeddedDataSpecificationFromJsonable(item)
		if parseErr != nil {
			return nil, common.NewInternalServerError(errorPrefix + " " + parseErr.Error())
		}
		values = append(values, parsed)
	}

	return values, nil
}

func parseExtensionsPayload(payload []byte, errorPrefix string) ([]types.IExtension, error) {
	jsonable, err := parseJSONPayloadAsArrayOfMaps(payload)
	if err != nil {
		return nil, common.NewInternalServerError(errorPrefix + " " + err.Error())
	}

	values := make([]types.IExtension, 0, len(jsonable))
	for _, item := range jsonable {
		parsed, parseErr := jsonization.ExtensionFromJsonable(item)
		if parseErr != nil {
			return nil, common.NewInternalServerError(errorPrefix + " " + parseErr.Error())
		}
		values = append(values, parsed)
	}

	return values, nil
}

func parseReferencePayload(payload []byte, errorPrefix string) (types.IReference, error) {
	jsonable, err := parseJSONPayloadAsMap(payload)
	if err != nil {
		return nil, common.NewInternalServerError(errorPrefix + " " + err.Error())
	}
	if jsonable == nil {
		return nil, nil
	}

	parsed, parseErr := jsonization.ReferenceFromJsonable(jsonable)
	if parseErr != nil {
		return nil, common.NewInternalServerError(errorPrefix + " " + parseErr.Error())
	}

	return parsed, nil
}

// parseSpecificAssetIDSemanticIDPayload parses an optional SpecificAssetID
// semanticId payload and reports whether parsing produced a semanticId.
func parseSpecificAssetIDSemanticIDPayload(payload []byte) (types.IReference, bool, error) {
	if len(payload) == 0 {
		return nil, false, nil
	}

	var jsonable any
	if err := json.Unmarshal(payload, &jsonable); err != nil {
		return nil, false, err
	}

	if jsonable == nil {
		return nil, false, nil
	}

	if jsonableMap, ok := jsonable.(map[string]any); ok && len(jsonableMap) == 0 {
		return nil, false, nil
	}

	if jsonableSlice, ok := jsonable.([]any); ok && len(jsonableSlice) == 0 {
		return nil, false, nil
	}

	parsedReference, err := jsonization.ReferenceFromJsonable(jsonable)
	if err != nil {
		return nil, false, err
	}

	return parsedReference, true, nil
}

// readSpecificAssetIDsByAssetInformationID reads and enriches specificAssetIds for an assetInformation record.
func (s *AssetAdministrationShellDatabase) readSpecificAssetIDsByAssetInformationID(ctx context.Context, db aasDBQueryer, assetInformationID int64) ([]types.ISpecificAssetID, error) {
	dialect := goqu.Dialect("postgres")
	queryDS := buildReadSpecificAssetIDsByAssetInformationIDDataset(&dialect, assetInformationID)
	collector, collectorErr := buildAASCollector(ctx)
	if collectorErr != nil {
		return nil, collectorErr
	}
	collector.AllowInlineAliases(
		common.AliasSpecificAssetID,
		common.AliasExternalSubjectReference,
		common.AliasExternalSubjectReferenceKey,
	)
	collector.SetRootJoinKey(common.AliasSpecificAssetID, common.ColAssetInformationID)
	queryDS, filterErr := auth.AddFilterQueryFromContext(ctx, queryDS, "$aas#assetInformation.specificAssetIds[]", collector)
	if filterErr != nil {
		return nil, common.NewInternalServerError("AASREPO-READSPECIFIC-ABACFILTERS " + filterErr.Error())
	}

	querySQL, queryArgs, buildErr := queryDS.Prepared(true).ToSQL()
	if buildErr != nil {
		return nil, common.NewInternalServerError("AASREPO-READSPECIFIC-BUILDSQL " + buildErr.Error())
	}

	rows, queryErr := db.QueryContext(ctx, querySQL, queryArgs...)
	if queryErr != nil {
		return nil, common.NewInternalServerError("AASREPO-READSPECIFIC-EXECSQL " + queryErr.Error())
	}
	defer func() {
		_ = rows.Close()
	}()

	type specificAssetRow struct {
		id                int64
		name              string
		value             string
		semanticIDPayload []byte
	}

	rowData := make([]specificAssetRow, 0)
	ids := make([]int64, 0)
	for rows.Next() {
		var row specificAssetRow
		if scanErr := rows.Scan(&row.id, &row.name, &row.value, &row.semanticIDPayload); scanErr != nil {
			return nil, common.NewInternalServerError("AASREPO-READSPECIFIC-SCANROW " + scanErr.Error())
		}
		rowData = append(rowData, row)
		ids = append(ids, row.id)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, common.NewInternalServerError("AASREPO-READSPECIFIC-ITERROWS " + rowsErr.Error())
	}

	if len(rowData) == 0 {
		return []types.ISpecificAssetID{}, nil
	}

	externalSubjectByID, extErr := descriptors.ReadSpecificAssetExternalSubjectReferencesBySpecificAssetIDs(ctx, db, ids)
	if extErr != nil {
		return nil, extErr
	}

	supplementalByID, suppErr := descriptors.ReadSpecificAssetSupplementalSemanticReferencesBySpecificAssetIDs(ctx, db, ids)
	if suppErr != nil {
		return nil, suppErr
	}

	result := make([]types.ISpecificAssetID, 0, len(rowData))
	for _, row := range rowData {
		specificAssetID := types.NewSpecificAssetID(row.name, row.value)

		semanticID, hasSemanticID, parseErr := parseSpecificAssetIDSemanticIDPayload(row.semanticIDPayload)
		if parseErr != nil {
			return nil, common.NewInternalServerError("AASREPO-READSPECIFIC-PARSESEMANTIC " + parseErr.Error())
		}
		if hasSemanticID {
			specificAssetID.SetSemanticID(semanticID)
		}

		specificAssetID.SetExternalSubjectID(externalSubjectByID[row.id])
		specificAssetID.SetSupplementalSemanticIDs(supplementalByID[row.id])
		result = append(result, specificAssetID)
	}

	return result, nil
}
