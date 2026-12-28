---
maintainer: AI
author: DawsonLin
---
# git commit --path stages nothing when the selected file is untracked

`topsailai-data git commit -m <msg> --path <store-relative path>` reports
`nothing to commit; the store already matches HEAD` even though the named file is
pending, so the per-file commit silently does nothing. `--object <id>` is not
affected.

Reproduction: in a disposable store, create one object so that
`object/<date>/<time>/<class>/<name>/note.md` is untracked, then run
`topsailai-data git commit -m x --path object/<date>/<time>/<class>/<name>/note.md`.
The command exits 0 with `nothing to commit; the store already matches HEAD`,
while `topsailai-data git status` lists the file as `??`.

Measured mechanism (Git 2.50.1): `snapshotPathspecFor` in
`pkg/gitstore/gitstore.go` returns the positive path followed by the ten
`:(exclude,glob)` entries of `snapshotExclusions()`, and `buildSnapshotTree` runs
`git add -A -- <pathspec...>` into a private index. Replaying that pathspec list
by hand (`GIT_INDEX_FILE=... git read-tree HEAD; git add -A -- './object/.../note.md' <excludes>`)
stages 0 files for an untracked file when two or more excludes follow the
positive path, and 1 file when only one exclude follows it. The same list stages
1 file when the file is already tracked and modified, and two excludes with no
positive path stage the whole store. `--object` works because it expands to two
positive paths (the metadata directory and the object directory).

Expected: `--path` stages the named file whether it is untracked or modified.
Candidate fix: emit the exclusions before the positive paths, or drop the exclude
magic when the caller named explicit paths.

Observed on the 0.1.5-0.dev20261228220225.5f47390 dev build, local store.

Status: resolved. `snapshotPathspec` and `snapshotPathspecFor` now emit the
runtime exclusions before the positive paths, so `git add -A` stages an
untracked named file, an untracked named directory, and a mixed
untracked-plus-modified selection. A named path that exists neither in the
working tree nor in `HEAD` is refused with `path "<clean>" does not exist in the
store` instead of a Git pathspec error that repeats the store directory. A clean
selection with other pending store changes now reports how many remain
uncommitted. `TestCommitSelectedStagesUntrackedNamedPath`,
`TestCommitSelectedStagesUntrackedAndModifiedPathsTogether`,
`TestCommitSelectedStagesUntrackedNamedDirectory`,
`TestCommitSelectedReportsMissingNamedPath`, and
`TestGitCommitPathStagesUntrackedFile` cover the fix.
