package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/filetool"
)

func TestFileMoveCommand(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md":       "marker",
		"open/entry.md": "body",
	})
	out := runFileCommand(t, ctx, mgr, "mv", "open/entry.md", "done/entry.md", "--object", "demo")
	if strings.TrimSpace(out) != "OK" {
		t.Fatalf("output = %q", out)
	}
	if got := readObjectFile(t, ctx, mgr, "demo", "done/entry.md"); got != "body" {
		t.Fatalf("destination = %q", got)
	}
	if err := runFileCommandError(t, ctx, mgr, "read", "open/entry.md", "--object", "demo"); err == nil {
		t.Fatal("source still exists")
	}
}

func TestFileMoveCommandRefusesAndForcesOverwrite(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md": "marker", "source.md": "source", "destination.md": "destination",
	})
	err := runFileCommandError(t, ctx, mgr, "mv", "source.md", "destination.md", "--object", "demo")
	if err == nil || !strings.Contains(err.Error(), "pass --force") {
		t.Fatalf("overwrite refusal = %v", err)
	}
	if got := readObjectFile(t, ctx, mgr, "demo", "destination.md"); got != "destination" {
		t.Fatalf("destination changed = %q", got)
	}
	runFileCommand(t, ctx, mgr, "mv", "source.md", "destination.md", "--force", "--object", "demo")
	if got := readObjectFile(t, ctx, mgr, "demo", "destination.md"); got != "source" {
		t.Fatalf("forced destination = %q", got)
	}
}

func TestFileMoveCommandProtectsBoundaryAndFolders(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md": "marker", "notes/a.md": "a", "other/b.md": "b",
	})
	for _, args := range [][]string{
		{"mv", "demo.md", "index.md", "--object", "demo"},
		{"mv", "notes/a.md", "demo.md", "--force", "--object", "demo"},
		{"mv", "notes", "archive", "--object", "demo"},
		{"mv", "notes/a.md", "other", "--force", "--object", "demo"},
	} {
		if err := runFileCommandError(t, ctx, mgr, args...); err == nil {
			t.Fatalf("expected refusal for %v", args)
		}
	}
}

func TestFileListCommandSortLimitAndTotal(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{
		"demo.md": "marker", "notes/a.md": "a", "notes/c.md": "c", "notes/b.md": "b", "notes/nested/x.md": "x",
	})
	out := runFileCommand(t, ctx, mgr, "list", "notes", "--sort", "name:desc", "--limit", "2", "--format", "json", "--object", "demo")
	var result filetool.FileList
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	if result.Folder != "notes" || result.Total != 3 || strings.Join(result.Files, ",") != "c.md,b.md" {
		t.Fatalf("result = %+v", result)
	}
}

func TestFileListCommandRejectsInvalidOptions(t *testing.T) {
	mgr, ctx := setupFileManager(t, 0, nil)
	createObjectWithFiles(t, ctx, mgr, "demo", map[string]string{"demo.md": "marker"})
	for _, args := range [][]string{
		{"list", ".", "--limit", "-1", "--object", "demo"},
		{"list", ".", "--sort", "size:asc", "--object", "demo"},
	} {
		if err := runFileCommandError(t, ctx, mgr, args...); err == nil {
			t.Fatalf("expected invalid options for %v", args)
		}
	}
}
