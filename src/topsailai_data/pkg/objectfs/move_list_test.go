package objectfs

import (
	"errors"
	"reflect"
	"testing"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/filetool"
)

func TestObjectFSMoveFileAndList(t *testing.T) {
	mgr, ctx := newTestManager(t)
	createObject(t, ctx, mgr, "demo", map[string]string{
		"demo.md":           "marker",
		"open/a.md":         "a",
		"notes/c.md":        "c",
		"notes/b.md":        "b",
		"notes/nested/x.md": "x",
	})
	fs := newObjectFS(t, ctx, mgr, "demo")
	if err := fs.MoveFile("open/a.md", "notes/a.md", false); err != nil {
		t.Fatalf("move: %v", err)
	}
	if _, err := fs.ReadFile("open/a.md"); !errors.Is(err, apperrors.ErrObjectNotFound) {
		t.Fatalf("source still visible: %v", err)
	}
	result, err := filetool.ListFiles("notes", filetool.ListFilesOptions{Sort: "name:desc", Limit: 2, FS: fs})
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 3 || !reflect.DeepEqual(result.Files, []string{"c.md", "b.md"}) {
		t.Fatalf("result = %+v", result)
	}
}

func TestObjectFSMoveFileProtectsBoundary(t *testing.T) {
	mgr, ctx := newTestManager(t)
	createObject(t, ctx, mgr, "demo", map[string]string{"demo.md": "marker", "a.md": "a"})
	fs := newObjectFS(t, ctx, mgr, "demo")
	if err := fs.MoveFile("demo.md", "archive/demo.md", false); !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("boundary error = %v", err)
	}
	if err := fs.MoveFile("a.md", "demo.md", true); !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("boundary destination error = %v", err)
	}
}
