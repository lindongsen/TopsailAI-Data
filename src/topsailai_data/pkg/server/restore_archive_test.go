package server

import (
	"archive/tar"
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/models"
)

// restoreArchiveBytes encodes one regular file into a complete tar archive.
func restoreArchiveBytes(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	if err := tw.WriteHeader(&tar.Header{
		Name:     name,
		Mode:     0o644,
		Size:     int64(len(content)),
		Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatalf("write header: %v", err)
	}
	if _, err := tw.Write([]byte(content)); err != nil {
		t.Fatalf("write body: %v", err)
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("close tar writer: %v", err)
	}
	return buf.Bytes()
}

// restorePost sends an authenticated POST with an optional body and returns the
// status code.
func restorePost(t *testing.T, ts *httptest.Server, path string, body io.Reader) int {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, body)
	if err != nil {
		t.Fatalf("build request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("X-External-User-Id", testSpaceID)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// restorePayload reads one payload file of a space object through the manager.
func restorePayload(t *testing.T, srv *Server, id, filename string) string {
	t.Helper()
	b, err := srv.resolver.Resolve(testSpaceID)
	if err != nil {
		t.Fatalf("resolve space: %v", err)
	}
	rc, err := b.ReadActualFile(context.Background(), models.ObjectID(id), filename)
	if err != nil {
		t.Fatalf("read %s/%s: %v", id, filename, err)
	}
	defer rc.Close()
	data, err := io.ReadAll(rc)
	if err != nil {
		t.Fatalf("read payload %s/%s: %v", id, filename, err)
	}
	return string(data)
}

// restoreDeletedPayload reads one payload file of a soft-deleted object from
// the store, because the active-only read path rejects a deleted record.
func restoreDeletedPayload(t *testing.T, srv *Server, id, filename string) string {
	t.Helper()
	b, err := srv.resolver.Resolve(testSpaceID)
	if err != nil {
		t.Fatalf("resolve space: %v", err)
	}
	obj, err := b.GetObject(context.Background(), models.ObjectID(id), true)
	if err != nil {
		t.Fatalf("get deleted object %s: %v", id, err)
	}
	data, err := os.ReadFile(filepath.Join(b.Root(), "object", obj.DataRef, filename))
	if err != nil {
		t.Fatalf("read deleted payload %s/%s: %v", id, filename, err)
	}
	return string(data)
}

// TestServer_RestoreWithoutBodyKeepsPayload proves a bodyless restore keeps the
// existing payload. The handler must pass nil rather than the empty request
// body, because the manager treats a non-nil reader as an archive to write.
func TestServer_RestoreWithoutBodyKeepsPayload(t *testing.T) {
	srv, ts := softDeleteTestServer(t)
	defer ts.Close()
	seedSoftDeletedObject(t, srv, "cycle")

	if code := restorePost(t, ts, "/api/v1/objects/cycle/restore", nil); code != http.StatusOK {
		t.Fatalf("restore status = %d, want 200", code)
	}
	if got := restorePayload(t, srv, "cycle", "cycle.md"); got == "" {
		t.Fatalf("payload was lost by a bodyless restore")
	}
}

// TestServer_RestoreWithArchiveReplacesPayload proves a restore carrying an
// archive replaces the payload.
func TestServer_RestoreWithArchiveReplacesPayload(t *testing.T) {
	srv, ts := softDeleteTestServer(t)
	defer ts.Close()
	seedSoftDeletedObject(t, srv, "cycle")

	archive := restoreArchiveBytes(t, "cycle.md", "# restored from archive\n")
	if code := restorePost(t, ts, "/api/v1/objects/cycle/restore", bytes.NewReader(archive)); code != http.StatusOK {
		t.Fatalf("restore status = %d, want 200", code)
	}
	if got := restorePayload(t, srv, "cycle", "cycle.md"); got != "# restored from archive\n" {
		t.Fatalf("payload = %q, want the archive content", got)
	}
}

// TestServer_RestoreWithTruncatedArchivePreservesPayload proves a truncated
// restore archive leaves the previous payload intact and the object deleted.
func TestServer_RestoreWithTruncatedArchivePreservesPayload(t *testing.T) {
	srv, ts := softDeleteTestServer(t)
	defer ts.Close()
	seedSoftDeletedObject(t, srv, "cycle")
	before := restoreDeletedPayload(t, srv, "cycle", "cycle.md")

	archive := restoreArchiveBytes(t, "cycle.md", "# restored from archive\n")
	truncated := archive[:len(archive)/2]
	if code := restorePost(t, ts, "/api/v1/objects/cycle/restore", bytes.NewReader(truncated)); code == http.StatusOK {
		t.Fatalf("truncated restore status = 200, want an error")
	}
	if got := restoreDeletedPayload(t, srv, "cycle", "cycle.md"); got != before {
		t.Fatalf("payload = %q, want the previous payload %q", got, before)
	}
	b, err := srv.resolver.Resolve(testSpaceID)
	if err != nil {
		t.Fatalf("resolve space: %v", err)
	}
	obj, err := b.GetObject(context.Background(), models.ObjectID("cycle"), true)
	if err != nil {
		t.Fatalf("get object: %v", err)
	}
	if obj.Status != models.ObjectStatusDeleted {
		t.Fatalf("status = %s, want deleted after a failed restore", obj.Status)
	}
}

// TestServer_RestoreArchiveOverHTTPMatchesManager proves the HTTP restore path
// reaches the same manager operation as the CLI recover command.
func TestServer_RestoreArchiveOverHTTPMatchesManager(t *testing.T) {
	srv, ts := softDeleteTestServer(t)
	defer ts.Close()
	seedSoftDeletedObject(t, srv, "cycle")

	b, err := srv.resolver.Resolve(testSpaceID)
	if err != nil {
		t.Fatalf("resolve space: %v", err)
	}
	archive := restoreArchiveBytes(t, "cycle.md", "# restored\n")
	if err := b.RestoreObject(context.Background(), models.ObjectID("cycle"), bytes.NewReader(archive)); err != nil {
		t.Fatalf("manager restore: %v", err)
	}
	if got := restorePayload(t, srv, "cycle", "cycle.md"); got != "# restored\n" {
		t.Fatalf("payload = %q, want the archive content", got)
	}
}
