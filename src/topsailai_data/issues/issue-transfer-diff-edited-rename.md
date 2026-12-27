---
maintainer: AI
author: DawsonLin
---

# Transfer diff treats an edited move as deletion plus addition

`pkg/cli/transfer_diff.go` pairs a removed path with an added path only when the
file size and SHA-256 digest are identical. A file moved to another folder and
edited in the same operation is therefore reported as one deletion and one
addition. Ten such moves can cross the destructive-transfer threshold and
require `--force`, even though Git's similarity-based diff would classify them
as renames.

This is separate from the Git audit snapshot defect. The audit guard compares
real Git trees and can safely delegate similarity detection to `git diff -M`.
The transfer preflight receives archive manifests containing only path, size,
and digest; those facts cannot establish content similarity. Guessing from path
or size would weaken the data-loss guard by pairing unrelated replacement files
with real deletions. A safe improvement must compare bounded file content with a
documented similarity algorithm, deterministic one-to-one pairing, scale limits,
and adversarial tests before reducing the deletion count.

Status: pending. Not included in the audit rename-guard fix because changing the
transfer manifest and destructive-admission policy is a separate contract and
performance unit.
