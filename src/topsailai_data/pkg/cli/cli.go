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
			// The "file" and "git" groups own their own -h handling, because each
			// of their subcommands has different flags. Intercepting -h here
			// would print the group usage for "file read -h" and hide read's
			// own flags.
			if cmd.Name != "file" && cmd.Name != "git" {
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
		searchContentCommand(),
		catContentCommand(),
		{Name: "update", Usage: "update <id> [--description <text>]", Run: runUpdate},
		{Name: "tag", Usage: "tag add <id> <tag> | tag remove <id> <tag>", Run: runTag},
		{Name: "move", Usage: "move <id> <new-classify...>", Run: runMove},
		{Name: "delete", Usage: "delete <id>", Run: runDelete},
		{Name: "recover", Usage: "recover <id> [--from <archive|->]", Run: runRecover},
		{Name: "gc", Usage: "gc [--dry-run] [--status creating|deleted|ceased]", Run: runGC},
		{Name: "get", Usage: "get <id> <object-file> [--out <local-path|->]", Details: []string{
			"Write one file from an object's actual data to standard output or a",
			"local file.",
			"",
			"The second argument is the file name INSIDE the object, not a local",
			"path to save to. Text content is written to stdout by default, so a",
			"redirect still produces a copy, or name the destination with --out:",
			"",
			"  topsailai-data get <id> <id>.md > ./local-file.md",
			"  topsailai-data get <id> <id>.md --out ./local-file.md",
			"",
			"  <id>        the object id, for example project--acme--billing",
			"  <id>.md     the file inside that object, for example",
			"              project--acme--billing.md",
			"  ./local-file.md   where the output is written; with --out the CLI",
			"                    writes it through a temporary file and renames it",
			"                    into place, so a failure leaves an existing file",
			"                    untouched",
			"",
			"  --out <path|->   local file to write the content to; - or omitted",
			"                   writes text content to stdout",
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
			"Binary content requires --out. It is refused on the stdout path,",
			"whether stdout is a terminal, a pipe, or a redirect: printing raw",
			"bytes floods a terminal and reports success while handing the caller",
			"unreadable data. The refusal names --out. Text content is unaffected",
			"and streams to stdout unchanged.",
		}, Run: runGet},
		{Name: "get-archive", Usage: "get-archive <id> [--out <local-path|->]", Details: []string{
			"Write the object's actual data as a tar archive to a local file.",
			"",
			"  --out <path|->   local file to write the archive to",
			"",
			"The archive is a tar stream, so it is binary by nature and cannot be",
			"written to stdout. --out is required; it always has to name a local",
			"file (or - explicitly, which is refused for binary content).",
		}, Run: runGetArchive},
		{Name: "put", Usage: "put <id> <dest-file> [--from <src-file|->] [--force]", Details: []string{
			"Create one file inside an object. An existing destination is refused and",
			"left unchanged unless --force is explicit.",
		}, Run: runPut},
		{Name: "put-archive", Usage: "put-archive <id> <archive>", Run: runPutArchive},
		{Name: "encrypt", Usage: "encrypt <output.enc> [--from <path|->] [--text <text>] [--object <id>] [--cipher xchacha20-poly1305|aes-256-gcm] [--key-file <path>] [--force]", Details: []string{
			"Encrypt one file or text into a standalone binary .enc file.",
			"",
			"Flags:",
			"  --from <path|->      local file to encrypt; - reads stdin",
			"  --text <text>        literal text to encrypt (prefer --from - for secrets)",
			"  --object <id>        write the encrypted file into this object instead of",
			"                       a local path; the target must end with .enc",
			"  --cipher <name>      AEAD cipher: xchacha20-poly1305 (default) or",
			"                       aes-256-gcm",
			"  --key-file <path>    read the passphrase from this owner-only (0600) file",
			"                       instead of prompting",
			"  --force              overwrite an existing target; without it an existing",
			"                       local file or object file is refused",
			"",
			"Without --object the output is a local path. With --object the output",
			"is a file path inside that object and must end with .enc; the object's",
			"Markdown, metadata, tags, and lifecycle are unchanged.",
			"",
			"The passphrase is read from the terminal without echo, or from an",
			"owner-only (0600) --key-file. It is never accepted in an argument or",
			"environment variable and is never logged. When stdin carries the",
			"plaintext (--from -) the prompt reads the controlling terminal, so the",
			"two streams do not collide.",
			"",
			"Use --from - to read sensitive text from stdin instead of --text, so",
			"the text does not appear in process arguments or shell history.",
			"",
			"Examples:",
			"  topsailai-data encrypt secret.enc --from notes.txt",
			"  printf 'token' | topsailai-data encrypt secret.enc --from -",
			"  topsailai-data encrypt key.enc --object demo --from key.txt",
			"  topsailai-data encrypt secret.enc --from notes.txt --cipher aes-256-gcm --key-file key",
		}, Run: runEncrypt},
		{Name: "decrypt", Usage: "decrypt <input.enc> [--object <id>] [--out <local-path|->] [--key-file <path>]", Details: []string{
			"Decrypt one .enc file and write the verified plaintext.",
			"",
			"Flags:",
			"  --object <id>        read the encrypted file from this object instead of",
			"                       a local path",
			"  --out <path|->       local file to write plaintext to; - or omitted",
			"                       writes to stdout",
			"  --key-file <path>    read the passphrase from this owner-only (0600) file",
			"                       instead of prompting",
			"",
			"Without --object the input is a local path. With --object the input is",
			"a file path inside that object. Without --out text plaintext goes to",
			"stdout; with --out it is written to that local path through a temporary",
			"file, so a wrong passphrase or corrupt input leaves an existing file",
			"untouched. Output to stdout is staged until the whole container is verified,",
			"so trailing bytes never leave partial output behind.",
			"",
			"Binary plaintext requires --out: it is refused on the stdout path,",
			"whether stdout is a terminal, a pipe, or a redirect.",
			"",
			"A wrong passphrase and modified ciphertext return the same error.",
			"",
			"Examples:",
			"  topsailai-data decrypt secret.enc",
			"  topsailai-data decrypt secret.enc --out notes.txt",
			"  topsailai-data decrypt key.enc --object demo --out key.txt",
			"  topsailai-data decrypt secret.enc --key-file key | wc -c",
		}, Run: runDecrypt},
		{Name: "file", Usage: "file <subcommand> [arguments] (read, read-lines, read-around, read-context, read-files, write, append, exists, mkdirs, list-dirs, list, size, mv, overwrite-lines, insert, delete)", Run: runFile},
		{Name: "git", Group: "local", Usage: "git <subcommand> [arguments] (commit, log, status, diff, show, tree, cat)", Details: []string{
			"Operate on the store's local Git audit repository.",
			"",
			"Subcommands:",
			"  commit -m <message> [--path p] [--object id]  commit selected or all pending changes",
			"  log [--limit n] [--path p]     commit history, newest first",
			"  status                         store-scoped working-tree status",
			"  diff [<from>] [<to>] [--path p]  changes between revisions or the working tree",
			"  show <rev>                     one commit and the files it changed",
			"  tree <rev> [path]              files recorded in a commit",
			"  cat <rev> <path> [--object <id>] [--out <path|->]  one file at a commit",
			"",
			"The git group never creates a repository: enable",
			"TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT or run the store inside an existing",
			"Git repository. Every path is relative to the store root and every query",
			"is store-scoped, even when the store sits inside a containing repository.",
			"",
			"Output follows the CLI convention: --format yaml|json (default yaml), and",
			"--json as the structured switch that wins over --format.",
		}, Run: runGit},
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
			"  the whole payload archive, the description, the tags, and the",
			"  classify path.",
			"",
			"What is NOT transferred:",
			"  the usage statistics and CreatedAt. The destination is created at",
			"  transfer time, so its time prefix differs from the source one, but",
			"  the classify directories are preserved, so a local object at",
			"  2026/1209/1546/work/2026/x becomes 2026/1209/0746/work/2026/x on the",
			"  server. When the object already exists there the push updates it in",
			"  place and its path is kept.",
			"",
			"Conflict rule:",
			"  the push is refused when the remote copy is newer than the local one.",
			"  --force overrides that refusal and overwrites the remote copy.",
			"  When both timestamps are exactly equal the push is skipped with",
			"  \"object <id> is up to date on remote server\" and exits 0; --force",
			"  pushes anyway.",
			"  The destination receives the source UpdatedAt, so an immediate second",
			"  push on an unchanged object is a no-op rather than a refusal.",
			"",
			"Scope:",
			"  exactly one object id per call; there is no bulk mode and no --all.",
			"  The payload archive, the description, and the tags are published in",
			"  one transfer guarded by the remote UpdatedAt the decision was made",
			"  against. A concurrent change makes the server refuse with 409, and",
			"  the push re-reads and decides again, up to a bounded number of",
			"  attempts, so two concurrent pushes never mix one side's payload",
			"  with the other side's description or tags.",
			"",
			"--dry-run prints the decision without changing either side.",
		}, Run: runPush},
		{Name: "pull", Group: "server", Usage: "pull <id> [--force] [--dry-run]", Details: []string{
			"Copy one object from the server named by TOPSAILAI_DATA_SERVER_URL into",
			"the local store.",
			"",
			"What is transferred:",
			"  the whole payload archive, the description, the tags, and the",
			"  classify path.",
			"",
			"What is NOT transferred:",
			"  the usage statistics and CreatedAt. The local copy is created at",
			"  transfer time, so its time prefix differs from the remote one, but",
			"  the classify directories are preserved. When the object already",
			"  exists locally the pull updates it in place and its path is kept.",
			"",
			"Conflict rule:",
			"  the pull happens only when the remote copy is newer than the local one.",
			"  When the local copy is newer the pull is refused with",
			"  \"local is newer than remote\"; --force overrides that refusal and",
			"  overwrites the newer local copy with the remote one.",
			"  When both timestamps are exactly equal the pull is skipped with",
			"  \"object <id> is up to date locally\" and exits 0; --force pulls",
			"  anyway.",
			"  The destination receives the source UpdatedAt, so an immediate second",
			"  pull on an unchanged object is a no-op rather than a refusal.",
			"",
			"Scope:",
			"  exactly one object id per call; there is no bulk mode and no --all.",
			"  The payload archive, the description, and the tags are published in",
			"  one transfer guarded by the local UpdatedAt the decision was made",
			"  against. A concurrent change makes the destination refuse with 409,",
			"  and the pull re-reads and decides again, up to a bounded number of",
			"  attempts, so two concurrent pulls never mix one side's payload",
			"  with the other side's description or tags.",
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
			"  When both timestamps are exactly equal the content decides: the",
			"  description, the tag set, and the payload are compared, and a",
			"  difference pushes the local copy to the server. Only when the",
			"  content also matches does sync print \"already synchronized\" and",
			"  change nothing. --force pushes in that case too.",
			"",
			"  Repeated sync is idempotent: the destination receives the source",
			"  UpdatedAt and content, so a second sync on an unchanged object",
			"  prints \"already synchronized\" and changes nothing.",
			"",
			"What is transferred:",
			"  the whole payload archive, the description, the tags, and the",
			"  classify path. Neither the usage statistics nor CreatedAt are",
			"  carried, so the destination time prefix differs from the source one.",
			"",
			"Scope:",
			"  exactly one object id per call; there is no bulk mode and no --all.",
			"  The payload archive, the description, and the tags are published in",
			"  one transfer guarded by the destination UpdatedAt the decision was",
			"  made against. A concurrent change makes the destination refuse with",
			"  409, and the sync re-reads and decides again, up to a bounded number",
			"  of attempts, so two concurrent syncs never mix one side's payload",
			"  with the other side's description or tags.",
			"",
			"--dry-run prints the decision without changing either side.",
		}, Run: runSync},
	}
}

func printUsage(w io.Writer) {
	fmt.Fprintln(w, "Usage: topsailai-data [--target local|server] [--cloud-only] <command> [arguments]")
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
	fmt.Fprintln(w, "      --cloud-only             disable the local store and use only the server")
	fmt.Fprintln(w, "                               (default: off; also TOPSAILAI_DATA_CLOUD_ONLY)")
	fmt.Fprintln(w, "                               With it the target defaults to server, so -t is")
	fmt.Fprintln(w, "                               not needed, and -t local is refused.")
	fmt.Fprintln(w, "                               serve, push, pull, and sync need the local store")
	fmt.Fprintln(w, "                               and are refused.")
	fmt.Fprintln(w)

	// Separate commands into regular and server groups. A command in the
	// "local" group is listed with the regular commands because it is not a
	// server command, but its help states that the target flag has no effect.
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
	fmt.Fprintln(w, "  push, pull, and sync transfer the complete payload archive, description, tags,")
	fmt.Fprintln(w, "  and classify path; usage statistics and CreatedAt are not transferred.")
	fmt.Fprintln(w, "  Run \"topsailai-data <command> -h\" to see that command's own flags.")
	fmt.Fprintln(w)

	fmt.Fprintln(w, "Environment variables:")
	for _, row := range [][2]string{
		{"TOPSAILAI_DATA_ROOT", "local store root (default: ~/.topsailai/data)"},
		{"TOPSAILAI_DATA_CLOUD_ONLY", "disable the local store, use only the server (default: false)"},
		{"TOPSAILAI_DATA_METADATA_ADAPTER", "metadata adapter (default: local)"},
		{"TOPSAILAI_DATA_ACTUAL_DATA_ADAPTER", "actual-data adapter (default: local)"},
		{"TOPSAILAI_DATA_READ_LOCK", "lock reads too (default: 0)"},
		{"TOPSAILAI_DATA_INCLUDE_DELETED", "list/search include deleted (default: false)"},
		{"TOPSAILAI_DATA_CEASED_RETENTION_DAYS", "ceased retention in days (default: 30)"},
		{"TOPSAILAI_DATA_TRACK_STAT", "record usage stats (default: true)"},
		{"TOPSAILAI_DATA_STAT_FLUSH", "stat flush mode, sync or async (default: sync)"},
		{"TOPSAILAI_DATA_FILE_MAX_BYTES", "file read limit in bytes (default: 30000)"},
		{"TOPSAILAI_DATA_SEARCH_CONTENT_MAX_BYTES", "search-content output bytes (default: 65536)"},
		{"TOPSAILAI_DATA_FILE_WHITE_LIST_NO_TRUNCATE_EXT", "extensions never truncated (default: built-in)"},
		{"TOPSAILAI_DATA_LOG_LEVEL", "log level (default: INFO; not applied yet)"},
		{"TOPSAILAI_DATA_SERVER_ADDR", "serve listen address (default: 127.0.0.1:8080)"},
		{"TOPSAILAI_DATA_HTTP_TIMEOUT", "client request timeout (default: 5m)"},
		{"TOPSAILAI_DATA_SERVER_READ_TIMEOUT", "serve request read timeout (default: 5m)"},
		{"TOPSAILAI_DATA_SERVER_WRITE_TIMEOUT", "serve response write timeout (default: 5m)"},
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
	fmt.Fprintln(w, "  CLOUD_ONLY disables the local store, so every command uses the server and")
	fmt.Fprintln(w, "  -t is not needed; -t local is refused, and TOPSAILAI_DATA_ROOT is ignored.")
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
	if cmd.Group == "server" || cmd.Group == "local" {
		fmt.Fprintln(w, "This command always uses the local store; -t/--target has no effect.")
		return
	}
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
