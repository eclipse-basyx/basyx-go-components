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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/eclipse-basyx/basyx-go-components/internal/common"
)

const (
	tokenExchangeGrantType       = "urn:ietf:params:oauth:grant-type:token-exchange" // #nosec G101: this is a standard OAuth grant type, not a secret
	tokenExchangeAccessTokenType = "urn:ietf:params:oauth:token-type:access_token"   // #nosec G101: this is a standard OAuth token type, not a secret
	tokenExchangeHTTPTimeout     = 10 * time.Second
	tokenExchangeMaxResponseSize = 1 << 16
)

// tokenExchangeHTTPClient is shared so connections to the token endpoint are
// reused. It never follows redirects, because a 307 or 308 would resend the
// subject token to another destination.
var tokenExchangeHTTPClient = &http.Client{
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// tokenExchangeOAuthErrorCodes are the error codes of RFC 6749 §5.2 and
// RFC 8693 §2.2.2 that may be reported to callers; anything else is dropped.
var tokenExchangeOAuthErrorCodes = map[string]bool{
	"invalid_request":        true,
	"invalid_client":         true,
	"invalid_grant":          true,
	"unauthorized_client":    true,
	"unsupported_grant_type": true,
	"invalid_scope":          true,
	"invalid_target":         true,
}

type tokenExchangeResponse struct {
	AccessToken     string `json:"access_token"`
	IssuedTokenType string `json:"issued_token_type"`
	TokenType       string `json:"token_type"`
}

type tokenExchangeErrorResponse struct {
	Error string `json:"error"`
}

// resolveOutboundAuthorization returns the Authorization header value for the
// delegation target according to general.delegation.authMode. Errors never
// contain upstream response content, secrets or local paths.
func resolveOutboundAuthorization(ctx context.Context) (string, error) {
	delegationCfg := common.DelegationConfigFromContext(ctx)
	switch delegationCfg.AuthMode {
	case common.DelegationAuthModeNone:
		return "", nil
	case common.DelegationAuthModeExchange:
		return exchangedAuthorization(ctx, delegationCfg.TokenExchange)
	default:
		return common.AuthorizationHeaderFromContext(ctx), nil
	}
}

func exchangedAuthorization(ctx context.Context, cfg common.DelegationTokenExchangeConfig) (string, error) {
	subjectToken, ok := extractBearerToken(common.AuthorizationHeaderFromContext(ctx))
	if !ok {
		return "", errors.New("SMREPO-TOKEXCH-MISSINGBEARER token exchange requires a bearer token from the caller")
	}

	clientSecret, err := common.ResolveDelegationClientSecret(cfg)
	if err != nil {
		slog.ErrorContext(ctx, "token exchange client secret is unavailable", "error.code", "SMREPO-TOKEXCH-CLIENTSECRET", "error", withoutPath(err))
		return "", errors.New("SMREPO-TOKEXCH-CLIENTSECRET token exchange client secret is unavailable")
	}

	exchangedToken, err := performTokenExchange(ctx, cfg, subjectToken, clientSecret)
	if err != nil {
		return "", err
	}
	return "Bearer " + exchangedToken, nil
}

func extractBearerToken(authorizationHeader string) (string, bool) {
	scheme, token, found := strings.Cut(strings.TrimSpace(authorizationHeader), " ")
	token = strings.TrimSpace(token)
	if !found || !strings.EqualFold(scheme, "bearer") || token == "" {
		return "", false
	}
	return token, true
}

func performTokenExchange(ctx context.Context, cfg common.DelegationTokenExchangeConfig, subjectToken string, clientSecret string) (string, error) {
	exchangeCtx, cancel := context.WithTimeout(ctx, tokenExchangeHTTPTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(exchangeCtx, http.MethodPost, cfg.TokenEndpoint, strings.NewReader(buildTokenExchangeForm(cfg, subjectToken).Encode()))
	if err != nil {
		return "", errors.New("SMREPO-TOKEXCH-CREATEREQ token exchange request could not be created")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	// RFC 6749 §2.3.1 requires form-encoding both credentials before Basic authentication.
	req.SetBasicAuth(url.QueryEscape(cfg.ClientID), url.QueryEscape(clientSecret))

	// #nosec G107,G704 -- the token endpoint is operator configuration validated as https at startup.
	resp, err := tokenExchangeHTTPClient.Do(req)
	if err != nil {
		return "", tokenEndpointRequestError(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()

	return parseTokenExchangeResponse(resp)
}

func tokenEndpointRequestError(ctx context.Context, err error) error {
	slog.WarnContext(ctx, "token exchange request failed", "error.code", "SMREPO-TOKEXCH-HTTPREQ", "error", err)
	// Only the invocation deadline is an operation timeout; the exchange's own cap is a failure.
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fmt.Errorf("SMREPO-TOKEXCH-HTTPREQ token endpoint request timed out: %w", context.DeadlineExceeded)
	}
	return errors.New("SMREPO-TOKEXCH-HTTPREQ token endpoint request failed")
}

// withoutPath keeps the cause of a file error but drops the local path.
func withoutPath(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	return err
}

// buildTokenExchangeForm assembles the RFC 8693 request parameters.
func buildTokenExchangeForm(cfg common.DelegationTokenExchangeConfig, subjectToken string) url.Values {
	form := url.Values{}
	form.Set("grant_type", tokenExchangeGrantType)
	form.Set("subject_token", subjectToken)
	form.Set("subject_token_type", tokenExchangeAccessTokenType)
	form.Set("requested_token_type", tokenExchangeAccessTokenType)
	if cfg.TargetAudience != "" {
		form.Set("audience", cfg.TargetAudience)
	}
	// RFC 6749 scope tokens contain no spaces, so splitting drops blanks and padding such as "read, invoke".
	if scope := strings.Join(strings.Fields(strings.Join(cfg.Scopes, " ")), " "); scope != "" {
		form.Set("scope", scope)
	}
	return form
}

func parseTokenExchangeResponse(resp *http.Response) (string, error) {
	body, err := io.ReadAll(io.LimitReader(resp.Body, tokenExchangeMaxResponseSize))
	if err != nil {
		return "", errors.New("SMREPO-TOKEXCH-READRESP token endpoint response could not be read")
	}
	if resp.StatusCode != http.StatusOK {
		return "", tokenEndpointStatusError(resp.StatusCode, body)
	}

	var tokenResp tokenExchangeResponse
	if err := json.Unmarshal(body, &tokenResp); err != nil {
		return "", errors.New("SMREPO-TOKEXCH-PARSERESP token endpoint returned an invalid JSON response")
	}
	if tokenResp.AccessToken == "" {
		return "", errors.New("SMREPO-TOKEXCH-EMPTYTOKEN token endpoint returned an empty access_token")
	}
	if tokenResp.IssuedTokenType != tokenExchangeAccessTokenType {
		return "", errors.New("SMREPO-TOKEXCH-ISSUEDTYPE token endpoint did not issue an access token")
	}
	if !strings.EqualFold(tokenResp.TokenType, "bearer") {
		return "", errors.New("SMREPO-TOKEXCH-TOKENTYPE token endpoint did not issue a Bearer token")
	}
	return tokenResp.AccessToken, nil
}

func tokenEndpointStatusError(statusCode int, body []byte) error {
	var errorResp tokenExchangeErrorResponse
	if json.Unmarshal(body, &errorResp) == nil && tokenExchangeOAuthErrorCodes[errorResp.Error] {
		return fmt.Errorf("SMREPO-TOKEXCH-STATUS token endpoint returned HTTP %d with OAuth error %s", statusCode, errorResp.Error)
	}
	return fmt.Errorf("SMREPO-TOKEXCH-STATUS token endpoint returned HTTP %d", statusCode)
}
