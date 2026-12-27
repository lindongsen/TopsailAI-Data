---
maintainer: AI
author: DawsonLin
---
# RequireClean reports a payload lock file as untracked and refuses every transfer

`gitstore.RequireClean` runs `git status --porcelain --untracked-files=all` over
the whole store root with no pathspec exclusions. A payload lock file shaped
`<object>/<name>/<name>.lock` is dropped from the audit index by shape
(`isPayloadLockPath` / `dropPayloadLocks`), so it is never committed, and the
managed `.gitignore` cannot express it without hiding legitimate payload files.
The file therefore stays untracked forever and `RequireClean` refuses every
later transfer with `destination Git scope is not clean; commit or restore
these paths before transfer: ?? object/.../<name>.lock`.

Reproduction on a throwaway server space with automatic Git auditing enabled:
create an object, then `touch object/<time>/<name>/<name>.lock` inside the
space; `git status` reports the file as untracked, `git check-ignore` exits 1,
and the next push is refused by the transfer-clean guard.
A long-lived local store can accumulate many such files, because `AcquireLock`
in `pkg/adapters/local/lock.go` creates them and no non-test caller currently
invokes it, so they are historical artifacts. A store whose containing
repository has a `*.lock` rule in its `.gitignore` masks the problem locally,
while a dedicated server space has no such rule.

Expected: `RequireClean` should ignore the same runtime paths the snapshot
ignores, so a runtime artifact cannot block a transfer. The fix belongs with the
cleanliness check, not with `.gitignore`, because a `.gitignore` rule would also
hide a legitimate payload file of the same shape.

Status: pending. Not scheduled; recorded while fixing the audit deletion ceiling
that left an admitted transfer deletion uncommitted.
