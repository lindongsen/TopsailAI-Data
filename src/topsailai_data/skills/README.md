---
maintainer: AI
author: DawsonLin
---

# Skills

This folder holds the agent skills that ship with `topsailai_data`. A skill is a
folder containing a `SKILL.md` document that tells an AI agent what a capability
is for, when to reach for it, and exactly how to drive it. The agent reads the
document instead of guessing, so the commands it runs match the real CLI.

The skills here describe **one binary**, `topsailai-data`. That binary is both a
client and a server: `topsailai-data serve` turns it into an HTTP server, and
every other subcommand is a client of either the local store or a server. The
skills are split along that same line, so an agent loads only the half it needs.

## The skills

| Skill | Subject | Load it when |
|-------|---------|--------------|
| `topsailai-data` | Client usage: objects, files, lifecycle, transfer | The task is about **data**: create, read, update, delete, search, tag, move, recover, garbage-collect, or push/pull/sync objects |
| `topsailai-data-server` | Server operation: start, configure, deploy, monitor | The task is about the **server process**: listen address, token, spaces, body limit, container image, health, logs, or a request that fails with 401/400/413 |

### `topsailai-data`

The client skill. It documents the object store from the caller's side:

- the object model and lifecycle (`creating`, `active`, `deleted`, `ceased`);
- every CLI command with real, executed output;
- the `file` command group for reading and editing files inside one object
  without a `get`-edit-`put` round trip;
- usage statistics and the advisory object lock;
- `push`, `pull`, and `sync` for moving objects between a local store and a
  server;
- the environment variables a client reads, and the dotenv resolution order.

It also carries the routing rule that matters most in practice: when a user asks
about a past note or says "remember that...", search the store through the CLI
first rather than answering from conversation memory.

### `topsailai-data-server`

The server skill. It documents the process that answers client requests:

- the `serve` flags (`--addr`, `--token`, `--max-body`) and their defaults;
- fail-closed authentication: with no token configured, every data request is
  rejected and only the health endpoint stays reachable;
- spaces, where an `X-External-User-Id` header routes each caller to its own
  store under `{ROOT}/spaces/{user-id}/`;
- the request body limit, including the trap that a byte value below one
  megabyte becomes `0` MB and rejects every request carrying a body;
- the REST endpoints and how to call them directly;
- container deployment, health checks, and a symptom-to-fix table for the
  failures an operator actually meets.

### Why the split matters

`topsailai-data/SKILL.md` is injected into every agent context by
`.topsailai/settings.yaml`, so its length is paid on every turn. Server
operation is not needed on every turn, so it lives in its own skill and is read
on demand. Keeping the two apart keeps the resident context small and keeps each
document focused on one subject.

## Folder layout

```text
skills/
├── README.md                    this file
├── topsailai-data/
│   ├── SKILL.md                 client skill document
│   ├── bin/
│   │   └── topsailai-data       symlink to ../../../bin/topsailai-data
│   └── config/
│       └── example.env          client environment template
├── topsailai-data-server/
│   ├── SKILL.md                 server skill document
│   └── config/
│       └── example.env          server environment template
└── tests/
    └── topsailai_data/          end-to-end test records for the skills
```

A skill folder follows one convention:

| Path | Purpose |
|------|---------|
| `SKILL.md` | The document an agent reads. Required. |
| `bin/` | Executables the skill invokes. A symlink to the project binary is normal. |
| `config/` | Example configuration, never a live secret. |
| `scripts/` | Helper scripts, when a skill needs one. Neither skill here does. |

## How a skill is loaded

Two mechanisms exist, and they differ in cost:

- **Resident context.** `.topsailai/settings.yaml` lists files under
  `context._default`, and those files are injected into every agent run. Only
  `docs/DESIGN.md` and `skills/topsailai-data/SKILL.md` are listed today.
- **On demand.** Any other skill is read when the task calls for it. The agent
  opens `skills/topsailai-data-server/SKILL.md` when the subject is the server.

Adding a skill to `context._default` makes it always available and always
costly. Add a skill there only when every task needs it.

## Using a skill

The binary the skills describe is built from the project root:

```bash
make build
```

That produces `bin/topsailai-data`, which `skills/topsailai-data/bin/` already
points at. A skill document assumes that binary exists and is current; rebuild
after changing the source, or the documented output will not match what the
binary prints.

The store location comes from `TOPSAILAI_DATA_ROOT`, defaulting to
`${HOME}/.topsailai/data`. A skill never hardcodes a path, so the same document
works on any host.

## Writing or changing a skill

A skill is documentation that must stay true to the implementation, so treat a
change to it as a change to a contract:

- **Run the command before documenting it.** Every example in these skills was
  executed against a real store, and the output is copied from the run. An
  example that was never executed is a guess, and a guess is worse than no
  example because a reader trusts it.
- **State the limitation, not just the happy path.** A documented trap such as
  "a byte value below one megabyte becomes 0 MB" prevents an outage; a cheerful
  example does not.
- **Keep one subject per skill.** If a section starts describing a different
  process or a different audience, it belongs in another skill.
- **Update the routing text when the boundary moves.** The `When to use`
  sections and the table above are how an agent decides which document to open.
  A stale boundary sends the reader to the wrong file.

## Test records

`tests/topsailai_data/` holds the end-to-end test records for these skills: the
checklist that was executed and the consolidated findings. They are evidence
that the documents match the binary, not part of the skill content an agent
reads while working.

## See also

- `docs/DESIGN.md` — the authoritative design of the store, the CLI, and the server
- `docs/API.md` — endpoint reference for the server
- `docs/Environment_Variables.md` — every variable, its default, and whether the current implementation consumes it
- `docker/Dockerfile` — the server image
