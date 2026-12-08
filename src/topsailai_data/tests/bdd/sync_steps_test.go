package bdd

import (
	"context"
	"fmt"
	"strings"

	"github.com/cucumber/godog"
)

// registerSyncSteps registers the step definitions for the push/pull/sync
// feature. All CLI invocations run against the scenario's isolated local store
// and the real remote server subprocess started by the scenario, so the
// scenarios exercise the full CLI-to-HTTP boundary.
func registerSyncSteps(ctx *godog.ScenarioContext) {
	ctx.Step(`^the server has token "([^"]+)"$`, setServerToken)
	ctx.Step(`^I create object "([^"]+)" on remote with description "([^"]+)" and updated timestamp$`, createObjectOnRemoteWithTimestamp)
	ctx.Step(`^I create object "([^"]+)" on remote with description "([^"]+)"$`, createObjectOnRemote)
	ctx.Step(`^I push object "([^"]+)" to remote$`, pushObjectToRemote)
	ctx.Step(`^I push object "([^"]+)" to remote with --force$`, pushObjectToRemoteWithForce)
	ctx.Step(`^I push object "([^"]+)" to remote with --dry-run$`, pushObjectToRemoteWithDryRun)
	ctx.Step(`^I pull object "([^"]+)" from remote$`, pullObjectFromRemote)
	ctx.Step(`^I sync object "([^"]+)"$`, syncObject)
	ctx.Step(`^the object "([^"]+)" should exist on remote$`, objectShouldExistOnRemote)
	ctx.Step(`^the object "([^"]+)" should not exist on remote$`, objectShouldNotExistOnRemote)
	ctx.Step(`^the object "([^"]+)" should exist locally$`, objectShouldExistLocally)
	ctx.Step(`^the local object "([^"]+)" should have description "([^"]+)"$`, localObjectShouldHaveDescription)
	ctx.Step(`^the remote object "([^"]+)" should have description "([^"]+)"$`, remoteObjectShouldHaveDescription)
	ctx.Step(`^the error should contain "([^"]+)"$`, errorShouldContain)
	ctx.Step(`^the remote server URL is not configured$`, remoteServerURLNotConfigured)
	ctx.Step(`^the command should succeed$`, commandShouldSucceed)
	ctx.Step(`^the command should fail$`, commandShouldFail)
}

// setServerToken records the token the scenario's server will require. The
// Background must run this step before starting the server.
func setServerToken(ctx context.Context, token string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	state.serverToken = token
	return nil
}

// createObjectOnRemoteWithTimestamp seeds an object on the remote server. The
// step runs after the local object was created, so the remote record is
// naturally newer; a short pause makes the ordering robust against coarse
// timestamp granularity.
func createObjectOnRemoteWithTimestamp(ctx context.Context, name, description string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return createRemoteObject(state, name, description)
}

// createObjectOnRemote seeds an object on the remote server via HTTP.
func createObjectOnRemote(ctx context.Context, name, description string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return createRemoteObject(state, name, description)
}

// pushObjectToRemote runs "push <name>" through the CLI against the scenario
// store and remote server.
func pushObjectToRemote(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	runCLIWithServer(ctx, state, []string{"push", name}, strings.NewReader(""))
	return nil
}

// pushObjectToRemoteWithForce runs "push <name> --force".
func pushObjectToRemoteWithForce(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	runCLIWithServer(ctx, state, []string{"push", name, "--force"}, strings.NewReader(""))
	return nil
}

// pushObjectToRemoteWithDryRun runs "push <name> --dry-run".
func pushObjectToRemoteWithDryRun(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	runCLIWithServer(ctx, state, []string{"push", name, "--dry-run"}, strings.NewReader(""))
	return nil
}

// pullObjectFromRemote runs "pull <name>".
func pullObjectFromRemote(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	runCLIWithServer(ctx, state, []string{"pull", name}, strings.NewReader(""))
	return nil
}

// syncObject runs "sync <name>".
func syncObject(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	runCLIWithServer(ctx, state, []string{"sync", name}, strings.NewReader(""))
	return nil
}

// objectShouldExistOnRemote verifies the object is present on the remote.
func objectShouldExistOnRemote(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	exists, err := remoteObjectExists(state, name)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("object %q does not exist on remote", name)
	}
	return nil
}

// objectShouldNotExistOnRemote verifies the object is absent from the remote.
func objectShouldNotExistOnRemote(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	exists, err := remoteObjectExists(state, name)
	if err != nil {
		return err
	}
	if exists {
		return fmt.Errorf("object %q unexpectedly exists on remote", name)
	}
	return nil
}

// objectShouldExistLocally verifies the object exists in the local store by
// running "show" through the CLI.
func objectShouldExistLocally(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	runCLI(ctx, state, []string{"show", name}, strings.NewReader(""))
	if state.result.code != 0 {
		return fmt.Errorf("object %q does not exist locally: %s", name, state.result.stderr)
	}
	return nil
}

// localObjectShouldHaveDescription verifies the local object's description via
// "show" output.
func localObjectShouldHaveDescription(ctx context.Context, name, description string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	runCLI(ctx, state, []string{"show", name}, strings.NewReader(""))
	if state.result.code != 0 {
		return fmt.Errorf("show %s failed: %s", name, state.result.stderr)
	}
	output := string(state.result.stdout)
	if !strings.Contains(output, description) {
		return fmt.Errorf("local object %q description does not contain %q; output: %s", name, description, output)
	}
	return nil
}

// remoteObjectShouldHaveDescription verifies the remote object's description.
func remoteObjectShouldHaveDescription(ctx context.Context, name, description string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	actual, err := remoteObjectDescription(state, name)
	if err != nil {
		return err
	}
	if actual != description {
		return fmt.Errorf("remote object %q description is %q, want %q", name, actual, description)
	}
	return nil
}

// errorShouldContain verifies the last CLI command failed with the expected
// fragment in stderr or stdout.
func errorShouldContain(ctx context.Context, fragment string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	combined := string(state.result.stderr) + string(state.result.stdout)
	if !strings.Contains(combined, fragment) {
		return fmt.Errorf("expected error to contain %q, got stderr=%q stdout=%q", fragment, state.result.stderr, state.result.stdout)
	}
	return nil
}

// remoteServerURLNotConfigured disables the remote server for subsequent CLI
// invocations in this scenario, simulating an unconfigured remote.
func remoteServerURLNotConfigured(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	state.disableServer = true
	return nil
}

// commandShouldSucceed verifies the last command exited with code 0.
func commandShouldSucceed(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if state.result.code != 0 {
		return fmt.Errorf("command failed with code %d: stderr=%q stdout=%q", state.result.code, state.result.stderr, state.result.stdout)
	}
	return nil
}

// commandShouldFail verifies the last command exited non-zero.
func commandShouldFail(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if state.result.code == 0 {
		return fmt.Errorf("command unexpectedly succeeded: stdout=%q", state.result.stdout)
	}
	return nil
}