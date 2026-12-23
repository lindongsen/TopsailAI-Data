package manager

import (
	"context"
	"io"

	"github.com/topsailai/topsailai_data/pkg/models"
)

// ListActualFilesQuiet returns payload file names without recording a read
// statistic.
//
// It mirrors ListActualFiles exactly except for the statistic, so a read-only
// inspection command reports the store's content instead of changing how often
// the object looks used. Active-status and reference validation are unchanged.
func (m *Manager) ListActualFilesQuiet(ctx context.Context, id models.ObjectID) ([]string, error) {
	obj, lock, err := m.readActiveObject(ctx, id)
	if err != nil {
		return nil, err
	}
	if lock != nil {
		defer releaseNamespaceLock(lock)
	}
	return m.actual.ListFiles(ctx, obj.DataRef)
}

// ReadActualFileQuiet returns a stream for one payload file without recording a
// read statistic.
func (m *Manager) ReadActualFileQuiet(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error) {
	obj, lock, err := m.readActiveObject(ctx, id)
	if err != nil {
		return nil, err
	}
	reader, err := m.actual.ReadFile(ctx, obj.DataRef, filename)
	if err != nil {
		if lock != nil {
			releaseNamespaceLock(lock)
		}
		return nil, err
	}
	if lock != nil {
		return &lockedReadCloser{ReadCloser: reader, lock: lock}, nil
	}
	return reader, nil
}
