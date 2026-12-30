package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/gitstore"
	"github.com/topsailai/topsailai_data/pkg/manager"
)

// cloudOnlyConfig returns a minimal cloud-only configuration for selection tests.
func cloudOnlyConfig() *config.Config {
	return &config.Config{
		CloudOnly:           true,
		MetadataAdapter:     "local",
		ActualDataAdapter:   "local",
		CeasedRetentionDays: config.DefaultCeasedRetentionDays,
		StatFlush:           config.DefaultStatFlush,
	}
}

// TestCloudOnlyBackendSelectsServerWithoutTarget verifies that cloud-only mode
// reaches the server with no -t flag, because the cloud is the only store.
func TestCloudOnlyBackendSelectsServerWithoutTarget(t *testing.T) {
	remote := &stubBackend{name: "remote"}
	var gotURL, gotToken, gotUserID string
	var gotConfig *config.Config
	newRemote := func(url, token, userID string, cfg *config.Config) backend.Backend {
		gotURL, gotToken, gotUserID, gotConfig = url, token, userID, cfg
		return remote
	}
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")
	t.Setenv("TOPSAILAI_DATA_SERVER_TOKEN", "secret")
	t.Setenv("TOPSAILAI_DATA_SERVER_USER_ID", "user-1")

	cfg := cloudOnlyConfig()
	got, err := cloudOnlyBackend(globalFlags{target: targetLocal}, []string{"list"}, cfg, newRemote)
	if err != nil {
		t.Fatalf("cloudOnlyBackend() error = %v", err)
	}
	if got != remote {
		t.Fatalf("selected backend = %v, want remote", got)
	}
	if gotURL != "http://127.0.0.1:8080" || gotToken != "secret" || gotUserID != "user-1" {
		t.Fatalf("remote credentials = %q/%q/%q", gotURL, gotToken, gotUserID)
	}
	if gotConfig != cfg {
		t.Fatalf("remote config = %p, want %p", gotConfig, cfg)
	}
}

// TestCloudOnlyBackendRefusesExplicitLocalTarget verifies that -t local is an
// error rather than a silent redirect to the server.
func TestCloudOnlyBackendRefusesExplicitLocalTarget(t *testing.T) {
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")
	newRemote := func(string, string, string, *config.Config) backend.Backend {
		t.Fatal("newRemote must not be called when -t local is refused")
		return nil
	}

	_, err := cloudOnlyBackend(globalFlags{target: targetLocal, targetSet: true}, []string{"list"}, cloudOnlyConfig(), newRemote)
	if err == nil {
		t.Fatal("cloudOnlyBackend() error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "-t local is not allowed") {
		t.Fatalf("error = %q, want it to name the refused flag", err)
	}
	if !strings.Contains(err.Error(), "CLOUD_ONLY") {
		t.Fatalf("error = %q, want it to name the enabling variable", err)
	}
}

// TestCloudOnlyBackendAcceptsExplicitServerTarget verifies that -t server stays
// valid in cloud-only mode.
func TestCloudOnlyBackendAcceptsExplicitServerTarget(t *testing.T) {
	remote := &stubBackend{name: "remote"}
	newRemote := func(string, string, string, *config.Config) backend.Backend { return remote }
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")

	got, err := cloudOnlyBackend(globalFlags{target: targetServer, targetSet: true}, []string{"list"}, cloudOnlyConfig(), newRemote)
	if err != nil {
		t.Fatalf("cloudOnlyBackend() error = %v", err)
	}
	if got != remote {
		t.Fatalf("selected backend = %v, want remote", got)
	}
}

// TestCloudOnlyBackendRequiresServerURL verifies that cloud-only mode fails
// closed when no server is configured.
func TestCloudOnlyBackendRequiresServerURL(t *testing.T) {
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "")
	newRemote := func(string, string, string, *config.Config) backend.Backend {
		t.Fatal("newRemote must not be called without a server URL")
		return nil
	}

	_, err := cloudOnlyBackend(globalFlags{target: targetLocal}, []string{"list"}, cloudOnlyConfig(), newRemote)
	if err == nil {
		t.Fatal("cloudOnlyBackend() error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "TOPSAILAI_DATA_SERVER_URL") {
		t.Fatalf("error = %q, want it to name the missing variable", err)
	}
}

// TestCloudOnlyBackendRejectsLocalStoreCommands verifies that every command
// needing the local store is refused with a message naming the command.
func TestCloudOnlyBackendRejectsLocalStoreCommands(t *testing.T) {
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")
	newRemote := func(string, string, string, *config.Config) backend.Backend {
		t.Fatal("newRemote must not be called for a local-store command")
		return nil
	}

	for _, name := range []string{"serve", "push", "pull", "sync"} {
		t.Run(name, func(t *testing.T) {
			_, err := cloudOnlyBackend(globalFlags{target: targetLocal}, []string{name, "demo"}, cloudOnlyConfig(), newRemote)
			if err == nil {
				t.Fatalf("cloudOnlyBackend(%s) error = nil, want an error", name)
			}
			if !strings.Contains(err.Error(), `"`+name+`"`) {
				t.Fatalf("error = %q, want it to name the command", err)
			}
			if !strings.Contains(err.Error(), "cloud-only mode") {
				t.Fatalf("error = %q, want it to name cloud-only mode", err)
			}
		})
	}
}

// TestCloudOnlyBackendRequiresRemoteFactory verifies that a nil remote factory
// is reported instead of panicking.
func TestCloudOnlyBackendRequiresRemoteFactory(t *testing.T) {
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")

	_, err := cloudOnlyBackend(globalFlags{target: targetLocal}, []string{"list"}, cloudOnlyConfig(), nil)
	if err == nil {
		t.Fatal("cloudOnlyBackend() error = nil, want an error")
	}
	if !strings.Contains(err.Error(), "remote backend") {
		t.Fatalf("error = %q, want it to name the missing remote backend", err)
	}
}

// TestRunCloudOnlyNeverOpensLocalStore verifies that cloud-only dispatch never
// initializes a manager or a Git audit repository, and that the command reaches
// the remote backend.
func TestRunCloudOnlyNeverOpensLocalStore(t *testing.T) {
	remote := &stubBackend{name: "remote"}
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")

	var gotBackend backend.Backend
	var gotArgs []string
	deps := dependencies{
		newManager: func(*config.Config) (*manager.Manager, error) {
			t.Fatal("cloud-only mode must not initialize a manager")
			return nil, nil
		},
		ensureGit: func(context.Context, string, bool, string) (*gitstore.Repository, error) {
			t.Fatal("cloud-only mode must not initialize a Git audit repository")
			return nil, nil
		},
		newRemoteBackend: func(string, string, string, *config.Config) backend.Backend { return remote },
		runCLI: func(_ context.Context, b backend.Backend, args []string) error {
			gotBackend, gotArgs = b, args
			return nil
		},
	}

	code := runCloudOnly(globalFlags{target: targetLocal}, []string{"list"}, cloudOnlyConfig(), deps)
	if code != 0 {
		t.Fatalf("runCloudOnly() = %d, want 0", code)
	}
	if gotBackend != remote {
		t.Fatalf("backend = %v, want remote", gotBackend)
	}
	if len(gotArgs) != 1 || gotArgs[0] != "list" {
		t.Fatalf("args = %v, want [list]", gotArgs)
	}
}

// TestRunCloudOnlyDispatchesLocalFileCommandsWithoutBackend verifies that a
// local-path encrypt or decrypt and a help request run with no backend, so they
// never require a server URL.
func TestRunCloudOnlyDispatchesLocalFileCommandsWithoutBackend(t *testing.T) {
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "")
	deps := dependencies{
		newRemoteBackend: func(string, string, string, *config.Config) backend.Backend {
			t.Fatal("newRemoteBackend must not be called for a store-free command")
			return nil
		},
		runCLI: func(_ context.Context, b backend.Backend, args []string) error {
			if b != nil {
				t.Fatalf("backend = %v, want nil for a store-free command", b)
			}
			return nil
		},
	}

	for _, args := range [][]string{{"help"}, {"encrypt", "out.enc", "--from", "in.txt"}, {"decrypt", "out.txt", "--from", "in.enc"}} {
		if code := runCloudOnly(globalFlags{target: targetLocal}, args, cloudOnlyConfig(), deps); code != 0 {
			t.Fatalf("runCloudOnly(%v) = %d, want 0", args, code)
		}
	}
}

// TestRunCloudOnlyReportsBackendError verifies that a selection error is
// printed and returns exit code 1.
func TestRunCloudOnlyReportsBackendError(t *testing.T) {
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "")
	deps := dependencies{
		runCLI: func(context.Context, backend.Backend, []string) error {
			t.Fatal("runCLI must not be called when backend selection fails")
			return nil
		},
	}

	stderr := captureStderr(t, func() {
		if code := runCloudOnly(globalFlags{target: targetLocal}, []string{"list"}, cloudOnlyConfig(), deps); code != 1 {
			t.Fatalf("runCloudOnly() = %d, want 1", code)
		}
	})
	if !strings.Contains(stderr, "TOPSAILAI_DATA_SERVER_URL") {
		t.Fatalf("stderr = %q, want the missing server URL", stderr)
	}
}

// TestRunCloudOnlyReportsCLIError verifies that a command failure is printed
// and returns exit code 1.
func TestRunCloudOnlyReportsCLIError(t *testing.T) {
	wantErr := errors.New("cli error")
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")
	deps := dependencies{
		newRemoteBackend: func(string, string, string, *config.Config) backend.Backend {
			return &stubBackend{name: "remote"}
		},
		runCLI: func(context.Context, backend.Backend, []string) error { return wantErr },
	}

	stderr := captureStderr(t, func() {
		if code := runCloudOnly(globalFlags{target: targetLocal}, []string{"list"}, cloudOnlyConfig(), deps); code != 1 {
			t.Fatalf("runCloudOnly() = %d, want 1", code)
		}
	})
	if !strings.Contains(stderr, wantErr.Error()) {
		t.Fatalf("stderr = %q, want the CLI error", stderr)
	}
}

// TestRunRoutesCloudOnlyConfig verifies that run() hands a cloud-only
// configuration to the cloud-only path instead of opening the local store.
func TestRunRoutesCloudOnlyConfig(t *testing.T) {
	remote := &stubBackend{name: "remote"}
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")

	var gotBackend backend.Backend
	deps := dependencies{
		loadConfig: func(o config.Overrides) (*config.Config, error) {
			if o.CloudOnly == nil || !*o.CloudOnly {
				t.Fatalf("loadConfig override = %v, want cloud-only enabled", o.CloudOnly)
			}
			return cloudOnlyConfig(), nil
		},
		newManager: func(*config.Config) (*manager.Manager, error) {
			t.Fatal("run() must not initialize a manager in cloud-only mode")
			return nil, nil
		},
		ensureGit: func(context.Context, string, bool, string) (*gitstore.Repository, error) {
			t.Fatal("run() must not initialize a Git audit repository in cloud-only mode")
			return nil, nil
		},
		newRemoteBackend: func(string, string, string, *config.Config) backend.Backend { return remote },
		runCLI: func(_ context.Context, b backend.Backend, _ []string) error {
			gotBackend = b
			return nil
		},
	}

	if code := run([]string{"--cloud-only", "list"}, deps); code != 0 {
		t.Fatalf("run() = %d, want 0", code)
	}
	if gotBackend != remote {
		t.Fatalf("backend = %v, want remote", gotBackend)
	}
}

// TestRunCloudOnlyFromEnvRoutesToCloudOnly verifies that the environment
// variable alone selects the cloud-only path with no flag.
func TestRunCloudOnlyFromEnvRoutesToCloudOnly(t *testing.T) {
	remote := &stubBackend{name: "remote"}
	t.Setenv("TOPSAILAI_DATA_CLOUD_ONLY", "1")
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")
	t.Setenv("TOPSAILAI_DATA_ROOT", "")

	var gotBackend backend.Backend
	deps := dependencies{
		loadConfig: config.LoadWithOverrides,
		newManager: func(*config.Config) (*manager.Manager, error) {
			t.Fatal("run() must not initialize a manager in cloud-only mode")
			return nil, nil
		},
		ensureGit: func(context.Context, string, bool, string) (*gitstore.Repository, error) {
			t.Fatal("run() must not initialize a Git audit repository in cloud-only mode")
			return nil, nil
		},
		newRemoteBackend: func(string, string, string, *config.Config) backend.Backend { return remote },
		runCLI: func(_ context.Context, b backend.Backend, _ []string) error {
			gotBackend = b
			return nil
		},
	}

	if code := run([]string{"list"}, deps); code != 0 {
		t.Fatalf("run() = %d, want 0", code)
	}
	if gotBackend != remote {
		t.Fatalf("backend = %v, want remote", gotBackend)
	}
}
