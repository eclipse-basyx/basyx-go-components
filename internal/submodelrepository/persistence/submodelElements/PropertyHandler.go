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

// Package submodelelements provides persistence handlers for various submodel element types
// in the Eclipse BaSyx submodel repository. It implements CRUD operations for different
// submodel element types such as Range, Property, Collection, and others, with PostgreSQL
// as the underlying database.
//
// Author: Jannik Fried ( Fraunhofer IESE )
package submodelelements

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	persistenceutils "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/utils"
	"github.com/jackc/pgx/v5"
)

// PostgreSQLPropertyHandler handles persistence operations for Property submodel elements.
// It uses the decorator pattern to extend the base PostgreSQLSMECrudHandler with
// Property-specific functionality. Property elements represent single data values with
// a defined value type (string, numeric, boolean, time, or datetime).
type PostgreSQLPropertyHandler struct {
	db        *sql.DB
	decorated *PostgreSQLSMECrudHandler
}

// NewPostgreSQLPropertyHandler creates a new PostgreSQLPropertyHandler instance.
// It initializes the decorated PostgreSQLSMECrudHandler for base submodel element operations.
//
// Parameters:
//   - db: A PostgreSQL database connection
//
// Returns:
//   - *PostgreSQLPropertyHandler: A new handler instance
func NewPostgreSQLPropertyHandler(db *sql.DB) *PostgreSQLPropertyHandler {
	return &PostgreSQLPropertyHandler{db: db, decorated: &PostgreSQLSMECrudHandler{Db: db}}
}

// Update modifies an existing Property submodel element in the database.
// This method handles both the common submodel element properties and the specific
// property data including value type, value, and value ID reference.
//
// Parameters:
//   - submodelID: ID of the parent submodel
//   - idShortOrPath: The idShort or path identifying the element to update
//   - submodelElement: The updated Property element data
//   - tx: Active database transaction (can be nil, will create one if needed)
//   - isPut: true: Replaces the element with the body data; false: Updates only passed data
//
// Returns:
//   - error: An error if the update operation fails
func (p PostgreSQLPropertyHandler) Update(submodelID string, idShortOrPath string, submodelElement types.ISubmodelElement, tx *sql.Tx, isPut bool) error {
	property, ok := submodelElement.(*types.Property)
	if !ok {
		return common.NewErrBadRequest("submodelElement is not of type Property")
	}

	var err error
	cu, localTx, err := common.StartTXIfNeeded(tx, err, p.db)
	if err != nil {
		return err
	}
	defer cu(&err)
	elementID, err := p.decorated.UpdateElement(submodelID, idShortOrPath, submodelElement, localTx, isPut)
	if err != nil {
		return err
	}

	// Build the update record
	updateRecord, err := buildUpdatePropertyRecordObject(property, isPut, localTx)
	if err != nil {
		return err
	}

	// Update property_element table
	updateQuery, updateArgs, err := goqu.Dialect("postgres").
		Update("property_element").
		Set(updateRecord).
		Where(goqu.C("id").Eq(elementID)).
		ToSQL()
	if err != nil {
		return err
	}

	_, err = localTx.Exec(updateQuery, updateArgs...)
	if err != nil {
		return err
	}

	if isPut || property.ValueID() != nil {
		valueIDPayload := "[]"
		if property.ValueID() != nil && !isEmptyReference(property.ValueID()) {
			valueIDJSONString, serErr := serializeIClassSliceToJSON([]types.IClass{property.ValueID()}, "SMREPO-PROP-UPDATE-VALREFJSONIZATION")
			if serErr != nil {
				return serErr
			}
			valueIDPayload = valueIDJSONString
		}

		ensurePayloadQuery, ensurePayloadArgs, ensurePayloadErr := goqu.Dialect("postgres").Insert("property_element_payload").
			Rows(goqu.Record{"property_element_id": elementID}).
			OnConflict(goqu.DoNothing().SetCols(exp.NewColumnListExpression("property_element_id"))).
			ToSQL()
		if ensurePayloadErr != nil {
			return ensurePayloadErr
		}

		_, err = localTx.Exec(ensurePayloadQuery, ensurePayloadArgs...)
		if err != nil {
			return err
		}

		updatePayloadQuery, updatePayloadArgs, updatePayloadErr := goqu.Dialect("postgres").Update("property_element_payload").
			Set(goqu.Record{
				"value_id_payload": goqu.L("?::jsonb", valueIDPayload),
			}).
			Where(goqu.C("property_element_id").Eq(elementID)).
			ToSQL()
		if updatePayloadErr != nil {
			return updatePayloadErr
		}

		_, err = localTx.Exec(updatePayloadQuery, updatePayloadArgs...)
		if err != nil {
			return err
		}
	}

	return common.CommitTransactionIfNeeded(tx, localTx)
}

// UpdateValueOnly stores a decoded ValueOnly Property value.
// A nil value clears the stored value.
func (p PostgreSQLPropertyHandler) UpdateValueOnly(ctx context.Context, tx *sql.Tx, update gen.ValueOnlyUpdate) error {
	typedValue, err := propertyPatchValue(update)
	if err != nil {
		return err
	}
	return execValueOnlyUpdate(ctx, tx, "property_element", propertyValueRecord(typedValue), update.ElementID, "SMREPO-UPDPROPVALONLY")
}

func propertyPatchValue(update gen.ValueOnlyUpdate) (TypedValue, error) {
	patch, err := valueOnlyPatchAs[gen.PropertyValue](update)
	if err != nil {
		return TypedValue{}, err
	}
	return MapValueByType(patch.ValueType, patch.Value)
}

// TryPatchStringProperty batches an unconditional update without mutation recording.
// A schema mismatch rolls back the batch and leaves decoding to the general path.
func TryPatchStringProperty(ctx context.Context, db *sql.DB, submodelID, path string, raw json.RawMessage) (bool, error) {
	if len(raw) == 0 || raw[0] != '"' || !common.SupportsPostgreSQLBatch(db) {
		return false, nil
	}
	node := gen.ValueOnlySchemaNode{IDShortPath: path, ModelType: types.ModelTypeProperty, ValueType: types.DataTypeDefXSDString}
	updates, err := gen.DecodeValueOnly(raw, &node)
	if err != nil {
		return false, nil
	}
	value, err := propertyPatchValue(updates[0])
	if err != nil {
		return false, nil
	}
	ref := conditional.Ref(conditional.KindSubmodel, submodelID)
	batch, err := stringPropertyBatch(ref, path, value)
	if err != nil {
		return false, common.NewInternalServerError("SMREPO-STRINGPATCH-BUILD " + err.Error())
	}
	var revision int64
	err = common.ExecutePostgreSQLBatchTransaction(ctx, db, batch.Statements(), func(results pgx.BatchResults) error {
		var lockedID int64
		if lockErr := results.QueryRow().Scan(&lockedID); lockErr != nil {
			return lockErr
		}
		return results.QueryRow().Scan(&revision)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		slog.Error("string Property update failed", "error.code", "SMREPO-STRINGPATCH-EXEC", "error", err)
		return false, common.NewInternalServerError("SMREPO-STRINGPATCH-EXEC failed to update Property")
	}
	conditional.RecordUpdated(ctx, ref, revision)
	return true, nil
}

func stringPropertyBatch(ref conditional.ResourceRef, path string, value TypedValue) (*common.PostgreSQLBatch, error) {
	var batch common.PostgreSQLBatch
	// Keep the lock in a separate statement so the update sees changes committed while waiting.
	sm := persistenceutils.SubmodelDatabaseIDDataset(ref.Identifier)
	if err := batch.AppendDataset(sm.ForNoKeyUpdate(goqu.Wait)); err != nil {
		return nil, err
	}
	dialect := goqu.Dialect(common.Dialect)
	element := dialect.From("submodel_element").Select(goqu.MIN("id")).
		Where(goqu.C("submodel_id").Eq(sm), goqu.C("idshort_path").Eq(path)).
		Having(goqu.COUNT("*").Eq(1), goqu.MIN("model_type").Eq(types.ModelTypeProperty))
	update := dialect.Update("property_element").Set(propertyValueRecord(value)).
		Where(goqu.C("id").Eq(element), goqu.C("value_type").Eq(types.DataTypeDefXSDString)).
		Returning("id")
	changed := goqu.Exists(dialect.From("changed"))
	revision := conditional.RevisionUpsertIfDataset(ref, changed).With("changed", update).Returning("revision")
	return &batch, batch.AppendDataset(revision.Prepared(true))
}

// GetInsertQueryPart returns the type-specific insert query part for batch insertion of Property elements.
//
// Parameters:
//   - tx: Active database transaction (needed for creating value references)
//   - id: The database ID of the base submodel_element record
//   - element: The submodel element to insert (must be of type *types.Property)
//
// Returns:
//   - *InsertQueryPart: The table name and record for property_element table insert
//   - error: An error if the element is not a Property or value reference creation fails
func (p PostgreSQLPropertyHandler) GetInsertQueryPart(_ *sql.Tx, id int, element types.ISubmodelElement) (*InsertQueryPart, error) {
	property, ok := element.(*types.Property)
	if !ok {
		return nil, common.NewErrBadRequest("element is not of type Property")
	}

	// Use centralized value type mapper
	typedValue, err := MapValueByType(property.ValueType(), property.Value())
	if err != nil {
		return nil, err
	}

	record := propertyValueRecord(typedValue)
	record["id"] = id
	record["value_type"] = property.ValueType()
	return &InsertQueryPart{TableName: "property_element", Record: record}, nil
}

func buildUpdatePropertyRecordObject(property *types.Property, isPut bool, localTx *sql.Tx) (goqu.Record, error) {
	updateRecord := goqu.Record{}

	// Map value by type - always update based on isPut or if value is provided
	if isPut || property.Value() != nil {
		typedValue, err := MapValueByType(property.ValueType(), property.Value())
		if err != nil {
			return nil, err
		}
		updateRecord = propertyValueRecord(typedValue)
	}
	updateRecord["value_type"] = property.ValueType()

	_ = localTx
	return updateRecord, nil
}

// propertyValueRecord builds the record that stores a Property value in its text, numeric, or boolean column.
func propertyValueRecord(value TypedValue) goqu.Record {
	return goqu.Record{
		"value_text": value.Text,
		"value_num":  value.Numeric,
		"value_bool": value.Boolean,
	}
}
