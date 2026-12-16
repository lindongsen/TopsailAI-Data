package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// TestMapErrorToStatus verifies the error-to-status mapping required by the
// plan: validation failures are 400, missing objects are 404, lifecycle
// conflicts are 409, and unknown errors are 500.
func TestMapErrorToStatus(t *testing.T) {
	cases := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"object not found", apperrors.ErrObjectNotFound, http.StatusNotFound, "object_not_found"},
		{"object exists", apperrors.ErrObjectExists, http.StatusConflict, "object_exists"},
		{"object locked", apperrors.ErrObjectLocked, http.StatusConflict, "object_locked"},
		{"object not active", apperrors.ErrObjectNotActive, http.StatusConflict, "object_not_active"},
		{"invalid name", apperrors.ErrInvalidName, http.StatusBadRequest, "invalid_name"},
		{"invalid tag", apperrors.ErrInvalidTag, http.StatusBadRequest, "invalid_tag"},
		{"missing markdown", apperrors.ErrMissingMarkdown, http.StatusBadRequest, "missing_markdown"},
		{"missing description", apperrors.ErrMissingDescription, http.StatusBadRequest, "missing_description"},
		{"tag not found", apperrors.ErrTagNotFound, http.StatusNotFound, "tag_not_found"},
		{"unknown error", fmt.Errorf("boom"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, code := mapErrorToStatus(tc.err)
			if status != tc.wantStatus {
				t.Errorf("status = %d, want %d", status, tc.wantStatus)
			}
			if code != tc.wantCode {
				t.Errorf("code = %q, want %q", code, tc.wantCode)
			}
		})
	}
}

// TestMapErrorToStatusWrapped verifies that a wrapped sentinel still maps to
// the same status and code, because handlers wrap errors with context.
func TestMapErrorToStatusWrapped(t *testing.T) {
	wrapped := fmt.Errorf("create: %w", apperrors.ErrMissingDescription)
	status, code := mapErrorToStatus(wrapped)
	if status != http.StatusBadRequest {
		t.Errorf("status = %d, want %d", status, http.StatusBadRequest)
	}
	if code != "missing_description" {
		t.Errorf("code = %q, want %q", code, "missing_description")
	}
}

// TestServer_ErrorResponseBody verifies the JSON envelope carries the string
// code and the message for a validation failure.
func TestServer_ErrorResponseBody(t *testing.T) {
	srv := New(&mockBackend{}, &Config{Addr: "127.0.0.1:0", Token: testToken, MaxBodyBytes: 1024 * 1024})
	handler := srv.Handler()

	req := authedReq(http.MethodGet, "/api/v1/objects/notfound", nil)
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
	if resp["message"] == "" {
		t.Error("message must not be empty")
	}
}

// TestMapErrorToStatusFileValidation verifies file and path input failures are
// client errors rather than internal server failures.
func TestMapErrorToStatusFileValidation(t *testing.T) {
	cases := []struct {
		err      error
		wantCode string
	}{
		{fmt.Errorf("write file: %w: folder", apperrors.ErrInvalidArgument), "invalid_argument"},
		{fmt.Errorf("read file: %w: traversal", apperrors.ErrInvalidPath), "invalid_path"},
	}
	for _, tc := range cases {
		status, code := mapErrorToStatus(tc.err)
		if status != http.StatusBadRequest || code != tc.wantCode {
			t.Fatalf("mapErrorToStatus(%v) = (%d, %q), want (400, %q)", tc.err, status, code, tc.wantCode)
		}
	}
}
