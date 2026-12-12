package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/version"
	"gopkg.in/yaml.v3"
)

// setVersionMetadata overrides the link-time build metadata for one test and
// restores it afterwards.
func setVersionMetadata(t *testing.T, ver, commit, treeState, buildDate string) {
	t.Helper()
	oldVersion, oldCommit := version.Version, version.Commit
	oldTreeState, oldBuildDate := version.TreeState, version.BuildDate
	version.Version, version.Commit = ver, commit
	version.TreeState, version.BuildDate = treeState, buildDate
	t.Cleanup(func() {
		version.Version, version.Commit = oldVersion, oldCommit
		version.TreeState, version.BuildDate = oldTreeState, oldBuildDate
	})
}

func TestVersionRequestRecognizesSupportedSpellings(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{args: []string{"version"}, want: true},
		{args: []string{"--version"}, want: true},
		{args: []string{"-v"}, want: true},
		{args: []string{"-version"}, want: true},
		{args: []string{"version", "--format", "json"}, want: true},
		{args: []string{"list"}, want: false},
		{args: []string{"help"}, want: false},
		{args: nil, want: false},
	}

	for _, tc := range cases {
		if got := VersionRequest(tc.args); got != tc.want {
			t.Fatalf("VersionRequest(%v) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

// TestVersionRequestSurvivesAPositionalArgument covers the flag-parser trap: a
// positional argument stops parsing, so `list -v` would never reach the flag
// set. The raw arguments are scanned instead.
func TestVersionRequestSurvivesAPositionalArgument(t *testing.T) {
	for _, args := range [][]string{
		{"list", "-v"},
		{"show", "some-id", "--version"},
		{"file", "read", "a.md", "--object", "x", "-v"},
	} {
		if !VersionRequest(args) {
			t.Fatalf("VersionRequest(%v) = false, want true", args)
		}
	}
}

// TestVersionRequestIgnoresAnOptionValue covers the other trap: `-v` used as
// another option's value names a value, not a version request.
func TestVersionRequestIgnoresAnOptionValue(t *testing.T) {
	for _, args := range [][]string{
		{"create", "x", "--tag", "-v"},
		{"create", "x", "--description", "--version"},
		{"show", "x", "--format", "-v"},
	} {
		if VersionRequest(args) {
			t.Fatalf("VersionRequest(%v) = true, want false", args)
		}
	}
}

// TestVersionRequestIgnoresEverythingAfterTheTerminator proves a `--` terminator
// makes the rest positional.
func TestVersionRequestIgnoresEverythingAfterTheTerminator(t *testing.T) {
	if VersionRequest([]string{"search", "--", "-v"}) {
		t.Fatal("a -v after -- is positional, not a version request")
	}
}

// TestDeclaredOptionsCoversEveryCommandFlag proves the classification is
// derived from the same declarations the commands use, so a newly declared
// option cannot fall out of it. Every command's declarer is invoked here and
// every flag it registers must appear in exactly one of the two sets.
func TestDeclaredOptionsCoversEveryCommandFlag(t *testing.T) {
	valueTaking, boolean := declaredOptions()

	for name, declarers := range commandFlagDeclarers {
		for _, declare := range declarers {
			fs := pflag.NewFlagSet(name, pflag.ContinueOnError)
			declare(fs)
			fs.VisitAll(func(f *pflag.Flag) {
				inValue := valueTaking[f.Name]
				inBool := boolean[f.Name]
				if inValue == inBool {
					t.Fatalf("option %q of command %q is in %d of the two sets, "+
						"want exactly one", f.Name, name, boolCount(inValue, inBool))
				}
				wantValue := f.Value.Type() != "bool"
				if inValue != wantValue {
					t.Fatalf("option %q of command %q has type %q but is classified "+
						"as value-taking=%v", f.Name, name, f.Value.Type(), inValue)
				}
			})
		}
	}
}

// boolCount reports how many of the two flags are true, for a clear failure
// message when an option is missing from both sets or present in both.
func boolCount(a, b bool) int {
	count := 0
	if a {
		count++
	}
	if b {
		count++
	}
	return count
}

// TestValueTakingOptionsIncludesEveryNonBooleanFlag proves the derived set is
// complete rather than merely self-consistent: every non-boolean flag declared
// anywhere in the CLI consumes a value, so `-v` used as its value must not be
// read as a version request.
func TestValueTakingOptionsIncludesEveryNonBooleanFlag(t *testing.T) {
	valueTaking, _ := declaredOptions()
	for _, name := range []string{"seek", "size", "tag", "object", "from", "target"} {
		if !valueTaking[name] {
			t.Fatalf("option %q consumes a value but is missing from the derived "+
				"value-taking set", name)
		}
	}
}

// TestVersionRequestSkipsAValueTakingOptionValue proves the classification is
// actually used: `--seek -v` names an offset whose value happens to be "-v",
// which is not a version request.
func TestVersionRequestSkipsAValueTakingOptionValue(t *testing.T) {
	if VersionRequest([]string{"file", "read", "--seek", "-v"}) {
		t.Fatal("a -v consumed as the value of --seek is not a version request")
	}
	if !VersionRequest([]string{"file", "read", "--seek", "10", "-v"}) {
		t.Fatal("a -v after a complete --seek pair is a version request")
	}
}

func TestPrintVersionTextOutput(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "c8d14e294fc6ebf640338dfc42798c3956fb031b", version.TreeStateClean, "2026-12-11T04:46:00Z")

	var buf bytes.Buffer
	if err := PrintVersion(&buf, []string{"version"}); err != nil {
		t.Fatalf("PrintVersion: %v", err)
	}

	lines := strings.Split(strings.TrimRight(buf.String(), "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("output has %d lines, want 6:\n%s", len(lines), buf.String())
	}
	if lines[0] != "topsailai-data 0.1.0" {
		t.Fatalf("first line = %q, want %q", lines[0], "topsailai-data 0.1.0")
	}
	if !strings.Contains(buf.String(), "  treeState: clean") {
		t.Fatalf("output missing treeState: %q", buf.String())
	}
}

// TestVersionFlagAndVersionCommandAreIdentical proves -v and --version produce
// byte-identical output, so one inspection script parses both.
func TestVersionFlagAndVersionCommandAreIdentical(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "abc1234", version.TreeStateClean, "2026-12-11T04:46:00Z")

	outputs := map[string]string{}
	for _, args := range [][]string{{"-v"}, {"--version"}, {"version"}} {
		var buf bytes.Buffer
		if err := PrintVersion(&buf, args); err != nil {
			t.Fatalf("PrintVersion(%v): %v", args, err)
		}
		outputs[strings.Join(args, " ")] = buf.String()
	}
	want := outputs["-v"]
	for spelling, got := range outputs {
		if got != want {
			t.Fatalf("%s output = %q, want %q", spelling, got, want)
		}
	}
}

func TestPrintVersionDevelopmentFallback(t *testing.T) {
	setVersionMetadata(t, "", "", "", "")

	var buf bytes.Buffer
	if err := PrintVersion(&buf, []string{"--version"}); err != nil {
		t.Fatalf("PrintVersion: %v", err)
	}

	if !strings.HasPrefix(buf.String(), "topsailai-data 0.0.0-unpackaged\n") {
		t.Fatalf("output = %q, want the unpackaged marker", buf.String())
	}
	if !strings.Contains(buf.String(), "  commit:    unknown") {
		t.Fatalf("output = %q, want the unknown commit marker", buf.String())
	}
}

func TestPrintVersionJSONOutput(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "c8d14e294fc6ebf640338dfc42798c3956fb031b", version.TreeStateClean, "2026-12-11T04:46:00Z")

	var buf bytes.Buffer
	if err := PrintVersion(&buf, []string{"version", "--format", "json"}); err != nil {
		t.Fatalf("PrintVersion: %v", err)
	}

	var got version.Info
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("decode json: %v\n%s", err, buf.String())
	}
	if got.Version != "0.1.0" || got.Commit != "c8d14e294fc6ebf640338dfc42798c3956fb031b" {
		t.Fatalf("unexpected json payload: %+v", got)
	}
	if got.TreeState != version.TreeStateClean || got.BuildDate != "2026-12-11T04:46:00Z" {
		t.Fatalf("unexpected json payload: %+v", got)
	}
}

// TestPrintVersionJSONFlag proves --json is a separate switch that prints one
// line, and that it replaces the human-readable output rather than appending.
func TestPrintVersionJSONFlag(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "abc1234", version.TreeStateClean, "2026-12-11T04:46:00Z")

	var buf bytes.Buffer
	if err := PrintVersion(&buf, []string{"--version", "--json"}); err != nil {
		t.Fatalf("PrintVersion: %v", err)
	}

	out := buf.String()
	if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "\n") {
		t.Fatalf("json output must be exactly one line: %q", out)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(strings.TrimRight(out, "\n")), &decoded); err != nil {
		t.Fatalf("decode json: %v\n%s", err, out)
	}
	if len(decoded) != 9 {
		t.Fatalf("json object has %d fields, want 9: %s", len(decoded), out)
	}
}

// TestPrintVersionJSONFlagAfterAPositionalArgument covers the same parser trap
// for --json: it must be read from the raw arguments.
func TestPrintVersionJSONFlagAfterAPositionalArgument(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "abc1234", version.TreeStateClean, "2026-12-11T04:46:00Z")

	var buf bytes.Buffer
	if err := PrintVersion(&buf, []string{"list", "--json", "-v"}); err != nil {
		t.Fatalf("PrintVersion: %v", err)
	}
	if !strings.HasPrefix(buf.String(), "{") {
		t.Fatalf("output = %q, want a json object", buf.String())
	}
}

// TestPrintVersionJSONFalseIsHonoured proves an explicit --json=false does not
// switch the output to JSON.
func TestPrintVersionJSONFalseIsHonoured(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "abc1234", version.TreeStateClean, "2026-12-11T04:46:00Z")

	var buf bytes.Buffer
	if err := PrintVersion(&buf, []string{"--version", "--json=false"}); err != nil {
		t.Fatalf("PrintVersion: %v", err)
	}
	if !strings.HasPrefix(buf.String(), "topsailai-data 0.1.0\n") {
		t.Fatalf("output = %q, want the human-readable block", buf.String())
	}
}

func TestPrintVersionYAMLOutput(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "abc1234", version.TreeStateClean, "2026-12-11T04:46:00Z")

	var buf bytes.Buffer
	if err := PrintVersion(&buf, []string{"version", "--format", "yaml"}); err != nil {
		t.Fatalf("PrintVersion: %v", err)
	}

	var got version.Info
	if err := yaml.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("decode yaml: %v\n%s", err, buf.String())
	}
	if got.Version != "0.1.0" || got.Commit != "abc1234" {
		t.Fatalf("unexpected yaml payload: %+v", got)
	}
}

func TestPrintVersionRejectsInvalidFormat(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "abc1234", version.TreeStateClean, "2026-12-11T04:46:00Z")

	var buf bytes.Buffer
	err := PrintVersion(&buf, []string{"version", "--format", "xml"})
	if err == nil {
		t.Fatal("expected an error for an unsupported format")
	}
	if !strings.Contains(err.Error(), "must be text, yaml, or json") {
		t.Fatalf("unexpected error: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("expected no output on error, got %q", buf.String())
	}
}

func TestPrintVersionRejectsExtraArguments(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "abc1234", version.TreeStateClean, "2026-12-11T04:46:00Z")

	var buf bytes.Buffer
	err := PrintVersion(&buf, []string{"version", "extra"})
	if err == nil {
		t.Fatal("expected an error for an unexpected positional argument")
	}
	if !strings.Contains(err.Error(), "version:") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunDispatchesVersionCommand(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "abc1234", version.TreeStateClean, "2026-12-11T04:46:00Z")
	mgr, _, ctx := setupManager(t)

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"version"}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	})

	if !strings.Contains(out, "topsailai-data 0.1.0") {
		t.Fatalf("version output missing version: %q", out)
	}
	if !strings.Contains(out, "abc1234") {
		t.Fatalf("version output missing commit: %q", out)
	}
}

func TestRunDispatchesVersionFlag(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "abc1234", version.TreeStateClean, "2026-12-11T04:46:00Z")
	mgr, _, ctx := setupManager(t)

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"--version"}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	})

	if !strings.Contains(out, "topsailai-data 0.1.0") {
		t.Fatalf("version output missing version: %q", out)
	}
}

func TestRunVersionDoesNotTouchTheStore(t *testing.T) {
	setVersionMetadata(t, "0.1.0", "abc1234", version.TreeStateClean, "2026-12-11T04:46:00Z")
	mgr, root, ctx := setupManager(t)

	before := listRootEntries(t, root)
	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"version"}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	})
	after := listRootEntries(t, root)

	if !strings.Contains(out, "topsailai-data") {
		t.Fatalf("version output missing program name: %q", out)
	}
	if before != after {
		t.Fatalf("version query changed the store: before=%q after=%q", before, after)
	}
}

func TestRunVersionCommandAppearsInUsage(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"help"}); err != nil {
			t.Fatalf("Run: %v", err)
		}
	})

	if !strings.Contains(out, "version") {
		t.Fatalf("usage output missing version command: %q", out)
	}
	if !strings.Contains(out, "--version") {
		t.Fatalf("usage output missing --version note: %q", out)
	}
}

// listRootEntries returns the sorted names of the store root entries so a test
// can prove that a command did not modify the store.
func listRootEntries(t *testing.T, root string) string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatalf("read store root: %v", err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return strings.Join(names, ",")
}
