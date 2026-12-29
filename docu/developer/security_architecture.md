# Security Architecture and Flow

This document describes how security is wired in the BaSyx Go components, including the architecture, request flow, and enforcement process. It reflects the current implementation in the codebase.

## Scope note

This document covers runtime API security (OIDC, claims handling, ABAC, and QueryFilter enforcement).

For build and release supply-chain security (image signing, provenance attestations, SBOM attestations, SPDX/CycloneDX release assets, and verification commands), see [SUPPLY_CHAIN_SECURITY.md](../security/SUPPLY_CHAIN_SECURITY.md).

For PostgreSQL-backed ABAC policy versions, management API behavior, and ABAC policy evidence, see [ABAC_POLICY_REPOSITORY.md](../security/ABAC_POLICY_REPOSITORY.md).

For the experimental relationship-based access control (ReBAC), which extends ABAC as a strict union, see [rebac/README.md](../security/rebac/README.md). Administrators find setup and operations in [rebac/administration.md](../security/rebac/administration.md).

For AAS Registry-specific `CREATE`, `UPDATE`, `READ`, `DELETE`, and status-code semantics, see [REGISTRY_SECURITY.md](../security/REGISTRY_SECURITY.md).

For history evidence deployment guidance and NIS2-relevant operator responsibilities, see [NIS2_HISTORY_EVIDENCE.md](../security/NIS2_HISTORY_EVIDENCE.md).

## High-level architecture

```mermaid
flowchart LR
  Client[Client]

  subgraph Service[BaSyx Service]
    Router[Chi router]
    OIDC[OIDC middleware\nverify issuer + optional audience + scopes]
    ClaimsMW[Optional claims middleware]
    ABAC[ABAC middleware\naccess model + QueryFilter]
    Ctrl[Controllers]
    Persist[Persistence + SQL builders]
    DB[(PostgreSQL)]
  end

  Rules[Access rules JSON\naccess-rules.json]
  PolicyDB[(ABAC policy tables)]
  Trust[OIDC trustlist\ntrustlist.json]
  Config[Service config\nconfig.yaml]

  Client --> Router --> OIDC --> ClaimsMW --> ABAC --> Ctrl --> Persist --> DB
  Trust --> OIDC
  Rules --> PolicyDB --> ABAC
  Config --> Router
  Config --> OIDC
  Config --> ABAC
```

## Request flow

```mermaid
sequenceDiagram
  autonumber
  participant C as Client
  participant R as Router
  participant O as OIDC
  participant M as Claims MW
  participant A as ABAC
  participant H as Controller
  participant P as Persistence
  participant D as PostgreSQL

  C->>R: HTTP request
  R->>O: OIDC middleware
  alt No Bearer token
    alt AllowAnonymous = true
      O-->>R: inject claims sub=anonymous
    else AllowAnonymous = false
      O-->>C: 401 Unauthorized
    end
  else Bearer present
    O->>O: verify issuer + optional audience
    O->>O: check required scopes
    alt verification failed
      O-->>C: 401 Unauthorized
    else verified
      O-->>R: claims in context
    end
  end

  R->>M: optional claims middleware
  M-->>R: claims enriched

  R->>A: ABAC middleware
  A->>A: map method+route -> rights
  loop for each rule in order
    A->>A: Gate0 ACCESS=DISABLED?
    A->>A: Gate1 rights match
    A->>A: Gate2 attributes satisfied
    A->>A: Gate3 objects/route match
    A->>A: Gate4 formula simplify
  end
  alt no rule matches
    A-->>C: 403 Forbidden
  else rule matches
    alt fully decidable
      A-->>R: allow (no QueryFilter)
    else residual conditions
      A-->>R: allow + QueryFilter
    end
  end

  R->>H: handler
  alt QueryFilter present
    H->>H: enforce on payload or result
  end
  H->>P: build SQL + apply QueryFilter
  P->>D: execute
  D-->>H: data / status
  H-->>C: response
```

## Where security is wired

- OIDC + ABAC middleware is applied by service entrypoints through the shared ABAC policy setup. Examples include:
  - AAS Environment: [cmd/aasenvironmentservice/main.go](../../cmd/aasenvironmentservice/main.go)
  - AAS Repository: [cmd/aasrepositoryservice/main.go](../../cmd/aasrepositoryservice/main.go)
  - Submodel Repository: [cmd/submodelrepositoryservice/main.go](../../cmd/submodelrepositoryservice/main.go)
  - AAS Registry: [cmd/aasregistryservice/main.go](../../cmd/aasregistryservice/main.go)
  - Submodel Registry: [cmd/submodelregistryservice/main.go](../../cmd/submodelregistryservice/main.go)
  - Discovery Service: [cmd/discoveryservice/main.go](../../cmd/discoveryservice/main.go)
  - Digital Twin Registry: [cmd/digitaltwinregistryservice/main.go](../../cmd/digitaltwinregistryservice/main.go)
  - AASX File Server: [cmd/aasxfileserverservice/main.go](../../cmd/aasxfileserverservice/main.go)
  - Concept Description Repository: [cmd/conceptdescriptionrepositoryservice/main.go](../../cmd/conceptdescriptionrepositoryservice/main.go)
- Core security logic lives in [internal/common/security](../../internal/common/security).
  - OIDC: [internal/common/security/oidc.go](../../internal/common/security/oidc.go)
  - ABAC engine: [internal/common/security/abac_engine.go](../../internal/common/security/abac_engine.go)
  - Route->rights mapping: [internal/common/security/abac_engine_methods.go](../../internal/common/security/abac_engine_methods.go)
  - Object/route matching: [internal/common/security/abac_engine_objects.go](../../internal/common/security/abac_engine_objects.go)
  - Attributes handling: [internal/common/security/abac_engine_attributes.go](../../internal/common/security/abac_engine_attributes.go)
  - Access model materialization: [internal/common/security/abac_engine_materialization.go](../../internal/common/security/abac_engine_materialization.go)
  - QueryFilter helpers: [internal/common/security/authorize.go](../../internal/common/security/authorize.go) and [internal/common/security/filter_helpers.go](../../internal/common/security/filter_helpers.go)

## Enablement rules

- Security is only active when ABAC is enabled in config. If `abac.enabled` is false, no OIDC or ABAC middleware is applied.
  - Example config: [cmd/aasregistryservice/config.yaml](../../cmd/aasregistryservice/config.yaml)
- OIDC uses the trustlist file to allow configured issuers and audiences.
  - Example trustlist: [cmd/aasregistryservice/config/trustlist.json](../../cmd/aasregistryservice/config/trustlist.json)
- Access rules are imported from the configured access model JSON into the PostgreSQL-backed ABAC policy repository when `abac.policyFileImport` requires it. Runtime authorization uses the active materialized DB policy.
  - Example rules: [cmd/aasregistryservice/config/access_rules/access-rules.json](../../cmd/aasregistryservice/config/access_rules/access-rules.json)
- For most services, the default startup file-import mode is `if_missing`: the JSON file is imported only when no active database-backed policy exists for the effective policy scope. If the JSON access-rule file should be the source of truth and overwrite existing policies on restart, set `abac.policyFileImport: always` or `ABAC_POLICY_FILE_IMPORT=always`. Digital Twin Registry is the current exception and defaults to `always`.
- DB-backed policy rows are isolated by service scope by default. Set `abac.policyScope` only when a deployment must split same-service instances or deliberately share one policy namespace.
- The protected ABAC management API under `/security/abac/**` is available only when `abac.enabled` and `abac.managementApi.enabled` are both true. Digital Twin Registry keeps this API disabled by default but can expose it through the same explicit opt-in. The OpenAPI/Swagger documentation follows the same condition.

## OIDC authentication

- OIDC provider verification supports configured providers that issue compact signed JWT bearer access tokens. Opaque OAuth tokens, token introspection, DPoP, and mTLS-bound access tokens are not supported.
- Issuer matching is exact. Tokens must pass signature, expiry, and configured audience checks before claims are exposed to ABAC.
- `audience` remains optional for compatibility with existing deployments. Omitting it skips the token audience (`aud`) check and logs a startup security warning. Configure it for production deployments.
- Standard OIDC discovery is loaded from `<issuer>/.well-known/openid-configuration`. Set `discoveryUrl` only when the provider exposes metadata at another URL; the metadata issuer must still match exactly and include `jwks_uri`.
- Required scopes are listed per provider in the trustlist. By default they are collected from `scope` and Entra ID's `scp` delegated-permission claim. Space-delimited strings and string arrays are accepted.
- Verified scopes are exposed to ABAC as `basyx.scopes`. Raw verified claims remain unchanged.
- Optional claim mappings expose provider-specific claims under the reserved `basyx.` namespace. Mapping sources are RFC 6901 JSON pointers.
- Tokens that already contain a `basyx.*` claim are rejected after verification to prevent canonical-claim spoofing. The rejected claim name is logged by the service.
- If the token is valid, claims are injected into the request context.
- The middleware adds time claims `CLIENTNOW`, `LOCALNOW`, and `UTCNOW` to support time-based ABAC formulas.
- AllowAnonymous is currently enabled by default in `SetupSecurityWithClaimsMiddleware`.

PostgreSQL-backed policy versions:
- [ABAC_POLICY_REPOSITORY.md](../security/ABAC_POLICY_REPOSITORY.md)
- [internal/common/security/abacpolicy](../../internal/common/security/abacpolicy)

Relevant code:
- [internal/common/security/oidc.go](../../internal/common/security/oidc.go)
- [internal/common/security/security.go](../../internal/common/security/security.go)

Example trustlist entry:

```json
{
  "issuer": "https://issuer.example",
  "audience": "basyx-api",
  "scopes": ["read"],
  "discoveryUrl": "https://issuer.example/custom/openid-configuration",
  "scopeClaims": ["/scope", "/scp"],
  "claimMappings": [
    { "target": "roles", "mode": "list", "sources": ["/roles", "/realm_access/roles"] },
    { "target": "clear", "mode": "scalar", "sources": ["/extension_clearance"] }
  ]
}
```

`list` mappings merge and deduplicate scalar strings and string arrays from all configured sources. `scalar` mappings use the first present primitive source and accept an array only when it has exactly one item. Tokens with invalid mapped claim shapes are rejected with `401`.

For exact role or entitlement checks, select a top-level claim with `CLAIM` or a nested claim with `CLAIMPATH`. `CLAIMPATH` is a non-empty RFC 6901 JSON Pointer. Compare scalar string claims with `$eq`; test exact membership in a string-array claim with `$contains`, with `CLAIMPATH` first:

```json
{ "$contains": [{ "$attribute": { "CLAIMPATH": "/realm_access/roles" } }, { "$strVal": "admin" }] }
```

When the first operand is `CLAIMPATH`, `$contains` performs exact, case-sensitive whole-element membership on a JSON string array. In every other accepted form it retains substring semantics. The example above cannot be satisfied by `administrator`, escaped delimiter text, or an `admin` value under an unrelated path. An empty array is false; mixed arrays, objects, nulls, and scalar values are indeterminate. The former `$in` form is no longer accepted. For mixed delegated and app-only tokens from one issuer, avoid mandatory trustlist `scopes` when app-only tokens do not carry delegated scopes; direct `CLAIMPATH` access requires no trustlist mapping.

Claim values keep their JWT JSON type. Uncast `CLAIM` and scalar `CLAIMPATH` comparisons require strings. Claim casts are strict: string, number, and Boolean casts accept only the corresponding JSON type, while hexadecimal, date-time, and time casts accept strings with the required lexical form. Values are never coerced from strings such as `"3"` or `"true"` into numbers or Booleans.

## ABAC authorization

The ABAC engine evaluates rules in order and either denies, allows, or allows with a QueryFilter.

Evaluation gates:
1. Map HTTP method + route to required rights (deny if no mapping).
   - Rights within one mapping entry are combined using logical OR (example: `PUT -> [CREATE, UPDATE]` means either right is sufficient).
   - Multiple matching mapping entries are also OR alternatives.
2. Check rights in rule ACLs.
3. Check subject eligibility from `ATTRIBUTES`; every declared `CLAIM` and `CLAIMPATH` must be present. Claim values are resolved and type-checked when their formula occurrence is evaluated. Anonymous requests require `GLOBAL=ANONYMOUS`.
4. Match object routes and descriptor objects.
5. Evaluate formula and simplify using claims and globals.

Outcomes:
- No match -> deny.
- Fully decidable true -> allow.
- Residual conditions -> allow + QueryFilter for downstream enforcement.
- False or indeterminate final formulas deny. `$not(indeterminate)` remains indeterminate; false dominates `$and`, true dominates `$or`, and otherwise an indeterminate operand makes the result indeterminate. A separately true ALLOW rule may still grant access.

CREATE authorization is evaluated against the staged resource or created subtree inside the transaction. UPDATE and PATCH authorization must be true for both the complete current state and the complete prospective state after applying the operation's replacement or merge semantics. Checks happen before commit, and denial rolls back model, binary, history, and evidence changes.

Fragment filters shape read responses. Internal mutation merge states and recorded history snapshots use complete persisted state, regardless of whether WORM evidence is enabled; write authorization and audit metadata still use the original request context. Because stored snapshots cannot be filtered, `$history` and historical DPP reads return `404 Not Found` when the caller's ABAC decision leaves a formula or fragment filter.

Submodel element metadata PATCH writes only the supplied metadata fields. It does not copy stored values or children into the write payload. Property and Range valueType changes read and convert the current value under transaction locks; authorization and metamodel checks run before commit.

Relevant code:
- [internal/common/security/abac_engine.go](../../internal/common/security/abac_engine.go)
- [internal/common/security/abac_engine_methods.go](../../internal/common/security/abac_engine_methods.go)
- [internal/common/security/abac_engine_objects.go](../../internal/common/security/abac_engine_objects.go)
- [internal/common/security/abac_engine_attributes.go](../../internal/common/security/abac_engine_attributes.go)
- [internal/common/security/abac_engine_materialization.go](../../internal/common/security/abac_engine_materialization.go)

## RIGHT -> Operational Verb -> HTTP method mapping

```mermaid
flowchart LR
  subgraph RIGHTS[RIGHT]
    direction TB
    R_UPDATE[UPDATE]
    R_CREATE[CREATE]
    R_READ[READ]
    R_VIEW[VIEW]
    R_EXECUTE[EXECUTE]
    R_DELETE[DELETE]
  end

  subgraph VERBS[Operational Verb]
    direction TB
    V_PATCH[Patch]
    V_PUT[Put]
    V_POST[Post]
    V_GETALL[GetAll]
    V_GET[Get]
    V_INVOKE[Invoke]
    V_DELETE[Delete]
  end

  subgraph HTTP[HTTP REST Method]
    direction TB
    H_PATCH[PATCH]
    H_PUT[PUT]
    H_POST[POST]
    H_GET[GET]
    H_DELETE[DELETE]
  end

  R_UPDATE --> V_PATCH
  R_UPDATE --> V_PUT
  R_CREATE --> V_PUT
  R_CREATE --> V_POST
  R_READ --> V_GETALL
  R_READ --> V_GET
  R_VIEW --> V_GETALL
  R_EXECUTE --> V_INVOKE
  R_DELETE --> V_DELETE

  V_PATCH --> H_PATCH
  V_PATCH --> H_PUT
  V_PUT --> H_PUT
  V_POST --> H_POST
  V_GETALL --> H_GET
  V_GETALL --> H_POST
  V_GET --> H_GET
  V_INVOKE --> H_POST
  V_DELETE --> H_DELETE
```

Notes:
- Multiple edges into the same HTTP method node indicate different endpoints can use the same HTTP method with different operational verb meaning.
- For each concrete endpoint + HTTP method combination, there is exactly one mapped operational verb.

## QueryFilter propagation

- QueryFilter is stored in request context after ABAC evaluation.
- Controllers can enforce it on payloads or results.
- Persistence helpers apply it to SQL queries and fragment projections.
- ABAC `FILTER`/`FILTERLIST` and query-endpoint `$filters` use the same QL
  expression and fragment-filter implementation; their casing identifies the
  source, not different semantics.
- ABAC filters are mandatory policy constraints. Request-query filters are
  ANDed with them, so callers can narrow policy-visible results but cannot widen
  them.
- Multi-stage persistence readers must carry the parent fragment's mask result
  into later reconstruction stages. Child or key filters may narrow a visible
  parent value, but fallback and reconstruction queries must neither load nor
  restore a parent value whose visibility flag is false.
- QueryFilter carries right-scoped formulas in `FormulasByRight` (for example, separate formulas for `CREATE` and `UPDATE`).
- `SelectPutFormulaByExistence(ctx, dataExists)` switches the active `Formula` for PUT upsert checks (create vs update).
- Existing-Submodel `PUT` applies the selected `UPDATE` formula to both the
  pre-mutation full-state read and the transactional readback. Fragment filters
  are not allowed to truncate these internal snapshots. A raw row that is not
  returned by either authorized read produces `403`, and the transaction is
  rolled back.

See [Query endpoints and ABAC rules use the same QL](query_language/architecture.md#query-endpoints-and-abac-rules-use-the-same-ql)
for the syntax mapping, evaluation order, and composition rules.

### Indexed fragment visibility

An indexed fragment filter restricts only the selected array position. For
example, a filter for `$aasdesc#specificAssetIds[0]` controls the visibility of
position `0`; it does not by itself restrict the other positions. A wildcard
filter such as `$aasdesc#specificAssetIds[]` applies to every position.

`MATCH` controls where the fragment condition is evaluated; it does not change
which positions the fragment targets. For example:

```json
{
  "FRAGMENT": "$aasdesc#specificAssetIds[]",
  "MATCH": true,
  "CONDITION": {
    "$eq": [
      { "$field": "$aasdesc#specificAssetIds[].name" },
      { "$strVal": "customerPartId" }
    ]
  }
}
```

Here the wildcard targets every `specificAssetIds` position, while
`MATCH: true` evaluates the condition against the row currently being
reconstructed. Only rows whose `name` is `customerPartId` are visible. If
`MATCH` is omitted or `false`, the condition has parent-level existential
semantics: one matching `specificAssetIds` row can make the condition pass for
all positions of that fragment, preserving the complete array. `MATCH: true`
therefore makes wildcard fragment filtering row-local; it does not turn the
wildcard into an indexed fragment.

Fragment filters are composed at rule boundaries:

- Within one rule, all applicable fragment restrictions are combined with
  logical AND. Equivalent `[0]` and `[]` entries in the same `FILTERLIST` must
  therefore both pass at position `0`.
- Across separate permitting rules, complete rule alternatives are combined
  with logical OR. Each alternative keeps its rule formula associated with its
  own fragment restrictions.

For example, consider two permitting rules whose formulas both pass. One rule
has `$aasdesc#specificAssetIds[] = false`; the other has
`$aasdesc#specificAssetIds[0] = false`. Position `0` is hidden because both rule
alternatives deny it. The other positions remain visible because the indexed
restriction does not apply to them.

When multiple permitting rules apply, a position is visible when at least one
rule permits that position and its applicable fragment restrictions pass. An
unrestricted position from an indexed rule must not make that rule unrestricted
at the indexed position itself. Wildcard and indexed filters therefore need to
retain their position-specific meaning when rule alternatives are combined.

## Formula enforcement gate

- `ShouldEnforceFormula(ctx)` is the single helper used by components to decide if formula-based ABAC checks must run.
- It returns `(false, nil)` when ABAC is disabled or when no `QueryFilter` is present.
- It returns an error when configuration is missing in context.
- It validates the invariant `Formula != nil => len(FormulasByRight) > 0` and returns an error when violated.
- Components must propagate helper errors as internal errors with component-specific error codes.

## Runtime context requirements

- Security-sensitive code paths must use context-aware methods and pass `ctx` through all checks.
- Do not use runtime fallback logic that bypasses context-based security decisions.
- Security-specific work should be scoped inside `if shouldEnforce { ... }` to avoid unnecessary overhead when formula checks are not required.

Relevant code:
- [internal/common/security/authorize.go](../../internal/common/security/authorize.go)
- [internal/common/security/filter_helpers.go](../../internal/common/security/filter_helpers.go)

Registry-specific operation semantics:
- [REGISTRY_SECURITY.md](../security/REGISTRY_SECURITY.md)

## Claims enrichment

- Digital Twin Registry injects a non-empty `Edc-Bpn` header into a request-local
  copy of the verified claims before ABAC. A missing or whitespace-only header
  does not create or overwrite a claim.
  - [internal/common/security/edc_bpn.go](../../internal/common/security/edc_bpn.go)
  - [cmd/digitaltwinregistryservice/main.go](../../cmd/digitaltwinregistryservice/main.go)

## Access model structure (high level)

Access rules define:
- DEFATTRIBUTES: reusable attribute sets (`CLAIM`, `CLAIMPATH`, `GLOBAL`, or `REFERENCE`).
- DEFOBJECTS: reusable route or descriptor object sets.
- DEFACLS: reusable rights and attribute bindings.
- DEFFORMULAS: reusable boolean expressions.
- rules: ordered rules that combine ACLs, objects, and formulas.

Attribute satisfaction follows these rules:

- An attribute list must contain at least one subject attribute: `CLAIM`, `CLAIMPATH`, or `GLOBAL=ANONYMOUS`.
- Every declared `CLAIM` and `CLAIMPATH` must be present before the rule can become active. A present `null`, object, or otherwise unusable value becomes indeterminate if a formula evaluates it with an incompatible operation.
- `REFERENCE` and date-time globals need not be repeated in `ATTRIBUTES`; operands are resolved from the formula context.
- `GLOBAL=UTCNOW` and `GLOBAL=LOCALNOW` come from the server's trusted clock and are available to authenticated and anonymous requests.
- `GLOBAL=CLIENTNOW` comes from the verified access-token claim with the same name. It is unavailable when that claim or access token is absent.
- A list containing only date-time globals does not satisfy the attribute gate.

Object coverage follows these BaSyx rules:

- An `IDENTIFIABLE` `$aas` object covers AAS data endpoints, including asset
  information and Submodel references. It does not cover Submodel data below
  `/shells/{aasIdentifier}/submodels/...`.
- Nested AAS Environment Submodel routes require a dedicated grant, such as an
  explicit `$sm` object; element-specific access can instead use an explicit
  `$sme` object. An explicitly matching `ROUTE` remains a route-level grant.
- A Submodel superpath (`/shells/{aasIdentifier}/submodels/...`) additionally
  requires access to the enclosing shell: `READ` for every operation, and
  `UPDATE` for `PUT` and `DELETE` of the Submodel, which add or remove the
  shell's Submodel reference. The shell is checked with the `$aas` and `ROUTE`
  rules of `/shells/{aasIdentifier}` and their formulas; the Submodel and its
  elements keep the formulas of the superpath rules. Without a matching shell
  rule the request is answered with `403`, and a shell excluded by a formula
  is answered with `404`. ReBAC grants on the shell still apply.
- Superpath checks keep each allow rule's formula and filters together. After
  resolving caller attributes, shell checks accept `$aas` fields, while
  Submodel and element checks accept `$sm` and `$sme` fields. A rule whose
  remaining formula or an applicable filter condition refers to another model
  resource is excluded from that check as a complete grant alternative.
  Filters targeting a different resource remain irrelevant to that backend.
  Mixed-resource formulas are not split or weakened. Formula-free and
  caller-attribute-only `ROUTE` grants continue to match the original
  superpath. This scoping does not change query endpoint authorization.
- DELETE and Submodel superpath PATCH operations return no model fragments.
  Their initial and derived authorization checks omit `FILTER` and
  `FILTERLIST` response masks, including during the enclosing shell check.
  The required rights, `FORMULA` conditions, and ReBAC resource grants still
  apply.
- An `IDENTIFIABLE` `$sm` object covers the Submodel and its Submodel Elements.
- A `$sme` `REFERABLE` covers the named element and all descendants at segment
  boundaries. For example, `Metrics` covers `Metrics.Temperature`, but not
  `MetricsPrivate`. This descendant behavior is an intentional BaSyx policy
  semantic. [IDTA Part 4 v3.1](https://github.com/admin-shell-io/aas-specs-security/blob/v3.1.0/documentation/IDTA-01004/modules/ROOT/pages/access-rule-model.adoc)
  defines Referable as a designated object but does not define descendant
  inheritance.
- A `FRAGMENT` object covers only its named element path and field fragment;
  it does not inherit the Referable subtree behavior.

### ROUTE matching

ABAC matches `ROUTE` objects against a canonical form of the request path. The
path is split at the separators the router sees, each segment is decoded once,
and only `%` and `/` inside a segment are encoded again, as `%25` and `%2F`.
Every request therefore has exactly one spelling, and a slash inside a value
never acts as a separator.

| Client sends | ABAC matches |
| --- | --- |
| `/v1/dpps/urn:x%2Fp1/elements/a` | `/v1/dpps/urn:x%2Fp1/elements/a` |
| `/submodels/abc/submodel-elements/List%5B0%5D` | `/submodels/abc/submodel-elements/List[0]` |
| `/v1/dpps/a%25b` | `/v1/dpps/a%25b` |

Write `ROUTE` values in the same notation:

- `/` is always a path separator.
- A slash inside a value is written `%2F`, a percent sign inside a value `%25`.
  Every other character is written as plain text. `%` is not allowed in any
  other form.
- `*` matches any characters, including separators. It never stops inside
  `%2F` or `%25`. In routes mapped from `IDENTIFIABLE`, `REFERABLE` and
  `DESCRIPTOR` objects, `**` matches any characters and `*` the characters of
  one segment.
- `.` and `..` segments and empty segments are not allowed. A trailing `/` is
  ignored.
- A route must not start or end with whitespace. Both JSON forms,
  `{"ROUTE": "..."}` and `{"ROUTE": {"Route": "..."}}`, keep the route exactly
  as written.

| Target | `ROUTE` |
| --- | --- |
| Passport `urn:x/p1` | `/v1/dpps/urn:x%2Fp1` |
| Identifier `a%b` | `/v1/dpps/a%25b` |
| Identifier containing the text `%2F` | `/v1/dpps/a%252Fb` |

Routes are validated and compiled when a policy is loaded, from a file or from
the policy repository. A policy with an invalid route does not load. ABAC
rejects requests whose path contains `.` or `..` segments (also when encoded),
empty segments or control characters with `400` before authorization and
routing. Submodel and AAS element endpoints decode the `idShortPath` once and
reject it with `400` unless it is a valid idShortPath: idShorts joined by `.`
with numeric list indices, each idShort starting with a letter and containing
only letters, digits, `_` and `-`. A valid idShortPath contains neither `/` nor
`%`, so the element the endpoint reads is exactly the one ABAC checks.

Query authorization derives Submodel and element coverage from `ROUTE` values
only for these shapes, relative to the base path; any other shape grants no
coverage in queries:

```text
*   /*   /query/submodels   /submodels   /submodels/{REP}
/submodels/{SM}[/**]   /submodels/{SM}/{REP}
/submodels/{SM}/submodel-elements[/{REP}]
/submodels/{SM}/submodel-elements/{EP}[/**]
/shells/{AAS}/submodels/{SM}...   (same suffixes, limited to that AAS)

SM, AAS  base64url identifier, as written, or * or **
EP       idShorts joined by "." with numeric list indices, as written, or * or **
REP      $metadata | $value | $reference | $path
```

### Rules on list positions

A rule that names a list position, such as the route
`.../submodel-elements/Files[1]` or the fragment `$sme.Files[1]`, applies to
whichever item is at that position. It does not follow the item. Deleting
`Files[0]` moves the later items up by one, so the item that was at `Files[1]`
is then covered by the rules for `Files[0]`. A caller who may delete and read
`Files[0]` can read it afterwards, even if `Files[1]` was denied. Item values
and File attachments behave the same way.

Do not use positions to protect single items of a list that callers can change.
Write the rule for the whole list, with a `$sme` `REFERABLE` for `Files` or the
filter fragment `$sme.Files`. Both include all items. The route
`.../submodel-elements/Files` matches only requests to the list itself, not to
`Files[1]`, but reading the list still returns its items. You can also keep the
protected items in a separate list or Submodel. ReBAC grants on list items also
follow the position, see the [sharing API](../security/rebac/sharing-api.md).

### Environment upload and serialization

The AAS Environment's `POST /upload` and `GET /serialization` accept existing
`IDENTIFIABLE` grants for `$aas`, `$sm`, and `$cd`. Concrete IDs and `"*"` use
the same policy grammar as the repository endpoints. An additional `ROUTE`
grant is not required. For example, this rule permits exporting one Submodel,
including its elements, for the named authenticated subject:

```json
{
  "ACL": {
    "ATTRIBUTES": [{ "CLAIM": "sub" }],
    "RIGHTS": ["READ"],
    "ACCESS": "ALLOW"
  },
  "OBJECTS": [{ "IDENTIFIABLE": "$sm(\"urn:example:submodel:1\")" }],
  "FORMULA": {
    "$eq": [{ "$attribute": { "CLAIM": "sub" } }, { "$strVal": "reader-subject" }]
  }
}
```

`$sm("*")` covers only Submodels, never shells or ConceptDescriptions. A shell
grant does not grant access to referenced Submodel contents. Standalone
`REFERABLE`, `FRAGMENT`, and `DESCRIPTOR` grants do not grant environment
import/export access. Existing `FILTER` and `FILTERLIST` conditions still
filter contained elements and fields; no separate element grants are required
for a permitted Submodel. Explicit matching `ROUTE` grants remain alternatives
and can intentionally grant broader access.

The standalone AAS, Submodel and Concept Description Repositories serve
`GET /serialization` with the same authorization. Each one evaluates its own
access rules for all three object types, also for the types it does not store.
A broad rule therefore exposes the data of the other repositories: a `READ`
grant on `ROUTE "*"` in the Concept Description Repository allows exporting
every shell and Submodel through its `/serialization`. A repository whose
rules have no grant for a type refuses requested objects of that type and
leaves out ConceptDescriptions it cannot read. Give every repository that
serves `/serialization` the same rules for `$aas`, `$sm`, and `$cd`, and
review existing `ROUTE` grants before upgrading. Without ABAC,
`/serialization` on any repository exports every shell and Submodel whose
identifier the caller knows and every ConceptDescription they reference, so enable ABAC on repositories that callers can
reach or block `/serialization` at the ingress.

Serialization applies `READ` formulas and filters before encoding JSON, XML,
or AASX. Requests must explicitly select at least one AAS or Submodel ID;
an omitted ID list selects no objects of that type. ConceptDescriptions are
included by default, but only those referenced directly or indirectly by the
selected Submodels that the caller can read. An explicitly requested missing
or invisible AAS or Submodel aborts the export with 404; it is not silently
omitted. A caller with no matching
entry permission receives 403. AASX binary parts are drawn from visible
objects and visible file/thumbnail references and use the existing streaming
authorization checks. Packaging must not restore missing or filtered references
from stored binary metadata. The supported filter paths remain unchanged;
this feature does not add thumbnail-specific filter syntax.

Upload enforces `CREATE` or `UPDATE` according to actual object existence in
the upload transaction. Existing and prospective states must satisfy the
selected formula. Read filters do not turn an uploaded replacement into a
partial update. Attachments and thumbnails also select their write right by
the existence of their binary content and retain their transaction checks.
Denied writes return 403, including denials returned by registry-sync wrappers.
Import runs in one transaction, in this order: ConceptDescriptions, Submodels,
shells, then AASX binary parts. A denial rolls back everything written before
it, so a rejected upload stores nothing.

`POST /upload-async` uses the same grants: the request is authorized like
`POST /upload`, and the background import runs with that authorization.
Reading `GET /upload-async/status/{handleId}` and
`GET /upload-async/result/{handleId}` needs `READ` on those routes, and the
handle is bound to the uploader, so another principal receives 404. With
security enabled, unauthenticated requests to `/upload-async` are rejected
with 401.

ReBAC remains an alternative to ABAC for each resource, including when ABAC
only allows a different type. Security-disabled requests and trusted startup
preconfiguration imports retain their existing behavior.

Validation invariants enforced by the current implementation:
- Rule-level one-of:
  - exactly one of `ACL` or `USEACL`
  - exactly one of `FORMULA` or `USEFORMULA`
  - exactly one of `OBJECTS` or `USEOBJECTS`
- ACL one-of:
  - exactly one of `ATTRIBUTES` or `USEATTRIBUTES`
- Filter validation:
  - `FILTER` (single) and `FILTERLIST` (multiple) are both supported
  - each filter entry must define `FRAGMENT`
  - each filter entry must define exactly one of `CONDITION` or `USEFORMULA`
  - optional `MATCH` boolean defaults to `false`; when explicitly `true`, filter evaluation is row-local for every supported fragment, including nested arrays
  - request query filters use the equivalent lowercase `"$match": true`; neither form is enabled implicitly for array-ended fragments
- Reference resolution:
  - `USEACL`, `USEATTRIBUTES`, `USEFORMULA`, and `USEOBJECTS` are resolved during model materialization at startup
  - unknown references fail fast (`... not found`)
  - `USEOBJECTS` also rejects empty references and circular references
- Parsing strictness:
  - unknown JSON fields are rejected (`DisallowUnknownFields`)
  - object identifiers in `OBJECTS` use the strict `ObjectItem` grammar (ROUTE / IDENTIFIABLE / REFERABLE / FRAGMENT / DESCRIPTOR forms)

Example file:
- [cmd/aasregistryservice/config/access_rules/access-rules.json](../../cmd/aasregistryservice/config/access_rules/access-rules.json)

## Testing and security environments

- Security-focused tests use dedicated access rules and identity-provider configs under the service-specific security test folders.
  - Example: [internal/aasregistry/security_tests](../../internal/aasregistry/security_tests)
  - Example: [internal/discoveryservice/security_tests](../../internal/discoveryservice/security_tests)
- Tests that intentionally run without ABAC enforcement must provide explicit config context with ABAC disabled.
- Production/runtime code must not inject ABAC-disabled fallback config to compensate for missing context.

## Operational checklist

- Enable ABAC in config and set the access model path.
- Configure the trustlist with issuer, audience, and required scopes. Treat an omitted audience as a legacy compatibility mode.
- Confirm route-to-rights mapping covers all endpoints used by the service.
- Validate the access rules against the intended claims and objects.
- Choose `abac.policyFileImport` deliberately. Use `always` when the JSON file is the source of truth and should overwrite the active DB policy at startup; use `if_missing` when the database-managed policy should survive restarts; use `never` when an active DB policy is mandatory.
- Use `abac.policyScope` deliberately. Sharing a scope across services with different routes can make one service's policy incomplete or unsafe for another service.
- Enable `abac.managementApi.enabled` only for services where runtime policy administration is required. For Digital Twin Registry, remember that startup file import defaults to `always`; if multiple DTRs share the default policy scope with different files, later startups can supersede earlier active policies. Protect `/security/abac/**` with admin-only ABAC rules.
- Restarting is no longer the only update path when the management API is enabled; staged rule edits still require explicit activation before they affect authorization.
