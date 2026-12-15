---
maintainer: AI
author: DawsonLin
---

# File command contracts allow wrong targets and expose storage internals

The current `file` command group has several verified defects that outlive one
call and can silently address the wrong file, contradict documented root
semantics, or expose the private local-store layout.

## Confirmed behavior defects

- `insert` with a reference line beyond EOF silently appends instead of
  rejecting a stale line number.
- `mkdirs ""` and `delete ""` do not reach the documented object-root behavior.
- `size` reports a folder as a zero-byte file.
- object-relative file errors and the successful deletion log expose absolute
  host paths.
- `overwrite-lines` prefixes prose to a unified diff, so the output is not a
  clean diff stream.
- ordinary writes create unsolicited `AGENTS.md` files in every missing parent;
  those markers then prevent empty-parent cleanup.
- paths containing `..` are silently clamped and may modify a different file at
  the object root.
- top-level and API documentation still claim sync transfers only the marker,
  although the implementation transfers the full archive and classify path.

## Root causes

Validation is split between generic `filetool` entry points and objectfs, so
empty-root and line-bound checks are not applied consistently. Objectfs uses one
`MkdirAll` operation both for explicit folder creation and implicit write-parent
creation, even though only the explicit command should create a marker. The
local adapter formats OS paths directly in user-visible errors and INFO logs.
The sync implementation changed in commit `1975b4a`, but older help and API text
was not removed.

## Acceptance

- Stale insert references and traversal paths fail before mutation.
- Object-root spellings behave identically for `""` and `.`.
- `size` refuses folders.
- Ordinary writes create only the requested file; explicit `mkdirs` remains
  discoverable through its marker.
- Unified-diff stdout contains only diff content.
- Object-scoped errors and successful deletion logs contain no absolute store
  path, while deletion remains logged.
- File subcommand help describes each flag.
- Sync help, design, API, skill, and issue state agree with the whole-archive
  implementation.

## Resolution

Status: resolved.

The confirmed behaviors were repaired and covered by unit and BDD regression
tests. Final evidence: `go vet ./...`, a temporary CLI build, and
`go test -count=1 -coverprofile=.tmp/verify/coverage.out ./...` all passed; the
full suite included the BDD package and reported 72.8% total statement coverage.
