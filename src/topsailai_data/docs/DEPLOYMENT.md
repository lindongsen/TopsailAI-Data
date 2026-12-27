---
maintainer: AI
workspace: .
ProjectFolder: .
ProjectRootFolder: ../..
ProjectCode: topsailai_data
programming_language: go
author: DawsonLin
---

# Deployment

This document describes the three ways a topsailai-data store can be deployed
and states which one to choose. It covers the deployment decision only: the
authoritative list of every setting is `docs/Environment_Variables.md`, the
command surface is `skills/topsailai-data/SKILL.md`, and operating the server is
`skills/topsailai-data-server/SKILL.md`.

A store is either **local** (a directory on the machine running the command) or
**remote** (an HTTP server started with `serve`). The three modes below are the
three ways to combine them.

## The three modes at a glance

| Mode | Stores in use | Cluster needs a shared folder | Selected by |
|---|---|---|---|
| Server-only | remote only | no | `TOPSAILAI_DATA_CLOUD_ONLY` or `--cloud-only` |
| Local-only | local only | yes | the default; nothing to configure |
| Both | local and remote | no | `-t/--target local\|server` per command |

## Server-only deployment

Every node uses the server and nothing else. No local store directory is
created, so the nodes need no shared folder and no writable local data path.

**When to use it.** A cluster whose nodes share no folder, or any set of
machines that should read and write one copy of the data. This is the mode the
cloud-only switch exists for.

**How each node operates.** Each node sets the three client settings and turns
the mode on:

```text
TOPSAILAI_DATA_SERVER_URL=http://<server-host>:8080
TOPSAILAI_DATA_SERVER_TOKEN=<shared-secret>
TOPSAILAI_DATA_SERVER_USER_ID=<space-id>
TOPSAILAI_DATA_CLOUD_ONLY=true
```

`TOPSAILAI_DATA_CLOUD_ONLY` may also be passed as the global `--cloud-only`
flag for one invocation, and `--cloud-only=false` turns it off for one
invocation even when the variable is set. With the mode on, `-t/--target` needs
no value, an explicit `-t local` is refused rather than redirected, and
`TOPSAILAI_DATA_ROOT` is ignored. A missing `TOPSAILAI_DATA_SERVER_URL` fails
closed. `serve`, `push`, `pull`, and `sync` need the local store and are refused
with a message naming the command. No store directory, adapter, or audit
repository is created on the node.

**Where the data lives.** On the server host, under the server's store root:
`{ROOT}/spaces/{user-id}/` per space, each holding the usual `object/` and
`meta/` trees. Every node reads the same data because every node reads the same
server.

**Advantages.** No shared filesystem is required. There is one copy of the data
and one place to back it up. Nodes are stateless clients, so a node can be
replaced without moving data. Each caller is isolated in its own space.

**Costs.** The server is a single point of failure and a single bottleneck, and
every operation is a network round trip. The token is a global admission gate
with no per-space identity or role, so any admitted caller can name any space.
`push`, `pull`, and `sync` are unavailable because there is nothing to transfer
between. The server's store must be backed up, and in a container the volume at
`/data` must be mounted or objects are lost when the container is replaced.

## Local-only deployment

Every node uses its own local store and no server runs.

**When to use it.** A cluster whose nodes already share a folder, or a single
machine. It is the simplest mode: there is no service to start, no token, and no
network hop.

**How each node operates.** Each node points `TOPSAILAI_DATA_ROOT` at the shared
folder and leaves `-t/--target` alone, because `local` is the default:

```text
TOPSAILAI_DATA_ROOT=/shared/topsailai-data
```

**Where the data lives.** In the shared folder, as `{ROOT}/object/` for payloads
and `{ROOT}/meta/` for metadata, with the layout marker `topsailai_data.json` at
the root. Every node sees the same files because every node mounts the same
folder.

**Advantages.** No service to run, no token to distribute, no network latency,
and the store is an ordinary directory that any backup tool can copy.

**Costs.** The shared filesystem must honour `flock` and atomic `rename` across
nodes. The locks are advisory and coordinate cooperating processes only; the
design states plainly that they do not protect against hostile concurrent path
replacement or power loss. Several nodes writing the same store must not enable
`TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT`, because they would commit to one
repository. Every node's user must be able to write the store root, and
performance follows the shared filesystem's latency.

## Both stores

Both a local store and a remote server are configured, and each command chooses
one with `-t/--target local|server`. The default is `local`, so a command that
names no target never reaches the server. The flag may appear before or after
the subcommand, and `-t=server` is accepted. Selecting `server` without
`TOPSAILAI_DATA_SERVER_URL` is an error rather than a silent fallback to local,
because a command that believes it writes to the server must never write
locally.

**When to use it.** Migration from a local store to a server, a machine that
must keep working offline and reconcile later, or a mixed setup where some
objects live locally and some remotely.

**How each node operates.** A node sets `TOPSAILAI_DATA_ROOT` and the three
`TOPSAILAI_DATA_SERVER_*` client settings, then names the target per command:

```text
topsailai-data list                       # local store
topsailai-data -t server list             # remote server
topsailai-data --target server show demo  # remote server
```

`push <id>`, `pull <id>`, and `sync <id>` move one object between the two
stores. They always use the local store and reach the peer through
`TOPSAILAI_DATA_SERVER_URL`, so `-t/--target` has no effect on them.

**Where the data lives.** In two independent stores. Nothing is shared until a
transfer runs, and a transfer moves the whole payload archive, the description,
the tags, and the classify path. Usage statistics and `CreatedAt` are not
transferred, and the destination receives the source `UpdatedAt`.

**Advantages.** A node can work offline and reconcile later. Migration needs no
downtime: the server can be filled object by object while the local store keeps
serving.

**Costs.** Two stores diverge, and reconciliation is one object per call with no
bulk mode, so a large store must be looped over `list --format json`. A transfer
is not a transaction: the payload, the description, and the tags are written in
sequence, so a failure part-way leaves a partial update. `deleted` and `ceased`
objects are invisible to `push`, `pull`, and `sync`, and the resulting errors
name a different cause than the real one. `--dry-run` suppresses the write, not
the decision, so a dry run that reaches a refusal still exits non-zero.

## Deployment opinion

**A cluster without a shared folder should use server-only.** It is the only
mode that needs no shared storage, and it keeps one copy of the data with one
owner. Turn it on with `TOPSAILAI_DATA_CLOUD_ONLY=true` in each node's dotenv
rather than passing `--cloud-only` per command, so the choice is permanent and
an accidental `-t local` is refused instead of writing to a local store nobody
reads.

**A cluster with a shared folder may use local-only, but only after the
filesystem is verified.** It is simpler and has no service to operate, so it is
the right default when the shared folder is a single export that honours `flock`
and atomic `rename`. When that cannot be verified, prefer server-only: one
server process serializes access through one store, which is a stronger
guarantee than an advisory lock on a network filesystem. Do not enable the Git
audit on a shared store.

**Both is for migration and for a machine that must work offline, not for a
cluster.** Two stores reconciled only by one-object transfers will diverge, and
the transfer is not a transaction. Use it while moving a store to a server, then
switch the nodes to server-only.

**Never mix modes for one data set.** Do not point some nodes at the server and
others at a shared local folder for the same objects: nothing reconciles the two
sides except an explicit transfer, and the two copies will drift.

## Cautions that apply to every mode

- `TOPSAILAI_DATA_SERVER_TOKEN` is a global admission gate. It carries no
  per-space identity, no roles, and no permission semantics; space isolation is
  directory isolation only, so anyone holding the token can name any space.
- The server is fail-closed: with no token configured, every data request is
  rejected with `401`. `GET /api/v1/health` is public and is the right probe; a
  `200` means the process is serving, not that the store is writable.
- A remote client must set `TOPSAILAI_DATA_SERVER_USER_ID`. Without it the
  server rejects data requests with `400`, and the space id must match
  `[a-z0-9._-]{1,128}` with no `..` and no path separators.
- `serve`, `push`, `pull`, and `sync` always use the local store; `-t/--target`
  has no effect on them.
- Keep `TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT` off unless the store can guarantee
  a safe snapshot. It is off by default, and while it is off no repository, no
  `.gitignore`, and no audit wrapper is installed.
- Do not edit `object/` or `meta/` by hand. Use the CLI so metadata and the
  mandatory Markdown boundary stay consistent.
- A setting is resolved from the first source that supplies a non-empty value:
  the process environment, then `./.env.local`, then `./.env`, then the
  executable directory, then the store root, then the built-in default. A node
  that sets `TOPSAILAI_DATA_CLOUD_ONLY` in a dotenv file beside the binary
  therefore keeps the mode from any working directory, unless a dotenv file in
  that working directory defines the key and wins.
- Container deployment: mount a volume at `/data`, because the image sets
  `TOPSAILAI_DATA_ROOT=/data`; the process runs as uid/gid `10001`; the image
  listens on `0.0.0.0:8080`. See `skills/topsailai-data-server/SKILL.md`.
- The upstart job in `deploy/upstart/topsailai-data.conf` ships as a documented
  example and is not installed as a live job; copy it and edit the two
  deployment values it marks.
