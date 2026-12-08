// topsailai-data is the command-line interface for the topsailai_data object
// storage system. It loads configuration from environment variables, initializes
// the configured metadata and actual-data adapters, and dispatches user
// commands through the cli package.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/cli"
	"github.com/topsailai/topsailai_data/pkg/config"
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
	newRemoteBackend func(string, string, string) backend.Backend
	runCLI           func(context.Context, backend.Backend, []string) error
}

func realDependencies() dependencies {
	return dependencies{
		loadConfig:       config.Load,
		newManager:       manager.New,
		newBackend:       backend.NewLocalBackend,
		newRemoteBackend: backend.NewHTTPBackend,
		runCLI:           cli.Run,
	}
}

// localOnlyCommands must always run against the local store even when remote
// mode is configured. "serve" exposes the local store, and push, pull, and sync
// treat the local store as one side of the transfer while reaching the peer
// through TOPSAILAI_DATA_SERVER_URL themselves. Routing them through the HTTP
// backend would make them compare the remote store with itself.
var localOnlyCommands = map[string]bool{
	"serve": true,
	"push":  true,
	"pull":  true,
	"sync":  true,
}

// selectBackend applies the configured backend selection rule: when
// TOPSAILAI_DATA_SERVER_URL is set, commands operate on the remote server
// through the HTTP backend; otherwise, and for local-only commands, the local
// backend is used.
func selectBackend(args []string, local backend.Backend, newRemote func(string, string, string) backend.Backend) backend.Backend {
	if len(args) == 0 || newRemote == nil || localOnlyCommands[args[0]] {
		return local
	}
	serverURL := os.Getenv("TOPSAILAI_DATA_SERVER_URL")
	if serverURL == "" {
		return local
	}
	return newRemote(serverURL, os.Getenv("TOPSAILAI_DATA_SERVER_TOKEN"), os.Getenv("TOPSAILAI_DATA_SERVER_USER_ID"))
}

// run loads configuration, initializes the manager, and dispatches the CLI.
// It returns an exit code (0 for success, 1 for any error) so that both main()
// and unit tests can observe outcomes directly.
//
// A version request is answered before configuration loading, so querying the
// build version never fails because of a broken store configuration.
func run(args []string, deps dependencies) int {
	if cli.VersionRequest(args) {
		if err := cli.PrintVersion(os.Stdout, args); err != nil {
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

	b := selectBackend(args, deps.newBackend(mgr), deps.newRemoteBackend)
	if err := deps.runCLI(context.Background(), b, args); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		return 1
	}
	return 0
}
