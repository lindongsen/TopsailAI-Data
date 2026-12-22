package local

import (
	stderrors "errors"
	"os"
	"path/filepath"
	"strings"
)

// relativePathError replaces the operating-system path in a PathError or a
// LinkError with the store-relative name the caller already knows, so a failed
// filesystem call never exposes the host layout. The wrapped cause is kept, so
// errors.Is and errors.As still observe the original error.
func relativePathError(err error, name string) error {
	if err == nil {
		return nil
	}
	var pathErr *os.PathError
	if stderrors.As(err, &pathErr) {
		return &os.PathError{Op: pathErr.Op, Path: name, Err: pathErr.Err}
	}
	var linkErr *os.LinkError
	if stderrors.As(err, &linkErr) {
		return &os.LinkError{Op: linkErr.Op, Old: name, New: name, Err: linkErr.Err}
	}
	return err
}

// relativeLinkError replaces both operating-system paths of a LinkError with
// the store-relative names of the two sides, preserving the wrapped cause.
func relativeLinkError(err error, oldName, newName string) error {
	if err == nil {
		return nil
	}
	var linkErr *os.LinkError
	if stderrors.As(err, &linkErr) {
		return &os.LinkError{Op: linkErr.Op, Old: oldName, New: newName, Err: linkErr.Err}
	}
	return relativePathError(err, oldName)
}

// RelativePathError replaces the operating-system path of err with the given
// store-relative name, so callers outside this package can report a failure
// without exposing the host layout. The wrapped cause is preserved.
func RelativePathError(err error, name string) error {
	return relativePathError(err, name)
}

// displayPath returns path relative to root, so an error message never reveals
// the host layout. A path outside root keeps only its base name.
func displayPath(root, path string) string {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.Base(path)
	}
	if rel == "." {
		return "."
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return filepath.Base(path)
	}
	return filepath.ToSlash(rel)
}

// insideRoot reports whether path lies beneath root.
func insideRoot(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	prefix := filepath.Clean(root) + string(filepath.Separator)
	return strings.HasPrefix(filepath.Clean(path), prefix)
}

// sanitizePathError rewrites an operating-system path inside root into its
// store-relative name. A path outside the store, such as a user's source file,
// is left untouched, and the wrapped cause is preserved.
func sanitizePathError(root string, err error) error {
	if err == nil {
		return nil
	}
	var pathErr *os.PathError
	if stderrors.As(err, &pathErr) {
		if insideRoot(root, pathErr.Path) {
			return relativePathError(err, displayPath(root, pathErr.Path))
		}
		return err
	}
	var linkErr *os.LinkError
	if stderrors.As(err, &linkErr) && insideRoot(root, linkErr.Old) {
		return relativeLinkError(err, displayPath(root, linkErr.Old), displayPath(root, linkErr.New))
	}
	return err
}
