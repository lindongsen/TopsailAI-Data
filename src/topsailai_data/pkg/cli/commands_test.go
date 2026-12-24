package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/topsailai/topsailai_data/pkg/adapters/local"
	"github.com/topsailai/topsailai_data/pkg/config"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
	"gopkg.in/yaml.v3"
)

// cliPayloadDir resolves a relative adapter reference for filesystem assertions.
func cliPayloadDir(t *testing.T, mgr *manager.Manager, obj *models.Object) string {
	t.Helper()
	layout, err := local.NewStoreLayout(mgr.Root())
	if err != nil {
		t.Fatal(err)
	}
	dir, err := layout.ResolveObjectRef(obj.DataRef)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// cliMetadataDir locates the ID-addressed metadata fixture.
func cliMetadataDir(t *testing.T, mgr *manager.Manager, id models.ObjectID) string {
	t.Helper()
	layout, err := local.NewStoreLayout(mgr.Root())
	if err != nil {
		t.Fatal(err)
	}
	dir, err := layout.ObjectMetaPath(id)
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func setupManager(t *testing.T) (*manager.Manager, string, context.Context) {
	t.Helper()
	tmp := t.TempDir()
	cfg := &config.Config{
		Root:                tmp,
		MetadataAdapter:     "local",
		ActualDataAdapter:   "local",
		ReadLock:            false,
		IncludeDeleted:      false,
		CeasedRetentionDays: 30,
		LogLevel:            "ERROR",
		TrackStat:           true,
		StatFlush:           config.DefaultStatFlush,
	}
	mgr, err := manager.New(cfg)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(func() {
		cancel()
		_ = mgr.Close()
	})
	return mgr, tmp, ctx
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	fn()
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	_, _ = buf.ReadFrom(r)
	return buf.String()
}

// buildTarArchive creates a tar archive containing the given files.
func buildTarArchive(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for name, data := range files {
		hdr := &tar.Header{
			Name: name,
			Mode: 0o644,
			Size: int64(len(data)),
		}
		if err := w.WriteHeader(hdr); err != nil {
			t.Fatalf("write tar header: %v", err)
		}
		if _, err := w.Write(data); err != nil {
			t.Fatalf("write tar body: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	return buf.Bytes()
}

// createTestObject creates an object with mandatory markdown content and
// description for use in CLI tests.
func createTestObject(t *testing.T, ctx context.Context, mgr *manager.Manager, name string, tags ...string) *models.Object {
	t.Helper()
	obj, err := mgr.CreateObject(ctx, name, manager.CreateObjectOptions{
		Data:        bytes.NewReader(buildTarArchive(t, map[string][]byte{name + ".md": []byte("# " + name + "\n")})),
		Description: "test object " + name,
		Tags:        tags,
	})
	if err != nil {
		t.Fatalf("CreateObject %s failed: %v", name, err)
	}
	return obj
}

func TestNoArgsPrintsUsage(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, nil); err != nil {
			t.Fatalf("expected no error when printing usage, got %v", err)
		}
	})

	if !strings.Contains(out, "Usage: topsailai-data") {
		t.Fatalf("expected usage output, got %s", out)
	}
	if !strings.Contains(out, "create") {
		t.Fatalf("expected usage to list commands, got %s", out)
	}
}

func TestCreateAndShow(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	content := []byte("# Hello\n\nBody content.\n")
	src := filepath.Join(tmp, "hello.md")
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	if err := Run(ctx, mgr, []string{"create", "hello", "--classify", "demo", "--tag", "a,b", "--description", "Hello description", "--from", src}); err != nil {
		t.Fatalf("create: %v", err)
	}

	objects, err := mgr.ListObjects(ctx, models.ListOptions{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(objects) != 1 {
		t.Fatalf("expected 1 object, got %d", len(objects))
	}
	id := objects[0].ID

	var buf bytes.Buffer
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err = Run(ctx, mgr, []string{"show", string(id)})
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	_, _ = buf.ReadFrom(r)
	out := buf.String()
	if !strings.Contains(out, "Name:          hello") {
		t.Fatalf("show output missing name: %s", out)
	}
	if !strings.Contains(out, "Description:   Hello description") {
		t.Fatalf("show output missing description: %s", out)
	}
	if !strings.Contains(out, "Status:        active") {
		t.Fatalf("show output missing active status: %s", out)
	}
}

func TestWriteAndReadActualFile(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "doc")

	content := []byte("hello actual data")
	src := filepath.Join(tmp, "input.txt")
	if err := os.WriteFile(src, content, 0644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	if err := Run(ctx, mgr, []string{"put", string(obj.ID), "notes.txt", "--from", src}); err != nil {
		t.Fatalf("put: %v", err)
	}

	var err error
	var buf bytes.Buffer
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err = Run(ctx, mgr, []string{"get", string(obj.ID), "notes.txt"})
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	_, _ = buf.ReadFrom(r)
	if !bytes.Equal(buf.Bytes(), content) {
		t.Fatalf("expected %q, got %q", content, buf.Bytes())
	}
}

func TestTagAddAndSearch(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "tagged", "alpha")

	if err := Run(ctx, mgr, []string{"tag", "add", string(obj.ID), "beta"}); err != nil {
		t.Fatalf("tag add: %v", err)
	}

	var err error
	var buf bytes.Buffer
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err = Run(ctx, mgr, []string{"search", "beta"})
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	_, _ = buf.ReadFrom(r)
	out := buf.String()
	if !strings.Contains(out, string(obj.ID)) {
		t.Fatalf("search output missing object id: %s", out)
	}
}

func TestDeleteAndFinalize(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "removeme")

	if err := Run(ctx, mgr, []string{"delete", string(obj.ID)}); err != nil {
		t.Fatalf("delete: %v", err)
	}

	got, err := mgr.GetObject(ctx, obj.ID, true)
	if err != nil {
		t.Fatalf("get after first delete: %v", err)
	}
	if got.Status != models.ObjectStatusDeleted {
		t.Fatalf("expected status deleted after first delete, got %s", got.Status)
	}

	if err := Run(ctx, mgr, []string{"delete", string(obj.ID)}); err != nil {
		t.Fatalf("finalize delete: %v", err)
	}

	got, err = mgr.GetObject(ctx, obj.ID, true)
	if err != nil {
		t.Fatalf("get after finalize: %v", err)
	}
	if got.Status != models.ObjectStatusCeased {
		t.Fatalf("expected status ceased after second delete, got %s", got.Status)
	}
}

func TestMoveObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "movable")

	if err := Run(ctx, mgr, []string{"move", string(obj.ID), "new", "nested"}); err != nil {
		t.Fatalf("move: %v", err)
	}

	got, err := mgr.GetObject(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("get after move: %v", err)
	}
	want := "new/nested/movable"
	if !strings.HasSuffix(got.Path, want) {
		t.Fatalf("expected path to end with %q, got %q", want, got.Path)
	}
}

func TestMoveObjectSlashPath(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "movable")

	if err := Run(ctx, mgr, []string{"move", string(obj.ID), "new/nested"}); err != nil {
		t.Fatalf("move: %v", err)
	}

	got, err := mgr.GetObject(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("get after move: %v", err)
	}
	want := "new/nested/movable"
	if !strings.HasSuffix(got.Path, want) {
		t.Fatalf("expected path to end with %q, got %q", want, got.Path)
	}
}

func TestCreateFromPlainFile(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	content := []byte("hello from plain file")
	src := filepath.Join(tmp, "input.txt")
	if err := os.WriteFile(src, content, 0644); err != nil {
		t.Fatalf("write input: %v", err)
	}

	if err := Run(ctx, mgr, []string{"create", "plaindoc", "--from", src, "--description", "plain file description"}); err != nil {
		t.Fatalf("create from file: %v", err)
	}

	objects, err := mgr.ListObjects(ctx, models.ListOptions{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(objects) != 1 {
		t.Fatalf("expected 1 object, got %d", len(objects))
	}
	id := objects[0].ID

	var buf bytes.Buffer
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err = Run(ctx, mgr, []string{"get", string(id), "plaindoc.md"})
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	_, _ = buf.ReadFrom(r)
	if !bytes.Equal(buf.Bytes(), content) {
		t.Fatalf("expected %q, got %q", content, buf.Bytes())
	}
}

func TestRecoverRestoresDeletedObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "recoverable")

	if err := mgr.DeleteObject(ctx, obj.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if err := Run(ctx, mgr, []string{"recover", string(obj.ID)}); err != nil {
		t.Fatalf("recover: %v", err)
	}

	got, err := mgr.GetObject(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("get after recover: %v", err)
	}
	if got.Status != models.ObjectStatusActive {
		t.Fatalf("expected status active, got %s", got.Status)
	}
}

func TestRecoverRejectsNonDeleted(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	cases := []struct {
		name  string
		setup func() (models.ObjectID, error)
	}{
		{
			name: "active",
			setup: func() (models.ObjectID, error) {
				obj := createTestObject(t, ctx, mgr, "active-obj")
				return obj.ID, nil
			},
		},
		{
			name: "creating",
			setup: func() (models.ObjectID, error) {
				obj := createTestObject(t, ctx, mgr, "creating-obj")
				metaPath := filepath.Join(cliMetadataDir(t, mgr, obj.ID), "metadata.json")
				metaBytes, err := os.ReadFile(metaPath)
				if err != nil {
					return "", err
				}
				metaBytes = bytes.ReplaceAll(metaBytes, []byte(`"active"`), []byte(`"creating"`))
				if err := os.WriteFile(metaPath, metaBytes, 0644); err != nil {
					return "", err
				}
				return obj.ID, nil
			},
		},
		{
			name: "ceased",
			setup: func() (models.ObjectID, error) {
				obj := createTestObject(t, ctx, mgr, "ceased-obj")
				if err := mgr.DeleteObject(ctx, obj.ID); err != nil {
					return "", err
				}
				if err := mgr.DeleteObject(ctx, obj.ID); err != nil {
					return "", err
				}
				return obj.ID, nil
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, err := tc.setup()
			if err != nil {
				t.Fatalf("setup: %v", err)
			}
			if err := Run(ctx, mgr, []string{"recover", string(id)}); err == nil {
				t.Fatalf("expected error recovering %s object", tc.name)
			}
		})
	}
}

func TestRecoverRestoresDeletedWithFrom(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "restore-from")

	if err := mgr.DeleteObject(ctx, obj.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	// Write a fresh archive to restore as the object's actual data.
	archivePath := filepath.Join(tmp, "restore.tar")
	if err := os.WriteFile(archivePath, buildTarArchive(t, map[string][]byte{
		"restore-from.md": []byte("restored content"),
	}), 0644); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	if err := Run(ctx, mgr, []string{"recover", string(obj.ID), "--from", archivePath}); err != nil {
		t.Fatalf("recover --from: %v", err)
	}

	got, err := mgr.GetObject(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("get after recover: %v", err)
	}
	if got.Status != models.ObjectStatusActive {
		t.Fatalf("expected status active, got %s", got.Status)
	}
}

func TestRecoverRejectsOverlappingArchiveWithoutMutation(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	obj := createTestObject(t, ctx, mgr, "recover-overlap-cli")
	if err := Run(ctx, mgr, []string{"delete", string(obj.ID)}); err != nil {
		t.Fatal(err)
	}
	markerPath := filepath.Join(cliPayloadDir(t, mgr, obj), obj.Name+".md")
	before, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(cliPayloadDir(t, mgr, obj), "recover.tar")
	if err := os.WriteFile(archivePath, buildTarArchive(t, map[string][]byte{obj.Name + ".md": []byte("replacement")}), 0o644); err != nil {
		t.Fatal(err)
	}

	err = Run(ctx, mgr, []string{"recover", string(obj.ID), "--from", archivePath})
	if !errors.Is(err, apperrors.ErrSourceDestinationSameFile) {
		t.Fatalf("expected overlap error, got %v", err)
	}
	got, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, before) {
		t.Fatalf("marker changed after rejected recovery: got %q want %q", got, before)
	}
	current, err := mgr.GetObject(ctx, obj.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if current.Status != models.ObjectStatusDeleted {
		t.Fatalf("expected deleted status, got %s", current.Status)
	}
}

func TestRecoverRejectsActiveObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	_ = createTestObject(t, ctx, mgr, "activeobj")

	err := Run(ctx, mgr, []string{"recover", "activeobj"})
	if err == nil {
		t.Fatalf("expected error recovering active object")
	}
	if !strings.Contains(err.Error(), "already active") {
		t.Fatalf("expected already active error, got %v", err)
	}
}

func TestRecoverRejectsCeasedObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	_ = createTestObject(t, ctx, mgr, "ceasedobj")
	if err := Run(ctx, mgr, []string{"delete", "ceasedobj"}); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := Run(ctx, mgr, []string{"gc", "--status", "deleted"}); err != nil {
		t.Fatalf("gc deleted: %v", err)
	}

	err := Run(ctx, mgr, []string{"recover", "ceasedobj"})
	if err == nil {
		t.Fatalf("expected error recovering ceased object")
	}
	if !strings.Contains(err.Error(), "ceased") {
		t.Fatalf("expected ceased error, got %v", err)
	}
}

func TestRecoverRestoresDeletedWithFromArchive(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	_ = createTestObject(t, ctx, mgr, "restorearchive")
	if err := Run(ctx, mgr, []string{"delete", "restorearchive"}); err != nil {
		t.Fatalf("delete: %v", err)
	}

	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	marker := []byte("restored from archive")
	hdr := &tar.Header{
		Name: "restorearchive.md",
		Mode: 0o644,
		Size: int64(len(marker)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("write header: %v", err)
	}
	if _, err := tw.Write(marker); err != nil {
		t.Fatalf("write body: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}

	archivePath := filepath.Join(t.TempDir(), "restore.tar")
	if err := os.WriteFile(archivePath, tarBuf.Bytes(), 0o644); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	if err := Run(ctx, mgr, []string{"recover", "restorearchive", "--from", archivePath}); err != nil {
		t.Fatalf("recover from archive: %v", err)
	}

	obj, err := mgr.GetObject(ctx, "restorearchive", false)
	if err != nil {
		t.Fatalf("get after recover: %v", err)
	}
	if obj.Status != models.ObjectStatusActive {
		t.Fatalf("expected active, got %s", obj.Status)
	}

	content, err := os.ReadFile(filepath.Join(cliPayloadDir(t, mgr, obj), "restorearchive.md"))
	if err != nil {
		t.Fatalf("read restored file: %v", err)
	}
	if string(content) != string(marker) {
		t.Fatalf("expected restored content %q, got %q", marker, content)
	}
}

func TestGCStatusDeletedFinalizesObjects(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	// Create and delete an object; first delete transitions to deleted.
	obj := createTestObject(t, ctx, mgr, "stale")
	if err := mgr.DeleteObject(ctx, obj.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	if err := Run(ctx, mgr, []string{"gc", "--status", "deleted"}); err != nil {
		t.Fatalf("gc --status deleted: %v", err)
	}

	got, err := mgr.GetObject(ctx, obj.ID, true)
	if err != nil {
		t.Fatalf("get after gc: %v", err)
	}
	if got.Status != models.ObjectStatusCeased {
		t.Fatalf("expected status ceased, got %s", got.Status)
	}
}

func TestGCStatusCeasedDeletesImmediately(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "fresh-ceased")
	if err := mgr.DeleteObject(ctx, obj.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := mgr.DeleteObject(ctx, obj.ID); err != nil {
		t.Fatalf("finalize delete: %v", err)
	}

	// Default gc should keep the ceased object because retention window has not passed.
	if err := Run(ctx, mgr, []string{"gc"}); err != nil {
		t.Fatalf("default gc: %v", err)
	}
	if _, err := mgr.GetObject(ctx, obj.ID, true); err != nil {
		t.Fatalf("ceased object should still exist after default gc: %v", err)
	}

	// Explicit --status ceased must delete immediately, ignoring retention.
	if err := Run(ctx, mgr, []string{"gc", "--status", "ceased"}); err != nil {
		t.Fatalf("gc --status ceased: %v", err)
	}
	if _, err := mgr.GetObject(ctx, obj.ID, true); err == nil {
		t.Fatalf("ceased object should be gone after explicit gc --status ceased")
	}
}

func TestCreateFromStdin(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	content := []byte("hello from stdin")
	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	os.Stdin = r
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = w.Write(content)
		_ = w.Close()
	}()

	err := Run(ctx, mgr, []string{"create", "stdinobj", "--description", "stdin description"})
	<-done
	os.Stdin = oldStdin
	if err != nil {
		t.Fatalf("create from stdin: %v", err)
	}

	obj, err := mgr.GetObject(ctx, "stdinobj", false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if obj.Status != models.ObjectStatusActive {
		t.Fatalf("expected status active, got %s", obj.Status)
	}
	if obj.Description != "stdin description" {
		t.Fatalf("expected description from flag, got %q", obj.Description)
	}

	rc, err := mgr.ReadActualFile(ctx, "stdinobj", "stdinobj.md")
	if err != nil {
		t.Fatalf("read actual file: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read content: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("expected %q, got %q", content, got)
	}
}

func TestCreateFromStdinEmpty(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	os.Stdin = r
	_ = w.Close()

	err := Run(ctx, mgr, []string{"create", "emptyobj"})
	os.Stdin = oldStdin
	if err == nil {
		t.Fatalf("expected error for empty stdin")
	}
	if !errors.Is(err, apperrors.ErrMissingMarkdown) {
		t.Fatalf("expected ErrMissingMarkdown, got %v", err)
	}
}

func TestCreateFromStdinTarArchive(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	markerContent := []byte("---\ndescription: stdin tar desc\n---\n\narchive marker content")
	hdr := &tar.Header{
		Name: "stdinarchive.md",
		Mode: 0o644,
		Size: int64(len(markerContent)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write(markerContent); err != nil {
		t.Fatalf("write tar content: %v", err)
	}
	extraContent := []byte("extra file content")
	hdr2 := &tar.Header{
		Name: "extra.txt",
		Mode: 0o644,
		Size: int64(len(extraContent)),
	}
	if err := tw.WriteHeader(hdr2); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write(extraContent); err != nil {
		t.Fatalf("write tar content: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}

	oldStdin := os.Stdin
	r, w, _ := os.Pipe()
	os.Stdin = r
	done := make(chan struct{})
	go func() {
		defer close(done)
		_, _ = w.Write(tarBuf.Bytes())
		_ = w.Close()
	}()

	err := Run(ctx, mgr, []string{"create", "stdinarchive"})
	<-done
	os.Stdin = oldStdin
	if err != nil {
		t.Fatalf("create from stdin tar: %v", err)
	}

	obj, err := mgr.GetObject(ctx, "stdinarchive", false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if obj.Description != "stdin tar desc" {
		t.Fatalf("expected frontmatter description, got %q", obj.Description)
	}

	rc, err := mgr.ReadActualFile(ctx, "stdinarchive", "stdinarchive.md")
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read marker content: %v", err)
	}
	if !bytes.Equal(got, markerContent) {
		t.Fatalf("expected marker %q, got %q", markerContent, got)
	}

	rc2, err := mgr.ReadActualFile(ctx, "stdinarchive", "extra.txt")
	if err != nil {
		t.Fatalf("read extra: %v", err)
	}
	defer rc2.Close()
	got2, err := io.ReadAll(rc2)
	if err != nil {
		t.Fatalf("read extra content: %v", err)
	}
	if !bytes.Equal(got2, extraContent) {
		t.Fatalf("expected extra %q, got %q", extraContent, got2)
	}
}

func TestListOutputFormatAndPagination(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	for i := 1; i <= 5; i++ {
		name := fmt.Sprintf("obj%d", i)
		if _, err := mgr.CreateObject(ctx, name, manager.CreateObjectOptions{
			Data:        tarBytes(name+".md", []byte("# "+name+"\n")),
			Description: fmt.Sprintf("description%d", i),
			Classify:    []string{"demo"},
			Tags:        []string{fmt.Sprintf("tag%d", i)},
		}); err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
	}

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"list"}); err != nil {
			t.Fatalf("list: %v", err)
		}
	})
	if !strings.Contains(out, "id:") {
		t.Fatalf("list output missing YAML id field: %s", out)
	}
	if !strings.Contains(out, "description: description1") {
		t.Fatalf("list output missing YAML description field: %s", out)
	}
	if !strings.Contains(out, "obj1") || !strings.Contains(out, "obj5") {
		t.Fatalf("list output missing objects: %s", out)
	}
	if strings.Contains(out, "|") {
		t.Fatalf("list output should not use table separators: %s", out)
	}

	var complete []listObject
	if err := yaml.Unmarshal([]byte(out), &complete); err != nil {
		t.Fatal(err)
	}

	// Test offset/limit.
	out = captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"list", "--offset", "1", "--limit", "2"}); err != nil {
			t.Fatalf("list offset/limit: %v", err)
		}
	})
	var page []listObject
	if err := yaml.Unmarshal([]byte(out), &page); err != nil {
		t.Fatal(err)
	}
	if len(complete) != 5 || len(page) != 2 {
		t.Fatalf("unexpected pagination sizes: full=%d page=%d", len(complete), len(page))
	}
	for i := range page {
		if page[i].ID != complete[i+1].ID {
			t.Fatalf("page[%d]=%s, expected %s", i, page[i].ID, complete[i+1].ID)
		}
	}

}

func TestListFormatJSON(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	if _, err := mgr.CreateObject(ctx, "jsonobj", manager.CreateObjectOptions{
		Data:        tarBytes("jsonobj.md", []byte("# jsonobj\n")),
		Description: "JSON description",
		Classify:    []string{"demo"},
		Tags:        []string{"alpha", "beta"},
	}); err != nil {
		t.Fatalf("create: %v", err)
	}

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"list", "--format", "json"}); err != nil {
			t.Fatalf("list json: %v", err)
		}
	})

	var results []map[string]interface{}
	if err := json.Unmarshal([]byte(out), &results); err != nil {
		t.Fatalf("list json output is not valid JSON: %v\n%s", err, out)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result, got %d", len(results))
	}
	if results[0]["id"] != "jsonobj" {
		t.Fatalf("expected id jsonobj, got %v", results[0]["id"])
	}
	if results[0]["name"] != "jsonobj" {
		t.Fatalf("expected name jsonobj, got %v", results[0]["name"])
	}
	if results[0]["description"] != "JSON description" {
		t.Fatalf("expected description JSON description, got %v", results[0]["description"])
	}
	if results[0]["status"] != "active" {
		t.Fatalf("expected status active, got %v", results[0]["status"])
	}
	tags, ok := results[0]["tags"].([]interface{})
	if !ok || len(tags) != 2 {
		t.Fatalf("expected 2 tags, got %v", results[0]["tags"])
	}
}

func TestListEmpty(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"list"}); err != nil {
			t.Fatalf("list: %v", err)
		}
	})

	if strings.Contains(out, "|") {
		t.Fatalf("empty list should not print table: %s", out)
	}
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("empty list yaml should be [], got %s", out)
	}

	out = captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"list", "--format", "json"}); err != nil {
			t.Fatalf("list json empty: %v", err)
		}
	})
	if strings.TrimSpace(out) != "[]" {
		t.Fatalf("empty list json should be [], got %s", out)
	}
}

func TestShowReadsMarkdownAndTree(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	content := []byte("# Hello\n\nThis is the object content.\n")
	obj := createTestObject(t, ctx, mgr, "hello")

	if err := mgr.WriteActualFile(ctx, obj.ID, "hello.md", bytes.NewReader(content)); err != nil {
		t.Fatalf("put hello.md: %v", err)
	}

	extraContent := []byte("extra data")
	if err := mgr.WriteActualFile(ctx, obj.ID, "extra.txt", bytes.NewReader(extraContent)); err != nil {
		t.Fatalf("put extra.txt: %v", err)
	}

	subDir := filepath.Join(cliPayloadDir(t, mgr, obj), "attachments")
	if err := os.MkdirAll(subDir, 0755); err != nil {
		t.Fatalf("mkdir attachments: %v", err)
	}
	if err := os.WriteFile(filepath.Join(subDir, "note.txt"), []byte("note"), 0644); err != nil {
		t.Fatalf("write note.txt: %v", err)
	}

	var err error
	var buf bytes.Buffer
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err = Run(ctx, mgr, []string{"show", string(obj.ID)})
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	_, _ = buf.ReadFrom(r)
	out := buf.String()

	if !strings.Contains(out, "ID:") || !strings.Contains(out, "hello") {
		t.Fatalf("show output missing metadata: %s", out)
	}
	if !strings.Contains(out, "# Hello") {
		t.Fatalf("show output missing markdown content: %s", out)
	}
	if !strings.Contains(out, "attachments") || !strings.Contains(out, "note.txt") {
		t.Fatalf("show output missing folder structure: %s", out)
	}
}

func TestShowNoExtraFiles(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	content := []byte("# Minimal\n")
	obj := createTestObject(t, ctx, mgr, "minimal")
	if err := mgr.WriteActualFile(ctx, obj.ID, "minimal.md", bytes.NewReader(content)); err != nil {
		t.Fatalf("put minimal.md: %v", err)
	}

	var err error
	var buf bytes.Buffer
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err = Run(ctx, mgr, []string{"show", string(obj.ID)})
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	_, _ = buf.ReadFrom(r)
	out := buf.String()

	if !strings.Contains(out, "# Minimal") {
		t.Fatalf("show output missing markdown content: %s", out)
	}
	if !strings.Contains(out, "no additional files") {
		t.Fatalf("show should indicate no extra files: %s", out)
	}
}

func TestShowCeasedObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "ceasedobj", "demo-tag")

	if err := mgr.DeleteObject(ctx, obj.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if err := mgr.DeleteObject(ctx, obj.ID); err != nil {
		t.Fatalf("finalize delete: %v", err)
	}

	var buf bytes.Buffer
	var err error
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err = Run(ctx, mgr, []string{"show", string(obj.ID)})
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	_, _ = buf.ReadFrom(r)
	out := buf.String()

	if !strings.Contains(out, "ID:") || !strings.Contains(out, "ceasedobj") {
		t.Fatalf("show output missing metadata: %s", out)
	}
	if !strings.Contains(out, "Status:        ceased") {
		t.Fatalf("show output missing ceased status: %s", out)
	}
	if !strings.Contains(out, "Actual data unavailable for ceased object") {
		t.Fatalf("show output missing actual-data unavailable note: %s", out)
	}
	if strings.Contains(out, "--- Markdown ---") {
		t.Fatalf("show should not print markdown section for ceased object: %s", out)
	}
	if strings.Contains(out, "--- folder structure ---") {
		t.Fatalf("show should not print folder structure section for ceased object: %s", out)
	}
}

func TestShowDeletedObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "deletedobj", "demo-tag")

	if err := mgr.DeleteObject(ctx, obj.ID); err != nil {
		t.Fatalf("delete: %v", err)
	}

	var err error
	var buf bytes.Buffer
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err = Run(ctx, mgr, []string{"show", string(obj.ID)})
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatalf("show: %v", err)
	}
	_, _ = buf.ReadFrom(r)
	out := buf.String()

	if !strings.Contains(out, "ID:") || !strings.Contains(out, "deletedobj") {
		t.Fatalf("show output missing metadata: %s", out)
	}
	if !strings.Contains(out, "Status:        deleted") {
		t.Fatalf("show output missing deleted status: %s", out)
	}
	if !strings.Contains(out, "Actual data unavailable for deleted object") {
		t.Fatalf("show output missing actual-data unavailable note: %s", out)
	}
	if strings.Contains(out, "--- Markdown ---") {
		t.Fatalf("show should not print markdown section for deleted object: %s", out)
	}
	if strings.Contains(out, "--- folder structure ---") {
		t.Fatalf("show should not print folder structure section for deleted object: %s", out)
	}
}

func TestSearchORLogic(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	alpha := createTestObject(t, ctx, mgr, "alpha", "first")
	beta := createTestObject(t, ctx, mgr, "beta", "second")
	gamma := createTestObject(t, ctx, mgr, "gamma", "third")

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"search", "alpha|gamma"}); err != nil {
			t.Fatalf("search: %v", err)
		}
	})

	if !strings.Contains(out, string(alpha.ID)) {
		t.Fatalf("search output missing alpha: %s", out)
	}
	if !strings.Contains(out, string(gamma.ID)) {
		t.Fatalf("search output missing gamma: %s", out)
	}
	if strings.Contains(out, string(beta.ID)) {
		t.Fatalf("search output should not contain beta: %s", out)
	}
}

func TestSearchByTagOR(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "tagged", "alpha", "beta")

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"search", "alpha|gamma"}); err != nil {
			t.Fatalf("search: %v", err)
		}
	})

	if !strings.Contains(out, string(obj.ID)) {
		t.Fatalf("search output missing object: %s", out)
	}
}

func TestSearchUnsupportedCharacters(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	cases := []struct {
		query string
		want  string
	}{
		{"foo bar", "spaces or tabs"},
		{"foo\tbar", "spaces or tabs"},
		{`foo\bar`, "backslash escapes"},
		{"foo|", "empty term"},
		{"|foo", "empty term"},
		{"foo||bar", "empty term"},
	}

	for _, tc := range cases {
		err := Run(ctx, mgr, []string{"search", tc.query})
		if err == nil {
			t.Fatalf("search %q: expected error, got nil", tc.query)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("search %q: expected error to contain %q, got %v", tc.query, tc.want, err)
		}
	}
}

func TestGetArchiveSuccess(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	content := []byte("archive marker")
	obj, err := mgr.CreateObject(ctx, "archobj", manager.CreateObjectOptions{
		Classify:    []string{"demo"},
		Data:        tarBytes("archobj.md", content),
		Description: "archive object",
	})
	if err != nil {
		t.Fatalf("create: %v", err)
	}

	extra := []byte("extra content")
	if err := mgr.WriteActualFile(ctx, obj.ID, "extra.txt", bytes.NewReader(extra)); err != nil {
		t.Fatalf("write extra: %v", err)
	}

	archive := filepath.Join(tmp, "archobj.tar")
	captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"get-archive", string(obj.ID), "--out", archive}); err != nil {
			t.Fatalf("get-archive: %v", err)
		}
	})
	archiveBytes, err := os.ReadFile(archive)
	if err != nil {
		t.Fatalf("read archive: %v", err)
	}

	tr := tar.NewReader(bytes.NewReader(archiveBytes))
	found := map[string][]byte{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("read tar: %v", err)
		}
		buf, err := io.ReadAll(tr)
		if err != nil {
			t.Fatalf("read tar entry: %v", err)
		}
		found[hdr.Name] = buf
	}

	if !bytes.Equal(found["archobj.md"], content) {
		t.Fatalf("expected marker %q, got %q", content, found["archobj.md"])
	}
	if !bytes.Equal(found["extra.txt"], extra) {
		t.Fatalf("expected extra %q, got %q", extra, found["extra.txt"])
	}
}

func TestGetArchiveMissingObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"get-archive", "missing"})
	if err == nil {
		t.Fatalf("expected error for missing object")
	}
	if !strings.Contains(err.Error(), "get-archive") {
		t.Fatalf("expected get-archive prefix, got %v", err)
	}
}

func TestPutArchiveSuccess(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "putarch")

	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	marker := []byte("replaced marker")
	hdr := &tar.Header{
		Name: "putarch.md",
		Mode: 0o644,
		Size: int64(len(marker)),
	}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatalf("write header: %v", err)
	}
	if _, err := tw.Write(marker); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	extra := []byte("new extra")
	hdr2 := &tar.Header{
		Name: "new.txt",
		Mode: 0o644,
		Size: int64(len(extra)),
	}
	if err := tw.WriteHeader(hdr2); err != nil {
		t.Fatalf("write header: %v", err)
	}
	if _, err := tw.Write(extra); err != nil {
		t.Fatalf("write extra: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar: %v", err)
	}

	archivePath := filepath.Join(tmp, "archive.tar")
	if err := os.WriteFile(archivePath, tarBuf.Bytes(), 0644); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	if err := Run(ctx, mgr, []string{"put-archive", string(obj.ID), archivePath}); err != nil {
		t.Fatalf("put-archive: %v", err)
	}

	rc, err := mgr.ReadActualFile(ctx, obj.ID, "putarch.md")
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read marker content: %v", err)
	}
	if !bytes.Equal(got, marker) {
		t.Fatalf("expected marker %q, got %q", marker, got)
	}

	rc2, err := mgr.ReadActualFile(ctx, obj.ID, "new.txt")
	if err != nil {
		t.Fatalf("read new.txt: %v", err)
	}
	defer rc2.Close()
	got2, err := io.ReadAll(rc2)
	if err != nil {
		t.Fatalf("read new.txt content: %v", err)
	}
	if !bytes.Equal(got2, extra) {
		t.Fatalf("expected extra %q, got %q", extra, got2)
	}
}
func TestPutArchiveRejectsOverlappingSourceWithoutMutation(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	obj := createTestObject(t, ctx, mgr, "putarch-overlap")
	markerPath := filepath.Join(cliPayloadDir(t, mgr, obj), obj.Name+".md")
	before, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(cliPayloadDir(t, mgr, obj), "input.tar")
	if err := os.WriteFile(archivePath, buildTarArchive(t, map[string][]byte{obj.Name + ".md": []byte("replacement")}), 0o644); err != nil {
		t.Fatal(err)
	}

	err = Run(ctx, mgr, []string{"put-archive", string(obj.ID), archivePath})
	if !errors.Is(err, apperrors.ErrSourceDestinationSameFile) {
		t.Fatalf("expected overlap error, got %v", err)
	}
	got, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, before) {
		t.Fatalf("marker changed after rejected archive update: got %q want %q", got, before)
	}
	if _, err := os.Stat(archivePath); err != nil {
		t.Fatalf("overlapping archive source was removed: %v", err)
	}
}

func TestPutArchiveMissingFile(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"put-archive", "missing", "/nonexistent/archive.tar"})
	if err == nil {
		t.Fatalf("expected error for missing archive file")
	}
	if !strings.Contains(err.Error(), "put-archive") {
		t.Fatalf("expected put-archive prefix, got %v", err)
	}
}

func TestPutArchiveMissingObject(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	archivePath := filepath.Join(tmp, "archive.tar")
	if err := os.WriteFile(archivePath, []byte("not a tar"), 0644); err != nil {
		t.Fatalf("write archive: %v", err)
	}

	err := Run(ctx, mgr, []string{"put-archive", "missing", archivePath})
	if err == nil {
		t.Fatalf("expected error for missing object")
	}
}

func TestTagRemoveSuccess(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "tagged", "alpha", "beta")

	if err := Run(ctx, mgr, []string{"tag", "remove", string(obj.ID), "alpha"}); err != nil {
		t.Fatalf("tag remove: %v", err)
	}

	got, err := mgr.GetObject(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if len(got.Tags) != 1 || got.Tags[0] != "beta" {
		t.Fatalf("expected tags [beta], got %v", got.Tags)
	}
}

func TestTagRemoveMissingTag(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	obj := createTestObject(t, ctx, mgr, "notag")

	err := Run(ctx, mgr, []string{"tag", "remove", string(obj.ID), "missing"})
	if err == nil {
		t.Fatalf("expected error removing non-existent tag")
	}
}

func TestTagUnknownSubcommand(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"tag", "unknown", "obj", "tag"})
	if err == nil {
		t.Fatalf("expected error for unknown tag subcommand")
	}
	if !strings.Contains(err.Error(), "unknown subcommand") {
		t.Fatalf("expected unknown subcommand error, got %v", err)
	}
}

func TestUnknownCommand(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"unknown"})
	if err == nil {
		t.Fatalf("expected error for unknown command")
	}
	if !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("expected unknown command error, got %v", err)
	}
}

func TestHelpPrintsUsage(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"help"}); err != nil {
			t.Fatalf("help: %v", err)
		}
	})

	if !strings.Contains(out, "Usage: topsailai-data") {
		t.Fatalf("help output missing usage: %s", out)
	}
	if !strings.Contains(out, "create") {
		t.Fatalf("help output missing commands: %s", out)
	}
}

// TestHelpDocumentsTargetFlag guards the global -t/--target option. The flag is
// parsed in cmd/topsailai-data before the CLI dispatcher runs, so nothing in
// this package would otherwise reveal it; a user reading the help output must
// still be able to discover it.
func TestHelpDocumentsTargetFlag(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"help"}); err != nil {
			t.Fatalf("help: %v", err)
		}
	})

	for _, want := range []string{
		"Global options:",
		"-t, --target <local|server>",
		"default: local",
		"TOPSAILAI_DATA_SERVER_URL",
		// The sentence wraps across two lines in the rendered help, so assert
		// the two fragments instead of the joined sentence.
		"serve, push, pull, and sync ignore it and always",
		"use the local store.",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("help output missing %q: %s", want, out)
		}
	}
}

// TestHelpDocumentsEnvPrecedence guards the documented environment-variable
// precedence. The order is implemented in pkg/config, but a user reading the
// help output must be able to see it without opening the source.
func TestHelpDocumentsEnvPrecedence(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"help"}); err != nil {
			t.Fatalf("help: %v", err)
		}
	})

	for _, want := range []string{
		"Environment variable precedence (highest first):",
		"1. the real process environment",
		"2. ./.env.local",
		"3. ./.env",
		"4. <executable dir>/.env.local",
		"5. <executable dir>/.env",
		"6. <store root>/.env.local",
		"7. <store root>/.env",
		"8. built-in defaults",
		"The first source that defines a key wins",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("help output missing %q: %s", want, out)
		}
	}
}

// TestCommandHelpDocumentsTargetFlag guards that every command help repeats the
// global -t/--target option. A reader who runs "topsailai-data list -h" must be
// able to discover the flag without going back to the top-level help, and the
// server group must say the flag has no effect instead of advertising it.
func TestCommandHelpDocumentsTargetFlag(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	for _, name := range []string{"list", "create", "show", "get", "put", "gc", "file", "search-content", "cat-content"} {
		out := captureStdout(t, func() {
			if err := Run(ctx, mgr, []string{name, "-h"}); err != nil {
				t.Fatalf("%s -h: %v", name, err)
			}
		})
		if !strings.Contains(out, "-t, --target <local|server>") {
			t.Fatalf("%s -h missing the global target option: %s", name, out)
		}
		if !strings.Contains(out, "default: local") {
			t.Fatalf("%s -h missing the default target: %s", name, out)
		}
	}

	for _, name := range []string{"serve", "push", "pull", "sync"} {
		out := captureStdout(t, func() {
			if err := Run(ctx, mgr, []string{name, "-h"}); err != nil {
				t.Fatalf("%s -h: %v", name, err)
			}
		})
		if !strings.Contains(out, "-t/--target has no effect") {
			t.Fatalf("%s -h must state that the target flag has no effect: %s", name, out)
		}
		if strings.Contains(out, "-t, --target <local|server>") {
			t.Fatalf("%s -h must not advertise the target flag: %s", name, out)
		}
	}
}

// TestFileSubcommandHelpDocumentsTargetFlag guards the "file" group, whose
// subcommands print their own flags instead of the group usage.
func TestFileSubcommandHelpDocumentsTargetFlag(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"file", "read", "-h"}); err != nil {
			t.Fatalf("file read -h: %v", err)
		}
	})
	for _, want := range []string{
		"Usage: topsailai-data file read",
		"--seek n",
		"-t, --target <local|server>",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("file read -h missing %q: %s", want, out)
		}
	}
}

// TestServerCommandHelpDocumentsTransferScope guards the behaviour that a usage
// line cannot express: which data push, pull, and sync actually move, and what
// --force overrides. Each assertion mirrors an observed behaviour, so a change
// in the implementation that contradicts the help fails here instead of
// misleading a reader.
func TestServerCommandHelpDocumentsTransferScope(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	help := func(name string) string {
		return captureStdout(t, func() {
			if err := Run(ctx, mgr, []string{name, "-h"}); err != nil {
				t.Fatalf("%s -h: %v", name, err)
			}
		})
	}

	for _, name := range []string{"push", "pull", "sync"} {
		out := help(name)
		for _, want := range []string{
			"What is transferred:",
			"the whole payload archive, the description, the tags, and the",
			"classify path",
			"--dry-run prints the decision without changing either side.",
			// The transfer scope and the non-transactional write order are part
			// of the contract, so a reader must not have to infer them.
			"usage",
			"CreatedAt",
			"exactly one object id per call; there is no bulk mode and no --all.",
			"a failure part-way leaves a partial update rather than",
		} {
			if !strings.Contains(out, want) {
				t.Fatalf("%s -h missing %q: %s", name, want, out)
			}
		}
	}

	// push refuses a newer remote; pull refuses a newer local. Neither
	// direction may silently discard the newer side.
	if out := help("push"); !strings.Contains(out, "the push is refused when the remote copy is newer") {
		t.Fatalf("push -h must state the refusal: %s", out)
	}
	if out := help("pull"); !strings.Contains(out, "the pull is refused with") {
		t.Fatalf("pull -h must state the refusal: %s", out)
	}
	if out := help("pull"); !strings.Contains(out, "local is newer than remote") {
		t.Fatalf("pull -h must name the refusal message: %s", out)
	}

	// The equal-timestamp branch is a third outcome that is neither a refusal
	// nor a transfer, and each command prints a different line for it. A reader
	// who only knows about "newer" and "older" would misread the exit code.
	if out := help("push"); !strings.Contains(out, "is up to date on remote server") {
		t.Fatalf("push -h must state the equal-timestamp no-op: %s", out)
	}
	if out := help("pull"); !strings.Contains(out, "timestamps are exactly equal") {
		t.Fatalf("pull -h must state the equal-timestamp no-op: %s", out)
	}

	// An existing destination copy is updated in place, so its path survives.
	// The sentence wraps across lines, so assert two fragments rather than the
	// whole sentence.
	for _, name := range []string{"push", "pull"} {
		out := help(name)
		for _, want := range []string{"updates it in", "place and its path is kept."} {
			if !strings.Contains(out, want) {
				t.Fatalf("%s -h must state that an existing copy keeps its path (%q): %s", name, want, out)
			}
		}
	}

	// sync --force must not be described as overwriting the newer side.
	out := help("sync")
	if !strings.Contains(out, "--force does NOT change this") {
		t.Fatalf("sync -h must state that --force does not override the newer side: %s", out)
	}
	if !strings.Contains(out, "both timestamps are exactly equal") {
		t.Fatalf("sync -h must state when --force applies: %s", out)
	}
	// The destination receives the source UpdatedAt, so a repeated sync is a
	// no-op rather than a reversal.
	if !strings.Contains(out, "Repeated sync is idempotent") {
		t.Fatalf("sync -h must state that repeated sync is idempotent: %s", out)
	}
}

func TestInvalidListFormat(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"list", "--format", "table"})
	if err == nil {
		t.Fatalf("expected error for invalid list format")
	}
	if !strings.Contains(err.Error(), "unsupported format") {
		t.Fatalf("expected unsupported format error, got %v", err)
	}
}

func TestInvalidSearchFormat(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"search", "query", "--format", "xml"})
	if err == nil {
		t.Fatalf("expected error for invalid search format")
	}
}

func TestMissingRequiredArgs(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"create"}, "expected at least"},
		{[]string{"show"}, "expected"},
		{[]string{"get"}, "expected"},
		{[]string{"put"}, "expected"},
		{[]string{"move"}, "expected"},
		{[]string{"delete"}, "expected"},
		{[]string{"recover"}, "expected"},
		{[]string{"tag"}, "expected"},
		{[]string{"tag", "add"}, "expected"},
		{[]string{"put-archive"}, "expected"},
	}

	for _, tc := range cases {
		err := Run(ctx, mgr, tc.args)
		if err == nil {
			t.Fatalf("%v: expected error", tc.args)
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%v: expected error to contain %q, got %v", tc.args, tc.want, err)
		}
	}
}

func TestGetMissingObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"get", "missing", "file.txt"})
	if err == nil {
		t.Fatalf("expected error for missing object")
	}
	if !strings.Contains(err.Error(), "get:") {
		t.Fatalf("expected get prefix, got %v", err)
	}
}

func TestDeleteMissingObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"delete", "missing"})
	if err == nil {
		t.Fatalf("expected error for missing object")
	}
	if !strings.Contains(err.Error(), "delete:") {
		t.Fatalf("expected delete prefix, got %v", err)
	}
}

func TestShowMissingObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"show", "missing"})
	if err == nil {
		t.Fatalf("expected error for missing object")
	}
	if !strings.Contains(err.Error(), "show:") {
		t.Fatalf("expected show prefix, got %v", err)
	}
}

func TestMoveMissingObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"move", "missing", "new"})
	if err == nil {
		t.Fatalf("expected error for missing object")
	}
	if !strings.Contains(err.Error(), "move:") {
		t.Fatalf("expected move prefix, got %v", err)
	}
}

func TestGCInvalidStatus(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"gc", "--status", "active"})
	if err == nil {
		t.Fatalf("expected error for invalid gc status")
	}
	if !strings.Contains(err.Error(), "invalid status") {
		t.Fatalf("expected invalid status error, got %v", err)
	}
}

func TestRecoverMissingObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"recover", "missing"})
	if err == nil {
		t.Fatalf("expected error for missing object")
	}
	if !strings.Contains(err.Error(), "recover:") {
		t.Fatalf("expected recover prefix, got %v", err)
	}
}

func TestCreateInvalidName(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"create", "../escape"})
	if err == nil {
		t.Fatalf("expected error for invalid object name")
	}
}

func TestCreateRequiresMarkdown(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"create", "nodata", "--description", "missing markdown"})
	if err == nil {
		t.Fatalf("expected error for missing markdown")
	}
	if !errors.Is(err, apperrors.ErrMissingMarkdown) {
		t.Fatalf("expected ErrMissingMarkdown, got %v", err)
	}
}

func TestCreateRequiresDescription(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	src := filepath.Join(tmp, "no-desc.md")
	if err := os.WriteFile(src, []byte("# no description\n"), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	err := Run(ctx, mgr, []string{"create", "nodesc", "--from", src})
	if err == nil {
		t.Fatalf("expected error for missing description")
	}
	if !errors.Is(err, apperrors.ErrMissingDescription) {
		t.Fatalf("expected ErrMissingDescription, got %v", err)
	}
}

func TestListTagFlagFilters(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	_ = createTestObject(t, ctx, mgr, "alpha-obj", "alpha")
	_ = createTestObject(t, ctx, mgr, "beta-obj", "beta")

	var buf bytes.Buffer
	orig := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	errCh := make(chan error, 1)
	go func() {
		_, err := io.Copy(&buf, r)
		errCh <- err
	}()

	err := Run(ctx, mgr, []string{"list", "--tag", "alpha", "--format", "json"})

	w.Close()
	os.Stdout = orig
	if copyErr := <-errCh; copyErr != nil {
		t.Fatalf("copy stdout: %v", copyErr)
	}
	if err != nil {
		t.Fatalf("list --tag alpha: %v", err)
	}

	var results []map[string]any
	if err := json.Unmarshal(buf.Bytes(), &results); err != nil {
		t.Fatalf("unmarshal list output: %v\noutput: %s", err, buf.String())
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result for tag alpha, got %d", len(results))
	}
	if results[0]["id"] != "alpha-obj" {
		t.Fatalf("expected alpha-obj, got %v", results[0]["id"])
	}
}

func TestUpdateDescriptionActiveObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	_ = createTestObject(t, ctx, mgr, "updatable")
	if err := Run(ctx, mgr, []string{"update", "updatable", "--description", "new description"}); err != nil {
		t.Fatalf("update: %v", err)
	}

	obj, err := mgr.GetObject(ctx, "updatable", false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if obj.Description != "new description" {
		t.Fatalf("expected description %q, got %q", "new description", obj.Description)
	}
}

func TestUpdateDescriptionClearWithEmptyString(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	// Create the object from a plain file that contains YAML frontmatter with a
	// description. The CLI wraps the file content as {name}.md.
	src := filepath.Join(tmp, "with-frontmatter.md")
	content := []byte("---\ndescription: from frontmatter\n---\n\nbody\n")
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	if err := Run(ctx, mgr, []string{"create", "frontmatter-obj", "--from", src}); err != nil {
		t.Fatalf("create: %v", err)
	}

	obj, err := mgr.GetObject(ctx, "frontmatter-obj", false)
	if err != nil {
		t.Fatalf("get after create: %v", err)
	}
	if obj.Description != "from frontmatter" {
		t.Fatalf("expected frontmatter description, got %q", obj.Description)
	}

	if err := Run(ctx, mgr, []string{"update", "frontmatter-obj", "--description", ""}); err != nil {
		t.Fatalf("update with empty description: %v", err)
	}

	obj, err = mgr.GetObject(ctx, "frontmatter-obj", false)
	if err != nil {
		t.Fatalf("get after update: %v", err)
	}
	if obj.Description != "" {
		t.Fatalf("expected empty description, got %q", obj.Description)
	}
}

func TestUpdateDescriptionRejectsNonActive(t *testing.T) {
	cases := []struct {
		name       string
		deleteRuns int
	}{
		{name: "deleted", deleteRuns: 1},
		{name: "ceased", deleteRuns: 2},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr, _, ctx := setupManager(t)
			id := tc.name + "-cli-update-obj"

			_ = createTestObject(t, ctx, mgr, id)
			for i := 0; i < tc.deleteRuns; i++ {
				if err := Run(ctx, mgr, []string{"delete", id}); err != nil {
					t.Fatalf("delete run %d: %v", i+1, err)
				}
			}
			err := Run(ctx, mgr, []string{"update", id, "--description", "should fail"})
			if !errors.Is(err, apperrors.ErrObjectNotActive) {
				t.Fatalf("expected ErrObjectNotActive, got %v", err)
			}
		})
	}
}

func TestCreateFromObjectMDFile(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	content := []byte("# Hello from object.md\n\nThis is the marker content.\n")
	src := filepath.Join(tmp, "hello.md")
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	if err := Run(ctx, mgr, []string{"create", "hello", "--from", src, "--description", "hello object"}); err != nil {
		t.Fatalf("create from object.md: %v", err)
	}

	obj, err := mgr.GetObject(ctx, "hello", false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if obj.Status != models.ObjectStatusActive {
		t.Fatalf("expected status active, got %s", obj.Status)
	}
	if obj.Description != "hello object" {
		t.Fatalf("expected description from flag, got %q", obj.Description)
	}

	rc, err := mgr.ReadActualFile(ctx, "hello", "hello.md")
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read marker content: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("expected marker %q, got %q", content, got)
	}
}

func TestCreateFromObjectMDFileWithFrontmatter(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	content := []byte("---\ndescription: from frontmatter\n---\n\nbody\n")
	src := filepath.Join(tmp, "front.md")
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	if err := Run(ctx, mgr, []string{"create", "front", "--from", src}); err != nil {
		t.Fatalf("create from object.md with frontmatter: %v", err)
	}

	obj, err := mgr.GetObject(ctx, "front", false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if obj.Description != "from frontmatter" {
		t.Fatalf("expected frontmatter description, got %q", obj.Description)
	}

	rc, err := mgr.ReadActualFile(ctx, "front", "front.md")
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read marker content: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("expected marker %q, got %q", content, got)
	}
}

func TestCreateDescriptionFlagTakesPrecedenceOverFrontmatter(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	content := []byte("---\ndescription: from frontmatter\n---\n\nbody\n")
	src := filepath.Join(tmp, "front.md")
	if err := os.WriteFile(src, content, 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	if err := Run(ctx, mgr, []string{"create", "front", "--from", src, "--description", "from flag"}); err != nil {
		t.Fatalf("create from object.md with frontmatter and flag: %v", err)
	}

	obj, err := mgr.GetObject(ctx, "front", false)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	if obj.Description != "from flag" {
		t.Fatalf("expected --description to take precedence, got %q", obj.Description)
	}

	rc, err := mgr.ReadActualFile(ctx, "front", "front.md")
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read marker content: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("expected marker %q, got %q", content, got)
	}
}

// TestPutRefusesExistingFileWithoutForce proves default put is create-only and
// leaves the existing bytes unchanged.
func TestPutRefusesExistingFileWithoutForce(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	obj := createTestObject(t, ctx, mgr, "put-safe")
	before := []byte("original\n")
	if err := mgr.WriteActualFile(ctx, obj.ID, "notes.md", bytes.NewReader(before)); err != nil {
		t.Fatalf("seed destination: %v", err)
	}
	src := filepath.Join(tmp, "replacement.md")
	if err := os.WriteFile(src, []byte("replacement\n"), 0o644); err != nil {
		t.Fatalf("write source: %v", err)
	}

	err := Run(ctx, mgr, []string{"put", string(obj.ID), "notes.md", "--from", src})
	if !errors.Is(err, apperrors.ErrObjectExists) {
		t.Fatalf("expected ErrObjectExists, got %v", err)
	}
	rc, readErr := mgr.ReadActualFile(ctx, obj.ID, "notes.md")
	if readErr != nil {
		t.Fatalf("read destination: %v", readErr)
	}
	defer rc.Close()
	got, readErr := io.ReadAll(rc)
	if readErr != nil {
		t.Fatalf("read destination bytes: %v", readErr)
	}
	if !bytes.Equal(got, before) {
		t.Fatalf("destination changed: got %q, want %q", got, before)
	}
}

func TestPutObjectMDFile(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	_ = createTestObject(t, ctx, mgr, "note")
	content := []byte("# Updated marker\n")
	src := filepath.Join(tmp, "note.md")
	if err := os.WriteFile(src, content, 0o644); err != nil {
	}

	if err := Run(ctx, mgr, []string{"put", "note", "note.md", "--from", src, "--force"}); err != nil {
		t.Fatalf("put object.md: %v", err)
	}

	rc, err := mgr.ReadActualFile(ctx, "note", "note.md")
	if err != nil {
		t.Fatalf("read marker: %v", err)
	}
	defer rc.Close()
	got, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read marker content: %v", err)
	}
	if !bytes.Equal(got, content) {
		t.Fatalf("expected marker %q, got %q", content, got)
	}
}

func TestPutRejectsSameFileWithoutDataLoss(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	obj := createTestObject(t, ctx, mgr, "same-file-cli")

	destination := filepath.Join(cliPayloadDir(t, mgr, obj), obj.Name+".md")
	before, err := os.ReadFile(destination)
	if err != nil {
		t.Fatalf("read destination before put: %v", err)
	}

	err = Run(ctx, mgr, []string{"put", string(obj.ID), obj.Name + ".md", "--from", destination, "--force"})
	if !errors.Is(err, apperrors.ErrSourceDestinationSameFile) {
		t.Fatalf("expected ErrSourceDestinationSameFile, got %v", err)
	}
	got, err := os.ReadFile(destination)
	if err != nil {
		t.Fatalf("read destination after put: %v", err)
	}
	if !bytes.Equal(got, before) {
		t.Fatalf("destination changed: got %q, want %q", got, before)
	}
}

func TestPrintObjectTreeHidesNestedWriteTemporaryFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string]string{
		filepath.Join(dir, "obj.md"):                                  "marker",
		filepath.Join(dir, "nested", "visible.txt"):                   "visible",
		filepath.Join(dir, "nested", ".topsailai-data-write-partial"): "partial",
	} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	old := os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	printErr := printObjectTree("obj", dir)
	_ = writer.Close()
	os.Stdout = old
	output, readErr := io.ReadAll(reader)
	_ = reader.Close()
	if printErr != nil {
		t.Fatal(printErr)
	}
	if readErr != nil {
		t.Fatal(readErr)
	}
	if strings.Contains(string(output), ".topsailai-data-write-") {
		t.Fatalf("nested temporary file exposed in tree: %s", output)
	}
	if !strings.Contains(string(output), "visible.txt") {
		t.Fatalf("visible nested file missing from tree: %s", output)
	}
}

func TestPutArchiveRejectsObjectDirectorySourceWithoutMutation(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	obj := createTestObject(t, ctx, mgr, "putarch-directory")
	markerPath := filepath.Join(cliPayloadDir(t, mgr, obj), obj.Name+".md")
	before, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	controlPath := filepath.Join(cliPayloadDir(t, mgr, obj), "control.txt")
	if err := os.WriteFile(controlPath, []byte("control"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, mgr, []string{"put-archive", string(obj.ID), cliPayloadDir(t, mgr, obj)}); !errors.Is(err, apperrors.ErrSourceDestinationSameFile) {
		t.Fatalf("expected overlap error, got %v", err)
	}
	assertCLIFileBytes(t, markerPath, before)
	assertCLIFileBytes(t, controlPath, []byte("control"))
}

func TestPutArchiveRejectsSymlinkToObjectDirectoryWithoutMutation(t *testing.T) {
	if filepath.Separator != '/' {
		t.Skip("directory symlinks are not portable on this platform")
	}
	mgr, _, ctx := setupManager(t)
	obj := createTestObject(t, ctx, mgr, "putarch-directory-alias")
	markerPath := filepath.Join(cliPayloadDir(t, mgr, obj), obj.Name+".md")
	before, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(filepath.Dir(cliPayloadDir(t, mgr, obj)), "object-directory-alias")
	if err := os.Symlink(cliPayloadDir(t, mgr, obj), alias); err != nil {
		t.Fatal(err)
	}
	if err := Run(ctx, mgr, []string{"put-archive", string(obj.ID), alias}); !errors.Is(err, apperrors.ErrSourceDestinationSameFile) {
		t.Fatalf("expected overlap error, got %v", err)
	}
	assertCLIFileBytes(t, markerPath, before)
}

func TestPutArchiveMissingSourceDoesNotMutateObject(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	obj := createTestObject(t, ctx, mgr, "putarch-missing-source")
	markerPath := filepath.Join(cliPayloadDir(t, mgr, obj), obj.Name+".md")
	before, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(filepath.Dir(cliPayloadDir(t, mgr, obj)), "missing-source.tar")
	err = Run(ctx, mgr, []string{"put-archive", string(obj.ID), missing})
	if err == nil {
		t.Fatal("expected missing source error")
	}
	assertCLIFileBytes(t, markerPath, before)
}

func assertCLIFileBytes(t *testing.T, path string, want []byte) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s changed: got %q, want %q", path, got, want)
	}
}

// TestListIncludeDeletedFromConfig verifies that the documented
// TOPSAILAI_DATA_INCLUDE_DELETED configuration value takes effect when the
// --include-deleted flag is absent, and that the explicit flag still wins.
func TestListIncludeDeletedFromConfig(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	mgr.Config().IncludeDeleted = true

	if _, err := mgr.CreateObject(ctx, "cfgdel", manager.CreateObjectOptions{
		Data:        tarBytes("cfgdel.md", []byte("# cfgdel\n")),
		Description: "config include deleted",
	}); err != nil {
		t.Fatalf("create: %v", err)
	}
	if err := mgr.DeleteObject(ctx, "cfgdel"); err != nil {
		t.Fatalf("delete: %v", err)
	}

	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"list"}); err != nil {
			t.Fatalf("list: %v", err)
		}
	})
	if !strings.Contains(out, "cfgdel") {
		t.Fatalf("configured include-deleted did not expose the deleted object: %s", out)
	}

	// An explicit flag value must override the configured default.
	out = captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"list", "--include-deleted=false"}); err != nil {
			t.Fatalf("list with explicit flag: %v", err)
		}
	})
	if strings.Contains(out, "cfgdel") {
		t.Fatalf("explicit --include-deleted=false did not override the config: %s", out)
	}

	// Search must honour the same configuration value.
	out = captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"search", "cfgdel"}); err != nil {
			t.Fatalf("search: %v", err)
		}
	})
	if !strings.Contains(out, "cfgdel") {
		t.Fatalf("configured include-deleted did not affect search: %s", out)
	}
}

// TestListRejectsNegativePagination verifies that negative offset and limit
// values are rejected instead of being silently clamped to zero.
func TestListRejectsNegativePagination(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	for _, args := range [][]string{
		{"list", "--offset", "-1"},
		{"list", "--limit", "-1"},
		{"search", "anything", "--offset", "-1"},
		{"search", "anything", "--limit", "-1"},
	} {
		err := Run(ctx, mgr, args)
		if err == nil {
			t.Fatalf("expected rejection for %v", args)
		}
		if !strings.Contains(err.Error(), "offset") && !strings.Contains(err.Error(), "limit") {
			t.Fatalf("error for %v does not name the invalid option: %v", args, err)
		}
	}
}

// TestLooksBinary verifies the binary detector used before writing to a
// terminal. Text must pass, and a sample cut inside a multi-byte rune must not
// be mistaken for binary content.
func TestLooksBinary(t *testing.T) {
	cases := []struct {
		name   string
		sample []byte
		want   bool
	}{
		{"empty", nil, false},
		{"ascii", []byte("plain text\n"), false},
		{"utf8", []byte("中文内容\n"), false},
		{"nul byte", []byte("text\x00more"), true},
		{"png header", []byte("\x89PNG\r\n\x1a\n"), true},
		{"truncated utf8 tail", []byte("中文"), false},
		{"invalid utf8", []byte{0xff, 0xfe, 0xfd}, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := looksBinary(tc.sample); got != tc.want {
				t.Fatalf("looksBinary(%q) = %v, want %v", tc.sample, got, tc.want)
			}
		})
	}
}

// TestGetRejectsLocalPathAsFilename verifies the second argument is treated as
// a file name inside the object. A relative local path is looked up inside the
// object and fails, and an absolute path is rejected outright, so a caller
// cannot mistake the argument for a destination.
func TestGetRejectsLocalPathAsFilename(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	createObjectWithFiles(t, ctx, mgr, "gp", map[string]string{"gp.md": "# gp\n"})

	cases := []struct {
		name     string
		filename string
		want     string
	}{
		{"relative local path", "./local.md", "object not found"},
		{"absolute local path", "/tmp/local.md", "must be relative"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := Run(ctx, mgr, []string{"get", "gp", tc.filename})
			if err == nil {
				t.Fatalf("expected an error for %q", tc.filename)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

// TestGetWritesContentToStdoutOnly verifies get never creates a local file. The
// content goes to stdout, so a caller that wants a file must redirect.
func TestGetWritesContentToStdoutOnly(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	createObjectWithFiles(t, ctx, mgr, "gp", map[string]string{"gp.md": "# gp\n"})

	dir := t.TempDir()
	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	defer func() {
		if err := os.Chdir(oldWD); err != nil {
			t.Fatalf("restore wd: %v", err)
		}
	}()

	var buf bytes.Buffer
	oldStdout := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	os.Stdout = w
	runErr := Run(ctx, mgr, []string{"get", "gp", "gp.md"})
	w.Close()
	os.Stdout = oldStdout
	if runErr != nil {
		t.Fatalf("get: %v", runErr)
	}
	_, _ = buf.ReadFrom(r)

	if buf.String() != "# gp\n" {
		t.Fatalf("stdout = %q, want %q", buf.String(), "# gp\n")
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("get created %d local entries, want none", len(entries))
	}
}

// TestPutEmptyFromRejected verifies --from with an empty value is refused
// instead of falling through to the stdin default.
func TestPutEmptyFromRejected(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	createTestObject(t, ctx, mgr, "empty-from-put")

	err := Run(ctx, mgr, []string{"put", "empty-from-put", "a.txt", "--from", ""})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "--from requires a path") {
		t.Errorf("error = %v, want --from requires a path", err)
	}
}

// TestCreateEmptyFromRejected verifies --from with an empty value is refused
// instead of reading redirected stdin as the object markdown.
func TestCreateEmptyFromRejected(t *testing.T) {
	mgr, _, ctx := setupManager(t)

	err := Run(ctx, mgr, []string{"create", "emptyfrom", "--description", "d", "--from", ""})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "--from requires a path") {
		t.Errorf("error = %v, want --from requires a path", err)
	}
}
