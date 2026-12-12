---
maintainer: AI
author: DawsonLin
---
# List and search are unindexed full traversals

`list` and `search` enumerate every Hash metadata record on every invocation.
There is no index, so cost grows linearly with the total object count and the
operation is O(N) per call regardless of how many objects match.

Accepted 100000-object measurements (from `docs/DESIGN.md` §7.7):

- `list`: 17.023s
- `search`: 22.384s
- cumulative allocations: about 1.2 GB per operation (not peak memory)

These numbers were accepted as a known limitation when the Hash metadata
layout was introduced. Scale optimization was explicitly deferred at that
time and is not part of the HTTP server / sync task.

## Why this is not fixed here

The HTTP server and sync task does not change collection query behavior.
Adding an index would touch the metadata adapter interface, the manager, and
every adapter implementation, which is a separate logical unit with its own
design review. Bundling it into this task would expand the diff beyond the
approved scope.

## Suggested direction (for a future task)

- Persist a lightweight index (for example a sorted key file or an embedded
  key-value store) alongside the Hash metadata tree.
- Keep the index rebuildable from the metadata records so corruption is
  recoverable.
- Measure at representative scale before and after, and record the numbers in
  the design document.

Status: pending. Not scheduled.