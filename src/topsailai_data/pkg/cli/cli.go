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
	// Details holds optional paragraphs printed after the usage line. It exists
	// for commands whose behaviour cannot be expressed in one usage line, such
	// as push, pull, and sync, where the transfer scope and the meaning of
	// --force must be stated explicitly. An empty string renders a blank line.
	Details []string
	Run     func(ctx context.Context, b backend.Backend, args []string) error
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
		{Name: "get", Usage: "get <id> <object-file>", Details: []string{
			"Write one file from an object's actual data to standard output.",
			"",
			"The second argument is the file name INSIDE the object, not a local",
			"path to save to. The content is written to stdout, so redirect it",
			"yourself when you want a local copy:",
			"",
			"  topsailai-data get <id> <id>.md > ./local-file.md",
			"",
			"  <id>        the object id, for example project--qrew--skill-hub",
			"  <id>.md     the file inside that object, for example",
			"              project--qrew--skill-hub.md",
			"  ./local-file.md   where your shell writes the output; the CLI never",
			"                    creates or names a local file",
			"",
			"A local path in the second argument is not a destination. A relative",
			"path such as ./local.md is looked up as a file inside the object and",
			"fails with \"object not found: file \"./local.md\"\"; an absolute path",
			"fails with \"filename must be relative\". When the name happens to",
			"match a file inside the object, the command succeeds and prints that",
			"file, which is not the file you meant.",
			"",
			"Use `file read <path> --object <id>` to read a file inside an object",
			"without touching stdout, and `get-archive <id>` to export the whole",
			"payload as a tar stream.",
			"",
			"Raw bytes are preserved, so binary files survive a redirect intact.",
			"Writing binary data to an interactive terminal prints unreadable",
			"bytes and can leave the terminal in a broken state, so redirect",
			"binary output to a file.",
		}, Run: runGet},
		{Name: "get-archive", Usage: "get-archive <id>", Run: runGetArchive},
		{Name: "put", Usage: "put <id> <dest-file> [--from <src-file|->]", Run: runPut},
		{Name: "put-archive", Usage: "put-archive <id> <archive>", Run: runPutArchive},
		{Name: "file", Usage: "file <subcommand> [arguments] (read, read-lines, read-around, read-context, read-files, write, append, exists, mkdirs, list-dirs, size, overwrite-lines, insert, delete)", Run: runFile},
		{Name: "serve", Group: "server", Usage: "serve [--addr host:port] [--token <token>] [--max-body <MB>]", Details: []string{
			"Start the HTTP server that exposes the local store to remote clients.",
			"",
			"Defaults come from the environment: TOPSAILAI_DATA_SERVER_ADDR,",
			"TOPSAILAI_DATA_SERVER_TOKEN, and TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES.",
			"An explicit flag overrides its environment default. An empty token",
			"rejects every request, so a server started without a token is not open.",
			"",
			"On a multi-space server each caller's x-external-user-id header selects",
			"an isolated store under {root}/spaces/{user-id}.",
		}, Run: runServe},
		{Name: "push", Group: "server", Usage: "push <id> [--force] [--dry-run]", Details: []string{
			"Copy one local object to the server named by TOPSAILAI_DATA_SERVER_URL.",
			"",
			"What is transferred:",
			"  the mandatory <id>.md file, the description, and the tags.",
			"",
			"What is NOT transferred:",
			"  every other file and subfolder inside the object, the classify path,",
			"  the usage statistics, and CreatedAt. When the object is missing on",
			"  the server it is created under a fresh time prefix with no classify",
			"  directories, so a local object at 2026/1209/1546/work/2026/x becomes",
			"  2026/1209/0746/x on the server. When it already exists there the push",
			"  updates it in place and its path is kept. The command reports success",
			"  either way, so verify the remote path when the classify path matters.",
			"",
			"Conflict rule:",
			"  the push is refused when the remote copy is newer than the local one.",
			"  --force overrides that refusal and overwrites the remote copy.",
			"  When both timestamps are exactly equal the push is skipped with",
			"  \"object <id> is up to date on remote server\" and exits 0; --force",
			"  pushes anyway.",
			"  A successful push makes the remote copy newer, so an immediate second",
			"  push fails with \"remote is newer than local\"; pass --force to repeat.",
			"",
			"Scope:",
			"  exactly one object id per call; there is no bulk mode and no --all.",
			"  The marker file, the description, and the tags are written in",
			"  sequence, so a failure part-way leaves a partial update rather than",
			"  rolling back.",
			"",
			"--dry-run prints the decision without changing either side.",
		}, Run: runPush},
		{Name: "pull", Group: "server", Usage: "pull <id> [--force] [--dry-run]", Details: []string{
			"Copy one object from the server named by TOPSAILAI_DATA_SERVER_URL into",
			"the local store.",
			"",
			"What is transferred:",
			"  the mandatory <id>.md file, the description, and the tags.",
			"",
			"What is NOT transferred:",
			"  every other file and subfolder inside the object, the classify path,",
			"  the usage statistics, and CreatedAt. When the object is missing",
			"  locally it is created under a fresh time prefix with no classify",
			"  directories, so the local path differs from the remote one. When it",
			"  already exists locally the pull updates it in place and its path is",
			"  kept. The command reports success either way, so verify the local",
			"  path when the classify path matters.",
			"",
			"Conflict rule:",
			"  the pull happens only when the remote copy is newer than the local one.",
			"  When the local copy is newer or the timestamps are equal, the command",
			"  prints \"object <id> is up to date locally\" and changes nothing; it",
			"  does not fail. --force overrides that no-op and pulls anyway, which",
			"  overwrites the newer local copy with the remote one.",
			"",
			"Scope:",
			"  exactly one object id per call; there is no bulk mode and no --all.",
			"  The marker file, the description, and the tags are written in",
			"  sequence, so a failure part-way leaves a partial update rather than",
			"  rolling back.",
			"",
			"--dry-run prints the decision without changing either side.",
		}, Run: runPull},
		{Name: "sync", Group: "server", Usage: "sync <id> [--force] [--dry-run]", Details: []string{
			"Reconcile one object between the local store and the server named by",
			"TOPSAILAI_DATA_SERVER_URL.",
			"",
			"Direction rule:",
			"  the newer UpdatedAt always wins. Local newer pushes, remote newer",
			"  pulls, and an object that exists on only one side is copied to the",
			"  other. --force does NOT change this: it never overwrites the newer",
			"  side with the older one.",
			"",
			"  --force applies only when both timestamps are exactly equal, where it",
			"  pushes the local copy to the server. Without --force that case prints",
			"  \"already synchronized\" and changes nothing.",
			"",
			"  Repeated sync is not idempotent: every transfer bumps the destination",
			"  UpdatedAt, so a second sync on an unchanged object transfers again in",
			"  the opposite direction. Run it once per intended change.",
			"",
			"What is transferred:",
			"  the mandatory <id>.md file, the description, and the tags. Every other",
			"  file and subfolder inside the object is left behind, the classify path",
			"  is not preserved on a newly created copy, and neither the usage",
			"  statistics nor CreatedAt are carried.",
			"",
			"Scope:",
			"  exactly one object id per call; there is no bulk mode and no --all.",
			"  The marker file, the description, and the tags are written in",
			"  sequence, so a failure part-way leaves a partial update rather than",
			"  rolling back.",
			"",
			"--dry-run prints the decision without changing either side.",
		}, Run: runSync},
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
	fmt.Fprintln(w, "  push, pull, and sync transfer only <id>.md, the description, and the tags;")
	fmt.Fprintln(w, "  other files, subfolders, and the classify path are not transferred.")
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
// A command in the "server" group always uses the local store, so its help
// states that the flag has no effect instead of advertising it.
//
// The command's Details paragraphs are printed between the usage line and the
// global options. They exist because a usage line cannot express behaviour that
// a caller must know before running the command, such as which data a transfer
// moves and what --force actually overrides.
func PrintCommandUsage(w io.Writer, cmd Command) {
	fmt.Fprintf(w, "Usage: topsailai-data %s\n", cmd.Usage)
	for _, para := range cmd.Details {
		if para == "" {
			fmt.Fprintln(w)
			continue
		}
		fmt.Fprintln(w, para)
	}
	fmt.Fprintln(w)
	if cmd.Group == "server" {
		fmt.Fprintln(w, "This command always uses the local store; -t/--target has no effect.")
		return
	}
	fmt.Fprintln(w, "Global options:")
	fmt.Fprintln(w, "  -t, --target <local|server>  which store to operate on (default: local)")
	fmt.Fprintln(w, "                               local   the local store under TOPSAILAI_DATA_ROOT")
	fmt.Fprintln(w, "                               server  the server named by TOPSAILAI_DATA_SERVER_URL")
	fmt.Fprintln(w, "                               Also accepted as -t=server and --target=server, and")
	fmt.Fprintln(w, "                               before or after the command name.")
}

// printCommandUsage writes the help of one registered command.
func printCommandUsage(w io.Writer, cmd Command) {
	PrintCommandUsage(w, cmd)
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
