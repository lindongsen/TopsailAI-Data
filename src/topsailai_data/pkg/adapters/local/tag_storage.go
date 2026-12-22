package local

import (
	"bufio"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

const maxStoredTagBytes = 64 * 1024

// validateStoredTag rejects values that cannot round-trip through the line format.
func validateStoredTag(tag string) error {
	if err := ValidateTag(tag); err != nil {
		return err
	}
	if len(tag) > maxStoredTagBytes || !utf8.ValidString(tag) || strings.TrimSpace(tag) != tag {
		return fmt.Errorf("tag length, encoding or whitespace: %w", apperrors.ErrInvalidTag)
	}
	for _, prefix := range []string{"#", ";", "//", "--"} {
		if strings.HasPrefix(tag, prefix) {
			return fmt.Errorf("comment-prefix tag: %w", apperrors.ErrInvalidTag)
		}
	}
	for _, r := range tag {
		if unicode.IsControl(r) {
			return fmt.Errorf("control character in tag: %w", apperrors.ErrInvalidTag)
		}
	}
	return nil
}

// tagsDisplay names the tags file of a metadata directory without exposing
// the host layout.
func tagsDisplay(metaDir string) string {
	return filepath.Base(metaDir) + "/tags"
}

// readObjectTags reads only this object's metadata tags, without inheritance.
func readObjectTags(metaDir string) ([]string, error) {
	path := filepath.Join(metaDir, "tags")
	display := tagsDisplay(metaDir)
	if err := checkObjectTagsFile(path, display); err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return []string{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open object tags %q: %w", display, relativePathError(err, display))
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 4096), maxStoredTagBytes+2)
	tags := []string{}
	for line := 1; scanner.Scan(); line++ {
		tag := strings.TrimSpace(scanner.Text())
		if tag == "" || strings.HasPrefix(tag, "#") || strings.HasPrefix(tag, ";") || strings.HasPrefix(tag, "//") || strings.HasPrefix(tag, "--") {
			continue
		}
		if err := validateStoredTag(tag); err != nil {
			return nil, fmt.Errorf("object tags %q line %d: %w", display, line, err)
		}
		tags = append(tags, tag)
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("read object tags %q: %w", display, err)
	}
	return MergeTags(nil, tags), nil
}

// writeObjectTags replaces validated tags atomically; callers hold the object lock.
// The metadata directory must already exist. Empty sets retain an empty tags file.
func writeObjectTags(metaDir string, tags []string) error {
	display := tagsDisplay(metaDir)
	for _, tag := range tags {
		if err := validateStoredTag(tag); err != nil {
			return fmt.Errorf("write object tags in %q: %w", display, err)
		}
	}
	if err := checkObjectTagsFile(filepath.Join(metaDir, "tags"), display); err != nil {
		return err
	}
	content := strings.Join(MergeTags(nil, tags), "\n")
	if content != "" {
		content += "\n"
	}
	f, err := os.CreateTemp(metaDir, ".tags-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary tags in %q: %w", display, relativePathError(err, display))
	}
	defer func() {
		_ = f.Close()
		if err := os.Remove(f.Name()); err == nil {
			slog.Info("removed temporary tags", "path", f.Name())
		} else if !os.IsNotExist(err) {
			slog.Error("remove temporary tags", "path", f.Name(), "error", err)
		}
	}()
	if _, err := f.WriteString(content); err != nil {
		return fmt.Errorf("write temporary tags: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync temporary tags: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close temporary tags: %w", err)
	}
	if err := os.Rename(f.Name(), filepath.Join(metaDir, "tags")); err != nil {
		return fmt.Errorf("replace object tags: %w", relativePathError(err, display))
	}
	return nil
}

// checkObjectTagsFile rejects unsafe leaves without changing missing-file semantics.
// display is the store-relative name of the tags file, so a message never exposes
// the host layout.
func checkObjectTagsFile(path, display string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect object tags %q: %w", display, relativePathError(err, display))
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("object tags %q must be regular: %w", display, apperrors.ErrCorruptedMetadata)
	}
	return nil
}
