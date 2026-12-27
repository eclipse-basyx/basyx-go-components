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

// Author: Jannik Fried ( Fraunhofer IESE )

package submodelelements

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"path"
	"strings"

	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/binarycontent"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/conditional"
	gen "github.com/eclipse-basyx/basyx-go-components/internal/common/model"
	persistenceutils "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/utils"
)

// PostgreSQLFileHandler handles the persistence operations for File submodel elements.
// It implements the SubmodelElementHandler interface and uses the decorator pattern
// to extend the base CRUD operations with File-specific functionality.
type PostgreSQLFileHandler struct {
	db        *sql.DB
	decorated *PostgreSQLSMECrudHandler
}

// NewPostgreSQLFileHandler creates a new PostgreSQLFileHandler instance.
// It initializes the handler with a database connection and creates the decorated
// base CRUD handler for common SubmodelElement operations.
//
// Parameters:
//   - db: Database connection to PostgreSQL
//
// Returns:
//   - *PostgreSQLFileHandler: Configured File handler instance
func NewPostgreSQLFileHandler(db *sql.DB) *PostgreSQLFileHandler {
	return &PostgreSQLFileHandler{db: db, decorated: &PostgreSQLSMECrudHandler{Db: db}}
}

// Update modifies an existing File submodel element in the database.
// If the file value is changed and an OID exists, the old Large Object is deleted.
// A PATCH without a value keeps the stored value and its attachment.
//
// Parameters:
//   - idShortOrPath: The idShort or path identifier of the element to update
//   - submodelElement: The updated File element data
//   - isPut: true: Replaces the element with the body data; false: Updates only passed data
//
// Returns:
//   - error: Error if the update operation fails
func (p PostgreSQLFileHandler) Update(submodelID string, idShortOrPath string, submodelElement types.ISubmodelElement, tx *sql.Tx, isPut bool) error {
	file, ok := submodelElement.(*types.File)
	if !ok {
		return common.NewErrBadRequest("submodelElement is not of type File")
	}

	var err error
	cu, localTx, err := common.StartTXIfNeeded(tx, err, p.db)
	if err != nil {
		return err
	}
	defer cu(&err)
	databaseID, err := p.decorated.UpdateElement(submodelID, idShortOrPath, submodelElement, localTx, isPut)
	if err != nil {
		return err
	}
	elementID := int64(databaseID)

	dialect := goqu.Dialect("postgres")

	var currentValue sql.NullString
	query, args, err := dialect.From("file_element").
		Select("value").
		Where(goqu.C("id").Eq(elementID)).
		ToSQL()
	if err != nil {
		return fmt.Errorf("failed to build query: %w", err)
	}

	err = localTx.QueryRow(query, args...).Scan(&currentValue)
	if err != nil {
		if err == sql.ErrNoRows {
			return common.NewErrNotFound("file element not found")
		}
		return fmt.Errorf("failed to get current file element: %w", err)
	}

	if (isPut || file.Value() != nil) && currentValue.String != stringValue(file.Value()) {
		err = replaceFileValueTx(localTx, dialect, elementID, file)
	} else {
		err = updateFileContentTypeTx(localTx, dialect, elementID, file.ContentType())
	}
	if err != nil {
		return err
	}

	return common.CommitTransactionIfNeeded(tx, localTx)
}

// UpdateValueOnly stores the decoded ValueOnly content type and path of a File.
// Stored file content is released when the path changes; absent fields stay untouched.
func (p PostgreSQLFileHandler) UpdateValueOnly(ctx context.Context, tx *sql.Tx, update gen.ValueOnlyUpdate) error {
	patch, err := valueOnlyPatchAs[gen.FileValuePatch](update)
	if err != nil {
		return err
	}
	record := goqu.Record{}
	if patch.ContentType != nil {
		record["content_type"] = *patch.ContentType
	}
	if patch.Value != nil {
		if err = releaseReplacedFileContent(ctx, tx, update.ElementID, *patch.Value); err != nil {
			return err
		}
		record["value"] = *patch.Value
	}
	return execValueOnlyUpdate(ctx, tx, "file_element", record, update.ElementID, "SMREPO-UPDFILEVALONLY")
}

func releaseReplacedFileContent(ctx context.Context, tx *sql.Tx, elementID int64, newValue string) error {
	dialect := goqu.Dialect("postgres")
	query, args, err := dialect.From("file_element").
		Select("value").
		Where(goqu.C("id").Eq(elementID)).
		Prepared(true).
		ToSQL()
	if err != nil {
		return common.NewInternalServerError("SMREPO-UPDFILEVALONLY-BUILDSELECT " + err.Error())
	}
	var currentValue sql.NullString
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&currentValue); err != nil {
		return common.NewInternalServerError("SMREPO-UPDFILEVALONLY-EXECSELECT " + err.Error())
	}
	if currentValue.String == newValue {
		return nil
	}
	if err = deleteLegacyFileData(tx, dialect, elementID); err != nil {
		return err
	}
	return deleteManagedFileReference(tx, elementID)
}

func stringValue(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func replaceFileValueTx(tx *sql.Tx, dialect goqu.DialectWrapper, elementID int64, file *types.File) error {
	if err := deleteManagedFileReference(tx, elementID); err != nil {
		return err
	}
	if err := deleteLegacyFileData(tx, dialect, elementID); err != nil {
		return err
	}
	updateQuery, updateArgs, err := dialect.Update("file_element").
		Set(goqu.Record{
			"value":        file.Value(),
			"content_type": file.ContentType(),
		}).
		Where(goqu.C("id").Eq(elementID)).
		ToSQL()
	if err != nil {
		return fmt.Errorf("failed to build update query: %w", err)
	}
	if _, err = tx.Exec(updateQuery, updateArgs...); err != nil {
		return fmt.Errorf("failed to update file_element: %w", err)
	}
	_, err = clearForeignManagedFileValues(tx.Query, map[int64]string{elementID: stringValue(file.Value())})
	return err
}

func updateFileContentTypeTx(tx *sql.Tx, dialect goqu.DialectWrapper, elementID int64, contentType *string) error {
	updateQuery, updateArgs, err := dialect.Update("file_element").
		Set(goqu.Record{"content_type": contentType}).
		Where(goqu.C("id").Eq(elementID)).
		ToSQL()
	if err != nil {
		return fmt.Errorf("failed to build update query: %w", err)
	}
	if _, err = tx.Exec(updateQuery, updateArgs...); err != nil {
		return fmt.Errorf("failed to update file_element content type: %w", err)
	}
	return nil
}

// managedFileValueQuery runs the ownership statement in the caller's transaction.
type managedFileValueQuery func(query string, args ...any) (*sql.Rows, error)

func queryWithContext(ctx context.Context, tx *sql.Tx) managedFileValueQuery {
	return func(query string, args ...any) (*sql.Rows, error) {
		return tx.QueryContext(ctx, query, args...)
	}
}

// clearForeignManagedFileValues stores written Files without a value when their value is the
// managed value of another File in the same Submodel, so one attachment keeps exactly one owner.
// It returns the IDs of the Files it cleared.
func clearForeignManagedFileValues(query managedFileValueQuery, valuesByElementID map[int64]string) ([]int64, error) {
	elementIDs := make([]int64, 0, len(valuesByElementID))
	for elementID, value := range valuesByElementID {
		if binarycontent.IsManagedPath(value) {
			elementIDs = append(elementIDs, elementID)
		}
	}
	if len(elementIDs) == 0 {
		return nil, nil
	}
	statement, args, err := buildClearForeignManagedFileValuesSQL(elementIDs)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-CLRFOREIGNFILE-BUILDUPDATE " + err.Error())
	}
	rows, err := query(statement, args...)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-CLRFOREIGNFILE-EXECUPDATE " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	cleared := make([]int64, 0)
	for rows.Next() {
		var elementID int64
		if err = rows.Scan(&elementID); err != nil {
			return nil, common.NewInternalServerError("SMREPO-CLRFOREIGNFILE-SCANID " + err.Error())
		}
		cleared = append(cleared, elementID)
	}
	if err = rows.Err(); err != nil {
		return nil, common.NewInternalServerError("SMREPO-CLRFOREIGNFILE-READIDS " + err.Error())
	}
	return cleared, nil
}

// dropUnchangedFileValues removes the Files whose stored value already equals the written one.
func dropUnchangedFileValues(query managedFileValueQuery, values map[int64]string) error {
	elementIDs := make([]int64, 0, len(values))
	for elementID := range values {
		elementIDs = append(elementIDs, elementID)
	}
	statement, args, err := goqu.Dialect("postgres").From("file_element").
		Select("id", "value").
		Where(common.PostgreSQLBigIntArrayContains(goqu.C("id"), elementIDs)).
		Prepared(true).
		ToSQL()
	if err != nil {
		return common.NewInternalServerError("SMREPO-CLRFOREIGNFILE-BUILDSTORED " + err.Error())
	}
	rows, err := query(statement, args...)
	if err != nil {
		return common.NewInternalServerError("SMREPO-CLRFOREIGNFILE-EXECSTORED " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var elementID int64
		var stored sql.NullString
		if err = rows.Scan(&elementID, &stored); err != nil {
			return common.NewInternalServerError("SMREPO-CLRFOREIGNFILE-SCANSTORED " + err.Error())
		}
		if stored.Valid && stored.String == values[elementID] {
			delete(values, elementID)
		}
	}
	if err = rows.Err(); err != nil {
		return common.NewInternalServerError("SMREPO-CLRFOREIGNFILE-READSTORED " + err.Error())
	}
	return nil
}

// clearInsertedForeignManagedFileValues applies the ownership rule to Files a POST inserted and
// drops the cleared values from the inserted model, so the response matches the stored state.
func clearInsertedForeignManagedFileValues(requestCtx *context.Context, tx *sql.Tx, insertCtx *BatchInsertContext, nodes []*flattenedInsertNode) error {
	if !insertCtx.ClearForeignManagedFileValues {
		return nil
	}
	if requestCtx == nil {
		return common.NewInternalServerError("SMREPO-CLRFOREIGNFILE-NOCONTEXT File ownership checks on insert need the request context")
	}
	query := queryWithContext(*requestCtx, tx)
	files := make(map[int64]*types.File)
	values := make(map[int64]string)
	for _, node := range nodes {
		if file, ok := node.element.(*types.File); ok {
			files[int64(node.dbID)] = file
			values[int64(node.dbID)] = stringValue(file.Value())
		}
	}
	cleared, err := clearForeignManagedFileValues(query, values)
	for _, elementID := range cleared {
		files[elementID].SetValue(nil)
	}
	return err
}

func buildClearForeignManagedFileValuesSQL(elementIDs []int64) (string, []any, error) {
	dialect := goqu.Dialect("postgres")
	foreignOwner := dialect.From(goqu.T(binarycontent.TableFileReference).As("fr")).
		Join(goqu.T("file_element").As("owner"), goqu.On(goqu.I("owner.id").Eq(goqu.I("fr.file_element_id")))).
		Join(goqu.T("submodel_element").As("owner_sme"), goqu.On(goqu.I("owner_sme.id").Eq(goqu.I("owner.id")))).
		Select(goqu.L("1")).
		Where(
			goqu.I("fr.path_token").Eq(goqu.L("split_part(?, '/', 4)", goqu.I("file_element.value"))),
			goqu.I("owner.value").Eq(goqu.I("file_element.value")),
			goqu.I("owner.id").Neq(goqu.I("file_element.id")),
			goqu.I("owner_sme.submodel_id").Eq(goqu.I("target_sme.submodel_id")),
		)
	return dialect.Update("file_element").
		Set(goqu.Record{"value": nil}).
		From(goqu.T("submodel_element").As("target_sme")).
		Where(
			goqu.I("target_sme.id").Eq(goqu.I("file_element.id")),
			common.PostgreSQLBigIntArrayContains(goqu.I("file_element.id"), elementIDs),
			// Repeated on target_sme so large batches use its primary key instead of a table scan.
			common.PostgreSQLBigIntArrayContains(goqu.I("target_sme.id"), elementIDs),
			goqu.Func("EXISTS", foreignOwner),
		).
		Returning(goqu.I("file_element.id")).
		Prepared(true).
		ToSQL()
}

// GetInsertQueryPart returns the type-specific insert query part for batch insertion of File elements.
// It returns the table name and record for inserting into the file_element table.
//
// Parameters:
//   - tx: Active database transaction (not used for File)
//   - id: The database ID of the base submodel_element record
//   - element: The File element to insert
//
// Returns:
//   - *InsertQueryPart: The table name and record for file_element insert
//   - error: An error if the element is not of type File
func (p PostgreSQLFileHandler) GetInsertQueryPart(_ *sql.Tx, id int, element types.ISubmodelElement) (*InsertQueryPart, error) {
	file, ok := element.(*types.File)
	if !ok {
		return nil, common.NewErrBadRequest("submodelElement is not of type File")
	}

	return &InsertQueryPart{
		TableName: "file_element",
		Record: goqu.Record{
			"id":           id,
			"content_type": file.ContentType(),
			"value":        file.Value(),
		},
	}, nil
}

// UploadManagedFileAttachmentReaderTx stores a deduplicated internal attachment.
//
// Parameters:
//   - ctx: Request context preserving authorization, history, and cancellation data.
//   - tx: Transaction used for metadata and binary-reference persistence.
//   - submodelID: Identifier of the attachment's parent submodel.
//   - idShortPath: Path of the target File submodel element.
//   - file: Attachment source consumed before the method returns.
//   - fileName: Original attachment filename.
//   - declaredContentTypes: Current upload declarations in descending priority.
//
// Existing File-element metadata is used only when the current upload has no
// authoritative declaration.
//
// Returns the stored binary reference, resolved content type, and any
// validation or persistence error.
func (p PostgreSQLFileHandler) UploadManagedFileAttachmentReaderTx(
	ctx context.Context,
	tx *sql.Tx,
	submodelID string,
	idShortPath string,
	file io.Reader,
	fileName string,
	declaredContentTypes ...string,
) (binarycontent.Reference, string, error) {
	if file == nil {
		return binarycontent.Reference{}, "", common.NewErrBadRequest("SMREPO-UPLOADATTACHMENT-MISSINGFILE file payload is required")
	}
	dialect := goqu.Dialect("postgres")
	metadata, err := readFileElementUploadMetadata(tx, dialect, submodelID, idShortPath)
	if err != nil {
		return binarycontent.Reference{}, "", err
	}
	if err = conditional.RecordAddressedExistence(ctx, conditional.Ref(conditional.KindSubmodel, submodelID), func() (bool, error) {
		return binarycontent.ContentExistsTx(ctx, tx, binarycontent.TableFileReference, "file_element_id", metadata.elementID)
	}); err != nil {
		return binarycontent.Reference{}, "", err
	}
	upload, err := metadata.resolveUpload(file, fileName, declaredContentTypes)
	if err != nil {
		return binarycontent.Reference{}, "", err
	}
	reference, err := binarycontent.StoreReferenceTx(
		ctx, tx, upload.Content, binarycontent.TableFileReference, "file_element_id", metadata.elementID, upload.FileName,
	)
	if err != nil {
		return binarycontent.Reference{}, "", err
	}
	if err = deleteLegacyFileData(tx, dialect, metadata.elementID); err != nil {
		return binarycontent.Reference{}, "", err
	}
	if err = updateManagedFileElementAttachment(tx, dialect, reference, upload.ContentType); err != nil {
		return binarycontent.Reference{}, "", err
	}
	return reference, upload.ContentType, nil
}

type fileElementUploadMetadata struct {
	elementID           int64
	idShort             sql.NullString
	existingContentType sql.NullString
	existingFileName    sql.NullString
}

const fallbackAttachmentBaseName = "file"

func readFileElementUploadMetadata(tx *sql.Tx, dialect goqu.DialectWrapper, submodelID string, idShortPath string) (fileElementUploadMetadata, error) {
	submodelDatabaseID, err := persistenceutils.GetSubmodelDatabaseIDForUpdate(tx, submodelID)
	if err != nil {
		if err == sql.ErrNoRows {
			return fileElementUploadMetadata{}, common.NewErrNotFound("submodel not found")
		}
		return fileElementUploadMetadata{}, fmt.Errorf("failed to get submodel database ID: %w", err)
	}

	query, args, err := dialect.From("submodel_element").
		InnerJoin(
			goqu.T("file_element"),
			goqu.On(goqu.I("submodel_element.id").Eq(goqu.I("file_element.id"))),
		).
		Select("submodel_element.id", "submodel_element.id_short", "file_element.content_type", "file_element.file_name").
		Where(goqu.C("submodel_id").Eq(submodelDatabaseID), goqu.C("idshort_path").Eq(idShortPath)).
		ToSQL()
	if err != nil {
		return fileElementUploadMetadata{}, fmt.Errorf("failed to build query: %w", err)
	}

	var metadata fileElementUploadMetadata
	err = tx.QueryRow(query, args...).Scan(&metadata.elementID, &metadata.idShort, &metadata.existingContentType, &metadata.existingFileName)
	if err != nil {
		if err == sql.ErrNoRows {
			return fileElementUploadMetadata{}, common.NewErrNotFound("submodel element not found")
		}
		return fileElementUploadMetadata{}, fmt.Errorf("failed to get submodel element ID: %w", err)
	}
	return metadata, nil
}

func (metadata fileElementUploadMetadata) resolveUpload(file io.Reader, fileName string, declaredContentTypes []string) (binarycontent.ResolvedUpload, error) {
	upload, err := binarycontent.ResolveUpload(
		file,
		binarycontent.UploadDeclaration{FileName: fileName, ContentTypes: declaredContentTypes},
		binarycontent.StoredMetadata{FileName: metadata.existingFileName.String, ContentType: metadata.existingContentType.String},
		metadata.fallbackFileBaseName(),
	)
	if err != nil {
		return binarycontent.ResolvedUpload{}, err
	}
	if upload.TypeMismatch {
		slog.Warn("detected attachment content type differs from declared content type; preserving declared content type", "error.code", "SMREPO-UPLOADATTACHMENT-RESOLVEMIME")
	}
	return upload, nil
}

func (metadata fileElementUploadMetadata) fallbackFileBaseName() string {
	if idShort := strings.TrimSpace(metadata.idShort.String); idShort != "" {
		return idShort
	}
	return fallbackAttachmentBaseName
}

func readExistingFileOID(tx *sql.Tx, dialect goqu.DialectWrapper, elementID int64) (sql.NullInt64, error) {
	fileDataQuery, fileDataArgs, err := dialect.From("file_data").
		Select("file_oid").
		Where(goqu.C("id").Eq(elementID)).
		ToSQL()
	if err != nil {
		return sql.NullInt64{}, fmt.Errorf("failed to build file_data query: %w", err)
	}

	var oldOID sql.NullInt64
	err = tx.QueryRow(fileDataQuery, fileDataArgs...).Scan(&oldOID)
	if err != nil && err != sql.ErrNoRows {
		return sql.NullInt64{}, fmt.Errorf("failed to check existing file data: %w", err)
	}
	return oldOID, nil
}

func updateManagedFileElementAttachment(tx *sql.Tx, dialect goqu.DialectWrapper, reference binarycontent.Reference, contentType string) error {
	query, args, err := dialect.Update("file_element").Set(goqu.Record{
		"value": reference.ManagedPath(), "file_name": reference.SafeFileName, "content_type": contentType,
	}).Where(goqu.C("id").Eq(reference.OwnerID)).ToSQL()
	if err != nil {
		return common.NewInternalServerError("SMREPO-UPLOADATTACHMENT-BUILDUPDATE " + err.Error())
	}
	if _, err = tx.Exec(query, args...); err != nil {
		return common.NewInternalServerError("SMREPO-UPLOADATTACHMENT-UPDATE " + err.Error())
	}
	return nil
}

func deleteLegacyFileData(tx *sql.Tx, dialect goqu.DialectWrapper, elementID int64) error {
	oldOID, err := readExistingFileOID(tx, dialect, elementID)
	if err != nil {
		return err
	}
	if !oldOID.Valid {
		return nil
	}
	return removeLOFile(tx, oldOID, dialect, elementID)
}

func deleteManagedFileReference(tx *sql.Tx, elementID int64) error {
	query, args, err := goqu.Delete(binarycontent.TableFileReference).
		Where(goqu.C("file_element_id").Eq(elementID)).ToSQL()
	if err != nil {
		return common.NewInternalServerError("SMREPO-FILEREFERENCE-BUILDDELETE " + err.Error())
	}
	if _, err = tx.Exec(query, args...); err != nil {
		return common.NewInternalServerError("SMREPO-FILEREFERENCE-DELETE " + err.Error())
	}
	return nil
}

// DownloadManagedFileAttachment reads canonical content through its owning File SME.
func (p PostgreSQLFileHandler) DownloadManagedFileAttachment(ctx context.Context, submodelID string, idShortPath string) ([]byte, string, string, error) {
	tx, err := common.BeginReadTransaction(ctx, p.db)
	if err != nil {
		return nil, "", "", common.NewInternalServerError("SMREPO-DOWNLOADATTACHMENT-STARTTX " + err.Error())
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	metadata, err := readDownloadFileMetadata(ctx, tx, submodelID, idShortPath)
	if err != nil {
		return nil, "", "", err
	}
	reference, err := binarycontent.LoadReferenceTx(ctx, tx, binarycontent.TableFileReference, "file_element_id", metadata.elementID)
	if err == nil {
		content, readErr := binarycontent.ReadAllTx(ctx, tx, reference.Content)
		if readErr != nil {
			return nil, "", "", readErr
		}
		if err = common.CommitTransaction(tx); err != nil {
			return nil, "", "", common.CommitError("SMREPO-DOWNLOADATTACHMENT-COMMIT", err)
		}
		committed = true
		return content, metadata.contentType, metadata.fileName, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, "", "", err
	}
	content, err := readLegacyFileContent(ctx, tx, metadata.elementID)
	if err != nil {
		return nil, "", "", err
	}
	if err = common.CommitTransaction(tx); err != nil {
		return nil, "", "", common.CommitError("SMREPO-DOWNLOADATTACHMENT-COMMIT", err)
	}
	committed = true
	return content, metadata.contentType, metadata.fileName, nil
}

// StreamManagedFileAttachmentTx supplies attachment metadata and a
// bounded-memory reader using the caller-owned transaction.
//
// Parameters:
//   - ctx: Request context preserving authorization and cancellation.
//   - tx: Transaction used for metadata lookup and the complete stream lifetime.
//   - submodelID: Identifier of the attachment's parent submodel.
//   - idShortPath: Path of the File submodel element.
//   - consume: Callback receiving content type, filename, known size, and a scoped reader.
//
// Returns:
//   - error: Lookup, consumer, or stream error; transaction ownership remains with the caller.
func (p PostgreSQLFileHandler) StreamManagedFileAttachmentTx(
	ctx context.Context,
	tx *sql.Tx,
	submodelID string,
	idShortPath string,
	consume func(string, string, int64, io.Reader) error,
) error {
	if tx == nil || consume == nil {
		return common.NewInternalServerError("SMREPO-STREAMATTACHMENTTX-INVALID transaction and stream consumer are required")
	}
	metadata, err := readDownloadFileMetadata(ctx, tx, submodelID, idShortPath)
	if err != nil {
		return err
	}
	reference, err := binarycontent.LoadReferenceTx(ctx, tx, binarycontent.TableFileReference, "file_element_id", metadata.elementID)
	if err == nil {
		err = binarycontent.StreamTx(ctx, tx, reference.Content, func(reader io.Reader) error {
			return consume(metadata.contentType, metadata.fileName, reference.Content.SizeBytes, reader)
		})
	} else if errors.Is(err, sql.ErrNoRows) {
		var oid int64
		oid, err = readLegacyFileOID(ctx, tx, metadata.elementID)
		if err == nil {
			err = binarycontent.StreamOIDTx(ctx, tx, oid, func(reader io.Reader) error {
				return consume(metadata.contentType, metadata.fileName, 0, reader)
			})
		}
	}
	if err != nil {
		return err
	}
	return nil
}

type downloadFileMetadata struct {
	elementID   int64
	contentType string
	fileName    string
}

func readDownloadFileMetadata(ctx context.Context, tx *sql.Tx, submodelID string, idShortPath string) (downloadFileMetadata, error) {
	dialect := goqu.Dialect("postgres")
	query, args, err := dialect.From(goqu.T("submodel").As("sm")).
		Join(goqu.T("submodel_element").As("sme"), goqu.On(goqu.I("sme.submodel_id").Eq(goqu.I("sm.id")))).
		Join(goqu.T("file_element").As("fe"), goqu.On(goqu.I("fe.id").Eq(goqu.I("sme.id")))).
		LeftJoin(goqu.T(binarycontent.TableFileReference).As("fbr"), goqu.On(goqu.I("fbr.file_element_id").Eq(goqu.I("fe.id")))).
		Select(
			goqu.I("sme.id"),
			goqu.COALESCE(goqu.NULLIF(goqu.I("fe.content_type"), goqu.V("")), goqu.V("application/octet-stream")),
			goqu.COALESCE(goqu.NULLIF(goqu.I("fe.file_name"), goqu.V("")), goqu.I("fbr.safe_file_name")),
			goqu.I("fe.value"),
		).
		Where(goqu.I("sm.submodel_identifier").Eq(submodelID), goqu.I("sme.idshort_path").Eq(idShortPath)).ToSQL()
	if err != nil {
		return downloadFileMetadata{}, common.NewInternalServerError("SMREPO-DOWNLOADATTACHMENT-BUILDMETADATA " + err.Error())
	}
	var metadata downloadFileMetadata
	var fileName sql.NullString
	var fileValue sql.NullString
	if err = tx.QueryRowContext(ctx, query, args...).Scan(&metadata.elementID, &metadata.contentType, &fileName, &fileValue); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return downloadFileMetadata{}, common.NewErrNotFound("SMREPO-DOWNLOADATTACHMENT-NOTFOUND File SME not found")
		}
		return downloadFileMetadata{}, common.NewInternalServerError("SMREPO-DOWNLOADATTACHMENT-METADATA " + err.Error())
	}
	metadata.fileName = resolveDownloadFileName(fileName, fileValue, idShortPath)
	return metadata, nil
}

func resolveDownloadFileName(fileName sql.NullString, fileValue sql.NullString, idShortPath string) string {
	if fileName.Valid {
		if safeFileName := normalizeDownloadFileName(fileName.String); safeFileName != "" {
			return safeFileName
		}
	}
	if fileValue.Valid {
		if safeFileName := fileNameFromFileValue(fileValue.String); safeFileName != "" {
			return safeFileName
		}
	}
	pathSegments := strings.Split(strings.TrimSpace(idShortPath), ".")
	for index := len(pathSegments) - 1; index >= 0; index-- {
		if safeFileName := normalizeDownloadFileName(pathSegments[index]); safeFileName != "" {
			return safeFileName
		}
	}
	return "attachment"
}

func fileNameFromFileValue(fileValue string) string {
	parsed, err := url.Parse(strings.TrimSpace(fileValue))
	if err != nil {
		return ""
	}
	return normalizeDownloadFileName(path.Base(parsed.Path))
}

func normalizeDownloadFileName(fileName string) string {
	fileName = path.Base(strings.ReplaceAll(strings.TrimSpace(fileName), "\\", "/"))
	safeFileName, err := binarycontent.SafeFileName(fileName)
	if err != nil {
		return ""
	}
	return safeFileName
}

func readLegacyFileContent(ctx context.Context, tx *sql.Tx, elementID int64) ([]byte, error) {
	oid, err := readLegacyFileOID(ctx, tx, elementID)
	if err != nil {
		return nil, err
	}
	return binarycontent.ReadOIDTx(ctx, tx, oid)
}

func readLegacyFileOID(ctx context.Context, tx *sql.Tx, elementID int64) (int64, error) {
	dialect := goqu.Dialect("postgres")
	query, args, err := dialect.From("file_data").Select("file_oid").Where(goqu.C("id").Eq(elementID)).ToSQL()
	if err != nil {
		return 0, common.NewInternalServerError("SMREPO-DOWNLOADATTACHMENT-BUILDLEGACY " + err.Error())
	}
	return scanLegacyFileOID(tx.QueryRowContext(ctx, query, args...))
}

func scanLegacyFileOID(row *sql.Row) (int64, error) {
	var oid sql.NullInt64
	if err := row.Scan(&oid); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return 0, common.NewErrNotFound("SMREPO-DOWNLOADATTACHMENT-NODATA attachment content not found")
		}
		return 0, common.NewInternalServerError("SMREPO-DOWNLOADATTACHMENT-LEGACY " + err.Error())
	}
	if !oid.Valid {
		return 0, common.NewErrNotFound("SMREPO-DOWNLOADATTACHMENT-NODATA attachment content not found")
	}
	return oid.Int64, nil
}

// DeleteManagedFileAttachmentTx removes canonical and legacy attachment associations.
func (p PostgreSQLFileHandler) DeleteManagedFileAttachmentTx(ctx context.Context, tx *sql.Tx, submodelID string, idShortPath string) error {
	dialect := goqu.Dialect("postgres")
	metadata, err := readFileElementUploadMetadata(tx, dialect, submodelID, idShortPath)
	if err != nil {
		return err
	}
	if err = binarycontent.DeleteReferenceTx(ctx, tx, binarycontent.TableFileReference, "file_element_id", metadata.elementID); err != nil {
		return err
	}
	if err = deleteLegacyFileData(tx, dialect, metadata.elementID); err != nil {
		return err
	}
	query, args, err := dialect.Update("file_element").Set(goqu.Record{"value": "", "file_name": nil}).
		Where(goqu.C("id").Eq(metadata.elementID)).ToSQL()
	if err != nil {
		return common.NewInternalServerError("SMREPO-DELETEATTACHMENT-BUILDUPDATE " + err.Error())
	}
	if _, err = tx.ExecContext(ctx, query, args...); err != nil {
		return common.NewInternalServerError("SMREPO-DELETEATTACHMENT-UPDATE " + err.Error())
	}
	return nil
}

func removeLOFile(tx *sql.Tx, oldOID sql.NullInt64, dialect goqu.DialectWrapper, elementID int64) error {
	unlinkQuery, unlinkArgs, err := dialect.Select(goqu.Func("lo_unlink", oldOID.Int64)).Prepared(true).ToSQL()
	if err != nil {
		return fmt.Errorf("failed to build large object delete query: %w", err)
	}
	if _, err = tx.Exec(unlinkQuery, unlinkArgs...); err != nil {
		return fmt.Errorf("failed to delete large object: %w", err)
	}

	// Delete the file_data entry
	deleteQuery, deleteArgs, err := dialect.Delete("file_data").
		Where(goqu.C("id").Eq(elementID)).
		ToSQL()
	if err != nil {
		return fmt.Errorf("failed to build delete query: %w", err)
	}

	_, err = tx.Exec(deleteQuery, deleteArgs...)
	if err != nil {
		return fmt.Errorf("failed to delete file_data: %w", err)
	}
	return nil
}
