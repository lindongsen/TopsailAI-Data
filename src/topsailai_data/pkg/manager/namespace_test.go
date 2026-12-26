package manager

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/adapters"
	"github.com/topsailai/topsailai_data/pkg/adapters/local"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// TestNamespaceCreateParentPreservesChild prevents replacement of a child tree.
func TestNamespaceCreateParentPreservesChild(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	child, err := m.CreateObject(ctx, "child", CreateObjectOptions{
		Classify: []string{"parent"}, Data: newMarkdownData(t, "child", "child data"),
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(payloadDirForTest(t, m, child.DataRef), "child.md")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.CreateObject(ctx, "parent", CreateObjectOptions{Data: newMarkdownData(t, "parent", "parent data")})
	if !errors.Is(err, apperrors.ErrObjectExists) {
		t.Fatalf("parent create: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatalf("child changed: %q, %v", after, err)
	}
}

// TestNamespaceRejectsNestedCreateAndMove preserves existing object boundaries.
func TestNamespaceRejectsNestedCreateAndMove(t *testing.T) {
	m := newTestManager(t)
	ctx := context.Background()
	parent := createTestObject(t, m, "parent")
	child := createTestObject(t, m, "child")
	_, err := m.CreateObject(ctx, "nested", CreateObjectOptions{
		Classify: []string{"parent"}, Data: newMarkdownData(t, "nested", "nested data"),
	})
	if !errors.Is(err, apperrors.ErrObjectExists) {
		t.Fatalf("nested create: %v", err)
	}
	if err := m.MoveObject(ctx, child.ID, []string{"parent"}); !errors.Is(err, apperrors.ErrObjectExists) {
		t.Fatalf("nested move: %v", err)
	}
	for _, obj := range []string{parent.DataRef, child.DataRef} {
		if _, err := os.Stat(filepath.Join(payloadDirForTest(t, m, obj), filepath.Base(obj)+".md")); err != nil {
			t.Fatal(err)
		}
	}
}

// TestNamespaceManagerContention proves create and move honor the shared guard.
func TestNamespaceManagerContention(t *testing.T) {
	m := newTestManager(t)
	obj := createTestObject(t, m, "existing")
	lock, err := local.AcquireNamespaceLock(m.Root())
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	_, err = m.CreateObject(context.Background(), "new", CreateObjectOptions{Data: newMarkdownData(t, "new", "new data")})
	if !errors.Is(err, apperrors.ErrObjectLocked) {
		t.Fatalf("create ignored namespace lock: %v", err)
	}
	if err := m.MoveObject(context.Background(), obj.ID, []string{"work"}); !errors.Is(err, apperrors.ErrObjectLocked) {
		t.Fatalf("move ignored namespace lock: %v", err)
	}
}

// namespaceProbeArchive reports whether the namespace gate is free while a
// creation archive is being written.
type namespaceProbeArchive struct {
	adapters.ActualDataAdapter
	root     string
	observed *bool
}

// WriteArchive probes the namespace gate before delegating the archive write.
func (a namespaceProbeArchive) WriteArchive(ctx context.Context, ref string, r io.Reader) (string, error) {
	gate, err := local.AcquireNamespaceLock(a.root)
	if err == nil {
		*a.observed = true
		_ = gate.Release()
	}
	return a.ActualDataAdapter.WriteArchive(ctx, ref, r)
}

// TestNamespaceCreationReleasesGateBeforePayload proves the exclusive namespace
// gate covers only the namespace-changing prefix of creation. A large payload
// write must not refuse an unrelated object's operation, so the gate is free
// while the archive is written.
func TestNamespaceCreationReleasesGateBeforePayload(t *testing.T) {
	m := newTestManager(t)
	m.TrackStat = false
	free := false
	m.actual = namespaceProbeArchive{ActualDataAdapter: m.actual, root: m.Root(), observed: &free}
	if _, err := m.CreateObject(context.Background(), "probe", CreateObjectOptions{
		Data: newMarkdownData(t, "probe", "gate probe"),
	}); err != nil {
		t.Fatal(err)
	}
	if !free {
		t.Fatal("namespace gate was still held while the payload archive was written")
	}
}
