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

package sequences

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/postgres"
)

const (
	schemaFilePath              = "/app/base.sql"
	schemaAdvisoryLockID        = int64(860424611912345001)
	baselineUploadCutoffVersion = "v1.0.2"
)

// schemaSession runs statements on the database session that holds the schema advisory lock.
type schemaSession interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// lockSchema serializes schema changes across instances. Advisory locks belong to a PostgreSQL
// session, so the lock is taken on a dedicated connection that the caller must use for every
// schema statement until it calls the returned release function.
func lockSchema(ctx context.Context, db *sql.DB) (*sql.Conn, func(), error) {
	if ctx == nil {
		return nil, nil, errors.New("execution context has no context")
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, nil, err
	}
	if err = acquireSchemaAdvisoryLock(ctx, conn); err != nil {
		discardConnection(conn)
		return nil, nil, err
	}
	return conn, func() { unlockSchema(context.WithoutCancel(ctx), conn) }, nil
}

func unlockSchema(ctx context.Context, conn *sql.Conn) {
	released, err := releaseSchemaAdvisoryLock(ctx, conn)
	if err != nil {
		slog.Error("schema advisory lock release failed; discarding connection", "error.code", "BASYXCFG-UNLOCK-EXECUTE", "error", err)
		discardConnection(conn)
		return
	}
	if !released {
		slog.Warn("schema advisory lock was not held by the releasing session", "error.code", "BASYXCFG-UNLOCK-NOTHELD")
	}
	_ = conn.Close()
}

// discardConnection closes the session instead of returning it to the pool, which ends any lock it still holds.
func discardConnection(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

func acquireSchemaAdvisoryLock(ctx context.Context, conn *sql.Conn) error {
	query, args, err := buildSchemaAdvisoryLockQuery("pg_advisory_lock")
	if err != nil {
		return err
	}
	_, err = conn.ExecContext(ctx, query, args...)
	return err
}

func releaseSchemaAdvisoryLock(ctx context.Context, conn *sql.Conn) (bool, error) {
	query, args, err := buildSchemaAdvisoryLockQuery("pg_advisory_unlock")
	if err != nil {
		return false, err
	}
	var released bool
	err = conn.QueryRowContext(ctx, query, args...).Scan(&released)
	return released, err
}

func buildSchemaAdvisoryLockQuery(function string) (string, []any, error) {
	return goqu.Dialect("postgres").Select(goqu.Func(function, schemaAdvisoryLockID)).Prepared(true).ToSQL()
}

// SchemaUpload uploads the SQL schema to the configured PostgreSQL database.
type SchemaUpload struct {
	ctx                *ExecutionContext
	databaseSchemaPath string
}

// NewSchemaUpload creates a schema upload step.
func NewSchemaUpload(ctx *ExecutionContext, databaseSchemaPath string) *SchemaUpload {
	return &SchemaUpload{ctx: ctx, databaseSchemaPath: databaseSchemaPath}
}

// Execute runs the schema upload.
func (su *SchemaUpload) Execute(stepIndex int) (int, error) {
	if su.ctx == nil || su.ctx.DB == nil {
		return 1, fmt.Errorf("BASYXCFG-SCHEMA-NODB: database connection is not initialized")
	}

	session, unlock, err := lockSchema(su.ctx.Context, su.ctx.DB)
	if err != nil {
		return 1, fmt.Errorf("BASYXCFG-SCHEMA-LOCK: %w", err)
	}
	defer unlock()

	currentVersion, err := readCurrentSchemaVersion(su.ctx.Context, session)
	if err != nil {
		return 1, fmt.Errorf("BASYXCFG-SCHEMA-READVERSION: %w", err)
	}

	versionComparison, err := compareSemanticVersions(currentVersion, baselineUploadCutoffVersion)
	if err != nil {
		return 1, fmt.Errorf("BASYXCFG-SCHEMA-VERSIONCOMPARE: %w", err)
	}
	if versionComparison >= 0 {
		slog.Info(
			"schema upload skipped",
			"step", stepIndex,
			"database.version", currentVersion,
			"schema.cutoff.version", baselineUploadCutoffVersion,
		)
		return 0, nil
	}

	schemaToLoad, err := su.resolveSchemaPath()
	if err != nil {
		return 1, err
	}

	// #nosec G304 -- schema path is validated via resolveSchemaPath before file access.
	schemaSQL, err := os.ReadFile(schemaToLoad)
	if err != nil {
		return 1, fmt.Errorf("BASYXCFG-SCHEMA-READFILE: %w", err)
	}

	if err = su.executeSchemaWithRc01Compatibility(session, schemaToLoad, string(schemaSQL)); err != nil {
		return 1, err
	}

	slog.Info("schema upload completed", "step", stepIndex)
	return 0, nil
}

func (su *SchemaUpload) executeSchemaWithRc01Compatibility(session schemaSession, schemaPath string, schemaSQL string) error {
	err := su.executeSchema(session, schemaSQL)
	if err == nil || !isRc01UpgradeError(err) {
		return err
	}

	if err = su.applyRc01Compatibility(session, schemaPath); err != nil {
		return err
	}

	return su.executeSchema(session, schemaSQL)
}

func (su *SchemaUpload) executeSchema(session schemaSession, schemaSQL string) error {
	if _, err := session.ExecContext(su.ctx.Context, schemaSQL); err != nil {
		return fmt.Errorf("BASYXCFG-SCHEMA-EXECUTE: %w", err)
	}
	return nil
}

func (su *SchemaUpload) resolveSchemaPath() (string, error) {
	schemaToLoad := schemaFilePath
	if su.databaseSchemaPath != "" {
		schemaToLoad = su.databaseSchemaPath
	}

	info, err := os.Stat(schemaToLoad)
	if err != nil {
		return "", fmt.Errorf("BASYXCFG-SCHEMA-STAT: %w", err)
	}
	if info.IsDir() {
		candidate := filepath.Join(schemaToLoad, "base.sql")
		candidateInfo, candidateErr := os.Stat(candidate)
		if candidateErr == nil && !candidateInfo.IsDir() {
			return candidate, nil
		}
		return "", fmt.Errorf("BASYXCFG-SCHEMA-ISDIR: %s is a directory; provide a schema file path", schemaToLoad)
	}

	return schemaToLoad, nil
}

// GetDescription returns the step description for console output.
func (su *SchemaUpload) GetDescription(stepIndex int) string {
	return fmt.Sprintf("[Step %d] Uploading SQL schema", stepIndex)
}
