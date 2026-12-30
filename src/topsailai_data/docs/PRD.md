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
| PRD-M04 | Encrypted payload files: `encrypt` and `decrypt` for one standalone `.enc` file, local or inside an object | Delivered (see `docs/DESIGN.md`) | `pkg/encfile`, `pkg/cli` |
| PRD-M05 | Binary output safety: `get`, `get-archive` and `decrypt` write text to stdout and require `--out` for binary content | Delivered (see `docs/DESIGN.md`) | `pkg/cli` |
| PRD-M06 | Binary content safety for the `file` command group: text edit commands refuse binary targets and binary replacement content | Approved | `pkg/filetool` |
| PRD-M07 | Content search across several objects: `search-content` matches a pattern line by line in the Markdown files of named objects | Approved | `pkg/filetool`, `pkg/cli` |
| PRD-M08 | Multi-file content read: `cat-content` prints the Markdown files of one object with a bounded output | Approved | `pkg/filetool`, `pkg/cli` |
| PRD-M09 | Object-scoped file organization: move one file safely and list/count immediate folder files in bounded name order | Approved | `pkg/filetool`, `pkg/objectfs`, `pkg/manager`, `pkg/backend`, `pkg/cli` |
| PRD-M10 | Object payload mutation safety: refuse implicit file replacement and require explicit recursion for non-empty folder deletion | Approved | `pkg/adapters`, `pkg/manager`, `pkg/backend`, `pkg/server`, `pkg/objectfs`, `pkg/filetool`, `pkg/cli` |
| PRD-M11 | Local Git audit snapshots for client stores and isolated server spaces | Approved | `pkg/gitstore`, `pkg/backend` |
| PRD-M12 | Cloud-only mode: disable the local store so every command uses the server, with no target flag | Approved | `pkg/config`, `cmd/topsailai-data`, `pkg/cli` |
| PRD-M13 | Safe whole-object transfer with explicit direction, destructive-change admission, diff reporting, and bounded slow-link support | Approved | `pkg/cli`, `pkg/backend`, `pkg/server`, `pkg/adapters`, `pkg/gitstore` |

A volume absent from this index does not exist.

## PRD-M13: Safe whole-object transfer

### User-visible requirement

- `push` explicitly transfers local to server and `pull` explicitly transfers server to local. `sync` remains compatible but only chooses one of those directions; it never bypasses their safety checks. Help recommends the directional commands whenever the caller knows the intended authority.
- Before replacing an existing destination, all three commands compare source and destination manifests and print added, renamed, modified, deleted, before/after bytes, and byte delta. Rename reporting is content-hash inference and is not an assertion of user intent.
- When automatic Git auditing is enabled, a transfer refuses unless the destination Git scope is clean. A local destination checks only the object's payload and metadata paths in its possibly shared repository; a server destination checks its entire dedicated space repository.
- A transfer that would delete at least 10 files and at least 25 percent of the destination files is refused unless `--force` is explicit. The report is printed before the refusal.
- An empty incoming archive is refused. Whole-archive publication independently applies the same destructive-shrink threshold, so a caller cannot bypass the transfer command's check.
- Client and server HTTP transfer timeouts default to five minutes and are configurable, so payloads above 3 MiB can cross links slower than 100 KiB/s without a fixed 30-second failure.

### Acceptance criteria

- A 672-file destination cannot be replaced by a one-file source through `pull`, timestamp-selected `sync`, `push`, or direct archive publication without explicit destructive intent; refusal leaves every old file unchanged.
- A zero-entry tar, including a zero-filled tar with a syntactically valid trailer, is rejected before publication.
- With automatic Git auditing enabled, an object-scoped dirty local Git path blocks a pull while unrelated changes elsewhere in the containing repository do not. Any dirty path in a dedicated server-space repository blocks a push.
- Every transfer plan and successful transfer reports added, renamed, modified, deleted, and signed byte change; dry-run prints the same plan and writes nothing.
- A greater-than-3-MiB object succeeds over an HTTP transfer lasting longer than 30 seconds under the default timeout.
- An automatic audit snapshot refuses a candidate commit that deletes at least 10 tracked files; HEAD remains unchanged and the deletion remains visible for recovery. Git-detected renames, including moves with similar edited content, are reported separately and do not count as deletions. A deletion that a transfer admission gate reviewed and admitted is recorded instead, so an admitted transfer never leaves the destination dirty and never blocks the next transfer.

### Non-goals

- No automatic authority selection beyond the retained `UpdatedAt` direction choice in `sync`; operators should use `push` or `pull` when direction is known.
- No cross-device backup scheduler or remote backup retention policy in this unit. Independent periodic archives remain an operator responsibility.
- No chunked or resumable transfer protocol in this unit; the existing atomic whole-request protocol remains.

## PRD-M11: Local Git audit snapshots

### User-visible requirement

- Automatic audit commits are a switch, `TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT`,
  and it is off by default. While it is off a standalone store keeps no
  repository, installs no `.gitignore`, and creates no commit.
- When the switch is on, every local store keeps a local Git history for
  after-the-fact diff, audit, and rollback. A store already inside a Git
  repository reuses that repository; otherwise the store initializes its own
  repository.
- The local-only `git` command group exposes an explicit `commit` plus read-only
  `log`, `status`, `diff`, `show`, `tree`, and `cat` queries. Queries and the
  explicit commit never initialize a repository; they require the store to
  already belong to one.
- `git cat` can address a store-relative file or an object's file as recorded at
  a named commit. Structured queries support YAML and JSON, including `--json`.
- Every server space keeps an independent repository rooted at
  `spaces/<user-id>` so one caller's history cannot include another caller's
  data.
- The audit is store-scoped: staged work outside the store neither blocks the
  audit nor enters the audit commit, and the audit never discards another
  owner's staged work.
- Successful mutations create best-effort snapshots. Git audit failure is
  logged but cannot turn a completed durable object write into a failed write.
- Store repositories are local-only and the product never pushes them.
- The author name recorded by an audit commit is configurable,
  `TOPSAILAI_DATA_GIT_AUDIT_AUTHOR_NAME`, so one host can label its own audit
  history. It defaults to `topsailai-data`, and a blank value keeps that
  default.

### Acceptance criteria

- With the switch off, a command creates no `.git` directory, no `.gitignore`,
  and no audit commit.
- Runtime locks, statistics, environment files, replacement staging files, and
  payload lock files are excluded from the audit, while payload files named
  `metadata.json`, `*.lock`, or `*.tags` remain trackable.
- A snapshot refuses only when the store itself has staged changes; staged work
  outside the store is preserved and never committed.
- The audit commit is built in a private index and published with a
  compare-and-swap on `HEAD`, so a path another process stages during the window
  is not swept into the commit.
- Each Git subprocess independently sets the target store as its working
  directory and passes the same target through `git -C`.
- Permission recovery restores metadata records, tags, and metadata lock files
  to mode `0600` after a checkout.
- An explicit commit can select repeatable store-relative paths or complete
  objects; only the selected paths enter the commit and other pending changes
  remain uncommitted. It uses the same selected-path staged-change,
  bulk-deletion, private-index, and compare-and-swap guards as an automatic
  snapshot; rename detection keeps a pure move from counting as a deletion.
- `git log` reports hash, time, author, and message; `git status`, `git diff`,
  `git show`, and `git tree` report store-relative paths; `git cat` returns the
  exact historical file bytes and refuses binary stdout unless `--out` is used.
- Every structured git query returns valid JSON with `--json`, including empty
  results, and a clean explicit commit reports that there is nothing to commit.

### Non-goals

Git is not a synchronization safety gate. It provides no CAS, storage lock, or
transaction across payload, description, and tags and does not replace the
separate synchronization-concurrency repair. The switch does not make append
writes atomic, does not add a cross-process mutex, and does not stop audit
commits from landing in a repository that has a remote.

## PRD-M12: Cloud-only mode

### User-visible requirement

- A user can turn on a mode that disables the local store, so every command
  reads and writes the cloud server named by `TOPSAILAI_DATA_SERVER_URL`.
- The mode is off by default. It is turned on by `TOPSAILAI_DATA_CLOUD_ONLY`
  (environment or dotenv file) or by the global `--cloud-only` flag for one
  invocation; the flag wins over the environment.
- With the mode on, the target defaults to the server, so `-t/--target` needs no
  value because only the cloud exists.
- An explicit `-t local` is refused with a message naming the mode, never
  silently redirected to the server.
- The mode fails closed when no server URL is configured.
- Commands that need the local store (`serve`, `push`, `pull`, `sync`) are
  refused with a message naming the command. Commands that touch only local
  files (`encrypt`, `decrypt` on local paths) and help keep working.
- No local store is created, opened, or audited in this mode, and
  `TOPSAILAI_DATA_ROOT` is ignored. The local Git audit switch
  (`TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT`) has nothing to act on, because there
  is no local store to audit.

### Acceptance criteria

- A command run with the mode on and no target flag reaches the server, and the
  local store root stays empty.
- `-t local` fails and the error names cloud-only mode.
- A missing `TOPSAILAI_DATA_SERVER_URL` fails and the error names the variable.
- `sync` fails and the error names the command.
- Local file encryption still writes its output and creates no store.

### Non-goals

The mode does not add a second server, a fallback to the local store, or a
per-command target override. It does not change the server API or the meaning of
the `TOPSAILAI_DATA_SERVER_*` variables.

## PRD-M10: Object payload mutation safety

### User-visible requirement

- Creating a payload file with `put` or a whole-file `file write` must refuse an
  existing destination by default. The existing bytes remain unchanged and the
  command exits non-zero with a message that explains how to proceed.
- A caller that deliberately intends replacement may pass `--force`. This
  follows the explicit replacement convention already used by `file mv` and
  `encrypt`; deletion or renaming remains the normal safe workflow.
- Append and explicit edit operations keep their established meaning:
  `file append`, positional `file write`, `overwrite-lines`, and `insert` may
  modify an existing file because the operation itself already states the edit.
- `file delete` removes a regular file as before and also removes an empty
  folder. A non-empty folder is refused unless the caller passes `-r` or
  `--recursive`; refusal leaves the complete subtree unchanged.
- The object root and mandatory root `<object>.md` remain protected. Every
  mutation behaves the same on local and server targets.

### Acceptance criteria

- A default `put` or whole-file `file write` against an existing file returns an
  existing-file conflict, does not consume that conflict as success, and
  preserves the destination byte for byte.
- `--force` replaces the existing file, while a missing destination is created
  without requiring the flag.
- Append, positional writes, and line edits continue to operate on existing
  text files and retain their current lock and binary-content protections.
- Deleting an empty folder succeeds. Deleting a non-empty folder without
  recursion returns a clear error and preserves every descendant.
- `-r` and `--recursive` remove the selected non-empty folder and descendants,
  never the object root or data outside that object.
- Each successful delete is one lock-scoped object mutation, advances
  `UpdatedAt`, and records one write statistic regardless of subtree size.
- Local and server targets return the same success behavior and stable error
  categories for existing files, non-empty folders, missing paths, and protected
  boundaries.

### Non-goals

- No recursive move, copy, glob deletion, cross-object deletion, or bulk object
  selection.
- No implicit recursive deletion and no interactive confirmation prompt.
- Archive replacement keeps its existing whole-payload contract and is not a
  collection of create-only single-file writes.

## PRD-M09: Object-scoped file organization

### User-visible requirement

- A user can move or rename one regular payload file within the same object in
  one command. Missing destination parents are created.
- A move refuses an existing destination by default and replaces it only after
  the user explicitly passes `--force`. The source and destination are never
  allowed to identify the same file.
- A move refuses folders, the object root, and the mandatory root
  `<object>.md` as either source or destination. Moving a whole object remains
  the responsibility of the top-level `move`; recursive folder moves are not
  part of this capability.
- A user can list the immediate regular files in one folder, sorted by file name
  ascending or descending, with an optional result limit. The result reports
  `total` before the limit is applied so the same operation supplies the folder
  file count without a second scan. Child folders are not counted as files and
  are not traversed.

### Acceptance criteria

- Moving a file across state folders preserves its bytes, removes the source,
  creates missing destination parents, advances the object's write statistics
  once, and cleans empty source parents without removing the object root.
- Without `--force`, an existing destination leaves both source and destination
  unchanged. With `--force`, the destination is replaced by the source.
- Source folders, destination folders, root paths, parent traversal, reserved
  temporary names, and the mandatory root Markdown are refused without changing
  payload data.
- Folder listing defaults to ascending file-name order and no limit.
  `name:desc` reverses the order, `--limit 0` means unlimited, and a negative
  limit or unsupported sort is rejected.
- Structured YAML and JSON output contain `folder`, `files`, and `total`;
  `total` is the number of immediate regular files before limiting.
- Local and server targets expose the same behavior and error categories.

### Non-goals

- No recursive folder move, recursive file count, or recursive folder listing.
- No cross-object file move.
- No alternate sort key, offset, glob, or metadata-rich per-file result.

## PRD-M04: Encrypted payload files

### User-visible requirement

- A user can encrypt one file or one literal text into a standalone binary
  `.enc` file, either at a local path or inside an existing object.
- A user can decrypt one `.enc` file, local or inside an object, and write the
  verified plaintext to a local file or to standard output. `--out -` explicitly
  selects standard output.
- Encryption changes nothing else: the object stays a normal Markdown object,
  and its metadata, tags, list, search, lifecycle, and synchronization behave
  exactly as before. The object's Markdown can point at the `.enc` file.
- The passphrase comes from an interactive terminal prompt or from an
  owner-only (`0600`) key file. The terminal prompt is separate from redirected
  standard input. A passphrase is never accepted in a command argument or an
  environment variable and is never logged.
- A wrong passphrase and any modified header or ciphertext are rejected with the
  same error, and a failed decryption leaves an existing destination file
  untouched.

### Acceptance criteria

- Encrypting a file and decrypting it with the same passphrase returns the
  original bytes for both supported ciphers.
- A corrupted header, a corrupted ciphertext, a reordered, duplicated, or
  truncated chunk stream, and trailing bytes are all rejected.
- A header whose Argon2id parameters exceed the decryption caps is rejected
  before key derivation allocates memory.
- An object target must end with `.enc`; the object's Markdown remains readable
  through the normal file command after encryption.
- Encryption refuses an existing local or object target unless the user supplies
  `--force`.
- Local-path-only encryption and decryption do not initialize, create, or lock an
  object store.
- Decryption publishes nothing to standard output until the complete container,
  including its end, has been authenticated and structurally validated.
- Empty redirected standard input is rejected, whether it is selected by
  `--from -` or by omitting every input source; `--text ""` remains the explicit
  way to encrypt empty content.
- Existing plaintext objects and files remain fully compatible.
- An error message names the store-relative path, never the absolute host store
  path, so a failure cannot disclose where the store lives.

### Non-goals

- No encryption of object metadata, tags, classify paths, or the object record.
- No SM4 cipher in this phase.
- No transparent encryption of ordinary object files; encryption is an explicit
  command over one payload file.

## PRD-M05: Binary output safety

### User-visible requirement

- Omitting `--out` keeps the historical default: text content is written to
  standard output, so an existing redirect such as `get <id> <id>.md > copy.md`
  continues to work.
- Binary content requires `--out`. A user writes one file from an object's
  actual data to a local file with `get <id> <object-file> --out <path>`, and
  the whole payload archive with `get-archive <id> --out <path>`. `--out -`
  explicitly selects standard output, which is refused for binary content.
- Binary content is refused on the stdout path whether stdout is a terminal, a
  pipe, or a redirect, with a message that names `--out`; the command never
  writes raw bytes to stdout and never reports success after doing so.
- A local output is written through a temporary file beside the destination and
  published by rename, so a failure leaves an existing destination untouched.
- An empty `--out` value is refused instead of falling through to standard
  output, and an existing folder is refused before a temporary file is created
  beside it.

### Acceptance criteria

- `get --out` and `get-archive --out` write the exact bytes of the stored file
  and archive.
- A read failure part-way through leaves an existing destination file untouched
  and removes the temporary file.
- Binary content without `--out` is refused on a terminal, on a pipe, and on a
  redirect, and the error names `--out`; text content without `--out` still
  prints to stdout.
- The guard inspects the whole stream, so a text prefix cannot hide binary data
  that appears later, and a multi-byte rune split across a chunk boundary is not
  misreported as binary.
- `get-archive` refuses its tar stream on stdout, because the archive is binary
  by nature.
- `decrypt` follows the same rule: text plaintext goes to stdout without `--out`,
  binary plaintext requires `--out`.

### Non-goals

- No change to the HTTP API; the server still returns raw file content.
- No new output format or encoding option for `get`.
- No change to the `file` command group's text decoding rules.

## PRD-M06: Binary content safety for the file command group

### User-visible requirement

- A user can keep binary content inside an object after creating it: the `file`
  commands are text commands, so an edit that would rewrite binary content as
  text is refused with a clear error instead of corrupting the file.
- The refusal names the offending file or the replacement content and points at
  the commands that handle binary payloads, which are `put` to replace and `get`
  to read.
- A refused command changes nothing: the existing bytes stay exactly as they
  were, and a refused write or append does not create the destination.
- A binary file is recognized by its content, not its name or extension: a
  `.txt` holding binary bytes is refused and a `.png` holding plain text is
  still editable.
- The predicate matches the one the stdout guard uses: a NUL byte or a sequence
  that is not valid UTF-8 refuses the edit. UTF-8 text is editable; non-UTF-8
  text such as Latin-1 or GBK is refused as well, because charset detection
  scores a NUL-free binary blob as confidently as it scores real text.
- Reading a binary file is unchanged: `file read` still decodes text and marks
  invalid bytes, `file size` and `file exists` still report facts about the
  file, and `file read` stays the wrong choice for binary content, as the skill
  document already states.

### Acceptance criteria

- `file write`, `file append`, `file overwrite-lines`, and `file insert` refuse a
  binary target and leave the file byte-for-byte unchanged.
- The same commands refuse binary replacement content, from `--content`, from
  `--from <path>`, and from a pipe on standard input, before any byte reaches
  the destination.
- A streamed source that cannot seek (`--from -`, a pipe) is refused before the
  destination is touched, so a refused append leaves the existing content
  unchanged.
- The error message names the file or the content and mentions `put` and `get`.
- UTF-8 text content, including a multi-byte rune split across a read chunk
  boundary, is still written and edited normally; non-UTF-8 text is refused.
- The refusal works identically through the local store and the remote server,
  because the check lives in the shared file layer, not in one storage
  implementation.

### Non-goals

- No change to the text decoding rules of `file read`, `file read-lines`,
  `file read-around`, or `file read-context`.
- No change to `put`, `put-archive`, `get`, or `get-archive`; binary payloads
  keep travelling through those commands unchanged.
- No change to the HTTP API; the refusal is a CLI-side command behaviour.

## PRD-M07: Content search across several objects

### User-visible requirement

- A user can search the text inside the Markdown files of several named objects
  with one command: `search-content <pattern> --object <id>[,<id>...]`.
- `--object` names one or more objects; it may be repeated, and duplicates name
  the object once. A missing or empty value is refused.
- Only payload files whose name ends with `.md` are searched, at every depth of
  the object payload, including the mandatory `<id>.md`; files with any other
  extension are never opened.
- Matching is the same as `file read-context`: `<pattern>` is a regular
  expression matched line by line, case-insensitive by default, and
  `--case-sensitive` turns case sensitivity on. `--context n` adds surrounding
  lines the same way, defaulting to no context.
- Every result names the object and the file, and carries the matching lines
  with their 1-based line numbers; output is YAML by default and JSON with
  `--format json`. No match prints an empty list and succeeds.
- Default output is bounded to prevent a broad pattern from flooding a caller.
  The byte budget is configurable without adding a `--limit` flag. A truncated
  response stays valid YAML or JSON and ends with a summary containing shown
  and total output-line and matching-line counts.
- A content search is discovery rather than an explicit object read, so it does
  not change any searched object's `read_count`, including zero-match and
  multi-object searches against local or server stores.
- A command that cannot run says why and changes nothing: an invalid pattern is
  refused before any object is read, and an unknown or inactive object id is
  refused before any file is scanned, so a typo never reads as "no match".
- The command behaves identically against the local store and the remote
  server.

### Acceptance criteria

- One invocation returns hits from every named object, and from a file nested
  in a subfolder as well as from the object's own Markdown.
- A file that is not Markdown, a `.enc` payload, and a binary file are never
  opened; only `.md` files are searched.
- Case-insensitive by default, case-sensitive with `--case-sensitive`; a
  pattern that is an invalid regular expression is refused with the pattern
  named and the command exits non-zero.
- `--context n` reproduces the read-context line format: `{n}:` for a matching
  line, `{n}-` for a context line, ordered by line number.
- A pattern with no match prints an empty list and exits 0; an unknown object
  id fails with an error naming the object.
- Malformed `--format` and a missing `--object` are refused with a clear error.
- A result larger than the configured budget is bounded, remains parseable, and
  reports complete counts; `read_count` is unchanged before and after matching
  and zero-match searches over one or several objects.

### Non-goals

- No index and no ranking; every run scans the payloads of the named objects.
- No search of object metadata, description, or tags; that remains `search`.
- No recursive search over every object in the store; the caller names the
  objects.
- No search of binary or encrypted payloads, and no change to the HTTP API.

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

## PRD-M08: Print the Markdown content of one object

### User-visible requirement

- A user can read the text of several Markdown files of one object with a single
  command: `cat-content <id> [file...]`, the read counterpart of
  `search-content`.
- Without file arguments every payload file whose name ends with `.md` is
  printed, at any depth, including the object's own `<id>.md`. File arguments
  narrow the output to the named files.
- Every file is preceded by a boundary marker naming its path, so several files
  stay distinguishable, and the files are printed in sorted path order.
- The output is bounded: a byte budget applies to the whole output, a file that
  does not fit is cut on a complete character with the truncation suffix, and
  the remaining files are reported as omitted. `--max-bytes -1` lifts the limit.
- A file whose bytes are binary is skipped and reported, never printed as text.
- The command is a read-only inspection: it changes nothing and does not advance
  the object's read counter.
- Output is text by default, with `--format yaml|json` for a machine-readable
  list of `{file, content, truncated, omitted, binary}` entries.
- The command behaves identically against the local store and the remote server.

### Acceptance criteria

- One invocation prints every Markdown file of the object with a marker before
  each, and never prints a file whose name does not end with `.md`.
- Naming a file prints only that file; naming an unknown file is an error.
- A small `--max-bytes` bounds the whole output, marks the cut file truncated
  and the remaining files omitted.
- A binary payload is reported as skipped and no binary byte reaches stdout.
- The object's `read_count` and `write_count` are unchanged by the command.
- A missing object id, an unknown object, and a malformed `--format` are refused
  with a clear error and a non-zero exit.
