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

package common

import (
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-aascw/aas-core3.2-golang/jsonization"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
)

// CreateContextReference stores a single context reference in the given tables
// within the provided transaction, including its payload and ordered keys.
// It returns nil when reference is nil or when the reference has no keys.
func CreateContextReference(
	tx *sql.Tx,
	ownerID int64,
	reference types.IReference,
	referenceTable string,
	referenceKeyTable string,
) error {
	if reference == nil {
		return nil
	}

	d := goqu.Dialect(Dialect)
	sqlStr, args, err := d.Insert(referenceTable).Rows(goqu.Record{
		ColID:   ownerID,
		ColType: reference.Type(),
	}).ToSQL()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(sqlStr, args...); err != nil {
		return err
	}

	payloadTable := referenceTable + "_payload"
	parentReferencePayload, err := buildReferencePayload(reference.ReferredSemanticID())
	if err != nil {
		return err
	}

	sqlStr, args, err = d.Insert(payloadTable).Rows(goqu.Record{
		ColReferenceID:             ownerID,
		"parent_reference_payload": goqu.L("?::jsonb", string(parentReferencePayload)),
	}).ToSQL()
	if err != nil {
		return err
	}
	if _, err = tx.Exec(sqlStr, args...); err != nil {
		return err
	}

	keys := reference.Keys()
	if len(keys) == 0 {
		return nil
	}

	rows := make([]goqu.Record, 0, len(keys))
	for i, key := range keys {
		rows = append(rows, goqu.Record{
			ColReferenceID: ownerID,
			ColPosition:    i,
			ColType:        key.Type(),
			ColValue:       key.Value(),
		})
	}

	sqlStr, args, err = d.Insert(referenceKeyTable).Rows(rows).ToSQL()
	if err != nil {
		return err
	}
	_, err = tx.Exec(sqlStr, args...)
	return err
}

// CreateContextReferences1ToMany stores multiple context references for one
// owner in the given tables within the provided transaction, including each
// reference payload and ordered keys.
// It skips nil references and returns nil when the input slice is empty.
func CreateContextReferences1ToMany(
	tx *sql.Tx,
	ownerID int64,
	references []types.IReference,
	referenceTable string,
	ownerColumn string,
) error {
	if len(references) == 0 {
		return nil
	}

	d := goqu.Dialect(Dialect)
	referenceKeyTable := referenceTable + "_key"
	payloadTable := referenceTable + "_payload"

	for referencePosition, reference := range references {
		if reference == nil {
			continue
		}

		sqlStr, args, err := d.Insert(referenceTable).Rows(goqu.Record{
			ownerColumn: ownerID,
			ColPosition: referencePosition,
			ColType:     reference.Type(),
		}).Returning(goqu.C(ColID)).ToSQL()
		if err != nil {
			return err
		}

		var referenceID int64
		if err = tx.QueryRow(sqlStr, args...).Scan(&referenceID); err != nil {
			return err
		}

		parentReferencePayload, err := buildReferencePayload(reference.ReferredSemanticID())
		if err != nil {
			return err
		}
		sqlStr, args, err = d.Insert(payloadTable).Rows(goqu.Record{
			ColReferenceID:             referenceID,
			"parent_reference_payload": goqu.L("?::jsonb", string(parentReferencePayload)),
		}).ToSQL()
		if err != nil {
			return err
		}
		if _, err = tx.Exec(sqlStr, args...); err != nil {
			return err
		}

		keys := reference.Keys()
		if len(keys) == 0 {
			continue
		}

		rows := make([]goqu.Record, 0, len(keys))
		for i, key := range keys {
			rows = append(rows, goqu.Record{
				ColReferenceID: referenceID,
				ColPosition:    i,
				ColType:        key.Type(),
				ColValue:       key.Value(),
			})
		}

		sqlStr, args, err = d.Insert(referenceKeyTable).Rows(rows).ToSQL()
		if err != nil {
			return err
		}
		if _, err = tx.Exec(sqlStr, args...); err != nil {
			return err
		}
	}
	return nil
}

// ReplaceContextReferences1ToMany replaces all references belonging to one owner.
func ReplaceContextReferences1ToMany(
	tx *sql.Tx,
	ownerID int64,
	references []types.IReference,
	referenceTable string,
	ownerColumn string,
) error {
	if tx == nil {
		return fmt.Errorf("CTXREF-REPLACE-NILTX transaction is nil")
	}

	d := goqu.Dialect(Dialect)
	deleteSQL, args, err := d.Delete(referenceTable).
		Where(goqu.C(ownerColumn).Eq(ownerID)).
		ToSQL()
	if err != nil {
		return fmt.Errorf("CTXREF-REPLACE-BUILDDELETE: %w", err)
	}
	if _, err = tx.Exec(deleteSQL, args...); err != nil {
		return fmt.Errorf("CTXREF-REPLACE-EXECDELETE: %w", err)
	}

	if err = CreateContextReferences1ToMany(tx, ownerID, references, referenceTable, ownerColumn); err != nil {
		return fmt.Errorf("CTXREF-REPLACE-CREATE: %w", err)
	}
	return nil
}

func buildReferencePayload(value types.IReference) (json.RawMessage, error) {
	if value == nil {
		return json.RawMessage("{}"), nil
	}

	jsonable, err := jsonization.ToJsonable(value)
	if err != nil {
		return nil, fmt.Errorf("build Reference payload: %w", err)
	}

	payload, err := json.Marshal(jsonable)
	if err != nil {
		return nil, fmt.Errorf("marshal Reference payload: %w", err)
	}
	return payload, nil
}

// BuildReferencePayload serializes a reference payload.
//
// The function converts a reference to its JSONable representation and marshals
// it as raw JSON.
//
// Parameters:
//   - value: Reference value to serialize.
//
// Returns:
//   - json.RawMessage: Serialized reference payload.
//   - error: Error when JSON conversion or marshaling fails.
func BuildReferencePayload(value types.IReference) (json.RawMessage, error) {
	return buildReferencePayload(value)
}
