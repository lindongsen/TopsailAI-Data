package backend

import (
	"context"
	"io"
	"sync"

	"github.com/topsailai/topsailai_data/pkg/adapters"
	"github.com/topsailai/topsailai_data/pkg/gitstore"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// auditedBackend records successful mutations in a local Git audit repository.
// Embedding Backend preserves every read-only operation unchanged.
type auditedBackend struct {
	Backend
	repository *gitstore.Repository
	deferred   bool
	mu         sync.Mutex
	dirty      bool
	// admitted records that a transfer admission gate admitted the deletion
	// performed since the last flush, so the deferred snapshot may record it.
	admitted bool
}

// NewAuditedBackend wraps a backend with a snapshot after every successful
// mutation. Server spaces use this mode so one successful request is one audit
// boundary.
func NewAuditedBackend(b Backend, repository *gitstore.Repository) Backend {
	return &auditedBackend{Backend: b, repository: repository}
}

// NewDeferredAuditedBackend wraps all successful writes but defers their Git
// snapshot until the returned flush function is called. The CLI uses this mode
// so a multi-step sync is committed only after the whole command succeeds. A
// forced flush also captures pending local changes after a successful transfer.
func NewDeferredAuditedBackend(b Backend, repository *gitstore.Repository) (Backend, func(context.Context, bool)) {
	audited := &auditedBackend{Backend: b, repository: repository, deferred: true}
	return audited, audited.flushBestEffort
}

// ListActualFilesQuiet preserves the wrapped backend's non-counting list seam.
func (b *auditedBackend) ListActualFilesQuiet(ctx context.Context, id models.ObjectID) ([]string, error) {
	return ListActualFilesQuiet(ctx, b.Backend, id)
}

// ReadActualFileQuiet preserves the wrapped backend's non-counting read seam.
func (b *auditedBackend) ReadActualFileQuiet(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error) {
	return ReadActualFileQuiet(ctx, b.Backend, id, filename)
}

func (b *auditedBackend) snapshot(ctx context.Context, err error) error {
	if err != nil {
		return err
	}
	if !b.deferred {
		b.repository.SnapshotBestEffort(ctx)
		return nil
	}
	b.mu.Lock()
	b.dirty = true
	if adapters.TransferDeletionAdmitted(ctx) {
		b.admitted = true
	}
	b.mu.Unlock()
	return nil
}

func (b *auditedBackend) flushBestEffort(ctx context.Context, force bool) {
	b.mu.Lock()
	dirty := b.dirty
	admitted := b.admitted
	b.dirty = false
	b.admitted = false
	b.mu.Unlock()
	if admitted {
		ctx = adapters.WithAdmittedTransferDeletion(ctx)
	}
	if dirty || force {
		b.repository.SnapshotBestEffort(ctx)
	}
}

// CreateObject creates an object and records the successful mutation.
func (b *auditedBackend) CreateObject(ctx context.Context, name string, opts manager.CreateObjectOptions) (*models.Object, error) {
	object, err := b.Backend.CreateObject(ctx, name, opts)
	return object, b.snapshot(ctx, err)
}

// UpdateObject updates an object and records the successful mutation.
func (b *auditedBackend) UpdateObject(ctx context.Context, id models.ObjectID, opts manager.UpdateObjectOptions) (*models.Object, error) {
	object, err := b.Backend.UpdateObject(ctx, id, opts)
	return object, b.snapshot(ctx, err)
}

// TransferObject publishes one complete object version and records the
// successful mutation. A successful transfer means the admission gate reviewed
// the payload diff and admitted the deletion, so the audit snapshot may record
// it instead of refusing it and leaving the store dirty.
func (b *auditedBackend) TransferObject(ctx context.Context, id models.ObjectID, opts manager.TransferObjectOptions) (*models.Object, error) {
	object, err := b.Backend.TransferObject(ctx, id, opts)
	return object, b.snapshot(adapters.WithAdmittedTransferDeletion(ctx), err)
}

// DeleteObject deletes an object and records the successful mutation.
func (b *auditedBackend) DeleteObject(ctx context.Context, id models.ObjectID) error {
	return b.snapshot(ctx, b.Backend.DeleteObject(ctx, id))
}

// RestoreObject restores an object and records the successful mutation.
func (b *auditedBackend) RestoreObject(ctx context.Context, id models.ObjectID, r io.Reader) error {
	return b.snapshot(ctx, b.Backend.RestoreObject(ctx, id, r))
}

// MoveObject moves an object and records the successful mutation.
func (b *auditedBackend) MoveObject(ctx context.Context, id models.ObjectID, classify []string) error {
	return b.snapshot(ctx, b.Backend.MoveObject(ctx, id, classify))
}

// AddTag adds a tag and records the successful mutation.
func (b *auditedBackend) AddTag(ctx context.Context, id models.ObjectID, tag string) error {
	return b.snapshot(ctx, b.Backend.AddTag(ctx, id, tag))
}

// RemoveTag removes a tag and records the successful mutation.
func (b *auditedBackend) RemoveTag(ctx context.Context, id models.ObjectID, tag string) error {
	return b.snapshot(ctx, b.Backend.RemoveTag(ctx, id, tag))
}

// WriteActualFile writes a file and records the successful mutation.
func (b *auditedBackend) WriteActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error {
	return b.snapshot(ctx, b.Backend.WriteActualFile(ctx, id, filename, r))
}

// WriteActualFileWithOverwrite writes through an overwrite-capable backend and
// records the successful mutation.
func (b *auditedBackend) WriteActualFileWithOverwrite(ctx context.Context, id models.ObjectID, filename string, r io.Reader, overwrite bool) error {
	writer, ok := b.Backend.(OverwriteBackend)
	if !ok {
		return b.WriteActualFile(ctx, id, filename, r)
	}
	return b.snapshot(ctx, writer.WriteActualFileWithOverwrite(ctx, id, filename, r, overwrite))
}

// AppendActualFile appends to a file and records the successful mutation.
func (b *auditedBackend) AppendActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error {
	return b.snapshot(ctx, b.Backend.AppendActualFile(ctx, id, filename, r))
}

// WriteActualFileAt edits a file at an offset and records the successful mutation.
func (b *auditedBackend) WriteActualFileAt(ctx context.Context, id models.ObjectID, filename string, r io.Reader, seek int64, insert bool) error {
	return b.snapshot(ctx, b.Backend.WriteActualFileAt(ctx, id, filename, r, seek, insert))
}

// EditActualFile edits a file and records the successful mutation.
func (b *auditedBackend) EditActualFile(ctx context.Context, id models.ObjectID, filename string, planner manager.FileEditPlanner) error {
	return b.snapshot(ctx, b.Backend.EditActualFile(ctx, id, filename, planner))
}

// UpdateActualFile updates a file and records the successful mutation.
func (b *auditedBackend) UpdateActualFile(ctx context.Context, id models.ObjectID, filename string, fn func([]byte, bool) ([]byte, error)) error {
	return b.snapshot(ctx, b.Backend.UpdateActualFile(ctx, id, filename, fn))
}

// UpdateActualData replaces object data and records the successful mutation.
func (b *auditedBackend) UpdateActualData(ctx context.Context, id models.ObjectID, r io.Reader) error {
	return b.snapshot(ctx, b.Backend.UpdateActualData(ctx, id, r))
}

// DeleteActualFile deletes a file and records the successful mutation.
func (b *auditedBackend) DeleteActualFile(ctx context.Context, id models.ObjectID, filename string) error {
	return b.snapshot(ctx, b.Backend.DeleteActualFile(ctx, id, filename))
}

// DeleteActualPath deletes a path through a path-capable backend and records
// the successful mutation.
func (b *auditedBackend) DeleteActualPath(ctx context.Context, id models.ObjectID, filename string, recursive bool) error {
	deleter, ok := b.Backend.(PathDeletionBackend)
	if !ok {
		return b.DeleteActualFile(ctx, id, filename)
	}
	return b.snapshot(ctx, deleter.DeleteActualPath(ctx, id, filename, recursive))
}

// MoveActualFile moves a file and records the successful mutation.
func (b *auditedBackend) MoveActualFile(ctx context.Context, id models.ObjectID, source, destination string, overwrite bool) error {
	return b.snapshot(ctx, b.Backend.MoveActualFile(ctx, id, source, destination, overwrite))
}

// GCObjects garbage-collects objects and records the successful mutation.
func (b *auditedBackend) GCObjects(ctx context.Context, force bool) error {
	return b.snapshot(ctx, b.Backend.GCObjects(ctx, force))
}

// CleanupCreatingObject removes an incomplete object and records the mutation.
func (b *auditedBackend) CleanupCreatingObject(ctx context.Context, id models.ObjectID) error {
	return b.snapshot(ctx, b.Backend.CleanupCreatingObject(ctx, id))
}
