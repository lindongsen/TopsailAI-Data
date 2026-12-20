//go:build unix

package cli

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// makeSpecialTarget creates a named pipe under dir and returns its path. It
// skips the test when the platform refuses to create one.
func makeSpecialTarget(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := unix.Mkfifo(path, 0o600); err != nil {
		t.Skipf("named pipe unavailable: %v", err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatalf("stat named pipe: %v", err)
	}
	if info.Mode().IsRegular() {
		t.Fatalf("named pipe %s reported as a regular file", path)
	}
	return path
}
