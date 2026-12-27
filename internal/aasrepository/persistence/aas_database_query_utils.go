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
	"fmt"
	"strconv"
	"time"

	"github.com/FriedJannik/aas-go-sdk/jsonization"
	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/descriptors"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
	jsoniter "github.com/json-iterator/go"
)

const globalAssetIDSpecificAssetIDName = "globalAssetId"

func buildPageLimitPlusOne(limit int32) (uint, error) {
	pageLimitPlusOneString := strconv.FormatInt(int64(limit)+1, 10)
	pageLimitPlusOne, err := strconv.ParseUint(pageLimitPlusOneString, 10, strconv.IntSize)
	if err != nil {
		return 0, fmt.Errorf("AASREPO-BUILDPAGELIMIT-PARSEUINT: %w", err)
	}

	maxUint := uint64(^uint(0))
	if pageLimitPlusOne > maxUint {
		return 0, fmt.Errorf("AASREPO-BUILDPAGELIMIT-CHECKMAXUINT: invalid limit %d", limit)
	}

	return uint(pageLimitPlusOne), nil
}

func buildGetAssetInformationReconciliationStateQuery(dialect *goqu.DialectWrapper, aasDBID int64) (string, []any, error) {
	return dialect.
		From(goqu.T("asset_information").As("asset_information")).
		LeftJoin(
			goqu.T("thumbnail_file_element").As("thumbnail"),
			goqu.On(goqu.I("thumbnail.id").Eq(goqu.I("asset_information.asset_information_id"))),
		).
		Select(
			goqu.I("asset_information.asset_kind"),
			goqu.I("asset_information.global_asset_id"),
			goqu.I("asset_information.asset_type"),
			goqu.I("thumbnail.value"),
			goqu.I("thumbnail.content_type"),
		).
		Where(goqu.I("asset_information.asset_information_id").Eq(aasDBID)).
		Prepared(true).
		ToSQL()
}

func buildAssetAdministrationShellSubmodelReferenceQuery(dialect *goqu.DialectWrapper, aasDBID int64, position int, submodelRef types.IReference) (string, []any, error) {
	return dialect.Insert("aas_submodel_reference").Rows(goqu.Record{
		"aas_id":   aasDBID,
		"position": position,
		"type":     int(submodelRef.Type()),
	}).Returning(goqu.I("id")).ToSQL()
}

func buildGetNextAssetAdministrationShellSubmodelReferencePositionQuery(dialect *goqu.DialectWrapper, aasDBID int64) (string, []any, error) {
	return dialect.
		From("aas_submodel_reference").
		Select(goqu.L("COALESCE(MAX(position), -1) + 1")).
		Where(goqu.I("aas_id").Eq(aasDBID)).
		ToSQL()
}

func buildAssetAdministrationShellSubmodelReferenceKeysQuery(dialect *goqu.DialectWrapper, aasSubmodelReferenceDBID int64, submodelRef types.IReference) (string, []any, error) {
	keyRows := make([]goqu.Record, 0, len(submodelRef.Keys()))
	for position, key := range submodelRef.Keys() {
		keyRows = append(keyRows, goqu.Record{
			"reference_id": aasSubmodelReferenceDBID,
			"position":     position,
			"type":         int(key.Type()),
			"value":        key.Value(),
		})
	}

	if len(keyRows) == 0 {
		return "", nil, fmt.Errorf("reference must contain at least one key")
	}

	return dialect.Insert("aas_submodel_reference_key").Rows(keyRows).ToSQL()
}

func buildAssetAdministrationShellSubmodelReferencePayloadQuery(dialect *goqu.DialectWrapper, aasSubmodelReferenceDBID int64, submodelRef types.IReference) (string, []any, error) {
	submodelRefJsonable, err := jsonization.ToJsonable(submodelRef)
	if err != nil {
		return "", nil, err
	}

	jsonAPI := jsoniter.ConfigCompatibleWithStandardLibrary
	submodelRefJSONBytes, err := jsonAPI.Marshal(submodelRefJsonable)
	if err != nil {
		return "", nil, err
	}

	return dialect.Insert("aas_submodel_reference_payload").Rows(goqu.Record{
		"reference_id":             aasSubmodelReferenceDBID,
		"parent_reference_payload": goqu.L("?::jsonb", string(submodelRefJSONBytes)),
	}).ToSQL()
}

func buildCheckAssetAdministrationShellSubmodelReferenceExistsQuery(dialect *goqu.DialectWrapper, aasDBID int64, submodelIdentifier string) (string, []any, error) {
	return dialect.
		Select(goqu.L("1")).
		From(goqu.T("aas_submodel_reference").As("ref")).
		InnerJoin(
			goqu.T("aas_submodel_reference_key").As("key"),
			goqu.On(goqu.I("key.reference_id").Eq(goqu.I("ref.id"))),
		).
		Where(
			goqu.I("ref.aas_id").Eq(aasDBID),
			goqu.I("key.value").Eq(submodelIdentifier),
		).
		Limit(1).
		Prepared(true).
		ToSQL()
}

func buildFindSubmodelReferenceIDByAASIDAndSubmodelIdentifierQuery(dialect *goqu.DialectWrapper, aasDBID int64, submodelIdentifier string) (string, []any, error) {
	return dialect.
		From(goqu.T("aas_submodel_reference").As("r")).
		InnerJoin(goqu.T("aas_submodel_reference_key").As("k"), goqu.On(goqu.I("k.reference_id").Eq(goqu.I("r.id")))).
		Select(goqu.I("r.id")).
		Where(
			goqu.I("r.aas_id").Eq(aasDBID),
			goqu.I("k.value").Eq(submodelIdentifier),
		).
		Limit(1).
		Prepared(true).
		ToSQL()
}

func buildDeleteSubmodelReferenceByIDQuery(dialect *goqu.DialectWrapper, submodelReferenceDBID int64) (string, []any, error) {
	return dialect.Delete("aas_submodel_reference").Where(goqu.I("id").Eq(submodelReferenceDBID)).ToSQL()
}

func buildGetAssetAdministrationShellsDataset(ctx context.Context, dialect *goqu.DialectWrapper, limit int32, cursor string, idShort string, specificAssetIDs []types.ISpecificAssetID, createdFrom, updatedFrom *common.PreciseDateTime) (*goqu.SelectDataset, error) {
	ds := dialect.
		From(goqu.T("aas").As("aas")).
		LeftJoin(goqu.T("asset_information").As("asset_information"), goqu.On(goqu.I("asset_information.asset_information_id").Eq(goqu.I("aas.id")))).
		Select(goqu.I("aas.id")).
		Order(goqu.I("aas.aas_id").Asc())

	if limit > 0 {
		pageLimitPlusOne, err := buildPageLimitPlusOne(limit)
		if err != nil {
			return nil, err
		}

		ds = ds.Limit(pageLimitPlusOne)
	}

	if cursor != "" {
		collector, err := buildAASCollector(ctx)
		if err != nil {
			return nil, err
		}
		ds, err = auth.ApplyReadableCursor(ctx, ds, goqu.I("aas.aas_id"), cursor, collector)
		if err != nil {
			return nil, err
		}
	}

	if idShort != "" {
		ds = ds.Where(goqu.I("aas.id_short").Eq(idShort))
	}
	switch {
	case createdFrom != nil && updatedFrom != nil:
		ds = ds.Where(goqu.Or(
			buildAASAdministrationTimeFilter(dialect, "administration_created_at", "createdAt", *createdFrom),
			buildAASAdministrationTimeFilter(dialect, "administration_updated_at", "updatedAt", *updatedFrom),
		))
	case createdFrom != nil:
		ds = ds.Where(buildAASAdministrationTimeFilter(dialect, "administration_created_at", "createdAt", *createdFrom))
	case updatedFrom != nil:
		ds = ds.Where(buildAASAdministrationTimeFilter(dialect, "administration_updated_at", "updatedAt", *updatedFrom))
	}

	for _, specificAssetID := range uniqueSpecificAssetIDs(specificAssetIDs) {
		ds = ds.Where(buildSpecificAssetIDFilterExpression(dialect, specificAssetID))
	}

	return ds, nil
}

func buildAASAdministrationTimeFilter(dialect *goqu.DialectWrapper, column, field string, cutoff common.PreciseDateTime) exp.Expression {
	scalar := goqu.T("aas").Col(column)
	floor := cutoff.Time().UTC().Truncate(time.Microsecond)
	// PostgreSQL rounds the scalar during writes. Only the two ticks around the cutoff need the payload.
	return goqu.And(
		scalar.Gte(floor),
		goqu.Case().When(scalar.Gt(floor.Add(time.Microsecond)), goqu.L("TRUE")).
			When(scalar.Gte(floor), goqu.L("(?)", buildAASPreciseTimestampMatch(dialect, field, cutoff))).
			Else(goqu.L("FALSE")),
	)
}

func buildAASPreciseTimestampMatch(dialect *goqu.DialectWrapper, field string, cutoff common.PreciseDateTime) *goqu.SelectDataset {
	payload := goqu.T("aas_payload").As("time_payload")
	value := goqu.Func("jsonb_extract_path_text", payload.Col(common.ColAdministrativeInfoPayload), field)
	const wholeSeconds = `[Tt ][0-9]{2}:[0-9]{2}:[0-9]{2}`
	seconds := goqu.Cast(goqu.Func("regexp_replace", value, `(`+wholeSeconds+`)[.,][0-9]+`, `\1`), "timestamptz")
	digits := goqu.Func("substring", value, wholeSeconds+`[.,]([0-9]+)`)
	fraction := goqu.Func("rtrim", goqu.Func("coalesce", digits, ""), "0")
	// Decimal fractions without trailing zeros sort numerically under the bytewise collation.
	match := goqu.L(`(?, ? COLLATE "C") >= (?, ?::text)`, seconds, fraction,
		cutoff.Time().UTC().Truncate(time.Second), cutoff.FractionalSecondDigits())
	return dialect.From(payload).Select(match).Where(payload.Col("aas_id").Eq(goqu.I("aas.id")))
}

func buildGetAssetAdministrationShellIdentifiersDataset(
	ctx context.Context,
	dialect *goqu.DialectWrapper,
	limit int32,
	cursor string,
	idShort string,
	specificAssetIDs []types.ISpecificAssetID,
	createdFrom *common.PreciseDateTime,
	updatedFrom *common.PreciseDateTime,
) (*goqu.SelectDataset, error) {
	ds, err := buildGetAssetAdministrationShellsDataset(ctx, dialect, limit, cursor, idShort, specificAssetIDs, createdFrom, updatedFrom)
	if err != nil {
		return nil, err
	}
	return ds.Select(goqu.I("aas.aas_id")), nil
}

func buildGetAssetAdministrationShellIDsByAssetAndSubmodelSemanticIDsDataset(
	dialect *goqu.DialectWrapper,
	globalAssetIDs []string,
	submodelSemanticIDs []string,
	limit int32,
	cursor string,
) (*goqu.SelectDataset, error) {
	ds := dialect.
		From(goqu.T("aas").As("aas")).
		InnerJoin(
			goqu.T("asset_information").As("asset_information"),
			goqu.On(goqu.I("asset_information.asset_information_id").Eq(goqu.I("aas.id"))),
		).
		InnerJoin(
			goqu.T("aas_submodel_reference").As("submodel_reference"),
			goqu.On(goqu.I("submodel_reference.aas_id").Eq(goqu.I("aas.id"))),
		).
		InnerJoin(
			goqu.T("aas_submodel_reference_key").As("submodel_reference_key"),
			goqu.On(goqu.I("submodel_reference_key.reference_id").Eq(goqu.I("submodel_reference.id"))),
		).
		InnerJoin(
			goqu.T("submodel").As("submodel"),
			goqu.On(goqu.I("submodel.submodel_identifier").Eq(goqu.I("submodel_reference_key.value"))),
		).
		InnerJoin(
			goqu.T("submodel_semantic_id_reference_key").As("semantic_id_key"),
			goqu.On(goqu.I("semantic_id_key.reference_id").Eq(goqu.I("submodel.id"))),
		).
		Select(goqu.I("aas.aas_id")).
		Distinct().
		Where(
			common.PostgreSQLTextArrayContains(goqu.I("asset_information.global_asset_id"), globalAssetIDs),
			common.PostgreSQLTextArrayContains(goqu.I("semantic_id_key.value"), submodelSemanticIDs),
		).
		Order(goqu.I("aas.aas_id").Asc())

	if cursor != "" {
		ds = ds.Where(goqu.I("aas.aas_id").Gt(cursor))
	}
	if limit > 0 {
		pageLimitPlusOne, err := buildPageLimitPlusOne(limit)
		if err != nil {
			return nil, err
		}
		ds = ds.Limit(pageLimitPlusOne)
	}
	return ds, nil
}

func buildGetDPPIDsByAssetAndMetadataSemanticIDsDataset(
	dialect *goqu.DialectWrapper,
	globalAssetIDs []string,
	metadataSemanticIDs []string,
	limit int32,
	cursor string,
) (*goqu.SelectDataset, error) {
	ds := dppMetadataAASDataset(dialect, metadataSemanticIDs).
		Select(goqu.I("metadata_property.value_text")).
		Distinct().
		Where(common.PostgreSQLTextArrayContains(goqu.I("asset_information.global_asset_id"), globalAssetIDs)).
		Order(goqu.I("metadata_property.value_text").Asc())
	if cursor != "" {
		ds = ds.Where(goqu.I("metadata_property.value_text").Gt(cursor))
	}
	if limit > 0 {
		pageLimitPlusOne, err := buildPageLimitPlusOne(limit)
		if err != nil {
			return nil, err
		}
		ds = ds.Limit(pageLimitPlusOne)
	}
	return ds, nil
}

func buildGetDPPAssetIdentifiersDataset(
	dialect *goqu.DialectWrapper,
	globalAssetIDs []string,
	metadataSemanticIDs []string,
	limit int32,
) (*goqu.SelectDataset, error) {
	ds := dppMetadataAASDataset(dialect, metadataSemanticIDs).
		Select(goqu.I("aas.aas_id"), goqu.I("metadata_property.value_text")).
		Distinct().
		Where(common.PostgreSQLTextArrayContains(goqu.I("asset_information.global_asset_id"), globalAssetIDs)).
		Order(goqu.I("aas.aas_id").Asc(), goqu.I("metadata_property.value_text").Asc())
	if limit > 0 {
		pageLimitPlusOne, err := buildPageLimitPlusOne(limit)
		if err != nil {
			return nil, err
		}
		ds = ds.Limit(pageLimitPlusOne)
	}
	return ds, nil
}

func dppMetadataAASDataset(dialect *goqu.DialectWrapper, metadataSemanticIDs []string) *goqu.SelectDataset {
	submodelReferenceTerminalPosition := terminalReferenceKeyPositionDataset(
		dialect, "aas_submodel_reference_key", "terminal_submodel_reference_key", "submodel_reference_key",
	)
	metadataSemanticIDTerminalPosition := terminalReferenceKeyPositionDataset(
		dialect, "submodel_semantic_id_reference_key", "terminal_metadata_semantic_id_key", "metadata_semantic_id_key",
	)
	return dialect.
		From(goqu.T("aas").As("aas")).
		InnerJoin(
			goqu.T("asset_information").As("asset_information"),
			goqu.On(goqu.I("asset_information.asset_information_id").Eq(goqu.I("aas.id"))),
		).
		InnerJoin(
			goqu.T("aas_submodel_reference").As("submodel_reference"),
			goqu.On(goqu.I("submodel_reference.aas_id").Eq(goqu.I("aas.id"))),
		).
		InnerJoin(
			goqu.T("aas_submodel_reference_key").As("submodel_reference_key"),
			goqu.On(
				goqu.I("submodel_reference_key.reference_id").Eq(goqu.I("submodel_reference.id")),
				goqu.I("submodel_reference_key.position").Eq(submodelReferenceTerminalPosition),
			),
		).
		InnerJoin(
			goqu.T("submodel").As("metadata_submodel"),
			goqu.On(goqu.I("metadata_submodel.submodel_identifier").Eq(goqu.I("submodel_reference_key.value"))),
		).
		InnerJoin(
			goqu.T("submodel_semantic_id_reference_key").As("metadata_semantic_id_key"),
			goqu.On(
				goqu.I("metadata_semantic_id_key.reference_id").Eq(goqu.I("metadata_submodel.id")),
				goqu.I("metadata_semantic_id_key.position").Eq(metadataSemanticIDTerminalPosition),
			),
		).
		InnerJoin(
			goqu.T("submodel_element").As("metadata_element"),
			goqu.On(
				goqu.I("metadata_element.submodel_id").Eq(goqu.I("metadata_submodel.id")),
				goqu.I("metadata_element.id_short").Eq(dppIDElementPath),
				goqu.I("metadata_element.parent_sme_id").IsNull(),
			),
		).
		InnerJoin(
			goqu.T("property_element").As("metadata_property"),
			goqu.On(goqu.I("metadata_property.id").Eq(goqu.I("metadata_element.id"))),
		).
		Where(
			common.PostgreSQLTextArrayContains(goqu.I("metadata_semantic_id_key.value"), metadataSemanticIDs),
			goqu.I("metadata_property.value_text").IsNotNull(),
			goqu.I("metadata_property.value_text").Neq(""),
		)
}

func terminalReferenceKeyPositionDataset(
	dialect *goqu.DialectWrapper,
	table string,
	terminalAlias string,
	currentAlias string,
) *goqu.SelectDataset {
	return dialect.
		From(goqu.T(table).As(terminalAlias)).
		Select(goqu.MAX(goqu.I(terminalAlias + ".position"))).
		Where(goqu.I(terminalAlias + ".reference_id").Eq(goqu.I(currentAlias + ".reference_id")))
}

func buildSpecificAssetIDFilterExpression(dialect *goqu.DialectWrapper, specificAssetID types.ISpecificAssetID) goqu.Expression {
	if specificAssetID.Name() == globalAssetIDSpecificAssetIDName {
		return goqu.I("asset_information.global_asset_id").Eq(specificAssetID.Value())
	}

	specificAssetIDTable := goqu.T("specific_asset_id").As("specific_asset_id_filter")
	existsSub := dialect.From(specificAssetIDTable).
		Select(goqu.L("1")).
		Where(goqu.And(
			goqu.I("specific_asset_id_filter.asset_information_id").Eq(goqu.I("asset_information.asset_information_id")),
			goqu.I("specific_asset_id_filter.name").Eq(specificAssetID.Name()),
			goqu.I("specific_asset_id_filter.value").Eq(specificAssetID.Value()),
		))
	return goqu.Exists(existsSub)
}

func uniqueSpecificAssetIDs(specificAssetIDs []types.ISpecificAssetID) []types.ISpecificAssetID {
	seen := make(map[string]struct{}, len(specificAssetIDs))
	out := make([]types.ISpecificAssetID, 0, len(specificAssetIDs))
	for _, specificAssetID := range specificAssetIDs {
		if specificAssetID == nil {
			continue
		}
		key := specificAssetID.Name() + "\x1f" + specificAssetID.Value()
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, specificAssetID)
	}
	return out
}

func buildGetAssetAdministrationShellCursorByDBIDQuery(dialect *goqu.DialectWrapper, aasDBID int64) (string, []any, error) {
	return dialect.From("aas").Select("aas_id").Where(goqu.I("id").Eq(aasDBID)).Prepared(true).ToSQL()
}

func buildGetAssetAdministrationShellDBIDByIdentifierDataset(dialect *goqu.DialectWrapper, aasIdentifier string) *goqu.SelectDataset {
	return dialect.From(goqu.T("aas").As("aas")).
		Select(goqu.I("aas.id")).
		Where(goqu.I("aas.aas_id").Eq(aasIdentifier)).
		Limit(1)
}

func buildCleanupAndDeleteAssetAdministrationShellQuery(dialect *goqu.DialectWrapper, aasIdentifier string) (string, []any, error) {
	target := dialect.From(goqu.T("aas").As("a")).
		LeftJoin(
			goqu.T("thumbnail_file_data").As("tfd"),
			goqu.On(goqu.I("tfd.id").Eq(goqu.I("a.id"))),
		).
		Select(goqu.I("a.id"), goqu.I("tfd.file_oid")).
		Where(goqu.I("a.aas_id").Eq(aasIdentifier)).
		ForUpdate(goqu.Wait, goqu.T("a"))

	deleted := dialect.Delete("aas").
		Where(goqu.C("id").In(dialect.From("target_aas").Select("id"))).
		Returning("id")

	unlinked := dialect.From("target_aas").
		Select(goqu.Func("lo_unlink", goqu.C("file_oid")).As("unlink_result")).
		Where(goqu.C("file_oid").IsNotNull())

	return dialect.Select(
		goqu.L("(SELECT COUNT(*) FROM ?)", goqu.I("deleted_aas")).As("deleted_count"),
		goqu.L(
			"(SELECT COALESCE(SUM(?), 0) FROM ?)",
			goqu.I("unlink_result"),
			goqu.I("unlinked_large_objects"),
		).As("unlinked_count"),
	).
		With("target_aas", target).
		With("deleted_aas", deleted).
		With("unlinked_large_objects", unlinked).
		Prepared(true).
		ToSQL()
}

func buildGetAllSubmodelReferencesByAASIDQuery(ctx context.Context, dialect *goqu.DialectWrapper, aasDBID int64, limit int32, cursorID int64) (string, []any, error) {
	ref := goqu.T("aas_submodel_reference")
	const keyTable = "aas_submodel_reference_key"
	key := goqu.T(keyTable)
	payload := goqu.I("rp.parent_reference_payload")
	base := dialect.From(ref).
		InnerJoin(goqu.T("aas_submodel_reference_payload").As("rp"), goqu.On(goqu.I("rp.reference_id").Eq(ref.Col("id")))).
		Select(ref.Col("id"), payload)
	visible, err := filterAASSubmodelReferenceRows(ctx, base)
	if err != nil {
		return "", nil, err
	}
	if visible.GetClauses().Where() != nil {
		// Project the ordered surviving keys from this reference before limiting references.
		keys := descriptors.OrderedReferenceKeysJSON(keyTable)
		visible = visible.InnerJoin(key, goqu.On(key.Col("reference_id").Eq(ref.Col("id")))).
			Select(ref.Col("id"), goqu.Func("jsonb_set", payload, goqu.L("'{keys}'"), keys)).
			GroupBy(ref.Col("id"), payload)
	}
	visible = visible.Where(ref.Col("aas_id").Eq(aasDBID))
	if cursorID > 0 {
		cursorRow := visible.Select(goqu.L("1")).Where(ref.Col("id").Eq(cursorID))
		visible = visible.Where(goqu.Exists(cursorRow), ref.Col("id").Gte(cursorID))
	}
	if limit > 0 {
		pageLimit, err := buildPageLimitPlusOne(limit)
		if err != nil {
			return "", nil, err
		}
		visible = visible.Limit(pageLimit)
	}
	return visible.Order(ref.Col("id").Asc()).Prepared(true).ToSQL()
}

func buildListAASIdentifiersBySubmodelIdentifierQuery(dialect *goqu.DialectWrapper, submodelIdentifiers []string) (string, []any, error) {
	return dialect.
		From(goqu.T("aas_submodel_reference").As("r")).
		InnerJoin(goqu.T("aas_submodel_reference_key").As("k"), goqu.On(goqu.I("k.reference_id").Eq(goqu.I("r.id")))).
		InnerJoin(goqu.T("aas").As("a"), goqu.On(goqu.I("a.id").Eq(goqu.I("r.aas_id")))).
		Select(goqu.I("a.aas_id")).
		Distinct().
		Where(goqu.I("k.value").In(submodelIdentifiers)).
		Order(goqu.I("a.aas_id").Asc()).
		Prepared(true).
		ToSQL()
}

func buildListSubmodelIdentifiersByAASIdentifiersQuery(dialect *goqu.DialectWrapper, aasIdentifiers []string) (string, []any, error) {
	return dialect.
		From(goqu.T("aas_submodel_reference").As("r")).
		InnerJoin(goqu.T("aas_submodel_reference_key").As("k"), goqu.On(goqu.I("k.reference_id").Eq(goqu.I("r.id")))).
		InnerJoin(goqu.T("aas").As("a"), goqu.On(goqu.I("a.id").Eq(goqu.I("r.aas_id")))).
		Select(goqu.I("a.aas_id"), goqu.I("k.value")).
		Where(
			common.PostgreSQLTextArrayContains(goqu.I("a.aas_id"), aasIdentifiers),
			goqu.I("k.type").Eq(int(types.KeyTypesSubmodel)),
		).
		Prepared(true).
		ToSQL()
}

func unmaskedCoreAssetAdministrationShellSelectExpressions(includeDatabaseID bool) []interface{} {
	expressions := make([]interface{}, 0, 15)
	if includeDatabaseID {
		expressions = append(expressions, goqu.I("aas.id"))
	}
	return append(expressions,
		goqu.I("aas.aas_id"),
		goqu.I("aas.id_short"),
		goqu.I("aas.category"),
		goqu.I("ap.displayname_payload"),
		goqu.I("ap.description_payload"),
		goqu.I("ap.administrative_information_payload"),
		goqu.I("ap.embedded_data_specification_payload"),
		goqu.I("ap.extensions_payload"),
		goqu.I("ap.derived_from_payload"),
		goqu.I("asset_information.asset_kind"),
		goqu.I("asset_information.global_asset_id"),
		goqu.I("asset_information.asset_type"),
		goqu.I("tfe.value"),
		goqu.I("tfe.content_type"),
	)
}

func buildGetAssetAdministrationShellMapByDBIDQueryWithSelect(dialect *goqu.DialectWrapper, aasDBID int64, selectExpressions []interface{}) (string, []any, error) {
	return dialect.
		From(goqu.T("aas").As("aas")).
		LeftJoin(goqu.T("aas_payload").As("ap"), goqu.On(goqu.I("ap.aas_id").Eq(goqu.I("aas.id")))).
		LeftJoin(goqu.T("asset_information").As("asset_information"), goqu.On(goqu.I("asset_information.asset_information_id").Eq(goqu.I("aas.id")))).
		LeftJoin(goqu.T("thumbnail_file_element").As("tfe"), goqu.On(goqu.I("tfe.id").Eq(goqu.I("aas.id")))).
		Select(selectExpressions...).
		Where(goqu.I("aas.id").Eq(aasDBID)).
		Prepared(true).
		ToSQL()
}

func buildGetAssetAdministrationShellMapsByDBIDsQueryWithSelect(dialect *goqu.DialectWrapper, aasDBIDs []int64, selectExpressions []interface{}) (string, []any, error) {
	return dialect.
		From(goqu.T("aas").As("aas")).
		LeftJoin(goqu.T("aas_payload").As("ap"), goqu.On(goqu.I("ap.aas_id").Eq(goqu.I("aas.id")))).
		LeftJoin(goqu.T("asset_information").As("asset_information"), goqu.On(goqu.I("asset_information.asset_information_id").Eq(goqu.I("aas.id")))).
		LeftJoin(goqu.T("thumbnail_file_element").As("tfe"), goqu.On(goqu.I("tfe.id").Eq(goqu.I("aas.id")))).
		Select(selectExpressions...).
		Where(common.PostgreSQLBigIntArrayContains(goqu.I("aas.id"), aasDBIDs)).
		Prepared(true).
		ToSQL()
}

func buildGetSubmodelReferencePayloadsByAASIDsDataset(dialect *goqu.DialectWrapper, aasDBIDs []int64) *goqu.SelectDataset {
	return dialect.
		From(goqu.T("aas_submodel_reference").As("aas_submodel_reference")).
		InnerJoin(
			goqu.T("aas_submodel_reference_payload").As("rp"),
			goqu.On(goqu.I("rp.reference_id").Eq(goqu.I("aas_submodel_reference.id"))),
		).
		LeftJoin(
			goqu.T("aas_submodel_reference_key").As("aas_submodel_reference_key"),
			goqu.On(goqu.I("aas_submodel_reference_key.reference_id").Eq(goqu.I("aas_submodel_reference.id"))),
		).
		Select(
			goqu.I("aas_submodel_reference.aas_id"),
			goqu.I("rp.parent_reference_payload"),
		).
		Where(common.PostgreSQLBigIntArrayContains(goqu.I("aas_submodel_reference.aas_id"), aasDBIDs)).
		GroupBy(
			goqu.I("aas_submodel_reference.id"),
			goqu.I("aas_submodel_reference.aas_id"),
			goqu.I("aas_submodel_reference.position"),
			goqu.I("rp.parent_reference_payload"),
		).
		Order(
			goqu.I("aas_submodel_reference.aas_id").Asc(),
			goqu.I("aas_submodel_reference.position").Asc(),
			goqu.I("aas_submodel_reference.id").Asc(),
		)
}

func buildReadSpecificAssetIDsByAssetInformationIDDataset(dialect *goqu.DialectWrapper, assetInformationID int64) *goqu.SelectDataset {
	return buildSpecificAssetIDReadDataset(dialect).
		Select(
			goqu.I("specific_asset_id.id"),
			goqu.I("specific_asset_id.name"),
			goqu.I("specific_asset_id.value"),
			goqu.I("sp.semantic_id_payload"),
		).
		Where(goqu.I("specific_asset_id.asset_information_id").Eq(assetInformationID)).
		GroupBy(
			goqu.I("specific_asset_id.id"),
			goqu.I("specific_asset_id.name"),
			goqu.I("specific_asset_id.value"),
			goqu.I("specific_asset_id.position"),
			goqu.I("sp.semantic_id_payload"),
		).
		Order(goqu.I("specific_asset_id.position").Asc(), goqu.I("specific_asset_id.id").Asc())
}

func buildReadSpecificAssetIDsByAssetInformationIDsDataset(dialect *goqu.DialectWrapper, assetInformationIDs []int64) *goqu.SelectDataset {
	return buildSpecificAssetIDReadDataset(dialect).
		Select(
			goqu.I("specific_asset_id.asset_information_id"),
			goqu.I("specific_asset_id.id"),
			goqu.I("specific_asset_id.name"),
			goqu.I("specific_asset_id.value"),
			goqu.I("sp.semantic_id_payload"),
		).
		Where(common.PostgreSQLBigIntArrayContains(goqu.I("specific_asset_id.asset_information_id"), assetInformationIDs)).
		GroupBy(
			goqu.I("specific_asset_id.asset_information_id"),
			goqu.I("specific_asset_id.id"),
			goqu.I("specific_asset_id.name"),
			goqu.I("specific_asset_id.value"),
			goqu.I("specific_asset_id.position"),
			goqu.I("sp.semantic_id_payload"),
		).
		Order(goqu.I("specific_asset_id.asset_information_id").Asc(), goqu.I("specific_asset_id.position").Asc(), goqu.I("specific_asset_id.id").Asc())
}

func buildSpecificAssetIDReadDataset(dialect *goqu.DialectWrapper) *goqu.SelectDataset {
	return dialect.
		From(goqu.T("specific_asset_id").As("specific_asset_id")).
		LeftJoin(goqu.T("specific_asset_id_payload").As("sp"), goqu.On(goqu.I("sp.specific_asset_id").Eq(goqu.I("specific_asset_id.id")))).
		LeftJoin(
			goqu.T("specific_asset_id_external_subject_id_reference").As("external_subject_reference"),
			goqu.On(goqu.I("external_subject_reference.id").Eq(goqu.I("specific_asset_id.id"))),
		).
		LeftJoin(
			goqu.T("specific_asset_id_external_subject_id_reference_key").As("external_subject_reference_key"),
			goqu.On(goqu.I("external_subject_reference_key.reference_id").Eq(goqu.I("external_subject_reference.id"))),
		)
}
