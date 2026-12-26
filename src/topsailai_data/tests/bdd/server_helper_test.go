package bdd

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// bddSpaceID is the default external user id used by BDD scenarios that talk to
// the HTTP server. The server requires the X-External-User-Id header on every
// data request, so the helper sends this value to place all scenario objects in
// a single isolated space.
const bddSpaceID = "bdd-user"

// testServer represents a running topsailai-data HTTP server subprocess used by
// BDD scenarios. Each scenario gets its own isolated server with a dedicated
// data root and a dynamically allocated loopback port.
type testServer struct {
	cmd      *exec.Cmd
	url      string
	token    string
	dataRoot string
	stderr   bytes.Buffer
}

// startTestServer launches a real topsailai-data serve subprocess with an
// isolated data root and a free port, then waits until it is ready to accept
// requests. The caller is responsible for stopping the server via stop(); the
// scenario cleanup hook also stops it automatically.
func startTestServer(state *scenarioContext, token string) (*testServer, error) {
	port, err := freePort()
	if err != nil {
		return nil, err
	}
	dataRoot := filepath.Join(state.root, "server-data")
	if err := os.MkdirAll(dataRoot, 0o755); err != nil {
		return nil, err
	}

	addr := fmt.Sprintf("127.0.0.1:%d", port)
	args := []string{"serve", "--addr", addr}
	if token != "" {
		args = append(args, "--token", token)
	}

	srv := &testServer{url: fmt.Sprintf("http://%s", addr), token: token, dataRoot: dataRoot}
	cmd := exec.Command(suiteBinary, args...)
	cmd.Env = baseEnv(dataRoot)
	cmd.Stdout = io.Discard
	cmd.Stderr = &srv.stderr
	srv.cmd = cmd

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start server: %w", err)
	}

	if err := srv.waitReady(); err != nil {
		srv.stop()
		return nil, fmt.Errorf("%w (server stderr: %s)", err, srv.stderr.String())
	}
	return srv, nil
}

// waitReady polls the public health endpoint until the server responds or the
// timeout elapses.
func (s *testServer) waitReady() error {
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		resp, err := http.Get(s.url + "/api/v1/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("server at %s did not become ready", s.url)
}

// stop terminates the server subprocess and reaps it.
func (s *testServer) stop() {
	if s.cmd == nil || s.cmd.Process == nil {
		return
	}
	_ = s.cmd.Process.Kill()
	_, _ = s.cmd.Process.Wait()
	s.cmd = nil
}

// freePort returns a free TCP port on the loopback interface.
func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	return port, nil
}

// baseEnv builds the environment for a CLI or server subprocess, stripping
// inherited TOPSAILAI_DATA_ variables and setting the standard local-store
// defaults rooted at dataRoot.
func baseEnv(dataRoot string) []string {
	env := make([]string, 0, len(os.Environ()))
	for _, item := range os.Environ() {
		if !strings.HasPrefix(item, "TOPSAILAI_DATA_") {
			env = append(env, item)
		}
	}
	return append(env,
		"TOPSAILAI_DATA_ROOT="+dataRoot,
		"TOPSAILAI_DATA_METADATA_ADAPTER=local",
		"TOPSAILAI_DATA_ACTUAL_DATA_ADAPTER=local",
		"TOPSAILAI_DATA_INCLUDE_DELETED=0",
		"TOPSAILAI_DATA_TRACK_STAT=1",
		"TOPSAILAI_DATA_CEASED_RETENTION_DAYS=30",
	)
}

// runCLIWithServer runs the CLI against the scenario's local store and, unless
// disabled, the running remote server. The result is stored in state.result so
// the shared CLI assertion steps work unchanged.
func runCLIWithServer(ctx context.Context, state *scenarioContext, args []string, input io.Reader) {
	runCLIWithEnv(ctx, state, args, input, true)
}

// runCLIWithServerEnv runs the CLI with the server environment configured but
// without the -t/--target flag, so a scenario can prove that configuration alone
// does not select the remote store.
func runCLIWithServerEnv(ctx context.Context, state *scenarioContext, args []string, input io.Reader) {
	runCLIWithEnv(ctx, state, args, input, false)
}

// runCLIWithEnv runs the CLI with the scenario environment. When selectTarget is
// true and a server is active it appends -t server, because configuring the
// server environment only describes the server and the flag is what selects it.
func runCLIWithEnv(ctx context.Context, state *scenarioContext, args []string, input io.Reader, selectTarget bool) {
	env := baseEnv(state.dataRoot)
	if state.server != nil && !state.disableServer {
		env = append(env,
			"TOPSAILAI_DATA_SERVER_URL="+state.server.url,
			"TOPSAILAI_DATA_SERVER_TOKEN="+state.server.token,
			"TOPSAILAI_DATA_SERVER_USER_ID="+bddSpaceID,
		)
		if selectTarget {
			args = append(append([]string{}, args...), "--target", "server")
		}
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

// httpRequest performs an HTTP request against the scenario's server and records
// the response status in state.lastStatus. It returns the status and body.
func httpRequest(state *scenarioContext, method, path string, body []byte, auth bool) (int, []byte, error) {
	if state.server == nil {
		return 0, nil, fmt.Errorf("no server running")
	}
	url := state.server.url + path
	var reader io.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		return 0, nil, err
	}
	if auth && state.server.token != "" {
		req.Header.Set("Authorization", "Bearer "+state.server.token)
	}
	if auth {
		req.Header.Set("X-External-User-Id", bddSpaceID)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return resp.StatusCode, nil, err
	}
	state.lastStatus = resp.StatusCode
	return resp.StatusCode, respBody, nil
}

// httpCLIRequest performs an HTTP request and records it as a commandResult so
// the shared CLI assertion steps (command should succeed, output should contain)
// work against the HTTP API. A 2xx response maps to exit code 0; any other
// status maps to exit code 1 with the response body as stderr.
func httpCLIRequest(state *scenarioContext, method, path string, body []byte, auth bool) error {
	status, respBody, err := httpRequest(state, method, path, body, auth)
	if err != nil {
		state.result = commandResult{err: err, code: 1, stderr: []byte(err.Error())}
		return nil
	}
	code := 0
	if status < 200 || status >= 300 {
		code = 1
	}
	state.result = commandResult{stdout: respBody, code: code}
	if code != 0 {
		state.result.stderr = respBody
	}
	return nil
}

// buildTarArchive returns a tar archive containing a single regular file with
// the given name and content. It is used to seed remote objects with the
// mandatory marker file the manager requires on create.
func buildTarArchive(name string, content []byte) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(content)), Typeflag: tar.TypeReg})
	_, _ = tw.Write(content)
	_ = tw.Close()
	return buf.Bytes()
}

// createRemoteObject creates a valid object on the scenario's remote server via
// HTTP, seeding it with a marker file so the manager accepts the create. It
// returns an error if the request fails or the server rejects the object.
func createRemoteObject(state *scenarioContext, name, description string) error {
	archive := buildTarArchive(name+".md", []byte("# "+name+"\n"))
	payload, err := json.Marshal(map[string]any{
		"name":        name,
		"description": description,
		"data":        archive,
	})
	if err != nil {
		return err
	}
	status, body, err := httpRequest(state, http.MethodPost, "/api/v1/objects", payload, true)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return fmt.Errorf("create remote object %s: status %d body %s", name, status, body)
	}
	return nil
}

// remoteObjectExists reports whether an object exists on the remote server.
func remoteObjectExists(state *scenarioContext, name string) (bool, error) {
	status, _, err := httpRequest(state, http.MethodGet, "/api/v1/objects/"+name, nil, true)
	if err != nil {
		return false, err
	}
	return status == http.StatusOK, nil
}

// remoteObjectDescription returns the description of an object on the remote
// server, or an error if the object cannot be read.
func remoteObjectDescription(state *scenarioContext, name string) (string, error) {
	status, body, err := httpRequest(state, http.MethodGet, "/api/v1/objects/"+name, nil, true)
	if err != nil {
		return "", err
	}
	if status != http.StatusOK {
		return "", fmt.Errorf("get remote object %s: status %d", name, status)
	}
	var resp struct {
		Data struct {
			Description string `json:"Description"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return "", err
	}
	return resp.Data.Description, nil
}

// remoteObjectTags returns the tags of an object on the remote server.
func remoteObjectTags(state *scenarioContext, name string) ([]string, error) {
	status, body, err := httpRequest(state, http.MethodGet, "/api/v1/objects/"+name, nil, true)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("get remote object %s: status %d", name, status)
	}
	var resp struct {
		Data struct {
			Tags []string `json:"Tags"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, err
	}
	return resp.Data.Tags, nil
}

// cliInvocation describes one CLI subprocess in a concurrent batch. An empty
// dataRoot means the scenario's own store; a non-empty one lets a scenario act
// as a second host with its own isolated store.
type cliInvocation struct {
	args     []string
	dataRoot string
}

// cliOutcome is the recorded result of one CLI subprocess.
type cliOutcome struct {
	stdout []byte
	stderr []byte
	code   int
	err    error
}

// concurrentServerEnv builds the environment for a CLI subprocess rooted at
// dataRoot and pointed at the scenario's remote server.
func concurrentServerEnv(state *scenarioContext, dataRoot string) []string {
	env := baseEnv(dataRoot)
	if state.server != nil && !state.disableServer {
		env = append(env,
			"TOPSAILAI_DATA_SERVER_URL="+state.server.url,
			"TOPSAILAI_DATA_SERVER_TOKEN="+state.server.token,
			"TOPSAILAI_DATA_SERVER_USER_ID="+bddSpaceID,
		)
	}
	return env
}

// runCLIConcurrently starts every invocation as its own subprocess before
// waiting for any of them, so the commands genuinely overlap instead of running
// one after another. Each invocation runs against its own data root, which is
// what lets two hosts act at the same time.
func runCLIConcurrently(state *scenarioContext, invocations []cliInvocation) ([]cliOutcome, error) {
	outcomes := make([]cliOutcome, len(invocations))
	cmds := make([]*exec.Cmd, len(invocations))
	stdouts := make([]bytes.Buffer, len(invocations))
	stderrs := make([]bytes.Buffer, len(invocations))
	for i, inv := range invocations {
		dataRoot := inv.dataRoot
		if dataRoot == "" {
			dataRoot = state.dataRoot
		}
		cmd := exec.Command(suiteBinary, inv.args...)
		cmd.Env = concurrentServerEnv(state, dataRoot)
		cmd.Stdout = &stdouts[i]
		cmd.Stderr = &stderrs[i]
		if err := cmd.Start(); err != nil {
			return nil, fmt.Errorf("start concurrent CLI %v: %w", inv.args, err)
		}
		cmds[i] = cmd
	}
	for i, cmd := range cmds {
		err := cmd.Wait()
		code := 0
		if err != nil {
			code = 1
			if exitErr, ok := err.(*exec.ExitError); ok {
				code = exitErr.ExitCode()
			}
		}
		outcomes[i] = cliOutcome{stdout: stdouts[i].Bytes(), stderr: stderrs[i].Bytes(), code: code, err: err}
	}
	return outcomes, nil
}

// runCLIAtDataRoot runs the CLI against an explicit data root and returns the
// outcome without touching state.result, so a scenario can inspect a second
// host without disturbing the last command result.
func runCLIAtDataRoot(state *scenarioContext, dataRoot string, args []string, input io.Reader) cliOutcome {
	cmd := exec.Command(suiteBinary, args...)
	cmd.Env = concurrentServerEnv(state, dataRoot)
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
	return cliOutcome{stdout: stdout.Bytes(), stderr: stderr.Bytes(), code: code, err: err}
}

// hostDataRoot returns the isolated data root for a named host, creating it on
// first use. Two hosts sharing one scenario is how a scenario proves that two
// independent stores converge on one remote.
func hostDataRoot(state *scenarioContext, host string) (string, error) {
	root := filepath.Join(state.root, "host-"+host, "data")
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", fmt.Errorf("create host %q data root: %w", host, err)
	}
	return root, nil
}
