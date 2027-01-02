# AAS API v3.2 User Guide

This guide summarizes the user-visible AAS API v3.2 changes in the BaSyx Go components.

The most important additions are:

- Historical reads for AAS and Submodels.
- Recent-change feeds for AAS, Submodels, and Concept Descriptions.
- Timestamp filters for AAS and Submodel descriptor list endpoints.
- Signed AAS and Submodel reads.
- The new `Batch` value for `AssetKind`.
- Extended administrative timestamp fields used by recent-change filters.

Endpoint examples below are written relative to the service base path. If your service uses a context path such as `/api/v3`, prefix the paths with that context path.

## Endpoint Availability

Implemented history, recent-change, and signing endpoints:

- AAS Repository: `GET /shells/$recent-changes`
- AAS Repository: `GET /shells/{aasIdentifier}/$history`
- AAS Repository: `GET /shells/{aasIdentifier}/$signed`
- Submodel Repository: `GET /submodels/$recent-changes`
- Submodel Repository: `GET /submodels/{submodelIdentifier}/$history`
- Submodel Repository: `GET /submodels/{submodelIdentifier}/$signed`
- Concept Description Repository: `GET /concept-descriptions/$recent-changes`
- AAS Registry and Digital Twin Registry: `createdFrom` and `updatedFrom` filters on `GET /shell-descriptors`
- Submodel Registry: `createdFrom` and `updatedFrom` filters on `GET /submodel-descriptors`
- AAS Environment: exposes the corresponding AAS, Submodel, Concept Description, and descriptor list endpoints through the composed service.

Additional compatibility endpoint:

- Submodel Repository and AAS Environment: `GET /submodels/{submodelIdentifier}/$value/$signed`

Environment import and export:

- AAS Environment `/serialization`, `/upload` and `/upload-async` are implemented; see [Environment Serialization](#environment-serialization) and [Environment Upload](#environment-upload).
- The standalone AAS, Submodel and Concept Description Repositories also serve `/serialization`; `/upload` and `/upload-async` are only available on the AAS Environment.

## History Configuration

History behavior is controlled through lightweight, vendor-neutral configuration. Versioning is opt-in: `history.mode` defaults to `off`.

When `history.mode` is `api` or `audit`, `GET /description` lists the history profiles of the service, so clients can detect that `$history` returns versions: `https://admin-shell.io/aas/API/3/2/AssetAdministrationShellRepositoryServiceSpecification/SSP-006` (AAS Repository and AAS Environment) and `https://admin-shell.io/aas/API/3/2/SubmodelRepositoryServiceSpecification/SSP-007` (Submodel Repository and AAS Environment). With `off`, the profiles are absent.

Environment variables:

- `BASYX_HISTORY_MODE`: `off`, `api`, or `audit`. Default is `off`.
- `BASYX_HISTORY_RETENTION_DAYS`: must remain `0`. Automatic cleanup is not implemented yet.
- `BASYX_HISTORY_FULL_SNAPSHOT_INTERVAL`: `1` stores every PostgreSQL history row and WORM mutation event as a complete snapshot when its sink is enabled. Values greater than `1` store one full checkpoint followed by up to `N-1` RFC 6902 diffs, with earlier checkpoints when a diff is not smaller than its snapshot.
- `BASYX_HISTORY_IMMUTABILITY`: `none` or `postgres_guarded`. Default is `none`.
- `BASYX_AUDIT_IDENTITY_MODE`: `none`, `minimal`, or `extended`. `minimal` stores request/correlation headers, authenticated OIDC subject/issuer/client id when available, ABAC allow metadata, operation, endpoint, and method. `extended` also stores trusted source IP, user agent, policy hash, and deterministic rule ids where available.
- `BASYX_HISTORY_EVIDENCE_ENABLED`: `true` enables fail-closed WORM mutation evidence. It may be combined with any history mode, including `off`; mutating requests fail when required evidence cannot be stored.
- `BASYX_HISTORY_EVIDENCE_PROVIDER`: `s3` for the S3-compatible evidence backend.
- `BASYX_HISTORY_EVIDENCE_BUCKET`, `BASYX_HISTORY_EVIDENCE_PREFIX`, `BASYX_HISTORY_EVIDENCE_REGION`, `BASYX_HISTORY_EVIDENCE_ENDPOINT`: object-store target settings. `endpoint` is useful for MinIO tests.
- `BASYX_HISTORY_EVIDENCE_ACCESS_KEY_ID`, `BASYX_HISTORY_EVIDENCE_SECRET_ACCESS_KEY`, `BASYX_HISTORY_EVIDENCE_SECRET_KEY`, `BASYX_HISTORY_EVIDENCE_PATH_STYLE`: optional S3-compatible credentials and path-style addressing. `BASYX_HISTORY_EVIDENCE_SECRET_KEY` is a supported alias for the secret access key.
- `BASYX_HISTORY_EVIDENCE_RETENTION_MODE`, `BASYX_HISTORY_EVIDENCE_RETENTION_DAYS`: required object-lock retention settings when evidence is enabled, such as `governance` plus a positive day count.
- `BASYX_HISTORY_EVIDENCE_WRITE_TIMEOUT_SECONDS`: timeout for synchronous WORM writes while the PostgreSQL transaction is open. Default is `10`.
- `BASYX_HISTORY_EVIDENCE_SIGNING_PRIVATE_KEY_PATH`: optional manifest signing key. When empty, evidence signing can use `jws.privateKeyPath`.
- `BASYX_HISTORY_EVIDENCE_SIGNING_PUBLIC_KEY_PATH`: optional trusted RSA public key for signed manifest verification.
- `BASYX_HISTORY_EVIDENCE_SIGNING_REQUIRED`: when `true`, verifier tooling rejects missing or unsigned manifests unless a signed manifest verifies with the configured public key.
- `BASYX_HISTORY_INTEGRITY_ANCHOR_PROVIDER`: must remain `none` in this release. Ledger/timestamping providers are reserved for later work.

Equivalent YAML:

```yaml
history:
  mode: off
  retentionDays: 0
  fullSnapshotInterval: 1
  immutability: none
  auditIdentityMode: none
  evidence:
    enabled: false
    provider: none
    bucket: ""
    prefix: basyx-history-evidence
    region: us-east-1
    endpoint: ""
    accessKeyId: ""
    secretAccessKey: ""
    pathStyle: false
    retentionMode: ""
    retentionDays: 0
    writeTimeoutSeconds: 10
    signing:
      privateKeyPath: ""
      publicKeyPath: ""
      required: false
  integrityAnchor:
    provider: none
```

Mode semantics:

- `off`: new history writes are skipped. Existing history rows remain readable.
- `api`: functional AAS v3.2 history behavior for API consumers.
- `audit`: the same runtime snapshot writes as `api`, intended for audit-oriented deployments where guarded storage is configured explicitly.

Evidence is independent from PostgreSQL history:

| `history.mode` | `history.evidence.enabled` | Result |
| --- | --- | --- |
| `off` | `false` | Current state only. |
| `api` or `audit` | `false` | PostgreSQL history only. |
| `off` | `true` | Canonical WORM mutation chain only; PostgreSQL history payload tables do not grow. |
| `api` or `audit` | `true` | One PostgreSQL history row and the same canonical WORM mutation artifact. |

`history.fullSnapshotInterval` controls WORM checkpoints in every evidence-enabled combination. A diff is replaced by a snapshot when its canonical representation would not be smaller.

Current implementation status:

- Runtime history rows are append-only, hash-chained event rows in `api` and `audit` mode.
- Schema migration installs PostgreSQL guard triggers. `postgres_guarded` enables them at service startup. When enabled, `UPDATE`, `DELETE`, and `TRUNCATE` on history metadata and payload tables fail with `history tables are append-only`.
- History and evidence rows are stored under the exact identifier. Earlier versions removed outer spaces, so `urn:a` and `urn:a ` shared one chain. Their rows stay under `urn:a`; the verifier finds them with that value. `$history` returns `404` where such a row belongs to the other identifier. If partial updates were recorded while both existed and evidence was off, send one full `PUT` per resource so that the next version starts from its live state. With evidence on, a resource whose chain ends with an event of the other identifier still rejects writes with `HISTORY-EVIDENCE-PREVIOUS-MISMATCH`.
- When WORM evidence is enabled, each acknowledged mutation synchronously stores a history-independent `mutation_event` artifact in S3-compatible object storage. It contains a snapshot or diff, `effective_diff`, a per-entity evidence sequence, and an evidence hash chain. PostgreSQL history identifiers and row hashes are linked only in the receipt catalog when history is also enabled.
- `cmd/historyevidenceverifier -mutation` verifies and reconstructs the WORM chain against an independently retained terminal event hash, including required binary-reference and immutable-binary receipts. The command reads committed object locators and receipts from the PostgreSQL evidence catalog, so that catalog must be included in backup and recovery procedures. Existing v1 `history_event` manifests and recovery catalogs remain supported for previously stored evidence.
- `external_anchor`, non-zero `retentionDays`, and non-`none` integrity anchor providers currently fail fast during configuration loading. External anchoring remains future-compatible and optional.
- Audit metadata is populated when `history.auditIdentityMode` is `minimal` or `extended` and request/OIDC/ABAC metadata is available. BaSyx preserves valid `X-Request-ID` and `X-Correlation-ID` values from clients or trusted ingress and generates defaults when they are missing or invalid. These identifiers are stored in traceable HTTP history rows but are not treated as authenticated identity data. Anonymous/local requests remain valid with empty actor identity fields.
- BaSyx provides technical controls that can support NIS2-aligned integrity, auditability, traceability, recovery, and tamper-detection requirements when deployed and operated correctly. Enabling the feature does not by itself make an operator NIS2 compliant.

Guarded PostgreSQL mode protects against normal accidental or unauthorized mutations through the application database user. PostgreSQL superusers or operators with permissions to alter triggers/functions can still bypass or remove this protection. Stronger tamper and recovery evidence comes from independent mutation artifacts in S3-compatible WORM storage such as AWS S3 Object Lock. Signed PostgreSQL history manifests remain available for legacy v1 evidence. MinIO Object Lock is useful for tests and local examples, but production deployments should use an operated WORM-capable object store with versioning and retention policy controls.

WORM mutation artifacts provide recoverability for acknowledged writes while evidence is enabled. With `fullSnapshotInterval: 5`, recovery starts from the latest WORM snapshot and replays up to four WORM diffs. Use `fullSnapshotInterval: 1` when each mutation must be independently recoverable as a full snapshot. `effective_diff` remains the attribution trail even when the stored payload is a checkpoint. Recovery exports verified JSON; PostgreSQL restore remains an operator-controlled action.

The guard switch is database-wide. Configure all BaSyx services that share one database with the same history immutability mode. Runtime services may enable guarded mode, but normal service startup cannot disable an enabled database guard. A service configured as unguarded fails during startup when it encounters an already-enabled database guard. Disabling guarded mode is an explicit operator maintenance action.

See `examples/BaSyxHistoryAuditGuardedExample` for a Docker Compose setup with audit history and `postgres_guarded` enabled.

Example evidence publication:

```sh
go run ./cmd/historyevidenceverifier \
  -config ./config.yaml \
  -table submodel_history \
  -identifier 'https://example.com/submodels/1' \
  -from 1 \
  -to 25 \
  -write
```

Example verification against a stored manifest object:

```sh
go run ./cmd/historyevidenceverifier \
  -config ./config.yaml \
  -table submodel_history \
  -identifier 'https://example.com/submodels/1' \
  -from 1 \
  -to 25 \
  -manifest-object-key '<object-key-from-receipt>' \
  -manifest-sha256 '<expected-sha256>' \
  -require-signed-manifest
```

Example recovery catalog export and verified WORM recovery:

```sh
go run ./cmd/historyevidenceverifier \
  -config ./config.yaml \
  -table submodel_history \
  -identifier 'https://example.com/submodels/1' \
  -from 1 \
  -to 25 \
  -catalog-export \
  -out ./submodel-history-recovery-catalog.json
```

```sh
go run ./cmd/historyevidenceverifier \
  -config ./config.yaml \
  -table submodel_history \
  -identifier 'https://example.com/submodels/1' \
  -from 1 \
  -to 25 \
  -recover \
  -recovery-catalog ./submodel-history-recovery-catalog.json \
  -out ./submodel-history-recovered.json
```

The verifier and recovery modes print machine-readable JSON and exit non-zero when critical findings are present, which makes them suitable for cron jobs, Kubernetes CronJobs, or alerting wrappers. See [NIS2 history evidence guidance](../security/NIS2_HISTORY_EVIDENCE.md) for deployment responsibilities.

Independent evidence verification or reconstruction uses evidence sequences rather than PostgreSQL `history_id` values:

```sh
go run ./cmd/historyevidenceverifier \
  -config ./config.yaml \
  -mutation \
  -table submodel_history \
  -identifier 'https://example.com/submodels/1' \
  -from 1 \
  -to 25 \
  -expected-head-hash '<independently-retained-event-hash-for-sequence-25>'
```

Add `-recover` to include the reconstructed terminal snapshot in the report. The terminal event hash, change type, deletion state, operation time, and audit context make deleted-state recovery explicit. Verification fails if the requested terminal sequence, its event hash, or live WORM retention check does not match the independently retained expectation.

The expected pair of terminal evidence sequence and event hash is a trust anchor. Export it after a successful verification and retain it outside the BaSyx PostgreSQL database, for example in a protected monitoring, SIEM, or evidence-preservation system. Later checks must use the previously retained value before advancing that value to a newer successfully verified head. Reading the expected hash from the database being verified cannot detect a database attacker who removed the same tail from both catalog tables. The first retained value is a trust-on-first-use baseline and must be established through an operator-controlled process.

## Environment Serialization

`GET /serialization` on the AAS Environment and on the standalone AAS, Submodel and Concept Description Repositories serializes only the identifiables that the request names explicitly:

- `aasIds` selects Asset Administration Shells and `submodelIds` selects Submodels. Requesting an AAS does not add its Submodels; list them in `submodelIds`.
- At least one `aasIds` or `submodelIds` value is required. A request without identifiers is rejected with `400`.
- `includeConceptDescriptions` (default `true`) adds the Concept Descriptions that the serialized Submodels reference directly or indirectly. Every reference in a serialized Submodel or in an included Concept Description counts when its first key is a `ConceptDescription` or `GlobalReference` key, for example `semanticId`, `supplementalSemanticIds`, the `semanticIdListElement` inherited by list children, `valueId`, `isCaseOf`, and IEC 61360 `unitId` and `valueList` entries. Referenced Concept Descriptions that do not exist or that the caller may not read are omitted.

The standalone repositories read shells, Submodels and Concept Descriptions from the BaSyx database they share, so any of them returns the same serialization. All repositories of a deployment must use the same database; this is already required for Submodel superpaths and registry synchronization. Scale read load with `postgres.reader` replicas instead of separate databases.

The response is generated one identifiable at a time into bounded staging storage before it is sent. Memory use therefore depends on the largest single identifiable, not on the number of requested identifiables or the database size. The staged JSON, XML, or AASX specification part is limited by `general.aasxMaxPartExpandedSizeBytes`, and AASX packages are additionally limited by the other AASX limits; larger serializations are rejected with `413`. The identifiers of referenced Concept Descriptions are tracked for deduplication until the serialization ends and are limited to an estimated 16 MiB per request, which allows well over 100,000 distinct references; requests that reference more are also rejected with `413`.

## Environment Upload

`POST /upload` on the AAS Environment imports an AASX, JSON or XML environment in one transaction. Every Concept Description, Submodel and Asset Administration Shell, the AASX thumbnails and supplementary files, and the registry descriptors synchronized for them are stored, or none of them is. A rejected upload returns the status of the failure, and its message names the rejected resource or package part and states that nothing was stored.

`POST /upload-async` accepts the same multipart payload and imports it as an asynchronous operation with the semantics of the AASX File Server's `POST /packages-async`:

- An unsupported format is rejected with `415` and exhausted execution capacity with `429`, before an operation is created. Otherwise the response is `202` with an operation handle and a `Location` header pointing to the status.
- `GET /upload-async/status/{handleId}` returns `200` with `executionState` `Running` while the import runs, and `302` to the result afterwards.
- `GET /upload-async/result/{handleId}` returns the `BaseOperationResult`: `Completed` with `success` `true`, or `Failed` with `success` `false` and the messages the synchronous upload returns for the same failure. Nothing from a failed upload is stored.
- The handle is bound to the uploader. With security enabled, the request must be authenticated, and only the uploader can read the status and result. Results are retained for 15 minutes after the operation ends, and an import must finish within 15 minutes.

## Internal Attachments And Thumbnails

Internal File SME attachments and default thumbnails use model values of the form `/aasx/files/<opaque-token>/<safe-filename>`. This is a logical AASX package-part path, not an HTTP endpoint. Upload, download, replacement, and deletion continue to use the standardized attachment and thumbnail endpoints; no `/aasx/files/...` route is exposed. Upload filenames must be one safe path segment and may contain at most 255 UTF-8 bytes. This is a byte limit, so a filename containing multibyte characters may contain fewer than 255 characters.

BaSyx preserves a valid, specific content type declared by the current upload instead of replacing it with byte-sniffing results. MIME resolution uses the first valid non-generic current declaration, a specific byte-sniffed type, the filename extension, a valid generic current declaration, and finally `application/octet-stream`, in that order. Multipart attachment uploads use the file part's content type as the current declaration. AASX imports order current declarations as the File SME content type followed by the supplementary package-part content type. Existing File SME metadata is consulted only when those current declarations are missing, invalid, or limited to the `application/octet-stream` placeholder. This prevents stale metadata from overriding a current `text/plain`, XML, or ZIP declaration while preserving structured text formats such as IFC (`application/x-step`), CSV (`text/csv`), and SVG (`image/svg+xml`) that byte sniffers can otherwise classify as plain text or XML.

Every successful upload receives a new opaque token, including same-name replacements. A PUT or PATCH that replaces the elements of a Submodel or of a collection, list or entity, and moves a File SME to another idShortPath while sending its unchanged `/aasx/files/...` value, keeps the attachment and its token. In such a write the attachment is handed over only when its File is deleted or gets another value in the same request, and only to a File whose stored value changes to the handed-over value; a File that changes its value to the value of a File that keeps it is stored without a value. If several File SMEs send a handed-over value, the one at the old idShortPath receives it, otherwise the first idShortPath in byte order, and the others are stored without a value. With ABAC or ReBAC enabled, a PUT or PATCH that gives an attachment another idShortPath or idShort returns 403 when the caller's READ access to the Submodel depends on element names, or when the caller holds a ReBAC grant on one of its elements. The check uses the rules and grants at the time of the write, not invitations that are accepted later. Writes outside such a replace never hand an attachment over: a File SME written by a PUT or PATCH of the File SME itself, an element or Submodel `$value` PATCH, or a POST is stored without a value when it sends the value of another File SME in the same Submodel, and the POST response omits that value. File SMEs that already hold such a value keep it until their value changes. A changed or removed value releases the attachment. Payloads are deduplicated globally by SHA-256 plus byte length across attachments and thumbnails, while authorization always resolves through the owning AAS, thumbnail, or File SME. Tokens, hashes, PostgreSQL OIDs, WORM object keys, versions, and deduplication outcomes are never lookup authorities or public API metadata. `general.uploadMaxSizeBytes` bounds both the HTTP request and the streamed binary content written to PostgreSQL.

When evidence is enabled, canonical bytes are streamed once to content-addressed WORM storage. The owning mutation hash commits the binary digest, size, filename, content type, managed path, and immutable object version; each upload then writes the matching binary-reference artifact. Reusing identical content reuses the PostgreSQL Large Object and immutable WORM object and only extends retention when required. Replacing or deleting the final live reference removes the PostgreSQL Large Object, but immutable WORM bytes and reference evidence remain retained.

Absolute `http://` and `https://` values remain external links. BaSyx does not fetch, deduplicate, or copy their content. AASX serialization writes each associated internal binary at its exact `/aasx/files/...` URI and preserves that value in the serialized model.

The v1.1.8 upgrade does not scan, rewrite, or WORM-backfill legacy `file_data` and `thumbnail_file_data` Large Objects. Existing files and their model values remain readable through the compatibility path. Replacing them uses canonical storage and assigns a new managed path; missing WORM evidence for the earlier bytes is accepted. Complete AASX File Server package files remain outside this deduplication scope.

The MIME-resolution change does not rewrite existing File metadata that was previously stored with a generic or incorrect content type. Reset or re-import affected preconfigured environments, or replace the affected File metadata and attachment, to apply the declared content type.

Apply v1.1.8 as a quiesced database upgrade, not as a rolling deployment. Stop every database-backed BaSyx service, back up the database including Large Objects, run the configuration service alone, and start only v1.1.8 services after the schema is clean. Startup version checks reject newly started mismatched services but cannot stop a v1.1.7 process that was already connected. Rollback requires restoring the complete pre-upgrade backup before v1.1.7 is restarted; changing only the service image is not supported.

Global deduplication does not change authorization or API response content. An already-authorized uploader may observe a noisy timing difference between storing a new payload and reusing an existing payload, but receives no owner or content metadata about another reference. Deployments with a genuine cross-tenant timing-isolation requirement should use separate databases or service instances for those security boundaries.

Evidence-only mode keeps model snapshots and diffs out of PostgreSQL, but its receipt catalog still grows by one metadata row per mutation and one additional reference row per internal upload. WORM storage grows by one mutation artifact per acknowledged mutation and one reference artifact per internal upload; unique binary bytes are stored only once. A larger `fullSnapshotInterval` usually reduces mutation-artifact size for large models. Object Lock retention expiry does not delete objects by itself, so operators that require eventual removal must configure an object-store lifecycle policy consistent with their legal verification window. BaSyx does not currently prune the corresponding evidence catalog rows automatically.

## What Activating Versioning Means

When versioning is active, each supported identifiable create, update, or delete appends a new row to a dedicated history table. With `fullSnapshotInterval: 1`, every row stores a complete identifiable snapshot. With a larger interval, the runtime stores a full checkpoint followed by up to `N-1` RFC 6902 diffs against the previous reconstructed snapshot.

For example, `history.fullSnapshotInterval: 3` stores at most two diffs after a checkpoint: `snapshot, diff, diff, snapshot...`. The runtime may insert an earlier full snapshot when the diff JSON would not be smaller than the full snapshot payload. Historical reads rebuild the full snapshot at query time from the nearest checkpoint and verify the stored payload/content hashes before returning it.

```mermaid
flowchart LR
    Client["API write"] --> Current["Update current PostgreSQL tables"]
    Current --> Mode{"history.mode"}
    Mode -->|off| Done["No history append"]
    Mode -->|api or audit| Snapshot["Build complete identifiable snapshot"]
    Snapshot --> History["INSERT metadata and snapshot/diff payload row"]
    History --> Read["$history rebuilds full snapshots"]
```

The owning identifiable depends on the write:

```mermaid
flowchart TD
    AAS["AAS write or nested AAS update"] --> AASSnapshot["AAS snapshot"]
    SME["Submodel write, SME write, or attachment change"] --> SMSnapshot["Submodel snapshot"]
    CD["Concept Description write"] --> CDSnapshot["Concept Description snapshot"]
    Descriptor["AAS descriptor or nested Submodel descriptor write"] --> DescriptorSnapshot["AAS descriptor snapshot"]
    SMDescriptor["Standalone Submodel descriptor write"] --> SMDescriptorSnapshot["Submodel descriptor snapshot"]
```

This has operational consequences:

- History consumes additional storage for every write and adds hashing plus one metadata insert and one payload insert to the write request.
- Writes for the same identifiable are serialized briefly while the next hash-chain row is appended. Different identifiers can still proceed independently.
- Partial updates usually derive the new snapshot from the previous reconstructed history snapshot. This reduces reads from the normalized backend.
- Snapshot and diff JSON are stored in one-to-one payload tables so indexed history metadata rows stay narrow.
- Schema migration does not backfill existing entities. Historical state from before activation is unavailable.
- If an existing entity has no history row yet, its first partial update falls back to materializing the current complete identifiable once. Later partial updates can derive snapshots from history.
- While PostgreSQL history or WORM evidence is active, an unclassified write endpoint is rejected before its handler runs with `HISTORY-COVERAGE-UNCLASSIFIED`. This prevents a newly added endpoint from silently changing current state without recording its required mutation.

Eventing:

- To receive AAS and Submodel changes through the experimental CloudEvents REST API, enable `eventing.feed.enabled` / `BASYX_EVENTING_FEED_ENABLED`. The feed is disabled by default. See the [Event Feed user guide](../eventing/event_feed.md) for polling, filtering, and access control, or try the [local example](../../examples/BaSyxEventFeedExample/README.md).
- [MQTT 5 publishing](../eventing/mqtt_eventing.md) can run independently or alongside the REST feed. `BASYX_EVENTING_ENABLED` controls configured transports; the REST feed retains its own activation flag.

Compact history storage:

- Keep `fullSnapshotInterval: 1` for the full-snapshot behavior.
- Use values greater than `1` to store periodic full checkpoints plus diff rows between checkpoints.
- Each row stores a hash of the reconstructed full snapshot and a separate hash of the stored snapshot or diff payload.

## Historical Reads

Normal `GET` endpoints return the latest current version. Use `$history` when you need the entity that was valid at a specific point in time.

Example:

```sh
curl \
  'http://localhost:6004/shells/{base64urlAasIdentifier}/$history?date=2026-05-28T10:15:30Z'
```

```sh
curl \
  'http://localhost:6004/submodels/{base64urlSubmodelIdentifier}/$history?date=2026-05-28T10:15:30Z'
```

Behavior:

- The identifier path parameter is encoded the same way as other IDTA identifier path parameters.
- The `date` query parameter selects the version that was valid at that time.
- A date before deletion can still resolve the historical version.
- A date after deletion returns not found.
- If the requested date is exactly on an update boundary, the newer version is returned.
- With ABAC enabled, callers whose access rules leave a formula or fragment filter receive not found; see [Security](#security).

Submodel element changes are tracked as part of the owning Submodel. If a Submodel Element is added, changed, deleted, or has an attachment update, the next Submodel history version reconstructs to a full Submodel snapshot even when the stored payload row is a diff.

## Repository-to-Registry Synchronization

When repository-to-registry integration is enabled, synchronization for
full-resource AAS and Submodel `PUT` updates is driven by changes to the
descriptor derived from the repository resource, not merely by a successful
request. The repository derives descriptors from the previous and submitted
states and compares their canonical representations. It writes to the
configured registry only when that comparison detects content that must be
transferred.

Consequently, a semantic no-op `PUT` does not synchronize a registry. A live
repository change submitted through such a `PUT` is also skipped when it affects
only data that is not part of the derived descriptor. For example, changing only
a Submodel Element value in a full Submodel replacement does not change the
Submodel Descriptor, and changing AAS metadata outside the AAS Descriptor does
not change the AAS Registry entry. These Submodel `PUT` updates propagate to
embedded Submodel Descriptors in referencing AAS Descriptors only when the
derived Submodel Descriptor changes.

Creates, deletes, and relationship changes still synchronize the affected
descriptor when required. Descriptor comparison and any resulting registry
write run in the same database transaction as the full-resource `PUT`. History
or WORM evidence recording is independent of this decision: an acknowledged
no-op `PUT` can append audit evidence without causing a registry write.

## Full Submodel Replacement

`PUT /submodels/{submodelIdentifier}` keeps replacement semantics at the API
boundary. For an existing Submodel, the repository compares the authorized old
snapshot with the submitted snapshot and reconciles only changed normalized
rows. All live-model changes are executed by one parameterized PostgreSQL
statement in the same transaction as authorization readback and history or
evidence creation. Unchanged elements retain their persistence IDs. A no-op
replacement skips the live-model statement but still performs authorization and
records the acknowledged update when history or evidence is enabled.

Named children are matched by `idShort`; `SubmodelElementList` children are
matched by position. Added, removed, moved, or model-type-changed subtrees are
replaced, while same-type elements are updated in place. Any failed mutation,
readback, authorization check, or history/evidence append rolls back the entire
replacement. Before comparing, the stored sibling positions are read, so gaps
left by deleted elements are detected as position changes.

`PATCH /submodels/{submodelIdentifier}` merges the patch into the current
Submodel and then reconciles the stored Submodel with the merged state in the
same way. The Submodel and its unchanged elements keep their rows.

Writes of a single container element reconcile its children the same way. This
applies to `PUT /submodels/{submodelIdentifier}/submodel-elements/{idShortPath}`
on a SubmodelElementCollection, SubmodelElementList, Entity or
AnnotatedRelationshipElement, and to `PATCH` on such an element when the patch
contains `value`, `statements` or `annotations`. The given children replace the
stored children: missing children are deleted, changed children are updated in
place, and new children are inserted. A `PATCH` without these fields, including
a `$metadata` `PATCH`, leaves the children untouched.

## PATCH as JSON Merge Patch

`PATCH` of a Submodel or a SubmodelElement, without suffix or with `$metadata`,
takes a JSON Merge Patch (RFC 7396). This follows the proposed clarification in
[aas-specs-api#312](https://github.com/admin-shell-io/aas-specs-api/pull/312).

- An omitted field stays unchanged. Mandatory fields such as `modelType` can be
  omitted.
- `null` removes a field.
- An object is merged with the stored object:
  `{"administration": {"revision": "2"}}` keeps the version.
- An array replaces the stored array. This includes child elements: children
  that are not in the array are deleted.

The merged result must be valid, otherwise the request returns
`400 Bad Request` and nothing is changed. AAS constraints are checked as set
with `SERVER_STRICTVERIFICATION`. Removing a mandatory field, changing
`modelType` and changing the `id` of a Submodel also return `400`. An Entity
must keep its `entityType`.

A new `idShort` changes the `idShortPath` of the element and of all its child
elements. If the path is already in use, the request returns `409 Conflict`.
With ABAC enabled, a changed `idShort` returns `403 Forbidden` if the access rules of
the caller depend on element names, for example a FILTER on `$sme.Secret#value` or a
READ rule for `$sme("<id>").Public`. This includes rules with a time limit that is not
active now and rules that a FORMULA limits to other Submodels. The request also returns
`403` if the caller has a ReBAC grant on an element of the Submodel. Without
such a grant, a caller with an access rule that allows everything on the Submodel can
rename despite other rules.

Fields that a FILTER hides from the caller are kept. Child elements are different:
an array replaces all stored children, also hidden ones.

With `$metadata`, fields that are not part of the metadata serialization return
`400`, for example `value` or `submodelElements`.

`application/merge-patch+json` and `application/json` are handled the same way.
The `level` parameter is ignored. `PATCH` never creates its target.

## Value-Only Serialization

`$value` endpoints use the JSON types of the IDTA-01001 ValueOnly mapping.
`Property` values and `Range` bounds are serialized by their `valueType`:

| `valueType` | JSON type |
|---|---|
| `xs:decimal`, `xs:integer`, `xs:double`, `xs:float`, `xs:byte`, `xs:short`, `xs:int`, `xs:long`, `xs:unsignedByte`, `xs:unsignedShort`, `xs:unsignedInt`, `xs:unsignedLong`, `xs:positiveInteger`, `xs:nonNegativeInteger`, `xs:negativeInteger`, `xs:nonPositiveInteger` | number |
| `xs:boolean` | boolean |
| all other types | string |

Numbers keep all stored digits, including values beyond 2^53. A `Property`
without a value is serialized as `null`. Values without a JSON number
representation (`INF`, `-INF` and `NaN`) and stored values that are not
consistent with their `valueType` are serialized as their lexical string.

`PATCH` on `$value` interprets the payload against the stored elements. The
stored model type and `valueType` decide how each JSON value is read, so no
element type is inferred from the payload shape:

- Numeric types accept a JSON number and `xs:boolean` accepts a JSON boolean.
  Both also accept their lexical form as a JSON string, for example `"42"` or
  `"true"`, so clients that send strings keep working. All other types require
  a JSON string. Every value is checked against its `valueType`: a value outside
  its range, a string that is not a valid lexical value such as `"seven"` for
  `xs:int`, or another JSON type returns `400 Bad Request`.
- `null` clears a `Property` value or a `Range` bound.
- Members that are omitted from an object stay unchanged. This applies to
  `Range` bounds, `File` and `Blob` fields, `RelationshipElement` and
  `AnnotatedRelationshipElement` references, and `Entity` attributes. An empty
  `ReferenceElement` value (`{}`) clears the reference.
- `MultiLanguageProperty` values are arrays of single-language objects such as
  `[{"en": "Name"}, {"de": "Bezeichnung"}]`.
- `Blob` values are standard base64.
- Unknown object members return `400 Bad Request`. Unknown `idShort`s, and
  more list items than are stored, return `404 Not Found`.
- References, specific asset IDs, language strings, content types and global
  asset IDs follow the configured `strictVerification` mode, as full-model
  writes do.

The payload is validated completely before anything is written. An invalid
payload leaves the stored submodel unchanged.

## Submodel Element History FAQ

Submodel Elements do not have independent history streams. They are part of their owning Submodel. An SME write therefore appends an `Updated` event for the Submodel, even when the SME itself was newly created or deleted.

| SME operation | History effect |
| --- | --- |
| Create a top-level SME with `POST /submodels/{submodelIdentifier}/submodel-elements` | Append an `Updated` Submodel snapshot containing the new SME. |
| Create a nested SME with `POST /submodels/{submodelIdentifier}/submodel-elements/{idShortPath}` | Append an `Updated` Submodel snapshot. The path identifies the existing parent below which the new SME is added. |
| Create or replace an SME with `PUT /submodels/{submodelIdentifier}/submodel-elements/{idShortPath}` | Append an `Updated` Submodel snapshot. The path identifies the target SME. |
| Patch an SME, its metadata, or its value | Append an `Updated` Submodel snapshot containing the changed SME state. |
| Delete an SME with `DELETE /submodels/{submodelIdentifier}/submodel-elements/{idShortPath}` | Append an `Updated` Submodel snapshot without the deleted SME. Deleting a container also removes its nested children from the new snapshot. |
| Upload or delete a file attachment | Append an `Updated` Submodel snapshot containing the changed File SME metadata. |

**Why is an SME create or delete reported as `Updated`?**

The event describes the owning identifiable. An SME is nested content of a Submodel, so creating, changing, or deleting an SME updates that Submodel.

**What happens for nested `idShortPath` values?**

For nested paths such as `Measurements.temperature`, history still represents the complete Submodel snapshot. With WORM evidence enabled, the persistence layer reads the complete Submodel before the change, refreshes the affected top-level SME subtree after the change, and combines both explicitly. The small PostgreSQL evidence-head row never contains the model snapshot. With PostgreSQL history only, the existing history reconstruction optimization remains available.

**What happens if the Submodel has no earlier snapshot?**

With WORM evidence enabled, every partial mutation reads the complete live pre-mutation Submodel while holding its evidence lock. This avoids depending on PostgreSQL history or rewriting a duplicate full-model checkpoint in the evidence catalog. With PostgreSQL history only, the first partial mutation reads the complete current Submodel and later mutations can derive the new snapshot from history.

**Does deleting an SME container create a separate history entry for every nested SME?**

No. One SME request appends one `Updated` snapshot for the owning Submodel. The new snapshot no longer contains the deleted container or its descendants.

**Do AAS superpath routes also create an AAS history entry?**

The AAS Repository and AAS Environment also expose SME routes below the AAS superpath:

```text
/shells/{aasIdentifier}/submodels/{submodelIdentifier}/submodel-elements/...
```

These routes delegate to the same Submodel behavior. An SME-only change appends an `Updated` entry to `submodel_history`; it does not append an AAS history row because the AAS-to-Submodel reference did not change.

## Recent Changes

Recent-change endpoints return cursor-paged projections of the current repository rows that carry valid administrative timestamps. Their result shape depends on the component:

| Component | Result fields |
| --- | --- |
| AAS Repository | `createdAt`, `updatedAt`, `id`, and optional `globalAssetId` and `specificAssetIds` |
| Submodel Repository | `createdAt`, `updatedAt`, `id`, and optional `semanticId` and `supplementalSemanticIds` |
| Concept Description Repository | `createdAt`, `updatedAt`, and `id` |

Example:

```sh
curl 'http://localhost:6004/shells/$recent-changes?limit=50'
```

```sh
curl 'http://localhost:6004/submodels/$recent-changes?limit=50&updatedFrom=2026-05-28T00:00:00Z'
```

Common query parameters:

- `limit`: maximum number of changes to return. The default is `server.pagination.defaultLimit` (`100`); values above `server.pagination.maxLimit` (`1000`) are rejected.
- `cursor`: pagination cursor from the previous response.
- `createdFrom`: lower bound for administrative creation timestamps.
- `updatedFrom`: lower bound for administrative update timestamps.

Additional filters:

- AAS recent changes support `assetIds`. Each value is a base64url-encoded `SpecificAssetId`.
- Submodel recent changes support `semanticId`. Its semantic-reference value is base64url encoded.

Recent-change endpoints use the current repository rows and project them into the V3.2 recent-change response shape. The `createdFrom` and `updatedFrom` filters use the administrative timestamps supplied in the persisted resource payload. BaSyx does not generate or overwrite `administration.createdAt` or `administration.updatedAt`. Resources without valid administrative timestamps are not returned by public recent-change endpoints. Deleted resources do not appear in public recent-change results, while internal history rows remain available for historical reconstruction when history is enabled.

Registry descriptor list endpoints use current descriptor rows and accept timestamp filters directly:

```sh
curl 'http://localhost:6003/shell-descriptors?limit=50&updatedFrom=2026-05-28T00:00:00Z'
```

```sh
curl 'http://localhost:6002/submodel-descriptors?limit=50&createdFrom=2026-05-28T00:00:00Z'
```

Descriptor timestamp filters use the descriptor payload's persisted `administration.createdAt` and `administration.updatedAt` values. Descriptor writes do not generate or overwrite those fields.

## Signed Reads

Signed endpoints return the compact JWS for the requested AAS or Submodel as a `text/plain` body, without JSON quoting.

Example:

```sh
curl 'http://localhost:6004/shells/{base64urlAasIdentifier}/$signed'
```

```sh
curl 'http://localhost:6004/submodels/{base64urlSubmodelIdentifier}/$signed'
```

If signing is not configured, the endpoint returns an error instead of an unsigned payload. Signed reads use the same read authorization rules as the corresponding normal read endpoints.

`GET /submodels/{submodelIdentifier}/$value/$signed` signs the ValueOnly payload described in [Value-Only Serialization](#value-only-serialization), so numeric and boolean values in the signed payload are JSON numbers and booleans.

## AssetKind Batch

AAS API v3.2 adds `Batch` to `AssetKind`. Existing database values are migrated so older persisted enum indices keep their intended meaning after `Batch` is inserted.

For users this means:

- New payloads may use `Batch`.
- Existing data with older asset-kind values is adjusted during the schema migration.
- Integration tests cover both accepting `Batch` in new payloads and migrating old numeric values.

## Security

The new history, recent-change, and signed endpoints are protected as read endpoints by the same ABAC middleware used by the rest of the service.

Important operational note:

- `$history` cannot apply ABAC formula filters or `FILTER`/`FILTERLIST` fragment filters to stored snapshots. It returns `404 Not Found` when the caller's access rules restrict the resource with such a filter, so only callers allowed to read the complete resource receive historical versions. `$recent-changes` applies current identifiable ABAC filters.
- Fine-grained snapshot field filtering is intentionally out of scope for history responses.

## Operational Considerations

History support increases database growth because each write creates a history row. Configure `history.fullSnapshotInterval` above `1` when storage growth from full snapshots is too high.

Runtime overhead is reduced by:

- Keeping current tables separate from history tables.
- Using indexed metadata for recent-change queries.
- Keeping JSONB snapshot/diff payloads in one-to-one payload tables outside indexed history metadata rows.
- Using cursor pagination for recent-change feeds.
- Deriving partial-update snapshots from the latest history row when possible.
- Reading only the affected top-level Submodel Element subtree for nested SME changes.
- Storing compact internal delete tombstones where supported.
- Hashing canonical JSON snapshots instead of signing or anchoring every row by default.

For large installations, plan retention and monitoring:

- Monitor history table row counts and table sizes.
- Decide how long historical versions must be retained and implement an operator-controlled cleanup process if needed.
- Consider partitioning or compaction for high-write deployments.
- Pay special attention to large Submodels with frequent Submodel Element changes.
- Keep the PostgreSQL guard implications in mind: guarded mode intentionally blocks direct `UPDATE`, `DELETE`, and `TRUNCATE` maintenance on history tables until the guard is disabled.
