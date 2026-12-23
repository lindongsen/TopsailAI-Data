package backend

import (
	"context"
	"io"

	"github.com/topsailai/topsailai_data/pkg/models"
)

// Quiet payload reads for the local backend. The manager provides the
// non-counting variants, so an inspection command leaves the read counter
// untouched.

// ListActualFilesQuiet lists payload files without recording a read.
func (b *LocalBackend) ListActualFilesQuiet(ctx context.Context, id models.ObjectID) ([]string, error) {
	return b.mgr.ListActualFilesQuiet(ctx, id)
}

// ReadActualFileQuiet reads one payload file without recording a read.
func (b *LocalBackend) ReadActualFileQuiet(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error) {
	return b.mgr.ReadActualFileQuiet(ctx, id, filename)
}
