// Package cli implements the file and folder command group.
//
// The "file" command group exposes the same capabilities as the TopsailAI file
// tool so an agent can read, inspect, and edit files through the CLI. Every
// command delegates to the filetool package; this file only parses arguments,
// applies boundary configuration, and formats output.
//
// Every subcommand requires --object <id> and operates on the actual data of
// that data object, so a caller can read and edit files inside an object
// without a get-edit-put round trip. Paths are relative to the object folder.
// Reads and writes go through the manager, which means the advisory object
// lock, atomic replacement, and usage statistics apply exactly as they do for
// the get and put commands. There is no operating-system mode: a file command
// without --object is rejected.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/filetool"
	"github.com/topsailai/topsailai_data/pkg/models"
	"github.com/topsailai/topsailai_data/pkg/objectfs"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"
)

// fileOptions builds filetool options from boundary configuration.
//
// The configuration is read once at the CLI boundary and passed down as an
// explicit value, so the library never reads process-wide environment
// variables.
func fileOptions(b backend.Backend) filetool.Options {
	opts := filetool.DefaultOptions()
	if b == nil {
		return opts
	}
	cfg := b.Config()
	if cfg == nil {
		return opts
	}
	if cfg.FileMaxBytes > 0 {
		opts.TruncateLimit = cfg.FileMaxBytes
	}
	if len(cfg.FileNoTruncateExtensions) > 0 {
		opts.NoTruncateExtensions = cfg.FileNoTruncateExtensions
	}
	return opts
}

// objectFS returns the object-backed file system named by --object.
//
// The flag is mandatory: an empty id is rejected so a file command can never
// silently fall back to operating-system paths. A missing manager is rejected
// for the same reason.
func objectFS(ctx context.Context, b backend.Backend, objectID string) (filetool.FS, error) {
	if objectID == "" {
		return nil, fmt.Errorf("--object <id> is required")
	}
	if b == nil {
		return nil, fmt.Errorf("--object requires a configured manager")
	}
	return objectfs.New(ctx, b, models.ObjectID(objectID))
}

// runFile dispatches the "file" command group to its subcommand.
func runFile(ctx context.Context, b backend.Backend, args []string) error {
	if len(args) == 0 {
		printFileUsage(os.Stdout)
		return nil
	}

	name := args[0]
	if name == "-h" || name == "--help" || name == "help" {
		printFileUsage(os.Stdout)
		return nil
	}
	for _, sub := range fileSubcommands() {
		if sub.Name == name {
			for _, a := range args[1:] {
				if a == "-h" || a == "--help" {
					PrintCommandUsage(os.Stdout, Command{
						Name:    "file " + sub.Name,
						Usage:   "file " + sub.Usage,
						Details: sub.Details,
					})
					return nil
				}
			}
			return sub.Run(ctx, b, args[1:])
		}
	}
	return fmt.Errorf("unknown file subcommand %q", name)
}

// fileSubcommands returns the registered "file" subcommands.
func fileSubcommands() []Command {
	commands := []Command{
		{Name: "read", Usage: "read <file_path> --object <id> [--seek n] [--size n]", Run: runFileRead},
		{Name: "read-lines", Usage: "read-lines <file_path> --object <id> [--start n] [--end n]", Run: runFileReadLines},
		{Name: "read-around", Usage: "read-around <file_path> <line_number> --object <id> [--context n]", Run: runFileReadAround},
		{Name: "read-context", Usage: "read-context <file_path> <pattern> --object <id> [--context n] [--case-sensitive]", Run: runFileReadContext},
		{Name: "read-files", Usage: "read-files <file_path...> --object <id> [--format yaml|json]", Run: runFileReadFiles},
		{Name: "write", Usage: "write <file_path> --object <id> [--content <text>|--from <path|->] [--seek n] [--insert] [--force]", Run: runFileWrite},
		{Name: "append", Usage: "append <file_path> --object <id> [--content <text>|--from <path|->]", Run: runFileAppend},
		{Name: "exists", Usage: "exists <name=path...> --object <id> [--format yaml|json]", Run: runFileExists},
		{Name: "mkdirs", Usage: "mkdirs <dir...> --object <id>", Run: runFileMkdirs},
		{Name: "list-dirs", Usage: "list-dirs <dir...> --object <id> [--format yaml|json]", Run: runFileListDirs},
		{Name: "list", Usage: "list <folder> --object <id> [--sort name:asc|name:desc] [--limit n] [--format yaml|json]", Run: runFileList},
		{Name: "size", Usage: "size <file_path> --object <id>", Run: runFileSize},
		{Name: "mv", Usage: "mv <source> <destination> --object <id> [--force]", Run: runFileMove},
		{Name: "overwrite-lines", Usage: "overwrite-lines <file_path> <start_num> --object <id> [--end n] [--content <text>|--from <path|->]", Run: runFileOverwriteLines},
		{Name: "insert", Usage: "insert <file_path> <line_num> --object <id> [--content <text>|--from <path|->] [--before]", Run: runFileInsert},
		{Name: "delete", Usage: "delete <file_path> --object <id> [-r|--recursive]", Run: runFileDelete},
	}
	for i := range commands {
		commands[i].Details = fileSubcommandDetails(commands[i].Name)
	}
	return commands
}

// fileSubcommandDetails documents every flag and the non-obvious behavior of
// one file subcommand.
func fileSubcommandDetails(name string) []string {
	details := map[string]string{
		"read":            "Flags: --object <id> (required), --seek <bytes> (negative counts from EOF), --size <bytes> (-1 reads to EOF). Non-whitelisted extensions are bounded by TOPSAILAI_DATA_FILE_MAX_BYTES.",
		"read-lines":      "Flags: --object <id> (required), --start <line> (default 1), --end <line> (0 reads only start; -1 reads to EOF).",
		"read-around":     "Flags: --object <id> (required), --context <lines> (default 10). line_number is 1-based.",
		"read-context":    "Flags: --object <id> (required), --context <lines> (default 10), --case-sensitive. pattern is a regular expression.",
		"read-files":      "Flags: --object <id> (required), --format yaml|json (default yaml). Per-file failures are returned as Error values.",
		"write":           "Flags: --object <id> (required), --content <text>, --from <path|->, --seek <bytes>, --insert, --force. Whole-file writes refuse existing files unless --force; positional writes remain explicit edits. --from wins over --content; redirected stdin is used when both are absent. Content is byte-exact and no newline is added.",
		"append":          "Flags: --object <id> (required), --content <text>, --from <path|->. --from wins over --content; redirected stdin is used when both are absent. Content is byte-exact and no newline is added.",
		"exists":          "Flags: --object <id> (required), --format yaml|json (default yaml). Each positional argument must be name=path, for example: file exists design=notes/design.md missing=notes/nope.md --object <id>. A bare path is refused.",
		"mkdirs":          "Flags: --object <id> (required). Explicitly created folders receive AGENTS.md markers; an empty path or . addresses the object root and adds no marker.",
		"list-dirs":       "Flags: --object <id> (required), --format yaml|json (default yaml). An empty path or . lists the object root; per-folder failures are returned as Error values.",
		"list":            "Usage: file list <folder> --object <id>. <folder> is the only positional argument and comes first (use . for the object root); --object is a flag, not a positional. Flags: --object <id> (required), --sort name:asc|name:desc (default name:asc), --limit <n> (default 0, unlimited), --format yaml|json (default yaml). Lists immediate regular files only and returns folder, files, and total before limiting.",
		"size":            "Flags: --object <id> (required). Reports bytes for a regular file and refuses folders.",
		"mv":              "Flags: --object <id> (required), --force. Moves one regular file, creates destination parents, refuses an existing destination unless --force, and protects folders and the root <object>.md boundary.",
		"overwrite-lines": "Flags: --object <id> (required), --end <line> (0 replaces only start; -1 replaces to EOF), --content <text>, --from <path|->. Returns only a unified diff; re-read line numbers before another edit.",
		"insert":          "Flags: --object <id> (required), --before, --content <text>, --from <path|->. The reference line must exist; returns a unified diff.",
		"delete":          "Flags: --object <id> (required), -r|--recursive. Removes files and empty folders; a non-empty folder requires explicit recursive intent. The object root and mandatory <object>.md boundary are always refused.",
	}
	return []string{details[name]}
}

// printFileUsage writes the "file" command group usage.
func printFileUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: topsailai-data file <subcommand> [arguments]")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Subcommands:")
	for _, sub := range fileSubcommands() {
		fmt.Fprintf(w, "  %-16s %s\n", sub.Name, sub.Usage)
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Notes:")
	fmt.Fprintln(w, "  read truncates content whose extension is not whitelisted; the limit is")
	fmt.Fprintln(w, "  TOPSAILAI_DATA_FILE_MAX_BYTES (default 30000).")
	fmt.Fprintln(w, "  --end 0 reads only --start; --end -1 reads through the end of the file.")
	fmt.Fprintln(w, "  overwrite-lines and insert print only a unified diff; re-read before another line edit.")
	fmt.Fprintln(w, "  write, append, overwrite-lines, and insert read redirected stdin when")
	fmt.Fprintln(w, "  neither --content nor --from is given.")
	fmt.Fprintln(w, "  --object <id> is required. Every command runs against the actual data of")
	fmt.Fprintln(w, "  that data object; paths are relative to the object folder, writes take the")
	fmt.Fprintln(w, "  object lock, and reads and writes update the object usage statistics.")
	fmt.Fprintln(w, "  mkdirs writes an AGENTS.md marker into every folder it creates, because")
	fmt.Fprintln(w, "  object storage has no empty folder; an existing folder is left untouched.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Global options:")
	fmt.Fprintln(w, "  -t, --target <local|server>  which store to operate on (default: local)")
	fmt.Fprintln(w, "                               local   the local store under TOPSAILAI_DATA_ROOT")
	fmt.Fprintln(w, "                               server  the server named by TOPSAILAI_DATA_SERVER_URL")
	fmt.Fprintln(w, "                               Also accepted as -t=server and --target=server, and")
	fmt.Fprintln(w, "                               before or after the command name.")
	fmt.Fprintln(w, "      --cloud-only             disable the local store and use only the server")
	fmt.Fprintln(w, "                               (default: off; also TOPSAILAI_DATA_CLOUD_ONLY)")
	fmt.Fprintln(w, "                               With it the target defaults to server, so -t is")
	fmt.Fprintln(w, "                               not needed, and -t local is refused.")
}

// declareFileReadFlags declares the flags of "file read".
func declareFileReadFlags(fs *pflag.FlagSet) (seek, size *int64, objectID *string) {
	return fs.Int64("seek", 0, "byte offset to start reading; negative counts from the end"),
		fs.Int64("size", -1, "maximum bytes to read; -1 reads to the end"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileRead implements "file read".
func runFileRead(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file read")
	seek, size, objectID := declareFileReadFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("file read: %w", err)
	}

	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file read: %w", err)
	}

	content, err := filetool.ReadFile(remaining[0], filetool.ReadFileOptions{
		Seek:    *seek,
		Size:    *size,
		FS:      target,
		Options: fileOptions(b),
	})
	if err != nil {
		return fmt.Errorf("file read: %w", err)
	}
	fmt.Fprint(os.Stdout, content)
	return nil
}

// declareFileReadLinesFlags declares the flags of "file read-lines".
func declareFileReadLinesFlags(fs *pflag.FlagSet) (start, end *int, objectID *string) {
	return fs.Int("start", 1, "1-based first line to read"),
		fs.Int("end", 0, "1-based last line; 0 reads only --start, -1 reads to the end"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileReadLines implements "file read-lines".
func runFileReadLines(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file read-lines")
	start, end, objectID := declareFileReadLinesFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("file read-lines: %w", err)
	}

	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file read-lines: %w", err)
	}

	content, err := filetool.ReadFileLines(remaining[0], filetool.ReadFileLinesOptions{
		StartNum: *start,
		EndNum:   *end,
		FS:       target,
	})
	if err != nil {
		return fmt.Errorf("file read-lines: %w", err)
	}
	fmt.Fprint(os.Stdout, content)
	return nil
}

// declareFileReadAroundFlags declares the flags of "file read-around".
func declareFileReadAroundFlags(fs *pflag.FlagSet) (contextNum *int, objectID *string) {
	return fs.Int("context", 10, "lines of context before and after the target"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileReadAround implements "file read-around".
func runFileReadAround(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file read-around")
	contextNum, objectID := declareFileReadAroundFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 2, 2); err != nil {
		return fmt.Errorf("file read-around: %w", err)
	}

	lineNumber, err := parseIntArg(remaining[1], "line_number")
	if err != nil {
		return fmt.Errorf("file read-around: %w", err)
	}
	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file read-around: %w", err)
	}

	content, err := filetool.ReadFileAroundLine(remaining[0], filetool.ReadFileAroundLineOptions{
		LineNumber: lineNumber,
		ContextNum: *contextNum,
		FS:         target,
	})
	if err != nil {
		return fmt.Errorf("file read-around: %w", err)
	}
	fmt.Fprint(os.Stdout, content)
	return nil
}

// declareFileReadContextFlags declares the flags of "file read-context".
func declareFileReadContextFlags(fs *pflag.FlagSet) (contextNum *int, caseSensitive *bool, objectID *string) {
	return fs.Int("context", 10, "lines of context before and after each match"),
		fs.Bool("case-sensitive", false, "match case-sensitively"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileReadContext implements "file read-context".
func runFileReadContext(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file read-context")
	contextNum, caseSensitive, objectID := declareFileReadContextFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 2, 2); err != nil {
		return fmt.Errorf("file read-context: %w", err)
	}

	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file read-context: %w", err)
	}

	content, err := filetool.ReadFileWithContext(remaining[0], filetool.ReadFileWithContextOptions{
		Pattern:       remaining[1],
		ContextNum:    *contextNum,
		CaseSensitive: *caseSensitive,
		FS:            target,
	})
	if err != nil {
		return fmt.Errorf("file read-context: %w", err)
	}
	fmt.Fprint(os.Stdout, content)
	return nil
}

// declareFileReadFilesFlags declares the flags of "file read-files".
func declareFileReadFilesFlags(fs *pflag.FlagSet) (format, objectID *string) {
	return fs.String("format", "yaml", "output format: yaml or json"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileReadFiles implements "file read-files".
func runFileReadFiles(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file read-files")
	format, objectID := declareFileReadFilesFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, -1); err != nil {
		return fmt.Errorf("file read-files: %w", err)
	}

	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file read-files: %w", err)
	}

	result, err := filetool.ReadFiles(remaining, filetool.ReadFileOptions{
		Size:    -1,
		FS:      target,
		Options: fileOptions(b),
	})
	if err != nil {
		return fmt.Errorf("file read-files: %w", err)
	}
	return printStructured(*format, result)
}

// declareFileWriteFlags declares the flags of "file write".
func declareFileWriteFlags(fs *pflag.FlagSet) (content, from *string, seek *int64, insert, force *bool, objectID *string) {
	return fs.String("content", "", "content to write"),
		fs.String("from", "", "local file to read content from (use - for stdin; stdin is read when omitted)"),
		fs.Int64("seek", 0, "byte offset where writing starts; negative counts from the end"),
		fs.Bool("insert", false, "insert content instead of overwriting"),
		fs.Bool("force", false, "replace an existing file for a whole-file write"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileWrite implements "file write".
func runFileWrite(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file write")
	content, from, seek, insert, force, objectID := declareFileWriteFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("file write: %w", err)
	}
	if err := rejectEmptyFromFlag(fs, *from); err != nil {
		return fmt.Errorf("file write: %w", err)
	}

	// A whole-file replacement needs no existing content, so a streamed source
	// can be copied directly instead of being buffered in memory. A seek or an
	// insert needs the existing content, so those keep the string path.
	if *seek == 0 && !*insert {
		stream, streamed, err := openContent(*content, fs.Changed("content"), *from)
		if err != nil {
			return fmt.Errorf("file write: %w", err)
		}
		target, err := objectFS(ctx, b, *objectID)
		if err != nil {
			if streamed {
				_ = stream.Close()
			}
			return fmt.Errorf("file write: %w", err)
		}
		if streamed {
			defer stream.Close()
			if err := filetool.WriteFileFromWithOverwrite(remaining[0], stream, *force, target); err != nil {
				return fmt.Errorf("file write: %w", err)
			}
			fmt.Fprintln(os.Stdout, "OK")
			return nil
		}
		if err := filetool.WriteFile(remaining[0], *content, filetool.WriteFileOptions{Force: *force, FS: target}); err != nil {
			return fmt.Errorf("file write: %w", err)
		}
		fmt.Fprintln(os.Stdout, "OK")
		return nil
	}

	text, err := resolveContent(*content, fs.Changed("content"), *from)
	if err != nil {
		return fmt.Errorf("file write: %w", err)
	}
	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file write: %w", err)
	}
	if err := filetool.WriteFile(remaining[0], text, filetool.WriteFileOptions{
		Seek:   *seek,
		Insert: *insert,
		Force:  *force,
		FS:     target,
	}); err != nil {
		return fmt.Errorf("file write: %w", err)
	}
	fmt.Fprintln(os.Stdout, "OK")
	return nil
}

// declareFileAppendFlags declares the flags of "file append".
func declareFileAppendFlags(fs *pflag.FlagSet) (content, from, objectID *string) {
	return fs.String("content", "", "content to append"),
		fs.String("from", "", "local file to read content from (use - for stdin; stdin is read when omitted)"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileAppend implements "file append".
func runFileAppend(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file append")
	content, from, objectID := declareFileAppendFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("file append: %w", err)
	}
	if err := rejectEmptyFromFlag(fs, *from); err != nil {
		return fmt.Errorf("file append: %w", err)
	}

	stream, streamed, err := openContent(*content, fs.Changed("content"), *from)
	if err != nil {
		return fmt.Errorf("file append: %w", err)
	}
	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		if streamed {
			_ = stream.Close()
		}
		return fmt.Errorf("file append: %w", err)
	}
	if streamed {
		defer stream.Close()
		if err := filetool.AppendFrom(remaining[0], stream, target); err != nil {
			return fmt.Errorf("file append: %w", err)
		}
		fmt.Fprintln(os.Stdout, "OK")
		return nil
	}
	if err := filetool.AppendFileWithFS(remaining[0], *content, target); err != nil {
		return fmt.Errorf("file append: %w", err)
	}
	fmt.Fprintln(os.Stdout, "OK")
	return nil
}

// declareFileExistsFlags declares the flags of "file exists".
func declareFileExistsFlags(fs *pflag.FlagSet) (format, objectID *string) {
	return fs.String("format", "yaml", "output format: yaml or json"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileExists implements "file exists".
func runFileExists(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file exists")
	format, objectID := declareFileExistsFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, -1); err != nil {
		return fmt.Errorf("file exists: %w", err)
	}

	checks := make(map[string]string, len(remaining))
	for _, pair := range remaining {
		name, path, ok := strings.Cut(pair, "=")
		if !ok || name == "" || path == "" {
			return fmt.Errorf("file exists: expected name=path, got %q; pass each check as name=path, for example: file exists design=notes/design.md --object <id>", pair)
		}
		checks[name] = path
	}

	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file exists: %w", err)
	}

	result, err := filetool.CheckFilesExistingWithFS(checks, target)
	if err != nil {
		return fmt.Errorf("file exists: %w", err)
	}
	return printStructured(*format, result)
}

// declareFileMkdirsFlags declares the flags of "file mkdirs".
func declareFileMkdirsFlags(fs *pflag.FlagSet) (objectID *string) {
	return fs.String("object", "", "data object that holds the file (required)")
}

// runFileMkdirs implements "file mkdirs".
//
// Object storage has no empty folder, so each created level receives an
// AGENTS.md marker file. That makes the new folder immediately discoverable
// through list-dirs and exists instead of leaving a silent no-op.
func runFileMkdirs(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file mkdirs")
	objectID := declareFileMkdirsFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, -1); err != nil {
		return fmt.Errorf("file mkdirs: %w", err)
	}

	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file mkdirs: %w", err)
	}

	if err := filetool.MakeDirsWithFS(remaining, target); err != nil {
		return fmt.Errorf("file mkdirs: %w", err)
	}
	fmt.Fprintln(os.Stdout, "OK")
	return nil
}

// declareFileListDirsFlags declares the flags of "file list-dirs".
func declareFileListDirsFlags(fs *pflag.FlagSet) (format, objectID *string) {
	return fs.String("format", "yaml", "output format: yaml or json"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileListDirs implements "file list-dirs".
func runFileListDirs(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file list-dirs")
	format, objectID := declareFileListDirsFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, -1); err != nil {
		return fmt.Errorf("file list-dirs: %w", err)
	}

	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file list-dirs: %w", err)
	}

	result, err := filetool.ListDirsWithFS(remaining, target)
	if err != nil {
		return fmt.Errorf("file list-dirs: %w", err)
	}
	return printStructured(*format, result)
}

// declareFileListFlags declares the flags of "file list".
func declareFileListFlags(fs *pflag.FlagSet) (sortOrder *string, limit *int, format, objectID *string) {
	return fs.String("sort", "name:asc", "sort order: name:asc or name:desc"),
		fs.Int("limit", 0, "maximum files to return; 0 returns all"),
		fs.String("format", "yaml", "output format: yaml or json"),
		fs.String("object", "", "data object that holds the folder (required)")
}

// runFileList implements "file list".
func runFileList(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file list")
	sortOrder, limit, format, objectID := declareFileListFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("file list: %w; <folder> is the only positional argument and comes first, --object <id> is a flag: file list <folder> --object <id>", err)
	}
	if err := validateListFormat(*format); err != nil {
		return fmt.Errorf("file list: %w", err)
	}
	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file list: %w", err)
	}
	result, err := filetool.ListFiles(remaining[0], filetool.ListFilesOptions{Sort: *sortOrder, Limit: *limit, FS: target})
	if err != nil {
		return fmt.Errorf("file list: %w", err)
	}
	return printStructured(*format, result)
}

// declareFileSizeFlags declares the flags of "file size".
func declareFileSizeFlags(fs *pflag.FlagSet) (objectID *string) {
	return fs.String("object", "", "data object that holds the file (required)")
}

// runFileSize implements "file size".
func runFileSize(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file size")
	objectID := declareFileSizeFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("file size: %w", err)
	}

	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file size: %w", err)
	}

	size, err := filetool.FileSizeWithFS(remaining[0], target)
	if err != nil {
		return fmt.Errorf("file size: %w", err)
	}
	fmt.Fprintln(os.Stdout, size)
	return nil
}

// declareFileOverwriteLinesFlags declares the flags of "file overwrite-lines".
func declareFileOverwriteLinesFlags(fs *pflag.FlagSet) (end *int, content, from, objectID *string) {
	return fs.Int("end", 0, "1-based last line; 0 replaces only start_num, -1 replaces to the end"),
		fs.String("content", "", "replacement content"),
		fs.String("from", "", "local file to read content from (use - for stdin; stdin is read when omitted)"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileOverwriteLines implements "file overwrite-lines".
func runFileOverwriteLines(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file overwrite-lines")
	end, content, from, objectID := declareFileOverwriteLinesFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 2, 2); err != nil {
		return fmt.Errorf("file overwrite-lines: %w", err)
	}
	if err := rejectEmptyFromFlag(fs, *from); err != nil {
		return fmt.Errorf("file overwrite-lines: %w", err)
	}

	startNum, err := parseIntArg(remaining[1], "start_num")
	if err != nil {
		return fmt.Errorf("file overwrite-lines: %w", err)
	}
	text, err := resolveContent(*content, fs.Changed("content"), *from)
	if err != nil {
		return fmt.Errorf("file overwrite-lines: %w", err)
	}
	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file overwrite-lines: %w", err)
	}

	diff, err := filetool.OverwriteLines(remaining[0], filetool.OverwriteLinesOptions{
		StartNum: startNum,
		EndNum:   *end,
		Content:  text,
		FS:       target,
	})
	if err != nil {
		return fmt.Errorf("file overwrite-lines: %w", err)
	}
	fmt.Fprint(os.Stdout, diff)
	return nil
}

// declareFileInsertFlags declares the flags of "file insert".
func declareFileInsertFlags(fs *pflag.FlagSet) (content, from *string, before *bool, objectID *string) {
	return fs.String("content", "", "content to insert"),
		fs.String("from", "", "local file to read content from (use - for stdin; stdin is read when omitted)"),
		fs.Bool("before", false, "insert before the line instead of after"),
		fs.String("object", "", "data object that holds the file (required)")
}

// runFileInsert implements "file insert".
func runFileInsert(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file insert")
	content, from, before, objectID := declareFileInsertFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 2, 2); err != nil {
		return fmt.Errorf("file insert: %w", err)
	}
	if err := rejectEmptyFromFlag(fs, *from); err != nil {
		return fmt.Errorf("file insert: %w", err)
	}

	lineNum, err := parseIntArg(remaining[1], "line_num")
	if err != nil {
		return fmt.Errorf("file insert: %w", err)
	}
	text, err := resolveContent(*content, fs.Changed("content"), *from)
	if err != nil {
		return fmt.Errorf("file insert: %w", err)
	}
	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file insert: %w", err)
	}

	diff, err := filetool.InsertContent(remaining[0], filetool.InsertContentOptions{
		LineNum: lineNum,
		Before:  *before,
		Content: text,
		FS:      target,
	})
	if err != nil {
		return fmt.Errorf("file insert: %w", err)
	}
	fmt.Fprint(os.Stdout, diff)
	return nil
}

// declareFileMoveFlags declares the flags of "file mv".
func declareFileMoveFlags(fs *pflag.FlagSet) (force *bool, objectID *string) {
	return fs.Bool("force", false, "replace an existing destination file"),
		fs.String("object", "", "data object that holds the files (required)")
}

// runFileMove implements "file mv".
func runFileMove(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file mv")
	force, objectID := declareFileMoveFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 2, 2); err != nil {
		return fmt.Errorf("file mv: %w", err)
	}
	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file mv: %w", err)
	}
	if err := filetool.MoveFileWithFS(remaining[0], remaining[1], *force, target); err != nil {
		return fmt.Errorf("file mv: %w", err)
	}
	fmt.Fprintln(os.Stdout, "OK")
	return nil
}

// declareFileDeleteFlags declares the flags of "file delete".
func declareFileDeleteFlags(fs *pflag.FlagSet) (recursive *bool, objectID *string) {
	recursive = fs.BoolP("recursive", "r", false, "delete a non-empty folder recursively")
	return recursive, fs.String("object", "", "data object that holds the path (required)")
}

// runFileDelete implements "file delete".
//
// It removes one file or empty folder. The object root and mandatory object
// Markdown are refused. A non-empty folder requires -r or --recursive.
func runFileDelete(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("file delete")
	recursive, objectID := declareFileDeleteFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("file delete: %w", err)
	}

	target, err := objectFS(ctx, b, *objectID)
	if err != nil {
		return fmt.Errorf("file delete: %w", err)
	}

	if err := filetool.DeletePathWithFS(remaining[0], *recursive, target); err != nil {
		return fmt.Errorf("file delete: %w", err)
	}
	fmt.Fprintln(os.Stdout, "OK")
	return nil
}

// resolveContent returns the content for a write command.
//
// Precedence: an explicit --content value wins, then --from <path>, then
// --from -, and finally redirected stdin. Reading stdin when neither flag is
// set matches the convention already used by create and put, so a caller can
// pipe content instead of repeating it on the command line. When stdin is an
// interactive terminal the content stays empty, which is a valid request for
// deleting a line range.
//
// contentSet reports whether --content was passed explicitly, so that
// an explicit empty --content still means "empty content" rather than "read stdin".
func resolveContent(content string, contentSet bool, from string) (string, error) {
	if from == "" {
		if contentSet || stdinIsTerminal() {
			return content, nil
		}
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	if from == "-" {
		data, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", err
		}
		return string(data), nil
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// openContent returns a stream for the content of a write command.
//
// It reports streamed=false when the content is already an in-memory string,
// which happens for an explicit --content value or when stdin is an interactive
// terminal. In that case the caller keeps the string path. Otherwise the source
// is returned as a stream so a large file or a large piped input is copied
// instead of being buffered in memory.
//
// The precedence matches resolveContent: an explicit --content value wins, then
// --from <path>, then --from -, and finally redirected stdin.
func openContent(content string, contentSet bool, from string) (io.ReadCloser, bool, error) {
	if from == "" {
		if contentSet || stdinIsTerminal() {
			return nil, false, nil
		}
		return io.NopCloser(os.Stdin), true, nil
	}
	if from == "-" {
		return io.NopCloser(os.Stdin), true, nil
	}
	fd, err := os.Open(from)
	if err != nil {
		return nil, false, err
	}
	if dirErr := rejectDirectoryInput(fd, from); dirErr != nil {
		_ = fd.Close()
		return nil, false, dirErr
	}
	return fd, true, nil
}

// stdinIsTerminal reports whether stdin is an interactive terminal. When stdin
// is not a terminal the caller has redirected or piped input, so a write
// command may read its content from it.
func stdinIsTerminal() bool {
	if os.Stdin == nil {
		return false
	}
	return term.IsTerminal(int(os.Stdin.Fd()))
}

// parseIntArg parses a required integer argument.
func parseIntArg(value, name string) (int, error) {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: must be an integer", name, value)
	}
	return parsed, nil
}

// printStructured writes a value as YAML or JSON.
func printStructured(format string, value any) error {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "yaml":
		out, err := yaml.Marshal(value)
		if err != nil {
			return err
		}
		fmt.Fprint(os.Stdout, string(out))
		return nil
	case "json":
		out, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
		fmt.Fprintln(os.Stdout, string(out))
		return nil
	default:
		return fmt.Errorf("invalid --format %q: must be yaml or json", format)
	}
}
