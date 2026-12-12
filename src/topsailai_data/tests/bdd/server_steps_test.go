package bdd

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/cucumber/godog"
)

// registerServerSteps registers the step definitions for the HTTP server
// feature. All operations go through the real server subprocess started by the
// scenario, exercised over the HTTP boundary with direct requests so status
// codes are asserted precisely.
func registerServerSteps(ctx *godog.ScenarioContext) {
	ctx.Step(`^I start the HTTP server on port (\d+)$`, startHTTPServer)
	ctx.Step(`^I check the server health$`, checkServerHealth)
	ctx.Step(`^the server should be healthy$`, serverShouldBeHealthy)
	ctx.Step(`^I create object "([^"]+)" via HTTP with description "([^"]+)"$`, createObjectViaHTTP)
	ctx.Step(`^I create object "([^"]+)" via HTTP with description "([^"]+)" and tags "([^"]+)"$`, createObjectViaHTTPWithTags)
	ctx.Step(`^I list objects via HTTP$`, listObjectsViaHTTP)
	ctx.Step(`^I get object "([^"]+)" via HTTP$`, getObjectViaHTTP)
	ctx.Step(`^I delete object "([^"]+)" via HTTP$`, deleteObjectViaHTTP)
	ctx.Step(`^I search for "([^"]+)" via HTTP$`, searchObjectsViaHTTP)
	ctx.Step(`^I add tag "([^"]+)" to object "([^"]+)" via HTTP$`, addTagViaHTTP)
	ctx.Step(`^I remove tag "([^"]+)" from object "([^"]+)" via HTTP$`, removeTagViaHTTP)
	ctx.Step(`^I read file "([^"]+)" from object "([^"]+)" via HTTP$`, readFileViaHTTP)
	ctx.Step(`^I write file "([^"]+)" to object "([^"]+)" via HTTP with content "([^"]+)"$`, writeFileViaHTTP)
	ctx.Step(`^the file "([^"]+)" should exist in object "([^"]+)"$`, fileShouldExistInObject)
	ctx.Step(`^the object "([^"]+)" should have tag "([^"]+)"$`, objectShouldHaveTag)
	ctx.Step(`^the object "([^"]+)" should not have tag "([^"]+)"$`, objectShouldNotHaveTag)
	ctx.Step(`^I make an unauthorized request to the server$`, makeUnauthorizedRequest)
	ctx.Step(`^the request should fail with status (\d+)$`, requestShouldFailWithStatus)
	ctx.Step(`^the output should contain the file content$`, outputShouldContainFileContent)
	ctx.Step(`^the object "([^"]+)" should exist$`, objectShouldExist)
	ctx.Step(`^the object "([^"]+)" should not exist$`, objectShouldNotExist)
	ctx.Step(`^the output should contain "([^"]+)"$`, outputShouldContain)
}

// startHTTPServer launches the real server subprocess for the scenario using the
// token configured by the "the server has token" step. The port argument from
// the feature is informational; a free loopback port is allocated instead.
func startHTTPServer(ctx context.Context, _ string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if state.server != nil {
		return nil
	}
	srv, err := startTestServer(state, state.serverToken)
	if err != nil {
		return err
	}
	state.server = srv
	state.disableServer = false
	return nil
}

// checkServerHealth probes the public health endpoint and records the result.
func checkServerHealth(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return httpCLIRequest(state, http.MethodGet, "/api/v1/health", nil, false)
}

// serverShouldBeHealthy verifies the health probe succeeded.
func serverShouldBeHealthy(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if state.result.code != 0 {
		return fmt.Errorf("server is not healthy: code=%d stderr=%q", state.result.code, state.result.stderr)
	}
	return nil
}

// createPayload builds the JSON create request body, seeding the object with a
// marker file so the manager accepts the create.
func createPayload(name, description string, tags []string) []byte {
	archive := buildTarArchive(name+".md", []byte("# "+name+"\n"))
	body := map[string]any{
		"name":        name,
		"description": description,
		"data":        archive,
	}
	if len(tags) > 0 {
		body["tags"] = tags
	}
	payload, _ := json.Marshal(body)
	return payload
}

func createObjectViaHTTP(ctx context.Context, name, description string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return httpCLIRequest(state, http.MethodPost, "/api/v1/objects", createPayload(name, description, nil), true)
}

func createObjectViaHTTPWithTags(ctx context.Context, name, description, tags string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	tagList := splitTags(tags)
	return httpCLIRequest(state, http.MethodPost, "/api/v1/objects", createPayload(name, description, tagList), true)
}

// splitTags splits a comma-separated tag list, trimming whitespace.
func splitTags(raw string) []string {
	parts := strings.Split(raw, ",")
	tags := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			tags = append(tags, p)
		}
	}
	return tags
}

func listObjectsViaHTTP(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return httpCLIRequest(state, http.MethodGet, "/api/v1/objects", nil, true)
}

func getObjectViaHTTP(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return httpCLIRequest(state, http.MethodGet, "/api/v1/objects/"+name, nil, true)
}

func deleteObjectViaHTTP(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return httpCLIRequest(state, http.MethodDelete, "/api/v1/objects/"+name, nil, true)
}

func searchObjectsViaHTTP(ctx context.Context, query string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return httpCLIRequest(state, http.MethodGet, "/api/v1/search?q="+query, nil, true)
}

func addTagViaHTTP(ctx context.Context, tag, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]string{"tag": tag})
	return httpCLIRequest(state, http.MethodPost, "/api/v1/objects/"+name+"/tags", payload, true)
}

func removeTagViaHTTP(ctx context.Context, tag, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return httpCLIRequest(state, http.MethodDelete, "/api/v1/objects/"+name+"/tags?tag="+tag, nil, true)
}

func readFileViaHTTP(ctx context.Context, path, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return httpCLIRequest(state, http.MethodGet, "/api/v1/objects/"+name+"/data/"+path, nil, true)
}

func writeFileViaHTTP(ctx context.Context, path, name, content string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return httpCLIRequest(state, http.MethodPut, "/api/v1/objects/"+name+"/data/"+path, []byte(content), true)
}

// fileShouldExistInObject verifies a file can be read back from the object.
func fileShouldExistInObject(ctx context.Context, path, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	status, _, err := httpRequest(state, http.MethodGet, "/api/v1/objects/"+name+"/data/"+path, nil, true)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("file %q does not exist in object %q: status %d", path, name, status)
	}
	return nil
}

// objectShouldHaveTag verifies the object carries the named tag on the server.
func objectShouldHaveTag(ctx context.Context, name, tag string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	tags, err := remoteObjectTags(state, name)
	if err != nil {
		return err
	}
	for _, t := range tags {
		if t == tag {
			return nil
		}
	}
	return fmt.Errorf("object %q does not have tag %q (has %v)", name, tag, tags)
}

// objectShouldNotHaveTag verifies the object does not carry the named tag.
func objectShouldNotHaveTag(ctx context.Context, name, tag string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	tags, err := remoteObjectTags(state, name)
	if err != nil {
		return err
	}
	for _, t := range tags {
		if t == tag {
			return fmt.Errorf("object %q unexpectedly has tag %q", name, tag)
		}
	}
	return nil
}

// makeUnauthorizedRequest issues a request without the authorization header.
func makeUnauthorizedRequest(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	_, _, err = httpRequest(state, http.MethodGet, "/api/v1/objects", nil, false)
	return err
}

// requestShouldFailWithStatus verifies the last HTTP response carried the
// expected status code.
func requestShouldFailWithStatus(ctx context.Context, status int) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if state.lastStatus != status {
		return fmt.Errorf("expected last status %d, got %d", status, state.lastStatus)
	}
	return nil
}

// outputShouldContainFileContent verifies a file read produced non-empty output.
func outputShouldContainFileContent(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if len(state.result.stdout) == 0 {
		return fmt.Errorf("expected file content in output, got empty")
	}
	return nil
}

// objectShouldExist verifies the object is present on the server.
func objectShouldExist(ctx context.Context, name string) error {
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

// objectShouldNotExist verifies the object is absent from the server.
func objectShouldNotExist(ctx context.Context, name string) error {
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

// outputShouldContain verifies the recorded command output contains a fragment.
func outputShouldContain(ctx context.Context, fragment string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if !strings.Contains(string(state.result.stdout), fragment) {
		return fmt.Errorf("expected output to contain %q, got %q", fragment, state.result.stdout)
	}
	return nil
}