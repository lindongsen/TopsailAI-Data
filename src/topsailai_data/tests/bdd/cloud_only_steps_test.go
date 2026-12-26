package bdd

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cucumber/godog"
)

// registerCloudOnlySteps registers the step definitions for the cloud-only
// feature. Every CLI invocation runs the real binary against the scenario's
// server subprocess with TOPSAILAI_DATA_CLOUD_ONLY set and no -t/--target flag,
// so the scenarios prove that the mode alone selects the server.
func registerCloudOnlySteps(ctx *godog.ScenarioContext) {
	ctx.Step(`^cloud-only mode is enabled$`, enableCloudOnly)
	ctx.Step(`^cloud-only mode is enabled without a server URL$`, enableCloudOnlyWithoutServerURL)
	ctx.Step(`^I run topsailai-data in cloud-only mode with arguments:$`, runCloudOnlyArguments)
	ctx.Step(`^the local store root has no entries$`, localStoreRootHasNoEntries)
	ctx.Step(`^a scenario key file "([^"]+)" with content "([^"]*)"$`, givenScenarioKeyFile)
}

// enableCloudOnly marks the scenario so later CLI runs set
// TOPSAILAI_DATA_CLOUD_ONLY and omit -t/--target.
func enableCloudOnly(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	state.cloudOnly = true
	return nil
}

// enableCloudOnlyWithoutServerURL enables cloud-only mode and removes the
// server URL from the environment of later CLI runs, so the mode must fail
// closed instead of falling back to the local store.
func enableCloudOnlyWithoutServerURL(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	state.cloudOnly = true
	state.disableServer = true
	return nil
}

// runCloudOnlyArguments runs the CLI with the arguments from the table, the
// cloud-only environment, and no -t/--target flag. An argument starting with @
// is resolved inside the scenario workspace, so a scenario can name a file it
// created without embedding an absolute path.
func runCloudOnlyArguments(ctx context.Context, table *godog.Table) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	args := make([]string, 0, len(table.Rows))
	for _, row := range table.Rows {
		if len(row.Cells) != 1 {
			return fmt.Errorf("each argument row must contain one cell")
		}
		value := row.Cells[0].Value
		if strings.HasPrefix(value, "@") {
			resolved, err := scenarioPath(state, value)
			if err != nil {
				return err
			}
			value = resolved
		}
		args = append(args, value)
	}
	runCLIWithCloudOnly(ctx, state, args, strings.NewReader(""))
	return nil
}

// givenScenarioKeyFile writes an owner-only key file inside the scenario
// workspace, so encrypt can read a passphrase without a terminal prompt.
func givenScenarioKeyFile(ctx context.Context, relative, content string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	path, err := scenarioPath(state, "@"+relative)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create parent folder for %q: %w", relative, err)
	}
	if err := os.WriteFile(path, []byte(unescapeContent(content)), 0o600); err != nil {
		return fmt.Errorf("write scenario key file %q: %w", relative, err)
	}
	return nil
}

// runCLIWithCloudOnly runs the CLI with the scenario environment plus
// TOPSAILAI_DATA_CLOUD_ONLY=1 and never appends -t/--target.
func runCLIWithCloudOnly(ctx context.Context, state *scenarioContext, args []string, input io.Reader) {
	env := baseEnv(state.dataRoot)
	env = append(env, "TOPSAILAI_DATA_CLOUD_ONLY=1")
	if state.server != nil && !state.disableServer {
		env = append(env,
			"TOPSAILAI_DATA_SERVER_URL="+state.server.url,
			"TOPSAILAI_DATA_SERVER_TOKEN="+state.server.token,
			"TOPSAILAI_DATA_SERVER_USER_ID="+bddSpaceID,
		)
	}
	cmd := exec.Command(suiteBinary, args...)
	cmd.Env = env
	cmd.Stdin = input
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		code = 1
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		}
	}
	state.result = commandResult{stdout: stdout.Bytes(), stderr: stderr.Bytes(), err: err, code: code}
}

// localStoreRootHasNoEntries verifies that cloud-only mode never created or
// populated the local store root.
func localStoreRootHasNoEntries(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(state.dataRoot)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read local store root: %w", err)
	}
	if len(entries) > 0 {
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return fmt.Errorf("local store root is not empty: %v", names)
	}
	return nil
}
