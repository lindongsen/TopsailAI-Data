package gitstore

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/topsailai/topsailai_data/pkg/adapters"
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
	for _, rule := range []string{
		"/.topsailai-data-namespace.lock",
		"/meta/**/lock",
		"/meta/**/stat.lock",
		"/meta/**/stat.json",
		"/.env",
		"/.env.*",
		"/object/**/.topsailai-data-write-*",
		"/**/.metadata-*.tmp",
		"/**/.tags-*.tmp",
		"/**/.stat-*.tmp",
		"/**/.layout-marker-*.tmp",
		"/**/.topsailai-*",
	} {
		if !strings.Contains(string(ignore), rule) {
			t.Errorf(".gitignore missing %q: %s", rule, ignore)
		}
	}
}

func TestEnsureUpgradesExistingIgnoreBlockInPlace(t *testing.T) {
	root := newStoreRoot(t)
	old := "# user rule\n*.bak\n\n# topsailai-data managed audit exclusions\n/.env\n\n# trailing user rule\nkeep.txt\n"
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Ensure(context.Background(), root, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(root, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	if !strings.Contains(text, "/**/.metadata-*.tmp") {
		t.Fatalf("managed block was not upgraded: %s", text)
	}
	if !strings.Contains(text, "*.bak") || !strings.Contains(text, "keep.txt") {
		t.Fatalf("user rules were lost: %s", text)
	}
	if strings.Count(text, ignoreMarker) != 1 {
		t.Fatalf("managed block duplicated: %s", text)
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
func TestSnapshotIgnoresStagedChangesOutsideStore(t *testing.T) {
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
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatalf("snapshot error = %v, want success with staged work outside the store", err)
	}
	if got := runTestGit(t, parent, "diff", "--cached", "--name-only"); got != "outside\n" {
		t.Fatalf("staged paths = %q, want only outside", got)
	}
	show := runTestGit(t, parent, "show", "--format=", "--name-only", "HEAD")
	if strings.Contains(show, "outside") {
		t.Fatalf("snapshot committed staged change outside store: %s", show)
	}
	if !strings.Contains(show, "store/object/note.md") {
		t.Fatalf("snapshot omitted store change: %s", show)
	}
}

func TestSnapshotRefusesStagedStoreChanges(t *testing.T) {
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
	if err := repo.Snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "store has staged changes") {
		t.Fatalf("snapshot error = %v, want store staged changes refusal", err)
	}
	staged := runTestGit(t, parent, "show", ":store/object/note.md")
	if staged != "staged\n" {
		t.Fatalf("staged content = %q, want preserved staged version", staged)
	}
	if got := runTestGit(t, parent, "log", "-1", "--format=%s"); got != "base\n" {
		t.Fatalf("HEAD subject = %q, want base", got)
	}
}

func TestSnapshotExcludesTempFilesAndPayloadLocks(t *testing.T) {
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
		filepath.Join(meta, ".metadata-123.tmp"):          "half written metadata",
		filepath.Join(meta, ".tags-123.tmp"):              "half written tags",
		filepath.Join(meta, ".stat-123.tmp"):              "half written stat",
		filepath.Join(root, ".layout-marker-123.tmp"):     "half written marker",
		filepath.Join(payload, ".topsailai-file-write-1"): "half written payload",
		filepath.Join(payload, "demo.lock"):               "runtime payload lock",
		filepath.Join(payload, "note.md"):                 "payload note",
		filepath.Join(payload, "other.lock"):              "payload file named lock",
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
	for _, name := range []string{"object/demo/note.md", "object/demo/other.lock"} {
		if !got[name] {
			t.Errorf("tracked paths missing %q: %v", name, tracked)
		}
	}
	for _, name := range []string{
		"meta/aa/.metadata-123.tmp",
		"meta/aa/.tags-123.tmp",
		"meta/aa/.stat-123.tmp",
		".layout-marker-123.tmp",
		"object/demo/.topsailai-file-write-1",
		"object/demo/demo.lock",
	} {
		if got[name] {
			t.Errorf("runtime path %q was tracked", name)
		}
	}
}

func TestSnapshotDoesNotSweepConcurrentlyStagedStorePath(t *testing.T) {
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
	base := filepath.Join(root, "object", "base.md")
	if err := os.WriteFile(base, []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, parent, "add", "-A")
	runTestGit(t, parent, "commit", "--quiet", "-m", "base")

	// Another process stages a store path while the snapshot is about to run.
	foreign := filepath.Join(root, "object", "foreign.md")
	if err := os.WriteFile(foreign, []byte("foreign staged\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runTestGit(t, parent, "add", "store/object/foreign.md")
	if err := os.WriteFile(base, []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err == nil {
		t.Fatal("snapshot succeeded although the store had staged changes")
	}
	if got := runTestGit(t, parent, "show", ":store/object/foreign.md"); got != "foreign staged\n" {
		t.Fatalf("foreign staged content = %q, want preserved", got)
	}
}

func TestSnapshotCommitsUnbornRepository(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "object", "first.md"), []byte("first\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !auditHeadExistsForGitstore(t, root) {
		t.Fatal("snapshot did not create the first audit commit")
	}
	show := runTestGit(t, root, "show", "--format=", "--name-only", "HEAD")
	if !strings.Contains(show, "object/first.md") {
		t.Fatalf("first audit commit omitted store path: %s", show)
	}
}

// TestSnapshotRecordsConfiguredAuditAuthorName proves the audit commit carries
// the configured author name, and that an unset name keeps the default so the
// existing audit history stays unchanged.
func TestSnapshotRecordsConfiguredAuditAuthorName(t *testing.T) {
	cases := []struct {
		name   string
		author string
		want   string
	}{
		{name: "configured", author: "DawsonLin--topsailai-data", want: "DawsonLin--topsailai-data"},
		{name: "unset", author: "", want: DefaultAuthorName},
		{name: "blank", author: "   ", want: DefaultAuthorName},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := newStoreRoot(t)
			repo, err := EnsureWithAuthor(context.Background(), root, false, tc.author)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "object", "first.md"), []byte("first\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := repo.Snapshot(context.Background()); err != nil {
				t.Fatal(err)
			}
			got := strings.TrimSpace(runTestGit(t, root, "log", "--format=%an%x09%ae", "-1", "HEAD"))
			want := tc.want + "\t" + DefaultAuthorEmail
			if got != want {
				t.Fatalf("audit author = %q, want %q", got, want)
			}
		})
	}
}

func TestSnapshotLeavesSharedIndexCleanForCommittedPaths(t *testing.T) {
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
	if err := os.WriteFile(path, []byte("changed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := runTestGit(t, parent, "status", "--porcelain", "--", "store"); got != "" {
		t.Fatalf("store status after snapshot = %q, want clean", got)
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

// TestSnapshotTreatsEditedMovesAsRenames proves a folder move with small content
// edits is not counted as bulk deletion, even when repository configuration
// would otherwise disable rename detection for this many paths.
func TestSnapshotTreatsEditedMovesAsRenames(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(root, "object", "demo", "pending")
	done := filepath.Join(root, "object", "demo", "done")
	if err := os.MkdirAll(pending, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		name := filepath.Join(pending, fmt.Sprintf("entry-%02d.md", i))
		content := fmt.Sprintf("entry %02d\nshared content for rename similarity\n", i)
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatalf("initial snapshot: %v", err)
	}
	before := strings.TrimSpace(runTestGit(t, root, "rev-parse", "HEAD"))
	runTestGit(t, root, "config", "diff.renameLimit", "1")
	if err := os.MkdirAll(done, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		oldName := filepath.Join(pending, fmt.Sprintf("entry-%02d.md", i))
		newName := filepath.Join(done, fmt.Sprintf("entry-%02d.md", i))
		content, err := os.ReadFile(oldName)
		if err != nil {
			t.Fatal(err)
		}
		content = append(content, []byte("Evidence: verified\n")...)
		if err := os.WriteFile(newName, content, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(oldName); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatalf("renamed snapshot: %v", err)
	}
	after := strings.TrimSpace(runTestGit(t, root, "rev-parse", "HEAD"))
	if after == before {
		t.Fatal("renamed snapshot did not move HEAD")
	}
	show := runTestGit(t, root, "show", "--format=", "--name-status", "-M", "-l0", "HEAD")
	if renamed := strings.Count(show, "R0"); renamed != 12 {
		t.Fatalf("renamed files = %d, want 12:\n%s", renamed, show)
	}
	if strings.Contains(show, "D\t") {
		t.Fatalf("renamed snapshot recorded a deletion:\n%s", show)
	}
}

// TestSnapshotRefusesDestructiveBulkDeletion proves an audit snapshot does not
// legitimize a threshold-crossing deletion by moving HEAD.
func TestSnapshotRefusesDestructiveBulkDeletion(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(root, "object", "demo")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		name := filepath.Join(payload, fmt.Sprintf("file-%02d", i))
		if err := os.WriteFile(name, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatalf("initial snapshot: %v", err)
	}
	before := strings.TrimSpace(runTestGit(t, root, "rev-parse", "HEAD"))
	for i := 0; i < 20; i++ {
		name := filepath.Join(payload, fmt.Sprintf("file-%02d", i))
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	err = repo.Snapshot(context.Background())
	if err == nil || !strings.Contains(err.Error(), "candidate deletes 20 of") || !strings.Contains(err.Error(), "0 renames ignored") {
		t.Fatalf("Snapshot error = %v, want bulk deletion refusal with rename count", err)
	}
	after := strings.TrimSpace(runTestGit(t, root, "rev-parse", "HEAD"))
	if after != before {
		t.Fatalf("HEAD moved from %s to %s", before, after)
	}
}

// TestSnapshotRecordsAdmittedTransferDeletion proves a deletion that a transfer
// admission gate admitted is recorded instead of refused, so the store does not
// stay dirty and block every later transfer.
func TestSnapshotRecordsAdmittedTransferDeletion(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(root, "object", "demo")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 40; i++ {
		name := filepath.Join(payload, fmt.Sprintf("file-%02d", i))
		if err := os.WriteFile(name, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatalf("initial snapshot: %v", err)
	}
	before := strings.TrimSpace(runTestGit(t, root, "rev-parse", "HEAD"))
	for i := 0; i < 20; i++ {
		name := filepath.Join(payload, fmt.Sprintf("file-%02d", i))
		if err := os.Remove(name); err != nil {
			t.Fatal(err)
		}
	}
	ctx := adapters.WithAdmittedTransferDeletion(context.Background())
	if err := repo.Snapshot(ctx); err != nil {
		t.Fatalf("admitted deletion snapshot: %v", err)
	}
	after := strings.TrimSpace(runTestGit(t, root, "rev-parse", "HEAD"))
	if after == before {
		t.Fatal("admitted deletion did not move HEAD")
	}
	show := runTestGit(t, root, "show", "--format=", "--name-status", "HEAD")
	if !strings.Contains(show, "D\tobject/demo/file-00") {
		t.Fatalf("admitted deletion missing from snapshot: %s", show)
	}
}

// TestSnapshotAllowsSmallDeletion proves ordinary cleanup remains auditable.
func TestSnapshotAllowsSmallDeletion(t *testing.T) {
	root := newStoreRoot(t)
	repo, err := Ensure(context.Background(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	payload := filepath.Join(root, "object", "demo")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 12; i++ {
		name := filepath.Join(payload, fmt.Sprintf("file-%02d", i))
		if err := os.WriteFile(name, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(payload, "file-00")); err != nil {
		t.Fatal(err)
	}
	if err := repo.Snapshot(context.Background()); err != nil {
		t.Fatalf("small deletion snapshot: %v", err)
	}
	show := runTestGit(t, root, "show", "--format=", "--name-status", "HEAD")
	if !strings.Contains(show, "D\tobject/demo/file-00") {
		t.Fatalf("small deletion missing from snapshot: %s", show)
	}
}
