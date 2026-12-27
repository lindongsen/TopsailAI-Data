package backend

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/topsailai/topsailai_data/pkg/gitstore"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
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

// TestDeferredAuditRecordsAdmittedTransferDeletion proves a transfer that
// passed the admission gate records its bulk deletion in the audit snapshot
// instead of leaving the store dirty.
func TestDeferredAuditRecordsAdmittedTransferDeletion(t *testing.T) {
	root := newAuditStore(t)
	repository, err := gitstore.Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(root, "object", "demo")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		name := filepath.Join(payload, fmt.Sprintf("file-%02d", i))
		if err := os.WriteFile(name, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := repository.Snapshot(context.Background()); err != nil {
		t.Fatalf("initial snapshot: %v", err)
	}
	before := auditGit(t, root, "rev-parse", "HEAD")

	audited := &auditedBackend{Backend: &transferAuditBackend{payload: payload}, repository: repository, deferred: true}
	if _, err := audited.TransferObject(context.Background(), "demo", manager.TransferObjectOptions{}); err != nil {
		t.Fatalf("transfer: %v", err)
	}
	audited.flushBestEffort(context.Background(), false)

	after := auditGit(t, root, "rev-parse", "HEAD")
	if after == before {
		t.Fatal("admitted transfer deletion did not move HEAD")
	}
	show := auditGit(t, root, "show", "--format=", "--name-status", "HEAD")
	if !strings.Contains(show, "D\tobject/demo/file-00") {
		t.Fatalf("admitted transfer deletion missing from snapshot: %s", show)
	}
}

// TestDeferredAuditStillRefusesUnadmittedBulkDeletion proves a deletion that no
// admission gate reviewed is still refused by the audit ceiling.
func TestDeferredAuditStillRefusesUnadmittedBulkDeletion(t *testing.T) {
	root := newAuditStore(t)
	repository, err := gitstore.Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(root, "object", "demo")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		name := filepath.Join(payload, fmt.Sprintf("file-%02d", i))
		if err := os.WriteFile(name, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := repository.Snapshot(context.Background()); err != nil {
		t.Fatalf("initial snapshot: %v", err)
	}
	before := auditGit(t, root, "rev-parse", "HEAD")
	for i := 0; i < 20; i++ {
		if err := os.Remove(filepath.Join(payload, fmt.Sprintf("file-%02d", i))); err != nil {
			t.Fatal(err)
		}
	}
	audited := &auditedBackend{repository: repository, deferred: true}
	if err := audited.snapshot(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	audited.flushBestEffort(context.Background(), false)
	if after := auditGit(t, root, "rev-parse", "HEAD"); after != before {
		t.Fatalf("unadmitted bulk deletion moved HEAD from %s to %s", before, after)
	}
}

// transferAuditBackend removes half of one payload to simulate an admitted
// whole-object transfer.
type transferAuditBackend struct {
	Backend
	payload string
}

func (b *transferAuditBackend) TransferObject(context.Context, models.ObjectID, manager.TransferObjectOptions) (*models.Object, error) {
	for i := 0; i < 20; i++ {
		if err := os.Remove(filepath.Join(b.payload, fmt.Sprintf("file-%02d", i))); err != nil {
			return nil, err
		}
	}
	return &models.Object{ID: "demo"}, nil
}

func TestAuditedBackendPreservesQuietReadSeam(t *testing.T) {
	underlying := &quietAuditBackend{}
	wrapped := NewAuditedBackend(underlying, nil)
	quiet, ok := wrapped.(QuietBackend)
	if !ok {
		t.Fatal("audited backend must preserve the quiet read seam")
	}
	files, err := quiet.ListActualFilesQuiet(context.Background(), "demo")
	if err != nil || len(files) != 1 || files[0] != "demo.md" {
		t.Fatalf("quiet list = %v, error = %v", files, err)
	}
	rc, err := quiet.ReadActualFileQuiet(context.Background(), "demo", "demo.md")
	if err != nil {
		t.Fatalf("quiet read: %v", err)
	}
	defer rc.Close()
	content, err := io.ReadAll(rc)
	if err != nil || string(content) != "content" {
		t.Fatalf("quiet content = %q, error = %v", content, err)
	}
	if underlying.countingList || underlying.countingRead {
		t.Fatal("audited quiet read fell back to counting operations")
	}
}

type quietAuditBackend struct {
	Backend
	countingList bool
	countingRead bool
}

func (b *quietAuditBackend) ListActualFilesQuiet(context.Context, models.ObjectID) ([]string, error) {
	return []string{"demo.md"}, nil
}

func (b *quietAuditBackend) ReadActualFileQuiet(context.Context, models.ObjectID, string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("content")), nil
}

func (b *quietAuditBackend) ListActualFiles(context.Context, models.ObjectID) ([]string, error) {
	b.countingList = true
	return nil, nil
}

func (b *quietAuditBackend) ReadActualFile(context.Context, models.ObjectID, string) (io.ReadCloser, error) {
	b.countingRead = true
	return io.NopCloser(strings.NewReader("counted")), nil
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
