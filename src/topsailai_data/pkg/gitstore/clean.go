package gitstore

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// RequireClean refuses a transfer unless Git reports no staged, unstaged, or
// untracked changes in the named store-relative paths. An empty path list checks
// the complete repository, which is required for a dedicated server space.
func RequireClean(ctx context.Context, root string, paths ...string) error {
	if _, err := repositoryTopLevel(ctx, root); err != nil {
		return fmt.Errorf("destination Git repository is unavailable: %w", err)
	}
	args := []string{"status", "--porcelain", "--untracked-files=all"}
	if len(paths) > 0 {
		args = append(args, "--")
		args = append(args, paths...)
	}
	out, err := runGit(ctx, root, args...)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return fmt.Errorf("inspect destination Git status: %w", err)
		}
		return fmt.Errorf("inspect destination Git status: %w", err)
	}
	if status := strings.TrimSpace(string(out)); status != "" {
		return fmt.Errorf("destination Git scope is not clean; commit or restore these paths before transfer: %s", status)
	}
	return nil
}
