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

package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	commonmodel "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
)

// AppendVersionTx appends a versioned history row for identifier inside tx.
//
// The supplied snapshot must already represent the complete entity state after
// the mutation. Depending on ActiveConfig().FullSnapshotInterval and payload
// size, the row stores either a full snapshot checkpoint or an RFC 6902 diff
// against the latest reconstructed version. The function takes an advisory
// transaction lock per history table and identifier so concurrent mutations of
// the same entity keep a deterministic row-hash chain.
//
// Parameters:
//   - ctx: Request context. Audit metadata stored with ContextWithAudit is
//     persisted with the history row.
//   - tx: Active SQL transaction used for locking and inserts.
//   - table: History table name, for example TableAAS or TableSubmodel.
//   - identifier: Stable entity identifier stored in the history table.
//   - changeType: ChangeCreated, ChangeUpdated, or ChangeDeleted.
//   - previousSnapshot: Complete entity snapshot immediately before the mutation.
//     It is required for updates and deletions when evidence is enabled.
//   - snapshot: Complete entity snapshot after the mutation.
//   - deleted: True when the row represents a deletion tombstone.
//
// Returns:
//   - error: nil when history is disabled or the row was appended; otherwise a
//     coded BaSyx error describing validation, restore, hash, or database
//     failures.
//
// Example:
//
//	snapshot := map[string]any{"id": aasID, "modelType": "AssetAdministrationShell"}
//	err := AppendVersionTx(ctx, tx, TableAAS, aasID, ChangeUpdated, previousSnapshot, snapshot, false)
//	if err != nil {
//		return err
//	}
func AppendVersionTx(ctx context.Context, tx *sql.Tx, table string, identifier string, changeType string, previousSnapshot map[string]any, snapshot map[string]any, deleted bool) error {
	return appendVersionTx(ctx, tx, table, identifier, changeType, previousSnapshot, snapshot, deleted, false)
}

// AppendAcknowledgedVersionTx appends a history row for a write that was
// accepted without changing any persisted content, such as a PUT whose
// reconciliation plan had no live mutation.
//
// It records exactly the same history row as AppendVersionTx, preserving the
// audit trail that the write was accepted. The difference is the mutation
// handed to the sink: it is marked Acknowledged, so sinks that report content
// changes (Event Feed) skip it instead of emitting a phantom update.
func AppendAcknowledgedVersionTx(ctx context.Context, tx *sql.Tx, table string, identifier string, changeType string, previousSnapshot map[string]any, snapshot map[string]any, deleted bool) error {
	return appendVersionTx(ctx, tx, table, identifier, changeType, previousSnapshot, snapshot, deleted, true)
}

func appendVersionTx(ctx context.Context, tx *sql.Tx, table string, identifier string, changeType string, previousSnapshot map[string]any, snapshot map[string]any, deleted bool, acknowledged bool) error {
	if err := notifyMutationSink(ctx, tx, Mutation{
		Table:            table,
		Identifier:       identifier,
		ChangeType:       changeType,
		PreviousSnapshot: previousSnapshot,
		Snapshot:         snapshot,
		Deleted:          deleted,
		Acknowledged:     acknowledged,
	}); err != nil {
		return err
	}

	cfg := ActiveConfig()
	if cfg.Mode == ModeOff && !cfg.EvidenceEnabled {
		return nil
	}

	if err := validateAppendInputs(tx, identifier); err != nil {
		return err
	}
	if err := lockIdentifierTx(ctx, tx, table, identifier); err != nil {
		return err
	}
	if cfg.EvidenceEnabled {
		return appendVersionWithEvidenceTx(ctx, tx, table, identifier, changeType, previousSnapshot, snapshot, deleted, cfg)
	}
	if cfg.FullSnapshotInterval == DefaultFullSnapshotInterval {
		previousHash, hashErr := latestRowHashTx(ctx, tx, table, identifier)
		if hashErr != nil {
			return hashErr
		}
		return appendSnapshotVersionWithPreviousHashTx(ctx, tx, table, identifier, changeType, snapshot, deleted, previousHash, cfg)
	}
	latest, err := latestVersionTx(ctx, tx, table, identifier)
	if err != nil && !common.IsErrNotFound(err) {
		return err
	}
	if common.IsErrNotFound(err) {
		return appendVersionWithLatestTx(ctx, tx, table, identifier, changeType, snapshot, deleted, nil, cfg)
	}
	return appendVersionWithLatestTx(ctx, tx, table, identifier, changeType, snapshot, deleted, &latest, cfg)
}

// AppendMutatedVersionTx applies mutate to a complete previous snapshot and appends the result.
//
// Use this helper for scoped updates where the caller has changed only a nested
// portion of an entity. Evidence-enabled callers provide the complete live
// pre-mutation snapshot; history-only callers may pass nil and restore the
// latest stored version. The derived version uses the same rules as AppendVersionTx.
//
// Parameters:
//   - ctx: Request context. Audit metadata stored with ContextWithAudit is
//     persisted with the history row.
//   - tx: Active SQL transaction used for locking, restoring, and appending.
//   - table: History table name, for example TableAAS or TableSubmodel.
//   - identifier: Stable entity identifier whose latest snapshot is restored.
//   - changeType: ChangeCreated, ChangeUpdated, or ChangeDeleted.
//   - previousSnapshot: Complete entity snapshot immediately before the mutation.
//   - mutate: Function that mutates a copy of previousSnapshot in place.
//
// Returns:
//   - error: nil when history is disabled or the row was appended; otherwise a
//     coded BaSyx error describing missing history, mutation, restore, hash, or
//     database failures.
//
// Example:
//
//	err := AppendMutatedVersionTx(ctx, tx, TableSubmodel, submodelID, ChangeUpdated, previousSnapshot, func(snapshot map[string]any) error {
//		return AppendSnapshotArrayItem(snapshot, "submodelElements", element)
//	})
//	if err != nil {
//		return err
//	}
func AppendMutatedVersionTx(ctx context.Context, tx *sql.Tx, table string, identifier string, changeType string, previousSnapshot map[string]any, mutate SnapshotMutator) error {
	cfg := ActiveConfig()
	if mutate == nil {
		return common.NewInternalServerError("HISTORY-MUTATE-NILMUTATOR snapshot mutator must not be nil")
	}

	if cfg.Mode == ModeOff && !cfg.EvidenceEnabled {
		return notifyMutatedSnapshot(ctx, tx, table, identifier, changeType, previousSnapshot, mutate)
	}

	if err := validateAppendInputs(tx, identifier); err != nil {
		return err
	}
	if err := lockIdentifierTx(ctx, tx, table, identifier); err != nil {
		return err
	}

	if cfg.EvidenceEnabled {
		return appendMutatedEvidenceVersionTx(ctx, tx, table, identifier, changeType, previousSnapshot, mutate, cfg)
	}

	latest, err := latestVersionTx(ctx, tx, table, identifier)
	if err != nil {
		return err
	}
	mutationBase := &latest
	if !snapshotBelongsTo(latest.snapshot, identifier) {
		return common.NewErrNotFound("HISTORY-MUTATE-OTHERID latest historical version belongs to another identifier")
	}
	if mutationBase.deleted {
		return common.NewErrNotFound("HISTORY-MUTATE-DELETED latest historical version is deleted")
	}
	currentSnapshot, err := cloneSnapshotMap(mutationBase.snapshot)
	if err != nil {
		return err
	}
	if err = mutate(currentSnapshot); err != nil {
		return err
	}
	if err = notifyMutationSink(ctx, tx, Mutation{
		Table:            table,
		Identifier:       identifier,
		ChangeType:       changeType,
		PreviousSnapshot: previousSnapshot,
		Snapshot:         currentSnapshot,
		Deleted:          false,
	}); err != nil {
		return err
	}
	return appendVersionWithLatestTx(ctx, tx, table, identifier, changeType, currentSnapshot, false, mutationBase, cfg)
}

func appendMutatedEvidenceVersionTx(ctx context.Context, tx *sql.Tx, table, identifier, changeType string, previousSnapshot map[string]any, mutate SnapshotMutator, cfg Config) error {
	if previousSnapshot == nil {
		return common.NewInternalServerError("HISTORY-EVIDENCE-PREVIOUS-MISSING complete pre-mutation snapshot is required")
	}
	currentSnapshot, cloneErr := cloneSnapshotMap(previousSnapshot)
	if cloneErr != nil {
		return cloneErr
	}
	if err := mutate(currentSnapshot); err != nil {
		return err
	}
	if err := notifyMutationSink(ctx, tx, Mutation{
		Table:            table,
		Identifier:       identifier,
		ChangeType:       changeType,
		PreviousSnapshot: previousSnapshot,
		Snapshot:         currentSnapshot,
		Deleted:          false,
	}); err != nil {
		return err
	}
	return appendVersionWithEvidenceTx(ctx, tx, table, identifier, changeType, previousSnapshot, currentSnapshot, false, cfg)
}

func notifyMutatedSnapshot(ctx context.Context, tx *sql.Tx, table, identifier, changeType string, previousSnapshot map[string]any, mutate SnapshotMutator) error {
	if tx == nil || previousSnapshot == nil {
		return nil
	}
	currentSnapshot, err := cloneSnapshotMap(previousSnapshot)
	if err != nil {
		return err
	}
	if err = mutate(currentSnapshot); err != nil {
		return err
	}
	return notifyMutationSink(ctx, tx, Mutation{
		Table:            table,
		Identifier:       identifier,
		ChangeType:       changeType,
		PreviousSnapshot: previousSnapshot,
		Snapshot:         currentSnapshot,
		Deleted:          false,
	})
}

func appendVersionWithEvidenceTx(ctx context.Context, tx *sql.Tx, table string, identifier string, changeType string, previousSnapshot map[string]any, snapshot map[string]any, deleted bool, cfg Config) error {
	evidenceState, err := loadMutationEvidenceStateTx(ctx, tx, table, identifier)
	if err != nil {
		return err
	}
	return appendVersionWithEvidenceStateTx(ctx, tx, table, identifier, changeType, previousSnapshot, snapshot, deleted, cfg, evidenceState)
}

func appendVersionWithEvidenceStateTx(ctx context.Context, tx *sql.Tx, table string, identifier string, changeType string, previousSnapshot map[string]any, snapshot map[string]any, deleted bool, cfg Config, evidenceState *commonmodel.MutationEvidenceState) error {
	previousVersion, err := evidencePreviousVersion(previousSnapshot, changeType, evidenceState)
	if err != nil {
		return err
	}
	var payloadPrevious *latestVersion
	sequence := int64(1)
	previousEvidenceHash := ""
	if evidenceState != nil {
		payloadPrevious = previousVersion
		sequence = evidenceState.LastSequence + 1
		previousEvidenceHash = evidenceState.LastEventHash
	}
	evidencePayload, err := buildHistoryPayload(snapshot, payloadPrevious, cfg)
	if err != nil {
		return err
	}
	effectiveDiff, err := buildEffectiveDiff(snapshot, previousVersion)
	if err != nil {
		return err
	}
	now := databaseTimestamp(time.Now())
	historyID := int64(0)
	historyRowHash := ""
	if cfg.Mode != ModeOff {
		historyLatest, latestErr := latestVersionTx(ctx, tx, table, identifier)
		if latestErr != nil && !common.IsErrNotFound(latestErr) {
			return latestErr
		}
		var latestPtr *latestVersion
		if latestErr == nil {
			latestPtr = &historyLatest
		}
		historyPayload, payloadErr := buildHistoryPayload(snapshot, latestPtr, cfg)
		if payloadErr != nil {
			return payloadErr
		}
		previousHistoryHash := ""
		if latestPtr != nil {
			previousHistoryHash = latestPtr.rowHash
		}
		historyCfg := cfg
		historyCfg.EvidenceEnabled = false
		if err = insertHistoryVersionTx(ctx, tx, historyVersionInsert{
			table: table, identifier: identifier, changeType: changeType, snapshot: snapshot,
			deleted: deleted, payload: historyPayload, effectiveDiff: effectiveDiff,
			previousHash: previousHistoryHash, cfg: historyCfg,
		}); err != nil {
			return err
		}
		historyID, historyRowHash, err = latestHistoryIdentityTx(ctx, tx, table, identifier)
		if err != nil {
			return err
		}
	}
	eventsSinceSnapshot := 0
	if evidencePayload.payloadType == PayloadTypeDiff && evidenceState != nil {
		eventsSinceSnapshot = evidenceState.EventsSinceSnapshot + 1
	}
	_, err = publishMutationEvidenceTx(ctx, tx, cfg, mutationEvidenceWrite{
		table: table, identifier: identifier, changeType: changeType, snapshot: snapshot,
		deleted: deleted, payload: evidencePayload, effectiveDiff: effectiveDiff,
		previousHash: previousEvidenceHash, sequence: sequence, now: now,
		historyID: historyID, historyRowHash: historyRowHash,
		eventsSinceSnapshot: eventsSinceSnapshot,
	})
	return err
}

func evidencePreviousVersion(previousSnapshot map[string]any, changeType string, state *commonmodel.MutationEvidenceState) (*latestVersion, error) {
	if changeType == ChangeCreated {
		return nil, nil
	}
	if previousSnapshot == nil {
		return nil, common.NewInternalServerError("HISTORY-EVIDENCE-PREVIOUS-MISSING complete pre-mutation snapshot is required")
	}
	previous := &latestVersion{snapshot: previousSnapshot}
	if state == nil {
		return previous, nil
	}
	matches, err := matchesEvidenceHead(previousSnapshot, state)
	if err != nil {
		return nil, err
	}
	if !matches {
		return nil, common.NewInternalServerError("HISTORY-EVIDENCE-PREVIOUS-MISMATCH pre-mutation snapshot does not match the committed evidence head")
	}
	previous.rowHash = state.LastEventHash
	previous.rowsSinceSnapshot = state.EventsSinceSnapshot
	return previous, nil
}

// MatchesEvidenceHeadTx reports whether snapshot has the content of the latest
// evidence event of an entity. It returns true when evidence is disabled or the
// entity has no evidence yet, because a mutation then accepts any snapshot.
//
// Parameters:
//   - ctx: Request context used for the query.
//   - tx: Active SQL transaction that holds the mutation lock of the entity.
//   - table: History table identifying the entity kind.
//   - identifier: Stable entity identifier.
//   - snapshot: Complete entity snapshot to compare.
//
// Returns:
//   - bool: Whether a mutation accepts snapshot as its previous snapshot.
//   - error: Validation, query, or hash error.
func MatchesEvidenceHeadTx(ctx context.Context, tx *sql.Tx, table string, identifier string, snapshot map[string]any) (bool, error) {
	if !ActiveConfig().EvidenceEnabled {
		return true, nil
	}
	if err := validateAppendInputs(tx, identifier); err != nil {
		return false, err
	}
	state, err := loadMutationEvidenceStateTx(ctx, tx, table, identifier)
	if err != nil || state == nil {
		return err == nil, err
	}
	return matchesEvidenceHead(snapshot, state)
}

func matchesEvidenceHead(snapshot map[string]any, state *commonmodel.MutationEvidenceState) (bool, error) {
	snapshotHash, err := CanonicalJSONHash(snapshot)
	if err != nil {
		return false, common.NewInternalServerError("HISTORY-EVIDENCE-PREVIOUS-HASH " + err.Error())
	}
	return strings.EqualFold(snapshotHash, state.LastContentHash), nil
}

func latestHistoryIdentityTx(ctx context.Context, tx *sql.Tx, table string, identifier string) (int64, string, error) {
	query, args, err := goqu.From(table).
		Select("history_id", "row_hash").
		Where(goqu.C("identifier").Eq(identifier)).
		Order(goqu.C("history_id").Desc()).Limit(1).ToSQL()
	if err != nil {
		return 0, "", common.NewInternalServerError("HISTORY-EVIDENCE-HISTORYLINK-BUILD " + err.Error())
	}
	var historyID int64
	var rowHash sql.NullString
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&historyID, &rowHash); err != nil {
		return 0, "", common.NewInternalServerError("HISTORY-EVIDENCE-HISTORYLINK-QUERY " + err.Error())
	}
	return historyID, rowHash.String, nil
}

func validateAppendInputs(tx *sql.Tx, identifier string) error {
	if tx == nil {
		return common.NewInternalServerError("HISTORY-APPEND-NILTX transaction must not be nil")
	}
	if strings.TrimSpace(identifier) == "" {
		return common.NewErrBadRequest("HISTORY-APPEND-EMPTYID identifier must not be empty")
	}
	return nil
}

// LockMutationTx serializes mutations recorded by history, evidence or a
// mutation sink. Call it before reading the pre-mutation snapshot and before
// locking any row of the entity, because appending history takes the same lock.
// The transaction keeps the lock through the live-model change and all
// dependent event writes.
func LockMutationTx(ctx context.Context, tx *sql.Tx, table string, identifier string) error {
	if !MutationRecordingEnabled() {
		return nil
	}
	if err := validateAppendInputs(tx, identifier); err != nil {
		return err
	}
	return lockIdentifierTx(ctx, tx, table, identifier)
}

// AcquireMutationLocksTx takes the entity locks of identifiers in stable order
// whether or not history is recorded. A transaction that writes several
// entities takes them before its first write, so concurrent transactions over
// overlapping entities wait for each other instead of deadlocking on row locks.
// The locks use the keys of LockMutationTx, so later per-entity locks in the
// same transaction are reentrant.
//
// Parameters:
//   - ctx: Context used for the lock statements.
//   - tx: Transaction that holds the locks until it ends.
//   - table: History table identifying the entity kind.
//   - identifiers: Entity identifiers; duplicates are locked once.
//
// Returns:
//   - error: Validation or lock execution error.
func AcquireMutationLocksTx(ctx context.Context, tx *sql.Tx, table string, identifiers []string) error {
	ordered := make([]string, 0, len(identifiers))
	for _, identifier := range identifiers {
		if err := validateAppendInputs(tx, identifier); err != nil {
			return err
		}
		// Lock keys ignore outer spaces, so the order has to ignore them too.
		ordered = append(ordered, strings.TrimSpace(identifier))
	}
	sort.Strings(ordered)
	for index, identifier := range ordered {
		if index > 0 && identifier == ordered[index-1] {
			continue
		}
		if err := lockIdentifierTx(ctx, tx, table, identifier); err != nil {
			return err
		}
	}
	return nil
}

func appendVersionWithLatestTx(ctx context.Context, tx *sql.Tx, table string, identifier string, changeType string, snapshot map[string]any, deleted bool, latest *latestVersion, cfg Config) error {
	payload, err := buildHistoryPayload(snapshot, latest, cfg)
	if err != nil {
		return err
	}
	previousHash := ""
	if latest != nil {
		previousHash = latest.rowHash
	}
	effectiveDiff, err := buildEffectiveDiff(snapshot, latest)
	if err != nil {
		return err
	}
	return insertHistoryVersionTx(ctx, tx, historyVersionInsert{
		table:         table,
		identifier:    identifier,
		changeType:    changeType,
		snapshot:      snapshot,
		deleted:       deleted,
		payload:       payload,
		effectiveDiff: effectiveDiff,
		previousHash:  previousHash,
		cfg:           cfg,
	})
}

func appendSnapshotVersionWithPreviousHashTx(ctx context.Context, tx *sql.Tx, table string, identifier string, changeType string, snapshot map[string]any, deleted bool, previousHash string, cfg Config) error {
	payload, err := buildSnapshotPayload(snapshot)
	if err != nil {
		return err
	}
	return insertHistoryVersionTx(ctx, tx, historyVersionInsert{
		table:        table,
		identifier:   identifier,
		changeType:   changeType,
		snapshot:     snapshot,
		deleted:      deleted,
		payload:      payload,
		previousHash: previousHash,
		cfg:          cfg,
	})
}

type historyVersionInsert struct {
	table         string
	identifier    string
	changeType    string
	snapshot      map[string]any
	deleted       bool
	payload       historyPayload
	effectiveDiff []map[string]any
	previousHash  string
	cfg           Config
}

func insertHistoryVersionTx(ctx context.Context, tx *sql.Tx, version historyVersionInsert) error {
	payloadTable, err := historyPayloadTable(version.table)
	if err != nil {
		return err
	}
	now := databaseTimestamp(time.Now())
	contentHash, err := CanonicalJSONHash(version.snapshot)
	if err != nil {
		return common.NewInternalServerError("HISTORY-APPEND-CONTENTHASH " + err.Error())
	}
	audit := FromContext(ctx)
	event := ChangeEvent{
		EntityType:          version.table,
		Identifier:          version.identifier,
		ChangeType:          version.changeType,
		Timestamp:           now,
		Snapshot:            version.snapshot,
		Deleted:             version.deleted,
		PayloadType:         version.payload.payloadType,
		ContentHash:         contentHash,
		PayloadHash:         version.payload.hash,
		PreviousHash:        version.previousHash,
		RequestID:           audit.RequestID,
		CorrelationID:       audit.CorrelationID,
		ActorSubject:        audit.ActorSubject,
		ActorIssuer:         audit.ActorIssuer,
		ClientID:            audit.ClientID,
		AuthorizationResult: audit.AuthorizationResult,
		PolicyID:            audit.PolicyID,
		MatchedRuleID:       audit.MatchedRuleID,
		SourceIP:            audit.SourceIP,
		UserAgent:           audit.UserAgent,
		Operation:           audit.Operation,
		Endpoint:            audit.Endpoint,
		HTTPMethod:          audit.HTTPMethod,
	}
	rowHash, err := ComputeHistoryRowHash(event)
	if err != nil {
		return common.NewInternalServerError("HISTORY-APPEND-ROWHASH " + err.Error())
	}
	event.RowHash = rowHash
	createdAt, updatedAt := administrationTimestamps(version.snapshot)
	insertQuery, insertArgs, err := goqu.Insert(version.table).Rows(goqu.Record{
		"identifier":                     version.identifier,
		"change_type":                    version.changeType,
		"deleted":                        version.deleted,
		"valid_from":                     now,
		"operation_time":                 now,
		"administration_created_at_text": createdAt,
		"administration_updated_at_text": updatedAt,
		"administration_created_at":      nullableTimestamp(createdAt),
		"administration_updated_at":      nullableTimestamp(updatedAt),
		"payload_type":                   version.payload.payloadType,
		"content_hash":                   contentHash,
		"payload_hash":                   version.payload.hash,
		"previous_hash":                  version.previousHash,
		"row_hash":                       rowHash,
		"actor_subject":                  audit.ActorSubject,
		"actor_issuer":                   audit.ActorIssuer,
		"client_id":                      audit.ClientID,
		"authorization_result":           audit.AuthorizationResult,
		"policy_id":                      audit.PolicyID,
		"matched_rule_id":                audit.MatchedRuleID,
		"request_id":                     audit.RequestID,
		"correlation_id":                 audit.CorrelationID,
		"source_ip":                      nullableINET(audit.SourceIP),
		"user_agent":                     audit.UserAgent,
		"operation":                      audit.Operation,
		"endpoint":                       audit.Endpoint,
		"http_method":                    audit.HTTPMethod,
	}).Returning(goqu.C("history_id")).ToSQL()
	if err != nil {
		return common.NewInternalServerError("HISTORY-APPEND-BUILDINSERT " + err.Error())
	}
	var historyID int64
	if err = tx.QueryRowContext(ctx, insertQuery, insertArgs...).Scan(&historyID); err != nil {
		return common.NewInternalServerError("HISTORY-APPEND-EXECINSERT " + err.Error())
	}
	payloadRecord := goqu.Record{
		"history_id": historyID,
	}
	if version.payload.payloadType == PayloadTypeSnapshot {
		payloadRecord["snapshot"] = goqu.L("?::jsonb", string(version.payload.json))
	} else {
		payloadRecord["diff"] = goqu.L("?::jsonb", string(version.payload.json))
	}
	payloadQuery, payloadArgs, err := goqu.Insert(payloadTable).Rows(payloadRecord).ToSQL()
	if err != nil {
		return common.NewInternalServerError("HISTORY-APPEND-BUILDPAYLOADINSERT " + err.Error())
	}
	if _, err = tx.ExecContext(ctx, payloadQuery, payloadArgs...); err != nil {
		return common.NewInternalServerError("HISTORY-APPEND-EXECPAYLOADINSERT " + err.Error())
	}
	return publishHistoryEventEvidenceTx(ctx, tx, version.cfg, version.table, historyID, event, version.payload, version.effectiveDiff, createdAt, updatedAt)
}

func lockIdentifierTx(ctx context.Context, tx *sql.Tx, table string, identifier string) error {
	query, args, err := buildLockIdentifierQuery(table, identifier)
	if err != nil {
		return common.NewInternalServerError("HISTORY-LOCK-BUILDSQL " + err.Error())
	}
	if _, err = tx.ExecContext(ctx, query, args...); err != nil {
		return common.NewInternalServerError("HISTORY-LOCK-EXECSQL " + err.Error())
	}
	return nil
}

func buildLockIdentifierQuery(table string, identifier string) (string, []any, error) {
	return common.PostgreSQLIdentifierLocks(table, identifier).Prepared(true).ToSQL()
}

func latestRowHashTx(ctx context.Context, tx *sql.Tx, table string, identifier string) (string, error) {
	query, args, err := goqu.From(table).
		Select(goqu.C("row_hash")).
		Where(goqu.C("identifier").Eq(identifier)).
		Order(goqu.C("history_id").Desc()).
		Limit(1).
		ToSQL()
	if err != nil {
		return "", common.NewInternalServerError("HISTORY-HASH-BUILDPREVIOUS " + err.Error())
	}
	var previousHash sql.NullString
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&previousHash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		return "", common.NewInternalServerError("HISTORY-HASH-READPREVIOUS " + err.Error())
	}
	return previousHash.String, nil
}

func buildHistoryPayload(snapshot map[string]any, latest *latestVersion, cfg Config) (historyPayload, error) {
	if latest == nil || cfg.FullSnapshotInterval == DefaultFullSnapshotInterval || latest.rowsSinceSnapshot >= cfg.FullSnapshotInterval {
		return buildSnapshotPayload(snapshot)
	}
	patch, diffJSON, err := buildDiffPayloadJSON(latest.snapshot, snapshot)
	if err != nil {
		return historyPayload{}, err
	}
	snapshotJSON, err := json.Marshal(snapshot)
	if err != nil {
		return historyPayload{}, common.NewInternalServerError("HISTORY-APPEND-MARSHALSNAPSHOT " + err.Error())
	}
	if len(diffJSON) >= len(snapshotJSON) {
		return buildSnapshotPayloadWithJSON(snapshot, snapshotJSON)
	}
	return buildDiffPayloadWithJSON(patch, diffJSON)
}

func buildDiffPayloadJSON(base map[string]any, snapshot map[string]any) ([]map[string]any, []byte, error) {
	patch, err := BuildJSONPatch(base, snapshot)
	if err != nil {
		return nil, nil, common.NewInternalServerError("HISTORY-APPEND-BUILDDIFF " + err.Error())
	}
	payloadJSON, err := json.Marshal(patch)
	if err != nil {
		return nil, nil, common.NewInternalServerError("HISTORY-APPEND-MARSHALDIFF " + err.Error())
	}
	return patch, payloadJSON, nil
}

func buildDiffPayloadWithJSON(patch []map[string]any, payloadJSON []byte) (historyPayload, error) {
	payloadHash, err := CanonicalJSONHash(patch)
	if err != nil {
		return historyPayload{}, common.NewInternalServerError("HISTORY-APPEND-DIFFHASH " + err.Error())
	}
	return historyPayload{payloadType: PayloadTypeDiff, json: payloadJSON, hash: payloadHash}, nil
}

func buildEffectiveDiff(snapshot map[string]any, latest *latestVersion) ([]map[string]any, error) {
	base := map[string]any{}
	if latest != nil {
		base = latest.snapshot
	}
	patch, err := BuildJSONPatch(base, snapshot)
	if err != nil {
		return nil, common.NewInternalServerError("HISTORY-APPEND-EFFECTIVEDIFF " + err.Error())
	}
	return patch, nil
}

func buildSnapshotPayload(snapshot map[string]any) (historyPayload, error) {
	payloadJSON, err := json.Marshal(snapshot)
	if err != nil {
		return historyPayload{}, common.NewInternalServerError("HISTORY-APPEND-MARSHALSNAPSHOT " + err.Error())
	}
	return buildSnapshotPayloadWithJSON(snapshot, payloadJSON)
}

func buildSnapshotPayloadWithJSON(snapshot map[string]any, payloadJSON []byte) (historyPayload, error) {
	payloadHash, err := CanonicalJSONHash(snapshot)
	if err != nil {
		return historyPayload{}, common.NewInternalServerError("HISTORY-APPEND-SNAPSHOTHASH " + err.Error())
	}
	return historyPayload{payloadType: PayloadTypeSnapshot, json: payloadJSON, hash: payloadHash}, nil
}

func cloneSnapshotMap(snapshot map[string]any) (map[string]any, error) {
	cloned, err := cloneJSONValue(snapshot)
	if err != nil {
		return nil, common.NewInternalServerError("HISTORY-MUTATE-CLONESNAPSHOT " + err.Error())
	}
	result, ok := cloned.(map[string]any)
	if !ok {
		return nil, common.NewInternalServerError("HISTORY-MUTATE-CLONESNAPSHOTTYPE cloned snapshot must be an object")
	}
	return result, nil
}

func administrationTimestamps(snapshot map[string]any) (string, string) {
	administration, ok := snapshot["administration"].(map[string]any)
	if !ok {
		return "", ""
	}
	created, _ := administration["createdAt"].(string)
	updated, _ := administration["updatedAt"].(string)
	return created, updated
}

func nullableINET(value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return goqu.L("?::inet", value)
}

func nullableTimestamp(value string) any {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	parsed, err := common.ParseISO8601DateTime(value)
	if err != nil {
		return nil
	}
	return parsed.UTC()
}
