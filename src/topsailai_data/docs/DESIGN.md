# topsailai_data Design Document

## 1. Overview

`topsailai_data` is a Go-based data management system that unifies access to heterogeneous storage backends through a single CLI. Data is split into two categories:

- **Metadata**: descriptive information about a data object. For this project, metadata consists of **object identity** (the object name and stable ID), **path**, **description**, **time** (creation and update timestamps), **status**, and **tags**.
- **Actual data**: the payload itself, which may be plain text or arbitrary files. The mandatory `object.md` file inside an object folder is the primary actual-data carrier.

The system is built around adapter interfaces. Both metadata and actual data can be backed by independent adapters, allowing combinations such as local-only, database + local files, database + S3, and future backends.

This document describes the architecture, core interfaces, file layout conventions, and the first concrete implementation: the **local adapter**.

## 2. Goals and Non-Goals

### Goals

- Provide a single CLI to create, read, update, delete, and search data objects.
- Separate metadata storage from actual data storage so adapters can be mixed and matched.
- Support highly extensible adapter interfaces.
- Implement the local adapter first, with clear file-system semantics.
- Support independent object tags and time-based payload directory layouts.

### Non-Goals

- This phase does not implement database or S3 adapters.
- This phase does not provide network APIs (REST/gRPC).
- This phase does not implement authentication or multi-user isolation.

## 3. Terminology

| Term | Definition |
|------|------------|
| Object | A logical data unit identified by a stable ID and a name. |
| Object folder | A directory whose name equals the object name and which contains the required `object.md` file. |
| Object file | The `object.md` file inside an object folder. It is **actual data**, not metadata; its existence marks the folder as an object boundary. |
| Classify | A directory level used for organization after the time prefix. A classify path is the sequence of directories between the time prefix and the object folder. |
| Tag | A simple string attached to an object. The local adapter stores tags in the independent `tags` file under the object's Hash metadata directory. |
| Metadata | The set `{object ID, object name, path, description, creation time, update time, status, tags}` that describes an object. |
| Actual data | The payload associated with an object. The `object.md` file is the primary actual-data carrier; additional files and sub-directories inside the object folder are also actual data. |
| Adapter | A pluggable implementation of a storage interface. |
| Schema version | A monotonically increasing integer that identifies the persistent storage format. Starts at `1`. |
| Object lock | An advisory `lock` file in the Hash metadata directory, used to coordinate cooperating operations on that object. |
| Soft delete | A deletion strategy that marks an object as `deleted` while preserving its actual data, then later transitions it to `ceased` and removes the actual data. |
| Status | The lifecycle state of an object: `creating`, `active`, `deleted`, or `ceased`. |

## 4. Architecture

```text
+-----------------+
|      CLI        |
+-----------------+
        |
        v
+-----------------+
|  Data Manager   |
+-----------------+
        |
    +---+---+
    |       |
    v       v
+-------+ +-------+
|Metadata| | Actual |
|Adapter | | Adapter|
+-------+ +-------+
```

### 4.1 CLI Layer

The CLI is the only user-facing entry point. It parses commands, builds a `Manager` with the configured adapters, and invokes manager methods. The CLI supports both inline arguments and interactive prompts.

### 4.2 Data Manager

The `Manager` orchestrates metadata and actual data operations. It does not know storage details; it delegates to adapters. The manager is responsible for:

- Validating object names and paths.
- Coordinating metadata writes with actual data writes.
- Enforcing business rules such as tag validation and depth limits.

### 4.3 Adapter Interfaces

Two interfaces are defined:

- `MetadataAdapter`: stores and retrieves object metadata (ID, name, path, description, time, tags, and the opaque `DataRef`).
- `ActualDataAdapter`: stores and retrieves object payloads.

Both adapters operate on a stable object identifier (`ObjectID`) produced by the manager. Adapters are configured independently, so a deployment may use a local metadata adapter with an S3 actual-data adapter in the future.

## 5. Core Data Models

### 5.1 Object

```go
type ObjectStatus string

const (
    ObjectStatusCreating ObjectStatus = "creating"
    ObjectStatusActive   ObjectStatus = "active"
    ObjectStatusDeleted  ObjectStatus = "deleted"
    ObjectStatusCeased   ObjectStatus = "ceased"
)

type Object struct {
    ID            ObjectID
    Name          string
    Path          string
    Description   string
    Tags          []string
    Status        ObjectStatus
    SchemaVersion int
    CreatedAt     time.Time
    UpdatedAt     time.Time
    DataRef       string // adapter-specific reference to actual data
}
```

- `ID`: stable, opaque identifier. In the local adapter it equals the object name; in database adapters it is typically the same value stored as the primary key.
- `Name`: the object name, equal to the object folder name.
- `Path`: the path relative to the local `object/` payload root, e.g. `2026/0714/2323/xyz` or `2026/0714/2323/projects/demo/xyz`.
- `Description`: a short human-readable summary of the object. A description is required when an object is created; it may be supplied explicitly via `--description` or extracted automatically from the YAML frontmatter in `{name}.md`.
- `Tags`: the complete tag set returned by the adapter, loaded from the independent `tags` file locally. The local `metadata.json` does not contain tags.
- `Status`: lifecycle state. New objects start as `creating`, transition to `active` once actual data is written, and are removed through `deleted` to `ceased`.
- `SchemaVersion`: persistent storage format version of this object record. New local records use the current version; incompatible local records are refused.
- `CreatedAt`: creation timestamp, used to generate the time path.
- `UpdatedAt`: last modification timestamp, persisted in the local metadata record independently of payload file modification times.
- `DataRef`: adapter-specific reference. Locally it equals `Path`, is relative to `object/`, and is validated against object identity; it is never an absolute host path.

#### Description and YAML frontmatter fallback

When an object is created, a description is required. The manager first uses an explicit `--description` value if provided. If no explicit description is provided, the manager attempts to populate `Description` from the YAML frontmatter at the beginning of `{name}.md`. The extraction is best-effort:

- Only a leading `--- ... ---` block is considered.
- A bounded prefix of the file (first 8 KiB) is read for efficiency.
- If the frontmatter is missing, malformed, lacks a `description` key, or the value is not a string, the manager returns an error and the object is not created.

When an object with an empty existing description is updated without an explicit description, the manager attempts the same frontmatter extraction. If the frontmatter does not provide a description, the existing description remains empty and the update continues normally.

### 5.2 ObjectID

`ObjectID` is a stable identifier for an object. In the local adapter it is equal to the object name (the folder name). Because an object may be moved to a different classify path, the `ObjectID` must not be derived from the path. Moving an object updates its `Path` but preserves its `ID` and `Name`.

### 5.3 Tag

Tags are simple strings. Duplicates are removed and order is preserved.

The local adapter stores tags only in the independent `tags` file in the object's Hash metadata directory. The public `Object.Tags` field remains available, but `metadata.json` contains no tag field. Tags do not inherit from classify directories, and `meta/classify/` is not created. Tags survive soft deletion and finalization until metadata purge. Tag-file and metadata-record replacement are individually atomic, not a cross-file transaction; a failed later publication may leave an earlier tag replacement visible.

### 5.4 Schema Version and Persistence Format

Every persistent storage backend must record a `schema_version`. The value is a monotonically increasing integer that identifies the on-disk or on-database format. The initial version is `1`.

The local adapter stores `SchemaVersion` in each Hash metadata record and accepts only the current schema version. This layout cutover does not migrate or import an old store. An incompatible record is rejected rather than rewritten. New objects use the current schema version. A future database adapter may maintain its own migration history; that does not imply local migration support.

## 6. Adapter Interfaces

### 6.1 MetadataAdapter

The authoritative signatures are in `pkg/adapters/interfaces.go`. Metadata operations use stable object IDs and object records. The interface includes create/get/update, soft delete, finalization, ceased-only purge, list/search, tag changes, restore, and GC candidate enumeration. Payload removal is coordinated separately by the manager; metadata purge never deletes payload data.

### 6.2 ActualDataAdapter

The actual-data adapter supports two access patterns: **archive** (entire object folder as a tar stream) and **single file** (a named file inside the object).

The authoritative signatures are in `pkg/adapters/interfaces.go`. Location-aware actual-data methods accept a reference string rather than an object ID. Archive/file writes and Move return the resulting reference. Locally references are canonical paths relative to `object/`. Move copies to the destination; the manager publishes the new metadata before deleting the source. Remote references remain adapter-specific.

The local adapter implements both patterns over the object folder. Remote adapters such as S3 may store payloads as single blobs or object-storage keys.

### 6.3 ListOptions

```go
type ListOptions struct {
    Tags   []string
    Offset int
    Limit  int
}
```

## 7. Local Adapter Design

The local adapter stores everything on the local file system. It is split into a `LocalMetadataAdapter` and a `LocalActualDataAdapter`.

### 7.1 Root Directory

The configured store container has sibling `object/` and `meta/` trees. `TOPSAILAI_DATA_ROOT` selects that container; the CLI defaults to `${HOME}/.topsailai/data` when unset. Relative configuration paths are resolved at construction. Existing old-layout stores are not migrated by this cutover.

### 7.2 Object Folder Layout

An object named `xyz` is stored as:

```text
{ROOT}/object/2026/0714/2323/xyz/
    xyz.md          (mandatory actual data)
    <other files>   (optional actual data)
    <sub-directories> (optional actual data)
```

- `xyz.md` is mandatory. It is **actual data** and expresses the real information of the object. Its existence also marks `xyz/` as an object folder.
- Additional files and sub-directories are considered actual data of the object.
- Object metadata lives at `meta/<h[0:2]>/<h[2:4]>/<h[4:6]>/<h>/`, where `h` is the lowercase SHA256 of the exact object ID. The leaf contains `metadata.json`, `tags`, `lock`, `stat.json`, and `stat.lock` as needed.
- The payload folder contains user data only. User files named `metadata.json`, `stat.json`, `.stat.json`, or ending in `.tags`/`.lock` are ordinary actual data, not internal metadata.

### 7.3 ObjectID and Path in the Local Adapter

- `ObjectID` equals the object folder name. For object `xyz`, the ID is `xyz`.
- `Path` and `DataRef` are equal canonical paths relative to `object/`, e.g. `2026/0714/2323/xyz`.
- Because the ID is the folder name, two objects with the same name cannot coexist at different paths in the local adapter. This is a known limitation of the local adapter; database adapters do not have this restriction.
- When an object is moved to a different classify path, its `Path` changes but its `ID` and `Name` remain the same.

### 7.4 Time Path

Objects are placed under a time prefix generated from the object's creation time using **local time**:

```text
{year}/{monthday}/{hourminute}/{object-name}
```

Examples:

- `2026/0714/2323/xyz`
- `2026/0714/2323/projects/demo/xyz`

After the time prefix, users may add custom classify directories. The total depth from `object/` to the object folder must not exceed 11 levels, and the object folder itself counts toward that limit.

### 7.5 Depth Limit

The payload root `object/` itself is level 0; the store-container level is not counted. The time prefix contributes 4 levels (`year`, `monthday`, `hourminute`, `object-name`). Therefore up to 7 additional classify levels may be inserted between `hourminute` and the object name.

```text
level 0: {ROOT}/object
level 1: 2026
level 2: 0714
level 3: 2323
level 4-10: optional classify directories
level 11: object-name
```

The 11-level limit **includes** the object folder. If a proposed path exceeds level 11, the manager returns `ErrDepthExceeded`.

Example of an invalid path:

```text
2026/0714/2323/a/b/c/d/e/f/g/h/xyz
```

This path has 12 levels below the root and therefore exceeds the limit.

### 7.6 UpdatedAt in the Local Adapter

The local adapter persists `CreatedAt` and `UpdatedAt` in the Hash metadata record. Payload timestamps are not the authority for object timestamps.

### 7.7 Metadata Enumeration and Payload Boundaries

Normal Get resolves metadata by the ID hash. List and Search enumerate Hash metadata records and load their independent tag files, without discovering objects by scanning payload Markdown. Creating objects remain hidden from normal queries. A nested Markdown file does not create another metadata record.

The payload scanner and namespace checks still recognize a directory containing its same-named Markdown file as a payload boundary and stop descending there. This protects private object subdirectories; it is not the metadata query source. Collection operations remain unindexed: the accepted 100000-object measurements were List 17.023s and Search 22.384s, with about 1.2 GB cumulative allocations per operation, not peak memory. Scale optimization is deferred separately.

### 7.8 Actual Data Storage

For the local adapter, actual data is stored inside the object folder. The adapter treats the entire object folder as the payload container.

- `WriteArchive` receives a tar stream representing the complete object directory. The adapter extracts the stream into the object folder, replacing any existing files with matching entries. If the stream does not contain `object.md`, the adapter preserves the existing `object.md`; if the stream does contain `object.md`, the stream version replaces the existing one. After extraction, the adapter verifies that `object.md` exists.
- `ReadArchive` returns a tar stream of the folder contents, always including `object.md`.
- `WriteFile` and `ReadFile` operate on individual files within the object folder. Writing `object.md` via `WriteFile` is allowed and follows the same rules as any other file.

Future adapters may store payloads as single blobs or object-storage keys.

### 7.9 Object Locking

Each object uses the `lock` file in its Hash metadata leaf. Locks coordinate cooperating processes only. Namespace custody serializes relocation, metadata-leaf removal, and only the namespace-changing prefix of creation (destination boundary check, ceased-predecessor purge, payload boundary reservation, and the creating record); lock order is namespace then object. Creation releases the namespace gate before writing the payload archive, so a large payload write does not refuse an unrelated object's operation. Mutations re-read the record after acquiring custody.

- Writes, soft deletion, finalization, recovery, and GC acquire object custody.
- Optional read locking retains shared custody until the returned stream is closed.
- Statistics use `stat.lock` for the complete read-modify-write operation and revalidate active status under object custody.
- Finalization removes payload but retains the metadata leaf and its lock files. Only purge removes the leaf.
- These locks do not guarantee safety against hostile concurrent path replacement or power loss.

### 7.10 Soft Delete and Finalization

Lifecycle status is stored in Hash `metadata.json`, not payload `.deleted` or `.ceased` files. Soft delete changes active to deleted and retains payload, tags, and statistics. Finalization removes the entire payload directory before setting ceased. If removal fails, the deleted record remains for retry; if status publication fails after removal, the deleted record also remains retryable. Ceased metadata and tags remain until purge. Statistics are best effort, not a durable event ledger.

Deleted and ceased objects are excluded from normal list/search; `--include-deleted` enables inspection. Show resolves metadata by ID and only renders actual-data sections for active objects.

### 7.11 Lifecycle State-Operation Matrix

The following table maps each object status to the operations that may be performed on it. Operations that are not allowed return an error appropriate for the context (for example, `ErrObjectNotFound` for invisible objects or `ErrObjectLocked` for a locked `active` object).

| Status | Visible in List/Search | Visible in show | Read Actual | Write Actual | Tag | Move | Delete | Allowed Resolution |
|--------|------------------------|-----------------|-------------|--------------|-----|------|--------|-------------------|
| `creating` | No | No | No | Yes (during creation) | No | No | No | `gc` |
| `active` | Yes | Yes | Yes | Yes | Yes | Yes | Yes (soft delete) | — |
| `deleted` | Only with `--include-deleted` | Yes | No | No | No | No | Yes (finalize) | `recover`, `delete`, `gc` |
| `ceased` | Only with `--include-deleted` | Yes | No | No | No | No | No | `gc` (cleanup after retention, or immediate with `--status ceased`) |

- `creating` objects are invisible to normal `List`, `Get`, and search. They may only be resolved by `gc` (which removes incomplete metadata and any partial actual data).
- `active` objects support all operations. Write operations acquire the advisory object lock; `Delete` performs a soft delete that preserves actual data.
- `deleted` objects retain metadata and actual data, but actual-data reads are refused because reads require `active` status. `recover` restores the object to `active` without requiring `--from`, after which reads work again. `Delete` finalizes the object by removing actual data and transitioning it to `ceased`. `gc --status deleted` finalizes all `deleted` objects.
- `ceased` objects retain only metadata. No actual-data operations are permitted. They are eligible for cleanup by `gc` after `TOPSAILAI_DATA_CEASED_RETENTION_DAYS`. When `gc --status ceased` is explicitly requested, all `ceased` objects are removed immediately, ignoring the retention window.

## Local Git audit history

Automatic audit commits are opt-in. `TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT`
defaults to `false`, and while it is off no repository is initialized, no
`.gitignore` is installed, no permission repair runs, and no audit wrapper is
installed, so a command cannot create a commit on its own. An operator turns the
switch on when the store can guarantee a safe snapshot.

With the switch on, `pkg/gitstore` resolves symlinks and asks Git for the
containing repository. A client store reuses that repository and initializes one
at the store root only when no containing repository exists. The server forces a
separate repository at every `spaces/<user-id>` root.
Every audit commit records the author name from
`TOPSAILAI_DATA_GIT_AUDIT_AUTHOR_NAME`, which defaults to `topsailai-data` and
falls back to that default when the value is blank, because Git refuses an empty
author name. The author email stays `topsailai-data@localhost`: the audit
history is local-only and never pushed, so the address is a stable placeholder
rather than an operator identity.

Every Git subprocess sets the store as its process working directory and also
passes `git -C <store>`. Both the staged-change check and the commit are
store-scoped: staged work outside the store belongs to another owner, so it
neither blocks the audit nor enters the audit commit. The managed `.gitignore`
excludes only runtime paths:

```gitignore
/.topsailai-data-namespace.lock
/meta/**/lock
/meta/**/stat.lock
/meta/**/stat.json
/.env
/.env.*
/object/**/.topsailai-data-write-*
/**/.metadata-*.tmp
/**/.tags-*.tmp
/**/.stat-*.tmp
/**/.layout-marker-*.tmp
/**/.topsailai-*
```

The managed block is replaced in place when it differs, so an existing store
receives new rules instead of keeping the block it was created with. A payload
lock file shaped `<object>/<name>/<name>.lock` cannot be expressed in
`.gitignore` without hiding legitimate payload files, so the snapshot drops it
from the audit index by shape.

A snapshot refuses only when the store itself has staged changes, because mixing
someone else's staged work into an audit commit would corrupt both. The commit
is built in a private index (`GIT_INDEX_FILE`) seeded from `HEAD`, staged with
`git add -A -- <store pathspec>`, written with `write-tree`, and created with
`commit-tree`; it is published with `update-ref HEAD <new> <old>` as a
compare-and-swap, so a concurrent commit is never discarded. The shared index is
then synced for the committed paths only, so a path another process staged
during the window keeps its staged entry.

A snapshot also refuses a candidate tree that deletes at least 10 tracked
files, so an automatic commit never records a bulk deletion no operator
reviewed. Before counting, it compares the previous and candidate trees with
Git rename detection (`-M -l0`). Moves with sufficiently similar edited content
are therefore counted as renames rather than deletions, and the explicit rename
limit prevents an old Git default or repository setting from silently degrading
a large move into additions and deletions. The refusal reports both the real
deletion count and the ignored rename count. A deletion that a transfer admission
gate reviewed and admitted is the exception: the transfer carries that admission
through the context, so the snapshot records the deletion instead of refusing
it. Without the exception the refusal would leave the space dirty and block
every later transfer.

The local-only `git` command group exposes that repository without bypassing
these rules. `git commit -m <message>` calls the same private-index snapshot
path as automatic auditing. Repeatable `--path <store-relative-path>` selectors
commit only named paths, while repeatable `--object <id>` selectors resolve and
commit both the object's metadata directory and current payload directory;
without selectors the whole store is committed. Only selected staged paths are
refused, so another session's unrelated pending store changes remain untouched.
All forms retain the bulk-deletion ceiling and compare-and-swap publication.
Rename detection (`-M`) is applied to the deletion check, so moving files or
folders does not count as deleting them. A clean selection prints a successful
nothing-to-commit result; when other store changes are still pending it names
how many remain uncommitted. A selected path must exist in the working tree or
in `HEAD`, so a typo is refused with the store-relative path instead of a Git
pathspec error. The runtime exclusions are emitted before the positive paths,
because Git drops a nested untracked positive path when exclude pathspecs
follow it. The command never initializes a repository; the store
must already belong to one.

The read-only commands are `git log`, `git status`, `git diff`, `git show`,
`git tree`, and `git cat`. All path-bearing results are scoped to and relative
to the store root, including when the store is a subtree of a larger repository.
Log records contain the full and short hash, author name and email, RFC3339
commit time, parents, subject, and body. Diff and show records include status,
rename source, and text line counts. Tree records include path, mode, object
type, hash, and size. `git cat` reads exact bytes from one commit; with
`--object <id>` it first reads that commit's Hash metadata record to resolve the
object's historical payload path. Binary stdout is refused and requires
`--out`. Structured commands default to YAML and accept either `--format json`
or `--json`.

Successful mutations request a best-effort commit. Initialization errors stop
opening the store, but a later commit failure is logged rather than changing the
result of a durable object operation. The implementation has no push path.
Because Git records regular files as mode `100644`, initialization repairs
metadata records, tag authorities, statistics records, metadata locks, and
statistics locks to mode `0600` after a checkout. Operators using Git rollback
must run the product once before reading metadata through another tool so this
repair is applied.

This history is only for diff, audit, and rollback. It has no CAS, storage lock,
or transaction spanning payload, description, and tags; it is not part of sync
conflict prevention. `TOPSAILAI_DATA_TRACK_STAT=false` is recommended for stores
whose operators also want to suppress statistic churn, while path exclusions
remain the primary protection. The switch does not make append writes atomic,
does not add a cross-process mutex, and does not stop audit commits from landing
in a repository that has a remote; an operator who enables it accepts those
limits.

## 8. CLI Commands

The CLI is named `topsailai-data`. Commands include:

| Command | Purpose |
|---------|---------|
| `version [--format text\|yaml\|json]` | Print the build version, commit, and build date. The values are injected at build time through the linker, so they describe the source the binary was compiled from. A plain `go build` reports `dev` and `unknown` instead of failing. The query is answered before configuration loading, so it works even when the store configuration is broken. `--version`, `-v`, and `-version` are equivalent top-level spellings. |
| `create <object> [--classify dir1/dir2/...] [--tag tag1,tag2] [--description <text>] [--from <path|->]` | Create a new object. Markdown content is required and must include the mandatory `{object}.md` file; it can be supplied via `--from` or stdin. A description is required and may be provided with `--description` or extracted from the `description` field in the YAML frontmatter of `{object}.md`. If neither source provides a description, creation fails. Optional classify directories may follow the time prefix. |
| `show <id>` | Display metadata of an object. For `active` objects also display the markdown content and folder structure; for `deleted` or `ceased` objects only metadata is shown. |
| `update <id> [--description <text>]` | Update an object's metadata. Currently supports updating the description; `--description ""` clears it. |
| `move <id> <new-classify...>` | Move an object to a different classify path. The ID and name do not change. |
| `delete <id>` | Soft-delete an active object. Marks the object as `deleted` but preserves actual data so it can be recovered. |
| `list [--include-deleted] [--offset n] [--limit n] [--format yaml|json]` | List active objects, optionally paginated. The default output format is YAML; use `--format json` for machine-readable JSON. |
| `search <query> [--include-deleted] [--offset n] [--limit n] [--format yaml|json]` | Search objects by name, tag, or classify path. Use `|` in `<query>` for OR logic (e.g. `foo|bar`). Spaces, tabs, and backslash escapes are not supported. The default output format is YAML; use `--format json` for machine-readable JSON. |
| `search-content <pattern> --object <id>[,<id>...] [--context n] [--case-sensitive] [--format yaml|json]` | Search the text inside the Markdown payload files of one or more objects. `--object` is required, repeatable, and accepts comma-separated ids. Only files whose name ends with `.md` (at any depth) are opened; other extensions are never read. `<pattern>` is a regular expression matched line by line, case-insensitive unless `--case-sensitive`. Output is a list of `{object, file, matches}` entries for the files with at least one match, where each match line keeps the `read-context` syntax (`{n}:line`, `{n}-line`). Output is bounded by `TOPSAILAI_DATA_SEARCH_CONTENT_MAX_BYTES` (default 65536); a truncated response stays valid YAML or JSON and ends with shown and total output-line and matching-line counts. The scan does not increment `read_count`. An invalid pattern or an unknown object id is an error, never an empty result. No match prints `[]`. Every run scans the named objects' Markdown files; there is no index. |
| `cat-content <id> [file...] [--max-bytes n] [--format text\|yaml\|json]` | Print the text of the Markdown payload files of one object in a single call. Without file arguments every file whose name ends with `.md` is printed, at any depth. Each file starts with `--- file: <path> ---`. The whole output is bounded by `--max-bytes` (default the configured file read limit, `-1` lifts it); the cut falls on a complete character and remaining files are reported as omitted. Binary files are skipped and reported. Read-only: it does not advance the object's read counter. |
| `tag add <id> <tag>` | Add a tag to an object. |
| `tag remove <id> <tag>` | Remove a tag from an object. |
| `get <id> <object-file> [--out <local-path\|->]` | Read a single actual data file from an object. The second argument names the file inside the object, not a local destination. Text content goes to stdout unless `--out` names a local file; `--out -` explicitly selects stdout. Binary content requires `--out` and is refused on the stdout path. A local output is written through a temporary file and published by rename, so a failure leaves an existing destination untouched. |
| `get-archive <id> [--out <local-path\|->]` | Output the actual data archive (tar) of an object to a local file written the same atomic way. The archive is a tar stream and therefore binary, so `--out` is required and stdout is refused. |
| `put <id> <dest-file> [--from <src-file|->] [--force]` | Create a single actual data file in an object. An existing destination is refused unless `--force` is explicit. `<dest-file>` is the filename inside the object; the source is read from `--from` or from redirected stdin. |
| `put-archive <id> <archive>` | Replace object actual data from a tar archive. |
| `encrypt <output.enc> [--from <path\|->] [--text <text>] [--object <id>] [--cipher xchacha20-poly1305\|aes-256-gcm] [--key-file <path>] [--force]` | Encrypt one file or literal text into a standalone binary `.enc` file. Without `--object` the output is a local path; with `--object` it is a file path inside that object and must end with `.enc`. An existing target is refused unless `--force` is present. Local-path-only operation does not initialize or lock a store. The object's Markdown, metadata, tags, and lifecycle are unchanged. The passphrase is read from the controlling terminal without echo or from an owner-only (`0600`) key file; it is never accepted in an argument or environment variable and never logged. |
| `decrypt <input.enc> [--object <id>] [--out <local-path\|->] [--key-file <path>]` | Decrypt one `.enc` file, local or inside an object. Without `--out`, or with `--out -`, verified text plaintext goes to stdout; binary plaintext requires `--out` and is refused on the stdout path. Stdout receives nothing until the complete container is verified. A local output is written through a temporary file so a failure leaves an existing destination untouched. Local-path-only operation does not initialize or lock a store. A wrong passphrase and modified ciphertext return the same error. |
| `recover <id>` | Restore a `deleted` object to `active`. The object's actual data must still exist. Returns an error for `creating`, `active`, or `ceased` objects. |
| `gc [--dry-run] [--status creating|deleted|ceased]` | Scan and clean up objects in the specified status. Default scans `creating` and `ceased`, honoring `TOPSAILAI_DATA_CEASED_RETENTION_DAYS`. When `--status ceased` is explicitly provided, all ceased objects are removed immediately. |

Search queries are case-insensitive substring matches against object names, tags, and classify paths. Multiple terms separated by `|` are combined with OR semantics: an object matches if any term matches its name, tags, or classify path. Queries containing spaces, tabs, or backslash escapes are rejected with a clear error.

All commands support interactive mode when invoked without inline arguments.
Write commands always acquire the object lock by default.

### 8.1 The `get` Argument and Binary Output Safety

`get <id> <object-file>` writes one file from an object's actual data to
standard output, or to a local file when `--out` names one. The second argument
is the file name **inside the object**, not a local destination. Omitting `--out`
keeps the historical default and writes text content to stdout, so a redirect
still produces a local copy; binary content must name the destination:

```text
topsailai-data get <id> <id>.md > ./local-file.md
topsailai-data get <id> <id>.md --out ./local-file.md
topsailai-data get <id> photo.png --out ./photo.png
```

`--out -` explicitly selects standard output, matching `decrypt`. A local
output is written through a temporary file beside the destination and published
by rename, so a failure leaves an existing destination untouched. An empty
`--out` value is refused instead of falling through to stdout, and an existing
folder is refused before a temporary file is created beside it.

A local path in the second argument is not treated as a destination. A relative
path such as `./local.md` is resolved inside the object and fails with
`object not found: file "./local.md"`; an absolute path fails with
`filename must be relative`. When the name happens to match a file inside the
object, the command succeeds and prints that file, which is not the file the
caller meant. The `get` help text states all three outcomes so the mistake is
visible before it is made.

Binary content requires `--out`. Whether stdout is a terminal, a pipe, or a
redirect, every chunk of the stream is inspected, and a NUL byte or a sequence
that is not valid UTF-8 makes the command fail with `"<file>" is binary content
and cannot be written to stdout; pass --out <path> to save it to a file`. A
redirect is refused too, because a piped stream reports success while handing
the caller unreadable bytes, and the same bytes flood a terminal when it is a
terminal. Text content is unaffected: without `--out` it streams to stdout
unchanged, so a redirect remains an exact copy of a text file. A rune cut by a
chunk boundary is carried to the next chunk instead of being judged invalid, so
a text stream split at an arbitrary offset is not misreported as binary.
`get-archive` applies the same rule, and its tar stream is binary by nature, so
it always requires `--out`.

`decrypt` shares the same guard and the same `--out` convention, so a decrypted
binary payload is refused on the stdout path and written to a file when `--out`
is given.

### 8.2 Build Version Reporting

The CLI reports the build metadata of the running binary. The values are
injected at build time through the linker into `pkg/version`, so the binary
describes the source it was compiled from instead of carrying a hand-maintained
constant.

- `Version` is the release version, normally a git tag; `Commit` is the git
  commit; `BuildDate` is the UTC build timestamp in RFC3339 format.
- The `Makefile` derives the values from git and `date`, and each value can be
  overridden on the command line, for example `make build VERSION=v1.2.3`.
- A plain `go build` leaves the values empty. The package then reports `dev`,
  `unknown`, and `unknown`, so a version query never fails because build
  metadata is absent.
- The query is answered before configuration loading and adapter
  initialization, so it succeeds even when the store configuration is broken or
  the data root is unavailable. A version query never reads or modifies the
  store.
- `version` and the top-level `--version`, `-v`, and `-version` spellings are
  equivalent. `--format text` prints one human-readable line and is the default;
  `--format yaml` and `--format json` print the three fields with the stable keys
  `version`, `commit`, and `build_date`. An unsupported format is rejected with
  an error and no output.

### 8.3 Static Linking

`make build` produces a statically linked binary by default. The Makefile sets
`CGO_ENABLED=0`, so the compiler emits an executable that links no shared
library at all: `file` reports `statically linked` and `ldd` reports
`not a dynamic executable`.

The project imports no cgo package and depends on no cgo-only library, so
disabling cgo removes no capability. A static binary is the default because it
runs on any Linux host and inside a minimal container image that ships no libc,
which is what makes the container image independent of the host's C library.

`CGO_ENABLED` is a Makefile variable, so a future dependency that genuinely
requires cgo can be built with `make build CGO_ENABLED=1` without editing the
Makefile. The container image sets `CGO_ENABLED=0` itself in
`docker/Dockerfile`, so the image build does not depend on the Makefile.

## 9. Error Handling

The manager and adapters define sentinel errors:

```go
var (
    ErrObjectNotFound = errors.New("object not found")
    ErrObjectExists   = errors.New("object already exists")
    ErrDepthExceeded  = errors.New("object path exceeds maximum depth")
    ErrInvalidName    = errors.New("invalid object name")
    ErrObjectLocked   = errors.New("object is locked by another operation")
)
```

Errors are wrapped with context using `fmt.Errorf("...: %w", err)` so callers can inspect causes.

### 9.1 Boundary Cases

- A payload folder missing its same-name Markdown boundary is invalid; a metadata record is not discovered or recreated from arbitrary payload files.
- Duplicate tags on one object are deduplicated; the first occurrence wins.
- Creating an object whose path already exists returns `ErrObjectExists`.
- Deleting an active object marks it as `deleted` and preserves actual data; finalization removes actual data and transitions the object to `ceased`.
- Scanning stops at object boundaries; nested `object.md` files are ignored.
- Moving an object updates its `Path` but preserves its `ID` and `Name`.
- The `show` command resolves an object through its metadata record and therefore works for any status. Actual data content and folder structure are displayed only when the object's status is `active`; for `deleted` and `ceased` objects only metadata is shown.
- In the local adapter, two objects cannot share the same name at different paths.
- Adapter errors name store-relative paths (for example `2026/1222/0346/notes/a.md`), never the absolute host store path, so a failure message cannot disclose the deployment layout.

## 10. Database Metadata Adapter Design

A database-backed metadata adapter implements the same `MetadataAdapter` interface. It stores the same logical `Object` model, but persists metadata in relational tables.

### 10.1 Schema

#### objects table

| Column | Type | Notes |
|--------|------|-------|
| `object_id` | string, primary key | Stable ID. In local adapter terms this equals the object name. |
| `name` | string, not null | Object name, same as `object_id` in the local adapter. |
| `path` | string, not null, unique | Full relative path, e.g. `2026/0714/2323/xyz`. |
| `description` | string | Optional human-readable summary. |
| `created_at` | timestamp, not null | Creation time. |
| `updated_at` | timestamp, not null | Last update time. |
| `status` | enum('creating','active','deleted','ceased'), not null default 'active' | Object lifecycle status. |
| `data_ref` | string | Opaque reference to actual data. |
| `schema_version` | integer, not null default 1 | Persistent storage format version. |

#### object_tags table

| Column | Type | Notes |
|--------|------|-------|
| `object_id` | string, FK → objects | Part of composite primary key. |
| `tag` | string | Part of composite primary key. |

#### schema_migrations table

| Column | Type | Notes |
|--------|------|-------|
| `version` | integer, primary key | Applied migration version. |
| `applied_at` | timestamp, not null | When the migration was applied. |

### 10.2 Tag Storage

Tags are stored per object in the `object_tags` table and nowhere else. There is no
classify-level tag table and no inheritance: the rows for one `object_id` are the
complete tag set of that object.

The contract is that `Object.Tags` returned by the adapter equals the `object_tags`
rows for that object, deduplicated. No adapter may synthesize tags from the object's
path or from any ancestor directory.

### 10.3 Object Boundary in the Database Adapter

A future database adapter represents objects by rows rather than payload scans. As with local metadata enumeration, nested payload files do not create metadata records. Payload namespace validation must prevent one object from owning a descendant of another object's payload path.

## 11. Extensibility

New adapters are added by implementing `MetadataAdapter` or `ActualDataAdapter`. The manager does not change when a new adapter is introduced. Configuration selects adapters via environment variables:

- `TOPSAILAI_DATA_METADATA_ADAPTER`: e.g. `local`, `postgres`.
- `TOPSAILAI_DATA_ACTUAL_DATA_ADAPTER`: e.g. `local`, `s3`.

Adapter-specific settings use the `TOPSAILAI_DATA_{ADAPTER}_{KEY}` pattern. For example:

- `TOPSAILAI_DATA_LOCAL_ROOT`
- `TOPSAILAI_DATA_POSTGRES_DSN`
- `TOPSAILAI_DATA_S3_BUCKET`

A factory function maps adapter names to constructors:

```go
type MetadataAdapterFactory func(ctx context.Context, cfg map[string]string) (MetadataAdapter, error)
```

### 11.1 Cross-Adapter DataRef

The manager coordinates a stable ID, an adapter-specific payload reference, and lifecycle metadata. The current local implementation determines its relative reference before publishing creating metadata, writes payload, then publishes active metadata. Local records validate `Path` and `DataRef` against the same object identity. Other adapters must define their reference resolution and failure semantics explicitly; this document does not promise unsupported remote combinations.

## 12. Manager Operation Flows

The `Manager` is responsible for orchestrating metadata and actual data adapters so that cross-adapter operations remain consistent and recoverable.

### 12.1 Create Object

1. Validate the name, tags, classify path, mandatory Markdown, and description before publication.
2. Acquire namespace custody and check the destination boundary and existing ID. Active, creating, and deleted IDs cannot be replaced; a ceased ID is purged under custody before replacement.
3. Acquire the Hash object lock, reserve the payload directory with its same-name Markdown boundary, and publish creating metadata with relative `Path`/`DataRef`. The namespace gate is released here, before the payload is written.
4. Under object custody alone, write the archive, publish active metadata, and record the write statistic. Failures after creating publication retain the creating record and partial payload for GC; errors are returned, not converted to success. Failure before record publication can leave a boundary or Hash leaf without a record; it is not automatically a normal GC candidate.
5. Release object custody.

Creation inspects the archive in memory before persistence, so memory use is proportional to archive size.

### 12.2 Update Actual Data

Acquire Hash object custody, re-read active metadata, write using the relative reference, then publish the updated timestamp. Single-file replacement is atomic. Archive replacement is atomic at the payload level: the archive is extracted into a reserved staging directory beside the object directory, the tar trailer is required, and the mandatory Markdown is verified before the staged directory is published by rename, so a truncated or failed upload leaves the previous payload intact. If later metadata publication fails, report the error without deleting the existing payload; the payload has already been replaced, so the timestamp may lag the content.

### 12.3 Delete Object

Under namespace and object custody, re-read the record. Active becomes deleted without removing payload. A second delete on a deleted object removes the payload directory, then publishes ceased. A cleanup error preserves the retry record and is returned. Finalization retains metadata, tags, and lock files; it is not purge.

### 12.4 Move Object

Under namespace and object custody, re-read active metadata and validate the destination. Copy payload with its boundary established first, publish the new relative `Path`/`DataRef`, then delete the source. ID, name, and tags remain unchanged. Publication failure retains the original reference and source; source-cleanup failure after publication is returned while the new reference remains authoritative.

### 12.5 Failure Strategy

Each file publication may be atomic, and archive replacement publishes the payload atomically, but tags plus metadata, the payload plus description plus tags of a transfer, and cross-directory move are not multi-file transactions. Retain recovery records when cleanup fails, return the original failure with context, and do not claim all-or-nothing rollback or power-loss durability.

### 12.6 Recover Object

Acquire namespace and object custody, re-read deleted status, verify actual data or apply an explicitly supplied archive, then restore active metadata. Recovery preserves tags and resumes statistics. Active, creating, and ceased objects cannot be recovered.

### 12.7 Garbage Collect Objects

`gc` cleans up objects based on their lifecycle status.

- Default behavior (no `--status` flag): scan `creating` objects and `ceased` objects. Remove `creating` objects and their partial actual data immediately. Remove `ceased` objects only after `TOPSAILAI_DATA_CEASED_RETENTION_DAYS`.
- `--status creating`: remove all `creating` objects immediately.
- `--status deleted`: finalize all `deleted` objects to `ceased` after actual data removal succeeds.
- `--status ceased`: remove all `ceased` objects immediately, ignoring the retention window. Use this when you want to force cleanup before the retention period expires.

`--dry-run` reports what would be removed without making changes.

## 13. Configuration and Environment Variables

Every setting is read once by `config.Load` at the CLI boundary and passed
downward as an explicit value; the manager, adapters, and file tool never read
the process environment. Two documented exceptions read
`TOPSAILAI_DATA_SERVER_*` directly, because they need the peer address before a
manager exists: the `serve`, `push`, `pull`, and `sync` commands in `pkg/cli`,
and the `-t/--target` selection in `cmd/topsailai-data`.

A setting is resolved from the first source that supplies a non-empty value:

1. the real process environment;
2. `./.env.local` in the current working directory;
3. `./.env` in the current working directory;
4. `<executable dir>/.env.local`;
5. `<executable dir>/.env`;
6. `<store root>/.env.local`;
7. `<store root>/.env`;
8. the built-in default.

`.env.local` therefore overrides `.env` inside one location, and a process
environment variable overrides every file. `.env` only fills keys `.env.local`
does not define. The dotenv files are read from three locations in order: the
current working directory, the directory holding the running executable after
symlinks are resolved, and the store root. The first location that defines a key
wins. A parent directory is never searched. The store root is resolved only
after the first two locations are applied, because either may declare
`TOPSAILAI_DATA_ROOT`; when no source declares it, the built-in default is used
as the third location. A missing location is skipped and a directory reached
twice is read once, so the store-root location contributes only for an existing
store. Both files are gitignored.

`docs/Environment_Variables.md` is the authoritative reference for every
variable, its default, and whether the current implementation consumes it.

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `TOPSAILAI_DATA_ROOT` | no | `${HOME}/.topsailai/data` | Root directory for the local adapter. |
| `TOPSAILAI_DATA_METADATA_ADAPTER` | no | `local` | Metadata adapter name. |
| `TOPSAILAI_DATA_ACTUAL_DATA_ADAPTER` | no | `local` | Actual data adapter name. |
| `TOPSAILAI_DATA_LOG_LEVEL` | no | `INFO` | Log level for the CLI. Accepted and upper-cased, but not yet applied to the logger. |
| `TOPSAILAI_DATA_READ_LOCK` | no | `0` | If `1`, read operations acquire the object lock. |
| `TOPSAILAI_DATA_INCLUDE_DELETED` | no | `false` | If `true`, list/search operations include objects with status `deleted` or `ceased`. |
| `TOPSAILAI_DATA_CEASED_RETENTION_DAYS` | no | `30` | Number of days to retain `ceased` metadata before cleanup. |
| `TOPSAILAI_DATA_TRACK_STAT` | no | `true` | If `false`, successful operations stop updating usage statistics. |
| `TOPSAILAI_DATA_STAT_FLUSH` | no | `sync` | Accepted values are `sync` and `async`. Validated, but statistics are always written synchronously. |
| `TOPSAILAI_DATA_FILE_MAX_BYTES` | no | `30000` | Byte limit applied when reading a file whose extension is not whitelisted. |
| `TOPSAILAI_DATA_SEARCH_CONTENT_MAX_BYTES` | no | `65536` | Maximum serialized `search-content` output size. Must be at least 1024 bytes. |
| `TOPSAILAI_DATA_FILE_WHITE_LIST_NO_TRUNCATE_EXT` | no | built-in list | Comma-separated extension override for the no-truncate whitelist. `*` disables truncation; `!*` forces it. |
All paths in configuration are resolved relative to the process working directory or as absolute paths. No hardcoded paths are used.

## 14. Logging

Logging uses the standard library `log/slog` with its default handler. The CLI
does not open a log file and does not rotate one, so no log-file size, backup, or
retention variable exists. A durable log is produced by redirecting standard
error to a file and rotating it with an external tool.

## 15. Testing Strategy

Unit tests target the manager and local adapter with high coverage, focusing on critical paths. Each unit test uses `t.TempDir()` as the local adapter root so tests are isolated and do not depend on external state.

Key test areas:

- Object creation with valid and invalid names.
- Time-path generation and depth enforcement.
- Tag validation, deduplication, and independent tag-file persistence.
- Metadata scanning and object-boundary detection.
- Actual data archive read/write, single-file read/write, and deletion.
- Adapter factory selection.
- Object locking and soft-delete state transitions.
- Schema compatibility refusal without old-store migration.

Integration tests verify CLI commands against a temporary root directory configured via the `TOPSAILAI_DATA_ROOT` environment variable.

## 16. Project Structure

```text
project/
├── cmd/topsailai-data/
├── docs/DESIGN.md
├── pkg/
│   ├── adapters/local/
│   ├── cli/
│   ├── config/
│   ├── errors/
│   ├── filetool/
│   ├── manager/
│   ├── models/
│   └── objectfs/
├── skills/
│   ├── README.md
│   └── topsailai-data/
└── tests/bdd/
```

## 17. Future Work

- Implement `postgres` metadata adapter.
- Implement `s3` actual data adapter.
- Add search indexing for fast tag-based queries.
- Add import/export commands for backup and migration.

## 18. Summary

`topsailai_data` separates metadata from actual data through adapter interfaces, enabling flexible backend combinations. The local adapter uses a time-based directory layout and mandatory `object.md` files as actual-data carriers. Tags are stored in each object's independent Hash metadata `tags` file, excluded from `metadata.json`, with no classify tag inheritance. Object creation requires non-empty markdown content and a description, which may be supplied explicitly or extracted from YAML frontmatter. Payload namespace boundaries use same-named `.md` files; normal object queries enumerate Hash metadata rather than payload files. The metadata model includes `ID`, `Name`, `Path`, `Description`, `CreatedAt`, `UpdatedAt`, `Status`, `SchemaVersion`, and `Tags`, with `ObjectID` stable across moves. A database metadata adapter can implement the same interface using an `objects` table and an `object_tags` table. The design prioritizes extensibility, clear conventions, and testability.


## 19. Write-source safety

Single-file `put` rejects a source that is the same file as the destination, including filesystem aliases such as symlinks and hard links. The existing destination is replaced atomically through a temporary file in the destination directory followed by rename; failed writes leave the previous destination unchanged.

`put-archive` and `recover --from` reject file-backed archive sources that overlap the target object directory or any file that the archive write may clear or replace. The rejection occurs before cleanup, extraction, or lifecycle metadata updates, preserving the original object data and status.

The local adapter reserves the `.topsailai-data-write-*` namespace for temporary replacements. Reserved temporary files are excluded from archive reads, folder-tree output, existence checks, and move copies. Expired reserved temporary files are removed recursively at object cleanup/GC boundaries after 24 hours; fresh and unrelated files are preserved, and directory symlinks are not traversed.

Every `file` write holds the object's meta lock across the whole
read-modify-write, so a competing writer fails with `ErrObjectLocked` rather
than silently discarding an update. See §20.9 for the streaming and
lock-scoped write contract.

## 20. File and Folder Command Group

The `file` command group exposes the file and folder capabilities of the
TopsailAI file tool through the same CLI, scoped to the actual data of one data
object. It is implemented in `pkg/filetool` as a reusable library,
`pkg/objectfs` as the adapter that presents an object's actual data as a file
system, and `pkg/cli/file_commands.go` as the argument-parsing layer.

Every subcommand requires `--object <id>`. There is no operating-system mode:
a file command without `--object` is rejected, so the group can never silently
read or write a path outside a data object.

### 20.1 Capability Inventory

| Subcommand | Capability | Arguments |
|------------|------------|-----------|
| `read` | Read a file, optionally a byte window | `<file_path> --object <id> [--seek n] [--size n]` |
| `read-lines` | Read a line range | `<file_path> --object <id> [--start n] [--end n]` |
| `read-around` | Read context around one line | `<file_path> <line_number> --object <id> [--context n]` |
| `read-context` | Read lines matching a pattern with context | `<file_path> <pattern> --object <id> [--context n] [--case-sensitive]` |
| `read-files` | Read several files into one map | `<file_path...> --object <id> [--format yaml\|json]` |
| `write` | Write content, optionally at a byte offset | `<file_path> --object <id> [--content <text>\|--from <path\|->] [--seek n] [--insert]` |
| `append` | Append content | `<file_path> --object <id> [--content <text>\|--from <path\|->]` |
| `exists` | Check several paths for existence | `<name=path...> --object <id> [--format yaml\|json]` |
| `mkdirs` | Create folders, each seeded with an `AGENTS.md` marker | `<dir...> --object <id>` |
| `list-dirs` | List several folders | `<dir...> --object <id> [--format yaml\|json]` |
| `list` | List and count immediate regular files in one folder | `<folder> --object <id> [--sort name:asc\|name:desc] [--limit n] [--format yaml\|json]` |
| `size` | Report a file size in bytes | `<file_path> --object <id>` |
| `overwrite-lines` | Replace a line range and return a diff | `<file_path> <start_num> --object <id> [--end n] [--content <text>\|--from <path\|->]` |
| `insert` | Insert content before or after a line and return a diff | `<file_path> <line_num> --object <id> [--content <text>\|--from <path\|->] [--before]` |
| `mv` | Move or rename one regular file inside the object | `<source> <destination> --object <id> [--force]` |
| `delete` | Remove one file | `<file_path> --object <id>` |

### 20.2 Object Scoping

`--object <id>` names the data object whose actual data the command operates
on. The object folder is the root of every path:

- A path is interpreted relative to the object folder. `notes/a.md` addresses
  the file `notes/a.md` inside that object, never a file on the host.
- A leading slash is ignored, so `/notes/a.md` and `notes/a.md` are the same
  file.
- An empty path addresses the object root. `list-dirs ""` and `list-dirs .`
  both list the top level of the object folder.
- A path containing a `..` segment, such as `../outside.md`, is rejected before
  normalization. This prevents a caller from silently addressing a different
  file at the object root while still ensuring no path can escape the object.
- An unknown object id returns `ErrObjectNotFound` before any file is touched.

Because every operation is routed through the manager, the guarantees of the
object store apply unchanged:

- Write operations acquire the advisory object lock.
- `put` and whole-file `file write` are create-only by default. An existing
  destination is refused without mutation; `--force` permits an intentional
  atomic replacement through a temporary file followed by rename.
- Read and write operations update the object's usage statistics.
- Hash metadata is outside the payload root and cannot be addressed through file commands. User files named `metadata.json`, `stat.json`, `.stat.json`, or `<object>.lock` are ordinary actual data. The mandatory `<object>.md` remains actual data; `.topsailai-data-write-*` remains reserved for internal replacements.

`mkdirs` creates every missing level of the requested path and writes an
`AGENTS.md` marker into each level it creates. Object storage has no meaningful
empty folder, so a folder becomes discoverable only once it holds a file; the
marker is what makes an explicitly created folder visible to `list-dirs` and
`exists`. Ordinary file writes create only the requested file and do not seed
markers in implicit parent folders.

- A level that already exists is skipped, so an existing `AGENTS.md` is never
  overwritten and a populated folder receives no marker.
- The object root is never modified: `mkdirs .` and `mkdirs ""` succeed without
  writing a marker.
- The marker is written through the manager, so the object lock, the atomic
  replacement, and the write statistics apply exactly as for any other write.
- The absolute-path requirement of the original tool does not apply in object
  mode, because every path is already relative to the object folder.

### 20.3 Preserved Behaviour Contracts

- `--seek` and `--size` are byte offsets. A negative `--seek` counts from the
  end of the file; `--size -1` reads to the end.
- Content whose extension is not whitelisted is truncated at
  `TOPSAILAI_DATA_FILE_MAX_BYTES` and the suffix ` ... (force to truncate)` is
  appended. Whitelisted extensions are returned in full.
- The whitelist override accepts `*` to disable truncation for every extension
  and `!*` to force truncation for every extension.
- Encoding is detected from a bounded leading sample and decoded incrementally;
  undecodable bytes are replaced so a partially corrupted file still yields
  readable text.
- `--end 0` addresses only `--start`; `--end -1` reads through the end of the
  file; any other negative value is rejected.
- `overwrite-lines` and `insert` preserve the surrounding line endings and
  return only a unified diff. Callers must re-read the file before another line
  edit because line numbers may have changed.
- `read-files`, `list-dirs`, and `exists` record a per-item failure instead of
  hiding the other items.

### 20.4 Content Source Precedence

The four content-writing subcommands (`write`, `append`, `overwrite-lines`,
`insert`) resolve their content from the same ordered sources:

1. `--from <path>`, which reads a file.
2. `--from -`, which reads standard input.
3. An explicit `--content` value, including an explicit empty value.
4. Redirected standard input when neither `--content` nor `--from` is given.
5. Empty content when standard input is an interactive terminal.

`--from` wins over `--content` so a caller can pass a file without quoting its
text. This ordering predates the standard-input fallback and is preserved.

The distinction between an absent `--content` and an explicitly empty
`--content ""` is preserved, because an empty value is a meaningful request:
`overwrite-lines` with empty content deletes the addressed line range. When
`--from` is absent, a caller that passes `--content ""` therefore never blocks
on standard input.

When standard input is an interactive terminal and no content source is given,
the content stays empty instead of waiting for input, so an interactive
invocation never hangs. This matches the convention already used by `create`
and `put`.

### 20.5 Documented Deviation

The TopsailAI file tool counts `seek` and `size` in characters because Python
strings are character indexed. This implementation counts bytes because Go
strings are byte indexed. For ASCII and UTF-8 text the two agree; for
multi-byte characters a byte offset may land inside a character. Callers that
need character-accurate windows on multi-byte text must account for this.

### 20.6 Configuration Boundary

`TOPSAILAI_DATA_FILE_MAX_BYTES` and
`TOPSAILAI_DATA_FILE_WHITE_LIST_NO_TRUNCATE_EXT` are read once by
`config.Load` at the CLI boundary and passed to the library as an explicit
`filetool.Options` value. The library never reads process-wide environment
variables, so tests override behaviour through parameters rather than by
mutating global state.

### 20.7 Discovery Inside an Object

`list-dirs` lists the immediate entries of each named folder inside the object
and does not recurse, so a deeper level must be named explicitly. `file list`
returns only immediate regular file names plus `total`, sorts by `name:asc`
(default) or `name:desc`, and applies a non-negative `limit` after sorting; zero
means unlimited. Child folders are neither returned nor included in `total`.
`exists` reports a boolean per named path and accepts files and folders alike.
`size` reports a byte count, and `read` returns content.

There is no recursive walk and no search-by-name command in the `file` group.
Recursive discovery with object-boundary detection belongs to `list` and
`search` in the object store, which scan the whole store rather than one
object. Content matching across one or more objects is the top-level
`search-content`, which opens only the `.md` payload files of the named objects
and reuses the `read-context` line matcher; the `file` group still searches one
file of one object.

### 20.8 Testing

- `pkg/filetool` unit tests cover all sixteen capabilities, including
  truncation, whitelist overrides, encoding fallback, line-ending preservation,
  the `end_num` sentinel rules, and single-file removal that refuses a folder.
- `pkg/objectfs` unit tests cover path normalization, root listing, metadata
  marker rejection, statistics integration, and removal that refuses the object
  root and the payload boundary Markdown.
- `pkg/cli` tests exercise every subcommand through the command layer with an
  explicit configuration, including a table-driven test proving that all
  sixteen subcommands reject a missing `--object`.
- `tests/bdd/features/file-tool.feature` runs the real binary against an
  isolated store. Objects are created through `create` and their content is
  verified through `get`, so the scenarios exercise the public surface end to
  end rather than the library alone.

### 20.9 Streaming and Lock-Scoped Writes

The `file` group must not buffer a whole object file to serve a bounded
request, and every write must hold the object's meta lock across the complete
read-modify-write. Both properties are part of the contract, not an
optimization detail.

**Streaming reads.** `ObjectFS.Open` forwards the adapter's stream when it is
seekable, so `filetool` reads only the bytes it needs. The local adapter
returns an `*os.File`, which is seekable, so `read`, `read-lines`,
`read-around`, `read-context`, and `size` stay bounded regardless of file
size. Only a non-seekable remote adapter falls back to buffering, and that
fallback is the adapter's responsibility to bound.

**Streaming writes.** `FS` exposes `WriteFileFrom`, `AppendFrom`,
`WriteAt`, and `EditFile` so content can flow from an `io.Reader` and bounded
edits can publish byte ranges. A whole-file write carries explicit overwrite
intent: missing destinations are created, existing destinations are refused by
default, and `--force` permits replacement. The decision and publication happen
under the same object custody. Append, non-zero `--seek`, and `--insert` remain
explicit edits and assemble replacements without loading the existing file.

**Lock-scoped edits.** `Manager.AppendActualFile`, `WriteActualFileAt`, and
`EditActualFile` acquire exclusive object custody once and retain it while the
current file is inspected, the edit range is resolved, the replacement is
published, and the timestamp is updated. `overwrite-lines` and `insert` scan
line boundaries incrementally, retain only the changed window and three
context lines for the unified diff, and stream the untouched prefix and suffix.
For a small edit, memory is therefore independent of the complete file size.
A diff that itself contains a very large changed range still necessarily uses
memory and output proportional to that changed range, not to unrelated file
content.

The lock is the object's meta lock file at
`meta/<h[0:2]>/<h[2:4]>/<h[4:6]>/<h>/lock`, where `h` is the lowercase SHA256
of the object ID. It is acquired with `LOCK_NB`, and flock is per open file
description, so the lock is **not re-entrant**: a write path must acquire
custody once and must not call another custody-acquiring method while holding
it. A competing writer therefore fails with `ErrObjectLocked` instead of
silently discarding an update. This is the same advisory lock used by `put`,
`tag`, `move`, and the lifecycle commands.

**Direct folder discovery.** `ObjectFS.Stat`, `ReadDir`, and `MkdirAll`
use adapter `StatFile` and `ListFiles` operations. The local adapter answers
these from filesystem metadata and directory entries, so checking or creating
a folder does not stream the object's payload archive. Reserved temporary
replacement paths remain hidden from discovery.

### 20.10 File and Folder Removal

`file delete <path> --object <id> [-r|--recursive]` removes one file or
folder from an object's actual data. Empty folders need no extra flag. A
non-empty folder is refused without mutation unless recursive intent is
explicit.

The removal is a write, so it takes the object's meta lock for the whole
operation, updates `UpdatedAt`, and records one write statistic. A competing
writer fails with `ErrObjectLocked` instead of interleaving its own change.

Four boundaries are enforced, and each one protects a state that would
otherwise be invalid:

- **The object root is refused.** `file delete "" --object <id>` and
  `file delete . --object <id>` fail, so a file command never removes the
  object itself. Removing a whole object is the job of `delete <id>`.
- **The mandatory `<object>.md` at the object root is refused.** Its presence
  marks the folder as an object boundary, so removing it would leave a metadata
  record whose payload is no longer a valid object. A nested file with the same
  name is ordinary actual data and may be removed.
- **Folder recursion is explicit.** An empty folder is removed normally. A
  non-empty folder requires `-r` or `--recursive`; refusal preserves every
  descendant. `mkdirs` folders contain an `AGENTS.md` marker and are therefore
  non-empty until recursion is requested or the marker is removed.
- **A missing path returns `ErrObjectNotFound`**, matching `read` and `size`, so
  a caller can distinguish an absent file from a failed removal.

Parent folders that become empty are removed up to, but never including, the
object folder. A folder that still holds another file is retained. The reserved
`.topsailai-data-write-*` namespace stays rejected by the existing filename
validation, so a caller cannot remove a temporary file that a concurrent write
may be publishing.

### 20.11 Single-File Relocation

`file mv <source> <destination> --object <id> [--force]` moves or renames one
regular payload file within the same object. It is a write: the manager holds
one exclusive object lock while the adapter validates both paths, creates
missing destination parents, performs the rename, removes empty source parents,
updates `UpdatedAt`, and records one write statistic. A server target sends one
`POST /api/v1/objects/{id}/files/move` request and executes the same manager
operation; it never emulates a move with separate client-side reads and writes.

The operation is deliberately file-only. The source and destination must differ,
folders and non-regular files are refused, and the object root and mandatory
root `<object>.md` cannot be moved or replaced. Parent traversal and the
`.topsailai-data-write-*` namespace remain invalid. An existing regular-file
destination is refused unless `--force` is explicit; refusal leaves both files
unchanged. Local relocation uses `rename`, so a successful publication is atomic
within the object's filesystem. Recursive folder movement and cross-object moves
are separate operations and are not inferred from this command.

### 20.12 Binary Content Refusal

The `file` command group is a text tool. An edit that would rewrite binary
content as text is refused with `ErrBinaryContent` instead of silently corrupting
the file. `put` replaces a whole payload and `get` reads one, so they are the
commands that carry binary data.

Two conditions are refused, and both are checked before any byte reaches the
destination:

- **A binary target.** `write`, `append`, `overwrite-lines`, and `insert` inspect
  the addressed file, and a NUL byte or a sequence that is not valid UTF-8 refuses
  the command. A refused command leaves the existing bytes unchanged, and its
  destination is not created.
- **Binary replacement content.** The new content is inspected before it is
  written: an explicit `--content` value is checked directly, while `--from` and
  standard input are scanned while they are buffered. A source that cannot seek
  is buffered into a temporary file so the scan can precede the write; the
  temporary file is removed when the command ends.

Recognition is by content rather than by name, so a `.txt` holding binary bytes
is refused and a `.png` holding plain text stays editable. The predicate is the
same one the stdout guard uses: a NUL byte or a sequence that is not valid UTF-8
refuses the command. Non-UTF-8 text such as Latin-1 or GBK is therefore refused
as well; a charset heuristic would have to be introduced to accept it, and
chardet confidence does not separate it from NUL-free binary data. A rune cut by
a chunk boundary is carried to the next chunk so a text stream is not misreported
as binary. This narrowing applies to the edit commands only: `file read` keeps
its chardet-based decoding, so a Latin-1 file can be read but not edited.

The check lives in `pkg/filetool`, the shared file layer, so the local store and
the remote server enforce it identically and no HTTP API changes. The
`objectfs` implementation records one read of the addressed file as a result of
the inspection.

Reading a binary file is unchanged: `file read` still decodes text and marks
invalid bytes, and `file size` and `file exists` still report facts about the
file.

## 21. HTTP Server and Multi-Space Isolation

The CLI can run as an HTTP server (`serve`) that exposes the object store over
REST, and remote clients (`push`, `pull`, `sync`, and the HTTP backend) talk to
that server. This section defines the server's admission model and its
multi-space isolation model.

### 21.1 Fail-Closed Admission

Admission is controlled by a single shared token supplied with
`TOPSAILAI_DATA_SERVER_TOKEN` (or the `serve --token` flag). The model is
fail-closed:

- When no token is configured, the server rejects **every** data request with
  `401 Unauthorized`. There is no anonymous mode.
- When a token is configured, a request must present it (via the
  `Authorization: Bearer <token>` header) or it is rejected with
  `401 Unauthorized`.
- The health endpoint (`GET /health`) is always public and never requires a
  token, so liveness probes work regardless of admission configuration.

The token is a **global admission gate only**. It decides whether a request is
allowed to reach the server at all. It carries no per-space identity, no
roles, and no permission semantics.

### 21.2 Multi-Space Isolation via x-external-user-id

Space selection is controlled by a separate, mandatory request header
`X-External-User-Id`:

- The header is **required** on every data request. A request without it, or
  with an invalid value, is rejected with `400 Bad Request` before any store is
  touched.
- A valid space id matches `[a-z0-9._-]{1,128}`, contains no `..`, and has no
  path separators.
- The health endpoint is exempt from this header.

Each space is an **independent data root** under the server's configured root:

```text
{ROOT}/spaces/{user-id}/
```

The server reuses the existing local adapter, manager, and backend for every
space; it only constructs them pointed at a different root directory. Space
isolation is therefore pure directory isolation: a request's manager is bound
to exactly one space root, and there is no code path that can reach another
space's directory. The server caches one manager/backend per space root so a
space is not rebuilt on every request.

### 21.3 Admission and Space Are Unrelated

The admission token and the space selector are completely independent:

- The token decides **whether** a request is admitted (global gate).
- The `X-External-User-Id` header decides **which space** the admitted request
  operates on.

A valid token does not imply any particular space, and a valid space id does
not grant admission. Both must be satisfied for a data request to succeed.

### 21.4 No Tenant Management, No Permission Logic

This design deliberately adds **no tenant management and no permission
logic**. There is no user registry, no role model, no per-space ACL, and no
authorization decision beyond the global admission gate. The
`AuthorizationProvider` seam exists as a future extension point only; it is not
wired into the request path and performs no checks by default.

### 21.5 Server Environment Variables

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `TOPSAILAI_DATA_SERVER_ADDR` | no | `:8080` | Listen address for `serve`. |
| `TOPSAILAI_DATA_SERVER_TOKEN` | no | unset | Shared admission token. Unset means fail-closed: all data requests are rejected. |
| `TOPSAILAI_DATA_HTTP_TIMEOUT` | no | `5m` | Maximum duration of one client HTTP request. |
| `TOPSAILAI_DATA_SERVER_READ_TIMEOUT` | no | `5m` | Maximum duration for reading one server request. |
| `TOPSAILAI_DATA_SERVER_WRITE_TIMEOUT` | no | `5m` | Maximum duration for writing one server response. |
| `TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES` | no | built-in | Maximum request body size. |
| `TOPSAILAI_DATA_SERVER_URL` | no | unset | Remote server URL for `push`/`pull`/`sync` and the HTTP backend. It only configures the server; `-t/--target server` selects it. |
| `TOPSAILAI_DATA_SERVER_USER_ID` | no | unset | Space id sent as `X-External-User-Id` by remote clients. Required when talking to a multi-space server. |

A remote client must set `TOPSAILAI_DATA_SERVER_USER_ID` when connecting to a
multi-space server; without it the server rejects data requests with
`400 Bad Request`.

### 21.6 Target Selection: Configured Is Not Enabled

The `TOPSAILAI_DATA_SERVER_*` variables describe a server; they do not select
it. Every command defaults to the local store, and `-t/--target server` is what
routes it through the HTTP backend. `-t/--target local` is the default and
explicitly pins a command to the local store even when the server environment is
fully configured.

`parseTarget` in `cmd/topsailai-data/main.go` extracts the flag before dispatch
and removes it from the argument list, so no subcommand parser needs to know
about it. Both `-t server` and `-t=server` forms are accepted, and the flag may
appear before or after the subcommand. An unknown value, or a missing value, is
rejected.

Because the flag is removed before dispatch, `pkg/cli` cannot discover it from
the argument list. `printUsage` therefore documents it explicitly as a global
option, together with the environment-variable precedence order, so a user who
reads only the help output can still find both. `printCommandUsage` repeats the
same global block in every command help, because a reader who runs
`topsailai-data list -h` must not have to go back to the top-level help to learn
that the flag exists; the `file` group repeats it in both its group usage and
each subcommand help. The server group instead states that the flag has no
effect, so the help never advertises a flag that cannot change the command.
`TestHelpDocumentsTargetFlag`, `TestHelpDocumentsEnvPrecedence`,
`TestCommandHelpDocumentsTargetFlag`, and
`TestFileSubcommandHelpDocumentsTargetFlag` in `pkg/cli/commands_test.go` guard
that documentation against removal.

Selecting `server` without `TOPSAILAI_DATA_SERVER_URL` is an error rather than a
silent fallback to local, because a command that believes it writes to the
server must never write locally.

A command whose behaviour cannot be expressed in one usage line carries
`Command.Details`, a list of paragraphs printed between the usage line and the
global options. `push`, `pull`, and `sync` use it to state three facts a caller
must know before running them, because each one is silent or surprising:

- **Transfer scope.** The complete payload archive, description, tags, and
  classify path move. Usage statistics and `CreatedAt` remain local to each
  store; a newly created destination therefore has a fresh time prefix while
  retaining the source classify directories.
- **Conflict behaviour, which differs per command.** `push` fails when the
  remote copy is newer. `pull` does not fail in the mirror case; it prints
  `object <id> is up to date locally` and exits `0`, so a script that checks
  only the exit code cannot distinguish a real pull from a skipped one. `sync`
  always lets the newer side win.
- **What `--force` overrides.** For `push` and `pull` it overrides timestamp
  refusal or a no-op. For all three commands it also confirms a reviewed
  replacement that crosses the bulk-deletion threshold. For `sync` on exactly
  equal timestamps it selects a local-to-remote push.

`TestServerCommandHelpDocumentsTransferScope` guards those statements. Each
assertion mirrors an observed behaviour, so an implementation change that
contradicts the help fails the test instead of misleading a reader.

`serve`, `push`, `pull`, and `sync` remain local-only: they expose or transfer
the local store and reach the peer through `TOPSAILAI_DATA_SERVER_URL`
themselves, so the target flag does not change them.

### 21.6.1 Cloud-Only Mode

Cloud-only mode disables the local store, so the server is the only store and
`-t/--target` needs no value. It is off by default and is turned on by
`TOPSAILAI_DATA_CLOUD_ONLY` (environment or dotenv file) or by the global
`--cloud-only` flag for one invocation. `--cloud-only=false` turns it off for
one invocation even when the variable is set, so the flag wins over the
environment in both directions.

`config.LoadWithOverrides` applies the flag after the environment and dotenv
sources, and `Config.Validate` skips the root requirement when the mode is on:
no local store is opened, so `TOPSAILAI_DATA_ROOT` is neither required nor
resolved and an unset `HOME` cannot stop the command.

`parseGlobalFlags` in `cmd/topsailai-data/main.go` extracts both `-t/--target`
and `--cloud-only` before dispatch. When the mode is on, `run` branches to
`runCloudOnly`, which never calls `newManager` and never calls `gitstore.Ensure`,
so no store directory, adapter, or audit repository is created. Commands that
touch only local files (`encrypt`, `decrypt` without `--object`) and help
requests are dispatched with a nil backend; every other command builds the
remote backend from `TOPSAILAI_DATA_SERVER_URL`, `TOPSAILAI_DATA_SERVER_TOKEN`,
and `TOPSAILAI_DATA_SERVER_USER_ID`.

An explicit `-t local` is refused with a message naming the mode, never
redirected to the server, because a command that believes it writes locally must
not write to the cloud. A missing `TOPSAILAI_DATA_SERVER_URL` fails closed for
the same reason `-t server` does. `serve`, `push`, `pull`, and `sync` need the
local store and are refused with a message naming the command.

The mode adds no seam and changes no server behaviour. It also interacts with
the local Git audit (S-05) by absence: a cloud-only client has no local store to
audit, so `TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT` has nothing to act on and the
server keeps auditing its own spaces.

### 21.7 Transfer Semantics of push, pull, and sync

`push`, `pull`, and `sync` move one object between the local store and the peer
named by `TOPSAILAI_DATA_SERVER_URL`. They are deliberately narrow, and the
narrowness is part of the contract because every gap is silent.

**Transfer scope.** `pushObject` and `pullObject` read the whole payload archive
with `ReadActualArchive` and write it with `CreateObject` or `UpdateActualData`,
so every file and subdirectory travels. A copy that does not exist on the
destination side is created with `CreateObjectOptions.Classify` derived from the
source `Path` by `manager.ClassifyFromPath`, which strips the three-segment time
prefix and the trailing object name. The destination therefore keeps the same
classify directories as the source. A copy that already exists on the
destination side is updated in place, so its path is kept as well.

**Timestamp ownership.** `MetadataAdapter.Update` no longer stamps `UpdatedAt`;
the caller owns the value. Every manager call site already sets it before
calling `m.meta.Update`, and the transfer commands publish the **source**
timestamp on the destination. Both sides therefore compare equal after a
transfer, which is what makes a repeated command a genuine no-op instead of a
reversal.

**Conflict behaviour is symmetric.** `runPush` returns an error when the remote
copy is newer, and `runPull` returns an error when the local copy is newer, so
neither direction can silently discard the newer side. Both messages name
`--force` as the override. `runSync` never refuses; the newer `UpdatedAt` wins,
and `--force` applies only to the exactly-equal case, where it pushes local to
remote.

**Equal timestamps.** `push` and `pull` skip the transfer and exit zero, printing
`object <id> is up to date on remote server` and `object <id> is up to date
locally` respectively; `--force` turns each of those no-ops into a transfer.
`sync` does not trust the timestamp alone, because a content change can leave
`UpdatedAt` unchanged: when both timestamps are exactly equal it compares the
description, the tag set, and a canonical digest of the payload archive (sorted
entry names with per-file SHA-256, ignoring tar header metadata and the
adapter's reserved metadata markers). A difference pushes the local copy to the
server; only when the content also matches does it print `object <id> is already
synchronized` and change nothing. `--force` pushes in that case too. The
comparison reads the archive without read tracking, so it does not change
`read_count`.

**Idempotence.** Because the destination receives the source `UpdatedAt`, an
immediate second `push`, `pull`, or `sync` on an unchanged object reports the
no-op line and exits zero. Repeated `sync` no longer oscillates: the first call
transfers, every later call reports `already synchronized`.

**Fields that stay behind.** Usage statistics are not transferred, so `stat`
reports different `read_count` and `write_count` on the two sides for the same
object. `CreatedAt` is not preserved either: the destination object is created at
transfer time, so its `CreatedAt` is the transfer time. That is the same reason
the time prefix changes, because the prefix is derived from `CreatedAt`. The
classify directories are preserved separately, so the destination path keeps its
classify segments even though the time prefix differs.

**Destructive replacement guard.** Before every existing-destination write, the
client compares regular-file manifests and reports additions, SHA-256-inferred
renames, modifications, deletions, file counts, and byte totals. Deleting at
least 10 files and at least 25 percent of the destination is refused unless
`--force` carries explicit authorization through the HTTP boundary. The
adapter repeats the count-based check immediately before atomic publication.
When automatic Git auditing is enabled, the destination Git scope must be
clean: a local shared repository checks only the object's payload and hashed
metadata path, while a server space checks its dedicated repository. A dry run prints the report without requiring cleanliness
or writing. This guard runs after `sync` chooses the newer side, so timestamp
freshness alone can never authorize a large shrink.

**Scope and atomicity.** Every transfer command accepts exactly one object id;
there is no bulk mode and no `--all` flag, so a caller that needs many objects
must loop over `list --format json` and check each exit code. An existing
destination is replaced by **one** transfer request that carries the payload
archive, the description, and the whole tag set under one exclusive object
custody and one version precondition, so two concurrent transfers can never
publish one writer's payload beside another writer's description or tags. The
tag set is replaced as a single operation rather than by removing and adding
tags one at a time, so a failure cannot leave a partial tag set.

The payload archive write is atomic: the server extracts the archive into a
reserved staging directory beside the object directory and publishes it by
rename only after the whole stream, including the tar trailer, has arrived and
the mandatory Markdown is verified, so a client timeout or a truncated upload
leaves the previous payload intact and a retry is safe.

The version precondition is the destination `UpdatedAt` the caller observed. A
stored timestamp that differs refuses the transfer with `409 version_conflict`
instead of overwriting a version the caller has not seen. The client repeats the
whole decision with bounded exponential backoff (five attempts, 20 ms base) on
`version_conflict` and `object_locked`, re-reading both sides before each
attempt, so two concurrent syncs converge instead of one failing. A refusal that
is neither of those is final and is reported at once.

The three writes are still not one transaction: a crash between them leaves the
new payload beside the previous description. What the single custody and the
precondition guarantee is that no cooperating writer can interleave, and that a
transfer decided against a stale version is refused rather than applied. A
whole-archive read holds shared object custody for the lifetime of the stream,
so a publish that swaps the payload directory is never observed half-applied.

**One-sided objects.** `runSync` treats a missing object on either side as a
copy instruction: missing locally pulls, missing remotely pushes. `runPush` and
`runPull` do not; each requires the object to exist on the side it reads from.

**Lifecycle visibility.** All three read the peer with `includeDeleted` off, so
a `deleted` or `ceased` object is invisible. The resulting errors name a
different cause than the real one: a deleted local object makes `push` report
`object not found` and makes `pull` report `destination ... is not empty`, while
a deleted remote object makes `push` report `HTTP 409 Conflict` and makes `pull`
report `object not found`. The `409` and the "not empty" message mean "a record
exists but is not visible to this command". Recovery or purge on that side is
the remedy. A `ceased` record does not block a push, because creation purges a
ceased record of the same name.

**`--dry-run` suppresses the write, not the decision.** A dry run that reaches a
refusal reports the same error and exits non-zero, so it cannot preview a push
the real command would reject. A dry run that reaches a no-op prints the no-op
message and exits zero.

`TestServerCommandHelpDocumentsTransferScope` guards the help statements that
describe these behaviours. The behaviours themselves are covered by
`pkg/cli/sync_test.go`, which drives the real command functions against an
`httptest` server backed by a real manager, so the HTTP transport, the archive
round trip, and the timestamp comparison are all exercised. `sync.go` reports
100% statement coverage. `TestPushKeepsTheClassifyPath`,
`TestPushTransfersTheWholePayload`, and `TestSyncIsIdempotent` pin the three
properties described above.

## 22. Encrypted Payload Files

Encryption applies to one standalone payload file, not to the object model. An
object keeps its normal Markdown marker, metadata, tags, and lifecycle; the
encrypted bytes live in a separate file inside the object, conventionally with
the `.enc` extension. The same commands also work on local paths. The
implementation lives in `pkg/encfile` (container format and streaming) and
`pkg/cli/encrypt_commands.go` (command layer).

### 22.1 Container Format

The container is a standalone binary file: a fixed header followed by
independently authenticated chunks. The header carries the format version,
cipher identifier, Argon2id parameters, salt, nonce length, and chunk size, so a
reader can detect and decrypt the file from its first bytes alone.

| Field | Size | Meaning |
|-------|------|---------|
| magic | 4 | `TSE1` |
| version | 1 | Format version, currently 1 |
| cipher | 1 | 1 = XChaCha20-Poly1305, 2 = AES-256-GCM |
| kdf | 1 | 1 = Argon2id |
| chunk size | 4 | Plaintext bytes per chunk, little-endian |
| salt length | 1 | Always 16 |
| salt | 16 | Random per file |
| memory | 4 | Argon2id memory in KiB, little-endian |
| time | 4 | Argon2id iterations, little-endian |
| parallelism | 1 | Argon2id lanes |
| key length | 1 | Always 32 |
| nonce length | 1 | 24 for XChaCha20-Poly1305, 12 for AES-256-GCM |
| base nonce | nonce length | Random per file |

Each chunk record is one flags byte (bit 0 = final chunk), a four-byte
little-endian sealed length, then the sealed bytes (ciphertext plus the 16-byte
tag). The per-chunk nonce is the base nonce with its last eight bytes replaced
by the little-endian chunk index. The additional authenticated data binds the
exact header bytes, the chunk index, the final flag, and the chunk plaintext
length, so chunks cannot be reordered, duplicated, truncated, or transplanted
between files.

Defaults: XChaCha20-Poly1305, 64 KiB chunks, Argon2id 64 MiB / 3 iterations /
parallelism 4. Chunk size is bounded to 4 KiB–8 MiB.

### 22.2 Decryption Caps

A header is validated before any key derivation or chunk allocation. Argon2id
parameters are capped at 256 MiB memory, 6 iterations, and parallelism 8, and
memory must be at least 8 × parallelism. A header above any cap is rejected with
`ErrKDFParamsExceeded`. A process-wide semaphore bounds concurrent derivations
to two slots, so concurrent commands cannot multiply KDF memory without bound.

### 22.3 Key Material

The passphrase comes from an interactive terminal prompt (read without echo) or
from an owner-only (`0600`) key file. The prompt prefers the controlling terminal
instead of standard input, so `--from -` can carry plaintext without colliding
with passphrase input. With no terminal, the command requires `--key-file`. The
passphrase is never accepted in a command argument or an environment variable
and is never logged. A key file must be a regular
file with no group or world permission bits on POSIX systems; one trailing
newline is stripped. Derived keys and passphrase buffers are cleared on a
best-effort basis after use.

### 22.4 Failure Reporting

A wrong passphrase and any modified header or ciphertext return the same
`ErrDecryptFailed` error, so the failure is not an oracle. Malformed structure
returns `ErrInvalidEncryptedFile`; an unknown format, cipher, or KDF returns
`ErrUnsupportedEncryption`. Local output is written through a temporary file and
published by rename, so a failed decryption leaves an existing destination
untouched. Standard output is also staged in a private temporary file until the
entire container is verified, so a malformed suffix cannot publish an earlier
plaintext chunk.

### 22.5 Command and Store Behaviour

Local-path-only `encrypt` and `decrypt` commands bypass configuration and store
initialization. Object-backed operation uses the configured backend. Existing
local and object encryption targets are refused unless `--force` is supplied.
A stdin source, whether selected by `--from -` or by omitting every source, is
accepted only when at least one byte is available; use `--text ""` to request
empty plaintext explicitly. Existing stores use a shared namespace gate for
validation and object-lock opening, while fresh-store creation and namespace
repair retain the exclusive gate. Concurrent readers and pipeline stages
therefore do not fail merely because another reader is active.

### 22.6 Compatibility

Existing plaintext objects and files are unchanged and remain fully readable.
The format version lives in the container header, so a future format change can
be detected without touching object metadata. An older build that does not know
the container treats a `.enc` file as ordinary binary payload data.

## 23. Multi-file content read

`cat-content <id> [file...]` is the read counterpart of `search-content`: one
invocation prints the Markdown payload files of one object. The implementation
lives in `pkg/cli/cat_content.go`, with the bounded window reader
`filetool.ReadTextWindow` and a non-counting payload read seam.

**File selection.** Without file arguments the payload file list is taken from
the actual-data adapter and filtered to names ending with `.md`, at any depth,
including the object's mandatory `<id>.md`. Named files are cleaned, de-duplicated
and used as given, so a caller can print one file without listing the payload.
Paths are sorted so two runs over the same object print the same order.

**Output shape.** Text output (the default) prints one marker line
`--- file: <path> ---` per file followed by its content. A binary file prints
`(skipped: binary content)` instead of its bytes, and a file beyond the budget
prints `(omitted: output limit reached)`. `--format yaml|json` returns a list of
`{file, content, truncated, omitted, binary}` entries.

**Bounded output.** The budget applies to the whole invocation. It is resolved
once: an explicit `--max-bytes` wins, otherwise the configured file read limit
applies, otherwise the built-in default. The budget is spent in file order; a
file that does not fit is cut on a complete UTF-8 rune and ends with the
truncation suffix, and the remaining files are marked omitted. `-1` disables the
limit. A binary test runs on the raw window before decoding, so a binary payload
is never printed as text.

**No read statistic.** The command is an inspection, so it uses the quiet read
seam: `backend.ListActualFilesQuiet` and `backend.ReadActualFileQuiet`, which the
local and HTTP backends implement (`Manager.ListActualFilesQuiet`,
`Manager.ReadActualFileQuiet`). The backend falls back to the counting call when
it does not implement the optional `QuietBackend` interface. The HTTP backend
sends `?quiet=1`, and the server answers those two endpoints without recording a
read, so a remote inspection leaves the remote read counter untouched as well.
The ordinary `show` and `get` paths keep their counting behaviour.

**Errors.** A missing object id, an unknown object, a named file that does not
exist, and a malformed `--format` are refused with a clear error and a non-zero
exit.
