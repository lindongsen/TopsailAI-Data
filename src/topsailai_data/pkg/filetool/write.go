package filetool

import (
	"io"
	"path/filepath"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
)

// WriteFileOptions controls how content is written.
type WriteFileOptions struct {
	// Seek is the byte offset where writing starts. Negative values count from
	// the end of the existing content. Defaults to 0.
	Seek int64

	// Insert inserts content at Seek instead of overwriting existing bytes.
	Insert bool

	// Force permits a whole-file write to replace an existing object file.
	// Operating-system FS implementations retain their established replacement
	// behavior; object-backed implementations default to create-only.
	Force bool

	// FS is the file system to write to. A nil value uses the operating
	// system file system.
	FS FS
}

// WriteFile writes content to a file, creating parent folders as needed.
//
// With Seek 0 and Insert false the whole file is replaced only when the file
// system permits it. Object-backed file systems are create-only unless Force is
// true. A positive Seek is clamped to the existing content length. A negative
// Seek counts from the end; in insert mode the position is one past the counted
// offset so appending with Seek -1 works. Positional writes are explicit edits
// and are unaffected by Force.
func WriteFile(path string, content string, opts WriteFileOptions) error {
	if path == "" {
		return invalidParameter("file_path", path, "must be a non-empty string")
	}

	if opts.Insert {
		return insertAt(path, content, opts.Seek, opts.FS)
	}
	return overwriteAt(path, content, opts.Seek, opts.Force, opts.FS)
}

// insertAt inserts content at the requested position without removing bytes.
//
// The read and the write happen inside one lock-protected update, so a
// cooperating process cannot interleave its own write and silently discard this
// one.
func insertAt(path, content string, seek int64, fs FS) error {
	if seek == -1 {
		return appendText(path, content, fs)
	}
	return writeAt(path, content, seek, true, fs)
}

// overwriteAt replaces bytes starting at the requested position.
//
// A zero offset is a whole-file write and carries explicit overwrite intent to
// object-aware file systems. Other offsets are explicit edits performed inside
// one lock-protected update.
func overwriteAt(path, content string, seek int64, force bool, fs FS) error {
	if seek == 0 {
		return writeText(path, content, force, fs)
	}
	return writeAt(path, content, seek, false, fs)
}

// resolvePosition64 converts a seek value into a byte position without
// narrowing large file sizes to int.
func resolvePosition64(seek, length int64, insert bool) int64 {
	if seek < 0 {
		position := length + seek
		if insert {
			position++
		}
		if position < 0 {
			return 0
		}
		if position > length {
			return length
		}
		return position
	}
	if seek > length {
		return length
	}
	return seek
}

// writeAt streams a positional write after creating missing parent folders.
func writeAt(path, content string, seek int64, insert bool, fs FS) error {
	target := resolveFS(fs)
	if err := ensureTextContent(content); err != nil {
		return err
	}
	if err := ensureTextTarget(target, path); err != nil {
		return err
	}
	if err := ensureWriteParent(target, path); err != nil {
		return err
	}
	return target.WriteAt(path, strings.NewReader(content), seek, insert, 0o644)
}

// writeText writes content to a file, creating parent folders as needed.
func writeText(path, content string, force bool, fs FS) error {
	target := resolveFS(fs)
	if err := ensureTextContent(content); err != nil {
		return err
	}
	writer, intentAware := target.(OverwriteWriter)
	if !intentAware || force {
		if err := ensureTextTarget(target, path); err != nil {
			return err
		}
	}
	if err := ensureWriteParent(target, path); err != nil {
		return err
	}
	if intentAware {
		return writer.WriteFileWithOverwrite(path, []byte(content), 0o644, force)
	}
	return target.WriteFile(path, []byte(content), 0o644)
}

// AppendFile appends content to a file, creating parent folders as needed.
func AppendFile(path, content string) error {
	return AppendFileWithFS(path, content, nil)
}

// AppendFileWithFS appends content to a file through the given file system.
//
// A nil file system uses the operating system file system.
func AppendFileWithFS(path, content string, fs FS) error {
	if path == "" {
		return invalidParameter("file_path", path, "must be a non-empty string")
	}
	return appendText(path, content, fs)
}

// appendText appends content to a file, creating parent folders as needed.
func appendText(path, content string, fs FS) error {
	target := resolveFS(fs)
	if err := ensureTextContent(content); err != nil {
		return err
	}
	if err := ensureTextTarget(target, path); err != nil {
		return err
	}
	if err := ensureWriteParent(target, path); err != nil {
		return err
	}
	return target.AppendFile(path, []byte(content), 0o644)
}

// WriteFileFrom replaces a file from a stream, creating parent folders as
// needed. Object-backed file systems are create-only unless overwrite is true.
//
// It exists so a large source is copied instead of being buffered in memory.
// The whole write happens under one lock-protected custody scope. The streamed
// content is checked for binary data before the destination is touched.
func WriteFileFrom(path string, r io.Reader, fs FS) error {
	return WriteFileFromWithOverwrite(path, r, false, fs)
}

// WriteFileFromWithOverwrite writes a streamed whole file with explicit
// overwrite intent.
func WriteFileFromWithOverwrite(path string, r io.Reader, overwrite bool, fs FS) error {
	if path == "" {
		return invalidParameter("file_path", path, "must be a non-empty string")
	}
	target := resolveFS(fs)
	writer, intentAware := target.(OverwriteWriter)
	if !intentAware || overwrite {
		if err := ensureTextTarget(target, path); err != nil {
			return err
		}
	}
	text, cleanup, err := prepareTextStream(r)
	if err != nil {
		return err
	}
	defer cleanup()
	if err := ensureWriteParent(target, path); err != nil {
		return err
	}
	if intentAware {
		return writer.WriteFileFromWithOverwrite(path, text, 0o644, overwrite)
	}
	return target.WriteFileFrom(path, text, 0o644)
}

// AppendFrom appends a stream to a file, creating parent folders as needed.
//
// It exists so a large source is copied instead of being buffered in memory.
// The whole append happens under one lock-protected custody scope. The streamed
// content is checked for binary data before the destination is touched, so a
// refused append leaves the existing content unchanged.
func AppendFrom(path string, r io.Reader, fs FS) error {
	if path == "" {
		return invalidParameter("file_path", path, "must be a non-empty string")
	}
	target := resolveFS(fs)
	if err := ensureTextTarget(target, path); err != nil {
		return err
	}
	text, cleanup, err := prepareTextStream(r)
	if err != nil {
		return err
	}
	defer cleanup()
	if err := ensureWriteParent(target, path); err != nil {
		return err
	}
	return target.AppendFrom(path, text, 0o644)
}

// writeParentCreator lets object-backed storage create implicit parent
// directories without materializing marker files. Explicit mkdirs still uses
// FS.MkdirAll and retains its discoverability contract.
type writeParentCreator interface {
	EnsureWriteParent(path string) error
}

// ensureWriteParent creates only the parent directories needed for a write.
func ensureWriteParent(target FS, filePath string) error {
	dir := filepath.Dir(filePath)
	if dir == "" || dir == "." {
		return nil
	}
	if creator, ok := target.(writeParentCreator); ok {
		return creator.EnsureWriteParent(dir)
	}
	return target.MkdirAll(dir, 0o755)
}

// unifiedDiff renders a unified diff between two texts.
//
// The diff is produced from in-memory snapshots so the caller can compare the
// previous content with the new content without temporary files.
func unifiedDiff(before, after, fromName, toName string) string {
	diff := difflib.UnifiedDiff{
		A:        difflib.SplitLines(before),
		B:        difflib.SplitLines(after),
		FromFile: fromName,
		ToFile:   toName,
		Context:  3,
	}
	text, err := difflib.GetUnifiedDiffString(diff)
	if err != nil {
		return "\n---\nNothing Changed"
	}
	if text == "" {
		return "\n---\nNothing Changed"
	}
	return text
}
