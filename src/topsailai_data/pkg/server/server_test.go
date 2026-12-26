package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/adapters"
	"github.com/topsailai/topsailai_data/pkg/config"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// mockBackend implements backend.Backend for testing.
type mockBackend struct{}

func (m *mockBackend) CreateObject(ctx context.Context, name string, opts manager.CreateObjectOptions) (*models.Object, error) {
	if name == "exists" {
		return nil, apperrors.ErrObjectExists
	}
	return &models.Object{ID: models.ObjectID(name), Name: name}, nil
}

func (m *mockBackend) GetObject(ctx context.Context, id models.ObjectID, includeDeleted bool) (*models.Object, error) {
	if id == "notfound" {
		return nil, apperrors.ErrObjectNotFound
	}
	return &models.Object{ID: id, Name: string(id)}, nil
}

func (m *mockBackend) UpdateObject(ctx context.Context, id models.ObjectID, opts manager.UpdateObjectOptions) (*models.Object, error) {
	return &models.Object{ID: id, Name: string(id)}, nil
}

// TransferObject reports a version conflict for the "stale" object so the
// 409 version_conflict mapping can be exercised, and otherwise echoes the
// published object.
func (m *mockBackend) TransferObject(ctx context.Context, id models.ObjectID, opts manager.TransferObjectOptions) (*models.Object, error) {
	if id == "stale" {
		return nil, apperrors.ErrVersionConflict
	}
	return &models.Object{ID: id, Name: string(id), Description: opts.Description, Tags: opts.Tags}, nil
}

func (m *mockBackend) ListObjects(ctx context.Context, opts models.ListOptions) ([]*models.Object, error) {
	return []*models.Object{}, nil
}

func (m *mockBackend) SearchObjects(ctx context.Context, terms []string, opts models.ListOptions) ([]*models.Object, error) {
	return []*models.Object{}, nil
}

func (m *mockBackend) DeleteObject(ctx context.Context, id models.ObjectID) error {
	if id == "locked" {
		return io.ErrClosedPipe
	}
	return nil
}

func (m *mockBackend) RestoreObject(ctx context.Context, id models.ObjectID, r io.Reader) error {
	return nil
}

func (m *mockBackend) MoveObject(ctx context.Context, id models.ObjectID, classify []string) error {
	return nil
}

func (m *mockBackend) AddTag(ctx context.Context, id models.ObjectID, tag string) error {
	return nil
}

func (m *mockBackend) RemoveTag(ctx context.Context, id models.ObjectID, tag string) error {
	return nil
}

func (m *mockBackend) ReadActualFile(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("test content")), nil
}

func (m *mockBackend) WriteActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error {
	return nil
}

func (m *mockBackend) AppendActualFile(ctx context.Context, id models.ObjectID, filename string, r io.Reader) error {
	return nil
}

func (m *mockBackend) WriteActualFileAt(ctx context.Context, id models.ObjectID, filename string, r io.Reader, seek int64, insert bool) error {
	return nil
}

func (m *mockBackend) EditActualFile(ctx context.Context, id models.ObjectID, filename string, planner manager.FileEditPlanner) error {
	return nil
}

func (m *mockBackend) UpdateActualFile(ctx context.Context, id models.ObjectID, filename string, fn func(existing []byte, exists bool) ([]byte, error)) error {
	return nil
}

func (m *mockBackend) ReadActualArchive(ctx context.Context, id models.ObjectID) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader("archive data")), nil
}

func (m *mockBackend) UpdateActualData(ctx context.Context, id models.ObjectID, r io.Reader) error {
	return nil
}

func (m *mockBackend) StatActualFile(ctx context.Context, id models.ObjectID, filename string) (adapters.FileInfo, error) {
	if filename == "missing.md" {
		return adapters.FileInfo{}, apperrors.ErrObjectNotFound
	}
	return adapters.FileInfo{Size: 42, IsDir: false}, nil
}

func (m *mockBackend) ListActualFiles(ctx context.Context, id models.ObjectID) ([]string, error) {
	if id == "notfound" {
		return nil, apperrors.ErrObjectNotFound
	}
	return []string{"demo.md", "notes/a.md"}, nil
}

func (m *mockBackend) DeleteActualFile(ctx context.Context, id models.ObjectID, filename string) error {
	return nil
}

func (m *mockBackend) MoveActualFile(ctx context.Context, id models.ObjectID, source string, destination string, overwrite bool) error {
	return nil
}

func (m *mockBackend) GetObjectStat(ctx context.Context, id models.ObjectID) (*models.ObjectStat, error) {
	return &models.ObjectStat{}, nil
}

func (m *mockBackend) TopObjectStats(ctx context.Context, opts manager.TopStatsOptions) ([]*manager.ObjectStatEntry, error) {
	return []*manager.ObjectStatEntry{}, nil
}

func (m *mockBackend) GCObjects(ctx context.Context, force bool) error {
	return nil
}

func (m *mockBackend) ListCreatingObjects(ctx context.Context) ([]*models.Object, error) {
	return []*models.Object{
		{ID: "half", Name: "half", Path: "2026/1208/1200/half", Status: models.ObjectStatusCreating},
	}, nil
}

func (m *mockBackend) CleanupCreatingObject(ctx context.Context, id models.ObjectID) error {
	return nil
}

func (m *mockBackend) ListDeletedObjects(ctx context.Context) ([]*models.Object, error) {
	return []*models.Object{}, nil
}

func (m *mockBackend) Root() string {
	return "/tmp/test"
}

func (m *mockBackend) Config() *config.Config {
	return &config.Config{}
}

func (m *mockBackend) Close() error {
	return nil
}

// testToken is the admission token used by tests that exercise endpoint
// behavior. Tests that verify admission itself configure their own token.
const testToken = "secret"

// testSpaceID is the x-external-user-id space selector used by tests that
// exercise endpoint behavior. The space middleware requires a valid selector on
// every data request, independently of the admission token.
const testSpaceID = "test-user"

// authedReq builds a request that carries the admission token and a valid space
// selector so it passes the fail-closed admission middleware and the space
// middleware and reaches the endpoint under test.
func authedReq(method, target string, body io.Reader) *http.Request {
	req := httptest.NewRequest(method, target, body)
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("X-External-User-Id", testSpaceID)
	return req
}

func TestServer_Authentication(t *testing.T) {
	tests := []struct {
		name           string
		token          string
		authHeader     string
		wantStatusCode int
	}{
		{
			name:           "no token configured",
			token:          "",
			authHeader:     "",
			wantStatusCode: http.StatusUnauthorized,
		},
		{
			name:           "token configured but no auth header",
			token:          "secret",
			authHeader:     "",
			wantStatusCode: http.StatusUnauthorized,
		},
		{
			name:           "token configured with valid auth",
			token:          "secret",
			authHeader:     "Bearer secret",
			wantStatusCode: http.StatusOK,
		},
		{
			name:           "token configured with invalid auth",
			token:          "secret",
			authHeader:     "Bearer wrong",
			wantStatusCode: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &Config{
				Addr:         "127.0.0.1:0",
				Token:        tt.token,
				MaxBodyBytes: 1024 * 1024,
			}
			srv := New(&mockBackend{}, cfg)
			handler := srv.Handler()

			req := httptest.NewRequest(http.MethodGet, "/api/v1/objects", nil)
			req.Header.Set("X-External-User-Id", testSpaceID)
			if tt.authHeader != "" {
				req.Header.Set("Authorization", tt.authHeader)
			}

			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)

			if w.Code != tt.wantStatusCode {
				t.Errorf("expected status %d, got %d", tt.wantStatusCode, w.Code)
			}
		})
	}
}

func TestServer_NotFound(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        testToken,
		MaxBodyBytes: 1024 * 1024,
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	req := authedReq(http.MethodGet, "/api/v1/objects/notfound", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusNotFound {
		t.Errorf("expected status 404, got %d", w.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp["code"] != "object_not_found" {
		t.Errorf("expected code object_not_found, got %v", resp["code"])
	}
}

func TestServer_Conflict(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        testToken,
		MaxBodyBytes: 1024 * 1024,
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	req := authedReq(http.MethodDelete, "/api/v1/objects/locked", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	// The mock returns an error for "locked" objects
	if w.Code != http.StatusInternalServerError {
		t.Errorf("expected status 500 for locked object, got %d", w.Code)
	}
}

func TestServer_BodySizeLimit(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        testToken,
		MaxBodyBytes: 10, // Very small limit
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	// Create a request with body larger than the limit
	largeBody := strings.Repeat("x", 100)
	req := authedReq(http.MethodPost, "/api/v1/objects", strings.NewReader(largeBody))
	req.ContentLength = int64(len(largeBody))

	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("expected status 413, got %d", w.Code)
	}
}

// positionalWriteBackend records the transport-level positional write passed
// through by the HTTP handler.
type positionalWriteBackend struct {
	mockBackend
	seek   int64
	insert bool
	body   string
	calls  int
}

func (b *positionalWriteBackend) WriteActualFileAt(_ context.Context, _ models.ObjectID, _ string, r io.Reader, seek int64, insert bool) error {
	data, _ := io.ReadAll(r)
	b.seek, b.insert, b.body, b.calls = seek, insert, string(data), b.calls+1
	return nil
}

// directoryReadBackend reports one payload path as a directory.
type directoryReadBackend struct{ mockBackend }

func (b *directoryReadBackend) StatActualFile(_ context.Context, _ models.ObjectID, filename string) (adapters.FileInfo, error) {
	return adapters.FileInfo{IsDir: filename == "notes"}, nil
}

// TestServer_FileReadRejectsDirectory verifies raw GET does not silently stream
// a directory as an empty successful file.
func TestServer_FileReadRejectsDirectory(t *testing.T) {
	srv := New(&directoryReadBackend{}, &Config{Token: testToken, MaxBodyBytes: 1024})
	req := authedReq(http.MethodGet, "/api/v1/objects/demo/data/notes", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", w.Code)
	}
	var response map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response["message"] != "read notes: is a directory" {
		t.Fatalf("message = %v, want directory detail", response["message"])
	}
}

// TestServer_PositionalWriteDelegatesOnce verifies seek and insert are handled
// by the authoritative backend operation instead of a client-side rewrite.
func TestServer_PositionalWriteDelegatesOnce(t *testing.T) {
	backend := &positionalWriteBackend{}
	srv := New(backend, &Config{Token: testToken, MaxBodyBytes: 1024})
	req := authedReq(http.MethodPut, "/api/v1/objects/demo/data/notes/a.txt?seek=3&insert=true", strings.NewReader("XY"))
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", w.Code, w.Body.String())
	}
	if backend.calls != 1 || backend.seek != 3 || !backend.insert || backend.body != "XY" {
		t.Fatalf("write = calls:%d seek:%d insert:%t body:%q", backend.calls, backend.seek, backend.insert, backend.body)
	}
}

func TestServer_ListObjects(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        testToken,
		MaxBodyBytes: 1024 * 1024,
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	req := authedReq(http.MethodGet, "/api/v1/objects", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp["code"] != float64(0) {
		t.Errorf("expected code 0, got %v", resp["code"])
	}
}

func TestServer_GetObject(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        testToken,
		MaxBodyBytes: 1024 * 1024,
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	req := authedReq(http.MethodGet, "/api/v1/objects/test-obj", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}

	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}

	if resp["code"] != float64(0) {
		t.Errorf("expected code 0, got %v", resp["code"])
	}
}

func TestServer_Search(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        testToken,
		MaxBodyBytes: 1024 * 1024,
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	req := authedReq(http.MethodGet, "/api/v1/search?q=test", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}
}

func TestServer_SearchMissingQuery(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        testToken,
		MaxBodyBytes: 1024 * 1024,
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	req := authedReq(http.MethodGet, "/api/v1/search", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusBadRequest {
		t.Errorf("expected status 400, got %d", w.Code)
	}
}

func TestServer_MethodNotAllowed(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        testToken,
		MaxBodyBytes: 1024 * 1024,
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	req := authedReq(http.MethodPatch, "/api/v1/objects", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("expected status 405, got %d", w.Code)
	}
} // TestServer_ConflictOnCreate verifies that creating an object that already
// exists returns HTTP 409 Conflict.
func TestServer_ConflictOnCreate(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        testToken,
		MaxBodyBytes: 1024 * 1024,
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	body := `{"name":"exists","description":"duplicate"}`
	req := authedReq(http.MethodPost, "/api/v1/objects", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Errorf("expected status 409, got %d", w.Code)
	}
}

// TestServer_Health verifies the public health endpoint requires no token and
// reports OK even when a token is configured for the rest of the API.
func TestServer_Health(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        "secret",
		MaxBodyBytes: 1024 * 1024,
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d", w.Code)
	}
	var resp map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if resp["code"] != float64(0) {
		t.Errorf("expected code 0, got %v", resp["code"])
	}
}

// TestServer_FailClosedAdmission verifies that with no admission token
// configured the server rejects every data request while keeping the health
// endpoint public. This is the fail-closed default-deny behavior required by
// the admission contract.
func TestServer_FailClosedAdmission(t *testing.T) {
	cfg := &Config{
		Addr:         "127.0.0.1:0",
		Token:        "",
		MaxBodyBytes: 1024 * 1024,
	}
	srv := New(&mockBackend{}, cfg)
	handler := srv.Handler()

	// Health stays public even when admission is closed.
	healthReq := httptest.NewRequest(http.MethodGet, "/api/v1/health", nil)
	healthW := httptest.NewRecorder()
	handler.ServeHTTP(healthW, healthReq)
	if healthW.Code != http.StatusOK {
		t.Errorf("health: expected status 200, got %d", healthW.Code)
	}

	// A data request without any token is rejected.
	dataReq := httptest.NewRequest(http.MethodGet, "/api/v1/objects", nil)
	dataW := httptest.NewRecorder()
	handler.ServeHTTP(dataW, dataReq)
	if dataW.Code != http.StatusUnauthorized {
		t.Errorf("data without token: expected status 401, got %d", dataW.Code)
	}

	// Even a request that presents a bearer token is rejected, because no
	// admission token is configured to validate against.
	authedDataReq := httptest.NewRequest(http.MethodGet, "/api/v1/objects", nil)
	authedDataReq.Header.Set("Authorization", "Bearer anything")
	authedDataW := httptest.NewRecorder()
	handler.ServeHTTP(authedDataW, authedDataReq)
	if authedDataW.Code != http.StatusUnauthorized {
		t.Errorf("data with bearer but no configured token: expected status 401, got %d", authedDataW.Code)
	}
}

// countingActualBackend records how many actual-data calls reached the backend.
type countingActualBackend struct {
	mockBackend
	calls int
}

func (b *countingActualBackend) ReadActualFile(_ context.Context, _ models.ObjectID, _ string) (io.ReadCloser, error) {
	b.calls++
	return io.NopCloser(strings.NewReader("content")), nil
}

func (b *countingActualBackend) WriteActualFile(_ context.Context, _ models.ObjectID, _ string, _ io.Reader) error {
	b.calls++
	return nil
}

func (b *countingActualBackend) StatActualFile(_ context.Context, _ models.ObjectID, _ string) (adapters.FileInfo, error) {
	b.calls++
	return adapters.FileInfo{Size: 1}, nil
}

// TestServer_PathGuardRejectsTraversal verifies a request path with a parent
// traversal segment is refused with 400 invalid_path before the mux can clean
// it into another object's route, and the backend is never called.
func TestServer_PathGuardRejectsTraversal(t *testing.T) {
	backend := &countingActualBackend{}
	srv := New(backend, &Config{Token: testToken, MaxBodyBytes: 1024})

	targets := []string{
		"/api/v1/objects/demo/data/../../other/data/esc.enc",
		"/api/v1/objects/demo/data/../esc.enc",
		"/api/v1/objects/demo/data/a/../../b",
	}
	for _, target := range targets {
		req := authedReq(http.MethodGet, target, nil)
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400: %s", target, w.Code, w.Body.String())
			continue
		}
		var response map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s: decode response: %v", target, err)
		}
		if response["code"] != "invalid_path" {
			t.Errorf("%s: code = %v, want invalid_path", target, response["code"])
		}
	}
	if backend.calls != 0 {
		t.Errorf("backend calls = %d, want 0", backend.calls)
	}
}

// TestServer_ActualDataRejectsInvalidFilename verifies handleActualData refuses
// an invalid filename with invalid_argument instead of passing it to the
// backend.
func TestServer_ActualDataRejectsInvalidFilename(t *testing.T) {
	backend := &countingActualBackend{}
	srv := New(backend, &Config{Token: testToken, MaxBodyBytes: 1024})

	req := authedReq(http.MethodGet, "/api/v1/objects/demo/data/a%5Cb", nil)
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400: %s", w.Code, w.Body.String())
	}
	var response map[string]interface{}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if response["code"] != "invalid_argument" {
		t.Errorf("code = %v, want invalid_argument", response["code"])
	}
	if backend.calls != 0 {
		t.Errorf("backend calls = %d, want 0", backend.calls)
	}
}

// TestServer_PathGuardRejectsNonCanonicalPath verifies a request path that is
// not already canonical (a "." segment or a doubled slash) is refused with 400
// invalid_path instead of being redirected by the mux, so a write is never
// turned into a read and a filename never escapes its object. A trailing slash
// is canonical for the mux and stays served.
func TestServer_PathGuardRejectsNonCanonicalPath(t *testing.T) {
	backend := &countingActualBackend{}
	srv := New(backend, &Config{Token: testToken, MaxBodyBytes: 1024})

	targets := []string{
		"/api/v1/objects/demo/data/./x.txt",
		"/api/v1/objects/demo/data/a//b.enc",
		"/api/v1/objects/demo/data/sub/./x.enc",
	}
	for _, target := range targets {
		req := authedReq(http.MethodPut, target, strings.NewReader("x"))
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400: %s", target, w.Code, w.Body.String())
			continue
		}
		if loc := w.Header().Get("Location"); loc != "" {
			t.Errorf("%s: Location = %q, want none", target, loc)
		}
		var response map[string]interface{}
		if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
			t.Fatalf("%s: decode response: %v", target, err)
		}
		if response["code"] != "invalid_path" {
			t.Errorf("%s: code = %v, want invalid_path", target, response["code"])
		}
	}
	if backend.calls != 0 {
		t.Errorf("backend calls = %d, want 0", backend.calls)
	}
}

// mutationIntentBackend records whole-file overwrite and recursive-delete
// intent received by the HTTP server.
type mutationIntentBackend struct {
	mockBackend
	overwrite bool
	recursive bool
	writes    int
	deletes   int
}

func (b *mutationIntentBackend) WriteActualFileWithOverwrite(_ context.Context, _ models.ObjectID, _ string, r io.Reader, overwrite bool) error {
	b.writes++
	b.overwrite = overwrite
	_, _ = io.Copy(io.Discard, r)
	return nil
}

func (b *mutationIntentBackend) DeleteActualPath(_ context.Context, _ models.ObjectID, _ string, recursive bool) error {
	b.deletes++
	b.recursive = recursive
	return nil
}

// TestServerDelegatesFileMutationIntent proves the HTTP boundary performs one
// authoritative backend operation with the caller's explicit intent.
func TestServerDelegatesFileMutationIntent(t *testing.T) {
	b := &mutationIntentBackend{}
	srv := New(b, &Config{Token: testToken, MaxBodyBytes: 1024})

	writeReq := authedReq(http.MethodPut, "/api/v1/objects/demo/data/note.md?overwrite=true", strings.NewReader("new"))
	writeResponse := httptest.NewRecorder()
	srv.Handler().ServeHTTP(writeResponse, writeReq)
	if writeResponse.Code != http.StatusOK || b.writes != 1 || !b.overwrite {
		t.Fatalf("write = status:%d calls:%d overwrite:%t body:%s", writeResponse.Code, b.writes, b.overwrite, writeResponse.Body.String())
	}

	deleteReq := authedReq(http.MethodDelete, "/api/v1/objects/demo/data/notes?recursive=true", nil)
	deleteResponse := httptest.NewRecorder()
	srv.Handler().ServeHTTP(deleteResponse, deleteReq)
	if deleteResponse.Code != http.StatusOK || b.deletes != 1 || !b.recursive {
		t.Fatalf("delete = status:%d calls:%d recursive:%t body:%s", deleteResponse.Code, b.deletes, b.recursive, deleteResponse.Body.String())
	}
}
