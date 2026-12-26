package manager

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/topsailai/topsailai_data/pkg/adapters"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// TransferObjectOptions describes one whole-object transfer onto an existing
// active object.
type TransferObjectOptions struct {
	// ExpectedUpdatedAt is the destination version the caller observed. When
	// non-nil, a stored UpdatedAt that differs refuses the transfer with
	// ErrVersionConflict, so a decision taken against an older version can
	// never replace a newer one.
	ExpectedUpdatedAt *time.Time
	// Description is the description to publish.
	Description string
	// Tags is the whole desired tag set; it replaces the stored set.
	Tags []string
	// Data is the payload tar archive stream.
	Data io.Reader
	// UpdatedAt is the timestamp to publish. When nil the current time is used.
	UpdatedAt *time.Time
	// AllowDestructive confirms that the caller reviewed and accepted a whole-
	// payload replacement that crosses the destructive-shrink threshold.
	AllowDestructive bool
}

// TransferObject publishes one complete version of an object: the payload
// archive, the description, and the whole tag set, under one exclusive object
// custody and one version precondition.
//
// The three writes are not one transaction: a crash between them still leaves
// the new payload beside the previous description. What the single custody and
// the precondition guarantee is that no cooperating writer can interleave, so
// two concurrent transfers can never publish one writer's payload with another
// writer's description or tags, and a transfer decided against a stale version
// is refused instead of overwriting the newer one.
func (m *Manager) TransferObject(ctx context.Context, id models.ObjectID, opts TransferObjectOptions) (*models.Object, error) {
	if opts.Data == nil {
		return nil, fmt.Errorf("%w: transfer requires a payload archive", apperrors.ErrInvalidArgument)
	}
	tags, err := normalizeTags(opts.Tags)
	if err != nil {
		return nil, err
	}
	obj, lock, err := m.lockActiveObject(ctx, id)
	if err != nil {
		return nil, err
	}
	defer releaseNamespaceLock(lock)

	if opts.ExpectedUpdatedAt != nil && !obj.UpdatedAt.Equal(*opts.ExpectedUpdatedAt) {
		return nil, fmt.Errorf("%w: object %s is at %s, expected %s", apperrors.ErrVersionConflict,
			id, obj.UpdatedAt.Format(time.RFC3339Nano), opts.ExpectedUpdatedAt.Format(time.RFC3339Nano))
	}

	writeCtx := ctx
	if opts.AllowDestructive {
		writeCtx = adapters.WithDestructiveArchiveAllowed(ctx)
	}
	if _, err := m.actual.WriteArchive(writeCtx, obj.DataRef, opts.Data); err != nil {
		return nil, fmt.Errorf("write archive: %w", err)
	}
	obj.Description = opts.Description
	if opts.UpdatedAt != nil {
		obj.UpdatedAt = *opts.UpdatedAt
	} else {
		obj.UpdatedAt = time.Now()
	}
	if err := m.meta.Update(ctx, obj); err != nil {
		return nil, fmt.Errorf("update metadata: %w", err)
	}
	if err := m.meta.SetTags(ctx, id, tags); err != nil {
		return nil, fmt.Errorf("replace tags: %w", err)
	}
	obj.Tags = tags
	m.recordWrite(ctx, obj)
	return obj, nil
}
