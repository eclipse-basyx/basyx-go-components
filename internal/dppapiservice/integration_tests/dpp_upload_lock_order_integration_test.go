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

package integration_tests

import (
	"net/http"
	"testing"
	"time"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/binarycontent"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/history"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/testenv"
	"github.com/stretchr/testify/require"
)

// testDPPWritesLockSubmodelsInUploadOrder checks that a passport creation, a
// passport update and an element update do not deadlock with a transaction that
// locks the passport's Submodels in identifier order, as an environment upload
// does.
func testDPPWritesLockSubmodelsInUploadOrder(t *testing.T, baseURL string, databasePort int, idSuffix string, now time.Time) {
	t.Helper()
	dppID := "https://www.example.org/dpp/upload-lock-order/" + idSuffix
	document := lifecycleDPPDocument(dppID, "https://www.example.org/upload-lock-order/"+idSuffix, now)
	document["CarbonFootprint"] = document[lifecycleCarbonFootprintSpec]
	document["contentSpecificationIds"] = []string{lifecycleCarbonFootprintSpec}
	delete(document, lifecycleCarbonFootprintSpec)
	delete(document, lifecycleTechnicalDataSpec)
	patch := map[string]any{lifecycleCarbonFootprintSpec: map[string]any{"PcfCo2eq": 1.5}}
	submodelIDs := []string{dppID + "/submodels/CarbonFootprint", dppID + "/submodels/DppMetadata"}

	created := writeDPPWhileLockingSubmodels(t, databasePort, submodelIDs, http.MethodPost, baseURL+"/v1/dpps", document)
	require.Equal(t, http.StatusCreated, created.Status, string(created.Body))
	updated := writeDPPWhileLockingSubmodels(t, databasePort, submodelIDs, http.MethodPatch, baseURL+"/v1/dpps/"+encodedPathParam(dppID), patch)
	require.Equal(t, http.StatusOK, updated.Status, string(updated.Body))

	addedSection := map[string]any{
		"contentSpecificationIds": []string{lifecycleCarbonFootprintSpec, "battery"},
		"battery":                 map[string]any{"capacity": 5},
	}
	submodelIDs[0] = dppID + "/submodels/Battery"
	extended := writeDPPWhileLockingSubmodels(t, databasePort, submodelIDs, http.MethodPatch, baseURL+"/v1/dpps/"+encodedPathParam(dppID), addedSection)
	require.Equal(t, http.StatusOK, extended.Status, string(extended.Body))
	assertSubmodelIdentifierExists(t, databasePort, submodelIDs[0], true)

	elementDPPID := dppID + "/element"
	elementDPP := testenv.DoHTTP(t, http.MethodPost, baseURL+"/v1/dpps", mustMarshal(t, lifecycleDPPDocument(elementDPPID, elementDPPID+"/product", now)), nil)
	require.Equal(t, http.StatusCreated, elementDPP.Status, string(elementDPP.Body))
	elementURL := baseURL + "/v1/dpps/" + encodedPathParam(elementDPPID) + "/elements/" + encodedPathParam(dppElementJSONPath(lifecycleTechnicalDataSpec, "energyClass"))
	submodelIDs = []string{elementDPPID + "/submodels/DppMetadata", submodelIDBySemanticID(t, databasePort, elementDPPID, lifecycleTechnicalDataSpec)}
	require.IsIncreasing(t, submodelIDs)
	elementUpdated := writeDPPWhileLockingSubmodels(t, databasePort, submodelIDs, http.MethodPatch, elementURL, "B")
	require.Equal(t, http.StatusOK, elementUpdated.Status, string(elementUpdated.Body))
}

// testDPPDeleteLocksContentInUploadOrder checks that a passport deletion does not
// deadlock with a transaction that locks binary content of the metadata Submodel
// before the AAS descriptor, as an environment upload does.
func testDPPDeleteLocksContentInUploadOrder(t *testing.T, client *http.Client, baseURL, aasBaseURL string, databasePort int, idSuffix string, now time.Time) {
	t.Helper()
	dppID := "https://www.example.org/dpp/upload-content-order/" + idSuffix
	doJSON(t, client, http.MethodPost, baseURL+"/v1/dpps", lifecycleDPPDocument(dppID, dppID+"/product", now), http.StatusCreated)
	metadataID := dppID + "/submodels/DppMetadata"
	elementsURL := aasBaseURL + "/submodels/" + common.EncodeString(metadataID) + "/submodel-elements"
	doJSON(t, client, http.MethodPost, elementsURL, map[string]any{"modelType": "File", "idShort": "manual", "contentType": "text/plain"}, http.StatusCreated)
	uploadAttachment(t, client, elementsURL+"/manual/attachment", "manual.txt", []byte("metadata attachment "+idSuffix))

	db := openDPPIntegrationDatabase(t, databasePort)
	defer func() { _ = db.Close() }()
	uploadOrder, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { _ = uploadOrder.Rollback() }()
	owners := binarycontent.ContentOwners{SubmodelIdentifiers: []string{metadataID}}
	require.NoError(t, binarycontent.LockAffectedContentRowsTx(t.Context(), uploadOrder, owners, nil))
	deleted := startDPPDelete(t.Context(), client, baseURL, dppID)
	waitForDeleteBlockedByTransaction(t, db, uploadOrder)
	require.NoError(t, history.AcquireMutationLocksTx(t.Context(), uploadOrder, history.TableDescriptor, []string{dppID}))
	require.NoError(t, uploadOrder.Commit())
	result := <-deleted
	require.NoError(t, result.err)
	require.Equal(t, http.StatusNoContent, result.status)
}

// writeDPPWhileLockingSubmodels locks the first Submodel, starts the DPP write,
// and locks the second Submodel once the DPP write waits.
func writeDPPWhileLockingSubmodels(t *testing.T, databasePort int, submodelIDs []string, method, dppURL string, body any) testenv.HTTPResult {
	t.Helper()
	db := openDPPIntegrationDatabase(t, databasePort)
	defer func() { _ = db.Close() }()
	uploadOrder, err := db.BeginTx(t.Context(), nil)
	require.NoError(t, err)
	defer func() { _ = uploadOrder.Rollback() }()

	require.NoError(t, history.AcquireMutationLocksTx(t.Context(), uploadOrder, history.TableSubmodel, submodelIDs[:1]))
	written := make(chan testenv.HTTPResult, 1)
	go func() {
		defer close(written)
		written <- testenv.DoHTTP(t, method, dppURL, mustMarshal(t, body), nil)
	}()
	testenv.WaitForLockWaiters(t, db, 1)
	require.NoError(t, history.AcquireMutationLocksTx(t.Context(), uploadOrder, history.TableSubmodel, submodelIDs[1:]))
	require.NoError(t, uploadOrder.Commit())
	return <-written
}
