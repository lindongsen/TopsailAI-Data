package backend

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/topsailai/topsailai_data/pkg/gitstore"
)

func TestDeferredAuditCommitsOnlyAfterSuccessfulCommandFlush(t *testing.T) {
	root := newAuditStore(t)
	repository, err := gitstore.Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	audited := &auditedBackend{repository: repository, deferred: true}
	payload := filepath.Join(root, "object", "changed.md")
	if err := os.WriteFile(payload, []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := audited.snapshot(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if auditHeadExists(t, root) {
		t.Fatal("deferred audit committed before command flush")
	}

	audited.flushBestEffort(context.Background(), false)
	if !auditHeadExists(t, root) {
		t.Fatal("deferred audit did not commit after successful command flush")
	}
	firstHead := auditGit(t, root, "rev-parse", "HEAD")
	audited.flushBestEffort(context.Background(), false)
	if got := auditGit(t, root, "rev-parse", "HEAD"); got != firstHead {
		t.Fatalf("clean second flush changed HEAD from %q to %q", firstHead, got)
	}
}

func TestDeferredAuditDoesNotCommitFailedCommand(t *testing.T) {
	root := newAuditStore(t)
	repository, err := gitstore.Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	audited := &auditedBackend{repository: repository, deferred: true}
	if err := os.WriteFile(filepath.Join(root, "object", "partial.md"), []byte("partial\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	wantErr := errors.New("command failed")
	if got := audited.snapshot(context.Background(), wantErr); !errors.Is(got, wantErr) {
		t.Fatalf("snapshot error = %v, want %v", got, wantErr)
	}

	audited.flushBestEffort(context.Background(), false)
	if auditHeadExists(t, root) {
		t.Fatal("failed command created an audit commit")
	}
}

func TestDeferredAuditForcedFlushCommitsPendingLocalChanges(t *testing.T) {
	root := newAuditStore(t)
	repository, err := gitstore.Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	audited := &auditedBackend{repository: repository, deferred: true}
	if err := os.WriteFile(filepath.Join(root, "object", "pending.md"), []byte("pending\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	audited.flushBestEffort(context.Background(), true)
	if !auditHeadExists(t, root) {
		t.Fatal("forced flush did not commit pending local changes")
	}
}

func newAuditStore(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"meta", "object"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func auditHeadExists(t *testing.T, root string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--verify", "HEAD")
	cmd.Dir = root
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("git HEAD check exceeded deadline: %v", ctx.Err())
	}
	return err == nil
}

func auditGit(t *testing.T, root string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", root}, args...)...)
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("git %v exceeded deadline: %v", args, ctx.Err())
	}
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}
