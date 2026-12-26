package cli

import (
	"archive/tar"
	"bytes"
	"strings"
	"testing"
	"time"
)

// tarEntry describes one entry a test packs into a tar archive.
type tarEntry struct {
	name     string
	content  string
	dir      bool
	mode     int64
	modified time.Time
}

// packTar builds a tar archive from the given entries, so a test can vary
// header metadata and entry order while keeping the payload identical.
func packTar(t *testing.T, entries []tarEntry) []byte {
	t.Helper()

	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, entry := range entries {
		header := &tar.Header{
			Name:     entry.name,
			Mode:     entry.mode,
			ModTime:  entry.modified,
			Typeflag: tar.TypeReg,
			Size:     int64(len(entry.content)),
		}
		if entry.dir {
			header.Typeflag = tar.TypeDir
			header.Size = 0
		}
		if header.Mode == 0 {
			header.Mode = 0o644
		}
		if err := tw.WriteHeader(header); err != nil {
			t.Fatalf("write header %q: %v", entry.name, err)
		}
		if !entry.dir {
			if _, err := tw.Write([]byte(entry.content)); err != nil {
				t.Fatalf("write body %q: %v", entry.name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	return buf.Bytes()
}

// TestArchiveDigestIgnoresHeaderMetadata proves two archives holding the same
// files compare equal even when their tar headers differ in mtime and mode.
func TestArchiveDigestIgnoresHeaderMetadata(t *testing.T) {
	first := packTar(t, []tarEntry{
		{name: "a.md", content: "# a\n", mode: 0o644, modified: time.Unix(1000, 0)},
	})
	second := packTar(t, []tarEntry{
		{name: "a.md", content: "# a\n", mode: 0o600, modified: time.Unix(2000, 0)},
	})

	firstDigest, err := archiveDigest(first)
	if err != nil {
		t.Fatalf("digest first: %v", err)
	}
	secondDigest, err := archiveDigest(second)
	if err != nil {
		t.Fatalf("digest second: %v", err)
	}
	if firstDigest != secondDigest {
		t.Fatalf("digests differ for identical payloads: %s vs %s", firstDigest, secondDigest)
	}
}

// TestArchiveDigestIgnoresEntryOrder proves the digest is canonical: the same
// files packed in a different order produce the same digest.
func TestArchiveDigestIgnoresEntryOrder(t *testing.T) {
	forward := packTar(t, []tarEntry{
		{name: "a.md", content: "# a\n"},
		{name: "b.md", content: "# b\n"},
	})
	reverse := packTar(t, []tarEntry{
		{name: "b.md", content: "# b\n"},
		{name: "a.md", content: "# a\n"},
	})

	forwardDigest, err := archiveDigest(forward)
	if err != nil {
		t.Fatalf("digest forward: %v", err)
	}
	reverseDigest, err := archiveDigest(reverse)
	if err != nil {
		t.Fatalf("digest reverse: %v", err)
	}
	if forwardDigest != reverseDigest {
		t.Fatalf("digests differ for reordered entries: %s vs %s", forwardDigest, reverseDigest)
	}
}

// TestArchiveDigestIgnoresMetadataMarkers proves the adapter's reserved
// replacement files do not affect the digest, because extraction skips them.
func TestArchiveDigestIgnoresMetadataMarkers(t *testing.T) {
	plain := packTar(t, []tarEntry{
		{name: "a.md", content: "# a\n"},
	})
	withMarker := packTar(t, []tarEntry{
		{name: "a.md", content: "# a\n"},
		{name: ".topsailai-data-write-1234", content: "partial"},
	})

	plainDigest, err := archiveDigest(plain)
	if err != nil {
		t.Fatalf("digest plain: %v", err)
	}
	markerDigest, err := archiveDigest(withMarker)
	if err != nil {
		t.Fatalf("digest with marker: %v", err)
	}
	if plainDigest != markerDigest {
		t.Fatalf("metadata marker changed the digest: %s vs %s", plainDigest, markerDigest)
	}
}

// TestArchiveDigestDetectsContentDifference proves a changed file body changes
// the digest, which is what makes an equal timestamp push instead of skip.
func TestArchiveDigestDetectsContentDifference(t *testing.T) {
	first := packTar(t, []tarEntry{
		{name: "a.md", content: "# a\n"},
	})
	second := packTar(t, []tarEntry{
		{name: "a.md", content: "# b\n"},
	})

	firstDigest, err := archiveDigest(first)
	if err != nil {
		t.Fatalf("digest first: %v", err)
	}
	secondDigest, err := archiveDigest(second)
	if err != nil {
		t.Fatalf("digest second: %v", err)
	}
	if firstDigest == secondDigest {
		t.Fatalf("digest ignored a content difference: %s", firstDigest)
	}
}

// TestArchiveDigestDetectsAddedAndRenamedFiles proves a new file and a renamed
// file both change the digest.
func TestArchiveDigestDetectsAddedAndRenamedFiles(t *testing.T) {
	base := packTar(t, []tarEntry{
		{name: "a.md", content: "# a\n"},
	})
	added := packTar(t, []tarEntry{
		{name: "a.md", content: "# a\n"},
		{name: "b.md", content: "# b\n"},
	})
	renamed := packTar(t, []tarEntry{
		{name: "c.md", content: "# a\n"},
	})

	baseDigest, err := archiveDigest(base)
	if err != nil {
		t.Fatalf("digest base: %v", err)
	}
	addedDigest, err := archiveDigest(added)
	if err != nil {
		t.Fatalf("digest added: %v", err)
	}
	renamedDigest, err := archiveDigest(renamed)
	if err != nil {
		t.Fatalf("digest renamed: %v", err)
	}
	if baseDigest == addedDigest {
		t.Fatalf("digest ignored an added file: %s", baseDigest)
	}
	if baseDigest == renamedDigest {
		t.Fatalf("digest ignored a renamed file: %s", baseDigest)
	}
}

// TestArchiveDigestRecordsDirectories proves a directory entry is part of the
// digest, so an empty folder difference is not silently equal.
func TestArchiveDigestRecordsDirectories(t *testing.T) {
	flat := packTar(t, []tarEntry{
		{name: "a.md", content: "# a\n"},
	})
	nested := packTar(t, []tarEntry{
		{name: "sub/", dir: true},
		{name: "sub/a.md", content: "# a\n"},
	})

	flatDigest, err := archiveDigest(flat)
	if err != nil {
		t.Fatalf("digest flat: %v", err)
	}
	nestedDigest, err := archiveDigest(nested)
	if err != nil {
		t.Fatalf("digest nested: %v", err)
	}
	if flatDigest == nestedDigest {
		t.Fatalf("digest ignored the directory layout: %s", flatDigest)
	}
}
// TestArchiveDigestRejectsMalformedArchive proves a truncated archive reports
// an error instead of a digest, so sync fails loudly rather than guessing.
func TestArchiveDigestRejectsMalformedArchive(t *testing.T) {
	archive := packTar(t, []tarEntry{
		{name: "a.md", content: strings.Repeat("# a\n", 400)},
	})
	if _, err := archiveDigest(archive[:1000]); err == nil {
		t.Fatal("archiveDigest accepted a truncated archive")
	}
}

// TestSameTagSetIgnoresOrderAndDuplicates proves the tag comparison is a set
// comparison, so a reordered or duplicated tag list is not a difference.
func TestSameTagSetIgnoresOrderAndDuplicates(t *testing.T) {
	cases := []struct {
		name string
		a    []string
		b    []string
		want bool
	}{
		{"identical", []string{"a", "b"}, []string{"a", "b"}, true},
		{"reordered", []string{"a", "b"}, []string{"b", "a"}, true},
		{"duplicated", []string{"a", "a"}, []string{"a"}, true},
		{"missing", []string{"a", "b"}, []string{"a"}, false},
		{"different", []string{"a"}, []string{"b"}, false},
		{"both empty", nil, []string{}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := sameTagSet(tc.a, tc.b); got != tc.want {
				t.Fatalf("sameTagSet(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}
