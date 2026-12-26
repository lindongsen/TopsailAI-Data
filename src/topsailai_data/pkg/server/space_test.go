package server

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// spaceTestServer builds a server backed by a real per-space factory rooted at
// a temporary directory, together with its handler.
func spaceTestServer(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	cfg := &config.Config{
		Root:                t.TempDir(),
		MetadataAdapter:     "local",
		ActualDataAdapter:   "local",
		CeasedRetentionDays: 30,
		LogLevel:            "INFO",
		TrackStat:           true,
		StatFlush:           config.DefaultStatFlush,
		AdapterConfig:       map[string]string{},
	}
	factory := backend.NewSpaceFactory(cfg)
	srvCfg := &Config{Addr: "127.0.0.1:0", Token: testToken, MaxBodyBytes: 1024 * 1024}
	srv := NewWithResolver(factory, srvCfg)
	t.Cleanup(func() { _ = factory.Close() })
	return srv, httptest.NewServer(srv.Handler())
}

func spaceReq(method, url, spaceID string) *http.Request {
	req, _ := http.NewRequest(method, url, nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	if spaceID != "" {
		req.Header.Set("X-External-User-Id", spaceID)
	}
	return req
}

func TestServer_SpaceMiddleware_RequiresValidHeader(t *testing.T) {
	srv, ts := spaceTestServer(t)
	defer ts.Close()
	_ = srv

	cases := []struct {
		name    string
		spaceID string
		want    int
	}{
		{name: "missing header rejected", spaceID: "", want: http.StatusBadRequest},
		{name: "path separator rejected", spaceID: "a/b", want: http.StatusBadRequest},
		{name: "traversal rejected", spaceID: "../etc", want: http.StatusBadRequest},
		{name: "uppercase rejected", spaceID: "Alice", want: http.StatusBadRequest},
		{name: "valid header accepted", spaceID: "alice", want: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := http.DefaultClient.Do(spaceReq(http.MethodGet, ts.URL+"/api/v1/objects", tc.spaceID))
			if err != nil {
				t.Fatalf("request: %v", err)
			}
			defer resp.Body.Close()
			if resp.StatusCode != tc.want {
				t.Errorf("status = %d, want %d", resp.StatusCode, tc.want)
			}
		})
	}
}

func spaceObjectData(name, description string) *bytes.Reader {
	content := fmt.Sprintf("---\ndescription: %s\n---\n\n# %s\n", description, name)
	buf := &bytes.Buffer{}
	tw := tar.NewWriter(buf)
	_ = tw.WriteHeader(&tar.Header{Name: name + ".md", Mode: 0o644, Size: int64(len(content))})
	_, _ = tw.Write([]byte(content))
	_ = tw.Close()
	return bytes.NewReader(buf.Bytes())
}

func TestServer_SpaceIsolationOverHTTP(t *testing.T) {
	srv, ts := spaceTestServer(t)
	defer ts.Close()

	// Seed an object directly into space "alice" through the factory's backend.
	aliceBackend, err := srv.resolver.Resolve("alice")
	if err != nil {
		t.Fatalf("resolve alice: %v", err)
	}
	if _, err := aliceBackend.CreateObject(context.Background(), "secret", manager.CreateObjectOptions{
		Data: spaceObjectData("secret", "alice secret"),
	}); err != nil {
		t.Fatalf("create in alice: %v", err)
	}

	listSpace := func(spaceID string) []models.Object {
		t.Helper()
		resp, err := http.DefaultClient.Do(spaceReq(http.MethodGet, ts.URL+"/api/v1/objects", spaceID))
		if err != nil {
			t.Fatalf("list %s: %v", spaceID, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("list %s: status %d", spaceID, resp.StatusCode)
		}
		var wrapper struct {
			Data []models.Object `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&wrapper); err != nil {
			t.Fatalf("decode %s: %v", spaceID, err)
		}
		return wrapper.Data
	}

	alice := listSpace("alice")
	if len(alice) != 1 || alice[0].Name != "secret" {
		t.Errorf("alice sees %+v, want one object named secret", alice)
	}
	bob := listSpace("bob")
	if len(bob) != 0 {
		t.Errorf("bob sees %+v, want empty (spaces must be isolated over HTTP)", bob)
	}
}

// TestServer_QuietReadSkipsReadStatistic verifies the quiet=1 form of the two
// payload read endpoints leaves the object's read counter untouched, which is
// what the CLI's read-only cat-content inspection relies on.
func TestServer_QuietReadSkipsReadStatistic(t *testing.T) {
	srv, ts := spaceTestServer(t)
	defer ts.Close()

	aliceBackend, err := srv.resolver.Resolve("alice")
	if err != nil {
		t.Fatalf("resolve alice: %v", err)
	}
	if _, err := aliceBackend.CreateObject(context.Background(), "demo", manager.CreateObjectOptions{
		Data: spaceObjectData("demo", "secret"),
	}); err != nil {
		t.Fatalf("create demo: %v", err)
	}
	before, err := aliceBackend.GetObjectStat(context.Background(), "demo")
	if err != nil {
		t.Fatalf("stat before: %v", err)
	}

	get := func(url string) {
		t.Helper()
		resp, err := http.DefaultClient.Do(spaceReq(http.MethodGet, url, "alice"))
		if err != nil {
			t.Fatalf("get %s: %v", url, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get %s: status %d", url, resp.StatusCode)
		}
	}
	get(ts.URL + "/api/v1/objects/demo/files?quiet=1")
	get(ts.URL + "/api/v1/objects/demo/data/demo.md?quiet=1")

	after, err := aliceBackend.GetObjectStat(context.Background(), "demo")
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if after.ReadCount != before.ReadCount {
		t.Fatalf("quiet reads changed read_count: %d -> %d", before.ReadCount, after.ReadCount)
	}

	// The non-quiet form must keep the historical counting behaviour.
	get(ts.URL + "/api/v1/objects/demo/data/demo.md")
	counted, err := aliceBackend.GetObjectStat(context.Background(), "demo")
	if err != nil {
		t.Fatalf("stat counted: %v", err)
	}
	if counted.ReadCount <= before.ReadCount {
		t.Fatalf("default read did not record a read: %d -> %d", before.ReadCount, counted.ReadCount)
	}
}

// TestServer_ArchiveReadTrackingSuppression verifies the archive endpoint
// honours track_read=false, which the CLI's sync content comparison relies on
// so comparing two copies does not record a read statistic.
func TestServer_ArchiveReadTrackingSuppression(t *testing.T) {
	srv, ts := spaceTestServer(t)
	defer ts.Close()

	aliceBackend, err := srv.resolver.Resolve("alice")
	if err != nil {
		t.Fatalf("resolve alice: %v", err)
	}
	if _, err := aliceBackend.CreateObject(context.Background(), "demo", manager.CreateObjectOptions{
		Data: spaceObjectData("demo", "secret"),
	}); err != nil {
		t.Fatalf("create demo: %v", err)
	}
	before, err := aliceBackend.GetObjectStat(context.Background(), "demo")
	if err != nil {
		t.Fatalf("stat before: %v", err)
	}

	get := func(url string) {
		t.Helper()
		resp, err := http.DefaultClient.Do(spaceReq(http.MethodGet, url, "alice"))
		if err != nil {
			t.Fatalf("get %s: %v", url, err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("get %s: status %d", url, resp.StatusCode)
		}
	}
	get(ts.URL + "/api/v1/objects/demo/archive?track_read=false")

	after, err := aliceBackend.GetObjectStat(context.Background(), "demo")
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if after.ReadCount != before.ReadCount {
		t.Fatalf("suppressed archive read changed read_count: %d -> %d", before.ReadCount, after.ReadCount)
	}

	// The default form must keep the historical counting behaviour.
	get(ts.URL + "/api/v1/objects/demo/archive")
	counted, err := aliceBackend.GetObjectStat(context.Background(), "demo")
	if err != nil {
		t.Fatalf("stat counted: %v", err)
	}
	if counted.ReadCount <= before.ReadCount {
		t.Fatalf("default archive read did not record a read: %d -> %d", before.ReadCount, counted.ReadCount)
	}
}
