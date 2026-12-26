// Package backend defines the Backend interface that abstracts all manager
// operations, allowing the CLI to work with either a local manager or a remote
// HTTP server.
package backend

import (
	"context"
	"io"

	"github.com/topsailai/topsailai_data/pkg/adapters"
	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// Backend abstracts all object store operations.
//
// Implementations include LocalBackend (wrapping *manager.Manager) and
// HTTPBackend (making HTTP requests to a remote server).
// OverwriteBackend accepts explicit overwrite intent for whole-file writes.
type OverwriteBackend interface {
	WriteActualFileWithOverwrite(ctx context.Context, id models.ObjectID, filename string, r io.Reader, overwrite bool) error
}

// PathDeletionBackend removes files or folders with explicit recursive intent.
type PathDeletionBackend interface {
	DeleteActualPath(ctx context.Context, id models.ObjectID, filename string, recursive bool) error
}

type Backend interface {
	// Metadata operations
	CreateObject(ctx context.Context, name string, opts manager.CreateObjectOptions) (*models.Object, error)
	GetObject(ctx context.Context, id models.ObjectID, includeDeleted bool) (*models.Object, error)
	UpdateObject(ctx context.Context, id models.ObjectID, opts manager.UpdateObjectOptions) (*models.Object, error)
	// TransferObject publishes one complete object version (payload archive,
	// description, whole tag set) under one object custody and one version
	// precondition. It replaces the sequence of independent payload, description
	// and tag writes, because that sequence lets two concurrent transfers
	// interleave one writer's payload with another writer's metadata.
	TransferObject(ctx context.Context, id models.ObjectID, opts manager.TransferObjectOptions) (*models.Object, error)
	ListObjects(ctx context.Context, opts models.ListOptions) ([]*models.Object, error)
	SearchObjects(ctx context.Context, terms []string, opts models.ListOptions) ([]*models.Object, error)

	// Lifecycle operations
	DeleteObject(ctx context.Context, id models.ObjectID) error
	RestoreObject(ctx context.Context, id models.ObjectID, r io.Reader) error
	MoveObject(ctx context.Context, id models.ObjectID, classify []string) error

	// Tag operations
	AddTag(ctx context.Context, id models.ObjectID, tag string) error
	RemoveTag(ctx context.Context, id models.ObjectID, tag string) error

	// Actual data operations
	ReadActualFile(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error)
	WriteActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error
	AppendActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error
	WriteActualFileAt(ctx context.Context, id models.ObjectID, filename string, r io.Reader, seek int64, insert bool) error
	EditActualFile(ctx context.Context, id models.ObjectID, filename string, planner manager.FileEditPlanner) error
	UpdateActualFile(ctx context.Context, id models.ObjectID, filename string, fn func(existing []byte, exists bool) ([]byte, error)) error
	ReadActualArchive(ctx context.Context, id models.ObjectID) (io.ReadCloser, error)
	UpdateActualData(ctx context.Context, id models.ObjectID, r io.Reader) error
	StatActualFile(ctx context.Context, id models.ObjectID, filename string) (adapters.FileInfo, error)
	ListActualFiles(ctx context.Context, id models.ObjectID) ([]string, error)
	DeleteActualFile(ctx context.Context, id models.ObjectID, filename string) error
	MoveActualFile(ctx context.Context, id models.ObjectID, source string, destination string, overwrite bool) error

	// Statistics
	GetObjectStat(ctx context.Context, id models.ObjectID) (*models.ObjectStat, error)
	TopObjectStats(ctx context.Context, opts manager.TopStatsOptions) ([]*manager.ObjectStatEntry, error)

	// GC
	GCObjects(ctx context.Context, force bool) error

	// GC and lifecycle enumeration
	ListCreatingObjects(ctx context.Context) ([]*models.Object, error)
	CleanupCreatingObject(ctx context.Context, id models.ObjectID) error
	ListDeletedObjects(ctx context.Context) ([]*models.Object, error)

	// Config and lifecycle
	Root() string
	Config() *config.Config
	Close() error
}
