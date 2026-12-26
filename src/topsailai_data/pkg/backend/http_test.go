package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/manager"
)

func TestHTTPBackendUsesConfiguredAndDefaultTimeout(t *testing.T) {
	configured := NewHTTPBackendWithConfig("http://example.invalid", "", "", &config.Config{HTTPTimeout: 7 * time.Minute})
	configuredHTTP, ok := configured.(*HTTPBackend)
	if !ok {
		t.Fatalf("backend type = %T", configured)
	}
	if configuredHTTP.httpClient.Timeout != 7*time.Minute {
		t.Fatalf("configured timeout = %s", configuredHTTP.httpClient.Timeout)
	}
	defaulted := NewHTTPBackend("http://example.invalid", "", "")
	defaultHTTP, ok := defaulted.(*HTTPBackend)
	if !ok {
		t.Fatalf("backend type = %T", defaulted)
	}
	if defaultHTTP.httpClient.Timeout != 5*time.Minute {
		t.Fatalf("default timeout = %s", defaultHTTP.httpClient.Timeout)
	}
}

// TestHTTPBackendTransfersPayloadLargerThanThreeMiBAfterThirtySeconds proves the
// configured client timeout, rather than the former fixed 30-second deadline,
// governs a complete large transfer.
func TestHTTPBackendTransfersPayloadLargerThanThreeMiBAfterThirtySeconds(t *testing.T) {
	if testing.Short() {
		t.Skip("slow timeout acceptance test")
	}
	const payloadSize = 3*1024*1024 + 4096
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/objects/large/transfer" {
			t.Fatalf("path = %s", r.URL.Path)
		}
		var body struct {
			Archive []byte `json:"archive"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode request: %v", err)
		}
		if len(body.Archive) <= 3*1024*1024 {
			t.Fatalf("archive bytes = %d, want > 3 MiB", len(body.Archive))
		}
		time.Sleep(31 * time.Second)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]interface{}{
			"code": 0, "message": "success", "data": map[string]interface{}{"id": "large", "name": "large"},
		})
	}))
	defer server.Close()

	client := NewHTTPBackendWithConfig(server.URL, "", "", &config.Config{HTTPTimeout: 40 * time.Second})
	start := time.Now()
	_, err := client.TransferObject(context.Background(), "large", manager.TransferObjectOptions{
		Data: bytes.NewReader(bytes.Repeat([]byte("x"), payloadSize)),
	})
	if err != nil {
		t.Fatalf("TransferObject after %s: %v", time.Since(start), err)
	}
	if elapsed := time.Since(start); elapsed <= 30*time.Second {
		t.Fatalf("elapsed = %s, want > 30s", elapsed)
	}
}
