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

// Package grammar defines the data structures for representing logical expressions in the grammar model.
// Author: Aaron Zielstorff ( Fraunhofer IESE ), Jannik Fried ( Fraunhofer IESE ), Martin Stemmer ( Fraunhofer IESE )
//
//nolint:all
package grammar

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/eclipse-basyx/basyx-go-components/internal/common/builder"
)

// columnToExpression converts a column string to a goqu expression.
// If the column contains parentheses (indicating a SQL expression like COALESCE),
// it uses goqu.L() for a literal expression. Otherwise, it uses goqu.I() for an identifier.
func columnToExpression(column string) exp.Expression {
	if strings.Contains(column, "(") {
		return goqu.L(column)
	}
	return goqu.I(column)
}

type existsJoinRule struct {
	Alias string
	Deps  []string
	Apply func(ds *goqu.SelectDataset) *goqu.SelectDataset
}

type existsJoinPlan struct {
	BaseAlias       string
	BaseTable       string
	RequiredAliases map[string]struct{}
	ExpandedAliases []string
	Rules           map[string]existsJoinRule
}

type JoinPlanConfig struct {
	PreferredBase     string
	BaseAliases       []string
	Rules             map[string]existsJoinRule
	TableForAlias     func(string) (string, bool)
	GroupKeyForBase   func(string) (exp.IdentifierExpression, error)
	RootJoinKey       func() exp.IdentifierExpression
	RootJoinKeyAlias  func() string
	RootJoinKeyColumn func() string
	Correlatable      func(string) bool
}

// CollectorRoot defines the supported collector roots.
//
// Use these constants instead of passing arbitrary strings so supported roots are
// discoverable at compile time.
type CollectorRoot string

const (
	CollectorRootAAS     CollectorRoot = "aas"
	CollectorRootAASDesc CollectorRoot = "aasdesc"
	CollectorRootSMDesc  CollectorRoot = "smdesc"
	CollectorRootSM      CollectorRoot = "sm"
	CollectorRootSME     CollectorRoot = "sme"
	CollectorRootCD      CollectorRoot = "cd"
	CollectorRootBD      CollectorRoot = "bd"
)

// ParseCollectorRoot converts roots like "$aasdesc" or "aasdesc" into a CollectorRoot.
func ParseCollectorRoot(root string) (CollectorRoot, error) {
	switch normalizeRoot(root) {
	case string(CollectorRootAAS):
		return CollectorRootAAS, nil
	case string(CollectorRootAASDesc):
		return CollectorRootAASDesc, nil
	case string(CollectorRootSMDesc):
		return CollectorRootSMDesc, nil
	case string(CollectorRootSM):
		return CollectorRootSM, nil
	case string(CollectorRootSME):
		return CollectorRootSME, nil
	case string(CollectorRootCD):
		return CollectorRootCD, nil
	case string(CollectorRootBD):
		return CollectorRootBD, nil
	default:
		return "", fmt.Errorf("unsupported collector root %q", root)
	}
}

func (r CollectorRoot) isValid() bool {
	switch r {
	case CollectorRootAAS, CollectorRootAASDesc, CollectorRootSMDesc, CollectorRootSM, CollectorRootSME, CollectorRootCD, CollectorRootBD:
		return true
	default:
		return false
	}
}

func NewResolvedFieldPathCollectorForRoot(root CollectorRoot) (*ResolvedFieldPathCollector, error) {
	if !root.isValid() {
		return nil, fmt.Errorf("unsupported collector root %q", root)
	}
	cfg, err := joinPlanConfigForRoot(root)
	if err != nil {
		return nil, err
	}
	collector := NewResolvedFieldPathCollectorWithConfig(&cfg)
	collector.root = root
	return collector, nil
}

// NewResolvedFieldPathCollectorForAAS creates an AAS collector with optional
// access to the referenced Submodel hierarchy.
func NewResolvedFieldPathCollectorForAAS(hierarchyQueriesEnabled bool) *ResolvedFieldPathCollector {
	cfg := joinPlanConfigForAAS(hierarchyQueriesEnabled)
	collector := NewResolvedFieldPathCollectorWithConfig(&cfg)
	collector.root = CollectorRootAAS
	return collector
}

// NewResolvedFieldPathCollectorForNestedSMDesc creates a collector that
// evaluates MATCH filters against the current submodel descriptor and
// non-MATCH filters against its owning AAS descriptor.
func NewResolvedFieldPathCollectorForNestedSMDesc() (*ResolvedFieldPathCollector, error) {
	matchCfg, err := joinPlanConfigForRoot(CollectorRootSMDesc)
	if err != nil {
		return nil, fmt.Errorf("GRAMMAR-NESTEDSMDESC-MATCHCONFIG: %w", err)
	}
	nonMatchCfg, err := joinPlanConfigForRoot(CollectorRootAASDesc)
	if err != nil {
		return nil, fmt.Errorf("GRAMMAR-NESTEDSMDESC-NONMATCHCONFIG: %w", err)
	}

	collector := NewResolvedFieldPathCollectorWithConfig(&matchCfg)
	collector.nonMatchJoinConfig = &nonMatchCfg
	collector.ownerRoot = CollectorRootAASDesc
	return collector, nil
}

// NewResolvedFieldPathCollectorForSMERow creates an SME collector correlated
// to the current submodel element instead of the containing submodel.
// Fragment filters use this collector so their conditions are evaluated for
// each SME row independently, while regular SME formulas retain existential
// submodel-wide semantics through CollectorRootSME.
func NewResolvedFieldPathCollectorForSMERow(rootAlias string) (*ResolvedFieldPathCollector, error) {
	rootAlias = strings.TrimSpace(rootAlias)
	if rootAlias == "" {
		return nil, fmt.Errorf("GRAMMAR-SMEROWCOLLECTOR-EMPTYALIAS SME row collector root alias must not be empty")
	}

	cfg := joinPlanConfigForSME()
	cfg.GroupKeyForBase = func(base string) (exp.IdentifierExpression, error) {
		if base == "submodel_element" {
			return goqu.I("submodel_element.id"), nil
		}
		return nil, fmt.Errorf("GRAMMAR-SMEROWCOLLECTOR-BADBASE unsupported SME row base alias %q", base)
	}
	cfg.RootJoinKey = func() exp.IdentifierExpression {
		return goqu.I(rootAlias + ".id")
	}
	cfg.RootJoinKeyAlias = func() string {
		return rootAlias
	}
	cfg.RootJoinKeyColumn = func() string {
		return "id"
	}

	collector := NewResolvedFieldPathCollectorWithConfig(&cfg)
	nonMatchCfg := joinPlanConfigForSME()
	nonMatchCfg.RootJoinKey = func() exp.IdentifierExpression {
		return goqu.I(rootAlias + ".submodel_id")
	}
	nonMatchCfg.RootJoinKeyAlias = func() string {
		return rootAlias
	}
	nonMatchCfg.RootJoinKeyColumn = func() string {
		return "submodel_id"
	}
	collector.nonMatchJoinConfig = &nonMatchCfg
	collector.smeRowAlias = rootAlias
	collector.root = CollectorRootSME
	collector.fragmentBindingAliasRewrites = map[string]string{
		"submodel_element": rootAlias,
	}
	return collector, nil
}

func joinPlanConfigForRoot(root CollectorRoot) (JoinPlanConfig, error) {
	switch root {
	case CollectorRootAAS:
		return joinPlanConfigForAAS(true), nil
	case CollectorRootAASDesc:
		return defaultJoinPlanConfig(), nil
	case CollectorRootSMDesc:
		return joinPlanConfigForSMDesc(), nil
	case CollectorRootSM:
		return joinPlanConfigForSM(), nil
	case CollectorRootSME:
		return joinPlanConfigForSME(), nil
	case CollectorRootCD:
		return joinPlanConfigForCD(), nil
	case CollectorRootBD:
		return joinPlanConfigForBD(), nil
	default:
		return JoinPlanConfig{}, fmt.Errorf("unsupported collector root %q", root)
	}
}

func normalizeRoot(root string) string {
	r := strings.TrimSpace(root)
	if after, ok := strings.CutPrefix(r, "$"); ok {
		r = after
	}
	if idx := strings.Index(r, "."); idx >= 0 {
		r = r[:idx]
	}
	return r
}

func joinPlanConfigForAAS(hierarchyQueriesEnabled bool) JoinPlanConfig {
	config := joinPlanConfigForAASWithHierarchy()
	if hierarchyQueriesEnabled {
		return config
	}

	aliases := make([]string, 0, len(config.BaseAliases))
	for _, alias := range config.BaseAliases {
		if _, hierarchyAlias := submodelHierarchyTableForAlias(alias, "submodel"); hierarchyAlias {
			delete(config.Rules, alias)
			continue
		}
		aliases = append(aliases, alias)
	}
	config.BaseAliases = aliases
	tableForAlias := config.TableForAlias
	config.TableForAlias = func(alias string) (string, bool) {
		if _, hierarchyAlias := submodelHierarchyTableForAlias(alias, "submodel"); hierarchyAlias {
			return "", false
		}
		return tableForAlias(alias)
	}
	return config
}

func joinPlanConfigForAASWithHierarchy() JoinPlanConfig {
	return JoinPlanConfig{
		PreferredBase: "aas",
		BaseAliases: []string{
			"aas", "asset_information", "specific_asset_id", "aas_submodel_reference",
			"aas_submodel_reference_key", "submodel", "submodel_element", "property_element",
			"multilanguage_property_value", "semantic_id_reference", "semantic_id_reference_key",
			"sm_supplemental_semantic_id_reference", "sm_supplemental_semantic_id_reference_key",
			"sme_semantic_id_reference", "sme_semantic_id_reference_key",
			"sme_supplemental_semantic_id_reference", "sme_supplemental_semantic_id_reference_key",
			"external_subject_reference", "external_subject_reference_key",
		},
		Rules: mergeJoinRules(map[string]existsJoinRule{
			"aas": {
				Alias: "aas",
				Deps:  nil,
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds
				},
			},
			"asset_information": {
				Alias: "asset_information",
				Deps:  []string{"aas"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("asset_information").As("asset_information"),
						goqu.On(goqu.I("asset_information.asset_information_id").Eq(goqu.I("aas.id"))),
					)
				},
			},
			"specific_asset_id": {
				Alias: "specific_asset_id",
				Deps:  []string{"aas"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("specific_asset_id").As("specific_asset_id"),
						goqu.On(goqu.I("specific_asset_id.asset_information_id").Eq(goqu.I("aas.id"))),
					)
				},
			},
			"external_subject_reference": {
				Alias: "external_subject_reference",
				Deps:  []string{"specific_asset_id"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("specific_asset_id_external_subject_id_reference").As("external_subject_reference"),
						goqu.On(goqu.I("external_subject_reference.id").Eq(goqu.I("specific_asset_id.id"))),
					)
				},
			},
			"external_subject_reference_key": {
				Alias: "external_subject_reference_key",
				Deps:  []string{"external_subject_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("specific_asset_id_external_subject_id_reference_key").As("external_subject_reference_key"),
						goqu.On(goqu.I("external_subject_reference_key.reference_id").Eq(goqu.I("external_subject_reference.id"))),
					)
				},
			},
			"aas_submodel_reference": {
				Alias: "aas_submodel_reference",
				Deps:  []string{"aas"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("aas_submodel_reference").As("aas_submodel_reference"),
						goqu.On(goqu.I("aas_submodel_reference.aas_id").Eq(goqu.I("aas.id"))),
					)
				},
			},
			"aas_submodel_reference_key": {
				Alias: "aas_submodel_reference_key",
				Deps:  []string{"aas_submodel_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("aas_submodel_reference_key").As("aas_submodel_reference_key"),
						goqu.On(goqu.I("aas_submodel_reference_key.reference_id").Eq(goqu.I("aas_submodel_reference.id"))),
					)
				},
			},
		}, submodelHierarchyJoinRules("submodel", existsJoinRule{
			Alias: "submodel",
			Deps:  []string{"aas_submodel_reference_key"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("submodel").As("submodel"),
					goqu.On(
						goqu.I("submodel.submodel_identifier").Eq(goqu.I("aas_submodel_reference_key.value")),
						goqu.I("aas_submodel_reference.type").Eq(int(types.ReferenceTypesModelReference)),
						goqu.I("aas_submodel_reference_key.type").Eq(int(types.KeyTypesSubmodel)),
					),
				)
			},
		})),
		TableForAlias: func(alias string) (string, bool) {
			switch alias {
			case "aas":
				return "aas", true
			case "asset_information":
				return "asset_information", true
			case "specific_asset_id":
				return "specific_asset_id", true
			case "external_subject_reference":
				return "specific_asset_id_external_subject_id_reference", true
			case "external_subject_reference_key":
				return "specific_asset_id_external_subject_id_reference_key", true
			case "aas_submodel_reference":
				return "aas_submodel_reference", true
			case "aas_submodel_reference_key":
				return "aas_submodel_reference_key", true
			default:
				return submodelHierarchyTableForAlias(alias, "submodel")
			}
		},
		GroupKeyForBase: func(base string) (exp.IdentifierExpression, error) {
			switch base {
			case "aas":
				return goqu.I("aas.id"), nil
			case "asset_information":
				return goqu.I("asset_information.asset_information_id"), nil
			case "specific_asset_id":
				return goqu.I("specific_asset_id.asset_information_id"), nil
			case "aas_submodel_reference":
				return goqu.I("aas_submodel_reference.aas_id"), nil
			default:
				return nil, fmt.Errorf("unsupported AAS base alias %q", base)
			}
		},
		RootJoinKey: func() exp.IdentifierExpression {
			return goqu.I("aas.id")
		},
		RootJoinKeyAlias: func() string {
			return "aas"
		},
		RootJoinKeyColumn: func() string {
			return "id"
		},
		Correlatable: func(alias string) bool {
			switch alias {
			case "aas", "asset_information", "specific_asset_id", "aas_submodel_reference":
				return true
			default:
				return false
			}
		},
	}
}

func mergeJoinRules(ruleSets ...map[string]existsJoinRule) map[string]existsJoinRule {
	merged := make(map[string]existsJoinRule)
	for _, rules := range ruleSets {
		for alias, rule := range rules {
			merged[alias] = rule
		}
	}
	return merged
}

func submodelHierarchyJoinRules(submodelAlias string, submodelRule existsJoinRule) map[string]existsJoinRule {
	submodelRule.Alias = submodelAlias
	return map[string]existsJoinRule{
		submodelAlias: submodelRule,
		"semantic_id_reference": {
			Alias: "semantic_id_reference",
			Deps:  []string{submodelAlias},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("submodel_semantic_id_reference").As("semantic_id_reference"),
					goqu.On(goqu.I("semantic_id_reference.id").Eq(goqu.I(submodelAlias+".id"))),
				)
			},
		},
		"semantic_id_reference_key": {
			Alias: "semantic_id_reference_key",
			Deps:  []string{"semantic_id_reference"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("submodel_semantic_id_reference_key").As("semantic_id_reference_key"),
					goqu.On(goqu.I("semantic_id_reference_key.reference_id").Eq(goqu.I("semantic_id_reference.id"))),
				)
			},
		},
		"sm_supplemental_semantic_id_reference": {
			Alias: "sm_supplemental_semantic_id_reference",
			Deps:  []string{submodelAlias},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("submodel_supplemental_semantic_id_reference").As("sm_supplemental_semantic_id_reference"),
					goqu.On(goqu.I("sm_supplemental_semantic_id_reference.submodel_id").Eq(goqu.I(submodelAlias+".id"))),
				)
			},
		},
		"sm_supplemental_semantic_id_reference_key": {
			Alias: "sm_supplemental_semantic_id_reference_key",
			Deps:  []string{"sm_supplemental_semantic_id_reference"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("submodel_supplemental_semantic_id_reference_key").As("sm_supplemental_semantic_id_reference_key"),
					goqu.On(goqu.I("sm_supplemental_semantic_id_reference_key.reference_id").Eq(goqu.I("sm_supplemental_semantic_id_reference.id"))),
				)
			},
		},
		"submodel_element": {
			Alias: "submodel_element",
			Deps:  []string{submodelAlias},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("submodel_element"),
					goqu.On(goqu.I("submodel_element.submodel_id").Eq(goqu.I(submodelAlias+".id"))),
				)
			},
		},
		"property_element": {
			Alias: "property_element",
			Deps:  []string{"submodel_element"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("property_element"),
					goqu.On(goqu.I("property_element.id").Eq(goqu.I("submodel_element.id"))),
				)
			},
		},
		"multilanguage_property_value": {
			Alias: "multilanguage_property_value",
			Deps:  []string{"submodel_element"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("multilanguage_property_value"),
					goqu.On(goqu.I("multilanguage_property_value.submodel_element_id").Eq(goqu.I("submodel_element.id"))),
				)
			},
		},
		"sme_semantic_id_reference": {
			Alias: "sme_semantic_id_reference",
			Deps:  []string{"submodel_element"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("submodel_element_semantic_id_reference").As("sme_semantic_id_reference"),
					goqu.On(goqu.I("sme_semantic_id_reference.id").Eq(goqu.I("submodel_element.id"))),
				)
			},
		},
		"sme_semantic_id_reference_key": {
			Alias: "sme_semantic_id_reference_key",
			Deps:  []string{"sme_semantic_id_reference"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("submodel_element_semantic_id_reference_key").As("sme_semantic_id_reference_key"),
					goqu.On(goqu.I("sme_semantic_id_reference_key.reference_id").Eq(goqu.I("sme_semantic_id_reference.id"))),
				)
			},
		},
		"sme_supplemental_semantic_id_reference": {
			Alias: "sme_supplemental_semantic_id_reference",
			Deps:  []string{"submodel_element"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("submodel_element_supplemental_semantic_id_reference").As("sme_supplemental_semantic_id_reference"),
					goqu.On(goqu.I("sme_supplemental_semantic_id_reference.submodel_element_id").Eq(goqu.I("submodel_element.id"))),
				)
			},
		},
		"sme_supplemental_semantic_id_reference_key": {
			Alias: "sme_supplemental_semantic_id_reference_key",
			Deps:  []string{"sme_supplemental_semantic_id_reference"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.LeftJoin(
					goqu.T("submodel_element_supplemental_semantic_id_reference_key").As("sme_supplemental_semantic_id_reference_key"),
					goqu.On(goqu.I("sme_supplemental_semantic_id_reference_key.reference_id").Eq(goqu.I("sme_supplemental_semantic_id_reference.id"))),
				)
			},
		},
	}
}

func submodelHierarchyTableForAlias(alias string, submodelAlias string) (string, bool) {
	if alias == submodelAlias {
		return "submodel", true
	}
	switch alias {
	case "semantic_id_reference":
		return "submodel_semantic_id_reference", true
	case "semantic_id_reference_key":
		return "submodel_semantic_id_reference_key", true
	case "sm_supplemental_semantic_id_reference":
		return "submodel_supplemental_semantic_id_reference", true
	case "sm_supplemental_semantic_id_reference_key":
		return "submodel_supplemental_semantic_id_reference_key", true
	case "submodel_element":
		return "submodel_element", true
	case "property_element":
		return "property_element", true
	case "multilanguage_property_value":
		return "multilanguage_property_value", true
	case "sme_semantic_id_reference":
		return "submodel_element_semantic_id_reference", true
	case "sme_semantic_id_reference_key":
		return "submodel_element_semantic_id_reference_key", true
	case "sme_supplemental_semantic_id_reference":
		return "submodel_element_supplemental_semantic_id_reference", true
	case "sme_supplemental_semantic_id_reference_key":
		return "submodel_element_supplemental_semantic_id_reference_key", true
	default:
		return "", false
	}
}

func joinPlanConfigForSM() JoinPlanConfig {
	return JoinPlanConfig{
		PreferredBase: "s",
		BaseAliases:   []string{"semantic_id_reference", "sm_supplemental_semantic_id_reference", "submodel_element", "s"},
		Rules: map[string]existsJoinRule{
			"s": {
				Alias: "s",
				Deps:  nil,
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds
				},
			},
			"semantic_id_reference": {
				Alias: "semantic_id_reference",
				Deps:  []string{"s"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("submodel_semantic_id_reference").As("semantic_id_reference"),
						goqu.On(goqu.I("semantic_id_reference.id").Eq(goqu.I("s.id"))),
					)
				},
			},
			"semantic_id_reference_key": {
				Alias: "semantic_id_reference_key",
				Deps:  []string{"semantic_id_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("submodel_semantic_id_reference_key").As("semantic_id_reference_key"),
						goqu.On(goqu.I("semantic_id_reference_key.reference_id").Eq(goqu.I("semantic_id_reference.id"))),
					)
				},
			},
			"sm_supplemental_semantic_id_reference": {
				Alias: "sm_supplemental_semantic_id_reference",
				Deps:  []string{"s"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("submodel_supplemental_semantic_id_reference").As("sm_supplemental_semantic_id_reference"),
						goqu.On(goqu.I("sm_supplemental_semantic_id_reference.submodel_id").Eq(goqu.I("s.id"))),
					)
				},
			},
			"sm_supplemental_semantic_id_reference_key": {
				Alias: "sm_supplemental_semantic_id_reference_key",
				Deps:  []string{"sm_supplemental_semantic_id_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("submodel_supplemental_semantic_id_reference_key").As("sm_supplemental_semantic_id_reference_key"),
						goqu.On(goqu.I("sm_supplemental_semantic_id_reference_key.reference_id").Eq(goqu.I("sm_supplemental_semantic_id_reference.id"))),
					)
				},
			},
			"submodel_element": {
				Alias: "submodel_element",
				Deps:  []string{"s"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("submodel_element"),
						goqu.On(goqu.I("submodel_element.submodel_id").Eq(goqu.I("s.id"))),
					)
				},
			},
			"property_element": {
				Alias: "property_element",
				Deps:  []string{"submodel_element"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("property_element"),
						goqu.On(goqu.I("property_element.id").Eq(goqu.I("submodel_element.id"))),
					)
				},
			},
			"multilanguage_property_value": {
				Alias: "multilanguage_property_value",
				Deps:  []string{"submodel_element"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("multilanguage_property_value"),
						goqu.On(goqu.I("multilanguage_property_value.submodel_element_id").Eq(goqu.I("submodel_element.id"))),
					)
				},
			},
			"sme_semantic_id_reference": {
				Alias: "sme_semantic_id_reference",
				Deps:  []string{"submodel_element"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("submodel_element_semantic_id_reference").As("sme_semantic_id_reference"),
						goqu.On(goqu.I("sme_semantic_id_reference.id").Eq(goqu.I("submodel_element.id"))),
					)
				},
			},
			"sme_semantic_id_reference_key": {
				Alias: "sme_semantic_id_reference_key",
				Deps:  []string{"sme_semantic_id_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("submodel_element_semantic_id_reference_key").As("sme_semantic_id_reference_key"),
						goqu.On(goqu.I("sme_semantic_id_reference_key.reference_id").Eq(goqu.I("sme_semantic_id_reference.id"))),
					)
				},
			},
			"sme_supplemental_semantic_id_reference": {
				Alias: "sme_supplemental_semantic_id_reference",
				Deps:  []string{"submodel_element"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("submodel_element_supplemental_semantic_id_reference").As("sme_supplemental_semantic_id_reference"),
						goqu.On(goqu.I("sme_supplemental_semantic_id_reference.submodel_element_id").Eq(goqu.I("submodel_element.id"))),
					)
				},
			},
			"sme_supplemental_semantic_id_reference_key": {
				Alias: "sme_supplemental_semantic_id_reference_key",
				Deps:  []string{"sme_supplemental_semantic_id_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("submodel_element_supplemental_semantic_id_reference_key").As("sme_supplemental_semantic_id_reference_key"),
						goqu.On(goqu.I("sme_supplemental_semantic_id_reference_key.reference_id").Eq(goqu.I("sme_supplemental_semantic_id_reference.id"))),
					)
				},
			},
		},
		TableForAlias: func(alias string) (string, bool) {
			switch alias {
			case "s":
				return "submodel", true
			case "semantic_id_reference":
				return "submodel_semantic_id_reference", true
			case "semantic_id_reference_key":
				return "submodel_semantic_id_reference_key", true
			case "sm_supplemental_semantic_id_reference":
				return "submodel_supplemental_semantic_id_reference", true
			case "sm_supplemental_semantic_id_reference_key":
				return "submodel_supplemental_semantic_id_reference_key", true
			case "submodel_element":
				return "submodel_element", true
			case "property_element":
				return "property_element", true
			case "multilanguage_property_value":
				return "multilanguage_property_value", true
			case "sme_semantic_id_reference":
				return "submodel_element_semantic_id_reference", true
			case "sme_semantic_id_reference_key":
				return "submodel_element_semantic_id_reference_key", true
			case "sme_supplemental_semantic_id_reference":
				return "submodel_element_supplemental_semantic_id_reference", true
			case "sme_supplemental_semantic_id_reference_key":
				return "submodel_element_supplemental_semantic_id_reference_key", true
			default:
				return "", false
			}
		},
		GroupKeyForBase: func(base string) (exp.IdentifierExpression, error) {
			switch base {
			case "s":
				return goqu.I("s.id"), nil
			case "semantic_id_reference":
				return goqu.I("semantic_id_reference.id"), nil
			case "sm_supplemental_semantic_id_reference":
				return goqu.I("sm_supplemental_semantic_id_reference.submodel_id"), nil
			case "submodel_element":
				return goqu.I("submodel_element.submodel_id"), nil
			}
			return nil, fmt.Errorf("unsupported SM base alias %q", base)
		},
		RootJoinKey: func() exp.IdentifierExpression {
			return goqu.I("submodel.id")
		},
		RootJoinKeyAlias: func() string {
			return "submodel"
		},
		RootJoinKeyColumn: func() string {
			return "id"
		},
		Correlatable: func(alias string) bool {
			switch alias {
			case "s", "semantic_id_reference", "sm_supplemental_semantic_id_reference", "submodel_element":
				return true
			default:
				return false
			}
		},
	}
}

func joinPlanConfigForSMDesc() JoinPlanConfig {
	rules := existsJoinRulesForSMDesc()
	return JoinPlanConfig{
		PreferredBase: "submodel_descriptor",
		BaseAliases:   []string{"submodel_descriptor"},
		Rules:         rules,
		TableForAlias: existsTableForAlias,
		GroupKeyForBase: func(base string) (exp.IdentifierExpression, error) {
			if base == "submodel_descriptor" {
				return goqu.I("submodel_descriptor.descriptor_id"), nil
			}
			return nil, fmt.Errorf("unsupported SMDesc base alias %q", base)
		},
		RootJoinKey: func() exp.IdentifierExpression {
			return goqu.I("submodel_descriptor.descriptor_id")
		},
		RootJoinKeyAlias: func() string {
			return "submodel_descriptor"
		},
		RootJoinKeyColumn: func() string {
			return "descriptor_id"
		},
		Correlatable: func(alias string) bool {
			return alias == "submodel_descriptor"
		},
	}
}

func joinPlanConfigForSME() JoinPlanConfig {
	return JoinPlanConfig{
		PreferredBase: "submodel_element",
		BaseAliases:   []string{"submodel_element", "submodel", "property_element", "multilanguage_property_value", "semantic_id_reference", "semantic_id_reference_key", "sm_supplemental_semantic_id_reference", "sm_supplemental_semantic_id_reference_key", "sme_semantic_id_reference", "sme_semantic_id_reference_key", "sme_supplemental_semantic_id_reference", "sme_supplemental_semantic_id_reference_key"},
		Rules: map[string]existsJoinRule{
			"submodel_element": {
				Alias: "submodel_element",
				Deps:  nil,
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds
				},
			},
			"submodel": {
				Alias: "submodel",
				Deps:  []string{"submodel_element"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("submodel").As("submodel"),
						goqu.On(goqu.I("submodel.id").Eq(goqu.I("submodel_element.submodel_id"))),
					)
				},
			},
			"property_element": {
				Alias: "property_element",
				Deps:  []string{"submodel_element"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("property_element").As("property_element"),
						goqu.On(goqu.I("property_element.id").Eq(goqu.I("submodel_element.id"))),
					)
				},
			},
			"multilanguage_property_value": {
				Alias: "multilanguage_property_value",
				Deps:  []string{"submodel_element"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.LeftJoin(
						goqu.T("multilanguage_property_value").As("multilanguage_property_value"),
						goqu.On(goqu.I("multilanguage_property_value.submodel_element_id").Eq(goqu.I("submodel_element.id"))),
					)
				},
			},
			"semantic_id_reference": {
				Alias: "semantic_id_reference",
				Deps:  []string{"submodel"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("submodel_semantic_id_reference").As("semantic_id_reference"),
						goqu.On(goqu.I("semantic_id_reference.id").Eq(goqu.I("submodel.id"))),
					)
				},
			},
			"semantic_id_reference_key": {
				Alias: "semantic_id_reference_key",
				Deps:  []string{"semantic_id_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("submodel_semantic_id_reference_key").As("semantic_id_reference_key"),
						goqu.On(goqu.I("semantic_id_reference_key.reference_id").Eq(goqu.I("semantic_id_reference.id"))),
					)
				},
			},
			"sm_supplemental_semantic_id_reference": {
				Alias: "sm_supplemental_semantic_id_reference",
				Deps:  []string{"submodel"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("submodel_supplemental_semantic_id_reference").As("sm_supplemental_semantic_id_reference"),
						goqu.On(goqu.I("sm_supplemental_semantic_id_reference.submodel_id").Eq(goqu.I("submodel.id"))),
					)
				},
			},
			"sm_supplemental_semantic_id_reference_key": {
				Alias: "sm_supplemental_semantic_id_reference_key",
				Deps:  []string{"sm_supplemental_semantic_id_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("submodel_supplemental_semantic_id_reference_key").As("sm_supplemental_semantic_id_reference_key"),
						goqu.On(goqu.I("sm_supplemental_semantic_id_reference_key.reference_id").Eq(goqu.I("sm_supplemental_semantic_id_reference.id"))),
					)
				},
			},
			"sme_semantic_id_reference": {
				Alias: "sme_semantic_id_reference",
				Deps:  []string{"submodel_element"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("submodel_element_semantic_id_reference").As("sme_semantic_id_reference"),
						goqu.On(goqu.I("sme_semantic_id_reference.id").Eq(goqu.I("submodel_element.id"))),
					)
				},
			},
			"sme_semantic_id_reference_key": {
				Alias: "sme_semantic_id_reference_key",
				Deps:  []string{"sme_semantic_id_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("submodel_element_semantic_id_reference_key").As("sme_semantic_id_reference_key"),
						goqu.On(goqu.I("sme_semantic_id_reference_key.reference_id").Eq(goqu.I("sme_semantic_id_reference.id"))),
					)
				},
			},
			"sme_supplemental_semantic_id_reference": {
				Alias: "sme_supplemental_semantic_id_reference",
				Deps:  []string{"submodel_element"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("submodel_element_supplemental_semantic_id_reference").As("sme_supplemental_semantic_id_reference"),
						goqu.On(goqu.I("sme_supplemental_semantic_id_reference.submodel_element_id").Eq(goqu.I("submodel_element.id"))),
					)
				},
			},
			"sme_supplemental_semantic_id_reference_key": {
				Alias: "sme_supplemental_semantic_id_reference_key",
				Deps:  []string{"sme_supplemental_semantic_id_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("submodel_element_supplemental_semantic_id_reference_key").As("sme_supplemental_semantic_id_reference_key"),
						goqu.On(goqu.I("sme_supplemental_semantic_id_reference_key.reference_id").Eq(goqu.I("sme_supplemental_semantic_id_reference.id"))),
					)
				},
			},
		},
		TableForAlias: func(alias string) (string, bool) {
			switch alias {
			case "submodel_element":
				return "submodel_element", true
			case "submodel":
				return "submodel", true
			case "property_element":
				return "property_element", true
			case "multilanguage_property_value":
				return "multilanguage_property_value", true
			case "semantic_id_reference":
				return "submodel_semantic_id_reference", true
			case "semantic_id_reference_key":
				return "submodel_semantic_id_reference_key", true
			case "sm_supplemental_semantic_id_reference":
				return "submodel_supplemental_semantic_id_reference", true
			case "sm_supplemental_semantic_id_reference_key":
				return "submodel_supplemental_semantic_id_reference_key", true
			case "sme_semantic_id_reference":
				return "submodel_element_semantic_id_reference", true
			case "sme_semantic_id_reference_key":
				return "submodel_element_semantic_id_reference_key", true
			case "sme_supplemental_semantic_id_reference":
				return "submodel_element_supplemental_semantic_id_reference", true
			case "sme_supplemental_semantic_id_reference_key":
				return "submodel_element_supplemental_semantic_id_reference_key", true
			default:
				return "", false
			}
		},
		GroupKeyForBase: func(base string) (exp.IdentifierExpression, error) {
			if base == "submodel_element" {
				return goqu.I("submodel_element.submodel_id"), nil
			}
			return nil, fmt.Errorf("unsupported SME base alias %q", base)
		},
		RootJoinKey: func() exp.IdentifierExpression {
			return goqu.I("sme.submodel_id")
		},
		RootJoinKeyAlias: func() string {
			return "sme"
		},
		RootJoinKeyColumn: func() string {
			return "submodel_id"
		},
		Correlatable: func(alias string) bool {
			return alias == "submodel_element"
		},
	}
}

func joinPlanConfigForCD() JoinPlanConfig {
	return JoinPlanConfig{
		PreferredBase: "concept_description",
		BaseAliases:   []string{"concept_description"},
		Rules: map[string]existsJoinRule{
			"concept_description": {
				Alias: "concept_description",
				Deps:  nil,
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds
				},
			},
		},
		TableForAlias: func(alias string) (string, bool) {
			if alias == "concept_description" {
				return "concept_description", true
			}
			return "", false
		},
		GroupKeyForBase: func(base string) (exp.IdentifierExpression, error) {
			if base == "concept_description" {
				return goqu.I("concept_description.id"), nil
			}
			return nil, fmt.Errorf("unsupported CD base alias %q", base)
		},
		RootJoinKey: func() exp.IdentifierExpression {
			return goqu.I("concept_description.id")
		},
		RootJoinKeyAlias: func() string {
			return "concept_description"
		},
		RootJoinKeyColumn: func() string {
			return "id"
		},
		Correlatable: func(alias string) bool {
			return alias == "concept_description"
		},
	}
}

func joinPlanConfigForBD() JoinPlanConfig {
	return JoinPlanConfig{
		PreferredBase: "aas_identifier",
		BaseAliases:   []string{"aas_identifier"},
		Rules: map[string]existsJoinRule{
			"aas_identifier": {
				Alias: "aas_identifier",
				Deps:  nil,
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds
				},
			},
			"aas_descriptor": {
				Alias: "aas_descriptor",
				Deps:  []string{"aas_identifier"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("aas_descriptor"),
						goqu.On(goqu.I("aas_descriptor.id").Eq(goqu.I("aas_identifier.aasid"))),
					)
				},
			},
			"specific_asset_id": {
				Alias: "specific_asset_id",
				Deps:  []string{"aas_identifier"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("specific_asset_id"),
						goqu.On(goqu.I("specific_asset_id.aasref").Eq(goqu.I("aas_identifier.id"))),
					)
				},
			},
			"external_subject_reference": {
				Alias: "external_subject_reference",
				Deps:  []string{"specific_asset_id"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("specific_asset_id_external_subject_id_reference").As("external_subject_reference"),
						goqu.On(goqu.I("external_subject_reference.id").Eq(goqu.I("specific_asset_id.id"))),
					)
				},
			},
			"external_subject_reference_key": {
				Alias: "external_subject_reference_key",
				Deps:  []string{"external_subject_reference"},
				Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
					return ds.Join(
						goqu.T("specific_asset_id_external_subject_id_reference_key").As("external_subject_reference_key"),
						goqu.On(goqu.I("external_subject_reference_key.reference_id").Eq(goqu.I("external_subject_reference.id"))),
					)
				},
			},
		},
		TableForAlias: existsTableForAlias,
		GroupKeyForBase: func(base string) (exp.IdentifierExpression, error) {
			if base == "aas_identifier" {
				return goqu.I("aas_identifier.id"), nil
			}
			return nil, fmt.Errorf("unsupported BD base alias %q", base)
		},
		RootJoinKey: func() exp.IdentifierExpression {
			return goqu.I("aas_identifier.id")
		},
		RootJoinKeyAlias: func() string {
			return "aas_identifier"
		},
		RootJoinKeyColumn: func() string {
			return "id"
		},
		Correlatable: func(alias string) bool {
			return alias == "aas_identifier"
		},
	}
}

// ResolvedFieldPathCollector carries join configuration for inline EXISTS evaluation.
type ResolvedFieldPathCollector struct {
	joinConfig                   *JoinPlanConfig
	nonMatchJoinConfig           *JoinPlanConfig
	inlineAliases                map[string]struct{}
	fragmentBindingAliasRewrites map[string]string
	matchFragment                *FragmentStringPattern
	smeRowAlias                  string
	fieldValueDecorator          FieldValueDecorator
	authorizationPolicy          bool
	preserveUnknownConditions    bool
	root                         CollectorRoot
	// ownerRoot is the semantic resource owning the rows of a nested
	// collector without a root of its own, correlated by the non-MATCH key.
	ownerRoot CollectorRoot
}

// SemanticFieldAccess is the provider-neutral IR for one field read. It keeps
// the semantic model path together with its resolved SQL value and bindings.
// Security packages may decorate SQLValue with a condition-visible access view.
type SemanticFieldAccess struct {
	Field    ModelStringPattern
	SQLValue exp.Expression
	Resolved ResolvedFieldPath
}

// FieldValueDecoration is the observable SQL value for one semantic field.
// IncludeResolved is false for denied views so an unavailable related row does
// not turn into a truthy NOT(EXISTS(...)) oracle.
type FieldValueDecoration struct {
	SQLValue           exp.Expression
	AdditionalResolved []ResolvedFieldPath
	IncludeResolved    bool
	VisibilityWitness  exp.Expression
}

// FieldValueDecorator converts a semantic field read into its observable SQL
// value while preserving any access-view paths in the same correlation scope.
type FieldValueDecorator func(SemanticFieldAccess) (FieldValueDecoration, error)

// NewResolvedFieldPathCollectorWithConfig creates a collector with the provided join config.
func NewResolvedFieldPathCollectorWithConfig(config *JoinPlanConfig) *ResolvedFieldPathCollector {
	return &ResolvedFieldPathCollector{joinConfig: config}
}

// WithFieldValueDecorator returns an independent collector that decorates
// caller-controlled field reads. The original collector remains unchanged.
func (c *ResolvedFieldPathCollector) WithFieldValueDecorator(decorator FieldValueDecorator) *ResolvedFieldPathCollector {
	if c == nil {
		return nil
	}
	clone := *c
	clone.fieldValueDecorator = decorator
	return &clone
}

// WithPreferredBaseInline returns an independent collector that evaluates the
// semantic root row locally while leaving related-resource aliases correlated.
func (c *ResolvedFieldPathCollector) WithPreferredBaseInline() *ResolvedFieldPathCollector {
	if c == nil {
		return nil
	}
	clone := *c
	clone.inlineAliases = make(map[string]struct{}, len(c.inlineAliases)+1)
	for alias := range c.inlineAliases {
		clone.inlineAliases[alias] = struct{}{}
	}
	config := clone.effectiveJoinConfig()
	if base := strings.TrimSpace(config.PreferredBase); base != "" {
		clone.inlineAliases[base] = struct{}{}
	}
	return &clone
}

// WithoutFieldValueDecorator returns an independent collector for trusted
// policy expressions that must evaluate raw resource values.
func (c *ResolvedFieldPathCollector) WithoutFieldValueDecorator() *ResolvedFieldPathCollector {
	if c == nil {
		return nil
	}
	clone := *c
	clone.fieldValueDecorator = nil
	return &clone
}

// ForAuthorizationPolicy marks a collector for evaluating trusted policy
// conditions, where an indeterminate comparison must fail closed.
func (c *ResolvedFieldPathCollector) ForAuthorizationPolicy() *ResolvedFieldPathCollector {
	if c == nil || c.authorizationPolicy {
		return c
	}
	clone := *c
	clone.authorizationPolicy = true
	return &clone
}

func (c *ResolvedFieldPathCollector) forNegation() *ResolvedFieldPathCollector {
	if c == nil || !c.authorizationPolicy || c.preserveUnknownConditions {
		return c
	}
	clone := *c
	clone.preserveUnknownConditions = true
	return &clone
}

// AllowInlineAliases marks aliases that are already joined by the caller's
// dataset and may therefore be evaluated row-locally.
func (c *ResolvedFieldPathCollector) AllowInlineAliases(aliases ...string) {
	if c == nil {
		return
	}
	if c.inlineAliases == nil {
		c.inlineAliases = make(map[string]struct{}, len(aliases))
	}
	for _, alias := range aliases {
		alias = strings.TrimSpace(alias)
		if alias != "" {
			c.inlineAliases[alias] = struct{}{}
		}
	}
}

// WithoutInlineAliases returns an independent collector that preserves the
// correlation plan but evaluates every field through the legacy non-row-local
// path.
func (c *ResolvedFieldPathCollector) WithoutInlineAliases() *ResolvedFieldPathCollector {
	if c == nil {
		return nil
	}

	clone := *c
	clone.inlineAliases = nil
	clone.matchFragment = nil
	if clone.nonMatchJoinConfig != nil {
		cfg := *clone.nonMatchJoinConfig
		clone.joinConfig = &cfg
	}
	return &clone
}

// ForFragmentMatch returns a collector configured to correlate condition
// fields with the current row represented by fragment.
func (c *ResolvedFieldPathCollector) ForFragmentMatch(fragment FragmentStringPattern) *ResolvedFieldPathCollector {
	if c == nil {
		return nil
	}

	clone := *c
	clone.matchFragment = &fragment
	return &clone
}

// AuthorizationRoot returns the semantic resource evaluated by the collector
// and the alias of the caller's root row. For SubmodelElement collectors the
// alias always names a submodel_element row of the caller's dataset.
// Nested Submodel descriptor collectors report their owning AAS descriptor.
// ok is false for collectors that were not created for a semantic root.
func (c *ResolvedFieldPathCollector) AuthorizationRoot() (root CollectorRoot, rootKey exp.IdentifierExpression, rootAlias string, ok bool) {
	if c == nil {
		return "", nil, "", false
	}
	root, config := c.root, c.effectiveJoinConfig()
	if root == "" {
		root, config = c.ownerRoot, c.nonMatchConfig()
	}
	if root == "" || config.RootJoinKey == nil || config.RootJoinKeyAlias == nil {
		return "", nil, "", false
	}
	return root, config.RootJoinKey(), config.RootJoinKeyAlias(), true
}

// SetRootJoinKey configures the outer alias and column used to correlate
// generated EXISTS expressions with the caller's dataset.
func (c *ResolvedFieldPathCollector) SetRootJoinKey(alias string, column string) {
	if c == nil {
		return
	}
	if c.joinConfig == nil {
		cfg := defaultJoinPlanConfig()
		c.joinConfig = &cfg
	}
	setJoinPlanRootKey(c.joinConfig, alias, column)
}

// SetNonMatchRootJoinKey configures the outer alias and column used by
// non-MATCH EXISTS expressions without changing MATCH row correlation.
func (c *ResolvedFieldPathCollector) SetNonMatchRootJoinKey(alias string, column string) {
	if c == nil {
		return
	}
	if c.nonMatchJoinConfig == nil {
		cfg := c.effectiveJoinConfig()
		c.nonMatchJoinConfig = &cfg
	}
	setJoinPlanRootKey(c.nonMatchJoinConfig, alias, column)
}

func setJoinPlanRootKey(config *JoinPlanConfig, alias string, column string) {
	alias = strings.TrimSpace(alias)
	column = strings.TrimSpace(column)
	config.RootJoinKey = func() exp.IdentifierExpression {
		return goqu.I(alias + "." + column)
	}
	config.RootJoinKeyAlias = func() string {
		return alias
	}
	config.RootJoinKeyColumn = func() string {
		return column
	}
}

func (c *ResolvedFieldPathCollector) canEvaluateInline(resolved []ResolvedFieldPath) bool {
	if c == nil || len(c.inlineAliases) == 0 {
		return false
	}
	for _, path := range resolved {
		if strings.TrimSpace(path.Column) != "" {
			alias, ok := leadingAlias(path.Column)
			if !ok {
				return false
			}
			if _, ok := c.inlineAliases[alias]; !ok {
				return false
			}
		}
		for _, binding := range path.ArrayBindings {
			alias, ok := leadingAlias(binding.Alias)
			if !ok {
				return false
			}
			if _, ok := c.inlineAliases[alias]; !ok {
				return false
			}
		}
	}
	return true
}

func (c *ResolvedFieldPathCollector) rewriteFragmentBindings(bindings []ArrayIndexBinding) []ArrayIndexBinding {
	if c == nil || len(c.fragmentBindingAliasRewrites) == 0 || len(bindings) == 0 {
		return bindings
	}

	rewritten := make([]ArrayIndexBinding, len(bindings))
	copy(rewritten, bindings)
	for index := range rewritten {
		alias, column, found := strings.Cut(rewritten[index].Alias, ".")
		if !found {
			continue
		}
		if replacement, exists := c.fragmentBindingAliasRewrites[alias]; exists {
			rewritten[index].Alias = replacement + "." + column
		}
	}
	return rewritten
}

type smeMatchCorrelation int

const (
	smeMatchSameRow smeMatchCorrelation = iota
	smeMatchDescendant
	smeMatchContainingSubmodel
)

func (c *ResolvedFieldPathCollector) smeCorrelationForResolved(resolved []ResolvedFieldPath) smeMatchCorrelation {
	if c == nil || c.matchFragment == nil || c.smeRowAlias == "" {
		return smeMatchSameRow
	}

	fragmentPath, hasFragmentPath := smeIDShortPathFromField(string(*c.matchFragment))
	if !hasFragmentPath {
		return smeMatchSameRow
	}

	conditionPaths := resolvedSMEIDShortPaths(resolved)
	if len(conditionPaths) == 0 {
		if c.resolvedUsesSMERow(resolved) {
			return smeMatchSameRow
		}
		return smeMatchContainingSubmodel
	}

	correlation := smeMatchSameRow
	for _, conditionPath := range conditionPaths {
		switch compareSMEPathShapes(fragmentPath, conditionPath) {
		case smeMatchSameRow:
			continue
		case smeMatchDescendant:
			correlation = smeMatchDescendant
		default:
			return smeMatchContainingSubmodel
		}
	}
	return correlation
}

func (c *ResolvedFieldPathCollector) resolvedUsesSMERow(resolved []ResolvedFieldPath) bool {
	for _, path := range resolved {
		if path.rootContext == ctxSME {
			return true
		}
	}
	return false
}

func resolvedSMEIDShortPaths(resolved []ResolvedFieldPath) []string {
	paths := make([]string, 0, len(resolved))
	seen := make(map[string]struct{}, len(resolved))
	for _, path := range resolved {
		for _, binding := range path.ArrayBindings {
			if !strings.HasSuffix(binding.Alias, ".idshort_path") || binding.Index.stringValue == nil {
				continue
			}
			value := *binding.Index.stringValue
			if _, exists := seen[value]; exists {
				continue
			}
			seen[value] = struct{}{}
			paths = append(paths, value)
		}
	}
	return paths
}

func compareSMEPathShapes(fragmentPath string, conditionPath string) smeMatchCorrelation {
	fragmentTokens := builder.TokenizeField("$sme#" + fragmentPath)
	conditionTokens := builder.TokenizeField("$sme#" + conditionPath)
	if len(fragmentTokens) > len(conditionTokens) {
		return smeMatchContainingSubmodel
	}
	for index := range fragmentTokens {
		if !sameSMEPathTokenShape(fragmentTokens[index], conditionTokens[index]) {
			return smeMatchContainingSubmodel
		}
	}
	if len(fragmentTokens) == len(conditionTokens) {
		return smeMatchSameRow
	}
	return smeMatchDescendant
}

func sameSMEPathTokenShape(first builder.Token, second builder.Token) bool {
	if first.GetName() != second.GetName() {
		return false
	}
	_, firstIsArray := first.(builder.ArrayToken)
	_, secondIsArray := second.(builder.ArrayToken)
	return firstIsArray == secondIsArray
}

func (c *ResolvedFieldPathCollector) nonMatchConfig() JoinPlanConfig {
	if c != nil && c.nonMatchJoinConfig != nil {
		return *c.nonMatchJoinConfig
	}
	return c.effectiveJoinConfig()
}

func buildSMEDescendantCorrelation(innerAlias string, outerAlias string) exp.Expression {
	innerPath := goqu.I(innerAlias + ".idshort_path")
	outerPath := goqu.I(outerAlias + ".idshort_path")
	escapedOuterPath := goqu.L("REPLACE(REPLACE(REPLACE(?, '!', '!!'), '%', '!%'), '_', '!_')", outerPath)
	return goqu.And(
		goqu.I(innerAlias+".submodel_id").Eq(goqu.I(outerAlias+".submodel_id")),
		goqu.Or(
			goqu.L("? LIKE (? || '.%') ESCAPE '!'", innerPath, escapedOuterPath),
			goqu.L("? LIKE (? || '[%]%') ESCAPE '!'", innerPath, escapedOuterPath),
		),
	)
}

func buildInlineExistsExpression(resolved []ResolvedFieldPath, predicate exp.Expression, collector *ResolvedFieldPathCollector) (exp.Expression, error) {
	cfg := defaultJoinPlanConfig()
	correlationMode := smeMatchSameRow
	if collector != nil {
		cfg = collector.effectiveJoinConfig()
		correlationMode = collector.smeCorrelationForResolved(resolved)
		if correlationMode == smeMatchContainingSubmodel {
			cfg = collector.nonMatchConfig()
		}
	}
	plan, err := buildJoinPlanForResolvedWithConfig(resolved, cfg)
	if err != nil {
		return nil, err
	}
	ds, err := buildExistsJoinDataset(plan)
	if err != nil {
		return nil, err
	}

	groupKey, err := cfg.GroupKeyForBase(plan.BaseAlias)
	if err != nil {
		return nil, err
	}
	if cfg.RootJoinKey == nil {
		return nil, fmt.Errorf("missing root join key for EXISTS")
	}
	rootKey := cfg.RootJoinKey()
	rootAlias := ""
	if cfg.RootJoinKeyAlias != nil {
		rootAlias = strings.TrimSpace(cfg.RootJoinKeyAlias())
	}
	aliasCollision := false
	if rootAlias != "" {
		for _, a := range plan.ExpandedAliases {
			if a == rootAlias {
				aliasCollision = true
				break
			}
		}
	}

	whereExpr := andBindingsForResolvedFieldPaths(resolved, predicate)
	matchExists, err := renderInlineExistsExpression(
		ds,
		plan,
		groupKey,
		rootKey,
		whereExpr,
		correlationMode,
		collector,
		aliasCollision,
	)
	if err != nil {
		return nil, err
	}

	return matchExists, nil
}

// buildExistsJoinDataset selects 1 from the base table of plan and joins every
// expanded alias after its dependencies.
func buildExistsJoinDataset(plan existsJoinPlan) (*goqu.SelectDataset, error) {
	d := goqu.Dialect("postgres")
	ds := d.From(goqu.T(plan.BaseTable).As(plan.BaseAlias)).Select(goqu.L("1"))

	applied := map[string]struct{}{plan.BaseAlias: {}}
	visiting := map[string]struct{}{}

	var ensure func(alias string) error
	ensure = func(alias string) error {
		if alias == "" {
			return nil
		}
		if alias == plan.BaseAlias {
			return nil
		}
		if _, ok := applied[alias]; ok {
			return nil
		}
		if _, ok := visiting[alias]; ok {
			return fmt.Errorf("cyclic EXISTS join dependency for alias %q", alias)
		}
		rule, ok := plan.Rules[alias]
		if !ok {
			return fmt.Errorf("no EXISTS join rule registered for alias %q", alias)
		}
		visiting[alias] = struct{}{}
		for _, dep := range rule.Deps {
			if err := ensure(dep); err != nil {
				return err
			}
		}
		delete(visiting, alias)
		ds = rule.Apply(ds)
		applied[alias] = struct{}{}
		return nil
	}

	for _, alias := range plan.ExpandedAliases {
		if err := ensure(alias); err != nil {
			return nil, err
		}
	}

	return ds, nil
}

func visibilityWitnessForResolved(resolved []ResolvedFieldPath) exp.Expression {
	witnesses := make([]exp.Expression, 0, len(resolved))
	for _, path := range resolved {
		if path.visibilityWitness != nil {
			witnesses = append(witnesses, path.visibilityWitness)
		}
	}
	if len(witnesses) == 0 {
		return nil
	}
	return goqu.And(witnesses...)
}

func renderInlineExistsExpression(
	ds *goqu.SelectDataset,
	plan existsJoinPlan,
	groupKey exp.IdentifierExpression,
	rootKey exp.IdentifierExpression,
	whereExpr exp.Expression,
	correlationMode smeMatchCorrelation,
	collector *ResolvedFieldPathCollector,
	aliasCollision bool,
) (exp.Expression, error) {
	if aliasCollision {
		return renderDerivedInlineExistsExpression(ds, plan, groupKey, rootKey, whereExpr, correlationMode, collector), nil
	}
	correlation := exp.Expression(groupKey.Eq(rootKey))
	if correlationMode == smeMatchDescendant && collector != nil {
		correlation = buildSMEDescendantCorrelation(plan.BaseAlias, collector.smeRowAlias)
	}
	if whereExpr != nil {
		correlation = goqu.And(correlation, whereExpr)
	}
	return goqu.Exists(ds.Where(correlation)), nil
}

func renderDerivedInlineExistsExpression(
	ds *goqu.SelectDataset,
	plan existsJoinPlan,
	groupKey exp.IdentifierExpression,
	rootKey exp.IdentifierExpression,
	whereExpr exp.Expression,
	correlationMode smeMatchCorrelation,
	collector *ResolvedFieldPathCollector,
) exp.Expression {
	const groupKeyAlias = "authorization_group_key"
	derivedAlias := plan.BaseAlias + "__exists"
	projections := []interface{}{groupKey.As(groupKeyAlias)}
	correlation := exp.Expression(goqu.I(derivedAlias + "." + groupKeyAlias).Eq(rootKey))
	if correlationMode == smeMatchDescendant && collector != nil {
		const submodelIDAlias = "authorization_submodel_id"
		const pathAlias = "authorization_idshort_path"
		projections = append(
			projections,
			goqu.I(plan.BaseAlias+".submodel_id").As(submodelIDAlias),
			goqu.I(plan.BaseAlias+".idshort_path").As(pathAlias),
		)
		correlation = buildSMEDescendantCorrelationForColumns(
			derivedAlias+"."+submodelIDAlias,
			derivedAlias+"."+pathAlias,
			collector.smeRowAlias,
		)
	}
	inner := ds.Select(projections...)
	if whereExpr != nil {
		inner = inner.Where(whereExpr)
	}
	outer := goqu.Dialect("postgres").
		From(inner.As(derivedAlias)).
		Select(goqu.L("1")).
		Where(correlation)
	return goqu.Exists(outer)
}

func buildSMEDescendantCorrelationForColumns(
	innerSubmodelID string,
	innerPath string,
	outerAlias string,
) exp.Expression {
	pathColumn := goqu.I(innerPath)
	outerPath := goqu.I(outerAlias + ".idshort_path")
	escapedOuterPath := goqu.L("REPLACE(REPLACE(REPLACE(?, '!', '!!'), '%', '!%'), '_', '!_')", outerPath)
	return goqu.And(
		goqu.I(innerSubmodelID).Eq(goqu.I(outerAlias+".submodel_id")),
		goqu.Or(
			goqu.L("? LIKE (? || '.%') ESCAPE '!'", pathColumn, escapedOuterPath),
			goqu.L("? LIKE (? || '[%]%') ESCAPE '!'", pathColumn, escapedOuterPath),
		),
	)
}

func defaultJoinPlanConfig() JoinPlanConfig {
	return JoinPlanConfig{
		PreferredBase:   "aas_descriptor",
		BaseAliases:     []string{"specific_asset_id", "aas_descriptor_endpoint", "submodel_descriptor", "aas_descriptor"},
		Rules:           existsJoinRulesForAASDescriptors(),
		TableForAlias:   existsTableForAlias,
		GroupKeyForBase: descriptorIDForBaseAlias,
		RootJoinKey: func() exp.IdentifierExpression {
			return goqu.I("descriptor.id")
		},
		RootJoinKeyAlias: func() string {
			return "descriptor"
		},
		RootJoinKeyColumn: func() string {
			return "id"
		},
		Correlatable: func(alias string) bool {
			return existsCorrelationForAlias(alias) != nil
		},
	}
}

func (c *ResolvedFieldPathCollector) effectiveJoinConfig() JoinPlanConfig {
	if c == nil || c.joinConfig == nil {
		return defaultJoinPlanConfig()
	}
	cfg := *c.joinConfig
	if cfg.Rules == nil {
		cfg.Rules = existsJoinRulesForAASDescriptors()
	}
	if cfg.TableForAlias == nil {
		cfg.TableForAlias = existsTableForAlias
	}
	if cfg.GroupKeyForBase == nil {
		cfg.GroupKeyForBase = descriptorIDForBaseAlias
	}
	if cfg.RootJoinKey == nil {
		cfg.RootJoinKey = func() exp.IdentifierExpression {
			return goqu.I("descriptor.id")
		}
	}
	if cfg.RootJoinKeyAlias == nil {
		cfg.RootJoinKeyAlias = func() string {
			return "descriptor"
		}
	}
	if cfg.RootJoinKeyColumn == nil {
		cfg.RootJoinKeyColumn = func() string {
			return "id"
		}
	}
	if cfg.BaseAliases == nil {
		cfg.BaseAliases = []string{"specific_asset_id", "aas_descriptor_endpoint", "submodel_descriptor", "aas_descriptor"}
	}
	if strings.TrimSpace(cfg.PreferredBase) == "" {
		cfg.PreferredBase = "aas_descriptor"
	}
	if cfg.Correlatable == nil {
		cfg.Correlatable = func(alias string) bool {
			return existsCorrelationForAlias(alias) != nil
		}
	}
	return cfg
}

func descriptorIDForBaseAlias(base string) (exp.IdentifierExpression, error) {
	switch base {
	case "aas_descriptor":
		return goqu.I("aas_descriptor.descriptor_id"), nil
	case "specific_asset_id":
		return goqu.I("specific_asset_id.descriptor_id"), nil
	case "aas_descriptor_endpoint":
		return goqu.I("aas_descriptor_endpoint.descriptor_id"), nil
	case "submodel_descriptor":
		return goqu.I("submodel_descriptor.aas_descriptor_id"), nil
	default:
		return nil, fmt.Errorf("unsupported base alias for descriptor id selection: %q", base)
	}
}

func toSQLResolvedFieldOrValue(
	operand *Value,
	position string,
	collector *ResolvedFieldPathCollector,
) (interface{}, []ResolvedFieldPath, error) {
	if operand == nil {
		return nil, nil, fmt.Errorf("GRAMMAR-SQLOPERAND-NIL: %s operand is nil", position)
	}
	if operand.Attribute != nil {
		return nil, nil, fmt.Errorf("GRAMMAR-SQLOPERAND-ATTRIBUTE: attribute operands are not supported in SQL evaluation")
	}
	switch {
	case operand.StrCast != nil && isTemporalOperand(*operand.StrCast):
		return temporalStringCastToSQL(operand.StrCast, position, collector)
	case operand.StrCast != nil:
		return castResolvedOperandToSQL(operand.StrCast, position, "text", collector)
	case operand.NumCast != nil:
		return castResolvedOperandToSQL(operand.NumCast, position, "double precision", collector)
	case operand.BoolCast != nil:
		return castResolvedOperandToSQL(operand.BoolCast, position, "boolean", collector)
	case operand.TimeCast != nil:
		return castResolvedOperandToSQL(operand.TimeCast, position, "time", collector)
	case operand.DateTimeCast != nil:
		return castResolvedOperandToSQL(operand.DateTimeCast, position, "timestamptz", collector)
	case operand.HexCast != nil && isTemporalOperand(*operand.HexCast):
		return temporalHexCastToSQL(operand.HexCast, position, collector)
	case operand.HexCast != nil:
		return castResolvedOperandToSQL(operand.HexCast, position, "hex", collector)
	case operand.Year != nil:
		return datePartResolvedOperandToSQL(operand.Year, position, "YEAR", collector)
	case operand.Month != nil:
		return datePartResolvedOperandToSQL(operand.Month, position, "MONTH", collector)
	case operand.DayOfMonth != nil:
		return datePartResolvedOperandToSQL(operand.DayOfMonth, position, "DAY", collector)
	case operand.DayOfWeek != nil:
		return datePartResolvedOperandToSQL(operand.DayOfWeek, position, "DOW", collector)
	case operand.Field != nil:
		return fieldOperandToSQL(*operand, collector)
	case operand.DateTimeVal != nil:
		return dateTimeLiteralSQLValue(time.Time(*operand.DateTimeVal)), nil, nil
	case operand.HexVal != nil:
		return goqu.V(hexLiteralText(*operand.HexVal)), nil, nil
	case operand.TimeVal != nil:
		t, ok := parseTimeLiteral(string(*operand.TimeVal))
		if !ok {
			return nil, nil, fmt.Errorf("GRAMMAR-SQLOPERAND-TIMEVAL: invalid $timeVal %q", string(*operand.TimeVal))
		}
		return goqu.L("?::timestamptz", normalizeTime(t)), nil, nil
	default:
		return goqu.V(normalizeLiteralForSQL(operand.GetValue())), nil, nil
	}
}

func decoratedFieldToSQL(f ModelStringPattern, collector *ResolvedFieldPathCollector) (interface{}, []ResolvedFieldPath, error) {
	resolved, err := ResolveScalarFieldToSQL(&f)
	if err != nil {
		return nil, nil, err
	}
	var sqlValue exp.Expression = columnToExpression(resolved.Column)
	resolvedPaths := []ResolvedFieldPath{resolved}
	if collector != nil && collector.fieldValueDecorator != nil {
		decoration, decorateErr := collector.fieldValueDecorator(SemanticFieldAccess{
			Field:    f,
			SQLValue: sqlValue,
			Resolved: resolved,
		})
		if decorateErr != nil {
			return nil, nil, decorateErr
		}
		sqlValue = decoration.SQLValue
		if decoration.IncludeResolved {
			resolvedPaths = []ResolvedFieldPath{resolved}
			resolvedPaths[0].visibilityWitness = decoration.VisibilityWitness
		} else {
			resolvedPaths = nil
		}
		resolvedPaths = append(resolvedPaths, decoration.AdditionalResolved...)
	}
	return sqlValue, resolvedPaths, nil
}

func castResolvedOperandToSQL(inner *Value, position, targetType string, collector *ResolvedFieldPathCollector) (interface{}, []ResolvedFieldPath, error) {
	switch {
	case targetType == "time" && isDateTimeOperand(*inner):
		return timeOfDateTimeOperandToSQL(inner, position, collector)
	case targetType == "timestamptz" && isTimestampField(*inner):
		return decoratedFieldToSQL(*inner.Field, collector)
	}
	sqlValue, resolved, err := castInputToSQL(inner, position, collector)
	if err != nil {
		return nil, nil, err
	}
	switch {
	case targetType == "text" && isComputedNumber(*inner):
		return canonicalDoubleSQLText(sqlValue), resolved, nil
	case targetType == "double precision":
		return numberCastSQLValue(*inner, sqlValue), resolved, nil
	case targetType == "boolean":
		return booleanCastSQLValue(*inner, sqlValue), resolved, nil
	}
	return safeCastSQLValue(sqlValue, targetType), resolved, nil
}

// numberCastSQLValue casts the SQL value of an operand to xs:double as resolveNumCast does: a
// number keeps its value, a Boolean is 1 or 0, and text is read as an xs:double lexical form.
// Literals arrive as their bound xs:string text, see castInputToSQL.
func numberCastSQLValue(inner Value, sqlValue interface{}) exp.Expression {
	switch {
	case isNumericalOperand(inner):
		return goqu.L("(?)::double precision", sqlValue)
	case isBoolOperand(inner):
		return goqu.L("(?)::boolean::integer::double precision", sqlValue)
	default:
		return xsdDoubleSQLValue(sqlValue)
	}
}

// booleanCastSQLValue casts the SQL value of an operand to xs:boolean as boolOperandValue does.
// Literals arrive as their bound xs:string text, see castInputToSQL.
func booleanCastSQLValue(inner Value, sqlValue interface{}) exp.Expression {
	switch {
	case isNumericalOperand(inner):
		return numberToBooleanSQLValue(sqlValue)
	case isBoolOperand(inner):
		return goqu.L("(?)::boolean", sqlValue)
	default:
		return xsdBooleanSQLValue(sqlValue)
	}
}

// fieldOperandToSQL renders a field as text. A TIMESTAMPTZ field reads as its xs:dateTime
// text in UTC, so string comparisons and operators neither fail nor depend on the session
// TimeZone; a date-time cast of such a field compares the column itself, see castResolvedOperandToSQL.
func fieldOperandToSQL(operand Value, collector *ResolvedFieldPathCollector) (interface{}, []ResolvedFieldPath, error) {
	sqlValue, resolved, err := decoratedFieldToSQL(*operand.Field, collector)
	if err != nil || !isTimestampField(operand) {
		return sqlValue, resolved, err
	}
	return timestampFieldText(sqlValue), resolved, nil
}

// castInputToSQL renders the operand of a cast, whose input is text. A number or Boolean
// literal is bound as its xs:string form, which every driver encodes as text and which keeps
// a negative number from binding tighter than the cast.
func castInputToSQL(inner *Value, position string, collector *ResolvedFieldPathCollector) (interface{}, []ResolvedFieldPath, error) {
	switch {
	case inner.NumVal != nil:
		return goqu.L("?::text", canonicalDoubleString(*inner.NumVal)), nil, nil
	case inner.HexVal != nil:
		return goqu.L("?::text", hexLiteralText(*inner.HexVal)), nil, nil
	case inner.Boolean != nil:
		return goqu.L("?::text", strconv.FormatBool(*inner.Boolean)), nil, nil
	default:
		return toSQLResolvedFieldOrValue(inner, position, collector)
	}
}

// isComputedNumber reports whether an operand is a number that SQL computes, a $numCast or a
// date part, as opposed to a number literal.
func isComputedNumber(v Value) bool {
	return isNumericalOperand(v) && v.NumVal == nil
}

// hexLiteralText returns the canonical text of a $hexVal, which the grammar validates.
func hexLiteralText(literal HexLiteralPattern) string {
	if canonical, ok := normalizeHexString(string(literal)); ok {
		return canonical
	}
	return string(literal)
}

// timeOfDateTimeOperandToSQL casts an xs:dateTime operand to xs:time, keeping its local clock time and timezone.
func timeOfDateTimeOperandToSQL(inner *Value, position string, collector *ResolvedFieldPathCollector) (interface{}, []ResolvedFieldPath, error) {
	if inner.DateTimeVal != nil {
		return goqu.L("?::timestamptz", normalizeTime(timeOfDateTime(time.Time(*inner.DateTimeVal)))), nil, nil
	}
	timeText, resolved, err := timeOperandTextToSQL(inner, position, collector)
	if err != nil {
		return nil, nil, err
	}
	return timeInstantSQLValue(timeText), resolved, nil
}

// timeOperandTextToSQL returns validated xs:time text of the operand of a $timeCast.
func timeOperandTextToSQL(inner *Value, position string, collector *ResolvedFieldPathCollector) (exp.Expression, []ResolvedFieldPath, error) {
	switch {
	case inner.DateTimeVal != nil:
		return goqu.L("?::text", canonicalTimeString(timeOfDateTime(time.Time(*inner.DateTimeVal)))), nil, nil
	case isDateTimeOperand(*inner):
		dateTimeText, resolved, err := dateTimeOperandTextToSQL(inner, position, collector)
		if err != nil {
			return nil, nil, err
		}
		return timeTextOfDateTimeSQLValue(dateTimeText), resolved, nil
	}
	sqlValue, resolved, err := castInputToSQL(inner, position, collector)
	if err != nil {
		return nil, nil, err
	}
	return xsdTimeSQLText(sqlValue), resolved, nil
}

// datePartResolvedOperandToSQL extracts a calendar part in the operand's own timezone, as XSD defines it.
func datePartResolvedOperandToSQL(inner *Value, position, part string, collector *ResolvedFieldPathCollector) (interface{}, []ResolvedFieldPath, error) {
	if inner.DateTimeVal != nil {
		value, _ := extractDatePart(time.Time(*inner.DateTimeVal), part)
		return goqu.L("?::numeric", value), nil, nil
	}
	dateTimeText, resolved, err := dateTimeOperandTextToSQL(inner, position, collector)
	if err != nil {
		return nil, nil, err
	}
	return goqu.L("EXTRACT("+part+" FROM ?)", localDateTimeSQLValue(dateTimeText)), resolved, nil
}

// dateTimeOperandTextToSQL returns validated xs:dateTime text of a $dateTimeCast or of an operand cast implicitly.
func dateTimeOperandTextToSQL(inner *Value, position string, collector *ResolvedFieldPathCollector) (exp.Expression, []ResolvedFieldPath, error) {
	if inner.DateTimeCast != nil {
		inner = inner.DateTimeCast
	}
	sqlValue, resolved, err := castInputToSQL(inner, position, collector)
	if err != nil {
		return nil, nil, err
	}
	return xsdDateTimeSQLText(sqlValue), resolved, nil
}

// temporalStringCastToSQL casts a date-time or time operand to xs:string the way XPath does.
func temporalStringCastToSQL(inner *Value, position string, collector *ResolvedFieldPathCollector) (interface{}, []ResolvedFieldPath, error) {
	switch {
	case inner.DateTimeVal != nil, inner.TimeVal != nil:
		text, ok := stringOperandValue(literalTemporalValue(*inner))
		if !ok {
			return goqu.L("NULL::text"), nil, nil
		}
		return goqu.L("?::text", text), nil, nil
	case inner.TimeCast != nil:
		timeText, resolved, err := timeOperandTextToSQL(inner.TimeCast, position, collector)
		if err != nil {
			return nil, nil, err
		}
		return canonicalTimeSQLText(timeText), resolved, nil
	}
	dateTimeText, resolved, err := dateTimeOperandTextToSQL(inner, position, collector)
	if err != nil {
		return nil, nil, err
	}
	return canonicalDateTimeSQLText(dateTimeText), resolved, nil
}

// temporalHexCastToSQL renders $hexCast of a date-time or time, a type error in XPath, as NULL.
// It still renders the operand so that its fields keep their joins and visibility decoration.
func temporalHexCastToSQL(inner *Value, position string, collector *ResolvedFieldPathCollector) (interface{}, []ResolvedFieldPath, error) {
	sqlValue, resolved, err := toSQLResolvedFieldOrValue(inner, position, collector)
	if err != nil {
		return nil, nil, err
	}
	return goqu.L("(NULL::text || (?)::text)", sqlValue), resolved, nil
}

// literalTemporalValue returns the value of a $dateTimeVal or $timeVal operand.
func literalTemporalValue(v Value) any {
	if v.DateTimeVal != nil {
		return *v.DateTimeVal
	}
	return *v.TimeVal
}

// isTemporalOperand reports whether a value is a date-time or time literal or cast.
func isTemporalOperand(v Value) bool {
	return v.DateTimeVal != nil || v.DateTimeCast != nil || v.TimeVal != nil || v.TimeCast != nil
}

func anyResolvedHasBindings(resolved []ResolvedFieldPath) bool {
	for _, r := range resolved {
		if len(r.ArrayBindings) > 0 {
			return true
		}
	}
	return false
}

func resolvedSlicesEqual(a, b []ResolvedFieldPath) bool {
	if len(a) != len(b) {
		return false
	}
	for index := range a {
		if a[index].Column != b[index].Column || !reflect.DeepEqual(a[index].ArrayBindings, b[index].ArrayBindings) {
			return false
		}
	}
	return true
}

func resolvedNeedsCTE(resolved []ResolvedFieldPath) bool {
	if anyResolvedHasBindings(resolved) {
		return true
	}
	for _, r := range resolved {
		if strings.TrimSpace(r.Column) == "" {
			continue
		}
		alias, ok := leadingAlias(r.Column)
		if !ok {
			continue
		}
		if alias != "aas_descriptor" {
			return true
		}
	}
	return false
}

func collectResolvedFieldPaths(a, b []ResolvedFieldPath) []ResolvedFieldPath {
	out := make([]ResolvedFieldPath, 0, len(a)+len(b))
	out = append(out, a...)
	out = append(out, b...)
	return out
}

func leadingAlias(expr string) (string, bool) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return "", false
	}
	idx := strings.Index(expr, ".")
	if idx <= 0 {
		return "", false
	}
	return expr[:idx], true
}

func resolveRequiredAliasToken(token string, config JoinPlanConfig) (string, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
		return "", false
	}

	if _, exists := config.Rules[token]; exists {
		return token, true
	}

	if config.TableForAlias != nil {
		for alias := range config.Rules {
			table, ok := config.TableForAlias(alias)
			if ok && table == token {
				return alias, true
			}
		}
	}

	return "", false
}

func requiredAliasesFromResolvedWithConfig(resolved []ResolvedFieldPath, config JoinPlanConfig) (map[string]struct{}, error) {
	req := map[string]struct{}{}
	for _, r := range resolved {
		if strings.TrimSpace(r.Column) != "" {
			a, ok := leadingAlias(r.Column)
			if ok {
				if resolvedAlias, found := resolveRequiredAliasToken(a, config); found {
					req[resolvedAlias] = struct{}{}
					continue
				}
			}
			found := false
			for alias := range config.Rules {
				if strings.Contains(r.Column, alias+".") {
					req[alias] = struct{}{}
					found = true
					continue
				}
				if config.TableForAlias != nil {
					if table, ok := config.TableForAlias(alias); ok && strings.Contains(r.Column, table+".") {
						req[alias] = struct{}{}
						found = true
					}
				}
			}
			if !found {
				return nil, fmt.Errorf("cannot extract alias from column %q", r.Column)
			}
		}
		for _, b := range r.ArrayBindings {
			a, ok := leadingAlias(b.Alias)
			if !ok {
				return nil, fmt.Errorf("cannot extract alias from binding alias %q", b.Alias)
			}
			req[a] = struct{}{}
		}
	}
	return req, nil
}

func expandAliasesWithDeps(aliases map[string]struct{}, rules map[string]existsJoinRule) map[string]struct{} {
	out := map[string]struct{}{}
	var visit func(a string)
	visit = func(a string) {
		if a == "" {
			return
		}
		if _, ok := out[a]; ok {
			return
		}
		out[a] = struct{}{}
		r, ok := rules[a]
		if !ok {
			return
		}
		for _, dep := range r.Deps {
			visit(dep)
		}
	}
	for a := range aliases {
		visit(a)
	}
	return out
}

func buildJoinPlanForResolvedWithConfig(resolved []ResolvedFieldPath, config JoinPlanConfig) (existsJoinPlan, error) {
	required, err := requiredAliasesFromResolvedWithConfig(resolved, config)
	if err != nil {
		return existsJoinPlan{}, err
	}

	expanded := expandAliasesWithDeps(required, config.Rules)

	// Choose a base alias that can be correlated to the outer root key.
	// Important: required aliases might be leaf tables (e.g. reference_key), and we
	// still need to include their dependency chain to reach a correlatable base.
	base := ""
	if config.PreferredBase != "" {
		if _, ok := required[config.PreferredBase]; ok && aliasCanCoverRequired(config.PreferredBase, required, config.Rules) {
			base = config.PreferredBase
		}
	}
	if base == "" {
		for _, cand := range config.BaseAliases {
			if _, ok := expanded[cand]; ok && isCorrelatableAlias(cand, config) && aliasCanCoverRequired(cand, required, config.Rules) {
				base = cand
				break
			}
		}
	}
	if base == "" && config.Correlatable != nil {
		for a := range expanded {
			if config.Correlatable(a) && aliasCanCoverRequired(a, required, config.Rules) {
				base = a
				break
			}
		}
	}
	if base == "" {
		for a := range expanded {
			base = a
			break
		}
	}
	if base == "" {
		return existsJoinPlan{}, fmt.Errorf("cannot build join plan: no correlatable base alias found")
	}
	baseTable, ok := config.TableForAlias(base)
	if !ok {
		return existsJoinPlan{}, fmt.Errorf("cannot build join plan: no table mapping for alias %q", base)
	}

	expandedAliases := expandedAliasesForBase(expanded, base, config.Rules)

	return existsJoinPlan{
		BaseAlias:       base,
		BaseTable:       baseTable,
		RequiredAliases: required,
		ExpandedAliases: expandedAliases,
		Rules:           config.Rules,
	}, nil
}

func isCorrelatableAlias(alias string, config JoinPlanConfig) bool {
	return config.Correlatable == nil || config.Correlatable(alias)
}

func expandedAliasesForBase(expanded map[string]struct{}, base string, rules map[string]existsJoinRule) []string {
	aliases := make([]string, 0, len(expanded))
	for alias := range expanded {
		if aliasDependencyChainContains(alias, base, rules, map[string]struct{}{}) {
			aliases = append(aliases, alias)
		}
	}
	if len(aliases) == 0 {
		for alias := range expanded {
			aliases = append(aliases, alias)
		}
	}
	sort.Strings(aliases)
	return aliases
}

func aliasCanCoverRequired(candidate string, required map[string]struct{}, rules map[string]existsJoinRule) bool {
	for alias := range required {
		if !aliasDependencyChainContains(alias, candidate, rules, map[string]struct{}{}) {
			return false
		}
	}
	return true
}

func aliasDependencyChainContains(alias string, candidate string, rules map[string]existsJoinRule, visiting map[string]struct{}) bool {
	if alias == candidate {
		return true
	}
	if _, ok := visiting[alias]; ok {
		return false
	}
	visiting[alias] = struct{}{}
	defer delete(visiting, alias)

	rule, ok := rules[alias]
	if !ok {
		return false
	}
	for _, dep := range rule.Deps {
		if aliasDependencyChainContains(dep, candidate, rules, visiting) {
			return true
		}
	}
	return false
}

func andBindingsForResolvedFieldPaths(resolved []ResolvedFieldPath, predicate exp.Expression) exp.Expression {
	where := make([]exp.Expression, 0, 1)
	if predicate != nil {
		where = append(where, predicate)
	}
	for _, r := range resolved {
		for _, b := range r.ArrayBindings {
			if b.Index.intValue != nil {
				where = append(where, goqu.I(b.Alias).Eq(*b.Index.intValue))
			}
			if b.Index.stringValue != nil {
				if strings.HasSuffix(b.Alias, ".idshort_path") && strings.Contains(*b.Index.stringValue, "[]") {
					where = append(where, goqu.L("? ~ ?", goqu.I(b.Alias), smeIDShortPathRegex(*b.Index.stringValue)))
					continue
				}
				where = append(where, goqu.I(b.Alias).Eq(*b.Index.stringValue))
			}
		}
	}
	if len(where) == 0 {
		return goqu.L("1=1")
	}
	return goqu.And(where...)
}

func smeIDShortPathRegex(path string) string {
	escapedPath := regexp.QuoteMeta(path)
	escapedWildcard := regexp.QuoteMeta("[]")
	return "^" + strings.ReplaceAll(escapedPath, escapedWildcard, `\[[0-9]+\]`) + "$"
}

// literalLikePattern escapes the LIKE wildcards and the escape character of a SQL operand
// for ESCAPE '!', so the operand matches only its own text.
func literalLikePattern(operand interface{}) exp.Expression {
	return goqu.L("replace(replace(replace((?)::text, '!', '!!'), '%', '!%'), '_', '!_')", operand)
}

// wrapBindingsAsResolvedPath wraps bare array bindings into a minimal ResolvedFieldPath
// with an empty column. This is useful for fragment-only resolutions that produce only
// array index constraints without resolving a concrete SQL column.
func wrapBindingsAsResolvedPath(bindings []ArrayIndexBinding) ResolvedFieldPath {
	return ResolvedFieldPath{
		Column:        "", // Empty: this is bindings-only
		ArrayBindings: bindings,
	}
}

func existsTableForAlias(alias string) (string, bool) {
	switch alias {
	case "aas_descriptor":
		return "aas_descriptor", true
	case "aas_identifier":
		return "aas_identifier", true
	case "specific_asset_id":
		return "specific_asset_id", true
	case "external_subject_reference":
		return "specific_asset_id_external_subject_id_reference", true
	case "external_subject_reference_key":
		return "specific_asset_id_external_subject_id_reference_key", true
	case "aas_descriptor_endpoint":
		return "aas_descriptor_endpoint", true
	case "submodel_descriptor":
		return "submodel_descriptor", true
	case "submodel_descriptor_endpoint":
		return "aas_descriptor_endpoint", true
	case "aasdesc_submodel_descriptor_semantic_id_reference":
		return "submodel_descriptor_semantic_id_reference", true
	case "aasdesc_submodel_descriptor_semantic_id_reference_key":
		return "submodel_descriptor_semantic_id_reference_key", true
	case "aasdesc_submodel_descriptor_supplemental_semantic_id_reference":
		return "submodel_descriptor_supplemental_semantic_id_reference", true
	case "aasdesc_submodel_descriptor_supplemental_semantic_id_reference_key":
		return "submodel_descriptor_supplemental_semantic_id_reference_key", true
	default:
		return "", false
	}
}

func existsCorrelationForAlias(base string) exp.Expression {
	switch base {
	case "aas_descriptor":
		return goqu.I("aas_descriptor.descriptor_id").Eq(goqu.I("descriptor.id"))
	case "specific_asset_id":
		return goqu.I("specific_asset_id.descriptor_id").Eq(goqu.I("descriptor.id"))
	case "aas_descriptor_endpoint":
		return goqu.I("aas_descriptor_endpoint.descriptor_id").Eq(goqu.I("descriptor.id"))
	case "submodel_descriptor":
		// submodel_descriptor.aas_descriptor_id points to the AAS descriptor (descriptor.id)
		return goqu.I("submodel_descriptor.aas_descriptor_id").Eq(goqu.I("descriptor.id"))
	default:
		return nil
	}
}

func existsJoinRulesForAASDescriptors() map[string]existsJoinRule {
	return map[string]existsJoinRule{
		"specific_asset_id": {
			Alias: "specific_asset_id",
			Deps:  []string{"aas_descriptor"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("specific_asset_id").As("specific_asset_id"),
					goqu.On(goqu.I("specific_asset_id.descriptor_id").Eq(goqu.I("aas_descriptor.descriptor_id"))),
				)
			},
		},
		"aas_descriptor_endpoint": {
			Alias: "aas_descriptor_endpoint",
			Deps:  []string{"aas_descriptor"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("aas_descriptor_endpoint").As("aas_descriptor_endpoint"),
					goqu.On(goqu.I("aas_descriptor_endpoint.descriptor_id").Eq(goqu.I("aas_descriptor.descriptor_id"))),
				)
			},
		},
		"submodel_descriptor": {
			Alias: "submodel_descriptor",
			Deps:  []string{"aas_descriptor"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("submodel_descriptor").As("submodel_descriptor"),
					goqu.On(goqu.I("submodel_descriptor.aas_descriptor_id").Eq(goqu.I("aas_descriptor.descriptor_id"))),
				)
			},
		},
		"external_subject_reference": {
			Alias: "external_subject_reference",
			Deps:  []string{"specific_asset_id"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("specific_asset_id_external_subject_id_reference").As("external_subject_reference"),
					goqu.On(goqu.I("external_subject_reference.id").Eq(goqu.I("specific_asset_id.id"))),
				)
			},
		},
		"external_subject_reference_key": {
			Alias: "external_subject_reference_key",
			Deps:  []string{"external_subject_reference"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("specific_asset_id_external_subject_id_reference_key").As("external_subject_reference_key"),
					goqu.On(goqu.I("external_subject_reference_key.reference_id").Eq(goqu.I("external_subject_reference.id"))),
				)
			},
		},
		"submodel_descriptor_endpoint": {
			Alias: "submodel_descriptor_endpoint",
			Deps:  []string{"submodel_descriptor"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("aas_descriptor_endpoint").As("submodel_descriptor_endpoint"),
					goqu.On(goqu.I("submodel_descriptor_endpoint.descriptor_id").Eq(goqu.I("submodel_descriptor.descriptor_id"))),
				)
			},
		},
		"aasdesc_submodel_descriptor_semantic_id_reference": {
			Alias: "aasdesc_submodel_descriptor_semantic_id_reference",
			Deps:  []string{"submodel_descriptor"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("submodel_descriptor_semantic_id_reference").As("aasdesc_submodel_descriptor_semantic_id_reference"),
					goqu.On(goqu.I("aasdesc_submodel_descriptor_semantic_id_reference.id").Eq(goqu.I("submodel_descriptor.descriptor_id"))),
				)
			},
		},
		"aasdesc_submodel_descriptor_semantic_id_reference_key": {
			Alias: "aasdesc_submodel_descriptor_semantic_id_reference_key",
			Deps:  []string{"aasdesc_submodel_descriptor_semantic_id_reference"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("submodel_descriptor_semantic_id_reference_key").As("aasdesc_submodel_descriptor_semantic_id_reference_key"),
					goqu.On(goqu.I("aasdesc_submodel_descriptor_semantic_id_reference_key.reference_id").Eq(goqu.I("aasdesc_submodel_descriptor_semantic_id_reference.id"))),
				)
			},
		},
		"aasdesc_submodel_descriptor_supplemental_semantic_id_reference": {
			Alias: "aasdesc_submodel_descriptor_supplemental_semantic_id_reference",
			Deps:  []string{"submodel_descriptor"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("submodel_descriptor_supplemental_semantic_id_reference").As("aasdesc_submodel_descriptor_supplemental_semantic_id_reference"),
					goqu.On(goqu.I("aasdesc_submodel_descriptor_supplemental_semantic_id_reference.descriptor_id").Eq(goqu.I("submodel_descriptor.descriptor_id"))),
				)
			},
		},
		"aasdesc_submodel_descriptor_supplemental_semantic_id_reference_key": {
			Alias: "aasdesc_submodel_descriptor_supplemental_semantic_id_reference_key",
			Deps:  []string{"aasdesc_submodel_descriptor_supplemental_semantic_id_reference"},
			Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
				return ds.Join(
					goqu.T("submodel_descriptor_supplemental_semantic_id_reference_key").As("aasdesc_submodel_descriptor_supplemental_semantic_id_reference_key"),
					goqu.On(goqu.I("aasdesc_submodel_descriptor_supplemental_semantic_id_reference_key.reference_id").Eq(goqu.I("aasdesc_submodel_descriptor_supplemental_semantic_id_reference.id"))),
				)
			},
		},
	}
}

func existsJoinRulesForSMDesc() map[string]existsJoinRule {
	rules := existsJoinRulesForAASDescriptors()
	rules["submodel_descriptor"] = existsJoinRule{
		Alias: "submodel_descriptor",
		Deps:  nil,
		Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
			return ds
		},
	}
	rules["aas_descriptor"] = existsJoinRule{
		Alias: "aas_descriptor",
		Deps:  []string{"submodel_descriptor"},
		Apply: func(ds *goqu.SelectDataset) *goqu.SelectDataset {
			return ds.Join(
				goqu.T("aas_descriptor").As("aas_descriptor"),
				goqu.On(goqu.I("aas_descriptor.descriptor_id").Eq(goqu.I("submodel_descriptor.aas_descriptor_id"))),
			)
		},
	}
	return rules
}

func (le *LogicalExpression) evaluateFragmentToExpression(collector *ResolvedFieldPathCollector, fragment FragmentStringPattern) (exp.Expression, []ResolvedFieldPath, error) {
	// NOTE: Fragment expressions are intentionally kept simple.
	// A fragment resolves only to array index bindings (e.g. "specific_asset_id.position = 0").
	// We do not register fragments in the ResolvedFieldPathCollector anymore.
	bindings, err := ResolveFragmentFieldToSQL(&fragment)
	if err != nil {
		return nil, nil, err
	}

	// Fragments resolve only to array bindings. We translate these into a predicate
	// without injecting a literal TRUE into the SQL.
	fragmentExpr := andBindingsForResolvedFieldPaths([]ResolvedFieldPath{wrapBindingsAsResolvedPath(bindings)}, nil)

	// collector intentionally ignored for fragments
	_ = collector
	return fragmentExpr, nil, nil
}

type binaryOperationValidator func(leftOperand, rightOperand *Value) error

// binarySQLOperands holds both rendered operands of a binary operation and the operands they
// were rendered from, after implicit casts.
type binarySQLOperands struct {
	left, right           interface{}
	leftValue, rightValue *Value
}

type binaryExpressionBuilder func(operands binarySQLOperands, operation string) (exp.Expression, error)

// resolvedSQLPredicate is a rendered condition with the fields it reads.
// mayBeUnknown marks a condition that can evaluate to SQL NULL, such as a failed
// temporal cast or an indeterminate term; under authorization-policy negation it
// keeps that unknown result instead of collapsing it to false inside EXISTS.
type resolvedSQLPredicate struct {
	expression   exp.Expression
	fields       []ResolvedFieldPath
	mayBeUnknown bool
}

func (p resolvedSQLPredicate) apply(collector *ResolvedFieldPathCollector) (exp.Expression, []ResolvedFieldPath, error) {
	preserveUnknown := p.mayBeUnknown && collector != nil && collector.preserveUnknownConditions
	return applyCollectorToResolvedExpression(p.expression, p.fields, collector, true, preserveUnknown)
}

func handleBinaryOperationWithoutApply(
	leftOperand, rightOperand *Value,
	operation string,
	collector *ResolvedFieldPathCollector,
	fieldToFieldErr error,
	build binaryExpressionBuilder,
	validate binaryOperationValidator,
) (resolvedSQLPredicate, error) {
	if leftOperand == nil || rightOperand == nil {
		return resolvedSQLPredicate{}, fmt.Errorf("GRAMMAR-SQLBINARY-NILOPERAND: binary operation operands must not be nil")
	}

	leftOperand = cloneValueForSQL(leftOperand)
	rightOperand = cloneValueForSQL(rightOperand)
	normalizeSemanticShorthand(leftOperand)
	normalizeSemanticShorthand(rightOperand)

	if valueContainsField(*leftOperand) && valueContainsField(*rightOperand) {
		return resolvedSQLPredicate{}, fieldToFieldErr
	}
	if isComparisonOperation(operation) {
		castFieldToTypedOperand(leftOperand, rightOperand)
		castFieldToTypedOperand(rightOperand, leftOperand)
	}

	leftSQL, leftResolved, err := toSQLResolvedFieldOrValue(leftOperand, "left", collector)
	if err != nil {
		return resolvedSQLPredicate{}, err
	}
	rightSQL, rightResolved, err := toSQLResolvedFieldOrValue(rightOperand, "right", collector)
	if err != nil {
		return resolvedSQLPredicate{}, err
	}

	if validate != nil {
		if err := validate(leftOperand, rightOperand); err != nil {
			return resolvedSQLPredicate{}, err
		}
	}

	opExpr, err := build(binarySQLOperands{left: leftSQL, right: rightSQL, leftValue: leftOperand, rightValue: rightOperand}, operation)
	if err != nil {
		return resolvedSQLPredicate{}, err
	}

	return resolvedSQLPredicate{
		expression:   opExpr,
		fields:       collectResolvedFieldPaths(leftResolved, rightResolved),
		mayBeUnknown: containsFallibleCast(leftOperand) || containsFallibleCast(rightOperand) || operation == "$regex",
	}, nil
}

func handleBinaryOperationWithCollector(
	leftOperand, rightOperand *Value,
	operation string,
	collector *ResolvedFieldPathCollector,
	fieldToFieldErr error,
	build binaryExpressionBuilder,
	validate binaryOperationValidator,
) (exp.Expression, []ResolvedFieldPath, error) {
	predicate, err := handleBinaryOperationWithoutApply(leftOperand, rightOperand, operation, collector, fieldToFieldErr, build, validate)
	if err != nil {
		return nil, nil, err
	}
	return predicate.apply(collector)
}

func applyCollectorToResolvedExpression(
	expression exp.Expression,
	resolved []ResolvedFieldPath,
	collector *ResolvedFieldPathCollector,
	includeVisibility bool,
	preserveUnknown bool,
) (exp.Expression, []ResolvedFieldPath, error) {
	if len(resolved) == 0 {
		return expression, nil, nil
	}
	if includeVisibility {
		if witness := visibilityWitnessForResolved(resolved); witness != nil {
			expression = goqu.And(witness, expression)
		}
	}
	if collector != nil && collector.canEvaluateInline(resolved) {
		return andBindingsForResolvedFieldPaths(resolved, expression), resolved, nil
	}
	if collector != nil && resolvedNeedsCTE(resolved) {
		existsExpr, err := resolvedPredicateExists(resolved, expression, collector, preserveUnknown)
		if err != nil {
			return nil, nil, err
		}
		return existsExpr, resolved, nil
	}
	if collector != nil {
		return expression, resolved, nil
	}
	if anyResolvedHasBindings(resolved) {
		return andBindingsForResolvedFieldPaths(resolved, expression), resolved, nil
	}
	return expression, resolved, nil
}

// EXISTS otherwise turns an indeterminate cast on a candidate into a known
// false result that a negated authorization condition could turn into true.
func resolvedPredicateExists(
	resolved []ResolvedFieldPath,
	expression exp.Expression,
	collector *ResolvedFieldPathCollector,
	preserveUnknown bool,
) (exp.Expression, error) {
	match, err := buildInlineExistsExpression(resolved, expression, collector)
	if err != nil || !preserveUnknown {
		return match, err
	}
	unknown, err := buildInlineExistsExpression(resolved, goqu.L("(?) IS NULL", expression), collector)
	if err != nil {
		return nil, err
	}
	return threeValuedExists(match, unknown), nil
}

func evaluateStandaloneBoolCast(
	operand *Value,
	collector *ResolvedFieldPathCollector,
) (exp.Expression, []ResolvedFieldPath, error) {
	boolOperand := Value{BoolCast: operand}
	sqlValue, resolved, err := toSQLResolvedFieldOrValue(&boolOperand, "$boolCast", collector)
	if err != nil {
		return nil, nil, err
	}

	predicate := resolvedSQLPredicate{expression: goqu.L("?", sqlValue), fields: resolved, mayBeUnknown: containsFallibleCast(&boolOperand)}
	return predicate.apply(collector)
}

// EvaluateToExpression converts the logical expression tree into a goqu SQL expression.
//
// This method traverses the logical expression tree and constructs a corresponding SQL
// WHERE clause expression that can be used with the goqu query builder. It handles all
// supported comparison operations, logical operators (AND, OR, NOT), and nested expressions.
// When a collector is provided, comparisons that would otherwise require EXISTS joins are
// registered as flag predicates and replaced by references to the collector's aliases.
//
// The method supports special handling for AAS-specific fields, particularly semantic IDs,
// where additional constraints (like position = 0) may be added to the generated SQL.
//
// Supported operations:
//   - Comparison: $eq, $ne, $gt, $ge, $lt, $le
//   - Logical: $and (all true), $or (any true), $not (negation)
//   - Boolean: Direct boolean literal evaluation
//
// Returns:
//   - exp.Expression: A goqu expression that can be used in SQL WHERE clauses
//   - []ResolvedFieldPath: All resolved field paths discovered while evaluating the expression
//   - error: An error if the expression is invalid, has no valid operation, or if
//     evaluation of nested expressions fails
func (le *LogicalExpression) EvaluateToExpression(collector *ResolvedFieldPathCollector) (exp.Expression, []ResolvedFieldPath, error) {
	if le == nil {
		return nil, nil, fmt.Errorf("logical expression is nil")
	}
	if le.Indeterminate {
		return goqu.L("NULL::boolean"), nil, nil
	}
	// Handle comparison operations
	if len(le.Eq) > 0 {
		return le.evaluateComparison(le.Eq, "$eq", collector)
	}
	if len(le.Ne) > 0 {
		return le.evaluateComparison(le.Ne, "$ne", collector)
	}
	if len(le.Gt) > 0 {
		return le.evaluateComparison(le.Gt, "$gt", collector)
	}
	if len(le.Ge) > 0 {
		return le.evaluateComparison(le.Ge, "$ge", collector)
	}
	if len(le.Lt) > 0 {
		return le.evaluateComparison(le.Lt, "$lt", collector)
	}
	if len(le.Le) > 0 {
		return le.evaluateComparison(le.Le, "$le", collector)
	}

	// Handle string operations
	if len(le.Contains) > 0 {
		return le.evaluateStringOperationSQL(le.Contains, "$contains", collector)
	}
	if len(le.StartsWith) > 0 {
		return le.evaluateStringOperationSQL(le.StartsWith, "$starts-with", collector)
	}
	if len(le.EndsWith) > 0 {
		return le.evaluateStringOperationSQL(le.EndsWith, "$ends-with", collector)
	}
	if len(le.Regex) > 0 {
		return le.evaluateStringOperationSQL(le.Regex, "$regex", collector)
	}

	if len(le.Match) > 0 {
		return evaluateLogicalMatch(le.Match, collector)
	}

	if le.BoolCast != nil {
		return evaluateStandaloneBoolCast(le.BoolCast, collector)
	}

	// Handle logical operations
	if len(le.And) > 0 {
		var expressions []exp.Expression
		var resolved []ResolvedFieldPath
		for i, nestedExpr := range le.And {
			expr, childResolved, err := nestedExpr.EvaluateToExpression(collector)
			if err != nil {
				return nil, nil, fmt.Errorf("error evaluating AND condition at index %d: %w", i, err)
			}
			expressions = append(expressions, expr)
			resolved = append(resolved, childResolved...)
		}
		return goqu.And(expressions...), resolved, nil
	}

	if len(le.Or) > 0 {
		if existsExpr, sharedResolved, grouped := le.evaluateDisjunctionInSharedExists(collector); grouped {
			return existsExpr, sharedResolved, nil
		}
		var expressions []exp.Expression
		var resolved []ResolvedFieldPath
		for i, nestedExpr := range le.Or {
			expr, childResolved, err := nestedExpr.EvaluateToExpression(collector)
			if err != nil {
				return nil, nil, fmt.Errorf("error evaluating OR condition at index %d: %w", i, err)
			}
			expressions = append(expressions, expr)
			resolved = append(resolved, childResolved...)
		}
		return goqu.Or(expressions...), resolved, nil
	}

	if le.Not != nil {
		expr, resolved, err := le.Not.EvaluateToExpression(collector.forNegation())
		if err != nil {
			return nil, nil, fmt.Errorf("error evaluating NOT condition: %w", err)
		}
		negated := goqu.L("NOT (?)", expr)
		witness := visibilityWitnessForResolved(resolved)
		if witness == nil {
			return negated, resolved, nil
		}
		availability, _, err := applyCollectorToResolvedExpression(
			witness,
			resolved,
			collector,
			false,
			false,
		)
		if err != nil {
			return nil, nil, fmt.Errorf("error evaluating NOT visibility: %w", err)
		}
		return goqu.And(availability, negated), resolved, nil
	}

	// Handle boolean literal
	if le.Boolean != nil {
		return goqu.L("?::boolean", *le.Boolean), nil, nil
	}

	return nil, nil, fmt.Errorf("logical expression has no valid operation")
}

// evaluateDisjunctionInSharedExists renders an $or whose operands read the same
// correlated rows as one EXISTS. This is only equivalent to one EXISTS per
// operand when every operand is a per-row predicate: EXISTS(a OR b) equals
// EXISTS(a) OR EXISTS(b), but EXISTS(NOT a) is not NOT EXISTS(a) and
// EXISTS(a AND b) is not EXISTS(a) AND EXISTS(b).
func (le *LogicalExpression) evaluateDisjunctionInSharedExists(
	collector *ResolvedFieldPathCollector,
) (exp.Expression, []ResolvedFieldPath, bool) {
	if collector == nil || collector.fieldValueDecorator != nil || collector.preserveUnknownConditions || !le.isExistsDistributiveDisjunction() {
		return nil, nil, false
	}
	combined := make([]exp.Expression, 0, len(le.Or))
	var sharedResolved []ResolvedFieldPath
	for _, nestedExpr := range le.Or {
		expr, resolved, err := nestedExpr.EvaluateToExpression(nil)
		if err != nil || !canShareExists(resolved, sharedResolved, collector) {
			return nil, nil, false
		}
		if sharedResolved == nil {
			sharedResolved = resolved
		}
		combined = append(combined, expr)
	}
	existsExpr, err := buildInlineExistsExpression(sharedResolved, goqu.Or(combined...), collector)
	if err != nil {
		return nil, nil, false
	}
	return existsExpr, sharedResolved, true
}

func canShareExists(resolved []ResolvedFieldPath, sharedResolved []ResolvedFieldPath, collector *ResolvedFieldPathCollector) bool {
	if len(resolved) == 0 || !resolvedNeedsCTE(resolved) || anyResolvedHasBindings(resolved) {
		return false
	}
	if collector.canEvaluateInline(resolved) {
		return false
	}
	return sharedResolved == nil || resolvedSlicesEqual(sharedResolved, resolved)
}

// isExistsDistributiveDisjunction reports whether every operand of the $or,
// including operands of nested $or expressions, is a per-row predicate.
func (le *LogicalExpression) isExistsDistributiveDisjunction() bool {
	for i := range le.Or {
		operand := &le.Or[i]
		if operand.Not != nil || len(operand.And) > 0 {
			return false
		}
		if len(operand.Or) > 0 && !operand.isExistsDistributiveDisjunction() {
			return false
		}
	}
	return true
}

// EvaluateToExpressionWithNegatedFragments evaluates the logical expression and then ORs it
// with an OR-group of NOT(fragmentExpr) expressions.
//
// This is primarily useful for fragment-scoped filtering: the main condition should only
// apply when the current row is part of the targeted fragment; for all other rows the
// predicate should evaluate to true.
//
// Semantics:
//
//	combined = mainExpr OR (OR_i NOT(fragmentExpr_i))
//
// The returned resolved field paths include both the main expression's resolved paths and
// those required for the fragment expressions.
func (le *LogicalExpression) EvaluateToExpressionWithNegatedFragments(
	collector *ResolvedFieldPathCollector,
	fragments []FragmentStringPattern,
) (exp.Expression, []ResolvedFieldPath, error) {
	if le == nil {
		return nil, nil, fmt.Errorf("logical expression is nil")
	}

	mainExpr, resolved, err := le.EvaluateToExpression(collector)
	if err != nil {
		return nil, nil, err
	}
	if len(fragments) == 0 {
		return mainExpr, resolved, nil
	}

	negated := make([]exp.Expression, 0, len(fragments))
	for i, f := range fragments {
		// Preserve the optimization: wildcard fragments (no fixed bindings) should not
		// contribute a redundant OR NOT(1=1) term.
		bindings, err := ResolveFragmentFieldToSQL(&f)
		if err != nil {
			return nil, nil, fmt.Errorf("error evaluating fragment at index %d: %w", i, err)
		}
		bindings = collector.rewriteFragmentBindings(bindings)
		if len(bindings) == 0 {
			continue
		}
		fragExpr := andBindingsForResolvedFieldPaths([]ResolvedFieldPath{wrapBindingsAsResolvedPath(bindings)}, nil)
		negated = append(negated, goqu.L("NOT (?)", fragExpr))
	}
	if len(negated) == 0 {
		return mainExpr, resolved, nil
	}

	fragmentGuard := goqu.Or(negated...)
	return goqu.Or(mainExpr, fragmentGuard), resolved, nil
}

// evaluateMatchExpressions renders the terms of a $match that must hold for the same element.
func evaluateMatchExpressions(match []MatchExpression, collector *ResolvedFieldPathCollector) (resolvedSQLPredicate, error) {
	if len(match) == 0 {
		return resolvedSQLPredicate{}, fmt.Errorf("GRAMMAR-SQLMATCH-EMPTY: match expression list is empty")
	}
	var expressions []exp.Expression
	var predicate resolvedSQLPredicate
	for i, m := range match {
		child, err := evaluateMatchExpressionSQL(m, collector)
		if err != nil {
			return resolvedSQLPredicate{}, fmt.Errorf("GRAMMAR-SQLMATCH-EVALTERM: error evaluating match expression at index %d: %w", i, err)
		}
		expressions = append(expressions, child.expression)
		predicate.fields = append(predicate.fields, child.fields...)
		predicate.mayBeUnknown = predicate.mayBeUnknown || child.mayBeUnknown
	}
	predicate.expression = goqu.And(expressions...)
	return predicate, nil
}

// evaluateMatchExpressionSQL renders one $match term as an SQL predicate.
func evaluateMatchExpressionSQL(me MatchExpression, collector *ResolvedFieldPathCollector) (resolvedSQLPredicate, error) {
	if me.Indeterminate {
		return resolvedSQLPredicate{expression: goqu.L("NULL::boolean"), mayBeUnknown: true}, nil
	}
	if me.Boolean != nil {
		return resolvedSQLPredicate{expression: goqu.L("?::boolean", *me.Boolean)}, nil
	}
	if len(me.Eq) > 0 {
		return evaluateMatchComparison(me.Eq, "$eq", collector)
	}
	if len(me.Ne) > 0 {
		return evaluateMatchComparison(me.Ne, "$ne", collector)
	}
	if len(me.Gt) > 0 {
		return evaluateMatchComparison(me.Gt, "$gt", collector)
	}
	if len(me.Ge) > 0 {
		return evaluateMatchComparison(me.Ge, "$ge", collector)
	}
	if len(me.Lt) > 0 {
		return evaluateMatchComparison(me.Lt, "$lt", collector)
	}
	if len(me.Le) > 0 {
		return evaluateMatchComparison(me.Le, "$le", collector)
	}
	if len(me.Contains) > 0 {
		return evaluateMatchStringOperation(me.Contains, "$contains", collector)
	}
	if len(me.StartsWith) > 0 {
		return evaluateMatchStringOperation(me.StartsWith, "$starts-with", collector)
	}
	if len(me.EndsWith) > 0 {
		return evaluateMatchStringOperation(me.EndsWith, "$ends-with", collector)
	}
	if len(me.Regex) > 0 {
		return evaluateMatchStringOperation(me.Regex, "$regex", collector)
	}
	if len(me.Match) > 0 {
		return evaluateMatchExpressions(me.Match, collector)
	}
	return resolvedSQLPredicate{}, fmt.Errorf("GRAMMAR-SQLMATCH-NOOPERATION: match expression has no valid operation")
}

// evaluateMatchComparison renders a comparison inside a $match.
func evaluateMatchComparison(operands []Value, operation string, collector *ResolvedFieldPathCollector) (resolvedSQLPredicate, error) {
	if len(operands) != 2 {
		return resolvedSQLPredicate{}, fmt.Errorf("GRAMMAR-SQLMATCH-COMPAREARITY: comparison operation %s requires exactly 2 operands, got %d", operation, len(operands))
	}
	leftOperand := &operands[0]
	rightOperand := &operands[1]
	validate := func(leftOperand, rightOperand *Value) error {
		_, err := leftOperand.IsComparableTo(*rightOperand)
		return err
	}
	return handleBinaryOperationWithoutApply(
		leftOperand,
		rightOperand,
		operation,
		collector,
		fmt.Errorf("field-to-field comparisons are not supported"),
		buildComparisonExpression,
		validate,
	)
}

// evaluateMatchStringOperation renders a string operation inside a $match.
func evaluateMatchStringOperation(items []StringValue, operation string, collector *ResolvedFieldPathCollector) (resolvedSQLPredicate, error) {
	if len(items) != 2 {
		return resolvedSQLPredicate{}, fmt.Errorf("GRAMMAR-SQLMATCH-STRINGARITY: string operation %s requires exactly 2 operands, got %d", operation, len(items))
	}
	leftOperand := stringValueToValue(items[0])
	rightOperand := stringValueToValue(items[1])
	return handleBinaryOperationWithoutApply(
		&leftOperand,
		&rightOperand,
		operation,
		collector,
		fmt.Errorf("field-to-field string operations are not supported"),
		buildStringOperationExpression,
		nil,
	)
}

// evaluateStringOperationSQL builds SQL expressions for string operators like $contains, $starts-with, $ends-with, and $regex.
func (le *LogicalExpression) evaluateStringOperationSQL(items []StringValue, operation string, collector *ResolvedFieldPathCollector) (exp.Expression, []ResolvedFieldPath, error) {
	if len(items) != 2 {
		return nil, nil, fmt.Errorf("string operation %s requires exactly 2 operands, got %d", operation, len(items))
	}

	leftOperand := stringValueToValue(items[0])
	rightOperand := stringValueToValue(items[1])

	return HandleStringOperationWithCollector(&leftOperand, &rightOperand, operation, collector)
}

// evaluateComparison evaluates a comparison operation with the given operands
func (le *LogicalExpression) evaluateComparison(operands []Value, operation string, collector *ResolvedFieldPathCollector) (exp.Expression, []ResolvedFieldPath, error) {
	if len(operands) != 2 {
		return nil, nil, fmt.Errorf("comparison operation %s requires exactly 2 operands, got %d", operation, len(operands))
	}

	leftOperand := &operands[0]
	rightOperand := &operands[1]

	return HandleComparisonWithCollector(leftOperand, rightOperand, operation, collector)
}

// HandleComparison builds a SQL comparison expression from two Value operands.
//
// This function handles all combinations of operand types: field-to-field, field-to-value,
// value-to-field, and value-to-value comparisons. It validates that value-to-value comparisons
// have matching types and adds special constraints for AAS semantic ID fields, such as position
// constraints for specific key indices.
//
// Special handling for semantic IDs:
//   - Shorthand references ($sm#semanticId) add position = 0 constraint
//   - Specific key references ($sm#semanticId.keys[N].value) add position = N constraint
//   - Wildcard references ($sm#semanticId.keys[].value) match any position
//
// Parameters:
//   - leftOperand: The left side of the comparison (field or value)
//   - rightOperand: The right side of the comparison (field or value)
//   - operation: The comparison operator ($eq, $ne, $gt, $ge, $lt, $le)
//
// Returns:
//   - exp.Expression: A goqu expression representing the comparison with any necessary constraints
//   - error: An error if the operands are invalid, types don't match, or the operation is unsupported
func HandleComparison(leftOperand, rightOperand *Value, operation string) (exp.Expression, error) {
	expr, _, err := HandleComparisonWithCollector(leftOperand, rightOperand, operation, nil)
	return expr, err
}

// HandleComparisonWithCollector builds a SQL comparison expression from two Value operands
// and optionally registers resolved field paths in the collector.
func HandleComparisonWithCollector(leftOperand, rightOperand *Value, operation string, collector *ResolvedFieldPathCollector) (exp.Expression, []ResolvedFieldPath, error) {
	validate := func(leftOperand, rightOperand *Value) error {
		_, err := leftOperand.IsComparableTo(*rightOperand)
		return err
	}
	return handleBinaryOperationWithCollector(
		leftOperand,
		rightOperand,
		operation,
		collector,
		fmt.Errorf("field-to-field comparisons are not supported"),
		buildComparisonExpression,
		validate,
	)
}

// HandleStringOperationWithCollector builds SQL expressions for string-specific operators
// and optionally registers resolved field paths in the collector.
func HandleStringOperationWithCollector(leftOperand, rightOperand *Value, operation string, collector *ResolvedFieldPathCollector) (exp.Expression, []ResolvedFieldPath, error) {
	return handleBinaryOperationWithCollector(
		leftOperand,
		rightOperand,
		operation,
		collector,
		fmt.Errorf("field-to-field string operations are not supported"),
		buildStringOperationExpression,
		nil,
	)
}

// stringValueToValue normalizes a StringValue into a Value so existing helpers can be reused.
func stringValueToValue(item StringValue) Value {
	switch {
	case item.Field != nil:
		return Value{Field: item.Field}
	case item.StrVal != nil:
		return Value{StrVal: item.StrVal}
	case item.Attribute != nil:
		return Value{Attribute: item.Attribute}
	case item.StrCast != nil:
		return Value{StrCast: item.StrCast}
	default:
		return Value{}
	}
}

// buildStringOperationExpression maps string operations to SQL expressions.
func buildStringOperationExpression(operands binarySQLOperands, operation string) (exp.Expression, error) {
	left, right := operands.left, operands.right
	switch operation {
	case "$contains":
		return goqu.L("? LIKE '%' || ? || '%' ESCAPE '!'", left, literalLikePattern(right)), nil
	case "$starts-with":
		return goqu.L("? LIKE ? || '%' ESCAPE '!'", left, literalLikePattern(right)), nil
	case "$ends-with":
		return goqu.L("? LIKE '%' || ? ESCAPE '!'", left, literalLikePattern(right)), nil
	case "$regex":
		return goqu.L("? ~ basyx_safe_regex_pattern(?)", left, right), nil
	default:
		return nil, fmt.Errorf("unsupported string operation: %s", operation)
	}
}

func cloneValueForSQL(value *Value) *Value {
	if value == nil {
		return nil
	}
	clone := *value
	if value.Field != nil {
		field := *value.Field
		clone.Field = &field
	}
	clone.BoolCast = cloneValueForSQL(value.BoolCast)
	clone.DateTimeCast = cloneValueForSQL(value.DateTimeCast)
	clone.DayOfMonth = cloneValueForSQL(value.DayOfMonth)
	clone.DayOfWeek = cloneValueForSQL(value.DayOfWeek)
	clone.HexCast = cloneValueForSQL(value.HexCast)
	clone.Month = cloneValueForSQL(value.Month)
	clone.NumCast = cloneValueForSQL(value.NumCast)
	clone.StrCast = cloneValueForSQL(value.StrCast)
	clone.TimeCast = cloneValueForSQL(value.TimeCast)
	clone.Year = cloneValueForSQL(value.Year)
	return &clone
}

// normalizeSemanticShorthand expands known shorthand fields to their explicit keys[0].value form.
func normalizeSemanticShorthand(operand *Value) {
	if operand == nil {
		return
	}
	for _, child := range valueChildren(*operand) {
		normalizeSemanticShorthand(child)
	}
	if operand.Field == nil {
		return
	}

	field := string(*operand.Field)

	parts := strings.SplitN(field, "#", 2)
	if len(parts) != 2 {
		return
	}

	prefix := parts[0]
	suffix := parts[1]

	// Already explicit -> nothing to do
	if strings.Contains(suffix, ".keys[") {
		return
	}

	if strings.HasSuffix(suffix, "semanticId") || strings.HasSuffix(suffix, "externalSubjectId") {
		suffix += ".keys[0].value"
		*operand.Field = ModelStringPattern(prefix + "#" + suffix)
		return
	}

	lastSegment := suffix
	if separator := strings.LastIndex(lastSegment, "."); separator >= 0 {
		lastSegment = lastSegment[separator+1:]
	}
	if lastSegment == "supplementalSemanticIds" {
		suffix += "[].keys[0].value"
		*operand.Field = ModelStringPattern(prefix + "#" + suffix)
		return
	}
	if strings.HasPrefix(lastSegment, "supplementalSemanticIds[") && strings.HasSuffix(lastSegment, "]") {
		suffix += ".keys[0].value"
		*operand.Field = ModelStringPattern(prefix + "#" + suffix)
	}
}

// isComparisonOperation reports whether an operation is $eq, $ne, $gt, $ge, $lt, or $le.
func isComparisonOperation(operation string) bool {
	switch operation {
	case "$eq", "$ne", "$gt", "$ge", "$lt", "$le":
		return true
	default:
		return false
	}
}

// castFieldToTypedOperand casts an uncast field compared with a date-time, time, number,
// boolean, or hex operand to that type, as the query language requires for FieldIdentifiers. SQL
// generation applies it even when the simplifier's implicit casts are disabled: PostgreSQL
// cannot compare text with the first four types, and hex values must be normalized like
// constant folding does.
func castFieldToTypedOperand(field *Value, other *Value) {
	switch kind := other.EffectiveTypeWithCast(); kind {
	case KindDateTime, KindTime, KindNumber, KindBool, KindHex:
		*field = WrapCastAroundField(*field, kind)
	}
}

var comparisonSQLOperators = map[string]string{
	"$eq": "=",
	"$ne": "!=",
	"$gt": ">",
	"$ge": ">=",
	"$lt": "<",
	"$le": "<=",
}

// buildComparisonExpression compares two operands as XPath compares values of their type:
// numbers with NaN unequal and unordered, strings by code point, and hex values as numbers.
func buildComparisonExpression(operands binarySQLOperands, operation string) (exp.Expression, error) {
	operator, ok := comparisonSQLOperators[operation]
	if !ok {
		return nil, fmt.Errorf("GRAMMAR-SQLCOMPARE-OPERATOR: unsupported comparison operation: %s", operation)
	}
	left, right := operands.left, operands.right
	kind, _ := operands.leftValue.IsComparableTo(*operands.rightValue)
	ordering := operation != "$eq" && operation != "$ne"
	switch {
	case kind == KindNumber:
		return numberComparisonSQL(operands, operation, operator), nil
	case kind == KindString && ordering:
		return goqu.L(`(?)::text COLLATE "C" `+operator+` (?)::text`, left, right), nil
	case kind == KindHex && ordering:
		return goqu.L(`(length(?), (?)::text COLLATE "C") `+operator+` (length(?), (?)::text COLLATE "C")`, left, left, right, right), nil
	default:
		return goqu.L("? "+operator+" ?", left, right), nil
	}
}

// numberComparisonSQL compares numbers as XPath does, where NaN equals nothing, not even itself,
// and is neither less nor greater than any number. PostgreSQL instead treats NaN as equal to
// itself and greater than every other number, so the comparison excludes NaN where that differs.
// An unknown operand keeps the result unknown.
func numberComparisonSQL(operands binarySQLOperands, operation, operator string) exp.Expression {
	left, right := operands.left, operands.right
	comparison := goqu.L("? "+operator+" ?", left, right)
	leftNaN, rightNaN := mayBeNaN(*operands.leftValue), mayBeNaN(*operands.rightValue)
	switch {
	case operation == "$eq" && leftNaN && rightNaN:
		return goqu.L("(? AND ?)", comparison, notNaNSQL(left, *operands.rightValue, right))
	case operation == "$ne" && leftNaN && rightNaN:
		return goqu.L("(? OR (? = 'NaN'::double precision AND ? = 'NaN'::double precision))", comparison, left, right)
	case (operation == "$gt" || operation == "$ge") && leftNaN:
		return goqu.L("(? AND ?)", comparison, notNaNSQL(left, *operands.rightValue, right))
	case (operation == "$lt" || operation == "$le") && rightNaN:
		return goqu.L("(? AND ?)", comparison, notNaNSQL(right, *operands.leftValue, left))
	default:
		return comparison
	}
}

// mayBeNaN reports whether an operand of a number comparison can be NaN: only a $numCast can.
func mayBeNaN(v Value) bool {
	return v.NumCast != nil
}

// notNaNSQL is true when value is not NaN and unknown when the other operand is unknown.
func notNaNSQL(value interface{}, other Value, otherSQL interface{}) exp.Expression {
	if other.NumVal != nil {
		return goqu.L("? <> 'NaN'::double precision", value)
	}
	return goqu.L("(? <> 'NaN'::double precision OR (?) IS NULL)", value, otherSQL)
}

// safeCastSQLValue applies a PostgreSQL cast to the provided SQL value.
//
// For types that can raise runtime errors (e.g. timestamptz, time, numeric, boolean), the cast is guarded
// so non-castable inputs yield NULL instead of a PostgreSQL cast error.
// This is critical for security rules: a failed cast should simply cause the predicate to not match.
func safeCastSQLValue(sqlValue interface{}, targetType string) exp.Expression {
	switch targetType {
	case "timestamptz":
		return instantSQLValue(xsdDateTimeSQLText(sqlValue))
	case "time":
		return timeInstantSQLValue(xsdTimeSQLText(sqlValue))
	case "hex":
		return hexCastSQLValue(sqlValue)
	default:
		// text/hex casts are always safe
		return goqu.L("?::"+targetType, sqlValue)
	}
}

// hexCastSQLValue casts an SQL value to a hex value the way normalizeHexString does: trimmed,
// upper case, of the form 16#<hex digits>, and without leading zeros, or NULL otherwise.
func hexCastSQLValue(sqlValue interface{}) exp.Expression {
	normalized := goqu.Func("upper", goqu.Func("btrim", goqu.L("?::text", sqlValue), hexWhitespace))
	lexical := goqu.L("substring(? from ?)", normalized, `^16#[0-9A-F]+$`)
	return goqu.Func("regexp_replace", lexical, `^16#0+([0-9A-F])`, `16#\1`)
}

// normalizeLiteralForSQL converts grammar literals to safe SQL encodable values.
func normalizeLiteralForSQL(v interface{}) interface{} {
	switch t := v.(type) {
	case DateTimeLiteralPattern:
		return normalizeTime(time.Time(t))
	case time.Time:
		return normalizeTime(t)
	default:
		return v
	}
}

func normalizeTime(t time.Time) time.Time {
	// Ensure location is set to avoid goqu encoding errors.
	if t.Location() == nil {
		return truncateToMicroseconds(time.Unix(0, t.UnixNano()).UTC())
	}
	return truncateToMicroseconds(t.UTC())
}
