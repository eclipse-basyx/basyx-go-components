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

package testenv

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

const (
	descriptorRaceAttempts = 100
	// descriptorRaceOffset delays one of the requests in growing steps, so it
	// reaches the server at different points of the other one.
	descriptorRaceOffset = 200 * time.Microsecond
)

// RunDescriptorWriteRaceConformance verifies the specified answers when two
// clients write the same registry descriptor at the same time.
func RunDescriptorWriteRaceConformance(t *testing.T, collectionURL string, descriptorInterface string) {
	t.Helper()

	for _, race := range []struct {
		first, second string
		existing      bool
		allowed       [][2]int
	}{
		{first: http.MethodPut, second: http.MethodPut, allowed: [][2]int{{201, 204}, {204, 201}}},
		{first: http.MethodPost, second: http.MethodPost, allowed: [][2]int{{201, 409}, {409, 201}}},
		{first: http.MethodPut, second: http.MethodPost, allowed: [][2]int{{201, 409}, {204, 201}}},
		{first: http.MethodPut, second: http.MethodDelete, existing: true, allowed: [][2]int{{204, 204}, {201, 204}}},
	} {
		t.Run(race.first+race.second, func(t *testing.T) {
			for attempt := range descriptorRaceAttempts {
				id := fmt.Sprintf("urn:example:descriptor:race:%d:%d", time.Now().UnixNano(), attempt)
				send := func(method string, idShort string) (int, string, error) {
					return sendRaceDescriptor(collectionURL, descriptorInterface, method, id, idShort)
				}
				t.Cleanup(func() { _, _, _ = send(http.MethodDelete, "") })
				if race.existing {
					status, body, err := send(http.MethodPost, "before")
					require.NoError(t, err)
					require.Equal(t, http.StatusCreated, status, "response=%s", body)
				}

				statuses, bodies := raceDescriptorWrites(t, attempt, [2]string{race.first, race.second}, send)
				require.Contains(t, race.allowed, statuses, "responses=%s, %s", bodies[0], bodies[1])
			}
		})
	}
}

func raceDescriptorWrites(
	t *testing.T,
	attempt int,
	methods [2]string,
	send func(method string, idShort string) (int, string, error),
) ([2]int, [2]string) {
	t.Helper()

	var statuses [2]int
	var bodies [2]string
	var errs [2]error
	start := make(chan struct{})
	var requests sync.WaitGroup
	for i, method := range methods {
		requests.Go(func() {
			<-start
			if i == attempt%2 {
				time.Sleep(time.Duration(attempt%20) * descriptorRaceOffset)
			}
			statuses[i], bodies[i], errs[i] = send(method, fmt.Sprintf("writer%d", i))
		})
	}
	close(start)
	requests.Wait()
	require.NoError(t, errs[0])
	require.NoError(t, errs[1])
	return statuses, bodies
}

func sendRaceDescriptor(collectionURL string, descriptorInterface string, method string, id string, idShort string) (int, string, error) {
	url := collectionURL
	if method != http.MethodPost {
		url += "/" + base64.RawURLEncoding.EncodeToString([]byte(id))
	}
	body := fmt.Sprintf(
		`{"id":"%s","idShort":"%s","endpoints":[{"interface":"%s","protocolInformation":{"href":"https://example.com/descriptor","endpointProtocol":"https"}}]}`,
		id, idShort, descriptorInterface,
	)
	request, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		return 0, "", err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := (&http.Client{Timeout: 10 * time.Second}).Do(request)
	if err != nil {
		return 0, "", err
	}
	defer func() { _ = response.Body.Close() }()
	responseBody, err := io.ReadAll(response.Body)
	return response.StatusCode, string(responseBody), err
}
