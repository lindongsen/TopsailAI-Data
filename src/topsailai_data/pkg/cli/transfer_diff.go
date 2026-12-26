package cli

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"

	"github.com/topsailai/topsailai_data/pkg/adapters"
)

// transferFile is one regular payload file reduced to comparison facts.
type transferFile struct {
	Size   int64
	Digest string
}

// transferDiff is the observable effect of replacing one payload manifest with another.
type transferDiff struct {
	BeforeFiles int
	AfterFiles  int
	Added       int
	Renamed     int
	Modified    int
	Deleted     int
	BeforeBytes int64
	AfterBytes  int64
}

// ByteDelta returns the signed payload-byte difference.
func (d transferDiff) ByteDelta() int64 { return d.AfterBytes - d.BeforeBytes }

// Destructive reports whether the planned deletions cross the shared safety threshold.
func (d transferDiff) Destructive() bool {
	return adapters.DestructiveDeletion(d.BeforeFiles, d.Deleted)
}

// String renders the stable transfer report printed before every write.
func (d transferDiff) String() string {
	return fmt.Sprintf("data diff: added=%d renamed=%d modified=%d deleted=%d files_before=%d files_after=%d bytes_before=%d bytes_after=%d bytes_delta=%+d",
		d.Added, d.Renamed, d.Modified, d.Deleted, d.BeforeFiles, d.AfterFiles, d.BeforeBytes, d.AfterBytes, d.ByteDelta())
}

// archiveManifest hashes every regular payload entry and rejects an archive
// with no regular files. Adapter metadata markers do not describe user data.
func archiveManifest(data []byte) (map[string]transferFile, error) {
	files := make(map[string]transferFile)
	reader := tar.NewReader(bytes.NewReader(data))
	for {
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("read tar header: %w", err)
		}
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			continue
		}
		if adapters.IsMetadataMarker(header.Name) {
			continue
		}
		hasher := sha256.New()
		n, err := io.Copy(hasher, reader)
		if err != nil {
			return nil, fmt.Errorf("read tar entry %q: %w", header.Name, err)
		}
		files[header.Name] = transferFile{Size: n, Digest: hex.EncodeToString(hasher.Sum(nil))}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("archive contains no regular payload files")
	}
	return files, nil
}

// compareManifests computes additions, hash-inferred renames, modifications,
// deletions, and total byte change. Duplicate identical content is paired in
// sorted path order so the report is deterministic.
func compareManifests(before, after map[string]transferFile) transferDiff {
	diff := transferDiff{BeforeFiles: len(before), AfterFiles: len(after)}
	for _, file := range before {
		diff.BeforeBytes += file.Size
	}
	for _, file := range after {
		diff.AfterBytes += file.Size
	}

	deleted := make(map[string]transferFile)
	added := make(map[string]transferFile)
	for name, oldFile := range before {
		newFile, exists := after[name]
		if !exists {
			deleted[name] = oldFile
			continue
		}
		if oldFile != newFile {
			diff.Modified++
		}
	}
	for name, newFile := range after {
		if _, exists := before[name]; !exists {
			added[name] = newFile
		}
	}

	deletedByContent := pathsByContent(deleted)
	addedByContent := pathsByContent(added)
	for key, oldPaths := range deletedByContent {
		newPaths := addedByContent[key]
		pairs := min(len(oldPaths), len(newPaths))
		diff.Renamed += pairs
		for _, name := range oldPaths[pairs:] {
			_ = name
			diff.Deleted++
		}
		for _, name := range newPaths[pairs:] {
			_ = name
			diff.Added++
		}
		delete(addedByContent, key)
	}
	for _, paths := range addedByContent {
		diff.Added += len(paths)
	}
	return diff
}

// pathsByContent groups and sorts paths by an exact size-and-hash key.
func pathsByContent(files map[string]transferFile) map[string][]string {
	grouped := make(map[string][]string)
	for name, file := range files {
		key := fmt.Sprintf("%d:%s", file.Size, file.Digest)
		grouped[key] = append(grouped[key], name)
	}
	for key := range grouped {
		sort.Strings(grouped[key])
	}
	return grouped
}
