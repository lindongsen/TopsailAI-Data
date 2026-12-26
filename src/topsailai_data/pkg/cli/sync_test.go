package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/topsailai/topsailai_data/pkg/adapters/local"
	"github.com/topsailai/topsailai_data/pkg/backend"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
	"github.com/topsailai/topsailai_data/pkg/server"
)

// testServerToken is the admission token the test server expects.
const testServerToken = "test-token"

// testSpaceID is the space selector the test client sends.
const testSpaceID = "tester"

// fileKey builds the map key used to store one file of one object.
func fileKey(id models.ObjectID, filename string) string {
	return string(id) + "/" + filename
}

// readTarFiles extracts every regular file from a tar archive held in memory.
func readTarFiles(data []byte) (map[string][]byte, error) {
	files := make(map[string][]byte)
	reader := tar.NewReader(bytes.NewReader(data))
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if header.Typeflag != tar.TypeReg {
			continue
		}
		content, err := io.ReadAll(reader)
		if err != nil {
			return nil, err
		}
		files[header.Name] = content
	}
}

// fakeBackend is an in-memory backend used as the local side of a transfer
// test. It records every mutating call so a test can assert what the command
// did, it lets a test inject a failure for one operation, and it lets a test
// pin an exact UpdatedAt value so the timestamp comparison branches can be
// reached deterministically.
//
// The embedded Backend interface is nil: a method that a transfer never calls
// is intentionally unimplemented, and calling one panics instead of silently
// returning a zero value.
type fakeBackend struct {
	backend.Backend

	mu      sync.Mutex
	objects map[models.ObjectID]*models.Object
	files   map[string][]byte

	getErr        error
	readErr       error
	streamErr     error
	createErr     error
	writeErr      error
	updateErr     error
	addTagErr     error
	removeTagErr  error
	archiveErr    error
	updateDataErr error
	transferErr   error

	created     []string
	written     []string
	updated     []string
	added       []string
	removed     []string
	transferred []string
}

// newFakeBackend returns an empty in-memory backend.
func newFakeBackend() *fakeBackend {
	return &fakeBackend{
		objects: make(map[models.ObjectID]*models.Object),
		files:   make(map[string][]byte),
	}
}

// seed stores one active object with its markdown content and tags, using the
// given timestamp for both CreatedAt and UpdatedAt.
func (f *fakeBackend) seed(id, markdown string, tags []string, updatedAt time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()

	obj := &models.Object{
		ID:          models.ObjectID(id),
		Name:        id,
		Description: "local " + id,
		Tags:        append([]string(nil), tags...),
		Status:      models.ObjectStatusActive,
		CreatedAt:   updatedAt,
		UpdatedAt:   updatedAt,
	}
	f.objects[obj.ID] = obj
	f.files[fileKey(obj.ID, id+".md")] = []byte(markdown)
}

// seedFile stores one extra payload file for an object that already exists.
func (f *fakeBackend) seedFile(id, filename, content string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[fileKey(models.ObjectID(id), filename)] = []byte(content)
}

// object returns a copy of one stored object, or nil when it is absent.
func (f *fakeBackend) object(id string) *models.Object {
	f.mu.Lock()
	defer f.mu.Unlock()
	obj, ok := f.objects[models.ObjectID(id)]
	if !ok {
		return nil
	}
	clone := *obj
	clone.Tags = append([]string(nil), obj.Tags...)
	return &clone
}

// file returns the stored content of one file, or an empty string.
func (f *fakeBackend) file(id, filename string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.files[fileKey(models.ObjectID(id), filename)])
}

// GetObject returns the stored object or an object-not-found error.
func (f *fakeBackend) GetObject(_ context.Context, id models.ObjectID, _ bool) (*models.Object, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.getErr != nil {
		return nil, f.getErr
	}
	obj, ok := f.objects[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", apperrors.ErrObjectNotFound, id)
	}
	clone := *obj
	clone.Tags = append([]string(nil), obj.Tags...)
	return &clone, nil
}

// failingReader returns an error on every Read call.
type failingReader struct {
	err error
}

// Read always fails with the configured error.
func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// Close satisfies io.ReadCloser.
func (r failingReader) Close() error { return nil }

// ReadActualFile returns one stored file as a stream. When streamErr is set the
// returned stream fails on read, which exercises the caller's io.ReadAll error
// branch instead of the lookup error branch.
func (f *fakeBackend) ReadActualFile(_ context.Context, id models.ObjectID, filename string) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return nil, f.readErr
	}
	data, ok := f.files[fileKey(id, filename)]
	if !ok {
		return nil, fmt.Errorf("%w: file %q", apperrors.ErrObjectNotFound, filename)
	}
	if f.streamErr != nil {
		return failingReader{err: f.streamErr}, nil
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

// CreateObject stores a new object from a tar archive. It mirrors the local
// adapter: the path is built from the creation time, the classify directories,
// and the name, and an explicit UpdatedAt is honoured so a transfer can pin the
// source timestamp.
func (f *fakeBackend) CreateObject(_ context.Context, name string, opts manager.CreateObjectOptions) (*models.Object, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.createErr != nil {
		return nil, f.createErr
	}
	if opts.Data == nil {
		return nil, apperrors.ErrMissingMarkdown
	}
	data, err := io.ReadAll(opts.Data)
	if err != nil {
		return nil, err
	}
	files, err := readTarFiles(data)
	if err != nil {
		return nil, err
	}

	id := models.ObjectID(name)
	now := time.Now()
	updatedAt := now
	if opts.UpdatedAt != nil {
		updatedAt = *opts.UpdatedAt
	}
	path, err := local.BuildObjectPath(now, opts.Classify, name)
	if err != nil {
		return nil, err
	}
	obj := &models.Object{
		ID:          id,
		Name:        name,
		Path:        path,
		DataRef:     path,
		Description: opts.Description,
		Tags:        append([]string(nil), opts.Tags...),
		Status:      models.ObjectStatusActive,
		CreatedAt:   now,
		UpdatedAt:   updatedAt,
	}
	f.objects[id] = obj
	for filename, content := range files {
		f.files[fileKey(id, filename)] = content
	}
	f.created = append(f.created, name)

	clone := *obj
	clone.Tags = append([]string(nil), obj.Tags...)
	return &clone, nil
}

// ReadActualArchive returns the object's whole payload as a tar stream.
func (f *fakeBackend) ReadActualArchive(_ context.Context, id models.ObjectID) (io.ReadCloser, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.archiveErr != nil {
		return nil, f.archiveErr
	}
	if _, ok := f.objects[id]; !ok {
		return nil, fmt.Errorf("%w: %s", apperrors.ErrObjectNotFound, id)
	}
	if f.streamErr != nil {
		return failingReader{err: f.streamErr}, nil
	}
	return io.NopCloser(bytes.NewReader(f.archiveBytes(id))), nil
}

// archiveBytes packs every stored file of one object into a tar archive. The
// caller must hold the lock.
func (f *fakeBackend) archiveBytes(id models.ObjectID) []byte {
	var buf bytes.Buffer
	writer := tar.NewWriter(&buf)
	prefix := string(id) + "/"
	for key, content := range f.files {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		header := &tar.Header{
			Name:     strings.TrimPrefix(key, prefix),
			Mode:     0o644,
			Size:     int64(len(content)),
			Typeflag: tar.TypeReg,
		}
		if err := writer.WriteHeader(header); err != nil {
			continue
		}
		if _, err := writer.Write(content); err != nil {
			continue
		}
	}
	_ = writer.Close()
	return buf.Bytes()
}

// UpdateActualData replaces the object's whole payload from a tar archive.
func (f *fakeBackend) UpdateActualData(_ context.Context, id models.ObjectID, r io.Reader) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updateDataErr != nil {
		return f.updateDataErr
	}
	if _, ok := f.objects[id]; !ok {
		return fmt.Errorf("%w: %s", apperrors.ErrObjectNotFound, id)
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	files, err := readTarFiles(data)
	if err != nil {
		return err
	}
	for key := range f.files {
		if strings.HasPrefix(key, string(id)+"/") {
			delete(f.files, key)
		}
	}
	for filename, content := range files {
		f.files[fileKey(id, filename)] = content
	}
	f.written = append(f.written, string(id)+":archive")
	return nil
}

// WriteActualFile replaces one stored file.
func (f *fakeBackend) WriteActualFile(_ context.Context, id models.ObjectID, filename string, r io.Reader) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return f.writeErr
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	f.files[fileKey(id, filename)] = data
	f.written = append(f.written, fileKey(id, filename))
	return nil
}

// UpdateObject replaces the description and publishes UpdatedAt. An explicit
// UpdatedAt is honoured so a transfer can pin the source timestamp; otherwise
// the timestamp advances to now.
func (f *fakeBackend) UpdateObject(_ context.Context, id models.ObjectID, opts manager.UpdateObjectOptions) (*models.Object, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.updateErr != nil {
		return nil, f.updateErr
	}
	obj, ok := f.objects[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", apperrors.ErrObjectNotFound, id)
	}
	if opts.Description != nil {
		obj.Description = *opts.Description
	}
	if opts.UpdatedAt != nil {
		obj.UpdatedAt = *opts.UpdatedAt
	} else {
		obj.UpdatedAt = time.Now()
	}
	f.updated = append(f.updated, string(id))

	clone := *obj
	clone.Tags = append([]string(nil), obj.Tags...)
	return &clone, nil
}

// TransferObject publishes one complete object version: the payload archive,
// the description, and the whole tag set, under one version precondition. A
// stale expected version is refused with ErrVersionConflict, mirroring the
// server, so the retry path can be exercised.
func (f *fakeBackend) TransferObject(_ context.Context, id models.ObjectID, opts manager.TransferObjectOptions) (*models.Object, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.transferErr != nil {
		return nil, f.transferErr
	}
	obj, ok := f.objects[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", apperrors.ErrObjectNotFound, id)
	}
	if opts.ExpectedUpdatedAt != nil && !obj.UpdatedAt.Equal(*opts.ExpectedUpdatedAt) {
		return nil, fmt.Errorf("%w: %s", apperrors.ErrVersionConflict, id)
	}
	if opts.Data == nil {
		return nil, apperrors.ErrMissingMarkdown
	}
	data, err := io.ReadAll(opts.Data)
	if err != nil {
		return nil, err
	}
	files, err := readTarFiles(data)
	if err != nil {
		return nil, err
	}
	for key := range f.files {
		if strings.HasPrefix(key, string(id)+"/") {
			delete(f.files, key)
		}
	}
	for filename, content := range files {
		f.files[fileKey(id, filename)] = content
	}
	obj.Description = opts.Description
	obj.Tags = append([]string(nil), opts.Tags...)
	if opts.UpdatedAt != nil {
		obj.UpdatedAt = *opts.UpdatedAt
	} else {
		obj.UpdatedAt = time.Now()
	}
	f.transferred = append(f.transferred, string(id))

	clone := *obj
	clone.Tags = append([]string(nil), obj.Tags...)
	return &clone, nil
}

// AddTag appends one tag when it is not already present.
func (f *fakeBackend) AddTag(_ context.Context, id models.ObjectID, tag string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.addTagErr != nil {
		return f.addTagErr
	}
	obj, ok := f.objects[id]
	if !ok {
		return fmt.Errorf("%w: %s", apperrors.ErrObjectNotFound, id)
	}
	for _, existing := range obj.Tags {
		if existing == tag {
			return nil
		}
	}
	obj.Tags = append(obj.Tags, tag)
	f.added = append(f.added, string(id)+":"+tag)
	return nil
}

// RemoveTag drops one tag.
func (f *fakeBackend) RemoveTag(_ context.Context, id models.ObjectID, tag string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.removeTagErr != nil {
		return f.removeTagErr
	}
	obj, ok := f.objects[id]
	if !ok {
		return fmt.Errorf("%w: %s", apperrors.ErrObjectNotFound, id)
	}
	kept := obj.Tags[:0]
	for _, existing := range obj.Tags {
		if existing != tag {
			kept = append(kept, existing)
		}
	}
	obj.Tags = kept
	f.removed = append(f.removed, string(id)+":"+tag)
	return nil
}

// newRemoteServer starts a real HTTP server in front of a fresh store and
// returns the manager behind it together with its base URL.
func newRemoteServer(t *testing.T) (*manager.Manager, string) {
	t.Helper()

	mgr, _, _ := setupManager(t)
	srv := httptest.NewServer(server.New(mgr, &server.Config{
		Token:        testServerToken,
		MaxBodyBytes: 32 * 1024 * 1024,
	}).Handler())
	t.Cleanup(srv.Close)

	return mgr, srv.URL
}

// pointClientAtServer configures the process environment so getRemoteBackend
// reaches the given server.
func pointClientAtServer(t *testing.T, url string) {
	t.Helper()
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", url)
	t.Setenv("TOPSAILAI_DATA_SERVER_TOKEN", testServerToken)
	t.Setenv("TOPSAILAI_DATA_SERVER_USER_ID", testSpaceID)
}

// clearServerEnv removes every remote setting so getRemoteBackend returns nil.
func clearServerEnv(t *testing.T) {
	t.Helper()
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "")
	t.Setenv("TOPSAILAI_DATA_SERVER_TOKEN", "")
	t.Setenv("TOPSAILAI_DATA_SERVER_USER_ID", "")
}

// seedRemoteObject creates one active object in the remote store.
func seedRemoteObject(t *testing.T, mgr *manager.Manager, ctx context.Context, id, markdown string, tags []string) *models.Object {
	t.Helper()

	obj, err := mgr.CreateObject(ctx, id, manager.CreateObjectOptions{
		Description: "remote " + id,
		Tags:        tags,
		Data:        tarBytes(id+".md", []byte(markdown)),
	})
	if err != nil {
		t.Fatalf("create remote object %s: %v", id, err)
	}
	return obj
}

// alignRemoteDescription sets one remote object's description and pins its
// UpdatedAt back to the given value, so a test can build two copies whose
// metadata matches while the timestamp stays exactly equal.
func alignRemoteDescription(t *testing.T, mgr *manager.Manager, ctx context.Context, id, description string, updatedAt time.Time) {
	t.Helper()

	if _, err := mgr.UpdateObject(ctx, models.ObjectID(id), manager.UpdateObjectOptions{
		Description: &description,
		UpdatedAt:   &updatedAt,
	}); err != nil {
		t.Fatalf("align remote description %s: %v", id, err)
	}
}

// remoteMarkdown reads one file from the remote store through the manager.
func remoteMarkdown(t *testing.T, mgr *manager.Manager, ctx context.Context, id, filename string) string {
	t.Helper()

	rc, err := mgr.ReadActualFile(ctx, models.ObjectID(id), filename)
	if err != nil {
		t.Fatalf("read remote %s/%s: %v", id, filename, err)
	}
	defer rc.Close()

	var buf bytes.Buffer
	if _, err := buf.ReadFrom(rc); err != nil {
		t.Fatalf("read remote body: %v", err)
	}
	return buf.String()
}

// remoteObject returns the remote object, or nil when it does not exist.
func remoteObject(t *testing.T, mgr *manager.Manager, ctx context.Context, id string) *models.Object {
	t.Helper()

	obj, err := mgr.GetObject(ctx, models.ObjectID(id), true)
	if err != nil {
		if errors.Is(err, apperrors.ErrObjectNotFound) {
			return nil
		}
		t.Fatalf("get remote object %s: %v", id, err)
	}
	return obj
}

// requireErrorContains fails unless err is non-nil and its message contains
// every given fragment.
func requireErrorContains(t *testing.T, err error, fragments ...string) {
	t.Helper()

	if err == nil {
		t.Fatalf("expected an error, got nil")
	}
	for _, fragment := range fragments {
		if !strings.Contains(err.Error(), fragment) {
			t.Fatalf("error %q does not contain %q", err.Error(), fragment)
		}
	}
}

// requireOutputContains fails unless output contains every given fragment.
func requireOutputContains(t *testing.T, output string, fragments ...string) {
	t.Helper()

	for _, fragment := range fragments {
		if !strings.Contains(output, fragment) {
			t.Fatalf("output %q does not contain %q", output, fragment)
		}
	}
}

// requireTags fails unless the tag set equals the expected set, ignoring order.
func requireTags(t *testing.T, got, want []string) {
	t.Helper()

	gotSet := make(map[string]bool, len(got))
	for _, tag := range got {
		gotSet[tag] = true
	}
	wantSet := make(map[string]bool, len(want))
	for _, tag := range want {
		wantSet[tag] = true
	}
	if len(gotSet) != len(wantSet) {
		t.Fatalf("tags = %v, want %v", got, want)
	}
	for tag := range wantSet {
		if !gotSet[tag] {
			t.Fatalf("tags = %v, missing %q", got, tag)
		}
	}
}

// ---------------------------------------------------------------------------
// Argument validation
// ---------------------------------------------------------------------------

// TestTransferCommandsRejectWrongArgumentCount proves every transfer command
// requires exactly one object id.
func TestTransferCommandsRejectWrongArgumentCount(t *testing.T) {
	clearServerEnv(t)
	fake := newFakeBackend()

	cases := []struct {
		name string
		run  func(context.Context, backend.Backend, []string) error
		args []string
		want string
	}{
		{"push none", runPush, nil, "expected at least 1 argument(s), got 0"},
		{"push two", runPush, []string{"a", "b"}, "expected at most 1 argument(s), got 2"},
		{"pull none", runPull, nil, "expected at least 1 argument(s), got 0"},
		{"pull two", runPull, []string{"a", "b"}, "expected at most 1 argument(s), got 2"},
		{"sync none", runSync, nil, "expected at least 1 argument(s), got 0"},
		{"sync two", runSync, []string{"a", "b"}, "expected at most 1 argument(s), got 2"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.run(context.Background(), fake, tc.args)
			requireErrorContains(t, err, tc.want)
		})
	}
}

// TestTransferCommandsRejectUnknownFlag proves an unknown flag is reported
// instead of being treated as an object id.
func TestTransferCommandsRejectUnknownFlag(t *testing.T) {
	clearServerEnv(t)
	fake := newFakeBackend()

	for name, run := range map[string]func(context.Context, backend.Backend, []string) error{
		"push": runPush,
		"pull": runPull,
		"sync": runSync,
	} {
		t.Run(name, func(t *testing.T) {
			err := run(context.Background(), fake, []string{"--nosuchflag", "obj"})
			requireErrorContains(t, err, "unknown flag")
		})
	}
}

// ---------------------------------------------------------------------------
// Remote configuration
// ---------------------------------------------------------------------------

// TestGetRemoteBackendUnconfigured proves an empty URL yields no backend.
func TestGetRemoteBackendUnconfigured(t *testing.T) {
	clearServerEnv(t)

	if got := getRemoteBackend(); got != nil {
		t.Fatalf("getRemoteBackend() = %v, want nil", got)
	}
}

// TestGetRemoteBackendConfigured proves a configured URL yields a backend.
func TestGetRemoteBackendConfigured(t *testing.T) {
	pointClientAtServer(t, "http://127.0.0.1:1")

	if got := getRemoteBackend(); got == nil {
		t.Fatal("getRemoteBackend() = nil, want a backend")
	}
}

// TestTransferCommandsReportMissingRemoteConfiguration proves each command
// refuses to run without a remote server.
func TestTransferCommandsReportMissingRemoteConfiguration(t *testing.T) {
	clearServerEnv(t)

	t.Run("push with an existing local object", func(t *testing.T) {
		fake := newFakeBackend()
		fake.seed("obj", "# obj\n", nil, time.Now())

		err := runPush(context.Background(), fake, []string{"obj"})
		requireErrorContains(t, err, "remote server not configured", "TOPSAILAI_DATA_SERVER_URL")
	})

	t.Run("pull", func(t *testing.T) {
		fake := newFakeBackend()

		err := runPull(context.Background(), fake, []string{"obj"})
		requireErrorContains(t, err, "remote server not configured")
	})

	t.Run("sync", func(t *testing.T) {
		fake := newFakeBackend()

		err := runSync(context.Background(), fake, []string{"obj"})
		requireErrorContains(t, err, "remote server not configured")
	})
}

// TestPushReadsTheLocalObjectBeforeCheckingRemoteConfiguration documents the
// current error order: push resolves the local object first, so a missing
// local object reports that failure instead of the missing configuration.
func TestPushReadsTheLocalObjectBeforeCheckingRemoteConfiguration(t *testing.T) {
	clearServerEnv(t)
	fake := newFakeBackend()

	err := runPush(context.Background(), fake, []string{"nosuchobj"})
	requireErrorContains(t, err, "push: get local object", "object not found")

	if strings.Contains(err.Error(), "remote server not configured") {
		t.Fatalf("push reported the configuration error first: %v", err)
	}
}

// ---------------------------------------------------------------------------
// push
// ---------------------------------------------------------------------------

// TestRunPushCreatesNewRemoteObject proves a push of an object absent from the
// remote creates it with the markdown, description, and tags.
func TestRunPushCreatesNewRemoteObject(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	fake := newFakeBackend()
	fake.seed("obj", "# obj\n\nbody\n", []string{"alpha", "beta"}, time.Now())

	if err := runPush(context.Background(), fake, []string{"obj"}); err != nil {
		t.Fatalf("runPush: %v", err)
	}

	ctx := context.Background()
	got := remoteObject(t, remoteMgr, ctx, "obj")
	if got == nil {
		t.Fatal("remote object was not created")
	}
	if got.Description != "local obj" {
		t.Fatalf("remote description = %q, want %q", got.Description, "local obj")
	}
	requireTags(t, got.Tags, []string{"alpha", "beta"})

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# obj\n\nbody\n" {
		t.Fatalf("remote markdown = %q", content)
	}
}

// TestRunPushNewRemoteObjectDryRun proves a dry run reports the plan and
// creates nothing.
func TestRunPushNewRemoteObjectDryRun(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	fake := newFakeBackend()
	fake.seed("obj", "# obj\n", nil, time.Now())

	output := captureStdout(t, func() {
		if err := runPush(context.Background(), fake, []string{"--dry-run", "obj"}); err != nil {
			t.Fatalf("runPush --dry-run: %v", err)
		}
	})
	requireOutputContains(t, output, "would push object obj to remote server (new object)")

	if got := remoteObject(t, remoteMgr, context.Background(), "obj"); got != nil {
		t.Fatal("dry run created a remote object")
	}
}

// TestRunPushLocalNewer proves a newer local object replaces the remote copy,
// including its description and tags.
func TestRunPushLocalNewer(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# old\n", []string{"stale", "keep"})

	fake := newFakeBackend()
	fake.seed("obj", "# new\n", []string{"keep", "fresh"}, time.Now().Add(time.Hour))

	if err := runPush(ctx, fake, []string{"obj"}); err != nil {
		t.Fatalf("runPush: %v", err)
	}

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# new\n" {
		t.Fatalf("remote markdown = %q, want %q", content, "# new\n")
	}
	got := remoteObject(t, remoteMgr, ctx, "obj")
	if got.Description != "local obj" {
		t.Fatalf("remote description = %q", got.Description)
	}
	requireTags(t, got.Tags, []string{"keep", "fresh"})
}

// TestRunPushLocalNewerDryRun proves a dry run reports the plan and changes
// nothing.
func TestRunPushLocalNewerDryRun(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# old\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# new\n", nil, time.Now().Add(time.Hour))

	output := captureStdout(t, func() {
		if err := runPush(ctx, fake, []string{"--dry-run", "obj"}); err != nil {
			t.Fatalf("runPush --dry-run: %v", err)
		}
	})
	requireOutputContains(t, output, "would push object obj to remote server (local is newer)")

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# old\n" {
		t.Fatalf("dry run changed the remote markdown to %q", content)
	}
}

// TestRunPushRemoteNewerRefuses proves a newer remote copy blocks the push and
// names the override flag.
func TestRunPushRemoteNewerRefuses(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, time.Now().Add(-time.Hour))

	err := runPush(ctx, fake, []string{"obj"})
	requireErrorContains(t, err, "remote is newer than local", "--force")

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("refused push still changed the remote markdown to %q", content)
	}
}

// TestRunPushRemoteNewerForce proves --force overrides the timestamp check.
func TestRunPushRemoteNewerForce(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, time.Now().Add(-time.Hour))

	if err := runPush(ctx, fake, []string{"--force", "obj"}); err != nil {
		t.Fatalf("runPush --force: %v", err)
	}

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# local\n" {
		t.Fatalf("remote markdown = %q, want %q", content, "# local\n")
	}
}

// TestRunPushRemoteNewerForceDryRun proves a forced dry run still changes
// nothing.
func TestRunPushRemoteNewerForceDryRun(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, time.Now().Add(-time.Hour))

	output := captureStdout(t, func() {
		if err := runPush(ctx, fake, []string{"--force", "--dry-run", "obj"}); err != nil {
			t.Fatalf("runPush --force --dry-run: %v", err)
		}
	})
	requireOutputContains(t, output, "would push object obj to remote server (local is newer)")

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("dry run changed the remote markdown to %q", content)
	}
}

// TestRunPushEqualTimestampsIsANoOp proves equal timestamps report success
// without transferring anything.
func TestRunPushEqualTimestampsIsANoOp(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	remoteObj := seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, remoteObj.UpdatedAt)

	output := captureStdout(t, func() {
		if err := runPush(ctx, fake, []string{"obj"}); err != nil {
			t.Fatalf("runPush: %v", err)
		}
	})
	requireOutputContains(t, output, "object obj is up to date on remote server")

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("no-op push changed the remote markdown to %q", content)
	}
}

// TestRunPushRemoteLookupFailureIsReported proves a non-404 remote failure is
// surfaced instead of being treated as a missing object.
func TestRunPushRemoteLookupFailureIsReported(t *testing.T) {
	// A server that rejects every request makes the remote lookup fail with an
	// authentication error rather than object-not-found.
	_, url := newRemoteServer(t)
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", url)
	t.Setenv("TOPSAILAI_DATA_SERVER_TOKEN", "wrong-token")
	t.Setenv("TOPSAILAI_DATA_SERVER_USER_ID", testSpaceID)

	fake := newFakeBackend()
	fake.seed("obj", "# obj\n", nil, time.Now())

	err := runPush(context.Background(), fake, []string{"obj"})
	requireErrorContains(t, err, "push: get remote object")
}

// ---------------------------------------------------------------------------
// pull
// ---------------------------------------------------------------------------

// TestRunPullCreatesNewLocalObject proves a pull of an object absent locally
// creates it with the markdown, description, and tags.
func TestRunPullCreatesNewLocalObject(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n\nbody\n", []string{"alpha", "beta"})

	fake := newFakeBackend()
	if err := runPull(ctx, fake, []string{"obj"}); err != nil {
		t.Fatalf("runPull: %v", err)
	}

	got := fake.object("obj")
	if got == nil {
		t.Fatal("local object was not created")
	}
	if got.Description != "remote obj" {
		t.Fatalf("local description = %q, want %q", got.Description, "remote obj")
	}
	requireTags(t, got.Tags, []string{"alpha", "beta"})

	if content := fake.file("obj", "obj.md"); content != "# remote\n\nbody\n" {
		t.Fatalf("local markdown = %q", content)
	}
}

// TestRunPullNewLocalObjectDryRun proves a dry run reports the plan and
// creates nothing.
func TestRunPullNewLocalObjectDryRun(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	output := captureStdout(t, func() {
		if err := runPull(ctx, fake, []string{"--dry-run", "obj"}); err != nil {
			t.Fatalf("runPull --dry-run: %v", err)
		}
	})
	requireOutputContains(t, output, "would pull object obj from remote server (new object)")

	if got := fake.object("obj"); got != nil {
		t.Fatal("dry run created a local object")
	}
}

// TestRunPullRemoteNewer proves a newer remote copy replaces the local one,
// including its description and tags.
func TestRunPullRemoteNewer(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", []string{"keep", "fresh"})

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", []string{"stale", "keep"}, time.Now().Add(-time.Hour))

	if err := runPull(ctx, fake, []string{"obj"}); err != nil {
		t.Fatalf("runPull: %v", err)
	}

	if content := fake.file("obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("local markdown = %q, want %q", content, "# remote\n")
	}
	got := fake.object("obj")
	if got.Description != "remote obj" {
		t.Fatalf("local description = %q", got.Description)
	}
	requireTags(t, got.Tags, []string{"keep", "fresh"})
}

// TestRunPullRemoteNewerDryRun proves a dry run reports the plan and changes
// nothing.
func TestRunPullRemoteNewerDryRun(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, time.Now().Add(-time.Hour))

	output := captureStdout(t, func() {
		if err := runPull(ctx, fake, []string{"--dry-run", "obj"}); err != nil {
			t.Fatalf("runPull --dry-run: %v", err)
		}
	})
	requireOutputContains(t, output, "would pull object obj from remote server (remote is newer)")

	if content := fake.file("obj", "obj.md"); content != "# local\n" {
		t.Fatalf("dry run changed the local markdown to %q", content)
	}
}

// TestRunPullLocalNewerIsRefused proves pull refuses to overwrite a newer
// local copy, mirroring push refusing to overwrite a newer remote copy, so
// neither direction silently discards the newer side.
func TestRunPullLocalNewerIsRefused(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, time.Now().Add(time.Hour))

	err := runPull(ctx, fake, []string{"obj"})
	requireErrorContains(t, err, "pull: local is newer than remote", "use --force to override")

	if content := fake.file("obj", "obj.md"); content != "# local\n" {
		t.Fatalf("local markdown = %q, want the newer local copy", content)
	}
}

// TestRunPullLocalNewerForce proves --force pulls even when the local copy is
// newer.
func TestRunPullLocalNewerForce(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, time.Now().Add(time.Hour))

	if err := runPull(ctx, fake, []string{"--force", "obj"}); err != nil {
		t.Fatalf("runPull --force: %v", err)
	}

	if content := fake.file("obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("local markdown = %q, want %q", content, "# remote\n")
	}
}

// TestRunPullEqualTimestampsReportsUpToDate proves a pull whose timestamps are
// equal reports the object as up to date instead of transferring it again.
func TestRunPullEqualTimestampsReportsUpToDate(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	remoteObj := seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, remoteObj.UpdatedAt)

	out := captureStdout(t, func() {
		if err := runPull(ctx, fake, []string{"obj"}); err != nil {
			t.Fatalf("runPull: %v", err)
		}
	})
	requireOutputContains(t, out, "object obj is up to date locally")

	if content := fake.file("obj", "obj.md"); content != "# local\n" {
		t.Fatalf("local markdown = %q, want the untouched local copy", content)
	}
}

// TestRunPullMissingRemoteObjectIsReported proves a pull of an object absent
// from the remote fails instead of creating an empty local copy.
func TestRunPullMissingRemoteObjectIsReported(t *testing.T) {
	_, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	fake := newFakeBackend()
	err := runPull(context.Background(), fake, []string{"nosuchobj"})
	requireErrorContains(t, err, "pull: get remote object", "object not found")

	if got := fake.object("nosuchobj"); got != nil {
		t.Fatal("pull created a local object for a missing remote object")
	}
}

// TestRunPullLocalLookupFailureIsReported proves a non-404 local failure is
// surfaced instead of being treated as a missing object.
func TestRunPullLocalLookupFailureIsReported(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.getErr = errors.New("disk on fire")

	err := runPull(ctx, fake, []string{"obj"})
	requireErrorContains(t, err, "pull: get local object", "disk on fire")
}

// ---------------------------------------------------------------------------
// sync
// ---------------------------------------------------------------------------

// TestRunSyncMissingOnBothSides proves sync fails when neither side has the
// object.
func TestRunSyncMissingOnBothSides(t *testing.T) {
	_, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	fake := newFakeBackend()
	err := runSync(context.Background(), fake, []string{"nosuchobj"})
	requireErrorContains(t, err, "sync: object not found on local or remote")
}

// TestRunSyncOnlyRemotePulls proves an object present only on the remote is
// pulled.
func TestRunSyncOnlyRemotePulls(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", []string{"alpha"})

	fake := newFakeBackend()
	if err := runSync(ctx, fake, []string{"obj"}); err != nil {
		t.Fatalf("runSync: %v", err)
	}

	got := fake.object("obj")
	if got == nil {
		t.Fatal("sync did not create the local object")
	}
	requireTags(t, got.Tags, []string{"alpha"})
	if content := fake.file("obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("local markdown = %q", content)
	}
}

// TestRunSyncOnlyRemoteDryRun proves a dry run reports the pull plan and
// creates nothing.
func TestRunSyncOnlyRemoteDryRun(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	output := captureStdout(t, func() {
		if err := runSync(ctx, fake, []string{"--dry-run", "obj"}); err != nil {
			t.Fatalf("runSync --dry-run: %v", err)
		}
	})
	requireOutputContains(t, output, "would pull object obj from remote server (new object)")

	if got := fake.object("obj"); got != nil {
		t.Fatal("dry run created a local object")
	}
}

// TestRunSyncOnlyLocalPushes proves an object present only locally is pushed.
func TestRunSyncOnlyLocalPushes(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	fake := newFakeBackend()
	fake.seed("obj", "# local\n", []string{"alpha"}, time.Now())

	if err := runSync(ctx, fake, []string{"obj"}); err != nil {
		t.Fatalf("runSync: %v", err)
	}

	got := remoteObject(t, remoteMgr, ctx, "obj")
	if got == nil {
		t.Fatal("sync did not create the remote object")
	}
	requireTags(t, got.Tags, []string{"alpha"})
	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# local\n" {
		t.Fatalf("remote markdown = %q", content)
	}
}

// TestRunSyncOnlyLocalDryRun proves a dry run reports the push plan and
// creates nothing.
func TestRunSyncOnlyLocalDryRun(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, time.Now())

	output := captureStdout(t, func() {
		if err := runSync(ctx, fake, []string{"--dry-run", "obj"}); err != nil {
			t.Fatalf("runSync --dry-run: %v", err)
		}
	})
	requireOutputContains(t, output, "would push object obj to remote server (new object)")

	if got := remoteObject(t, remoteMgr, ctx, "obj"); got != nil {
		t.Fatal("dry run created a remote object")
	}
}

// TestRunSyncLocalNewerPushes proves a newer local copy is pushed.
func TestRunSyncLocalNewerPushes(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, time.Now().Add(time.Hour))

	if err := runSync(ctx, fake, []string{"obj"}); err != nil {
		t.Fatalf("runSync: %v", err)
	}

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# local\n" {
		t.Fatalf("remote markdown = %q, want %q", content, "# local\n")
	}
}

// TestRunSyncRemoteNewerPulls proves a newer remote copy is pulled.
func TestRunSyncRemoteNewerPulls(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, time.Now().Add(-time.Hour))

	if err := runSync(ctx, fake, []string{"obj"}); err != nil {
		t.Fatalf("runSync: %v", err)
	}

	if content := fake.file("obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("local markdown = %q, want %q", content, "# remote\n")
	}
}

// TestRunSyncEqualTimestampsSameContentIsANoOp proves equal timestamps with
// identical content report success without transferring anything.
func TestRunSyncEqualTimestampsSameContentIsANoOp(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	remoteObj := seedRemoteObject(t, remoteMgr, ctx, "obj", "# same\n", nil)
	alignRemoteDescription(t, remoteMgr, ctx, "obj", "local obj", remoteObj.UpdatedAt)

	fake := newFakeBackend()
	fake.seed("obj", "# same\n", nil, remoteObj.UpdatedAt)

	output := captureStdout(t, func() {
		if err := runSync(ctx, fake, []string{"obj"}); err != nil {
			t.Fatalf("runSync: %v", err)
		}
	})
	requireOutputContains(t, output, "object obj is already synchronized")

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# same\n" {
		t.Fatalf("no-op sync changed the remote markdown to %q", content)
	}
	if content := fake.file("obj", "obj.md"); content != "# same\n" {
		t.Fatalf("no-op sync changed the local markdown to %q", content)
	}
}

// TestRunSyncEqualTimestampsContentDiffersPushes proves an equal timestamp
// does not hide a content difference: the local copy is pushed.
func TestRunSyncEqualTimestampsContentDiffersPushes(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	remoteObj := seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, remoteObj.UpdatedAt)

	output := captureStdout(t, func() {
		if err := runSync(ctx, fake, []string{"obj"}); err != nil {
			t.Fatalf("runSync: %v", err)
		}
	})
	requireOutputContains(t, output, "pushed object obj to remote server")

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# local\n" {
		t.Fatalf("remote markdown = %q, want %q", content, "# local\n")
	}
	if got := remoteObject(t, remoteMgr, ctx, "obj"); got == nil || got.Description != "local obj" {
		t.Fatalf("remote description = %v, want %q", got, "local obj")
	}
}

// TestRunSyncEqualTimestampsTagDiffersPushes proves a tag difference at an
// equal timestamp pushes the local tag set to the server.
func TestRunSyncEqualTimestampsTagDiffersPushes(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	remoteObj := seedRemoteObject(t, remoteMgr, ctx, "obj", "# same\n", nil)
	alignRemoteDescription(t, remoteMgr, ctx, "obj", "local obj", remoteObj.UpdatedAt)

	fake := newFakeBackend()
	fake.seed("obj", "# same\n", []string{"done"}, remoteObj.UpdatedAt)

	if err := runSync(ctx, fake, []string{"obj"}); err != nil {
		t.Fatalf("runSync: %v", err)
	}

	got := remoteObject(t, remoteMgr, ctx, "obj")
	if got == nil {
		t.Fatal("remote object disappeared")
	}
	requireTags(t, got.Tags, []string{"done"})
}

// TestRunSyncEqualTimestampsDescriptionDiffersPushes proves a description
// difference at an equal timestamp pushes the local description.
func TestRunSyncEqualTimestampsDescriptionDiffersPushes(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	remoteObj := seedRemoteObject(t, remoteMgr, ctx, "obj", "# same\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# same\n", nil, remoteObj.UpdatedAt)

	if err := runSync(ctx, fake, []string{"obj"}); err != nil {
		t.Fatalf("runSync: %v", err)
	}

	got := remoteObject(t, remoteMgr, ctx, "obj")
	if got == nil || got.Description != "local obj" {
		t.Fatalf("remote description = %v, want %q", got, "local obj")
	}
}

// TestRunSyncEqualTimestampsForcePushes proves --force pushes when the
// timestamps are equal.
func TestRunSyncEqualTimestampsForcePushes(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	remoteObj := seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, remoteObj.UpdatedAt)

	if err := runSync(ctx, fake, []string{"--force", "obj"}); err != nil {
		t.Fatalf("runSync --force: %v", err)
	}

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# local\n" {
		t.Fatalf("remote markdown = %q, want %q", content, "# local\n")
	}
}

// TestRunSyncEqualTimestampsForceDryRun proves a forced dry run reports the
// push plan and changes nothing.
func TestRunSyncEqualTimestampsForceDryRun(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	remoteObj := seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, remoteObj.UpdatedAt)

	output := captureStdout(t, func() {
		if err := runSync(ctx, fake, []string{"--force", "--dry-run", "obj"}); err != nil {
			t.Fatalf("runSync --force --dry-run: %v", err)
		}
	})
	requireOutputContains(t, output, "would push object obj to remote server (force)")

	if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("dry run changed the remote markdown to %q", content)
	}
}

// TestRunSyncDryRunCoversEveryBranch proves each sync branch has a dry-run
// message and that no branch mutates either side.
func TestRunSyncDryRunCoversEveryBranch(t *testing.T) {
	cases := []struct {
		name       string
		seedLocal  bool
		seedRemote bool
		localSkew  time.Duration
		want       string
	}{
		{"only remote", false, true, 0, "would pull object obj from remote server (new object)"},
		{"only local", true, false, 0, "would push object obj to remote server (new object)"},
		{"local newer", true, true, time.Hour, "would push object obj to remote server (local is newer)"},
		{"remote newer", true, true, -time.Hour, "would pull object obj from remote server (remote is newer)"},
		{"equal timestamps content differs", true, true, 0, "would push object obj to remote server (content differs)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			remoteMgr, url := newRemoteServer(t)
			pointClientAtServer(t, url)

			ctx := context.Background()
			var remoteObj *models.Object
			if tc.seedRemote {
				remoteObj = seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)
			}

			fake := newFakeBackend()
			if tc.seedLocal {
				base := time.Now()
				if remoteObj != nil {
					base = remoteObj.UpdatedAt
				}
				fake.seed("obj", "# local\n", nil, base.Add(tc.localSkew))
			}

			output := captureStdout(t, func() {
				if err := runSync(ctx, fake, []string{"--dry-run", "obj"}); err != nil {
					t.Fatalf("runSync --dry-run: %v", err)
				}
			})
			requireOutputContains(t, output, tc.want)

			if tc.seedRemote {
				if content := remoteMarkdown(t, remoteMgr, ctx, "obj", "obj.md"); content != "# remote\n" {
					t.Fatalf("dry run changed the remote markdown to %q", content)
				}
			} else if got := remoteObject(t, remoteMgr, ctx, "obj"); got != nil {
				t.Fatal("dry run created a remote object")
			}
			if tc.seedLocal {
				if content := fake.file("obj", "obj.md"); content != "# local\n" {
					t.Fatalf("dry run changed the local markdown to %q", content)
				}
			} else if got := fake.object("obj"); got != nil {
				t.Fatal("dry run created a local object")
			}
		})
	}
}

// TestRunSyncLocalLookupFailureIsReported proves a non-404 local failure is
// surfaced instead of being treated as a missing object.
func TestRunSyncLocalLookupFailureIsReported(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.getErr = errors.New("disk on fire")

	err := runSync(ctx, fake, []string{"obj"})
	requireErrorContains(t, err, "sync: get local object", "disk on fire")
}

// ---------------------------------------------------------------------------
// pushObject and pullObject failure paths
// ---------------------------------------------------------------------------

// TestPushObjectReadArchiveFailure proves a local archive read failure is
// reported with the push prefix.
func TestPushObjectReadArchiveFailure(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	fake := newFakeBackend()
	fake.seed("obj", "# obj\n", nil, time.Now())
	fake.archiveErr = errors.New("read exploded")

	obj := fake.object("obj")
	err := pushObject(context.Background(), fake, getRemoteBackend(), obj)
	requireErrorContains(t, err, "push: read archive", "read exploded")

	if got := remoteObject(t, remoteMgr, context.Background(), "obj"); got != nil {
		t.Fatal("a failed read still created a remote object")
	}
}

// TestPushObjectCreateFailure proves a remote create failure is reported.
func TestPushObjectCreateFailure(t *testing.T) {
	local := newFakeBackend()
	local.seed("obj", "# obj\n", nil, time.Now())

	// The remote fake has no such object, so pushObject takes the create path
	// and the injected failure is the one under test.
	remote := newFakeBackend()
	remote.createErr = errors.New("create exploded")

	err := pushObject(context.Background(), local, remote, local.object("obj"))
	requireErrorContains(t, err, "push: create remote object", "create exploded")

	if got := remote.object("obj"); got != nil {
		t.Fatal("a failed create still stored a remote object")
	}
}

// TestPushObjectTransferFailure proves a remote transfer failure is reported
// and leaves the remote payload, description, and tags untouched.
func TestPushObjectTransferFailure(t *testing.T) {
	local := newFakeBackend()
	local.seed("obj", "# local\n", []string{"fresh"}, time.Now())

	// The remote fake already holds the object, so pushObject takes the update
	// path and the injected transfer failure is the one under test.
	remote := newFakeBackend()
	remote.seed("obj", "# remote\n", []string{"keep"}, time.Now())
	remote.transferErr = errors.New("transfer exploded")

	err := pushObject(context.Background(), local, remote, local.object("obj"))
	requireErrorContains(t, err, "push: transfer remote object", "transfer exploded")

	if content := remote.file("obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("a failed transfer changed the remote markdown to %q", content)
	}
	requireTags(t, remote.object("obj").Tags, []string{"keep"})
}

// TestPushObjectTransferCarriesTheWholeObject proves one push publishes the
// payload, the description, and the whole tag set together, so a stale remote
// tag is dropped in the same operation that adds the new one.
func TestPushObjectTransferCarriesTheWholeObject(t *testing.T) {
	local := newFakeBackend()
	local.seed("obj", "# local\n", []string{"keep", "fresh"}, time.Now())

	remote := newFakeBackend()
	remote.seed("obj", "# remote\n", []string{"keep", "stale"}, time.Now().Add(-time.Hour))

	if err := pushObject(context.Background(), local, remote, local.object("obj")); err != nil {
		t.Fatalf("pushObject: %v", err)
	}

	got := remote.object("obj")
	requireTags(t, got.Tags, []string{"keep", "fresh"})
	if got.Description != "local obj" {
		t.Fatalf("description = %q", got.Description)
	}
	if content := remote.file("obj", "obj.md"); content != "# local\n" {
		t.Fatalf("remote markdown = %q", content)
	}
	if len(remote.transferred) != 1 {
		t.Fatalf("transferred = %v, want one transfer", remote.transferred)
	}
}

// TestPushObjectRefusesAStaleRemoteVersion proves a push decided against an
// older remote version changes nothing, so a newer remote copy is never
// overwritten.
func TestPushObjectRefusesAStaleRemoteVersion(t *testing.T) {
	local := newFakeBackend()
	local.seed("obj", "# local\n", []string{"fresh"}, time.Now())

	remote := newFakeBackend()
	remote.seed("obj", "# remote\n", []string{"keep"}, time.Now())
	remote.transferErr = fmt.Errorf("%w: obj", apperrors.ErrVersionConflict)

	err := pushObject(context.Background(), local, remote, local.object("obj"))
	requireErrorContains(t, err, "push: transfer remote object", "version conflict")

	if content := remote.file("obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("a refused transfer changed the remote markdown to %q", content)
	}
	requireTags(t, remote.object("obj").Tags, []string{"keep"})
}

// TestPullObjectReadArchiveFailure proves a remote archive read failure is
// reported with the pull prefix.
func TestPullObjectReadArchiveFailure(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	obj := remoteObject(t, remoteMgr, ctx, "obj")

	// Delete the remote payload so the read fails while the metadata still
	// resolves.
	if err := remoteMgr.DeleteObject(ctx, models.ObjectID("obj")); err != nil {
		t.Fatalf("soft delete remote object: %v", err)
	}

	err := pullObject(ctx, fake, getRemoteBackend(), obj)
	requireErrorContains(t, err, "pull: read archive")

	if got := fake.object("obj"); got != nil {
		t.Fatal("a failed read still created a local object")
	}
}

// TestPullObjectCreateFailure proves a local create failure is reported.
func TestPullObjectCreateFailure(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", nil)

	fake := newFakeBackend()
	fake.createErr = errors.New("create exploded")

	obj := remoteObject(t, remoteMgr, ctx, "obj")
	err := pullObject(ctx, fake, getRemoteBackend(), obj)
	requireErrorContains(t, err, "pull: create local object", "create exploded")
}

// TestPullObjectTransferFailure proves a local transfer failure is reported
// and leaves the local payload, description, and tags untouched.
func TestPullObjectTransferFailure(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", []string{"fresh"})

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", []string{"keep"}, time.Now().Add(-time.Hour))
	fake.transferErr = errors.New("transfer exploded")

	obj := remoteObject(t, remoteMgr, ctx, "obj")
	err := pullObject(ctx, fake, getRemoteBackend(), obj)
	requireErrorContains(t, err, "pull: transfer local object", "transfer exploded")

	if content := fake.file("obj", "obj.md"); content != "# local\n" {
		t.Fatalf("a failed transfer changed the local markdown to %q", content)
	}
	requireTags(t, fake.object("obj").Tags, []string{"keep"})
}

// TestPullObjectTransferCarriesTheWholeObject proves one pull publishes the
// payload, the description, and the whole tag set together, so a stale local
// tag is dropped in the same operation that adds the new one.
func TestPullObjectTransferCarriesTheWholeObject(t *testing.T) {
	remoteMgr, url := newRemoteServer(t)
	pointClientAtServer(t, url)

	ctx := context.Background()
	seedRemoteObject(t, remoteMgr, ctx, "obj", "# remote\n", []string{"keep", "fresh"})

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", []string{"keep", "stale"}, time.Now().Add(-time.Hour))

	obj := remoteObject(t, remoteMgr, ctx, "obj")
	if err := pullObject(ctx, fake, getRemoteBackend(), obj); err != nil {
		t.Fatalf("pullObject: %v", err)
	}

	got := fake.object("obj")
	requireTags(t, got.Tags, []string{"keep", "fresh"})
	if content := fake.file("obj", "obj.md"); content != "# remote\n" {
		t.Fatalf("local markdown = %q", content)
	}
	if len(fake.transferred) != 1 {
		t.Fatalf("transferred = %v, want one transfer", fake.transferred)
	}
}

// ---------------------------------------------------------------------------
// transfer retry
// ---------------------------------------------------------------------------

// TestRetryTransferRepeatsOnVersionConflict proves a version conflict is
// retried and the transfer succeeds once the destination stops refusing.
func TestRetryTransferRepeatsOnVersionConflict(t *testing.T) {
	attempts := 0
	err := retryTransfer(context.Background(), func() error {
		attempts++
		if attempts < 3 {
			return fmt.Errorf("%w: stale", apperrors.ErrVersionConflict)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("retryTransfer: %v", err)
	}
	if attempts != 3 {
		t.Fatalf("attempts = %d, want 3", attempts)
	}
}

// TestRetryTransferRepeatsOnObjectLocked proves a held object lock is retried
// too, because it means another writer got there first.
func TestRetryTransferRepeatsOnObjectLocked(t *testing.T) {
	attempts := 0
	err := retryTransfer(context.Background(), func() error {
		attempts++
		if attempts < 2 {
			return fmt.Errorf("%w: busy", apperrors.ErrObjectLocked)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("retryTransfer: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("attempts = %d, want 2", attempts)
	}
}

// TestRetryTransferStopsAfterMaxAttempts proves the retry is bounded: a
// destination that keeps refusing surfaces the conflict instead of looping.
func TestRetryTransferStopsAfterMaxAttempts(t *testing.T) {
	attempts := 0
	err := retryTransfer(context.Background(), func() error {
		attempts++
		return fmt.Errorf("%w: stale", apperrors.ErrVersionConflict)
	})
	requireErrorContains(t, err, "stale")
	if attempts != transferMaxAttempts {
		t.Fatalf("attempts = %d, want %d", attempts, transferMaxAttempts)
	}
}

// TestRetryTransferDoesNotRepeatAFinalError proves an error that is not a
// refusal is returned at once, so a real failure is not hidden behind retries.
func TestRetryTransferDoesNotRepeatAFinalError(t *testing.T) {
	attempts := 0
	err := retryTransfer(context.Background(), func() error {
		attempts++
		return errors.New("boom")
	})
	requireErrorContains(t, err, "boom")
	if attempts != 1 {
		t.Fatalf("attempts = %d, want 1", attempts)
	}
}

// TestTransferReplacesTheWholeTagSet proves one transfer publishes the payload,
// the description, and the whole tag set together, so a stale tag is dropped
// and a new one is added in the same operation.
func TestTransferReplacesTheWholeTagSet(t *testing.T) {
	fake := newFakeBackend()
	fake.seed("obj", "# obj\n", []string{"keep", "stale"}, time.Now())

	obj := fake.object("obj")
	expected := obj.UpdatedAt
	if _, err := fake.TransferObject(context.Background(), obj.ID, manager.TransferObjectOptions{
		ExpectedUpdatedAt: &expected,
		Description:       "new description",
		Tags:              []string{"keep", "fresh"},
		Data:              bytes.NewReader(archiveBytes(t, "obj.md", "# new\n")),
		UpdatedAt:         &obj.UpdatedAt,
	}); err != nil {
		t.Fatalf("TransferObject: %v", err)
	}

	got := fake.object("obj")
	requireTags(t, got.Tags, []string{"keep", "fresh"})
	if got.Description != "new description" {
		t.Fatalf("description = %q", got.Description)
	}
	if content := fake.file("obj", "obj.md"); content != "# new\n" {
		t.Fatalf("markdown = %q", content)
	}
	if len(fake.transferred) != 1 {
		t.Fatalf("transferred = %v, want one transfer", fake.transferred)
	}
}

// TestTransferRefusesAStaleVersion proves a transfer decided against an older
// version changes nothing, so the newer copy is never overwritten.
func TestTransferRefusesAStaleVersion(t *testing.T) {
	fake := newFakeBackend()
	fake.seed("obj", "# obj\n", []string{"keep"}, time.Now())

	obj := fake.object("obj")
	stale := obj.UpdatedAt.Add(-time.Hour)
	_, err := fake.TransferObject(context.Background(), obj.ID, manager.TransferObjectOptions{
		ExpectedUpdatedAt: &stale,
		Description:       "stale",
		Tags:              []string{"stale"},
		Data:              bytes.NewReader(archiveBytes(t, "obj.md", "# stale\n")),
	})
	requireErrorContains(t, err, "version conflict")

	got := fake.object("obj")
	if got.Description != "local obj" {
		t.Fatalf("description = %q, want the previous one", got.Description)
	}
	requireTags(t, got.Tags, []string{"keep"})
	if content := fake.file("obj", "obj.md"); content != "# obj\n" {
		t.Fatalf("markdown = %q, want the previous payload", content)
	}
}

// ---------------------------------------------------------------------------
// isObjectNotFoundError
// ---------------------------------------------------------------------------

// TestIsObjectNotFoundError proves the helper recognises the sentinel error
// directly and through a wrapper, and rejects unrelated errors.
func TestIsObjectNotFoundError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"sentinel", apperrors.ErrObjectNotFound, true},
		{"wrapped", fmt.Errorf("lookup: %w", apperrors.ErrObjectNotFound), true},
		{"double wrapped", fmt.Errorf("outer: %w", fmt.Errorf("inner: %w", apperrors.ErrObjectNotFound)), true},
		{"other sentinel", apperrors.ErrObjectExists, false},
		{"plain error", errors.New("boom"), false},
		{"nil", nil, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := isObjectNotFoundError(tc.err); got != tc.want {
				t.Fatalf("isObjectNotFoundError(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// End-to-end transfers between two real stores
// ---------------------------------------------------------------------------

// newRealHarness builds two independent stores and a real HTTP server in front
// of the remote one, so a transfer runs through the real backend on both sides.
func newRealHarness(t *testing.T) (*manager.Manager, *manager.Manager, context.Context) {
	t.Helper()

	local, _, ctx := setupManager(t)
	remote, _, _ := setupManager(t)

	srv := httptest.NewServer(server.New(remote, &server.Config{
		Token:        testServerToken,
		MaxBodyBytes: 32 * 1024 * 1024,
	}).Handler())
	t.Cleanup(srv.Close)

	pointClientAtServer(t, srv.URL)

	return local, remote, ctx
}

// TestTransferEndToEndBetweenRealStores proves a push followed by a pull
// reproduces the object in a second real store.
func TestTransferEndToEndBetweenRealStores(t *testing.T) {
	local, remote, ctx := newRealHarness(t)

	if _, err := local.CreateObject(ctx, "obj", manager.CreateObjectOptions{
		Description: "end to end",
		Tags:        []string{"alpha", "beta"},
		Data:        tarBytes("obj.md", []byte("# obj\n\nbody\n")),
	}); err != nil {
		t.Fatalf("create local object: %v", err)
	}

	localBackend := backend.NewLocalBackend(local)
	if err := runPush(ctx, localBackend, []string{"obj"}); err != nil {
		t.Fatalf("runPush: %v", err)
	}

	got := remoteObject(t, remote, ctx, "obj")
	if got == nil {
		t.Fatal("push did not create the remote object")
	}
	if got.Description != "end to end" {
		t.Fatalf("remote description = %q", got.Description)
	}
	requireTags(t, got.Tags, []string{"alpha", "beta"})
	if content := remoteMarkdown(t, remote, ctx, "obj", "obj.md"); content != "# obj\n\nbody\n" {
		t.Fatalf("remote markdown = %q", content)
	}

	// A second push is a no-op: the remote copy carries the source UpdatedAt,
	// so both sides compare equal and nothing is transferred again.
	second := captureStdout(t, func() {
		if err := runPush(ctx, localBackend, []string{"obj"}); err != nil {
			t.Fatalf("second runPush: %v", err)
		}
	})
	requireOutputContains(t, second, "object obj is up to date on remote server")

	// --force still repeats the transfer when the caller asks for it.
	if err := runPush(ctx, localBackend, []string{"--force", "obj"}); err != nil {
		t.Fatalf("runPush --force: %v", err)
	}
}

// TestPushKeepsTheClassifyPath proves a pushed object keeps its classify
// directories, so the remote path matches the local one.
func TestPushKeepsTheClassifyPath(t *testing.T) {
	local, remote, ctx := newRealHarness(t)

	created, err := local.CreateObject(ctx, "obj", manager.CreateObjectOptions{
		Description: "classified",
		Classify:    []string{"work", "2026"},
		Data:        tarBytes("obj.md", []byte("# obj\n")),
	})
	if err != nil {
		t.Fatalf("create local object: %v", err)
	}
	if !strings.Contains(created.Path, "work/2026") {
		t.Fatalf("local path %q does not contain the classify directories", created.Path)
	}

	if err := runPush(ctx, backend.NewLocalBackend(local), []string{"obj"}); err != nil {
		t.Fatalf("runPush: %v", err)
	}

	got := remoteObject(t, remote, ctx, "obj")
	if got == nil {
		t.Fatal("push did not create the remote object")
	}
	if !strings.Contains(got.Path, "work/2026") {
		t.Fatalf("remote path %q lost the classify directories", got.Path)
	}
	if got.Path != created.Path {
		t.Fatalf("remote path %q != local path %q", got.Path, created.Path)
	}
}

// TestPushTransfersTheWholePayload proves the transfer moves every payload
// file, not only the mandatory Markdown.
func TestPushTransfersTheWholePayload(t *testing.T) {
	local, remote, ctx := newRealHarness(t)

	if _, err := local.CreateObject(ctx, "obj", manager.CreateObjectOptions{
		Description: "with an extra file",
		Data:        tarBytes("obj.md", []byte("# obj\n")),
	}); err != nil {
		t.Fatalf("create local object: %v", err)
	}
	if err := local.WriteActualFile(ctx, models.ObjectID("obj"), "notes/a.md", strings.NewReader("extra\n")); err != nil {
		t.Fatalf("write extra local file: %v", err)
	}

	if err := runPush(ctx, backend.NewLocalBackend(local), []string{"obj"}); err != nil {
		t.Fatalf("runPush: %v", err)
	}

	files, err := remote.ListActualFiles(ctx, models.ObjectID("obj"))
	if err != nil {
		t.Fatalf("list remote files: %v", err)
	}
	found := false
	for _, name := range files {
		if name == "notes/a.md" {
			found = true
		}
	}
	if !found {
		t.Fatalf("remote files %v do not include the extra file", files)
	}

	stream, err := remote.ReadActualFile(ctx, models.ObjectID("obj"), "notes/a.md")
	if err != nil {
		t.Fatalf("read remote extra file: %v", err)
	}
	content, err := io.ReadAll(stream)
	if err != nil {
		t.Fatalf("read remote extra file content: %v", err)
	}
	if err := stream.Close(); err != nil {
		t.Fatalf("close remote extra file: %v", err)
	}
	if string(content) != "extra\n" {
		t.Fatalf("remote extra file = %q, want %q", content, "extra\n")
	}
}

// TestSyncIsIdempotent proves a second sync reports the object as already
// synchronized instead of reversing direction.
func TestSyncIsIdempotent(t *testing.T) {
	local, _, ctx := newRealHarness(t)

	if _, err := local.CreateObject(ctx, "obj", manager.CreateObjectOptions{
		Description: "idempotent",
		Data:        tarBytes("obj.md", []byte("# obj\n")),
	}); err != nil {
		t.Fatalf("create local object: %v", err)
	}

	localBackend := backend.NewLocalBackend(local)

	first := captureStdout(t, func() {
		if err := runSync(ctx, localBackend, []string{"obj"}); err != nil {
			t.Fatalf("first runSync: %v", err)
		}
	})
	requireOutputContains(t, first, "pushed object obj to remote server")

	second := captureStdout(t, func() {
		if err := runSync(ctx, localBackend, []string{"obj"}); err != nil {
			t.Fatalf("second runSync: %v", err)
		}
	})
	requireOutputContains(t, second, "object obj is already synchronized")
}

// ---------------------------------------------------------------------------
// Remaining error branches
// ---------------------------------------------------------------------------

// TestPushObjectStreamFailure proves a failure while reading the archive
// stream is reported, not only a failure to open it.
func TestPushObjectStreamFailure(t *testing.T) {
	local := newFakeBackend()
	local.seed("obj", "# obj\n", nil, time.Now())
	local.streamErr = errors.New("stream exploded")

	remote := newFakeBackend()

	err := pushObject(context.Background(), local, remote, local.object("obj"))
	requireErrorContains(t, err, "push: read archive", "stream exploded")

	if got := remote.object("obj"); got != nil {
		t.Fatal("a failed stream read still created a remote object")
	}
}

// TestPullObjectStreamFailure proves a failure while reading the remote
// archive stream is reported.
func TestPullObjectStreamFailure(t *testing.T) {
	remote := newFakeBackend()
	remote.seed("obj", "# remote\n", nil, time.Now())
	remote.streamErr = errors.New("stream exploded")

	local := newFakeBackend()

	err := pullObject(context.Background(), local, remote, remote.object("obj"))
	requireErrorContains(t, err, "pull: read archive", "stream exploded")

	if got := local.object("obj"); got != nil {
		t.Fatal("a failed stream read still created a local object")
	}
}

// TestPushObjectRemoteLookupFailure proves a non-404 remote lookup failure
// inside pushObject is reported instead of being treated as a missing object.
func TestPushObjectRemoteLookupFailure(t *testing.T) {
	local := newFakeBackend()
	local.seed("obj", "# obj\n", nil, time.Now())

	remote := newFakeBackend()
	remote.getErr = errors.New("lookup exploded")

	err := pushObject(context.Background(), local, remote, local.object("obj"))
	requireErrorContains(t, err, "push: get remote object", "lookup exploded")
}

// TestPullObjectLocalLookupFailure proves a non-404 local lookup failure inside
// pullObject is reported instead of being treated as a missing object.
func TestPullObjectLocalLookupFailure(t *testing.T) {
	remote := newFakeBackend()
	remote.seed("obj", "# remote\n", nil, time.Now())

	local := newFakeBackend()
	local.getErr = errors.New("lookup exploded")

	err := pullObject(context.Background(), local, remote, remote.object("obj"))
	requireErrorContains(t, err, "pull: get local object", "lookup exploded")
}

// TestPullObjectRefusesAStaleLocalVersion proves a pull decided against an
// older local version changes nothing, so a newer local copy is never
// overwritten.
func TestPullObjectRefusesAStaleLocalVersion(t *testing.T) {
	remote := newFakeBackend()
	remote.seed("obj", "# remote\n", []string{"fresh"}, time.Now())

	local := newFakeBackend()
	local.seed("obj", "# local\n", []string{"keep"}, time.Now())
	local.transferErr = fmt.Errorf("%w: obj", apperrors.ErrVersionConflict)

	err := pullObject(context.Background(), local, remote, remote.object("obj"))
	requireErrorContains(t, err, "pull: transfer local object", "version conflict")

	if content := local.file("obj", "obj.md"); content != "# local\n" {
		t.Fatalf("a refused transfer changed the local markdown to %q", content)
	}
	requireTags(t, local.object("obj").Tags, []string{"keep"})
}

// TestRunSyncRemoteLookupFailureIsReported proves a non-404 remote failure is
// surfaced by sync instead of being treated as a missing object.
func TestRunSyncRemoteLookupFailureIsReported(t *testing.T) {
	_, url := newRemoteServer(t)
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", url)
	t.Setenv("TOPSAILAI_DATA_SERVER_TOKEN", "wrong-token")
	t.Setenv("TOPSAILAI_DATA_SERVER_USER_ID", testSpaceID)

	fake := newFakeBackend()
	fake.seed("obj", "# local\n", nil, time.Now())

	err := runSync(context.Background(), fake, []string{"obj"})
	requireErrorContains(t, err, "sync: get remote object")
}

// TestPullObjectRefusesDestructiveShrinkWithoutForce reproduces the confirmed
// many-files-to-one-file loss shape and proves force is the only override.
func TestPullObjectRefusesDestructiveShrinkWithoutForce(t *testing.T) {
	local := newFakeBackend()
	local.seed("obj", "# local\n", nil, time.Now().Add(-time.Hour))
	for i := 0; i < 39; i++ {
		local.seedFile("obj", fmt.Sprintf("file-%02d", i), "keep")
	}
	remote := newFakeBackend()
	remote.seed("obj", "# remote\n", nil, time.Now())

	err := pullObjectWithOptions(context.Background(), local, remote, remote.object("obj"), false, false)
	requireErrorContains(t, err, "replacement would delete 39 of 40 destination files", "--force")
	if len(local.transferred) != 0 || local.file("obj", "file-00") != "keep" {
		t.Fatal("refused pull changed the local payload")
	}
	if err := pullObjectWithOptions(context.Background(), local, remote, remote.object("obj"), true, false); err != nil {
		t.Fatalf("forced pull: %v", err)
	}
	if local.file("obj", "file-00") != "" || local.file("obj", "obj.md") != "# remote\n" {
		t.Fatal("forced pull did not publish the reviewed source payload")
	}
}

// TestSyncRemoteNewerUsesDestructiveGuard proves timestamp-selected sync cannot
// bypass the same shrink protection used by explicit pull.
func TestSyncRemoteNewerUsesDestructiveGuard(t *testing.T) {
	local := newFakeBackend()
	local.seed("obj", "# local\n", nil, time.Now().Add(-time.Hour))
	for i := 0; i < 39; i++ {
		local.seedFile("obj", fmt.Sprintf("file-%02d", i), "keep")
	}
	remote := newFakeBackend()
	remote.seed("obj", "# remote\n", nil, time.Now())
	if err := syncAttempt(context.Background(), local, remote, "obj", false, false); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("syncAttempt error = %v, want destructive refusal", err)
	}
	if local.file("obj", "file-00") != "keep" {
		t.Fatal("refused sync changed the local payload")
	}
}

func TestArchiveManifestAndDiffReportsRenameModifyAndDelete(t *testing.T) {
	before, err := archiveManifest(tarBytesForSyncTest(t, map[string]string{
		"old.txt": "same", "changed.txt": "before", "delete.txt": "gone",
	}))
	if err != nil {
		t.Fatal(err)
	}
	after, err := archiveManifest(tarBytesForSyncTest(t, map[string]string{
		"new.txt": "same", "changed.txt": "after", "add.txt": "new",
	}))
	if err != nil {
		t.Fatal(err)
	}
	diff := compareManifests(before, after)
	if diff.Renamed != 1 || diff.Modified != 1 || diff.Deleted != 1 || diff.Added != 1 {
		t.Fatalf("diff = %#v", diff)
	}
}

func tarBytesForSyncTest(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for name, content := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(content))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}
