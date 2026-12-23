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

package queries

import (
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
)

// TemplateListScope selects the SubmodelElementLists of a Submodel that are
// checked against AASd-138.
type TemplateListScope struct {
	// AllLists selects every list in the Submodel, including lists in operation variables.
	AllLists bool
	// SubtreePath selects the lists at or below the written element.
	SubtreePath string
	// ListPath selects the enclosing list of an added or removed member.
	ListPath string
	// EmptyOnly reports only lists without members instead of every list that
	// does not have exactly one member.
	EmptyOnly bool
}

// IsEmpty reports whether the scope selects no list.
func (scope TemplateListScope) IsEmpty() bool {
	return !scope.AllLists && scope.SubtreePath == "" && scope.ListPath == ""
}

// BuildTemplateListCardinalityViolationSQL builds the lookup of a
// SubmodelElementList in scope that violates AASd-138, i.e. a list of a
// Submodel with kind Template that does not have exactly one member. It reads
// at most two members per list, so its cost does not grow with list sizes.
func BuildTemplateListCardinalityViolationSQL(submodelID string, scope TemplateListScope) (string, []any, error) {
	listPath := goqu.I("list.idshort_path")
	query := goqu.Dialect(common.Dialect).
		From(goqu.T("submodel").As("sm")).
		Join(goqu.T("submodel_element").As("list"), goqu.On(goqu.I("list.submodel_id").Eq(goqu.I("sm.id")))).
		Select(listPath).
		Where(
			goqu.I("sm.submodel_identifier").Eq(submodelID),
			goqu.I("sm.kind").Eq(int(types.ModellingKindTemplate)),
			goqu.I("list.model_type").Eq(int(types.ModelTypeSubmodelElementList)),
			templateListCardinalityViolation(scope.EmptyOnly),
		)
	if !scope.AllLists {
		query = query.Where(templateListScopeCondition(listPath, scope))
	}
	return query.Limit(1).Prepared(true).ToSQL()
}

// BuildOperationVariableListViolationSQL finds an operation with a list that violates AASd-138.
func BuildOperationVariableListViolationSQL(submodelID string) (string, []any, error) {
	const oneMember = `@.value.type() == "array" && @.value.size() == 1`
	// A missing value makes the one-member test unknown in strict JSONPath mode.
	const invalidListPath = `strict $.** ? (@.modelType == "SubmodelElementList") ? (!(` + oneMember + `) || (` + oneMember + `) is unknown)`
	path := goqu.Cast(goqu.V(invalidListPath), "jsonpath")
	return goqu.Dialect(common.Dialect).
		From(goqu.T("submodel").As("sm")).
		Join(goqu.T("submodel_element").As("sme"), goqu.On(goqu.I("sme.submodel_id").Eq(goqu.I("sm.id")))).
		Join(goqu.T("operation_element").As("oe"), goqu.On(goqu.I("oe.id").Eq(goqu.I("sme.id")))).
		Select(goqu.L("1")).
		Where(
			goqu.I("sm.submodel_identifier").Eq(submodelID),
			goqu.I("sme.model_type").Eq(int(types.ModelTypeOperation)),
			goqu.Or(
				goqu.Func("jsonb_path_exists", goqu.I("oe.input_variables"), path),
				goqu.Func("jsonb_path_exists", goqu.I("oe.output_variables"), path),
				goqu.Func("jsonb_path_exists", goqu.I("oe.inoutput_variables"), path),
			),
		).
		Limit(1).
		Prepared(true).
		ToSQL()
}

// BuildLockSubmodelKindSQL builds the lookup of the persisted Submodel kind
// that locks the Submodel row like the metadata update that follows it.
func BuildLockSubmodelKindSQL(submodelID string) (string, []any, error) {
	return goqu.Dialect(common.Dialect).
		From(goqu.T("submodel")).
		Select(goqu.C("kind")).
		Where(goqu.C("submodel_identifier").Eq(submodelID)).
		ForNoKeyUpdate(goqu.Wait).
		Prepared(true).
		ToSQL()
}

func templateListCardinalityViolation(emptyOnly bool) exp.Expression {
	firstMembers := goqu.Dialect(common.Dialect).
		From(goqu.T("submodel_element").As("member")).
		Select(goqu.L("1")).
		Where(goqu.I("member.parent_sme_id").Eq(goqu.I("list.id"))).
		Limit(2)
	boundedMemberCount := goqu.L("(?)", goqu.Dialect(common.Dialect).
		From(firstMembers.As("first_members")).
		Select(goqu.COUNT(goqu.Star())))
	if emptyOnly {
		return boundedMemberCount.Eq(0)
	}
	return boundedMemberCount.Neq(1)
}

func templateListScopeCondition(listPath exp.IdentifierExpression, scope TemplateListScope) exp.Expression {
	pathConditions := make([]exp.Expression, 0, 2)
	if scope.SubtreePath != "" {
		pathConditions = append(pathConditions, common.IDShortPathSubtreeCondition(listPath, scope.SubtreePath))
	}
	if scope.ListPath != "" {
		pathConditions = append(pathConditions, listPath.Eq(scope.ListPath))
	}
	return goqu.Or(pathConditions...)
}
