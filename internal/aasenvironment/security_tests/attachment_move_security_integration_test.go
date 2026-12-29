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

package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/stretchr/testify/require"
)

const movedAttachmentContent = "restricted attachment"

// attachmentMove is a write that keeps the value of the File at from and gives the File the path to.
type attachmentMove struct {
	name, method, route, from, to string
	body                          func(submodel map[string]any) any
}

func attachmentMoves() []attachmentMove {
	child := func(submodel map[string]any) map[string]any {
		return movableElement(submodel, "Folder")["value"].([]any)[0].(map[string]any)
	}
	renameFile := func(submodel map[string]any) any {
		movableElement(submodel, "Restricted")["idShort"] = "Free"
		return submodel
	}
	renameChild := func(submodel map[string]any) any {
		child(submodel)["idShort"] = "Free"
		return movableElement(submodel, "Folder")
	}
	return []attachmentMove{
		{"File PUT", http.MethodPut, "/submodel-elements/Restricted", "Restricted", "Free", func(submodel map[string]any) any {
			renameFile(submodel)
			return movableElement(submodel, "Free")
		}},
		{"collection PUT renames the collection", http.MethodPut, "/submodel-elements/Folder", "Folder.Restricted", "Free.Restricted", func(submodel map[string]any) any {
			folder := movableElement(submodel, "Folder")
			folder["idShort"] = "Free"
			return folder
		}},
		{"collection PUT renames the File", http.MethodPut, "/submodel-elements/Folder", "Folder.Restricted", "Folder.Free", renameChild},
		{"collection PATCH renames the File", http.MethodPatch, "/submodel-elements/Folder", "Folder.Restricted", "Folder.Free", renameChild},
		{"list PUT shifts the File", http.MethodPut, "/submodel-elements/Files", "Files[1]", "Files[0]", func(submodel map[string]any) any {
			list := movableElement(submodel, "Files")
			list["value"] = list["value"].([]any)[1:]
			return list
		}},
		{"Submodel PUT", http.MethodPut, "", "Restricted", "Free", renameFile},
		{"Submodel PATCH", http.MethodPatch, "", "Restricted", "Free", renameFile},
		{"Submodel PUT moves the File into a collection", http.MethodPut, "", "Restricted", "Folder.Free", func(submodel map[string]any) any {
			file, folder := movableElement(submodel, "Restricted"), movableElement(submodel, "Folder")
			file["idShort"] = "Free"
			folder["value"] = append(folder["value"].([]any), file)
			submodel["submodelElements"] = []any{folder}
			return submodel
		}},
	}
}

// TestAttachmentMovesFollowAccessRules checks that a write cannot give a stored
// attachment a path that the caller may read, when its old path was denied.
func TestAttachmentMovesFollowAccessRules(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	for _, move := range attachmentMoves() {
		for routeName, routePath := range map[string]func(string) string{"Submodel route": submodelRoute, "Shell route": superpathPath} {
			t.Run(move.name+"/"+routeName, func(t *testing.T) {
				id, submodel := createMovableAttachment(t, admin, move.from)
				body := requestBody(t, move.body(submodel))
				rules := attachmentMoveRules(id, move.to)

				installEnvironmentRules(t, admin, rules...)
				status, response := runSuperpathRequest(t, http.MethodGet, attachmentRoute(id, move.from), "", "", editor)
				require.Equal(t, http.StatusForbidden, status, response)
				status, response = runSuperpathRequest(t, move.method, routePath(id)+move.route, body, "", editor)
				_, download := runSuperpathRequest(t, http.MethodGet, attachmentRoute(id, move.to), "", "", editor)
				require.NotContains(t, download, movedAttachmentContent)
				require.Equal(t, http.StatusForbidden, status, response)
				requireAttachment(t, id, move.from, admin)

				installEnvironmentRules(t, admin, append(rules, environmentObjectRule("sm", "*", "READ"))...)
				status, response = runSuperpathRequest(t, move.method, routePath(id)+move.route, body, "", editor)
				require.Equal(t, http.StatusNoContent, status, response)
				requireAttachment(t, id, move.to, editor)
			})
		}
	}
}

// TestEnvironmentUploadAttachmentMoveFollowsAccessRules checks that an environment
// upload that renames a File follows the same rules as a Submodel PUT.
func TestEnvironmentUploadAttachmentMoveFollowsAccessRules(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	id, submodel := createMovableAttachment(t, admin, "Restricted")
	movableElement(submodel, "Restricted")["idShort"] = "Free"
	environment := map[string]any{"submodels": []any{submodel}}
	rules := attachmentMoveRules(id, "Free")

	installEnvironmentRules(t, admin, rules...)
	requireEnvironmentUpload(t, editor, environment, http.StatusForbidden)
	requireAttachment(t, id, "Restricted", admin)

	installEnvironmentRules(t, admin, append(rules, environmentObjectRule("sm", "*", "READ"))...)
	requireEnvironmentUpload(t, editor, environment, http.StatusOK)
	requireAttachment(t, id, "Free", editor)
}

// TestAttachmentMovesDependOnNameRules checks that only rules that name an
// element block a renamed File with an attachment.
func TestAttachmentMovesDependOnNameRules(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	hidden := func(id string) []map[string]any {
		rule := superpathIDRule("sm", id, "READ", "UPDATE")
		rule["FILTER"] = map[string]any{"FRAGMENT": "$sme.Restricted", "CONDITION": map[string]bool{"$boolean": false}}
		return []map[string]any{rule}
	}
	granted := func(id string) []map[string]any {
		rule := environmentObjectRule("sm", id, "READ")
		rule["OBJECTS"] = []any{map[string]string{"REFERABLE": fmt.Sprintf("$sme(%q).Free", id)}}
		return []map[string]any{superpathIDRule("sm", id, "UPDATE"), rule}
	}
	for name, test := range map[string]struct {
		rules  func(id string) []map[string]any
		status int
	}{
		"element hidden by name":  {hidden, http.StatusForbidden},
		"element granted by name": {granted, http.StatusForbidden},
		"read and update": {func(id string) []map[string]any {
			return []map[string]any{superpathIDRule("sm", id, "READ", "UPDATE")}
		}, http.StatusNoContent},
		"update only": {func(id string) []map[string]any { return []map[string]any{superpathIDRule("sm", id, "UPDATE")} }, http.StatusNoContent},
	} {
		t.Run(name, func(t *testing.T) {
			id, submodel := createMovableAttachment(t, admin, "Restricted")
			installEnvironmentRules(t, admin, test.rules(id)...)
			file := movableElement(submodel, "Restricted")
			file["idShort"] = "Free"
			status, response := runSuperpathRequest(t, http.MethodPut, submodelRoute(id)+"/submodel-elements/Restricted", requestBody(t, file), "", editor)
			require.Equal(t, test.status, status, response)
			if test.status == http.StatusNoContent {
				requireAttachment(t, id, "Free", admin)
				return
			}
			requireAttachment(t, id, "Restricted", admin)
		})
	}
}

// TestWritesWithoutAttachmentMoveStayAllowed checks that rules which name an
// element do not block writes that leave every attachment at its path.
func TestWritesWithoutAttachmentMoveStayAllowed(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	id, submodel := createMovableAttachment(t, admin, "Restricted")
	installEnvironmentRules(t, admin, attachmentMoveRules(id, "Free")...)
	file := movableElement(submodel, "Restricted")
	file["category"] = "changed"
	put := func(path string, body any) {
		t.Helper()
		status, response := runSuperpathRequest(t, http.MethodPut, submodelRoute(id)+path, requestBody(t, body), "", editor)
		require.Equal(t, http.StatusNoContent, status, response)
	}

	put("/submodel-elements/Restricted", file)
	requireAttachment(t, id, "Restricted", admin)
	file["category"] = "changed again"
	put("", submodel)
	requireAttachment(t, id, "Restricted", admin)
	file["idShort"] = "Renamed"
	file["value"] = "/replaced.txt"
	put("/submodel-elements/Restricted", file)
	status, response := runSuperpathRequest(t, http.MethodGet, attachmentRoute(id, "Renamed"), "", "", admin)
	require.Equal(t, http.StatusNotFound, status, response)
}

// TestLegacyAttachmentMoveFollowsAccessRules covers attachments that older releases stored as large objects.
func TestLegacyAttachmentMoveFollowsAccessRules(t *testing.T) {
	admin, editor := superpathTestTokens(t)
	id, submodel := createMovableAttachment(t, admin, "Folder.Restricted")
	file := movableElement(submodel, "Restricted")
	file["value"] = storeLegacyAttachment(t, id, "Restricted")
	requireAttachment(t, id, "Restricted", admin)
	file["idShort"] = "Free"

	installEnvironmentRules(t, admin, attachmentMoveRules(id, "Free")...)
	status, response := runSuperpathRequest(t, http.MethodPut, submodelRoute(id)+"/submodel-elements/Restricted", requestBody(t, file), "", editor)
	require.Equal(t, http.StatusForbidden, status, response)
	requireAttachment(t, id, "Restricted", admin)
}

// storeLegacyAttachment stores the attachment of a File as a large object and returns the File value.
func storeLegacyAttachment(t *testing.T, id, path string) string {
	t.Helper()
	db, err := sql.Open("pgx", testDatabaseURL)
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	dialect := goqu.Dialect("postgres")
	elementID := dialect.From(goqu.T("submodel_element").As("sme")).
		Join(goqu.T("submodel").As("sm"), goqu.On(goqu.I("sme.submodel_id").Eq(goqu.I("sm.id")))).
		Select(goqu.I("sme.id")).Where(goqu.I("sm.submodel_identifier").Eq(id), goqu.I("sme.idshort_path").Eq(path))
	query, args, err := dialect.Insert("file_data").Rows(goqu.Record{
		"id": elementID, "file_oid": goqu.Func("lo_from_bytea", 0, []byte(movedAttachmentContent)),
	}).Returning("file_oid").Prepared(true).ToSQL()
	require.NoError(t, err)
	var oid int64
	require.NoError(t, db.QueryRowContext(t.Context(), query, args...).Scan(&oid))
	value := fmt.Sprint(oid)
	query, args, err = dialect.Update("file_element").Set(goqu.Record{"value": value, "file_name": "legacy.txt"}).
		Where(goqu.C("id").Eq(elementID)).Prepared(true).ToSQL()
	require.NoError(t, err)
	_, err = db.ExecContext(t.Context(), query, args...)
	require.NoError(t, err)
	return value
}

// attachmentMoveRules let the editor write the Submodel and read its File values, but only the attachment at path.
func attachmentMoveRules(id, path string) []map[string]any {
	always := map[string]bool{"$boolean": true}
	return []map[string]any{
		superpathIDRule("aas", id, "READ", "UPDATE"), superpathIDRule("sm", id, "UPDATE"),
		superpathRouteRule(submodelRoute(id), always), superpathRouteRule(attachmentRoute(id, path), always),
	}
}

func createMovableAttachment(t *testing.T, admin, path string) (string, map[string]any) {
	t.Helper()
	id := fmt.Sprintf("urn:test:attachment-move:%d", time.Now().UnixNano())
	file := func(idShort string) map[string]any {
		element := map[string]any{"modelType": "File", "contentType": "text/plain"}
		if idShort != "" {
			element["idShort"] = idShort
		}
		return element
	}
	environment := environmentFixture(id, "Product")
	environment["submodels"].([]any)[0].(map[string]any)["submodelElements"] = []any{
		file("Restricted"),
		map[string]any{"modelType": "SubmodelElementCollection", "idShort": "Folder", "value": []any{file("Restricted")}},
		map[string]any{"modelType": "SubmodelElementList", "idShort": "Files", "typeValueListElement": "File", "value": []any{file(""), file("")}},
	}
	installEnvironmentRules(t, admin)
	requireEnvironmentUpload(t, admin, environment, http.StatusOK)
	payload, contentType := buildAttachmentMultipart(t, []byte(movedAttachmentContent))
	assertAuthorizedUploadStatus(t, attachmentRoute(id, path), payload, contentType, admin, http.StatusNoContent)

	status, body := runSuperpathRequest(t, http.MethodGet, submodelRoute(id), "", "", admin)
	require.Equal(t, http.StatusOK, status, body)
	var submodel map[string]any
	require.NoError(t, json.Unmarshal([]byte(body), &submodel))
	return id, submodel
}

func movableElement(submodel map[string]any, idShort string) map[string]any {
	for _, element := range submodel["submodelElements"].([]any) {
		if element.(map[string]any)["idShort"] == idShort {
			return element.(map[string]any)
		}
	}
	return nil
}

func submodelRoute(id string) string {
	return "/submodels/" + common.EncodeString(id)
}

func attachmentRoute(id, path string) string {
	return submodelRoute(id) + "/submodel-elements/" + path + "/attachment"
}

func requireAttachment(t *testing.T, id, path, token string) {
	t.Helper()
	status, body := runSuperpathRequest(t, http.MethodGet, attachmentRoute(id, path), "", "", token)
	require.Equal(t, http.StatusOK, status, body)
	require.Equal(t, movedAttachmentContent, body)
}

func requestBody(t *testing.T, value any) string {
	t.Helper()
	body, err := json.Marshal(value)
	require.NoError(t, err)
	return string(body)
}
