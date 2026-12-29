# ReBAC Developer Guide

This guide explains how relationship-based access control (ReBAC) is
implemented and how to extend it. For behavior and concepts see the
[overview](../security/rebac/README.md), for the HTTP contract the
[Sharing API](../security/rebac/sharing-api.md).

## Design principles

- **Union with ABAC.** ReBAC only adds access; it never restricts what ABAC
  allows. ABAC code paths stay unchanged when ReBAC is disabled.
- **PostgreSQL only.** Relationships live in the BaSyx database and are
  evaluated as SQL subqueries of the backend queries. There is no cache and
  no projection, so changes take effect at commit.
- **Fail closed.** If ReBAC is needed but cannot decide, the request fails
  with `503 SECURITY-REBAC-UNAVAILABLE`; there is no ABAC-only fallback.
- **No existence oracle.** Denials look exactly like ABAC denials, and the
  management API answers `404` to non-managers.
- **Per-resource grants.** A grant widens exactly one resource kind of one
  request and never another table touched by the same request.

## Code map

| Path | Content |
| --- | --- |
| `internal/common/rebac_config.go` | `rebac.*` configuration and validation |
| `internal/common/service_profiles.go` | Optional service profiles such as the ReBAC profile in `/description` |
| `internal/common/security/rebac_middleware.go` | `ReBACResolver` hook of the ABAC middleware, `503` handling |
| `internal/common/security/rebac_grants.go` | `ReBACGrantSet` and its translation into SQL predicates |
| `internal/common/security/rebac_state.go` | `ReBACState` and the `RecordReBAC*` hooks called by backends |
| `internal/common/security/rebac/setup.go` | Startup, prerequisites, reconciliation, readiness |
| `internal/common/security/rebac/coordinator.go` | `Coordinator`: decisions per covered route |
| `internal/common/security/rebac/routes.go` | Route matrix: which route needs which permission on which resource |
| `internal/common/security/rebac/permissions.go` | Relations, permissions and the SQL that selects permitted objects |
| `internal/common/security/rebac/identity.go` | Principals, subject and object keys |
| `internal/common/security/rebac/store*.go`, `state.go`, `derivation.go` | Grant storage, recording of ownership, deletion and derivations |
| `internal/common/security/rebac/management*.go` | `$access`, repository, invitation, administration, audit and principal endpoints |
| `internal/common/security/rebac/audit*.go` | Hash-chained audit trail and its evidence |
| `internal/common/security/rebac/reconcile.go` | Removal of orphaned state |
| `internal/common/security/rebac/telemetry.go` | Spans and metrics |
| `database/patches/1_2_2.sql` | Introduced the `auth_uuid` columns and `rebac_*` tables (reference only; never edit a released patch) |

## Request flow

1. The OIDC middleware authenticates the caller. Anonymous requests are
   ABAC-only.
2. The ABAC middleware evaluates the request as before.
3. If ABAC unconditionally allows the required rights (formula `true`, no
   fragment filters), the request proceeds without ReBAC.
4. Otherwise, for covered routes, the middleware calls
   `ReBACResolver.Resolve` with the route, claims and pending rights.
5. The `Coordinator` looks up the `routeSpec` of the route, derives the
   principal from the claims (`rebac.subjectClaim`, `rebac.groupClaim`) and
   fills a `ReBACGrantSet`: concrete authorization UUIDs, all of a kind for
   repository admins, or subqueries such as "every Submodel the caller may
   read".
6. The grant set is stored in the request context. When a backend turns the
   ABAC QueryFilter into SQL, `reBACGrantPredicate` ORs the grant predicate
   of the matching resource kind and right into the condition. Backends need
   no ReBAC-specific read code. Caller query conditions also see the
   operands of the outer row, and the elements of an outer Submodel, where
   the grant predicate holds (`widenWithReBACGrant`).
7. Upserts decide inside their transaction whether they create or update.
   Backends then select the matching right (`SelectPutFormulaByExistence`)
   and enforce it for the actual row, for example with
   `ReBACOnlyRowCondition` and `ReBACOnlyCreateAllowed`, because the
   decision of step 5 may predate a concurrent creation or deletion.
8. An empty grant set keeps the ABAC decision; an error becomes `503`.

Because grants are subqueries, every backend query of a request evaluates
them again. Asynchronous work that captured the request context therefore
sees revocations.

## Data model

| Table | Content |
| --- | --- |
| `rebac_grant` | Direct grants: object key, type, `auth_uuid`, element path, relation, subject key, issuer, subject |
| `rebac_object_revision` | Access revision per object; serializes changes and is the `ETag` |
| `rebac_submodel_link` | Approved shell links of Submodels |
| `rebac_derivation` | Derived objects and their source |
| `rebac_invitation` | Invitations with SHA-256 token hashes |
| `rebac_audit_event` | Hash-chained audit trail (append-only under the history guard) |

Resources are addressed by the `auth_uuid` column of their row, never by
their identifier, so a resource recreated with the same identifier never
inherits old grants.

Keys:

| Key | Format |
| --- | --- |
| User | `user:<b64url(issuer)>.<b64url(subject)>` |
| Group | `group:<b64url(issuer)>.<b64url(name)>` |
| Resource | `<objectType>:<auth_uuid>` |
| Element | `element:<submodel auth_uuid>.<first 32 hex chars of sha256(idShortPath)>` |
| Repository | `repository:<objectType>` |

Overlong keys use a digest form. Group memberships are never stored; the
subject keys of a request are the user key plus one key per group in the
token.

## Permissions

`permissionRelations` maps relations to permissions (`can_read`,
`can_update`, `can_delete`, `can_execute`, `can_manage`).
`liveObjects(kind, subjectKeys, permission)` selects every object of a kind
the subjects may use, as the union of:

- direct grants (`grantedObjects`),
- Submodels linked to a shell the subjects hold the permission on
  (`linkedSubmodels`, only read, update and execute, and only while the
  shell references the Submodel),
- every object of the kind for repository admins,
- objects derived from a source the subjects hold the permission on
  (`derivedObjects`, recursively: discovery entry → shell descriptor →
  shell).

`permissionCondition` is the correlated form for one object, so single
resources never scan a repository. All queries use the index
`ix_rebac_grant_permission (subject_key, object_type, relation)`.

## Recording state

Backends call the `RecordReBAC*` helpers of `rebac_state.go` inside the
transaction of a mutation. They are no-ops while ReBAC is disabled.

- `RecordReBACResourceCreated` makes an authenticated creator owner and
  records derivations of synchronized descriptors and discovery entries.
- `RecordReBACResourceDeleted` removes grants, invitations, links and
  derivations of the resource.
- `RecordReBACSubmodelReferencesRemoved` ends shell links whose reference is
  gone.
- `RecordReBACSubmodelCreatedWithShell` links Submodels created with a
  passport to its shell.

Create paths also fill a missing `administration.creator` before the
payload is persisted, so that the stored resource, the response, history
and synchronized descriptors carry the same value. `FillReBACCreator`
handles identifiables, and `FillMissingCreator` with
`ReBACCreatorReference` handles descriptors. The reference is an
`ExternalReference` with one `GlobalReference` key `<issuer>|<subject>`
(`common.FormatReBACPrincipal`). It is not filled while ReBAC is disabled,
for anonymous callers or under a `ReBACSource`, because derived resources
mirror their source. Update paths never call these helpers: the creator is
business data that clients may change or remove.

Ownership assigned at creation is part of the resource history; the audit
trail records access changes only.

## Management API

`RegisterManagementRoutes` mounts the `$access` sub-resources of the kinds a
service serves and the `/security/rebac` endpoints.
`ExemptManagementMutationRoutes` exempts them from the history mutation
guard, because access changes are not resource mutations. The routes sit
behind OIDC but outside ABAC route evaluation and authorize with
`can_manage` or administrator status.

Changes lock the object revision (`lockManaged`), check that the resource
still exists, authorize the caller **again under the lock**, compare
`If-Match`, apply the grant diff, append an audit event and bump the
revision in one transaction. The check before the transaction may be stale:
a revocation that commits while the change waits for the lock always wins.
Shell links also lock the linked shells, in the order of their
authorization UUIDs.

**Lock order.** A request that writes a shell and a Submodel, such as
`DELETE /shells/{id}/submodels/{id}`, locks the shell, then the Submodel and
only then access revisions. Every writer locks access revisions (`rebac_object_revision`)
before it touches invitation, grant or link rows. When it locks several
revisions, it locks Submodel revisions before shell revisions and each kind
in key order. Accepting an invitation therefore reads the invitation's
object first, locks its revision and only then consumes the invitation;
deleting a resource locks the revisions of the resource and all its element
paths first; and removing Submodel references locks the affected Submodels'
revisions, sorted, before it deletes their links. Access revisions of shells
and Submodels come before binary content and descriptor locks, so an
environment upload locks the revisions of all Submodels its shells stop
referencing up front. `LockSubmodels` creates missing revisions, so a
concurrent first access change waits as well. Keep this order in new code, or concurrent requests
deadlock. ETags have the form `"<revision>-<hash of the object key>"`, so the
ETag of one object never matches another.

`/effective` only answers `200` for a confirmed right. `abac-conditional`
means the ABAC formula was not evaluated for the resource; it never counts
as proof of access, so the endpoint never reveals existence.

## Audit trail

`Coordinator.audit` serializes writers with a transaction-scoped advisory
lock, reads the head hash, computes the event hash over a canonical JSON
document (version, id, time, type, actor, object, details, previous hash),
archives the event in the WORM store when evidence is enabled, and inserts
it. Element events carry their idShort path in `details`, because the object
key only contains a digest. When listing, `resolveAuditResources` adds the
current identifier of each object with one query per object type; this field
is not part of the hash.

`VerifyAuditRange` verifies a range after an optional checkpoint;
`VerifyAuditTrail` verifies the whole chain for the evidence verifier CLI.

## Reconciliation

`ReconcileOrphans` runs at every startup before the service becomes ready
and on `POST /security/rebac/admin/reconcile`. It deletes grants and
invitations of objects whose row is gone, links whose reference is gone, and
derivations whose object or source is gone. It only removes state.

## Extending ReBAC

### Covering a new route

1. Add the route to the matrix in `routes.go` with a `routeSpec`: the target
   (`targetResource`, `targetList`, `targetElement`, `targetSubmodelElements`,
   `targetJob`, `targetAggregate`), the resource kind and the required
   permission. Superpath routes also set `aasRelation`.
2. Make sure the backend applies the ABAC QueryFilter to its queries, so
   the grant predicate takes effect.
3. Routes that must stay ABAC-only belong to `isExcludedRoute`.

### Adding a resource kind

Released patches are never edited, because existing installations do not
run them again. Put all schema changes into the one new, unreleased patch of
your pull request under `database/patches/`, register it in
`cmd/basyxconfigurationservice/main.go` and update the schema version in
`internal/common/database.go`.

1. In that patch, add an `auth_uuid` column with a unique index to the
   table of the new kind, and extend the `object_type` checks of
   `rebac_grant` and the other `rebac_*` tables that list object types.
2. Define a `ResourceKind` in `store.go` (semantic kind, object type, table,
   route prefix and parameter, rows query) and add it to `AllKinds`.
3. Call the `RecordReBAC*` helpers in the create and delete transactions,
   and fill a missing administrative creator on creation if the kind
   carries `administration`.
4. Extend `ValidateRelation`.
5. Mount its `$access` routes through `RegisterManagementRoutes` in the
   service's `main.go`.

### Tests

- Unit tests live next to the code in `internal/common/security/rebac`.
- Integration tests in `internal/common/security/rebac/integration_tests`
  start PostgreSQL, Keycloak and the services with Docker Compose:

  ```bash
  go clean -testcache
  go test -v ./internal/common/security/rebac/integration_tests
  ```

- The example `examples/BaSyxReBACExample` has a smoke test (`smoke.sh`)
  against a running stack.
