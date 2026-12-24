package filetool

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// ReadSeekCloser combines the reader, seeker, and closer capabilities that the
// read paths need. An operating-system file satisfies it directly, and an
// object-backed implementation forwards the adapter stream when it is seekable
// so a large file is never buffered in memory.
type ReadSeekCloser interface {
	io.Reader
	io.Seeker
	io.Closer
}

// FileEdit describes one byte-range replacement in an existing file.
type FileEdit struct {
	Start       int64
	End         int64
	Replacement []byte
}

// FileEditPlanner scans the current file while its write custody is held and
// returns the byte range and replacement to publish.
type FileEditPlanner func(current io.Reader, exists bool) (FileEdit, error)

// FS abstracts the file-system operations used by this package.
//
// The seam exists so the same capabilities can run against an operating-system
// directory or against the actual data of a topsailai_data object. Every
// operation takes a path that is meaningful to the implementation: an absolute
// or relative operating-system path for OSFS, or a path inside the object for an
// object-backed implementation.
type FS interface {
	// Open opens a file for reading and seeking.
	Open(path string) (ReadSeekCloser, error)

	// ReadFile returns the complete content of a file.
	ReadFile(path string) ([]byte, error)

	// WriteFile replaces the content of a file, creating it when missing.
	WriteFile(path string, data []byte, perm os.FileMode) error

	// AppendFile appends data to a file, creating it when missing.
	AppendFile(path string, data []byte, perm os.FileMode) error

	// WriteFileFrom replaces the content of a file from a stream, creating it
	// when missing. It exists so a large source is copied instead of being
	// buffered in memory.
	WriteFileFrom(path string, r io.Reader, perm os.FileMode) error

	// AppendFrom appends a stream to a file, creating it when missing. It exists
	// so a large source is copied instead of being buffered in memory.
	AppendFrom(path string, r io.Reader, perm os.FileMode) error

	// WriteAt inserts or overwrites a stream at a byte offset resolved against
	// the current file size. Negative offsets count from the end.
	WriteAt(path string, r io.Reader, seek int64, insert bool, perm os.FileMode) error

	// EditFile plans and publishes one byte-range replacement while holding
	// exclusive write custody for the complete operation.
	EditFile(path string, planner FileEditPlanner, perm os.FileMode) error

	// UpdateFile performs a lock-protected read-modify-write. The callback
	// receives the current content and whether the file exists, and returns the
	// replacement content. An implementation must hold exclusive custody for the
	// whole read and write so a cooperating process cannot interleave its own
	// update and silently discard this one.
	UpdateFile(path string, fn func(existing []byte, exists bool) ([]byte, error)) error

	// Stat reports file information.
	Stat(path string) (os.FileInfo, error)

	// ReadDir returns the entries of a folder.
	ReadDir(path string) ([]os.DirEntry, error)

	// MkdirAll creates a folder and any missing parents.
	MkdirAll(path string, perm os.FileMode) error

	// DeleteFile removes one file. It removes a single regular file, never a
	// folder, so a caller cannot accidentally remove a whole subtree.
	DeleteFile(path string) error

	// MoveFile renames one regular file. It creates missing destination parents
	// and replaces an existing destination only when overwrite is true.
	MoveFile(source string, destination string, overwrite bool) error
}

// OverwriteWriter accepts explicit overwrite intent for whole-file writes.
// Object-backed implementations use it to default to create-only behavior
// without changing the established OSFS replacement contract.
type OverwriteWriter interface {
	WriteFileWithOverwrite(path string, data []byte, perm os.FileMode, overwrite bool) error
	WriteFileFromWithOverwrite(path string, r io.Reader, perm os.FileMode, overwrite bool) error
}

// PathDeleter removes a file or folder with explicit recursive intent.
// Implementations must refuse a non-empty folder when recursive is false.
type PathDeleter interface {
	DeletePath(path string, recursive bool) error
}

// OSFS implements FS over the operating-system file system.
//
// It is the default implementation, so callers that pass no FS keep the
// original behaviour of operating on real paths.
type OSFS struct{}

// Open opens an operating-system file.
func (OSFS) Open(path string) (ReadSeekCloser, error) {
	return os.Open(path)
}

// ReadFile reads an operating-system file.
func (OSFS) ReadFile(path string) ([]byte, error) {
	return os.ReadFile(path)
}

// WriteFile writes an operating-system file.
func (OSFS) WriteFile(path string, data []byte, perm os.FileMode) error {
	return os.WriteFile(path, data, perm)
}

// AppendFile appends to an operating-system file.
func (OSFS) AppendFile(path string, data []byte, perm os.FileMode) error {
	fd, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	defer fd.Close()
	if _, err := fd.Write(data); err != nil {
		return err
	}
	return fd.Sync()
}

// AppendFrom appends a stream to an operating-system file.
func (OSFS) AppendFrom(path string, r io.Reader, perm os.FileMode) error {
	fd, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	defer fd.Close()
	if _, err := io.Copy(fd, r); err != nil {
		return err
	}
	return fd.Sync()
}

// WriteFileFrom replaces an operating-system file from a stream.
func (OSFS) WriteFileFrom(path string, r io.Reader, perm os.FileMode) error {
	fd, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	defer fd.Close()
	if _, err := io.Copy(fd, r); err != nil {
		return err
	}
	return fd.Sync()
}

// WriteAt inserts or overwrites a stream at a byte offset.
func (OSFS) WriteAt(path string, r io.Reader, seek int64, insert bool, perm os.FileMode) error {
	old, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return OSFS{}.WriteFileFrom(path, r, perm)
		}
		return err
	}
	defer old.Close()
	info, err := old.Stat()
	if err != nil {
		return err
	}
	position := resolvePosition64(seek, info.Size(), insert)
	tmp, err := os.CreateTemp(filepath.Dir(path), ".topsailai-file-write-*")
	if err != nil {
		return err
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
		return err
	}
	if _, err := io.CopyN(tmp, old, position); err != nil {
		return err
	}
	written, err := io.Copy(tmp, r)
	if err != nil {
		return err
	}
	suffixOffset := position
	if !insert {
		suffixOffset += written
	}
	if suffixOffset < info.Size() {
		if _, err := old.Seek(suffixOffset, io.SeekStart); err != nil {
			return err
		}
		if _, err := io.Copy(tmp, old); err != nil {
			return err
		}
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// EditFile plans and publishes one byte-range replacement.
func (OSFS) EditFile(path string, planner FileEditPlanner, perm os.FileMode) error {
	fd, err := os.Open(path)
	exists := err == nil
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	var current io.Reader = strings.NewReader("")
	if exists {
		current = fd
	}
	edit, planErr := planner(current, exists)
	if exists {
		closeErr := fd.Close()
		if planErr == nil && closeErr != nil {
			return closeErr
		}
	}
	if planErr != nil {
		return planErr
	}
	return replaceOSFileRange(path, edit, perm)
}

// replaceOSFileRange publishes one byte-range replacement through a temporary file.
func replaceOSFileRange(path string, edit FileEdit, perm os.FileMode) error {
	old, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) && edit.Start == 0 && edit.End == 0 {
			return OSFS{}.WriteFileFrom(path, bytes.NewReader(edit.Replacement), perm)
		}
		return err
	}
	defer old.Close()
	info, err := old.Stat()
	if err != nil {
		return err
	}
	if edit.Start < 0 || edit.End < edit.Start || edit.End > info.Size() {
		return fmt.Errorf("invalid edit range [%d,%d) for file size %d", edit.Start, edit.End, info.Size())
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".topsailai-file-write-*")
	if err != nil {
		return err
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
		return err
	}
	if _, err := io.CopyN(tmp, old, edit.Start); err != nil {
		return err
	}
	if _, err := tmp.Write(edit.Replacement); err != nil {
		return err
	}
	if _, err := old.Seek(edit.End, io.SeekStart); err != nil {
		return err
	}
	if _, err := io.Copy(tmp, old); err != nil {
		return err
	}
	if err := old.Close(); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// UpdateFile performs a read-modify-write on an operating-system file.
//
// The operating-system implementation has no advisory lock to hold, so it reads
// and writes directly. Callers that need cross-process serialization must use an
// implementation that provides it.
func (OSFS) UpdateFile(path string, fn func(existing []byte, exists bool) ([]byte, error)) error {
	existing, err := os.ReadFile(path)
	exists := true
	if err != nil {
		if !os.IsNotExist(err) {
			return err
		}
		existing = nil
		exists = false
	}
	updated, err := fn(existing, exists)
	if err != nil {
		return err
	}
	return os.WriteFile(path, updated, 0o644)
}

// Stat stats an operating-system path.
func (OSFS) Stat(path string) (os.FileInfo, error) {
	return os.Stat(path)
}

// ReadDir lists an operating-system folder.
func (OSFS) ReadDir(path string) ([]os.DirEntry, error) {
	return os.ReadDir(path)
}

// MkdirAll creates an operating-system folder.
func (OSFS) MkdirAll(path string, perm os.FileMode) error {
	return os.MkdirAll(path, perm)
}

// DeleteFile removes one operating-system file.
//
// A folder is refused so this operation never removes a whole subtree, and a
// missing file is reported as ErrFileNotFound so a caller can distinguish an
// absent file from a failed removal.
func (OSFS) DeleteFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %s", ErrFileNotFound, path)
		}
		return err
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %s is a folder, only files can be deleted", ErrInvalidParameter, path)
	}
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %s", ErrFileNotFound, path)
		}
		return err
	}
	return nil
}

// MoveFile renames one operating-system file and creates missing destination
// parents. Existing destinations are refused unless overwrite is explicit.
func (OSFS) MoveFile(source string, destination string, overwrite bool) error {
	sourceInfo, err := os.Lstat(source)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("%w: %s", ErrFileNotFound, source)
		}
		return err
	}
	if sourceInfo.IsDir() {
		return fmt.Errorf("%w: %s is a folder, only files can be moved", ErrInvalidParameter, source)
	}
	if !sourceInfo.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a regular file", ErrInvalidParameter, source)
	}
	if filepath.Clean(source) == filepath.Clean(destination) {
		return fmt.Errorf("%w: source and destination are the same file", ErrInvalidParameter)
	}
	if destinationInfo, statErr := os.Lstat(destination); statErr == nil {
		if os.SameFile(sourceInfo, destinationInfo) {
			return fmt.Errorf("%w: source and destination are the same file", ErrInvalidParameter)
		}
		if destinationInfo.IsDir() {
			return fmt.Errorf("%w: %s is a folder, only files can be moved", ErrInvalidParameter, destination)
		}
		if !overwrite {
			return fmt.Errorf("%w: destination file %q already exists; pass --force to replace it", ErrInvalidParameter, destination)
		}
	} else if !os.IsNotExist(statErr) {
		return statErr
	}
	if err := os.MkdirAll(filepath.Dir(destination), 0o755); err != nil {
		return err
	}
	return os.Rename(source, destination)
}

// resolveFS returns the effective file system, falling back to OSFS when the
// caller supplied none.
func resolveFS(fs FS) FS {
	if fs == nil {
		return OSFS{}
	}
	return fs
}
