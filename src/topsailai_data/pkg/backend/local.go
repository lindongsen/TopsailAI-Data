// Package backend provides implementations of the Backend interface.
package backend

import (
	"context"
	"io"

	"github.com/topsailai/topsailai_data/pkg/adapters"
	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// LocalBackend implements Backend by wrapping a *manager.Manager.
//
// This is the default backend for local operations.
type LocalBackend struct {
	mgr *manager.Manager
}

// NewLocalBackend creates a new LocalBackend wrapping the given manager.
func NewLocalBackend(mgr *manager.Manager) Backend {
	return &LocalBackend{mgr: mgr}
}

// Metadata operations

func (b *LocalBackend) CreateObject(ctx context.Context, name string, opts manager.CreateObjectOptions) (*models.Object, error) {
	return b.mgr.CreateObject(ctx, name, opts)
}

func (b *LocalBackend) GetObject(ctx context.Context, id models.ObjectID, includeDeleted bool) (*models.Object, error) {
	return b.mgr.GetObject(ctx, id, includeDeleted)
}

func (b *LocalBackend) UpdateObject(ctx context.Context, id models.ObjectID, opts manager.UpdateObjectOptions) (*models.Object, error) {
	return b.mgr.UpdateObject(ctx, id, opts)
}

func (b *LocalBackend) ListObjects(ctx context.Context, opts models.ListOptions) ([]*models.Object, error) {
	return b.mgr.ListObjects(ctx, opts)
}

func (b *LocalBackend) SearchObjects(ctx context.Context, terms []string, opts models.ListOptions) ([]*models.Object, error) {
	return b.mgr.SearchObjects(ctx, terms, opts)
}

// Lifecycle operations

func (b *LocalBackend) DeleteObject(ctx context.Context, id models.ObjectID) error {
	return b.mgr.DeleteObject(ctx, id)
}

func (b *LocalBackend) RestoreObject(ctx context.Context, id models.ObjectID, r io.Reader) error {
	return b.mgr.RestoreObject(ctx, id, r)
}

func (b *LocalBackend) MoveObject(ctx context.Context, id models.ObjectID, classify []string) error {
	return b.mgr.MoveObject(ctx, id, classify)
}

// Tag operations

func (b *LocalBackend) AddTag(ctx context.Context, id models.ObjectID, tag string) error {
	return b.mgr.AddTag(ctx, id, tag)
}

func (b *LocalBackend) RemoveTag(ctx context.Context, id models.ObjectID, tag string) error {
	return b.mgr.RemoveTag(ctx, id, tag)
}

// Actual data operations

func (b *LocalBackend) ReadActualFile(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error) {
	return b.mgr.ReadActualFile(ctx, id, filename)
}

func (b *LocalBackend) WriteActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error {
	return b.mgr.WriteActualFile(ctx, id, filename, r)
}

func (b *LocalBackend) WriteActualFileWithOverwrite(ctx context.Context, id models.ObjectID, filename string, r io.Reader, overwrite bool) error {
	return b.mgr.WriteActualFileWithOverwrite(ctx, id, filename, r, overwrite)
}

func (b *LocalBackend) AppendActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error {
	return b.mgr.AppendActualFile(ctx, id, filename, r)
}

func (b *LocalBackend) WriteActualFileAt(ctx context.Context, id models.ObjectID, filename string, r io.Reader, seek int64, insert bool) error {
	return b.mgr.WriteActualFileAt(ctx, id, filename, r, seek, insert)
}
func (b *LocalBackend) EditActualFile(ctx context.Context, id models.ObjectID, filename string, planner manager.FileEditPlanner) error {
	return b.mgr.EditActualFile(ctx, id, filename, planner)
}

func (b *LocalBackend) UpdateActualFile(ctx context.Context, id models.ObjectID, filename string, fn func(existing []byte, exists bool) ([]byte, error)) error {
	return b.mgr.UpdateActualFile(ctx, id, filename, fn)
}

func (b *LocalBackend) ReadActualArchive(ctx context.Context, id models.ObjectID) (io.ReadCloser, error) {
	return b.mgr.ReadActualArchive(ctx, id)
}

func (b *LocalBackend) UpdateActualData(ctx context.Context, id models.ObjectID, r io.Reader) error {
	return b.mgr.UpdateActualData(ctx, id, r)
}

// TransferObject publishes one complete object version under one object custody
// and one version precondition.
func (b *LocalBackend) TransferObject(ctx context.Context, id models.ObjectID, opts manager.TransferObjectOptions) (*models.Object, error) {
	return b.mgr.TransferObject(ctx, id, opts)
}

func (b *LocalBackend) StatActualFile(ctx context.Context, id models.ObjectID, filename string) (adapters.FileInfo, error) {
	return b.mgr.StatActualFile(ctx, id, filename)
}

func (b *LocalBackend) ListActualFiles(ctx context.Context, id models.ObjectID) ([]string, error) {
	return b.mgr.ListActualFiles(ctx, id)
}

func (b *LocalBackend) DeleteActualFile(ctx context.Context, id models.ObjectID, filename string) error {
	return b.mgr.DeleteActualFile(ctx, id, filename)
}

func (b *LocalBackend) DeleteActualPath(ctx context.Context, id models.ObjectID, filename string, recursive bool) error {
	return b.mgr.DeleteActualPath(ctx, id, filename, recursive)
}

func (b *LocalBackend) MoveActualFile(ctx context.Context, id models.ObjectID, source string, destination string, overwrite bool) error {
	return b.mgr.MoveActualFile(ctx, id, source, destination, overwrite)
}

// Statistics

func (b *LocalBackend) GetObjectStat(ctx context.Context, id models.ObjectID) (*models.ObjectStat, error) {
	return b.mgr.GetObjectStat(ctx, id)
}

func (b *LocalBackend) TopObjectStats(ctx context.Context, opts manager.TopStatsOptions) ([]*manager.ObjectStatEntry, error) {
	return b.mgr.TopObjectStats(ctx, opts)
}

// GC

func (b *LocalBackend) GCObjects(ctx context.Context, force bool) error {
	return b.mgr.GCObjects(ctx, force)
}

// Config and lifecycle

func (b *LocalBackend) Root() string {
	return b.mgr.Root()
}

func (b *LocalBackend) Config() *config.Config {
	return b.mgr.Config()
}

func (b *LocalBackend) Close() error {
	return b.mgr.Close()
}

// GC and lifecycle enumeration

func (b *LocalBackend) ListCreatingObjects(ctx context.Context) ([]*models.Object, error) {
	return b.mgr.ListCreatingObjects(ctx)
}

func (b *LocalBackend) CleanupCreatingObject(ctx context.Context, id models.ObjectID) error {
	return b.mgr.CleanupCreatingObject(ctx, id)
}

func (b *LocalBackend) ListDeletedObjects(ctx context.Context) ([]*models.Object, error) {
	return b.mgr.ListDeletedObjects(ctx)
}
