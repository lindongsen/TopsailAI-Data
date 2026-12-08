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
		return PrintVersion(os.Stdout, args)
	}

	commands := registeredCommands()
	for _, cmd := range commands {
		if cmd.Name == name {
			for _, a := range args[1:] {
				if a == "-h" || a == "--help" {
					fmt.Fprintf(os.Stdout, "Usage: topsailai-data %s\n", cmd.Usage)
					return nil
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
	fmt.Fprintln(w, "Usage: topsailai-data <command> [arguments]")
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
	fmt.Fprintln(w, "  version or --version prints the build version, commit, and build date.")
	fmt.Fprintln(w)
	fmt.Fprintln(w, "Environment variables:")
	fmt.Fprintln(w, "  TOPSAILAI_DATA_ROOT                  root directory for local storage")
	fmt.Fprintln(w, "  TOPSAILAI_DATA_METADATA_ADAPTER      metadata adapter name (default: local)")
	fmt.Fprintln(w, "  TOPSAILAI_DATA_ACTUAL_DATA_ADAPTER   actual-data adapter name (default: local)")
	fmt.Fprintln(w, "  TOPSAILAI_DATA_READ_LOCK             acquire locks on read operations (default: 0)")
	fmt.Fprintln(w, "  TOPSAILAI_DATA_INCLUDE_DELETED       include deleted/ceased in list/search (default: false)")
	fmt.Fprintln(w, "  TOPSAILAI_DATA_CEASED_RETENTION_DAYS retention for ceased metadata (default: 30)")
	fmt.Fprintln(w, "  TOPSAILAI_DATA_LOG_LEVEL             log level (default: INFO)")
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
