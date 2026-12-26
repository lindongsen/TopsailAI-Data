package manager

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/topsailai/topsailai_data/pkg/adapters/local"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// publishCreatedObject reserves the payload boundary and the creating metadata
// record under namespace custody, then publishes the payload and activates the
// record under object custody alone.
func (m *Manager) publishCreatedObject(ctx context.Context, name, description string, opts CreateObjectOptions, data []byte) (*models.Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	now := time.Now()
	ref, err := local.BuildObjectPath(now, opts.Classify, name)
	if err != nil {
		return nil, err
	}
	tags, err := normalizeTags(opts.Tags)
	if err != nil {
		return nil, err
	}
	layout, err := local.NewStoreLayout(m.metaRoot)
	if err != nil {
		return nil, err
	}
	id := models.ObjectID(name)
	obj := &models.Object{ID: id, Name: name, Path: ref, DataRef: ref,
		Status: models.ObjectStatusCreating, SchemaVersion: models.CurrentSchemaVersion,
		CreatedAt: now, UpdatedAt: now, Description: description, Tags: tags}
	lock, err := m.reserveCreatedObject(ctx, layout, obj, ref, name)
	if err != nil {
		return nil, err
	}
	defer releaseNamespaceLock(lock)
	if _, err := m.actual.WriteArchive(ctx, ref, bytes.NewReader(data)); err != nil {
		return nil, fmt.Errorf("write creating payload: %w", err)
	}
	obj.Status = models.ObjectStatusActive
	if opts.UpdatedAt != nil {
		obj.UpdatedAt = *opts.UpdatedAt
	} else {
		obj.UpdatedAt = time.Now()
	}
	if err := m.meta.Update(ctx, obj); err != nil {
		return nil, fmt.Errorf("activate object: %w", err)
	}
	m.recordWrite(ctx, obj)
	return m.meta.Get(ctx, id, false)
}

// reserveCreatedObject holds the exclusive namespace gate only for the
// namespace-changing prefix of creation: destination boundary validation, the
// removal of a ceased predecessor, the payload boundary reservation, and the
// creating metadata record. The gate is released before returning, so the
// archive write and activation run under object custody alone and an unrelated
// object's operation is not refused while a large payload is being written.
func (m *Manager) reserveCreatedObject(ctx context.Context, layout local.StoreLayout, obj *models.Object, ref, name string) (*local.Lock, error) {
	gate, err := local.AcquireNamespaceLock(m.metaRoot)
	if err != nil {
		return nil, err
	}
	defer releaseNamespaceLock(gate)
	dir, err := layout.ResolveObjectRef(ref)
	if err != nil {
		return nil, err
	}
	if err := local.CheckNamespaceDestination(layout.ObjectRoot(), dir); err != nil {
		return nil, err
	}
	if err := m.purgeReplacedObject(ctx, layout, obj.ID); err != nil {
		return nil, err
	}
	lock, err := layout.AcquireMetadataLockUnderNamespace(obj.ID, true)
	if err != nil {
		return nil, err
	}
	if err := reservePayloadBoundary(dir, ref, name); err != nil {
		releaseNamespaceLock(lock)
		return nil, err
	}
	if err := m.meta.Create(ctx, obj); err != nil {
		releaseNamespaceLock(lock)
		return nil, fmt.Errorf("publish creating metadata: %w", err)
	}
	return lock, nil
}

// reservePayloadBoundary creates the payload directory and its same-named
// Markdown boundary marker. The caller holds namespace custody.
func reservePayloadBoundary(dir, ref, name string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create payload boundary directory %q: %w", ref, local.RelativePathError(err, ref))
	}
	marker, err := os.OpenFile(filepath.Join(dir, name+".md"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		markerName := ref + "/" + name + ".md"
		return fmt.Errorf("reserve payload boundary %q: %w", markerName, local.RelativePathError(err, markerName))
	}
	if err := marker.Close(); err != nil {
		return fmt.Errorf("close payload boundary: %w", err)
	}
	return nil
}

// purgeReplacedObject serializes ceased-ID removal before opening its replacement lock.
// The caller retains namespace custody across removal and replacement.
func (m *Manager) purgeReplacedObject(ctx context.Context, layout local.StoreLayout, id models.ObjectID) error {
	existing, err := m.meta.Get(ctx, id, true)
	if errors.Is(err, apperrors.ErrObjectNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("check existing object: %w", err)
	}
	if existing.Status != models.ObjectStatusCeased {
		return fmt.Errorf("%w: %s", apperrors.ErrObjectExists, id)
	}
	lock, err := layout.AcquireMetadataLockUnderNamespace(id, true)
	if err != nil {
		return err
	}
	defer releaseNamespaceLock(lock)
	if err := m.actual.Delete(ctx, existing.DataRef); err != nil {
		return fmt.Errorf("remove ceased payload before replacement: %w", err)
	}
	if err := m.meta.Purge(ctx, id); err != nil {
		return fmt.Errorf("purge ceased object: %w", err)
	}
	return nil
}
