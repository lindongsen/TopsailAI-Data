// Tests for binary output safety: the --out option, the stdout binary guard,
// and the chunked binary scanner.
package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// TestGetOutWritesBinaryBytesExactly proves --out saves binary content byte for
// byte without touching stdout.
func TestGetOutWritesBinaryBytesExactly(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	payload := []byte{0x89, 'P', 'N', 'G', 0x00, 0xff, 0xfe, 0x0a, 0x0d}
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})
	if err := mgr.WriteActualFile(ctx, "bin", "photo.png", bytes.NewReader(payload)); err != nil {
		t.Fatalf("write payload: %v", err)
	}

	out := filepath.Join(tmp, "photo.png")
	var stdout string
	stdout = captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"get", "bin", "photo.png", "--out", out}); err != nil {
			t.Fatalf("get --out: %v", err)
		}
	})

	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read output: %v", err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("output = %x, want %x", got, payload)
	}
	if !strings.Contains(stdout, "wrote "+out) {
		t.Fatalf("stdout = %q, want it to name the written file", stdout)
	}
}

// TestGetOutAtomicFailureLeavesExistingFile proves a read failure part-way
// through leaves an existing destination untouched and removes the temporary
// file.
func TestGetOutAtomicFailureLeavesExistingFile(t *testing.T) {
	fb := newFakeBackend()
	fb.seed("bin", "# bin\n", nil, time.Now())
	fb.seedFile("bin", "photo.png", "partial")
	fb.streamErr = errors.New("stream broke")

	dir := t.TempDir()
	target := filepath.Join(dir, "photo.png")
	if err := os.WriteFile(target, []byte("keep me"), 0o644); err != nil {
		t.Fatalf("seed target: %v", err)
	}

	err := Run(t.Context(), fb, []string{"get", "bin", "photo.png", "--out", target})
	if err == nil {
		t.Fatal("expected an error from the failing stream")
	}
	got, readErr := os.ReadFile(target)
	if readErr != nil {
		t.Fatalf("read target: %v", readErr)
	}
	if string(got) != "keep me" {
		t.Fatalf("target = %q, want it untouched", got)
	}
	entries, readDirErr := os.ReadDir(dir)
	if readDirErr != nil {
		t.Fatalf("readdir: %v", readDirErr)
	}
	if len(entries) != 1 {
		t.Fatalf("directory has %d entries, want only the target", len(entries))
	}
}

// TestGetEmptyOutRejected proves --out with an empty value is refused instead
// of falling through to stdout.
func TestGetEmptyOutRejected(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})

	err := Run(ctx, mgr, []string{"get", "bin", "bin.md", "--out", ""})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "--out requires a path") {
		t.Fatalf("error = %v, want it to name --out", err)
	}
}

// TestGetOutRejectsDirectory proves --out refuses an existing folder before a
// temporary file is created beside it.
func TestGetOutRejectsDirectory(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})

	dir := filepath.Join(tmp, "folder")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	err := Run(ctx, mgr, []string{"get", "bin", "bin.md", "--out", dir})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "is a folder") {
		t.Fatalf("error = %v, want it to name the folder", err)
	}
}

// TestGetOutDashWritesStdout proves --out - writes text content to stdout.
func TestGetOutDashWritesStdout(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"get", "bin", "bin.md", "--out", "-"}); err != nil {
			t.Fatalf("get --out -: %v", err)
		}
	})
	if out != "# bin\n" {
		t.Fatalf("stdout = %q, want %q", out, "# bin\n")
	}
}

// TestGetOutDashRefusesBinary proves --out - is still the stdout path, so
// binary content is refused there like on any other stdout path.
func TestGetOutDashRefusesBinary(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})
	if err := mgr.WriteActualFile(ctx, "bin", "photo.png", bytes.NewReader([]byte{0x89, 'P', 'N', 'G', 0x00})); err != nil {
		t.Fatalf("write payload: %v", err)
	}

	var runErr error
	out := captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"get", "bin", "photo.png", "--out", "-"})
	})
	if runErr == nil {
		t.Fatal("expected --out - to refuse binary content")
	}
	if !strings.Contains(runErr.Error(), "--out") {
		t.Fatalf("error = %v, want it to name --out", runErr)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want nothing printed", out)
	}
}

// TestGetStdoutGuardRefusesBinary is the control test for the guard: binary
// content without --out is refused and the error names --out.
func TestGetStdoutGuardRefusesBinary(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})
	if err := mgr.WriteActualFile(ctx, "bin", "photo.png", bytes.NewReader([]byte{0x89, 'P', 'N', 'G', 0x00})); err != nil {
		t.Fatalf("write payload: %v", err)
	}

	var runErr error
	out := captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"get", "bin", "photo.png"})
	})
	if runErr == nil {
		t.Fatal("expected the stdout guard to refuse binary content")
	}
	if !errors.Is(runErr, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", runErr)
	}
	if !strings.Contains(runErr.Error(), "--out") {
		t.Fatalf("error = %v, want it to name --out", runErr)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want nothing printed", out)
	}
}

// TestGetStdoutGuardRefusesBinaryWithoutTTY proves the refusal does not depend
// on stdout being a terminal: the captured stdout in this test is a pipe, and
// binary content is still refused.
func TestGetStdoutGuardRefusesBinaryWithoutTTY(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})

	payload := []byte{0x00, 0x01, 0x02, 0xff, 0xfe, 0x0a, 0x0d}
	if err := mgr.WriteActualFile(ctx, "bin", "payload.bin", bytes.NewReader(payload)); err != nil {
		t.Fatalf("write payload: %v", err)
	}

	var runErr error
	out := captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"get", "bin", "payload.bin"})
	})
	if runErr == nil {
		t.Fatal("expected the guard to refuse binary content on a redirected stdout")
	}
	if !errors.Is(runErr, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", runErr)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want nothing printed", out)
	}
}

// TestGetStdoutGuardAllowsText proves the guard does not refuse text content
// printed to stdout without --out.
func TestGetStdoutGuardAllowsText(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})

	var runErr error
	out := captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"get", "bin", "bin.md"})
	})
	if runErr != nil {
		t.Fatalf("text on stdout must pass: %v", runErr)
	}
	if out != "# bin\n" {
		t.Fatalf("stdout = %q, want %q", out, "# bin\n")
	}
}

// TestGetStdoutGuardRefusesBinaryAfterTextPrefix proves the guard inspects
// every chunk, so a text prefix longer than the old 8 KiB sample cannot hide
// binary data that follows.
func TestGetStdoutGuardRefusesBinaryAfterTextPrefix(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})

	payload := append(bytes.Repeat([]byte("a"), 9000), 0x00, 0xff)
	if err := mgr.WriteActualFile(ctx, "bin", "mixed.bin", bytes.NewReader(payload)); err != nil {
		t.Fatalf("write payload: %v", err)
	}

	var runErr error
	captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"get", "bin", "mixed.bin"})
	})
	if runErr == nil {
		t.Fatal("expected the guard to refuse binary content after a text prefix")
	}
	if !strings.Contains(runErr.Error(), "binary") {
		t.Fatalf("error = %v, want a binary refusal", runErr)
	}
}

// TestGetArchiveStdoutRefuses proves get-archive refuses a tar stream on
// stdout and names --out, because the archive is binary.
func TestGetArchiveStdoutRefuses(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})

	var runErr error
	out := captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"get-archive", "bin"})
	})
	if runErr == nil {
		t.Fatal("expected get-archive to refuse a tar stream on stdout")
	}
	if !strings.Contains(runErr.Error(), "--out") {
		t.Fatalf("error = %v, want it to name --out", runErr)
	}
	if out != "" {
		t.Fatalf("stdout = %q, want nothing printed", out)
	}
}

// TestGetArchiveOutWritesArchive proves get-archive --out writes the tar stream
// to a local file.
func TestGetArchiveOutWritesArchive(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, mgr, "bin", map[string]string{"bin.md": "# bin\n"})

	out := filepath.Join(tmp, "bin.tar")
	captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"get-archive", "bin", "--out", out}); err != nil {
			t.Fatalf("get-archive --out: %v", err)
		}
	})
	info, err := os.Stat(out)
	if err != nil {
		t.Fatalf("stat archive: %v", err)
	}
	if info.Size() == 0 {
		t.Fatal("archive file is empty")
	}
}

// TestBinaryScannerChunkBoundary proves a multi-byte rune split across chunks
// is not misreported as binary, while a NUL byte in a later chunk is caught.
func TestBinaryScannerChunkBoundary(t *testing.T) {
	text := []byte("中文内容")
	split := 1
	var scanner binaryScanner
	if scanner.check(text[:split]) {
		t.Fatal("a split rune must not be reported as binary")
	}
	if scanner.check(text[split:]) {
		t.Fatal("the completed rune must not be reported as binary")
	}

	var nulScanner binaryScanner
	if nulScanner.check([]byte("text")) {
		t.Fatal("plain text must not be reported as binary")
	}
	if !nulScanner.check([]byte("more\x00data")) {
		t.Fatal("a NUL byte in a later chunk must be reported as binary")
	}
}
