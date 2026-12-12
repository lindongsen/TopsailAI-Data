---
maintainer: AI
workspace: /opt/git/ai/lindongsen/TopsailAI-Data/src/topsailai_data
ProjectFolder: /opt/git/ai/lindongsen/TopsailAI-Data/src/topsailai_data
ProjectRootFolder: /opt/git/ai/lindongsen/TopsailAI-Data
ProjectCode: topsailai_data
programming_language: go
author: DawsonLin
---

# topsailai-data Product Requirements Document

This is the principle-layer shelf entry for `topsailai_data`. It records what the
product must do and the approved decisions. Implementation detail lives in
`docs/DESIGN.md`; boundary and ownership rules live in `docs/Contract.md`.

## Original request

The product started as a local-first object store with a single CLI. Two later
requests extended it:

1. Expose the store over HTTP so remote clients can manage objects
   (`serve`, `push`, `pull`, `sync`).
2. Harden and multi-tenant the server:
   - The admission token is a global gate: when it is not configured the server
     must reject every request instead of serving unauthenticated traffic.
   - Add multi-space capability: every request carries an
     `x-external-user-id` header that names the caller and, by default, the
     caller's space. Each caller gets one fully isolated space. The design
     references ECMS for the relationship between identity, spaces, and
     permissions, but this product adds no tenant management and no complex
     permission management. The core does not implement authorization; that
     responsibility belongs to an external provider.

## Approved requirement

- A single CLI creates, reads, updates, deletes, searches, moves, tags, and
  garbage-collects data objects, and can run against a remote server.
- An HTTP server exposes the same capabilities over a REST API.
- Server admission is controlled by a single shared token. The token is a
  global gate, not a per-user permission. When no token is configured the
  server rejects every data request (fail-closed).
- Every data request must carry an `x-external-user-id` header. The value
  identifies the caller and names their space. Spaces are fully isolated: a
  request only ever sees and mutates objects in its own space.
- The core implements no authorization, roles, or tenant management. If a
  deployment needs authorization, it is delegated to an external provider
  through a defined seam; the core never embeds permission logic.

## Goals and non-goals

### Goals

- One CLI and one HTTP surface over the same object model.
- Clear separation: metadata vs. actual data; admission vs. space selection.
- Per-caller space isolation with no cross-space visibility.
- A thin core that delegates authorization to a provider when needed.

### Non-goals

- No tenant management, no organizations, no account database.
- No roles, no per-object permissions, no complex permission management in the
  core.
- No user registration or login flow.
- No migration of pre-multi-space stores; the multi-space cutover starts clean.

## Roles and user stories

- **Operator**: starts the server with an admission token and a data root;
  expects the server to reject unauthenticated traffic when no token is set.
- **Caller (client/agent)**: sends the admission token and an
  `x-external-user-id`; manages objects only within their own space.
- **Integrator**: may plug an external authorization provider into the defined
  seam without changing core object logic.

## Volume index

| Volume | One-sentence scope | Status | Owning module |
|--------|--------------------|--------|---------------|
| PRD-M01 | Object store core: metadata, actual data, lifecycle, tags, stats, GC | Delivered (see `docs/DESIGN.md`) | `pkg/manager`, `pkg/adapters` |
| PRD-M02 | HTTP server and remote CLI access (`serve`, `push`, `pull`, `sync`) | Delivered (see `docs/DESIGN.md`, `docs/API.md`) | `pkg/server`, `pkg/backend` |
| PRD-M03 | Server admission (fail-closed token) and per-caller multi-space isolation | Approved, in progress | `pkg/server`, `pkg/backend`, `pkg/cli` |

A volume absent from this index does not exist. PRD-M03 is the volume this
document's current work belongs to.

## Priority

- P0: fail-closed admission; required `x-external-user-id`; space isolation.
- P1: provider seam defined (no concrete provider this phase).
- P2: future concrete authorization provider; space administration tooling.

## Global acceptance criteria

- With no admission token configured, every data request is rejected and no
  object data is readable or writable; the public health endpoint still
  responds.
- With a token configured, a request without a valid token is rejected and
  reads/writes no data.
- A data request without `x-external-user-id`, or with an invalid value, is
  rejected and touches no space.
- Two different `x-external-user-id` values never see each other's objects.
- The core contains no authorization, role, or tenant logic; authorization is
  only reachable through the provider seam.

## Assumptions, constraints, open questions

- The admission token is a single shared secret; it is not tied to any
  `x-external-user-id`. The two are independent concerns.
- `x-external-user-id` is a trusted assertion supplied by the caller, not an
  authenticated identity. The product does not verify it against an identity
  source; isolation is by convention, enforced by the core's space routing.
- Space name constraints: `[a-z0-9._-]`, no path separators, no `..`, maximum
  128 characters.
- Open question (deferred): whether server-wide maintenance endpoints
  (`gc`, `stats`) should be per-space or restricted; current decision scopes
  them to the caller's space.
