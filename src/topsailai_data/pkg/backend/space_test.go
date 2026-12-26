package backend

import (
	"archive/tar"
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
)

func TestValidateSpaceID(t *testing.T) {
	valid := []string{
		"a",
		"alice",
		"user_1",
		"a.b-c",
		"123",
		strings.Repeat("a", SpaceIDMaxLen),
	}
	for _, id := range valid {
		if !ValidateSpaceID(id) {
			t.Errorf("expected %q to be valid", id)
		}
	}

	invalid := []string{
		"",
		strings.Repeat("a", SpaceIDMaxLen+1),
		"Alice",
		"user name",
		"user/name",
		`user\name`,
		".",
		"..",
		"a..b",
		"../etc",
		"user@host",
		"用户",
		"space id",
	}
	for _, id := range invalid {
		if ValidateSpaceID(id) {
			t.Errorf("expected %q to be invalid", id)
		}
	}
}

func newSpaceTestConfig(t *testing.T) *config.Config {
	t.Helper()
	return &config.Config{
		Root:                t.TempDir(),
		MetadataAdapter:     "local",
		ActualDataAdapter:   "local",
		CeasedRetentionDays: 30,
		LogLevel:            "INFO",
		TrackStat:           true,
		StatFlush:           config.DefaultStatFlush,
		AdapterConfig:       map[string]string{},
	}
}

func spaceTarBytes(filename string, content []byte) []byte {
	buf := &bytes.Buffer{}
	tw := tar.NewWriter(buf)
	_ = tw.WriteHeader(&tar.Header{Name: filename, Mode: 0o644, Size: int64(len(content))})
	_, _ = tw.Write(content)
	_ = tw.Close()
	return buf.Bytes()
}

func spaceMarkdownData(name, description string) *bytes.Reader {
	content := fmt.Sprintf("---\ndescription: %s\n---\n\n# %s\n", description, name)
	return bytes.NewReader(spaceTarBytes(name+".md", []byte(content)))
}

func TestSpaceFactory_ResolveCreatesRootedBackend(t *testing.T) {
	cfg := newSpaceTestConfig(t)
	factory := NewSpaceFactory(cfg)
	defer func() { _ = factory.Close() }()

	b, err := factory.Resolve("alice")
	if err != nil {
		t.Fatalf("resolve alice: %v", err)
	}

	wantRoot := filepath.Join(cfg.Root, "spaces", "alice")
	if b.Root() != wantRoot {
		t.Errorf("space root = %q, want %q", b.Root(), wantRoot)
	}

	// The space store directories are created on first resolve. Automatic Git
	// audit is off by default, so no repository is created inside the space.
	for _, sub := range []string{"object", "meta"} {
		if _, err := os.Stat(filepath.Join(wantRoot, sub)); err != nil {
			t.Errorf("expected %s directory to exist: %v", sub, err)
		}
	}
	if _, err := os.Lstat(filepath.Join(wantRoot, ".git")); !os.IsNotExist(err) {
		t.Errorf("space created a Git repository although auto-commit is off: %v", err)
	}
}

func TestSpaceFactory_ResolveCreatesSpaceRepositoryWhenAutoCommitEnabled(t *testing.T) {
	cfg := newSpaceTestConfig(t)
	cfg.GitAuditAutoCommit = true
	factory := NewSpaceFactory(cfg)
	defer func() { _ = factory.Close() }()

	if _, err := factory.Resolve("alice"); err != nil {
		t.Fatalf("resolve alice: %v", err)
	}
	wantRoot := filepath.Join(cfg.Root, "spaces", "alice")
	if info, err := os.Stat(filepath.Join(wantRoot, ".git")); err != nil || !info.IsDir() {
		t.Fatalf("space Git repository missing with auto-commit enabled: %v", err)
	}
}

func TestSpaceFactory_CachesBackend(t *testing.T) {
	cfg := newSpaceTestConfig(t)
	factory := NewSpaceFactory(cfg)
	defer func() { _ = factory.Close() }()

	first, err := factory.Resolve("alice")
	if err != nil {
		t.Fatalf("resolve alice: %v", err)
	}
	second, err := factory.Resolve("alice")
	if err != nil {
		t.Fatalf("resolve alice again: %v", err)
	}
	if first != second {
		t.Error("expected the same cached backend for the same space id")
	}
}

func TestSpaceFactory_RejectsInvalidID(t *testing.T) {
	cfg := newSpaceTestConfig(t)
	factory := NewSpaceFactory(cfg)
	defer func() { _ = factory.Close() }()

	for _, id := range []string{"", "../etc", "a/b", "Alice", "."} {
		if _, err := factory.Resolve(id); err == nil {
			t.Errorf("expected error for invalid space id %q", id)
		}
	}
}

func TestSpaceFactory_SpacesAreIsolated(t *testing.T) {
	cfg := newSpaceTestConfig(t)
	factory := NewSpaceFactory(cfg)
	defer func() { _ = factory.Close() }()

	alice, err := factory.Resolve("alice")
	if err != nil {
		t.Fatalf("resolve alice: %v", err)
	}
	bob, err := factory.Resolve("bob")
	if err != nil {
		t.Fatalf("resolve bob: %v", err)
	}

	ctx := context.Background()
	if _, err := alice.CreateObject(ctx, "secret", manager.CreateObjectOptions{
		Data: spaceMarkdownData("secret", "alice secret"),
	}); err != nil {
		t.Fatalf("create in alice: %v", err)
	}

	aliceList, err := alice.ListObjects(ctx, models.ListOptions{})
	if err != nil {
		t.Fatalf("list alice: %v", err)
	}
	if len(aliceList) != 1 || aliceList[0].Name != "secret" {
		t.Errorf("alice list = %+v, want one object named secret", aliceList)
	}

	bobList, err := bob.ListObjects(ctx, models.ListOptions{})
	if err != nil {
		t.Fatalf("list bob: %v", err)
	}
	if len(bobList) != 0 {
		t.Errorf("bob list = %+v, want empty (spaces must be isolated)", bobList)
	}
}

func TestSpaceFactory_CloseReleasesManagers(t *testing.T) {
	cfg := newSpaceTestConfig(t)
	factory := NewSpaceFactory(cfg)

	if _, err := factory.Resolve("alice"); err != nil {
		t.Fatalf("resolve alice: %v", err)
	}
	if _, err := factory.Resolve("bob"); err != nil {
		t.Fatalf("resolve bob: %v", err)
	}
	if err := factory.Close(); err != nil {
		t.Errorf("close: %v", err)
	}
}
