---
name: topsailai-data-server
author: DawsonLin
description: |
  Skill for running and operating the topsailai-data HTTP server: starting it,
  configuring its listen address, token, and body limit, understanding its
  fail-closed authentication, routing callers into isolated spaces, deploying
  it in a container, and inspecting its health and logs.

  Trigger this skill whenever the user wants to start, configure, deploy,
  monitor, or troubleshoot the topsailai-data server itself, rather than
  operate data objects through a client. Typical intents:
  - "start the topsailai-data server"
  - "what port does the server listen on" / "change the listen address"
  - "set or rotate the server token"
  - "why does every request return 401"
  - "why does every request return 400 about x-external-user-id"
  - "how do spaces work" / "isolate callers into separate stores"
  - "deploy the server in docker" / "build the server image"
  - "is the server healthy" / "check the health endpoint"
  - "the server rejects large uploads" / "raise the body limit"
  - "where does the server keep its data"

  This skill covers the server side only. To create, read, update, delete,
  search, tag, move, or garbage-collect objects, and to push or pull objects
  between a local store and a server, use the `topsailai-data` skill instead.
  That skill documents the client commands; this one documents the process
  that answers them.
---

# topsailai-data-server

## When to use

Use this skill when the subject is the **server process**: how it starts, what
it listens on, how it authenticates callers, how it isolates them, how it is
packaged, and how to tell whether it is healthy.

Use the `topsailai-data` skill instead when the subject is **data**: creating
objects, reading files, tagging, searching, lifecycle, and the `push`/`pull`/
`sync` client commands.

The two skills describe one binary. `topsailai-data serve` turns it into a
server; every other subcommand is a client of either the local store or a
server.

## Starting the server

`serve` starts an HTTP server that exposes the local store over a REST API. It
runs in the foreground and stops on Ctrl+C or SIGTERM.

```
bin/topsailai-data serve --addr 127.0.0.1:8080 --token <secret>
```

| Flag | Default | Meaning |
|------|---------|---------|
| `--addr` | `TOPSAILAI_DATA_SERVER_ADDR`, else `127.0.0.1:8080` | Listen address as `host:port`. |
| `--token` | `TOPSAILAI_DATA_SERVER_TOKEN`, else empty | Shared secret every data request must present. |
| `--max-body` | `TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES`, else 32 | Request body limit in whole megabytes. |

An explicit flag overrides its environment default. The store the server
exposes is the local store under `TOPSAILAI_DATA_ROOT`, so the server and a
local client share one directory when they run on the same host.

`serve` always uses the local store. `-t/--target` has no effect on it, and its
help says so rather than advertising the flag.

## Authentication is fail-closed

The server has **no anonymous mode**. When no token is configured, every data
request is rejected with `401`; only the health endpoint stays reachable.

```
# no token configured: every data request fails
bin/topsailai-data serve --addr 127.0.0.1:8080
```

```
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:8080/api/v1/objects
401
```

```
curl -s http://127.0.0.1:8080/api/v1/health
{"code":0,"message":"success","data":{"status":"ok"},...}
```

Always set a token for any deployment, including a container on a private
network. A server that starts without one is not open by accident; it is
closed, and every caller fails.

A caller presents the token as a Bearer token in the `Authorization` header.
A wrong or missing token produces `401` with `invalid token` or
`missing authorization header`.

The token is a **global admission gate**. It is unrelated to the space
selector described below: the token decides whether a caller is admitted at
all, and the space id decides which store that admitted caller operates on.

## Spaces: isolating callers

A server can serve several isolated stores at once. Each caller sends an
`X-External-User-Id` header, and the server routes the request to that
caller's own store under `{ROOT}/spaces/{user-id}/`.

```
curl -s -H "Authorization: Bearer $TOKEN" \
     -H "X-External-User-Id: alice" \
     http://127.0.0.1:8080/api/v1/objects
```

- The header is **required** for data requests. Without it the server answers
  `400 Bad Request: a valid x-external-user-id header is required`.
- The space id must match `[a-z0-9._-]{1,128}`, with no `..` and no path
  separators. A value that fails the check is rejected rather than sanitized.
- Spaces are isolated: an object created by one space id is invisible to
  another, and a request cannot reach across spaces.
- The health endpoint needs neither the token nor the space id.

Because the space id is part of the request, one server process can host many
independent stores without one caller seeing another's data. The isolation is
enforced by routing, not by filesystem permissions, so it protects against
mistakes and misrouting, not against a caller who already holds the token and
deliberately names another space id. Treat the token as the trust boundary.

## Request body limit

`--max-body` is expressed in **whole megabytes**. The environment variable
`TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES` is expressed in bytes and is converted
by integer division, so a value below `1048576` becomes `0` MB and the server
then rejects every request that carries a body.

```
# 32 MiB, the default
TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES=33554432 bin/topsailai-data serve --token <secret>

# 64 MiB
bin/topsailai-data serve --token <secret> --max-body 64
```

A request larger than the limit fails before the handler runs, so a client
sees a rejection rather than a partial write. Raise the limit deliberately;
do not set a byte value below one megabyte expecting it to mean "small".

## Endpoints

The server exposes a small REST surface under `/api/v1/`. Every route it
registers is listed below; a path not listed returns `404`.

| Method | Path | Purpose |
|--------|------|---------|
| GET | `/api/v1/health` | Public liveness probe. Returns `{"status":"ok"}`. No token, no space id. |
| GET, POST | `/api/v1/objects` | List objects, or create one. Active only by default; `?include_deleted=true` also returns `deleted` and `ceased`. |
| GET, PUT, DELETE | `/api/v1/objects/{id}` | Get, update the description, or soft-delete. `?include_deleted=true` makes a non-active object readable. |
| POST | `/api/v1/objects/{id}/delete` | Finalize a `deleted` object to `ceased`. |
| POST | `/api/v1/objects/{id}/restore` | Recover a `deleted` object to `active`. |
| POST | `/api/v1/objects/{id}/move` | Move to a new classify path. |
| POST | `/api/v1/objects/{id}/tags` | Add a tag. |
| DELETE | `/api/v1/objects/{id}/tags?tag=<tag>` | Remove a tag. A tag the object does not carry returns `404 tag_not_found`. |
| GET, HEAD, PUT, DELETE | `/api/v1/objects/{id}/data/{path}` | Read, stat, write, or remove one payload file. |
| GET, PUT | `/api/v1/objects/{id}/archive` | Export or replace the payload as a tar stream. |
| GET | `/api/v1/objects/{id}/files` | List payload file names. |
| GET | `/api/v1/objects/{id}/stat` | Read one object's usage statistics. |
| POST | `/api/v1/objects/{id}/cleanup` | Remove a `creating` object. |
| GET | `/api/v1/search?q=` | Search objects by name, tag, or classify path. |
| GET | `/api/v1/stats?by=&order=&limit=` | Rank objects by usage. |
| POST | `/api/v1/gc?force=` | Sweep ceased objects. Takes no request body; a body is rejected with `400`. |
| GET | `/api/v1/creating` | List objects whose creation was interrupted. |
| GET | `/api/v1/deleted` | List `deleted` objects awaiting finalization. |

Three routes are easy to get wrong, because a plausible spelling does not exist:

- Recovery is `/restore`, not `/recover`.
- Tag removal takes `?tag=`, not a `/tags/{tag}` path segment.
- Top statistics is `/stats`, not `/stats/top`.

`docs/API.md` in the project repository is the authoritative reference for
request and response fields, error codes, and examples.

A successful response carries `code`, `message`, and `data`, with `code` equal
to `0`:

```
{"code":0,"data":[...],"message":"success"}
```

An error response carries only `code` and `message`, and `code` is a **string**
rather than a number, so a client must not assume one type for that field:

```
{"code":"Unauthorized","message":"missing authorization header"}
{"code":"object_not_found","message":"object not found: <id>"}
```

There is no `request_id` and no `timestamp` field. Do not depend on them.

Object payloads are serialized with Go field names (`ID`, `Name`, `Path`,
`Description`, `Tags`, `Status`, `SchemaVersion`, `CreatedAt`, `UpdatedAt`,
`DeletedAt`, `CeasedAt`, `DataRef`). Statistics payloads use snake_case
(`schema_version`, `read_count`, `last_read_at`, `write_count`,
`last_written_at`). The two shapes differ, so read the field names from a live
response when writing a client.

The server does **not** implement rate limiting and does **not** implement
CORS. A deployment that needs either must put a proxy in front of it.

## Calling the API directly

The client commands in the `topsailai-data` skill cover normal use. Call the
API directly only when a client is unavailable, for example from a health
probe, a script in another language, or a debugging session.

Two request shapes are easy to get wrong, and both were verified against a
running server:

**Create takes JSON, not multipart.** The handler decodes a JSON body, so a
multipart request fails with `400 invalid request body`.

**The `data` field is a base64-encoded tar archive, not Markdown text.** The
handler passes the decoded bytes to the archive writer, so raw Markdown fails
with `500 parse archive: unexpected EOF`. Pack the mandatory `<id>.md` into a
tar stream first.

```
# build the archive
mkdir -p /tmp/pack
printf -- '---\ndescription: alice note\n---\n\n# alice\n' > /tmp/pack/aliceobj.md
tar -cf /tmp/aliceobj.tar -C /tmp/pack aliceobj.md

# create it, base64-encoding the archive into the JSON body
B64=$(base64 -w0 /tmp/aliceobj.tar)
curl -s -X POST \
  -H "Authorization: Bearer $TOKEN" \
  -H "X-External-User-Id: alice" \
  -H "Content-Type: application/json" \
  -d "{\"name\":\"aliceobj\",\"description\":\"alice note\",\"data\":\"$B64\"}" \
  http://127.0.0.1:8080/api/v1/objects
```

```
{"code":0,"data":{"ID":"aliceobj","Name":"aliceobj","Path":"2026/1209/1716/aliceobj","Description":"alice note","Tags":[],"Status":"active","SchemaVersion":2,"CreatedAt":"2026-12-09T17:16:14.53368372+08:00","UpdatedAt":"2026-12-09T17:16:14.53792708+08:00","DeletedAt":null,"CeasedAt":null,"DataRef":"2026/1209/1716/aliceobj"},"message":"success"}
```

A read-only call needs no archive, so it is the simplest way to confirm that
authentication and space routing work:

```
curl -s -H "Authorization: Bearer $TOKEN" \
     -H "X-External-User-Id: alice" \
     http://127.0.0.1:8080/api/v1/objects
```

```
{"code":0,"data":[],"message":"success"}
```

The same call with a different space id returns that space's own list, which is
how isolation is observed from outside:

```
curl -s -H "Authorization: Bearer $TOKEN" \
     -H "X-External-User-Id: bob" \
     http://127.0.0.1:8080/api/v1/objects
```

```
{"code":0,"data":[],"message":"success"}
```

## Container deployment

The project ships a multi-stage `docker/Dockerfile` that builds a static
binary and runs it as an unprivileged user on `alpine`.

```
make image
make docker-run IMAGE_TAG=$(make -s version | awk '/dev version/{print $3}')
```

`make image` is a development build: it tags the image with the development
version and does not move `latest`. Only `make release REVISION=<n>` produces a
release version and publishes `latest`.

Or with plain Docker:

```
docker build -f docker/Dockerfile -t topsailai-data:latest .
docker run -d --name topsailai-data \
  -p 8080:8080 \
  -e TOPSAILAI_DATA_SERVER_TOKEN=<generated-secret> \
  -v topsailai-data-store:/data \
  topsailai-data:latest
```

Facts that matter when operating the image:

- The container listens on `0.0.0.0:8080`, set through
  `TOPSAILAI_DATA_SERVER_ADDR` in the image, so publish the port with `-p`.
- The store lives at `/data` inside the container, set through
  `TOPSAILAI_DATA_ROOT` in the image. Mount a volume there or objects are lost
  when the container is replaced.
- The process runs as uid/gid `10001`. A bind-mounted host directory must be
  writable by that id, and files the server creates are owned by it.
- `TOPSAILAI_DATA_ROOT` is a **process environment variable** in the image, so
  it takes precedence over every dotenv file. A `.env.local` inside the volume
  cannot change the store root; it can only supply other keys.
- **Always set `TOPSAILAI_DATA_SERVER_TOKEN`.** The server is fail-closed, so a
  container without a token rejects every data request with `401`.
- The health check probes `GET /api/v1/health` with `wget`, which is public, so
  the probe works regardless of the token.
- Base images are configurable through `--build-arg BUILDER_IMAGE=<image>` and
  `--build-arg RUNTIME_IMAGE=<image>`, and the Go module proxy through
  `--build-arg GOPROXY=<proxy>`, so a build works behind a registry mirror
  without reaching Docker Hub.

## Operating a running server

**Health.** `GET /api/v1/health` is the only endpoint that needs no
credentials, so it is the right probe for a load balancer or orchestrator. A
`200` with `{"status":"ok"}` means the process is serving; it does not mean the
store is writable.

**Logs.** The server logs to standard output as JSON through `log/slog`, so
`docker logs` or the service manager's journal is the place to look. A `401`
storm means the token does not match; a `400` storm naming
`x-external-user-id` means callers omit the space header.

**Store layout.** The server writes the same layout a local client does:
`{ROOT}/object/` for payloads and `{ROOT}/meta/` for metadata, plus
`{ROOT}/spaces/{user-id}/` for each space. Do not edit those directories by
hand; use the client commands so metadata and the mandatory Markdown boundary
stay consistent.

**Timestamps.** The server stamps a transferred object's `UpdatedAt` with its
own clock. That is why a successful push always leaves the remote copy newer
than the local one, and why an immediate second push is refused. This is
deterministic behaviour, not a race, and it is documented from the client side
in the `topsailai-data` skill.

**Shutdown.** The server stops on SIGTERM or Ctrl+C. Stop it with the exact
process id or through the service manager; never terminate by name.

## Environment variables owned by the server

| Variable | Default | Meaning |
|----------|---------|---------|
| `TOPSAILAI_DATA_SERVER_ADDR` | `127.0.0.1:8080` | Default listen address for `serve`. |
| `TOPSAILAI_DATA_SERVER_TOKEN` | unset | Shared secret. Empty means every data request is rejected. |
| `TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES` | `33554432` | Body limit in bytes, converted to whole megabytes. Below `1048576` becomes `0` MB and rejects every body. |
| `TOPSAILAI_DATA_ROOT` | `${HOME}/.topsailai/data` | Store the server exposes. In the container image this is `/data`. |

`TOPSAILAI_DATA_SERVER_URL` and `TOPSAILAI_DATA_SERVER_USER_ID` are **client**
settings, not server settings: they tell a client where to connect and which
space to name. They are documented in the `topsailai-data` skill.

A setting is resolved from the first source that supplies a non-empty value:
the real process environment, then `./.env.local`, then `./.env`, then
`<executable dir>/.env.local`, then `<executable dir>/.env`, then
`<store root>/.env.local`, then `<store root>/.env`, then the built-in default.
`docs/Environment_Variables.md` is the authoritative reference for every
variable and whether the current implementation consumes it.

## Common failures

| Symptom | Cause | Fix |
|---------|-------|-----|
| Every data request returns `401` | No token configured, or the client sends a different one | Set `--token` or `TOPSAILAI_DATA_SERVER_TOKEN` on both sides |
| Every data request returns `400` naming `x-external-user-id` | The caller omits the space header | Send `X-External-User-Id` with a valid space id |
| A request with a body is rejected while small ones work | `TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES` below `1048576`, so the limit became `0` MB | Set a byte value of at least one megabyte, or use `--max-body` |
| `bind: address already in use` | Another process holds the port | Choose another `--addr`, or stop the exact process holding it |
| Objects vanish after a container restart | No volume mounted at `/data` | Mount a named volume or a writable host directory |
| The server cannot write to a bind-mounted directory | The directory is not writable by uid `10001` | Change the ownership or use a named volume |
| A `.env.local` in the volume does not change the store root | `TOPSAILAI_DATA_ROOT` is a process environment variable in the image and wins | Change the image environment or the mount point instead |

## See also

- `topsailai-data` skill — client commands, object lifecycle, and `push`/`pull`/`sync`
- `docs/API.md` — authoritative endpoint reference
- `docs/Environment_Variables.md` — every variable, its default, and whether it is consumed
- `docker/Dockerfile` — the server image
