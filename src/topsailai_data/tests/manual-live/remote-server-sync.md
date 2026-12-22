---
maintainer: AI
author: DawsonLin
status: executed
---

# Remote server and sync

Apply [execution rules](README.md). All 24 variants (RS-01..RS-24) were executed against a local server and a real remote deployment; see [REPORT.md](REPORT.md) module G for the conclusions. The module was re-executed after the `-t/--target` flag was introduced, because the flag changes how a client selects the remote store; every case below states the flag it needs. Destructive scenarios use I/C/F only, never P.

## Intent and goal

Verify that a user who has read only the skill documentation can start a topsailai-data HTTP server, push objects to it, pull objects from it, and synchronize bidirectionally — without reading source code. Every case exercises the public CLI surface (`serve`, `push`, `pull`, `sync`, `show`, `get`, `list`, `gc`) and the documented environment variables (`TOPSAILAI_DATA_SERVER_URL`, `TOPSAILAI_DATA_SERVER_TOKEN`, `TOPSAILAI_DATA_SERVER_ADDR`, `TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES`, `TOPSAILAI_DATA_SERVER_USER_ID`). The multi-space cases (RS-21 to RS-24) verify the mandatory `X-External-User-Id` header: it is required on every data request, a missing or invalid value returns `400`, and each space id maps to an isolated `{ROOT}/spaces/{user-id}/` data root.

## Prerequisites

- Built binary at `bin/topsailai-data` (or installed skill binary).
- Two isolated roots: `S` (server store) and `C` (client store). Never reuse an existing store.
- A known token string, e.g. `test-token-abc`.
- Port selection: use a high port unlikely to conflict, e.g. `127.0.0.1:19800`.
- All artifacts under `.tmp/manual-live/<run-id>/`.

## Environment setup

```bash
# Resolve absolute paths before execution
PROJECT=/absolute/path/to/topsailai_data
BIN=$PROJECT/bin/topsailai-data
RUN_ID=$(date +%Y%m%dT%H%M%S)
BASE=$PROJECT/.tmp/manual-live/$RUN_ID
mkdir -p "$BASE/server-store" "$BASE/client-store" "$BASE/reports"

# Server environment
export TOPSAILAI_DATA_ROOT="$BASE/server-store"
export TOPSAILAI_DATA_SERVER_ADDR="127.0.0.1:19800"
export TOPSAILAI_DATA_SERVER_TOKEN="test-token-abc"

# Client environment (separate shell or subshell)
export TOPSAILAI_DATA_ROOT="$BASE/client-store"
export TOPSAILAI_DATA_SERVER_URL="http://127.0.0.1:19800"
export TOPSAILAI_DATA_SERVER_TOKEN="test-token-abc"
export TOPSAILAI_DATA_SERVER_USER_ID="alice"
```

### Per-case environment and server overrides

The case table lists independent Given/When/Then preconditions, so a few cases
need environment or server overrides that differ from the base client
environment above. Apply them per case:

- **RS-04 and RS-05 (fresh client store):** pull into a separate fresh root,
  for example `TOPSAILAI_DATA_ROOT="$BASE/client-fresh"`, so the pull does not
  collide with the object already present in `$BASE/client-store`.
- **RS-05 (verify the local copy):** `get` without `-t server` reads the local
  store, so no environment override is needed:
  `TOPSAILAI_DATA_ROOT="$BASE/client-fresh" "$BIN" get hello hello.md`.
- **RS-21 (missing space header):** run with `TOPSAILAI_DATA_SERVER_USER_ID`
  unset: `env -u TOPSAILAI_DATA_SERVER_USER_ID "$BIN" -t server list`.
- **RS-22 (two spaces):** run the push and list steps with
  `TOPSAILAI_DATA_SERVER_USER_ID=alice` and `TOPSAILAI_DATA_SERVER_USER_ID=bob`.
- **RS-23 (no-token server):** the base setup starts one token-bearing server.
  RS-23 needs a second server started with no token, on a different port and
  root: `env -u TOPSAILAI_DATA_SERVER_TOKEN TOPSAILAI_DATA_ROOT="$BASE/notoken-store" TOPSAILAI_DATA_SERVER_ADDR="127.0.0.1:19801" "$BIN" serve &`.
  Its health endpoint stays public (200) while a data request returns 401.

### Target selection: remote cases need `-t server`

Configuring `TOPSAILAI_DATA_SERVER_*` only describes the server; it does not
select it. Every command defaults to the local store, so a case that must
operate on the remote server passes `-t server` (or `--target server`):

```bash
"$BIN" -t server show hello
"$BIN" -t server list
"$BIN" -t server gc --status creating
"$BIN" -t server get-archive hello --out ./hello.tar
"$BIN" -t server put hello extra.txt --from ./extra.txt
```

The case table below spells out `-t server` in every case that needs it, so a
reader can copy each command verbatim. Cases that read or write the remote
store are RS-03, RS-13, RS-14, RS-15, RS-16, RS-17, RS-21, and the `list` step
of RS-22.

`push`, `pull`, and `sync` are the exception: they always operate on the local
store and reach the peer through `TOPSAILAI_DATA_SERVER_URL`, so they take no
target flag. `serve` is local-only as well.

## Case table

| ID | Priority | Given | When | Then |
|---|---|---|---|---|
| RS-01 | P0 I | Fresh server store, no objects | Start server with `serve --addr 127.0.0.1:19800 --token test-token-abc` | Server prints startup line; process stays alive; `GET /api/v1/health` returns `{"code":0,"data":{"status":"ok"},"message":"success"}` |
| RS-02 | P0 I | Server running, client store has object `hello` with description and tag | `push hello` | Prints `pushed object hello to remote server`; exit 0 |
| RS-03 | P0 I | Object `hello` pushed to remote | `-t server show hello` | Displays full metadata, markdown content, and folder structure; status `active` |
| RS-04 | P0 I | Object `hello` exists on remote; client store is fresh/empty | `pull hello` | Prints `pulled object hello from remote server`; exit 0 |
| RS-05 | P0 I | Object `hello` pulled into fresh client store | `get hello hello.md` | Outputs exact markdown bytes that were pushed; byte-for-byte match |
| RS-06 | P0 I | Object `hello` exists on both local and remote with same content | `sync hello` | Prints `pulled object hello from remote server` (or push direction); exit 0; no data loss |
| RS-07 | P1 I | Object `hello` on remote; local copy is newer (edited after push) | `push hello --dry-run` | Prints `would push object hello to remote server (local is newer)`; exit 0; remote unchanged |
| RS-08 | P1 I | Object `hello` on remote; local copy is older | `push hello` | Succeeds or reports conflict per timestamp rule; exit 0 or clear error |
| RS-09 | P1 I | Object `hello` on remote; local copy is older | `push hello --force` | Overwrites remote with local version; exit 0 |
| RS-10 | P0 I | No `TOPSAILAI_DATA_SERVER_URL` set | `push hello` | Non-zero exit; error message mentions server not configured or object not found locally |
| RS-11 | P0 I | Server running; wrong token | `push hello` with `TOPSAILAI_DATA_SERVER_TOKEN=wrong` | Non-zero exit; error contains `HTTP 401` and `invalid token` |
| RS-12 | P0 I | Server running; correct token; object does not exist on remote | `pull nosuch` | Non-zero exit; error contains `object not found` |
| RS-13 | P1 I | Server running; no creating objects | `-t server gc --status creating` | Prints `no creating objects to gc`; exit 0 |
| RS-14 | P1 I | Server running; object `hello` on remote with an extra payload file, created by `-t server put hello extra.txt --from ./extra.txt` | `-t server show hello` | Folder structure lists all payload files, not just `<id>.md` |
| RS-15 | P1 I | Server running; object pushed | `-t server list` | Shows the pulled object with correct metadata, tags, and timestamps |
| RS-16 | P2 I | Server running; object on remote | `-t server get-archive hello --out ./hello.tar` | Writes a valid tar archive containing `<id>.md` to the given path |
| RS-17 | P2 I | Server running; object on remote | `-t server put hello extra.txt --from ./extra.txt` | Writes file to remote object; subsequent `-t server show` lists it |
| RS-18 | P1 I | Server store and client store both have object with different content | `sync hello` | Selects direction by timestamp; newer version wins; exit 0 |
| RS-19 | P2 I | Server running | `serve --help` | Prints usage including `--addr`, `--token`, `--max-body` flags |
| RS-20 | P1 I | Client mode; object exists locally only | `push hello` then immediately `push hello` again | Second push may report `remote is newer` due to server clock; documented behavior, not a defect |
| RS-21 | P0 I | Server running with token; client has valid token but no `TOPSAILAI_DATA_SERVER_USER_ID` | `-t server list` | Non-zero exit; error contains `HTTP 400` (missing `X-External-User-Id`); fail-closed space selector |
| RS-22 | P0 I | Server running; two clients with different `TOPSAILAI_DATA_SERVER_USER_ID` (`alice`, `bob`) | `alice` pushes `note-a`; `bob` pushes `note-b`; each runs `-t server list` | Each client sees only its own object; `alice list` shows `note-a` not `note-b`; `bob list` shows `note-b` not `note-a` |
| RS-23 | P0 I | Server started with NO `--token` and `TOPSAILAI_DATA_SERVER_TOKEN` unset | `GET /api/v1/health`; then `GET /api/v1/objects` with a valid `X-External-User-Id` header | Health returns 200 (public); the data request returns `401` (fail-closed admission, no anonymous mode) |
| RS-24 | P1 I | Server running; client pushes with `TOPSAILAI_DATA_SERVER_USER_ID=alice` | Inspect server store layout | Object data lands under `{server-store}/spaces/alice/`; a second user id creates a sibling `spaces/<other>/` directory |

## Execution procedure

1. **Start server** (background, separate terminal or process):
   ```bash
   cd $PROJECT
   TOPSAILAI_DATA_ROOT="$BASE/server-store" \
   bin/topsailai-data serve --addr 127.0.0.1:19800 --token test-token-abc &
   SERVER_PID=$!
   ```
   Wait for readiness by polling health endpoint.

   When the command is issued from a non-interactive runner that captures
   output through a pipe, a plain `&` leaves the child holding that pipe, so the
   runner waits for the server to exit and the call appears to hang. Detach all
   three descriptors instead, then read the pid from the pid file:
   ```bash
   setsid env TOPSAILAI_DATA_ROOT="$BASE/server-store" \
     bin/topsailai-data serve --addr 127.0.0.1:19800 --token test-token-abc \
     >"$BASE/reports/server.log" 2>&1 </dev/null &
   echo $! >"$BASE/reports/server.pid"
   ```
   Confirm readiness with `curl -fsS http://127.0.0.1:19800/api/v1/health` and
   confirm the listener with `ss -ltnp | grep 19800` before running any case.
   A startup line in the log is not proof that the process survived.

2. **Create test object in client store**:
   ```bash
   echo '# Hello' | TOPSAILAI_DATA_ROOT="$BASE/client-store" \
     bin/topsailai-data create hello --description "A hello object" --tag quickstart
   ```

3. **Execute each case** in order. Record exact command, stdout, stderr, exit code, and elapsed time for every invocation.

4. **Verify round-trip** (RS-05): after pull, compare `get hello hello.md` output against the original fixture bytes.

5. **Cleanup**: kill server by exact PID (`kill $SERVER_PID`), remove `$BASE`, verify no orphan processes.

## Evidence template

For each case record:

```
Case: RS-XX
Command: <exact argv>
CWD: <absolute path>
Env overrides: <sanitized list>
Exit code: <n>
Stdout: <path or inline>
Stderr: <path or inline>
Elapsed: <seconds>
Outcome: PASS / FAIL / BLOCKED / NOT APPLICABLE
Notes: <observations>
```

## Known limitations (documented, not defects)

- **Marker-file-only sync**: `push`/`pull`/`sync` transfer only the `<id>.md` main file. Additional payload files (subdirectories, attachments) are not synchronized. Use `get-archive`/`put-archive` for full payload transfer. See `issues/issue-push-pull-marker-file-only.md`.
- **Server clock timestamp**: after a successful push, the server stamps remote `UpdatedAt` with the server clock. An immediate re-push may report "remote is newer" even when content is identical. Workaround: edit locally again, or use `--force` / `sync`.
- **Placeholder methods**: `HTTPBackend.ListDeletedObjects` and `ListCeasedObjects` return empty slices. Deleted/ceased objects are not visible in remote list/search.

## Acceptance criteria

- All P0 cases PASS.
- All P1 cases PASS or have explicit disposition.
- RS-05 byte-for-byte round-trip verified.
- No orphan server processes after cleanup.
- No modification to any store outside `$BASE`.