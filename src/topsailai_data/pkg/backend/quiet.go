// Package backend provides the quiet (non-counting) payload read seam.
//
// A read-only inspection command such as cat-content must not change an
// object's usage statistics, because it reports what the store holds rather
// than a user reading the object. The Backend interface keeps its historical
// counting methods, and this optional interface adds the quiet variants so a
// backend that cannot offer them still satisfies Backend and simply falls back
// to the counting call.
package backend

import (
	"context"
	"io"

	"github.com/topsailai/topsailai_data/pkg/models"
)

// QuietBackend is implemented by backends that can read payload data without
// recording usage statistics.
type QuietBackend interface {
	// ListActualFilesQuiet returns the payload file names without recording a read.
	ListActualFilesQuiet(ctx context.Context, id models.ObjectID) ([]string, error)

	// ReadActualFileQuiet returns a stream for one payload file without
	// recording a read.
	ReadActualFileQuiet(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error)
}

// ListActualFilesQuiet lists payload files through the quiet seam when the
// backend provides it, and through the counting call otherwise.
func ListActualFilesQuiet(ctx context.Context, b Backend, id models.ObjectID) ([]string, error) {
	if quiet, ok := b.(QuietBackend); ok {
		return quiet.ListActualFilesQuiet(ctx, id)
	}
	return b.ListActualFiles(ctx, id)
}

// ReadActualFileQuiet reads one payload file through the quiet seam when the
// backend provides it, and through the counting call otherwise.
func ReadActualFileQuiet(ctx context.Context, b Backend, id models.ObjectID, filename string) (io.ReadCloser, error) {
	if quiet, ok := b.(QuietBackend); ok {
		return quiet.ReadActualFileQuiet(ctx, id, filename)
	}
	return b.ReadActualFile(ctx, id, filename)
}
