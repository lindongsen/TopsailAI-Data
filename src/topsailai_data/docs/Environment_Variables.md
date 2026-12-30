# Environment variables

Every setting is read once by `config.Load` at the CLI boundary and passed
downward as an explicit value. The library packages never read the process
environment themselves, with one documented exception: the `serve`, `push`,
`pull`, and `sync` commands read the `TOPSAILAI_DATA_SERVER_*` variables and
`TOPSAILAI_DATA_HTTP_TIMEOUT` directly, because they need the peer address before a manager exists. The
`-t/--target` selection in `cmd/topsailai-data` reads
`TOPSAILAI_DATA_SERVER_URL`, `TOPSAILAI_DATA_SERVER_TOKEN`, and
`TOPSAILAI_DATA_SERVER_USER_ID` for the same reason.

All names use the `TOPSAILAI_DATA_` prefix.

## Resolution order

A setting is resolved from the first source that supplies a non-empty value:

1. The real process environment.
2. `./.env.local` in the current working directory.
3. `./.env` in the current working directory.
4. `<executable dir>/.env.local`.
5. `<executable dir>/.env`.
6. `<store root>/.env.local`.
7. `<store root>/.env`.
8. The built-in default.

`.env.local` therefore overrides `.env` inside one location, and a process
environment variable overrides every file. `.env` only fills keys that
`.env.local` does not define.

The dotenv files are read from three locations in order: the current working
directory, the directory holding the running executable, and the store root.
The first location that defines a key wins, so a working-directory file beats an
executable-directory file, which beats a store-root file. A parent directory is
never searched, so the invocation directory decides which working-directory
files apply.

The executable directory is the directory of the running binary after symlinks
are resolved, so a symlinked installation reads the dotenv files next to the real
binary. This makes a store usable from any working directory once its dotenv
files sit beside the binary.

The store root is resolved only after the working directory and the executable
directory have been applied, because a dotenv file in either of them may declare
`TOPSAILAI_DATA_ROOT` and thereby select the third location. When no source
declares the root, the built-in default `${HOME}/.topsailai/data` is used as the
third location.

A location that does not exist is skipped silently, and a directory that is
reached twice is read once. The store-root location therefore only contributes
when the store already exists; a brand-new root is initialized before it can
carry dotenv files, because a non-empty root without a layout marker is refused.

Both files are listed in `.gitignore` and are never committed.

## Dotenv file format

- One `KEY=VALUE` pair per line.
- A line that is blank or starts with `#` is skipped.
- A line without `=` is skipped.
- Surrounding single or double quotes are stripped from the value.
- No shell expansion, no `export` prefix, and no multi-line values are
  supported.

## Boolean values

`1`, `true`, `yes`, and `on` are true, compared case-insensitively after
trimming. Every other value is false, including `0`, `false`, `no`, `off`, and a
misspelled value. An unrecognised boolean is not reported as an error, so a typo
silently selects false.

## Invalid values

A value that cannot be parsed stops the command before any store access. The
process prints `error: load configuration: ...` and exits non-zero. This applies
to a non-integer or negative `CEASED_RETENTION_DAYS`, a non-positive
`FILE_MAX_BYTES`, a `SEARCH_CONTENT_MAX_BYTES` value below 1024, a non-positive
HTTP timeout duration, and a `STAT_FLUSH` value other than `sync` or `async`.

## Reference

| Variable | Default | Effect |
|---|---|---|
| `TOPSAILAI_DATA_ROOT` | `${HOME}/.topsailai/data` | Store container holding the sibling `object/` and `meta/` trees. A relative value is resolved against the working directory and stored as an absolute path. |
| `TOPSAILAI_DATA_CLOUD_ONLY` | `false` | When true, the local store is disabled: every command uses the server named by `TOPSAILAI_DATA_SERVER_URL`, `-t/--target` needs no value, an explicit `-t local` is refused, and `TOPSAILAI_DATA_ROOT` is ignored. The global `--cloud-only` flag overrides this variable for one invocation in both directions. |
| `TOPSAILAI_DATA_METADATA_ADAPTER` | `local` | Metadata adapter name passed to the adapter factory. |
| `TOPSAILAI_DATA_ACTUAL_DATA_ADAPTER` | `local` | Actual-data adapter name passed to the adapter factory. |
| `TOPSAILAI_DATA_READ_LOCK` | `false` | When true, read operations acquire the advisory object lock. A whole-archive read always holds shared object custody for the lifetime of the stream regardless of this value, because the archive is a multi-file snapshot that must not be observed half-applied. |
| `TOPSAILAI_DATA_INCLUDE_DELETED` | `false` | When true, `list` and `search` include `deleted` and `ceased` objects. |
| `TOPSAILAI_DATA_CEASED_RETENTION_DAYS` | `30` | Days a `ceased` object is retained before default `gc` removes it. Must be a non-negative integer. |
| `TOPSAILAI_DATA_TRACK_STAT` | `true` | When false, successful operations stop updating the object usage counters. |
| `TOPSAILAI_DATA_STAT_FLUSH` | `sync` | Accepted values are `sync` and `async`. The value is validated, but the current implementation always writes statistics synchronously, so `async` behaves like `sync`. |
| `TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT` | `false` | When true, a successful mutation creates a store-scoped local Git audit commit and the store initializes or reuses a repository. When false (the default) no repository, `.gitignore`, permission repair, or audit wrapper is installed. |
| `TOPSAILAI_DATA_GIT_AUDIT_AUTHOR_NAME` | `topsailai-data` | Author name recorded by a store Git audit commit, so one host can label its own audit history, for example `DawsonLin--topsailai-data`. Surrounding spaces are trimmed and a blank value falls back to the default. The author email stays `topsailai-data@localhost` because the audit history is local and never pushed. |
| `TOPSAILAI_DATA_LOG_LEVEL` | `INFO` | Accepted and upper-cased, but the current implementation does not apply it to the logger, so the level has no effect on output. |
| `TOPSAILAI_DATA_FILE_MAX_BYTES` | `30000` | Byte limit applied when reading a file whose extension is not whitelisted. Must be a positive integer. |
| `TOPSAILAI_DATA_SEARCH_CONTENT_MAX_BYTES` | `65536` | Maximum serialized size of `search-content` output. A larger result is truncated with complete shown and total line counts. Must be at least 1024 bytes. |
| `TOPSAILAI_DATA_FILE_WHITE_LIST_NO_TRUNCATE_EXT` | built-in list | Comma-separated extension override for the no-truncate whitelist. `*` disables truncation for every extension and `!*` forces truncation for every extension. |
| `TOPSAILAI_DATA_ADAPTER_<KEY>` | none | Adapter-specific setting. The suffix is lower-cased and placed in the adapter configuration map. Unknown keys are accepted without validation. |
| `TOPSAILAI_DATA_SERVER_URL` | unset | Base URL of a remote store, for example `http://127.0.0.1:8080`. It only configures the address; `-t/--target server` or cloud-only mode is what selects the remote store. |
| `TOPSAILAI_DATA_SERVER_TOKEN` | unset | Shared secret sent as the bearer token by a remote client, and the default token for `serve`. |
| `TOPSAILAI_DATA_SERVER_USER_ID` | unset | Space id sent as the `X-External-User-Id` header by a remote client. A server in multi-space mode rejects a data request without it. |
| `TOPSAILAI_DATA_SERVER_ADDR` | `127.0.0.1:8080` | Default listen address for `serve`. |
| `TOPSAILAI_DATA_HTTP_TIMEOUT` | `5m` | Maximum duration of one client HTTP request, including a whole-object transfer. Uses Go duration syntax and must be positive. |
| `TOPSAILAI_DATA_SERVER_READ_TIMEOUT` | `5m` | Maximum time for `serve` to read one complete request, including a whole-object upload. Uses Go duration syntax and must be positive. |
| `TOPSAILAI_DATA_SERVER_WRITE_TIMEOUT` | `5m` | Maximum time for `serve` to write one complete response. Uses Go duration syntax and must be positive. |
| `TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES` | `33554432` | Maximum request body size for `serve`, converted to whole megabytes by integer division. A value below 1048576 becomes 0 MB and rejects every request that carries a body. |

## Logging

Logging uses the standard library `log/slog` with its default handler. The CLI
does not open a log file and does not rotate one, so no log-file size, backup, or
retention variable exists. Redirect standard error to a file and rotate it with
an external tool when a durable log is required.

## Example

```text
TOPSAILAI_DATA_ROOT=./data
TOPSAILAI_DATA_METADATA_ADAPTER=local
TOPSAILAI_DATA_ACTUAL_DATA_ADAPTER=local
TOPSAILAI_DATA_INCLUDE_DELETED=false
TOPSAILAI_DATA_CEASED_RETENTION_DAYS=30
```

Save it as `.env.local` to override a shared `.env`, or export the same names in
the process environment to override both files.
