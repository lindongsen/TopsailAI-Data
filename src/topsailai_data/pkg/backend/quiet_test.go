package backend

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

func TestHTTPBackendQuietRequestsCarryQuietQuery(t *testing.T) {
	var requested []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requested = append(requested, r.URL.Path+"?"+r.URL.RawQuery)
		if strings.HasSuffix(r.URL.Path, "/files") {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"code": 0, "message": "success", "data": []string{"demo.md"},
			})
			return
		}
		_, _ = w.Write([]byte("content"))
	}))
	defer server.Close()

	base := NewHTTPBackend(server.URL, "test-token", "")
	b, ok := base.(QuietBackend)
	if !ok {
		t.Fatal("the HTTP backend must expose the quiet read seam")
	}
	files, err := b.ListActualFilesQuiet(context.Background(), "demo")
	if err != nil || len(files) != 1 {
		t.Fatalf("quiet list failed: files=%v err=%v", files, err)
	}
	rc, err := b.ReadActualFileQuiet(context.Background(), "demo", "demo.md")
	if err != nil {
		t.Fatalf("quiet read failed: %v", err)
	}
	defer rc.Close()
	_, _ = io.ReadAll(rc)

	want := []string{"/api/v1/objects/demo/files?quiet=1", "/api/v1/objects/demo/data/demo.md?quiet=1"}
	if len(requested) != len(want) {
		t.Fatalf("unexpected requests: %v", requested)
	}
	for i := range want {
		if requested[i] != want[i] {
			t.Fatalf("request %d = %q, want %q", i, requested[i], want[i])
		}
	}
}

func TestQuietHelperFallsBackToCountingBackend(t *testing.T) {
	b := &countingOnlyBackend{}
	if _, err := ListActualFilesQuiet(context.Background(), b, "demo"); err != nil {
		t.Fatalf("fallback list failed: %v", err)
	}
	rc, err := ReadActualFileQuiet(context.Background(), b, "demo", "demo.md")
	if err != nil {
		t.Fatalf("fallback read failed: %v", err)
	}
	defer rc.Close()
	if !b.listed || !b.read {
		t.Fatal("expected the counting backend to be used when no quiet seam exists")
	}
}

// countingOnlyBackend exposes the historical counting calls and no quiet seam,
// so the package helpers must fall back to them.
type countingOnlyBackend struct {
	Backend
	listed bool
	read   bool
}

func (b *countingOnlyBackend) ListActualFiles(ctx context.Context, id models.ObjectID) ([]string, error) {
	b.listed = true
	return []string{"demo.md"}, nil
}

func (b *countingOnlyBackend) ReadActualFile(ctx context.Context, id models.ObjectID, filename string) (io.ReadCloser, error) {
	b.read = true
	return io.NopCloser(strings.NewReader("content")), nil
}
