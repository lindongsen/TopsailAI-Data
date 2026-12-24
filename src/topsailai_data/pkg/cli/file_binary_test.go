// Package cli tests that the "file" edit commands refuse binary content through
// the object-backed file system, the same shared layer the server uses.
package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/filetool"
)

// binaryContent is a short PNG-like sample that is not valid UTF-8 and holds a
// NUL byte.
var binaryContent = string([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d})

// TestFileWriteRefusesBinaryTargetThroughObjectFS verifies the CLI refuses an
// explicitly forced edit of a binary file and names the file in the error.
func TestFileWriteRefusesBinaryTargetThroughObjectFS(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":   "marker",
		"photo.png": binaryContent,
	})

	err := runFileCommandError(t, ctx, mgr, "write", "photo.png", "--content", "hello", "--object", "demo", "--force")
	if err == nil {
		t.Fatal("expected a binary refusal for file write")
	}
	if !errors.Is(err, filetool.ErrBinaryContent) {
		t.Fatalf("expected ErrBinaryContent, got %v", err)
	}
	message := err.Error()
	if !strings.Contains(message, `"photo.png"`) || !strings.Contains(message, "put") || !strings.Contains(message, "get") {
		t.Fatalf("refusal message is not actionable: %v", err)
	}
	if got := readObjectFile(t, ctx, mgr, "demo", "photo.png"); got != binaryContent {
		t.Fatal("refused write changed the binary file")
	}
}

// TestFileAppendRefusesBinaryContentFromFile verifies binary content supplied
// through --from is refused before the destination is touched.
func TestFileAppendRefusesBinaryContentFromFile(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":   "marker",
		"notes.txt": "body\n",
	})
	source := filepath.Join(t.TempDir(), "data.zip")
	if err := os.WriteFile(source, []byte(binaryContent), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	err := runFileCommandError(t, ctx, mgr, "append", "notes.txt", "--from", source, "--object", "demo")
	if !errors.Is(err, filetool.ErrBinaryContent) {
		t.Fatalf("expected ErrBinaryContent, got %v", err)
	}
	if got := readObjectFile(t, ctx, mgr, "demo", "notes.txt"); got != "body\n" {
		t.Fatalf("refused append changed the file: %q", got)
	}
}

// TestFileOverwriteLinesRefusesBinaryTargetThroughObjectFS verifies a line edit
// of a binary file inside an object is refused.
func TestFileOverwriteLinesRefusesBinaryTargetThroughObjectFS(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":   "marker",
		"mixed.bin": binaryContent,
	})

	err := runFileCommandError(t, ctx, mgr, "overwrite-lines", "mixed.bin", "1", "--content", "replaced", "--object", "demo")
	if !errors.Is(err, filetool.ErrBinaryContent) {
		t.Fatalf("expected ErrBinaryContent, got %v", err)
	}
	if got := readObjectFile(t, ctx, mgr, "demo", "mixed.bin"); got != binaryContent {
		t.Fatal("refused line edit changed the binary file")
	}
}

// TestFileInsertRefusesBinaryTargetThroughObjectFS verifies an insertion into a
// binary file inside an object is refused.
func TestFileInsertRefusesBinaryTargetThroughObjectFS(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":   "marker",
		"mixed.bin": binaryContent,
	})

	err := runFileCommandError(t, ctx, mgr, "insert", "mixed.bin", "1", "--content", "inserted", "--object", "demo")
	if !errors.Is(err, filetool.ErrBinaryContent) {
		t.Fatalf("expected ErrBinaryContent, got %v", err)
	}
	if got := readObjectFile(t, ctx, mgr, "demo", "mixed.bin"); got != binaryContent {
		t.Fatal("refused insertion changed the binary file")
	}
}

// TestFileWriteAcceptsTextInBinaryNamedFile verifies the check is content-based:
// a text payload in a binary-named file stays editable, and a text write still
// succeeds after the check runs.
func TestFileWriteAcceptsTextInBinaryNamedFile(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":   "marker",
		"photo.png": "plain text masquerading as an image\n",
	})

	runFileCommand(t, ctx, mgr, "write", "photo.png", "--content", "still text\n", "--force", "--object", "demo")
	if got := readObjectFile(t, ctx, mgr, "demo", "photo.png"); got != "still text\n" {
		t.Fatalf("text edit in a binary-named file failed: %q", got)
	}
}

// TestFileWriteRefusesBinaryContentFromStdin verifies a pipe on standard input
// is scanned before the destination is touched, so a refused piped write leaves
// the object without the new file.
func TestFileWriteRefusesBinaryContentFromStdin(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{"demo.md": "marker"})

	var err error
	withStdin(t, binaryContent, func() {
		err = runFileCommandError(t, ctx, mgr, "write", "piped.bin", "--object", "demo")
	})
	if !errors.Is(err, filetool.ErrBinaryContent) {
		t.Fatalf("expected ErrBinaryContent, got %v", err)
	}
	if rc, readErr := mgr.ReadActualFile(ctx, "demo", "piped.bin"); readErr == nil {
		_ = rc.Close()
		t.Fatal("refused piped write created the destination")
	}
}

// TestFileAppendFromRefusesBinaryContentThroughObjectFS verifies the streamed
// append path refuses binary content through the object-backed file system.
func TestFileAppendFromRefusesBinaryContentThroughObjectFS(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":   "marker",
		"notes.txt": "body\n",
	})
	target, err := objectFS(ctx, mgr, "demo")
	if err != nil {
		t.Fatalf("open object file system: %v", err)
	}

	reader := bytes.NewBufferString(binaryContent)
	if err := filetool.AppendFrom("notes.txt", reader, target); !errors.Is(err, filetool.ErrBinaryContent) {
		t.Fatalf("expected ErrBinaryContent for streamed append, got %v", err)
	}
	if got := readObjectFile(t, ctx, mgr, "demo", "notes.txt"); got != "body\n" {
		t.Fatalf("refused streamed append changed the file: %q", got)
	}
}
