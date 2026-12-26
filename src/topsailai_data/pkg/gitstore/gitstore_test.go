package gitstore

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestEnsureInitializesFreshStoreAndInstallsRules(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if repo.Root != root || repo.TopLevel != root {
		t.Fatalf("repository = %#v, want root %q", repo, root)
	}
	if info, err := os.Stat(filepath.Join(root, ".git")); err != nil || !info.IsDir() {
		t.Fatalf("fresh store .git missing: %v", err)
	}
	ignore, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"/.topsailai-data-namespace.lock", "/meta/**/lock", "/meta/**/stat.lock", "/meta/**/stat.json", "/.env", "/.env.*", "/object/**/.topsailai-data-write-*"} {
		if !strings.Contains(string(ignore), rule) {
			t.Errorf(".gitignore missing %q: %s", rule, ignore)
		}
	}
}

func TestEnsureReusesContainingRepositoryWithoutNestedInit(t *testing.T) {
	parent := t.TempDir()
	runTestGit(t, parent, "init", "--quiet")
	root := filepath.Join(parent, "stores", "client")
	if err := os.MkdirAll(filepath.Join(root, "meta"), 0o755); err != nil {
		t.Fatal(err)
	}
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if repo.TopLevel != parent {
		t.Fatalf("top level = %q, want %q", repo.TopLevel, parent)
	}
	if _, err := os.Lstat(filepath.Join(root, ".git")); !os.IsNotExist(err) {
		t.Fatalf("nested .git exists: %v", err)
	}
}

func TestEnsureOwnSpaceCreatesRepositoryInsideContainingRepository(t *testing.T) {
	parent := t.TempDir()
	runTestGit(t, parent, "init", "--quiet")
	space := filepath.Join(parent, "spaces", "user-1")
	if err := os.MkdirAll(filepath.Join(space, "meta"), 0o755); err != nil {
		t.Fatal(err)
	}
	repo, err := Ensure(context.Background(), space, true)
	if err != nil {
		t.Fatal(err)
	}
	if repo.TopLevel != space {
		t.Fatalf("space top level = %q, want %q", repo.TopLevel, space)
	}
	if info, err := os.Stat(filepath.Join(space, ".git")); err != nil || !info.IsDir() {
		t.Fatalf("space .git missing: %v", err)
	}
}

func TestSnapshotTracksPayloadNamesButExcludesInternalPaths(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	meta := filepath.Join(root, "meta", "aa")
	payload := filepath.Join(root, "object", "demo")
	if err := os.MkdirAll(meta, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		filepath.Join(meta, "metadata.json"):                  "metadata",
		filepath.Join(meta, "tags"):                           "tag",
		filepath.Join(meta, "lock"):                           "runtime lock",
		filepath.Join(meta, "stat.lock"):                      "stat lock",
		filepath.Join(meta, "stat.json"):                      "stat",
		filepath.Join(root, ".topsailai-data-namespace.lock"): "namespace lock",
		filepath.Join(root, ".env"):                           "do not commit",
		filepath.Join(root, ".env.local"):                     "do not commit",
		filepath.Join(payload, ".env"):                        "payload environment file",
		filepath.Join(payload, "metadata.json"):               "payload metadata",
		filepath.Join(payload, "secret.lock"):                 "payload lock",
		filepath.Join(payload, "ordinary.tags"):               "payload tags",
	}
	for path, content := range files {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	tracked := strings.Fields(runTestGit(t, root, "ls-tree", "-r", "--name-only", "HEAD"))
	got := make(map[string]bool, len(tracked))
	for _, name := range tracked {
		got[name] = true
	}
	for _, name := range []string{".gitignore", "meta/aa/metadata.json", "meta/aa/tags", "object/demo/.env", "object/demo/metadata.json", "object/demo/secret.lock", "object/demo/ordinary.tags"} {
		if !got[name] {
			t.Errorf("tracked paths missing %q: %v", name, tracked)
		}
	}
	for _, name := range []string{".topsailai-data-namespace.lock", "meta/aa/lock", "meta/aa/stat.lock", "meta/aa/stat.json", ".env", ".env.local"} {
		if got[name] {
			t.Errorf("internal path %q was tracked", name)
		}
	}
}

func TestSnapshotDoesNotCommitOutsideStoreOrAlreadyTrackedSecrets(t *testing.T) {
	parent := t.TempDir()
	runTestGit(t, parent, "init", "--quiet")
	runTestGit(t, parent, "config", "user.name", "test")
	runTestGit(t, parent, "config", "user.email", "test@example.invalid")
	root := filepath.Join(parent, "store")
	if err := os.MkdirAll(filepath.Join(root, "meta", "aa"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "outside"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, parent, "add", "-A")
	runTestGit(t, parent, "commit", "--quiet", "-m", "base")
	if err := os.WriteFile(filepath.Join(root, ".env"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(parent, "outside"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "meta", "aa", "metadata.json"), []byte("metadata"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	show := runTestGit(t, parent, "show", "--format=", "--name-only", "HEAD")
	if strings.Contains(show, "outside") || strings.Contains(show, ".env") {
		t.Fatalf("snapshot included excluded change: %s", show)
	}
	if !strings.Contains(show, "store/meta/aa/metadata.json") {
		t.Fatalf("snapshot omitted store metadata: %s", show)
	}
}
func TestSnapshotPreservesStagedChangesOutsideSharedStore(t *testing.T) {
	parent := t.TempDir()
	runTestGit(t, parent, "init", "--quiet")
	runTestGit(t, parent, "config", "user.name", "test")
	runTestGit(t, parent, "config", "user.email", "test@example.invalid")
	root := filepath.Join(parent, "store")
	if err := os.MkdirAll(filepath.Join(root, "object"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "meta"), 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(parent, "outside")
	if err := os.WriteFile(outside, []byte("outside\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, parent, "add", "outside")
	if err := os.WriteFile(filepath.Join(root, "object", "note.md"), []byte("note\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "repository has staged changes") {
		t.Fatalf("snapshot error = %v, want shared repository staged changes refusal", err)
	}
	if got := runTestGit(t, parent, "diff", "--cached", "--name-only"); got != "outside\n" {
		t.Fatalf("staged paths = %q, want only outside", got)
	}
	if auditHeadExistsForGitstore(t, parent) {
		t.Fatal("snapshot committed pre-existing staged change outside store")
	}
}

func TestSnapshotPreservesExistingStagedStoreVersion(t *testing.T) {
	parent := t.TempDir()
	runTestGit(t, parent, "init", "--quiet")
	runTestGit(t, parent, "config", "user.name", "test")
	runTestGit(t, parent, "config", "user.email", "test@example.invalid")
	root := filepath.Join(parent, "store")
	if err := os.MkdirAll(filepath.Join(root, "object"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "meta"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "object", "note.md")
	if err := os.WriteFile(path, []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, parent, "add", "-A")
	runTestGit(t, parent, "commit", "--quiet", "-m", "base")
	if err := os.WriteFile(path, []byte("staged\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, parent, "add", "store/object/note.md")
	if err := os.WriteFile(path, []byte("working tree\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "staged changes") {
		t.Fatalf("snapshot error = %v, want staged changes refusal", err)
	}
	staged := runTestGit(t, parent, "show", ":store/object/note.md")
	if staged != "staged\n" {
		t.Fatalf("staged content = %q, want preserved staged version", staged)
	}
	if got := runTestGit(t, parent, "log", "-1", "--format=%s"); got != "base\n" {
		t.Fatalf("HEAD subject = %q, want base", got)
	}
}

func TestRepairMetadataPermissionsDoesNotChangePayload(t *testing.T) {
	root := newStoreRoot(t)
	meta := filepath.Join(root, "meta", "aa")
	payload := filepath.Join(root, "object", "demo")
	if err := os.MkdirAll(meta, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"metadata.json", "tags", "lock", "stat.lock", "stat.json"} {
		if err := os.WriteFile(filepath.Join(meta, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	payloadFile := filepath.Join(payload, "metadata.json")
	if err := os.WriteFile(payloadFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RepairMetadataPermissions(root); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"metadata.json", "tags", "lock", "stat.lock", "stat.json"} {
		info, err := os.Stat(filepath.Join(meta, name))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Errorf("%s mode = %v, error = %v", name, info.Mode().Perm(), err)
		}
	}
	info, err := os.Stat(payloadFile)
	if err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("payload mode = %v, error = %v", info.Mode().Perm(), err)
	}
}

func TestRunGitSetsCWDAndPassesC(t *testing.T) {
	root := t.TempDir()
	bin := t.TempDir()
	record := filepath.Join(t.TempDir(), "record")
	script := filepath.Join(bin, "git")
	content := "#!/bin/sh\nprintf '%s\\n' \"$PWD\" \"$@\" > \"$GITSTORE_RECORD\"\n"
	if err := os.WriteFile(script, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("GITSTORE_RECORD", record)
	if _, err := runGit(context.Background(), root, "status", "--short"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(record)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	want := []string{root, "-C", root, "status", "--short"}
	if strings.Join(lines, "|") != strings.Join(want, "|") {
		t.Fatalf("record = %q, want %q", lines, want)
	}
}

func newStoreRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"meta", "object"} {
		if err := os.Mkdir(filepath.Join(root, name), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("git %v exceeded deadline: %v", args, ctx.Err())
	}
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func auditHeadExistsForGitstore(t *testing.T, root string) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", root, "rev-parse", "--verify", "HEAD")
	cmd.Dir = root
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("git HEAD check exceeded deadline: %v", ctx.Err())
	}
	return err == nil
}
