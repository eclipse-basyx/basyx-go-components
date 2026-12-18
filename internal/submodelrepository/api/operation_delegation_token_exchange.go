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
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
)

const (
	tokenExchangeGrantType   = "urn:ietf:params:oauth:grant-type:token-exchange" // #nosec G101: this is a standard OAuth grant type, not a secret
	tokenExchangeSubjectType = "urn:ietf:params:oauth:token-type:access_token"   // #nosec G101: this is a standard OAuth token type, not a secret
	tokenExchangeHTTPTimeout = 10 * time.Second
)

// tokenExchangeResponse holds the fields we need from the token endpoint response.
// The full response contains more fields we don't use.
type tokenExchangeResponse struct {
	AccessToken string `json:"access_token"`
}

// resolveOutboundAuthorization returns the Authorization header value that should
// be forwarded to the delegation target. When token exchange is configured in
// the request context it performs a token exchange and returns a fresh
// "Bearer <exchanged-token>". When token exchange is not configured it returns
// the caller's original Authorization header unchanged.
func resolveOutboundAuthorization(ctx context.Context) (string, error) {
	tokenExchangeCfg, ok := common.DelegationTokenExchangeConfigFromContext(ctx)
	if !ok {
		return common.AuthorizationHeaderFromContext(ctx), nil
	}

	subjectToken, ok := extractBearerToken(common.AuthorizationHeaderFromContext(ctx))
	if !ok {
		return "", nil
	}

	clientSecret, err := resolveClientSecret(tokenExchangeCfg)
	if err != nil {
		return "", fmt.Errorf("SMREPO-TOKEXCH-CLIENTSECRET %w", err)
	}

	exchangedToken, err := performTokenExchange(ctx, tokenExchangeCfg, subjectToken, clientSecret)
	if err != nil {
		return "", fmt.Errorf("SMREPO-TOKEXCH-EXCHANGE %w", err)
	}

	return "Bearer " + exchangedToken, nil
}

func extractBearerToken(authorizationHeader string) (string, bool) {
	if !strings.HasPrefix(strings.ToLower(authorizationHeader), "bearer ") {
		return "", false
	}
	token := authorizationHeader[len("bearer "):]
	if token == "" {
		return "", false
	}
	return token, true
}

// resolveClientSecret returns the client secret from the config. When
// ClientSecretPath is set it reads the secret from that file, taking
// priority over the inline ClientSecret field.
func resolveClientSecret(cfg common.DelegationTokenExchangeConfig) (string, error) {
	if cfg.ClientSecretPath == "" {
		return cfg.ClientSecret, nil
	}

	raw, err := os.ReadFile(cfg.ClientSecretPath)
	if err != nil {
		return "", fmt.Errorf("SMREPO-TOKEXCH-READSECRET reading client secret from %q: %w", cfg.ClientSecretPath, err)
	}

	return string(raw), nil
}

// performTokenExchange calls the configured token endpoint and
// returns the access_token string from the response.
func performTokenExchange(ctx context.Context, cfg common.DelegationTokenExchangeConfig, subjectToken string, clientSecret string) (string, error) {
	requestBody := buildTokenExchangeForm(cfg, subjectToken)

	exchangeCtx, cancel := context.WithTimeout(ctx, tokenExchangeHTTPTimeout)
	defer cancel()

	req, err := buildTokenExchangeRequest(exchangeCtx, cfg.TokenEndpoint, cfg.ClientID, clientSecret, requestBody)
	if err != nil {
		return "", err
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("SMREPO-TOKEXCH-HTTPREQ %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	return parseTokenExchangeResponse(resp)
}

// buildTokenExchangeForm assembles the body for the token exchange
// request. The required RFC 8693 parameters are grant_type, subject_token, and
// subject_token_type. audience and scope are added when configured.
func buildTokenExchangeForm(cfg common.DelegationTokenExchangeConfig, subjectToken string) url.Values {
	form := url.Values{}
	form.Set("grant_type", tokenExchangeGrantType)
	form.Set("subject_token", subjectToken)
	form.Set("subject_token_type", tokenExchangeSubjectType)

	if cfg.TargetAudience != "" {
		form.Set("audience", cfg.TargetAudience)
	}

	if len(cfg.Scopes) > 0 {
		form.Set("scope", strings.Join(cfg.Scopes, " "))
	}

	return form
}

// buildTokenExchangeRequest creates the HTTP POST request for the token endpoint.
// Basic auth (client_id / client_secret) is used to authenticate the exchange,
// which is the recommended client authentication method per RFC 6749 §2.3.1.
func buildTokenExchangeRequest(ctx context.Context, tokenEndpoint string, clientID string, clientSecret string, form url.Values) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("SMREPO-TOKEXCH-CREATEREQ %w", err)
	}

	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(clientID, clientSecret)

	return req, nil
}

// parseTokenExchangeResponse reads the token endpoint response body, checks the
// HTTP status, and returns the access_token string.
func parseTokenExchangeResponse(resp *http.Response) (string, error) {
	const maxResponseBytes = 1 << 16 // 64 KiB; token responses should be small
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return "", fmt.Errorf("SMREPO-TOKEXCH-READRESP %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("SMREPO-TOKEXCH-STATUS token endpoint returned HTTP %d: %s", resp.StatusCode, string(body))
	}

	var tokenResp tokenExchangeResponse
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return "", fmt.Errorf("SMREPO-TOKEXCH-PARSERESP %w", err)
	}

	if tokenResp.AccessToken == "" {
		return "", fmt.Errorf("SMREPO-TOKEXCH-EMPTYTOKEN token endpoint returned an empty access_token")
	}

	return tokenResp.AccessToken, nil
}
