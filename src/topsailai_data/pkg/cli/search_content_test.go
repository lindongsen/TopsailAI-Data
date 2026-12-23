package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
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

func TestSearchContentBoundsLargeOutputAndReportsCompleteCounts(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	mgr.Config().SearchContentMaxBytes = 1024
	var content strings.Builder
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&content, "needle line %03d with enough text to exceed the output budget\n", i)
	}
	createObjectWithFiles(t, ctx, mgr, "large", map[string]string{"large.md": content.String()})

	out := runSearchContentCLI(t, ctx, mgr, "needle", "--object", "large", "--format", "json")
	if len(out) > mgr.Config().SearchContentMaxBytes {
		t.Fatalf("output length = %d, want <= %d", len(out), mgr.Config().SearchContentMaxBytes)
	}
	var parsed []contentSearchFile
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("bounded output must remain valid JSON: %v\n%s", err, out)
	}
	last := parsed[len(parsed)-1]
	if !last.Truncated || last.TotalLines != 200 || last.TotalMatchingLines != 200 {
		t.Fatalf("truncation summary lost complete counts: %+v", last)
	}
	if last.ShownLines <= 0 || last.ShownLines >= last.TotalLines || last.ShownMatchingLines != last.ShownLines {
		t.Fatalf("unexpected shown counts: %+v", last)
	}
	if !strings.Contains(last.Message, "output truncated") {
		t.Fatalf("summary message = %q", last.Message)
	}
}

func TestSearchContentDoesNotIncrementReadCount(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "one", map[string]string{
		"one.md": "needle\n",
		"a.md":   "no match\n",
	})
	createObjectWithFiles(t, ctx, mgr, "two", map[string]string{
		"two.md": "nothing here\n",
	})

	before := make(map[models.ObjectID]uint64)
	for _, id := range []models.ObjectID{"one", "two"} {
		stat, err := mgr.GetObjectStat(ctx, id)
		if err != nil {
			t.Fatalf("stat before search for %s: %v", id, err)
		}
		before[id] = stat.ReadCount
	}

	_ = runSearchContentCLI(t, ctx, mgr, "needle", "--object", "one,two", "--format", "json")
	_ = runSearchContentCLI(t, ctx, mgr, "absent", "--object", "one,two", "--format", "json")

	for _, id := range []models.ObjectID{"one", "two"} {
		stat, err := mgr.GetObjectStat(ctx, id)
		if err != nil {
			t.Fatalf("stat after search for %s: %v", id, err)
		}
		if stat.ReadCount != before[id] {
			t.Fatalf("read_count for %s changed from %d to %d", id, before[id], stat.ReadCount)
		}
	}
}

func TestSearchContentDoesNotIncrementRemoteReadCount(t *testing.T) {
	remote, url := newRemoteServer(t)
	ctx := context.Background()
	createObjectWithFiles(t, ctx, remote, "remote", map[string]string{
		"remote.md": "needle\n",
		"other.md":  "no match\n",
	})
	before, err := remote.GetObjectStat(ctx, "remote")
	if err != nil {
		t.Fatalf("stat before remote search: %v", err)
	}
	cfg := &config.Config{SearchContentMaxBytes: config.DefaultSearchContentMaxBytes}
	client := backend.NewHTTPBackendWithConfig(url, testServerToken, testSpaceID, cfg)
	captureStdout(t, func() {
		if err := runSearchContent(ctx, client, []string{"needle", "--object", "remote", "--format", "json"}); err != nil {
			t.Fatalf("remote search-content: %v", err)
		}
	})
	after, err := remote.GetObjectStat(ctx, "remote")
	if err != nil {
		t.Fatalf("stat after remote search: %v", err)
	}
	if after.ReadCount != before.ReadCount {
		t.Fatalf("remote read_count changed from %d to %d", before.ReadCount, after.ReadCount)
	}
}
