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

package descriptors

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/eclipse-aascw/aas-core3.2-golang/types"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/model/grammar"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
)

func TestReadAASSubmodelReferencesMatchesCurrentReferenceAndCorrelatesParent(t *testing.T) {
	keyField := grammar.ModelStringPattern("$aas#submodels[].keys[].value")
	rootField := grammar.ModelStringPattern("$aas#idShort")
	visibleKey := grammar.StandardString("urn:example:submodel:visible")
	publicAAS := grammar.StandardString("public-aas")
	fragment := grammar.FragmentStringPattern("$aas#submodels[]")
	condition := grammar.LogicalExpression{
		And: []grammar.LogicalExpression{
			{Eq: grammar.ComparisonItems{{Field: &rootField}, {StrVal: &publicAAS}}},
			{Eq: grammar.ComparisonItems{{Field: &keyField}, {StrVal: &visibleKey}}},
		},
	}
	ctx := auth.WithQueryFilter(context.Background(), &auth.QueryFilter{
		Filters: auth.FragmentFilters{fragment: auth.NewFragmentFilterPredicate(condition, true)},
	})

	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_ string, actual string) error {
		if !strings.Contains(actual, `"aas_submodel_reference_key"."value" = $`) {
			return fmt.Errorf("expected current key-row predicate, got: %s", actual)
		}
		if !strings.Contains(actual, `"aas"."id" = "aas_submodel_reference"."aas_id"`) {
			return fmt.Errorf("expected parent AAS correlation, got: %s", actual)
		}
		if !strings.Contains(actual, `EXISTS`) {
			return fmt.Errorf("expected correlated parent condition, got: %s", actual)
		}
		return nil
	})))
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer func() { _ = db.Close() }()

	mock.ExpectQuery("AAS submodel reference row match").
		WithArgs(sqlmock.AnyArg(), string(publicAAS), string(visibleKey)).
		WillReturnRows(sqlmock.NewRows([]string{
			"owner_id",
			"ref_id",
			"ref_type",
			"key_id",
			"key_type",
			"key_value",
			"parent_reference_payload",
		}).AddRow(
			int64(7),
			int64(11),
			int64(types.ReferenceTypesExternalReference),
			int64(13),
			int64(types.KeyTypesGlobalReference),
			string(visibleKey),
			[]byte(`{"type":"ExternalReference","keys":[{"type":"GlobalReference","value":"urn:example:submodel:visible"}]}`),
		))

	references, err := ReadAASSubmodelReferencesByAASIDs(ctx, db, []int64{7})
	if err != nil {
		t.Fatalf("ReadAASSubmodelReferencesByAASIDs returned error: %v", err)
	}
	if len(references[7]) != 1 || len(references[7][0].Keys()) != 1 {
		t.Fatalf("expected one filtered reference with one key, got %#v", references[7])
	}
	if references[7][0].Keys()[0].Value() != string(visibleKey) {
		t.Fatalf("unexpected filtered key: %q", references[7][0].Keys()[0].Value())
	}
	if references[7][0].ReferredSemanticID() != nil {
		t.Fatalf("full AAS submodel reference payload must not become referredSemanticId: %#v", references[7][0].ReferredSemanticID())
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestReadSubmodelSemanticReferencesCorrelatesNonMatchFilterToOwnerAlias(t *testing.T) {
	field := grammar.ModelStringPattern("$sm#semanticId.keys[].value")
	value := grammar.StandardString("FILTER_VISIBLE")
	fragment := grammar.FragmentStringPattern("$sm#semanticId.keys[]")
	condition := grammar.LogicalExpression{
		Eq: grammar.ComparisonItems{
			{Field: &field},
			{StrVal: &value},
		},
	}
	ctx := auth.WithQueryFilter(context.Background(), &auth.QueryFilter{
		Filters: auth.FragmentFilters{fragment: auth.NewFragmentFilterPredicate(condition, false)},
	})

	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_ string, actual string) error {
		if !strings.Contains(actual, `EXISTS`) {
			return fmt.Errorf("expected non-MATCH filter to use EXISTS, got: %s", actual)
		}
		if !strings.Contains(actual, `= "submodel"."id"`) {
			return fmt.Errorf("expected correlation to outer owner alias submodel, got: %s", actual)
		}
		return undeclaredSQLQualifierError(actual)
	})))
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer func() { _ = db.Close() }()

	mock.ExpectQuery("submodel semantic reference non-MATCH correlation").
		WillReturnRows(sqlmock.NewRows([]string{
			"owner_id",
			"ref_type",
			"key_id",
			"key_type",
			"key_value",
			"parent_reference_payload",
		}))

	if _, err := ReadSubmodelSemanticReferencesBySubmodelIDs(ctx, db, []int64{12}); err != nil {
		t.Fatalf("ReadSubmodelSemanticReferencesBySubmodelIDs returned error: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestReadSubmodelDescriptorSupplementalSemanticReferencesAppliesFragmentFilter(t *testing.T) {
	field := grammar.ModelStringPattern("$aasdesc#submodelDescriptors[].supplementalSemanticIds[].keys[].value")
	routeField := grammar.ModelStringPattern("$aasdesc#specificAssetIds[].externalSubjectId.keys[].value")
	value := grammar.StandardString("supplementalsemanticIdExample value")
	routeValue := grammar.StandardString("PUBLIC_READABLE")
	fragment := grammar.FragmentStringPattern("$aasdesc#submodelDescriptors[].supplementalSemanticIds[]")
	condition := grammar.LogicalExpression{
		And: []grammar.LogicalExpression{
			{
				Eq: grammar.ComparisonItems{
					{Field: &routeField},
					{StrVal: &routeValue},
				},
			},
			{
				Eq: grammar.ComparisonItems{
					{Field: &field},
					{StrVal: &value},
				},
			},
		},
	}
	ctx := auth.WithQueryFilter(context.Background(), &auth.QueryFilter{
		Filters: auth.FragmentFilters{
			fragment: auth.NewFragmentFilterPredicate(condition, true),
		},
	})

	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_ string, actual string) error {
		for _, want := range []string{
			`submodel_descriptor_supplemental_semantic_id_reference`,
			`aasdesc_submodel_descriptor_supplemental_semantic_id_reference_key`,
			`"aasdesc_submodel_descriptor_supplemental_semantic_id_reference_key"."value"`,
			`EXISTS`,
			`external_subject_reference_key`,
		} {
			if !strings.Contains(actual, want) {
				return fmt.Errorf("expected SQL to contain %q, got: %s", want, actual)
			}
		}
		return nil
	})))
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer func() {
		_ = db.Close()
	}()

	mock.ExpectQuery("supplemental reference lookup").
		WithArgs(sqlmock.AnyArg(), "PUBLIC_READABLE", "supplementalsemanticIdExample value").
		WillReturnRows(sqlmock.NewRows([]string{
			"owner_id",
			"ref_id",
			"ref_type",
			"key_id",
			"key_type",
			"key_value",
			"parent_reference_payload",
		}))

	out, err := ReadSubmodelDescriptorSupplementalSemanticReferencesByDescriptorIDs(ctx, db, []int64{12})
	if err != nil {
		t.Fatalf("ReadSubmodelDescriptorSupplementalSemanticReferencesByDescriptorIDs returned error: %v", err)
	}
	if refs, ok := out[12]; !ok || refs != nil {
		t.Fatalf("expected descriptor 12 to have nil supplemental references, got %#v", out)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestSubmodelDescriptorReferenceFilterCorrelation(t *testing.T) {
	tests := []struct {
		name                string
		fragment            grammar.FragmentStringPattern
		field               grammar.ModelStringPattern
		expectedCorrelation string
		unexpected          string
		columns             []string
		read                func(context.Context, DBQueryer, []int64) error
	}{
		{
			name:                "nested semantic keys correlate to owning AAS descriptor",
			fragment:            "$aasdesc#submodelDescriptors[].semanticId.keys[]",
			field:               "$aasdesc#submodelDescriptors[].idShort",
			expectedCorrelation: `"submodel_descriptor__exists"."authorization_group_key" = "submodel_descriptor"."aas_descriptor_id"`,
			unexpected:          `"submodel_descriptor__exists"."authorization_group_key" = "submodel_descriptor"."descriptor_id"`,
			columns:             []string{"owner_id", "ref_type", "key_id", "key_type", "key_value", "parent_reference_payload"},
			read: func(ctx context.Context, db DBQueryer, ids []int64) error {
				_, err := ReadSubmodelDescriptorSemanticReferencesByDescriptorIDs(ctx, db, ids)
				return err
			},
		},
		{
			name:                "standalone semantic keys stay on current submodel descriptor",
			fragment:            "$smdesc#semanticId.keys[]",
			field:               "$smdesc#idShort",
			expectedCorrelation: `"submodel_descriptor__exists"."authorization_group_key" = "submodel_descriptor"."descriptor_id"`,
			unexpected:          `"submodel_descriptor__exists"."authorization_group_key" = "submodel_descriptor"."aas_descriptor_id"`,
			columns:             []string{"owner_id", "ref_type", "key_id", "key_type", "key_value", "parent_reference_payload"},
			read: func(ctx context.Context, db DBQueryer, ids []int64) error {
				_, err := ReadSubmodelDescriptorSemanticReferencesByDescriptorIDs(ctx, db, ids)
				return err
			},
		},
		{
			name:                "nested supplemental references correlate to owning AAS descriptor",
			fragment:            "$aasdesc#submodelDescriptors[].supplementalSemanticIds[]",
			field:               "$aasdesc#submodelDescriptors[].idShort",
			expectedCorrelation: `"submodel_descriptor__exists"."authorization_group_key" = "submodel_descriptor"."aas_descriptor_id"`,
			unexpected:          `"submodel_descriptor__exists"."authorization_group_key" = "submodel_descriptor"."descriptor_id"`,
			columns:             []string{"owner_id", "ref_id", "ref_type", "key_id", "key_type", "key_value", "parent_reference_payload"},
			read: func(ctx context.Context, db DBQueryer, ids []int64) error {
				_, err := ReadSubmodelDescriptorSupplementalSemanticReferencesByDescriptorIDs(ctx, db, ids)
				return err
			},
		},
		{
			name:                "standalone supplemental keys stay on current submodel descriptor",
			fragment:            "$smdesc#supplementalSemanticIds[].keys[]",
			field:               "$smdesc#idShort",
			expectedCorrelation: `"submodel_descriptor__exists"."authorization_group_key" = "submodel_descriptor"."descriptor_id"`,
			unexpected:          `"submodel_descriptor__exists"."authorization_group_key" = "submodel_descriptor"."aas_descriptor_id"`,
			columns:             []string{"owner_id", "ref_id", "ref_type", "key_id", "key_type", "key_value", "parent_reference_payload"},
			read: func(ctx context.Context, db DBQueryer, ids []int64) error {
				_, err := ReadSubmodelDescriptorSupplementalSemanticReferencesByDescriptorIDs(ctx, db, ids)
				return err
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := grammar.StandardString("matching-sibling")
			condition := grammar.LogicalExpression{
				Eq: grammar.ComparisonItems{
					{Field: &test.field},
					{StrVal: &value},
				},
			}
			ctx := auth.WithQueryFilter(context.Background(), &auth.QueryFilter{
				Filters: auth.FragmentFilters{
					test.fragment: auth.NewFragmentFilterPredicate(condition, false),
				},
			})

			db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_ string, actual string) error {
				if !strings.Contains(actual, test.expectedCorrelation) {
					return fmt.Errorf("expected correlation %q, got: %s", test.expectedCorrelation, actual)
				}
				if strings.Contains(actual, test.unexpected) {
					return fmt.Errorf("unexpected correlation %q, got: %s", test.unexpected, actual)
				}
				return nil
			})))
			if err != nil {
				t.Fatalf("sqlmock.New failed: %v", err)
			}
			defer func() { _ = db.Close() }()

			mock.ExpectQuery("submodel descriptor child reference correlation").
				WillReturnRows(sqlmock.NewRows(test.columns))

			if err := test.read(ctx, db, []int64{12}); err != nil {
				t.Fatalf("reference read returned error: %v", err)
			}
			if err := mock.ExpectationsWereMet(); err != nil {
				t.Fatalf("unmet sqlmock expectations: %v", err)
			}
		})
	}
}

func TestSubmodelDescriptorChildReadersBindOwningAASDescriptor(t *testing.T) {
	referenceColumns := []string{"owner_id", "ref_type", "key_id", "key_type", "key_value", "parent_reference_payload"}
	readers := []struct {
		name     string
		fragment grammar.FragmentStringPattern
		columns  []string
		read     func(context.Context, DBQueryer, []int64) error
	}{
		{
			name:     "semanticId keys",
			fragment: "$aasdesc#submodelDescriptors[].semanticId.keys[]",
			columns:  referenceColumns,
			read: func(ctx context.Context, db DBQueryer, ids []int64) error {
				_, err := ReadSubmodelDescriptorSemanticReferencesByDescriptorIDs(ctx, db, ids)
				return err
			},
		},
		{
			name:     "supplementalSemanticIds",
			fragment: "$aasdesc#submodelDescriptors[].supplementalSemanticIds[]",
			columns:  append([]string{"owner_id", "ref_id"}, referenceColumns[1:]...),
			read: func(ctx context.Context, db DBQueryer, ids []int64) error {
				_, err := ReadSubmodelDescriptorSupplementalSemanticReferencesByDescriptorIDs(ctx, db, ids)
				return err
			},
		},
		{
			name:     "endpoints",
			fragment: "$aasdesc#submodelDescriptors[].endpoints[]",
			columns: []string{
				"descriptor_id", "id", "href", "endpoint_protocol", "sub_protocol", "sub_protocol_body",
				"sub_protocol_body_encoding", "interface", "versions", "sec_attrs",
			},
			read: func(ctx context.Context, db DBQueryer, ids []int64) error {
				_, err := ReadEndpointsByDescriptorIDs(ctx, db, ids, "submodel")
				return err
			},
		},
	}

	field := grammar.ModelStringPattern("$aasdesc#id")
	value := grammar.StandardString("urn:example:aas:visible")
	condition := grammar.LogicalExpression{Eq: grammar.ComparisonItems{{Field: &field}, {StrVal: &value}}}
	const ownerJoin = `LEFT JOIN "aas_descriptor" ON ("aas_descriptor"."descriptor_id" = "submodel_descriptor"."aas_descriptor_id")`

	for _, reader := range readers {
		for _, match := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/match=%t", reader.name, match), func(t *testing.T) {
				ctx := auth.WithQueryFilter(context.Background(), &auth.QueryFilter{
					Filters: auth.FragmentFilters{reader.fragment: auth.NewFragmentFilterPredicate(condition, match)},
				})
				db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_ string, actual string) error {
					if !strings.Contains(actual, ownerJoin) {
						return fmt.Errorf("expected owning AAS descriptor join, got: %s", actual)
					}
					if !strings.Contains(actual, `"aas_descriptor"."id" = $`) {
						return fmt.Errorf("expected $aasdesc#id predicate on aas_descriptor, got: %s", actual)
					}
					return undeclaredSQLQualifierError(actual)
				})))
				if err != nil {
					t.Fatalf("sqlmock.New failed: %v", err)
				}
				defer func() { _ = db.Close() }()

				mock.ExpectQuery("submodel descriptor child $aasdesc#id filter").
					WillReturnRows(sqlmock.NewRows(reader.columns))

				if err := reader.read(ctx, db, []int64{12}); err != nil {
					t.Fatalf("reader returned error: %v", err)
				}
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatalf("unmet sqlmock expectations: %v", err)
				}
			})
		}
	}
}

func TestReadRepositorySupplementalSemanticReferencesAppliesFragmentFilter(t *testing.T) {
	tests := []struct {
		name           string
		field          grammar.ModelStringPattern
		fragment       grammar.FragmentStringPattern
		expectedTables []string
		read           func(context.Context, DBQueryer, []int64) (map[int64][]types.IReference, error)
	}{
		{
			name:     "submodel",
			field:    "$sm#supplementalSemanticIds[].keys[].value",
			fragment: "$sm#supplementalSemanticIds[]",
			expectedTables: []string{
				`submodel_supplemental_semantic_id_reference`,
				`sm_supplemental_semantic_id_reference_key`,
			},
			read: ReadSubmodelSupplementalSemanticReferencesBySubmodelIDs,
		},
		{
			name:     "submodel element",
			field:    "$sme#supplementalSemanticIds[].keys[].value",
			fragment: "$sme#supplementalSemanticIds[]",
			expectedTables: []string{
				`submodel_element_supplemental_semantic_id_reference`,
				`sme_supplemental_semantic_id_reference_key`,
			},
			read: ReadSubmodelElementSupplementalSemanticReferencesByElementIDs,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := grammar.StandardString("FILTER_VISIBLE")
			condition := grammar.LogicalExpression{
				Eq: grammar.ComparisonItems{
					{Field: &test.field},
					{StrVal: &value},
				},
			}
			if test.name == "submodel element" {
				routeField := grammar.ModelStringPattern("$sm#supplementalSemanticIds[].keys[].value")
				routeValue := grammar.StandardString("PUBLIC_READABLE")
				condition = grammar.LogicalExpression{
					And: []grammar.LogicalExpression{
						{
							Eq: grammar.ComparisonItems{
								{Field: &routeField},
								{StrVal: &routeValue},
							},
						},
						condition,
					},
				}
			}
			unrelatedFragment := grammar.FragmentStringPattern("$sme#supplementalSemanticIds[]")
			if test.name == "submodel element" {
				unrelatedFragment = "$sm#supplementalSemanticIds[]"
			}
			ctx := auth.WithQueryFilter(context.Background(), &auth.QueryFilter{
				Filters: auth.FragmentFilters{
					test.fragment: auth.NewFragmentFilterPredicate(condition, true),
					unrelatedFragment: auth.NewFragmentFilterPredicate(
						grammar.LogicalExpression{Boolean: boolPointer(false)},
						false,
					),
				},
			})

			db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_ string, actual string) error {
				for _, expectedTable := range test.expectedTables {
					if !strings.Contains(actual, expectedTable) {
						return fmt.Errorf("expected SQL to contain %q, got: %s", expectedTable, actual)
					}
				}
				if test.name == "submodel" && strings.Contains(actual, "sme_supplemental_semantic_id_reference") {
					return fmt.Errorf("submodel SQL must not include SME filter aliases: %s", actual)
				}
				if test.name == "submodel element" && strings.Contains(actual, "sm_supplemental_semantic_id_reference") {
					if !strings.Contains(actual, "EXISTS") {
						return fmt.Errorf("SME route guard must use a correlated EXISTS: %s", actual)
					}
				}
				return nil
			})))
			if err != nil {
				t.Fatalf("sqlmock.New failed: %v", err)
			}
			defer func() {
				_ = db.Close()
			}()

			expectation := mock.ExpectQuery("supplemental reference lookup")
			if test.name == "submodel element" {
				expectation.WithArgs(sqlmock.AnyArg(), "PUBLIC_READABLE", "FILTER_VISIBLE")
			} else {
				expectation.WithArgs(sqlmock.AnyArg(), "FILTER_VISIBLE")
			}
			expectation.WillReturnRows(sqlmock.NewRows([]string{
				"owner_id",
				"ref_id",
				"ref_type",
				"key_id",
				"key_type",
				"key_value",
				"parent_reference_payload",
			}))

			out, readErr := test.read(ctx, db, []int64{12})
			if readErr != nil {
				t.Fatalf("supplemental reference read returned error: %v", readErr)
			}
			if refs, ok := out[12]; !ok || refs != nil {
				t.Fatalf("expected owner 12 to have nil supplemental references, got %#v", out)
			}
			if expectationErr := mock.ExpectationsWereMet(); expectationErr != nil {
				t.Fatalf("unmet sqlmock expectations: %v", expectationErr)
			}
		})
	}
}

func TestReadSubmodelSupplementalSemanticReferencesCorrelatesNonMatchFilterToOwnerAlias(t *testing.T) {
	field := grammar.ModelStringPattern("$sm#supplementalSemanticIds[].keys[].value")
	value := grammar.StandardString("FILTER_VISIBLE")
	fragment := grammar.FragmentStringPattern("$sm#supplementalSemanticIds[]")
	condition := grammar.LogicalExpression{
		Eq: grammar.ComparisonItems{
			{Field: &field},
			{StrVal: &value},
		},
	}
	ctx := auth.WithQueryFilter(context.Background(), &auth.QueryFilter{
		Filters: auth.FragmentFilters{fragment: auth.NewFragmentFilterPredicate(condition, false)},
	})

	db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_ string, actual string) error {
		if !strings.Contains(actual, `EXISTS`) {
			return fmt.Errorf("expected non-MATCH filter to use EXISTS, got: %s", actual)
		}
		if !strings.Contains(actual, `= "submodel"."id"`) {
			return fmt.Errorf("expected correlation to outer owner alias submodel, got: %s", actual)
		}
		return undeclaredSQLQualifierError(actual)
	})))
	if err != nil {
		t.Fatalf("sqlmock.New failed: %v", err)
	}
	defer func() { _ = db.Close() }()

	mock.ExpectQuery("submodel supplemental reference non-MATCH correlation").
		WillReturnRows(sqlmock.NewRows([]string{
			"owner_id",
			"ref_id",
			"ref_type",
			"key_id",
			"key_type",
			"key_value",
			"parent_reference_payload",
		}))

	if _, err := ReadSubmodelSupplementalSemanticReferencesBySubmodelIDs(ctx, db, []int64{12}); err != nil {
		t.Fatalf("ReadSubmodelSupplementalSemanticReferencesBySubmodelIDs returned error: %v", err)
	}
	if err := mock.ExpectationsWereMet(); err != nil {
		t.Fatalf("unmet sqlmock expectations: %v", err)
	}
}

func TestReadSubmodelReferencesBindSubmodelIDFilterToOwnerAlias(t *testing.T) {
	type reader func(context.Context, DBQueryer, []int64) error
	readSemantic := func(ctx context.Context, db DBQueryer, ids []int64) error {
		_, err := ReadSubmodelSemanticReferencesBySubmodelIDs(ctx, db, ids)
		return err
	}
	readSupplemental := func(ctx context.Context, db DBQueryer, ids []int64) error {
		_, err := ReadSubmodelSupplementalSemanticReferencesBySubmodelIDs(ctx, db, ids)
		return err
	}
	readers := []struct {
		name     string
		fragment grammar.FragmentStringPattern
		read     reader
		columns  []string
	}{
		{
			name:     "semanticId",
			fragment: "$sm#semanticId.keys[]",
			read:     readSemantic,
			columns:  []string{"owner_id", "ref_type", "key_id", "key_type", "key_value", "parent_reference_payload"},
		},
		{
			name:     "supplementalSemanticIds",
			fragment: "$sm#supplementalSemanticIds[]",
			read:     readSupplemental,
			columns:  []string{"owner_id", "ref_id", "ref_type", "key_id", "key_type", "key_value", "parent_reference_payload"},
		},
	}

	field := grammar.ModelStringPattern("$sm#id")
	value := grammar.StandardString("urn:example:submodel:visible")
	condition := grammar.LogicalExpression{Eq: grammar.ComparisonItems{{Field: &field}, {StrVal: &value}}}

	for _, tc := range readers {
		for _, match := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/match=%t", tc.name, match), func(t *testing.T) {
				ctx := auth.WithQueryFilter(context.Background(), &auth.QueryFilter{
					Filters: auth.FragmentFilters{tc.fragment: auth.NewFragmentFilterPredicate(condition, match)},
				})
				db, mock, err := sqlmock.New(sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_ string, actual string) error {
					if !strings.Contains(actual, `"submodel"."submodel_identifier" = $`) {
						return fmt.Errorf("expected $sm#id predicate on submodel alias, got: %s", actual)
					}
					return undeclaredSQLQualifierError(actual)
				})))
				if err != nil {
					t.Fatalf("sqlmock.New failed: %v", err)
				}
				defer func() { _ = db.Close() }()

				mock.ExpectQuery("submodel reference $sm#id filter").
					WithArgs(sqlmock.AnyArg(), string(value)).
					WillReturnRows(sqlmock.NewRows(tc.columns))

				if err := tc.read(ctx, db, []int64{12}); err != nil {
					t.Fatalf("reader returned error: %v", err)
				}
				if err := mock.ExpectationsWereMet(); err != nil {
					t.Fatalf("unmet sqlmock expectations: %v", err)
				}
			})
		}
	}
}

var (
	sqlDeclaredAliasPattern   = regexp.MustCompile(`AS "([A-Za-z0-9_]+)"`)
	sqlUnaliasedTablePattern  = regexp.MustCompile(`(?:FROM|JOIN) "([A-Za-z0-9_]+)" (?:[^A]|$)`)
	sqlColumnQualifierPattern = regexp.MustCompile(`"([A-Za-z0-9_]+)"\."`)
)

func undeclaredSQLQualifierError(sql string) error {
	declared := map[string]struct{}{}
	for _, pattern := range []*regexp.Regexp{sqlDeclaredAliasPattern, sqlUnaliasedTablePattern} {
		for _, match := range pattern.FindAllStringSubmatch(sql, -1) {
			declared[match[1]] = struct{}{}
		}
	}
	for _, match := range sqlColumnQualifierPattern.FindAllStringSubmatch(sql, -1) {
		if _, ok := declared[match[1]]; !ok {
			return fmt.Errorf("query references undeclared table alias %q: %s", match[1], sql)
		}
	}
	return nil
}

func boolPointer(value bool) *bool {
	return &value
}
