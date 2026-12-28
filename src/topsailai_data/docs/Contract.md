---
maintainer: AI
workspace: /opt/git/ai/lindongsen/TopsailAI-Data/src/topsailai_data
ProjectFolder: /opt/git/ai/lindongsen/TopsailAI-Data/src/topsailai_data
ProjectRootFolder: /opt/git/ai/lindongsen/TopsailAI-Data
ProjectCode: topsailai_data
programming_language: go
author: DawsonLin
---

# topsailai-data Engineering Contract

This is the principle-layer shelf entry for engineering boundaries. It records
where the system is cut, what crosses each cut, ownership, invariants, and
forbidden crossings. Requirements live in `docs/PRD.md`; implementation detail
lives in `docs/DESIGN.md` and `docs/API.md`.

## Boundary map

The product has four principal boundaries:

1. **Client ↔ Server**: an HTTP/JSON REST surface. Admission and space
   selection cross here as request headers.
2. **Server ↔ Space storage**: the server routes each request to exactly one
   per-caller space store. Isolation crosses here.
3. **Core ↔ Authorization provider**: the core delegates any authorization
   decision to an external provider. No permission logic lives in the core.
4. **Store ↔ Local Git audit**: successful storage mutations publish
   best-effort, local-only history after the durable operation completes.

## Seams

| ID | Both sides | Direction | Protocol class | Exchanged semantics | Error behavior | Timeout/retry | Compatibility | Owner |
|----|------------|-----------|----------------|---------------------|----------------|---------------|---------------|-------|
| S-01 | CLI/HTTP client ↔ `pkg/server` | client → server | HTTP/JSON | Admission token (`Authorization: Bearer`), space selector (`x-external-user-id`), object operations | Missing/invalid token → `401`; missing/invalid `x-external-user-id` → `400`; no token configured → reject all data requests | Client-defined; server has no retry | Breaking: `x-external-user-id` is now required on every data request | `pkg/server` |
| S-02 | `pkg/server` ↔ per-space store (`pkg/backend` local) | server → storage | In-process / filesystem | One resolved space per request; all object operations scoped to that space | Space resolution failure → `5xx`; cross-space access is impossible by construction | N/A | Each space is an independent store root under `{ROOT}/spaces/{user-id}/` | `pkg/server`, `pkg/backend` |
| S-03 | Core ↔ external authorization provider | core → provider | Defined interface seam (no concrete provider this phase) | A future provider would receive a subject/action and return allow/deny | Fail-closed: a missing or erroring provider denies | Provider-defined | Seam only; no provider is wired in this phase | `pkg/server` (seam), future provider (impl) |
| S-04 | CLI/HTTP client ↔ server payload mutation | client → server | HTTP/JSON | One object-relative path plus explicit overwrite or recursive-delete intent; file move also carries one destination path | Invalid/protected path or non-empty folder without recursion → `400`; missing path → `404`; existing file without overwrite or lock contention → `409`; no client-side mutation fallback | Client-defined; mutation is not retried automatically | Additive intent parameters; omission selects the safe non-overwrite and non-recursive defaults | `pkg/backend`, `pkg/server`, `pkg/manager` |
| S-05 | Local store/backend or local CLI ↔ local Git repository | storage/CLI ↔ audit | Local process / Git index and objects | Opt-in store-scoped automatic snapshots plus explicit guarded whole-store, path-selected, or object-selected commits and read-only history, status, diff, tree, and historical-file queries; client stores reuse a containing repository while server spaces own repositories | Initialization failure stops opening an audited store; a later automatic snapshot failure is logged; explicit commit/query failures are returned; staged changes in the selected scope or a candidate bulk deletion are refused | No automatic retry; a later mutation or explicit operator commit can capture safe pending changes | Additive local-only audit interface; queries and explicit commits never create a repository, and the automatic switch remains off by default | `pkg/gitstore`, `pkg/backend`, `pkg/cli` |
| S-06 | Transfer command ↔ destination store | client → destination | HTTP/JSON or in-process manager call | One complete object version plus destination version precondition, audited-destination Git cleanliness, manifest diff, and explicit destructive intent | Dirty scope, unconfirmed destructive shrink, stale version, or lock contention refuses before publication | Five-minute configurable HTTP boundary; conflict retries re-evaluate the complete admission decision | Additive safety checks; `sync` remains but uses the same directional gate | `pkg/manager`, `pkg/backend`, `pkg/server`, `pkg/cli`, `pkg/adapters` |

## Ownership and write model

- **Object data**: one authoritative writer per object within a space. The
  manager serializes each mutation with the object's meta lock. Creation checks
  destination existence while holding that lock; folder deletion validates
  emptiness or recursive intent under the same custody. A server request carries
  the intent to the manager instead of emulating the mutation with separate
  client-side checks or read/write/delete calls. No cross-space writer exists.
- **Space routing**: the server is the sole resolver of `x-external-user-id`
  to a space. Clients never select a space by path or identifier other than the
  header.
- **Admission**: the server is the sole enforcer of the admission token. No
  component below the server boundary re-checks the token.
- **Authorization**: owned by the external provider, never by the core. The
  core holds only the seam (S-03).
- **Git audit history**: the local repository owns only an audit view of store
  files. It owns no synchronization decision, lock, CAS check, or transaction.

## Invariants

- **Fail-closed admission**: when no admission token is configured, the server
  rejects every data request. The public health endpoint is the only exception
  and reveals no object data.
- **Admission independence**: the admission token and `x-external-user-id` are
  unrelated. The token never selects a space; the header never grants or
  denies admission.
- **Required space selector**: every data request must carry a valid
  `x-external-user-id`. There is no default space and no anonymous space.
- **Space isolation**: a request observes and mutates only objects in the space
  named by its `x-external-user-id`. No query, list, search, stat, or GC
  operation can reach another space's objects.
- **Thin core**: the core contains no authorization, role, tenant, or
  permission logic. Authorization is reachable only through the S-03 seam.
- **Space name safety**: a space name matches `[a-z0-9._-]`, contains no path
  separator and no `..`, and is at most 128 characters, so it can never escape
  its storage directory.
- **Explicit destructive intent**: a single-file create does not replace an
  existing destination unless overwrite intent is explicit. A non-empty folder
  is not deleted unless recursive intent is explicit. The decision and mutation
  occur under the same object custody.
- **One version per transfer**: a sync transfer publishes the payload, the
  description, and the whole tag set under one exclusive object custody and one
  version precondition, so two cooperating writers cannot interleave one
  writer's payload with another writer's description or tags. A transfer decided
  against a stale version is refused, not applied. The three writes are not one
  transaction: a crash between them leaves the new payload beside the previous
  description.
- **Destructive transfer admission**: whole-object replacement requires a clean destination Git scope when automatic Git auditing is enabled and refuses deletion of at least 10 files and 25 percent of destination files unless explicit destructive intent is carried through the boundary. Empty archives are never publishable.
- **Observable transfer effect**: push, pull, and sync compare content manifests before writing and report additions, hash-inferred renames, modifications, deletions, and byte delta.
- **Audit deletion ceiling**: automatic audit publication uses Git rename detection without the configured rename limit, counts Git-detected renames separately from real deletions, and refuses a candidate tree that deletes at least 10 tracked files, except a deletion that a transfer admission gate reviewed and admitted, which is recorded so the destination does not stay dirty.
- **Whole-archive read custody**: a whole-archive read holds shared object
  custody for the lifetime of the stream, so a publish that swaps the payload
  directory is never observed half-applied.
- **Cloud-only has no local store**: when cloud-only mode is on, the client
  opens no local store, creates no store directory, and initializes no Git
  audit repository. Every command that needs a store reaches the server named
  by `TOPSAILAI_DATA_SERVER_URL`; a missing URL fails closed, and an explicit
  `-t local` is refused rather than redirected. The mode adds no seam: the
  client still crosses S-01 exactly as before.

## Forbidden crossings

- The core MUST NOT implement authorization, roles, tenants, or per-object
  permissions. Such logic belongs to an external provider behind S-03.
- No code path may resolve a space from anything other than the validated
  `x-external-user-id` header; caller-supplied paths or object identifiers must
  never select or escape a space.
- The admission token MUST NOT be coupled to, derived from, or compared against
  `x-external-user-id`.
- A space store MUST NOT be constructed from an unvalidated space name.
- The health endpoint MUST NOT expose object data or require a space.
- The audit layer MUST NOT push a store repository or participate in sync
  admission, conflict detection, locking, or rollback of a reported operation.

## Failure and compatibility principles

- Admission and space-selection failures are rejected before any storage
  access; no partial read or write occurs.
- The remote CLI preserves the server's detailed error message and maps stable
  error codes back to their local sentinel causes; transport wrapping must not
  hide whether a failure is authentication, validation, object, or file scope.
- File operations use the same manager and adapter semantics locally and over
  HTTP. The HTTP boundary may carry operation parameters, but must not
  reimplement read-modify-write logic in the client.
- A content-search scan carries an explicit no-read-stat intent across the HTTP
  boundary. The server applies it only to the scan's file listing and reads;
  ordinary file reads keep their existing usage-stat behavior.
- The multi-space cutover is a clean start: pre-multi-space stores are not
  migrated or imported. A store created before this change is not a valid
  multi-space root.
- Adding a concrete authorization provider later MUST NOT change core object
  logic; it plugs into S-03 and fails closed when unavailable.
- A local Git initialization failure prevents the store from opening because
  audit setup is part of the local storage boundary. After a durable mutation,
  snapshot failure is logged and the operation remains successful; pending
  changes can be captured by a later mutation or an operator commit.

## Non-goals

- No tenant management, organizations, or account database.
- No roles or complex permission management in the core.
- No user registration or login.
- No migration tooling for pre-multi-space stores.
