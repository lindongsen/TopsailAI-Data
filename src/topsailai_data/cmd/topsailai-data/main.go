// topsailai-data is the command-line interface for the topsailai_data object
// storage system. It loads configuration from environment variables, initializes
// the configured metadata and actual-data adapters, and dispatches user
// commands through the cli package.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/cli"
	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/gitstore"
	"github.com/topsailai/topsailai_data/pkg/manager"
)

// osExit is a variable so tests can replace os.Exit when calling main().
var osExit = os.Exit

func main() {
	osExit(run(os.Args[1:], realDependencies()))
}

// dependencies holds the injectable collaborators used by run().
// Tests replace these with stubs or fakes to exercise error paths without
// building a real manager.
type dependencies struct {
	loadConfig       func() (*config.Config, error)
	newManager       func(*config.Config) (*manager.Manager, error)
	newBackend       func(*manager.Manager) backend.Backend
	newRemoteBackend func(string, string, string, *config.Config) backend.Backend
	ensureGit        func(context.Context, string, bool) (*gitstore.Repository, error)
	runCLI           func(context.Context, backend.Backend, []string) error
}

func realDependencies() dependencies {
	return dependencies{
		loadConfig:       config.Load,
		newManager:       manager.New,
		newBackend:       backend.NewLocalBackend,
		newRemoteBackend: backend.NewHTTPBackendWithConfig,
		ensureGit:        gitstore.Ensure,
		runCLI:           cli.Run,
	}
}

// Target values accepted by the -t/--target flag.
const (
	targetLocal  = "local"
	targetServer = "server"
)

// localOnlyCommands must always run against the local store even when -t server
// is requested. "serve" exposes the local store, and push, pull, and sync treat
// the local store as one side of the transfer while reaching the peer through
// TOPSAILAI_DATA_SERVER_URL themselves. Routing them through the HTTP backend
// would make them compare the remote store with itself.
var localOnlyCommands = map[string]bool{
	"serve": true,
	"push":  true,
	"pull":  true,
	"sync":  true,
}

// forceSuccessfulAudit reports whether a successful store command should check
// for pending local changes even when it did not call a mutating backend method.
// This makes ordinary CLI use a periodic audit opportunity. Dry runs never
// create audit commits. The check only runs when the automatic audit switch is
// on, because the flush function is installed only then.
func forceSuccessfulAudit(args []string) bool {
	if len(args) == 0 {
		return false
	}
	for _, arg := range args[1:] {
		if arg == "--dry-run" {
			return false
		}
	}
	return true
}

// parseTarget extracts the -t/--target flag from args and returns the selected
// target together with the remaining arguments. The flag is removed so the CLI
// dispatcher never sees an option it does not define. The default target is
// "local": configuring TOPSAILAI_DATA_SERVER_* only describes the server, it
// does not select it.
func parseTarget(args []string) (string, []string, error) {
	target := targetLocal
	rest := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		var value string
		switch {
		case arg == "-t" || arg == "--target":
			if i+1 >= len(args) {
				return "", nil, fmt.Errorf("-t/--target requires a value: %s or %s", targetLocal, targetServer)
			}
			i++
			value = args[i]
		case strings.HasPrefix(arg, "--target="):
			value = strings.TrimPrefix(arg, "--target=")
		case strings.HasPrefix(arg, "-t="):
			value = strings.TrimPrefix(arg, "-t=")
		default:
			rest = append(rest, arg)
			continue
		}
		if value != targetLocal && value != targetServer {
			return "", nil, fmt.Errorf("invalid -t/--target %q: must be %s or %s", value, targetLocal, targetServer)
		}
		target = value
	}
	return target, rest, nil
}

// selectBackend applies the backend selection rule: -t server operates on the
// remote server through the HTTP backend, while the default -t local and every
// local-only command use the local backend. Selecting the server without
// TOPSAILAI_DATA_SERVER_URL is an error rather than a silent fallback, because a
// command that believes it writes to the server must never write locally.
func selectBackend(target string, args []string, local backend.Backend, newRemote func(string, string, string, *config.Config) backend.Backend) (backend.Backend, error) {
	if target != targetServer || len(args) == 0 || newRemote == nil || localOnlyCommands[args[0]] {
		return local, nil
	}
	serverURL := os.Getenv("TOPSAILAI_DATA_SERVER_URL")
	if serverURL == "" {
		return nil, fmt.Errorf("-t server requires TOPSAILAI_DATA_SERVER_URL to be set")
	}
	return newRemote(serverURL, os.Getenv("TOPSAILAI_DATA_SERVER_TOKEN"), os.Getenv("TOPSAILAI_DATA_SERVER_USER_ID"), local.Config()), nil
}

// localFileOnlyCommand reports whether args run encrypt or decrypt against
// local paths only, so the command needs neither configuration nor a store.
// A help request also qualifies: printing help must not create a store.
func localFileOnlyCommand(args []string) bool {
	if len(args) == 0 || (args[0] != "encrypt" && args[0] != "decrypt") {
		return false
	}
	if cli.HelpRequested(args) {
		return true
	}
	for _, arg := range args[1:] {
		if arg == "--" {
			break
		}
		if arg == "--object" || strings.HasPrefix(arg, "--object=") {
			return false
		}
	}
	return true
}

// run loads configuration, initializes the manager, and dispatches the CLI.
// It returns an exit code (0 for success, 1 for any error) so that both main()
// and unit tests can observe outcomes directly.
//
// A version request is answered before configuration loading, so querying the
// build version never fails because of a broken store configuration. A local
// encrypt or decrypt is dispatched the same way, because it touches only the
// named local files and must not create or lock a store.
func run(args []string, deps dependencies) int {
	target, args, err := parseTarget(args)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if cli.VersionRequest(args) {
		// A version help request must not reach PrintVersion: pflag reports
		// "help requested" as an error, so "version -h" would exit 1 and print
		// only pflag's own flag list without the global options.
		if cli.HelpRequested(args) {
			cli.PrintCommandUsage(os.Stdout, cli.Command{Name: "version", Usage: "version [--format text|yaml|json]"})
			return 0
		}
		if err := cli.PrintVersion(os.Stdout, args); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}
	if target == targetLocal && localFileOnlyCommand(args) {
		if err := deps.runCLI(context.Background(), nil, args); err != nil {
			fmt.Fprintf(os.Stderr, "error: %v\n", err)
			return 1
		}
		return 0
	}

	cfg, err := deps.loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: load configuration: %v\n", err)
		return 1
	}

	mgr, err := deps.newManager(cfg)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: initialize manager: %v\n", err)
		return 1
	}
	defer func() {
		_ = mgr.Close()
	}()
	ctx := context.Background()
	local := deps.newBackend(mgr)
	var flushAudit func(context.Context, bool)
	// Automatic Git audit commits are opt-in. When the switch is off the store
	// is never initialized as a repository and no audit wrapper is installed,
	// so a command cannot create a commit or a .gitignore on its own.
	if cfg.GitAuditAutoCommit && deps.ensureGit != nil && (target == targetLocal || (len(args) > 0 && localOnlyCommands[args[0]])) {
		repository, gitErr := deps.ensureGit(ctx, mgr.Root(), false)
		if gitErr != nil {
			fmt.Fprintf(os.Stderr, "error: initialize store Git audit: %v\n", gitErr)
			return 1
		}
		local, flushAudit = backend.NewDeferredAuditedBackend(local, repository)
	}
	b, err := selectBackend(target, args, local, deps.newRemoteBackend)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if err := deps.runCLI(ctx, b, args); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	if flushAudit != nil {
		flushAudit(ctx, forceSuccessfulAudit(args))
	}
	return 0
}
