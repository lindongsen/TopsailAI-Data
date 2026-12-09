// Package cli implements the command-line interface for topsailai_data.
//
// It uses github.com/spf13/pflag to support POSIX-style flag placement, so
// flags may appear before or after positional arguments.
package cli

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/backend"
)

// Command represents a CLI subcommand.
type Command struct {
	Name  string
	Group string // "server" for server-related commands, empty for regular commands
	Usage string
	Run   func(ctx context.Context, b backend.Backend, args []string) error
}
// Run parses the command line and dispatches to the appropriate subcommand.
// When no command is provided, Run prints usage and returns nil.
func Run(ctx context.Context, b backend.Backend, args []string) error {
	if len(args) == 0 {
		printUsage(os.Stdout)
		return nil
	}

	name := args[0]
	if name == "-h" || name == "--help" || name == "help" {
		printUsage(os.Stdout)
		return nil
	}
	if VersionRequest(args) {
		// A version help request must not reach PrintVersion: pflag reports
		// "help requested" as an error, so "version -h" would exit 1 and print
		// only pflag's own flag list without the global options.
		for _, a := range args[1:] {
			if a == "-h" || a == "--help" {
				printCommandUsage(os.Stdout, Command{Name: "version", Usage: "version [--format text|yaml|json]"})
				return nil
			}
		}
		return PrintVersion(os.Stdout, args)
	}

	commands := registeredCommands()
	for _, cmd := range commands {
		if cmd.Name == name {
			// The "file" group owns its own -h handling, because each of its
			// subcommands has different flags. Intercepting -h here would print
			// the group usage for "file read -h" and hide read's own flags.
			if cmd.Name != "file" {
				for _, a := range args[1:] {
					if a == "-h" || a == "--help" {
						printCommandUsage(os.Stdout, cmd)
						return nil
					}
				}
			}
			return cmd.Run(ctx, b, args[1:])
		}
	}

	return fmt.Errorf("unknown command %q", name)
}

// runInteractive reads commands from stdin one line at a time and dispatches
// them. It exits when stdin reaches EOF or the user types "exit", "quit", or
// "q".
func runInteractive(ctx context.Context, b backend.Backend) error {
	scanner := bufio.NewScanner(os.Stdin)
	for {
		fmt.Fprint(os.Stdout, "> ")
		if !scanner.Scan() {
			if err := scanner.Err(); err != nil {
				return fmt.Errorf("interactive input: %w", err)
			}
			fmt.Fprintln(os.Stdout)
			return nil
		}

		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		if line == "exit" || line == "quit" || line == "q" {
			return nil
		}
		if line == "help" {
			printUsage(os.Stdout)
			continue
		}

		args := strings.Fields(line)
		if err := Run(ctx, b, args); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
		}
	}
}

func registeredCommands() []Command {
	return []Command{
		{Name: "version", Usage: "version [--format text|yaml|json]", Run: runVersion},
		{Name: "create", Usage: "create <object> [--classify dir1/dir2/...] [--tag tag1,tag2] [--description <text>] [--from <path|->]", Run: runCreate},
		{Name: "show", Usage: "show <id>", Run: runShow},
		{Name: "stat", Usage: "stat <id> [--format yaml|json] | stat top [--by read|write|last_read] [--order desc|asc] [--limit n] [--status active|deleted|ceased|all] [--format yaml|json]", Run: runStat},
		{Name: "list", Usage: "list [--tag tag1,tag2] [--include-deleted] [--offset n] [--limit n] [--format yaml|json] [--sort time:asc|time:desc] [--with-stat]", Run: runList},
		{Name: "search", Usage: "search <query> [--include-deleted] [--offset n] [--limit n] [--format yaml|json] [--sort time:asc|time:desc] [--with-stat] (use | for OR; spaces/tabs and backslash escapes are not supported)", Run: runSearch},
		{Name: "update", Usage: "update <id> [--description <text>]", Run: runUpdate},
		{Name: "tag", Usage: "tag add <id> <tag> | tag remove <id> <tag>", Run: runTag},
		{Name: "move", Usage: "move <id> <new-classify...>", Run: runMove},
		{Name: "delete", Usage: "delete <id>", Run: runDelete},
		{Name: "recover", Usage: "recover <id> [--from <archive|->]", Run: runRecover},
		{Name: "gc", Usage: "gc [--dry-run] [--status creating|deleted|ceased]", Run: runGC},
		{Name: "get", Usage: "get <id> <object-file>", Run: runGet},
		{Name: "get-archive", Usage: "get-archive <id>", Run: runGetArchive},
		{Name: "put", Usage: "put <id> <dest-file> [--from <src-file|->]", Run: runPut},
		{Name: "put-archive", Usage: "put-archive <id> <archive>", Run: runPutArchive},
		{Name: "file", Usage: "file <subcommand> [arguments] (read, read-lines, read-around, read-context, read-files, write, append, exists, mkdirs, list-dirs, size, overwrite-lines, insert, delete)", Run: runFile},
		{Name: "serve", Group: "server", Usage: "serve [--addr host:port] [--token <token>] [--max-body <MB>]", Run: runServe},
		{Name: "push", Group: "server", Usage: "push <id> [--force] [--dry-run]", Run: runPush},
		{Name: "pull", Group: "server", Usage: "pull <id> [--force] [--dry-run]", Run: runPull},
		{Name: "sync", Group: "server", Usage: "sync <id> [--force] [--dry-run]", Run: runSync},
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: topsailai-data [--target local|server] <command> [arguments]")
	fmt.Fprintln(w, "       topsailai-data <command> -h     show the flags of one command")
	fmt.Fprintln(w)

	fmt.Fprintln(w, "Global options:")
	fmt.Fprintln(w, "  -t, --target <local|server>  which store to operate on (default: local)")
	fmt.Fprintln(w, "                               local   the local store under TOPSAILAI_DATA_ROOT")
	fmt.Fprintln(w, "                               server  the server named by TOPSAILAI_DATA_SERVER_URL")
	fmt.Fprintln(w, "                               Also accepted as -t=server and --target=server, and")
	fmt.Fprintln(w, "                               before or after the command name.")
	fmt.Fprintln(w, "                               serve, push, pull, and sync ignore it and always")
	fmt.Fprintln(w, "                               use the local store.")
	fmt.Fprintln(w)

	// Separate commands into regular and server groups
	commands := registeredCommands()
	var regular, server []Command
	for _, cmd := range commands {
		if cmd.Group == "server" {
			server = append(server, cmd)
		} else {
			regular = append(regular, cmd)
		}
	}

	fmt.Fprintln(w, "Commands:")
	for _, cmd := range regular {
		fmt.Fprintf(w, "  %-15s %s\n", cmd.Name, cmd.Usage)
	}

	if len(server) > 0 {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "Server Commands:")
		for _, cmd := range server {
			fmt.Fprintf(w, "  %-15s %s\n", cmd.Name, cmd.Usage)
		}
	}

	fmt.Fprintln(w)
	fmt.Fprintln(w, "Notes:")
	fmt.Fprintln(w, "  <id> is the object identifier (the object name).")
	fmt.Fprintln(w, "  <object-file> in get/put is the name of a file inside the object, not a local path.")
	fmt.Fprintln(w, "  put <id> <dest-file> reads from --from <src-file|-> or from redirected stdin.")
	fmt.Fprintln(w, "  put-archive <id> <archive> reads the archive from the positional argument (use - for stdin).")
	fmt.Fprintln(w, "  create reads initial object data from --from <path|-> or from redirected stdin.")
	fmt.Fprintln(w, "  version, -v, and --version print the build version, commit, and build date.")
	fmt.Fprintln(w, "  Run \"topsailai-data <command> -h\" to see that command's own flags.")
	fmt.Fprintln(w)

	fmt.Fprintln(w, "Environment variables:")
	for _, row := range [][2]string{
		{"TOPSAILAI_DATA_ROOT", "local store root (default: ~/.topsailai/data)"},
		{"TOPSAILAI_DATA_METADATA_ADAPTER", "metadata adapter (default: local)"},
		{"TOPSAILAI_DATA_ACTUAL_DATA_ADAPTER", "actual-data adapter (default: local)"},
		{"TOPSAILAI_DATA_READ_LOCK", "lock reads too (default: 0)"},
		{"TOPSAILAI_DATA_INCLUDE_DELETED", "list/search include deleted (default: false)"},
		{"TOPSAILAI_DATA_CEASED_RETENTION_DAYS", "ceased retention in days (default: 30)"},
		{"TOPSAILAI_DATA_TRACK_STAT", "record usage stats (default: true)"},
		{"TOPSAILAI_DATA_STAT_FLUSH", "stat flush mode, sync or async (default: sync)"},
		{"TOPSAILAI_DATA_FILE_MAX_BYTES", "file read limit in bytes (default: 30000)"},
		{"TOPSAILAI_DATA_FILE_WHITE_LIST_NO_TRUNCATE_EXT", "extensions never truncated (default: built-in)"},
		{"TOPSAILAI_DATA_LOG_LEVEL", "log level (default: INFO; not applied yet)"},
		{"TOPSAILAI_DATA_SERVER_ADDR", "serve listen address (default: 127.0.0.1:8080)"},
		{"TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES", "serve body limit in bytes (default: 32 MB)"},
		{"TOPSAILAI_DATA_SERVER_URL", "server base URL used by -t server"},
		{"TOPSAILAI_DATA_SERVER_TOKEN", "admission token; unset rejects every request"},
		{"TOPSAILAI_DATA_SERVER_USER_ID", "space id; required on a multi-space server"},
	} {
		fmt.Fprintf(w, "  %-45s %s\n", row[0], row[1])
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "  SERVER_URL, SERVER_TOKEN, and SERVER_USER_ID only describe a server;")
	fmt.Fprintln(w, "  they do not select it. Without -t server every command still operates")
	fmt.Fprintln(w, "  on the local store.")
	fmt.Fprintln(w)

	fmt.Fprintln(w, "Environment variable precedence (highest first):")
	for _, row := range [][2]string{
		{"1. the real process environment", ""},
		{"2. ./.env.local", "current working directory"},
		{"3. ./.env", "current working directory"},
		{"4. <executable dir>/.env.local", "directory of the running binary"},
		{"5. <executable dir>/.env", "directory of the running binary"},
		{"6. <store root>/.env.local", "TOPSAILAI_DATA_ROOT"},
		{"7. <store root>/.env", "TOPSAILAI_DATA_ROOT"},
		{"8. built-in defaults", ""},
	} {
		if row[1] == "" {
			fmt.Fprintf(w, "  %s\n", row[0])
			continue
		}
		fmt.Fprintf(w, "  %-30s %s\n", row[0], row[1])
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "  The first source that defines a key wins, so .env.local overrides .env")
	fmt.Fprintln(w, "  inside one directory and an earlier directory overrides a later one.")
	fmt.Fprintln(w, "  The store root is resolved after the first two locations, because a")
	fmt.Fprintln(w, "  dotenv file there may itself declare TOPSAILAI_DATA_ROOT. A directory")
	fmt.Fprintln(w, "  is read once, and a symlinked binary resolves to its real directory.")
}

// PrintCommandUsage writes the help of one command. Every command help repeats
// the global options, because a reader who runs "topsailai-data list -h" must
// be able to discover -t/--target without going back to the top-level help.
// localOnly marks a command that always uses the local store: its help states
// that the flag has no effect instead of advertising it.
func PrintCommandUsage(w io.Writer, usage string, localOnly bool) {
	fmt.Fprintf(w, "Usage: topsailai-data %s\n", usage)
	if localOnly {
		fmt.Fprintln(w)
		fmt.Fprintln(w, "This command always uses the local store; -t/--target has no effect.")
		return
	}
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Global options:")
	fmt.Fprintln(w, "  -t, --target <local|server>  which store to operate on (default: local)")
	fmt.Fprintln(w, "                               local   the local store under TOPSAILAI_DATA_ROOT")
	fmt.Fprintln(w, "                               server  the server named by TOPSAILAI_DATA_SERVER_URL")
	fmt.Fprintln(w, "                               Also accepted as -t=server and --target=server, and")
	fmt.Fprintln(w, "                               before or after the command name.")
}

// printCommandUsage writes the help of one registered command.
func printCommandUsage(w io.Writer, cmd Command) {
	PrintCommandUsage(w, cmd.Usage, cmd.Group == "server")
}

// HelpRequested reports whether args ask for help, ignoring the leading command
// or flag. It lets a caller that answers a command before the dispatcher runs,
// such as the version query, honour -h instead of parsing it as a flag error.
func HelpRequested(args []string) bool {
	for _, a := range args[1:] {
		if a == "-h" || a == "--help" {
			return true
		}
	}
	return false
}

// newFlagSet creates a flag set with common settings for a subcommand.
func newFlagSet(name string) *pflag.FlagSet {
	fs := pflag.NewFlagSet(name, pflag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	return fs
}

// splitList splits a comma-separated list and trims whitespace from each item.
func splitList(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// requireArgs returns an error if the number of arguments is outside the
// expected range. min and max are inclusive; use -1 for max to allow unlimited.
func requireArgs(args []string, min, max int) error {
	if len(args) < min {
		return fmt.Errorf("expected at least %d argument(s), got %d", min, len(args))
	}
	if max >= 0 && len(args) > max {
		return fmt.Errorf("expected at most %d argument(s), got %d", max, len(args))
	}
	return nil
}
