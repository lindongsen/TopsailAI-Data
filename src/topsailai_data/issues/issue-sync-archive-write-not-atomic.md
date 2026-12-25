---
maintainer: AI
author: DawsonLin
---
# sync archive write is not atomic and truncates the object on timeout

`PUT /api/v1/objects/{id}/archive` cleared the object directory and then
extracted the tar stream directly into it, so a client timeout or a truncated
upload left the object with only the files that arrived before the cut.

Observed 2026-12-25: a whole-archive upload exceeded the 30-second client
timeout and the cloud archive ended up truncated with 57 files missing. A second
executor rewrote the missing files one by one and compared md5 of 628 files to
repair it.

Mechanism: `pkg/cli/sync.go` `pushObject` sends the whole archive through
`HTTPBackend.UpdateActualData`, whose `http.Client` has a 30-second whole-request
timeout. The server `handleArchive` passes `r.Body` to
`manager.UpdateActualData`, which calls the local adapter `WriteArchive`. That
method called `clearActualData(ref)` and then `untar(ref, r)` into the live
object directory. When the body ends early, `untar` returns an error after the
directory has already been cleared and partially repopulated.

A tar stream cut at a 512-byte block boundary can even end with a clean
`io.EOF` after one entry, so a truncated upload can look complete to `untar`.

Fixed by extracting into a reserved staging directory beside the object
directory and publishing it only after the whole stream is read and the
mandatory Markdown is verified, using `renameat2(RENAME_EXCHANGE)` where
available and a rename-aside fallback otherwise.
