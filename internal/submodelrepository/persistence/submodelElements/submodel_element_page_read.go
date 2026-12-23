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

package submodelelements

import (
	"context"
	"database/sql"

	"github.com/doug-martin/goqu/v9"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/pagination"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
)

const getAllSubmodelRootLimit = 100

// SubmodelPathPage contains a flattened path page and the unencoded composite
// cursor boundary for the next request.
type SubmodelPathPage struct {
	Paths              []string
	NextSubmodelCursor string
	NextPathCursor     string
}

// GetSubmodelElementsBySubmodelDatabaseIDsTx loads the element trees for an
// ordered Submodel page without resolving identifiers or acquiring another
// connection.
func GetSubmodelElementsBySubmodelDatabaseIDsTx(
	ctx context.Context,
	tx *sql.Tx,
	submodelDatabaseIDs []int64,
	includeBlobValue bool,
	level string,
) (map[int64][]types.ISubmodelElement, error) {
	if tx == nil {
		return nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-NILTX transaction must not be nil")
	}
	if level != "" && level != "core" && level != "deep" {
		return nil, common.NewErrBadRequest("SMREPO-GETSMEPAGE-BADLEVEL level must be core or deep")
	}

	result := make(map[int64][]types.ISubmodelElement, len(submodelDatabaseIDs))
	for _, databaseID := range submodelDatabaseIDs {
		result[databaseID] = []types.ISubmodelElement{}
	}
	if len(submodelDatabaseIDs) == 0 {
		return result, nil
	}

	query, args, err := buildSubmodelElementPageQuery(ctx, submodelDatabaseIDs, level)
	if err != nil {
		return nil, err
	}
	owners, loadedRows, err := readSubmodelElementPageRows(ctx, tx, query, args)
	if err != nil {
		return nil, err
	}
	if len(loadedRows) == 0 {
		return result, nil
	}
	if err := populateSubmodelElementPageValues(ctx, tx, loadedRows, includeBlobValue); err != nil {
		return nil, err
	}

	forest, err := buildSubmodelElementForestFromRows(ctx, tx, loadedRows)
	if err != nil {
		return nil, err
	}
	for index, item := range loadedRows {
		if item.row.ParentID.Valid || !item.row.DbID.Valid {
			continue
		}
		if element, exists := forest[item.row.DbID.Int64]; exists {
			result[owners[index]] = append(result[owners[index]], element)
		}
	}
	return result, nil
}

// GetAllSubmodelElementPathsPageTx reads one flattened path page across all
// visible Submodels. visibleSubmodels must project submodel_id and
// submodel_identifier and must already contain Submodel filtering and ABAC.
func GetAllSubmodelElementPathsPageTx(
	ctx context.Context,
	tx *sql.Tx,
	visibleSubmodels *goqu.SelectDataset,
	limit int,
	submodelCursor string,
	pathCursor string,
	level string,
) (SubmodelPathPage, error) {
	if tx == nil {
		return SubmodelPathPage{}, common.NewInternalServerError("SMREPO-GETALLSMPATH-NILTX transaction must not be nil")
	}
	if visibleSubmodels == nil {
		return SubmodelPathPage{}, common.NewInternalServerError("SMREPO-GETALLSMPATH-NILQUERY visible Submodel query must not be nil")
	}
	if limit <= 0 {
		return SubmodelPathPage{}, common.NewErrBadRequest("SMREPO-GETALLSMPATH-BADLIMIT limit must be greater than zero")
	}

	query, args, err := buildAllSubmodelElementPathsPageQuery(
		ctx,
		visibleSubmodels,
		limit,
		submodelCursor,
		pathCursor,
		level,
	)
	if err != nil {
		return SubmodelPathPage{}, err
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return SubmodelPathPage{}, common.NewInternalServerError("SMREPO-GETALLSMPATH-EXECQ " + err.Error())
	}
	defer func() { _ = rows.Close() }()

	type pathRow struct {
		submodelIdentifier string
		path               string
		id                 int64
	}
	pathRows := make([]pathRow, 0, pagination.BufferCapacity(limit+1))
	for rows.Next() {
		var item pathRow
		if err := rows.Scan(&item.submodelIdentifier, &item.path, &item.id); err != nil {
			return SubmodelPathPage{}, common.NewInternalServerError("SMREPO-GETALLSMPATH-SCANROW " + err.Error())
		}
		pathRows = append(pathRows, item)
	}
	if err := rows.Err(); err != nil {
		return SubmodelPathPage{}, common.NewInternalServerError("SMREPO-GETALLSMPATH-ROWSERR " + err.Error())
	}

	page := SubmodelPathPage{Paths: make([]string, 0, min(limit, len(pathRows)))}
	returnedCount := min(limit, len(pathRows))
	for index := 0; index < returnedCount; index++ {
		page.Paths = append(page.Paths, pathRows[index].path)
	}
	if len(pathRows) <= limit {
		return page, nil
	}

	last := pathRows[limit-1]
	extra := pathRows[limit]
	if last.submodelIdentifier == extra.submodelIdentifier {
		page.NextSubmodelCursor = last.submodelIdentifier
		page.NextPathCursor = formatRootCursor(last.path, last.id)
	} else {
		page.NextSubmodelCursor = extra.submodelIdentifier
	}
	return page, nil
}

func buildAllSubmodelElementPathsPageQuery(
	ctx context.Context,
	visibleSubmodels *goqu.SelectDataset,
	limit int,
	submodelCursor string,
	pathCursor string,
	level string,
) (string, []any, error) {
	dialect := goqu.Dialect(common.Dialect)
	authorizedPaths, err := buildAuthorizedSubmodelPaths(ctx, dialect, visibleSubmodels, level, nil)
	if err != nil {
		return "", nil, err
	}

	query := dialect.From(authorizedPaths.As("authorized_path")).
		Select(
			goqu.I("authorized_path.submodel_identifier"),
			goqu.I("authorized_path.idshort_path"),
			goqu.I("authorized_path.sme_id"),
		)

	if submodelCursor != "" && pathCursor != "" {
		cursorPath, cursorID, hasCursorID := parseRootCursor(pathCursor)
		cursorBoundary := submodelPathCandidateBoundary{
			submodelIdentifier: submodelCursor,
			path:               cursorPath,
			id:                 cursorID,
			hasID:              hasCursorID,
		}
		authorizedCursor, cursorErr := buildAuthorizedSubmodelPaths(
			ctx,
			dialect,
			visibleSubmodels,
			level,
			&cursorBoundary,
		)
		if cursorErr != nil {
			return "", nil, cursorErr
		}
		cursorExists := dialect.From(authorizedCursor.As("authorized_cursor")).Select(goqu.L("1")).Limit(1)

		var pathBoundary goqu.Expression = goqu.I("authorized_path.idshort_path").Gt(cursorPath)
		if hasCursorID {
			pathBoundary = goqu.Or(
				goqu.I("authorized_path.idshort_path").Gt(cursorPath),
				goqu.And(
					goqu.I("authorized_path.idshort_path").Eq(cursorPath),
					goqu.I("authorized_path.sme_id").Gt(cursorID),
				),
			)
		}
		query = query.Where(goqu.Or(
			goqu.I("authorized_path.submodel_identifier").Gt(submodelCursor),
			goqu.And(
				goqu.I("authorized_path.submodel_identifier").Eq(submodelCursor),
				goqu.Exists(cursorExists),
				pathBoundary,
			),
		))
	}

	query = query.
		Order(
			goqu.I("authorized_path.submodel_identifier").Asc(),
			goqu.I("authorized_path.idshort_path").Asc(),
			goqu.I("authorized_path.sme_id").Asc(),
		).
		//nolint:gosec // limit is validated to be positive
		Limit(uint(limit) + 1)

	sqlQuery, args, err := query.Prepared(true).ToSQL()
	if err != nil {
		return "", nil, common.NewInternalServerError("SMREPO-GETALLSMPATH-BUILDQ " + err.Error())
	}
	return sqlQuery, args, nil
}

type submodelPathCandidateBoundary struct {
	submodelIdentifier string
	path               string
	id                 int64
	hasID              bool
}

func buildAuthorizedSubmodelPaths(
	ctx context.Context,
	dialect goqu.DialectWrapper,
	visibleSubmodels *goqu.SelectDataset,
	level string,
	boundary *submodelPathCandidateBoundary,
) (*goqu.SelectDataset, error) {
	candidate := dialect.From(goqu.T("submodel_element").As("sme")).
		Select(
			goqu.I("sme.idshort_path"),
			goqu.I("sme.id").As("sme_id"),
		).
		Where(
			goqu.I("sme.submodel_id").Eq(goqu.I("visible_submodel.submodel_id")),
		)
	if boundary != nil {
		candidate = candidate.Where(
			goqu.I("sme.idshort_path").Eq(boundary.path),
		)
		if boundary.hasID {
			candidate = candidate.Where(goqu.I("sme.id").Eq(boundary.id))
		}
	}

	if level == "core" {
		candidate = candidate.Where(goqu.I("sme.parent_sme_id").IsNull())
	}
	candidate, err := addPagedPathVisibility(ctx, dialect, candidate, level)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-GETALLSMPATH-ROWFILTER " + err.Error())
	}

	collector, err := grammar.NewResolvedFieldPathCollectorForRoot(grammar.CollectorRootSME)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-GETALLSMPATH-BADCOLLECTOR " + err.Error())
	}
	shouldEnforce, err := auth.ShouldEnforceFormula(ctx)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-GETALLSMPATH-SHOULDENFORCE " + err.Error())
	}
	if shouldEnforce {
		candidate, err = auth.AddFormulaQueryFromContext(ctx, candidate, collector)
		if err != nil {
			return nil, common.NewInternalServerError("SMREPO-GETALLSMPATH-ABACFORMULA " + err.Error())
		}
	}
	candidate = candidate.
		Order(goqu.I("sme.idshort_path").Asc(), goqu.I("sme.id").Asc()).
		// LIMIT ALL prevents PostgreSQL from flattening the ordered lateral scan.
		LimitAll()

	query := dialect.From(
		visibleSubmodels.As("visible_submodel"),
		goqu.Lateral(candidate.As("visible_sme")),
	).Select(
		goqu.I("visible_submodel.submodel_identifier"),
		goqu.I("visible_sme.idshort_path"),
		goqu.I("visible_sme.sme_id"),
	)
	if boundary != nil {
		query = query.Where(goqu.I("visible_submodel.submodel_identifier").Eq(boundary.submodelIdentifier))
	}
	return query, nil
}

func addPagedPathVisibility(
	ctx context.Context,
	dialect goqu.DialectWrapper,
	query *goqu.SelectDataset,
	level string,
) (*goqu.SelectDataset, error) {
	if level == "core" {
		return addSMERowFilterQueries(ctx, query)
	}
	query, err := auth.AddSMECollectionCoverageFromContext(ctx, query, "sme")
	if err != nil {
		return nil, err
	}
	filterCtx, fragments, err := normalizeSMERowFilters(ctx)
	valueFragments := containerValueFragments(ctx)
	if err != nil || (len(fragments) == 0 && len(valueFragments) == 0) {
		return query, err
	}

	const (
		ancestorCTE  = "visible_path_candidate_ancestors"
		targetAlias  = "visible_path_candidate_target"
		parentAlias  = "visible_path_candidate_parent"
		currentAlias = "visible_path_candidate_current"
	)
	target := dialect.From(goqu.T("submodel_element").As(targetAlias)).
		Select(
			goqu.I(targetAlias+".id"),
			goqu.I(targetAlias+".parent_sme_id"),
			goqu.I(targetAlias+".submodel_id"),
		).
		Where(
			goqu.I(targetAlias+".id").Eq(goqu.I("sme.id")),
			goqu.I(targetAlias+".submodel_id").Eq(goqu.I("sme.submodel_id")),
		)
	target, err = addNormalizedSMERowFilterQueries(filterCtx, target, fragments, targetAlias)
	if err != nil {
		return nil, err
	}

	parent := dialect.From(goqu.T("submodel_element").As(parentAlias)).
		Join(
			goqu.T(ancestorCTE).As(currentAlias),
			goqu.On(
				goqu.I(parentAlias+".id").Eq(goqu.I(currentAlias+".parent_sme_id")),
				goqu.I(parentAlias+".submodel_id").Eq(goqu.I(currentAlias+".submodel_id")),
			),
		).
		Select(
			goqu.I(parentAlias+".id"),
			goqu.I(parentAlias+".parent_sme_id"),
			goqu.I(parentAlias+".submodel_id"),
		)
	parent, err = addNormalizedSMERowFilterQueries(filterCtx, parent, fragments, parentAlias)
	if err != nil {
		return nil, err
	}

	parent, err = filterExpandableContainer(ctx, parent, parentAlias, valueFragments)
	if err != nil {
		return nil, err
	}
	ancestors := target.UnionAll(parent)
	visibleRoot := dialect.From(goqu.T(ancestorCTE)).
		WithRecursive(ancestorCTE+"(sme_id,parent_sme_id,submodel_id)", ancestors).
		Select(goqu.L("1")).
		Where(goqu.I(ancestorCTE + ".parent_sme_id").IsNull()).
		Limit(1)
	if len(fragments) == 0 {
		// Root paths have no container value to cross.
		return query.Where(goqu.Or(goqu.I("sme.parent_sme_id").IsNull(), goqu.Exists(visibleRoot))), nil
	}
	return query.Where(goqu.Exists(visibleRoot)), nil
}

func buildSubmodelElementPageQuery(
	ctx context.Context,
	submodelDatabaseIDs []int64,
	level string,
) (string, []any, error) {
	dialect := goqu.Dialect(common.Dialect)
	visibleRoots, err := buildVisibleSubmodelRoots(ctx, dialect, submodelDatabaseIDs)
	if err != nil {
		return "", nil, err
	}
	selectedRoots := dialect.From("visible_submodel_roots").
		Select("root_id", "submodel_id", "root_rank").
		Where(goqu.I("root_rank").Lte(getAllSubmodelRootLimit))
	selectedElements := buildSelectedSubmodelElements(dialect, level)

	const dataAlias = "submodel_element_page_data"
	masks, err := buildSMEReadMasks(ctx, dialect, dataAlias, "SMREPO-GETSMEPAGE", "-SEMANTICMASK")
	if err != nil {
		return "", nil, err
	}
	inner := buildSubmodelElementPageInnerQuery(dialect, submodelDatabaseIDs, masks.runtime)
	inner, err = addSMERowFilterQueries(ctx, inner)
	if err != nil {
		return "", nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-ROWFILTER " + err.Error())
	}

	query := dialect.From(inner.As(dataAlias)).
		With("visible_submodel_roots", visibleRoots).
		With("selected_submodel_roots", selectedRoots).
		With("selected_submodel_elements", selectedElements).
		Select(goqu.I(dataAlias+".page_submodel_id")).
		SelectAppend(masks.projections(dataAlias)...).
		Order(
			goqu.I(dataAlias+".sort_submodel_order").Asc(),
			goqu.I(dataAlias+".sort_root_rank").Asc(),
			goqu.I(dataAlias+".c_position").Asc(),
			goqu.I(dataAlias+".c_idshort_path").Asc(),
			goqu.I(dataAlias+".sort_id").Asc(),
		)

	sqlQuery, args, err := query.Prepared(true).ToSQL()
	if err != nil {
		return "", nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-BUILDQ " + err.Error())
	}
	return sqlQuery, args, nil
}

func buildVisibleSubmodelRoots(
	ctx context.Context,
	dialect goqu.DialectWrapper,
	submodelDatabaseIDs []int64,
) (*goqu.SelectDataset, error) {
	query := dialect.From(goqu.T("submodel_element").As("sme")).
		Select(
			goqu.I("sme.id").As("root_id"),
			goqu.I("sme.submodel_id").As("submodel_id"),
			goqu.ROW_NUMBER().Over(
				goqu.W().PartitionBy(goqu.I("sme.submodel_id")).OrderBy(
					goqu.I("sme.idshort_path").Asc(),
					goqu.I("sme.id").Asc(),
				),
			).As("root_rank"),
		).
		Where(
			common.PostgreSQLBigIntArrayContains(goqu.I("sme.submodel_id"), submodelDatabaseIDs),
			goqu.I("sme.parent_sme_id").IsNull(),
		)

	collector, err := grammar.NewResolvedFieldPathCollectorForRoot(grammar.CollectorRootSME)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-ROOTCOLLECTOR " + err.Error())
	}
	shouldEnforce, err := auth.ShouldEnforceFormula(ctx)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-SHOULDENFORCE " + err.Error())
	}
	if shouldEnforce {
		query, err = auth.AddFormulaQueryFromContext(ctx, query, collector)
		if err != nil {
			return nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-ROOTFORMULA " + err.Error())
		}
	}
	query, err = addSMERowFilterQueries(ctx, query)
	if err != nil {
		return nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-ROOTFILTER " + err.Error())
	}
	return query, nil
}

func buildSelectedSubmodelElements(dialect goqu.DialectWrapper, level string) *goqu.SelectDataset {
	roots := dialect.From(goqu.T("selected_submodel_roots").As("selected_root")).
		Select(
			goqu.I("selected_root.root_id").As("element_id"),
			goqu.I("selected_root.submodel_id").As("submodel_id"),
			goqu.I("selected_root.root_rank").As("root_rank"),
		)

	if level == "core" {
		return roots
	}
	children := dialect.From(goqu.T("submodel_element").As("selected_sme")).
		Join(
			goqu.T("selected_submodel_roots").As("selected_root"),
			goqu.On(
				goqu.I("selected_sme.submodel_id").Eq(goqu.I("selected_root.submodel_id")),
				goqu.I("selected_sme.root_sme_id").Eq(goqu.I("selected_root.root_id")),
			),
		).
		Select(
			goqu.I("selected_sme.id").As("element_id"),
			goqu.I("selected_root.submodel_id").As("submodel_id"),
			goqu.I("selected_root.root_rank").As("root_rank"),
		).
		Where(goqu.I("selected_sme.id").Neq(goqu.I("selected_root.root_id")))

	return roots.UnionAll(children)
}

func buildSubmodelElementPageInnerQuery(
	dialect goqu.DialectWrapper,
	submodelDatabaseIDs []int64,
	maskRuntime *auth.SharedFragmentMaskRuntime,
) *goqu.SelectDataset {
	return buildSMERowQuery(dialect, goqu.L("NULL::jsonb"), maskRuntime).
		Join(
			goqu.T("selected_submodel_elements").As("selected_element"),
			goqu.On(goqu.I("sme.id").Eq(goqu.I("selected_element.element_id"))),
		).
		SelectAppend(
			goqu.I("selected_element.submodel_id").As("page_submodel_id"),
			common.PostgreSQLBigIntArrayPosition(submodelDatabaseIDs, goqu.I("selected_element.submodel_id")).As("sort_submodel_order"),
			goqu.I("selected_element.root_rank").As("sort_root_rank"),
			goqu.I("sme.id").As("sort_id"),
		)
}

func readSubmodelElementPageRows(
	ctx context.Context,
	db DBQueryer,
	query string,
	args []any,
) ([]int64, []loadedSMERow, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-EXECQ " + err.Error())
	}
	defer func() { _ = rows.Close() }()

	owners := make([]int64, 0, 64)
	loadedRows := make([]loadedSMERow, 0, 64)
	for rows.Next() {
		var owner int64
		row, scanErr := scanLoadedSMERow(rows, &owner)
		if scanErr != nil {
			return nil, nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-SCANROW " + scanErr.Error())
		}
		owners = append(owners, owner)
		loadedRows = append(loadedRows, row)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-ROWSERR " + err.Error())
	}

	if hasSMESemanticIDKeyFilter(ctx) {
		if err := applyFilteredSMESemanticIDs(ctx, db, loadedRows); err != nil {
			return nil, nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-FILTERSEMANTIC " + err.Error())
		}
	}
	if hasSMESupplementalSemanticIDFilter(ctx) {
		if err := applyFilteredSMESupplementalSemanticIDs(ctx, db, loadedRows); err != nil {
			return nil, nil, common.NewInternalServerError("SMREPO-GETSMEPAGE-FILTERSUPPSEM " + err.Error())
		}
	}
	return owners, loadedRows, nil
}
