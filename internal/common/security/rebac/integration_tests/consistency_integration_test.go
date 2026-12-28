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
// Author: Aaron Zielstorff ( Fraunhofer IESE )

package rebacintegration

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	neturl "net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/binarycontent"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/descriptors"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/security/rebac"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

// asyncCall sends a request from another goroutine, so a test can hold
// database locks meanwhile. It never calls t, which is not goroutine-safe.
func asyncCall(bearer string, method string, url string, body io.Reader, contentType string, headers map[string]string) <-chan response {
	return asyncCallAfter(nil, bearer, method, url, body, contentType, headers)
}

// asyncCallAfter sends the request once start is closed; a nil start sends
// it right away.
func asyncCallAfter(start <-chan struct{}, bearer string, method string, url string, body io.Reader, contentType string, headers map[string]string) <-chan response {
	done := make(chan response, 1)
	go func() {
		if start != nil {
			<-start
		}
		result := response{status: -1}
		defer func() { done <- result }()
		request, err := http.NewRequestWithContext(context.Background(), method, url, body)
		if err != nil {
			return
		}
		request.Header.Set("Authorization", "Bearer "+bearer)
		if contentType != "" {
			request.Header.Set("Content-Type", contentType)
		}
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		reply, err := testenv.HTTPClient().Do(request)
		if err != nil {
			return
		}
		defer func() { _ = reply.Body.Close() }()
		payload, _ := io.ReadAll(reply.Body)
		result = response{status: reply.StatusCode, body: payload, header: reply.Header}
	}()
	return done
}

func jsonBody(t *testing.T, value any) io.Reader {
	t.Helper()
	payload, err := json.Marshal(value)
	require.NoError(t, err)
	return bytes.NewReader(payload)
}

// awaitLockWaiter waits until a session waits for a row lock of
// rebac_object_revision or until the request completed without waiting.
func awaitLockWaiter(t *testing.T, db *sql.DB, done <-chan response) (response, bool) {
	t.Helper()
	return awaitBlockedStatement(t, db, done, "%rebac_object_revision%")
}

// awaitBlockedStatement waits until a statement matching pattern waits for a
// lock or until the request completed without waiting.
func awaitBlockedStatement(t *testing.T, db *sql.DB, done <-chan response, pattern string) (response, bool) {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").From("pg_stat_activity").Select(goqu.COUNT("*")).Where(
		goqu.C("wait_event_type").Eq("Lock"),
		goqu.L("query ILIKE ?", pattern),
	).ToSQL()
	require.NoError(t, err)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case result := <-done:
			return result, true
		default:
		}
		var waiting int
		require.NoError(t, db.QueryRowContext(t.Context(), query, args...).Scan(&waiting))
		if waiting > 0 {
			return response{}, false
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the request neither waited in a statement like %s nor completed", pattern)
	return response{}, false
}

func accessKey(t *testing.T, db *sql.DB, kind rebac.ResourceKind, identifier string) string {
	t.Helper()
	authUUID, found, err := rebac.LookupAuthUUID(t.Context(), db, kind, identifier)
	require.NoError(t, err)
	require.True(t, found)
	return rebac.ResourceKey(kind.ObjectType, authUUID)
}

// forgetAccessRevision leaves a Submodel as if it was stored before ReBAC was
// enabled and its access never changed.
func forgetAccessRevision(t *testing.T, db *sql.DB, submodelID string) {
	t.Helper()
	require.NoError(t, common.ExecuteInTransaction(db, "REBACIT-STARTTX", "REBACIT-COMMIT", func(tx *sql.Tx) error {
		return rebac.DeleteObjectRevisions(t.Context(), tx, []string{accessKey(t, db, rebac.KindSubmodel, submodelID)})
	}))
}

// revokeWhileLocked locks the access revision of a Submodel, removes the
// grants of user in the same transaction and returns the open transaction.
func revokeWhileLocked(t *testing.T, db *sql.DB, identifier string, user string) *sql.Tx {
	t.Helper()
	objectKey := accessKey(t, db, rebac.KindSubmodel, identifier)
	dialect := goqu.Dialect("postgres")
	tx, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	lock, args, err := dialect.From("rebac_object_revision").Select("revision").
		Where(goqu.C("object_key").Eq(objectKey)).ForUpdate(goqu.Wait).ToSQL()
	require.NoError(t, err)
	var revision int64
	require.NoError(t, tx.QueryRowContext(t.Context(), lock, args...).Scan(&revision))
	revoke, args, err := dialect.Delete("rebac_grant").Where(
		goqu.C("object_key").Eq(objectKey), goqu.C("subject_key").Eq(rebac.UserKey(issuer, subject(t, user))),
	).ToSQL()
	require.NoError(t, err)
	_, err = tx.ExecContext(t.Context(), revoke, args...)
	require.NoError(t, err)
	return tx
}

func TestRevokedManagersCannotCompleteStaleWrites(t *testing.T) {
	db := openDB(t)
	identifier := createSubmodel(t, submodelURL, "alice", "stale-manager")
	accessURL := submodelAccess(submodelURL, identifier)
	expiresAt := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for name, send := range map[string]func() <-chan response{
		"grants with If-Match *": func() <-chan response {
			body := jsonBody(t, map[string]any{"grants": []grant{userGrant(t, "owner", "bob"), userGrant(t, "viewer", "eve")}})
			return asyncCall(token(t, "bob"), http.MethodPut, accessURL+"/grants", body, "application/json", map[string]string{"If-Match": "*"})
		},
		"invitation": func() <-chan response {
			body := jsonBody(t, map[string]any{"relation": "viewer", "expiresAt": expiresAt})
			return asyncCall(token(t, "bob"), http.MethodPost, accessURL+"/invitations", body, "application/json", nil)
		},
	} {
		t.Run(name, func(t *testing.T) {
			setGrants(t, "alice", accessURL, []grant{userGrant(t, "owner", "alice"), userGrant(t, "owner", "bob")})
			tx := revokeWhileLocked(t, db, identifier, "bob")
			done := send()
			result, completed := awaitLockWaiter(t, db, done)
			require.NoError(t, tx.Commit())
			if !completed {
				result = <-done
			}
			expectStatus(t, http.StatusNotFound, result, "a manager revoked while the change waited must not complete it")
			grants, _ := readAccess(t, "alice", accessURL)
			require.Equal(t, []grant{userGrant(t, "owner", "alice")}, grants)
			invitations := call(t, "alice", http.MethodGet, accessURL+"/invitations", nil, nil)
			require.JSONEq(t, `{"invitations":[]}`, string(invitations.body))
		})
	}
}

// stalledUpload starts a multipart upload whose body only completes when
// release is called, so the access decision is taken long before the
// package is persisted.
func stalledUpload(bearer string, method string, url string, fileName string, content []byte) (<-chan response, func()) {
	reader, writer := io.Pipe()
	form := multipart.NewWriter(writer)
	release := make(chan struct{})
	go func() {
		part, err := form.CreateFormFile("file", fileName)
		if err == nil {
			<-release
			_, err = part.Write(content)
		}
		if err == nil {
			err = form.Close()
		}
		_ = writer.CloseWithError(err)
	}()
	return asyncCall(bearer, method, url, reader, form.FormDataContentType(), nil), func() { close(release) }
}

func TestCreatingPackageUploadsNeverOverwriteAnotherPackage(t *testing.T) {
	bootstrapCreators(t)
	content, err := os.ReadFile(samplePackage)
	require.NoError(t, err)
	packageURL := packagesURL + "/packages/" + enc(strings.ReplaceAll(unique("race"), ":", "-"))

	done, release := stalledUpload(token(t, "carol"), http.MethodPut, packageURL, "carol.aasx", content)
	time.Sleep(500 * time.Millisecond)
	expectStatus(t, http.StatusCreated, uploadFile(t, "alice", http.MethodPut, packageURL, "alice.aasx", content), "alice creates the package meanwhile")
	release()
	result := <-done
	expectStatus(t, http.StatusForbidden, result, "carol's creation right must not overwrite alice's package")

	stored := call(t, "alice", http.MethodGet, packageURL, nil, nil)
	expectStatus(t, http.StatusOK, stored, "alice still reads her package")
	require.Equal(t, "alice.aasx", stored.header.Get("X-FileName"), "the package keeps alice's content")
}

func TestAccessETagsAreBoundToTheirObject(t *testing.T) {
	first := createSubmodel(t, submodelURL, "alice", "etag-first")
	second := createSubmodel(t, submodelURL, "alice", "etag-second")
	_, firstTag := readAccess(t, "alice", submodelAccess(submodelURL, first))
	_, secondTag := readAccess(t, "alice", submodelAccess(submodelURL, second))
	require.NotEqual(t, firstTag, secondTag, "equal revisions of different objects have different ETags")
	body := map[string]any{"grants": []grant{userGrant(t, "owner", "alice"), userGrant(t, "viewer", "bob")}}
	stale := call(t, "alice", http.MethodPut, submodelAccess(submodelURL, second)+"/grants", body, map[string]string{"If-Match": firstTag})
	expectStatus(t, http.StatusPreconditionFailed, stale, "the ETag of another object is rejected")
}

func TestAcceptingAndRevokingAnInvitationConcurrentlyNeverFails(t *testing.T) {
	identifier := createSubmodel(t, submodelURL, "alice", "invitation-race")
	accessURL := submodelAccess(submodelURL, identifier)
	aliceBearer, bobBearer := token(t, "alice"), token(t, "bob")
	expiresAt := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for attempt := 0; attempt < 30; attempt++ {
		created := call(t, "alice", http.MethodPost, accessURL+"/invitations", map[string]any{"relation": "viewer", "expiresAt": expiresAt}, nil)
		expectStatus(t, http.StatusCreated, created, "create invitation")
		invitation := created.json(t)
		start := make(chan struct{})
		accepted := asyncCallAfter(start, bobBearer, http.MethodPost, submodelURL+"/security/rebac/invitations/accept",
			jsonBody(t, map[string]any{"token": invitation["token"]}), "application/json", nil)
		revoked := asyncCallAfter(start, aliceBearer, http.MethodDelete, accessURL+"/invitations/"+invitation["id"].(string), nil, "", nil)
		close(start)
		acceptance, revocation := <-accepted, <-revoked
		require.Contains(t, []int{http.StatusOK, http.StatusNotFound}, acceptance.status, "attempt %d: accept: %s", attempt, acceptance.body)
		require.Equal(t, http.StatusNoContent, revocation.status, "attempt %d: revoke: %s", attempt, revocation.body)
	}
}

// awaitLockWaiters waits until count sessions wait for a lock of any kind.
func awaitLockWaiters(t *testing.T, db *sql.DB, count int) {
	t.Helper()
	query, args, err := goqu.Dialect("postgres").From("pg_stat_activity").Select(goqu.COUNT("*")).
		Where(goqu.C("wait_event_type").Eq("Lock")).ToSQL()
	require.NoError(t, err)
	require.Eventually(t, func() bool {
		var waiting int
		return db.QueryRowContext(t.Context(), query, args...).Scan(&waiting) == nil && waiting == count
	}, 10*time.Second, 50*time.Millisecond, "%d sessions wait for a lock", count)
}

// TestDeletingASubmodelThroughItsShellAndDirectlyNeverDeadlocks queues both
// deletions of a linked Submodel behind its access revision, the one through
// the shell first.
func TestDeletingASubmodelThroughItsShellAndDirectlyNeverDeadlocks(t *testing.T) {
	bootstrapCreators(t)
	db := openDB(t)
	for name, service := range map[string]struct{ shells, submodels string }{
		"without registry integration": {shells: aasURL, submodels: submodelURL},
		"with registry integration":    {shells: environmentURL, submodels: environmentURL},
	} {
		t.Run(name, func(t *testing.T) {
			submodelID := createSubmodel(t, service.submodels, "alice", "delete-race")
			shellID := unique("aas")
			created := call(t, "alice", http.MethodPost, service.shells+"/shells", shell(shellID, submodelID), nil)
			expectStatus(t, http.StatusCreated, created, "create shell")
			accessURL := submodelAccess(service.submodels, submodelID)
			_, etag := readAccess(t, "alice", accessURL)
			approved := call(t, "alice", http.MethodPut, accessURL+"/inheritance", map[string]any{"aasIds": []string{shellID}}, map[string]string{"If-Match": etag})
			expectStatus(t, http.StatusOK, approved, "approve link")

			bearer := token(t, "alice")
			blocker := revokeWhileLocked(t, db, submodelID, "bob")
			defer func() { _ = blocker.Rollback() }()
			nested := asyncCall(bearer, http.MethodDelete, service.shells+"/shells/"+enc(shellID)+"/submodels/"+enc(submodelID), nil, "", nil)
			awaitLockWaiters(t, db, 1)
			direct := asyncCall(bearer, http.MethodDelete, service.submodels+"/submodels/"+enc(submodelID), nil, "", nil)
			awaitLockWaiters(t, db, 2)
			require.NoError(t, blocker.Commit())

			expectStatus(t, http.StatusNoContent, <-nested, "delete through the shell")
			expectStatus(t, http.StatusNotFound, <-direct, "delete the already deleted Submodel")
		})
	}
}

func TestChangingLinksWhileRemovingTheReferenceNeverFails(t *testing.T) {
	bootstrapCreators(t)
	aliceBearer := token(t, "alice")
	for attempt := 0; attempt < 20; attempt++ {
		submodelID := createSubmodel(t, environmentURL, "alice", "link-race")
		shellID := unique("aas")
		expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, environmentURL+"/shells", shell(shellID, submodelID), nil), "create shell")
		accessURL := submodelAccess(environmentURL, submodelID)
		_, etag := readAccess(t, "alice", accessURL)
		approved := call(t, "alice", http.MethodPut, accessURL+"/inheritance", map[string]any{"aasIds": []string{shellID}}, map[string]string{"If-Match": etag})
		expectStatus(t, http.StatusOK, approved, "approve link")

		start := make(chan struct{})
		unlinked := asyncCallAfter(start, aliceBearer, http.MethodPut, accessURL+"/inheritance",
			jsonBody(t, map[string]any{"aasIds": []string{}}), "application/json", map[string]string{"If-Match": approved.header.Get("ETag")})
		dereferenced := asyncCallAfter(start, aliceBearer, http.MethodDelete,
			environmentURL+"/shells/"+enc(shellID)+"/submodel-refs/"+enc(submodelID), nil, "", nil)
		close(start)
		links, reference := <-unlinked, <-dereferenced
		require.Contains(t, []int{http.StatusOK, http.StatusPreconditionFailed}, links.status, "attempt %d: links: %s", attempt, links.body)
		require.Equal(t, http.StatusNoContent, reference.status, "attempt %d: reference: %s", attempt, reference.body)
	}
}

// createLinkedShell creates a shell and a Submodel with an approved link.
func createLinkedShell(t *testing.T, owner string) (string, string) {
	t.Helper()
	shellID, submodelID := createShellWithSubmodel(t, owner)
	accessURL := submodelAccess(environmentURL, submodelID)
	_, etag := readAccess(t, owner, accessURL)
	approved := call(t, owner, http.MethodPut, accessURL+"/inheritance", map[string]any{"aasIds": []string{shellID}}, map[string]string{"If-Match": etag})
	expectStatus(t, http.StatusOK, approved, "approve link")
	return shellID, submodelID
}

// TestUploadDroppingAReferenceWhileDeletingTheSubmodelNeverFails stops the
// deletion between the access revision of the Submodel and the descriptor of
// the shell, while an upload that replaces the shell needs both.
func TestUploadDroppingAReferenceWhileDeletingTheSubmodelNeverFails(t *testing.T) {
	bootstrapCreators(t)
	shellID, submodelID := createLinkedShell(t, "alice")
	environment, err := json.Marshal(map[string]any{"assetAdministrationShells": []any{shell(shellID)}})
	require.NoError(t, err)

	db := openDB(t)
	blocker, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	require.NoError(t, descriptors.LockSubmodelDescriptorsTx(t.Context(), blocker, submodelID))

	bearer := token(t, "alice")
	deleted := asyncCall(bearer, http.MethodDelete, environmentURL+"/submodels/"+enc(submodelID), nil, "", nil)
	_, completed := awaitBlockedStatement(t, db, deleted, "%pg_advisory_xact_lock%")
	require.False(t, completed, "the deletion waits for the Submodel descriptor")
	uploaded, finishUpload := stalledUpload(bearer, http.MethodPost, environmentURL+"/upload", "environment.json", environment)
	finishUpload()
	_, completed = awaitLockWaiter(t, db, uploaded)
	require.False(t, completed, "the upload waits for the access revision of the Submodel")
	require.NoError(t, blocker.Commit())

	deletion, upload := <-deleted, <-uploaded
	require.Equal(t, http.StatusNoContent, deletion.status, "delete: %s", deletion.body)
	require.Equal(t, http.StatusOK, upload.status, "upload: %s", upload.body)
}

// TestReplacingAShellLocksAccessBeforeItsThumbnail replaces a shell without its
// thumbnail and reference while another transaction locks the access revision
// of the Submodel and then the thumbnail content, as uploads and Submodel
// deletions do.
func TestReplacingAShellLocksAccessBeforeItsThumbnail(t *testing.T) {
	bootstrapCreators(t)
	shellID, submodelID := createLinkedShell(t, "alice")
	shellURL := environmentURL + "/shells/" + enc(shellID)
	thumbnail := uploadFile(t, "alice", http.MethodPut, shellURL+"/asset-information/thumbnail", "logo.png", []byte(shellID))
	expectStatus(t, http.StatusNoContent, thumbnail, "store thumbnail")

	db := openDB(t)
	other := revokeWhileLocked(t, db, submodelID, "bob")
	defer func() { _ = other.Rollback() }()
	replaced := asyncCall(token(t, "alice"), http.MethodPut, shellURL, jsonBody(t, shell(shellID)), "application/json", nil)
	_, completed := awaitLockWaiter(t, db, replaced)
	require.False(t, completed, "the shell update waits for the access revision of the Submodel")
	owners := binarycontent.ContentOwners{AASIdentifiers: []string{shellID}}
	require.NoError(t, binarycontent.LockAffectedContentRowsTx(t.Context(), other, owners, nil))
	require.NoError(t, other.Commit())

	replacement := <-replaced
	require.Equal(t, http.StatusNoContent, replacement.status, "replace shell: %s", replacement.body)
}

// TestDeletingAPassportWhileChangingItsLinksNeverDeadlocks queues a change of
// the inheritance links and then the deletion of the passport behind the
// access revision of the passport's metadata.
func TestDeletingAPassportWhileChangingItsLinksNeverDeadlocks(t *testing.T) {
	bootstrapCreators(t)
	db := openDB(t)
	for name, change := range map[string]struct{ linkedBefore, linkedAfter bool }{
		"approving the link": {linkedAfter: true},
		"removing the link":  {linkedBefore: true},
	} {
		t.Run(name, func(t *testing.T) {
			passportID, document := passport()
			expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, passportsURL+"/v1/dpps", document, nil), "create passport")
			metadataID := passportID + "/submodels/DppMetadata"
			inheritanceURL := submodelAccess(submodelURL, metadataID) + "/inheritance"
			links := func(linked bool) map[string]any {
				if linked {
					return map[string]any{"aasIds": []string{passportID}}
				}
				return map[string]any{"aasIds": []string{}}
			}
			anyVersion := map[string]string{"If-Match": "*"}
			expectStatus(t, http.StatusOK, call(t, "alice", http.MethodPut, inheritanceURL, links(change.linkedBefore), anyVersion), "prepare link")

			bearer := token(t, "alice")
			blocker := revokeWhileLocked(t, db, metadataID, "bob")
			defer func() { _ = blocker.Rollback() }()
			changed := asyncCall(bearer, http.MethodPut, inheritanceURL, jsonBody(t, links(change.linkedAfter)), "application/json", anyVersion)
			awaitLockWaiters(t, db, 1)
			deleted := asyncCall(bearer, http.MethodDelete, passportsURL+"/v1/dpps/"+neturl.PathEscape(passportID), nil, "", nil)
			awaitLockWaiters(t, db, 2)
			require.NoError(t, blocker.Commit())

			expectStatus(t, http.StatusOK, <-changed, "change link")
			expectStatus(t, http.StatusNoContent, <-deleted, "delete passport")
		})
	}
}

// TestDeletingAPassportWithoutAccessRevisionNeverDeadlocks covers a Submodel
// that was stored before ReBAC was enabled. The deletion waits for the access
// revision of the passport's shell while the first link is approved.
func TestDeletingAPassportWithoutAccessRevisionNeverDeadlocks(t *testing.T) {
	bootstrapCreators(t)
	passportID, document := passport()
	expectStatus(t, http.StatusCreated, call(t, "alice", http.MethodPost, passportsURL+"/v1/dpps", document, nil), "create passport")
	metadataID := passportID + "/submodels/DppMetadata"
	inheritanceURL := submodelAccess(submodelURL, metadataID) + "/inheritance"
	anyVersion := map[string]string{"If-Match": "*"}
	expectStatus(t, http.StatusOK, call(t, "alice", http.MethodPut, inheritanceURL, map[string]any{"aasIds": []string{}}, anyVersion), "remove link")

	db := openDB(t)
	forgetAccessRevision(t, db, metadataID)
	blocker, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	_, err = rebac.LockObjectRevision(t.Context(), blocker, accessKey(t, db, rebac.KindAAS, passportID))
	require.NoError(t, err)

	bearer := token(t, "alice")
	deleted := asyncCall(bearer, http.MethodDelete, passportsURL+"/v1/dpps/"+neturl.PathEscape(passportID), nil, "", nil)
	awaitLockWaiters(t, db, 1)
	approved := asyncCall(bearer, http.MethodPut, inheritanceURL, jsonBody(t, map[string]any{"aasIds": []string{passportID}}), "application/json", anyVersion)
	awaitLockWaiters(t, db, 2)
	require.NoError(t, blocker.Commit())

	expectStatus(t, http.StatusNoContent, <-deleted, "delete passport")
	expectStatus(t, http.StatusNotFound, <-approved, "approve the link of a deleted passport")
}

// TestApprovingTheFirstLinkWaitsForAnUploadDroppingTheReference stops an upload
// at the shell descriptor, after it locked the access of a Submodel that had no
// access revision. A link approved meanwhile could deadlock the upload with a
// deletion of the Submodel.
func TestApprovingTheFirstLinkWaitsForAnUploadDroppingTheReference(t *testing.T) {
	bootstrapCreators(t)
	shellID, submodelID := createShellWithSubmodel(t, "alice")
	environment, err := json.Marshal(map[string]any{"assetAdministrationShells": []any{shell(shellID)}})
	require.NoError(t, err)

	db := openDB(t)
	forgetAccessRevision(t, db, submodelID)
	blocker, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { _ = blocker.Rollback() }()
	require.NoError(t, descriptors.LockAdministrationShellDescriptorsTx(t.Context(), blocker, shellID))

	bearer := token(t, "alice")
	uploaded, finishUpload := stalledUpload(bearer, http.MethodPost, environmentURL+"/upload", "environment.json", environment)
	finishUpload()
	_, completed := awaitBlockedStatement(t, db, uploaded, "%pg_advisory_xact_lock%")
	require.False(t, completed, "the upload waits for the shell descriptor")
	approved := asyncCall(bearer, http.MethodPut, submodelAccess(environmentURL, submodelID)+"/inheritance",
		jsonBody(t, map[string]any{"aasIds": []string{shellID}}), "application/json", map[string]string{"If-Match": "*"})
	_, completed = awaitLockWaiter(t, db, approved)
	require.False(t, completed, "the approval waits for the upload")
	require.NoError(t, blocker.Commit())

	expectStatus(t, http.StatusOK, <-uploaded, "upload")
	expectStatus(t, http.StatusBadRequest, <-approved, "approve a link without a reference")
}
