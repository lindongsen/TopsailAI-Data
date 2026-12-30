---
name: topsailai-data
author: DawsonLin
description: |
  Skill for operating the topsailai-data CLI, a local-first object store that
  separates metadata from actual data through pluggable adapters.

  Trigger this skill whenever the user wants to manage structured data objects
  stored by topsailai-data: create, read, update, delete, search, move, tag, or
  garbage-collect objects. Also use it when the user asks to test, inspect, or
  troubleshoot the topsailai-data CLI or its stored data.

  When the user refers to historical records, past notes, or uses phrases like
  "remember that...", "I recall...", or "there was something about X", ALWAYS
  search the topsailai-data store through the CLI first. Do not answer from
  conversation memory alone or fabricate object IDs, paths, or contents.

  Typical intents that should route here:
  - "create a note/document/object in topsailai-data"
  - "list/search/show my objects" or "find objects tagged with X"
  - "add/remove a tag from object X"
  - "move object X to classify path Y"
  - "delete object X" or "clean up topsailai-data"
  - "run gc" or "recover object X"
  - "test topsailai-data" or "smoke test the CLI"
  - "remember that note about X" or "find my previous note on Y"
  - Personal lessons learned

  Common scenarios include local knowledge bases, project document storage,
  tagged data archiving, soft-delete and gc workflows, automated test data
  management, and future db/s3 backend extensions.

  > You Must use the CLI to manage data, DONOT USE shell command!

  When the user expresses praise or positive feedback (for example "不错",
  "很好", "good", or similar), automatically organize the relevant discussion
  or outcome into a topsailai-data note object. Do not wait for an explicit
  request; treat praise as a signal that the content is worth preserving.
---

# topsailai-data

## When to use

Use this skill when the user intends to manage data objects through the
`topsailai-data` CLI. The tool stores **metadata** (name, path, description, tags, status) and
**actual data** (files, archives) through independent adapters. The current
implementation focuses on the **local adapter**, which keeps everything on the
local filesystem under a configurable root directory.

### User intents that trigger this skill

| Intent | Example user phrases |
|--------|----------------------|
| Create objects | "create an object", "add a note", "store a document", "create X under classify Y" |
| Read/query objects | "list my objects", "show object X", "search for X", "find objects tagged Y" |
| Update objects/tags | "update object X", "update object X description", "add tag Y to X", "remove tag Y from X" |
| Move objects | "move object X to path Y", "reclassify object X" |
| Delete objects | "delete object X", "remove object X", "clean up topsailai-data" |
| Recover/gc | "recover object X", "run gc", "clean up creating/ceased objects" |
| Test/inspect | "test topsailai-data", "smoke test the CLI", "check my data" |

### Common usage scenarios

- **Local knowledge base**: create notes under classify paths such as
  `work/2026` or `personal/ideas`, tag them, and search later.
- **Project document storage**: store project artifacts, READMEs, or design
  documents as objects and retrieve them by name or tag.
- **Tagged data archiving**: attach tags to objects and filter lists and
  searches by tag.
- **Soft-delete and gc workflows**: delete objects safely (metadata transitions
  through `deleted` to `ceased`), then run `gc` to finalize cleanup after the
  retention window.
- **Automated test data management**: configure a temporary
  `TOPSAILAI_DATA_ROOT` in scripts or CI to create isolated test objects and
  clean them up with `gc`.
- **Future backend extensions**: the same CLI commands work once additional
  metadata or actual-data adapters (e.g. postgres, s3) are enabled through
  environment variables.

### Example: one object per project with multiple Markdown notes

For simple project-oriented note management, model each project as exactly one
object. Store all notes for that project as Markdown files inside the object's
actual data instead of creating one object per note.

Name every project object with its workspace and project names so IDs remain
clear and globally unique. The general rule is in
[Object naming convention](#object-naming-convention); for a `project` object
the shape is `project--{scope}--{topic}`, for example `project--acme--billing`.
Do not use only `billing` as its object ID.

Place all project objects under the same classify path, and use the mandatory
same-name Markdown file as the project index or home page:

```text
Object ID: project--acme--billing
Classify: projects

project--acme--billing/
├── project--acme--billing.md
├── overview.md
├── decisions.md
├── deployment.md
├── design/
│   ├── architecture.md
│   └── database.md
└── meetings/
    ├── 2026-07-20.md
    └── 2026-07-23.md
```

Create one object for each project. Each project object needs markdown
content and a description:

```
bin/topsailai-data create project--acme--reporting --classify projects --description "Reporting project notes" --from ./projects/acme/reporting/project.md
bin/topsailai-data create project--acme--gateway --classify projects --description "Gateway project notes" --from ./projects/acme/gateway/project.md
bin/topsailai-data create project--acme--billing --classify projects --description "Billing project notes" --from ./projects/acme/billing/project.md
```

Add or replace an individual project note with `put`. When the source already
exists as a file, always use `--from`:

```
bin/topsailai-data put project--acme--billing overview.md --from ./notes/overview.md
bin/topsailai-data put project--acme--billing design/architecture.md --from ./notes/architecture.md
bin/topsailai-data put project--acme--billing meetings/2026-07-23.md --from ./notes/2026-07-23.md
```

Inspect the project and read a specific note through the CLI:

```
bin/topsailai-data show project--acme--billing
bin/topsailai-data get project--acme--billing design/architecture.md
```

In this model:

- One project equals one object ID.
- Every project object ID follows `project--{scope}--{topic}`, where `scope` is
  the workspace name and `topic` is the project name.
- The classify path can remain simply `projects`; the workspace-scoped object
  ID distinguishes projects and prevents collisions between workspaces.
- The mandatory `<object>.md` file is the project's index or home page.
- Other Markdown files and subdirectories contain the project's notes.
- Tags describe the project as a whole, such as `active`, `paused`, or
  `archived`; they should not describe individual files.
- `search` locates project objects by object name, classify path, or object
  tags. It does not index each internal Markdown file as a separate object.
- Use `show` to inspect a project's file tree and `get` when the project ID and
  note path are known.

If the request is about general file-system operations outside the
`topsailai-data` root, or about editing the source code of topsailai-data
itself, use the appropriate development tools instead of this skill.

## Object naming convention

An object ID is expensive to change: the CLI has no `rename` command for an
object, so a new name means deleting, purging, and recreating the object. (A
file inside an object is different: `file mv` moves or renames one file.)

### Shape

```text
{kind}--{scope}--{topic}     preferred
{kind}--{topic}              when the object belongs to no project or host
```

- `kind` is a single lowercase word from the list below. It must not contain a
  hyphen, because `--` is the separator.
- `scope` is the project, workspace, or host the object belongs to.
- `topic` is a kebab-case description specific enough to be found by `search`.
- Separate components with exactly two hyphens (`--`). A single hyphen belongs
  inside a component, never between them.

This is a suggestion, not a validated rule. Prefer the three-part shape whenever
a scope exists: `scope` is what makes a name searchable by project.

### Kind vocabulary

Suggested kinds, not an enforced list. Add a new kind when nothing fits, and
prefer an existing kind over inventing a synonym.

| `kind` | Use for | Prefer over |
|--------|---------|-------------|
| `note` | Knowledge, analysis, findings, lessons, records | — |
| `project` | The entry object of one project | — |
| `runbook` | A repeatable procedure someone executes | `sop`, `playbook`, `operation` |
| `credential` | Credentials, keys, tokens, connection secrets | — |
| `config` | Configuration facts: paths, variables, topology | — |
| `habit` | A personal working habit or preference | — |
| `idea` | An idea, proposal, or thing worth trying later | — |
| `library` | Binary reference material: documents, videos, images | — |

`kind` answers *what the object is*, never *who uses it* or *where it runs*.
An environment or a role belongs in `scope`:

```text
note--build-host--deb-deploy-steps   correct: a note about a build host
dev--deb-deploy-steps                wrong: "dev" is not a kind of document
```

### Choosing a scope

- **Use the product or project name, not a machine name.** A host name stops
  meaning anything on another machine; a product name survives a move.
- **Use one spelling per entity.** Two spellings split an object's results in
  half, and `search` returns only one half.

A host name is a legitimate scope when the object is genuinely about that
machine. Prefer a role name over the literal host name:

```text
runbook--build-host--deb-rebuild     readable on any machine
runbook--<literal-host-name>--...    breaks when the host is renamed
```

### Examples

```text
note--acme--ci-webhook-route-change
note--acme--packaging-split
runbook--build-host--deb-rebuild-and-redeploy
credential--git-example-com
config--acme--environment-topology
project--acme--billing
habit--terminal-workflow
idea--offline-first-sync
```

An object that belongs to no project or host drops `scope`:

```text
note--hmac-request-signing-practice
runbook--query-token-usage
habit--commit-message-style
```

### The `library` kind: binary reference material

Use `library` (ID `library--{scope}--{topic}`) when the object holds a binary
reference file the user wants to keep and find again: a document (PDF, DOCX),
a video, an image, an audio recording, an archive. The object folder holds both
the original binary file and the reading of it:

```text
library--acme--product-handbook/
  library--acme--product-handbook.md   # mandatory marker: summary and index note
  handbook.pdf                          # the original binary payload
```

Rules for handling material of this kind:

- **Prefer the server store.** Create or put the object on the server target
  (`-t server create`, `-t server put`) whenever `TOPSAILAI_DATA_SERVER_URL` is
  reachable. Fall back to the local store (`-t local`) only when the server is
  unavailable, and run `sync <id>` afterwards so the object reaches the server
  when it comes back. A library object is expected to live on the server, not
  only on one machine.
- **Read the material, do not just store it.** On receipt, convert a document to
  text and interpret it, and look at an image or video frame with the available
  reading capability. Write the interpretation — what it is, its key points,
  the facts a later search would ask for — into the object as Markdown, next to
  the original file.
- **Large files: read the beginning and the end.** When the content is too large
  to read through, inspect the head and the tail, record that in the note, and
  say what part was not read. A recorded partial reading is honest; a fabricated
  full summary is not.
- **Update the index in the same step.** A library object that cannot be found
  is lost. Give it a searchable description and tags (subject, format, date,
  people or project involved) and add or update one line in the relevant index
  object so a later keyword search reaches it.
- **Keep the original bytes.** Do not transcode, recompress, or edit the binary
  file. `get <id> <file>` returns raw bytes; `file read` decodes text and is the
  wrong tool for binary content.
- **Archive the object folder without a wrapper directory.** When creating a
  library object from a tar archive with `--from <archive.tar>`, the mandatory
  `<object>.md` must sit at the archive root; an archive that nests the object
  folder (`<object>/<object>.md`) is rejected with `archive must contain
  <object>.md`. Pack from inside the object folder (`tar -cf archive.tar .`)
  and verify with `tar -tf archive.tar` before the `create`.

### What the validator does and does not enforce

`ValidateObjectName` in `pkg/adapters/local/path.go` rejects an empty name,
invalid UTF-8, path separators, NUL bytes, control characters, reserved names,
leading or trailing spaces, and the `.lock`/`.deleted`/`.ceased` suffixes. It
does **not** check the `{kind}--` shape.

This is therefore a caller-side rule, not a storage invariant. Do not add the
shape to the validator: objects created before this convention exists would
become invalid, and `show`, `get`, and `file` would fail on readable data.

### Existing objects are not renamed

The convention governs new objects only. Renaming an object requires `delete` twice,
`gc`, and a fresh `create`, which loses `CreatedAt`, resets the time prefix,
clears the usage counters, and requires re-uploading the payload. When an old
object is hard to find, add a tag or update its description instead. Files
inside an object are renamed with `file mv`; only the object ID has no rename.

### Verify before creating

`create` fails with `object already exists` when the ID is taken, and the local
adapter cannot hold two objects with the same name at different paths. Check
first:

```text
bin/topsailai-data show <candidate-id>
bin/topsailai-data search <topic> --include-deleted --format json
```

Use `show` as the primary check, because it resolves an object in any status.
Plain `search` hides `deleted` and `ceased` objects, and a `deleted` object
still blocks `create`, so a search without `--include-deleted` can report no
match for a name that is in fact taken.

## Object Markdown frontmatter

Every `{name}.md` document inside an object SHOULD include a YAML frontmatter
block. For the mandatory `<object>.md` file, the frontmatter SHOULD include a
`description` field because a description is required when creating an object.
The description may also be supplied with `--description`, but providing it in
frontmatter makes the object self-describing.

The frontmatter block SHOULD contain at least these two fields:

- `name`: the document name, usually matching the file name without the `.md`
  extension. This is the canonical identifier of the document within the object.
- `description`: a concise summary of the document's purpose and contents.

The meaning and style of these fields follow the same convention as the
`SKILL.md` frontmatter of this skill: `name` names the artifact, and
`description` explains what it is for and when to use it.

Example:

```yaml
---
name: architecture
description: |
  High-level architecture decisions for the billing project.
  Use this document to understand service boundaries and data flow.
---
```

The CLI uses `description` as the object description when creating an object
from `--from <file>` if no `--description` flag is provided. A well-formed
frontmatter therefore makes objects self-describing and improves `list`,
`search`, and `show` output.

## Build

From the project root:

```
make build
```

This compiles the CLI to `bin/topsailai-data`.

The build is **static by default**: the Makefile sets `CGO_ENABLED=0`, so the
binary links no shared library and runs on any Linux host or inside a minimal
container image without libc. Verify with `file bin/topsailai-data`, which
reports `statically linked`, or `ldd bin/topsailai-data`, which reports
`not a dynamic executable`. A future dependency that genuinely needs cgo can be
built with `make build CGO_ENABLED=1` without editing the Makefile.

Other useful targets:

```
make test
make vet
make clean
make install
```

## Run

The CLI is invoked through the `bin/topsailai-data` binary. Place or build the binary at `skills/topsailai-data/bin/topsailai-data` (or `bin/topsailai-data` from the project root) before using the skill.

The CLI requires a root directory. Set it through an environment variable or a
dotenv file:

```
export TOPSAILAI_DATA_ROOT=${HOME}/.topsailai/data
bin/topsailai-data <command> [args]
```

If `TOPSAILAI_DATA_ROOT` is not set, the CLI defaults to `${HOME}/.topsailai/data/`.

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
wins, so a file beside the binary applies even when the command runs from another
directory. A parent directory is never searched. The store root is resolved only
after the first two locations are applied, because either may declare
`TOPSAILAI_DATA_ROOT`; when no source declares it, the built-in default is used
as the third location. A missing location is skipped and a directory reached
twice is read once, so the store-root location contributes only for an existing
store. Both files are gitignored.

`docs/Environment_Variables.md` is the authoritative reference for every
variable, its default, and whether the current implementation consumes it.

Invoke without arguments to show usage and available commands:

```
bin/topsailai-data
```

## Mandatory input rule

When the source content already exists as a file on disk, you MUST pass it to the CLI through the `--from <path>` option. Do **not** use shell redirection, pipes, or heredocs to feed file content into `stdin`.

This rule applies to commands that accept `--from`, such as `create` and `put`.

Correct:

```
bin/topsailai-data create note --description "Note description" --from /path/to/note.md
bin/topsailai-data put note attachment.txt --from /path/to/attachment.txt
```

Incorrect:

```
cat /path/to/note.md | bin/topsailai-data create note
bin/topsailai-data create note < /path/to/note.md
```

Only use `stdin` when the data is generated in memory and has no corresponding file.

> **Warning: when using `stdin`, provide all parameters on the command line.**
>
> Commands that read content from `stdin` (for example `create <object> -`, `put <id> <file> --from -`, or `put-archive <id> -`) still require every positional argument and flag to be passed explicitly on the command line.
>
> Because `stdin` is occupied by the content stream, the CLI cannot interactively prompt for missing values such as the object name, classify path, or tags. If a required parameter is omitted, the command will block waiting for input and appear to hang.
>
> Correct (all parameters are present):
>
> ```
> echo "---
> description: Inline note
> ---
>
> inline content" | bin/topsailai-data create note --tag quickstart
> echo "attachment data" | bin/topsailai-data put note attachment.txt --from -
> tar -cf - ./files | bin/topsailai-data put-archive note -
> ```
>
> Incorrect (missing parameters cause the CLI to hang):
>
> ```
> echo "inline content" | bin/topsailai-data create
> echo "attachment data" | bin/topsailai-data put note --from -
> tar -cf - ./files | bin/topsailai-data put-archive
> ```

## Skill layout

```text
skills/topsailai-data/
  bin/topsailai-data      # the CLI binary consumed by this skill
  config/example.env      # example environment variables
```

The `bin/` directory holds the executable. Helper shell scripts are intentionally not provided; all operations go through `bin/topsailai-data`.

## Quick start

```
export TOPSAILAI_DATA_ROOT=./data
make build
echo "# Hello" | bin/topsailai-data create hello --description "A hello object" --tag quickstart
bin/topsailai-data list
bin/topsailai-data show hello
```

## Commands

Every command that reads or writes the store accepts `-t/--target local|server`
(default `local`). The flag selects which store the command operates on; the
`TOPSAILAI_DATA_SERVER_*` environment variables only describe the server. See
[Pointing the CLI at a remote server](#pointing-the-cli-at-a-remote-server).

`serve`, `push`, `pull`, and `sync` are the exception: they ignore
`-t/--target` and always operate on the local store, reaching the peer through
`TOPSAILAI_DATA_SERVER_URL` themselves.

| Command | Usage | Description |
|---------|-------|-------------|
| `create` | `create <object> [--classify dir1/dir2/...] [--description <text>] [--tag t1,t2] [--from <file\|archive\|->]` | Create a new object. **Markdown content is required** and must contain the mandatory `<object>.md` file; it can be supplied via `--from` or stdin. **A description is required** and may be provided with `--description` or extracted from the `description` field in the YAML frontmatter of `<object>.md`. If neither source provides a description, the command fails. `--from` accepts a plain file, a tar archive, or `-` for stdin; when omitted, content is read from stdin. If an object with the same name already exists in `ceased` status, the ceased object is purged and the new object is created; `active`, `creating`, and `deleted` objects cause `ErrObjectExists`. |
| `show` | `show <id>` | Display metadata, the `<object>.md` content, and the folder structure of an object. |
| `update` | `update <id> [--description <text>]` | Update an active object's metadata. Currently supports updating the description. Pass an empty value (`--description ""`) to clear the description. |
| `list` | `list [--tag t1,t2] [--include-deleted] [--offset n] [--limit n] [--format yaml\|json] [--sort time:desc\|time:asc] [--with-stat]` | List active objects, optionally filtered by tag, paginated, and sorted by the time prefix of the object path. Default format is YAML; use `json` for machine-readable output. Default sort is `time:desc` (newest first). `--with-stat` attaches usage counters without incrementing them. |
| `search` | `search <query> [--include-deleted] [--offset n] [--limit n] [--format yaml\|json] [--sort time:desc\|time:asc] [--with-stat]` | Search objects by name, tag, or classify path. Use `\|` in `<query>` for OR logic (e.g. `foo\|bar`). Spaces, tabs, and backslash escapes are not supported. Results are sorted by the time prefix of the object path; default is `time:desc` (newest first). `--with-stat` attaches usage counters without incrementing them. |
| `search-content` | `search-content <pattern> --object <id>[,<id>...] [--context n] [--case-sensitive] [--format yaml\|json]` | Search the text inside the Markdown payload files of one or more objects. `--object` is required, repeatable, and accepts comma-separated ids. Only files ending in `.md` at any depth are opened. `<pattern>` is a regular expression matched line by line, case-insensitive unless `--case-sensitive`. Output lists `{object, file, matches}` for files with at least one match, using the `read-context` line syntax (`{n}:line`, `{n}-line`). Output is bounded by `TOPSAILAI_DATA_SEARCH_CONTENT_MAX_BYTES` (default 65536); truncation keeps valid YAML/JSON and reports shown and total output and match counts. Searches do not increase `read_count`. An invalid pattern or unknown object id is an error; no match prints `[]`. Unindexed: every run scans the named objects' Markdown files. |
| `cat-content` | `cat-content <id> [file...] [--max-bytes n] [--format text\|yaml\|json]` | Print the text of the Markdown payload files of one object in a single call. Without file arguments every file ending in `.md` at any depth is printed, sorted by path, each preceded by `--- file: <path> ---`. Named files narrow the output to those files. The whole output is bounded by `--max-bytes` (default the configured file read limit, `-1` lifts it); a file that does not fit is cut on a complete character and the rest are reported as omitted. Binary files are skipped and reported, never printed. Read-only: it does not advance the object's read counter. |
| `tag` | `tag add <id> <tag>` or `tag remove <id> <tag>` | Add or remove an object-specific tag. |
| `move` | `move <id> <new-classify...>` | Move an active object to a different classify path. The ID and name stay the same. |
| `delete` | `delete <id>` | Soft-delete an active object. Marks the object as `deleted` but preserves actual data so it can be recovered. Finalization removes actual data and transitions the object to `ceased`. |
| `recover` | `recover <id> [--from <archive\|->]` | Restore a `deleted` object back to `active`. The object's actual data must still exist, or be re-supplied with `--from`. Returns an error for `creating`, `active`, or `ceased` objects. |
| `gc` | `gc [--dry-run] [--status creating\|deleted\|ceased]` | Clean up `creating` objects, finalize `deleted` objects to `ceased`, or remove `ceased` objects. Default `gc` honors `TOPSAILAI_DATA_CEASED_RETENTION_DAYS`. When `--status ceased` is explicitly provided, all ceased objects are removed immediately. |
| `get` | `get <id> <object-file> [--out <local-path\|->]` | Read a single actual-data file. The second argument is the file name **inside the object**, not a local destination. Text content goes to stdout, or with `--out` to a local file; binary content requires `--out` and is refused on stdout. `--out -` selects stdout. A local output is written through a temporary file and renamed into place, so a failure leaves an existing file untouched. The raw byte stream is preserved, so this works for binary files such as images, videos, and compiled executables. |
| `get-archive` | `get-archive <id> [--out <local-path\|->]` | Output the object's actual data as a tar archive to a local file. The archive is a tar stream and therefore binary, so `--out` is required and stdout is refused. |
| `put` | `put <id> <dest-file> [--from <file\|->] [--force]` | Create a single file in the object. An existing destination is refused and preserved unless `--force` is explicit. |
| `put-archive` | `put-archive <id> <archive\|->` | Replace object actual data from a tar archive. Use `-` to read the archive from stdin. |
| `encrypt` | `encrypt <output.enc> [--from <file\|->] [--text <text>] [--object <id>] [--cipher xchacha20-poly1305\|aes-256-gcm] [--key-file <path>] [--force]` | Encrypt one file or literal text into a standalone binary `.enc` file. Without `--object` the output is a local path and no store is initialized; with `--object` it is a file path inside that object and must end with `.enc`. Existing targets are refused unless `--force` is supplied. The object's Markdown, metadata, tags, and lifecycle are unchanged. The passphrase is read from the controlling terminal without echo or from an owner-only (`0600`) key file; it is never accepted in an argument or environment variable and never logged. Use `--from -` for sensitive text so it does not appear in process arguments; empty redirected stdin is refused, while `--text ""` explicitly encrypts empty content. |
| `decrypt` | `decrypt <input.enc> [--object <id>] [--out <local-path\|->] [--key-file <path>]` | Decrypt one `.enc` file, local or inside an object. Without `--out`, or with `--out -`, verified text plaintext goes to stdout; binary plaintext requires `--out`. Stdout receives nothing until the complete container is verified. A local output is written through a temporary file so a failure leaves an existing destination untouched. Local-path-only operation initializes no store. A wrong passphrase and modified ciphertext return the same error. |
| `file` | `file <subcommand> [arguments] --object <id>` | Read, inspect, and edit files inside one data object. Every subcommand requires `--object <id>`. See the file command group section. |
| `serve` | `serve [--addr host:port] [--token <token>] [--max-body <MB>]` | Start the HTTP server. Server-side operation; the deployment is local-only, so no host runs it. |
| `push` | `push <id> [--force] [--dry-run]` | Push a local object to the remote server configured by `TOPSAILAI_DATA_SERVER_URL`. Transfers the whole payload archive, the description, the tags, and the classify path. Fails when the remote copy is newer. A repeated push on an unchanged object reports `up to date on remote server` and exits zero. |
| `pull` | `pull <id> [--force] [--dry-run]` | Pull an object from the remote server into the local store. Creates it locally when missing, updates it in place when present. Transfers the whole payload archive, the description, the tags, and the classify path. Fails when the local copy is newer, mirroring `push`. |
| `sync` | `sync <id> [--force] [--dry-run]` | Two-way sync of one object with the remote server, choosing the direction by the newer `UpdatedAt` timestamp. The newer side always wins; `--force` applies only when both timestamps are equal. |
| `git` | `git <commit|log|status|diff|show|tree|cat> ...` | Commit and query the local store's existing Git audit repository. It never initializes a repository and does not operate on a server target. Structured queries accept `--format yaml|json` and `--json`. |

### Local Git history

The `git` group operates only on the local store's existing audit repository.
Enable `TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT` once to initialize a standalone
store, or place the store inside an existing repository. A query or explicit
commit never creates a repository by itself.

```text
bin/topsailai-data git commit -m "Record one ledger transition" --object ledger
bin/topsailai-data git commit -m "Record one file" --path object/ledger/ledger.md
bin/topsailai-data git log --limit 20 --json
bin/topsailai-data git status --json
bin/topsailai-data git diff HEAD~1 HEAD --json
bin/topsailai-data git show HEAD --json
bin/topsailai-data git tree HEAD object --json
bin/topsailai-data git cat HEAD object/2026/1227/notes/note.md
bin/topsailai-data git cat HEAD --object note
bin/topsailai-data git cat HEAD attachment.bin --object note --out ./attachment.bin
```

- `commit` requires `-m/--message`. Repeat `--path <store-relative-path>` to
  commit named paths, or repeat `--object <id>` (comma-separated IDs are also
  accepted) to commit each object's metadata and payload together. Without a
  selector it commits the whole store. It uses the automatic audit's private
  index, selected-path staged-change refusal, bulk-deletion guard, and
  compare-and-swap publication. Unselected pending changes remain uncommitted.
  A pure rename is detected as a rename rather than a deletion. A clean
  selection reports `nothing to commit` and exits successfully; when other store
  changes are still pending it names how many remain uncommitted. A selected
  path must exist in the working tree or in `HEAD`, so a typo is refused with
  the store-relative path.
- `log` returns hash, short hash, author, email, commit time, parents, subject,
  and body. `--path` restricts history to one store-relative path.
- `status` returns working-tree entries scoped to the store.
- `diff` with no revision compares `HEAD` to the working tree; one revision
  compares it to the working tree; two revisions compare them directly.
- `show` returns one commit plus its changed files. `tree` lists files recorded
  at a commit. `cat` returns exact bytes from a commit.
- `cat --object <id>` resolves the object's payload path from the metadata in
  that commit, so moves after that commit do not affect the historical read.
  It defaults to `<id>.md`; pass a second positional file path for another file.
- Structured commands default to YAML and accept `--format json` or `--json`.
  Binary `cat` output requires `--out`.

### Command examples

Every example below was executed against a real store. Output is shown as
printed, so you can compare your own run against it.

#### Create an object

When the content already exists as a file, pass it with `--from`:

```
bin/topsailai-data create demo --description "Lifecycle demo object" --tag alpha,beta --from ./demo.md
```

```
created object demo at 2026/1112/1706/demo
```

The printed path is the object's `Path` relative to `object/`. Add classify
directories with `--classify`:

```
bin/topsailai-data create note --classify work/2026 --description "Work notes for 2026" --tag work,important --from ./note.md
```

```
created object note at 2026/1112/1706/work/2026/note
```

Use stdin only when the content is generated in memory and has no file:

```
printf '# Inline\n\ninline content\n' | bin/topsailai-data create inline-note --description "Inline note"
```

A tar archive is also accepted, which lets you create an object with several
files at once:

```
bin/topsailai-data create bundle --description "Bundle archive" --from ./bundle.tar
```

#### Show one object

```
bin/topsailai-data show demo
```

```
ID:            demo
Name:          demo
Path:          2026/1112/1706/demo
Description:   Lifecycle demo object
Status:        active
SchemaVersion: 2
CreatedAt:     2026-11-12T17:06:15+08:00
UpdatedAt:     2026-11-12T17:06:15+08:00
Tags:          alpha, beta
DataRef:       2026/1112/1706/demo

Stat:
  ReadCount:     0
  LastReadAt:    never
  WriteCount:    1
  LastWrittenAt: 2026-11-12T17:06:15+08:00

--- Markdown ---
# Demo

body line

--- folder structure ---
demo/
└── demo.md
no additional files
```

`show` works for every status. For `deleted` and `ceased` objects the two
actual-data sections are replaced by a single line:

```
--- Actual data unavailable for deleted object ---
```

#### List objects

```
bin/topsailai-data list
```

```
- id: demo
  name: demo
  path: 2026/1112/1706/demo
  description: Lifecycle demo object
  status: active
  tags:
    - alpha
    - beta
  created_at: 2026-11-12T17:06:15.819311178+08:00
  updated_at: 2026-11-12T17:06:15.822979908+08:00
  schema_version: 2
  data_ref: 2026/1112/1706/demo
```

Filter by tag with `--tag`. Repeat the flag, or pass a comma-separated list, to
require several tags at once. Multiple tags are combined with AND, so an object
must carry every named tag:

```
bin/topsailai-data list --tag alpha
bin/topsailai-data list --tag alpha --tag beta
bin/topsailai-data list --tag alpha,beta
```

Requiring a tag the object does not carry yields an empty result:

```
bin/topsailai-data list --tag alpha,nomatch
```

```
[]
```

#### Search objects

```
bin/topsailai-data search demo
```

Search matches object names, tags, and classify paths. Use `|` for OR logic,
and quote the query so the shell does not treat `|` as a pipe:

```
bin/topsailai-data search 'alpha|nomatch'
```

No match prints `[]`. A query containing a space is rejected:

```
bin/topsailai-data search 'a b'
```

```
error: search: search query cannot contain spaces or tabs
```

#### Search query syntax

- `search` performs a case-insensitive substring match against object names, tags, and classify paths.
- Use `|` to separate multiple terms. An object matches if any term matches (OR logic). Example: `search 'foo|bar'` matches objects whose name, tags, or classify path contain `foo` or `bar`.
- Spaces, tabs, and backslash escapes are not supported in search queries. To match multi-word tags, search for one word at a time.

#### Search inside Markdown content

`search` never reads payload content. To match text inside the Markdown files of
one or more objects, use `search-content`:

```
bin/topsailai-data search-content quick --object one,two
bin/topsailai-data search-content 'alpha|beta' --object one --context 1 --format json
```

- Only payload files whose name ends with `.md`, at any depth, are opened.
- The pattern is a regular expression matched line by line, case-insensitive
  unless `--case-sensitive` is given.
- Every result entry names the object and the file, and keeps the
  `file read-context` line syntax: `{n}:line` for a match, `{n}-line` for a
  context line.
- An invalid pattern or an unknown object id is an error, not an empty result;
  a search that matches nothing prints `[]`.
- Each run scans the named objects' Markdown files; there is no index.
- The serialized output is capped by `TOPSAILAI_DATA_SEARCH_CONTENT_MAX_BYTES`
  (default `65536`). A truncated list ends with a summary carrying the shown and
  total output-line and matching-line counts, so the response remains useful and
  parseable without a `--limit` flag.
- The scan is discovery and does not increment any object's `read_count`, even
  for zero matches or a multi-object search. Other read commands keep their
  existing counting behavior.

#### Print the Markdown content of one object

`cat-content` is the read counterpart of `search-content`: one invocation prints
the Markdown files of one object.

```
bin/topsailai-data cat-content demo
bin/topsailai-data cat-content demo notes/a.md notes/b.md
bin/topsailai-data cat-content demo --max-bytes 4000 --format json
```

- Without file arguments every payload file whose name ends with `.md`, at any
  depth, is printed, sorted by path; naming files narrows the output to them.
- Each file starts with a marker line `--- file: <path> ---` so several files
  stay distinguishable.
- The output is bounded: the budget applies to the whole invocation, a file that
  does not fit is cut on a complete character and ends with the truncation
  suffix, and the remaining files are reported as omitted. Pass
  `--max-bytes -1` to print everything.
- A file whose bytes are binary prints `(skipped: binary content)` instead of
  its bytes.
- This is a read-only inspection: it does not change the object and does not
  advance its read counter. Use `get` to save one file byte for byte and
  `file read` to read one file of one object.

#### Sorting results

Both `list` and `search` accept a `--sort` option that orders results by the time prefix (`YYYY/MMDD/HHMM`) extracted from each object's path.

- `time:desc` — newest first (default when `--sort` is omitted).
- `time:asc` — oldest first.

Examples:

```
bin/topsailai-data list --sort time:desc
bin/topsailai-data search work --sort time:asc
```

#### Update the description

```
bin/topsailai-data update demo --description "Rewritten description"
```

```
updated object demo
```

Pass an empty value to clear the description. The field is then printed with
no value:

```
bin/topsailai-data update demo --description ""
```

```
updated object demo
```

#### Add and remove tags

```
bin/topsailai-data tag add demo gamma
```

```
added tag "gamma" to demo
```

```
bin/topsailai-data tag remove demo gamma
```

```
removed tag "gamma" from demo
```

Removing a tag the object does not carry fails instead of silently succeeding:

```
bin/topsailai-data tag remove demo nosuch
```

```
error: tag remove: tag not found: tag "nosuch" not found
```

#### Move an object

```
bin/topsailai-data move demo archive/2026
```

```
moved object demo
```

The ID, name, and tags are unchanged; only `Path` and `DataRef` gain the new
classify directories:

```
ID:            demo
Path:          2026/1112/1706/archive/2026/demo
Tags:          alpha, beta
DataRef:       2026/1112/1706/archive/2026/demo
```

#### Soft delete and recover

`delete` on an active object marks it `deleted` and keeps the payload, so the
operation is reversible:

```
bin/topsailai-data delete demo
```

```
deleted object demo
```

The object disappears from `list` but `show` still resolves it:

```
bin/topsailai-data list
```

```
[]
```

```
bin/topsailai-data show demo
```

```
Status:        deleted
DeletedAt:     2026-11-12T17:04:18+08:00
```

Use `--include-deleted` to see it in a collection query:

```
bin/topsailai-data list --include-deleted
```

`recover` restores it to `active` without needing `--from`, because the
payload was never removed:

```
bin/topsailai-data recover demo
```

```
recovered object demo
```

Recovering an object that is already active fails:

```
bin/topsailai-data recover demo
```

```
error: recover: object already exists: object demo is already active
```

If the payload is gone but you still have an archive, supply it:

```
bin/topsailai-data recover demo --from ./backup.tar
```

#### Finalize and purge

A second `delete` on a `deleted` object removes the payload and moves the
object to `ceased`:

```
bin/topsailai-data delete demo
```

```
deleted object demo
```

```
bin/topsailai-data show demo
```

```
Status:        ceased
DeletedAt:     2026-11-12T17:04:29+08:00
CeasedAt:      2026-11-12T17:04:29+08:00
```

A `ceased` object keeps its metadata and tags but has no payload, so actual
data commands fail:

```
bin/topsailai-data get demo demo.md
```

```
error: get: object not found: demo
```

`ceased` is terminal. Recovery is refused even when an archive is supplied:

```
bin/topsailai-data recover demo --from ./backup.tar
```

```
error: recover: object has ceased: object demo has ceased and cannot be restored
```

#### Garbage collect

Always preview first. `--dry-run` reports the plan without changing anything:

```
bin/topsailai-data gc --dry-run
```

```
dry-run: would run GC for ceased objects
```

When nothing matches, the message says so:

```
bin/topsailai-data gc --dry-run --status deleted
```

```
no deleted objects to gc
```

Default `gc` honors `TOPSAILAI_DATA_CEASED_RETENTION_DAYS`, so a freshly
ceased object survives:

```
bin/topsailai-data gc
```

```
gc completed for ceased objects
```

`--status ceased` ignores the retention window and purges immediately:

```
bin/topsailai-data gc --status ceased
```

```
gc completed for ceased objects
```

After the purge the object is gone entirely:

```
bin/topsailai-data show demo
```

```
error: show: metadata for "demo": object not found
```

`--status deleted` finalizes every deleted object in one pass, which is the
batch equivalent of deleting twice:

```
bin/topsailai-data gc --status deleted
```

```
finalized deleted object demo
```

`--status creating` cleans up objects whose creation was interrupted:

```
bin/topsailai-data gc --status creating
```

```
no creating objects to gc
```

#### Create over a ceased object

A `ceased` object does not block reuse of its name. Creation purges the old
record and starts clean, so no stale `CeasedAt` survives:

```
bin/topsailai-data create demo --description "Second life" --from ./demo.md
```

```
created object demo at 2026/1112/1706/demo
```

```
Status:        active
Description:   Second life
```

An `active`, `creating`, or `deleted` object still blocks creation:

```
bin/topsailai-data create demo --description "dup" --from ./demo.md
```

```
error: create: object already exists: demo
```

#### Read and write actual data

Read one file. Text content goes to stdout by default, or to a local destination
named with `--out`; binary content requires `--out`. The second argument is the
file name **inside the object**, not a local destination:

```
bin/topsailai-data get demo demo.md
bin/topsailai-data get demo demo.md > ./demo-copy.md
bin/topsailai-data get demo demo.md --out ./demo-copy.md
bin/topsailai-data get demo photo.png --out ./photo.png
```

A local path in the second argument is not a destination. A relative path such
as `./demo-copy.md` is looked up as a file inside the object and fails with
`object not found: file "./demo-copy.md"`; an absolute path fails with
`filename must be relative`. When the name happens to match a file inside the
object, the command succeeds and prints that file, which is not the file you
meant. Use `file read <path> --object <id>` to read a file inside an object
without touching stdout.

Write one file into the object. The destination name is relative to the object
folder, and missing parent folders are created:

```
bin/topsailai-data put demo notes/a.md --from ./demo.md
```

Export the whole payload as a tar archive. The archive is a tar stream and
therefore binary, so `--out` is required and stdout is refused:

```
bin/topsailai-data get-archive demo --out ./backup.tar
```

```
tar -tvf ./backup.tar
```

```
-rw-r--r-- root/root        62 2026-11-12 17:04 demo.md
drwxr-xr-x root/root         0 2026-11-12 17:04 notes
-rw-r--r-- root/root        62 2026-11-12 17:04 notes/a.md
```

Replace the payload from an archive:

```
bin/topsailai-data put-archive demo ./backup.tar
```

```
wrote archive to object demo
```

#### Writes require an active object

Every actual-data write is rejected unless the object is `active`. The error
names the reason, so a script can tell a lifecycle problem from a missing
object:

```
bin/topsailai-data put demo x.md --from ./demo.md
```

```
error: put: object "demo" is not active: object is not active
```

```
bin/topsailai-data tag add demo zeta
```

```
error: tag add: object "demo" is not active: object is not active
```

```
bin/topsailai-data move demo other
```

```
error: move: object is not active: object demo is deleted
```

#### Binary files with `get`

`get` writes the file's raw bytes without any text conversion, line-ending changes, or truncation. This makes it suitable for binary payloads such as images, videos, compiled executables, compressed archives, or PDFs.

Binary content requires `--out`. Whether stdout is a terminal, a pipe, or a redirect, every chunk of the stream is inspected, and a NUL byte or a sequence that is not valid UTF-8 makes the command fail:

```
bin/topsailai-data get myobj photo.png
```

```
error: get: "photo.png" is binary content and cannot be written to stdout; pass --out <path> to save it to a file
```

The guard exists because printing raw bytes corrupts the terminal while the command still reports success, and a redirected or piped stream reports success while handing the caller bytes it cannot inspect. A redirect is refused for the same reason; text content without `--out` streams to stdout unchanged, so the historical default keeps working. A rune cut by a chunk boundary is carried to the next chunk, so a text stream split at an arbitrary offset is not misreported as binary. `get-archive` applies the same rule, and its tar stream is binary by nature, so it always requires `--out`.

To save binary data to a file, name the destination with `--out`:

```
bin/topsailai-data put myobj photo.png --from ./photo.png
bin/topsailai-data get myobj photo.png --out ./photo-copy.png
```

`--out` writes through a temporary file beside the destination and renames it into place, so a failure leaves an existing file untouched. An empty `--out` value is refused instead of falling through to stdout, and an existing folder is refused before a temporary file is created beside it. `--out -` explicitly selects stdout, which is refused for binary content.

The saved file is an exact byte-for-byte copy of the stored file. You can then open or process it with normal tools:

```
open photo-copy.png
xxd photo-copy.png | head
```

Avoid piping `get` output through tools that interpret or re-encode the stream (for example `cat` in some terminals, or text-processing utilities). Binary content must go through `--out` to keep the data intact.

### Output format

`list` and `search` support two output formats selected with `--format yaml|json`. The default format is YAML.

`--format yaml` (default) prints the result as a YAML array. Each object is represented with snake_case keys:

```yaml
- id: hello
  name: hello
  path: 2026/0714/2323/hello
  description: A hello object
  status: active
  tags:
    - quickstart
  created_at: 2026-07-14T23:23:00Z
  updated_at: 2026-07-14T23:23:00Z
  schema_version: 2
  data_ref: 2026/0714/2323/hello
```

Use `--offset` and `--limit` to paginate. When no objects match, `list` and `search` print an empty YAML array (`[]`).

`--format json` prints the full result as a pretty-printed JSON array:

```json
[
  {
    "id": "hello",
    "name": "hello",
    "path": "2026/0714/2323/hello",
    "description": "A hello object",
    "status": "active",
    "tags": ["quickstart"],
    "created_at": "2026-07-14T23:23:00Z",
    "updated_at": "2026-07-14T23:23:00Z",
    "schema_version": 2,
    "data_ref": "2026/0714/2323/hello"
  }
]
```

`show` prints four sections for an object: metadata, usage statistics, the
content of `<object>.md`, and the folder structure.

### show output format

#### Metadata section

The first section lists the object's stored metadata. All timestamps are formatted as RFC3339 strings.

| Field | Description |
|-------|-------------|
| `ID` | Stable object identifier. In the local adapter this equals the object name. |
| `Name` | Object name (the folder name). |
| `Path` | Full relative path from the root to the object folder. |
| `Description` | Optional object description. |
| `Status` | Lifecycle status: `creating`, `active`, `deleted`, or `ceased`. |
| `SchemaVersion` | Persistent storage format version of the object record. |
| `CreatedAt` | Object creation timestamp. |
| `UpdatedAt` | Last modification timestamp. |
| `DeletedAt` | Present only when the object has been soft-deleted. |
| `CeasedAt` | Present only when the object has been finalized after deletion. |
| `Tags` | The object's complete tag set, loaded from the independent Hash metadata `tags` file. Empty when there are no tags. |
| `DataRef` | Opaque reference to the actual data, managed by the actual-data adapter. |

#### Stat section

The second section is labeled `Stat:` and prints the object's usage counters.
`LastReadAt` prints `never` when the object has never been read. Statistics are
frozen while an object is `deleted` or `ceased`.

#### Markdown content section

The third section is labeled `--- Markdown ---` and prints the contents of the object's mandatory `<object>.md` file. If the file is empty, the section prints `(empty)`.

#### Folder structure section

The fourth section is labeled `--- folder structure ---` and prints the payload tree, including `<object>.md` and user files named `metadata.json`, `stat.json`, `.stat.json`, or ending in `.lock`/`.tags`. Internal `.topsailai-data-write-*` temporary files are excluded. Hash metadata lives outside the payload tree.

If the object folder contains no files besides the mandatory `<object>.md`, the section prints:

```text
hello/
└── hello.md
no additional files
```

#### Example

```text
ID:            hello
Name:          hello
Path:          2026/0714/2323/hello
Description:   A hello object
Status:        active
SchemaVersion: 2
CreatedAt:     2026-07-14T23:23:00+08:00
UpdatedAt:     2026-07-14T23:23:00+08:00
Tags:          quickstart
DataRef:       2026/0714/2323/hello

Stat:
  ReadCount:     0
  LastReadAt:    never
  WriteCount:    1
  LastWrittenAt: 2026-07-14T23:23:00+08:00

--- Markdown ---
Hello, world!

--- folder structure ---
hello/
└── hello.md
no additional files
```

An object with extra actual data files might look like:

```text
--- folder structure ---
hello/
├── hello.md
├── attachment.txt
└── assets/
    └── screenshot.png
```

## Data layout conventions

### Object folder rule

Every object is a folder whose name matches the object name. The folder must contain a file with the same name and a `.md` extension. This file is actual data, but its presence marks the folder boundary.

```text
hello/
  hello.md
```

### Time-based path

Objects are placed under a time prefix derived from the creation time using local time:

```text
{ROOT}/object/YYYY/MMDD/HHMM/<object>
```

Example for an object created on 2026-07-14 at 23:23:

```text
./data/object/2026/0714/2323/hello
```

### Object folder contents

An object named `hello` is stored as a folder `hello` that must contain a file named `hello.md`. The folder may also contain other files and subdirectories as actual data.

```text
hello/
  hello.md          # mandatory actual-data marker
  attachments/      # optional actual data
    screenshot.png
```

The store has sibling `object/` and `meta/` trees. For exact object ID `id`, let `h` be its lowercase SHA256. Internal files live at `meta/<h[0:2]>/<h[2:4]>/<h[4:6]>/<h>/`: `metadata.json`, `tags`, `lock`, `stat.json`, and `stat.lock` as needed. `Path` and `DataRef` are equal canonical paths relative to `object/`. Old stores are not migrated by this layout cutover. The payload folder holds user data only.

### Classify directories

After the time prefix you may add custom classify directories. The total depth from `object/` to the object folder must not exceed 11 levels. The time prefix consumes 3 levels and the object folder consumes 1 level, leaving up to 7 extra classify levels.

Example with classify path `projects/demo`:

```text
./data/object/2026/0714/2323/projects/demo/hello
```

Too deep:

```text
2026/0714/2323/a/b/c/d/e/f/g/h/hello  # 12 levels, exceeds limit
```

### Tags

Tags are stored only in the independent `tags` file in the Hash metadata leaf, not in `metadata.json`. There is no classify tag inheritance or `meta/classify/` tree.

- `create --tag t1,t2`, `tag add`, and `tag remove` manage the independent tag file.
- `list`, `search`, and `show` expose these tags through the public object model.
- Tags survive soft deletion and finalization until metadata purge.

Tags must be non-empty and pass CLI validation; path separators, NUL, and leading or trailing spaces are rejected. Duplicates are removed and the first occurrence wins. Tag-file and record updates are not a cross-file transaction. A payload file named `<name>.tags` is ordinary user data.

### Metadata queries and payload boundaries

Get locates the object by its ID hash; list/search enumerate Hash metadata records rather than discovering objects through payload scans. Nested Markdown files do not create objects. Payload scanning and namespace validation still stop at a same-name Markdown boundary, protecting object-private subdirectories. Always create through the CLI. Collection queries remain unindexed; large collections require a full metadata traversal.

## Object Stat Observability (`stat`)

Each object maintains usage statistics in `stat.json` inside its Hash metadata
directory, serialized by `stat.lock`. The record contains `schema_version`, `read_count`, `last_read_at`,
`write_count`, and `last_written_at`. The statistics help identify frequently
used objects and objects that have not been used recently.

### Counting rules

- Read operations (`show`, `get`, and `get-archive`) increment `read_count` and
  update `last_read_at`.
- Write operations (`create`, `put`, `put-archive`, `update`, `tag`, and `move`)
  increment `write_count` and update `last_written_at`.
- `list` and `search` do not change usage statistics.
- Only `active` objects accumulate statistics. Statistics are frozen while an
  object is `deleted` or `ceased`; after `recover`, accumulation resumes.

### Stat commands

Always invoke the topsailai-data binary with its full relative path for stat
commands so it is not confused with the Unix `stat` utility.

Display statistics for one object in YAML (default) or JSON:

```
bin/topsailai-data stat <id>
bin/topsailai-data stat <id> --format yaml
bin/topsailai-data stat <id> --format json
```

Rank objects by read, write, or recency of read usage:

```
bin/topsailai-data stat top --by read --order desc --limit 10
bin/topsailai-data stat top --by write --order asc --limit 10 --status active --format json
bin/topsailai-data stat top --by last_read --order desc --limit 5
```

`stat top` supports `--by read|write|last_read`, `--order desc|asc`, `--limit n`,
`--status active|deleted|ceased|all`, and `--format yaml|json`. `--by last_read`
ranks by the most recent read time, and `--status all` includes every lifecycle
state instead of only `active`.

Attach each object's statistics to normal list or search results without
incrementing its counters:

```
bin/topsailai-data list --with-stat
bin/topsailai-data search <query> --with-stat
```

### Tracking configuration

Stat tracking is enabled by default. Set `TOPSAILAI_DATA_TRACK_STAT` to `0` or
`false` to disable read and write statistic updates; use `1` or `true` to
enable them explicitly.

### Fault tolerance and persistence

- A missing `stat.json` is treated as a zero-value statistic record.
- A corrupt `stat.json` produces a WARN log and is treated as a zero-value
  record instead of crashing the CLI.
- Statistic records are written atomically through a temporary file followed
  by rename.

### Lifecycle integration

- Soft delete freezes the current statistics. After recovery, the preserved
  counters continue accumulating.
- Finalization removes the entire payload directory but retains the Hash metadata leaf, tags, and lock files until purge. Statistics are best effort, not a durable event ledger.
- Purge removes the metadata leaf and its remaining internal files.
- User `.stat.json` or `stat.json` files in the payload are ordinary data and remain visible in `show`.

### Object locking

Writes and lifecycle operations use Hash `lock` custody and re-read status after locking. Creation, move, and metadata-leaf removal also use namespace custody, acquired before the object lock. Optional read locks remain held until the read stream closes. Statistics serialize the full read-modify-write and revalidate active status under object custody. These are cooperating-process guarantees, not protection against hostile concurrent path replacement or power loss.

Every `file` write holds the object's meta lock across the whole
read-modify-write, so `overwrite-lines`, `insert`, `write` with a non-zero
`--seek`, and `append` cannot interleave with another writer. The lock is
non-blocking: a competing writer fails with `object is locked by another
process` and exits non-zero instead of silently discarding an update. Retry
after the other writer finishes.

`file` reads and writes stream instead of buffering the whole object file.
Bounded reads, append, `write --from`, positional writes, and small line edits
therefore use memory independent of the complete file size. `overwrite-lines`
and `insert` retain only the changed window plus three context lines for their
unified diff; a diff containing a very large changed range still naturally
uses memory and output proportional to that changed range. Folder checks,
`list-dirs`, and `mkdirs` use direct adapter metadata discovery and do not read
the object's payload archive.

## Environment variables

A setting is resolved from the first source that supplies a non-empty value: the
real process environment, then `./.env.local`, then `./.env`, then
`<executable dir>/.env.local`, then `<executable dir>/.env`, then
`<store root>/.env.local`, then `<store root>/.env`, then the built-in default.
`.env.local` overrides `.env` inside one location, and `.env` only fills keys
`.env.local` does not define. The dotenv files are read from three locations in
order: the current working directory, the directory holding the running
executable after symlinks are resolved, and the store root. The first location
that defines a key wins. The store root is resolved only after the first two
locations are applied, because either may declare `TOPSAILAI_DATA_ROOT`; when no
source declares it, the built-in default is used as the third location.
`docs/Environment_Variables.md` is the authoritative reference.

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `TOPSAILAI_DATA_ROOT` | no | `${HOME}/.topsailai/data` | Root directory for local storage. |
| `TOPSAILAI_DATA_METADATA_ADAPTER` | no | `local` | Metadata adapter name. |
| `TOPSAILAI_DATA_ACTUAL_DATA_ADAPTER` | no | `local` | Actual-data adapter name. |
| `TOPSAILAI_DATA_READ_LOCK` | no | `0` | Acquire advisory locks on read operations. |
| `TOPSAILAI_DATA_INCLUDE_DELETED` | no | `false` | Include `deleted`/`ceased` objects in list/search. |
| `TOPSAILAI_DATA_CEASED_RETENTION_DAYS` | no | `30` | Retention window for ceased metadata. |
| `TOPSAILAI_DATA_TRACK_STAT` | no | `true` | Set to `0` or `false` to stop updating usage statistics. |
| `TOPSAILAI_DATA_STAT_FLUSH` | no | `sync` | Accepted values are `sync` and `async`. Validated, but statistics are always written synchronously. |
| `TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT` | no | `false` | Set to `1` or `true` to enable store-scoped local Git audit commits. Off by default: no repository, `.gitignore`, or audit wrapper is installed. |
| `TOPSAILAI_DATA_GIT_AUDIT_AUTHOR_NAME` | no | `topsailai-data` | Author name recorded by an audit commit, so one host can label its own audit history. A blank value keeps the default. |
| `TOPSAILAI_DATA_LOG_LEVEL` | no | `INFO` | Accepted and upper-cased, but not yet applied to the logger, so it has no effect on output. |
| `TOPSAILAI_DATA_FILE_MAX_BYTES` | no | `30000` | Byte limit for reading a file whose extension is not whitelisted. |
| `TOPSAILAI_DATA_SEARCH_CONTENT_MAX_BYTES` | no | `65536` | Maximum serialized `search-content` output size; must be at least 1024 bytes. |
| `TOPSAILAI_DATA_FILE_WHITE_LIST_NO_TRUNCATE_EXT` | no | built-in list | Comma-separated extension override. `*` disables truncation; `!*` forces it. |
| `TOPSAILAI_DATA_SERVER_URL` | no | unset | Remote server base URL (e.g. `http://127.0.0.1:8080`). It only configures the server; `-t/--target server` is what selects it. |
| `TOPSAILAI_DATA_SERVER_TOKEN` | no | unset | Shared secret token for the remote server. Must match the server's `--token`. |
| `TOPSAILAI_DATA_SERVER_USER_ID` | no | unset | Space id sent as the `X-External-User-Id` header by remote clients. Required when the server runs in multi-space mode; without it the server rejects data requests with `400`. |

`TOPSAILAI_DATA_SERVER_ADDR` and `TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES` are
**server** settings; the deployment is local-only, so no host runs `serve`.

Variables prefixed with `TOPSAILAI_DATA_ADAPTER_` are passed to adapter factories as adapter-specific settings.

Boolean values accept `1`, `true`, `yes`, and `on` as true; every other value,
including a misspelled one, is false and is not reported as an error.

Example dotenv file. Save it as `.env.local` to override a shared `.env`, or
export the same names in the process environment to override both files:

```
TOPSAILAI_DATA_ROOT=./data
TOPSAILAI_DATA_METADATA_ADAPTER=local
TOPSAILAI_DATA_ACTUAL_DATA_ADAPTER=local
TOPSAILAI_DATA_INCLUDE_DELETED=false
TOPSAILAI_DATA_CEASED_RETENTION_DAYS=30
```

## Remote server and sync

The same binary can act as a server or as a client of another store.

### The server is not deployed

Starting, configuring, deploying, and operating the server is **not** covered
here. The deployment is local-only, so no host runs `serve`; the server skill
was removed with the server deployment.

This skill covers the **client** side only: how to point the CLI at a server
that is already running, and how to move objects between the local store and
that server.

### Pointing the CLI at a remote server

Configuring the server environment only *describes* the server; it does not
select it. Every command defaults to the local store, and `-t/--target server`
is what makes it operate on the remote server:

```
export TOPSAILAI_DATA_SERVER_URL=http://127.0.0.1:8080
export TOPSAILAI_DATA_SERVER_TOKEN=my-secret-token
export TOPSAILAI_DATA_SERVER_USER_ID=alice

bin/topsailai-data list                       # local store
bin/topsailai-data -t server list             # remote server
bin/topsailai-data --target server show demo  # remote server
```

`-t/--target` accepts `local` or `server` and defaults to `local`. It may
appear before or after the subcommand, and both `-t server` and `-t=server`
forms work. Selecting `server` without `TOPSAILAI_DATA_SERVER_URL` is an error
rather than a silent fallback, so a command that believes it writes to the
server never writes locally.

Lifecycle reads work the same way on a server target. `list --include-deleted`,
`search --include-deleted`, `show <id>`, and `gc --status deleted` all reach a
`deleted` or `ceased` record over HTTP, so `recover` and finalization are
available remotely as well as locally:

```
bin/topsailai-data -t server list --include-deleted
bin/topsailai-data -t server show demo
bin/topsailai-data -t server gc --dry-run --status deleted
```

`gc --status deleted` enumerates candidates through `GET /api/v1/deleted` rather
than filtering a page of `list`, so a large store cannot hide a deleted record
behind the default `limit` of 1000.

The help output documents both the global option and the environment-variable
precedence order, so `bin/topsailai-data` with no arguments is enough to
discover them:

```
bin/topsailai-data
```

```
Global options:
  -t, --target <local|server>  store to operate on (default: local)
                               ...

Environment variable precedence (highest first):
  1. the real process environment
  2. ./.env.local                  current working directory
  3. ./.env                        current working directory
  4. <executable dir>/.env.local   directory of the running binary
  5. <executable dir>/.env         directory of the running binary
  6. <store root>/.env.local       TOPSAILAI_DATA_ROOT
  7. <store root>/.env             TOPSAILAI_DATA_ROOT
  8. built-in defaults
```

Every command help repeats the global option, so the flag is discoverable from
the command a reader is already looking at:

```
bin/topsailai-data list -h
```

```
Usage: topsailai-data list [--tag tag1,tag2] [--include-deleted] ...

Global options:
  -t, --target <local|server>  which store to operate on (default: local)
                               local   the local store under TOPSAILAI_DATA_ROOT
                               server  the server named by TOPSAILAI_DATA_SERVER_URL
                               Also accepted as -t=server and --target=server, and
                               before or after the command name.
```

The `file` group repeats it too, in both the group usage and each subcommand
help:

```
bin/topsailai-data file read -h
```

```
Usage: topsailai-data file read <file_path> --object <id> [--seek n] [--size n]

Global options:
  -t, --target <local|server>  which store to operate on (default: local)
                               ...
```

`serve`, `push`, `pull`, and `sync` always use the local store, so their help
says so instead of advertising the flag. Each of them also prints a behaviour
block, because a usage line cannot express what a transfer moves or what
`--force` overrides:

```
bin/topsailai-data pull -h
```

```
Usage: topsailai-data pull <id> [--force] [--dry-run]
Copy one object from the server named by TOPSAILAI_DATA_SERVER_URL into
the local store.

What is transferred:
  the whole payload archive, the description, the tags, and the
  classify path.

What is NOT transferred:
  the usage statistics and CreatedAt. The local copy is created at
  transfer time, so its time prefix differs from the remote one, but
  the classify directories are preserved. When the object already
  exists locally the pull updates it in place and its path is kept.

Conflict rule:
  the pull happens only when the remote copy is newer than the local one.
  When the local copy is newer the pull is refused with
  "local is newer than remote"; --force overrides that refusal and
  overwrites the newer local copy with the remote one.
  When both timestamps are exactly equal the pull is skipped with
  "object <id> is up to date locally" and exits 0; --force pulls
  anyway.
  The destination receives the source UpdatedAt, so an immediate second
  pull on an unchanged object is a no-op rather than a refusal.

Scope:
  exactly one object id per call; there is no bulk mode and no --all.
  The payload archive, the description, and the tags are written in
  sequence, so a failure part-way leaves a partial update rather than
  rolling back.

--dry-run prints the decision without changing either side.

This command always uses the local store; -t/--target has no effect.
```

`push -h` and `sync -h` follow the same shape. `push` states that it fails
when the remote copy is newer, `pull` states the mirror-image refusal, and
`sync` states that the newer side always wins, that an equal timestamp is
decided by comparing content, and that `--force` pushes even when the content
matches.

`TOPSAILAI_DATA_SERVER_USER_ID` is **required** when the server runs in
multi-space mode. The CLI sends it as the `X-External-User-Id` header, and the
server routes the request to that user's isolated space
(`{ROOT}/spaces/{user-id}/`). Without it the server rejects data requests with
`400`. The space id must match `[a-z0-9._-]{1,128}` with no `..` and no path
separators. The token and the space id are unrelated: the token is the global
admission gate, the space id selects which space you operate on.

`serve`, `push`, `pull`, and `sync` always operate on the local store
regardless of `-t/--target`; they reach the peer through
`TOPSAILAI_DATA_SERVER_URL` themselves.

### push, pull, sync

`push <id>` uploads a local object to the remote server. `pull <id>`
downloads one. `sync <id>` compares `UpdatedAt` on both sides and pushes or
pulls whichever side is newer; when both timestamps are exactly equal it
compares the description, the tag set, and the payload, and pushes the local
copy when they differ.

```
bin/topsailai-data push my-note
bin/topsailai-data pull my-note
bin/topsailai-data sync my-note
```

Flags:

- `--dry-run` reports what would happen without writing anything.
- `--force` overrides the "nothing to do" decision of that command. It never
  makes the older side win a timestamp comparison for `sync`.

Conflict behaviour is symmetric: neither direction silently discards the newer
side.

| Command | When the other side is newer | `--force` |
|---------|------------------------------|-----------|
| `push` | **Fails** with `remote is newer than local for object <id>; use --force to override` | Pushes anyway, overwriting the newer remote copy |
| `pull` | **Fails** with `local is newer than remote for object <id>; use --force to override` | Pulls anyway, overwriting the newer local copy |
| `sync` | The newer side always wins, regardless of `--force` | Applies only when both timestamps are exactly equal, where it pushes local to remote |

When both timestamps are exactly equal, `push` and `pull` skip the transfer and
exit `0`, while `sync` compares content first:

| Command | Equal timestamps, no `--force` | Equal timestamps, `--force` |
|---------|--------------------------------|-----------------------------|
| `push` | `object <id> is up to date on remote server`, nothing written | Pushes |
| `pull` | `object <id> is up to date locally`, nothing written | Pulls |
| `sync` | Content differs: pushes local to remote. Content matches: `object <id> is already synchronized`, nothing written | Pushes local to remote |

A skipped transfer is not an error, so a script that checks only the exit code
cannot tell a real transfer from a skipped one; compare the printed line or the
object's `UpdatedAt` instead.

Timestamp ownership: the transfer publishes the **source** `UpdatedAt` on the
destination instead of stamping it with the destination clock. Both sides
therefore compare equal immediately after a transfer, so a second `push`,
`pull`, or `sync` on an unchanged object is a no-op rather than a refusal or a
reversal. `sync` is idempotent: repeating it converges instead of oscillating.

### What a transfer moves

`push`, `pull`, and `sync` move the **whole payload archive**, the description,
the tags, and the classify path. A local object holding `data.bin` and
`notes/a.md` arrives on the server with both files intact.

Two things are deliberately not carried:

- **The usage statistics.** They describe how one store was used, so copying
  them would attribute another store's reads to this one.
- **`CreatedAt`.** The destination copy is created at transfer time, so its
  time prefix differs from the source one. A local object at
  `2026/1209/1546/work/2026/x` becomes `2026/1209/0746/work/2026/x` on the
  server: the time prefix is new, the classify directories are preserved.

A copy that already exists on the destination side is updated in place, so its
path is kept unchanged.

`--force` does not delete anything on the other side. A push replaces the
payload archive, the description, and the tags, and a remote-only file that the
archive does not contain is removed by the archive replacement, so verify the
remote folder tree with `-t server show <id>` when the payload matters.

The transfer is not a transaction. The payload archive, the description, and
the tags are written in sequence, so a failure part-way leaves a partial update
rather than rolling back.

### One-sided objects

`sync` handles an object that exists on only one side: it copies it to the
other side instead of comparing timestamps. `push` and `pull` do not; they
require the object to exist on the side they read from.

```
bin/topsailai-data sync my-note     # object exists only locally -> pushes it
bin/topsailai-data sync my-note     # object exists only remotely -> pulls it
```

`--dry-run` reports the one-sided decision without writing anything:

```
bin/topsailai-data push my-note --dry-run   # would push object my-note to remote server (new object)
bin/topsailai-data pull my-note --dry-run   # would pull object my-note from remote server (new object)
bin/topsailai-data sync my-note --dry-run   # would push object my-note to remote server (new object)
```

When the object exists on neither side, `sync` fails instead of creating
anything:

```
bin/topsailai-data sync nosuchobject
```

```
error: sync: object not found on local or remote: metadata for "nosuchobject": object not found
```

### One object at a time

Every transfer command takes exactly one object id. There is no bulk mode and
no `--all` flag:

```
bin/topsailai-data push a b
```

```
error: push: expected at most 1 argument(s), got 2
```

```
bin/topsailai-data push
```

```
error: push: expected at least 1 argument(s), got 0
```

To move many objects, loop over `list --format json` yourself. A loop is
sequential and stops at the first failure, so check each exit code.

### What a transfer does not carry

Besides the payload and the classify path, two more fields stay behind:

- **Usage statistics are not transferred.** The destination starts its own
  counters, so `stat` on the two sides reports different `read_count` and
  `write_count` for the same object.
- **`CreatedAt` is not preserved.** The destination object is created at
  transfer time, so its `CreatedAt` is the transfer time, not the original
  creation time. Because the time path is derived from `CreatedAt`, this is
  the same reason the time prefix changes.

### A transfer is one request, but not one transaction

An existing destination is replaced by one transfer request that carries the
complete payload archive, the description, and the whole tag set under one
exclusive object custody and one version precondition. Two concurrent transfers
therefore cannot leave the destination with one writer's payload and another
writer's description or tags, and the tag set is replaced as a single operation
rather than by removing and adding tags one at a time.

The precondition is the destination `UpdatedAt` the caller observed. A stored
timestamp that differs refuses the transfer with `409 version_conflict` and
writes nothing. The client repeats the whole decision with bounded exponential
backoff (five attempts, 20 ms base) on `version_conflict` and `object_locked`,
re-reading both sides before each attempt, so two concurrent syncs converge
instead of one failing. Any other refusal is final and is reported at once.

The three writes are still not one transaction: a crash between them leaves the
new payload beside the previous description. Because the successful payload
write already bumped the destination `UpdatedAt`, a plain re-run is then refused
as "remote is newer" (for `push`) or skipped as "up to date locally" (for
`pull`). Re-run with `--force` after fixing the cause.

### Lifecycle interaction

`push`, `pull`, and `sync` read the other side with `includeDeleted` off, so a
`deleted` or `ceased` object is invisible to them. The resulting errors are
confusing because they name a different cause than the real one:

| Situation | Command | Result |
|-----------|---------|--------|
| Local object is `deleted` | `push` | `error: push: get local object: object not found: <id>`, exit 1 |
| Local object is `deleted` | `pull` | `error: pull: create local object: destination "..." is not empty: object already exists`, exit 1 |
| Remote object is `deleted` | `push` | `error: push: create remote object: HTTP 409 Conflict: object already exists: <id>`, exit 1 |
| Remote object is `deleted` | `pull` | `error: pull: get remote object: object not found: object not found: <id>`, exit 1 |
| Remote object is `deleted` | `sync` | same `409 Conflict` as `push`, exit 1 |

The `409` and the "not empty" message mean "a record exists but is not visible
to this command", not "the path is occupied by a stranger". Recover the object
on that side first (`recover <id>`), or purge it (`delete <id>` twice, then
`gc --status ceased`), and retry. A `ceased` object does not block a push,
because creation purges a ceased record of the same name.

### `--dry-run` does not bypass the conflict check

`--dry-run` suppresses the write, not the decision. When the decision is an
error, the dry run reports the same error and exits non-zero:

```
bin/topsailai-data push my-note --dry-run
```

```
error: push: remote is newer than local for object my-note; use --force to override
```

`pull --dry-run` in the same state prints `object my-note is up to date
locally` and exits `0`, because a skipped pull is not an error. A dry run
therefore cannot be used to preview a push that the real command would refuse.

### Errors

- Remote not configured: `pull` and `sync` fail immediately with `remote server
  not configured (set TOPSAILAI_DATA_SERVER_URL)` when the variable is unset in
  the process environment and in every dotenv location. `push` reads the local
  object first, so a missing local object reports `push: get local object:
  metadata for "<id>": object not found` instead, and only an existing local
  object reaches the `remote server not configured` error.
- Wrong or missing token: the server answers `401 Unauthorized` with `invalid
  token` or `missing authorization header`, and the command fails.
- Missing or invalid `X-External-User-Id`: the server answers `400 Bad
  Request: a valid x-external-user-id header is required`. Set
  `TOPSAILAI_DATA_SERVER_USER_ID` to a space id matching `[a-z0-9._-]{1,128}`.
- Unknown object on the remote: `404`, reported as `object not found`.
- Unreachable server: the command fails with the underlying Go HTTP transport
  error. It may include the request method and public API URL before the dial
  detail, for example `Head "http://127.0.0.1:1/api/v1/objects/demo/data/demo.md":
  dial tcp 127.0.0.1:1: connect: connection refused`.
- Object in a non-visible lifecycle state: see the lifecycle table above.

### Container deployment

The deployment is local-only, so no host runs the server container. A client
only needs the container's address and token, which are set through
`TOPSAILAI_DATA_SERVER_URL` and `TOPSAILAI_DATA_SERVER_TOKEN` exactly as for any
other remote server.

## Notes and common pitfalls

- **Object ID equals object name** in the local adapter. Two objects with the same name cannot exist at different paths.
- **An object ID is expensive to rename.** There is no `rename` command for an object, so a new name means deleting, purging, and recreating the object. Follow [Object naming convention](#object-naming-convention) before the first `create`. A file inside an object is renamed with `file mv`.
- **Always create through the CLI** rather than manually creating folders, so metadata and the mandatory `.md` marker are written consistently.
- **Creating over a ceased object** purges the ceased object (metadata and actual data) and creates the new object with the same name. Creating over `active`, `creating`, or `deleted` objects still returns `ErrObjectExists`.
- **Tar archives** are extracted into the object folder. Symbolic links inside tar archives are rejected to prevent directory traversal.
- **`gc --status deleted`** finalizes `deleted` objects to `ceased`. After finalization, the object is subject to `TOPSAILAI_DATA_CEASED_RETENTION_DAYS` unless `gc --status ceased` is used to remove it immediately.
- **`gc --status ceased`** removes all `ceased` objects immediately, ignoring the retention window. Default `gc` only removes ceased objects after the retention window expires.
- **Deleted/ceased objects** are hidden from normal `list` and `search` unless `--include-deleted` is used. The `show` command, however, always resolves an object by ID and displays its metadata regardless of status. For `deleted` and `ceased` objects the actual-data sections (`--- Markdown ---` and `--- folder structure ---`) are omitted and replaced with a note that actual data is unavailable. Actual-data reads require `active` status, so `get` and `get-archive` fail for both statuses even when a `deleted` object's payload is still intact; run `recover` first.
- **`recover`** only restores objects whose status is `deleted` back to `active`. It does not operate on `creating`, `active`, or `ceased` objects.
- **Avoid manual changes**: do not create or rename object folders manually. Use the CLI so that metadata and the `.md` marker stay consistent.

## See also

- `bin/topsailai-data` — the CLI binary used by this skill
- `config/example.env`

## Lesson learned: use the CLI as the only abstraction layer

When managing topsailai-data objects (notes or any other type), ALWAYS use
the topsailai-data CLI as the primary abstraction layer. Use commands such as
`list`, `show`, `get`, `put`, `tag`, `move`, `delete`, `recover`, and `gc` to
locate, read, and modify objects. Do NOT use shell commands such as `find`,
`ls`, or direct filesystem access to probe the storage backend, adapter
directories, or object paths. If the CLI location or data root is unclear,
read this skill documentation first rather than exploring the filesystem.


## Write-source safety

- `put` and whole-file `file write` refuse an existing destination by default. Delete or rename it first, or pass `--force` for intentional atomic replacement. Same-file aliases remain refused, and failures preserve the previous destination.
- `put-archive` and `recover --from` reject file-backed archive sources located inside or aliased into the target object directory before cleanup or extraction. The object data and lifecycle status remain unchanged after rejection.
- `.topsailai-data-write-*` is reserved for internal temporary files. These files are excluded from archive output, `show` folder trees, `exists` checks, and move copies.
- Expired reserved temporary files are cleaned recursively at object cleanup/GC boundaries after 24 hours. Fresh temporary files, unrelated files, and directory symlinks are preserved.

## File and folder command group

The `file` command group exposes the file and folder capabilities of the
TopsailAI file tool, scoped to the actual data of one data object. Every
subcommand requires `--object <id>`, and every path is relative to that
object's folder.

This is the right tool when a task needs to read or edit a file inside an
object without a `get`-edit-`put` round trip. There is no operating-system
mode: a file command without `--object` is rejected.

| Subcommand | Usage | Description |
|------------|-------|-------------|
| `read` | `file read <file_path> --object <id> [--seek n] [--size n]` | Read a file, optionally a byte window. A negative `--seek` counts from the end; `--size -1` reads to the end and `--size 0` reads zero bytes. |
| `read-lines` | `file read-lines <file_path> --object <id> [--start n] [--end n]` | Read a line range as `{n}-{content}`. Defaults to `--start 1 --end 0`, so omitting both reads line 1. A non-positive start is normalized to 1; `--end 0` reads only `--start`; `--end -1` reads to the end. |
| `read-around` | `file read-around <file_path> <line_number> --object <id> [--context n]` | Read a line with surrounding context. The default context is 10 lines. The target is marked `:` and context lines `-`. |
| `read-context` | `file read-context <file_path> <pattern> --object <id> [--context n] [--case-sensitive]` | Read lines matching a regular expression with context. The default context is 10 lines, and matching is case-insensitive by default. |
| `read-files` | `file read-files <file_path...> --object <id> [--format yaml\|json]` | Read one or more files into a path-to-content map. Map keys are sorted by the selected serializer; do not infer input order from output order. |
| `write` | `file write <file_path> --object <id> [--content <text>\|--from <path\|->] [--seek n] [--insert] [--force]` | A whole-file write creates by default and refuses an existing file unless `--force`; positional and insert modes remain explicit edits. |
| `append` | `file append <file_path> --object <id> [--content <text>\|--from <path\|->]` | Append content exactly as supplied, without adding a newline. Redirected standard input is read when neither `--content` nor `--from` is given. |
| `exists` | `file exists <name=path...> --object <id> [--format yaml\|json]` | Check several paths for existence. |
| `mkdirs` | `file mkdirs <dir...> --object <id>` | Create folders, each seeded with an `AGENTS.md` marker so the folder is discoverable. An existing folder is left untouched. |
| `list-dirs` | `file list-dirs <dir...> --object <id> [--format yaml\|json]` | List several folders with sorted entries. |
| `list` | `file list <folder> --object <id> [--sort name:asc\|name:desc] [--limit n] [--format yaml\|json]` | List immediate regular files and return `folder`, `files`, and the pre-limit `total`. Default sort is ascending and `--limit 0` is unlimited. |
| `size` | `file size <file_path> --object <id>` | Report a regular file size in bytes; folders are refused. |
| `overwrite-lines` | `file overwrite-lines <file_path> <start_num> --object <id> [--end n] [--content <text>\|--from <path\|->]` | Replace a line range and print a unified diff. Redirected standard input is read when neither `--content` nor `--from` is given. |
| `insert` | `file insert <file_path> <line_num> --object <id> [--content <text>\|--from <path\|->] [--before]` | Insert content before or after a line and print a unified diff. Redirected standard input is read when neither `--content` nor `--from` is given. |
| `mv` | `file mv <source> <destination> --object <id> [--force]` | Move or rename one regular file, creating destination parents. Existing destinations require `--force`; folders and the root `<object>.md` are refused. |
| `delete` | `file delete <path> --object <id> [-r\|--recursive]` | Remove a file or empty folder. A non-empty folder requires explicit recursion. The object root and mandatory `<object>.md` remain protected. |

### Examples

Most examples below use one object id, `project--acme--billing`; the folder
examples use a second object, `demo`, so their output stays short. Every example
was run against a real store, and the output is copied from the actual command
output.

#### Read a whole file

```
bin/topsailai-data file read notes/design.md --object project--acme--billing
```

```text
# Design

line three
line four
line five
line six
line seven
line eight
```

#### Read a byte window

`--seek` and `--size` are byte offsets. A negative `--seek` counts from the end
of the file, and `--size -1` reads to the end.

```
bin/topsailai-data file read logs/big.log --object project--acme--billing --seek 0 --size 10
bin/topsailai-data file read logs/big.log --object project--acme--billing --seek -5
```

```text
xxxxxxxxxx
xxxxx
```

#### Read a line range

Rows are printed as `{line_number}-{content}`. `--end 0` reads only `--start`,
and `--end -1` reads through the end of the file.

```
bin/topsailai-data file read-lines notes/design.md --object project--acme--billing --start 3 --end 5
```

```text
3-line three
4-line four
5-line five
```

#### Read around one line

The target line is marked `:` and context lines `-`.

```
bin/topsailai-data file read-around notes/design.md 5 --object project--acme--billing --context 1
```

```text
4-line four
5:line five
6-line six
```

#### Search a file with a pattern

`read-context` takes a regular expression and is case-insensitive unless
`--case-sensitive` is passed.

```
bin/topsailai-data file read-context notes/design.md "line (four|six)" --object project--acme--billing --context 1
```

```text
3-line three
4:line four
5-line five
6:line six
7-line seven
```

#### Read several files at once

`read-files` returns one path-to-content map. A file that cannot be read is
recorded as an `Error: ...` value instead of failing the whole command.

```
bin/topsailai-data file read-files notes/design.md notes/2026/AGENTS.md --object project--acme--billing --format json
```

```json
{
  "notes/2026/AGENTS.md": "# AGENTS\n\nThis folder was created by the topsailai-data file mkdirs command.\n\nRecord instructions for agents working in this folder here.\n",
  "notes/design.md": "# Design\n\nline three\nline four\nline five\nline six\nline seven\nline eight\n"
}
```

#### Write a whole file

`--from` reads a local file, `--content` takes inline text, and redirected
standard input is used when neither is given. A whole-file write creates a new
file and refuses an existing destination; pass `--force` only when replacement
is intentional. Successful writes print `OK`.

```
bin/topsailai-data file write notes/new.md --object project--acme--billing --content "# Title"
bin/topsailai-data file write notes/design.md --object project--acme--billing --from ./draft.md --force
```

```text
OK
OK
```

#### Write at a byte offset

`--seek` overwrites from that offset. Adding `--insert` inserts instead of
overwriting. A seek past the end of the file appends.

```
bin/topsailai-data file write notes/pos.txt --object project--acme--billing --seek 3 --content "ABC"
bin/topsailai-data file write notes/pos.txt --object project--acme--billing --seek 3 --insert --content "XY"
```

Starting from `0123456789`, the first command produces `012ABC6789` and the
second produces `012XYABC6789`.

#### Append

`append` creates the file when it does not exist yet.

```
bin/topsailai-data file append notes/log.md --object project--acme--billing --content "one more line"
bin/topsailai-data file append notes/new-log.md --object project--acme--billing --content "first line"
```

```text
OK
OK
```

#### Replace a line range

`overwrite-lines` prints the line-number warning and a unified diff. The file is
already changed when the diff is printed.

```
bin/topsailai-data file overwrite-lines notes/design.md 4 --object project--acme--billing --end 5 --content "line four replaced"
```

```text
--- before
+++ notes/design.md
@@ -1,8 +1,7 @@
 # Design
 
 line three
-line four
-line five
+line four replaced
 line six
 line seven
 line eight
```

Passing an empty `--content ""` deletes the addressed range:

```
bin/topsailai-data file overwrite-lines notes/small.md 2 --object project--acme--billing --content ""
```

Starting from `alpha`, `beta`, `gamma`, the result is `alpha`, `gamma`.

#### Insert a line

`insert` adds content after the reference line by default, and `--before`
inserts before it.

```
bin/topsailai-data file insert notes/design.md 2 --object project--acme--billing --content "inserted after two"
bin/topsailai-data file insert notes/small.md 1 --object project--acme--billing --before --content "header"
```

```text
--- before
+++ notes/design.md
@@ -1,5 +1,6 @@
 # Design
 
+inserted after two
 line three
 line four replaced
 line six
```

#### Check existence

`exists` requires `name=path` pairs and accepts files and folders alike.

```
bin/topsailai-data file exists design=notes/design.md missing=notes/nope.md dir=notes/2026 --object project--acme--billing
```

```text
design: true
dir: true
missing: false
```

#### Create folders

```
bin/topsailai-data file mkdirs notes/2026 --object project--acme--billing
```

```text
OK
```

#### List folders

```
bin/topsailai-data file list-dirs . notes notes/2026 --object project--acme--billing
```

```text
.:
    - notes
    - project--acme--billing.md
notes:
    - "2026"
    - AGENTS.md
    - design.md
notes/2026:
    - AGENTS.md
```

#### List and count files in one folder

`file list` returns immediate regular files only. It sorts before limiting, and
`total` is the complete file count before the limit. Child folders are not
counted or traversed.

```text
bin/topsailai-data file list notes --object project--acme--billing --sort name:desc --limit 2 --format json
```

```json
{
  "folder": "notes",
  "files": [
    "new.md",
    "log.md"
  ],
  "total": 3
}
```

Use `--sort name:asc` for ascending order. The default is `name:asc`;
`--limit 0` returns all immediate regular files. A negative limit and any other
sort value are rejected.

#### Move or rename one file

`file mv` moves one regular file inside the same object and prints `OK`. Missing
destination parents are created, which makes moving a ledger item between state
folders one operation instead of a write followed by a delete.

```text
bin/topsailai-data file mv ledger/open/entry.md ledger/done/entry.md --object project--acme--billing
```

```text
OK
```

An existing destination is refused so neither file is lost. Pass `--force` only
when replacement is intentional:

```text
bin/topsailai-data file mv drafts/entry.md published/entry.md --object project--acme--billing --force
```

The operation refuses folders, the object root, and the mandatory root
`<object>.md` as either source or destination. Source and destination must be
different paths. A local move is one rename under the object lock; a server
target sends one server-side move request under the same lock rather than
emulating the operation with read/write/delete calls.

#### Report a file size

```
bin/topsailai-data file size notes/design.md --object project--acme--billing
```

```text
72
```

#### Remove one file

`delete` removes exactly one file and prints `OK`. It is the direct way to drop
a file without exporting and re-importing the whole payload.

```
bin/topsailai-data file delete notes/old.md --object project--acme--billing
```

```text
OK
```

Four boundaries are enforced, so a delete can never leave the object in an
invalid state:

- The object root is refused: `file delete "" --object <id>` and
  `file delete . --object <id>` fail. Use `delete <id>` to remove a whole
  object.
- The mandatory `<object>.md` at the object root is refused, because it marks
  the payload boundary. A nested file with the same name is ordinary data and
  can be removed.
- An empty folder is removed without another flag. A non-empty folder is
  refused without mutation unless `-r` or `--recursive` is explicit.
- A missing path reports `object not found`, matching `read` and `size`.

Parent folders that become empty are removed up to, but never including, the
object folder. A folder that still holds another file is kept.

```
bin/topsailai-data file delete demo.md --object project--acme--billing
```

```text
error: file delete: delete file: invalid argument: "demo.md" marks the object boundary and cannot be deleted
```

```
bin/topsailai-data file delete notes --object project--acme--billing
```

```text
error: file delete: delete path: invalid argument: folder "notes" is not empty; pass -r or --recursive to delete it
```

Delete that subtree only with explicit recursive intent:

```text
bin/topsailai-data file delete notes --recursive --object project--acme--billing
```

```
bin/topsailai-data file delete . --object project--acme--billing
```

```text
error: file delete: objectfs: cannot delete the object root
```

#### Edit a file in place instead of get-edit-put

The `file` group exists so a small edit does not need a full round trip. Read
the region, edit it, and confirm the result:

```
bin/topsailai-data file read-lines notes/design.md --object project--acme--billing --start 1 --end 5
bin/topsailai-data file overwrite-lines notes/design.md 4 --object project--acme--billing --content "line four replaced"
bin/topsailai-data file read-lines notes/design.md --object project--acme--billing --start 1 --end 5
```

Re-read after every `overwrite-lines` or `insert` call, because the line numbers
of the following lines change.

#### Compare with get and put

Use `file` for reading and editing inside an object, and `get`/`put` when the
whole file must leave or enter the store as a stream:

```
bin/topsailai-data get project--acme--billing notes/design.md > ./design.md
bin/topsailai-data put project--acme--billing notes/design.md --from ./design.md
```

`get` preserves raw bytes, so it is the right choice for binary files. `file
read` decodes text and truncates non-whitelisted extensions, so it is the wrong
choice for images or archives.

#### Binary files are refused by the file edit commands

The four content-writing subcommands (`write`, `append`, `overwrite-lines`,
`insert`) edit text only. They refuse a binary target and binary replacement
content instead of rewriting a binary file as text:

```
bin/topsailai-data file write myobj photo.png --object myobj --content "hello"
```

```text
error: file write: binary content: "photo.png" looks like binary data; the file commands edit text only, use put to replace it or get to read it
```

```text
error: file write: binary content: content looks like binary data; the file commands edit text only
```

A refused command changes nothing: the existing bytes stay as they were, and a
refused write or append does not create the destination. The same refusal
applies to replacement content that comes from `--from <path>` or from a pipe on
standard input, and it fires before any byte reaches the file.

Content is what decides, not the file name: a `.txt` holding binary bytes is
refused, while a `.png` holding plain text is still editable. The predicate is
a NUL byte or a sequence that is not valid UTF-8, the same rule the binary
stdout guard uses, so non-UTF-8 text such as Latin-1 or GBK is refused as well.
Use `put` to replace a binary payload and `get` to read one; reading with
`file read`, `file size`, or `file exists` is unchanged.

### Object scoping

`--object <id>` names the data object whose actual data the command operates
on. The object folder is the root of every path:

- A path is relative to the object folder. `notes/a.md` addresses the file
  `notes/a.md` inside that object, never a file on the host.
- A leading slash is ignored, so `/notes/a.md` and `notes/a.md` are the same
  file.
- An empty path addresses the object root. `list-dirs ""` and `list-dirs .`
  both list the top level of the object folder. The output key echoes the
  argument as given, so `list-dirs .` prints `.:` while `list-dirs ""` prints
  `"":`; the listed entries are identical.
- A path containing a `..` segment is rejected. `../outside.md` and
  `../../outside.md` fail before touching any file, so a traversal typo cannot
  silently address a different file at the object root.
- Most commands fail with `object not found` for an unknown object id before
  touching any file. The aggregate inspection commands are exceptions:
  `exists` records every requested path as `false`, while `read-files` and
  `list-dirs` record an `Error: ...` value for each item; all three still exit
  `0`, so callers must inspect every returned value.

Because every operation is routed through the manager, the object store
guarantees apply unchanged:

- Write operations acquire the advisory object lock.
- Whole-file writes are create-only by default. `--force` permits an atomic
  replacement; refusal or failed publication leaves previous content intact.
- Read and write operations update the object's usage statistics.
- Internal Hash metadata is outside the payload root and cannot be reached through file commands. Payload files named `<object>.lock`, `<object>.deleted`, `<object>.ceased`, `.stat.json`, or `metadata.json` are ordinary user data. The mandatory `<object>.md` remains readable and writable; `.topsailai-data-write-*` remains reserved.

### Common errors

Every failure exits non-zero and prints one `error: ...` line to stderr, so a
script can rely on the exit code.

| Situation | Message |
|-----------|---------|
| `--object` omitted | `error: file read: --object <id> is required` |
| Unknown object id | `error: file read: metadata for "nope": object not found` |
| Missing file | `error: file read: object not found: file "notes/nope.md"` |
| `exists` without `name=path` | `error: file exists: expected name=path, got "notes/tail.md"; pass each check as name=path, for example: file exists design=notes/design.md --object <id>` |
| Invalid `--format` | `error: invalid --format "xml": must be yaml or json` |
| Invalid regex in `read-context` | `error: file read-context: invalid parameter: invalid pattern=[: invalid regular expression: ...` |
| `read` on a folder | `error: file read: read notes: is a directory` |
| Negative `read --seek` before the file start | `error: file read: invalid parameter: invalid seek=-99999: is before the start of the 129-byte file` |
| A writing command targets a folder | `error: file <command>: ... invalid argument: "notes" is a folder, only files can be written` |
| `read-around` line number is zero | `error: file read-around: invalid parameter: invalid line_number=0: must be a positive line number` |
| `read-around` line is beyond EOF | `error: file read-around: invalid line range: line number 999 is out of range (file has 2 lines)` |
| `insert` line number is zero | `error: file insert: invalid parameter: invalid line_num=0: must be >= 1` |
| `overwrite-lines` start number is zero | `error: file overwrite-lines: invalid parameter: invalid start_num=0: must be >= 1` |
| `size` on a folder | `error: file size: invalid parameter: invalid file_path="notes": is a folder, not a file` |
| `read-lines` start is greater than end | `error: file read-lines: invalid line range: start_num (5) > end_num (3)` |
| `read-files` without paths | `error: file read-files: expected at least 1 argument(s), got 0` |
| Competing writer holds the lock | `error: ... object is locked by another process` |
| `list` with unsupported sort | `error: file list: invalid parameter: invalid sort=...: must be name:asc or name:desc` |
| `list` with negative limit | `error: file list: invalid parameter: invalid limit=...: must be zero or positive` |
| `mv` destination exists | `error: file mv: ... destination file "..." already exists; pass --force to replace it` |
| `mv` on a folder | `error: file mv: ... is a folder, only files can be moved` |
| `mv` on the boundary Markdown | `error: file mv: ... marks the object boundary and cannot be moved or replaced` |
| `delete` on the boundary Markdown | `error: file delete: delete file: invalid argument: "<object>.md" marks the object boundary and cannot be deleted` |
| `delete` on a non-empty folder without recursion | `error: file delete: delete path: invalid argument: folder "notes" is not empty; pass -r or --recursive to delete it` |
| `delete` on the object root | `error: file delete: objectfs: cannot delete the object root` |
| Edit a binary target | `error: file write: binary content: "photo.png" looks like binary data; the file commands edit text only, use put to replace it or get to read it` |
| Binary replacement content | `error: file write: binary content: content looks like binary data; the file commands edit text only` |

A missing folder is not a command-level error for `list-dirs`: the folder is
reported with a single `Error: ...` entry and the command still exits `0`. An
unknown object follows the same per-item contract and reports its lookup error
under every requested folder key.

```
bin/topsailai-data file list-dirs nope --object demo
```

```text
nope:
    - 'Error: objectfs: folder "nope" does not exist in object "demo"'
```

### Writing content from standard input

The four content-writing subcommands (`write`, `append`, `overwrite-lines`,
`insert`) read redirected standard input when neither `--content` nor `--from`
is given. Piping content is therefore enough; no extra flag is required.

```
printf 'piped content\n' | bin/topsailai-data file write notes/from-stdin.md --object project--acme--billing
printf 'one more line\n' | bin/topsailai-data file append notes/log.md --object project--acme--billing
printf 'TWO\n' | bin/topsailai-data file overwrite-lines notes/design.md 2 --object project--acme--billing
printf 'inserted\n' | bin/topsailai-data file insert notes/design.md 5 --object project--acme--billing
```

The explicit `--from -` form keeps working and is equivalent:

```
printf 'dash content\n' | bin/topsailai-data file write notes/from-dash.md --object project--acme--billing --from -
```

Content sources are resolved in this order:

1. `--from <path>`, which reads a file.
2. `--from -`, which reads standard input.
3. An explicit `--content` value, including an explicitly empty value.
4. Redirected standard input when neither flag is given.
5. Empty content when standard input is an interactive terminal.

`--from` wins over `--content`, so a caller can pass a file without quoting its
text.

When `--from` is absent, an explicitly empty `--content ""` wins over piped
input, because an empty value is a real request: `overwrite-lines` with empty
content deletes the addressed line range. When standard input is an interactive
terminal and no content source is given, the content stays empty instead of
waiting, so an interactive invocation never hangs.

### Behaviour notes

- Content whose extension is not whitelisted is truncated at
  `TOPSAILAI_DATA_FILE_MAX_BYTES` (default `30000`) and the suffix
  ` ... (force to truncate)` is appended. Whitelisted extensions are returned
  in full.
- `TOPSAILAI_DATA_FILE_WHITE_LIST_NO_TRUNCATE_EXT` overrides the whitelist.
  Use `*` to disable truncation for every extension and `!*` to force it.
- `--seek` and `--size` count bytes, not characters. This differs from the
  Python file tool, which counts characters.
- `overwrite-lines` and `insert` print only a unified diff. Re-read the file
  before the next line edit because line numbers may have changed.
- `read-files`, `list-dirs`, and `exists` record a per-item failure instead of
  hiding the other items. A failed item appears as an `Error: ...` value and the
  command still exits `0`, so inspect the values rather than the exit code.
- `read-lines`, `read-around`, and `read-context` print their rows joined by a
  newline with no trailing newline, so chained output runs into the next line.
  Add `echo` when chaining commands in a terminal.
- `read` and `size` on a folder fail because the path is not a regular file.
  Use `list-dirs` to inspect a folder.
- `write --seek` past the end of a file appends instead of failing, and
  `read --seek` past the end returns empty output with exit `0`.
- `exists` requires `name=path` pairs. A bare path is rejected with
  `expected name=path` and the message shows the accepted form.
- `file` with no subcommand prints the subcommand list and exits `0`. `-h` or
  `--help` after a subcommand prints that subcommand's usage, behavior, and flag
  details together with the global target option.
- `mv` moves exactly one regular file and prints `OK`. It creates missing destination parents, refuses replacement unless `--force` is explicit, protects the root boundary Markdown, and records one object write. Folder and cross-object moves are not supported.
- `file list` returns immediate regular files only. It sorts before applying `--limit`, reports the pre-limit file count in `total`, and uses `--limit 0` for unlimited output.
- `delete` removes a file or empty folder and prints `OK`. A non-empty folder
  requires `-r` or `--recursive`. It always refuses the mandatory `<object>.md`
  boundary and object root. Empty parents are removed up to the object folder;
  use `delete <id>` to remove a whole object.

### Discovery inside an object

`list-dirs` lists the immediate entries of each named folder inside the object
and does not recurse, so each deeper level must be named explicitly:

```
bin/topsailai-data file list-dirs . --object project--acme--billing
bin/topsailai-data file list-dirs notes --object project--acme--billing
bin/topsailai-data file list-dirs notes/archive --object project--acme--billing
```

Real output for the first two commands:

```text
.:
    - notes
    - project--acme--billing.md
notes:
    - "2026"
    - AGENTS.md
    - design.md
```

`file list <folder>` reports only the immediate regular files in one folder.
Its `total` field is the folder's immediate file count before limiting; child
folders do not contribute. Use `--sort name:asc|name:desc` and `--limit n` for a
deterministic bounded result.

`exists` reports a boolean per named path and accepts files and folders alike.
`size` reports a byte count, and `read` returns content.

There is no recursive walk and no search-by-name command in the `file` group.
Recursive discovery with object-boundary detection belongs to `list` and
`search` in the object store, which scan the whole store rather than one
object. Content matching across one or more objects is the top-level
`search-content`, which opens only the `.md` payload files of the named objects
and reuses the `read-context` line matcher; the `file` group still searches one
file of one object. Content reading across one object is the top-level
`cat-content`, which prints its `.md` payload files with a bounded output.

### Folders and the AGENTS.md marker

Object storage has no meaningful empty folder: a folder becomes discoverable
only once it holds a file. Explicit `mkdirs` therefore seeds marker files.
Ordinary write commands create only the requested file; their implicit parent
folders become discoverable through that file and receive no marker.

`mkdirs` creates every missing level of the requested path and writes an
`AGENTS.md` marker into each level it creates:

```
bin/topsailai-data file mkdirs notes/2026 --object demo
bin/topsailai-data file list-dirs "" --object demo
bin/topsailai-data file read notes/2026/AGENTS.md --object demo
```

- A level that already exists is skipped, so an existing `AGENTS.md` is never
  overwritten and a populated folder receives no marker.
- The object root is never modified: `mkdirs .` and `mkdirs ""` succeed without
  writing a marker.
- The marker is written through the manager, so the object lock, the atomic
  replacement, and the write statistics apply exactly as for any other write.
- The absolute-path requirement of the original tool does not apply in object
  mode, because every path is already relative to the object folder.

`write`, `append`, `overwrite-lines`, and `insert` also create missing parent
folders, but those parents do not receive `AGENTS.md`. A write into a new folder
therefore succeeds without a separate `mkdirs` call and creates only the
requested file:

```
bin/topsailai-data file write deep/x/y.md --object demo --content "hi"
bin/topsailai-data file list-dirs deep --object demo
bin/topsailai-data file list-dirs deep/x --object demo
```

```text
deep:
    - x
deep/x:
    - y.md
```

Use `mkdirs` when the folder itself is the deliverable, and a plain write when
only the file matters. Markers belong only to explicit `mkdirs` results and are
ordinary actual data afterwards.
