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
	"errors"

	"github.com/FriedJannik/aas-go-sdk/reporting"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/FriedJannik/aas-go-sdk/verification"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	submodelqueries "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/queries"
	submodelelements "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/submodelElements"
	persistenceutils "github.com/eclipse-basyx/basyx-go-components/internal/submodelrepository/persistence/utils"
)

const aasd138ViolationMessage = "Constraint AASd-138: A SubmodelElementList within a Submodel of kind=Template " +
	"or as part of an OperationVariable shall have exactly one element."

// writtenTemplateListScope checks a written subtree only if its submitted lists can violate AASd-138.
// Adding a member also changes the enclosing list's cardinality.
func writtenTemplateListScope(path string, element types.ISubmodelElement, created bool) submodelqueries.TemplateListScope {
	var scope submodelqueries.TemplateListScope
	if created {
		scope.ListPath, _ = submodelelements.EnclosingListPath(path)
	}
	if element != nil && !verification.SubmodelElementListsHaveExactlyOneElementInTree(element) {
		scope.SubtreePath = path
	}
	return scope
}

// removedTemplateListScope selects the list a removal of the element at path
// leaves without members. A removal that leaves more than one member only
// reduces a violation that existed before, so it is not reported.
func removedTemplateListScope(path string) submodelqueries.TemplateListScope {
	listPath, _ := submodelelements.EnclosingListPath(path)
	return submodelqueries.TemplateListScope{ListPath: listPath, EmptyOnly: true}
}

func operationVariablesViolateAASd138Tx(ctx context.Context, tx *sql.Tx, submodelID string) (bool, error) {
	query, args, err := submodelqueries.BuildOperationVariableListViolationSQL(submodelID)
	if err != nil {
		return false, common.NewInternalServerError("SMREPO-VERIFYAASD138-BUILDOPQ " + err.Error())
	}
	var found int
	err = tx.QueryRowContext(ctx, query, args...).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, common.NewInternalServerError("SMREPO-VERIFYAASD138-EXECOPQ " + err.Error())
	}
	return true, nil
}

// verifyTemplateListsTx reports AASd-138 violations of the persisted lists in
// scope according to the configured verification mode. It reads the complete
// persisted state and names the violating list only to callers without an
// access filter, so a restricted caller learns no hidden path.
func (s *SubmodelDatabase) verifyTemplateListsTx(ctx context.Context, tx *sql.Tx, submodelID string, scope submodelqueries.TemplateListScope, errorPrefix string) error {
	if !s.verificationEnabled() || scope.IsEmpty() {
		return nil
	}
	query, args, err := submodelqueries.BuildTemplateListCardinalityViolationSQL(submodelID, scope)
	if err != nil {
		return common.NewInternalServerError("SMREPO-VERIFYAASD138-BUILDQ " + err.Error())
	}
	var violatingListPath string
	err = tx.QueryRowContext(ctx, query, args...).Scan(&violatingListPath)
	if errors.Is(err, sql.ErrNoRows) {
		if !scope.AllLists {
			return nil
		}
		invalid, err := operationVariablesViolateAASd138Tx(ctx, tx, submodelID)
		if err != nil || !invalid {
			return err
		}
		return s.reportTemplateListViolation(errorPrefix, "")
	}
	if err != nil {
		return common.NewInternalServerError("SMREPO-VERIFYAASD138-EXECQ " + err.Error())
	}
	if scope.AllLists || auth.GetQueryFilter(ctx) != nil {
		violatingListPath = ""
	}
	return s.reportTemplateListViolation(errorPrefix, violatingListPath)
}

func (s *SubmodelDatabase) reportTemplateListViolation(errorPrefix, listPath string) error {
	message := aasd138ViolationMessage
	if listPath != "" {
		message += " Violating list: '" + listPath + "'"
	}
	return s.verifyWithMode(errorPrefix, true, func(collector func(*verification.VerificationError) bool) {
		collector(&verification.VerificationError{Path: &reporting.Path{}, Message: message})
	})
}

// lockSubmodelForTemplateKindChangeTx reports whether the patch changes the
// Submodel kind to Template. It locks the Submodel like the metadata update
// does, which keeps the kind stable. Only a change to Template takes the
// exclusive lock, so concurrent element writes either commit before its lists
// are verified or verify them afterwards against kind Template.
func (s *SubmodelDatabase) lockSubmodelForTemplateKindChangeTx(ctx context.Context, tx *sql.Tx, submodelID string, submodel types.ISubmodel) (bool, error) {
	if !s.verificationEnabled() || submodel.KindOrDefault() != types.ModellingKindTemplate {
		return false, nil
	}
	query, args, err := submodelqueries.BuildLockSubmodelKindSQL(submodelID)
	if err != nil {
		return false, common.NewInternalServerError("SMREPO-PATCHSMMETA-BUILDLOCKKINDQ " + err.Error())
	}
	var persistedKind sql.NullInt64
	err = tx.QueryRowContext(ctx, query, args...).Scan(&persistedKind)
	if errors.Is(err, sql.ErrNoRows) {
		return false, common.NewErrNotFound("SMREPO-PATCHSMMETA-NOTFOUND Submodel with ID '" + submodelID + "' not found")
	}
	if err != nil {
		return false, common.NewInternalServerError("SMREPO-PATCHSMMETA-EXECLOCKKINDQ " + err.Error())
	}
	if persistedKind.Valid && persistedKind.Int64 == int64(types.ModellingKindTemplate) {
		return false, nil
	}
	if _, err = persistenceutils.GetSubmodelDatabaseIDForUpdateContext(ctx, tx, submodelID); err != nil {
		return false, common.NewInternalServerError("SMREPO-PATCHSMMETA-LOCKKINDCHANGE " + err.Error())
	}
	return true, nil
}
