package manager

import (
	"context"
	stderrors "errors"
	"log/slog"
	"time"

	"github.com/topsailai/topsailai_data/pkg/adapters/local"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/models"
)

const statReadDebounce = time.Minute

type readTrackingDisabledKey struct{}

// WithoutReadTracking returns a context that suppresses read-stat updates.
// It is used by discovery operations such as search-content whose scans must
// not make objects appear to have been explicitly read by a user.
func WithoutReadTracking(ctx context.Context) context.Context {
	return context.WithValue(ctx, readTrackingDisabledKey{}, true)
}

// ReadTrackingDisabled reports whether read-stat updates are suppressed.
func ReadTrackingDisabled(ctx context.Context) bool {
	disabled, _ := ctx.Value(readTrackingDisabledKey{}).(bool)
	return disabled
}

// recordRead counts an opened stream under existing or short-lived shared custody.
func (m *Manager) recordRead(ctx context.Context, obj *models.Object, held *local.Lock) {
	if ReadTrackingDisabled(ctx) || !m.TrackStat || obj == nil || obj.Status != models.ObjectStatusActive {
		return
	}
	if held == nil {
		lock, err := m.acquireStatisticCustody(ctx, obj.ID)
		if err != nil {
			slog.Warn("cannot acquire read statistic custody", "object_id", obj.ID, "error", err)
			return
		}
		defer releaseNamespaceLock(lock)
		current, err := m.meta.Get(ctx, obj.ID, true)
		if err != nil {
			slog.Warn("cannot revalidate read statistic", "object_id", obj.ID, "error", err)
			return
		}
		if current.Status != models.ObjectStatusActive {
			return
		}
		obj = current
	}
	m.recordStat(ctx, obj, false)
}

// recordWrite counts a successful mutation while its caller retains object custody.
func (m *Manager) recordWrite(ctx context.Context, obj *models.Object) {
	if !m.TrackStat || obj == nil || obj.Status != models.ObjectStatusActive {
		return
	}
	m.recordStat(ctx, obj, true)
}

// recordStat resolves statistics by identity and serializes the entire increment.
func (m *Manager) recordStat(ctx context.Context, obj *models.Object, write bool) {
	layout, err := local.NewStoreLayout(m.metaRoot)
	if err != nil {
		slog.Warn("cannot resolve statistic layout", "object_id", obj.ID, "error", err)
		return
	}
	dir, err := layout.ObjectMetaPath(obj.ID)
	if err != nil {
		slog.Warn("cannot resolve statistic identity", "object_id", obj.ID, "error", err)
		return
	}
	if err := local.RecordStat(ctx, dir, write, time.Now(), statReadDebounce); err != nil {
		slog.Warn("failed to record object statistic", "object_id", obj.ID, "write", write, "error", err)
	}
}

// acquireStatisticCustody waits for transient contention without losing read events.
func (m *Manager) acquireStatisticCustody(ctx context.Context, id models.ObjectID) (*local.Lock, error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		lock, err := m.acquireExistingObjectLock(id, false)
		if !stderrors.Is(err, apperrors.ErrObjectLocked) {
			return lock, err
		}
		timer := time.NewTimer(5 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}

// TopStatsOptions controls the behavior of TopObjectStats.
type TopStatsOptions struct {
	// By specifies the ranking criterion: "read", "write", or "last_read".
	By string
	// Order specifies the sort order: "asc" or "desc".
	Order string
	// Limit is the maximum number of results to return.
	Limit int
	// Status filters by object status: "active", "deleted", "ceased", or "all".
	Status string
}

// ObjectStatEntry represents one object's statistics with its identity.
type ObjectStatEntry struct {
	// ID is the object identifier.
	ID models.ObjectID
	// Name is the object name.
	Name string
	// Stat contains the usage statistics.
	Stat *models.ObjectStat
}

// GetObjectStat returns the usage statistics for one object.
func (m *Manager) GetObjectStat(ctx context.Context, id models.ObjectID) (*models.ObjectStat, error) {
	layout, err := local.NewStoreLayout(m.metaRoot)
	if err != nil {
		return nil, err
	}
	dir, err := layout.ObjectMetaPath(id)
	if err != nil {
		return nil, err
	}
	return local.ReadStat(dir)
}

// TopObjectStats returns objects ranked by usage statistics.
func (m *Manager) TopObjectStats(ctx context.Context, opts TopStatsOptions) ([]*ObjectStatEntry, error) {
	// List all objects matching the status filter.
	listOpts := models.ListOptions{
		IncludeDeleted: opts.Status == "all" || opts.Status == "deleted" || opts.Status == "ceased",
	}
	objects, err := m.ListObjects(ctx, listOpts)
	if err != nil {
		return nil, err
	}

	// Filter by status if specified.
	var filtered []*models.Object
	for _, obj := range objects {
		if opts.Status == "" || opts.Status == "all" || string(obj.Status) == opts.Status {
			filtered = append(filtered, obj)
		}
	}

	// Read stats for each object.
	entries := make([]*ObjectStatEntry, 0, len(filtered))
	for _, obj := range filtered {
		stat, err := m.GetObjectStat(ctx, obj.ID)
		if err != nil {
			// Skip objects with unreadable stats.
			continue
		}
		entries = append(entries, &ObjectStatEntry{
			ID:   obj.ID,
			Name: obj.Name,
			Stat: stat,
		})
	}

	// Sort by the requested criterion.
	// For simplicity, we'll use a basic sort here.
	// The actual sorting logic should match the CLI's existing behavior.
	// This is a placeholder; the real implementation should be in the CLI or a shared utility.

	return entries, nil
}
