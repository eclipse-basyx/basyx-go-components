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

package kafka

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func testConfig() Config {
	return Config{Brokers: []string{"localhost:9092"}, Topic: "basyx.events", SinkID: "kafka", ClientID: "test"}
}

func TestConfigValidation(t *testing.T) {
	valid := testConfig()
	require.NoError(t, valid.Validate())
	cases := []func(*Config){
		func(c *Config) { c.Brokers = nil }, func(c *Config) { c.Brokers = []string{"user:secret@host:9092"} },
		func(c *Config) { c.Brokers = []string{"localhost:0"} }, func(c *Config) { c.Topic = "a/b" },
		func(c *Config) { c.Topic = ".." }, func(c *Config) { c.SinkID = "" }, func(c *Config) { c.ClientID = "" },
		func(c *Config) { c.CAFile = "ca.pem" }, func(c *Config) { c.TLSEnabled = true; c.CertificateFile = "cert.pem" },
		func(c *Config) { c.SASLMechanism = "OAUTHBEARER" }, func(c *Config) { c.SASLMechanism = "PLAIN" },
		func(c *Config) { c.Username = "secret" }, func(c *Config) {
			c.Username = "u"
			c.Password = "secret"
			c.UsernameFile = "file"
			c.SASLMechanism = "PLAIN"
		},
	}
	for _, mutate := range cases {
		c := valid
		mutate(&c)
		err := c.Validate()
		require.Error(t, err)
		require.NotContains(t, err.Error(), "secret")
	}
	for _, mechanism := range []string{"PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"} {
		c := valid
		c.SASLMechanism = mechanism
		c.Username = "u"
		c.Password = "secret"
		require.NoError(t, c.Validate())
		_, err := c.clientOptions()
		require.NoError(t, err)
		raw, err := json.Marshal(c)
		require.NoError(t, err)
		require.NotContains(t, string(raw), "secret")
	}
}

func TestCredentialFilesAndStartupFailure(t *testing.T) {
	c := testConfig()
	c.SASLMechanism = "PLAIN"
	c.UsernameFile = filepath.Join(t.TempDir(), "username")
	c.PasswordFile = c.UsernameFile + ".password"
	require.NoError(t, os.WriteFile(c.UsernameFile, []byte("user\n"), 0600))
	require.NoError(t, os.WriteFile(c.PasswordFile, []byte(" secret \r\n"), 0600))
	_, err := c.clientOptions()
	require.NoError(t, err)
	c.PasswordFile += "missing"
	_, err = NewPublisher(t.Context(), c)
	require.ErrorContains(t, err, "SECRETFILE")
	c = testConfig()
	c.TLSEnabled = true
	c.CAFile = c.PasswordFile + "missing"
	_, err = NewPublisher(t.Context(), c)
	require.ErrorContains(t, err, "CAREAD")
}

func TestSASLReloadsCredentialsOnEachAuthentication(t *testing.T) {
	for _, name := range []string{"PLAIN", "SCRAM-SHA-256", "SCRAM-SHA-512"} {
		t.Run(name, func(t *testing.T) {
			c := testConfig()
			c.SASLMechanism = name
			dir := t.TempDir()
			c.UsernameFile = filepath.Join(dir, "username")
			c.PasswordFile = filepath.Join(dir, "password")
			require.NoError(t, os.WriteFile(c.UsernameFile, []byte("old-user"), 0600))
			require.NoError(t, os.WriteFile(c.PasswordFile, []byte("old-pass"), 0600))
			mechanism, err := c.mechanism()
			require.NoError(t, err)
			require.Equal(t, name, mechanism.Name())
			_, first, err := mechanism.Authenticate(t.Context(), "localhost:9092")
			require.NoError(t, err)
			require.Contains(t, string(first), "old-user")

			require.NoError(t, os.Remove(c.UsernameFile))
			_, _, err = mechanism.Authenticate(t.Context(), "localhost:9092")
			require.ErrorContains(t, err, "KAFKA-CONFIG-SECRETFILE")
			require.NotContains(t, err.Error(), "old-pass")
			require.NotContains(t, err.Error(), dir)
			require.NoError(t, os.WriteFile(c.UsernameFile, []byte("new-user\n"), 0600))
			require.NoError(t, os.WriteFile(c.PasswordFile, []byte("\r\n"), 0600))
			_, _, err = mechanism.Authenticate(t.Context(), "localhost:9092")
			require.ErrorContains(t, err, "KAFKA-CONFIG-SASL")
			require.NotContains(t, err.Error(), "new-user")

			require.NoError(t, os.WriteFile(c.PasswordFile, []byte(" new-pass \r\n"), 0600))
			_, next, err := mechanism.Authenticate(t.Context(), "localhost:9092")
			require.NoError(t, err)
			if name == "PLAIN" {
				require.Equal(t, "\x00new-user\x00 new-pass ", string(next))
			} else {
				require.Contains(t, string(next), "n=new-user,")
			}
		})
	}
}

func TestProducerBatchSizeValidation(t *testing.T) {
	for _, size := range []int32{-1, 1, 511, 1<<30 + 1} {
		cfg := testConfig()
		cfg.ProducerBatchMaxBytes = size
		require.ErrorContains(t, cfg.Validate(), "KAFKA-CONFIG-BATCHSIZE")
	}
	for _, size := range []int32{0, 512, 2 << 20, 128 << 20, 1 << 30} {
		cfg := testConfig()
		cfg.ProducerBatchMaxBytes = size
		p, err := NewPublisher(t.Context(), cfg)
		require.NoError(t, err)
		require.NoError(t, p.Stop(t.Context()))
	}
}

func TestUnavailableBrokerCancellationAndStop(t *testing.T) {
	c := testConfig()
	c.Brokers = []string{"127.0.0.1:1"}
	p, err := NewPublisher(t.Context(), c)
	require.NoError(t, err)
	routing, err := Routing(c.Topic, "entity")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	started := time.Now()
	err = p.Publish(ctx, routing, []byte(`{}`))
	require.ErrorContains(t, err, "KAFKA-PUBLISH-DELIVERY")
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(started), 2*time.Second)
	require.False(t, p.Connected())
	shutdown, stop := context.WithTimeout(t.Context(), time.Second)
	defer stop()
	require.NoError(t, p.Stop(shutdown))
	require.NoError(t, p.Stop(shutdown))
	require.Error(t, p.Publish(t.Context(), routing, []byte(`{}`)))
}
