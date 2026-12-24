package filetool

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMoveFileCreatesParentsAndRefusesOverwrite(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "open", "entry.md")
	destination := filepath.Join(root, "done", "entry.md")
	if err := os.MkdirAll(filepath.Dir(source), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(source, []byte("body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MoveFile(source, destination, false); err != nil {
		t.Fatalf("move: %v", err)
	}
	if data, err := os.ReadFile(destination); err != nil || string(data) != "body" {
		t.Fatalf("destination = %q, %v", data, err)
	}
	if err := os.WriteFile(source, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := MoveFile(source, destination, false); err == nil {
		t.Fatal("expected overwrite refusal")
	}
	if err := MoveFile(source, destination, true); err != nil {
		t.Fatalf("forced move: %v", err)
	}
	if data, _ := os.ReadFile(destination); string(data) != "new" {
		t.Fatalf("forced destination = %q", data)
	}
}

func TestMoveFileRejectsHardLinkAlias(t *testing.T) {
	root := t.TempDir()
	source := filepath.Join(root, "source.md")
	alias := filepath.Join(root, "alias.md")
	if err := os.WriteFile(source, []byte("body"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(source, alias); err != nil {
		t.Fatal(err)
	}
	if err := MoveFile(source, alias, true); !errors.Is(err, ErrInvalidParameter) {
		t.Fatalf("same-file alias error = %v", err)
	}
}

func TestMoveFileRejectsFolderAndMissingSource(t *testing.T) {
	root := t.TempDir()
	folder := filepath.Join(root, "folder")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := MoveFile(folder, filepath.Join(root, "moved"), false); !errors.Is(err, ErrInvalidParameter) {
		t.Fatalf("folder error = %v", err)
	}
	if err := MoveFile(filepath.Join(root, "missing"), filepath.Join(root, "moved"), false); !errors.Is(err, ErrFileNotFound) {
		t.Fatalf("missing error = %v", err)
	}
}

func TestListFilesSortLimitAndTotal(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{"a.md", "c.md", "b.md"} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	result, err := ListFiles(root, ListFilesOptions{Sort: "name:desc", Limit: 2})
	if err != nil {
		t.Fatal(err)
	}
	if result.Total != 3 || !reflect.DeepEqual(result.Files, []string{"c.md", "b.md"}) {
		t.Fatalf("result = %+v", result)
	}
}

func TestListFilesRejectsInvalidOptions(t *testing.T) {
	root := t.TempDir()
	if _, err := ListFiles(root, ListFilesOptions{Limit: -1}); !errors.Is(err, ErrInvalidParameter) {
		t.Fatalf("negative limit error = %v", err)
	}
	if _, err := ListFiles(root, ListFilesOptions{Sort: "size:asc"}); !errors.Is(err, ErrInvalidParameter) {
		t.Fatalf("invalid sort error = %v", err)
	}
}
