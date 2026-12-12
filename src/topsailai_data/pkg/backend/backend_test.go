package backend

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

func TestHTTPBackend_GetObject(t *testing.T) {
	tests := []struct {
		name           string
		statusCode     int
		responseBody   interface{}
		includeDeleted bool
		wantErr        bool
		wantPath       string
	}{
		{
			name:       "successful get",
			statusCode: http.StatusOK,
			responseBody: map[string]interface{}{
				"code":    0,
				"message": "success",
				"data": map[string]interface{}{
					"id":          "test-obj",
					"name":        "test-obj",
					"description": "test description",
					"status":      "active",
				},
			},
			includeDeleted: false,
			wantErr:        false,
			wantPath:       "/api/v1/objects/test-obj",
		},
		{
			name:       "object not found",
			statusCode: http.StatusNotFound,
			responseBody: map[string]interface{}{
				"code":    404,
				"message": "object not found",
			},
			includeDeleted: false,
			wantErr:        true,
			wantPath:       "/api/v1/objects/test-obj",
		},
		{
			name:       "with include_deleted",
			statusCode: http.StatusOK,
			responseBody: map[string]interface{}{
				"code":    0,
				"message": "success",
				"data": map[string]interface{}{
					"id":     "test-obj",
					"status": "deleted",
				},
			},
			includeDeleted: true,
			wantErr:        false,
			wantPath:       "/api/v1/objects/test-obj?include_deleted=true",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var capturedPath string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				capturedPath = r.URL.Path
				if r.URL.RawQuery != "" {
					capturedPath += "?" + r.URL.RawQuery
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				json.NewEncoder(w).Encode(tt.responseBody)
			}))
			defer server.Close()

			b := NewHTTPBackend(server.URL, "test-token", "")
			obj, err := b.GetObject(context.Background(), "test-obj", tt.includeDeleted)

			if tt.wantErr && err == nil {
				t.Error("expected error but got none")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
			if capturedPath != tt.wantPath {
				t.Errorf("expected path %s, got %s", tt.wantPath, capturedPath)
			}
			if !tt.wantErr && obj == nil {
				t.Error("expected object but got nil")
			}
		})
	}
}

func TestHTTPBackend_CreateObject(t *testing.T) {
	var capturedMethod string
	var capturedPath string
	var capturedBody map[string]interface{}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedMethod = r.Method
		capturedPath = r.URL.Path

		var body map[string]interface{}
		json.NewDecoder(r.Body).Decode(&body)
		capturedBody = body

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    0,
			"message": "success",
			"data": map[string]interface{}{
				"id":   "new-obj",
				"name": "new-obj",
			},
		})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "test-token", "")
	obj, err := b.CreateObject(context.Background(), "new-obj", manager.CreateObjectOptions{
		Description: "test description",
		Tags:        []string{"tag1", "tag2"},
	})

	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if obj == nil {
		t.Error("expected object but got nil")
	}
	if capturedMethod != http.MethodPost {
		t.Errorf("expected POST, got %s", capturedMethod)
	}
	if capturedPath != "/api/v1/objects" {
		t.Errorf("expected /api/v1/objects, got %s", capturedPath)
	}
	if capturedBody["name"] != "new-obj" {
		t.Errorf("expected name 'new-obj', got %v", capturedBody["name"])
	}
}

func TestHTTPBackend_DeleteObject(t *testing.T) {
	tests := []struct {
		name         string
		statusCode   int
		responseBody interface{}
		wantErr      bool
	}{
		{
			name:       "successful delete",
			statusCode: http.StatusOK,
			responseBody: map[string]interface{}{
				"code":    0,
				"message": "success",
			},
			wantErr: false,
		},
		{
			name:       "object not found",
			statusCode: http.StatusNotFound,
			responseBody: map[string]interface{}{
				"code":    404,
				"message": "object not found",
			},
			wantErr: true,
		},
		{
			name:       "conflict error",
			statusCode: http.StatusConflict,
			responseBody: map[string]interface{}{
				"code":    409,
				"message": "object is locked",
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodDelete {
					t.Errorf("expected DELETE, got %s", r.Method)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				json.NewEncoder(w).Encode(tt.responseBody)
			}))
			defer server.Close()

			b := NewHTTPBackend(server.URL, "test-token", "")
			err := b.DeleteObject(context.Background(), "test-obj")

			if tt.wantErr && err == nil {
				t.Error("expected error but got none")
			}
			if !tt.wantErr && err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
}

func TestHTTPBackend_Authentication(t *testing.T) {
	var capturedAuthHeader string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedAuthHeader = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    0,
			"message": "success",
			"data":    map[string]interface{}{},
		})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "my-secret-token", "")
	_, err := b.GetObject(context.Background(), "test-obj", false)

	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if capturedAuthHeader != "Bearer my-secret-token" {
		t.Errorf("expected 'Bearer my-secret-token', got '%s'", capturedAuthHeader)
	}
}

func TestHTTPBackend_ErrorParsing(t *testing.T) {
	tests := []struct {
		name          string
		statusCode    int
		responseBody  interface{}
		wantErrSubstr string
	}{
		{
			name:          "404 error",
			statusCode:    http.StatusNotFound,
			responseBody:  map[string]interface{}{"code": 404, "message": "object not found"},
			wantErrSubstr: "object not found",
		},
		{
			name:          "409 conflict",
			statusCode:    http.StatusConflict,
			responseBody:  map[string]interface{}{"code": 409, "message": "object is locked"},
			wantErrSubstr: "object is locked",
		},
		{
			name:          "500 internal error",
			statusCode:    http.StatusInternalServerError,
			responseBody:  map[string]interface{}{"code": 500, "message": "internal server error"},
			wantErrSubstr: "internal server error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				json.NewEncoder(w).Encode(tt.responseBody)
			}))
			defer server.Close()

			b := NewHTTPBackend(server.URL, "test-token", "")
			_, err := b.GetObject(context.Background(), "test-obj", false)

			if err == nil {
				t.Error("expected error but got none")
			}
			if err != nil && !strings.Contains(err.Error(), tt.wantErrSubstr) {
				t.Errorf("expected error containing '%s', got '%v'", tt.wantErrSubstr, err)
			}
		})
	}
}

func TestHTTPBackend_ListObjects(t *testing.T) {
	var capturedPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		if r.URL.RawQuery != "" {
			capturedPath += "?" + r.URL.RawQuery
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    0,
			"message": "success",
			"data": []map[string]interface{}{
				{"id": "obj1", "name": "obj1"},
				{"id": "obj2", "name": "obj2"},
			},
		})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "test-token", "")
	objects, err := b.ListObjects(context.Background(), models.ListOptions{
		Offset: 10,
		Limit:  20,
		Tags:   []string{"tag1"},
	})

	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if len(objects) != 2 {
		t.Errorf("expected 2 objects, got %d", len(objects))
	}
	if !strings.Contains(capturedPath, "offset=10") {
		t.Errorf("expected path to contain offset=10, got %s", capturedPath)
	}
	if !strings.Contains(capturedPath, "limit=20") {
		t.Errorf("expected path to contain limit=20, got %s", capturedPath)
	}
}

func TestHTTPBackend_SearchObjects(t *testing.T) {
	var capturedPath string

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		if r.URL.RawQuery != "" {
			capturedPath += "?" + r.URL.RawQuery
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		json.NewEncoder(w).Encode(map[string]interface{}{
			"code":    0,
			"message": "success",
			"data":    []map[string]interface{}{},
		})
	}))
	defer server.Close()

	b := NewHTTPBackend(server.URL, "test-token", "")
	_, err := b.SearchObjects(context.Background(), []string{"term1", "term2"}, models.ListOptions{})

	if err != nil {
		t.Errorf("unexpected error: %v", err)
	}
	if !strings.Contains(capturedPath, "q=term1|term2") {
		t.Errorf("expected path to contain q=term1|term2, got %s", capturedPath)
	}
}
