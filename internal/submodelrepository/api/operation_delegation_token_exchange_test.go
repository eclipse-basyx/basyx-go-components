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
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/stretchr/testify/require"
)

func TestResolveOutboundAuthorizationExchangesToken(t *testing.T) {
	t.Parallel()

	server, requests := newTokenExchangeTestServer(t, http.StatusOK, `{"access_token":"exchanged-token"}`)
	cfg := common.DelegationTokenExchangeConfig{
		TokenEndpoint:  server.URL + "/token",
		ClientID:       "delegation-client",
		ClientSecret:   "inline-secret",
		TargetAudience: "delegation-target",
		Scopes:         []string{"read", "invoke"},
	}
	expectedSecret := cfg.ClientSecret
	ctx := contextWithTokenExchange(t, cfg, "bEaReR caller+token&value=1")

	authorization, err := resolveOutboundAuthorization(ctx)
	require.NoError(t, err)
	require.Equal(t, "Bearer exchanged-token", authorization)
	require.Equal(t, "bEaReR caller+token&value=1", common.AuthorizationHeaderFromContext(ctx))
	require.Len(t, requests, 1)

	req := <-requests
	require.Equal(t, http.MethodPost, req.Method)
	require.Equal(t, "/token", req.URL.Path)
	require.Equal(t, "application/x-www-form-urlencoded", req.Header.Get("Content-Type"))
	clientID, secret, ok := req.BasicAuth()
	require.True(t, ok)
	require.Equal(t, cfg.ClientID, clientID)
	require.Equal(t, expectedSecret, secret)
	require.Equal(t, url.Values{
		"grant_type":         {"urn:ietf:params:oauth:grant-type:token-exchange"},
		"subject_token":      {"caller+token&value=1"},
		"subject_token_type": {"urn:ietf:params:oauth:token-type:access_token"},
		"audience":           {"delegation-target"},
		"scope":              {"read invoke"},
	}, req.PostForm)
}

func contextWithTokenExchange(t *testing.T, exchangeCfg common.DelegationTokenExchangeConfig, header string) context.Context {
	t.Helper()

	cfg := &common.Config{}
	cfg.General.Delegation.TokenExchange = exchangeCfg
	ctx := common.ContextWithConfig(t.Context(), cfg)
	return common.WithAuthorizationHeader(ctx, header)
}

func newTokenExchangeTestServer(t *testing.T, status int, body string) (*httptest.Server, <-chan *http.Request) {
	t.Helper()

	requests := make(chan *http.Request, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			t.Errorf("SMREPO-TOKEXCHTEST-PARSEFORM %v", err)
		}
		select {
		case requests <- r:
		default:
			t.Error("SMREPO-TOKEXCHTEST-UNEXPECTEDREQ token endpoint received an additional request")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server, requests
}
