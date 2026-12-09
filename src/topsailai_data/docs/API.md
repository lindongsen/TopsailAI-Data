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

This section describes the client. The server API below is unchanged: it still
requires the `Authorization` and `X-External-User-Id` headers on every data
request.

## Base URL

```
http://<server-address>:<port>/api/v1
```

Default server address: `127.0.0.1:8080`

## Response Format

All responses are JSON. Successful responses have the following structure:

```json
{
  "data": { ... },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

Error responses have the following structure:

```json
{
  "code": 1001,
  "message": "Error description",
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

## Error Codes

| HTTP Status | Error Code | Description |
|-------------|------------|-------------|
| 400 | 1001 | Invalid request (bad name, invalid tag, missing or invalid `x-external-user-id`) |
| 401 | 1002 | Unauthorized (missing or invalid token) |
| 404 | 1003 | Object not found |
| 409 | 1004 | Object already exists |
| 409 | 1005 | Object is locked |
| 413 | 1006 | Request body too large |
| 500 | 1007 | Internal server error |

## Endpoints

### Objects

#### List Objects

```
GET /api/v1/objects
```

Query parameters:
- `offset` (int): Pagination offset (default: 0)
- `limit` (int): Maximum number of objects (default: 1000)
- `tags` (string): Comma-separated list of tags to filter by
- `include_deleted` (bool): Include deleted objects (default: false)

Response:
```json
{
  "data": {
    "objects": [
      {
        "id": "object-name",
        "name": "object-name",
        "path": "2026/1208/1710/object-name",
        "description": "Object description",
        "tags": ["tag1", "tag2"],
        "status": "active",
        "schema_version": 2,
        "created_at": "2026-12-08T17:10:00Z",
        "updated_at": "2026-12-08T17:10:00Z",
        "data_ref": "2026/1208/1710/object-name"
      }
    ],
    "total": 1
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

#### Get Object

```
GET /api/v1/objects/{id}
```

Query parameters:
- `include_deleted` (bool): Include deleted objects (default: false)

Response:
```json
{
  "data": {
    "id": "object-name",
    "name": "object-name",
    "path": "2026/1208/1710/object-name",
    "description": "Object description",
    "tags": ["tag1", "tag2"],
    "status": "active",
    "schema_version": 2,
    "created_at": "2026-12-08T17:10:00Z",
    "updated_at": "2026-12-08T17:10:00Z",
    "data_ref": "2026/1208/1710/object-name"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

#### Create Object

```
POST /api/v1/objects
```

Request body (multipart/form-data):
- `name` (string): Object name (required)
- `description` (string): Object description (required)
- `tags` (string): Comma-separated list of tags (optional)
- `classify` (string): Slash-separated classify path (optional)
- `data` (file): Markdown content (required)

Response:
```json
{
  "data": {
    "id": "object-name",
    "name": "object-name",
    "path": "2026/1208/1710/object-name",
    "description": "Object description",
    "tags": ["tag1", "tag2"],
    "status": "active",
    "schema_version": 2,
    "created_at": "2026-12-08T17:10:00Z",
    "updated_at": "2026-12-08T17:10:00Z",
    "data_ref": "2026/1208/1710/object-name"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

#### Update Object

```
PUT /api/v1/objects/{id}
```

Request body (JSON):
```json
{
  "description": "New description"
}
```

Response:
```json
{
  "data": {
    "id": "object-name",
    "name": "object-name",
    "path": "2026/1208/1710/object-name",
    "description": "New description",
    "tags": ["tag1", "tag2"],
    "status": "active",
    "schema_version": 2,
    "created_at": "2026-12-08T17:10:00Z",
    "updated_at": "2026-12-08T17:15:00Z",
    "data_ref": "2026/1208/1710/object-name"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

#### Delete Object

```
DELETE /api/v1/objects/{id}
```

Response:
```json
{
  "data": {
    "message": "object deleted"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

#### Recover Object

```
POST /api/v1/objects/{id}/recover
```

Response:
```json
{
  "data": {
    "message": "object recovered"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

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
  "data": {
    "message": "object moved"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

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
  "data": {
    "message": "tag added"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

#### Remove Tag

```
DELETE /api/v1/objects/{id}/tags/{tag}
```

Response:
```json
{
  "data": {
    "message": "tag removed"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

### Search

#### Search Objects

```
GET /api/v1/search
```

Query parameters:
- `q` (string): Search query (required)
- `offset` (int): Pagination offset (default: 0)
- `limit` (int): Maximum number of objects (default: 1000)
- `include_deleted` (bool): Include deleted objects (default: false)

Response:
```json
{
  "data": {
    "objects": [
      {
        "id": "object-name",
        "name": "object-name",
        "path": "2026/1208/1710/object-name",
        "description": "Object description",
        "tags": ["tag1", "tag2"],
        "status": "active",
        "schema_version": 2,
        "created_at": "2026-12-08T17:10:00Z",
        "updated_at": "2026-12-08T17:10:00Z",
        "data_ref": "2026/1208/1710/object-name"
      }
    ],
    "total": 1
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

### Actual Data

#### Read File

```
GET /api/v1/objects/{id}/data/{path}
```

Response: Raw file content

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

A missing file returns `404` with the standard error envelope. Other failures
follow the error code mapping documented in the Error Codes section.

#### Write File

```
PUT /api/v1/objects/{id}/data/{path}
```

Request body: Raw file content

Response:
```json
{
  "data": {
    "message": "file written"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

#### Delete File

```
DELETE /api/v1/objects/{id}/data/{path}
```

Response:
```json
{
  "data": {
    "message": "file deleted"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

#### Read Archive

```
GET /api/v1/objects/{id}/archive
```

Response: Tar archive of object contents

#### Write Archive

```
PUT /api/v1/objects/{id}/archive
```

Request body: Tar archive

Response:
```json
{
  "data": {
    "message": "archive written"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

#### List Files

```
GET /api/v1/objects/{id}/files
```

Lists the payload file names of an object. This backs the remote
implementation of the `show` command's folder structure rendering.

Response:
```json
{
  "data": [
    "notes/a.md",
    "notes/b.md",
    "object.md"
  ],
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

A missing object returns `404` with the standard error envelope.

### Statistics

#### Get Object Statistics

```
GET /api/v1/objects/{id}/stat
```

Response:
```json
{
  "data": {
    "read_count": 10,
    "last_read_at": "2026-12-08T17:10:00Z",
    "write_count": 5,
    "last_written_at": "2026-12-08T17:15:00Z"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

#### Top Statistics

```
GET /api/v1/stat/top
```

Query parameters:
- `by` (string): Sort by `read`, `write`, or `last_read` (default: `read`)
- `order` (string): Sort order `asc` or `desc` (default: `desc`)
- `limit` (int): Maximum number of objects (default: 10)
- `status` (string): Filter by status `active`, `deleted`, `ceased`, or `all` (default: `active`)

Response:
```json
{
  "data": {
    "objects": [
      {
        "id": "object-name",
        "read_count": 10,
        "last_read_at": "2026-12-08T17:10:00Z",
        "write_count": 5,
        "last_written_at": "2026-12-08T17:15:00Z"
      }
    ]
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

### Garbage Collection

#### Run GC

```
POST /api/v1/gc
```

Request body (JSON):
```json
{
  "status": "creating|deleted|ceased",
  "dry_run": false
}
```

Response:
```json
{
  "data": {
    "message": "gc completed"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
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
  "data": {
    "message": "creating object cleaned up"
  },
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

A missing object returns `404` with the standard error envelope.

#### List Creating Objects

```
GET /api/v1/creating
```

Lists objects whose creation was interrupted, i.e. objects in the `creating`
status. This backs the remote implementation of the `gc --status creating`
command's candidate enumeration.

Response:
```json
{
  "data": [
    {
      "id": "half-made",
      "name": "half-made",
      "path": "2026/1208/1710/half-made",
      "status": "creating",
      "schema_version": 2
    }
  ],
  "request_id": "req_xxx",
  "timestamp": 1710000000000
}
```

## Client Sync Limitations

The `push`, `pull`, and `sync` CLI commands synchronize only the mandatory
`<id>.md` marker file of an object. They do not transfer the object's full
payload directory tree.

Concretely:

- `push <id>` reads the local object's `<id>.md` file and sends it to the
  server as the object's actual data. Any other files or subdirectories that
  exist inside the local object folder are **not** sent.
- `pull <id>` writes the server's `<id>.md` content into the local object.
  It does not recreate remote subdirectories or additional files.
- `sync <id>` applies the same marker-file-only rule in both directions.

This is a deliberate design decision, not a defect. The marker file is the
object's identity and primary content carrier; transferring the complete
payload tree would require archive-level endpoints and conflict-resolution
semantics that are out of scope for the current sync commands.

If you need to move a full payload tree between stores, use the archive
endpoints directly:

```
GET  /api/v1/objects/{id}/archive   # export the whole payload as tar
PUT  /api/v1/objects/{id}/archive   # replace the whole payload from tar
```

or the local equivalents `get-archive` and `put-archive`.

## Rate Limiting

The server does not implement rate limiting. Clients should implement their own rate limiting if needed.

## CORS

The server does not implement CORS. Clients should use a proxy if CORS is needed.

## Examples

### Create an Object

```bash
curl -X POST http://127.0.0.1:8080/api/v1/objects \
  -H "Authorization: Bearer your-token" \
  -H "X-External-User-Id: your-user-id" \
  -F "name=my-object" \
  -F "description=My object description" \
  -F "tags=tag1,tag2" \
  -F "data=@object.md"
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
4. **Request size limits**: The server enforces a request body size limit (default: 100MB) to prevent abuse.

## Versioning

The API is versioned under `/api/v1/`. Future versions will be available under `/api/v2/`, etc. Clients should use the versioned endpoint to ensure compatibility.