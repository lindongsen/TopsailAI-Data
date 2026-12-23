package cli

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
	"github.com/topsailai/topsailai_data/pkg/server"
)

// runCatContentCLI runs one "cat-content" invocation and returns stdout.
func runCatContentCLI(t *testing.T, ctx context.Context, mgr *manager.Manager, args ...string) string {
	t.Helper()
	var out string
	out = captureStdout(t, func() {
		if err := Run(ctx, mgr, append([]string{"cat-content"}, args...)); err != nil {
			t.Fatalf("cat-content %v failed: %v", args, err)
		}
	})
	return out
}

// runCatContentError runs one "cat-content" invocation and returns its error.
func runCatContentError(t *testing.T, ctx context.Context, mgr *manager.Manager, args ...string) error {
	t.Helper()
	var err error
	captureStdout(t, func() {
		err = Run(ctx, mgr, append([]string{"cat-content"}, args...))
	})
	return err
}

func TestCatContentPrintsAllMarkdownFiles(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":        "# Demo\n",
		"notes/a.md":     "alpha\n",
		"notes/b.md":     "beta\n",
		"notes/skip.txt": "not markdown\n",
	})

	out := runCatContentCLI(t, ctx, mgr, "demo")

	wantOrder := []string{"--- file: demo.md ---", "--- file: notes/a.md ---", "--- file: notes/b.md ---"}
	last := -1
	for _, marker := range wantOrder {
		idx := strings.Index(out, marker)
		if idx < 0 {
			t.Fatalf("missing marker %q in output:\n%s", marker, out)
		}
		if idx < last {
			t.Fatalf("markers out of sorted order in output:\n%s", out)
		}
		last = idx
	}
	for _, want := range []string{"# Demo", "alpha", "beta"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing content %q in output:\n%s", want, out)
		}
	}
	if strings.Contains(out, "not markdown") {
		t.Fatalf("a non-markdown file must not be printed:\n%s", out)
	}
}

func TestCatContentNamedFilesOnly(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":    "# Demo\n",
		"notes/a.md": "alpha\n",
	})

	out := runCatContentCLI(t, ctx, mgr, "demo", "notes/a.md")
	if !strings.Contains(out, "alpha") {
		t.Fatalf("expected the named file content, got:\n%s", out)
	}
	if strings.Contains(out, "# Demo") {
		t.Fatalf("an unnamed file must not be printed:\n%s", out)
	}
}

func TestCatContentEmptyResultWhenNoExtraMarkdown(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "solo", map[string]string{
		"solo.md":  "# Solo\n",
		"blob.bin": "xx",
	})

	// Only the mandatory boundary Markdown remains, which is printed alone.
	out := runCatContentCLI(t, ctx, mgr, "solo")
	if !strings.Contains(out, "--- file: solo.md ---") || !strings.Contains(out, "# Solo") {
		t.Fatalf("expected the boundary markdown, got:\n%s", out)
	}
	if strings.Count(out, "--- file:") != 1 {
		t.Fatalf("expected exactly one file marker, got:\n%s", out)
	}
}

func TestCatContentJSONShapeAndNoMarkdownMatch(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md": "# Demo\n",
		"pic.png": "\x00\x01binary",
	})

	out := runCatContentCLI(t, ctx, mgr, "demo", "--format", "json")
	var parsed []map[string]any
	if err := json.Unmarshal([]byte(out), &parsed); err != nil {
		t.Fatalf("expected JSON output, got %q: %v", out, err)
	}
	if len(parsed) != 1 {
		t.Fatalf("expected one result entry, got %v", parsed)
	}
	if parsed[0]["file"] != "demo.md" {
		t.Fatalf("unexpected entry: %v", parsed[0])
	}
}

func TestCatContentControlsOutputSize(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	big := strings.Repeat("x", 200)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":    big,
		"notes/a.md": "small\n",
	})

	out := runCatContentCLI(t, ctx, mgr, "demo", "--max-bytes", "50")
	if strings.Contains(out, "small") {
		t.Fatalf("a file beyond the budget must be omitted, got:\n%s", out)
	}
	if !strings.Contains(out, "omitted: output limit reached") {
		t.Fatalf("expected an omission marker, got:\n%s", out)
	}
	if strings.Contains(out, strings.Repeat("x", 60)) {
		t.Fatalf("output was not bounded:\n%s", out)
	}
}

func TestCatContentSkipsBinaryFiles(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":  "# Demo\n",
		"weird.md": "\x00\x01\x02binary",
	})

	out := runCatContentCLI(t, ctx, mgr, "demo")
	if !strings.Contains(out, "skipped: binary content") {
		t.Fatalf("expected a binary skip marker, got:\n%s", out)
	}
	if strings.Contains(out, "\x00") {
		t.Fatalf("binary bytes must never reach output:\n%s", out)
	}
}

func TestCatContentDoesNotChangeReadCount(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":    "# Demo\n",
		"notes/a.md": "alpha\n",
	})

	before, err := mgr.GetObjectStat(ctx, models.ObjectID("demo"))
	if err != nil {
		t.Fatalf("stat before: %v", err)
	}
	runCatContentCLI(t, ctx, mgr, "demo")
	after, err := mgr.GetObjectStat(ctx, models.ObjectID("demo"))
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if after.ReadCount != before.ReadCount {
		t.Fatalf("read count changed by cat-content: %d -> %d", before.ReadCount, after.ReadCount)
	}
	if after.WriteCount != before.WriteCount {
		t.Fatalf("write count changed by cat-content: %d -> %d", before.WriteCount, after.WriteCount)
	}
}

func TestCatContentErrors(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md": "# Demo\n",
	})

	if err := runCatContentError(t, ctx, mgr); err == nil {
		t.Fatal("expected an error when the object id is missing")
	}
	if err := runCatContentError(t, ctx, mgr, "nosuchobject"); err == nil {
		t.Fatal("expected an error for an unknown object")
	}
	if err := runCatContentError(t, ctx, mgr, "demo", "--format", "xml"); err == nil {
		t.Fatal("expected an error for an invalid format")
	}
}

// TestCatContentAgainstServerDoesNotCountRead verifies the remote path: the
// HTTP backend sends quiet=1 and the server answers without recording a read,
// so a remote inspection leaves the remote read counter untouched.
func TestCatContentAgainstServerDoesNotCountRead(t *testing.T) {
	remoteMgr, _, ctx := setupManager(t)
	createObjectWithFiles(t, ctx, remoteMgr, "demo", map[string]string{
		"demo.md":    "# Demo\n",
		"notes/a.md": "alpha\n",
	})

	srv := httptest.NewServer(server.New(remoteMgr, &server.Config{
		Token:        testServerToken,
		MaxBodyBytes: 32 * 1024 * 1024,
	}).Handler())
	defer srv.Close()

	remoteBackend := backend.NewHTTPBackend(srv.URL, testServerToken, testSpaceID)
	before, err := remoteMgr.GetObjectStat(ctx, models.ObjectID("demo"))
	if err != nil {
		t.Fatalf("stat before: %v", err)
	}

	var out string
	out = captureStdout(t, func() {
		if err := Run(ctx, remoteBackend, []string{"cat-content", "demo"}); err != nil {
			t.Fatalf("remote cat-content failed: %v", err)
		}
	})
	if !strings.Contains(out, "alpha") {
		t.Fatalf("expected the remote content, got:\n%s", out)
	}

	after, err := remoteMgr.GetObjectStat(ctx, models.ObjectID("demo"))
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if after.ReadCount != before.ReadCount {
		t.Fatalf("remote read count changed: %d -> %d", before.ReadCount, after.ReadCount)
	}
}

// TestCatContentMaxBytesMinusOneLiftsTheLimit verifies -1 means no limit, so a
// file larger than the default file read window is printed in full.
func TestCatContentMaxBytesMinusOneLiftsTheLimit(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	big := strings.Repeat("y", 40000) + "\n"
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{"demo.md": big})

	capped := runCatContentCLI(t, ctx, mgr, "demo")
	if strings.Contains(capped, big) {
		t.Fatal("the default budget must bound the output")
	}
	full := runCatContentCLI(t, ctx, mgr, "demo", "--max-bytes", "-1")
	if !strings.Contains(full, big) {
		t.Fatal("--max-bytes -1 must print the complete file")
	}
}

// TestCatContentUnknownNamedFileIsAnError verifies a named file that does not
// exist inside the object is reported as an error, not silently skipped.
func TestCatContentUnknownNamedFileIsAnError(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{"demo.md": "# Demo\n"})

	err := runCatContentError(t, ctx, mgr, "demo", "notes/nope.md")
	if err == nil {
		t.Fatal("expected an error for a missing named file")
	}
}
