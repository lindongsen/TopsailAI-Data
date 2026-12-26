package gitstore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequireCleanScopesSharedRepositoryPaths(t *testing.T) {
	root := newStoreRoot(t)
	if _, err := Ensure(context.Background(), root, false); err != nil {
		t.Fatal(err)
	}
	objectDir := filepath.Join(root, "object", "demo")
	if err := os.MkdirAll(objectDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(objectDir, "demo.md"), []byte("tracked"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "unrelated"), []byte("tracked"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, root, "add", "-A")
	runTestGit(t, root, "-c", "user.name=test", "-c", "user.email=test@example.invalid", "commit", "--quiet", "-m", "base")
	if err := os.WriteFile(filepath.Join(root, "unrelated"), []byte("dirty"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RequireClean(context.Background(), root, "object/demo"); err != nil {
		t.Fatalf("unrelated dirt blocked object scope: %v", err)
	}
	if err := os.WriteFile(filepath.Join(objectDir, "demo.md"), []byte("dirty"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RequireClean(context.Background(), root, "object/demo"); err == nil || !strings.Contains(err.Error(), "not clean") {
		t.Fatalf("RequireClean error = %v, want object-scope refusal", err)
	}
}
