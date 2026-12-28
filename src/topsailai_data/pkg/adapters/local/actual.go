// Package local implements the local filesystem adapter for topsailai_data.
package local

import (
	"archive/tar"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/topsailai/topsailai_data/pkg/adapters"
	"github.com/topsailai/topsailai_data/pkg/errors"
)

const (
	writeTempPrefix = adapters.WriteTempPrefix
	writeTempMaxAge = 24 * time.Hour
)

// actualDataAdapter implements pkg/adapters.ActualDataAdapter using the local
// filesystem. DataRef is canonical and relative to the object tree.
type actualDataAdapter struct {
	root string
}

// NewActualDataAdapter creates a local actual-data adapter rooted at root.
func NewActualDataAdapter(root string) *actualDataAdapter {
	return &actualDataAdapter{root: root}
}

// relPath returns the store-relative display name of an absolute path, so an
// error message never exposes the host layout.
func (a *actualDataAdapter) relPath(path string) string { return displayPath(a.root, path) }

// sanitize rewrites an operating-system path inside the store into its
// store-relative name, keeping a user path outside the store untouched.
func (a *actualDataAdapter) sanitize(err error) error { return sanitizePathError(a.root, err) }

// Init prepares the adapter root directory.
func (a *actualDataAdapter) Init(ctx context.Context) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	layout, err := NewStoreLayout(a.root)
	if err != nil {
		return err
	}
	return layout.Init()
}

// Exists reports whether the object directory contains any actual data files.
// Only reserved replacement files are ignored; ordinary dotfiles count as data.
func (a *actualDataAdapter) Exists(ctx context.Context, ref string) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	ref, err := a.resolveRef(ref)
	if err != nil {
		return false, err
	}
	entries, err := os.ReadDir(ref)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("read object dir %q: %w", a.relPath(ref), a.sanitize(err))
	}
	for _, entry := range entries {
		if entry.IsDir() {
			return true, nil
		}
		name := entry.Name()
		if isMetadataMarker(name) {
			continue
		}
		return true, nil
	}
	return false, nil
}

// WriteArchive replaces the actual data of an object with the contents of a
// tar archive stream. The archive is extracted into a reserved staging
// directory beside the object directory and published only after the whole
// stream has been read and the mandatory Markdown has been verified, so a
// truncated or failed upload leaves the previous payload intact. Reserved
// replacement entries and the mandatory object Markdown are preserved. The
// returned ref remains relative to the object tree.
func (a *actualDataAdapter) WriteArchive(ctx context.Context, ref string, r io.Reader) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	resultRef := ref
	ref, err := a.resolveRef(ref)
	if err != nil {
		return "", err
	}
	if err := rejectArchiveSourceOverlap(a.root, ref, r); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(ref), 0o755); err != nil {
		return "", fmt.Errorf("create object parent directory %q: %w", a.relPath(filepath.Dir(ref)), a.sanitize(err))
	}
	markerName := filepath.Base(ref) + ".md"
	markerPath, err := resolvePayloadFile(ref, markerName)
	if err != nil {
		return "", err
	}
	if _, statErr := os.Stat(ref); statErr == nil {
		if err := cleanupStaleWriteTempsRecursive(a.root, ref, time.Now()); err != nil {
			return "", err
		}
	} else if !os.IsNotExist(statErr) {
		return "", fmt.Errorf("stat object directory %q: %w", a.relPath(ref), a.sanitize(statErr))
	}
	if err := cleanupStaleWriteTemps(a.root, filepath.Dir(ref), time.Now()); err != nil {
		return "", err
	}
	staging, err := a.stageArchive(ref)
	if err != nil {
		return "", err
	}
	published := false
	defer func() {
		if published {
			return
		}
		if err := os.RemoveAll(staging); err != nil && !os.IsNotExist(err) {
			slog.Warn("failed to remove archive staging directory", "path", a.relPath(staging), "error", a.sanitize(err))
			return
		}
		slog.Info("removed archive staging directory", "path", a.relPath(staging))
	}()
	if err := a.preserveBoundaryMarkdown(markerPath, staging, markerName); err != nil {
		return "", err
	}
	stream := &archiveTrailerReader{r: r}
	entries, err := a.untar(staging, stream)
	if err != nil {
		return "", err
	}
	if !stream.hasTrailer() {
		return "", fmt.Errorf("%w: archive stream ended without the tar trailer", errors.ErrInvalidArgument)
	}
	if err := a.verifyBoundaryMarkdown(staging, markerName); err != nil {
		return "", err
	}
	if entries == 0 {
		return "", fmt.Errorf("%w: archive contains no regular payload files", errors.ErrInvalidArgument)
	}
	if err := a.refuseDestructiveArchive(ctx, ref, staging); err != nil {
		return "", err
	}
	if err := a.publishArchive(ref, staging); err != nil {
		return "", err
	}
	published = true
	return resultRef, nil
}

// stageArchive creates a reserved staging directory beside ref, on the same
// filesystem so the finished payload can be published by rename. The staging
// directory takes the object directory's permissions so the published object
// directory keeps them.
func (a *actualDataAdapter) stageArchive(ref string) (string, error) {
	mode := os.FileMode(0o755)
	if info, err := os.Stat(ref); err == nil {
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("stat object directory %q: %w", a.relPath(ref), a.sanitize(err))
	}
	staging, err := os.MkdirTemp(filepath.Dir(ref), writeTempPrefix)
	if err != nil {
		return "", fmt.Errorf("create archive staging directory for %q: %w", a.relPath(ref), a.sanitize(err))
	}
	if err := os.Chmod(staging, mode); err != nil {
		_ = os.RemoveAll(staging)
		return "", fmt.Errorf("set archive staging directory mode for %q: %w", a.relPath(ref), a.sanitize(err))
	}
	return staging, nil
}

// preserveBoundaryMarkdown copies the existing mandatory Markdown into the
// staging directory so an archive that omits it keeps the current marker.
func (a *actualDataAdapter) preserveBoundaryMarkdown(markerPath, staging, markerName string) error {
	info, err := os.Lstat(markerPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat mandatory Markdown %q: %w", markerName, relativePathError(err, markerName))
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	if err := copyFile(a.root, markerPath, filepath.Join(staging, markerName), info.Mode().Perm()); err != nil {
		return fmt.Errorf("preserve mandatory Markdown %q: %w", markerName, err)
	}
	return nil
}

// verifyBoundaryMarkdown requires the staged payload to carry the mandatory
// Markdown as a regular file before it is published.
func (a *actualDataAdapter) verifyBoundaryMarkdown(staging, markerName string) error {
	info, err := os.Stat(filepath.Join(staging, markerName))
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: archive must leave %s", errors.ErrMissingMarkdown, markerName)
		}
		return fmt.Errorf("stat mandatory Markdown %q: %w", markerName, a.sanitize(err))
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: archive must leave regular file %s", errors.ErrMissingMarkdown, markerName)
	}
	return nil
}

// refuseDestructiveArchive protects every whole-payload entry point, not only
// sync, from silently publishing a severe shrink. The staged tree is complete
// at this point, so refusal leaves the existing payload untouched.
func (a *actualDataAdapter) refuseDestructiveArchive(ctx context.Context, current, staged string) error {
	if adapters.DestructiveArchiveAllowed(ctx) {
		return nil
	}
	before, err := countRegularPayloadFiles(current)
	if err != nil {
		return fmt.Errorf("count existing payload files: %w", err)
	}
	after, err := countRegularPayloadFiles(staged)
	if err != nil {
		return fmt.Errorf("count staged payload files: %w", err)
	}
	deleted := before - after
	if deleted < 0 {
		deleted = 0
	}
	if adapters.DestructiveDeletion(before, deleted) {
		return fmt.Errorf("%w: archive would remove at least %d of %d payload files; explicit destructive intent is required", errors.ErrInvalidArgument, deleted, before)
	}
	return nil
}

// countRegularPayloadFiles counts publishable files without following symlinks.
func countRegularPayloadFiles(dir string) (int, error) {
	count := 0
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			if os.IsNotExist(walkErr) && path == dir {
				return filepath.SkipDir
			}
			return walkErr
		}
		if path == dir || entry.IsDir() || isMetadataMarker(entry.Name()) {
			return nil
		}
		if entry.Type().IsRegular() {
			count++
		}
		return nil
	})
	if os.IsNotExist(err) {
		return 0, nil
	}
	return count, err
}

// publishArchive replaces the object directory with the staged payload. Where
// the platform can exchange two directories atomically the object directory is
// never absent; otherwise the previous directory is renamed aside, the staged
// one is renamed in, and the previous one is removed. A missing object
// directory is published by a single rename.
func (a *actualDataAdapter) publishArchive(ref, staging string) error {
	if _, err := os.Stat(ref); err != nil {
		if !os.IsNotExist(err) {
			return fmt.Errorf("stat object directory %q: %w", a.relPath(ref), a.sanitize(err))
		}
		if err := os.Rename(staging, ref); err != nil {
			return fmt.Errorf("publish archive for %q: %w", a.relPath(ref), a.sanitize(err))
		}
		return nil
	}
	err := exchangeDirectories(staging, ref)
	if err == nil {
		a.removeReplacedPayload(staging)
		return nil
	}
	if err != errDirectoryExchangeUnsupported {
		return fmt.Errorf("publish archive for %q: %w", a.relPath(ref), a.sanitize(err))
	}
	previous := staging + ".previous"
	if err := os.Rename(ref, previous); err != nil {
		return fmt.Errorf("move previous payload aside for %q: %w", a.relPath(ref), a.sanitize(err))
	}
	if err := os.Rename(staging, ref); err != nil {
		if restoreErr := os.Rename(previous, ref); restoreErr != nil {
			return fmt.Errorf("publish archive for %q: %w (restore previous payload: %v)", a.relPath(ref), a.sanitize(err), a.sanitize(restoreErr))
		}
		return fmt.Errorf("publish archive for %q: %w", a.relPath(ref), a.sanitize(err))
	}
	a.removeReplacedPayload(previous)
	return nil
}

// removeReplacedPayload removes the directory that held the previous payload.
// The new payload is already published, so a cleanup failure is logged rather
// than reported as a failed write.
func (a *actualDataAdapter) removeReplacedPayload(dir string) {
	if err := os.RemoveAll(dir); err != nil && !os.IsNotExist(err) {
		slog.Warn("failed to remove replaced object payload", "path", a.relPath(dir), "error", a.sanitize(err))
		return
	}
	slog.Debug("removed replaced object payload", "path", a.relPath(dir))
}

// rejectArchiveSourceOverlap rejects file-backed archive sources that are part
// of the object directory being cleared or replaced.
func rejectArchiveSourceOverlap(root, ref string, r io.Reader) error {
	source, ok := r.(interface {
		Stat() (os.FileInfo, error)
		Name() string
	})
	if !ok {
		return nil
	}
	sourceInfo, err := source.Stat()
	if err != nil {
		return fmt.Errorf("stat archive source: %w", err)
	}
	refInfo, refErr := os.Stat(ref)
	if refErr != nil && !os.IsNotExist(refErr) {
		return fmt.Errorf("stat object directory %q: %w", displayPath(root, ref), sanitizePathError(root, refErr))
	}
	cleanSource, sourcePathErr := filepath.Abs(filepath.Clean(source.Name()))
	cleanRef, refPathErr := filepath.Abs(filepath.Clean(ref))
	if sourcePathErr == nil && refPathErr == nil {
		rel, relErr := filepath.Rel(cleanRef, cleanSource)
		if relErr == nil && (rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel))) {
			return fmt.Errorf("%w: archive source overlaps object data", errors.ErrSourceDestinationSameFile)
		}
	}
	if refErr == nil && os.SameFile(sourceInfo, refInfo) {
		return fmt.Errorf("%w: archive source overlaps object data", errors.ErrSourceDestinationSameFile)
	}
	if !sourceInfo.Mode().IsRegular() {
		return fmt.Errorf("%w: archive source must be a regular file", errors.ErrInvalidArgument)
	}
	if refErr != nil {
		return nil
	}
	err = filepath.WalkDir(ref, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == ref || entry.IsDir() {
			return nil
		}
		info, statErr := os.Stat(path)
		if statErr != nil {
			if os.IsNotExist(statErr) {
				return nil
			}
			return statErr
		}
		if os.SameFile(sourceInfo, info) {
			return fmt.Errorf("%w: archive source overlaps object data", errors.ErrSourceDestinationSameFile)
		}
		return nil
	})
	if err != nil {
		return sanitizePathError(root, err)
	}
	return nil
}

// ReadArchive returns a tar archive stream of the object's actual data.
// Metadata marker files are excluded from the archive.
func (a *actualDataAdapter) ReadArchive(ctx context.Context, ref string) (io.ReadCloser, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	ref, err := a.resolveRef(ref)
	if err != nil {
		return nil, err
	}
	pr, pw := io.Pipe()
	go func() {
		err := a.tarDir(ref, pw)
		_ = pw.CloseWithError(err)
	}()
	return pr, nil
}

// WriteFile writes a single file into the object's actual data. Parent
// directories are created as needed. The file path must be relative and must
// not traverse outside the object directory. An existing destination is
// refused unless overwrite is explicit. The caller retains object custody so
// the existence decision and publication cannot race with a cooperating write.
func (a *actualDataAdapter) WriteFile(ctx context.Context, ref string, filename string, r io.Reader) (string, error) {
	return a.WriteFileWithOverwrite(ctx, ref, filename, r, true)
}

// WriteFileWithOverwrite writes a file with explicit overwrite intent.
func (a *actualDataAdapter) WriteFileWithOverwrite(ctx context.Context, ref string, filename string, r io.Reader, overwrite bool) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	resultRef := ref
	ref, err := a.resolveRef(ref)
	if err != nil {
		return "", err
	}
	if err := validateActualFilename(filename); err != nil {
		return "", err
	}
	fullPath, err := resolvePayloadFile(ref, filename)
	if err != nil {
		return "", err
	}
	destinationInfo, statErr := os.Stat(fullPath)
	if statErr == nil {
		if destinationInfo.IsDir() {
			return "", fmt.Errorf("%w: %q is a folder, only files can be written", errors.ErrInvalidArgument, filename)
		}
		if !overwrite {
			return "", fmt.Errorf("%w: file %q already exists; delete or rename it first, or pass --force to replace it", errors.ErrObjectExists, filename)
		}
	} else if !os.IsNotExist(statErr) {
		return "", fmt.Errorf("stat destination file %q: %w", filename, relativePathError(statErr, filename))
	}
	if source, ok := r.(interface{ Stat() (os.FileInfo, error) }); ok {
		sourceInfo, err := source.Stat()
		if err != nil {
			return "", fmt.Errorf("stat source for file %q: %w", filename, err)
		}
		if destinationInfo != nil && os.SameFile(sourceInfo, destinationInfo) {
			return "", fmt.Errorf("%w: file %q", errors.ErrSourceDestinationSameFile, filename)
		}
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return "", fmt.Errorf("create parent directories for file %q: %w", filename, relativePathError(err, filename))
	}

	mode := os.FileMode(0o644)
	if destinationInfo != nil {
		mode = destinationInfo.Mode().Perm()
	}
	if err := cleanupStaleWriteTemps(a.root, filepath.Dir(fullPath), time.Now()); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(fullPath), writeTempPrefix)
	if err != nil {
		return "", fmt.Errorf("create temporary file for %q: %w", filename, relativePathError(err, filename))
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(mode); err != nil {
		return "", fmt.Errorf("set temporary file mode for %q: %w", filename, err)
	}
	if _, err := io.Copy(tmp, r); err != nil {
		return "", fmt.Errorf("write file %q: %w", filename, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temporary file for %q: %w", filename, err)
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		return "", fmt.Errorf("publish file %q: %w", filename, relativePathError(err, filename))
	}
	cleanup = false
	return resultRef, nil
}

// AppendFile appends to a single file in the object's actual data without
// rewriting the existing content. Parent directories are created as needed and
// a missing file is created. Appending in place keeps memory use constant, so a
// large existing file is never read back into memory.
//
// The caller must retain object custody for the whole append so a cooperating
// process cannot interleave its own write.
func (a *actualDataAdapter) AppendFile(ctx context.Context, ref string, filename string, r io.Reader) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	resultRef := ref
	ref, err := a.resolveRef(ref)
	if err != nil {
		return "", err
	}
	if err := validateActualFilename(filename); err != nil {
		return "", err
	}
	fullPath, err := resolvePayloadFile(ref, filename)
	if err != nil {
		return "", err
	}
	if err := rejectFolderDestination(fullPath, filename); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return "", fmt.Errorf("create parent directories for file %q: %w", filename, relativePathError(err, filename))
	}

	mode := os.FileMode(0o644)
	if info, err := os.Stat(fullPath); err == nil {
		mode = info.Mode().Perm()
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("stat destination file %q: %w", filename, relativePathError(err, filename))
	}
	if err := cleanupStaleWriteTemps(a.root, filepath.Dir(fullPath), time.Now()); err != nil {
		return "", err
	}

	f, err := os.OpenFile(fullPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, mode)
	if err != nil {
		return "", fmt.Errorf("open file %q for append: %w", filename, relativePathError(err, filename))
	}
	defer f.Close()
	if _, err := io.Copy(f, r); err != nil {
		return "", fmt.Errorf("append to file %q: %w", filename, err)
	}
	if err := f.Sync(); err != nil {
		return "", fmt.Errorf("sync appended file %q: %w", filename, err)
	}
	return resultRef, nil
}

// WriteFileAt inserts or overwrites a stream at a byte offset without loading
// the existing file into memory. The replacement is assembled in a temporary
// file and published by rename, so a failed source read preserves the old file.
func (a *actualDataAdapter) WriteFileAt(ctx context.Context, ref string, filename string, r io.Reader, seek int64, insert bool) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	resultRef := ref
	ref, err := a.resolveRef(ref)
	if err != nil {
		return "", err
	}
	if err := validateActualFilename(filename); err != nil {
		return "", err
	}
	fullPath, err := resolvePayloadFile(ref, filename)
	if err != nil {
		return "", err
	}
	if err := rejectFolderDestination(fullPath, filename); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(fullPath), 0o755); err != nil {
		return "", fmt.Errorf("create parent directories for file %q: %w", filename, relativePathError(err, filename))
	}

	old, err := os.Open(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			if _, err := a.WriteFileWithOverwrite(ctx, resultRef, filename, r, false); err != nil {
				return "", err
			}
			return resultRef, nil
		}
		return "", fmt.Errorf("open file %q for positional write: %w", filename, relativePathError(err, filename))
	}
	defer old.Close()
	oldInfo, err := old.Stat()
	if err != nil {
		return "", fmt.Errorf("stat file %q for positional write: %w", filename, relativePathError(err, filename))
	}
	if source, ok := r.(interface{ Stat() (os.FileInfo, error) }); ok {
		sourceInfo, err := source.Stat()
		if err != nil {
			return "", fmt.Errorf("stat source for file %q: %w", filename, err)
		}
		if os.SameFile(sourceInfo, oldInfo) {
			return "", fmt.Errorf("%w: file %q", errors.ErrSourceDestinationSameFile, filename)
		}
	}

	position := resolveWritePosition(seek, oldInfo.Size(), insert)
	if err := cleanupStaleWriteTemps(a.root, filepath.Dir(fullPath), time.Now()); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(fullPath), writeTempPrefix)
	if err != nil {
		return "", fmt.Errorf("create temporary file for %q: %w", filename, relativePathError(err, filename))
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(oldInfo.Mode().Perm()); err != nil {
		return "", fmt.Errorf("set temporary file mode for %q: %w", filename, err)
	}
	if _, err := io.CopyN(tmp, old, position); err != nil {
		return "", fmt.Errorf("copy prefix for %q: %w", filename, err)
	}
	written, err := io.Copy(tmp, r)
	if err != nil {
		return "", fmt.Errorf("write replacement for %q: %w", filename, err)
	}
	suffixOffset := position
	if !insert {
		suffixOffset += written
	}
	if suffixOffset < oldInfo.Size() {
		if _, err := old.Seek(suffixOffset, io.SeekStart); err != nil {
			return "", fmt.Errorf("seek suffix for %q: %w", filename, err)
		}
		if _, err := io.Copy(tmp, old); err != nil {
			return "", fmt.Errorf("copy suffix for %q: %w", filename, err)
		}
	}
	if err := tmp.Sync(); err != nil {
		return "", fmt.Errorf("sync temporary file for %q: %w", filename, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temporary file for %q: %w", filename, err)
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		return "", fmt.Errorf("replace file %q: %w", filename, relativePathError(err, filename))
	}
	cleanup = false
	return resultRef, nil
}

// ReplaceFileRange replaces one byte range without loading the existing file.
func (a *actualDataAdapter) ReplaceFileRange(ctx context.Context, ref string, filename string, r io.Reader, start int64, end int64) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	resultRef := ref
	ref, err := a.resolveRef(ref)
	if err != nil {
		return "", err
	}
	if err := validateActualFilename(filename); err != nil {
		return "", err
	}
	fullPath, err := resolvePayloadFile(ref, filename)
	if err != nil {
		return "", err
	}
	if err := rejectFolderDestination(fullPath, filename); err != nil {
		return "", err
	}
	old, err := os.Open(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%w: file %q", errors.ErrObjectNotFound, filename)
		}
		return "", fmt.Errorf("open file %q for range replacement: %w", filename, relativePathError(err, filename))
	}
	defer old.Close()
	info, err := old.Stat()
	if err != nil {
		return "", fmt.Errorf("stat file %q for range replacement: %w", filename, relativePathError(err, filename))
	}
	if start < 0 || end < start || end > info.Size() {
		return "", fmt.Errorf("invalid replacement range [%d,%d) for file size %d", start, end, info.Size())
	}
	if err := cleanupStaleWriteTemps(a.root, filepath.Dir(fullPath), time.Now()); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(filepath.Dir(fullPath), writeTempPrefix)
	if err != nil {
		return "", fmt.Errorf("create temporary file for %q: %w", filename, relativePathError(err, filename))
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if err := tmp.Chmod(info.Mode().Perm()); err != nil {
		return "", fmt.Errorf("set temporary file mode for %q: %w", filename, err)
	}
	if _, err := io.CopyN(tmp, old, start); err != nil {
		return "", fmt.Errorf("copy prefix for %q: %w", filename, err)
	}
	if _, err := io.Copy(tmp, r); err != nil {
		return "", fmt.Errorf("write replacement for %q: %w", filename, err)
	}
	if _, err := old.Seek(end, io.SeekStart); err != nil {
		return "", fmt.Errorf("seek suffix for %q: %w", filename, err)
	}
	if _, err := io.Copy(tmp, old); err != nil {
		return "", fmt.Errorf("copy suffix for %q: %w", filename, err)
	}
	if err := old.Close(); err != nil {
		return "", fmt.Errorf("close source file for %q: %w", filename, err)
	}
	if err := tmp.Sync(); err != nil {
		return "", fmt.Errorf("sync temporary file for %q: %w", filename, err)
	}
	if err := tmp.Close(); err != nil {
		return "", fmt.Errorf("close temporary file for %q: %w", filename, err)
	}
	if err := os.Rename(tmpPath, fullPath); err != nil {
		return "", fmt.Errorf("replace file %q: %w", filename, relativePathError(err, filename))
	}
	cleanup = false
	return resultRef, nil
}

// resolveWritePosition converts a byte seek to a clamped position.
func resolveWritePosition(seek, size int64, insert bool) int64 {
	if seek < 0 {
		position := size + seek
		if insert {
			position++
		}
		if position < 0 {
			return 0
		}
		if position > size {
			return size
		}
		return position
	}
	if seek > size {
		return size
	}
	return seek
}

// rejectFolderDestination rejects an existing folder before a write can create
// a temporary file or expose the adapter's absolute storage path.
func rejectFolderDestination(fullPath string, filename string) error {
	info, err := os.Stat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("stat destination file %q: %w", filename, relativePathError(err, filename))
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %q is a folder, only files can be written", errors.ErrInvalidArgument, filename)
	}
	return nil
}

// ReadFile returns a stream that reads a single file from the object's actual
// data.
func (a *actualDataAdapter) ReadFile(ctx context.Context, ref string, filename string) (io.ReadCloser, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	ref, err := a.resolveRef(ref)
	if err != nil {
		return nil, err
	}
	if err := validateActualFilename(filename); err != nil {
		return nil, err
	}
	fullPath, err := resolvePayloadFile(ref, filename)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: file %q", errors.ErrObjectNotFound, filename)
		}
		return nil, fmt.Errorf("open file %q: %w", filename, relativePathError(err, filename))
	}
	return f, nil
}

// StatFile reports whether one path exists inside the object's actual data.
//
// It answers from a single lstat of the resolved payload path, so an existence
// check costs one file-system lookup instead of a full archive enumeration. A
// folder is reported as a directory; a regular file reports its byte length.
// A missing path returns errors.ErrObjectNotFound.
func (a *actualDataAdapter) StatFile(ctx context.Context, ref string, filename string) (adapters.FileInfo, error) {
	if ctx.Err() != nil {
		return adapters.FileInfo{}, ctx.Err()
	}
	ref, err := a.resolveRef(ref)
	if err != nil {
		return adapters.FileInfo{}, err
	}
	if err := validateActualFilename(filename); err != nil {
		return adapters.FileInfo{}, err
	}
	fullPath, err := resolvePayloadFile(ref, filename)
	if err != nil {
		return adapters.FileInfo{}, err
	}
	info, err := os.Lstat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return adapters.FileInfo{}, fmt.Errorf("%w: file %q", errors.ErrObjectNotFound, filename)
		}
		return adapters.FileInfo{}, fmt.Errorf("stat file %q: %w", filename, relativePathError(err, filename))
	}
	if info.IsDir() {
		return adapters.FileInfo{IsDir: true}, nil
	}
	return adapters.FileInfo{Size: info.Size()}, nil
}

// ListFiles returns payload file names without opening or reading file bodies.
func (a *actualDataAdapter) ListFiles(ctx context.Context, ref string) ([]string, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	dir, err := a.resolveRef(ref)
	if err != nil {
		return nil, err
	}
	var paths []string
	err = filepath.WalkDir(dir, func(fullPath string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return a.sanitize(walkErr)
		}
		if fullPath == dir {
			return nil
		}
		if isMetadataMarker(entry.Name()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("get info for %q: %w", a.relPath(fullPath), a.sanitize(err))
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, fullPath)
		if err != nil {
			return fmt.Errorf("relate path %q to object directory: %w", a.relPath(fullPath), err)
		}
		paths = append(paths, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list payload files in %q: %w", a.relPath(dir), a.sanitize(err))
	}
	return paths, nil
}

// DeleteFile removes one regular file or empty folder.
func (a *actualDataAdapter) DeleteFile(ctx context.Context, ref string, filename string) error {
	return a.DeletePath(ctx, ref, filename, false)
}

// DeletePath removes one regular file or folder from the object's actual data.
//
// The mandatory object Markdown at the object root is refused. An empty folder
// is removed without another option; a non-empty folder requires explicit
// recursive intent. The caller retains object custody for the whole validation
// and removal, so a cooperating writer cannot add content between them.
func (a *actualDataAdapter) DeletePath(ctx context.Context, ref string, filename string, recursive bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	resultRef := ref
	ref, err := a.resolveRef(ref)
	if err != nil {
		return err
	}
	if err := validateActualFilename(filename); err != nil {
		return err
	}
	if err := rejectBoundaryMarkdown(ref, filename); err != nil {
		return err
	}
	fullPath, err := resolvePayloadFile(ref, filename)
	if err != nil {
		return err
	}
	info, err := os.Lstat(fullPath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: path %q", errors.ErrObjectNotFound, filename)
		}
		return fmt.Errorf("stat path %q: %w", filename, relativePathError(err, filename))
	}
	if info.IsDir() {
		entries, err := os.ReadDir(fullPath)
		if err != nil {
			return fmt.Errorf("read folder %q: %w", filename, relativePathError(err, filename))
		}
		if len(entries) > 0 && !recursive {
			return fmt.Errorf("%w: folder %q is not empty; pass -r or --recursive to delete it", errors.ErrInvalidArgument, filename)
		}
		if recursive {
			err = os.RemoveAll(fullPath)
		} else {
			err = os.Remove(fullPath)
		}
		if err != nil {
			return fmt.Errorf("remove folder %q: %w", filename, relativePathError(err, filename))
		}
		slog.Info("removed payload folder", "ref", resultRef, "folder", filename, "recursive", recursive)
	} else {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%w: %q is not a regular file or folder", errors.ErrInvalidArgument, filename)
		}
		if err := os.Remove(fullPath); err != nil {
			if os.IsNotExist(err) {
				return fmt.Errorf("%w: path %q", errors.ErrObjectNotFound, filename)
			}
			return fmt.Errorf("remove file %q: %w", filename, relativePathError(err, filename))
		}
		slog.Debug("removed payload file", "ref", resultRef, "file", filename)
	}
	if err := RemoveEmptyParents(fullPath, ref); err != nil {
		return fmt.Errorf("clean empty payload parents: %w", err)
	}
	return nil
}

// MoveFile renames one regular payload file while the caller holds object
// custody. Missing destination parents are created. Existing destinations are
// refused unless overwrite is explicit, and folders and the mandatory root
// Markdown are never moved or replaced.
func (a *actualDataAdapter) MoveFile(ctx context.Context, ref string, source string, destination string, overwrite bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	resultRef := ref
	ref, err := a.resolveRef(ref)
	if err != nil {
		return err
	}
	for _, filename := range []string{source, destination} {
		if err := validateActualFilename(filename); err != nil {
			return err
		}
		if isBoundaryMarkdown(ref, filename) {
			return fmt.Errorf("%w: %q marks the object boundary and cannot be moved or replaced", errors.ErrInvalidArgument, filename)
		}
	}
	sourcePath, err := resolvePayloadFile(ref, source)
	if err != nil {
		return err
	}
	destinationPath, err := resolvePayloadFile(ref, destination)
	if err != nil {
		return err
	}
	if filepath.Clean(sourcePath) == filepath.Clean(destinationPath) {
		return fmt.Errorf("%w: %q and %q", errors.ErrSourceDestinationSameFile, source, destination)
	}
	sourceInfo, err := os.Lstat(sourcePath)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: file %q", errors.ErrObjectNotFound, source)
		}
		return fmt.Errorf("stat source file %q: %w", source, relativePathError(err, source))
	}
	if sourceInfo.IsDir() {
		return fmt.Errorf("%w: %q is a folder, only files can be moved", errors.ErrInvalidArgument, source)
	}
	if !sourceInfo.Mode().IsRegular() {
		return fmt.Errorf("%w: %q is not a regular file", errors.ErrInvalidArgument, source)
	}
	if destinationInfo, statErr := os.Lstat(destinationPath); statErr == nil {
		if os.SameFile(sourceInfo, destinationInfo) {
			return fmt.Errorf("%w: %q and %q", errors.ErrSourceDestinationSameFile, source, destination)
		}
		if destinationInfo.IsDir() {
			return fmt.Errorf("%w: %q is a folder, only files can be moved", errors.ErrInvalidArgument, destination)
		}
		if !destinationInfo.Mode().IsRegular() {
			return fmt.Errorf("%w: %q is not a regular file", errors.ErrInvalidArgument, destination)
		}
		if !overwrite {
			return fmt.Errorf("%w: destination file %q already exists; pass --force to replace it", errors.ErrObjectExists, destination)
		}
	} else if !os.IsNotExist(statErr) {
		return fmt.Errorf("stat destination file %q: %w", destination, relativePathError(statErr, destination))
	}
	if err := os.MkdirAll(filepath.Dir(destinationPath), 0o755); err != nil {
		return fmt.Errorf("create parent directories for file %q: %w", destination, relativePathError(err, destination))
	}
	if err := os.Rename(sourcePath, destinationPath); err != nil {
		return fmt.Errorf("move file %q to %q: %w", source, destination, relativePathError(err, destination))
	}
	slog.Debug("moved payload file", "ref", resultRef, "source", source, "destination", destination, "overwrite", overwrite)
	if err := RemoveEmptyParents(sourcePath, ref); err != nil {
		return fmt.Errorf("clean empty payload parents: %w", err)
	}
	return nil
}

// rejectBoundaryMarkdown refuses removal of the mandatory object Markdown that
// marks the payload boundary. Only the file at the object root is protected; a
// nested file with the same name is ordinary actual data.
func rejectBoundaryMarkdown(ref string, filename string) error {
	if isBoundaryMarkdown(ref, filename) {
		return fmt.Errorf("%w: %q marks the object boundary and cannot be deleted", errors.ErrInvalidArgument, filename)
	}
	return nil
}

// isBoundaryMarkdown reports whether filename is the mandatory root Markdown.
func isBoundaryMarkdown(ref string, filename string) bool {
	clean := filepath.ToSlash(filepath.Clean(filename))
	return !strings.Contains(clean, "/") && clean == filepath.Base(ref)+".md"
}

// Move copies the object directory from oldRef to newRef. For the local adapter
// newRef is the new relative object directory reference. The returned ref is newRef
// on success. The caller is responsible for deleting the old directory and for
// cleaning up any empty parent directories.
func (a *actualDataAdapter) Move(ctx context.Context, oldRef string, newRef string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	resultRef := newRef
	oldRef, err := a.resolveRef(oldRef)
	if err != nil {
		return "", err
	}
	newRef, err = a.resolveRef(newRef)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(oldRef); err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("%w: source path %q", errors.ErrObjectNotFound, a.relPath(oldRef))
		}
		return "", fmt.Errorf("stat source path %q: %w", a.relPath(oldRef), a.sanitize(err))
	}
	if err := os.MkdirAll(filepath.Dir(newRef), 0o755); err != nil {
		return "", fmt.Errorf("create parent directory for %q: %w", a.relPath(newRef), a.sanitize(err))
	}
	if _, err := os.Stat(newRef); err == nil {
		return "", fmt.Errorf("%w: target path %q already exists", errors.ErrObjectExists, a.relPath(newRef))
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("stat target path %q: %w", a.relPath(newRef), a.sanitize(err))
	}
	if filepath.Base(oldRef) != filepath.Base(newRef) {
		return "", fmt.Errorf("move cannot rename object: %w", errors.ErrInvalidArgument)
	}
	marker := filepath.Base(oldRef) + ".md"
	markerPath, err := resolvePayloadFile(oldRef, marker)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(markerPath)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("move requires regular Markdown boundary: %w", errors.ErrMissingMarkdown)
	}
	if err := os.Mkdir(newRef, 0o755); err != nil {
		return "", fmt.Errorf("reserve move target: %w", a.sanitize(err))
	}
	if err := copyFile(a.root, markerPath, filepath.Join(newRef, marker), info.Mode().Perm()); err != nil {
		return "", fmt.Errorf("establish move boundary: %w", err)
	}
	if err := copyDir(a.root, oldRef, newRef); err != nil {
		return "", fmt.Errorf("copy object directory from %q to %q: %w", a.relPath(oldRef), a.relPath(newRef), err)
	}
	return resultRef, nil
}

// copyDir recursively copies regular payload entries without following aliases.
// root is the store root used to display paths without exposing the host layout.
func copyDir(root, src, dst string) error {
	srcInfo, err := os.Stat(src)
	if err != nil {
		return fmt.Errorf("stat source %q: %w", displayPath(root, src), sanitizePathError(root, err))
	}
	if !srcInfo.IsDir() {
		return fmt.Errorf("source %q is not a directory", displayPath(root, src))
	}
	if err := os.MkdirAll(dst, srcInfo.Mode().Perm()); err != nil {
		return fmt.Errorf("create destination %q: %w", displayPath(root, dst), sanitizePathError(root, err))
	}
	entries, err := os.ReadDir(src)
	if err != nil {
		return fmt.Errorf("read source directory %q: %w", displayPath(root, src), sanitizePathError(root, err))
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), writeTempPrefix) {
			continue
		}
		srcPath := filepath.Join(src, entry.Name())
		dstPath := filepath.Join(dst, entry.Name())
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("get info for %q: %w", displayPath(root, srcPath), sanitizePathError(root, err))
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("unsafe copy source %q: %w", displayPath(root, srcPath), errors.ErrInvalidPath)
		}
		if entry.IsDir() {
			if err := copyDir(root, srcPath, dstPath); err != nil {
				return err
			}
			continue
		}
		if err := copyFile(root, srcPath, dstPath, info.Mode().Perm()); err != nil {
			return err
		}
	}
	return nil
}

// copyFile copies src to dst, creating parent directories as needed.
// root is the store root used to display paths without exposing the host layout.
func copyFile(root, src, dst string, perm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return fmt.Errorf("create parent directories for %q: %w", displayPath(root, dst), sanitizePathError(root, err))
	}
	srcFile, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("open source file %q: %w", displayPath(root, src), sanitizePathError(root, err))
	}
	defer srcFile.Close()
	dstFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return fmt.Errorf("create destination file %q: %w", displayPath(root, dst), sanitizePathError(root, err))
	}
	if _, err := io.Copy(dstFile, srcFile); err != nil {
		_ = dstFile.Close()
		return fmt.Errorf("copy %q to %q: %w", displayPath(root, src), displayPath(root, dst), err)
	}
	if err := dstFile.Close(); err != nil {
		return fmt.Errorf("close destination file %q: %w", displayPath(root, dst), sanitizePathError(root, err))
	}
	return nil
}

// RemoveEmptyParents walks upward from dir and removes each parent directory
// if it is empty, stopping when it reaches root or a non-empty directory.
// The root directory itself is never removed.
func RemoveEmptyParents(dir, root string) error {
	root = filepath.Clean(root)
	current := filepath.Clean(dir)
	for {
		parent := filepath.Dir(current)
		if parent == current || parent == root {
			return nil
		}
		entries, err := os.ReadDir(parent)
		if err != nil {
			if os.IsNotExist(err) {
				current = parent
				continue
			}
			return fmt.Errorf("read directory %q: %w", displayPath(root, parent), sanitizePathError(root, err))
		}
		if len(entries) > 0 {
			return nil
		}
		if err := os.Remove(parent); err != nil {
			if os.IsNotExist(err) {
				current = parent
				continue
			}
			return fmt.Errorf("remove empty directory %q: %w", displayPath(root, parent), sanitizePathError(root, err))
		}
		slog.Debug("removed empty payload parent")
		current = parent
	}
}

// resolveRef converts a canonical reference to its confined payload directory.
func (a *actualDataAdapter) resolveRef(ref string) (string, error) {
	layout, err := NewStoreLayout(a.root)
	if err != nil {
		return "", err
	}
	return layout.ResolveObjectRef(ref)
}

// Delete removes the complete payload, including its mandatory Markdown boundary.
// The caller must retain namespace and object custody until metadata is updated.
func (a *actualDataAdapter) Delete(ctx context.Context, ref string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	dir, err := a.resolveRef(ref)
	if err != nil {
		return err
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("remove object payload %q: %w", a.relPath(dir), a.sanitize(err))
	}
	slog.Info("removed object payload", "path", dir, "ref", ref)
	if err := RemoveEmptyParents(dir, filepath.Join(a.root, "object")); err != nil {
		return fmt.Errorf("clean empty payload parents: %w", err)
	}
	return nil
}

// cleanupStaleWriteTemps removes only expired temporary files created by this adapter.
// cleanupStaleWriteTempsRecursive removes expired adapter temporary entries
// throughout an object directory without following symbolic-link directories.
// A reserved entry may be a file or an archive staging directory.
func cleanupStaleWriteTempsRecursive(storeRoot, root string, now time.Time) error {
	return filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return sanitizePathError(storeRoot, err)
		}
		if path == root {
			return nil
		}
		if !strings.HasPrefix(entry.Name(), writeTempPrefix) {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat temporary entry %q: %w", displayPath(storeRoot, path), sanitizePathError(storeRoot, err))
		}
		if now.Sub(info.ModTime()) < writeTempMaxAge {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if err := os.RemoveAll(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove stale temporary entry %q: %w", displayPath(storeRoot, path), sanitizePathError(storeRoot, err))
		}
		if entry.IsDir() {
			return filepath.SkipDir
		}
		return nil
	})
}

func cleanupStaleWriteTemps(storeRoot, dir string, now time.Time) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("read temporary entries in %q: %w", displayPath(storeRoot, dir), sanitizePathError(storeRoot, err))
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), writeTempPrefix) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return fmt.Errorf("stat temporary entry %q: %w", entry.Name(), err)
		}
		if now.Sub(info.ModTime()) < writeTempMaxAge {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		if err := os.RemoveAll(path); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove stale temporary entry %q: %w", displayPath(storeRoot, path), sanitizePathError(storeRoot, err))
		}
	}
	return nil
}

// Close releases resources held by the adapter. For the local adapter this is
// a no-op.
func (a *actualDataAdapter) Close() error {
	return nil
}

// isMetadataMarker identifies only reserved internal replacement files.
func isMetadataMarker(name string) bool {
	return adapters.IsMetadataMarker(name)
}

// validateActualFilename checks that filename is a safe relative path inside
// an object directory, and rejects the adapter's reserved metadata markers.
func validateActualFilename(filename string) error {
	if err := adapters.ValidateActualFilename(filename); err != nil {
		return err
	}
	if isMetadataMarker(filepath.Base(filename)) {
		return fmt.Errorf("%w: filename %q is a reserved metadata marker", errors.ErrInvalidName, filename)
	}
	return nil
}

// tarDir writes a tar archive of dir to w, excluding metadata marker files.
func (a *actualDataAdapter) tarDir(dir string, w io.Writer) error {
	tw := tar.NewWriter(w)
	defer tw.Close()

	return filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return a.sanitize(err)
		}
		if path == dir {
			return nil
		}
		if isMetadataMarker(d.Name()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return fmt.Errorf("relate path %q to object directory: %w", a.relPath(path), err)
		}
		info, err := d.Info()
		if err != nil {
			return fmt.Errorf("get info for %q: %w", filepath.ToSlash(rel), a.sanitize(err))
		}

		hdr, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return fmt.Errorf("create tar header for %q: %w", filepath.ToSlash(rel), err)
		}
		hdr.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(hdr); err != nil {
			return fmt.Errorf("write tar header for %q: %w", hdr.Name, err)
		}
		if !d.IsDir() && info.Mode().IsRegular() {
			f, err := os.Open(path)
			if err != nil {
				return fmt.Errorf("open file %q: %w", hdr.Name, a.sanitize(err))
			}
			if _, err := io.Copy(tw, f); err != nil {
				_ = f.Close()
				return fmt.Errorf("copy file %q to tar: %w", hdr.Name, err)
			}
			if err := f.Close(); err != nil {
				return fmt.Errorf("close file %q: %w", hdr.Name, err)
			}
		}
		return nil
	})
}

// untar extracts a tar archive stream into dir.
func (a *actualDataAdapter) untar(dir string, r io.Reader) (int, error) {
	entries := 0
	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("read tar header: %w", err)
		}
		if filepath.IsAbs(hdr.Name) {
			return 0, fmt.Errorf("%w: tar entry %q is absolute", errors.ErrInvalidPath, hdr.Name)
		}
		clean := filepath.ToSlash(filepath.Clean(hdr.Name))
		if strings.HasPrefix(clean, "..") || strings.Contains(clean, "../") {
			return 0, fmt.Errorf("%w: tar entry %q traverses outside object directory", errors.ErrInvalidPath, hdr.Name)
		}
		if isMetadataMarker(filepath.Base(hdr.Name)) {
			continue
		}

		if clean == "." && hdr.Typeflag == tar.TypeDir {
			continue
		}
		target, err := resolvePayloadFile(dir, hdr.Name)
		if err != nil {
			return 0, err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return 0, fmt.Errorf("create directory %q: %w", hdr.Name, a.sanitize(err))
			}
		case tar.TypeReg, tar.TypeRegA:
			entries++
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return 0, fmt.Errorf("create parent directories for %q: %w", hdr.Name, a.sanitize(err))
			}
			f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, os.FileMode(hdr.Mode)&0o777)
			if err != nil {
				return 0, fmt.Errorf("create file %q: %w", hdr.Name, a.sanitize(err))
			}
			if _, err := io.Copy(f, tr); err != nil {
				_ = f.Close()
				return 0, fmt.Errorf("write file %q: %w", hdr.Name, err)
			}
			if err := f.Close(); err != nil {
				return 0, fmt.Errorf("close file %q: %w", hdr.Name, err)
			}
		default:
			return 0, fmt.Errorf("unsupported tar entry type %d for %q", hdr.Typeflag, hdr.Name)
		}
	}
	return entries, nil
}
