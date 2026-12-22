package local

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// namespaceLockName is the persistent store gate file name relative to the root.
const namespaceLockName = ".topsailai-data-namespace.lock"

// AcquireNamespaceLock serializes namespace-changing operations before object
// locking. The persistent lock file must never be unlinked on release.
func AcquireNamespaceLock(root string) (*Lock, error) {
	return acquireNamespaceLock(root, true)
}

// acquireNamespaceLock opens the store gate with the requested mode. An
// exclusive gate serializes namespace mutations; a shared gate lets concurrent
// readers and object-lock holders proceed while still conflicting with a
// mutation. The persistent lock file must never be unlinked on release.
func acquireNamespaceLock(root string, exclusive bool) (*Lock, error) {
	path := filepath.Join(root, namespaceLockName)
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return nil, fmt.Errorf("namespace lock %q must be regular: %w", namespaceLockName, apperrors.ErrInvalidPath)
		}
	} else if !os.IsNotExist(err) {
		return nil, fmt.Errorf("inspect namespace lock %q: %w", namespaceLockName, relativePathError(err, namespaceLockName))
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open namespace lock %q: %w", namespaceLockName, relativePathError(err, namespaceLockName))
	}
	if err := flockAcquire(f, exclusive); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("acquire namespace lock %q: %w", namespaceLockName, err)
	}
	return &Lock{path: path, file: f}, nil
}

// CheckNamespaceDestination rejects nesting and occupied destinations without
// scanning the store. Callers must hold the namespace lock through mutation.
// Filesystem writers that ignore that lock are outside this advisory contract.
func CheckNamespaceDestination(root, destination string) error {
	rel, err := filepath.Rel(root, destination)
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		name := filepath.Base(destination)
		if err == nil && rel != "." {
			name = filepath.ToSlash(rel)
		}
		return fmt.Errorf("destination %q is outside payload root: %w", name, apperrors.ErrInvalidPath)
	}
	current := root
	parts := strings.Split(rel, string(filepath.Separator))
	for i, part := range parts[:len(parts)-1] {
		current = filepath.Join(current, part)
		ancestor := filepath.ToSlash(strings.Join(parts[:i+1], string(filepath.Separator)))
		if err := checkNamespaceAncestor(current, ancestor); err != nil {
			return err
		}
	}
	info, err := os.Lstat(destination)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect destination %q: %w", rel, relativePathError(err, rel))
	}
	if !info.IsDir() {
		return fmt.Errorf("destination %q is not a directory: %w", rel, apperrors.ErrObjectExists)
	}
	dir, err := os.Open(destination)
	if err != nil {
		return fmt.Errorf("open destination %q: %w", rel, relativePathError(err, rel))
	}
	defer dir.Close()
	_, err = dir.Readdirnames(1)
	if err == io.EOF {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read destination %q: %w", rel, relativePathError(err, rel))
	}
	return fmt.Errorf("destination %q is not empty: %w", rel, apperrors.ErrObjectExists)
}

// checkNamespaceAncestor refuses symlinks and object boundaries in a target path.
// name is the store-relative display name, so the message never exposes the host path.
func checkNamespaceAncestor(path, name string) error {
	info, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("inspect ancestor %q: %w", name, relativePathError(err, name))
	}
	if !info.IsDir() {
		return fmt.Errorf("ancestor %q is not a directory: %w", name, apperrors.ErrInvalidPath)
	}
	for _, marker := range []string{"metadata.json", filepath.Base(path) + ".md"} {
		if _, err := os.Lstat(filepath.Join(path, marker)); err == nil {
			return fmt.Errorf("ancestor %q is an object boundary: %w", name, apperrors.ErrObjectExists)
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("inspect ancestor marker %q: %w", pathJoinSlash(name, marker), relativePathError(err, pathJoinSlash(name, marker)))
		}
	}
	return nil
}

// pathJoinSlash joins a store-relative display name and one more segment.
func pathJoinSlash(name, segment string) string {
	if name == "" {
		return segment
	}
	return name + "/" + segment
}
