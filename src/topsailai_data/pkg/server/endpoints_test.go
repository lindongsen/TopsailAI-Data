package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/models"
)

// newTestHandler builds a handler backed by the shared mock backend.
func newTestHandler() http.Handler {
	srv := New(&mockBackend{}, &Config{Addr: "127.0.0.1:0", Token: testToken, MaxBodyBytes: 1024 * 1024})
	return srv.Handler()
}

// TestServer_ListActualFiles verifies GET /api/v1/objects/{id}/files returns the
// payload file list, which backs the remote "show" folder structure.
func TestServer_ListActualFiles(t *testing.T) {
	handler := newTestHandler()

	req := authedReq(http.MethodGet, "/api/v1/objects/demo/files", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}

	var resp struct {
		Code int      `json:"code"`
		Data []string `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Data) != 2 {
		t.Fatalf("files = %v, want 2 entries", resp.Data)
	}
	if resp.Data[0] != "demo.md" || resp.Data[1] != "notes/a.md" {
		t.Errorf("files = %v, want [demo.md notes/a.md]", resp.Data)
	}
}

// TestServer_ListActualFilesNotFound verifies a missing object maps to 404 with
// the stable error code.
func TestServer_ListActualFilesNotFound(t *testing.T) {
	handler := newTestHandler()

	req := authedReq(http.MethodGet, "/api/v1/objects/notfound/files", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusNotFound)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["code"] != "object_not_found" {
		t.Errorf("code = %v, want object_not_found", resp["code"])
	}
}

// TestServer_StatActualFileHead verifies HEAD on the data endpoint reports the
// file size and directory flag in headers without a body.
func TestServer_StatActualFileHead(t *testing.T) {
	handler := newTestHandler()

	req := authedReq(http.MethodHead, "/api/v1/objects/demo/data/demo.md", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if got := w.Header().Get("X-File-Size"); got != "42" {
		t.Errorf("X-File-Size = %q, want 42", got)
	}
	if got := w.Header().Get("X-Is-Dir"); got != "false" {
		t.Errorf("X-Is-Dir = %q, want false", got)
	}
	if w.Body.Len() != 0 {
		t.Errorf("HEAD body length = %d, want 0", w.Body.Len())
	}
}

// TestServer_StatActualFileHeadNotFound verifies HEAD on a missing file maps to
// 404.
func TestServer_StatActualFileHeadNotFound(t *testing.T) {
	handler := newTestHandler()

	req := authedReq(http.MethodHead, "/api/v1/objects/demo/data/missing.md", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusNotFound)
	}
}

// TestServer_StatActualFileHeadNotFoundMetadata verifies a HEAD error exposes
// its stable code and detailed message in headers.
func TestServer_StatActualFileHeadNotFoundMetadata(t *testing.T) {
	handler := newTestHandler()
	req := authedReq(http.MethodHead, "/api/v1/objects/demo/data/missing.md", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if got := w.Header().Get("X-Topsailai-Error-Code"); got != "object_not_found" {
		t.Fatalf("X-Topsailai-Error-Code = %q, want object_not_found", got)
	}
	if got := w.Header().Get("X-Topsailai-Error-Message"); got != "object not found" {
		t.Fatalf("X-Topsailai-Error-Message = %q, want object not found", got)
	}
}

type appendTrackingBackend struct {
	mockBackend
	called   bool
	filename string
	body     string
}

// AppendActualFile records an append request for endpoint dispatch assertions.
func (b *appendTrackingBackend) AppendActualFile(_ context.Context, _ models.ObjectID, filename string, r io.Reader) error {
	b.called = true
	b.filename = filename
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	b.body = string(data)
	return nil
}

// TestServer_AppendActualFile verifies append=true dispatches to the manager's
// append operation rather than the ordinary write operation.
func TestServer_AppendActualFile(t *testing.T) {
	backend := &appendTrackingBackend{}
	handler := New(backend, &Config{Addr: "127.0.0.1:0", Token: testToken, MaxBodyBytes: 1024 * 1024}).Handler()
	req := authedReq(http.MethodPut, "/api/v1/objects/demo/data/notes/a.txt?append=true", strings.NewReader("tail"))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}
	if !backend.called || backend.filename != "notes/a.txt" || backend.body != "tail" {
		t.Fatalf("append = called:%v filename:%q body:%q", backend.called, backend.filename, backend.body)
	}
}

// TestServer_ListCreatingObjects verifies GET /api/v1/creating returns the
// interrupted-creation candidates used by "gc --status creating".
func TestServer_ListCreatingObjects(t *testing.T) {
	handler := newTestHandler()

	req := authedReq(http.MethodGet, "/api/v1/creating", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}

	var resp struct {
		Data []struct {
			ID     string `json:"id"`
			Status string `json:"status"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(resp.Data) != 1 {
		t.Fatalf("objects = %v, want 1 entry", resp.Data)
	}
	if resp.Data[0].ID != "half" || resp.Data[0].Status != "creating" {
		t.Errorf("object = %+v, want id=half status=creating", resp.Data[0])
	}
}

// TestServer_CleanupCreatingObject verifies POST on the cleanup endpoint
// succeeds and returns the standard envelope.
func TestServer_CleanupCreatingObject(t *testing.T) {
	handler := newTestHandler()

	req := authedReq(http.MethodPost, "/api/v1/objects/half/cleanup", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusOK)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if resp["code"] != float64(0) {
		t.Errorf("code = %v, want 0", resp["code"])
	}
}

// TestServer_CleanupCreatingObjectMethodNotAllowed verifies the cleanup endpoint
// rejects an unsupported method.
func TestServer_CleanupCreatingObjectMethodNotAllowed(t *testing.T) {
	handler := newTestHandler()

	req := authedReq(http.MethodGet, "/api/v1/objects/half/cleanup", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusMethodNotAllowed)
	}
}

// TestServer_GCObjectsRejectsRequestBody verifies the GC endpoint refuses a
// request body instead of silently ignoring it. A caller that sends
// {"status":"ceased"} must not receive the default sweep while believing it
// selected a status.
func TestServer_GCObjectsRejectsRequestBody(t *testing.T) {
	handler := newTestHandler()

	req := authedReq(http.MethodPost, "/api/v1/gc", strings.NewReader(`{"status":"ceased"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", w.Code, http.StatusBadRequest)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	message, _ := resp["message"].(string)
	if !strings.Contains(message, "takes no request body") {
		t.Errorf("message = %q, want it to mention the rejected body", message)
	}
}

// TestServer_GCObjectsAcceptsEmptyBody verifies the normal call still works:
// no body and a force query parameter are both accepted.
func TestServer_GCObjectsAcceptsEmptyBody(t *testing.T) {
	handler := newTestHandler()

	for _, target := range []string{"/api/v1/gc", "/api/v1/gc?force=true"} {
		req := authedReq(http.MethodPost, target, nil)
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("%s: status = %d, want %d", target, w.Code, http.StatusOK)
		}
	}
}

type moveFileTrackingBackend struct {
	mockBackend
	called      bool
	source      string
	destination string
	overwrite   bool
}

func (b *moveFileTrackingBackend) MoveActualFile(_ context.Context, _ models.ObjectID, source string, destination string, overwrite bool) error {
	b.called = true
	b.source = source
	b.destination = destination
	b.overwrite = overwrite
	return nil
}

// TestServer_MoveActualFile verifies the dedicated endpoint dispatches one
// lock-scoped move instead of composing a client-side read, write, and delete.
func TestServer_MoveActualFile(t *testing.T) {
	backend := &moveFileTrackingBackend{}
	handler := New(backend, &Config{Addr: "127.0.0.1:0", Token: testToken, MaxBodyBytes: 1024 * 1024}).Handler()
	req := authedReq(http.MethodPost, "/api/v1/objects/demo/files/move", strings.NewReader(`{"source":"open/a.md","destination":"done/a.md","overwrite":true}`))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", w.Code, w.Body.String())
	}
	if !backend.called || backend.source != "open/a.md" || backend.destination != "done/a.md" || !backend.overwrite {
		t.Fatalf("move = called:%v source:%q destination:%q overwrite:%v", backend.called, backend.source, backend.destination, backend.overwrite)
	}
}
