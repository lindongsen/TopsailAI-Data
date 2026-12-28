package gitstore

import (
	"context"
	"fmt"
	"strings"
)

// CommitResult describes the outcome of an explicit commit. Created is false
// when the store already matches HEAD, so the caller can report "nothing to
// commit" instead of a new hash.
type CommitResult struct {
	Hash    string `json:"hash" yaml:"hash"`
	Created bool   `json:"created" yaml:"created"`
	Message string `json:"message" yaml:"message"`
}

// CommitOptions selects the paths and message of an explicit commit. Empty
// Paths preserves the whole-store behaviour.
type CommitOptions struct {
	Message string
	Paths   []string
}

// Commit records all pending store changes with an explicit message.
func (r *Repository) Commit(ctx context.Context, message string) (CommitResult, error) {
	return r.CommitSelected(ctx, CommitOptions{Message: message})
}

// CommitSelected records only the named store-relative paths. It reuses the
// audit snapshot machinery, including the staged-change refusal, deletion
// ceiling, private index, and compare-and-swap publication.
func (r *Repository) CommitSelected(ctx context.Context, opts CommitOptions) (CommitResult, error) {
	if r == nil {
		return CommitResult{}, fmt.Errorf("store Git repository is unavailable")
	}
	message := strings.TrimSpace(opts.Message)
	if message == "" {
		return CommitResult{}, fmt.Errorf("commit message is required")
	}
	hash, err := r.snapshot(ctx, message, opts.Paths)
	if err != nil {
		return CommitResult{}, err
	}
	if hash == "" {
		return CommitResult{Created: false, Message: message}, nil
	}
	return CommitResult{Hash: hash, Created: true, Message: message}, nil
}
