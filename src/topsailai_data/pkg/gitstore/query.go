package gitstore

import (
	"context"
	"fmt"
	"path"
	"strconv"
	"strings"
)

// logFormat is the record format used by Log and ShowCommit. Fields are
// separated by the ASCII unit separator so a subject or body that contains a
// tab or a newline stays intact, and records are separated by NUL.
const logFormat = "%H%x1f%h%x1f%an%x1f%ae%x1f%aI%x1f%P%x1f%s%x1f%b"

// CommitInfo describes one commit in the store history.
type CommitInfo struct {
	Hash      string   `json:"hash" yaml:"hash"`
	ShortHash string   `json:"short_hash" yaml:"short_hash"`
	Author    string   `json:"author" yaml:"author"`
	Email     string   `json:"email" yaml:"email"`
	Date      string   `json:"date" yaml:"date"`
	Parents   []string `json:"parents" yaml:"parents"`
	Subject   string   `json:"subject" yaml:"subject"`
	Body      string   `json:"body" yaml:"body"`
}

// StatusEntry is one working-tree change reported by Status.
type StatusEntry struct {
	Status   string `json:"status" yaml:"status"`
	Path     string `json:"path" yaml:"path"`
	OrigPath string `json:"orig_path,omitempty" yaml:"orig_path,omitempty"`
}

// DiffEntry is one changed file between two revisions or between a revision
// and the working tree.
type DiffEntry struct {
	Status    string `json:"status" yaml:"status"`
	Path      string `json:"path" yaml:"path"`
	OrigPath  string `json:"orig_path,omitempty" yaml:"orig_path,omitempty"`
	Additions int    `json:"additions" yaml:"additions"`
	Deletions int    `json:"deletions" yaml:"deletions"`
}

// CommitDetail is one commit together with the files it changed.
type CommitDetail struct {
	Commit CommitInfo  `json:"commit" yaml:"commit"`
	Files  []DiffEntry `json:"files" yaml:"files"`
}

// TreeEntry is one file recorded in a commit's store subtree.
type TreeEntry struct {
	Path string `json:"path" yaml:"path"`
	Mode string `json:"mode" yaml:"mode"`
	Type string `json:"type" yaml:"type"`
	Hash string `json:"hash" yaml:"hash"`
	Size int64  `json:"size" yaml:"size"`
}

// LogOptions selects the commits Log returns.
type LogOptions struct {
	// Limit is the maximum number of commits; zero means no limit.
	Limit int
	// Path limits the history to one store-relative path.
	Path string
}

// DiffOptions selects the revisions Diff compares. An empty From and To
// compares the working tree with HEAD; an empty To compares From with the
// working tree.
type DiffOptions struct {
	From string
	To   string
	Path string
}

// Open resolves the Git repository that already contains a store without
// creating one, installing rules, or repairing permissions. It refuses when no
// repository exists, so a query or an explicit commit never initializes a
// repository on its own. The author name labels an explicit commit made
// through this handle; an empty name keeps the default.
func Open(ctx context.Context, root string) (*Repository, error) {
	return OpenWithAuthor(ctx, root, "")
}

// OpenWithAuthor behaves like Open and records author as the author name of an
// explicit commit made through the returned repository.
func OpenWithAuthor(ctx context.Context, root, author string) (*Repository, error) {
	resolved, err := resolveRoot(root)
	if err != nil {
		return nil, err
	}
	topLevel, err := repositoryTopLevel(ctx, resolved)
	if err != nil {
		return nil, fmt.Errorf("store has no Git repository; enable TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT or run the store inside a Git repository")
	}
	return &Repository{Root: resolved, TopLevel: topLevel, AuthorName: author}, nil
}

// ResolveCommit returns the full commit hash a revision names.
func (r *Repository) ResolveCommit(ctx context.Context, rev string) (string, error) {
	if err := validateRevision(rev); err != nil {
		return "", err
	}
	if rev == "" {
		return "", fmt.Errorf("revision is required")
	}
	out, err := runGit(ctx, r.Root, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("resolve revision %q: %w", rev, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Log returns the store-scoped commit history, newest first.
func (r *Repository) Log(ctx context.Context, opts LogOptions) ([]CommitInfo, error) {
	if opts.Limit < 0 {
		return nil, fmt.Errorf("invalid limit %d: must be zero or positive", opts.Limit)
	}
	_, unborn, err := r.headCommit(ctx)
	if err != nil {
		return nil, err
	}
	if unborn {
		return []CommitInfo{}, nil
	}
	pathspec, err := storePathspec(opts.Path)
	if err != nil {
		return nil, err
	}
	args := []string{"log", "-z", "--format=" + logFormat}
	if opts.Limit > 0 {
		args = append(args, "-n", strconv.Itoa(opts.Limit))
	}
	args = append(args, "--", pathspec)
	out, err := runGit(ctx, r.Root, args...)
	if err != nil {
		return nil, fmt.Errorf("read store commit history: %w", err)
	}
	return parseCommitRecords(out), nil
}

// Status returns the store-scoped working-tree status.
func (r *Repository) Status(ctx context.Context) ([]StatusEntry, error) {
	prefix, err := r.showPrefix(ctx)
	if err != nil {
		return nil, err
	}
	out, err := runGit(ctx, r.Root, "status", "--porcelain", "-z", "--untracked-files=all", "--", ".")
	if err != nil {
		return nil, fmt.Errorf("read store working-tree status: %w", err)
	}
	records := splitNUL(out)
	entries := make([]StatusEntry, 0, len(records))
	for i := 0; i < len(records); i++ {
		record := records[i]
		if len(record) < 4 {
			continue
		}
		code := record[:2]
		entry := StatusEntry{Status: code, Path: stripPrefix(record[3:], prefix)}
		if isRenameOrCopy(code) && i+1 < len(records) {
			i++
			entry.OrigPath = stripPrefix(records[i], prefix)
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// Diff returns the store-scoped changes between two revisions, or between a
// revision and the working tree.
func (r *Repository) Diff(ctx context.Context, opts DiffOptions) ([]DiffEntry, error) {
	if err := validateRevision(opts.From); err != nil {
		return nil, err
	}
	if err := validateRevision(opts.To); err != nil {
		return nil, err
	}
	pathspec, err := storePathspec(opts.Path)
	if err != nil {
		return nil, err
	}
	revs := make([]string, 0, 2)
	if opts.From == "" && opts.To == "" {
		_, unborn, err := r.headCommit(ctx)
		if err != nil {
			return nil, err
		}
		if unborn {
			return []DiffEntry{}, nil
		}
		revs = append(revs, "HEAD")
	} else {
		revs = append(revs, opts.From)
		if opts.To != "" {
			revs = append(revs, opts.To)
		}
	}
	return r.diffEntries(ctx, revs, pathspec)
}

// ShowCommit returns one commit together with the files it changed. A root
// commit is compared against the empty tree and a merge commit against its
// first parent, so both report the files the commit introduced.
func (r *Repository) ShowCommit(ctx context.Context, rev string) (CommitDetail, error) {
	hash, err := r.ResolveCommit(ctx, rev)
	if err != nil {
		return CommitDetail{}, err
	}
	out, err := runGit(ctx, r.Root, "show", "-s", "--format="+logFormat, hash)
	if err != nil {
		return CommitDetail{}, fmt.Errorf("read commit %s: %w", hash, err)
	}
	commits := parseCommitRecords(out)
	if len(commits) != 1 {
		return CommitDetail{}, fmt.Errorf("read commit %s: expected one record, got %d", hash, len(commits))
	}
	files, err := r.commitDiffEntries(ctx, hash)
	if err != nil {
		return CommitDetail{}, err
	}
	return CommitDetail{Commit: commits[0], Files: files}, nil
}

// commitDiffEntries lists the files one commit changed, using diff-tree so a
// root commit and a merge commit both work.
func (r *Repository) commitDiffEntries(ctx context.Context, hash string) ([]DiffEntry, error) {
	statusOut, err := runGit(ctx, r.Root, "diff-tree", "-r", "--relative", "-z", "--no-commit-id", "-m", "--first-parent", "--root", "-M", "--name-status", hash, "--", ".")
	if err != nil {
		return nil, fmt.Errorf("read commit %s files: %w", hash, err)
	}
	numstatOut, err := runGit(ctx, r.Root, "diff-tree", "-r", "--relative", "-z", "--no-commit-id", "-m", "--first-parent", "--root", "-M", "--numstat", hash, "--", ".")
	if err != nil {
		return nil, fmt.Errorf("read commit %s file counts: %w", hash, err)
	}
	counts := parseNumstat(numstatOut)
	entries := parseNameStatus(statusOut)
	for i := range entries {
		if count, ok := counts[entries[i].Path]; ok {
			entries[i].Additions = count.additions
			entries[i].Deletions = count.deletions
		}
	}
	return entries, nil
}

// Tree lists the store files recorded in a commit, optionally limited to one
// store-relative path.
func (r *Repository) Tree(ctx context.Context, rev, subPath string) ([]TreeEntry, error) {
	hash, err := r.ResolveCommit(ctx, rev)
	if err != nil {
		return nil, err
	}
	pathspec, err := storePathspec(subPath)
	if err != nil {
		return nil, err
	}
	out, err := runGit(ctx, r.Root, "ls-tree", "-r", "-l", "-z", hash, "--", pathspec)
	if err != nil {
		return nil, fmt.Errorf("list store tree at %s: %w", hash, err)
	}
	entries := make([]TreeEntry, 0)
	for _, record := range splitNUL(out) {
		meta, p, ok := strings.Cut(record, "\t")
		if !ok {
			continue
		}
		fields := strings.Fields(meta)
		if len(fields) < 4 {
			continue
		}
		entry := TreeEntry{Mode: fields[0], Type: fields[1], Hash: fields[2], Path: p}
		if fields[3] != "-" {
			if size, err := strconv.ParseInt(fields[3], 10, 64); err == nil {
				entry.Size = size
			}
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// ReadFileAtCommit returns the bytes of one store file as it was recorded in a
// commit. The path is relative to the store root.
func (r *Repository) ReadFileAtCommit(ctx context.Context, rev, filePath string) ([]byte, error) {
	hash, err := r.ResolveCommit(ctx, rev)
	if err != nil {
		return nil, err
	}
	clean, err := validateStorePath(filePath)
	if err != nil {
		return nil, err
	}
	if clean == "" {
		return nil, fmt.Errorf("a file path inside the store is required")
	}
	spec := hash + ":./" + clean
	typeOut, err := runGit(ctx, r.Root, "cat-file", "-t", spec)
	if err != nil {
		return nil, fmt.Errorf("read %q at %s: %w", clean, hash, err)
	}
	if kind := strings.TrimSpace(string(typeOut)); kind != "blob" {
		return nil, fmt.Errorf("read %q at %s: path is a %s, not a file", clean, hash, kind)
	}
	out, err := runGit(ctx, r.Root, "cat-file", "-p", spec)
	if err != nil {
		return nil, fmt.Errorf("read %q at %s: %w", clean, hash, err)
	}
	return out, nil
}

// diffEntries runs the name-status and numstat queries for one revision pair
// and merges them into one entry per changed file.
func (r *Repository) diffEntries(ctx context.Context, revs []string, pathspec string) ([]DiffEntry, error) {
	statusArgs := []string{"diff", "--relative", "-M", "--name-status", "-z"}
	statusArgs = append(statusArgs, revs...)
	statusArgs = append(statusArgs, "--", pathspec)
	statusOut, err := runGit(ctx, r.Root, statusArgs...)
	if err != nil {
		return nil, fmt.Errorf("read store diff: %w", err)
	}
	numstatArgs := []string{"diff", "--relative", "-M", "--numstat", "-z"}
	numstatArgs = append(numstatArgs, revs...)
	numstatArgs = append(numstatArgs, "--", pathspec)
	numstatOut, err := runGit(ctx, r.Root, numstatArgs...)
	if err != nil {
		return nil, fmt.Errorf("read store diff counts: %w", err)
	}
	counts := parseNumstat(numstatOut)
	entries := parseNameStatus(statusOut)
	for i := range entries {
		if count, ok := counts[entries[i].Path]; ok {
			entries[i].Additions = count.additions
			entries[i].Deletions = count.deletions
		}
	}
	return entries, nil
}

// diffCount holds the line counts of one changed file.
type diffCount struct {
	additions int
	deletions int
}

// parseNumstat parses `git diff --numstat -z` output. A rename record carries
// an empty path field followed by the old and new paths, so the count is keyed
// by the new path.
func parseNumstat(out []byte) map[string]diffCount {
	counts := make(map[string]diffCount)
	records := splitNUL(out)
	for i := 0; i < len(records); i++ {
		record := records[i]
		fields := strings.SplitN(record, "\t", 3)
		if len(fields) != 3 {
			continue
		}
		count := diffCount{additions: parseCount(fields[0]), deletions: parseCount(fields[1])}
		p := fields[2]
		if p == "" && i+2 < len(records) {
			// Rename: the next two records are the old and the new path.
			p = records[i+2]
			i += 2
		}
		if p != "" {
			counts[p] = count
		}
	}
	return counts
}

// parseCount reads one numstat count, treating a binary file's "-" as zero.
func parseCount(value string) int {
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0
	}
	return n
}

// parseNameStatus parses `git diff --name-status -z` output.
func parseNameStatus(out []byte) []DiffEntry {
	records := splitNUL(out)
	entries := make([]DiffEntry, 0, len(records))
	for i := 0; i < len(records); i++ {
		code := records[i]
		if code == "" || i+1 >= len(records) {
			continue
		}
		i++
		entry := DiffEntry{Status: code, Path: records[i]}
		if isRenameOrCopy(code) && i+1 < len(records) {
			entry.OrigPath = entry.Path
			i++
			entry.Path = records[i]
		}
		entries = append(entries, entry)
	}
	return entries
}

// parseCommitRecords parses NUL-separated records produced with logFormat.
func parseCommitRecords(out []byte) []CommitInfo {
	commits := make([]CommitInfo, 0)
	for _, record := range splitNUL(out) {
		if record == "" {
			continue
		}
		fields := strings.SplitN(record, "\x1f", 8)
		if len(fields) < 8 {
			continue
		}
		info := CommitInfo{
			Hash:      fields[0],
			ShortHash: fields[1],
			Author:    fields[2],
			Email:     fields[3],
			Date:      fields[4],
			Subject:   fields[6],
			Body:      strings.TrimRight(fields[7], "\n"),
		}
		if parents := strings.Fields(fields[5]); len(parents) > 0 {
			info.Parents = parents
		}
		commits = append(commits, info)
	}
	return commits
}

// splitNUL splits NUL-terminated Git output into records.
func splitNUL(out []byte) []string {
	if len(out) == 0 {
		return nil
	}
	parts := strings.Split(string(out), "\x00")
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}
	return parts
}

// isRenameOrCopy reports whether a status code describes a rename or a copy,
// which carries an additional original path.
func isRenameOrCopy(code string) bool {
	if code == "" {
		return false
	}
	return code[0] == 'R' || code[0] == 'C' || (len(code) > 1 && (code[1] == 'R' || code[1] == 'C'))
}

// stripPrefix removes the store's path prefix from a repository-root-relative
// path, so every reported path stays relative to the store root.
func stripPrefix(p, prefix string) string {
	if prefix == "" {
		return p
	}
	return strings.TrimPrefix(p, prefix)
}

// storePathspec turns a store-relative path into a pathspec that cannot be read
// as Git pathspec magic. An empty path selects the whole store.
func storePathspec(p string) (string, error) {
	clean, err := validateStorePath(p)
	if err != nil {
		return "", err
	}
	if clean == "" {
		return ".", nil
	}
	return "./" + clean, nil
}

// validateStorePath refuses an absolute path or one that escapes the store.
func validateStorePath(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("invalid path %q: must be relative to the store root", p)
	}
	cleaned := path.Clean(p)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("invalid path %q: must stay inside the store", p)
	}
	if cleaned == "." {
		return "", nil
	}
	return cleaned, nil
}

// validateRevision refuses a revision that could be read as an option or that
// carries whitespace.
func validateRevision(rev string) error {
	if rev == "" {
		return nil
	}
	if strings.HasPrefix(rev, "-") {
		return fmt.Errorf("invalid revision %q: must not start with -", rev)
	}
	if strings.ContainsAny(rev, " \t\n\x00") {
		return fmt.Errorf("invalid revision %q: must not contain whitespace", rev)
	}
	return nil
}
