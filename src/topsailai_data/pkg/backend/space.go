// This file adds per-space backend resolution to the backend package. A space
// is an isolated object store rooted at its own directory under the server's
// base root. The SpaceFactory creates and caches one local backend per space so
// the HTTP server can route each request to the caller's own store.
package backend

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"

	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/gitstore"
	"github.com/topsailai/topsailai_data/pkg/manager"
)

// SpaceIDMaxLen is the maximum length of a space identifier.
const SpaceIDMaxLen = 128

// ValidateSpaceID reports whether id is a safe space identifier.
//
// A space id becomes one path component under the space container, so it must
// not be able to escape that directory. It is limited to lowercase letters,
// digits, dot, underscore, and hyphen, must be at most SpaceIDMaxLen characters,
// and must not be "." or contain "..". Path separators are excluded by the
// character set.
func ValidateSpaceID(id string) bool {
	if id == "" || len(id) > SpaceIDMaxLen {
		return false
	}
	if id == "." || id == ".." || strings.Contains(id, "..") {
		return false
	}
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '.' || r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

// spaceEntry pairs a cached space backend with the manager that owns it so the
// factory can close it during shutdown.
type spaceEntry struct {
	backend Backend
	mgr     *manager.Manager
}

// SpaceFactory creates and caches one local backend per space. Each space is an
// independent store rooted at {base.Root}/spaces/{spaceID}. Backends are created
// lazily on first use and reused afterwards.
//
// SpaceFactory satisfies the server's space resolver: Resolve returns the
// backend for a validated space id, and Close releases every cached manager.
type SpaceFactory struct {
	base  *config.Config
	mu    sync.Mutex
	cache map[string]*spaceEntry
}

// NewSpaceFactory creates a factory rooted at the given base configuration. The
// base configuration is copied per space; only Root is rewritten.
func NewSpaceFactory(base *config.Config) *SpaceFactory {
	return &SpaceFactory{base: base, cache: make(map[string]*spaceEntry)}
}

// Resolve returns the backend for the given space, creating and caching it on
// first use. It rejects an invalid space id and any id that would escape the
// space container.
func (f *SpaceFactory) Resolve(spaceID string) (Backend, error) {
	if !ValidateSpaceID(spaceID) {
		return nil, fmt.Errorf("invalid space id %q", spaceID)
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if entry, ok := f.cache[spaceID]; ok {
		return entry.backend, nil
	}

	container := filepath.Join(f.base.Root, "spaces")
	spaceRoot := filepath.Join(container, spaceID)
	if !pathUnder(spaceRoot, container) {
		return nil, fmt.Errorf("space id %q escapes the space container", spaceID)
	}

	spaceCfg := *f.base
	spaceCfg.Root = spaceRoot
	mgr, err := manager.New(&spaceCfg)
	if err != nil {
		return nil, fmt.Errorf("initialize space %q: %w", spaceID, err)
	}
	// Automatic Git audit commits are opt-in. When the switch is off a space
	// keeps no repository and no audit wrapper, so serving a request cannot
	// create a commit or a .gitignore inside the space.
	var spaceBackend Backend = NewLocalBackend(mgr)
	if spaceCfg.GitAuditAutoCommit {
		repository, gitErr := gitstore.EnsureWithAuthor(context.Background(), mgr.Root(), true, spaceCfg.GitAuditAuthorName)
		if gitErr != nil {
			_ = mgr.Close()
			return nil, fmt.Errorf("initialize space %q Git audit: %w", spaceID, gitErr)
		}
		spaceBackend = NewAuditedBackend(spaceBackend, repository)
	}

	entry := &spaceEntry{backend: spaceBackend, mgr: mgr}
	f.cache[spaceID] = entry
	return entry.backend, nil
}

// Close releases every cached space manager.
func (f *SpaceFactory) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()

	var firstErr error
	for id, entry := range f.cache {
		if err := entry.mgr.Close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("close space %q: %w", id, err)
		}
		delete(f.cache, id)
	}
	return firstErr
}

// pathUnder reports whether child is the parent directory or a descendant of it.
func pathUnder(child, parent string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
