package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// TestRelativePathErrorRewritesHostPath verifies both operating-system paths of
// a PathError and a LinkError are replaced while the cause stays observable.
func TestRelativePathErrorRewritesHostPath(t *testing.T) {
	cause := &os.PathError{Op: "lstat", Path: "/host/store/object/a/b.txt", Err: os.ErrNotExist}
	got := relativePathError(cause, "a/b.txt")
	if !errors.Is(got, os.ErrNotExist) {
		t.Fatalf("cause lost: %v", got)
	}
	if strings.Contains(got.Error(), "/host/store") || !strings.Contains(got.Error(), `lstat a/b.txt`) {
		t.Fatalf("unexpected message: %q", got.Error())
	}
	link := &os.LinkError{Op: "rename", Old: "/host/store/a", New: "/host/store/b", Err: os.ErrPermission}
	got = relativeLinkError(link, "a", "b")
	if !errors.Is(got, os.ErrPermission) {
		t.Fatalf("link cause lost: %v", got)
	}
	if strings.Contains(got.Error(), "/host/store") || !strings.Contains(got.Error(), "rename a b") {
		t.Fatalf("unexpected link message: %q", got.Error())
	}
	if relativePathError(nil, "x") != nil {
		t.Fatal("nil error must stay nil")
	}
}

// TestDisplayPathNeverReturnsHostPath verifies a path is shown relative to the
// store and a path outside it keeps only its base name.
func TestDisplayPathNeverReturnsHostPath(t *testing.T) {
	root := "/host/store"
	if got := displayPath(root, root); got != "." {
		t.Fatalf("root display = %q, want .", got)
	}
	if got := displayPath(root, "/host/store/object/2026/x"); got != "object/2026/x" {
		t.Fatalf("relative display = %q", got)
	}
	if got := displayPath(root, "/outside/file.txt"); got != "file.txt" {
		t.Fatalf("outside display = %q", got)
	}
	if got := displayPath(root, "/"); strings.Contains(got, root) {
		t.Fatalf("filesystem root display leaks the host root: %q", got)
	}
}

// TestSanitizePathErrorKeepsUserPath verifies a user source path outside the
// store is left untouched, so a message still names the file the caller chose.
func TestSanitizePathErrorKeepsUserPath(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "plain.txt")
	err := &os.PathError{Op: "open", Path: outside, Err: os.ErrNotExist}
	if got := sanitizePathError(root, err); got.Error() != err.Error() {
		t.Fatalf("outside path rewritten: %q", got.Error())
	}
	inside := filepath.Join(root, "object", "2026", "x")

	err = &os.PathError{Op: "open", Path: inside, Err: os.ErrNotExist}
	got := sanitizePathError(root, err)
	if strings.Contains(got.Error(), root) || !strings.Contains(got.Error(), "object/2026/x") {
		t.Fatalf("inside path not sanitized: %q", got.Error())
	}
}

// TestLongPayloadFilenameErrorHidesHostPath verifies a filename the operating
// system rejects reports only the payload name, never the store root.
func TestLongPayloadFilenameErrorHidesHostPath(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewActualDataAdapter(root)
	refPath := filepath.Join(root, "object", "2026", "1111", "1200", "obj")
	if err := os.MkdirAll(refPath, 0o755); err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 300) + ".txt"
	_, err := adapter.WriteFile(ctx, actualFixtureRef(t, root, refPath), long, strings.NewReader("data"))
	if err == nil {
		t.Fatal("expected an error for an overlong filename")
	}
	message := err.Error()
	if strings.Contains(message, root) {
		t.Fatalf("error leaks host path: %q", message)
	}
	if !strings.Contains(message, `"`+long+`"`) {
		t.Fatalf("error lost the payload name: %q", message)
	}
}

// TestNamespaceLockMessageHidesHostPath verifies a namespace gate that is not a
// regular file names the gate file only, never the store root.
func TestNamespaceLockMessageHidesHostPath(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, namespaceLockName), 0o755); err != nil {
		t.Fatal(err)
	}
	lock, err := AcquireNamespaceLock(root)
	if lock != nil {
		_ = lock.Release()
		t.Fatal("unsafe namespace leaf acquired")
	}
	if !errors.Is(err, apperrors.ErrInvalidPath) {
		t.Fatalf("got %v, want invalid path", err)
	}
	if message := err.Error(); strings.Contains(message, root) || !strings.Contains(message, namespaceLockName) {
		t.Fatalf("unexpected namespace lock message: %q", message)
	}
}

// TestMetadataDirectoryMessageHidesHostPath verifies a metadata node that is a
// file reports the store-relative name, never the store root.
func TestMetadataDirectoryMessageHidesHostPath(t *testing.T) {
	root := t.TempDir()
	layout, err := NewStoreLayout(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(layout.MetaRoot(), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(layout.MetaRoot(), "zz"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	err = checkMetadataDirectory(filepath.Join(layout.MetaRoot(), "zz"), displayPath(root, filepath.Join(layout.MetaRoot(), "zz")))
	if !errors.Is(err, apperrors.ErrInvalidPath) {
		t.Fatalf("got %v, want invalid path", err)
	}
	if message := err.Error(); strings.Contains(message, root) || !strings.Contains(message, "meta/zz") {
		t.Fatalf("unexpected metadata message: %q", message)
	}
}
