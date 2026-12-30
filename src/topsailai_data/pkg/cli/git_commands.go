// Git command group: an explicit commit and the basic queries over the store's
// local audit repository.
//
// The repository is the local audit repository defined by PRD-M11. These
// commands never create a repository, install .gitignore rules, or repair
// permissions; they refuse when no repository exists and name the switch that
// enables one. Every query is store-scoped, so paths stay relative to the store
// root even when the store sits inside a containing repository.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/adapters/local"
	"github.com/topsailai/topsailai_data/pkg/backend"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/gitstore"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// runGit dispatches the "git" subcommand group.
func runGit(ctx context.Context, b backend.Backend, args []string) error {
	if len(args) == 0 {
		printGitUsage(os.Stdout)
		return nil
	}
	name := args[0]
	if name == "-h" || name == "--help" || name == "help" {
		printGitUsage(os.Stdout)
		return nil
	}
	for _, sub := range gitSubcommands() {
		if sub.Name == name {
			for _, a := range args[1:] {
				if a == "-h" || a == "--help" {
					PrintCommandUsage(os.Stdout, Command{
						Name:    "git " + sub.Name,
						Usage:   "git " + sub.Usage,
						Details: sub.Details,
					})
					return nil
				}
			}
			return sub.Run(ctx, b, args[1:])
		}
	}
	return fmt.Errorf("unknown git subcommand %q", name)
}

// gitSubcommands returns the registered "git" subcommands.
func gitSubcommands() []Command {
	commands := []Command{
		{Name: "commit", Usage: "commit -m <message> [--path p] [--object id] [--format yaml|json]", Run: runGitCommit},
		{Name: "log", Usage: "log [--limit n] [--path p] [--format yaml|json]", Run: runGitLog},
		{Name: "status", Usage: "status [--format yaml|json]", Run: runGitStatus},
		{Name: "diff", Usage: "diff [<from>] [<to>] [--path p] [--format yaml|json]", Run: runGitDiff},
		{Name: "show", Usage: "show <rev> [--format yaml|json]", Run: runGitShow},
		{Name: "tree", Usage: "tree <rev> [path] [--format yaml|json]", Run: runGitTree},
		{Name: "cat", Usage: "cat <rev> <path> [--object <id>] [--out <local-path|->]", Run: runGitCat},
	}
	for i := range commands {
		commands[i].Details = gitSubcommandDetails(commands[i].Name)
	}
	return commands
}

// gitSubcommandDetails documents the flags and the non-obvious behaviour of one
// git subcommand.
func gitSubcommandDetails(name string) []string {
	details := map[string]string{
		"commit": "Commit pending store changes with an explicit message. Repeat --path for store-relative paths or --object for complete objects; without either flag the whole store is selected. Reuses the audit snapshot machinery: staged selected paths are refused, a bulk deletion is refused, and HEAD moves by compare-and-swap. When the selection already matches HEAD nothing is committed and the command reports that.",
		"log":    "List the store-scoped commit history, newest first. --limit 0 means no limit. --path limits the history to one store-relative path.",
		"status": "Show the store-scoped working-tree status. Paths are relative to the store root even when the store sits inside a containing repository.",
		"diff":   "Compare revisions. No argument compares the working tree with HEAD; one argument compares that revision with the working tree; two arguments compare the two revisions. --path limits the diff to one store-relative path.",
		"show":   "Show one commit and the files it changed. A root commit is compared against the empty tree and a merge commit against its first parent.",
		"tree":   "List the store files recorded in a commit. An optional path limits the listing to one store-relative path.",
		"cat":    "Print one file as it was recorded in a commit. The path is relative to the store root, or name an object with --object <id> to read a file inside that object at that commit (default <id>.md). Text goes to stdout; binary content requires --out.",
	}
	return []string{details[name]}
}

// printGitUsage writes the usage of the "git" command group.
func printGitUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: topsailai-data git <subcommand> [arguments]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Subcommands:")
	for _, sub := range gitSubcommands() {
		fmt.Fprintf(w, "  %-10s %s\n", sub.Name, sub.Usage)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Notes:")
	fmt.Fprintln(w, "  The git group operates on the store's local audit repository.")
	fmt.Fprintln(w, "  It never creates a repository: enable TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT")
	fmt.Fprintln(w, "  or run the store inside an existing Git repository.")
	fmt.Fprintln(w, "  Every path is relative to the store root, and every query is store-scoped.")
	fmt.Fprintln(w, "  --format yaml|json selects structured output; --json is the same as --format json.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Global options:")
	fmt.Fprintln(w, "  -t, --target <local|server>  which store to operate on (default: local)")
	fmt.Fprintln(w, "                               git commands always use the local store.")
}

// openStoreRepository resolves the store's audit repository without creating
// one. A git command needs the local store, so a backend without a root is
// refused instead of silently doing nothing. The configured audit author name
// labels an explicit commit made through the returned repository.
func openStoreRepository(ctx context.Context, b backend.Backend) (*gitstore.Repository, error) {
	if b == nil || b.Root() == "" {
		return nil, fmt.Errorf("git commands require the local store")
	}
	author := ""
	if cfg := b.Config(); cfg != nil {
		author = cfg.GitAuditAuthorName
	}
	return gitstore.OpenWithAuthor(ctx, b.Root(), author)
}

// gitFormat resolves the output format from --format and --json. --json wins
// over --format because it is the more specific request.
func gitFormat(format string, asJSON bool) (string, error) {
	if asJSON {
		return "json", nil
	}
	if err := validateListFormat(format); err != nil {
		return "", err
	}
	return format, nil
}

// declareGitCommitFlags declares the flags of "git commit".
func declareGitCommitFlags(fs *pflag.FlagSet) (message *string, paths *[]string, objects *[]string, format *string, asJSON *bool) {
	message = fs.StringP("message", "m", "", "commit message (required)")
	paths = fs.StringArray("path", nil, "store-relative path to commit; repeat to select more paths")
	objects = fs.StringArray("object", nil, "object to commit; repeat the flag or separate ids with commas")
	format = fs.String("format", "yaml", "output format: yaml or json")
	asJSON = fs.Bool("json", false, "print structured output (same as --format json)")
	return message, paths, objects, format, asJSON
}

// runGitCommit implements "git commit".
func runGitCommit(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("git commit")
	message, paths, objects, format, asJSON := declareGitCommitFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 0, 0); err != nil {
		return fmt.Errorf("git commit: %w", err)
	}
	outFormat, err := gitFormat(*format, *asJSON)
	if err != nil {
		return fmt.Errorf("git commit: %w", err)
	}
	if strings.TrimSpace(*message) == "" {
		return fmt.Errorf("git commit: %w: -m/--message is required", apperrors.ErrInvalidArgument)
	}
	repo, err := openStoreRepository(ctx, b)
	if err != nil {
		return fmt.Errorf("git commit: %w", err)
	}
	selected, err := resolveGitCommitPaths(ctx, b, repo, *paths, objectIDs(*objects))
	if err != nil {
		return fmt.Errorf("git commit: %w", err)
	}
	result, err := repo.CommitSelected(ctx, gitstore.CommitOptions{Message: *message, Paths: selected})
	if err != nil {
		return fmt.Errorf("git commit: %w", err)
	}
	if !result.Created && outFormat == "yaml" && !*asJSON && *format == "yaml" {
		if len(selected) > 0 {
			if pending, err := repo.Status(ctx); err == nil && len(pending) > 0 {
				fmt.Fprintf(os.Stdout, "nothing to commit for the selected paths; %d other pending change(s) remain uncommitted\n", len(pending))
				return nil
			}
		}
		fmt.Fprintln(os.Stdout, "nothing to commit; the store already matches HEAD")
		return nil
	}
	return printStructured(outFormat, result)
}

// resolveGitCommitPaths expands object selectors into their metadata and
// payload directories. Committing both keeps one object's durable state and
// actual data in the same audit commit.
func resolveGitCommitPaths(ctx context.Context, b backend.Backend, repo *gitstore.Repository, paths, objectIDs []string) ([]string, error) {
	selected := append([]string(nil), paths...)
	if len(objectIDs) == 0 {
		return selected, nil
	}
	layout, err := local.NewStoreLayout(repo.Root)
	if err != nil {
		return nil, err
	}
	for _, rawID := range objectIDs {
		id := models.ObjectID(rawID)
		obj, err := b.GetObject(ctx, id, true)
		if err != nil {
			return nil, fmt.Errorf("resolve object %q: %w", id, err)
		}
		metaDir, err := layout.ObjectMetaPath(id)
		if err != nil {
			return nil, err
		}
		metaPath, err := relativeToStore(repo.Root, metaDir)
		if err != nil {
			return nil, err
		}
		selected = append(selected, metaPath, "object/"+obj.Path)
	}
	return selected, nil
}

// declareGitLogFlags declares the flags of "git log".
func declareGitLogFlags(fs *pflag.FlagSet) (limit *int, path *string, format *string, asJSON *bool) {
	limit = fs.Int("limit", 0, "maximum number of commits (0 means no limit)")
	path = fs.String("path", "", "limit the history to one store-relative path")
	format = fs.String("format", "yaml", "output format: yaml or json")
	asJSON = fs.Bool("json", false, "print structured output (same as --format json)")
	return limit, path, format, asJSON
}

// runGitLog implements "git log".
func runGitLog(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("git log")
	limit, path, format, asJSON := declareGitLogFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 0, 0); err != nil {
		return fmt.Errorf("git log: %w", err)
	}
	outFormat, err := gitFormat(*format, *asJSON)
	if err != nil {
		return fmt.Errorf("git log: %w", err)
	}
	repo, err := openStoreRepository(ctx, b)
	if err != nil {
		return fmt.Errorf("git log: %w", err)
	}
	commits, err := repo.Log(ctx, gitstore.LogOptions{Limit: *limit, Path: *path})
	if err != nil {
		return fmt.Errorf("git log: %w", err)
	}
	return printStructured(outFormat, commits)
}

// declareGitStatusFlags declares the flags of "git status".
func declareGitStatusFlags(fs *pflag.FlagSet) (format *string, asJSON *bool) {
	format = fs.String("format", "yaml", "output format: yaml or json")
	asJSON = fs.Bool("json", false, "print structured output (same as --format json)")
	return format, asJSON
}

// runGitStatus implements "git status".
func runGitStatus(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("git status")
	format, asJSON := declareGitStatusFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 0, 0); err != nil {
		return fmt.Errorf("git status: %w", err)
	}
	outFormat, err := gitFormat(*format, *asJSON)
	if err != nil {
		return fmt.Errorf("git status: %w", err)
	}
	repo, err := openStoreRepository(ctx, b)
	if err != nil {
		return fmt.Errorf("git status: %w", err)
	}
	entries, err := repo.Status(ctx)
	if err != nil {
		return fmt.Errorf("git status: %w", err)
	}
	return printStructured(outFormat, entries)
}

// declareGitDiffFlags declares the flags of "git diff".
func declareGitDiffFlags(fs *pflag.FlagSet) (path *string, format *string, asJSON *bool) {
	path = fs.String("path", "", "limit the diff to one store-relative path")
	format = fs.String("format", "yaml", "output format: yaml or json")
	asJSON = fs.Bool("json", false, "print structured output (same as --format json)")
	return path, format, asJSON
}

// runGitDiff implements "git diff".
func runGitDiff(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("git diff")
	path, format, asJSON := declareGitDiffFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 0, 2); err != nil {
		return fmt.Errorf("git diff: %w", err)
	}
	outFormat, err := gitFormat(*format, *asJSON)
	if err != nil {
		return fmt.Errorf("git diff: %w", err)
	}
	opts := gitstore.DiffOptions{Path: *path}
	switch len(fs.Args()) {
	case 1:
		opts.From = fs.Args()[0]
	case 2:
		opts.From = fs.Args()[0]
		opts.To = fs.Args()[1]
	}
	repo, err := openStoreRepository(ctx, b)
	if err != nil {
		return fmt.Errorf("git diff: %w", err)
	}
	entries, err := repo.Diff(ctx, opts)
	if err != nil {
		return fmt.Errorf("git diff: %w", err)
	}
	return printStructured(outFormat, entries)
}

// declareGitShowFlags declares the flags of "git show".
func declareGitShowFlags(fs *pflag.FlagSet) (format *string, asJSON *bool) {
	format = fs.String("format", "yaml", "output format: yaml or json")
	asJSON = fs.Bool("json", false, "print structured output (same as --format json)")
	return format, asJSON
}

// runGitShow implements "git show".
func runGitShow(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("git show")
	format, asJSON := declareGitShowFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, 1); err != nil {
		return fmt.Errorf("git show: %w", err)
	}
	outFormat, err := gitFormat(*format, *asJSON)
	if err != nil {
		return fmt.Errorf("git show: %w", err)
	}
	repo, err := openStoreRepository(ctx, b)
	if err != nil {
		return fmt.Errorf("git show: %w", err)
	}
	detail, err := repo.ShowCommit(ctx, fs.Args()[0])
	if err != nil {
		return fmt.Errorf("git show: %w", err)
	}
	return printStructured(outFormat, detail)
}

// declareGitTreeFlags declares the flags of "git tree".
func declareGitTreeFlags(fs *pflag.FlagSet) (format *string, asJSON *bool) {
	format = fs.String("format", "yaml", "output format: yaml or json")
	asJSON = fs.Bool("json", false, "print structured output (same as --format json)")
	return format, asJSON
}

// runGitTree implements "git tree".
func runGitTree(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("git tree")
	format, asJSON := declareGitTreeFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, 2); err != nil {
		return fmt.Errorf("git tree: %w", err)
	}
	outFormat, err := gitFormat(*format, *asJSON)
	if err != nil {
		return fmt.Errorf("git tree: %w", err)
	}
	subPath := ""
	if len(fs.Args()) == 2 {
		subPath = fs.Args()[1]
	}
	repo, err := openStoreRepository(ctx, b)
	if err != nil {
		return fmt.Errorf("git tree: %w", err)
	}
	entries, err := repo.Tree(ctx, fs.Args()[0], subPath)
	if err != nil {
		return fmt.Errorf("git tree: %w", err)
	}
	return printStructured(outFormat, entries)
}

// declareGitCatFlags declares the flags of "git cat".
func declareGitCatFlags(fs *pflag.FlagSet) (objectID *string, out *string) {
	objectID = fs.String("object", "", "read a file inside this object at that commit")
	out = fs.String("out", "", "local file to write the content to (use - for stdout)")
	return objectID, out
}

// runGitCat implements "git cat".
func runGitCat(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("git cat")
	objectID, out := declareGitCatFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := rejectEmptyOutFlag(fs, *out); err != nil {
		return fmt.Errorf("git cat: %w", err)
	}
	if *out != "" && *out != "-" {
		if err := rejectNonRegularTarget(*out); err != nil {
			return fmt.Errorf("git cat: %w", err)
		}
	}
	repo, err := openStoreRepository(ctx, b)
	if err != nil {
		return fmt.Errorf("git cat: %w", err)
	}
	rev, filePath, err := resolveGitCatTarget(ctx, repo, fs.Args(), *objectID)
	if err != nil {
		return fmt.Errorf("git cat: %w", err)
	}
	content, err := repo.ReadFileAtCommit(ctx, rev, filePath)
	if err != nil {
		return fmt.Errorf("git cat: %w", err)
	}
	if *out != "" && *out != "-" {
		if err := writeFileAtomic(*out, strings.NewReader(string(content)), 0o644); err != nil {
			return fmt.Errorf("git cat: %w", err)
		}
		fmt.Printf("wrote %s\n", *out)
		return nil
	}
	binaryErr := fmt.Errorf("%w: %q is binary content and cannot be written to stdout; pass --out <path> to save it to a file", apperrors.ErrInvalidArgument, filePath)
	return copyToStdout(strings.NewReader(string(content)), "git cat", binaryErr)
}

// resolveGitCatTarget turns the positional arguments into a revision and a
// store-relative file path. With --object the object's payload path is read
// from the metadata record recorded in that commit, so the caller names the
// object and the file inside it instead of the store layout.
func resolveGitCatTarget(ctx context.Context, repo *gitstore.Repository, args []string, objectID string) (string, string, error) {
	if objectID == "" {
		if err := requireArgs(args, 2, 2); err != nil {
			return "", "", err
		}
		return args[0], args[1], nil
	}
	if err := requireArgs(args, 1, 2); err != nil {
		return "", "", err
	}
	rev := args[0]
	file := string(models.ObjectID(objectID)) + ".md"
	if len(args) == 2 {
		file = args[1]
	}
	if err := validateGitObjectFilePath(file); err != nil {
		return "", "", err
	}
	payloadPath, err := objectPayloadPathAtCommit(ctx, repo, rev, models.ObjectID(objectID))
	if err != nil {
		return "", "", err
	}
	return rev, "object/" + payloadPath + "/" + file, nil
}

// validateGitObjectFilePath keeps an object-scoped historical read inside the
// selected object's payload directory.
func validateGitObjectFilePath(file string) error {
	if file == "" {
		return fmt.Errorf("%w: object file path must not be empty", apperrors.ErrInvalidArgument)
	}
	if filepath.IsAbs(file) || strings.HasPrefix(file, "/") {
		return fmt.Errorf("%w: object file path must be relative", apperrors.ErrInvalidArgument)
	}
	for _, part := range strings.Split(file, "/") {
		if part == ".." {
			return fmt.Errorf("%w: object file path must not contain '..'", apperrors.ErrInvalidArgument)
		}
	}
	return nil
}

// objectPayloadPathAtCommit reads the object's metadata record at a commit and
// returns its payload path relative to object/.
func objectPayloadPathAtCommit(ctx context.Context, repo *gitstore.Repository, rev string, id models.ObjectID) (string, error) {
	layout, err := local.NewStoreLayout(repo.Root)
	if err != nil {
		return "", err
	}
	metaDir, err := layout.ObjectMetaPath(id)
	if err != nil {
		return "", err
	}
	rel, err := relativeToStore(repo.Root, metaDir)
	if err != nil {
		return "", err
	}
	data, err := repo.ReadFileAtCommit(ctx, rev, rel+"/metadata.json")
	if err != nil {
		return "", fmt.Errorf("object %q has no metadata record at %s: %w", id, rev, err)
	}
	var record struct {
		ID   string
		Path string
	}
	if err := json.Unmarshal(data, &record); err != nil {
		return "", fmt.Errorf("decode metadata record of %q at %s: %w", id, rev, err)
	}
	if record.Path == "" {
		return "", fmt.Errorf("metadata record of %q at %s has no path", id, rev)
	}
	return record.Path, nil
}

// relativeToStore returns a path relative to the store root, so a metadata
// path can be addressed inside the store's commit tree.
func relativeToStore(root, target string) (string, error) {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return "", fmt.Errorf("resolve %q inside the store: %w", target, err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path %q is outside the store root", target)
	}
	return filepath.ToSlash(rel), nil
}
