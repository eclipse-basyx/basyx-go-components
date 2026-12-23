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
// Author: Jannik Fried ( Fraunhofer IESE ), Aaron Zielstorff ( Fraunhofer IESE )

package submodelelements

import (
	"context"
	"database/sql"
	"errors"
	"strconv"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/jackc/pgx/v5/pgconn"
	jsoniter "github.com/json-iterator/go"
)

// BatchInsertContext provides context for batch inserting submodel elements.
// It specifies where in the hierarchy the elements should be inserted.
type BatchInsertContext struct {
	ParentID      int    // Database ID of the parent element (0 for top-level elements)
	ParentPath    string // Path of the parent element (empty for top-level elements)
	RootSmeID     int    // Database ID of the root submodel element (0 for top-level elements, will be set to own ID)
	FirstNodeID   int    // Optional preallocated database ID for the first inserted element
	IsFromList    bool   // Whether elements are being inserted into a SubmodelElementList
	StartPosition int    // Starting position for elements (used when adding to existing containers)
	StartDepth    int    // Depth of inserted root elements (0 for top-level elements)

	// ClearForeignManagedFileValues stores inserted Files without a value when they send the
	// managed value of another File in the same Submodel. Inserts into a new Submodel skip it.
	ClearForeignManagedFileValues bool
}

const insertSubmodelElementsBatchSize = 1000

type flattenedInsertNode struct {
	element       types.ISubmodelElement
	handler       PostgreSQLSMECrudInterface
	position      int
	idShort       string
	idShortPath   string
	parentIndex   int
	parentDBID    int
	depth         int
	rootDBID      int
	rootNodeIndex int
	dbID          int
}

type pendingInsertNode struct {
	element       types.ISubmodelElement
	parentIndex   int
	parentDBID    int
	depth         int
	position      int
	parentPath    string
	isFromList    bool
	rootDBID      int
	rootNodeIndex int
}

func normalizeBatchInsertContext(ctx *BatchInsertContext) *BatchInsertContext {
	if ctx != nil {
		return ctx
	}

	return &BatchInsertContext{
		ParentID:      0,
		ParentPath:    "",
		RootSmeID:     0,
		IsFromList:    false,
		StartPosition: 0,
		StartDepth:    0,
	}
}

func flattenSubmodelElementsForInsert(db *sql.DB, elements []types.ISubmodelElement, ctx *BatchInsertContext) ([]*flattenedInsertNode, []int, error) {
	pending := make([]pendingInsertNode, 0, len(elements))
	for i, element := range elements {
		pending = append(pending, pendingInsertNode{
			element:       element,
			parentIndex:   -1,
			parentDBID:    ctx.ParentID,
			depth:         ctx.StartDepth,
			position:      ctx.StartPosition + i,
			parentPath:    ctx.ParentPath,
			isFromList:    ctx.IsFromList,
			rootDBID:      ctx.RootSmeID,
			rootNodeIndex: -1,
		})
	}

	nodes := make([]*flattenedInsertNode, 0, len(elements))
	rootNodeIndexes := make([]int, 0, len(elements))

	for cursor := 0; cursor < len(pending); cursor++ {
		item := pending[cursor]
		handler, handlerErr := GetSMEHandlerByModelType(item.element.ModelType(), db)
		if handlerErr != nil {
			return nil, nil, handlerErr
		}

		idShort := ""
		if item.element.IDShort() != nil {
			idShort = *item.element.IDShort()
		}

		idShortPath := buildIDShortPath(item.parentPath, item.isFromList, item.position, idShort)

		node := &flattenedInsertNode{
			element:       item.element,
			handler:       handler,
			position:      item.position,
			idShort:       idShort,
			idShortPath:   idShortPath,
			parentIndex:   item.parentIndex,
			parentDBID:    item.parentDBID,
			depth:         item.depth,
			rootDBID:      item.rootDBID,
			rootNodeIndex: item.rootNodeIndex,
			dbID:          0,
		}

		currentIndex := len(nodes)
		if node.parentIndex == -1 {
			rootNodeIndexes = append(rootNodeIndexes, currentIndex)
			if node.rootDBID == 0 {
				node.rootNodeIndex = currentIndex
			}
		}

		nodes = append(nodes, node)

		children := getChildElements(item.element)
		if len(children) == 0 {
			continue
		}

		childrenFromList := item.element.ModelType() == types.ModelTypeSubmodelElementList
		for childPosition, child := range children {
			pending = append(pending, pendingInsertNode{
				element:       child,
				parentIndex:   currentIndex,
				parentDBID:    0,
				depth:         item.depth + 1,
				position:      childPosition,
				parentPath:    idShortPath,
				isFromList:    childrenFromList,
				rootDBID:      node.rootDBID,
				rootNodeIndex: node.rootNodeIndex,
			})
		}
	}

	return nodes, rootNodeIndexes, nil
}

func buildIDShortPath(parentPath string, isFromList bool, position int, idShort string) string {
	if parentPath == "" {
		if isFromList {
			return "[" + strconv.Itoa(position) + "]"
		}
		return idShort
	}

	if isFromList {
		return parentPath + "[" + strconv.Itoa(position) + "]"
	}

	return parentPath + "." + idShort
}

func insertBaseNodesDepthWise(requestCtx *context.Context, tx *sql.Tx, batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, submodelDatabaseID int64, nodes []*flattenedInsertNode, firstNodeID int) error {
	if len(nodes) == 0 {
		return nil
	}

	if err := assignReservedNodeIDs(requestCtx, tx, nodes, firstNodeID); err != nil {
		return err
	}

	baseRows := make([]goqu.Record, 0, len(nodes))
	for _, node := range nodes {
		parentID, rootID, resolveErr := resolveNodeHierarchyIDs(nodes, node)
		if resolveErr != nil {
			return resolveErr
		}

		params := baseRecordParams{
			SubmodelID:  submodelDatabaseID,
			Element:     node.element,
			IDShort:     node.idShort,
			IDShortPath: node.idShortPath,
			Position:    node.position,
			ParentID:    parentID,
			RootSmeID:   rootID,
			Depth:       node.depth,
			ID:          node.dbID,
		}
		record, recordErr := buildBaseSubmodelElementRecord(params)
		if recordErr != nil {
			return recordErr
		}

		baseRows = append(baseRows, record)
	}

	insertErr := appendRecordInsertChunked(
		batch,
		dialect,
		"submodel_element",
		[]string{"id", "submodel_id", "parent_sme_id", "position", "id_short", "category", "model_type", "idshort_path", "root_sme_id", "depth"},
		baseRows,
		"SMREPO-INSSME-INSBASE",
	)
	if insertErr != nil {
		return insertErr
	}

	return nil
}

func assignReservedNodeIDs(requestCtx *context.Context, tx *sql.Tx, nodes []*flattenedInsertNode, firstNodeID int) error {
	reservedIDs := make([]int, 0, len(nodes))
	if firstNodeID > 0 && len(nodes) > 0 {
		reservedIDs = append(reservedIDs, firstNodeID)
	}
	remainingIDs, err := reserveSubmodelElementIDs(requestCtx, tx, len(nodes)-len(reservedIDs))
	if err != nil {
		return err
	}
	reservedIDs = append(reservedIDs, remainingIDs...)
	if len(reservedIDs) != len(nodes) {
		return common.NewInternalServerError("SMREPO-INSSME-RESERVEID-COUNTMISMATCH reserved IDs count does not match node count")
	}

	for idx := range nodes {
		nodes[idx].dbID = reservedIDs[idx]
	}

	return nil
}

func reserveSubmodelElementIDs(requestCtx *context.Context, tx *sql.Tx, count int) ([]int, error) {
	if count == 0 {
		return nil, nil
	}
	if tx == nil {
		return nil, common.NewInternalServerError("SMREPO-INSSME-RESERVEID-NILTX transaction must not be nil")
	}

	query, args, err := goqu.
		From(goqu.Func("generate_series", 1, count)).
		Select(goqu.Func("nextval", goqu.Func("pg_get_serial_sequence", "submodel_element", "id"))).
		ToSQL()
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-INSSME-RESERVEID-BUILDSQL " + err.Error())
	}

	var rows *sql.Rows
	if requestCtx == nil {
		rows, err = tx.Query(query, args...)
	} else {
		rows, err = tx.QueryContext(*requestCtx, query, args...)
	}
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-INSSME-RESERVEID-EXECQUERY " + err.Error())
	}
	defer func() { _ = rows.Close() }()

	ids := make([]int, 0, count)
	for rows.Next() {
		var id int
		if scanErr := rows.Scan(&id); scanErr != nil {
			return nil, common.NewInternalServerError("SMREPO-INSSME-RESERVEID-SCANID " + scanErr.Error())
		}
		ids = append(ids, id)
	}
	if rowsErr := rows.Err(); rowsErr != nil {
		return nil, common.NewInternalServerError("SMREPO-INSSME-RESERVEID-ITERROWS " + rowsErr.Error())
	}

	return ids, nil
}

func resolveNodeHierarchyIDs(nodes []*flattenedInsertNode, node *flattenedInsertNode) (int, int, error) {
	parentID := node.parentDBID
	if node.parentIndex >= 0 {
		parentID = nodes[node.parentIndex].dbID
		if parentID == 0 {
			return 0, 0, common.NewInternalServerError("SMREPO-INSSME-RESOLVEHIER-MISSINGPARENT Parent SME ID missing for path " + node.idShortPath)
		}
	}

	rootID := node.rootDBID
	if rootID == 0 {
		if node.rootNodeIndex >= 0 {
			rootID = nodes[node.rootNodeIndex].dbID
		} else {
			rootID = node.dbID
		}
	}
	if rootID == 0 {
		return 0, 0, common.NewInternalServerError("SMREPO-INSSME-RESOLVEHIER-MISSINGROOT Root SME ID missing for path " + node.idShortPath)
	}

	return parentID, rootID, nil
}

func insertPayloadAndSemanticReferences(batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, nodes []*flattenedInsertNode, jsonLib jsoniter.API) error {
	payloadRows := make([]goqu.Record, 0, len(nodes))
	for _, node := range nodes {
		payloadRecord, hasPayload, payloadBuildErr := buildSubmodelElementPayloadRecord(int64(node.dbID), node.element, jsonLib)
		if payloadBuildErr != nil {
			return payloadBuildErr
		}
		if !hasPayload {
			continue
		}
		payloadRows = append(payloadRows, payloadRecord)
	}

	if len(payloadRows) > 0 {
		if payloadInsertErr := appendRecordInsertChunked(
			batch,
			dialect,
			"submodel_element_payload",
			[]string{"submodel_element_id", "description_payload", "displayname_payload", "embedded_data_specification_payload", "supplemental_semantic_ids_payload", "extensions_payload", "qualifiers_payload"},
			payloadRows,
			"SMREPO-INSSME-INSPAYLOAD",
		); payloadInsertErr != nil {
			return payloadInsertErr
		}
	}

	if err := insertSemanticReferencesBulk(batch, dialect, nodes); err != nil {
		return err
	}
	return appendSupplementalSemanticReferences(batch, nodes)
}

func appendSupplementalSemanticReferences(batch *common.PostgreSQLBatch, nodes []*flattenedInsertNode) error {
	for _, node := range nodes {
		if err := batch.AppendContextReferences(
			int64(node.dbID),
			node.element.SupplementalSemanticIDs(),
			common.TblSubmodelElementSuppSemantic,
			common.ColSubmodelElementID,
		); err != nil {
			return common.NewInternalServerError("SMREPO-INSSME-INSSUPPSEM " + err.Error())
		}
	}
	return nil
}

func insertSemanticReferencesBulk(batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, nodes []*flattenedInsertNode) error {
	referenceRows := make([]goqu.Record, 0, len(nodes))
	payloadRows := make([]goqu.Record, 0, len(nodes))
	keyRows := make([]goqu.Record, 0)

	for _, node := range nodes {
		semanticReference := node.element.SemanticID()
		if semanticReference == nil {
			continue
		}

		referencePayload, payloadErr := getReferenceAsJSON(semanticReference)
		if payloadErr != nil {
			return common.NewInternalServerError("SMREPO-INSSME-INSSEMREF-BUILDPAYLOAD " + payloadErr.Error())
		}
		if !referencePayload.Valid {
			return common.NewInternalServerError("SMREPO-INSSME-INSSEMREF-INVALIDPAYLOAD Invalid semantic reference payload")
		}

		referenceRows = append(referenceRows, goqu.Record{
			"id":   node.dbID,
			"type": int(semanticReference.Type()),
		})

		payloadRows = append(payloadRows, goqu.Record{
			"reference_id":             node.dbID,
			"parent_reference_payload": goqu.L("?::jsonb", referencePayload.String),
		})

		for keyPosition, key := range semanticReference.Keys() {
			keyRows = append(keyRows, goqu.Record{
				"reference_id": node.dbID,
				"position":     keyPosition,
				"type":         int(key.Type()),
				"value":        key.Value(),
			})
		}
	}

	if len(referenceRows) == 0 {
		return nil
	}

	if err := appendRecordInsertChunked(
		batch,
		dialect,
		"submodel_element_semantic_id_reference",
		[]string{"id", "type"},
		referenceRows,
		"SMREPO-INSSME-INSSEMREF-REF",
	); err != nil {
		return err
	}

	if err := appendRecordInsertChunked(
		batch,
		dialect,
		"submodel_element_semantic_id_reference_payload",
		[]string{"reference_id", "parent_reference_payload"},
		payloadRows,
		"SMREPO-INSSME-INSSEMREF-PAYLOAD",
	); err != nil {
		return err
	}

	if len(keyRows) == 0 {
		return nil
	}

	return appendRecordInsertChunked(
		batch,
		dialect,
		"submodel_element_semantic_id_reference_key",
		[]string{"reference_id", "position", "type", "value"},
		keyRows,
		"SMREPO-INSSME-INSSEMREF-KEY",
	)
}

func insertTypeSpecificRows(tx *sql.Tx, batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, nodes []*flattenedInsertNode) error {
	typeSpecificRows := make(map[string][]goqu.Record)

	for _, node := range nodes {
		queryPart, partErr := node.handler.GetInsertQueryPart(tx, node.dbID, node.element)
		if partErr != nil {
			return partErr
		}
		if queryPart != nil {
			typeSpecificRows[queryPart.TableName] = append(typeSpecificRows[queryPart.TableName], queryPart.Record)
		}
	}

	for tableName, rows := range typeSpecificRows {
		if len(rows) == 0 {
			continue
		}
		if err := appendRecordInsertChunked(batch, dialect, tableName, nil, rows, "SMREPO-INSSME-INSTYPE"); err != nil {
			return err
		}
	}

	return nil
}

func insertMultiLanguagePropertyValues(batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, nodes []*flattenedInsertNode) error {
	mlpRows := make([]goqu.Record, 0)
	for _, node := range nodes {
		if node.element.ModelType() != types.ModelTypeMultiLanguageProperty {
			continue
		}

		mlp, ok := node.element.(*types.MultiLanguageProperty)
		if !ok || len(mlp.Value()) == 0 {
			continue
		}

		for _, val := range mlp.Value() {
			mlpRows = append(mlpRows, goqu.Record{
				"submodel_element_id": node.dbID,
				"language":            val.Language(),
				"text":                val.Text(),
			})
		}
	}

	if len(mlpRows) == 0 {
		return nil
	}

	return appendRecordInsertChunked(
		batch,
		dialect,
		"multilanguage_property_value",
		[]string{"submodel_element_id", "language", "text"},
		mlpRows,
		"SMREPO-INSSME-INSMLPVAL",
	)
}

func insertMultiLanguagePropertyPayloadRows(batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, nodes []*flattenedInsertNode) error {
	mlpPayloadRows := make([]goqu.Record, 0)
	for _, node := range nodes {
		if node.element.ModelType() != types.ModelTypeMultiLanguageProperty {
			continue
		}

		mlp, ok := node.element.(*types.MultiLanguageProperty)
		if !ok {
			continue
		}

		if mlp.ValueID() == nil || isEmptyReference(mlp.ValueID()) {
			continue
		}

		valueIDJSONString, serErr := serializeIClassSliceToJSON([]types.IClass{mlp.ValueID()}, "SMREPO-INSSME-MLP-VALREF")
		if serErr != nil {
			return serErr
		}

		mlpPayloadRows = append(mlpPayloadRows, goqu.Record{
			"submodel_element_id": node.dbID,
			"value_id_payload":    goqu.L("?::jsonb", valueIDJSONString),
		})
	}

	if len(mlpPayloadRows) == 0 {
		return nil
	}

	return appendRecordInsertChunked(
		batch,
		dialect,
		"multilanguage_property_payload",
		[]string{"submodel_element_id", "value_id_payload"},
		mlpPayloadRows,
		"SMREPO-INSSME-INSMLPPAYLOAD",
	)
}

func insertPropertyPayloadRows(batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, nodes []*flattenedInsertNode) error {
	propertyPayloadRows := make([]goqu.Record, 0)
	for _, node := range nodes {
		if node.element.ModelType() != types.ModelTypeProperty {
			continue
		}

		property, ok := node.element.(*types.Property)
		if !ok {
			continue
		}

		if property.ValueID() == nil || isEmptyReference(property.ValueID()) {
			continue
		}

		valueIDJSONString, serErr := serializeIClassSliceToJSON([]types.IClass{property.ValueID()}, "SMREPO-INSSME-PROP-VALREF")
		if serErr != nil {
			return serErr
		}

		propertyPayloadRows = append(propertyPayloadRows, goqu.Record{
			"property_element_id": node.dbID,
			"value_id_payload":    goqu.L("?::jsonb", valueIDJSONString),
		})
	}

	if len(propertyPayloadRows) == 0 {
		return nil
	}

	return appendRecordInsertChunked(
		batch,
		dialect,
		"property_element_payload",
		[]string{"property_element_id", "value_id_payload"},
		propertyPayloadRows,
		"SMREPO-INSSME-INSPROPPAYLOAD",
	)
}

func appendRecordInsertChunked(batch *common.PostgreSQLBatch, dialect goqu.DialectWrapper, tableName string, cols []string, rows []goqu.Record, errCode string) error {
	if len(rows) == 0 {
		return nil
	}

	for start := 0; start < len(rows); start += insertSubmodelElementsBatchSize {
		end := start + insertSubmodelElementsBatchSize
		if end > len(rows) {
			end = len(rows)
		}

		chunk := rows[start:end]
		chunkRows := make([]interface{}, len(chunk))
		for i, row := range chunk {
			chunkRows[i] = row
		}

		insert := dialect.Insert(tableName)
		if len(cols) > 0 {
			insertCols := make([]interface{}, 0, len(cols))
			for _, col := range cols {
				insertCols = append(insertCols, col)
			}
			insert = insert.Cols(insertCols...)
		}
		insert = insert.Rows(chunkRows...)

		if buildErr := batch.AppendDataset(insert); buildErr != nil {
			return common.NewInternalServerError(errCode + "-BUILDQ " + buildErr.Error())
		}
	}

	return nil
}

func mapConflictInsertError(err error) error {
	if !common.IsPostgresUniqueViolation(err) {
		return nil
	}

	var postgresErr *pgconn.PgError
	if errors.As(err, &postgresErr) && isSubmodelElementSiblingConstraint(postgresErr.ConstraintName) {
		return common.NewErrConflict("SMREPO-INSSME-CONFLICT Duplicate submodel element")
	}

	return nil
}

func isSubmodelElementSiblingConstraint(constraintName string) bool {
	return constraintName == "uq_sibling_idshort" || constraintName == "uq_sibling_pos"
}

// getChildElements extracts child elements from container-type submodel elements.
// Returns an empty slice for element types that don't have children.
func getChildElements(element types.ISubmodelElement) []types.ISubmodelElement {
	switch element.ModelType() {
	case types.ModelTypeSubmodelElementCollection:
		if coll, ok := element.(*types.SubmodelElementCollection); ok {
			return coll.Value()
		}
	case types.ModelTypeSubmodelElementList:
		if list, ok := element.(*types.SubmodelElementList); ok {
			return list.Value()
		}
	case types.ModelTypeAnnotatedRelationshipElement:
		if rel, ok := element.(*types.AnnotatedRelationshipElement); ok {
			children := make([]types.ISubmodelElement, 0, len(rel.Annotations()))
			for _, ann := range rel.Annotations() {
				children = append(children, ann)
			}
			return children
		}
	case types.ModelTypeEntity:
		if ent, ok := element.(*types.Entity); ok {
			return ent.Statements()
		}
	}
	return nil
}

// baseRecordParams contains all parameters needed to build a base submodel_element record.
type baseRecordParams struct {
	ID          int
	SubmodelID  int64
	Element     types.ISubmodelElement
	IDShort     string
	IDShortPath string
	Position    int
	ParentID    int
	RootSmeID   int
	Depth       int
}

// buildBaseSubmodelElementRecord builds the base submodel_element record using pre-computed reference IDs.
func buildBaseSubmodelElementRecord(params baseRecordParams) (goqu.Record, error) {
	// Build parent_sme_id (NULL for top-level elements)
	var parentDBId sql.NullInt64
	if params.ParentID == 0 {
		parentDBId = sql.NullInt64{}
	} else {
		parentDBId = sql.NullInt64{Int64: int64(params.ParentID), Valid: true}
	}

	// Build root_sme_id from the precomputed hierarchy.
	var rootDbID sql.NullInt64
	if params.RootSmeID == 0 {
		rootDbID = sql.NullInt64{}
	} else {
		rootDbID = sql.NullInt64{Int64: int64(params.RootSmeID), Valid: true}
	}

	return goqu.Record{
		"id":            params.ID,
		"submodel_id":   params.SubmodelID,
		"parent_sme_id": parentDBId,
		"position":      params.Position,
		"id_short":      params.IDShort,
		"category":      params.Element.Category(),
		"model_type":    params.Element.ModelType(),
		"idshort_path":  params.IDShortPath,
		"root_sme_id":   rootDbID,
		"depth":         params.Depth,
	}, nil
}

func buildSubmodelElementPayloadRecord(submodelElementID int64, element types.ISubmodelElement, jsonLib jsoniter.API) (goqu.Record, bool, error) {
	_ = jsonLib

	descriptionPayload, err := serializeIClassSliceToJSON(toIClassSlice(element.Description()), "SMREPO-SMEBATCH-PAYLOAD-DESC")
	if err != nil {
		return nil, false, err
	}

	displayNamePayload, err := serializeIClassSliceToJSON(toIClassSlice(element.DisplayName()), "SMREPO-SMEBATCH-PAYLOAD-DISPNAME")
	if err != nil {
		return nil, false, err
	}

	embeddedDataSpecificationPayload, err := serializeIClassSliceToJSON(toIClassSlice(element.EmbeddedDataSpecifications()), "SMREPO-SMEBATCH-PAYLOAD-EDS")
	if err != nil {
		return nil, false, err
	}

	supplementalSemanticIDsPayload, err := serializeIClassSliceToJSON(toIClassSlice(element.SupplementalSemanticIDs()), "SMREPO-SMEBATCH-PAYLOAD-SUPPLSEM")
	if err != nil {
		return nil, false, err
	}

	extensionsPayload, err := serializeIClassSliceToJSON(toIClassSlice(element.Extensions()), "SMREPO-SMEBATCH-PAYLOAD-EXT")
	if err != nil {
		return nil, false, err
	}

	qualifiersPayload, err := serializeIClassSliceToJSON(toIClassSlice(element.Qualifiers()), "SMREPO-SMEBATCH-PAYLOAD-QUAL")
	if err != nil {
		return nil, false, err
	}

	if allEmptyJSONArrays(
		descriptionPayload,
		displayNamePayload,
		embeddedDataSpecificationPayload,
		supplementalSemanticIDsPayload,
		extensionsPayload,
		qualifiersPayload,
	) {
		return nil, false, nil
	}

	return goqu.Record{
		"submodel_element_id":                 submodelElementID,
		"description_payload":                 descriptionPayload,
		"displayname_payload":                 displayNamePayload,
		"embedded_data_specification_payload": embeddedDataSpecificationPayload,
		"supplemental_semantic_ids_payload":   supplementalSemanticIDsPayload,
		"extensions_payload":                  extensionsPayload,
		"qualifiers_payload":                  qualifiersPayload,
	}, true, nil
}

func allEmptyJSONArrays(payloads ...string) bool {
	for _, payload := range payloads {
		if payload != "[]" {
			return false
		}
	}
	return true
}
