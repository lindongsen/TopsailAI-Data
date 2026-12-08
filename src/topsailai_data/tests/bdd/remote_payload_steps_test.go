package bdd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/cucumber/godog"
)

// registerRemotePayloadSteps registers the steps that prove the remote backend
// covers payload discovery and interrupted-creation cleanup, which previously
// returned "not implemented" and broke "show" and "gc" in remote mode.
func registerRemotePayloadSteps(ctx *godog.ScenarioContext) {
	ctx.Step(`^the server has a creating object "([^"]+)"$`, serverHasCreatingObject)
	ctx.Step(`^I run the CLI with "([^"]*)"$`, runCLIWithArguments)
}

// runCLIWithArguments runs one CLI command line against the scenario store and
// the running remote server, so a scenario can exercise a command that has no
// dedicated step definition. The arguments are split on spaces.
func runCLIWithArguments(ctx context.Context, commandLine string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	args := strings.Fields(commandLine)
	if len(args) == 0 {
		return fmt.Errorf("empty command line")
	}
	runCLIWithServer(ctx, state, args, strings.NewReader(""))
	return nil
}

// serverHasCreatingObject publishes a metadata record with status "creating"
// directly into the running server's store, simulating a creation that was
// interrupted after the record was written but before the payload completed.
// The record is written under the same hash layout the local adapter uses, so
// the server's own enumeration finds it.
func serverHasCreatingObject(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if state.server == nil {
		return fmt.Errorf("no server running")
	}

	digest := sha256.Sum256([]byte(name))
	hash := hex.EncodeToString(digest[:])
	leaf := filepath.Join(state.server.dataRoot, "meta", hash[:2], hash[2:4], hash[4:6], hash)
	if err := os.MkdirAll(leaf, 0o755); err != nil {
		return fmt.Errorf("create metadata leaf: %w", err)
	}

	now := time.Now().UTC()
	record := map[string]interface{}{
		"ID":            name,
		"Name":          name,
		"Path":          "2026/1208/1200/" + name,
		"Description":   "interrupted creation",
		"Status":        "creating",
		"SchemaVersion": 2,
		"CreatedAt":     now,
		"UpdatedAt":     now,
		"DeletedAt":     nil,
		"CeasedAt":      nil,
		"DataRef":       "2026/1208/1200/" + name,
	}
	encoded, err := json.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode metadata: %w", err)
	}
	if err := os.WriteFile(filepath.Join(leaf, "metadata.json"), encoded, 0o644); err != nil {
		return fmt.Errorf("write metadata: %w", err)
	}
	return nil
}
