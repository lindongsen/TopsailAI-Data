package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// TestPutDirectorySourceRejected verifies put --from pointing at a directory is
// refused before the write starts, naming the source instead of leaking the
// host path of the temporary file the local adapter tried to copy into.
func TestPutDirectorySourceRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	createTestObject(t, ctx, mgr, "demo")

	dir := filepath.Join(tmp, "outdir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	err := Run(ctx, mgr, []string{"put", "demo", "pd.txt", "--from", dir})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "read "+dir+": is a directory") {
		t.Errorf("error = %v, want read %s: is a directory", err, dir)
	}
	if strings.Contains(err.Error(), ".topsailai-data-write-") {
		t.Errorf("error leaks adapter temporary path: %v", err)
	}
}

// TestFileWriteDirectorySourceRejected verifies file write --from pointing at a
// directory is refused before the write starts, naming the source instead of
// leaking the host path of the adapter temporary file.
func TestFileWriteDirectorySourceRejected(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{"demo.md": "marker"})

	dir := t.TempDir()
	err := runFileCommandError(t, ctx, mgr, "write", "fwd.txt", "--from", dir, "--object", "demo")
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "read "+dir+": is a directory") {
		t.Errorf("error = %v, want read %s: is a directory", err, dir)
	}
	if strings.Contains(err.Error(), ".topsailai-data-write-") {
		t.Errorf("error leaks adapter temporary path: %v", err)
	}
}
