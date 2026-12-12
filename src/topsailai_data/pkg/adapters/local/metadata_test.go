package local

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// createObjectDir publishes current-layout fixtures through the metadata adapter.
func createObjectDir(t *testing.T, root string, obj *models.Object) string {
	t.Helper()
	obj.DataRef = obj.Path
	obj.SchemaVersion = models.CurrentSchemaVersion
	adapter := NewMetadataAdapter(root)
	if err := adapter.Init(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := adapter.Create(context.Background(), obj); err != nil {
		t.Fatal(err)
	}
	objectDir := filepath.Join(root, "object", filepath.FromSlash(obj.Path))
	if err := os.MkdirAll(objectDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(objectDir, obj.Name+".md"), []byte("# "+obj.Name), 0644); err != nil {
		t.Fatal(err)
	}
	return objectDir
}

func TestMetadataAdapterCreateAndGet(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	if err := adapter.Init(ctx); err != nil {
		t.Fatalf("init adapter: %v", err)
	}
	defer adapter.Close()

	name := "hello"
	id := models.ObjectID(name)
	now := time.Now().Truncate(time.Second)
	objectPath, err := BuildObjectPath(now, nil, name)
	if err != nil {
		t.Fatalf("build object path: %v", err)
	}

	obj := &models.Object{
		ID:        id,
		Name:      name,
		Path:      objectPath,
		Status:    models.ObjectStatusActive,
		CreatedAt: now,
		UpdatedAt: now,
		DataRef:   objectPath,
	}
	if err := adapter.Create(ctx, obj); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	got, err := adapter.Get(ctx, id, false)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got.ID != id {
		t.Fatalf("ID mismatch: got %q, want %q", got.ID, id)
	}
	if got.Name != name {
		t.Fatalf("Name mismatch: got %q, want %q", got.Name, name)
	}
	if got.Path != objectPath {
		t.Fatalf("Path mismatch: got %q, want %q", got.Path, objectPath)
	}
	if got.Status != models.ObjectStatusActive {
		t.Fatalf("Status mismatch: got %q", got.Status)
	}
	if got.SchemaVersion != models.CurrentSchemaVersion {
		t.Fatalf("SchemaVersion mismatch: got %d, want %d", got.SchemaVersion, models.CurrentSchemaVersion)
	}

	// Duplicate create should fail.
	if err := adapter.Create(ctx, obj); err == nil {
		t.Fatal("expected ErrObjectExists on duplicate create")
	} else if !errors.Is(err, apperrors.ErrObjectExists) {
		t.Fatalf("expected ErrObjectExists, got %v", err)
	}
}

func TestMetadataAdapterGetNotFound(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	_, err := adapter.Get(ctx, models.ObjectID("missing"), false)
	if err == nil {
		t.Fatal("expected error for missing object")
	}
	if !errors.Is(err, apperrors.ErrObjectNotFound) {
		t.Fatalf("expected ErrObjectNotFound, got %v", err)
	}
}

func TestMetadataAdapterGetCreatingHidden(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	name := "creating-obj"
	now := time.Now()
	objectPath, _ := BuildObjectPath(now, nil, name)
	obj := &models.Object{
		ID:        models.ObjectID(name),
		Name:      name,
		Path:      objectPath,
		Status:    models.ObjectStatusCreating,
		CreatedAt: now,
		UpdatedAt: now,
	}
	createObjectDir(t, root, obj)

	_, err := adapter.Get(ctx, obj.ID, false)
	if !errors.Is(err, apperrors.ErrObjectNotFound) {
		t.Fatalf("expected ErrObjectNotFound for creating object, got %v", err)
	}

	got, err := adapter.Get(ctx, obj.ID, true)
	if err != nil {
		t.Fatalf("Get with includeDeleted failed: %v", err)
	}
	if got.Status != models.ObjectStatusCreating {
		t.Fatalf("expected creating status, got %q", got.Status)
	}
}

func TestMetadataAdapterUpdate(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	name := "update-me"
	now := time.Now().Truncate(time.Second)
	objectPath, _ := BuildObjectPath(now, nil, name)
	obj := &models.Object{
		ID:          models.ObjectID(name),
		Name:        name,
		Path:        objectPath,
		Status:      models.ObjectStatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
		Tags:        []string{"old"},
		Description: "initial description",
	}
	createObjectDir(t, root, obj)

	obj.Tags = []string{"new"}
	obj.Description = "updated description"
	// The caller owns UpdatedAt: the adapter must persist the supplied value
	// instead of stamping its own, so a transfer can publish the source
	// timestamp and both sides compare equal afterwards.
	callerStamp := now.Add(2 * time.Hour)
	obj.UpdatedAt = callerStamp
	if err := adapter.Update(ctx, obj); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	got, err := adapter.Get(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("Get after update failed: %v", err)
	}
	if len(got.Tags) != 1 || got.Tags[0] != "old" {
		t.Fatalf("metadata update changed independent tags: %v", got.Tags)
	}
	if got.Description != "updated description" {
		t.Fatalf("description not updated: got %q, want %q", got.Description, "updated description")
	}
	if !got.UpdatedAt.Equal(callerStamp) {
		t.Fatalf("UpdatedAt = %v, want the caller value %v", got.UpdatedAt, callerStamp)
	}
}

func TestMetadataAdapterDescriptionRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	name := "desc-roundtrip"
	now := time.Now().Truncate(time.Second)
	objectPath, _ := BuildObjectPath(now, nil, name)
	obj := &models.Object{
		ID:          models.ObjectID(name),
		Name:        name,
		Path:        objectPath,
		Status:      models.ObjectStatusActive,
		CreatedAt:   now,
		UpdatedAt:   now,
		Description: "round-trip description",
	}
	createObjectDir(t, root, obj)

	got, err := adapter.Get(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got.Description != obj.Description {
		t.Fatalf("description round-trip mismatch: got %q, want %q", got.Description, obj.Description)
	}

	obj.Description = ""
	if err := adapter.Update(ctx, obj); err != nil {
		t.Fatalf("Update clearing description failed: %v", err)
	}

	got, err = adapter.Get(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("Get after clear failed: %v", err)
	}
	if got.Description != "" {
		t.Fatalf("description should be empty after update, got %q", got.Description)
	}
}

func TestMetadataAdapterSoftDeleteLifecycle(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	name := "delete-me"
	now := time.Now()
	objectPath, _ := BuildObjectPath(now, nil, name)
	obj := &models.Object{
		ID:        models.ObjectID(name),
		Name:      name,
		Path:      objectPath,
		Status:    models.ObjectStatusActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	createObjectDir(t, root, obj)

	if err := adapter.Delete(ctx, obj.ID); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}

	_, err := adapter.Get(ctx, obj.ID, false)
	if !errors.Is(err, apperrors.ErrObjectNotFound) {
		t.Fatalf("expected hidden after delete, got %v", err)
	}

	got, err := adapter.Get(ctx, obj.ID, true)
	if err != nil {
		t.Fatalf("Get with includeDeleted failed: %v", err)
	}
	if got.Status != models.ObjectStatusDeleted {
		t.Fatalf("expected deleted status, got %q", got.Status)
	}
	if got.DeletedAt == nil {
		t.Fatal("DeletedAt not set")
	}

	// Finalize delete.
	if err := adapter.FinalizeDelete(ctx, obj.ID); err != nil {
		t.Fatalf("FinalizeDelete failed: %v", err)
	}
	got, err = adapter.Get(ctx, obj.ID, true)
	if err != nil {
		t.Fatalf("Get after finalize failed: %v", err)
	}
	if got.Status != models.ObjectStatusCeased {
		t.Fatalf("expected ceased status, got %q", got.Status)
	}
	if got.CeasedAt == nil {
		t.Fatal("CeasedAt not set")
	}

	// Delete on non-active should fail.
	if err := adapter.Delete(ctx, obj.ID); err == nil {
		t.Fatal("expected error deleting non-active object")
	}
}

func TestMetadataAdapterFinalizeDeleteRejectsNonDeleted(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	name := "active"
	now := time.Now()
	objectPath, _ := BuildObjectPath(now, nil, name)
	obj := &models.Object{
		ID:        models.ObjectID(name),
		Name:      name,
		Path:      objectPath,
		Status:    models.ObjectStatusActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	createObjectDir(t, root, obj)

	err := adapter.FinalizeDelete(ctx, obj.ID)
	if err == nil {
		t.Fatal("expected error finalizing active object")
	}
	if !errors.Is(err, apperrors.ErrObjectNotActive) {
		t.Fatalf("expected ErrObjectNotActive, got %v", err)
	}
}

func TestMetadataAdapterList(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	now := time.Now()
	create := func(name string, tags []string, status models.ObjectStatus) {
		objectPath, _ := BuildObjectPath(now, nil, name)
		obj := &models.Object{
			ID:        models.ObjectID(name),
			Name:      name,
			Path:      objectPath,
			Status:    status,
			CreatedAt: now,
			UpdatedAt: now,
			Tags:      tags,
		}
		createObjectDir(t, root, obj)
	}

	create("alpha", []string{"shared", "alpha-tag"}, models.ObjectStatusActive)
	create("beta", []string{"shared", "beta-tag"}, models.ObjectStatusActive)
	create("gamma", []string{"other"}, models.ObjectStatusActive)
	create("deleted", []string{"shared"}, models.ObjectStatusDeleted)

	// Default list returns active objects sorted by CreatedAt desc.
	all, err := adapter.List(ctx, models.ListOptions{})
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	if len(all) != 3 {
		t.Fatalf("expected 3 active objects, got %d", len(all))
	}

	// Tag filter.
	filtered, err := adapter.List(ctx, models.ListOptions{Tags: []string{"shared"}})
	if err != nil {
		t.Fatalf("List with tags failed: %v", err)
	}
	if len(filtered) != 2 {
		t.Fatalf("expected 2 objects with shared tag, got %d", len(filtered))
	}

	filtered, err = adapter.List(ctx, models.ListOptions{Tags: []string{"shared", "alpha-tag"}})
	if err != nil {
		t.Fatalf("List with multiple tags failed: %v", err)
	}
	if len(filtered) != 1 || filtered[0].Name != "alpha" {
		t.Fatalf("expected only alpha, got %v", filtered)
	}

	// Pagination.
	page, err := adapter.List(ctx, models.ListOptions{Offset: 1, Limit: 1})
	if err != nil {
		t.Fatalf("List pagination failed: %v", err)
	}
	if len(page) != 1 {
		t.Fatalf("expected 1 object for offset=1 limit=1, got %d", len(page))
	}

	// Include deleted.
	withDeleted, err := adapter.List(ctx, models.ListOptions{IncludeDeleted: true})
	if err != nil {
		t.Fatalf("List includeDeleted failed: %v", err)
	}
	if len(withDeleted) != 4 {
		t.Fatalf("expected 4 objects including deleted, got %d", len(withDeleted))
	}
}

func TestMetadataAdapterSearch(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	now := time.Now()
	create := func(name string, tags []string, status models.ObjectStatus) {
		objectPath, _ := BuildObjectPath(now, nil, name)
		obj := &models.Object{
			ID:        models.ObjectID(name),
			Name:      name,
			Path:      objectPath,
			Status:    status,
			CreatedAt: now,
			UpdatedAt: now,
			Tags:      tags,
		}
		createObjectDir(t, root, obj)
	}

	create("hello-world", []string{"greeting"}, models.ObjectStatusActive)
	create("goodbye", []string{"world-news"}, models.ObjectStatusActive)
	create("hidden", []string{"world"}, models.ObjectStatusDeleted)

	// Name match.
	results, err := adapter.Search(ctx, []string{"hello"}, models.ListOptions{})
	if err != nil {
		t.Fatalf("Search failed: %v", err)
	}
	if len(results) != 1 || results[0].Name != "hello-world" {
		t.Fatalf("expected hello-world, got %v", results)
	}

	// Tag match.
	results, err = adapter.Search(ctx, []string{"world-news"}, models.ListOptions{})
	if err != nil {
		t.Fatalf("Search tag failed: %v", err)
	}
	if len(results) != 1 || results[0].Name != "goodbye" {
		t.Fatalf("expected goodbye, got %v", results)
	}

	// OR terms.
	results, err = adapter.Search(ctx, []string{"hello", "goodbye"}, models.ListOptions{})
	if err != nil {
		t.Fatalf("Search OR failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results for OR, got %d", len(results))
	}

	// Case-insensitive.
	results, err = adapter.Search(ctx, []string{"HELLO"}, models.ListOptions{})
	if err != nil {
		t.Fatalf("Search case-insensitive failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result for HELLO, got %d", len(results))
	}

	// Include deleted.
	results, err = adapter.Search(ctx, []string{"world"}, models.ListOptions{IncludeDeleted: true})
	if err != nil {
		t.Fatalf("Search includeDeleted failed: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 results including deleted, got %d", len(results))
	}

	// Pagination.
	results, err = adapter.Search(ctx, []string{"world"}, models.ListOptions{IncludeDeleted: true, Offset: 1, Limit: 1})
	if err != nil {
		t.Fatalf("Search pagination failed: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected 1 result for offset=1 limit=1, got %d", len(results))
	}
}

func TestMetadataAdapterSearchByClassifyPath(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	now := time.Now()
	create := func(name string, classify []string, status models.ObjectStatus) {
		objectPath, _ := BuildObjectPath(now, classify, name)
		obj := &models.Object{
			ID:        models.ObjectID(name),
			Name:      name,
			Path:      objectPath,
			Status:    status,
			CreatedAt: now,
			UpdatedAt: now,
		}
		createObjectDir(t, root, obj)
	}

	create("work-note", []string{"work", "reports"}, models.ObjectStatusActive)
	create("personal-note", []string{"personal", "reports"}, models.ObjectStatusActive)
	create("untagged", nil, models.ObjectStatusActive)

	// Classify path match.
	results, err := adapter.Search(ctx, []string{"work"}, models.ListOptions{})
	if err != nil {
		t.Fatalf("Search by classify path failed: %v", err)
	}
	if len(results) != 1 || results[0].Name != "work-note" {
		t.Fatalf("expected work-note, got %v", results)
	}

	// Deeper classify path match shared by two objects.
	results, err = adapter.Search(ctx, []string{"reports"}, models.ListOptions{})
	if err != nil {
		t.Fatalf("Search by deeper classify path failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results for reports, got %d", len(results))
	}

	// Classify path combined with name via OR.
	results, err = adapter.Search(ctx, []string{"untagged", "personal"}, models.ListOptions{})
	if err != nil {
		t.Fatalf("Search OR by name and classify path failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results for OR search, got %d", len(results))
	}
}

func TestMetadataAdapterListSortByTimePath(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	if err := adapter.Init(ctx); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	createWithTime := func(name string, created time.Time) {
		path, err := BuildObjectPath(created, nil, name)
		if err != nil {
			t.Fatalf("build object path: %v", err)
		}
		obj := &models.Object{
			ID:            models.ObjectID(name),
			Name:          name,
			Path:          path,
			Tags:          nil,
			Status:        models.ObjectStatusActive,
			SchemaVersion: 1,
			CreatedAt:     created,
			UpdatedAt:     created,
			DataRef:       path,
		}
		createObjectDir(t, root, obj)
	}

	old := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)
	mid := time.Date(2026, 6, 15, 12, 0, 0, 0, time.Local)
	new := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)

	createWithTime("old-obj", old)
	createWithTime("mid-obj", mid)
	createWithTime("new-obj", new)

	// Default sort is descending (newest first).
	results, err := adapter.List(ctx, models.ListOptions{})
	if err != nil {
		t.Fatalf("List default sort failed: %v", err)
	}
	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %d", len(results))
	}
	want := []string{"new-obj", "mid-obj", "old-obj"}
	for i, name := range want {
		if string(results[i].Name) != name {
			t.Fatalf("default desc order: position %d expected %s, got %s", i, name, results[i].Name)
		}
	}

	// Explicit ascending.
	results, err = adapter.List(ctx, models.ListOptions{Sort: "time:asc"})
	if err != nil {
		t.Fatalf("List asc sort failed: %v", err)
	}
	want = []string{"old-obj", "mid-obj", "new-obj"}
	for i, name := range want {
		if string(results[i].Name) != name {
			t.Fatalf("asc order: position %d expected %s, got %s", i, name, results[i].Name)
		}
	}

	// Explicit descending.
	results, err = adapter.List(ctx, models.ListOptions{Sort: "time:desc"})
	if err != nil {
		t.Fatalf("List desc sort failed: %v", err)
	}
	want = []string{"new-obj", "mid-obj", "old-obj"}
	for i, name := range want {
		if string(results[i].Name) != name {
			t.Fatalf("explicit desc order: position %d expected %s, got %s", i, name, results[i].Name)
		}
	}
}

func TestMetadataAdapterSearchSortByTimePath(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	if err := adapter.Init(ctx); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	createWithTime := func(name string, created time.Time) {
		path, err := BuildObjectPath(created, nil, name)
		if err != nil {
			t.Fatalf("build object path: %v", err)
		}
		obj := &models.Object{
			ID:            models.ObjectID(name),
			Name:          name,
			Path:          path,
			Tags:          []string{"report"},
			Status:        models.ObjectStatusActive,
			SchemaVersion: 1,
			CreatedAt:     created,
			UpdatedAt:     created,
			DataRef:       path,
		}
		createObjectDir(t, root, obj)
	}

	old := time.Date(2026, 1, 1, 12, 0, 0, 0, time.Local)
	new := time.Date(2026, 12, 31, 12, 0, 0, 0, time.Local)

	createWithTime("old-report", old)
	createWithTime("new-report", new)

	results, err := adapter.Search(ctx, []string{"report"}, models.ListOptions{})
	if err != nil {
		t.Fatalf("Search default sort failed: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if results[0].Name != "new-report" || results[1].Name != "old-report" {
		t.Fatalf("expected new-report, old-report, got %v", results)
	}

	results, err = adapter.Search(ctx, []string{"report"}, models.ListOptions{Sort: "time:asc"})
	if err != nil {
		t.Fatalf("Search asc sort failed: %v", err)
	}
	if results[0].Name != "old-report" || results[1].Name != "new-report" {
		t.Fatalf("expected old-report, new-report, got %v", results)
	}
}
func TestMetadataAdapterAddAndRemoveTag(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	name := "tagged"
	now := time.Now()
	objectPath, _ := BuildObjectPath(now, []string{"classify"}, name)
	obj := &models.Object{
		ID:        models.ObjectID(name),
		Name:      name,
		Path:      objectPath,
		Status:    models.ObjectStatusActive,
		CreatedAt: now,
		UpdatedAt: now,
		Tags:      []string{},
	}
	createObjectDir(t, root, obj)

	if err := adapter.AddTag(ctx, obj.ID, "own"); err != nil {
		t.Fatalf("AddTag failed: %v", err)
	}

	got, err := adapter.Get(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("Get after add failed: %v", err)
	}
	if !hasAllTags(got.Tags, []string{"own"}) {
		t.Fatalf("expected own tag, got %v", got.Tags)
	}

	// Adding duplicate should be no-op.
	if err := adapter.AddTag(ctx, obj.ID, "own"); err != nil {
		t.Fatalf("AddTag duplicate failed: %v", err)
	}
	got, err = adapter.Get(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("Get after duplicate add failed: %v", err)
	}
	if len(got.Tags) != 1 {
		t.Fatalf("expected exactly one tag, got %v", got.Tags)
	}

	// Tags have a separate disk authority, not a JSON field.
	layout, err := NewStoreLayout(root)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := layout.ObjectMetaPath(obj.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(meta, "tags")); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(meta, "metadata.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		t.Fatal(err)
	}
	for key := range fields {
		if key == "Tags" || key == "tags" {
			t.Fatal("disk metadata duplicates tag authority")
		}
	}

	// Remove own tag.
	if err := adapter.RemoveTag(ctx, obj.ID, "own"); err != nil {
		t.Fatalf("RemoveTag failed: %v", err)
	}
	got, err = adapter.Get(ctx, obj.ID, false)
	if err != nil {
		t.Fatalf("Get after remove failed: %v", err)
	}
	if hasAllTags(got.Tags, []string{"own"}) {
		t.Fatalf("own tag should be removed, got %v", got.Tags)
	}

	// Remove missing tag should fail.
	if err := adapter.RemoveTag(ctx, obj.ID, "missing"); err == nil {
		t.Fatal("expected error removing missing tag")
	} else if !errors.Is(err, apperrors.ErrTagNotFound) {
		t.Fatalf("expected ErrTagNotFound, got %v", err)
	}
}

func TestMetadataAdapterRestore(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	now := time.Now()
	create := func(name string, status models.ObjectStatus) {
		objectPath, _ := BuildObjectPath(now, nil, name)
		obj := &models.Object{
			ID:        models.ObjectID(name),
			Name:      name,
			Path:      objectPath,
			Status:    status,
			CreatedAt: now,
			UpdatedAt: now,
		}
		createObjectDir(t, root, obj)
	}

	create("deleted-one", models.ObjectStatusDeleted)
	create("active-one", models.ObjectStatusActive)
	create("ceased-one", models.ObjectStatusCeased)

	if err := adapter.Restore(ctx, models.ObjectID("deleted-one")); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	restored, err := adapter.Get(ctx, models.ObjectID("deleted-one"), false)
	if err != nil {
		t.Fatalf("Get restored object failed: %v", err)
	}
	if restored.Status != models.ObjectStatusActive {
		t.Fatalf("expected active status, got %v", restored.Status)
	}

	if err := adapter.Restore(ctx, models.ObjectID("active-one")); err == nil {
		t.Fatal("expected error restoring active object")
	}
	if err := adapter.Restore(ctx, models.ObjectID("ceased-one")); err == nil {
		t.Fatal("expected error restoring ceased object")
	}
}

func TestMetadataAdapterGCForce(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	now := time.Now()
	create := func(name string, status models.ObjectStatus, ceasedAt *time.Time) {
		objectPath, _ := BuildObjectPath(now, nil, name)
		obj := &models.Object{
			ID:        models.ObjectID(name),
			Name:      name,
			Path:      objectPath,
			Status:    status,
			CreatedAt: now,
			UpdatedAt: now,
			CeasedAt:  ceasedAt,
		}
		createObjectDir(t, root, obj)
	}

	recent := now.Add(-1 * time.Hour)
	create("recent-ceased", models.ObjectStatusCeased, &recent)

	// Default GC should skip recent ceased object.
	candidates, err := adapter.GC(ctx, 24*time.Hour, false)
	if err != nil {
		t.Fatalf("GC failed: %v", err)
	}
	if len(candidates) != 0 {
		t.Fatalf("expected no candidates with retention, got %v", candidates)
	}

	// Force GC should include recent ceased object.
	candidates, err = adapter.GC(ctx, 24*time.Hour, true)
	if err != nil {
		t.Fatalf("GC force failed: %v", err)
	}
	if len(candidates) != 1 || candidates[0].Name != "recent-ceased" {
		t.Fatalf("expected recent-ceased with force, got %v", candidates)
	}
}

func TestMetadataAdapterGC(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	now := time.Now()
	create := func(name string, status models.ObjectStatus, ceasedAt *time.Time) {
		objectPath, _ := BuildObjectPath(now, nil, name)
		obj := &models.Object{
			ID:        models.ObjectID(name),
			Name:      name,
			Path:      objectPath,
			Status:    status,
			CreatedAt: now,
			UpdatedAt: now,
			CeasedAt:  ceasedAt,
		}
		createObjectDir(t, root, obj)
	}

	old := now.Add(-48 * time.Hour)
	recent := now.Add(-1 * time.Hour)
	create("expired", models.ObjectStatusCeased, &old)
	create("recent", models.ObjectStatusCeased, &recent)
	create("active", models.ObjectStatusActive, nil)

	candidates, err := adapter.GC(ctx, 24*time.Hour, false)
	if err != nil {
		t.Fatalf("GC failed: %v", err)
	}
	if len(candidates) != 1 || candidates[0].Name != "expired" {
		t.Fatalf("expected only expired, got %v", candidates)
	}
}

func TestMetadataAdapterScanObjectsBoundary(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	_ = adapter.Init(ctx)
	defer adapter.Close()

	now := time.Now()
	objectPath, _ := BuildObjectPath(now, nil, "parent")

	obj := &models.Object{
		ID:        models.ObjectID("parent"),
		Name:      "parent",
		Path:      objectPath,
		Status:    models.ObjectStatusActive,
		CreatedAt: now,
		UpdatedAt: now,
	}
	objectDir := createObjectDir(t, root, obj)

	// Nested object.md inside parent should not create a second object.
	nested := filepath.Join(objectDir, "nested")
	_ = os.MkdirAll(nested, 0o755)
	_ = os.WriteFile(filepath.Join(nested, "nested.md"), []byte("# nested"), 0o644)

	objects, err := adapter.scanObjects(ctx, false)
	if err != nil {
		t.Fatalf("scanObjects failed: %v", err)
	}
	if len(objects) != 1 {
		t.Fatalf("expected 1 object, got %d", len(objects))
	}
	if objects[0].Name != "parent" {
		t.Fatalf("expected parent object, got %q", objects[0].Name)
	}
}

func TestMetadataAdapterPurgeRemovesCeasedObject(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	if err := adapter.Init(ctx); err != nil {
		t.Fatalf("init adapter: %v", err)
	}
	defer adapter.Close()

	name := "purge-me"
	id := models.ObjectID(name)
	now := time.Now()
	objectPath, err := BuildObjectPath(now, nil, name)
	if err != nil {
		t.Fatalf("build object path: %v", err)
	}
	objectDir := filepath.Join(root, objectPath)
	if err := os.MkdirAll(objectDir, 0o755); err != nil {
		t.Fatalf("create object dir: %v", err)
	}

	obj := models.Object{
		ID:            id,
		Name:          name,
		Path:          objectPath,
		Status:        models.ObjectStatusCeased,
		SchemaVersion: models.CurrentSchemaVersion,
		CreatedAt:     now,
		UpdatedAt:     now,
		DataRef:       objectPath,
	}
	createObjectDir(t, root, &obj)
	layout, err := NewStoreLayout(root)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := layout.ObjectMetaPath(id)
	if err != nil {
		t.Fatal(err)
	}
	if err := WriteStat(meta, &models.ObjectStat{SchemaVersion: models.ObjectStatSchemaVersion, ReadCount: 2}); err != nil {
		t.Fatal(err)
	}

	if err := adapter.Purge(ctx, id); err != nil {
		t.Fatalf("purge ceased object: %v", err)
	}

	if _, err := os.Stat(StatFilePath(meta)); !os.IsNotExist(err) {
		t.Fatalf("expected stat file to be removed, got err=%v", err)
	}
	if _, err := os.Stat(meta); !os.IsNotExist(err) {
		t.Fatalf("metadata leaf remains: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "object", filepath.FromSlash(objectPath), name+".md")); err != nil {
		t.Fatalf("metadata purge touched payload: %v", err)
	}
}

func TestMetadataAdapterPurgeRejectsNonCeased(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	adapter := NewMetadataAdapter(root)
	if err := adapter.Init(ctx); err != nil {
		t.Fatalf("init adapter: %v", err)
	}
	defer adapter.Close()

	name := "active-object"
	id := models.ObjectID(name)
	now := time.Now()
	objectPath, err := BuildObjectPath(now, nil, name)
	if err != nil {
		t.Fatalf("build object path: %v", err)
	}
	objectDir := filepath.Join(root, objectPath)
	if err := os.MkdirAll(objectDir, 0o755); err != nil {
		t.Fatalf("create object dir: %v", err)
	}

	obj := models.Object{
		ID:            id,
		Name:          name,
		Path:          objectPath,
		Status:        models.ObjectStatusActive,
		SchemaVersion: models.CurrentSchemaVersion,
		CreatedAt:     now,
		UpdatedAt:     now,
		DataRef:       objectPath,
	}
	createObjectDir(t, root, &obj)

	if err := adapter.Purge(ctx, id); err == nil {
		t.Fatal("expected error purging active object, got nil")
	}
}
