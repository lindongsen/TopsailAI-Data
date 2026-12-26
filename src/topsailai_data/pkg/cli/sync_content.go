package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"

	"github.com/topsailai/topsailai_data/pkg/adapters"
	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// sameContent reports whether two copies of one object carry the same
// transferable content: the description, the tag set, and the payload. It is
// what lets sync decide an equal-timestamp pair instead of trusting the
// timestamp alone, because a content change can leave UpdatedAt unchanged.
func sameContent(ctx context.Context, local, remote backend.Backend, localObj, remoteObj *models.Object) (bool, error) {
	if localObj.Description != remoteObj.Description {
		return false, nil
	}
	if !sameTagSet(localObj.Tags, remoteObj.Tags) {
		return false, nil
	}
	localDigest, err := payloadDigest(ctx, local, localObj.ID)
	if err != nil {
		return false, fmt.Errorf("digest local payload: %w", err)
	}
	remoteDigest, err := payloadDigest(ctx, remote, remoteObj.ID)
	if err != nil {
		return false, fmt.Errorf("digest remote payload: %w", err)
	}
	return localDigest == remoteDigest, nil
}

// sameTagSet reports whether two tag lists name the same set, ignoring order
// and duplicates.
func sameTagSet(a, b []string) bool {
	setA := make(map[string]bool, len(a))
	for _, tag := range a {
		setA[tag] = true
	}
	setB := make(map[string]bool, len(b))
	for _, tag := range b {
		setB[tag] = true
	}
	if len(setA) != len(setB) {
		return false
	}
	for tag := range setA {
		if !setB[tag] {
			return false
		}
	}
	return true
}

// payloadDigest returns a canonical digest of one object's payload. The read
// runs without read tracking, so comparing content does not make the object
// look as if a user had opened it.
func payloadDigest(ctx context.Context, b backend.Backend, id models.ObjectID) (string, error) {
	rc, err := b.ReadActualArchive(manager.WithoutReadTracking(ctx), id)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		return "", err
	}
	return archiveDigest(data)
}

// archiveDigest hashes the entries of a tar archive in sorted name order. Tar
// header metadata such as mtime, mode, and owner is excluded, and so are the
// adapter's reserved metadata markers, so two archives holding the same files
// compare equal however they were packed.
func archiveDigest(data []byte) (string, error) {
	entries, err := archiveEntries(data)
	if err != nil {
		return "", err
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].name != entries[j].name {
			return entries[i].name < entries[j].name
		}
		return entries[i].kind < entries[j].kind
	})

	hasher := sha256.New()
	for _, entry := range entries {
		fmt.Fprintf(hasher, "%s\x00%s\x00%s\n", entry.kind, entry.name, entry.digest)
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}

// archiveEntry is one payload entry reduced to what content comparison cares
// about: its kind, its cleaned relative name, and the digest of its bytes.
type archiveEntry struct {
	kind   string
	name   string
	digest string
}

// archiveEntries reads every payload entry of a tar archive. A directory is
// recorded by name only; a regular file is recorded with the digest of its
// bytes. Metadata markers and the archive root are skipped.
func archiveEntries(data []byte) ([]archiveEntry, error) {
	var entries []archiveEntry
	reader := tar.NewReader(bytes.NewReader(data))
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return entries, nil
		}
		if err != nil {
			return nil, fmt.Errorf("read tar header: %w", err)
		}
		if adapters.IsMetadataMarker(path.Base(header.Name)) {
			continue
		}
		name := path.Clean(strings.TrimPrefix(header.Name, "./"))
		if name == "." || name == "" {
			continue
		}
		switch header.Typeflag {
		case tar.TypeDir:
			entries = append(entries, archiveEntry{kind: "dir", name: name})
		case tar.TypeReg, tar.TypeRegA:
			hasher := sha256.New()
			if _, err := io.Copy(hasher, reader); err != nil {
				return nil, fmt.Errorf("read tar entry %q: %w", header.Name, err)
			}
			entries = append(entries, archiveEntry{
				kind:   "file",
				name:   name,
				digest: hex.EncodeToString(hasher.Sum(nil)),
			})
		}
	}
}
