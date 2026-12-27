package gitstore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeQueryTestFile(t *testing.T, root, name, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestOpenRequiresExistingRepository(t *testing.T) {
	root := newStoreRoot(t)
	_, err := Open(context.Background(), root)
	if err == nil || !strings.Contains(err.Error(), "store has no Git repository") {
		t.Fatalf("Open error = %v", err)
	}
}

func TestCommitAndQueryHistory(t *testing.T) {
	ctx := context.Background()
	root := newStoreRoot(t)
	repo, err := Ensure(ctx, root, false)
	if err != nil {
		t.Fatal(err)
	}
	writeQueryTestFile(t, root, "object/demo/demo.md", "first\n")
	first, err := repo.Commit(ctx, "create demo")
	if err != nil {
		t.Fatal(err)
	}
	if !first.Created || first.Hash == "" {
		t.Fatalf("first commit = %#v", first)
	}
	unchanged, err := repo.Commit(ctx, "no changes")
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.Created || unchanged.Hash != "" {
		t.Fatalf("unchanged commit = %#v", unchanged)
	}
	writeQueryTestFile(t, root, "object/demo/demo.md", "second\n")
	second, err := repo.Commit(ctx, "update demo")
	if err != nil {
		t.Fatal(err)
	}

	commits, err := repo.Log(ctx, LogOptions{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(commits) != 1 || commits[0].Hash != second.Hash || commits[0].Subject != "update demo" {
		t.Fatalf("log = %#v", commits)
	}
	detail, err := repo.ShowCommit(ctx, first.Hash)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Commit.Subject != "create demo" || len(detail.Files) == 0 {
		t.Fatalf("show = %#v", detail)
	}
	tree, err := repo.Tree(ctx, first.Hash, "object/demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(tree) != 1 || tree[0].Path != "object/demo/demo.md" {
		t.Fatalf("tree = %#v", tree)
	}
	content, err := repo.ReadFileAtCommit(ctx, first.Hash, "object/demo/demo.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "first\n" {
		t.Fatalf("content = %q", content)
	}
	diff, err := repo.Diff(ctx, DiffOptions{From: first.Hash, To: second.Hash})
	if err != nil {
		t.Fatal(err)
	}
	if len(diff) != 1 || diff[0].Path != "object/demo/demo.md" || diff[0].Additions != 1 || diff[0].Deletions != 1 {
		t.Fatalf("diff = %#v", diff)
	}
}

func TestStatusAndDiffReportRenameDirection(t *testing.T) {
	ctx := context.Background()
	root := newStoreRoot(t)
	repo, err := Ensure(ctx, root, false)
	if err != nil {
		t.Fatal(err)
	}
	writeQueryTestFile(t, root, "object/demo/old.md", "same\n")
	base, err := repo.Commit(ctx, "base")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "object/demo/old.md"), filepath.Join(root, "object/demo/new.md")); err != nil {
		t.Fatal(err)
	}
	status, err := repo.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(status) != 2 || status[0].Status != " D" || status[0].Path != "object/demo/old.md" || status[1].Status != "??" || status[1].Path != "object/demo/new.md" {
		t.Fatalf("status = %#v", status)
	}
	diff, err := repo.Diff(ctx, DiffOptions{From: base.Hash})
	if err != nil {
		t.Fatal(err)
	}
	if len(diff) != 1 || diff[0].Status != "D" || diff[0].Path != "object/demo/old.md" {
		t.Fatalf("unstaged diff = %#v", diff)
	}
	moved, err := repo.Commit(ctx, "move demo file")
	if err != nil {
		t.Fatalf("rename commit was refused as deletion: %v", err)
	}
	if !moved.Created {
		t.Fatalf("rename commit = %#v", moved)
	}
	committedDiff, err := repo.Diff(ctx, DiffOptions{From: base.Hash, To: moved.Hash})
	if err != nil {
		t.Fatal(err)
	}
	if len(committedDiff) != 1 || committedDiff[0].OrigPath != "object/demo/old.md" || committedDiff[0].Path != "object/demo/new.md" || !strings.HasPrefix(committedDiff[0].Status, "R") {
		t.Fatalf("committed diff = %#v", committedDiff)
	}
}

func TestCommitValidationAndStagedGuard(t *testing.T) {
	ctx := context.Background()
	root := newStoreRoot(t)
	repo, err := Ensure(ctx, root, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Commit(ctx, "  "); err == nil || !strings.Contains(err.Error(), "commit message is required") {
		t.Fatalf("empty message error = %v", err)
	}
	writeQueryTestFile(t, root, "object/demo/demo.md", "staged\n")
	runTestGit(t, root, "add", "--", "object/demo/demo.md")
	if _, err := repo.Commit(ctx, "must refuse staged"); err == nil || !strings.Contains(err.Error(), "staged") {
		t.Fatalf("staged guard error = %v", err)
	}
}

func TestReadFileAtCommitRejectsUnsafeInputs(t *testing.T) {
	ctx := context.Background()
	root := newStoreRoot(t)
	repo, err := Ensure(ctx, root, false)
	if err != nil {
		t.Fatal(err)
	}
	writeQueryTestFile(t, root, "object/demo/demo.md", "body\n")
	result, err := repo.Commit(ctx, "create")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"../outside", "/absolute"} {
		if _, err := repo.ReadFileAtCommit(ctx, result.Hash, path); err == nil {
			t.Fatalf("ReadFileAtCommit accepted %q", path)
		}
	}
	if _, err := repo.ReadFileAtCommit(ctx, result.Hash, "object/demo"); err == nil || !strings.Contains(err.Error(), "not a file") {
		t.Fatalf("directory error = %v", err)
	}
	if _, err := repo.ResolveCommit(ctx, "--help"); err == nil {
		t.Fatal("ResolveCommit accepted option-like revision")
	}
}
