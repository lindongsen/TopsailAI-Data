package backend

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/config"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/manager"
)

// TestHTTPBackend_ListActualFiles verifies the request path and the decoded
// payload file list.
func TestHTTPBackend_ListActualFiles(t *testing.T) {
	var capturedPath, capturedMethod string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedMethod = r.Method
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    0,
			"message": "success",
			"data":    []string{"demo.md", "notes/a.md"},
		})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "test-token", "")
	files, err := b.ListActualFiles(context.Background(), "demo")
	if err != nil {
		t.Fatalf("ListActualFiles: %v", err)
	}

	if capturedMethod != http.MethodGet {
		t.Errorf("method = %q, want GET", capturedMethod)
	}
	if capturedPath != "/api/v1/objects/demo/files" {
		t.Errorf("path = %q, want /api/v1/objects/demo/files", capturedPath)
	}
	if len(files) != 2 || files[0] != "demo.md" || files[1] != "notes/a.md" {
		t.Errorf("files = %v, want [demo.md notes/a.md]", files)
	}
}

// TestHTTPBackend_ListActualFilesNotFound verifies a 404 maps to the
// ErrObjectNotFound sentinel.
func TestHTTPBackend_ListActualFilesNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    "object_not_found",
			"message": "object not found",
		})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	_, err := b.ListActualFiles(context.Background(), "nope")
	if err == nil {
		t.Fatal("expected error but got none")
	}
	if !errors.Is(err, apperrors.ErrObjectNotFound) {
		t.Errorf("error = %v, want ErrObjectNotFound", err)
	}
}

// TestHTTPBackend_StatActualFile verifies HEAD is used and the size and
// directory flag are read from the response headers.
func TestHTTPBackend_StatActualFile(t *testing.T) {
	var capturedMethod, capturedPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedMethod = r.Method
		capturedPath = r.URL.Path
		w.Header().Set("X-File-Size", "1234")
		w.Header().Set("X-Is-Dir", "false")
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	info, err := b.StatActualFile(context.Background(), "demo", "notes/a.md")
	if err != nil {
		t.Fatalf("StatActualFile: %v", err)
	}

	if capturedMethod != http.MethodHead {
		t.Errorf("method = %q, want HEAD", capturedMethod)
	}
	if capturedPath != "/api/v1/objects/demo/data/notes/a.md" {
		t.Errorf("path = %q, want /api/v1/objects/demo/data/notes/a.md", capturedPath)
	}
	if info.Size != 1234 {
		t.Errorf("size = %d, want 1234", info.Size)
	}
	if info.IsDir {
		t.Error("IsDir = true, want false")
	}
}

// TestHTTPBackend_StatActualFileNotFound verifies a 404 maps to the sentinel.
func TestHTTPBackend_StatActualFileNotFound(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	_, err := b.StatActualFile(context.Background(), "demo", "missing.md")
	if err == nil {
		t.Fatal("expected error but got none")
	}
	if !errors.Is(err, apperrors.ErrObjectNotFound) {
		t.Errorf("error = %v, want ErrObjectNotFound", err)
	}
}

// TestHTTPBackend_StatActualFilePreservesHeadError verifies HEAD error headers
// retain the server's distinction between a missing file and a missing object.
func TestHTTPBackend_StatActualFilePreservesHeadError(t *testing.T) {
	cases := []struct {
		name    string
		message string
	}{
		{name: "missing file", message: "object not found: file \"notes/nope.md\""},
		{name: "missing object", message: "metadata for \"nosuchobj\": object not found"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("X-Topsailai-Error-Code", "object_not_found")
				w.Header().Set("X-Topsailai-Error-Message", tc.message)
				w.WriteHeader(http.StatusNotFound)
			}))
			defer server.Close()

			b := NewHTTPBackend(server.URL, "", "")
			_, err := b.StatActualFile(context.Background(), "demo", "notes/nope.md")
			if err == nil {
				t.Fatal("expected error but got none")
			}
			if err.Error() != tc.message {
				t.Fatalf("error = %q, want %q", err, tc.message)
			}
			if !errors.Is(err, apperrors.ErrObjectNotFound) {
				t.Fatalf("error = %v, want ErrObjectNotFound", err)
			}
		})
	}
}

// TestHTTPBackend_AppendActualFileUsesServerOperation verifies append sends one
// mutation request and does not perform a client-side read-modify-write.
func TestHTTPBackend_AppendActualFileUsesServerOperation(t *testing.T) {
	var method, path, query, body string
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		method, path, query = r.Method, r.URL.Path, r.URL.RawQuery
		data, _ := io.ReadAll(r.Body)
		body = string(data)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": 0, "message": "success"})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	if err := b.AppendActualFile(context.Background(), "demo", "notes/a.txt", strings.NewReader("tail")); err != nil {
		t.Fatalf("AppendActualFile: %v", err)
	}
	if calls != 1 || method != http.MethodPut || path != "/api/v1/objects/demo/data/notes/a.txt" || query != "append=true" || body != "tail" {
		t.Fatalf("request = calls:%d method:%s path:%s query:%s body:%q", calls, method, path, query, body)
	}
}

// TestHTTPBackend_ListCreatingObjects verifies the creating endpoint path and
// the decoded object list.
func TestHTTPBackend_ListCreatingObjects(t *testing.T) {
	var capturedPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    0,
			"message": "success",
			"data": []map[string]interface{}{
				{"id": "half", "name": "half", "status": "creating"},
			},
		})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	objects, err := b.ListCreatingObjects(context.Background())
	if err != nil {
		t.Fatalf("ListCreatingObjects: %v", err)
	}

	if capturedPath != "/api/v1/creating" {
		t.Errorf("path = %q, want /api/v1/creating", capturedPath)
	}
	if len(objects) != 1 || string(objects[0].ID) != "half" {
		t.Fatalf("objects = %v, want one object with id half", objects)
	}
}

// TestHTTPBackend_CleanupCreatingObject verifies the cleanup endpoint path and
// method.
func TestHTTPBackend_CleanupCreatingObject(t *testing.T) {
	var capturedPath, capturedMethod string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		capturedMethod = r.Method
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"code": 0, "message": "success"})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	if err := b.CleanupCreatingObject(context.Background(), "half"); err != nil {
		t.Fatalf("CleanupCreatingObject: %v", err)
	}

	if capturedMethod != http.MethodPost {
		t.Errorf("method = %q, want POST", capturedMethod)
	}
	if capturedPath != "/api/v1/objects/half/cleanup" {
		t.Errorf("path = %q, want /api/v1/objects/half/cleanup", capturedPath)
	}
}

// TestHTTPBackend_ErrorCodeMapping verifies that each server error code maps to
// the matching sentinel error so callers can inspect the cause.
func TestHTTPBackend_ErrorCodeMapping(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		code       string
		wantTarget error
	}{
		{"not found", http.StatusNotFound, "object_not_found", apperrors.ErrObjectNotFound},
		{"exists", http.StatusConflict, "object_exists", apperrors.ErrObjectExists},
		{"locked", http.StatusConflict, "object_locked", apperrors.ErrObjectLocked},
		{"not active", http.StatusConflict, "object_not_active", apperrors.ErrObjectNotActive},
		{"invalid name", http.StatusBadRequest, "invalid_name", apperrors.ErrInvalidName},
		{"invalid tag", http.StatusBadRequest, "invalid_tag", apperrors.ErrInvalidTag},
		{"missing markdown", http.StatusBadRequest, "missing_markdown", apperrors.ErrMissingMarkdown},
		{"missing description", http.StatusBadRequest, "missing_description", apperrors.ErrMissingDescription},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				json.NewEncoder(w).Encode(map[string]interface{}{
					"code":    tc.code,
					"message": "server said no",
				})
			}))
			defer server.Close()

			b := NewHTTPBackend(server.URL, "", "")
			_, err := b.GetObject(context.Background(), "demo", false)
			if err == nil {
				t.Fatal("expected error but got none")
			}
			if !errors.Is(err, tc.wantTarget) {
				t.Errorf("error = %v, want %v", err, tc.wantTarget)
			}
		})
	}
}

// TestHTTPBackend_NumericErrorCodeStillDecodes verifies a numeric error code is
// still tolerated, so an older server response does not break the client.
func TestHTTPBackend_NumericErrorCodeStillDecodes(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    500,
			"message": "boom",
		})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	_, err := b.GetObject(context.Background(), "demo", false)
	if err == nil {
		t.Fatal("expected error but got none")
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Errorf("error = %v, want it to contain boom", err)
	}
}

// TestHTTPBackend_RawFileErrorPreservesServerMessage verifies raw payload reads
// use the JSON error envelope instead of reducing it to an HTTP status line.
func TestHTTPBackend_RawFileErrorPreservesServerMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    "object_not_found",
			"message": "object not found: file \"notes/nope.md\"",
		})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	_, err := b.ReadActualFile(context.Background(), "demo", "notes/nope.md")
	if err == nil {
		t.Fatal("expected error but got none")
	}
	if got, want := err.Error(), "object not found: file \"notes/nope.md\""; got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}
	if !errors.Is(err, apperrors.ErrObjectNotFound) {
		t.Fatalf("error = %v, want ErrObjectNotFound", err)
	}
}

// TestHTTPBackend_AdmissionErrorPreservesServerMessage verifies direct
// middleware failures retain diagnostic details even without a stable code.
func TestHTTPBackend_AdmissionErrorPreservesServerMessage(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    "Unauthorized",
			"message": "invalid token",
		})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "wrong", "space")
	_, err := b.ReadActualFile(context.Background(), "demo", "demo.md")
	if err == nil || err.Error() != "invalid token" {
		t.Fatalf("error = %v, want invalid token", err)
	}
}

// TestHTTPBackend_WriteActualFileAtUsesServerOperation verifies a positional
// write is sent once with its seek semantics instead of being reimplemented by
// a client-side read-modify-write.
func TestHTTPBackend_WriteActualFileAtUsesServerOperation(t *testing.T) {
	var method, path, query, body string
	var calls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		method, path, query = r.Method, r.URL.Path, r.URL.RawQuery
		data, _ := io.ReadAll(r.Body)
		body = string(data)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": 0, "message": "success"})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	if err := b.WriteActualFileAt(context.Background(), "demo", "notes/a.txt", strings.NewReader("XY"), 3, true); err != nil {
		t.Fatalf("WriteActualFileAt: %v", err)
	}
	if calls != 1 || method != http.MethodPut || path != "/api/v1/objects/demo/data/notes/a.txt" || query != "seek=3&insert=true" || body != "XY" {
		t.Fatalf("request = calls:%d method:%s path:%s query:%s body:%q", calls, method, path, query, body)
	}
}

// TestHTTPBackend_ConfigCarriesClientBoundaryOptions verifies remote file
// commands receive the same client configuration as local commands.
func TestHTTPBackend_ConfigCarriesClientBoundaryOptions(t *testing.T) {
	input := &config.Config{FileMaxBytes: 10, FileNoTruncateExtensions: []string{"txt"}}
	b := NewHTTPBackendWithConfig("http://example.invalid", "", "", input)
	got := b.Config()
	if got.FileMaxBytes != 10 || len(got.FileNoTruncateExtensions) != 1 || got.FileNoTruncateExtensions[0] != "txt" {
		t.Fatalf("Config() = %+v, want file boundary options", got)
	}
	input.FileMaxBytes = 99
	input.FileNoTruncateExtensions[0] = "bin"
	if got.FileMaxBytes != 10 || got.FileNoTruncateExtensions[0] != "txt" {
		t.Fatalf("Config() aliases caller: got %+v after mutation", got)
	}
}

// TestHTTPBackend_ActualDataPathRejectsTraversal verifies that a filename with
// a parent traversal segment is refused before any request is sent, so a
// filename can never escape its object.
func TestHTTPBackend_ActualDataPathRejectsTraversal(t *testing.T) {
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	names := []string{"../escape.enc", "a/../../b", "..", "/abs.enc"}
	for _, name := range names {
		if _, err := b.ReadActualFile(context.Background(), "demo", name); err == nil {
			t.Errorf("ReadActualFile(%q) = nil error, want rejection", name)
		}
		if err := b.WriteActualFile(context.Background(), "demo", name, strings.NewReader("x")); err == nil {
			t.Errorf("WriteActualFile(%q) = nil error, want rejection", name)
		}
	}
	if calls != 0 {
		t.Errorf("server received %d requests, want 0", calls)
	}
}

// TestHTTPBackend_ActualDataPathEscapesSegments verifies that a filename with
// URL-significant characters is escaped per segment, so the server receives the
// literal name instead of a truncated path or a decoded separator, and that a
// filename is cleaned before the request path is built so "./x.txt" and
// "a//b.enc" address the same file the local adapter resolves.
func TestHTTPBackend_ActualDataPathEscapesSegments(t *testing.T) {
	cases := []struct {
		filename string
		wantPath string
	}{
		{"a#b.txt", "/api/v1/objects/demo/data/a%23b.txt"},
		{"q?x.enc", "/api/v1/objects/demo/data/q%3Fx.enc"},
		{"100%.txt", "/api/v1/objects/demo/data/100%25.txt"},
		{"e%2Ff.txt", "/api/v1/objects/demo/data/e%252Ff.txt"},
		{"sp ace.enc", "/api/v1/objects/demo/data/sp%20ace.enc"},
		{"notes/a.txt", "/api/v1/objects/demo/data/notes/a.txt"},
		{"plus+x.enc", "/api/v1/objects/demo/data/plus+x.enc"},
		{"./x.txt", "/api/v1/objects/demo/data/x.txt"},
		{"a//b.enc", "/api/v1/objects/demo/data/a/b.enc"},
		{"sub/./x.enc", "/api/v1/objects/demo/data/sub/x.enc"},
	}
	for _, tc := range cases {
		var captured string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			captured = r.URL.EscapedPath()
			w.Header().Set("X-File-Size", "1")
			w.Header().Set("X-Is-Dir", "false")
			w.WriteHeader(http.StatusOK)
		}))
		b := NewHTTPBackend(server.URL, "", "")
		if _, err := b.StatActualFile(context.Background(), "demo", tc.filename); err != nil {
			server.Close()
			t.Fatalf("StatActualFile(%q): %v", tc.filename, err)
		}
		server.Close()
		if captured != tc.wantPath {
			t.Errorf("StatActualFile(%q) path = %q, want %q", tc.filename, captured, tc.wantPath)
		}
	}
}

func TestHTTPBackendCarriesReadTrackingSuppression(t *testing.T) {
	queries := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries <- r.URL.RawQuery
		if strings.HasSuffix(r.URL.Path, "/files") {
			_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": 0, "message": "success", "data": []string{"demo.md"}})
			return
		}
		_, _ = io.WriteString(w, "content")
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	ctx := manager.WithoutReadTracking(context.Background())
	if _, err := b.ListActualFiles(ctx, "demo"); err != nil {
		t.Fatalf("ListActualFiles: %v", err)
	}
	rc, err := b.ReadActualFile(ctx, "demo", "demo.md")
	if err != nil {
		t.Fatalf("ReadActualFile: %v", err)
	}
	_ = rc.Close()
	for i := 0; i < 2; i++ {
		if got := <-queries; got != "track_read=false" {
			t.Fatalf("query = %q, want track_read=false", got)
		}
	}
}

// TestHTTPBackendArchiveCarriesReadTrackingSuppression proves the archive read
// carries the same suppression as the file reads, so a content comparison does
// not record a read statistic on the server.
func TestHTTPBackendArchiveCarriesReadTrackingSuppression(t *testing.T) {
	queries := make(chan string, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries <- r.URL.RawQuery
		_, _ = io.WriteString(w, "archive")
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	rc, err := b.ReadActualArchive(manager.WithoutReadTracking(context.Background()), "demo")
	if err != nil {
		t.Fatalf("ReadActualArchive: %v", err)
	}
	_ = rc.Close()
	if got := <-queries; got != "track_read=false" {
		t.Fatalf("suppressed archive query = %q, want track_read=false", got)
	}

	rc, err = b.ReadActualArchive(context.Background(), "demo")
	if err != nil {
		t.Fatalf("ReadActualArchive default: %v", err)
	}
	_ = rc.Close()
	if got := <-queries; got != "" {
		t.Fatalf("default archive query = %q, want empty", got)
	}
}

// TestHTTPBackend_MoveActualFile verifies one HTTP request carries the source,
// destination, and explicit overwrite intent.
func TestHTTPBackend_MoveActualFile(t *testing.T) {
	var got map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/objects/demo/files/move" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		_, _ = io.WriteString(w, `{"code":0,"message":"success","data":null}`)
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "").(*HTTPBackend)
	if err := b.MoveActualFile(context.Background(), "demo", "open/a.md", "done/a.md", true); err != nil {
		t.Fatalf("MoveActualFile: %v", err)
	}
	if got["source"] != "open/a.md" || got["destination"] != "done/a.md" || got["overwrite"] != true {
		t.Fatalf("move request = %#v", got)
	}
}

// TestHTTPBackendCarriesFileMutationIntent proves server-target writes and
// deletes preserve the caller's explicit safety intent in one request.
func TestHTTPBackendCarriesFileMutationIntent(t *testing.T) {
	var queries []string
	var methods []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		queries = append(queries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"code": 0, "message": "success"})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "", "")
	writer, ok := b.(OverwriteBackend)
	if !ok {
		t.Fatal("HTTP backend does not expose overwrite intent")
	}
	deleter, ok := b.(PathDeletionBackend)
	if !ok {
		t.Fatal("HTTP backend does not expose recursive-delete intent")
	}
	if err := writer.WriteActualFileWithOverwrite(context.Background(), "demo", "note.md", strings.NewReader("x"), false); err != nil {
		t.Fatalf("create-only write: %v", err)
	}
	if err := writer.WriteActualFileWithOverwrite(context.Background(), "demo", "note.md", strings.NewReader("x"), true); err != nil {
		t.Fatalf("forced write: %v", err)
	}
	if err := deleter.DeleteActualPath(context.Background(), "demo", "notes", false); err != nil {
		t.Fatalf("non-recursive delete: %v", err)
	}
	if err := deleter.DeleteActualPath(context.Background(), "demo", "notes", true); err != nil {
		t.Fatalf("recursive delete: %v", err)
	}

	wantMethods := []string{http.MethodPut, http.MethodPut, http.MethodDelete, http.MethodDelete}
	wantQueries := []string{"", "overwrite=true", "", "recursive=true"}
	for i := range wantMethods {
		if methods[i] != wantMethods[i] || queries[i] != wantQueries[i] {
			t.Fatalf("request %d = %s?%s, want %s?%s", i, methods[i], queries[i], wantMethods[i], wantQueries[i])
		}
	}
}
