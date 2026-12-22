package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/manager"
)

// runSearchContentCLI runs one "search-content" invocation and returns stdout.
func runSearchContentCLI(t *testing.T, ctx context.Context, mgr *manager.Manager, args ...string) string {
	t.Helper()
	var out string
	out = captureStdout(t, func() {
		if err := Run(ctx, mgr, append([]string{"search-content"}, args...)); err != nil {
			t.Fatalf("search-content %v failed: %v", args, err)
		}
	})
	return out
}

// runSearchContentError runs one "search-content" invocation and returns its error.
func runSearchContentError(t *testing.T, ctx context.Context, mgr *manager.Manager, args ...string) error {
	t.Helper()
	var err error
	captureStdout(t, func() {
		err = Run(ctx, mgr, append([]string{"search-content"}, args...))
	})
	return err
}

func TestSearchContentAcrossObjects(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "one", map[string]string{
		"one.md":      "# One\n\nthe quick brown Fox\n",
		"nested/a.md": "quick note\n",
		"ignored.txt": "quick inside a text file\n",
	})
	createObjectWithFiles(t, ctx, mgr, "two", map[string]string{
		"two.md": "# Two\n\nno hit here\n",
	})

	out := runSearchContentCLI(t, ctx, mgr, "quick", "--object", "one,two", "--format", "json")

	var parsed []map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("expected JSON output, got %q: %v", out, err)
	}
	if len(parsed) != 2 {
		t.Fatalf("expected two matching files, got %v", parsed)
	}
	if parsed[0]["object"] != "one" || parsed[0]["file"] != "nested/a.md" {
		t.Fatalf("unexpected first result: %v", parsed[0])
	}
	if parsed[1]["file"] != "one.md" {
		t.Fatalf("unexpected second result: %v", parsed[1])
	}
	for _, entry := range parsed {
		if entry["object"] != "one" {
			t.Fatalf("expected every hit to belong to object one, got %v", entry)
		}
	}
	if strings.Contains(out, "ignored.txt") {
		t.Fatalf("a non-markdown file must not be searched: %s", out)
	}
}

func TestSearchContentIsCaseInsensitiveByDefault(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md": "Alpha beta\n",
	})

	out := runSearchContentCLI(t, ctx, mgr, "alpha", "--object", "demo", "--format", "json")
	if !strings.Contains(out, "1:Alpha beta") {
		t.Fatalf("expected a case-insensitive match, got %q", out)
	}

	out = runSearchContentCLI(t, ctx, mgr, "alpha", "--object", "demo", "--case-sensitive", "--format", "json")
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("expected no case-sensitive match, got %q", out)
	}
}

func TestSearchContentShowsContextLines(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md": "alpha\nbeta\ngamma\n",
	})

	out := runSearchContentCLI(t, ctx, mgr, "beta", "--object", "demo", "--context", "1")
	for _, want := range []string{"1-alpha", "2:beta", "3-gamma"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in output, got %q", want, out)
		}
	}
}

func TestSearchContentNoMatchIsEmptyList(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md": "alpha\n",
	})

	out := runSearchContentCLI(t, ctx, mgr, "nothing-here", "--object", "demo", "--format", "json")
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("expected an empty list, got %q", out)
	}
}

func TestSearchContentRejectsInvalidPatternBeforeReading(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)

	err := runSearchContentError(t, ctx, mgr, "(", "--object", "missing")
	if err == nil {
		t.Fatal("expected an invalid pattern error")
	}
	if !strings.Contains(err.Error(), "invalid regular expression") {
		t.Fatalf("expected the pattern to be rejected, got %v", err)
	}
}

func TestSearchContentRejectsUnknownObject(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)

	err := runSearchContentError(t, ctx, mgr, "alpha", "--object", "nope")
	if err == nil {
		t.Fatal("expected an unknown object error")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected a not-found message, got %v", err)
	}
}

func TestSearchContentRequiresObjectAndPattern(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)

	err := runSearchContentError(t, ctx, mgr, "alpha")
	if err == nil || !strings.Contains(err.Error(), "--object <id> is required") {
		t.Fatalf("expected a required-object error, got %v", err)
	}

	err = runSearchContentError(t, ctx, mgr, "--object", "demo")
	if err == nil || !strings.Contains(err.Error(), "<pattern> is required") {
		t.Fatalf("expected a required-pattern error, got %v", err)
	}
}

func TestSearchContentRejectsUnsupportedFormat(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)

	err := runSearchContentError(t, ctx, mgr, "alpha", "--object", "demo", "--format", "xml")
	if err == nil || !strings.Contains(err.Error(), "unsupported format") {
		t.Fatalf("expected a format error, got %v", err)
	}
}

func TestSearchContentDeduplicatesObjectIds(t *testing.T) {
	got := objectIDs([]string{"a,b", "b", "c"})
	want := []string{"a", "b", "c"}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}
}
