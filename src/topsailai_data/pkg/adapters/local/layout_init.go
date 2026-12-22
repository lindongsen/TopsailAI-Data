package local

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/models"
)

const layoutMarkerName = "topsailai_data.json"

// layoutMarker identifies the fresh-store format independently of object schema.
type layoutMarker struct {
	Layout        string `json:"layout"`
	LayoutVersion int    `json:"layout_version"`
	SchemaVersion int    `json:"schema_version"`
}

// Init prepares or validates the new store layout without migrating old stores.
// It is not used by legacy adapters until the coherent runtime cutover.
//
// A marked store is validated under a shared namespace gate, so concurrent
// commands that only read or lock objects do not serialize on initialization.
// Creating a fresh store, or repairing a marked store whose tree roots are
// missing, takes the exclusive gate because it writes directories.
func (l StoreLayout) Init() error {
	if l.storeRoot == "" {
		return fmt.Errorf("uninitialized layout: %w", apperrors.ErrInvalidPath)
	}
	if err := os.MkdirAll(l.storeRoot, 0o755); err != nil {
		return fmt.Errorf("create store root: %w", relativePathError(err, "."))
	}
	if err := requireLayoutDirectory(l.storeRoot, "."); err != nil {
		return err
	}
	markerPath := filepath.Join(l.storeRoot, layoutMarkerName)
	if _, err := os.Lstat(markerPath); err == nil {
		return l.validateExistingLayout()
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect layout marker: %w", relativePathError(err, layoutMarkerName))
	}
	return l.createLayout()
}

// createLayout initializes a fresh store under the exclusive namespace gate.
func (l StoreLayout) createLayout() error {
	lock, err := AcquireNamespaceLock(l.storeRoot)
	if err != nil {
		return err
	}
	result := l.prepareLayoutMarker()
	if result == nil {
		result = l.ensureLayoutRoots()
	}
	return errors.Join(result, lock.Release())
}

// validateExistingLayout checks a marked store under a shared namespace gate.
// When a tree root is missing it retries under the exclusive gate and repairs
// the store, so a crash between marker publication and directory creation does
// not leave a store that every command refuses.
func (l StoreLayout) validateExistingLayout() error {
	lock, err := acquireNamespaceLock(l.storeRoot, false)
	if err != nil {
		return err
	}
	missing, checkErr := l.checkExistingLayout()
	if releaseErr := lock.Release(); releaseErr != nil {
		return errors.Join(checkErr, fmt.Errorf("release layout validation lock: %w", releaseErr))
	}
	if checkErr != nil {
		return checkErr
	}
	if !missing {
		return nil
	}
	return l.repairLayoutRoots()
}

// checkExistingLayout validates the marker and reports whether a tree root is missing.
func (l StoreLayout) checkExistingLayout() (bool, error) {
	if err := validateLayoutMarker(filepath.Join(l.storeRoot, layoutMarkerName)); err != nil {
		return false, err
	}
	missing := false
	for _, path := range []string{l.ObjectRoot(), l.MetaRoot()} {
		display := displayPath(l.storeRoot, path)
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			missing = true
			continue
		}
		if err != nil {
			return false, fmt.Errorf("inspect layout directory %q: %w", display, relativePathError(err, display))
		}
		if !info.IsDir() {
			return false, fmt.Errorf("layout root %q is not a directory: %w", display, apperrors.ErrInvalidPath)
		}
	}
	return missing, nil
}

// repairLayoutRoots recreates missing tree roots under the exclusive gate.
func (l StoreLayout) repairLayoutRoots() error {
	lock, err := AcquireNamespaceLock(l.storeRoot)
	if err != nil {
		return err
	}
	result := validateLayoutMarker(filepath.Join(l.storeRoot, layoutMarkerName))
	if result == nil {
		result = l.ensureLayoutRoots()
	}
	return errors.Join(result, lock.Release())
}

// ensureLayoutRoots creates and validates the object and metadata tree roots.
func (l StoreLayout) ensureLayoutRoots() error {
	for _, path := range []string{l.ObjectRoot(), l.MetaRoot()} {
		display := displayPath(l.storeRoot, path)
		if err := os.Mkdir(path, 0o755); err != nil && !os.IsExist(err) {
			return fmt.Errorf("create layout tree %q: %w", display, relativePathError(err, display))
		}
		if err := requireLayoutDirectory(path, display); err != nil {
			return err
		}
	}
	return nil
}

// requireLayoutDirectory rejects symlinks and other non-directory tree roots.
// name is the store-relative display name, so the message never exposes the host path.
func requireLayoutDirectory(path, name string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("inspect layout directory %q: %w", name, relativePathError(err, name))
	}
	if !info.IsDir() {
		return fmt.Errorf("layout root %q is not a directory: %w", name, apperrors.ErrInvalidPath)
	}
	return nil
}

// prepareLayoutMarker accepts only the known format or an empty fresh root.
func (l StoreLayout) prepareLayoutMarker() error {
	path := filepath.Join(l.storeRoot, layoutMarkerName)
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("layout marker must be regular: %w", apperrors.ErrInvalidPath)
		}
		return validateLayoutMarker(path)
	}
	if !os.IsNotExist(err) {
		return fmt.Errorf("inspect layout marker: %w", relativePathError(err, layoutMarkerName))
	}
	if err := l.requireFreshLayoutRoot(); err != nil {
		return err
	}
	marker := layoutMarker{Layout: "object-meta", LayoutVersion: 1, SchemaVersion: models.CurrentSchemaVersion}
	data, err := json.Marshal(marker)
	if err != nil {
		return fmt.Errorf("encode layout marker: %w", err)
	}
	return publishLayoutMarker(path, append(data, '\n'))
}

// publishLayoutMarker publishes only a fully written marker under the namespace lock.
func publishLayoutMarker(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".layout-marker-*.tmp")
	if err != nil {
		return fmt.Errorf("create temporary layout marker: %w", relativePathError(err, layoutMarkerName))
	}
	defer func() {
		_ = f.Close()
		if err := os.Remove(f.Name()); err == nil {
			slog.Debug("removed temporary layout marker", "path", f.Name())
		} else if !os.IsNotExist(err) {
			slog.Warn("remove temporary layout marker", "path", f.Name(), "error", err)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return fmt.Errorf("write layout marker: %w", err)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync layout marker: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close layout marker: %w", err)
	}
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("publish layout marker: %w", relativePathError(err, layoutMarkerName))
	}
	return nil
}

// requireFreshLayoutRoot reads at most two entries to reject nonempty stores.
func (l StoreLayout) requireFreshLayoutRoot() error {
	f, err := os.Open(l.storeRoot)
	if err != nil {
		return fmt.Errorf("open fresh store root: %w", relativePathError(err, "."))
	}
	defer f.Close()
	entries, err := f.Readdirnames(2)
	if err != nil && err != io.EOF {
		return fmt.Errorf("read fresh store root: %w", relativePathError(err, "."))
	}
	for _, name := range entries {
		if name != ".topsailai-data-namespace.lock" {
			return fmt.Errorf("unmarked nonempty store requires a fresh root; migration is unsupported: %w", apperrors.ErrInvalidPath)
		}
	}
	return nil
}

// validateLayoutMarker bounds reads and refuses unknown layout/schema versions.
func validateLayoutMarker(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("open layout marker: %w", relativePathError(err, layoutMarkerName))
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return fmt.Errorf("read layout marker: %w", relativePathError(err, layoutMarkerName))
	}
	var marker layoutMarker
	if len(data) > 4096 || json.Unmarshal(data, &marker) != nil {
		return fmt.Errorf("invalid layout marker: %w", apperrors.ErrCorruptedMetadata)
	}
	if marker.Layout != "object-meta" || marker.LayoutVersion != 1 || marker.SchemaVersion != models.CurrentSchemaVersion {
		return fmt.Errorf("unsupported layout %q version %d schema %d: %w", marker.Layout, marker.LayoutVersion, marker.SchemaVersion, apperrors.ErrCorruptedMetadata)
	}
	return nil
}
