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

// softDeleteTestServer builds a server backed by a real per-space factory so
// the lifecycle behaviour is exercised end to end over HTTP rather than against
// a mock. The defect this file guards lives in the HTTP boundary, so a mock
// backend that ignores ListOptions would reproduce the bug instead of catching
// it.
func softDeleteTestServer(t *testing.T) (*Server, *httptest.Server) {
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

// softDeleteObjectData builds a tar payload carrying the mandatory markdown
// file, which object creation requires.
func softDeleteObjectData(name, description string) *bytes.Reader {
	content := fmt.Sprintf("---\ndescription: %s\n---\n\n# %s\n", description, name)
	buf := &bytes.Buffer{}
	tw := tar.NewWriter(buf)
	_ = tw.WriteHeader(&tar.Header{Name: name + ".md", Mode: 0o644, Size: int64(len(content))})
	_, _ = tw.Write([]byte(content))
	_ = tw.Close()
	return bytes.NewReader(buf.Bytes())
}

// softDeleteGet performs an authenticated GET against the test server and
// decodes the standard response envelope into data.
func softDeleteGet(t *testing.T, ts *httptest.Server, path string, data interface{}) int {
	t.Helper()
	resp, err := http.DefaultClient.Do(spaceReq(http.MethodGet, ts.URL+path, testSpaceID))
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK && data != nil {
		var wrapper struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&wrapper); err != nil {
			t.Fatalf("decode %s: %v", path, err)
		}
		if err := json.Unmarshal(wrapper.Data, data); err != nil {
			t.Fatalf("decode data %s: %v", path, err)
		}
	}
	return resp.StatusCode
}

// softDeletePost performs an authenticated POST against the test server.
func softDeletePost(t *testing.T, ts *httptest.Server, path string) int {
	t.Helper()
	resp, err := http.DefaultClient.Do(spaceReq(http.MethodPost, ts.URL+path, testSpaceID))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// softDeleteDelete performs an authenticated DELETE against the test server.
func softDeleteDelete(t *testing.T, ts *httptest.Server, path string) int {
	t.Helper()
	resp, err := http.DefaultClient.Do(spaceReq(http.MethodDelete, ts.URL+path, testSpaceID))
	if err != nil {
		t.Fatalf("DELETE %s: %v", path, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// seedSoftDeletedObject creates an object through the space backend and then
// soft-deletes it, leaving a record whose Status is "deleted" and whose payload
// is still on disk. This is the exact state the reported defect made
// unreachable.
func seedSoftDeletedObject(t *testing.T, srv *Server, name string) {
	t.Helper()
	b, err := srv.resolver.Resolve(testSpaceID)
	if err != nil {
		t.Fatalf("resolve space: %v", err)
	}
	if _, err := b.CreateObject(context.Background(), name, manager.CreateObjectOptions{
		Data: softDeleteObjectData(name, name+" description"),
	}); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	if err := b.DeleteObject(context.Background(), models.ObjectID(name)); err != nil {
		t.Fatalf("soft delete %s: %v", name, err)
	}
}

// TestServer_ListIncludeDeleted proves GET /api/v1/objects honors
// include_deleted. Before the fix the handler never read the parameter, so a
// soft-deleted record was invisible over HTTP even though the adapter supported
// the flag.
func TestServer_ListIncludeDeleted(t *testing.T) {
	srv, ts := softDeleteTestServer(t)
	defer ts.Close()
	seedSoftDeletedObject(t, srv, "gone")

	var active []models.Object
	if code := softDeleteGet(t, ts, "/api/v1/objects", &active); code != http.StatusOK {
		t.Fatalf("list status = %d, want 200", code)
	}
	if len(active) != 0 {
		t.Fatalf("default list = %+v, want empty (deleted objects must stay hidden by default)", active)
	}

	var withDeleted []models.Object
	if code := softDeleteGet(t, ts, "/api/v1/objects?include_deleted=true", &withDeleted); code != http.StatusOK {
		t.Fatalf("list include_deleted status = %d, want 200", code)
	}
	if len(withDeleted) != 1 {
		t.Fatalf("include_deleted list = %+v, want 1 deleted object", withDeleted)
	}
	if withDeleted[0].ID != "gone" || withDeleted[0].Status != models.ObjectStatusDeleted {
		t.Errorf("object = %+v, want id=gone status=deleted", withDeleted[0])
	}
}

// TestServer_GetIncludeDeleted proves GET /api/v1/objects/{id} honors
// include_deleted. The CLI's "show" command already sends the flag, so a
// hardcoded false here is what made "show" report "object not found" for a
// record whose metadata file was present.
func TestServer_GetIncludeDeleted(t *testing.T) {
	srv, ts := softDeleteTestServer(t)
	defer ts.Close()
	seedSoftDeletedObject(t, srv, "gone")

	if code := softDeleteGet(t, ts, "/api/v1/objects/gone", nil); code != http.StatusNotFound {
		t.Fatalf("default get status = %d, want 404", code)
	}

	var obj models.Object
	if code := softDeleteGet(t, ts, "/api/v1/objects/gone?include_deleted=true", &obj); code != http.StatusOK {
		t.Fatalf("get include_deleted status = %d, want 200", code)
	}
	if obj.ID != "gone" || obj.Status != models.ObjectStatusDeleted {
		t.Errorf("object = %+v, want id=gone status=deleted", obj)
	}
}

// TestServer_SearchIncludeDeleted proves GET /api/v1/search honors
// include_deleted, so the documented "search --include-deleted" flag is not
// silently false on a server target.
func TestServer_SearchIncludeDeleted(t *testing.T) {
	srv, ts := softDeleteTestServer(t)
	defer ts.Close()
	seedSoftDeletedObject(t, srv, "gone")

	var active []models.Object
	if code := softDeleteGet(t, ts, "/api/v1/search?q=gone", &active); code != http.StatusOK {
		t.Fatalf("search status = %d, want 200", code)
	}
	if len(active) != 0 {
		t.Fatalf("default search = %+v, want empty", active)
	}

	var withDeleted []models.Object
	if code := softDeleteGet(t, ts, "/api/v1/search?q=gone&include_deleted=true", &withDeleted); code != http.StatusOK {
		t.Fatalf("search include_deleted status = %d, want 200", code)
	}
	if len(withDeleted) != 1 || withDeleted[0].ID != "gone" {
		t.Fatalf("include_deleted search = %+v, want the deleted object gone", withDeleted)
	}
}

// TestServer_ListDeletedObjects proves GET /api/v1/deleted enumerates deleted
// records. This endpoint backs "gc --status deleted", which previously printed
// "no deleted objects to gc" because the HTTP client returned an empty slice
// without making a request.
func TestServer_ListDeletedObjects(t *testing.T) {
	srv, ts := softDeleteTestServer(t)
	defer ts.Close()
	seedSoftDeletedObject(t, srv, "gone")
	seedSoftDeletedObject(t, srv, "alsogone")

	// An active object must not appear in the deleted enumeration.
	b, err := srv.resolver.Resolve(testSpaceID)
	if err != nil {
		t.Fatalf("resolve space: %v", err)
	}
	if _, err := b.CreateObject(context.Background(), "live", manager.CreateObjectOptions{
		Data: softDeleteObjectData("live", "live description"),
	}); err != nil {
		t.Fatalf("create live: %v", err)
	}

	var deleted []models.Object
	if code := softDeleteGet(t, ts, "/api/v1/deleted", &deleted); code != http.StatusOK {
		t.Fatalf("deleted status = %d, want 200", code)
	}
	if len(deleted) != 2 {
		t.Fatalf("deleted = %+v, want 2 entries", deleted)
	}
	for _, obj := range deleted {
		if obj.Status != models.ObjectStatusDeleted {
			t.Errorf("object %s status = %s, want deleted", obj.ID, obj.Status)
		}
		if obj.ID == "live" {
			t.Errorf("active object live must not appear in the deleted enumeration")
		}
	}
}

// TestServer_DeletedEndpointRejectsNonGet proves the enumeration endpoint is
// read-only, so a caller cannot mistake it for a mutation route.
func TestServer_DeletedEndpointRejectsNonGet(t *testing.T) {
	_, ts := softDeleteTestServer(t)
	defer ts.Close()

	if code := softDeletePost(t, ts, "/api/v1/deleted"); code != http.StatusMethodNotAllowed {
		t.Fatalf("POST /api/v1/deleted status = %d, want 405", code)
	}
}

// TestServer_SoftDeleteLifecycleOverHTTP proves the full documented two-stage
// delete works on a server target: delete makes the record visible with
// include_deleted, recover restores it to active, and a second delete finalizes
// it to ceased. Before the fix the record was unreachable after the first
// delete, so recover could never run.
func TestServer_SoftDeleteLifecycleOverHTTP(t *testing.T) {
	srv, ts := softDeleteTestServer(t)
	defer ts.Close()
	seedSoftDeletedObject(t, srv, "cycle")

	// Stage 1: the record is visible and still carries its payload.
	var deleted models.Object
	if code := softDeleteGet(t, ts, "/api/v1/objects/cycle?include_deleted=true", &deleted); code != http.StatusOK {
		t.Fatalf("get deleted status = %d, want 200", code)
	}
	if deleted.Status != models.ObjectStatusDeleted {
		t.Fatalf("status = %s, want deleted", deleted.Status)
	}

	// Stage 2: recover restores it to active without a payload argument,
	// because soft delete never removed the payload.
	if code := softDeletePost(t, ts, "/api/v1/objects/cycle/restore"); code != http.StatusOK {
		t.Fatalf("restore status = %d, want 200", code)
	}
	var restored models.Object
	if code := softDeleteGet(t, ts, "/api/v1/objects/cycle", &restored); code != http.StatusOK {
		t.Fatalf("get restored status = %d, want 200", code)
	}
	if restored.Status != models.ObjectStatusActive {
		t.Fatalf("status = %s, want active after recover", restored.Status)
	}

	// Stage 3: delete again finalizes the record to ceased.
	if code := softDeleteDelete(t, ts, "/api/v1/objects/cycle"); code != http.StatusOK {
		t.Fatalf("first delete status = %d, want 200", code)
	}
	if code := softDeleteDelete(t, ts, "/api/v1/objects/cycle"); code != http.StatusOK {
		t.Fatalf("second delete status = %d, want 200", code)
	}
	var ceased models.Object
	if code := softDeleteGet(t, ts, "/api/v1/objects/cycle?include_deleted=true", &ceased); code != http.StatusOK {
		t.Fatalf("get ceased status = %d, want 200", code)
	}
	if ceased.Status != models.ObjectStatusCeased {
		t.Fatalf("status = %s, want ceased after the second delete", ceased.Status)
	}
}

// TestServer_GCStatusDeletedCollectsOverHTTP proves the gc path the CLI uses
// works against a server target: enumerate deleted records through the deleted
// endpoint, then finalize each one through the per-object delete endpoint. This
// is the exact sequence "gc --status deleted" performs, and it is what makes the
// leaked payloads collectable without touching the store by hand.
func TestServer_GCStatusDeletedCollectsOverHTTP(t *testing.T) {
	srv, ts := softDeleteTestServer(t)
	defer ts.Close()
	seedSoftDeletedObject(t, srv, "leak1")
	seedSoftDeletedObject(t, srv, "leak2")

	var candidates []models.Object
	if code := softDeleteGet(t, ts, "/api/v1/deleted", &candidates); code != http.StatusOK {
		t.Fatalf("deleted status = %d, want 200", code)
	}
	if len(candidates) != 2 {
		t.Fatalf("candidates = %+v, want 2", candidates)
	}

	for _, obj := range candidates {
		if code := softDeleteDelete(t, ts, "/api/v1/objects/"+string(obj.ID)); code != http.StatusOK {
			t.Fatalf("finalize %s status = %d, want 200", obj.ID, code)
		}
	}

	var remaining []models.Object
	if code := softDeleteGet(t, ts, "/api/v1/deleted", &remaining); code != http.StatusOK {
		t.Fatalf("deleted after gc status = %d, want 200", code)
	}
	if len(remaining) != 0 {
		t.Fatalf("deleted after gc = %+v, want empty", remaining)
	}

	// Finalization moves the record to ceased, which is the documented
	// intermediate state before the retention window elapses.
	var ceased []models.Object
	if code := softDeleteGet(t, ts, "/api/v1/objects?include_deleted=true", &ceased); code != http.StatusOK {
		t.Fatalf("list include_deleted status = %d, want 200", code)
	}
	if len(ceased) != 2 {
		t.Fatalf("ceased records = %+v, want 2", ceased)
	}
	for _, obj := range ceased {
		if obj.Status != models.ObjectStatusCeased {
			t.Errorf("object %s status = %s, want ceased", obj.ID, obj.Status)
		}
	}
}

// recordingBackend captures the ListOptions and includeDeleted argument each
// handler passes down, so a test can assert the query parameter was actually
// parsed rather than merely tolerated. A real-manager test proves the end
// behaviour; this one proves the wiring, and it fails if a handler hardcodes
// the value again.
type recordingBackend struct {
	mockBackend
	listOpts      models.ListOptions
	searchOpts    models.ListOptions
	getIncludeDel bool
	getCalled     bool
	listCalled    bool
	searchCalled  bool
}

func (r *recordingBackend) ListObjects(ctx context.Context, opts models.ListOptions) ([]*models.Object, error) {
	r.listCalled = true
	r.listOpts = opts
	return []*models.Object{}, nil
}

func (r *recordingBackend) SearchObjects(ctx context.Context, terms []string, opts models.ListOptions) ([]*models.Object, error) {
	r.searchCalled = true
	r.searchOpts = opts
	return []*models.Object{}, nil
}

func (r *recordingBackend) GetObject(ctx context.Context, id models.ObjectID, includeDeleted bool) (*models.Object, error) {
	r.getCalled = true
	r.getIncludeDel = includeDeleted
	return &models.Object{ID: id, Name: string(id)}, nil
}

// TestServer_IncludeDeletedReachesBackend proves each read handler forwards the
// parsed include_deleted value instead of hardcoding it. Before the fix
// handleListObjects never read the parameter and handleGetObject passed a
// literal false, so every assertion below would fail.
func TestServer_IncludeDeletedReachesBackend(t *testing.T) {
	cases := []struct {
		name  string
		path  string
		check func(*testing.T, *recordingBackend)
	}{
		{
			name: "list default is active only",
			path: "/api/v1/objects",
			check: func(t *testing.T, b *recordingBackend) {
				if !b.listCalled {
					t.Fatal("ListObjects was not called")
				}
				if b.listOpts.IncludeDeleted {
					t.Error("IncludeDeleted = true, want false by default")
				}
			},
		},
		{
			name: "list include_deleted is forwarded",
			path: "/api/v1/objects?include_deleted=true",
			check: func(t *testing.T, b *recordingBackend) {
				if !b.listOpts.IncludeDeleted {
					t.Error("IncludeDeleted = false, want true")
				}
			},
		},
		{
			name: "list accepts the yes spelling",
			path: "/api/v1/objects?include_deleted=yes",
			check: func(t *testing.T, b *recordingBackend) {
				if !b.listOpts.IncludeDeleted {
					t.Error("IncludeDeleted = false, want true for include_deleted=yes")
				}
			},
		},
		{
			name: "list rejects a misspelled value by falling back to the default",
			path: "/api/v1/objects?include_deleted=ture",
			check: func(t *testing.T, b *recordingBackend) {
				if b.listOpts.IncludeDeleted {
					t.Error("IncludeDeleted = true, want false for a misspelled value")
				}
			},
		},
		{
			name: "search include_deleted is forwarded",
			path: "/api/v1/search?q=x&include_deleted=true",
			check: func(t *testing.T, b *recordingBackend) {
				if !b.searchCalled {
					t.Fatal("SearchObjects was not called")
				}
				if !b.searchOpts.IncludeDeleted {
					t.Error("IncludeDeleted = false, want true")
				}
			},
		},
		{
			name: "get include_deleted is forwarded",
			path: "/api/v1/objects/demo?include_deleted=true",
			check: func(t *testing.T, b *recordingBackend) {
				if !b.getCalled {
					t.Fatal("GetObject was not called")
				}
				if !b.getIncludeDel {
					t.Error("includeDeleted = false, want true")
				}
			},
		},
		{
			name: "get default stays active only",
			path: "/api/v1/objects/demo",
			check: func(t *testing.T, b *recordingBackend) {
				if b.getIncludeDel {
					t.Error("includeDeleted = true, want false by default")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &recordingBackend{}
			srv := New(rec, &Config{Addr: "127.0.0.1:0", Token: testToken, MaxBodyBytes: 1024 * 1024})
			handler := srv.Handler()

			req := authedReq(http.MethodGet, tc.path, nil)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)

			if w.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
			}
			tc.check(t, rec)
		})
	}
}
