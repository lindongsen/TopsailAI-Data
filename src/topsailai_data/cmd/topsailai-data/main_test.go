package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/gitstore"
	"github.com/topsailai/topsailai_data/pkg/manager"
)

// binaryPath is the path to a freshly built topsailai-data binary used by the
// os/exec integration tests. It is built once in TestMain and removed after all
// tests finish.
var binaryPath string

func TestMain(m *testing.M) {
	tmpDir, err := os.MkdirTemp("", "topsailai_data_main_test_*")
	if err != nil {
		fmt.Fprintf(os.Stderr, "create temp dir: %v\n", err)
		os.Exit(1)
	}

	binaryPath = filepath.Join(tmpDir, "topsailai-data")
	cmd := exec.Command("go", "build", "-o", binaryPath, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "build binary: %v\n%s\n", err, out)
		os.Exit(1)
	}

	code := m.Run()
	_ = os.RemoveAll(tmpDir)
	os.Exit(code)
}

func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, _ := os.Pipe()
	os.Stderr = w
	fn()
	_ = w.Close()
	os.Stderr = old
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	return buf.String()
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	fn()
	_ = w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	return buf.String()
}

func TestForceSuccessfulAudit(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want bool
	}{
		{name: "push", args: []string{"push"}, want: true},
		{name: "pull", args: []string{"pull"}, want: true},
		{name: "sync", args: []string{"sync"}, want: true},
		{name: "dry run", args: []string{"sync", "--dry-run"}, want: false},
		{name: "ordinary command", args: []string{"list"}, want: true},
		{name: "empty", args: nil, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := forceSuccessfulAudit(test.args); got != test.want {
				t.Fatalf("forceSuccessfulAudit(%v) = %v, want %v", test.args, got, test.want)
			}
		})
	}
}

func TestRunConfigLoadError(t *testing.T) {
	wantErr := errors.New("config error")
	deps := dependencies{
		loadConfig: func(config.Overrides) (*config.Config, error) { return nil, wantErr },
	}

	stderr := captureStderr(t, func() {
		if got := run([]string{"list"}, deps); got != 1 {
			t.Fatalf("expected exit code 1, got %d", got)
		}
	})

	if !strings.Contains(stderr, "load configuration") {
		t.Fatalf("expected load configuration message, got %q", stderr)
	}
	if !strings.Contains(stderr, wantErr.Error()) {
		t.Fatalf("expected wrapped error message, got %q", stderr)
	}
}

func TestRunManagerNewError(t *testing.T) {
	wantErr := errors.New("manager error")
	deps := dependencies{
		loadConfig: func(config.Overrides) (*config.Config, error) {
			return &config.Config{
				Root:                t.TempDir(),
				MetadataAdapter:     "local",
				ActualDataAdapter:   "local",
				CeasedRetentionDays: 30,
			}, nil
		},
		newManager: func(*config.Config) (*manager.Manager, error) { return nil, wantErr },
	}

	stderr := captureStderr(t, func() {
		if got := run([]string{"list"}, deps); got != 1 {
			t.Fatalf("expected exit code 1, got %d", got)
		}
	})

	if !strings.Contains(stderr, "initialize manager") {
		t.Fatalf("expected initialize manager message, got %q", stderr)
	}
	if !strings.Contains(stderr, wantErr.Error()) {
		t.Fatalf("expected wrapped error message, got %q", stderr)
	}
}

func TestRunCLIError(t *testing.T) {
	wantErr := errors.New("cli error")
	root := t.TempDir()
	deps := dependencies{
		loadConfig: func(config.Overrides) (*config.Config, error) {
			return &config.Config{
				Root:                root,
				MetadataAdapter:     "local",
				ActualDataAdapter:   "local",
				CeasedRetentionDays: 30,
			}, nil
		},
		newManager: manager.New,
		newBackend: backend.NewLocalBackend,
		runCLI:     func(context.Context, backend.Backend, []string) error { return wantErr },
	}

	stderr := captureStderr(t, func() {
		if got := run([]string{"list"}, deps); got != 1 {
			t.Fatalf("expected exit code 1, got %d", got)
		}
	})

	if !strings.Contains(stderr, wantErr.Error()) {
		t.Fatalf("expected cli error message, got %q", stderr)
	}
}

func TestRunSuccess(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TOPSAILAI_DATA_ROOT", root)

	if got := run([]string{"list"}, realDependencies()); got != 0 {
		t.Fatalf("expected exit code 0, got %d", got)
	}
}

// TestRunSkipsGitAuditWhenAutoCommitIsOff verifies the default: a successful
// command never initializes a repository or installs an audit wrapper.
func TestRunSkipsGitAuditWhenAutoCommitIsOff(t *testing.T) {
	root := t.TempDir()
	calls := 0
	deps := dependencies{
		loadConfig: func(config.Overrides) (*config.Config, error) {
			return &config.Config{
				Root:                root,
				MetadataAdapter:     "local",
				ActualDataAdapter:   "local",
				CeasedRetentionDays: 30,
			}, nil
		},
		newManager: manager.New,
		newBackend: backend.NewLocalBackend,
		ensureGit: func(context.Context, string, bool, string) (*gitstore.Repository, error) {
			calls++
			return nil, errors.New("must not be called")
		},
		runCLI: func(context.Context, backend.Backend, []string) error { return nil },
	}

	if got := run([]string{"list"}, deps); got != 0 {
		t.Fatalf("expected exit code 0, got %d", got)
	}
	if calls != 0 {
		t.Fatalf("ensureGit called %d times with auto-commit off, want 0", calls)
	}
}

// TestRunEnablesGitAuditWhenAutoCommitIsOn verifies the opt-in path still
// initializes the repository and flushes the audit after a successful command.
func TestRunEnablesGitAuditWhenAutoCommitIsOn(t *testing.T) {
	root := t.TempDir()
	calls := 0
	deps := dependencies{
		loadConfig: func(config.Overrides) (*config.Config, error) {
			return &config.Config{
				Root:                root,
				MetadataAdapter:     "local",
				ActualDataAdapter:   "local",
				CeasedRetentionDays: 30,
				GitAuditAutoCommit:  true,
			}, nil
		},
		newManager: manager.New,
		newBackend: backend.NewLocalBackend,
		ensureGit: func(context.Context, string, bool, string) (*gitstore.Repository, error) {
			calls++
			return nil, nil
		},
		runCLI: func(context.Context, backend.Backend, []string) error { return nil },
	}

	if got := run([]string{"list"}, deps); got != 0 {
		t.Fatalf("expected exit code 0, got %d", got)
	}
	if calls != 1 {
		t.Fatalf("ensureGit called %d times with auto-commit on, want 1", calls)
	}
}
func TestRunHelp(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TOPSAILAI_DATA_ROOT", root)

	out := captureStdout(t, func() {
		if got := run([]string{"help"}, realDependencies()); got != 0 {
			t.Fatalf("expected exit code 0, got %d", got)
		}
	})

	if !strings.Contains(out, "Usage: topsailai-data") {
		t.Fatalf("help output missing usage: %s", out)
	}
	if !strings.Contains(out, "create") {
		t.Fatalf("help output missing commands: %s", out)
	}
}

func TestRunUnknownCommand(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TOPSAILAI_DATA_ROOT", root)

	stderr := captureStderr(t, func() {
		if got := run([]string{"unknown-command"}, realDependencies()); got != 1 {
			t.Fatalf("expected exit code 1, got %d", got)
		}
	})

	if !strings.Contains(stderr, "unknown command") {
		t.Fatalf("expected unknown command error, got %q", stderr)
	}
}

func TestRunInvalidAdapterConfig(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TOPSAILAI_DATA_ROOT", root)
	t.Setenv("TOPSAILAI_DATA_METADATA_ADAPTER", "unknown-adapter")

	stderr := captureStderr(t, func() {
		if got := run([]string{"list"}, realDependencies()); got != 1 {
			t.Fatalf("expected exit code 1, got %d", got)
		}
	})

	if !strings.Contains(stderr, "initialize manager") {
		t.Fatalf("expected initialize manager error, got %q", stderr)
	}
}

func TestRunMissingRoot(t *testing.T) {
	// Force config loading to fail because neither TOPSAILAI_DATA_ROOT nor HOME
	// can provide a root directory.
	t.Setenv("HOME", "")
	t.Setenv("TOPSAILAI_DATA_ROOT", "")

	stderr := captureStderr(t, func() {
		if got := run([]string{"list"}, realDependencies()); got != 1 {
			t.Fatalf("expected exit code 1, got %d", got)
		}
	})

	if !strings.Contains(stderr, "load configuration") {
		t.Fatalf("expected load configuration error, got %q", stderr)
	}
}

func TestMainFunction(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TOPSAILAI_DATA_ROOT", root)

	oldArgs := os.Args
	os.Args = []string{"topsailai-data", "list"}
	defer func() { os.Args = oldArgs }()

	var exitCode int
	oldExit := osExit
	osExit = func(code int) { exitCode = code }
	defer func() { osExit = oldExit }()

	main()

	if exitCode != 0 {
		t.Fatalf("expected exit code 0, got %d", exitCode)
	}
}

func TestMainFunctionError(t *testing.T) {
	root := t.TempDir()
	t.Setenv("TOPSAILAI_DATA_ROOT", root)

	oldArgs := os.Args
	os.Args = []string{"topsailai-data", "unknown-command"}
	defer func() { os.Args = oldArgs }()

	var exitCode int
	oldExit := osExit
	osExit = func(code int) { exitCode = code }
	defer func() { osExit = oldExit }()

	main()

	if exitCode != 1 {
		t.Fatalf("expected exit code 1, got %d", exitCode)
	}
}

func TestBinaryExitCodeSuccess(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command(binaryPath, "help")
	cmd.Env = append(os.Environ(), "TOPSAILAI_DATA_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("help command failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "Usage: topsailai-data") {
		t.Fatalf("help output missing usage: %s", out)
	}
}

func TestBinaryExitCodeError(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command(binaryPath, "unknown-command")
	cmd.Env = append(os.Environ(), "TOPSAILAI_DATA_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected unknown command to fail")
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected exit error, got %T", err)
	}
	if exitErr.ExitCode() != 1 {
		t.Fatalf("expected exit code 1, got %d", exitErr.ExitCode())
	}
	if !strings.Contains(string(out), "unknown command") {
		t.Fatalf("expected unknown command in output: %s", out)
	}
}

func TestBinaryMissingRootHandled(t *testing.T) {
	// Run the binary with an empty environment so HOME is unset and no root can
	// be determined. The process should exit with code 1 and print an error.
	cmd := exec.Command(binaryPath, "list")
	cmd.Env = []string{}
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("expected error when root cannot be determined")
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 1 {
		t.Fatalf("expected exit code 1, got %v", err)
	}
	if !strings.Contains(string(out), "error:") {
		t.Fatalf("expected error prefix in output: %s", out)
	}
}

func TestRunVersionSkipsConfigurationLoading(t *testing.T) {
	// A version query must succeed even when configuration loading would fail.
	deps := dependencies{
		loadConfig: func(config.Overrides) (*config.Config, error) { return nil, errors.New("config error") },
	}

	out := captureStdout(t, func() {
		if got := run([]string{"version"}, deps); got != 0 {
			t.Fatalf("expected exit code 0, got %d", got)
		}
	})

	if !strings.Contains(out, "topsailai-data") {
		t.Fatalf("version output missing program name: %q", out)
	}
}

func TestRunVersionFlagSkipsConfigurationLoading(t *testing.T) {
	deps := dependencies{
		loadConfig: func(config.Overrides) (*config.Config, error) { return nil, errors.New("config error") },
	}

	out := captureStdout(t, func() {
		if got := run([]string{"--version"}, deps); got != 0 {
			t.Fatalf("expected exit code 0, got %d", got)
		}
	})

	if !strings.Contains(out, "topsailai-data") {
		t.Fatalf("version output missing program name: %q", out)
	}
}

func TestRunVersionReportsInvalidFormat(t *testing.T) {
	deps := dependencies{
		loadConfig: func(config.Overrides) (*config.Config, error) { return nil, errors.New("config error") },
	}

	stderr := captureStderr(t, func() {
		if got := run([]string{"version", "--format", "xml"}, deps); got != 1 {
			t.Fatalf("expected exit code 1, got %d", got)
		}
	})

	if !strings.Contains(stderr, "must be text, yaml, or json") {
		t.Fatalf("expected format error, got %q", stderr)
	}
}

func TestBinaryVersionCommand(t *testing.T) {
	root := t.TempDir()
	cmd := exec.Command(binaryPath, "version")
	cmd.Env = append(os.Environ(), "TOPSAILAI_DATA_ROOT="+root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("version command failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "topsailai-data") {
		t.Fatalf("version output missing program name: %s", out)
	}
}

func TestBinaryVersionFlagWithoutRoot(t *testing.T) {
	// The version query must not depend on a usable data root, so an empty
	// environment still answers successfully.
	cmd := exec.Command(binaryPath, "--version")
	cmd.Env = []string{}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("version flag failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "topsailai-data") {
		t.Fatalf("version output missing program name: %s", out)
	}
}

// TestBinaryLocalEncryptDoesNotCreateStore verifies that encrypting a local
// file needs no store: a nonexistent TOPSAILAI_DATA_ROOT stays nonexistent.
func TestBinaryLocalEncryptDoesNotCreateStore(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "absent-store")
	src := filepath.Join(dir, "plain.txt")
	if err := os.WriteFile(src, []byte("hello world"), 0o600); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(dir, "key")
	if err := os.WriteFile(key, []byte("passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	enc := filepath.Join(dir, "plain.enc")

	cmd := exec.Command(binaryPath, "encrypt", enc, "--from", src, "--key-file", key)
	cmd.Env = append(os.Environ(), "TOPSAILAI_DATA_ROOT="+root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("encrypt failed: %v\n%s", err, out)
	}
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Fatalf("local encrypt created the store root: %v", err)
	}
	if _, err := os.Stat(enc); err != nil {
		t.Fatalf("encrypted file missing: %v", err)
	}
}

// TestBinaryConcurrentCommandsShareStore verifies that two commands against the
// same store run at once instead of failing on the namespace lock, which is
// what a decrypt | encrypt pipeline needs.
func TestBinaryConcurrentCommandsShareStore(t *testing.T) {
	root := t.TempDir()
	// Initialize the store first so the test measures concurrent use of an
	// existing store, not two processes racing to create one.
	init := exec.Command(binaryPath, "list")
	init.Env = append(os.Environ(), "TOPSAILAI_DATA_ROOT="+root)
	if out, err := init.CombinedOutput(); err != nil {
		t.Fatalf("initialize store: %v\n%s", err, out)
	}
	first := exec.Command(binaryPath, "list")
	first.Env = append(os.Environ(), "TOPSAILAI_DATA_ROOT="+root)
	second := exec.Command(binaryPath, "list")
	second.Env = append(os.Environ(), "TOPSAILAI_DATA_ROOT="+root)

	if err := first.Start(); err != nil {
		t.Fatalf("start first: %v", err)
	}
	if err := second.Start(); err != nil {
		_ = first.Process.Kill()
		t.Fatalf("start second: %v", err)
	}
	if err := first.Wait(); err != nil {
		t.Fatalf("first command failed: %v", err)
	}
	if err := second.Wait(); err != nil {
		t.Fatalf("second command failed: %v", err)
	}
}
