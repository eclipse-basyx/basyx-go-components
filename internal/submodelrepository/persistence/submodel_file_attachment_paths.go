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

package persistence

import (
	"context"
	"database/sql"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/binarycontent"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
)

type attachmentLocation struct {
	path    string
	idShort string
}

// writeWithAttachmentPathCheckTx runs write and rejects it when it gives a stored
// attachment another path or idShort, although the caller's READ access depends
// on element names. The caller could otherwise download an attachment that is
// denied under its old path. Other callers have no additional cost.
func (s *SubmodelDatabase) writeWithAttachmentPathCheckTx(ctx context.Context, tx *sql.Tx, submodelID string, write func() error) error {
	dependsOnNames, err := attachmentAccessDependsOnNamesTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}
	if !dependsOnNames {
		return write()
	}
	previous, err := loadAttachmentLocationsTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}
	if err = write(); err != nil || len(previous) == 0 {
		return err
	}
	current, err := loadAttachmentLocationsTx(ctx, tx, submodelID)
	if err != nil {
		return err
	}
	for attachment, location := range current {
		if location != previous[attachment] {
			return common.NewErrDenied("SMREPO-CHKATTACHMENTPATH-DENIED access rules that depend on element names do not allow a changed path of a File attachment")
		}
	}
	return nil
}

func attachmentAccessDependsOnNamesTx(ctx context.Context, tx *sql.Tx, submodelID string) (bool, error) {
	if auth.ReadDependsOnElementNames(ctx, submodelID) {
		return true, nil
	}
	return auth.HasReBACSubmodelElementGrants(ctx, tx, submodelID)
}

// loadAttachmentLocationsTx returns the File element of every stored attachment
// of the Submodel by path token, which moves with the attachment. Attachments
// in the legacy storage have no token and stay with their element ID.
func loadAttachmentLocationsTx(ctx context.Context, tx *sql.Tx, submodelID string) (map[string]attachmentLocation, error) {
	attachment := goqu.COALESCE(goqu.I("reference.path_token"), goqu.L("?::text", goqu.I("legacy.id")))
	query, args, err := goqu.Dialect(common.Dialect).From(goqu.T("submodel").As("sm")).
		Join(goqu.T("submodel_element").As("sme"), goqu.On(goqu.I("sme.submodel_id").Eq(goqu.I("sm.id")))).
		LeftJoin(goqu.T(binarycontent.TableFileReference).As("reference"), goqu.On(goqu.I("reference.file_element_id").Eq(goqu.I("sme.id")))).
		LeftJoin(goqu.T("file_data").As("legacy"), goqu.On(goqu.I("legacy.id").Eq(goqu.I("sme.id")))).
		Select(attachment, goqu.I("sme.idshort_path"), goqu.COALESCE(goqu.I("sme.id_short"), "")).
		Where(goqu.I("sm.submodel_identifier").Eq(submodelID), attachment.IsNotNull()).
		Prepared(true).
		ToSQL()
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-LOADATTACHMENTPATHS-BUILDQUERY " + err.Error())
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-LOADATTACHMENTPATHS-EXECQUERY " + err.Error())
	}
	defer func() { _ = rows.Close() }()
	locations := make(map[string]attachmentLocation)
	for rows.Next() {
		var attachment string
		var location attachmentLocation
		if err = rows.Scan(&attachment, &location.path, &location.idShort); err != nil {
			return nil, common.NewInternalServerError("SMREPO-LOADATTACHMENTPATHS-SCANROW " + err.Error())
		}
		locations[attachment] = location
	}
	if err = rows.Err(); err != nil {
		return nil, common.NewInternalServerError("SMREPO-LOADATTACHMENTPATHS-READROWS " + err.Error())
	}
	return locations, nil
}
