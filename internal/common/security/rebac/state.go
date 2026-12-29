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

package rebac

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/FriedJannik/aas-go-sdk/types"
	"github.com/doug-martin/goqu/v9"
	"github.com/doug-martin/goqu/v9/exp"
	"github.com/eclipse-basyx/basyx-go-components/internal/common"
	auth "github.com/eclipse-basyx/basyx-go-components/internal/common/security"
)

// ResourceCreated records the access of a new resource in the creating
// transaction. A resource created under an auth.ReBACSource it can be
// derived from inherits the access of that source. Otherwise an
// authenticated creator becomes its owner; anonymous creation assigns none.
func (c *Coordinator) ResourceCreated(ctx context.Context, tx *sql.Tx, resource auth.SemanticResourceKind, identifier string) error {
	kind, covered := KindForSemantic(resource)
	if !covered {
		return nil
	}
	authUUID, found, err := LookupAuthUUID(ctx, tx, kind, identifier)
	if err != nil || !found {
		return firstError(err, fmt.Errorf("REBAC-RESOURCECREATED-LOOKUP created resource not found"))
	}
	if kind.ObjectType == TypeAssetLinks {
		unclaimed, claimErr := unclaimedAssetLinks(ctx, tx, authUUID)
		if claimErr != nil || !unclaimed {
			return claimErr
		}
	}
	if err = c.recordCreated(ctx, tx, kind, identifier, authUUID); err != nil {
		return err
	}
	if kind.ObjectType == TypeAASDescriptor {
		return claimDiscoveryEntry(ctx, tx, identifier, authUUID)
	}
	return nil
}

func (c *Coordinator) recordCreated(ctx context.Context, tx *sql.Tx, kind ResourceKind, identifier string, authUUID string) error {
	derived, err := recordSourceOfCreated(ctx, tx, kind, identifier, authUUID)
	if err != nil || derived {
		return err
	}
	return c.assignCreatorOwner(ctx, tx, kind, authUUID)
}

// unclaimedAssetLinks reports whether a discovery entry was inserted by the
// current transaction and has no access yet. Discovery writes upsert their
// entry, so only a new entry may be claimed by its creator.
func unclaimedAssetLinks(ctx context.Context, q Queryer, authUUID string) (bool, error) {
	target := goqu.L("?::uuid", authUUID)
	created := dialect.From(goqu.T(KindAssetLinks.AuthTable).As("entry")).Select(goqu.L("1")).
		Where(goqu.I("entry.auth_uuid").Eq(target), goqu.I("entry.db_created_at").Eq(goqu.L("now()")))
	granted := dialect.From(goqu.T(grantTable).As("g")).Select(goqu.L("1")).Where(goqu.I("g.object_uuid").Eq(target))
	derived := dialect.From(goqu.T(derivationTable).As("d")).Select(goqu.L("1")).Where(goqu.I("d.object_uuid").Eq(target))
	return exists(ctx, q, "REBAC-UNCLAIMEDASSETLINKS",
		goqu.And(existsQuery(created), goqu.L("NOT ?", goqu.Exists(granted)), goqu.L("NOT ?", goqu.Exists(derived))))
}

// claimDiscoveryEntry derives the discovery entry that the discovery
// integration of a registry created together with a shell descriptor.
func claimDiscoveryEntry(ctx context.Context, tx *sql.Tx, aasIdentifier string, descriptorUUID string) error {
	entryUUID, found, err := LookupAuthUUID(ctx, tx, KindAssetLinks, aasIdentifier)
	if err != nil || !found {
		return err
	}
	unclaimed, err := unclaimedAssetLinks(ctx, tx, entryUUID)
	if err != nil || !unclaimed {
		return err
	}
	return recordDerivation(ctx, tx, KindAssetLinks, entryUUID, KindAASDescriptor, descriptorUUID)
}

// recordSourceOfCreated records the derivation of a new resource when ctx
// names a source of the resource's kind that exists.
func recordSourceOfCreated(ctx context.Context, tx *sql.Tx, kind ResourceKind, identifier string, authUUID string) (bool, error) {
	marked, hasSource := auth.ReBACSourceFromContext(ctx)
	sourceKind, derivable := derivationSource(kind)
	if !hasSource || !derivable || sourceKind.Semantic != marked.Resource {
		return false, nil
	}
	sourceIdentifier := marked.Identifier
	if sourceIdentifier == "" {
		sourceIdentifier = identifier
	}
	sourceUUID, found, err := LookupAuthUUID(ctx, tx, sourceKind, sourceIdentifier)
	if err != nil || !found {
		return false, err
	}
	return true, recordDerivation(ctx, tx, kind, authUUID, sourceKind, sourceUUID)
}

// CreatorReference returns the external reference naming the authenticated
// principal of ctx in issuer|subject notation, or nil for anonymous callers.
func (c *Coordinator) CreatorReference(ctx context.Context) types.IReference {
	principal, ok := c.authenticatedPrincipal(ctx)
	if !ok {
		return nil
	}
	key := types.NewKey(types.KeyTypesGlobalReference, common.FormatReBACPrincipal(principal.Issuer, principal.Subject))
	return types.NewReference(types.ReferenceTypesExternalReference, []types.IKey{key})
}

// HasSubmodelElementGrants reports whether the authenticated principal of ctx
// holds a grant on any element path of the Submodel. Open invitations do not
// count, because one for everybody would affect all callers and the owners.
func (c *Coordinator) HasSubmodelElementGrants(ctx context.Context, tx *sql.Tx, submodelIdentifier string) (bool, error) {
	principal, ok := c.authenticatedPrincipal(ctx)
	if !ok {
		return false, nil
	}
	submodelUUID, found, err := LookupAuthUUID(ctx, tx, KindSubmodel, submodelIdentifier)
	if err != nil || !found {
		return false, err
	}
	return exists(ctx, tx, "REBAC-HASELEMENTGRANTS", existsQuery(dialect.From(grantTable).Select(goqu.L("1")).Where(
		goqu.C("object_type").Eq(TypeElement),
		goqu.C("object_uuid").Eq(goqu.L("?::uuid", submodelUUID)),
		goqu.C("subject_key").In(principal.SubjectKeys()),
	)))
}

func (c *Coordinator) authenticatedPrincipal(ctx context.Context) (Principal, bool) {
	if !auth.IsAuthenticated(ctx) {
		return Principal{}, false
	}
	return PrincipalFromClaims(auth.ClaimsFromContext(ctx), c.claims)
}

func (c *Coordinator) assignCreatorOwner(ctx context.Context, tx *sql.Tx, kind ResourceKind, authUUID string) error {
	principal, ok := c.authenticatedPrincipal(ctx)
	if !ok {
		return nil
	}
	grant := Grant{
		ObjectKey: ResourceKey(kind.ObjectType, authUUID), ObjectType: kind.ObjectType, ObjectUUID: authUUID,
		Relation: RelationOwner, SubjectType: TypeUser, SubjectKey: principal.UserKey(),
		SubjectIssuer: principal.Issuer, SubjectName: principal.Subject, CreatedBy: principal.UserKey(),
	}
	if _, err := InsertGrant(ctx, tx, grant); err != nil {
		return fmt.Errorf("REBAC-RESOURCECREATED-GRANT: %w", err)
	}
	if _, err := LockObjectRevision(ctx, tx, grant.ObjectKey); err != nil {
		return err
	}
	_, err := BumpObjectRevision(ctx, tx, grant.ObjectKey)
	return err
}

// ResourceDeleted removes the grants, element grants, links, derivation,
// invitations and revisions of a resource in the deleting transaction.
func (c *Coordinator) ResourceDeleted(ctx context.Context, tx *sql.Tx, resource auth.SemanticResourceKind, identifier string) error {
	kind, covered := KindForSemantic(resource)
	if !covered {
		return nil
	}
	authUUID, found, err := LookupAuthUUID(ctx, tx, kind, identifier)
	if err != nil || !found {
		return err
	}
	resourceKey := ResourceKey(kind.ObjectType, authUUID)
	if err = lockResourceRevisions(ctx, tx, resourceKey, authUUID); err != nil {
		return err
	}
	if _, err = deleteLinksOfResource(ctx, tx, kind, authUUID); err != nil {
		return err
	}
	grants, err := DeleteGrantsOfResource(ctx, tx, authUUID)
	if err != nil {
		return err
	}
	if err = DeleteInvitationsOfResource(ctx, tx, authUUID); err != nil {
		return err
	}
	if err = deleteDerivation(ctx, tx, authUUID); err != nil {
		return err
	}
	objectKeys := []string{resourceKey}
	for _, grant := range grants {
		objectKeys = append(objectKeys, grant.ObjectKey)
	}
	return DeleteObjectRevisions(ctx, tx, uniqueStrings(objectKeys))
}

func deleteLinksOfResource(ctx context.Context, tx *sql.Tx, kind ResourceKind, authUUID string) ([]SubmodelLink, error) {
	switch kind.ObjectType {
	case TypeAAS:
		return DeleteSubmodelLinks(ctx, tx, LinkOfAAS(authUUID))
	case TypeSubmodel:
		return DeleteSubmodelLinks(ctx, tx, LinkOfSubmodel(authUUID))
	default:
		return nil, nil
	}
}

// SubmodelReferencesRemoved removes the approved links between a shell and
// the Submodels whose references the shell dropped. Like changes of the
// links, it locks the Submodels' access revisions in key order before it
// touches a link, so both never deadlock. Links are also validated against
// live references when evaluated, so this only keeps state tidy.
func (c *Coordinator) SubmodelReferencesRemoved(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelIdentifiers []string) error {
	aasUUID, found, err := LookupAuthUUID(ctx, tx, KindAAS, aasIdentifier)
	if err != nil || !found {
		return err
	}
	submodelUUIDs, err := submodelsLinkedToShell(ctx, tx, aasUUID, submodelIdentifiers)
	if err != nil {
		return err
	}
	for _, submodelUUID := range submodelUUIDs {
		if _, err = LockObjectRevision(ctx, tx, ResourceKey(TypeSubmodel, submodelUUID)); err != nil {
			return err
		}
	}
	for _, submodelUUID := range submodelUUIDs {
		links, deleteErr := DeleteSubmodelLinks(ctx, tx, LinkBetween(aasUUID, submodelUUID))
		if deleteErr != nil {
			return deleteErr
		}
		if len(links) > 0 {
			if _, err = BumpObjectRevision(ctx, tx, ResourceKey(TypeSubmodel, submodelUUID)); err != nil {
				return err
			}
		}
	}
	return nil
}

// LockSubmodels locks the access revisions of the given Submodels in key order
// with one statement. It creates missing revisions, because an access change
// creates them too and would otherwise get its lock first. The conflict action
// changes no row, but PostgreSQL still locks the existing ones.
func (c *Coordinator) LockSubmodels(ctx context.Context, tx *sql.Tx, submodelIdentifiers []string) error {
	objectKey := goqu.L("?::text || resource.object_uuid::text", ResourceKey(TypeSubmodel, ""))
	submodels := dialect.From(KindSubmodel.Rows().As("resource")).
		Select(objectKey, goqu.V(0)).
		Where(common.PostgreSQLTextArrayContains(goqu.I("resource.identifier"), submodelIdentifiers)).
		Order(objectKey.Asc())
	ds := dialect.Insert("rebac_object_revision").Cols("object_key", "revision").FromQuery(submodels).
		OnConflict(goqu.DoUpdate("object_key", goqu.Record{"revision": goqu.I("rebac_object_revision.revision")}).Where(goqu.L("FALSE"))).
		Prepared(true)
	_, err := execDataset(ctx, tx, "REBAC-LOCKSUBMODELS", ds)
	return err
}

// submodelsLinkedToShell selects, without locking, the authorization UUIDs of the
// given Submodels that have a link to the shell, in key order.
func submodelsLinkedToShell(ctx context.Context, q Queryer, aasUUID string, submodelIdentifiers []string) ([]string, error) {
	ds := dialect.From(goqu.T("rebac_submodel_link").As("link")).
		InnerJoin(KindSubmodel.Rows().As("linked"), goqu.On(goqu.I("linked.object_uuid").Eq(goqu.I("link.submodel_uuid")))).
		Select(goqu.L("link.submodel_uuid::text")).
		Where(
			goqu.I("link.aas_uuid").Eq(goqu.L("?::uuid", aasUUID)),
			goqu.I("linked.identifier").In(submodelIdentifiers),
		).
		Order(goqu.I("link.submodel_uuid").Asc()).Prepared(true)
	rows, err := queryDataset(ctx, q, "REBAC-LINKEDSUBMODELS", ds)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var submodelUUIDs []string
	for rows.Next() {
		var submodelUUID string
		if err = rows.Scan(&submodelUUID); err != nil {
			return nil, fmt.Errorf("REBAC-LINKEDSUBMODELS-SCAN: %w", err)
		}
		submodelUUIDs = append(submodelUUIDs, submodelUUID)
	}
	return submodelUUIDs, rows.Err()
}

// SubmodelCreatedWithShell approves the link between a shell and a Submodel
// created together with it, so the shell's viewers, editors and executors
// reach the Submodel. Only an owner of the Submodel approves links, as with
// the inheritance API, and only while the shell references the Submodel.
func (c *Coordinator) SubmodelCreatedWithShell(ctx context.Context, tx *sql.Tx, aasIdentifier string, submodelIdentifier string) error {
	principal, ok := PrincipalFromClaims(auth.ClaimsFromContext(ctx), c.claims)
	if !ok || !auth.IsAuthenticated(ctx) {
		return nil
	}
	aasUUID, found, err := LookupAuthUUID(ctx, tx, KindAAS, aasIdentifier)
	if err != nil || !found {
		return err
	}
	submodelUUID, found, err := LookupAuthUUID(ctx, tx, KindSubmodel, submodelIdentifier)
	if err != nil || !found {
		return err
	}
	owner, err := hasPermission(ctx, tx, KindSubmodel, submodelUUID, principal.SubjectKeys(), PermissionManage)
	if err != nil || !owner {
		return err
	}
	referenced, err := SubmodelReferenced(ctx, tx, aasUUID, submodelUUID)
	if err != nil || !referenced {
		return err
	}
	link := SubmodelLink{SubmodelUUID: submodelUUID, AASUUID: aasUUID, ApprovedBy: principal.UserKey()}
	if err = InsertSubmodelLink(ctx, tx, link); err != nil {
		return err
	}
	submodelKey := ResourceKey(TypeSubmodel, submodelUUID)
	if _, err = LockObjectRevision(ctx, tx, submodelKey); err != nil {
		return err
	}
	_, err = BumpObjectRevision(ctx, tx, submodelKey)
	return err
}

// lockResourceRevisions locks the access revisions of a resource and of its
// element paths in key order. Every writer locks revisions before invitation
// and grant rows, so deleting a resource never deadlocks with an access
// change of one of its elements.
func lockResourceRevisions(ctx context.Context, tx *sql.Tx, resourceKey string, authUUID string) error {
	if _, err := LockObjectRevision(ctx, tx, resourceKey); err != nil {
		return err
	}
	ds := dialect.From("rebac_object_revision").Select(goqu.C("object_key")).
		Where(goqu.C("object_key").Like(TypeElement + ":" + authUUID + ".%")).
		Order(goqu.C("object_key").Asc()).ForUpdate(exp.Wait).Prepared(true)
	rows, err := queryDataset(ctx, tx, "REBAC-LOCKRESOURCEREVISIONS", ds)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var locked string
	for rows.Next() {
		if err = rows.Scan(&locked); err != nil {
			return fmt.Errorf("REBAC-LOCKRESOURCEREVISIONS-SCAN: %w", err)
		}
	}
	return rows.Err()
}

// DeleteInvitationsOfResource removes pending invitations of a deleted
// identifiable, including invitations to its element paths.
func DeleteInvitationsOfResource(ctx context.Context, tx *sql.Tx, authUUID string) error {
	ds := dialect.Delete(invitationTable).
		Where(goqu.C("object_uuid").Eq(goqu.L("?::uuid", authUUID))).Prepared(true)
	_, err := execDataset(ctx, tx, "REBAC-DELETEINVITATIONS", ds)
	return err
}

func uniqueStrings(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	unique := values[:0]
	for _, value := range values {
		if _, duplicate := seen[value]; duplicate {
			continue
		}
		seen[value] = struct{}{}
		unique = append(unique, value)
	}
	return unique
}

func firstError(errs ...error) error {
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}
