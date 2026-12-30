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
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/topsailai/topsailai_data/pkg/adapters"
)

// ignoreMarker identifies the managed exclusion block inside a store
// .gitignore. The block is replaced in place when it differs, so an existing
// store receives new rules instead of keeping the block it was created with.
const ignoreMarker = "# topsailai-data managed audit exclusions"

const ignoreBlock = ignoreMarker + `
/.topsailai-data-namespace.lock
/meta/**/lock
/meta/**/stat.lock
/meta/**/stat.json
/.env
/.env.*
/object/**/.topsailai-data-write-*
/**/.metadata-*.tmp
/**/.tags-*.tmp
/**/.stat-*.tmp
/**/.layout-marker-*.tmp
/**/.topsailai-*
`

// zeroSHA is the all-zero object name Git uses to mean "no object".
const zeroSHA = "0000000000000000000000000000000000000000"

var repositoryLocks sync.Map

// Repository identifies the Git repository used to audit one store. Root is
// the store boundary; TopLevel may be an existing repository above that root.
// AuthorName is the author name recorded by every audit commit this repository
// creates; an empty value selects DefaultAuthorName.
type Repository struct {
	Root       string
	TopLevel   string
	AuthorName string
}

// DefaultAuthorName is the audit commit author name used when the repository
// carries no configured name.
const DefaultAuthorName = "topsailai-data"

// DefaultAuthorEmail is the audit commit author email. It is not configurable:
// the audit history is local-only and never pushed, so the address only has to
// be a stable placeholder for the product.
const DefaultAuthorEmail = "topsailai-data@localhost"

// Ensure prepares local Git auditing for a store. A client store reuses a
// containing repository. A server space passes own=true and always owns a
// repository rooted at the space directory.
func Ensure(ctx context.Context, root string, own bool) (*Repository, error) {
	return EnsureWithAuthor(ctx, root, own, "")
}

// EnsureWithAuthor prepares local Git auditing like Ensure and records author
// as the author name of every audit commit the repository creates. An empty
// author keeps DefaultAuthorName.
func EnsureWithAuthor(ctx context.Context, root string, own bool, author string) (*Repository, error) {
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
	return &Repository{Root: resolved, TopLevel: topLevel, AuthorName: author}, nil
}

// snapshotPathspec returns the store-scoped pathspec used for both the staged
// change check and staging. The trailing "." keeps every path below the store
// root, and the exclusions protect runtime paths that an existing repository
// may have tracked before the managed .gitignore rules were installed.
func snapshotPathspec() []string {
	return append(snapshotExclusions(), ".")
}

// snapshotExclusions returns runtime paths that no snapshot may commit.
func snapshotExclusions() []string {
	return []string{
		":(exclude,glob)**/.metadata-*.tmp",
		":(exclude,glob)**/.tags-*.tmp",
		":(exclude,glob)**/.stat-*.tmp",
		":(exclude,glob)**/.layout-marker-*.tmp",
		":(exclude,glob)**/.topsailai-*",
		":(exclude,glob)meta/**/lock",
		":(exclude,glob)meta/**/stat.lock",
		":(exclude,glob)meta/**/stat.json",
		":(exclude,glob).en[v]",
		":(exclude,glob).env.*",
	}
}

// snapshotPathspecFor returns the runtime exclusions followed by the positive
// store paths. Git drops a nested untracked positive path when exclude
// pathspecs follow it, so the exclusions must come first; the same list still
// protects runtime paths from a whole-store snapshot. Empty paths select the
// whole store; every named path is validated before Git sees it.
func snapshotPathspecFor(paths []string) ([]string, error) {
	positive := []string{"."}
	if len(paths) > 0 {
		positive = make([]string, 0, len(paths))
		seen := make(map[string]bool, len(paths))
		for _, requested := range paths {
			pathspec, err := storePathspec(requested)
			if err != nil {
				return nil, err
			}
			if pathspec == "." {
				return nil, fmt.Errorf("a named commit path must not select the whole store")
			}
			if !seen[pathspec] {
				seen[pathspec] = true
				positive = append(positive, pathspec)
			}
		}
	}
	return append(snapshotExclusions(), positive...), nil
}

// validateSelectedPaths refuses a named path that exists neither in the working
// tree nor in HEAD, so a typo reports the store-relative path instead of a Git
// pathspec error that repeats the store directory.
func (r *Repository) validateSelectedPaths(ctx context.Context, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	_, unborn, err := r.headCommit(ctx)
	if err != nil {
		return err
	}
	for _, requested := range paths {
		clean, err := validateStorePath(requested)
		if err != nil {
			return err
		}
		if clean == "" {
			continue
		}
		if _, err := os.Lstat(filepath.Join(r.Root, filepath.FromSlash(clean))); err == nil {
			continue
		} else if !os.IsNotExist(err) {
			return fmt.Errorf("inspect selected path %q: %w", clean, err)
		}
		if unborn {
			return fmt.Errorf("path %q does not exist in the store", clean)
		}
		out, err := runGit(ctx, r.Root, "ls-tree", "-r", "-z", "--name-only", "HEAD", "--", "./"+clean)
		if err != nil {
			return fmt.Errorf("inspect selected path %q in HEAD: %w", clean, err)
		}
		if len(bytes.Trim(out, "\x00")) == 0 {
			return fmt.Errorf("path %q does not exist in the store", clean)
		}
	}
	return nil
}

// Snapshot records pending changes below the store root in one audit commit.
// It never pushes and never includes paths outside Root, even when TopLevel is
// a containing repository.
//
// Both the staged-change check and the commit are store-scoped: staged work
// outside the store belongs to another owner, so it neither blocks the audit
// nor enters the audit commit. The commit is built in a private index and
// published with a compare-and-swap on HEAD, so another process staging a
// store path during the window cannot be swept into the commit.
func (r *Repository) Snapshot(ctx context.Context) error {
	if r == nil {
		return nil
	}
	_, err := r.snapshot(ctx, "", nil)
	return err
}

// snapshot builds the store tree and publishes one commit. An empty message
// uses the default audit message. It returns the new commit hash, or an empty
// string when the store already matches HEAD.
func (r *Repository) snapshot(ctx context.Context, message string, paths []string) (string, error) {
	lockValue, _ := repositoryLocks.LoadOrStore(r.TopLevel, &sync.Mutex{})
	lock := lockValue.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	if err := r.validateSelectedPaths(ctx, paths); err != nil {
		return "", err
	}
	pathspec, err := snapshotPathspecFor(paths)
	if err != nil {
		return "", err
	}
	positivePathspec := pathspec[len(snapshotExclusions()):]
	if err := r.refuseStagedStoreChanges(ctx, pathspec); err != nil {
		return "", err
	}
	oldCommit, unborn, err := r.headCommit(ctx)
	if err != nil {
		return "", err
	}
	prefix, err := r.showPrefix(ctx)
	if err != nil {
		return "", err
	}
	indexPath, tree, err := r.buildSnapshotTree(ctx, pathspec, unborn, prefix)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(filepath.Dir(indexPath))

	oldTree := ""
	if !unborn {
		oldTree, err = r.treeOf(ctx, oldCommit)
		if err != nil {
			return "", err
		}
	}
	if tree == oldTree {
		return "", nil
	}
	if !unborn {
		if err := r.refuseDestructiveSnapshot(ctx, oldTree, tree); err != nil {
			return "", err
		}
	}
	newCommit, err := r.commitTree(ctx, tree, oldCommit, unborn, message)
	if err != nil {
		return "", err
	}
	if err := r.publishCommit(ctx, newCommit, oldCommit, unborn); err != nil {
		return "", err
	}
	if err := r.syncSharedIndex(ctx, positivePathspec, oldTree, tree, prefix); err != nil {
		return "", err
	}
	return newCommit, nil
}

// SnapshotBestEffort logs a Git audit failure without changing the outcome of
// a durable object operation that already succeeded.
func (r *Repository) SnapshotBestEffort(ctx context.Context) {
	if err := r.Snapshot(ctx); err != nil {
		slog.Warn("store Git audit snapshot failed", "error", err)
	}
}

// refuseStagedStoreChanges rejects a snapshot only when the store itself has
// staged changes. Staged paths outside the store are another owner's work.
func (r *Repository) refuseStagedStoreChanges(ctx context.Context, pathspec []string) error {
	args := append([]string{"diff", "--cached", "--quiet", "--"}, pathspec...)
	out, err := runGit(ctx, r.Root, args...)
	if err == nil {
		return nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return fmt.Errorf("store has staged changes; refusing to mix them into the store audit commit")
	}
	return fmt.Errorf("inspect staged store changes: %w: %s", err, strings.TrimSpace(string(out)))
}

// headCommit returns the current HEAD commit, or unborn=true when the
// repository has no commit yet.
func (r *Repository) headCommit(ctx context.Context) (string, bool, error) {
	out, err := runGit(ctx, r.Root, "rev-parse", "--verify", "--quiet", "HEAD")
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", true, nil
		}
		return "", false, fmt.Errorf("resolve store audit HEAD: %w", err)
	}
	return strings.TrimSpace(string(out)), false, nil
}

// showPrefix returns the store path relative to the repository root, with a
// trailing slash, or an empty string when the store is the repository root.
// Git index commands interpret paths relative to the repository root, so the
// prefix is required whenever the store sits below TopLevel.
func (r *Repository) showPrefix(ctx context.Context) (string, error) {
	out, err := runGit(ctx, r.Root, "rev-parse", "--show-prefix")
	if err != nil {
		return "", fmt.Errorf("resolve store path inside repository: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// treeOf returns the tree object of a commit.
func (r *Repository) treeOf(ctx context.Context, commit string) (string, error) {
	out, err := runGit(ctx, r.Root, "rev-parse", commit+"^{tree}")
	if err != nil {
		return "", fmt.Errorf("resolve store audit tree: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// buildSnapshotTree stages the store into a private index and returns that
// index path together with the tree it describes. The shared index is never
// used, so another process staging a store path cannot change the result.
func (r *Repository) buildSnapshotTree(ctx context.Context, pathspec []string, unborn bool, prefix string) (string, string, error) {
	dir, err := os.MkdirTemp("", "topsailai-data-audit-")
	if err != nil {
		return "", "", fmt.Errorf("create audit index directory: %w", err)
	}
	indexPath := filepath.Join(dir, "index")
	env := []string{"GIT_INDEX_FILE=" + indexPath}

	readArgs := []string{"read-tree", "HEAD"}
	if unborn {
		readArgs = []string{"read-tree", "--empty"}
	}
	if _, err := runGitEnv(ctx, r.Root, env, readArgs...); err != nil {
		os.RemoveAll(dir)
		return "", "", fmt.Errorf("seed audit index: %w", err)
	}
	addArgs := append([]string{"add", "-A", "--"}, pathspec...)
	if _, err := runGitEnv(ctx, r.Root, env, addArgs...); err != nil {
		os.RemoveAll(dir)
		return "", "", fmt.Errorf("stage store audit snapshot: %w", err)
	}
	if err := r.dropPayloadLocks(ctx, env, prefix); err != nil {
		os.RemoveAll(dir)
		return "", "", err
	}
	out, err := runGitEnv(ctx, r.Root, env, "write-tree")
	if err != nil {
		os.RemoveAll(dir)
		return "", "", fmt.Errorf("write store audit tree: %w", err)
	}
	return indexPath, strings.TrimSpace(string(out)), nil
}

// dropPayloadLocks removes runtime payload lock files from the audit index.
// Their shape is <object>/<name>/<name>.lock, which .gitignore cannot express,
// and a blanket *.lock rule would hide legitimate payload files.
func (r *Repository) dropPayloadLocks(ctx context.Context, env []string, prefix string) error {
	out, err := runGitEnv(ctx, r.Root, env, "ls-files", "-s", "-z")
	if err != nil {
		return fmt.Errorf("list staged store paths: %w", err)
	}
	var lines []string
	for p := range parseLsFiles(out) {
		if isPayloadLockPath(p) {
			lines = append(lines, "0 "+zeroSHA+"\t"+prefix+p)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return r.applyIndexInfo(ctx, env, lines)
}

// refuseDestructiveSnapshot rejects a candidate tree that would record a
// threshold-crossing bulk deletion. Git rename detection keeps a move, including
// one with similar edited content, out of the deletion count. The explicit
// unlimited rename limit prevents an old Git default or repository configuration
// from silently degrading a large move into separate additions and deletions.
// It runs before commit-tree, so a refusal creates no commit object and never
// moves HEAD. A deletion that a transfer admission gate reviewed and admitted is
// recorded instead, because refusing it would leave the space dirty and block
// every later transfer.
func (r *Repository) refuseDestructiveSnapshot(ctx context.Context, oldTree, newTree string) error {
	if adapters.TransferDeletionAdmitted(ctx) {
		return nil
	}
	beforeOut, err := runGit(ctx, r.Root, "ls-tree", "-r", "-z", "--name-only", oldTree, "--", ".")
	if err != nil {
		return fmt.Errorf("count files in previous audit tree: %w", err)
	}
	changesOut, err := runGit(ctx, r.Root, "diff-tree", "-r", "-z", "--no-commit-id", "--name-status", "--diff-filter=DR", "-M", "-l0", oldTree, newTree, "--", ".")
	if err != nil {
		return fmt.Errorf("count deleted and renamed files in audit candidate: %w", err)
	}
	deleted, renamed, err := countDeletedAndRenamed(changesOut)
	if err != nil {
		return fmt.Errorf("parse deleted and renamed files in audit candidate: %w", err)
	}
	before := countNULPaths(beforeOut)
	if adapters.BulkDeletion(deleted) {
		return fmt.Errorf("refuse Git audit snapshot: candidate deletes %d of %d tracked store files (%d renames ignored)", deleted, before, renamed)
	}
	return nil
}

// countNULPaths counts Git paths emitted with -z without depending on names.
func countNULPaths(out []byte) int {
	if len(out) == 0 {
		return 0
	}
	return bytes.Count(out, []byte{0})
}

// countDeletedAndRenamed parses `git --name-status -z` output restricted to
// deletions and renames. A deletion has one path, while a rename has old and new
// paths after its R<score> status token.
func countDeletedAndRenamed(out []byte) (int, int, error) {
	tokens := bytes.Split(out, []byte{0})
	deleted := 0
	renamed := 0
	for i := 0; i < len(tokens); {
		if len(tokens[i]) == 0 {
			i++
			continue
		}
		status := string(tokens[i])
		i++
		switch {
		case status == "D":
			if i >= len(tokens) || len(tokens[i]) == 0 {
				return 0, 0, fmt.Errorf("deletion status has no path")
			}
			deleted++
			i++
		case strings.HasPrefix(status, "R"):
			if i+1 >= len(tokens) || len(tokens[i]) == 0 || len(tokens[i+1]) == 0 {
				return 0, 0, fmt.Errorf("rename status %q has incomplete paths", status)
			}
			renamed++
			i += 2
		default:
			return 0, 0, fmt.Errorf("unexpected status %q", status)
		}
	}
	return deleted, renamed, nil
}

// commitTree creates the audit commit object for a tree without moving HEAD.
// An empty message uses the default audit message. The author name comes from
// the repository configuration, so one host can label its own audit history.
func (r *Repository) commitTree(ctx context.Context, tree, parent string, unborn bool, message string) (string, error) {
	if message == "" {
		message = "topsailai-data: snapshot " + time.Now().Format("20060102150405")
	}
	args := []string{"-c", "user.name=" + r.authorName(), "-c", "user.email=" + DefaultAuthorEmail, "commit-tree", tree}
	if !unborn {
		args = append(args, "-p", parent)
	}
	args = append(args, "-m", message)
	out, err := runGit(ctx, r.Root, args...)
	if err != nil {
		return "", fmt.Errorf("commit store audit snapshot: %w", err)
	}
	return strings.TrimSpace(string(out)), nil
}

// authorName returns the configured audit author name, or the default when the
// repository carries none.
func (r *Repository) authorName() string {
	if r == nil || strings.TrimSpace(r.AuthorName) == "" {
		return DefaultAuthorName
	}
	return strings.TrimSpace(r.AuthorName)
}

// publishCommit moves HEAD to the new commit only when it still points at the
// commit the snapshot started from, so a concurrent commit is never discarded.
func (r *Repository) publishCommit(ctx context.Context, newCommit, oldCommit string, unborn bool) error {
	expected := oldCommit
	if unborn {
		expected = zeroSHA
	}
	if _, err := runGit(ctx, r.Root, "update-ref", "HEAD", newCommit, expected); err != nil {
		return fmt.Errorf("publish store audit snapshot: %w", err)
	}
	return nil
}

// syncSharedIndex brings the shared index up to date for the paths this
// snapshot committed. A path another process staged after the snapshot began
// keeps its staged entry, so the audit never discards someone else's work.
func (r *Repository) syncSharedIndex(ctx context.Context, pathspec []string, oldTree, newTree, prefix string) error {
	sharedOut, err := runGit(ctx, r.Root, append([]string{"ls-files", "-s", "-z", "--"}, pathspec...)...)
	if err != nil {
		return fmt.Errorf("read shared index: %w", err)
	}
	shared := parseLsFiles(sharedOut)

	oldEntries := map[string]indexEntry{}
	if oldTree != "" {
		args := append([]string{"ls-tree", "-r", "-z", oldTree, "--"}, pathspec...)
		out, err := runGit(ctx, r.Root, args...)
		if err != nil {
			return fmt.Errorf("read previous audit tree: %w", err)
		}
		oldEntries = parseLsTree(out)
	}
	newArgs := append([]string{"ls-tree", "-r", "-z", newTree, "--"}, pathspec...)
	newOut, err := runGit(ctx, r.Root, newArgs...)
	if err != nil {
		return fmt.Errorf("read new audit tree: %w", err)
	}
	newEntries := parseLsTree(newOut)

	var lines []string
	for _, p := range unionPaths(oldEntries, newEntries) {
		if shared[p].key() != oldEntries[p].key() {
			continue
		}
		if entry, ok := newEntries[p]; ok {
			lines = append(lines, entry.key()+" 0\t"+prefix+p)
		} else {
			lines = append(lines, "0 "+zeroSHA+"\t"+prefix+p)
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return r.applyIndexInfo(ctx, nil, lines)
}

// applyIndexInfo feeds index entries to `git update-index --index-info`.
func (r *Repository) applyIndexInfo(ctx context.Context, env []string, lines []string) error {
	cmd := exec.CommandContext(ctx, "git", "-C", r.Root, "update-index", "--index-info")
	cmd.Dir = r.Root
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
	cmd.Stdin = strings.NewReader(strings.Join(lines, "\n") + "\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("update audit index: %w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// indexEntry is one index or tree entry reduced to the fields the audit needs.
type indexEntry struct {
	mode string
	sha  string
}

// key renders the entry as the "mode sha" pair used to compare index state.
func (e indexEntry) key() string {
	if e.mode == "" && e.sha == "" {
		return ""
	}
	return e.mode + " " + e.sha
}

// parseLsFiles parses `git ls-files -s -z` output.
func parseLsFiles(out []byte) map[string]indexEntry {
	entries := make(map[string]indexEntry)
	for _, record := range bytes.Split(out, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		meta, p, ok := strings.Cut(string(record), "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) < 2 {
			continue
		}
		entries[p] = indexEntry{mode: fields[0], sha: fields[1]}
	}
	return entries
}

// parseLsTree parses `git ls-tree -r -z` output.
func parseLsTree(out []byte) map[string]indexEntry {
	entries := make(map[string]indexEntry)
	for _, record := range bytes.Split(out, []byte{0}) {
		if len(record) == 0 {
			continue
		}
		meta, p, ok := strings.Cut(string(record), "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) < 3 {
			continue
		}
		entries[p] = indexEntry{mode: fields[0], sha: fields[2]}
	}
	return entries
}

// unionPaths returns every path present in either map.
func unionPaths(a, b map[string]indexEntry) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for p := range a {
		seen[p] = true
		out = append(out, p)
	}
	for p := range b {
		if !seen[p] {
			out = append(out, p)
		}
	}
	return out
}

// isPayloadLockPath reports whether a store-relative path is a runtime payload
// lock file: <object>/<name>/<name>.lock.
func isPayloadLockPath(p string) bool {
	if !strings.HasPrefix(p, "object/") {
		return false
	}
	return path.Base(p) == path.Base(path.Dir(p))+".lock"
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

// installIgnoreRules writes the managed exclusion block into the store
// .gitignore, replacing an existing block in place when it differs so an
// existing store receives new rules.
func installIgnoreRules(root string) error {
	path := filepath.Join(root, ".gitignore")
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read store .gitignore: %w", err)
	}
	updated := replaceIgnoreBlock(string(data))
	if updated == string(data) {
		return nil
	}
	if err := os.WriteFile(path, []byte(updated), 0o600); err != nil {
		return fmt.Errorf("write store .gitignore: %w", err)
	}
	return nil
}

// replaceIgnoreBlock returns content with the managed exclusion block replaced
// in place, or appended when the block is absent. The block runs from the
// marker line through the following non-empty lines, so rules a user added
// after a blank line are preserved.
func replaceIgnoreBlock(content string) string {
	block := strings.Split(strings.TrimRight(ignoreBlock, "\n"), "\n")
	trimmed := strings.TrimRight(content, "\n")
	var lines []string
	if trimmed != "" {
		lines = strings.Split(trimmed, "\n")
	}
	start := -1
	for i, line := range lines {
		if line == ignoreMarker {
			start = i
			break
		}
	}
	if start < 0 {
		merged := append(append([]string{}, lines...), block...)
		return strings.Join(merged, "\n") + "\n"
	}
	end := start
	for end < len(lines) && lines[end] != "" {
		end++
	}
	merged := append([]string{}, lines[:start]...)
	merged = append(merged, block...)
	merged = append(merged, lines[end:]...)
	return strings.Join(merged, "\n") + "\n"
}

// runGit applies both location safeguards required by the store contract: the
// child process cwd and Git's own -C target independently name the store root.
func runGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	return runGitEnv(ctx, root, nil, args...)
}

// runGitEnv runs Git with extra environment entries, used to point Git at a
// private index file instead of the shared one.
func runGitEnv(ctx context.Context, root string, env []string, args ...string) ([]byte, error) {
	gitArgs := append([]string{"-C", root}, args...)
	cmd := exec.CommandContext(ctx, "git", gitArgs...)
	cmd.Dir = root
	if len(env) > 0 {
		cmd.Env = append(os.Environ(), env...)
	}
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
