---
maintainer: AI
author: DawsonLin
---
# push/pull/sync transfer only the marker file, not the payload tree

The `push`, `pull`, and `sync` CLI commands synchronize only the mandatory
`<id>.md` marker file of an object. They do not transfer the object's full
payload directory tree.

## Behavior

- `push <id>` reads the local object's `<id>.md` file and sends it to the
  server as the object's actual data. Any other files or subdirectories that
  exist inside the local object folder are not sent.
- `pull <id>` writes the server's `<id>.md` content into the local object.
  It does not recreate remote subdirectories or additional files.
- `sync <id>` applies the same marker-file-only rule in both directions.

## Impact

An object that carries additional payload files (attachments, subdirectories,
nested notes) will sync only its marker file. The extra files remain only on
the source store and are silently absent on the destination. This is not an
error condition; the commands report success.

## Why this is not fixed here

Transferring only the marker file is a deliberate design decision made during
the HTTP server / sync task, not an oversight. The marker file is the object's
identity and primary content carrier. Transferring the complete payload tree
would require archive-level endpoints and conflict-resolution semantics that
are out of scope for the current sync commands. Changing this would overturn
an explicit convention set by the task owner.

## Alternative for full payload transfer

Use the archive endpoints directly:

```
GET  /api/v1/objects/{id}/archive   # export the whole payload as tar
PUT  /api/v1/objects/{id}/archive   # replace the whole payload from tar
```

or the local equivalents `get-archive` and `put-archive`.

Status: superseded by commit 1975b4a. The current implementation transfers the complete payload archive and classify path; this file is retained only as historical context.