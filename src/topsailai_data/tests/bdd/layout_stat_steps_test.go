package bdd

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/cucumber/godog"
	"github.com/topsailai/topsailai_data/pkg/adapters/local"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// registerLayoutStatSteps registers steps for store layout, statistics,
// binary fidelity, and archive-based recovery.
func registerLayoutStatSteps(ctx *godog.ScenarioContext) {
	ctx.Step(`^the store layout is initialized$`, storeLayoutInitialized)
	ctx.Step(`^the scenario root is an existing Git repository$`, scenarioRootIsGitRepository)
	ctx.Step(`^the store Git audit auto-commit switch is enabled$`, storeGitAuditAutoCommitEnabled)
	ctx.Step(`^the store Git audit reuses the containing repository with safe exclusions$`, storeGitAuditReusesContainingRepository)
	ctx.Step(`^the store has no Git repository and no audit commit$`, storeHasNoGitRepository)
	ctx.Step(`^a staged file "([^"]+)" outside the store$`, stagedFileOutsideStore)
	ctx.Step(`^the store audit commit contains only store paths$`, storeAuditCommitContainsOnlyStorePaths)
	ctx.Step(`^the staged file "([^"]+)" outside the store is still staged$`, stagedFileOutsideStoreStillStaged)
	ctx.Step(`^a store root containing an unrelated file "([^"]+)"$`, storeRootWithUnrelatedFile)
	ctx.Step(`^object "([^"]+)" metadata is stored under a hashed directory with a separate tags file$`, metadataHashedWithSeparateTags)
	ctx.Step(`^the data reference of object "([^"]+)" is relative to the object tree$`, dataRefIsRelative)
	ctx.Step(`^a classify tag file with tag "([^"]+)" beside object "([^"]+)"$`, classifyTagFileBesideObject)
	ctx.Step(`^object "([^"]+)" has no tags$`, objectHasNoTags)
	ctx.Step(`^the stat of object "([^"]+)" reports read count (\d+) and write count (\d+)$`, statReportsCounts)
	ctx.Step(`^I record the stat of object "([^"]+)"$`, recordStat)
	ctx.Step(`^the stat of object "([^"]+)" is unchanged$`, statIsUnchanged)
	ctx.Step(`^the stat top ranking by (read|write) in (asc|desc) order starts with "([^"]+)"$`, statTopStartsWith)
	ctx.Step(`^the JSON list with stat contains object "([^"]+)" with read count (\d+) and write count (\d+)$`, jsonListWithStatContains)
	ctx.Step(`^a scenario binary file "([^"]+)" with hex bytes "([^"]+)"$`, scenarioBinaryFile)
	ctx.Step(`^I put scenario file "([^"]+)" into object "([^"]+)" as "([^"]+)"$`, putScenarioFileIntoObject)
	ctx.Step(`^object "([^"]+)" file "([^"]+)" equals scenario binary file "([^"]+)"$`, objectFileEqualsScenarioBinary)
	ctx.Step(`^a scenario archive "([^"]+)" containing file "([^"]+)" with content "([^"]*)"$`, scenarioArchiveWithFile)
	ctx.Step(`^I recover object "([^"]+)" from scenario archive "([^"]+)"$`, recoverFromScenarioArchive)
}

// layoutMarkerView mirrors the on-disk layout marker for assertions.
type layoutMarkerView struct {
	Layout        string `json:"layout"`
	LayoutVersion int    `json:"layout_version"`
	SchemaVersion int    `json:"schema_version"`
}

// storeLayoutInitialized verifies the marker and the sibling object/meta trees.
func storeLayoutInitialized(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(state.dataRoot, "topsailai_data.json"))
	if err != nil {
		return fmt.Errorf("read layout marker: %w", err)
	}
	var marker layoutMarkerView
	if err := json.Unmarshal(data, &marker); err != nil {
		return fmt.Errorf("decode layout marker: %w", err)
	}
	if marker.Layout != "object-meta" || marker.LayoutVersion != 1 || marker.SchemaVersion < 1 {
		return fmt.Errorf("unexpected layout marker %+v", marker)
	}
	for _, name := range []string{"object", "meta"} {
		info, err := os.Lstat(filepath.Join(state.dataRoot, name))
		if err != nil {
			return fmt.Errorf("inspect layout tree %q: %w", name, err)
		}
		if !info.IsDir() {
			return fmt.Errorf("layout tree %q is not a directory", name)
		}
	}
	return nil
}

// scenarioRootIsGitRepository creates an explicit containing repository so the
// scenario never depends on the product checkout that contains the test files.
func scenarioRootIsGitRepository(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "git", "-C", state.root, "init", "--quiet")
	cmd.Dir = state.root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("initialize scenario Git repository: %w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// storeGitAuditAutoCommitEnabled opts the scenario into automatic audit
// commits. The switch is off by default, so a scenario that expects a
// repository must enable it explicitly.
func storeGitAuditAutoCommitEnabled(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	state.extraEnv = append(state.extraEnv, "TOPSAILAI_DATA_GIT_AUDIT_AUTO_COMMIT=1")
	return nil
}

// storeGitAuditReusesContainingRepository verifies a store below the scenario
// repository does not create a nested repository and receives safe exclusions.
func storeGitAuditReusesContainingRepository(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(state.dataRoot, ".git")); !os.IsNotExist(err) {
		return fmt.Errorf("store unexpectedly created a nested Git repository: %v", err)
	}
	cmd := exec.CommandContext(ctx, "git", "-C", state.dataRoot, "rev-parse", "--show-toplevel")
	cmd.Dir = state.dataRoot
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("resolve store Git repository: %w: %s", err, strings.TrimSpace(string(out)))
	}
	wantRoot, err := filepath.EvalSymlinks(state.root)
	if err != nil {
		return fmt.Errorf("resolve scenario root: %w", err)
	}
	if got := strings.TrimSpace(string(out)); got != wantRoot {
		return fmt.Errorf("store Git top level = %q, want scenario root %q", got, wantRoot)
	}
	data, err := os.ReadFile(filepath.Join(state.dataRoot, ".gitignore"))
	if err != nil {
		return fmt.Errorf("read store Git exclusions: %w", err)
	}
	text := string(data)
	for _, rule := range []string{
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
	} {
		if !strings.Contains(text, rule) {
			return fmt.Errorf("store Git exclusions missing %q", rule)
		}
	}
	for _, broadRule := range []string{"metadata.json", "*.lock", "*.tags"} {
		if strings.Contains(text, broadRule) {
			return fmt.Errorf("store Git exclusions contain broad payload rule %q", broadRule)
		}
	}
	return nil
}

// storeHasNoGitRepository verifies the default: with the switch off a store
// keeps no repository, no managed exclusions, and no audit commit.
func storeHasNoGitRepository(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(state.dataRoot, ".git")); !os.IsNotExist(err) {
		return fmt.Errorf("store created a Git repository with auto-commit off: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(state.dataRoot, ".gitignore")); !os.IsNotExist(err) {
		return fmt.Errorf("store installed .gitignore with auto-commit off: %v", err)
	}
	cmd := exec.CommandContext(ctx, "git", "-C", state.root, "rev-parse", "--verify", "--quiet", "HEAD")
	cmd.Dir = state.root
	if out, err := cmd.CombinedOutput(); err == nil {
		return fmt.Errorf("scenario repository has an audit commit with auto-commit off: %s", strings.TrimSpace(string(out)))
	}
	return nil
}

// stagedFileOutsideStore stages a file that belongs to another owner, so the
// store-scoped audit must neither refuse nor commit it.
func stagedFileOutsideStore(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(state.root, name), []byte("outside\n"), 0o644); err != nil {
		return fmt.Errorf("write staged file %q: %w", name, err)
	}
	cmd := exec.CommandContext(ctx, "git", "-C", state.root, "add", "--", name)
	cmd.Dir = state.root
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("stage file %q: %w: %s", name, err, strings.TrimSpace(string(out)))
	}
	return nil
}

// storeAuditCommitContainsOnlyStorePaths verifies the audit commit carries the
// store snapshot and nothing staged outside the store.
func storeAuditCommitContainsOnlyStorePaths(ctx context.Context) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "git", "-C", state.root, "show", "--name-only", "--pretty=format:", "HEAD")
	cmd.Dir = state.root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("inspect audit commit: %w: %s", err, strings.TrimSpace(string(out)))
	}
	prefix := "data/"
	storePaths := 0
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, prefix) {
			return fmt.Errorf("audit commit contains path outside the store: %q", line)
		}
		storePaths++
	}
	if storePaths == 0 {
		return fmt.Errorf("audit commit contains no store path")
	}
	return nil
}

// stagedFileOutsideStoreStillStaged verifies the audit never discards another
// owner's staged work.
func stagedFileOutsideStoreStillStaged(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "git", "-C", state.root, "diff", "--cached", "--name-only")
	cmd.Dir = state.root
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("inspect staged paths: %w: %s", err, strings.TrimSpace(string(out)))
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) == name {
			return nil
		}
	}
	return fmt.Errorf("staged file %q is no longer staged: %s", name, strings.TrimSpace(string(out)))
}

// storeRootWithUnrelatedFile makes the store root non-empty before initialization.
func storeRootWithUnrelatedFile(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(state.dataRoot, name), []byte("unrelated\n"), 0o644)
}

// metadataHashedWithSeparateTags verifies identity-addressed metadata storage.
func metadataHashedWithSeparateTags(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	layout, err := local.NewStoreLayout(state.dataRoot)
	if err != nil {
		return err
	}
	metaPath, err := layout.ObjectMetaPath(models.ObjectID(name))
	if err != nil {
		return err
	}
	record, err := os.ReadFile(filepath.Join(metaPath, "metadata.json"))
	if err != nil {
		return fmt.Errorf("read metadata record: %w", err)
	}
	if strings.Contains(string(record), `"tags"`) {
		return fmt.Errorf("metadata record must not carry tags: %s", record)
	}
	info, err := os.Lstat(filepath.Join(metaPath, "tags"))
	if err != nil {
		return fmt.Errorf("inspect separate tags file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("tags authority must be a regular file")
	}
	return nil
}

// dataRefIsRelative verifies the reference is canonical and resolves under object/.
func dataRefIsRelative(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	objects, err := listObjects(ctx)
	if err != nil {
		return err
	}
	ref := ""
	for _, object := range objects {
		if object["id"] == name {
			ref, _ = object["data_ref"].(string)
			break
		}
	}
	if ref == "" {
		return fmt.Errorf("object %q has no data reference", name)
	}
	if filepath.IsAbs(ref) || strings.Contains(ref, "..") {
		return fmt.Errorf("data reference %q is not relative", ref)
	}
	layout, err := local.NewStoreLayout(state.dataRoot)
	if err != nil {
		return err
	}
	dir, err := layout.ResolveObjectRef(ref)
	if err != nil {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return fmt.Errorf("inspect payload directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("payload reference %q does not resolve to a directory", ref)
	}
	return nil
}

// classifyTagFileBesideObject writes a classify tag file next to the object folder.
func classifyTagFileBesideObject(ctx context.Context, tag, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	objects, err := listObjects(ctx)
	if err != nil {
		return err
	}
	ref := ""
	for _, object := range objects {
		if object["id"] == name {
			ref, _ = object["data_ref"].(string)
			break
		}
	}
	if ref == "" {
		return fmt.Errorf("object %q has no data reference", name)
	}
	layout, err := local.NewStoreLayout(state.dataRoot)
	if err != nil {
		return err
	}
	dir, err := layout.ResolveObjectRef(ref)
	if err != nil {
		return err
	}
	classifyDir := filepath.Dir(dir)
	path := filepath.Join(classifyDir, filepath.Base(classifyDir)+".tags")
	return os.WriteFile(path, []byte(tag+"\n"), 0o644)
}

// objectHasNoTags verifies classify tag files are not inherited.
func objectHasNoTags(ctx context.Context, name string) error {
	objects, err := listObjects(ctx)
	if err != nil {
		return err
	}
	for _, object := range objects {
		if object["id"] != name {
			continue
		}
		tags, ok := object["tags"].([]any)
		if !ok {
			return fmt.Errorf("object %q tags are not an array", name)
		}
		if len(tags) != 0 {
			return fmt.Errorf("object %q inherited tags %v", name, tags)
		}
		return nil
	}
	return fmt.Errorf("object %q not found", name)
}

// statCounts is the subset of the stat record used by assertions.
type statCounts struct {
	ReadCount  uint64 `json:"read_count"`
	WriteCount uint64 `json:"write_count"`
}

// readStatCounts runs the stat command and decodes the counters.
func readStatCounts(ctx context.Context, name string) (statCounts, string, error) {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return statCounts{}, "", err
	}
	runCLI(ctx, state, []string{"stat", name, "--format", "json"}, strings.NewReader(""))
	if state.result.code != 0 {
		return statCounts{}, "", fmt.Errorf("stat %q failed: %s", name, state.result.stderr)
	}
	var counts statCounts
	if err := json.Unmarshal(state.result.stdout, &counts); err != nil {
		return statCounts{}, "", fmt.Errorf("decode stat %q: %w", name, err)
	}
	return counts, string(state.result.stdout), nil
}

// statReportsCounts verifies both counters for one object.
func statReportsCounts(ctx context.Context, name, readCount, writeCount string) error {
	counts, _, err := readStatCounts(ctx, name)
	if err != nil {
		return err
	}
	wantRead, wantWrite := uint64(0), uint64(0)
	if _, err := fmt.Sscanf(readCount, "%d", &wantRead); err != nil {
		return err
	}
	if _, err := fmt.Sscanf(writeCount, "%d", &wantWrite); err != nil {
		return err
	}
	if counts.ReadCount != wantRead || counts.WriteCount != wantWrite {
		return fmt.Errorf("object %q stat read=%d write=%d want read=%d write=%d", name, counts.ReadCount, counts.WriteCount, wantRead, wantWrite)
	}
	return nil
}

// recordStat stores the current stat payload for a later comparison.
func recordStat(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	_, raw, err := readStatCounts(ctx, name)
	if err != nil {
		return err
	}
	state.recordedStat = raw
	return nil
}

// statIsUnchanged compares the current stat payload with the recorded one.
func statIsUnchanged(ctx context.Context, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if state.recordedStat == "" {
		return fmt.Errorf("no recorded stat for %q", name)
	}
	_, raw, err := readStatCounts(ctx, name)
	if err != nil {
		return err
	}
	if raw != state.recordedStat {
		return fmt.Errorf("stat for %q changed: before=%s after=%s", name, state.recordedStat, raw)
	}
	return nil
}

// statTopStartsWith verifies the first ranked row of the current stat top output.
func statTopStartsWith(ctx context.Context, by, order, name string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if state.result.code != 0 {
		return fmt.Errorf("stat top failed: %s", state.result.stderr)
	}
	var rows []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(state.result.stdout, &rows); err != nil {
		return fmt.Errorf("decode stat top %s/%s: %w", by, order, err)
	}
	if len(rows) == 0 {
		return fmt.Errorf("stat top %s/%s returned no rows", by, order)
	}
	if rows[0].ID != name {
		return fmt.Errorf("stat top %s/%s first row is %q want %q", by, order, rows[0].ID, name)
	}
	return nil
}

// jsonListWithStatContains verifies attached counters in list output.
func jsonListWithStatContains(ctx context.Context, name, readCount, writeCount string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	if state.result.code != 0 {
		return fmt.Errorf("list with stat failed: %s", state.result.stderr)
	}
	var objects []map[string]any
	if err := json.Unmarshal(state.result.stdout, &objects); err != nil {
		return fmt.Errorf("decode list with stat: %w", err)
	}
	wantRead, wantWrite := uint64(0), uint64(0)
	if _, err := fmt.Sscanf(readCount, "%d", &wantRead); err != nil {
		return err
	}
	if _, err := fmt.Sscanf(writeCount, "%d", &wantWrite); err != nil {
		return err
	}
	for _, object := range objects {
		if object["id"] != name {
			continue
		}
		gotRead, okRead := object["read_count"].(float64)
		gotWrite, okWrite := object["write_count"].(float64)
		if !okRead || !okWrite {
			return fmt.Errorf("object %q has no attached stat fields", name)
		}
		if uint64(gotRead) != wantRead || uint64(gotWrite) != wantWrite {
			return fmt.Errorf("object %q attached stat read=%v write=%v want read=%d write=%d", name, gotRead, gotWrite, wantRead, wantWrite)
		}
		return nil
	}
	return fmt.Errorf("object %q not found in list with stat", name)
}

// scenarioBinaryFile writes raw bytes decoded from a hex string.
func scenarioBinaryFile(ctx context.Context, relative, hexBytes string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	data, err := hex.DecodeString(hexBytes)
	if err != nil {
		return fmt.Errorf("decode hex bytes: %w", err)
	}
	path := filepath.Join(state.root, relative)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

// putScenarioFileIntoObject writes a scenario file into an object through put.
func putScenarioFileIntoObject(ctx context.Context, relative, name, dest string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	runCLI(ctx, state, []string{"put", name, dest, "--from", filepath.Join(state.root, relative)}, strings.NewReader(""))
	return nil
}

// objectFileEqualsScenarioBinary compares stored bytes with a scenario file.
//
// Binary content is refused on stdout, so the bytes are exported with --out to
// a scenario-local path and compared from disk.
func objectFileEqualsScenarioBinary(ctx context.Context, name, path, relative string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	want, err := os.ReadFile(filepath.Join(state.root, relative))
	if err != nil {
		return fmt.Errorf("read scenario binary file: %w", err)
	}
	exported := filepath.Join(state.root, "exported-"+filepath.Base(relative))
	runCLI(ctx, state, []string{"get", name, path, "--out", exported}, strings.NewReader(""))
	if state.result.code != 0 {
		return fmt.Errorf("get %s from %q failed: %s", path, name, state.result.stderr)
	}
	got, err := os.ReadFile(exported)
	if err != nil {
		return fmt.Errorf("read exported file: %w", err)
	}
	if !bytes.Equal(got, want) {
		return fmt.Errorf("object %q file %q bytes differ: got %d bytes want %d bytes", name, path, len(got), len(want))
	}
	return nil
}

// scenarioArchiveWithFile builds a tar archive outside the object tree.
func scenarioArchiveWithFile(ctx context.Context, archive, file, content string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	return writeTarArchive(filepath.Join(state.root, archive), map[string]string{file: unescapeContent(content)})
}

// recoverFromScenarioArchive restores a deleted object from an external archive.
func recoverFromScenarioArchive(ctx context.Context, name, archive string) error {
	state, err := scenarioFrom(ctx)
	if err != nil {
		return err
	}
	runCLI(ctx, state, []string{"recover", name, "--from", filepath.Join(state.root, archive)}, strings.NewReader(""))
	return nil
}
