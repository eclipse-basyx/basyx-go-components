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
// Author: Aaron Zielstorff ( Fraunhofer IESE )

package auth

import (
	"context"
	"database/sql"

	"github.com/FriedJannik/aas-go-sdk/types"
)

type reBACStateContextKey struct{}

type reBACSourceContextKey struct{}

// ReBACSource names the resource that resources created under a context are
// generated from, for example the shell of a synchronized descriptor. An
// empty Identifier names the source with the created resource's identifier.
type ReBACSource struct {
	Resource   SemanticResourceKind
	Identifier string
}

// WithReBACSource marks resources created under ctx as derived from source.
// Derived resources inherit the access of their source instead of making
// the caller their owner. Pass an empty identifier when every resource
// created under ctx is generated from the source with its own identifier.
func WithReBACSource(ctx context.Context, resource SemanticResourceKind, identifier string) context.Context {
	return context.WithValue(ctx, reBACSourceContextKey{}, ReBACSource{Resource: resource, Identifier: identifier})
}

// ReBACSourceFromContext returns the source marked with WithReBACSource.
func ReBACSourceFromContext(ctx context.Context) (ReBACSource, bool) {
	if ctx == nil {
		return ReBACSource{}, false
	}
	source, ok := ctx.Value(reBACSourceContextKey{}).(ReBACSource)
	return source, ok
}

// ReBACState records desired relationship-based authorization state inside
// the transaction of a resource mutation. Identifiers are the public
// identifiers of the resources. Implementations are only present while ReBAC
// is enabled; otherwise every Record* helper is a no-op.
type ReBACState interface {
	ResourceCreated(ctx context.Context, tx *sql.Tx, resource SemanticResourceKind, identifier string) error
	ResourceDeleted(ctx context.Context, tx *sql.Tx, resource SemanticResourceKind, identifier string) error
	SubmodelReferencesRemoved(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelIdentifiers []string) error
	LockSubmodels(ctx context.Context, tx *sql.Tx, submodelIdentifiers []string) error
	SubmodelCreatedWithShell(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelIdentifier string) error
	CreatorReference(ctx context.Context) types.IReference
	HasSubmodelElementGrants(ctx context.Context, tx *sql.Tx, submodelIdentifier string) (bool, error)
}

// WithReBACState attaches the ReBAC state recorder to ctx.
func WithReBACState(ctx context.Context, state ReBACState) context.Context {
	if state == nil {
		return ctx
	}
	return context.WithValue(ctx, reBACStateContextKey{}, state)
}

// ReBACStateFromContext returns the attached recorder or nil.
func ReBACStateFromContext(ctx context.Context) ReBACState {
	if ctx == nil {
		return nil
	}
	state, _ := ctx.Value(reBACStateContextKey{}).(ReBACState)
	return state
}

// RecordReBACResourceCreated makes an authenticated creator the owner of a new
// resource, or records its derivation when ctx carries a ReBACSource. Call
// it after the resource row was inserted in tx.
func RecordReBACResourceCreated(ctx context.Context, tx *sql.Tx, resource SemanticResourceKind, identifier string) error {
	state := ReBACStateFromContext(ctx)
	if state == nil {
		return nil
	}
	return state.ResourceCreated(ctx, tx, resource, identifier)
}

// RecordReBACResourceDeleted removes the grants and links of an identifiable.
// Call it in tx before the resource row is deleted.
func RecordReBACResourceDeleted(ctx context.Context, tx *sql.Tx, resource SemanticResourceKind, identifier string) error {
	state := ReBACStateFromContext(ctx)
	if state == nil {
		return nil
	}
	return state.ResourceDeleted(ctx, tx, resource, identifier)
}

// RecordReBACSubmodelReferencesRemoved removes the approved inheritance
// links between an AAS and the Submodels whose references were removed in
// tx. Pass all references one mutation removes in a single call.
func RecordReBACSubmodelReferencesRemoved(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelIdentifiers []string) error {
	state := ReBACStateFromContext(ctx)
	if state == nil || len(submodelIdentifiers) == 0 {
		return nil
	}
	return state.SubmodelReferencesRemoved(ctx, tx, aasIdentifier, submodelIdentifiers)
}

// LockReBACSubmodels locks the access revisions of Submodels before a mutation
// that calls RecordReBACSubmodelReferencesRemoved for several shells or takes
// binary content or descriptor locks first.
func LockReBACSubmodels(ctx context.Context, tx *sql.Tx, submodelIdentifiers []string) error {
	state := ReBACStateFromContext(ctx)
	if state == nil || len(submodelIdentifiers) == 0 {
		return nil
	}
	return state.LockSubmodels(ctx, tx, submodelIdentifiers)
}

// RecordReBACSubmodelCreatedWithShell approves the inheritance link between
// a shell and a Submodel the caller created together with it in tx, for
// example the Submodels of a Digital Product Passport.
func RecordReBACSubmodelCreatedWithShell(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelIdentifier string) error {
	state := ReBACStateFromContext(ctx)
	if state == nil {
		return nil
	}
	return state.SubmodelCreatedWithShell(ctx, tx, aasIdentifier, submodelIdentifier)
}

// HasReBACSubmodelElementGrants reports whether the caller of ctx holds a grant
// on an element path of the Submodel.
func HasReBACSubmodelElementGrants(ctx context.Context, tx *sql.Tx, submodelIdentifier string) (bool, error) {
	state := ReBACStateFromContext(ctx)
	if state == nil {
		return false, nil
	}
	return state.HasSubmodelElementGrants(ctx, tx, submodelIdentifier)
}

// ReBACCreatorReference returns the creator reference of resources the
// authenticated caller of ctx creates, or nil while ReBAC is disabled, for
// anonymous callers and for resources derived from a ReBACSource, which
// mirror their source.
func ReBACCreatorReference(ctx context.Context) types.IReference {
	state := ReBACStateFromContext(ctx)
	if state == nil {
		return nil
	}
	if _, derived := ReBACSourceFromContext(ctx); derived {
		return nil
	}
	return state.CreatorReference(ctx)
}

// FillMissingCreator returns administration with creator set when it has no
// creator yet. A nil creator returns administration unchanged.
func FillMissingCreator(administration types.IAdministrativeInformation, creator types.IReference) types.IAdministrativeInformation {
	if creator == nil || (administration != nil && administration.Creator() != nil) {
		return administration
	}
	if administration == nil {
		administration = types.NewAdministrativeInformation()
	}
	administration.SetCreator(creator)
	return administration
}

// FillReBACCreator sets the administrative creator of an identifiable
// created under ctx to the authenticated caller when it has none. Call it
// only when the identifiable is created; the creator stays business data
// that clients may change or remove later.
func FillReBACCreator(ctx context.Context, identifiable types.IIdentifiable) {
	creator := ReBACCreatorReference(ctx)
	if creator == nil {
		return
	}
	identifiable.SetAdministration(FillMissingCreator(identifiable.Administration(), creator))
}
