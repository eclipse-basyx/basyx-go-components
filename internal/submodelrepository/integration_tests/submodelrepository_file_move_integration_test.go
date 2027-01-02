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

//nolint:all
package main

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/stretchr/testify/require"
)

var fileMoveEntryPoints = []string{"submodel-put", "submodel-patch", "element-put", "element-patch"}

type managedFileSubmodel struct {
	id       string
	endpoint string
}

// TestPutMovesManagedAttachmentWithFile covers #772: a PUT that renames a File
// and carries its managed value keeps the attachment and its locator, and an
// identical replay of that PUT changes nothing.
func TestPutMovesManagedAttachmentWithFile(t *testing.T) {
	for _, entryPoint := range fileMoveEntryPoints {
		t.Run(entryPoint, func(t *testing.T) {
			submodel := newManagedFileSubmodel(t, "rename-"+entryPoint, attachmentFolder("Folder", "Doc"))
			content := uniqueAttachmentContent("renamed file")
			value := uploadManagedAttachment(t, submodel, "Folder.Doc", "doc.txt", content)
			renamed := attachmentFolder("Folder", "Doc2")
			setChildFileValue(renamed, 0, value)

			for attempt := 0; attempt < 2; attempt++ {
				writeFileContainer(t, submodel, entryPoint, renamed)

				requireElementStatus(t, submodel, "Folder.Doc", http.StatusNotFound)
				require.Equal(t, value, getFileElementValue(t, elementEndpoint(submodel, "Folder.Doc2")))
				requireAttachmentContent(t, submodel, "Folder.Doc2", content)
				require.Equal(t, int64(1), managedReferenceCount(t, submodel))
			}
		})
	}
}

// TestPutSubmodelRenamesCollectionKeepsAttachments renames a collection
// through a full Submodel PUT and checks that each File keeps its own content.
func TestPutSubmodelRenamesCollectionKeepsAttachments(t *testing.T) {
	submodel := newManagedFileSubmodel(t, "rename-collection", attachmentFolder("Folder1", "Doc"), attachmentFolder("Folder2", "Doc"))
	firstContent := uniqueAttachmentContent("first folder")
	secondContent := uniqueAttachmentContent("second folder")
	firstValue := uploadManagedAttachment(t, submodel, "Folder1.Doc", "first.txt", firstContent)
	secondValue := uploadManagedAttachment(t, submodel, "Folder2.Doc", "second.txt", secondContent)

	stored := getSubmodelJSON(t, submodel)
	stored["submodelElements"].([]any)[1].(map[string]any)["idShort"] = "Folder3"
	status, body, err := requestJSON(http.MethodPut, submodel.endpoint, stored)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, status, "response=%s", string(body))

	requireElementStatus(t, submodel, "Folder2.Doc", http.StatusNotFound)
	require.Equal(t, firstValue, getFileElementValue(t, elementEndpoint(submodel, "Folder1.Doc")))
	require.Equal(t, secondValue, getFileElementValue(t, elementEndpoint(submodel, "Folder3.Doc")))
	requireAttachmentContent(t, submodel, "Folder1.Doc", firstContent)
	requireAttachmentContent(t, submodel, "Folder3.Doc", secondContent)
}

// TestPutFileListShiftKeepsRetainedAttachments covers File lists whose items
// move to other positions: dropped items release their content, and every
// retained item keeps its own attachment and locator at its new position.
func TestPutFileListShiftKeepsRetainedAttachments(t *testing.T) {
	cases := []struct {
		name     string
		size     int
		retained []int
	}{
		{name: "drop-first-of-two", size: 2, retained: []int{1}},
		{name: "drop-first-of-three", size: 3, retained: []int{1, 2}},
		{name: "drop-middle-of-three", size: 3, retained: []int{0, 2}},
		{name: "swap", size: 2, retained: []int{1, 0}},
	}
	for _, entryPoint := range fileMoveEntryPoints {
		for _, testCase := range cases {
			t.Run(entryPoint+"/"+testCase.name, func(t *testing.T) {
				baseline := binaryContentRowCount(t)
				submodel := newManagedFileSubmodel(t, "list-"+testCase.name+"-"+entryPoint, fileList("Files", testCase.size))
				contents := make([][]byte, testCase.size)
				values := make([]string, testCase.size)
				for index := range contents {
					contents[index] = uniqueAttachmentContent(fmt.Sprintf("list item %d", index))
					values[index] = uploadManagedAttachment(t, submodel, listItemPath("Files", index), fmt.Sprintf("item-%d.txt", index), contents[index])
				}

				shifted := fileList("Files", len(testCase.retained))
				for position, original := range testCase.retained {
					setChildFileValue(shifted, position, values[original])
				}
				writeFileContainer(t, submodel, entryPoint, shifted)

				for position, original := range testCase.retained {
					require.Equal(t, values[original], getFileElementValue(t, elementEndpoint(submodel, listItemPath("Files", position))))
					requireAttachmentContent(t, submodel, listItemPath("Files", position), contents[original])
				}
				requireElementStatus(t, submodel, listItemPath("Files", len(testCase.retained)), http.StatusNotFound)
				require.Equal(t, int64(len(testCase.retained)), managedReferenceCount(t, submodel))
				require.Equal(t, baseline+int64(len(testCase.retained)), binaryContentRowCount(t))
			})
		}
	}
}

// TestPutSubmodelReplacingParentKeepsAttachment replaces a collection with an
// entity of the same idShort. The File is deleted and inserted again at the
// same path and keeps its attachment.
func TestPutSubmodelReplacingParentKeepsAttachment(t *testing.T) {
	submodel := newManagedFileSubmodel(t, "replace-parent", attachmentFolder("Parent", "Doc"))
	content := uniqueAttachmentContent("replaced parent")
	value := uploadManagedAttachment(t, submodel, "Parent.Doc", "doc.txt", content)

	file := map[string]any{"idShort": "Doc", "modelType": "File", "contentType": "text/plain", "value": value}
	putSubmodelElements(t, submodel, map[string]any{
		"idShort": "Parent", "modelType": "Entity", "entityType": "CoManagedEntity", "statements": []any{file},
	})

	require.Equal(t, value, getFileElementValue(t, elementEndpoint(submodel, "Parent.Doc")))
	requireAttachmentContent(t, submodel, "Parent.Doc", content)
	require.Equal(t, int64(1), managedReferenceCount(t, submodel))
}

// TestPutReinsertedFileWinsManagedValue sends a handed-over managed value to
// the File re-inserted at the old path and to a File whose idShortPath sorts
// first. The File at the old path receives the attachment.
func TestPutReinsertedFileWinsManagedValue(t *testing.T) {
	submodel := newManagedFileSubmodel(t, "reinsert-wins", attachmentFolder("Parent", "Doc"))
	content := uniqueAttachmentContent("reinserted file")
	value := uploadManagedAttachment(t, submodel, "Parent.Doc", "doc.txt", content)

	file := map[string]any{"idShort": "Doc", "modelType": "File", "contentType": "text/plain", "value": value}
	competitor := map[string]any{"idShort": "Aaa", "modelType": "File", "contentType": "text/plain", "value": value}
	putSubmodelElements(t, submodel, competitor, map[string]any{
		"idShort": "Parent", "modelType": "Entity", "entityType": "CoManagedEntity", "statements": []any{file},
	})

	require.Equal(t, value, getFileElementValue(t, elementEndpoint(submodel, "Parent.Doc")))
	requireAttachmentContent(t, submodel, "Parent.Doc", content)
	require.Nil(t, getElementJSON(t, submodel, "Aaa")["value"])
	require.Equal(t, int64(1), managedReferenceCount(t, submodel))
}

// TestPutSubmodelFileValueReplacesAttachment checks that a Submodel PUT
// which changes the value of a File with an attachment stores the value as
// sent and releases the attachment, including values in the /aasx/files/
// namespace that no stored attachment owns.
func TestPutSubmodelFileValueReplacesAttachment(t *testing.T) {
	cases := []struct {
		name  string
		value any
	}{
		{name: "cleared", value: nil},
		{name: "external-url", value: "https://example.com/manual.pdf"},
		{name: "unmanaged-aasx-path", value: "/aasx/files/manual_v2.pdf"},
		{name: "unknown-managed-locator", value: "/aasx/files/0123456789abcdef0123456789abcdef/other.txt"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			baseline := binaryContentRowCount(t)
			submodel := newManagedFileSubmodel(t, "replace-value-"+testCase.name, attachmentFolder("Folder", "Doc"))
			uploadManagedAttachment(t, submodel, "Folder.Doc", "doc.txt", uniqueAttachmentContent("replaced value"))

			folder := attachmentFolder("Folder", "Doc")
			setChildFileValue(folder, 0, testCase.value)
			putSubmodelElements(t, submodel, folder)

			element := getElementJSON(t, submodel, "Folder.Doc")
			require.Equal(t, testCase.value, element["value"])
			require.Equal(t, int64(0), managedReferenceCount(t, submodel))
			require.Equal(t, baseline, binaryContentRowCount(t))
		})
	}
}

// TestPutCopyingReleasedManagedValueKeepsSingleOwner moves one managed value
// to two new Files. Only the first idShortPath in byte order receives the
// attachment, whatever the database collation; the other File loses the value
// instead of sharing the locator.
func TestPutCopyingReleasedManagedValueKeepsSingleOwner(t *testing.T) {
	submodel := newManagedFileSubmodel(t, "fan-out", attachmentFolder("Folder", "Doc"))
	content := uniqueAttachmentContent("fan-out")
	value := uploadManagedAttachment(t, submodel, "Folder.Doc", "doc.txt", content)

	folder := attachmentFolder("Folder", "aDoc", "BDoc")
	setChildFileValue(folder, 0, value)
	setChildFileValue(folder, 1, value)
	putSubmodelElements(t, submodel, folder)

	require.Equal(t, value, getFileElementValue(t, elementEndpoint(submodel, "Folder.BDoc")))
	requireAttachmentContent(t, submodel, "Folder.BDoc", content)
	require.Nil(t, getElementJSON(t, submodel, "Folder.aDoc")["value"])
	require.Equal(t, int64(1), managedReferenceCount(t, submodel))
}

// TestPutKeepsManagedValueOwnedBySurvivingFile copies the managed value of a
// File that stays unchanged onto another File. The surviving owner keeps the
// attachment and the copy loses the value.
func TestPutKeepsManagedValueOwnedBySurvivingFile(t *testing.T) {
	submodel := newManagedFileSubmodel(t, "surviving-owner", attachmentFolder("Folder", "Doc", "Copy"))
	content := uniqueAttachmentContent("surviving owner")
	value := uploadManagedAttachment(t, submodel, "Folder.Doc", "doc.txt", content)

	folder := attachmentFolder("Folder", "Doc", "Copy")
	setChildFileValue(folder, 0, value)
	setChildFileValue(folder, 1, value)
	putSubmodelElements(t, submodel, folder)

	require.Equal(t, value, getFileElementValue(t, elementEndpoint(submodel, "Folder.Doc")))
	requireAttachmentContent(t, submodel, "Folder.Doc", content)
	require.Nil(t, getElementJSON(t, submodel, "Folder.Copy")["value"])
	require.Equal(t, int64(1), managedReferenceCount(t, submodel))
}

// TestPutDoesNotTakeManagedValueOfOtherSubmodel sends the managed value of one
// Submodel in a PUT of another Submodel. The attachment stays with its owner.
func TestPutDoesNotTakeManagedValueOfOtherSubmodel(t *testing.T) {
	owner := newManagedFileSubmodel(t, "other-submodel-owner", attachmentFolder("Folder", "Doc"))
	content := uniqueAttachmentContent("other submodel")
	value := uploadManagedAttachment(t, owner, "Folder.Doc", "doc.txt", content)
	target := newManagedFileSubmodel(t, "other-submodel-target", attachmentFolder("Folder", "Doc"))

	folder := attachmentFolder("Folder", "Doc")
	setChildFileValue(folder, 0, value)
	putSubmodelElements(t, target, folder)

	requireAttachmentContent(t, owner, "Folder.Doc", content)
	require.Equal(t, int64(1), managedReferenceCount(t, owner))
	require.Equal(t, int64(0), managedReferenceCount(t, target))
	_, _, status, err := downloadFileAttachment(elementEndpoint(target, "Folder.Doc") + "/attachment")
	require.NoError(t, err)
	require.Equal(t, http.StatusNotFound, status)
}

// TestPutElementDoesNotTakeManagedValueOutsideSubtree sends, in a PUT of one
// collection, the managed value of a File in another collection. That File
// keeps its attachment and the sent value is dropped.
func TestPutElementDoesNotTakeManagedValueOutsideSubtree(t *testing.T) {
	submodel := newManagedFileSubmodel(t, "outside-subtree", attachmentFolder("Owner", "Doc"), attachmentFolder("Target", "Doc"))
	content := uniqueAttachmentContent("outside subtree")
	value := uploadManagedAttachment(t, submodel, "Owner.Doc", "doc.txt", content)

	target := attachmentFolder("Target", "Doc")
	setChildFileValue(target, 0, value)
	writeFileContainer(t, submodel, "element-put", target)

	require.Equal(t, value, getFileElementValue(t, elementEndpoint(submodel, "Owner.Doc")))
	requireAttachmentContent(t, submodel, "Owner.Doc", content)
	require.Nil(t, getElementJSON(t, submodel, "Target.Doc")["value"])
	require.Equal(t, int64(1), managedReferenceCount(t, submodel))
}

// TestPutFileKeepingCopiedValueDoesNotReceiveAttachment covers a File that
// stores the managed value of another File without owning it, as earlier
// versions allowed through a PUT of the File itself. The attachment follows
// Files whose value changes only, so removing the owner releases it in every
// sibling order, and the copy keeps its value.
func TestPutFileKeepingCopiedValueDoesNotReceiveAttachment(t *testing.T) {
	for _, siblings := range [][]string{{"Owner", "Copy"}, {"Copy", "Owner"}} {
		t.Run(siblings[0]+"-first", func(t *testing.T) {
			baseline := binaryContentRowCount(t)
			submodel := newManagedFileSubmodel(t, "copied-value-"+siblings[0], attachmentFolder("Folder", siblings...))
			value := uploadManagedAttachment(t, submodel, "Folder.Owner", "doc.txt", uniqueAttachmentContent("copied value"))
			setFileElementColumn(t, submodel.id, "Folder.Copy", "value", value)

			folder := attachmentFolder("Folder", "Copy")
			setChildFileValue(folder, 0, value)
			putSubmodelElements(t, submodel, folder)

			require.Equal(t, value, getFileElementValue(t, elementEndpoint(submodel, "Folder.Copy")))
			require.Equal(t, int64(0), managedReferenceCount(t, submodel))
			require.Equal(t, baseline, binaryContentRowCount(t))
		})
	}
}

// TestPatchFileWithoutValueKeepsAttachment changes other fields of a File that
// has an attachment. Only a PATCH that contains a value replaces the content.
func TestPatchFileWithoutValueKeepsAttachment(t *testing.T) {
	submodel := newManagedFileSubmodel(t, "patch-without-value", attachmentFolder("Folder", "Doc"))
	content := uniqueAttachmentContent("patched file")
	value := uploadManagedAttachment(t, submodel, "Folder.Doc", "doc.txt", content)
	patch := func(fields map[string]any) map[string]any {
		status, response := mustRequestJSON(t, http.MethodPatch, elementEndpoint(submodel, "Folder.Doc"), fields)
		require.Equal(t, http.StatusNoContent, status, "response=%s", string(response))
		return getElementJSON(t, submodel, "Folder.Doc")
	}

	for field, changed := range map[string]any{
		"description": []any{map[string]any{"language": "en", "text": "changed"}},
		"category":    nil,
		"contentType": "text/csv",
	} {
		element := patch(map[string]any{field: changed})
		require.Equal(t, changed, element[field])
		require.Equal(t, value, element["value"])
		requireAttachmentContent(t, submodel, "Folder.Doc", content)
		require.Equal(t, int64(1), managedReferenceCount(t, submodel))
	}

	for _, suffix := range []string{"", "/$metadata"} {
		for _, rename := range [][2]string{{"Folder.Doc", "Renamed"}, {"Folder.Renamed", "Doc"}} {
			status, response := mustRequestJSON(t, http.MethodPatch, elementEndpoint(submodel, rename[0])+suffix, map[string]any{"idShort": rename[1]})
			require.Equal(t, http.StatusNoContent, status, "response=%s", string(response))
			requireAttachmentContent(t, submodel, "Folder."+rename[1], content)
			require.Equal(t, int64(1), managedReferenceCount(t, submodel))
		}
	}

	patch(map[string]any{"contentType": nil})
	requireAttachmentContent(t, submodel, "Folder.Doc", content)
	status, response := mustRequestJSON(t, http.MethodPut, elementEndpoint(submodel, "Folder.Doc"), map[string]any{"modelType": "File", "idShort": "Doc", "value": value})
	require.Equal(t, http.StatusNoContent, status, "response=%s", string(response))
	requireAttachmentContent(t, submodel, "Folder.Doc", content)

	element := patch(map[string]any{"value": nil})
	require.Nil(t, element["value"])
	require.Zero(t, managedReferenceCount(t, submodel))

	uploadManagedAttachment(t, submodel, "Folder.Doc", "doc.txt", content)
	element = patch(map[string]any{"value": ""})
	require.Nil(t, element["value"])
	require.Zero(t, managedReferenceCount(t, submodel))

	uploadManagedAttachment(t, submodel, "Folder.Doc", "doc.txt", content)
	element = patch(map[string]any{"value": "https://example.com/doc.txt"})
	require.Equal(t, "https://example.com/doc.txt", element["value"])
	require.Zero(t, managedReferenceCount(t, submodel))
}

func newManagedFileSubmodel(t *testing.T, name string, elements ...any) managedFileSubmodel {
	t.Helper()
	submodelID := fmt.Sprintf("urn:basyx:integration:file-move-%s-%d", name, time.Now().UnixNano())
	submodel := managedFileSubmodel{
		id:       submodelID,
		endpoint: submodelRepositoryBaseURL + "/submodels/" + base64.RawURLEncoding.EncodeToString([]byte(submodelID)),
	}
	status, body, err := requestJSON(http.MethodPost, submodelRepositoryBaseURL+"/submodels", submodelWithElements(submodelID, elements...))
	require.NoError(t, err)
	require.Equal(t, http.StatusCreated, status, "response=%s", string(body))
	t.Cleanup(func() { _, _, _ = requestJSON(http.MethodDelete, submodel.endpoint, nil) })
	return submodel
}

func submodelWithElements(submodelID string, elements ...any) map[string]any {
	return map[string]any{"id": submodelID, "idShort": "FileMoves", "modelType": "Submodel", "submodelElements": elements}
}

func attachmentFolder(idShort string, fileIDShorts ...string) map[string]any {
	files := make([]any, 0, len(fileIDShorts))
	for _, fileIDShort := range fileIDShorts {
		files = append(files, map[string]any{"idShort": fileIDShort, "modelType": "File", "contentType": "text/plain"})
	}
	return map[string]any{"idShort": idShort, "modelType": "SubmodelElementCollection", "value": files}
}

func fileList(idShort string, size int) map[string]any {
	files := make([]any, 0, size)
	for index := 0; index < size; index++ {
		files = append(files, map[string]any{"modelType": "File", "contentType": "text/plain"})
	}
	return map[string]any{"idShort": idShort, "modelType": "SubmodelElementList", "typeValueListElement": "File", "value": files}
}

func setChildFileValue(container map[string]any, index int, value any) {
	file := container["value"].([]any)[index].(map[string]any)
	if value == nil {
		delete(file, "value")
		return
	}
	file["value"] = value
}

func listItemPath(listIDShort string, index int) string {
	return fmt.Sprintf("%s[%d]", listIDShort, index)
}

func uniqueAttachmentContent(label string) []byte {
	return []byte(fmt.Sprintf("%s %d", label, time.Now().UnixNano()))
}

func elementEndpoint(submodel managedFileSubmodel, idShortPath string) string {
	return submodel.endpoint + "/submodel-elements/" + url.PathEscape(idShortPath)
}

func uploadManagedAttachment(t *testing.T, submodel managedFileSubmodel, idShortPath string, fileName string, content []byte) string {
	t.Helper()
	filePath := createTemporaryBinaryTestFile(t, fileName, content)
	status, err := uploadFileAttachment(elementEndpoint(submodel, idShortPath)+"/attachment", filePath, fileName)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, status)
	value := getFileElementValue(t, elementEndpoint(submodel, idShortPath))
	require.Regexp(t, `^/aasx/files/[A-Za-z0-9_-]{32}/`, value)
	return value
}

func writeFileContainer(t *testing.T, submodel managedFileSubmodel, entryPoint string, container map[string]any) {
	t.Helper()
	endpoint, body := submodel.endpoint, any(submodelWithElements(submodel.id, container))
	if entryPoint == "element-put" || entryPoint == "element-patch" {
		endpoint, body = elementEndpoint(submodel, container["idShort"].(string)), container
	}
	method := http.MethodPut
	if entryPoint == "submodel-patch" || entryPoint == "element-patch" {
		method = http.MethodPatch
	}
	status, responseBody, err := requestJSON(method, endpoint, body)
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, status, "response=%s", string(responseBody))
}

func putSubmodelElements(t *testing.T, submodel managedFileSubmodel, elements ...any) {
	t.Helper()
	status, body, err := requestJSON(http.MethodPut, submodel.endpoint, submodelWithElements(submodel.id, elements...))
	require.NoError(t, err)
	require.Equal(t, http.StatusNoContent, status, "response=%s", string(body))
}

func getSubmodelJSON(t *testing.T, submodel managedFileSubmodel) map[string]any {
	t.Helper()
	return getJSONObject(t, submodel.endpoint)
}

func getElementJSON(t *testing.T, submodel managedFileSubmodel, idShortPath string) map[string]any {
	t.Helper()
	return getJSONObject(t, elementEndpoint(submodel, idShortPath))
}

func getJSONObject(t *testing.T, endpoint string) map[string]any {
	t.Helper()
	status, body, err := requestJSON(http.MethodGet, endpoint, nil)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status, "response=%s", string(body))
	var object map[string]any
	require.NoError(t, json.Unmarshal(body, &object))
	return object
}

func requireElementStatus(t *testing.T, submodel managedFileSubmodel, idShortPath string, expected int) {
	t.Helper()
	status, body, err := requestJSON(http.MethodGet, elementEndpoint(submodel, idShortPath), nil)
	require.NoError(t, err)
	require.Equal(t, expected, status, "response=%s", string(body))
}

func requireAttachmentContent(t *testing.T, submodel managedFileSubmodel, idShortPath string, expected []byte) {
	t.Helper()
	downloaded, _, status, err := downloadFileAttachment(elementEndpoint(submodel, idShortPath) + "/attachment")
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, status)
	require.Equal(t, expected, downloaded)
}

func managedReferenceCount(t *testing.T, submodel managedFileSubmodel) int64 {
	t.Helper()
	db, err := sql.Open("pgx", submodelRepositoryIntegrationTestDSN)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	query, args, err := goqu.From(goqu.T("file_binary_reference").As("reference")).
		Join(goqu.T("submodel_element").As("sme"), goqu.On(goqu.I("sme.id").Eq(goqu.I("reference.file_element_id")))).
		Join(goqu.T("submodel").As("sm"), goqu.On(goqu.I("sm.id").Eq(goqu.I("sme.submodel_id")))).
		Select(goqu.COUNT("*")).
		Where(goqu.I("sm.submodel_identifier").Eq(submodel.id)).
		ToSQL()
	require.NoError(t, err)
	var count int64
	require.NoError(t, db.QueryRowContext(t.Context(), query, args...).Scan(&count))
	return count
}
