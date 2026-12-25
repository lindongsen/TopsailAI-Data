package local

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// archiveEntry is one regular file placed into a test tar archive.
type archiveEntry struct {
	name    string
	content string
}

// buildArchive encodes entries into a complete tar archive.
func buildArchive(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, entry := range entries {
		hdr := &tar.Header{
			Name:     entry.name,
			Mode:     0o644,
			Size:     int64(len(entry.content)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatalf("write header %q: %v", entry.name, err)
		}
		if _, err := tw.Write([]byte(entry.content)); err != nil {
			t.Fatalf("write body %q: %v", entry.name, err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	return buf.Bytes()
}

// seedArchiveObject creates an object directory holding a marker and one extra
// file, and returns the absolute directory.
func seedArchiveObject(t *testing.T, root string) string {
	t.Helper()
	ref := filepath.Join(root, "object", "2026", "1111", "1200", "obj")
	if err := os.MkdirAll(ref, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ref, "obj.md"), []byte("# original\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ref, "keep.txt"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return ref
}

// requirePayloadIntact fails unless the seeded payload is unchanged and no
// staging directory remains beside the object directory.
func requirePayloadIntact(t *testing.T, ref string) {
	t.Helper()
	if got, err := os.ReadFile(filepath.Join(ref, "obj.md")); err != nil || string(got) != "# original\n" {
		t.Fatalf("obj.md changed: %q %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(ref, "keep.txt")); err != nil || string(got) != "keep\n" {
		t.Fatalf("keep.txt changed: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(ref, "new.txt")); !os.IsNotExist(err) {
		t.Fatalf("new.txt leaked into the payload: %v", err)
	}
	requireNoStagingDirectory(t, ref)
}

// requireNoStagingDirectory fails when a reserved staging entry remains beside
// the object directory.
func requireNoStagingDirectory(t *testing.T, ref string) {
	t.Helper()
	entries, err := os.ReadDir(filepath.Dir(ref))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), writeTempPrefix) {
			t.Fatalf("staging entry remains: %s", entry.Name())
		}
	}
}

// TestActualDataAdapterWriteArchiveFailedStreamPreservesPayload proves a read
// failure in the middle of the archive stream leaves the previous payload
// intact instead of clearing it first.
func TestActualDataAdapterWriteArchiveFailedStreamPreservesPayload(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewActualDataAdapter(root)
	if err := adapter.Init(ctx); err != nil {
		t.Fatal(err)
	}
	ref := seedArchiveObject(t, root)

	archive := buildArchive(t, []archiveEntry{
		{name: "obj.md", content: "# replaced\n"},
		{name: "new.txt", content: "new\n"},
	})
	// Hand over the first half of the archive, then fail like a client timeout.
	reader := &failingReader{data: archive[:len(archive)/2]}

	if _, err := adapter.WriteArchive(ctx, actualFixtureRef(t, root, ref), reader); err == nil {
		t.Fatal("expected the failed stream to be reported")
	}
	requirePayloadIntact(t, ref)
}

// TestActualDataAdapterWriteArchiveTruncatedTarPreservesPayload proves a tar
// stream cut at a block boundary after one complete entry is rejected. Such a
// stream ends with a clean io.EOF, so only the archive trailer distinguishes it
// from a complete archive.
func TestActualDataAdapterWriteArchiveTruncatedTarPreservesPayload(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewActualDataAdapter(root)
	if err := adapter.Init(ctx); err != nil {
		t.Fatal(err)
	}
	ref := seedArchiveObject(t, root)

	archive := buildArchive(t, []archiveEntry{
		{name: "obj.md", content: "# replaced\n"},
		{name: "new.txt", content: "new\n"},
	})
	// The first entry occupies one header block and one data block, so cutting
	// at 1024 bytes leaves a complete entry followed by end of stream.
	truncated := archive[:1024]

	if _, err := adapter.WriteArchive(ctx, actualFixtureRef(t, root, ref), bytes.NewReader(truncated)); err == nil {
		t.Fatal("expected the truncated archive to be rejected")
	}
	requirePayloadIntact(t, ref)
}

// TestActualDataAdapterWriteArchiveReplacesPayloadAtomically proves a complete
// archive replaces the whole payload and leaves no staging directory behind.
func TestActualDataAdapterWriteArchiveReplacesPayloadAtomically(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewActualDataAdapter(root)
	if err := adapter.Init(ctx); err != nil {
		t.Fatal(err)
	}
	ref := seedArchiveObject(t, root)

	archive := buildArchive(t, []archiveEntry{
		{name: "obj.md", content: "# replaced\n"},
		{name: "new.txt", content: "new\n"},
	})

	if _, err := adapter.WriteArchive(ctx, actualFixtureRef(t, root, ref), bytes.NewReader(archive)); err != nil {
		t.Fatalf("WriteArchive failed: %v", err)
	}

	if got, err := os.ReadFile(filepath.Join(ref, "obj.md")); err != nil || string(got) != "# replaced\n" {
		t.Fatalf("obj.md = %q %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(ref, "new.txt")); err != nil || string(got) != "new\n" {
		t.Fatalf("new.txt = %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(ref, "keep.txt")); !os.IsNotExist(err) {
		t.Fatalf("previous payload file survived replacement: %v", err)
	}
	requireNoStagingDirectory(t, ref)
}

// TestActualDataAdapterWriteArchiveMissingMarkdownPublishesNothing proves an
// archive without the mandatory Markdown is rejected before publication, so a
// new object directory is not created.
func TestActualDataAdapterWriteArchiveMissingMarkdownPublishesNothing(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewActualDataAdapter(root)
	if err := adapter.Init(ctx); err != nil {
		t.Fatal(err)
	}
	ref := filepath.Join(root, "object", "2026", "1111", "1200", "obj")

	archive := buildArchive(t, []archiveEntry{{name: "new.txt", content: "new\n"}})

	_, err := adapter.WriteArchive(ctx, actualFixtureRef(t, root, ref), bytes.NewReader(archive))
	if !errors.Is(err, apperrors.ErrMissingMarkdown) {
		t.Fatalf("expected ErrMissingMarkdown, got %v", err)
	}
	if _, err := os.Stat(ref); !os.IsNotExist(err) {
		t.Fatalf("object directory was published despite the rejection: %v", err)
	}
	requireNoStagingDirectory(t, ref)
}
