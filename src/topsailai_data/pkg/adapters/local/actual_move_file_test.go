package local

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// TestMoveFileMovesAcrossFolders proves the source is renamed, missing
// destination parents are created, and an empty source parent is removed.
func TestMoveFileMovesAcrossFolders(t *testing.T) {
	adapter, ctx, ref := deleteFixture(t, map[string]string{
		"obj.md":               "marker",
		"ledger/open/entry.md": "ledger body",
	})

	if err := adapter.MoveFile(ctx, ref, "ledger/open/entry.md", "ledger/done/entry.md", false); err != nil {
		t.Fatalf("move file: %v", err)
	}
	if _, err := adapter.StatFile(ctx, ref, "ledger/open/entry.md"); !errors.Is(err, apperrors.ErrObjectNotFound) {
		t.Fatalf("source still exists: %v", err)
	}
	rc, err := adapter.ReadFile(ctx, ref, "ledger/done/entry.md")
	if err != nil {
		t.Fatalf("read destination: %v", err)
	}
	defer rc.Close()
	buf := make([]byte, len("ledger body"))
	if _, err := rc.Read(buf); err != nil {
		t.Fatalf("read content: %v", err)
	}
	if string(buf) != "ledger body" {
		t.Fatalf("destination content = %q", buf)
	}
	layout, err := NewStoreLayout(adapter.root)
	if err != nil {
		t.Fatal(err)
	}
	objectDir, err := layout.ResolveObjectRef(ref)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(objectDir, "ledger", "open")); !os.IsNotExist(err) {
		t.Fatalf("empty source parent survived: %v", err)
	}
}

// TestMoveFileRefusesAndForcesOverwrite proves overwrite intent is explicit.
func TestMoveFileRefusesAndForcesOverwrite(t *testing.T) {
	adapter, ctx, ref := deleteFixture(t, map[string]string{
		"obj.md":      "marker",
		"source/a.md": "source",
		"target/a.md": "target",
	})

	err := adapter.MoveFile(ctx, ref, "source/a.md", "target/a.md", false)
	if !errors.Is(err, apperrors.ErrObjectExists) {
		t.Fatalf("expected object exists, got %v", err)
	}
	if err := adapter.MoveFile(ctx, ref, "source/a.md", "target/a.md", true); err != nil {
		t.Fatalf("forced move: %v", err)
	}
	rc, err := adapter.ReadFile(ctx, ref, "target/a.md")
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	buf := make([]byte, len("source"))
	if _, err := rc.Read(buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "source" {
		t.Fatalf("forced destination = %q", buf)
	}
}

// TestMoveFileProtectsBoundaryAndFolders proves a move never invalidates the
// object boundary and never hides recursive folder semantics behind mv.
func TestMoveFileProtectsBoundaryAndFolders(t *testing.T) {
	adapter, ctx, ref := deleteFixture(t, map[string]string{
		"obj.md":     "marker",
		"notes/a.md": "note",
		"other/b.md": "other",
	})

	for _, tc := range []struct {
		name        string
		source      string
		destination string
	}{
		{name: "boundary source", source: "obj.md", destination: "notes/index.md"},
		{name: "boundary destination", source: "notes/a.md", destination: "obj.md"},
		{name: "folder source", source: "notes", destination: "archive"},
		{name: "folder destination", source: "notes/a.md", destination: "other"},
		{name: "same path", source: "notes/a.md", destination: "notes/a.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := adapter.MoveFile(ctx, ref, tc.source, tc.destination, true)
			if err == nil {
				t.Fatal("expected move refusal")
			}
		})
	}
}

// TestMoveFileRejectsHardLinkAlias proves different path spellings cannot
// bypass the same-file guard and remove one link unexpectedly.
func TestMoveFileRejectsHardLinkAlias(t *testing.T) {
	adapter, ctx, ref := deleteFixture(t, map[string]string{"obj.md": "marker", "a.md": "a"})
	layout, err := NewStoreLayout(adapter.root)
	if err != nil {
		t.Fatal(err)
	}
	objectDir, err := layout.ResolveObjectRef(ref)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(objectDir, "a.md"), filepath.Join(objectDir, "alias.md")); err != nil {
		t.Fatal(err)
	}
	if err := adapter.MoveFile(ctx, ref, "a.md", "alias.md", true); !errors.Is(err, apperrors.ErrSourceDestinationSameFile) {
		t.Fatalf("expected same-file refusal, got %v", err)
	}
}

// TestMoveFileLogsRelativeIdentity proves the mutation log carries the
// object-relative source and destination without exposing the store root.
func TestMoveFileLogsRelativeIdentity(t *testing.T) {
	adapter, _, ref := deleteFixture(t, map[string]string{"obj.md": "marker", "a.md": "a"})
	var logs strings.Builder
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	if err := adapter.MoveFile(context.Background(), ref, "a.md", "done/a.md", false); err != nil {
		t.Fatal(err)
	}
	output := logs.String()
	if !strings.Contains(output, "moved payload file") || !strings.Contains(output, "source=a.md") || !strings.Contains(output, "destination=done/a.md") {
		t.Fatalf("move log = %q", output)
	}
	if strings.Contains(output, adapter.root) {
		t.Fatalf("move log exposed store root: %q", output)
	}
}
