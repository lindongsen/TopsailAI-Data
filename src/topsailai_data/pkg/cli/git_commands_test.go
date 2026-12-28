package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/gitstore"
	"github.com/topsailai/topsailai_data/pkg/manager"
)

func setupGitCommand(t *testing.T) (backend.Backend, string, context.Context) {
	t.Helper()
	mgr, root, ctx := setupManager(t)
	if _, err := gitstore.Ensure(ctx, root, false); err != nil {
		t.Fatal(err)
	}
	return backend.NewLocalBackend(mgr), root, ctx
}

func runGitCaptured(t *testing.T, ctx context.Context, b backend.Backend, args ...string) (string, error) {
	t.Helper()
	var runErr error
	out := captureStdout(t, func() { runErr = runGit(ctx, b, args) })
	return out, runErr
}

func TestGitCommandCommitLogStatusDiffShowTreeAndCat(t *testing.T) {
	b, root, ctx := setupGitCommand(t)
	payload := filepath.Join(root, "object", "demo")
	if err := os.MkdirAll(payload, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(payload, "demo.md"), []byte("first\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	commitOut, err := runGitCaptured(t, ctx, b, "commit", "-m", "create demo", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var commit gitstore.CommitResult
	if err := json.Unmarshal([]byte(commitOut), &commit); err != nil {
		t.Fatalf("decode commit %q: %v", commitOut, err)
	}
	if !commit.Created || commit.Hash == "" || commit.Message != "create demo" {
		t.Fatalf("commit = %#v", commit)
	}

	logOut, err := runGitCaptured(t, ctx, b, "log", "--limit", "1", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var log []gitstore.CommitInfo
	if err := json.Unmarshal([]byte(logOut), &log); err != nil || len(log) != 1 || log[0].Hash != commit.Hash {
		t.Fatalf("log = %q, %#v, %v", logOut, log, err)
	}

	if err := os.WriteFile(filepath.Join(payload, "demo.md"), []byte("second\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	statusOut, err := runGitCaptured(t, ctx, b, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var status []gitstore.StatusEntry
	if err := json.Unmarshal([]byte(statusOut), &status); err != nil || len(status) != 1 || status[0].Path != "object/demo/demo.md" {
		t.Fatalf("status = %q, %#v, %v", statusOut, status, err)
	}
	diffOut, err := runGitCaptured(t, ctx, b, "diff", "HEAD", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var diff []gitstore.DiffEntry
	if err := json.Unmarshal([]byte(diffOut), &diff); err != nil || len(diff) != 1 || diff[0].Path != "object/demo/demo.md" {
		t.Fatalf("diff = %q, %#v, %v", diffOut, diff, err)
	}

	showOut, err := runGitCaptured(t, ctx, b, "show", commit.Hash, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var detail gitstore.CommitDetail
	if err := json.Unmarshal([]byte(showOut), &detail); err != nil || detail.Commit.Hash != commit.Hash || len(detail.Files) == 0 {
		t.Fatalf("show = %q, %#v, %v", showOut, detail, err)
	}
	treeOut, err := runGitCaptured(t, ctx, b, "tree", commit.Hash, "object/demo", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var tree []gitstore.TreeEntry
	if err := json.Unmarshal([]byte(treeOut), &tree); err != nil || len(tree) != 1 || tree[0].Path != "object/demo/demo.md" {
		t.Fatalf("tree = %q, %#v, %v", treeOut, tree, err)
	}
	catOut, err := runGitCaptured(t, ctx, b, "cat", commit.Hash, "object/demo/demo.md")
	if err != nil || catOut != "first\n" {
		t.Fatalf("cat = %q, %v", catOut, err)
	}
}

func TestGitCommitReportsNothingToCommit(t *testing.T) {
	b, root, ctx := setupGitCommand(t)
	if err := os.WriteFile(filepath.Join(root, "object", "x.md"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitCaptured(t, ctx, b, "commit", "-m", "first"); err != nil {
		t.Fatal(err)
	}
	out, err := runGitCaptured(t, ctx, b, "commit", "-m", "again")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "nothing to commit") {
		t.Fatalf("output = %q", out)
	}
	out, err = runGitCaptured(t, ctx, b, "commit", "-m", "again", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var result gitstore.CommitResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || result.Created || result.Message != "again" {
		t.Fatalf("JSON output = %q, %#v, %v", out, result, err)
	}
}

func TestGitCatReadsObjectAtCommit(t *testing.T) {
	b, _, ctx := setupGitCommand(t)
	archive := new(bytes.Buffer)
	tw := tar.NewWriter(archive)
	body := []byte("historical body\n")
	if err := tw.WriteHeader(&tar.Header{Name: "demo.md", Mode: 0o600, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CreateObject(ctx, "demo", manager.CreateObjectOptions{Description: "demo", Data: bytes.NewReader(archive.Bytes())}); err != nil {
		t.Fatal(err)
	}
	out, err := runGitCaptured(t, ctx, b, "commit", "-m", "create object", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var commit gitstore.CommitResult
	if err := json.Unmarshal([]byte(out), &commit); err != nil {
		t.Fatal(err)
	}
	catOut, err := runGitCaptured(t, ctx, b, "cat", commit.Hash, "--object", "demo")
	if err != nil || catOut != string(body) {
		t.Fatalf("cat object = %q, %v", catOut, err)
	}
}

func TestGitCatObjectRefusesPathsOutsideObject(t *testing.T) {
	b, _, ctx := setupGitCommand(t)
	archive := new(bytes.Buffer)
	tw := tar.NewWriter(archive)
	body := []byte("historical body\n")
	if err := tw.WriteHeader(&tar.Header{Name: "demo.md", Mode: 0o600, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := b.CreateObject(ctx, "demo", manager.CreateObjectOptions{Description: "demo", Data: bytes.NewReader(archive.Bytes())}); err != nil {
		t.Fatal(err)
	}
	out, err := runGitCaptured(t, ctx, b, "commit", "-m", "create object", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var commit gitstore.CommitResult
	if err := json.Unmarshal([]byte(out), &commit); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"../other.md", "notes/../../other.md", "/other.md"} {
		if _, err := runGitCaptured(t, ctx, b, "cat", commit.Hash, file, "--object", "demo"); err == nil || !strings.Contains(err.Error(), "object file path") {
			t.Fatalf("cat %q error = %v", file, err)
		}
	}
}

func TestGitCommandsRequireRepositoryAndMessage(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	b := backend.NewLocalBackend(mgr)
	if _, err := runGitCaptured(t, ctx, b, "log"); err == nil || !strings.Contains(err.Error(), "store has no Git repository") {
		t.Fatalf("log error = %v", err)
	}
	if _, err := runGitCaptured(t, ctx, b, "commit"); err == nil || !strings.Contains(err.Error(), "message") {
		t.Fatalf("commit error = %v", err)
	}
}

func TestGitCatRefusesBinaryStdoutAndWritesOut(t *testing.T) {
	b, root, ctx := setupGitCommand(t)
	binaryPath := filepath.Join(root, "object", "data.bin")
	if err := os.WriteFile(binaryPath, []byte{0, 1, 2}, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runGitCaptured(t, ctx, b, "commit", "-m", "binary", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var commit gitstore.CommitResult
	if err := json.Unmarshal([]byte(out), &commit); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitCaptured(t, ctx, b, "cat", commit.Hash, "object/data.bin"); err == nil || !strings.Contains(err.Error(), "binary content") {
		t.Fatalf("binary stdout error = %v", err)
	}
	dest := filepath.Join(t.TempDir(), "copy.bin")
	if _, err := runGitCaptured(t, ctx, b, "cat", commit.Hash, "object/data.bin", "--out", dest); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, []byte{0, 1, 2}) {
		t.Fatalf("out bytes = %v, %v", got, err)
	}
}

func TestGitHelpListsQueries(t *testing.T) {
	out, err := runGitCaptured(t, context.Background(), nil, "--help")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"commit", "log", "status", "diff", "show", "tree", "cat"} {
		if !strings.Contains(out, name) {
			t.Fatalf("help missing %q: %s", name, out)
		}
	}
	out, err = runGitCaptured(t, context.Background(), nil, "log", "--help")
	if err != nil || !strings.Contains(out, "Usage: topsailai-data git log") {
		t.Fatalf("log help = %q, %v", out, err)
	}
}

func TestGitCommitPathIncludesOnlyNamedPath(t *testing.T) {
	b, root, ctx := setupGitCommand(t)
	selected := filepath.Join(root, "object", "selected.md")
	pending := filepath.Join(root, "object", "pending.md")
	for name, content := range map[string]string{selected: "base selected\n", pending: "base pending\n"} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runGitCaptured(t, ctx, b, "commit", "-m", "base"); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{selected: "changed selected\n", pending: "changed pending\n"} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runGitCaptured(t, ctx, b, "commit", "-m", "selected", "--path", "object/selected.md", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var result gitstore.CommitResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || !result.Created {
		t.Fatalf("commit = %q, %#v, %v", out, result, err)
	}
	show, err := runGitCaptured(t, ctx, b, "show", result.Hash, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var detail gitstore.CommitDetail
	if err := json.Unmarshal([]byte(show), &detail); err != nil || len(detail.Files) != 1 || detail.Files[0].Path != "object/selected.md" {
		t.Fatalf("show = %q, %#v, %v", show, detail, err)
	}
	status, err := runGitCaptured(t, ctx, b, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []gitstore.StatusEntry
	if err := json.Unmarshal([]byte(status), &entries); err != nil || len(entries) != 1 || entries[0].Path != "object/pending.md" {
		t.Fatalf("status = %q, %#v, %v", status, entries, err)
	}
	out, err = runGitCaptured(t, ctx, b, "commit", "-m", "selected again", "--path", "object/selected.md")
	if err != nil || !strings.Contains(out, "nothing to commit") {
		t.Fatalf("clean selected output = %q, %v", out, err)
	}
}

func TestGitCommitObjectIncludesOnlyNamedObject(t *testing.T) {
	b, root, ctx := setupGitCommand(t)
	for _, id := range []string{"selected", "pending"} {
		body := []byte("# " + id + "\n")
		archive := new(bytes.Buffer)
		tw := tar.NewWriter(archive)
		if err := tw.WriteHeader(&tar.Header{Name: id + ".md", Mode: 0o600, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(body); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if _, err := b.CreateObject(ctx, id, manager.CreateObjectOptions{Description: id, Data: bytes.NewReader(archive.Bytes())}); err != nil {
			t.Fatal(err)
		}
	}
	out, err := runGitCaptured(t, ctx, b, "commit", "-m", "selected object", "--object", "selected", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var result gitstore.CommitResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || !result.Created {
		t.Fatalf("commit = %q, %#v, %v", out, result, err)
	}
	show, err := runGitCaptured(t, ctx, b, "show", result.Hash, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var detail gitstore.CommitDetail
	if err := json.Unmarshal([]byte(show), &detail); err != nil {
		t.Fatal(err)
	}
	for _, file := range detail.Files {
		if strings.Contains(file.Path, "pending") {
			t.Fatalf("selected object commit included pending object: %#v", detail.Files)
		}
	}
	if len(detail.Files) < 2 {
		t.Fatalf("selected object commit files = %#v, want metadata and payload", detail.Files)
	}
	status, err := runGitCaptured(t, ctx, b, "status", "--json")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(status, "pending") || strings.Contains(status, "selected.md") {
		t.Fatalf("status after object commit = %q", status)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatal(err)
	}
}

func TestGitCommitPathRefusesOutsideStore(t *testing.T) {
	b, _, ctx := setupGitCommand(t)
	if _, err := runGitCaptured(t, ctx, b, "commit", "-m", "outside", "--path", "../outside"); err == nil || !strings.Contains(err.Error(), "must stay inside the store") {
		t.Fatalf("outside path error = %v", err)
	}
}

func TestGitCommitPathStagesUntrackedFile(t *testing.T) {
	b, root, ctx := setupGitCommand(t)
	if err := os.WriteFile(filepath.Join(root, "object", "base.md"), []byte("base\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := runGitCaptured(t, ctx, b, "commit", "-m", "base"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "object", "untracked.md"), []byte("untracked\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runGitCaptured(t, ctx, b, "commit", "-m", "untracked", "--path", "object/untracked.md", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var result gitstore.CommitResult
	if err := json.Unmarshal([]byte(out), &result); err != nil || !result.Created {
		t.Fatalf("commit = %q, %#v, %v", out, result, err)
	}
	show, err := runGitCaptured(t, ctx, b, "show", result.Hash, "--json")
	if err != nil {
		t.Fatal(err)
	}
	var detail gitstore.CommitDetail
	if err := json.Unmarshal([]byte(show), &detail); err != nil || len(detail.Files) != 1 || detail.Files[0].Path != "object/untracked.md" {
		t.Fatalf("show = %q, %#v, %v", show, detail, err)
	}
}

func TestGitCommitPathReportsPendingChangesWhenSelectionIsClean(t *testing.T) {
	b, root, ctx := setupGitCommand(t)
	selected := filepath.Join(root, "object", "selected.md")
	pending := filepath.Join(root, "object", "pending.md")
	for name, content := range map[string]string{selected: "base selected\n", pending: "base pending\n"} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := runGitCaptured(t, ctx, b, "commit", "-m", "base"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(pending, []byte("changed pending\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := runGitCaptured(t, ctx, b, "commit", "-m", "selected", "--path", "object/selected.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "nothing to commit for the selected paths") || !strings.Contains(out, "1 other pending change") {
		t.Fatalf("output = %q", out)
	}
}
