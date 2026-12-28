package gitstore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/adapters"
)

func TestCommitSelectedIncludesOnlyNamedPath(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	selected := filepath.Join(root, "object", "selected.md")
	pending := filepath.Join(root, "object", "pending.md")
	for name, content := range map[string]string{selected: "base selected\n", pending: "base pending\n"} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{selected: "changed selected\n", pending: "changed pending\n"} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := repo.CommitSelected(context.Background(), CommitOptions{Message: "selected", Paths: []string{"object/selected.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Created {
		t.Fatal("selected commit was not created")
	}
	show := runTestGit(t, root, "show", "--format=", "--name-only", "HEAD")
	if !strings.Contains(show, "object/selected.md") || strings.Contains(show, "object/pending.md") {
		t.Fatalf("selected commit paths = %q", show)
	}
	if got := runTestGit(t, root, "status", "--porcelain", "--", "object"); !strings.Contains(got, "object/pending.md") || strings.Contains(got, "object/selected.md") {
		t.Fatalf("status after selected commit = %q", got)
	}

	clean, err := repo.CommitSelected(context.Background(), CommitOptions{Message: "selected again", Paths: []string{"object/selected.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if clean.Created || clean.Hash != "" {
		t.Fatalf("clean selected result = %#v", clean)
	}

	if err := os.WriteFile(pending, []byte("staged pending\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, root, "add", "object/pending.md")
	if err := os.WriteFile(selected, []byte("selected after staged pending\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CommitSelected(context.Background(), CommitOptions{Message: "selected with staged pending", Paths: []string{"object/selected.md"}}); err != nil {
		t.Fatalf("unrelated staged path blocked selected commit: %v", err)
	}
	if got := runTestGit(t, root, "show", ":object/pending.md"); got != "staged pending\n" {
		t.Fatalf("unrelated staged content = %q, want preserved", got)
	}
}

func TestCommitSelectedRefusesPathOutsideStore(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.CommitSelected(context.Background(), CommitOptions{Message: "outside", Paths: []string{"../outside"}}); err == nil || !strings.Contains(err.Error(), "must stay inside the store") {
		t.Fatalf("outside path error = %v", err)
	}
}

func TestCommitSelectedRefusesDestructiveBulkDeletion(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(root, "object", "demo")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < adapters.DestructiveDeleteMinFiles+2; i++ {
		name := filepath.Join(payload, fmt.Sprintf("file-%02d", i))
		if err := os.WriteFile(name, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	before := strings.TrimSpace(runTestGit(t, root, "rev-parse", "HEAD"))
	for i := 0; i < adapters.DestructiveDeleteMinFiles; i++ {
		name := filepath.Join(payload, fmt.Sprintf("file-%02d", i))
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	_, err = repo.CommitSelected(context.Background(), CommitOptions{Message: "delete subset", Paths: []string{"object/demo"}})
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("candidate deletes %d of", adapters.DestructiveDeleteMinFiles)) {
		t.Fatalf("bulk deletion error = %v", err)
	}
	if after := strings.TrimSpace(runTestGit(t, root, "rev-parse", "HEAD")); after != before {
		t.Fatalf("HEAD moved from %s to %s", before, after)
	}
}

func TestCommitSelectedStagesUntrackedNamedPath(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(root, "object", "base.md")
	if err := os.WriteFile(base, []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	untracked := filepath.Join(root, "object", "untracked.md")
	if err := os.WriteFile(untracked, []byte("untracked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := repo.CommitSelected(context.Background(), CommitOptions{Message: "untracked", Paths: []string{"object/untracked.md"}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Created {
		t.Fatal("untracked selected commit was not created")
	}
	show := runTestGit(t, root, "show", "--format=", "--name-only", "HEAD")
	if !strings.Contains(show, "object/untracked.md") {
		t.Fatalf("untracked selected commit paths = %q", show)
	}
	if got := runTestGit(t, root, "status", "--porcelain", "--", "object"); strings.Contains(got, "object/untracked.md") {
		t.Fatalf("status after untracked selected commit = %q", got)
	}
}

func TestCommitSelectedStagesUntrackedAndModifiedPathsTogether(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	tracked := filepath.Join(root, "object", "tracked.md")
	if err := os.WriteFile(tracked, []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tracked, []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	untracked := filepath.Join(root, "object", "untracked.md")
	if err := os.WriteFile(untracked, []byte("untracked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := repo.CommitSelected(context.Background(), CommitOptions{
		Message: "mixed",
		Paths:   []string{"object/untracked.md", "object/tracked.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Created {
		t.Fatal("mixed selected commit was not created")
	}
	show := runTestGit(t, root, "show", "--format=", "--name-only", "HEAD")
	if !strings.Contains(show, "object/untracked.md") || !strings.Contains(show, "object/tracked.md") {
		t.Fatalf("mixed selected commit paths = %q", show)
	}
}

func TestCommitSelectedStagesUntrackedNamedDirectory(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	base := filepath.Join(root, "object", "base.md")
	if err := os.WriteFile(base, []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, "object", "fresh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.md"), []byte("a\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := repo.CommitSelected(context.Background(), CommitOptions{Message: "directory", Paths: []string{"object/fresh"}})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Created {
		t.Fatal("untracked directory commit was not created")
	}
	show := runTestGit(t, root, "show", "--format=", "--name-only", "HEAD")
	if !strings.Contains(show, "object/fresh/a.md") {
		t.Fatalf("untracked directory commit paths = %q", show)
	}
}

func TestCommitSelectedReportsMissingNamedPath(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "object", "base.md"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	_, err = repo.CommitSelected(context.Background(), CommitOptions{Message: "typo", Paths: []string{"object/nope.md"}})
	if err == nil || !strings.Contains(err.Error(), `path "object/nope.md" does not exist in the store`) {
		t.Fatalf("missing path error = %v", err)
	}
	if strings.Contains(err.Error(), "store/store") {
		t.Fatalf("missing path error repeats the store directory: %v", err)
	}
}
