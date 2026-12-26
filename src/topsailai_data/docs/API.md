# topsailai-data HTTP API Documentation

This document describes the HTTP API for the topsailai-data server.

## Overview

The topsailai-data server exposes a REST API that allows remote clients to interact with the data store. The API is versioned under `/api/v1/`.

## Authentication

All data requests require authentication via a Bearer token. The token is set via the `TOPSAILAI_DATA_SERVER_TOKEN` environment variable on the server and must be provided in the `Authorization` header:

```
Authorization: Bearer <token>
```

Admission is fail-closed:

- If the server is started **without** a token, every data request is rejected with `401 Unauthorized`. There is no anonymous mode.
- If a token is configured, a request with a missing or invalid token is rejected with `401 Unauthorized`.
- The `GET /api/v1/health` endpoint is public and never requires a token.

The token is a global admission gate only. It does not select a space and carries no per-space permission; see Spaces below.

## Spaces (x-external-user-id)

Every data request must carry the `X-External-User-Id` header, which names the caller's space:

```
X-External-User-Id: <user-id>
```

- The header is **mandatory** on every data request. A missing or invalid value is rejected with `400 Bad Request` before any store is touched.
- A valid space id matches `[a-z0-9._-]{1,128}`, must not be `.` or contain `..`, and must not contain a path separator.
- Each space is an isolated store rooted at `{ROOT}/spaces/{user-id}/`. One caller can never list, read, or write another space's objects.
- The space selector is independent of the admission token: a valid token does not substitute for a space, and a space does not grant admission. The two are unrelated.
- The `GET /api/v1/health` endpoint is public and space-exempt.

## Client Target Selection

The CLI client separates *configuring* a server from *using* it. The
`TOPSAILAI_DATA_SERVER_URL`, `TOPSAILAI_DATA_SERVER_TOKEN`, and
`TOPSAILAI_DATA_SERVER_USER_ID` variables only describe the server. A command
operates on the local store unless it is given `-t/--target server`:

```
topsailai-data list                        # local store
topsailai-data -t server list              # remote server
topsailai-data --target server show demo   # remote server
```

- `-t/--target` accepts `local` or `server`; the default is `local`.
- Selecting `server` without `TOPSAILAI_DATA_SERVER_URL` fails instead of
  silently falling back to the local store.
- `serve`, `push`, `pull`, and `sync` always operate on the local store and
  reach the peer through `TOPSAILAI_DATA_SERVER_URL` themselves.

### Cloud-only mode

Cloud-only mode disables the local store, so the server is the only store and
`-t/--target` needs no value. It is off by default and is turned on by
`TOPSAILAI_DATA_CLOUD_ONLY` or by the global `--cloud-only` flag for one
invocation; `--cloud-only=false` turns it off for one invocation even when the
variable is set.

```
topsailai-data --cloud-only list            # remote server, no target flag
TOPSAILAI_DATA_CLOUD_ONLY=1 topsailai-data show demo
```

- With the mode on, the default target is `server`.
- An explicit `-t local` is refused with an error naming cloud-only mode; it is
  never redirected to the server.
- A missing `TOPSAILAI_DATA_SERVER_URL` fails closed, as it does for
  `-t server`.
- `serve`, `push`, `pull`, and `sync` need the local store and are refused with
  an error naming the command.
- No local store is created, opened, or audited, and `TOPSAILAI_DATA_ROOT` is
  ignored. Commands that touch only local files (`encrypt`, `decrypt` on local
  paths) and help keep working.

This section describes the client. The server API below is unchanged: it still
requires the `Authorization` and `X-External-User-Id` headers on every data
request.

## Base URL

```
http://<server-address>:<port>/api/v1
```

Default server address: `127.0.0.1:8080`

## Response Format

All responses are JSON. A successful response has exactly three fields:

```json
{
  "code": 0,
  "message": "success",
  "data": { ... }
}
```

`code` is the **number** `0` on success. `data` holds the payload and may be an
object, an array, or `null`.

An error response has exactly two fields, and `code` is a **string**:

```json
{
  "code": "object_not_found",
  "message": "metadata for \"nosuch\": object not found"
}
```

Two consequences follow, and both surprise a client written against a
"unified envelope" assumption:

- **`code` changes type.** It is the number `0` on success and a string on
  failure. Decode it into a type that accepts both, or branch on the HTTP status
  first.
- **There is no `request_id` and no `timestamp`.** Neither field is emitted by
  this server, so a client must not depend on them for correlation.

The error `code` is either a stable machine-readable identifier
(`object_not_found`, `missing_markdown`, `internal_error`) or the HTTP status
text (`Unauthorized`, `Bad Request`, `Conflict`, `Method Not Allowed`). The
stable identifiers come from the sentinel-error mapping; the status text is used
where a handler rejects a request directly. Branch on the HTTP status for
control flow and treat `code` as diagnostic detail.

### Field naming is not uniform

Object payloads serialize with **Go field names**, because the model struct
carries no JSON tags:

```json
{"ID":"apidemo","Name":"apidemo","Path":"2026/1209/1738/apidemo",
 "Description":"api demo","Tags":[],"Status":"active","SchemaVersion":2,
 "CreatedAt":"2026-12-09T17:38:33.818105247+08:00",
 "UpdatedAt":"2026-12-09T17:38:33.821420104+08:00",
 "DeletedAt":null,"CeasedAt":null,"DataRef":"2026/1209/1738/apidemo"}
```

Statistics payloads serialize with **snake_case** keys, because that struct does
carry JSON tags:

```json
{"schema_version":1,"read_count":0,"write_count":1,
 "last_written_at":"2026-12-09T17:38:33.822375994+08:00"}
```

Read the field names from the examples in each endpoint section rather than
assuming one convention applies everywhere.

## Error Codes

The HTTP status is the reliable signal. The `code` string is diagnostic.

| HTTP Status | `code` | Cause |
|-------------|--------|-------|
| 400 | `Bad Request` | Malformed request: invalid JSON body, missing or invalid `x-external-user-id`, missing object ID |
| 400 | `invalid_name` | Object name fails validation |
| 400 | `invalid_path` | A payload path is unsafe |
| 400 | `invalid_argument` | A file operation targets an invalid path type or protected boundary |
| 400 | `invalid_tag` | Tag fails validation |
| 400 | `missing_markdown` | The archive carries no `<object>.md` |
| 400 | `missing_description` | No description supplied and none extractable from frontmatter |
| 401 | `Unauthorized` | Missing or invalid token, or no token configured on the server |
| 404 | `object_not_found` | The object does not exist |
| 404 | `Not Found` | Unknown sub-action under `/objects/{id}/` |
| 404 | `tag_not_found` | The object does not carry the tag being removed |
| 405 | `Method Not Allowed` | The endpoint does not accept that HTTP method |
| 409 | `Conflict` | The destination already exists (create over an existing object) |
| 409 | `object_exists` | The object already exists |
| 409 | `object_locked` | Another writer holds the object lock |
| 409 | `version_conflict` | A transfer's `expected_updated_at` does not match the stored `UpdatedAt` |
| 409 | `object_not_active` | The operation requires `active` status |
| 413 | `Request Entity Too Large` | The request body exceeds the configured limit |
| 500 | `internal_error` | Unrecognized failure |

A create over an existing object answers `409` with the status text `Conflict`,
not the stable `object_exists`, because that handler rejects the request
directly. Both mean the same thing; do not match on one spelling only.

Removing a tag the object does not carry answers `404` with `tag_not_found`, so
a caller can tell a missing tag from a server fault.

## Endpoints

### Route Table

Every route the server registers. A path not listed here returns `404` with
`code` `Not Found`.

| Method | Path | Purpose |
|--------|------|---------|
| GET | `/api/v1/health` | Liveness probe. Public: no token, no space header. |
| GET | `/api/v1/objects` | List active objects. |
| POST | `/api/v1/objects` | Create an object. |
| GET | `/api/v1/objects/{id}` | Get one object. |
| PUT | `/api/v1/objects/{id}` | Update the description. |
| DELETE | `/api/v1/objects/{id}` | Soft-delete: `active` → `deleted`. |
| POST | `/api/v1/objects/{id}/delete` | Finalize: `deleted` → `ceased`, payload removed. |
| POST | `/api/v1/objects/{id}/restore` | Recover: `deleted` → `active`. |
| POST | `/api/v1/objects/{id}/move` | Move to a new classify path. |
| POST | `/api/v1/objects/{id}/tags` | Add a tag. |
| DELETE | `/api/v1/objects/{id}/tags?tag=<tag>` | Remove a tag. |
| GET | `/api/v1/objects/{id}/data/{path}` | Read one payload file. |
| HEAD | `/api/v1/objects/{id}/data/{path}` | Report size and directory flag in headers. |
| PUT | `/api/v1/objects/{id}/data/{path}` | Create one payload file; `overwrite=true` permits replacement. |
| DELETE | `/api/v1/objects/{id}/data/{path}` | Remove a file or empty folder; `recursive=true` permits a non-empty folder. |
| GET | `/api/v1/objects/{id}/archive` | Export the payload as a tar stream. |
| PUT | `/api/v1/objects/{id}/archive` | Replace the payload from a tar stream. |
| POST | `/api/v1/objects/{id}/transfer` | Replace payload, description, and the whole tag set in one request under a version precondition. |
| GET | `/api/v1/objects/{id}/files` | List payload file names. |
| POST | `/api/v1/objects/{id}/files/move` | Move or rename one payload file atomically within the object. |
| GET | `/api/v1/objects/{id}/stat` | Read one object's usage statistics. |
| POST | `/api/v1/objects/{id}/cleanup` | Remove a `creating` object. |
| GET | `/api/v1/search?q=` | Search by name, tag, or classify path. |
| GET | `/api/v1/stats?by=&order=&limit=` | Rank objects by usage. |
| POST | `/api/v1/gc?force=` | Sweep ceased objects. |
| GET | `/api/v1/creating` | List `creating` objects. |
| GET | `/api/v1/deleted` | List `deleted` objects. |

Three routes are easy to get wrong, because a plausible spelling does not exist:

- Recovery is `/restore`, not `/recover`.
- Tag removal takes `?tag=`, not a `/tags/{tag}` path segment.
- Top statistics is `/stats`, not `/stats/top`.

### Objects

#### List Objects

```
GET /api/v1/objects
```

Query parameters:
- `offset` (int): Pagination offset (default: 0)
- `limit` (int): Maximum number of objects (default: 1000)
- `tags` (string): Comma-separated list of tags to filter by. Multiple tags are
  combined with AND.
- `include_deleted` (bool): Include `deleted` and `ceased` objects. Defaults to
  `false`, so the default read path returns active objects only. Accepts `1`,
  `true`, `yes`, or `on` for true and `0`, `false`, `no`, or `off` for false,
  case-insensitively; any other value selects the default.

Response. `data` is a **plain array**, not an object with `objects` and `total`:

```json
{
  "code": 0,
  "message": "success",
  "data": [
    {
      "ID": "object-name",
      "Name": "object-name",
      "Path": "2026/1209/1738/object-name",
      "Description": "Object description",
      "Tags": ["tag1", "tag2"],
      "Status": "active",
      "SchemaVersion": 2,
      "CreatedAt": "2026-12-09T17:38:33.818105247+08:00",
      "UpdatedAt": "2026-12-09T17:38:33.821420104+08:00",
      "DeletedAt": null,
      "CeasedAt": null,
      "DataRef": "2026/1209/1738/object-name"
    }
  ]
}
```

There is no total count in the response. To page, keep requesting with an
increasing `offset` until an empty array comes back.

#### Get Object

```
GET /api/v1/objects/{id}
```

Query parameters:
- `include_deleted` (bool): Include a `deleted` or `ceased` object. Defaults to
  `false`, so a non-active object returns `404` unless the caller opts in. The
  CLI's `show` command always opts in, which is what makes a soft-deleted record
  inspectable and therefore recoverable on a server target.

Response. `data` is the object record, using Go field names:

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "ID": "object-name",
    "Name": "object-name",
    "Path": "2026/1209/1738/object-name",
    "Description": "Object description",
    "Tags": ["tag1", "tag2"],
    "Status": "active",
    "SchemaVersion": 2,
    "CreatedAt": "2026-12-09T17:38:33.818105247+08:00",
    "UpdatedAt": "2026-12-09T17:38:33.821420104+08:00",
    "DeletedAt": null,
    "CeasedAt": null,
    "DataRef": "2026/1209/1738/object-name"
  }
}
```

A missing object returns `404` with `code` `object_not_found`.

#### Create Object

```
POST /api/v1/objects
```

Request body is **JSON**, not `multipart/form-data`. A multipart request is
rejected with `400 invalid request body`.

```json
{
  "name": "object-name",
  "description": "Object description",
  "tags": ["tag1", "tag2"],
  "classify": ["projects", "demo"],
  "data": "<base64-encoded tar archive>"
}
```

| Field | Type | Required | Meaning |
|-------|------|----------|---------|
| `name` | string | yes | Object name. It must also appear as `<name>.md` inside the archive. |
| `description` | string | yes | Object description. When omitted, the server tries the `description` field in the archive's `<name>.md` frontmatter. |
| `tags` | array of string | no | Object tags. |
| `classify` | array of string | no | Classify directories inserted after the time prefix. |
| `data` | string | yes | **Base64-encoded tar archive** of the object folder. It is not Markdown text. |
| `updated_at` | string | no | RFC3339 timestamp published as the object's `UpdatedAt`. When omitted the server uses its own clock. A transfer client sets it to the source timestamp so both sides compare equal afterwards. An unparsable value is rejected with `400 invalid updated_at: must be RFC3339`. |

`data` is a `[]byte` field, so Go's JSON decoder expects a base64 string. Three
different failures are possible, and they are not interchangeable:

| Sent | Status | `code` | Message |
|------|--------|--------|---------|
| Raw Markdown, not valid base64 | `400` | `Bad Request` | `invalid request body` |
| Valid base64 that is not a tar stream | `500` | `internal_error` | `parse archive: unexpected EOF` |
| Valid tar without `<name>.md` | `400` | `missing_markdown` | `markdown content is required: archive must contain <name>.md` |

The first case fails in JSON decoding, before the archive is ever parsed, so it
is a `400`. Only a payload that decodes as base64 but not as tar reaches the
archive parser and produces the `500`.

Build the archive and encode it:

```bash
mkdir -p pack
printf '# object-name\n\nbody\n' > pack/object-name.md
tar -cf object.tar -C pack object-name.md
base64 -w0 object.tar > object.b64
```

Then post it:

```bash
curl -s -X POST http://127.0.0.1:8080/api/v1/objects \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-External-User-Id: alice" \
  -H "Content-Type: application/json" \
  -d "{\"name\":\"object-name\",\"description\":\"Object description\",\"data\":\"$(cat object.b64)\"}"
```

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "ID": "object-name",
    "Name": "object-name",
    "Path": "2026/1209/1738/object-name",
    "Description": "Object description",
    "Tags": [],
    "Status": "active",
    "SchemaVersion": 2,
    "CreatedAt": "2026-12-09T17:38:33.818105247+08:00",
    "UpdatedAt": "2026-12-09T17:38:33.821420104+08:00",
    "DeletedAt": null,
    "CeasedAt": null,
    "DataRef": "2026/1209/1738/object-name"
  }
}
```

Creating over an existing object answers `409` with `code` `Conflict`.

#### Update Object

```
PUT /api/v1/objects/{id}
```

Request body (JSON):

```json
{
  "description": "New description",
  "updated_at": "2026-12-09T17:44:06.65347743+08:00"
}
```

| Field | Type | Required | Meaning |
|-------|------|----------|---------|
| `description` | string | no | New description. An empty string clears it. |
| `updated_at` | string | no | RFC3339 timestamp published as the object's `UpdatedAt`. When omitted the server uses its own clock. An unparsable value is rejected with `400 invalid updated_at: must be RFC3339`. |

Response. `data` is the full updated object record:

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "ID": "object-name",
    "Name": "object-name",
    "Path": "2026/1209/1744/object-name",
    "Description": "New description",
    "Tags": ["tag1", "tag2"],
    "Status": "active",
    "SchemaVersion": 2,
    "CreatedAt": "2026-12-09T17:44:06.65347743+08:00",
    "UpdatedAt": "2026-12-09T17:44:06.681955175+08:00",
    "DeletedAt": null,
    "CeasedAt": null,
    "DataRef": "2026/1209/1744/object-name"
  }
}
```

#### Delete Object

```
DELETE /api/v1/objects/{id}
```

Soft-deletes an active object: the status becomes `deleted` and the payload is
retained. Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

To finalize a `deleted` object, i.e. remove its payload and move it to
`ceased`, call `POST /api/v1/objects/{id}/delete` instead.

#### Recover Object

```
POST /api/v1/objects/{id}/restore
```

The route is `/restore`, **not** `/recover`; the latter returns `404` with
`code` `Not Found` and message `unknown action`.

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

Restoring an object that is not `deleted` returns `409` with `code`
`object_exists`.

#### Move Object

```
POST /api/v1/objects/{id}/move
```

Request body (JSON):

```json
{
  "classify": ["new", "classify", "path"]
}
```

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

The object's `ID` and `Name` do not change; only `Path` and `DataRef` gain the
new classify directories.

### Tags

#### Add Tag

```
POST /api/v1/objects/{id}/tags
```

Request body (JSON):

```json
{
  "tag": "new-tag"
}
```

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

#### Remove Tag

```
DELETE /api/v1/objects/{id}/tags?tag=<tag>
```

The tag is a **query parameter**, not a path segment. `DELETE
/api/v1/objects/{id}/tags/{tag}` does not match any route and returns `404`.

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

Removing a tag the object does not carry returns `404` with `code`
`tag_not_found` and message `tag not found: tag "<tag>" not found`, so a caller
can tell a missing tag from a server fault.

### Search

#### Search Objects

```
GET /api/v1/search
```

Query parameters:
- `q` (string): Search query (required). Use `|` for OR logic.
- `offset` (int): Pagination offset (default: 0)
- `limit` (int): Maximum number of objects (default: 1000)
- `include_deleted` (bool): Include `deleted` and `ceased` objects. Defaults to
  `false`, matching the list endpoint. This backs the CLI's
  `search --include-deleted` flag.

Response. `data` is a **plain array**, not an object with `objects` and `total`:

```json
{
  "code": 0,
  "message": "success",
  "data": [
    {
      "ID": "object-name",
      "Name": "object-name",
      "Path": "2026/1209/1744/mv/here/object-name",
      "Description": "Object description",
      "Tags": ["tag1", "tag2"],
      "Status": "active",
      "SchemaVersion": 2,
      "CreatedAt": "2026-12-09T17:44:06.65347743+08:00",
      "UpdatedAt": "2026-12-09T17:44:06.743605059+08:00",
      "DeletedAt": null,
      "CeasedAt": null,
      "DataRef": "2026/1209/1744/mv/here/object-name"
    }
  ]
}
```

A missing `q` returns `400` with `code` `Bad Request` and message
`query required`. No match returns `{"code":0,"message":"success","data":[]}`.

### Actual Data

#### Read File

```
GET /api/v1/objects/{id}/data/{path}
```

`{path}` is the file name **inside the object**, not a local destination. The
response body is the raw file content, so a client that wants a local copy
writes the response to a file itself. The CLI's `get <id> <object-file>` command
mirrors this: its second argument names the file inside the object and text
content goes to stdout, or to a local file when `--out` is given. Binary content
is refused on stdout and requires `--out`.

A path that is not a file inside the object returns `404` with
`object_not_found`. An absolute path is rejected as an invalid argument.

With `?quiet=1` the read is answered without recording a read statistic on the
object. The CLI uses this for its read-only inspection command `cat-content`, so
inspecting content does not inflate usage counters. The default (no `quiet`)
keeps the historical counting behaviour used by `show` and `get`.

Response: Raw file content

The CLI's internal `search-content` scan adds `track_read=false`; this suppresses
usage-stat updates for that discovery scan only. Ordinary clients omit it, and
ordinary reads continue to increment `read_count`.

#### Stat File (HEAD)

```
HEAD /api/v1/objects/{id}/data/{path}
```

Reports the file's metadata without streaming the body. The response carries
no body; the information is returned in response headers:

| Header | Type | Description |
|--------|------|-------------|
| `X-File-Size` | integer (decimal string) | File size in bytes. |
| `X-Is-Dir` | boolean (`true`/`false`) | Whether the path addresses a directory. |

A failed HEAD response cannot carry the standard JSON error body. It therefore
returns the same machine-readable error metadata in headers:

| Header | Type | Description |
|--------|------|-------------|
| `X-Topsailai-Error-Code` | string | Stable error code from the standard error envelope. |
| `X-Topsailai-Error-Message` | string | Detailed error message from the standard error envelope. |

A missing object and a missing file both return `404`, but the detailed message
preserves which lookup failed. Other failures follow the error code mapping
documented in the Error Codes section.

#### Write File

```
PUT /api/v1/objects/{id}/data/{path}
```

Request body: Raw file content

Optional query parameters:

- `overwrite` (boolean): permit a whole-file request to replace an existing
  destination. The default is `false`, which returns `409 Conflict` and leaves
  the existing bytes unchanged. It does not apply to append or positional edits.
- `append` (boolean): append the request body through the same manager operation
  used locally. It is mutually exclusive with `seek`.
- `seek` (integer): apply a positional write at this byte offset; negative
  values count from the end using the same semantics as the local file command.
- `insert` (boolean): with `seek`, insert rather than overwrite. The server
  delegates this operation to the same manager and adapter path used locally,
  so the mutation is applied exactly once under object custody.

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

#### Delete File

```
DELETE /api/v1/objects/{id}/data/{path}
```

Optional query parameter `recursive=true` permits deletion of a non-empty
folder. Without it, files and empty folders are removed, while a non-empty
folder returns `400 Bad Request` without deleting descendants. The object root
and mandatory root Markdown remain protected.

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

#### Read Archive

```
GET /api/v1/objects/{id}/archive
```

Response: Tar archive of object contents

The CLI's `sync` content comparison adds `track_read=false` so comparing two
copies does not record a read statistic; ordinary callers omit it and retain
normal read-stat behavior.

#### Write Archive

```
PUT /api/v1/objects/{id}/archive
```

Request body: Tar archive. The archive must end with the standard tar trailer
(two zero blocks); a stream that ends without it is rejected with `400` and the
previous payload stays intact.

The write is atomic at the payload level: the server extracts the archive into a
reserved staging directory beside the object directory, verifies the mandatory
Markdown, and publishes the staged directory by rename only after the whole
stream has arrived. A client timeout, a truncated upload, or a missing mandatory
Markdown leaves the previous payload unchanged, so a retry is safe.

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

#### Transfer Object

```
POST /api/v1/objects/{id}/transfer
```

Request body: JSON carrying the payload archive as base64, the description, the
whole tag set, and the version precondition.

```json
{
  "expected_updated_at": "2026-12-26T10:00:00Z",
  "updated_at": "2026-12-26T10:05:00Z",
  "description": "new description",
  "tags": ["alpha", "beta"],
  "archive": "<base64 tar archive>",
  "allow_destructive": false
}
```

`expected_updated_at` is the destination `UpdatedAt` the caller observed. When
the stored timestamp differs the request is refused with `409` and `code`
`version_conflict`, and nothing is written. Omit it to transfer unconditionally.
`updated_at` is the timestamp the destination should publish; omit it to keep
the current one. `archive` is required and must end with the standard tar
trailer. `allow_destructive` is false by default. Set it only after reviewing the
client's data-diff report when the replacement intentionally crosses the bulk
deletion threshold.

Before an existing transfer, the client reports added, hash-inferred renamed,
modified, and deleted files plus file-count and byte totals. Deleting at least
10 files and at least 25 percent of the destination is refused unless the caller
explicitly uses `--force`. When automatic Git auditing is enabled, the destination Git scope must also be
clean: a local shared repository checks this object's payload and metadata
paths, while a server space checks its dedicated repository.

The payload, the description, and the whole tag set are published under one
exclusive object custody, so two concurrent transfers cannot interleave one
writer's payload with another writer's description or tags. The tag set is
replaced as a single operation rather than by removing and adding tags one at a
time. The payload write keeps the atomic staging-and-rename behavior of
`PUT /api/v1/objects/{id}/archive`.

Response: the updated object.

```json
{
  "code": 0,
  "message": "success",
  "data": { "id": "example", "description": "new description", "tags": ["alpha", "beta"] }
}
```

#### List Files

```
GET /api/v1/objects/{id}/files
```

Lists the payload file names of an object. This backs the remote
implementation of the `show` command's folder structure rendering, and the
`cat-content` command's markdown file discovery. The CLI's internal
`search-content` scan adds `track_read=false` (ordinary callers omit it and
retain normal read-stat behavior), and `cat-content` sends `?quiet=1`; in both
cases the listing is answered without recording a read statistic.

Response. `data` is a plain array of relative paths:

```json
{
  "code": 0,
  "message": "success",
  "data": [
    "notes/a.md",
    "notes/b.md",
    "object.md"
  ]
}
```

A missing object returns `404` with `code` `object_not_found`.

#### Move File

```text
POST /api/v1/objects/{id}/files/move
```

Request body (JSON):

```json
{
  "source": "ledger/open/entry.md",
  "destination": "ledger/done/entry.md",
  "overwrite": false
}
```

The source and destination are paths inside the same object. The server performs
the relocation as one manager mutation under the object's write lock, creates
missing destination parents, updates `UpdatedAt`, and records one write. It
refuses folders, the object root, the mandatory root `<object>.md`, traversal,
reserved temporary names, and a source equal to the destination. An existing
destination returns `409` unless `overwrite` is `true`; a missing source returns
`404`. The endpoint never falls back to a client-side read/write/delete sequence.

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

### Statistics

#### Get Object Statistics

```
GET /api/v1/objects/{id}/stat
```

Response. The statistics payload uses **snake_case** keys, unlike the object
payload:

```json
{
  "code": 0,
  "message": "success",
  "data": {
    "schema_version": 1,
    "read_count": 5,
    "last_read_at": "2026-12-09T17:44:20.762516997+08:00",
    "write_count": 4,
    "last_written_at": "2026-12-09T17:44:20.840558003+08:00"
  }
}
```

`last_read_at` is omitted when the object has never been read.

#### Top Statistics

```
GET /api/v1/stats
```

The route is `/stats`, **not** `/stats/top`; the latter returns `404`.

Query parameters:
- `by` (string): Sort by `read`, `write`, or `last_read` (default: `read`)
- `order` (string): Sort order `asc` or `desc` (default: `desc`)
- `limit` (int): Maximum number of objects (default: 10)

There is **no** `status` parameter. The endpoint ranks active objects only.

Response. `data` is a plain array, and each entry nests the statistics under a
`Stat` key next to the object's `ID` and `Name`:

```json
{
  "code": 0,
  "message": "success",
  "data": [
    {
      "ID": "object-name",
      "Name": "object-name",
      "Stat": {
        "schema_version": 1,
        "read_count": 5,
        "last_read_at": "2026-12-09T17:44:20.762516997+08:00",
        "write_count": 4,
        "last_written_at": "2026-12-09T17:44:20.840558003+08:00"
      }
    }
  ]
}
```

### Garbage Collection

#### Run GC

```
POST /api/v1/gc
```

Query parameters:
- `force` (bool): When `true`, ceased objects are removed immediately, ignoring
  the retention window. Any other value, including an absent parameter, honours
  `TOPSAILAI_DATA_CEASED_RETENTION_DAYS`.

The endpoint takes **no request body**. A body is rejected with `400` and the
message `gc takes no request body; use ?force=true to ignore the retention
window`, so a caller that sends `{"status":"ceased"}` expecting a status filter
learns immediately that the filter does not exist here. Status selection is a
client-side concern: the CLI's `gc --status` flag decides which objects it
enumerates and which endpoints it calls, and this endpoint only performs the
ceased-object sweep.

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

#### Cleanup Creating Object

```
POST /api/v1/objects/{id}/cleanup
```

Removes a `creating` object and its partial payload. This backs the remote
implementation of the `gc --status creating` command. `DELETE` is also
accepted as an equivalent spelling.

Response:

```json
{
  "code": 0,
  "message": "success",
  "data": null
}
```

A missing object returns `404` with `code` `object_not_found`. An object that is
not in `creating` status returns `409` with `code` `object_not_active` and
message `object is not active: object <id> is <status>, expected creating`.

#### List Creating Objects

```
GET /api/v1/creating
```

Lists objects whose creation was interrupted, i.e. objects in the `creating`
status. This backs the remote implementation of the `gc --status creating`
command's candidate enumeration.

Response. `data` is a plain array of full object records, using the same Go
field names as every other object payload:

```json
{
  "code": 0,
  "message": "success",
  "data": [
    {
      "ID": "half-made",
      "Name": "half-made",
      "Path": "2026/1208/1710/half-made",
      "Description": "",
      "Tags": [],
      "Status": "creating",
      "SchemaVersion": 2,
      "CreatedAt": "2026-12-08T17:10:00.000000000+08:00",
      "UpdatedAt": "2026-12-08T17:10:00.000000000+08:00",
      "DeletedAt": null,
      "CeasedAt": null,
      "DataRef": "2026/1208/1710/half-made"
    }
  ]
}
```

An empty result is `{"code":0,"message":"success","data":[]}`.

#### List Deleted Objects

```
GET /api/v1/deleted
```

Lists objects in the `deleted` status, i.e. objects that were soft-deleted and
are awaiting finalization. This backs the remote implementation of the
`gc --status deleted` command's candidate enumeration.

A dedicated endpoint exists instead of a client-side filter over
`GET /api/v1/objects?include_deleted=true` because the list endpoint paginates
with a default `limit` of 1000. Filtering one truncated page would silently miss
deleted records on a large store, and a missed record is a payload that can
never be collected.

Response. `data` is a plain array of full object records, using the same Go
field names as every other object payload:

```json
{
  "code": 0,
  "message": "success",
  "data": [
    {
      "ID": "soft-deleted",
      "Name": "soft-deleted",
      "Path": "2026/1211/1200/soft-deleted",
      "Description": "",
      "Tags": [],
      "Status": "deleted",
      "SchemaVersion": 2,
      "CreatedAt": "2026-12-11T12:00:00.000000000+08:00",
      "UpdatedAt": "2026-12-11T12:05:00.000000000+08:00",
      "DeletedAt": "2026-12-11T12:05:00.000000000+08:00",
      "CeasedAt": null,
      "DataRef": "2026/1211/1200/soft-deleted"
    }
  ]
}
```

An empty result is `{"code":0,"message":"success","data":[]}`. A non-`GET`
method returns `405` with `code` `Method Not Allowed`.

## Client Sync Semantics

The `push`, `pull`, and `sync` CLI commands transfer the complete payload tar
archive, the description, the tags, and the classify path. Additional files and
subdirectories therefore arrive with the mandatory `<id>.md` file.

Usage statistics and `CreatedAt` are not transferred. A newly created
destination gets its own creation time and time prefix, while retaining the
source classify directories. An existing destination is updated in place and
keeps its current path. Transfers publish the source `UpdatedAt`, making an
immediate repeat a no-op.

Before replacing an existing destination, all three commands print a complete
manifest summary. A replacement that deletes at least 10 files and at least 25
percent of the destination fails unless the caller repeats it with `--force`.
The same guard applies after `sync` chooses a direction from timestamps, so a
newer but incomplete copy cannot silently replace a populated copy. A dry run
prints the report without writing.

When both timestamps are exactly equal, `sync` compares the description, the tag
set, and a canonical digest of the payload archive instead of trusting the
timestamp alone, because a content change can leave `UpdatedAt` unchanged. A
difference pushes the local copy to the server; only matching content reports
`already synchronized` and changes nothing. `push` and `pull` remain
timestamp-only.

An existing destination is replaced by one `POST /api/v1/objects/{id}/transfer`
request that carries the payload archive, the description, and the whole tag set
under one exclusive object custody and one version precondition, so two
concurrent transfers cannot interleave one writer's payload with another
writer's description or tags. The precondition is the destination `UpdatedAt`
the caller observed; a mismatch answers `409 version_conflict` and writes
nothing. The client repeats the whole decision with bounded exponential backoff
(five attempts, 20 ms base) on `version_conflict` and `object_locked`,
re-reading both sides before each attempt, so two concurrent syncs converge
instead of one failing. A refusal that is neither of those is final and is
reported at once. The three writes are still not one transaction: a crash
between them leaves the new payload beside the previous description.

## Rate Limiting

The server does not implement rate limiting. Clients should implement their own rate limiting if needed.

## CORS

The server does not implement CORS. Clients should use a proxy if CORS is needed.

## Examples

### Create an Object

`data` must be a base64-encoded tar archive, and the request is JSON:

```bash
mkdir -p pack
printf '# my-object\n\nbody\n' > pack/my-object.md
tar -cf object.tar -C pack my-object.md
base64 -w0 object.tar > object.b64

curl -X POST http://127.0.0.1:8080/api/v1/objects \
  -H "Authorization: Bearer your-token" \
  -H "X-External-User-Id: your-user-id" \
  -H "Content-Type: application/json" \
  -d "{\"name\":\"my-object\",\"description\":\"My object description\",\"tags\":[\"tag1\",\"tag2\"],\"data\":\"$(cat object.b64)\"}"
```

### List Objects

```bash
curl http://127.0.0.1:8080/api/v1/objects \
  -H "Authorization: Bearer your-token" \
  -H "X-External-User-Id: your-user-id"
```

### Get Object

```bash
curl http://127.0.0.1:8080/api/v1/objects/my-object \
  -H "Authorization: Bearer your-token" \
  -H "X-External-User-Id: your-user-id"
```

### Search Objects

```bash
curl "http://127.0.0.1:8080/api/v1/search?q=my-query" \
  -H "Authorization: Bearer your-token" \
  -H "X-External-User-Id: your-user-id"
```

### Read File

```bash
curl http://127.0.0.1:8080/api/v1/objects/my-object/data/object.md \
  -H "Authorization: Bearer your-token" \
  -H "X-External-User-Id: your-user-id"
```

### Write File

```bash
curl -X PUT http://127.0.0.1:8080/api/v1/objects/my-object/data/notes.md \
  -H "Authorization: Bearer your-token" \
  -H "X-External-User-Id: your-user-id" \
  -H "Content-Type: text/plain" \
  -d "File content"
```

## Security Considerations

1. **Always use HTTPS in production**: The server should be run behind a reverse proxy that provides TLS termination.
2. **Token security**: Keep the `TOPSAILAI_DATA_SERVER_TOKEN` secret and rotate it regularly.
3. **Network isolation**: Run the server on a private network or use firewall rules to restrict access.
4. **Request size limits**: The server enforces a request body size limit. The default is **32 MB**, set by `--max-body` or `TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES`. The value is converted to whole megabytes, so a byte value below 1048576 becomes 0 MB and every request carrying a body is rejected with `413`.

## Versioning

The API has no version negotiation. The path prefix `/api/v1` is fixed, and a
breaking change to a payload shape or a route is made in place rather than
introduced as `/api/v2`. Clients should therefore treat the response envelope
and the route table as the contract and re-verify them against a running server
after an upgrade, because a field rename or a route move is not announced by a
version bump.
