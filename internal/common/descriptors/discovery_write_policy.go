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
// Author: Martin Stemmer ( Fraunhofer IESE )

package descriptors

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
)

// AuthorizeDiscoveryDeleteTx verifies the policy against the locked Discovery entry
// before any relationships or links are removed.
func AuthorizeDiscoveryDeleteTx(ctx context.Context, tx *sql.Tx, aasID string) error {
	if err := LockAdministrationShellDescriptorsTx(ctx, tx, aasID); err != nil {
		return err
	}
	unrestricted := auth.GetQueryFilter(ctx) == nil || auth.HasUnrestrictedFormulaForRight(ctx, grammar.RightsEnumDELETE)
	// Relationship cleanup and deletion must refer to the same locked owner.
	if unrestricted && auth.ReBACStateFromContext(ctx) == nil {
		return nil
	}
	d := goqu.Dialect(common.Dialect)
	owner := goqu.T(common.TblAASIdentifier)
	lock := d.From(owner).Select(owner.Col(common.ColID)).Where(owner.Col("aasid").Eq(aasID)).ForUpdate(goqu.Wait)
	var id int64
	if err := scanDiscoveryRow(ctx, tx, lock, &id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return common.NewErrNotFound("DISC-DELETE-ABSENT Discovery entry not found")
		}
		return fmt.Errorf("DISC-DELETE-LOCK: %w", err)
	}
	if unrestricted {
		return nil
	}
	collector, err := grammar.NewResolvedFieldPathCollectorForRoot(grammar.CollectorRootBD)
	if err != nil {
		return fmt.Errorf("DISC-DELETE-COLLECTOR: %w", err)
	}
	ds := d.From(owner).Select(goqu.L("1")).Where(owner.Col(common.ColID).Eq(id))
	ds, err = auth.AddFormulaQueryFromContext(auth.SelectFormulaForRight(ctx, grammar.RightsEnumDELETE), ds, collector)
	if err != nil {
		return fmt.Errorf("DISC-DELETE-FORMULA: %w", err)
	}
	var allowed bool
	if err = scanDiscoveryRow(ctx, tx, d.Select(goqu.Exists(ds)), &allowed); err != nil {
		return fmt.Errorf("DISC-DELETE-CHECK: %w", err)
	}
	if !allowed {
		return common.NewErrDenied("DISC-DELETE-DENIED Discovery entry deletion is not permitted")
	}
	return nil
}

func scanDiscoveryRow(ctx context.Context, tx *sql.Tx, ds *goqu.SelectDataset, dest ...any) error {
	q, args, err := ds.Prepared(true).ToSQL()
	if err != nil {
		return err
	}
	return tx.QueryRowContext(ctx, q, args...).Scan(dest...)
}

type requireDiscoveryDescriptorKey struct{}

// WithRequiredDiscoveryDescriptor binds a DTR append to the existence of its
// Registry descriptor for the whole transaction.
func WithRequiredDiscoveryDescriptor(ctx context.Context) context.Context {
	return context.WithValue(ctx, requireDiscoveryDescriptorKey{}, true)
}

func checkDiscoveryDescriptorTx(ctx context.Context, tx *sql.Tx, aasID string) error {
	required, _ := ctx.Value(requireDiscoveryDescriptorKey{}).(bool)
	if !required {
		return nil
	}
	exists, err := existsAASByID(ctx, tx, aasID)
	if err != nil {
		return fmt.Errorf("DISC-APPEND-CHECKDESCRIPTOR: %w", err)
	}
	if !exists {
		return common.NewErrNotFound("DISC-APPEND-MISSINGDESCRIPTOR Shell descriptor not found")
	}
	return nil
}

var errDiscoveryAppendUnchanged = errors.New("DISC-APPEND-UNCHANGED empty append")

// writeDiscoveryLinks holds the owner lock from operation selection through
// commit. A rejected staged write rolls back its links and descriptor revision.
func writeDiscoveryLinks(ctx context.Context, db *sql.DB, aasID string, emptyAppend bool, stage func(*sql.Tx, int64) error) error {
	err := WithTx(ctx, db, func(tx *sql.Tx) error {
		if err := LockAdministrationShellDescriptorsTx(ctx, tx, aasID); err != nil {
			return err
		}
		if err := checkDiscoveryDescriptorTx(ctx, tx, aasID); err != nil {
			return err
		}
		id, op, err := upsertAASIdentifierTx(ctx, tx, aasID)
		if err != nil {
			return fmt.Errorf("DISC-WRITE-LOCK: %w", err)
		}
		if err := stageAuthorizedDiscoveryLinks(ctx, tx, id, op, emptyAppend, stage); err != nil {
			return err
		}
		if err := TouchDiscoveryEntryTx(ctx, tx, aasID, op); err != nil {
			return err
		}
		if op == conditional.OpCreate {
			return auth.RecordReBACResourceCreated(ctx, tx, auth.SemanticResourceBD, aasID)
		}
		return nil
	})
	// A conditional empty append still needs an owner on which to evaluate
	// policy. Discard its tentative upsert, including a newly inserted owner.
	if errors.Is(err, errDiscoveryAppendUnchanged) {
		return nil
	}
	return err
}

func stageAuthorizedDiscoveryLinks(ctx context.Context, tx *sql.Tx, id int64, op conditional.Operation, emptyAppend bool, stage func(*sql.Tx, int64) error) error {
	right := grammar.RightsEnumCREATE
	if op == conditional.OpUpdate {
		right = grammar.RightsEnumUPDATE
	}
	if auth.GetQueryFilter(ctx) == nil || auth.HasUnrestrictedFormulaForRight(ctx, right) {
		if emptyAppend {
			return errDiscoveryAppendUnchanged
		}
		return stage(tx, id)
	}
	candidates, err := discoveryWriteCandidates(ctx, tx, id, right)
	if err != nil {
		return err
	}
	if emptyAppend && op == conditional.OpUpdate {
		return errDiscoveryAppendUnchanged
	}
	if !emptyAppend {
		if err := stage(tx, id); err != nil {
			return err
		}
	}
	owner := goqu.T(common.TblAASIdentifier)
	d := goqu.Dialect(common.Dialect)
	ds := d.From(owner).Select(goqu.L("1")).Where(owner.Col(common.ColID).Eq(id), goqu.Or(candidates...))
	var allowed bool
	if err := scanDiscoveryRow(ctx, tx, d.Select(goqu.Exists(ds)), &allowed); err != nil {
		return fmt.Errorf("DISC-WRITE-RESULT: %w", err)
	}
	if !allowed {
		return discoveryWriteDenied()
	}
	if emptyAppend {
		return errDiscoveryAppendUnchanged
	}
	return nil
}

func discoveryWriteDenied() error {
	return common.NewErrDenied("DISC-WRITE-DENIED Discovery entry write is not permitted")
}

func discoveryWriteCandidates(ctx context.Context, tx *sql.Tx, id int64, right grammar.RightsEnum) ([]exp.Expression, error) {
	candidates, err := auth.DiscoveryWriteConditions(ctx, right)
	if err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return nil, discoveryWriteDenied()
	}
	if right == grammar.RightsEnumUPDATE {
		return matchingDiscoveryWriteConditions(ctx, tx, id, candidates)
	}
	return candidates, nil
}

func matchingDiscoveryWriteConditions(ctx context.Context, tx *sql.Tx, id int64, candidates []exp.Expression) ([]exp.Expression, error) {
	owner := goqu.T(common.TblAASIdentifier)
	ds := goqu.Dialect(common.Dialect).From(owner).Where(owner.Col(common.ColID).Eq(id))
	var matched []exp.Expression
	// Keep the SELECT list bounded regardless of configured policy size.
	for batch := range slices.Chunk(candidates, 128) {
		columns := make([]any, len(batch))
		results := make([]sql.NullBool, len(batch))
		dest := make([]any, len(batch))
		for i, condition := range batch {
			columns[i], dest[i] = condition, &results[i]
		}
		if err := scanDiscoveryRow(ctx, tx, ds.Select(columns...), dest...); err != nil {
			return nil, fmt.Errorf("DISC-WRITE-EVALUATE: %w", err)
		}
		for i, result := range results {
			if result.Valid && result.Bool {
				matched = append(matched, batch[i])
			}
		}
	}
	if len(matched) == 0 {
		return nil, discoveryWriteDenied()
	}
	return matched, nil
}
