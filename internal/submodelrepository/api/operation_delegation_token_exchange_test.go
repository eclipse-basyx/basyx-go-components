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

package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/stretchr/testify/require"
)

const (
	tokenExchangeTestMarker  = "UPSTREAM-MARKER-7f3a"
	tokenExchangeTestSuccess = `{"access_token":"exchanged-token","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer"}`
)

type tokenExchangeTestServer struct {
	*httptest.Server
	calls    atomic.Int32
	requests chan *http.Request
}

// newTokenExchangeTestServer starts a TLS token endpoint and points the shared
// token exchange client at it, so tests using it must not run in parallel.
func newTokenExchangeTestServer(t *testing.T, handler http.HandlerFunc) *tokenExchangeTestServer {
	t.Helper()

	server := &tokenExchangeTestServer{requests: make(chan *http.Request, 4)}
	server.Server = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		server.calls.Add(1)
		if err := r.ParseForm(); err != nil {
			t.Errorf("SMREPO-TOKEXCHTEST-PARSEFORM %v", err)
		}
		server.requests <- r
		handler(w, r)
	}))
	t.Cleanup(server.Close)

	originalTransport := tokenExchangeHTTPClient.Transport
	tokenExchangeHTTPClient.Transport = server.Client().Transport
	t.Cleanup(func() { tokenExchangeHTTPClient.Transport = originalTransport })
	return server
}

func respondTokenExchange(status int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

func newCapturingDelegationTarget(t *testing.T) (*httptest.Server, *atomic.Int32, *atomic.Value) {
	t.Helper()

	calls := &atomic.Int32{}
	authorization := &atomic.Value{}
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		authorization.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	t.Cleanup(target.Close)
	t.Setenv(delegationTrustedHostsKey, mustParseDelegationTestURL(t, target.URL).Host)
	return target, calls, authorization
}

func exchangeConfig(tokenEndpoint string) common.DelegationTokenExchangeConfig {
	return common.DelegationTokenExchangeConfig{
		TokenEndpoint:  tokenEndpoint + "/token",
		ClientID:       "delegation-client",
		ClientSecret:   "inline-secret",
		TargetAudience: "delegation-target",
		Scopes:         []string{"read", "invoke"},
	}
}

func contextWithDelegation(t *testing.T, delegationCfg common.DelegationConfig, header string) context.Context {
	t.Helper()

	cfg := &common.Config{}
	cfg.General.Delegation = delegationCfg
	ctx := common.ContextWithConfig(t.Context(), cfg)
	if header == "" {
		return ctx
	}
	return common.WithAuthorizationHeader(ctx, header)
}

func exchangeContext(t *testing.T, exchangeCfg common.DelegationTokenExchangeConfig, header string) context.Context {
	t.Helper()
	return contextWithDelegation(t, common.DelegationConfig{AuthMode: common.DelegationAuthModeExchange, TokenExchange: exchangeCfg}, header)
}

func TestResolveOutboundAuthorizationExchangesToken(t *testing.T) {
	server := newTokenExchangeTestServer(t, respondTokenExchange(http.StatusOK, tokenExchangeTestSuccess))
	cfg := exchangeConfig(server.URL)
	ctx := exchangeContext(t, cfg, "bEaReR caller+token&value=1")

	authorization, err := resolveOutboundAuthorization(ctx)
	require.NoError(t, err)
	require.Equal(t, "Bearer exchanged-token", authorization)
	require.Equal(t, "bEaReR caller+token&value=1", common.AuthorizationHeaderFromContext(ctx))
	require.Equal(t, int32(1), server.calls.Load())

	req := <-server.requests
	require.Equal(t, http.MethodPost, req.Method)
	require.Equal(t, "/token", req.URL.Path)
	require.Equal(t, "application/x-www-form-urlencoded", req.Header.Get("Content-Type"))
	clientID, secret, ok := req.BasicAuth()
	require.True(t, ok)
	require.Equal(t, cfg.ClientID, clientID)
	require.Equal(t, cfg.ClientSecret, secret)
	require.Equal(t, url.Values{
		"grant_type":           {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token":        {"caller+token&value=1"},
		"subject_token_type":   {"urn:ietf:params:oauth:token-type:access_token"},
		"requested_token_type": {"urn:ietf:params:oauth:token-type:access_token"},
		"audience":             {"delegation-target"},
		"scope":                {"read invoke"},
	}, req.PostForm)
}

func TestBuildTokenExchangeFormNormalizesScopes(t *testing.T) {
	form := buildTokenExchangeForm(common.DelegationTokenExchangeConfig{Scopes: []string{"read", " invoke", "", "  "}}, "subject")
	require.Equal(t, "read invoke", form.Get("scope"))

	form = buildTokenExchangeForm(common.DelegationTokenExchangeConfig{Scopes: []string{" ", ""}}, "subject")
	require.NotContains(t, form, "scope")
}

func TestDelegatedOperationAuthorizationModes(t *testing.T) {
	tokenServer := newTokenExchangeTestServer(t, respondTokenExchange(http.StatusOK, tokenExchangeTestSuccess))
	target, _, authorization := newCapturingDelegationTarget(t)
	tests := []struct {
		name     string
		cfg      common.DelegationConfig
		expected string
	}{
		{name: "legacy default forwards", cfg: common.DelegationConfig{}, expected: "Bearer caller"},
		{name: "forward", cfg: common.DelegationConfig{AuthMode: common.DelegationAuthModeForward}, expected: "Bearer caller"},
		{name: "none omits header", cfg: common.DelegationConfig{AuthMode: common.DelegationAuthModeNone}, expected: ""},
		{name: "exchange sends exchanged token", cfg: common.DelegationConfig{AuthMode: common.DelegationAuthModeExchange, TokenExchange: exchangeConfig(tokenServer.URL)}, expected: "Bearer exchanged-token"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, _, err := doDelegatedOperationCall(contextWithDelegation(t, test.cfg, "Bearer caller"), target.URL, []types.IOperationVariable{}, time.Second)
			require.NoError(t, err)
			require.Equal(t, test.expected, authorization.Load())
		})
	}
}

func TestTokenExchangeEncodesClientCredentials(t *testing.T) {
	server := newTokenExchangeTestServer(t, respondTokenExchange(http.StatusOK, tokenExchangeTestSuccess))
	cfg := exchangeConfig(server.URL)
	cfg.ClientID = "client:id"
	cfg.ClientSecret = "se+cret"

	_, err := resolveOutboundAuthorization(exchangeContext(t, cfg, "Bearer caller"))
	require.NoError(t, err)

	clientID, secret, ok := (<-server.requests).BasicAuth()
	require.True(t, ok)
	require.Equal(t, "client%3Aid", clientID)
	require.Equal(t, "se%2Bcret", secret)
}

func TestTokenExchangeRereadsSecretFile(t *testing.T) {
	server := newTokenExchangeTestServer(t, respondTokenExchange(http.StatusOK, tokenExchangeTestSuccess))
	secretPath := filepath.Join(t.TempDir(), "client-secret")
	require.NoError(t, os.WriteFile(secretPath, []byte("file-secret\n"), 0o600))
	cfg := exchangeConfig(server.URL)
	cfg.ClientSecretPath = secretPath
	ctx := exchangeContext(t, cfg, "Bearer caller")

	_, err := resolveOutboundAuthorization(ctx)
	require.NoError(t, err)
	_, secret, _ := (<-server.requests).BasicAuth()
	require.Equal(t, "file-secret", secret)

	require.NoError(t, os.WriteFile(secretPath, []byte("rotated-secret\r\n"), 0o600))
	_, err = resolveOutboundAuthorization(ctx)
	require.NoError(t, err)
	_, secret, _ = (<-server.requests).BasicAuth()
	require.Equal(t, "rotated-secret", secret)
}

func TestTokenExchangeFailureNeverContactsDelegationTarget(t *testing.T) {
	redirectTarget := newTokenExchangeTestServer(t, respondTokenExchange(http.StatusOK, tokenExchangeTestSuccess))
	redirectURL := redirectTarget.URL
	tests := []struct {
		name           string
		header         string
		mutate         func(*common.DelegationTokenExchangeConfig)
		handler        http.HandlerFunc
		tokenCalls     int32
		expectedErrors []string
	}{
		{name: "missing header", expectedErrors: []string{"MISSINGBEARER"}},
		{name: "blank bearer", header: "Bearer   ", expectedErrors: []string{"MISSINGBEARER"}},
		{name: "non-bearer scheme", header: "Basic dXNlcjpwYXNz", expectedErrors: []string{"MISSINGBEARER"}},
		{name: "unreadable secret file", header: "Bearer caller", mutate: func(cfg *common.DelegationTokenExchangeConfig) {
			cfg.ClientSecretPath = filepath.Join(t.TempDir(), tokenExchangeTestMarker)
		}, expectedErrors: []string{"CLIENTSECRET"}},
		{name: "allowlisted OAuth error", header: "Bearer caller", handler: respondTokenExchange(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"`+tokenExchangeTestMarker+`"}`), tokenCalls: 1, expectedErrors: []string{"HTTP 400", "invalid_grant"}},
		{name: "unknown OAuth error", header: "Bearer caller", handler: respondTokenExchange(http.StatusUnauthorized, `{"error":"`+tokenExchangeTestMarker+`"}`), tokenCalls: 1, expectedErrors: []string{"HTTP 401"}},
		{name: "non-JSON error body", header: "Bearer caller", handler: respondTokenExchange(http.StatusInternalServerError, tokenExchangeTestMarker), tokenCalls: 1, expectedErrors: []string{"HTTP 500"}},
		{name: "redirect", header: "Bearer caller", handler: func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, redirectURL+"/stolen", http.StatusTemporaryRedirect)
		}, tokenCalls: 1, expectedErrors: []string{"HTTP 307"}},
		{name: "invalid JSON", header: "Bearer caller", handler: respondTokenExchange(http.StatusOK, `{"access_token":`+tokenExchangeTestMarker), tokenCalls: 1, expectedErrors: []string{"PARSERESP"}},
		{name: "empty token", header: "Bearer caller", handler: respondTokenExchange(http.StatusOK, `{"issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"Bearer"}`), tokenCalls: 1, expectedErrors: []string{"EMPTYTOKEN"}},
		{name: "unsupported issued token type", header: "Bearer caller", handler: respondTokenExchange(http.StatusOK, `{"access_token":"t","issued_token_type":"urn:ietf:params:oauth:token-type:id_token","token_type":"Bearer"}`), tokenCalls: 1, expectedErrors: []string{"ISSUEDTYPE"}},
		{name: "token type N_A", header: "Bearer caller", handler: respondTokenExchange(http.StatusOK, `{"access_token":"t","issued_token_type":"urn:ietf:params:oauth:token-type:access_token","token_type":"N_A"}`), tokenCalls: 1, expectedErrors: []string{"TOKENTYPE"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := test.handler
			if handler == nil {
				handler = respondTokenExchange(http.StatusOK, tokenExchangeTestSuccess)
			}
			tokenServer := newTokenExchangeTestServer(t, handler)
			target, targetCalls, _ := newCapturingDelegationTarget(t)
			cfg := exchangeConfig(tokenServer.URL)
			if test.mutate != nil {
				test.mutate(&cfg)
			}

			_, _, err := doDelegatedOperationCall(exchangeContext(t, cfg, test.header), target.URL, []types.IOperationVariable{}, time.Second)

			require.Error(t, err)
			for _, expected := range test.expectedErrors {
				require.ErrorContains(t, err, expected)
			}
			require.NotContains(t, err.Error(), tokenExchangeTestMarker)
			require.Equal(t, test.tokenCalls, tokenServer.calls.Load())
			require.Zero(t, targetCalls.Load())
			require.Zero(t, redirectTarget.calls.Load())
		})
	}
}

func TestInvokePreparedOperationHidesTokenEndpointErrorBody(t *testing.T) {
	tokenServer := newTokenExchangeTestServer(t, respondTokenExchange(http.StatusBadRequest, `{"error":"invalid_grant","error_description":"`+tokenExchangeTestMarker+`"}`))
	target, targetCalls, _ := newCapturingDelegationTarget(t)
	prepared := preparedOperationDelegation{delegationURL: target.URL, timeout: time.Second}

	response, err := invokePreparedOperation(exchangeContext(t, exchangeConfig(tokenServer.URL), "Bearer caller"), prepared, []types.IOperationVariable{}, "InvokeOperationSubmodelRepo")

	require.NoError(t, err)
	require.Equal(t, http.StatusBadGateway, response.Code)
	body, marshalErr := json.Marshal(response.Body)
	require.NoError(t, marshalErr)
	require.Contains(t, string(body), "invalid_grant")
	require.NotContains(t, string(body), tokenExchangeTestMarker)
	require.Zero(t, targetCalls.Load())
}

func TestTokenExchangeOwnTimeoutIsNotAnOperationTimeout(t *testing.T) {
	err := tokenEndpointRequestError(t.Context(), context.DeadlineExceeded)
	require.NotErrorIs(t, err, context.DeadlineExceeded)

	expired, cancel := context.WithTimeout(t.Context(), 0)
	defer cancel()
	<-expired.Done()
	require.ErrorIs(t, tokenEndpointRequestError(expired, context.DeadlineExceeded), context.DeadlineExceeded)
}

func TestInvokePreparedOperationSharesTimeoutWithTokenExchange(t *testing.T) {
	tokenServer := newTokenExchangeTestServer(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(2 * time.Second):
		}
		respondTokenExchange(http.StatusOK, tokenExchangeTestSuccess)(w, r)
	})
	target, targetCalls, _ := newCapturingDelegationTarget(t)
	prepared := preparedOperationDelegation{delegationURL: target.URL, timeout: 200 * time.Millisecond}

	started := time.Now()
	response, err := invokePreparedOperation(exchangeContext(t, exchangeConfig(tokenServer.URL), "Bearer caller"), prepared, []types.IOperationVariable{}, "InvokeOperationSubmodelRepo")

	require.NoError(t, err)
	require.Equal(t, http.StatusBadGateway, response.Code)
	require.Less(t, time.Since(started), time.Second)
	require.Zero(t, targetCalls.Load())
}
