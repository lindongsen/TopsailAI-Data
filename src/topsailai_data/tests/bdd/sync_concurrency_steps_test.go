package bdd

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// registerSyncConcurrencySteps registers the step definitions for the
// concurrent sync feature. Every scenario drives real CLI subprocesses against
// the real server subprocess, so the overlap is genuine process-level
// concurrency rather than a simulated interleaving.
func registerSyncConcurrencySteps(ctx *godog.ScenarioContext) {
	ctx.Step(`^two syncs of object "([^"]+)" run at the same time$`, twoSyncsOfOneObject)
	ctx.Step(`^both commands should succeed$`, bothCommandsShouldSucceed)
	ctx.Step(`^host "([^"]+)" has object "([^"]+)" with description "([^"]+)" and tag "([^"]+)"$`, hostHasObject)
	ctx.Step(`^host "([^"]+)" and host "([^"]+)" sync object "([^"]+)" at the same time$`, twoHostsSyncOneObject)
	ctx.Step(`^the remote object "([^"]+)" holds one complete version from a single host$`, remoteHoldsOneCompleteVersion)
	ctx.Step(`^objects "([^"]+)" and "([^"]+)" are synced at the same time$`, twoObjectsSyncedTogether)
	ctx.Step(`^a truncated archive upload for object "([^"]+)" is cut mid-body$`, truncatedArchiveUpload)
	ctx.Step(`^the remote object "([^"]+)" markdown is unchanged from the seed$`, remoteMarkdownUnchangedFromSeed)
	ctx.Step(`^I create object "([^"]+)" with a large payload and description "([^"]+)"$`, createObjectWithLargePayload)
	ctx.Step(`^object "([^"]+)" is synced while it is modified locally$`, syncWhileModifiedLocally)
	ctx.Step(`^the remote object "([^"]+)" file "([^"]+)" is a complete snapshot$`, remoteFileIsCompleteSnapshot)
	ctx.Step(`^a following sync of object "([^"]+)" converges$`, followingSyncConverges)
}

// twoSyncsOfOneObject starts two "sync <name>" subprocesses against the same
// local store and the same remote server, so both decide from the same state.
func twoSyncsOfOneObject(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	outcomes, err := runCLIConcurrently(state, []cliInvocation{
		{args: []string{"sync", name}},
		{args: []string{"sync", name}},
	})
	if err != nil {
		return err
	}
	state.concurrentResults = outcomes
	return nil
}

// bothCommandsShouldSucceed verifies every subprocess in the concurrent batch
// exited zero. A refusal that the client could not resolve would surface here.
func bothCommandsShouldSucceed(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if len(state.concurrentResults) == 0 {
		return fmt.Errorf("no concurrent command results recorded")
	}
	for i, outcome := range state.concurrentResults {
		if outcome.code != 0 {
			return fmt.Errorf("concurrent command %d failed with code %d: stderr=%q stdout=%q",
				i, outcome.code, outcome.stderr, outcome.stdout)
		}
	}
	return nil
}

// hostHasObject creates an object in a named host's own isolated store, so two
// hosts can hold two different versions of the same object id.
func hostHasObject(ctx context.Context, host, name, description, tag string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	root, err := hostDataRoot(state, host)
	if err != nil {
		return err
	}
	outcome := runCLIAtDataRoot(state, root, []string{
		"create", name,
		"--from", fixturePath(state, "markdown/valid.md"),
		"--description", description,
		"--tag", tag,
	}, strings.NewReader(""))
	if outcome.code != 0 {
		return fmt.Errorf("host %q create %q failed: stderr=%q stdout=%q", host, name, outcome.stderr, outcome.stdout)
	}
	return nil
}

// twoHostsSyncOneObject starts one "sync <name>" per host at the same time, so
// both hosts push their own version of the same object id to one remote.
func twoHostsSyncOneObject(ctx context.Context, first, second, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	firstRoot, err := hostDataRoot(state, first)
	if err != nil {
		return err
	}
	secondRoot, err := hostDataRoot(state, second)
	if err != nil {
		return err
	}
	outcomes, err := runCLIConcurrently(state, []cliInvocation{
		{args: []string{"sync", name}, dataRoot: firstRoot},
		{args: []string{"sync", name}, dataRoot: secondRoot},
	})
	if err != nil {
		return err
	}
	state.concurrentResults = outcomes
	return nil
}

// remoteHoldsOneCompleteVersion verifies the remote object carries the
// description and the tag of the same host. A payload from one host beside the
// description or tag of the other is exactly the interleaving this feature
// guards against.
func remoteHoldsOneCompleteVersion(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	description, err := remoteObjectDescription(state, name)
	if err != nil {
		return err
	}
	tags, err := remoteObjectTags(state, name)
	if err != nil {
		return err
	}
	alpha := description == "alpha version" && len(tags) == 1 && tags[0] == "alpha"
	beta := description == "beta version" && len(tags) == 1 && tags[0] == "beta"
	if !alpha && !beta {
		return fmt.Errorf("remote object %q mixes versions: description=%q tags=%v", name, description, tags)
	}
	return nil
}

// twoObjectsSyncedTogether starts one sync per object at the same time. The two
// objects are unrelated, so neither may block the other.
func twoObjectsSyncedTogether(ctx context.Context, first, second string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	outcomes, err := runCLIConcurrently(state, []cliInvocation{
		{args: []string{"sync", first}},
		{args: []string{"sync", second}},
	})
	if err != nil {
		return err
	}
	state.concurrentResults = outcomes
	return nil
}

// truncatedArchiveUpload announces the full archive length, sends only half the
// body, and closes the connection the way a client timeout does. It reuses the
// shape of the unit-level helper in pkg/cli/sync_atomic_test.go, which cannot be
// imported from this package.
func truncatedArchiveUpload(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if state.server == nil {
		return fmt.Errorf("no server running")
	}
	parsed, err := url.Parse(state.server.url)
	if err != nil {
		return fmt.Errorf("parse server url: %w", err)
	}
	archive := buildTarArchive(name+".md", []byte("# replaced\n"))
	header := fmt.Sprintf(
		"PUT /api/v1/objects/%s/archive HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nX-External-User-Id: %s\r\nContent-Type: application/x-tar\r\nContent-Length: %d\r\nConnection: close\r\n\r\n",
		name, parsed.Host, state.server.token, bddSpaceID, len(archive),
	)
	conn, err := net.Dial("tcp", parsed.Host)
	if err != nil {
		return fmt.Errorf("dial server: %w", err)
	}
	if _, err := conn.Write([]byte(header)); err != nil {
		_ = conn.Close()
		return fmt.Errorf("write request header: %w", err)
	}
	if _, err := conn.Write(archive[:len(archive)/2]); err != nil {
		_ = conn.Close()
		return fmt.Errorf("write partial body: %w", err)
	}
	if err := conn.Close(); err != nil {
		return fmt.Errorf("close connection: %w", err)
	}
	// Let the server finish rejecting the truncated stream and release the
	// object lock before the following sync takes it.
	time.Sleep(200 * time.Millisecond)
	return nil
}

// remoteMarkdownUnchangedFromSeed verifies the truncated upload left the
// previous payload intact. createRemoteObject seeds the marker with
// "# <name>\n", so any replacement would be visible here.
func remoteMarkdownUnchangedFromSeed(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	got, err := remoteMarkdownBytes(state, name)
	if err != nil {
		return err
	}
	want := "# " + name + "\n"
	if string(got) != want {
		return fmt.Errorf("remote markdown for %q is %q, want the seed %q", name, got, want)
	}
	return nil
}

// largePayloadSize is the size of the payload used to keep a sync in flight
// long enough for a concurrent local write to land beside it.
const largePayloadSize = 200000

// createObjectWithLargePayload creates an object whose data.txt is large enough
// that a sync of it takes measurable time, so a local write can overlap it.
func createObjectWithLargePayload(ctx context.Context, name, description string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	archive := filepath.Join(state.root, "large-"+name+".tar")
	files := map[string]string{
		name + ".md": "marker for " + name,
		"data.txt":   strings.Repeat("A", largePayloadSize),
	}
	if err := writeTarArchive(archive, files); err != nil {
		return err
	}
	runCLI(ctx, state, []string{
		"create", name,
		"--description", description,
		"--from", archive,
	}, strings.NewReader(""))
	if state.result.code != 0 {
		return fmt.Errorf("create large object %q failed: stderr=%q", name, state.result.stderr)
	}
	return nil
}

// syncWhileModifiedLocally starts a sync and, while it is in flight, replaces
// data.txt in the local store. The local write retries while the sync holds the
// object lock, so the two operations genuinely contend for the same object.
func syncWhileModifiedLocally(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	newContent := strings.Repeat("B", largePayloadSize)
	newPath := filepath.Join(state.root, "race-new.txt")
	if err := os.WriteFile(newPath, []byte(newContent), 0o644); err != nil {
		return fmt.Errorf("write replacement content: %w", err)
	}

	syncCmd := exec.Command(suiteBinary, "sync", name)
	syncCmd.Env = concurrentServerEnv(state, state.dataRoot)
	var syncOut, syncErr bytes.Buffer
	syncCmd.Stdout = &syncOut
	syncCmd.Stderr = &syncErr
	if err := syncCmd.Start(); err != nil {
		return fmt.Errorf("start sync: %w", err)
	}

	deadline := time.Now().Add(30 * time.Second)
	wrote := false
	for time.Now().Before(deadline) {
		outcome := runCLIAtDataRoot(state, state.dataRoot, []string{
			"file", "write", "data.txt",
			"--object", name,
			"--from", newPath,
			"--force",
		}, strings.NewReader(""))
		if outcome.code == 0 {
			wrote = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitErr := syncCmd.Wait()
	if !wrote {
		return fmt.Errorf("local write never succeeded while the sync was in flight")
	}
	if waitErr != nil {
		return fmt.Errorf("sync failed while the object was modified locally: %v stderr=%q", waitErr, syncErr.String())
	}
	return nil
}

// remoteFileIsCompleteSnapshot verifies the remote copy of one file is exactly
// one of the two whole versions, never a partial or mixed read.
func remoteFileIsCompleteSnapshot(ctx context.Context, name, path string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	status, body, err := httpRequest(state, http.MethodGet, "/api/v1/objects/"+name+"/data/"+path, nil, true)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("read remote %s/%s: status %d body %s", name, path, status, body)
	}
	old := strings.Repeat("A", largePayloadSize)
	replacement := strings.Repeat("B", largePayloadSize)
	if string(body) != old && string(body) != replacement {
		return fmt.Errorf("remote %s/%s is not a complete snapshot: %d bytes", name, path, len(body))
	}
	return nil
}

// followingSyncConverges runs one more sync and verifies the remote copy now
// matches the local one, so the earlier overlap left no lasting divergence.
func followingSyncConverges(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(30 * time.Second)
	var last cliOutcome
	for time.Now().Before(deadline) {
		last = runCLIAtDataRoot(state, state.dataRoot, []string{"sync", name}, strings.NewReader(""))
		if last.code == 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if last.code != 0 {
		return fmt.Errorf("following sync of %q failed: stderr=%q stdout=%q", name, last.stderr, last.stdout)
	}
	local, err := objectFileContent(ctx, name, "data.txt")
	if err != nil {
		return err
	}
	status, remote, err := httpRequest(state, http.MethodGet, "/api/v1/objects/"+name+"/data/data.txt", nil, true)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("read remote %s/data.txt: status %d", name, status)
	}
	if string(remote) != local {
		return fmt.Errorf("remote data.txt (%d bytes) differs from local (%d bytes) after the following sync",
			len(remote), len(local))
	}
	return nil
}
