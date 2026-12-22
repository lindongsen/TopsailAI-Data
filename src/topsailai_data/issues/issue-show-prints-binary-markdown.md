---
maintainer: AI
author: DawsonLin
---
# show prints a binary object markdown to the terminal without a guard

When the object markdown itself is binary, `show` prints the raw bytes under its
`--- Markdown ---` section. `get` already refuses binary output on a terminal
(the #188 guard), but `show` has no equivalent check.

Reproduction: `put <object> <object>.md --from photo.png` writes the PNG bytes
as the object markdown, then `show <object>` exits 0 and the terminal receives
`\x89PNG\r\n\x1a\n...`. The same payload is accepted by
`create <object> --from photo.png`, producing an object whose markdown is
binary.

Expected: the same terminal guard as `get`, or at least a refusal that tells
the user the markdown is binary and suggests a redirect. Also decide whether
`create`/`put` of a binary object markdown should be refused at the boundary.

Observed on the 0.1.4 dev build of 2026-12-22, local and server. Found during
the binary-content self-iteration round and deferred, because the object
markdown write path is outside the file-edit refusal change.
