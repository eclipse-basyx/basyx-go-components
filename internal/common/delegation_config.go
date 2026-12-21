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

package common

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
)

// Operation delegation authentication modes for general.delegation.authMode.
const (
	DelegationAuthModeForward  = "forward"
	DelegationAuthModeExchange = "exchange"
	DelegationAuthModeNone     = "none"
)

// ErrDelegationClientSecretEmpty reports a configured client secret that is empty.
var ErrDelegationClientSecretEmpty = errors.New("client secret is empty")

// ResolveDelegationClientSecret returns the token exchange client secret. A
// configured clientSecretPath takes priority over the inline clientSecret and is
// read on every call, so a rotated file takes effect without a restart. One
// terminal LF or CRLF is removed from the file content.
func ResolveDelegationClientSecret(cfg DelegationTokenExchangeConfig) (string, error) {
	if cfg.ClientSecretPath == "" {
		if cfg.ClientSecret == "" {
			return "", ErrDelegationClientSecretEmpty
		}
		return cfg.ClientSecret, nil
	}

	raw, err := os.ReadFile(cfg.ClientSecretPath)
	if err != nil {
		return "", err
	}
	secret := string(raw)
	if withoutLF, found := strings.CutSuffix(secret, "\n"); found {
		secret = strings.TrimSuffix(withoutLF, "\r")
	}
	if secret == "" {
		return "", ErrDelegationClientSecretEmpty
	}
	return secret, nil
}

func validateDelegationConfig(cfg DelegationConfig) error {
	exchangeConfigured := hasDelegationTokenExchangeSettings(cfg.TokenExchange)
	switch cfg.AuthMode {
	case "":
		if exchangeConfigured {
			return errors.New("CONFIG-DELEGATION-AUTHMODE general.delegation.authMode must be set to exchange when general.delegation.tokenExchange settings are present")
		}
		return nil
	case DelegationAuthModeForward, DelegationAuthModeNone:
		if exchangeConfigured {
			return fmt.Errorf("CONFIG-DELEGATION-AUTHMODE general.delegation.tokenExchange settings require general.delegation.authMode exchange, not %s", cfg.AuthMode)
		}
		return nil
	case DelegationAuthModeExchange:
		return validateDelegationTokenExchangeConfig(cfg.TokenExchange)
	default:
		return fmt.Errorf("CONFIG-DELEGATION-AUTHMODE general.delegation.authMode must be forward, exchange or none, got %q", cfg.AuthMode)
	}
}

func hasDelegationTokenExchangeSettings(cfg DelegationTokenExchangeConfig) bool {
	return cfg.TokenEndpoint != "" || cfg.ClientID != "" || cfg.ClientSecret != "" ||
		cfg.ClientSecretPath != "" || cfg.TargetAudience != "" || len(cfg.Scopes) > 0
}

func validateDelegationTokenExchangeConfig(cfg DelegationTokenExchangeConfig) error {
	endpoint, err := url.Parse(cfg.TokenEndpoint)
	if err != nil || endpoint.Scheme != "https" || endpoint.Host == "" || endpoint.User != nil {
		return errors.New("CONFIG-DELEGATION-TOKENENDPOINT general.delegation.tokenExchange.tokenEndpoint must be an absolute https URL without user info")
	}
	if cfg.ClientID == "" {
		return errors.New("CONFIG-DELEGATION-CLIENTID general.delegation.tokenExchange.clientId is required in exchange mode")
	}
	if _, err := ResolveDelegationClientSecret(cfg); err != nil {
		return fmt.Errorf("CONFIG-DELEGATION-CLIENTSECRET general.delegation.tokenExchange.clientSecretPath or clientSecret must provide a non-empty secret: %w", err)
	}
	return nil
}
