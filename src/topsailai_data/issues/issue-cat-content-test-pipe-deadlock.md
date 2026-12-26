---
maintainer: AI
author: DawsonLin
---
# cat-content test hangs because captureStdout uses an 8 KB pipe

`TestCatContentMaxBytesMinusOneLiftsTheLimit` hangs until the Go test timeout.
The test prints a 40 KB markdown file through `cat-content --max-bytes -1`, and
`captureStdout` in `pkg/cli/commands_test.go` redirects stdout to an `os.Pipe`
whose buffer is 8 KB on this host. The writer blocks once the pipe is full
because the reader only starts after the command returns, so the test deadlocks.

Reproduction: `go test ./pkg/cli -run TestCatContentMaxBytesMinusOneLiftsTheLimit
-count=1 -timeout 30s` on HEAD 0ebfd56, in a clean worktree with no local
changes. The same hang appears in the full `go test ./...` run, where the whole
`pkg/cli` package times out after 10 minutes.

Expected: the capture helper drains the pipe concurrently (or writes to a
temporary file), so a test that prints more than the pipe buffer completes.

Found while running the full suite for the Git audit auto-commit switch task.
The defect is pre-existing and unrelated to that change, so it is recorded here
instead of being fixed in the same unit.
