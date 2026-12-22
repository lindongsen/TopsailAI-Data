package filetool

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// binaryFixture is a short byte sample that is not valid UTF-8 and contains a
// NUL byte, the shape a PNG or JPEG header has.
var binaryFixture = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0x00, 0x00, 0x00, 0x0d}

// writeBinaryFixture writes a binary file and returns its path.
func writeBinaryFixture(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, binaryFixture, 0o644); err != nil {
		t.Fatalf("write binary fixture: %v", err)
	}
	return path
}

// readAllBytes reads one file and fails the test when it cannot be read.
func readAllBytes(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return data
}

// TestWriteRefusesBinaryTarget verifies a whole-file write is refused when the
// existing file holds binary content, and the file is left unchanged.
func TestWriteRefusesBinaryTarget(t *testing.T) {
	path := writeBinaryFixture(t, "photo.png")

	err := WriteFile(path, "text", WriteFileOptions{})
	if !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if !bytes.Equal(readAllBytes(t, path), binaryFixture) {
		t.Fatal("binary file was modified by a refused write")
	}
}

// TestWriteRefusesBinaryContent verifies binary replacement content is refused
// and the target is not created.
func TestWriteRefusesBinaryContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "new.txt")

	err := WriteFile(path, string(binaryFixture), WriteFileOptions{})
	if !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("refused write created the target: %v", statErr)
	}
}

// TestAppendRefusesBinaryTarget verifies an append into a binary file is
// refused and leaves the file unchanged.
func TestAppendRefusesBinaryTarget(t *testing.T) {
	path := writeBinaryFixture(t, "photo.png")

	err := AppendFile(path, "tail")
	if !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if !bytes.Equal(readAllBytes(t, path), binaryFixture) {
		t.Fatal("binary file was modified by a refused append")
	}
}

// TestAppendRefusesBinaryContent verifies binary appended content is refused
// and the text file keeps its previous content.
func TestAppendRefusesBinaryContent(t *testing.T) {
	path := writeFixture(t, "note.txt", "body\n")

	err := AppendFile(path, string(binaryFixture))
	if !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if got := string(readAllBytes(t, path)); got != "body\n" {
		t.Fatalf("refused append changed the file: %q", got)
	}
}

// TestSeekWriteRefusesBinaryTarget verifies a positional write is refused when
// the existing file holds binary content.
func TestSeekWriteRefusesBinaryTarget(t *testing.T) {
	path := writeBinaryFixture(t, "photo.png")

	if err := WriteFile(path, "x", WriteFileOptions{Seek: 2}); !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if err := WriteFile(path, "x", WriteFileOptions{Seek: 2, Insert: true}); !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal for insert, got %v", err)
	}
	if !bytes.Equal(readAllBytes(t, path), binaryFixture) {
		t.Fatal("binary file was modified by a refused positional write")
	}
}

// TestOverwriteLinesRefusesBinaryTarget verifies a line-range edit is refused
// on a binary file.
func TestOverwriteLinesRefusesBinaryTarget(t *testing.T) {
	path := writeBinaryFixture(t, "photo.png")

	_, err := OverwriteLines(path, OverwriteLinesOptions{StartNum: 1, EndNum: 1, Content: "x\n"})
	if !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if !bytes.Equal(readAllBytes(t, path), binaryFixture) {
		t.Fatal("binary file was modified by a refused line edit")
	}
}

// TestInsertRefusesBinaryTarget verifies an insertion is refused on a binary
// file.
func TestInsertRefusesBinaryTarget(t *testing.T) {
	path := writeBinaryFixture(t, "photo.png")

	_, err := InsertContent(path, InsertContentOptions{LineNum: 1, Content: "x"})
	if !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if !bytes.Equal(readAllBytes(t, path), binaryFixture) {
		t.Fatal("binary file was modified by a refused insertion")
	}
}

// TestOverwriteLinesRefusesBinaryContent verifies binary replacement content is
// refused even when the existing file is text.
func TestOverwriteLinesRefusesBinaryContent(t *testing.T) {
	path := writeFixture(t, "note.txt", "one\ntwo\n")

	_, err := OverwriteLines(path, OverwriteLinesOptions{StartNum: 1, EndNum: 1, Content: string(binaryFixture)})
	if !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if got := string(readAllBytes(t, path)); got != "one\ntwo\n" {
		t.Fatalf("refused edit changed the file: %q", got)
	}
}

// TestInsertRefusesBinaryContent verifies binary inserted content is refused
// even when the existing file is text.
func TestInsertRefusesBinaryContent(t *testing.T) {
	path := writeFixture(t, "note.txt", "one\ntwo\n")

	_, err := InsertContent(path, InsertContentOptions{LineNum: 1, Content: string(binaryFixture)})
	if !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if got := string(readAllBytes(t, path)); got != "one\ntwo\n" {
		t.Fatalf("refused insertion changed the file: %q", got)
	}
}

// TestWriteFileFromRefusesBinaryStream verifies a streamed write refuses binary
// content before the destination is touched, including when the source cannot
// seek (a pipe or an HTTP body).
func TestWriteFileFromRefusesBinaryStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "note.txt")
	reader := io.NopCloser(bytes.NewBuffer(append([]byte("head "), binaryFixture...)))

	err := WriteFileFrom(path, reader, nil)
	if !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if _, statErr := os.Stat(path); !os.IsNotExist(statErr) {
		t.Fatalf("refused streamed write created the target: %v", statErr)
	}
}

// TestAppendFromRefusesBinaryStream verifies a refused streamed append leaves
// the existing text unchanged.
func TestAppendFromRefusesBinaryStream(t *testing.T) {
	path := writeFixture(t, "note.txt", "body\n")
	reader := io.NopCloser(bytes.NewBuffer(binaryFixture))

	err := AppendFrom(path, reader, nil)
	if !errors.Is(err, ErrBinaryContent) {
		t.Fatalf("expected binary refusal, got %v", err)
	}
	if got := string(readAllBytes(t, path)); got != "body\n" {
		t.Fatalf("refused streamed append changed the file: %q", got)
	}
}

// TestWriteFileFromAcceptsTextStream verifies a text stream is still written
// unchanged, including content that ends with a complete multi-byte rune.
func TestWriteFileFromAcceptsTextStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "note.txt")
	body := "中文 body\n"

	if err := WriteFileFrom(path, strings.NewReader(body), nil); err != nil {
		t.Fatalf("text streamed write failed: %v", err)
	}
	if got := string(readAllBytes(t, path)); got != body {
		t.Fatalf("content = %q", got)
	}
}

// TestBinaryDetectorToleratesRuneCutByChunk verifies a text file whose multi-byte
// rune falls across the scan chunk boundary is not misreported as binary.
func TestBinaryDetectorToleratesRuneCutByChunk(t *testing.T) {
	var scanner binaryScanner
	line := []byte("a" + strings.Repeat("\u4e2d", 40000) + "z\n")
	// The first byte is ASCII, so a cut at offset 101 leaves one multi-byte
	// rune split across the two chunks.
	const cut = 101

	if scanner.check(line[:cut]) {
		t.Fatal("chunk ending inside a rune was reported binary")
	}
	if scanner.check(line[cut:]) {
		t.Fatal("following chunk was reported binary")
	}
}

// TestBinaryDetectorReportsInvalidSequence verifies a stray invalid byte is
// reported binary instead of being dropped.
func TestBinaryDetectorReportsInvalidSequence(t *testing.T) {
	var scanner binaryScanner
	if !scanner.check([]byte("text 0xff\xff more")) {
		t.Fatal("invalid UTF-8 sequence was not reported binary")
	}
}

// TestBinaryDetectorRefusesNonUTF8Text pins the documented narrowing: a
// Latin-1 or GBK payload carries no NUL byte but is not valid UTF-8, so the
// edit commands refuse it instead of guessing a charset.
func TestBinaryDetectorRefusesNonUTF8Text(t *testing.T) {
	cases := map[string][]byte{
		"latin1": {0x63, 0x61, 0x66, 0xe9, 0x20, 0x6e, 0x61, 0xef, 0x76, 0x65},
		"gbk":    {0xd6, 0xd0, 0xce, 0xc4, 0xc4, 0xda, 0xc8, 0xdd},
	}
	for name, content := range cases {
		var scanner binaryScanner
		if !scanner.check(content) {
			t.Fatalf("%s text was accepted; the predicate is NUL or invalid UTF-8", name)
		}
	}
}

// TestBinaryDetectorRefusesNULFreeBinary verifies a NUL-free invalid UTF-8
// payload is refused, because charset detection cannot separate it from text.
func TestBinaryDetectorRefusesNULFreeBinary(t *testing.T) {
	blob := []byte{0xff, 0xfe, 0x01, 0x7f, 0x80, 0x9f, 0xa0, 0xfe}
	if bytes.IndexByte(blob, 0) >= 0 {
		t.Fatal("fixture must not carry a NUL byte")
	}
	var scanner binaryScanner
	if !scanner.check(blob) {
		t.Fatal("NUL-free binary blob was accepted")
	}
}
