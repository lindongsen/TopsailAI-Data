package version

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// setBuildMetadata overrides the link-time variables for one test and restores
// them afterwards, so tests do not leak state into each other.
func setBuildMetadata(t *testing.T, version, commit, treeState, buildDate string) {
	t.Helper()
	oldVersion, oldCommit := Version, Commit
	oldTreeState, oldBuildDate := TreeState, BuildDate
	Version, Commit, TreeState, BuildDate = version, commit, treeState, buildDate
	t.Cleanup(func() {
		Version, Commit, TreeState, BuildDate = oldVersion, oldCommit, oldTreeState, oldBuildDate
	})
}

func TestGetFallsBackToDevelopmentMarkers(t *testing.T) {
	setBuildMetadata(t, "", "", "", "")

	got := Get()
	if got.Version != UnpackagedVersion {
		t.Fatalf("Version = %q, want %q", got.Version, UnpackagedVersion)
	}
	if got.Commit != UnknownCommit {
		t.Fatalf("Commit = %q, want %q", got.Commit, UnknownCommit)
	}
	if got.TreeState != UnknownTreeState {
		t.Fatalf("TreeState = %q, want %q", got.TreeState, UnknownTreeState)
	}
	if got.BuildDate != UnknownBuildDate {
		t.Fatalf("BuildDate = %q, want %q", got.BuildDate, UnknownBuildDate)
	}
}

func TestGetReturnsInjectedMetadata(t *testing.T) {
	setBuildMetadata(t, "0.1.0", "c8d14e294fc6ebf640338dfc42798c3956fb031b", TreeStateClean, "2026-12-11T04:46:00Z")

	got := Get()
	if got.Version != "0.1.0" {
		t.Fatalf("Version = %q, want 0.1.0", got.Version)
	}
	if got.Commit != "c8d14e294fc6ebf640338dfc42798c3956fb031b" {
		t.Fatalf("Commit = %q, want the full hash", got.Commit)
	}
	if got.TreeState != TreeStateClean {
		t.Fatalf("TreeState = %q, want %q", got.TreeState, TreeStateClean)
	}
	if got.BuildDate != "2026-12-11T04:46:00Z" {
		t.Fatalf("BuildDate = %q, want 2026-12-11T04:46:00Z", got.BuildDate)
	}
}

func TestGetFillsOnlyMissingFields(t *testing.T) {
	setBuildMetadata(t, "0.9.0", "", "", "")

	got := Get()
	if got.Version != "0.9.0" {
		t.Fatalf("Version = %q, want 0.9.0", got.Version)
	}
	if got.Commit != UnknownCommit {
		t.Fatalf("Commit = %q, want %q", got.Commit, UnknownCommit)
	}
	if got.TreeState != UnknownTreeState {
		t.Fatalf("TreeState = %q, want %q", got.TreeState, UnknownTreeState)
	}
	if got.BuildDate != UnknownBuildDate {
		t.Fatalf("BuildDate = %q, want %q", got.BuildDate, UnknownBuildDate)
	}
}

// TestGetAlwaysReportsTheRunningBinary proves the four fields that describe the
// running binary are never a placeholder, because they are read from the runtime
// rather than injected.
func TestGetAlwaysReportsTheRunningBinary(t *testing.T) {
	setBuildMetadata(t, "", "", "", "")

	got := Get()
	if got.Component != Name {
		t.Fatalf("Component = %q, want %q", got.Component, Name)
	}
	if got.Toolchain != runtime.Version() {
		t.Fatalf("Toolchain = %q, want %q", got.Toolchain, runtime.Version())
	}
	if got.Compiler != runtime.Compiler {
		t.Fatalf("Compiler = %q, want %q", got.Compiler, runtime.Compiler)
	}
	if got.OS != runtime.GOOS || got.Arch != runtime.GOARCH {
		t.Fatalf("platform = %s/%s, want %s/%s", got.OS, got.Arch, runtime.GOOS, runtime.GOARCH)
	}
}

// TestToolchainCarriesNoPlatform proves the JSON toolchain value is the bare
// toolchain version, because os and arch are separate keys.
func TestToolchainCarriesNoPlatform(t *testing.T) {
	setBuildMetadata(t, "0.1.0", "abc", TreeStateClean, "2026-12-11T04:46:00Z")

	got := Get()
	if strings.Contains(got.Toolchain, "/") {
		t.Fatalf("Toolchain = %q, must not repeat the platform", got.Toolchain)
	}
}

func TestTextLayout(t *testing.T) {
	setBuildMetadata(t, "0.1.0", "c8d14e294fc6ebf640338dfc42798c3956fb031b", TreeStateClean, "2026-12-11T04:46:00Z")

	got := Get().Text()
	lines := strings.Split(got, "\n")
	if len(lines) != 6 {
		t.Fatalf("Text() has %d lines, want 6:\n%s", len(lines), got)
	}
	if lines[0] != "topsailai-data 0.1.0" {
		t.Fatalf("first line = %q, want %q", lines[0], "topsailai-data 0.1.0")
	}
	for _, want := range []string{
		"  commit:    c8d14e294fc6ebf640338dfc42798c3956fb031b",
		"  treeState: clean",
		"  buildDate: 2026-12-11T04:46:00Z",
		"  compiler:  " + runtime.Compiler,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("Text() missing %q:\n%s", want, got)
		}
	}
	if !strings.Contains(got, "  toolchain: "+runtime.Version()+" "+runtime.GOOS+"/"+runtime.GOARCH) {
		t.Fatalf("Text() missing the toolchain line:\n%s", got)
	}
}

// TestTextLabelsShareOneColumn proves every value starts in the same column, so
// a reader can scan the block. The column is measured after the padding that
// follows the label's colon, not at the colon itself.
func TestTextLabelsShareOneColumn(t *testing.T) {
	setBuildMetadata(t, "0.1.0", "abc", TreeStateClean, "2026-12-11T04:46:00Z")

	lines := strings.Split(Get().Text(), "\n")[1:]
	column := -1
	for _, line := range lines {
		colon := strings.Index(line, ":")
		if colon < 0 {
			t.Fatalf("line has no label separator: %q", line)
		}
		valueColumn := colon + 1
		for valueColumn < len(line) && line[valueColumn] == ' ' {
			valueColumn++
		}
		if column < 0 {
			column = valueColumn
			continue
		}
		if valueColumn != column {
			t.Fatalf("value column %d differs from %d in %q", valueColumn, column, line)
		}
	}
}

func TestInfoSerializesWithStableKeys(t *testing.T) {
	setBuildMetadata(t, "0.1.0", "abc", TreeStateClean, "2026-12-11T04:46:00Z")
	info := Get()

	jsonData, err := json.Marshal(info)
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	// The key order is fixed by the struct declaration, so a script can rely on
	// it and the object stays a single line.
	wantOrder := []string{
		`"component"`, `"version"`, `"commit"`, `"treeState"`,
		`"buildDate"`, `"toolchain"`, `"compiler"`, `"os"`, `"arch"`,
	}
	last := -1
	for _, key := range wantOrder {
		index := strings.Index(string(jsonData), key)
		if index < 0 {
			t.Fatalf("json output missing %s: %s", key, jsonData)
		}
		if index < last {
			t.Fatalf("json key %s is out of order: %s", key, jsonData)
		}
		last = index
	}
	if strings.Contains(string(jsonData), "\n") {
		t.Fatalf("json output must be one line: %s", jsonData)
	}

	yamlData, err := yaml.Marshal(info)
	if err != nil {
		t.Fatalf("marshal yaml: %v", err)
	}
	for _, key := range []string{"component:", "version:", "commit:", "treeState:", "buildDate:", "toolchain:", "compiler:", "os:", "arch:"} {
		if !strings.Contains(string(yamlData), key) {
			t.Fatalf("yaml output missing %s: %s", key, yamlData)
		}
	}
}

// TestInfoHasNineFields pins the field count, so a field cannot be dropped or
// added without updating the documented contract.
func TestInfoHasNineFields(t *testing.T) {
	setBuildMetadata(t, "0.1.0", "abc", TreeStateClean, "2026-12-11T04:46:00Z")

	var decoded map[string]any
	data, err := json.Marshal(Get())
	if err != nil {
		t.Fatalf("marshal json: %v", err)
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if len(decoded) != 9 {
		t.Fatalf("json object has %d fields, want 9: %s", len(decoded), data)
	}
}
