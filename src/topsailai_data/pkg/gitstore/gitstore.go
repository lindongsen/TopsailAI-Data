// Package gitstore maintains local-only Git audit snapshots for filesystem stores.
package gitstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const ignoreBlock = `# topsailai-data managed audit exclusions
/.topsailai-data-namespace.lock
/meta/**/lock
/meta/**/stat.lock
/meta/**/stat.json
/.env
/.env.*
/object/**/.topsailai-data-write-*
`

var repositoryLocks sync.Map

// Repository identifies the Git repository used to audit one store. Root is
// the store boundary; TopLevel may be an existing repository above that root.
type Repository struct {
	Root     string
	TopLevel string
}

// Ensure prepares local Git auditing for a store. A client store reuses a
// containing repository. A server space passes own=true and always owns a
// repository rooted at the space directory.
func Ensure(ctx context.Context, root string, own bool) (*Repository, error) {
	resolved, err := resolveRoot(root)
	if err != nil {
		return nil, err
	}
	if own {
		if _, err := os.Lstat(filepath.Join(resolved, ".git")); os.IsNotExist(err) {
			if _, err := runGit(ctx, resolved, "init", "--quiet"); err != nil {
				return nil, fmt.Errorf("initialize store Git repository: %w", err)
			}
		} else if err != nil {
			return nil, fmt.Errorf("inspect store Git repository: %w", err)
		}
	}

	topLevel, err := repositoryTopLevel(ctx, resolved)
	if err != nil {
		if own {
			return nil, err
		}
		if _, initErr := runGit(ctx, resolved, "init", "--quiet"); initErr != nil {
			return nil, fmt.Errorf("initialize store Git repository: %w", initErr)
		}
		topLevel, err = repositoryTopLevel(ctx, resolved)
		if err != nil {
			return nil, err
		}
	}
	if own && topLevel != resolved {
		return nil, fmt.Errorf("server space Git repository resolved to %q instead of its space root", topLevel)
	}
	if err := installIgnoreRules(resolved); err != nil {
		return nil, err
	}
	if err := RepairMetadataPermissions(resolved); err != nil {
		return nil, err
	}
	return &Repository{Root: resolved, TopLevel: topLevel}, nil
}

// Snapshot records pending changes below the store root. It never pushes and
// never includes paths outside Root, even when TopLevel is a containing repo.
// Explicit exclusions also protect paths that an existing repository tracked
// before the managed .gitignore rules were installed.
func (r *Repository) Snapshot(ctx context.Context) error {
	if r == nil {
		return nil
	}
	lockValue, _ := repositoryLocks.LoadOrStore(r.TopLevel, &sync.Mutex{})
	lock := lockValue.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	pathspec := []string{".", ":(exclude,glob).topsailai-data-namespace.loc[k]", ":(exclude,glob)meta/**/lock", ":(exclude,glob)meta/**/stat.lock", ":(exclude,glob)meta/**/stat.json", ":(exclude,glob).en[v]", ":(exclude,glob).env.*", ":(exclude,glob)object/**/.topsailai-data-write-*"}
	out, err := runGit(ctx, r.Root, "diff", "--cached", "--quiet")
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return fmt.Errorf("repository has staged changes; refusing to mix them into the store audit commit")
		}
		return fmt.Errorf("inspect staged repository changes: %w: %s", err, strings.TrimSpace(string(out)))
	}
	addArgs := append([]string{"add", "-A", "--"}, pathspec...)
	if _, err := runGit(ctx, r.Root, addArgs...); err != nil {
		return fmt.Errorf("stage store audit snapshot: %w", err)
	}
	cachedDiffArgs := append([]string{"diff", "--cached", "--quiet", "--"}, pathspec...)
	out, err = runGit(ctx, r.Root, cachedDiffArgs...)
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		return fmt.Errorf("inspect store audit snapshot: %w: %s", err, strings.TrimSpace(string(out)))
	}
	message := "topsailai-data: snapshot " + time.Now().Format("20060102150405")
	commitArgs := []string{"-c", "user.name=topsailai-data", "-c", "user.email=topsailai-data@localhost", "commit", "--quiet", "-m", message}
	if _, err := runGit(ctx, r.Root, commitArgs...); err != nil {
		return fmt.Errorf("commit store audit snapshot: %w", err)
	}
	return nil
}

// SnapshotBestEffort logs a Git audit failure without changing the outcome of
// a durable object operation that already succeeded.
func (r *Repository) SnapshotBestEffort(ctx context.Context) {
	if err := r.Snapshot(ctx); err != nil {
		slog.Warn("store Git audit snapshot failed", "error", err)
	}
}

// RepairMetadataPermissions restores owner-only access after a Git checkout,
// because Git stores regular files as 100644 and cannot preserve mode 0600.
func RepairMetadataPermissions(root string) error {
	metaRoot := filepath.Join(root, "meta")
	err := filepath.WalkDir(metaRoot, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		switch entry.Name() {
		case "metadata.json", "tags", "lock", "stat.lock", "stat.json":
			if entry.Type().IsRegular() {
				return os.Chmod(path, 0o600)
			}
		}
		return nil
	})
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("repair metadata permissions: %w", err)
	}
	return nil
}

func resolveRoot(root string) (string, error) {
	absolute, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve store root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", fmt.Errorf("resolve store root symlinks: %w", err)
	}
	return filepath.Clean(resolved), nil
}

func repositoryTopLevel(ctx context.Context, root string) (string, error) {
	out, err := runGit(ctx, root, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", err
	}
	topLevel := strings.TrimSpace(string(out))
	if topLevel == "" {
		return "", fmt.Errorf("Git returned an empty repository root")
	}
	return filepath.Clean(topLevel), nil
}

func installIgnoreRules(root string) error {
	path := filepath.Join(root, ".gitignore")
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read store .gitignore: %w", err)
	}
	if bytes.Contains(data, []byte("# topsailai-data managed audit exclusions")) {
		return nil
	}
	if len(data) > 0 && data[len(data)-1] != '\n' {
		data = append(data, '\n')
	}
	data = append(data, []byte(ignoreBlock)...)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return fmt.Errorf("write store .gitignore: %w", err)
	}
	return nil
}

// runGit applies both location safeguards required by the store contract: the
// child process cwd and Git's own -C target independently name the store root.
func runGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	gitArgs := append([]string{"-C", root}, args...)
	cmd := exec.CommandContext(ctx, "git", gitArgs...)
	cmd.Dir = root
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	if err != nil {
		message := strings.TrimSpace(stderr.String())
		if message != "" {
			return stdout.Bytes(), fmt.Errorf("git %s: %w", message, err)
		}
	}
	return stdout.Bytes(), err
}
