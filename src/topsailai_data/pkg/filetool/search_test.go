package filetool

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeSearchFixture creates one file inside a shared temporary directory and
// returns the path, so a multi-file search can name files that share a folder.
func writeSearchFixture(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir for %s: %v", name, err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write fixture %s: %v", name, err)
	}
	return path
}
func TestSearchFilesWithContextMatchesSeveralFiles(t *testing.T) {
	dir := t.TempDir()
	first := writeSearchFixture(t, dir, "a.md", "alpha\nbeta\n")
	second := writeSearchFixture(t, dir, "sub/b.md", "gamma\nbeta two\n")

	results, err := SearchFilesWithContext([]string{first, second}, ContentSearchOptions{
		Pattern:    "beta",
		Extensions: []string{".md"},
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("expected 2 matching files, got %d", len(results))
	}
	if results[0].Path != first || results[1].Path != second {
		t.Fatalf("expected input order preserved, got %v", []string{results[0].Path, results[1].Path})
	}
	if len(results[0].Matches) != 1 || results[0].Matches[0] != "2:beta" {
		t.Fatalf("unexpected first file matches: %v", results[0].Matches)
	}
	if len(results[1].Matches) != 1 || results[1].Matches[0] != "2:beta two" {
		t.Fatalf("unexpected second file matches: %v", results[1].Matches)
	}
}

func TestSearchFilesWithContextSkipsOtherExtensions(t *testing.T) {
	dir := t.TempDir()
	note := writeSearchFixture(t, dir, "note.txt", "beta\n")
	markdown := writeSearchFixture(t, dir, "note.md", "beta\n")

	results, err := SearchFilesWithContext([]string{note, markdown}, ContentSearchOptions{
		Pattern:    "beta",
		Extensions: []string{".md"},
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 1 || results[0].Path != markdown {
		t.Fatalf("expected only the markdown file, got %v", results)
	}
}

func TestSearchFilesWithContextCompilesBeforeScanning(t *testing.T) {
	dir := t.TempDir()
	note := writeSearchFixture(t, dir, "note.txt", "beta\n")

	_, err := SearchFilesWithContext([]string{note}, ContentSearchOptions{
		Pattern:    "(",
		Extensions: []string{".md"},
	})
	if !errors.Is(err, ErrInvalidParameter) {
		t.Fatalf("expected an invalid parameter error, got %v", err)
	}
}

func TestSearchFilesWithContextNoMatchIsEmpty(t *testing.T) {
	dir := t.TempDir()
	note := writeSearchFixture(t, dir, "note.md", "alpha\n")

	results, err := SearchFilesWithContext([]string{note}, ContentSearchOptions{
		Pattern:    "gamma",
		Extensions: []string{".md"},
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 0 {
		t.Fatalf("expected no matches, got %v", results)
	}
}

func TestSearchFilesWithContextCaseSensitivity(t *testing.T) {
	dir := t.TempDir()
	note := writeSearchFixture(t, dir, "note.md", "Alpha\n")

	insensitive, err := SearchFilesWithContext([]string{note}, ContentSearchOptions{
		Pattern:    "alpha",
		Extensions: []string{".md"},
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(insensitive) != 1 {
		t.Fatalf("expected a case-insensitive match, got %v", insensitive)
	}

	sensitive, err := SearchFilesWithContext([]string{note}, ContentSearchOptions{
		Pattern:       "alpha",
		CaseSensitive: true,
		Extensions:    []string{".md"},
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(sensitive) != 0 {
		t.Fatalf("expected no case-sensitive match, got %v", sensitive)
	}
}

func TestSearchFilesWithContextContextLines(t *testing.T) {
	dir := t.TempDir()
	note := writeSearchFixture(t, dir, "note.md", "alpha\nbeta\ngamma\n")

	results, err := SearchFilesWithContext([]string{note}, ContentSearchOptions{
		Pattern:    "beta",
		ContextNum: 1,
		Extensions: []string{".md"},
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 1 {
		t.Fatalf("expected one matching file, got %v", results)
	}
	got := strings.Join(results[0].Matches, "\n")
	want := "1-alpha\n2:beta\n3-gamma"
	if got != want {
		t.Fatalf("expected %q, got %q", want, got)
	}
}

func TestSearchFilesWithContextNegativeContextIsZero(t *testing.T) {
	dir := t.TempDir()
	note := writeSearchFixture(t, dir, "note.md", "alpha\nbeta\n")

	results, err := SearchFilesWithContext([]string{note}, ContentSearchOptions{
		Pattern:    "beta",
		ContextNum: -3,
		Extensions: []string{".md"},
	})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 1 || len(results[0].Matches) != 1 || results[0].Matches[0] != "2:beta" {
		t.Fatalf("expected only the matching line, got %v", results)
	}
}

func TestSearchFilesWithContextEmptyExtensionsSearchesEveryFile(t *testing.T) {
	dir := t.TempDir()
	note := writeSearchFixture(t, dir, "note.txt", "beta\n")

	results, err := SearchFilesWithContext([]string{note}, ContentSearchOptions{Pattern: "beta"})
	if err != nil {
		t.Fatalf("search: %v", err)
	}
	if len(results) != 1 || results[0].Path != note {
		t.Fatalf("expected the file to be searched, got %v", results)
	}
}

func TestSearchFilesWithContextWrapsReadError(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.md")

	_, err := SearchFilesWithContext([]string{missing}, ContentSearchOptions{
		Pattern:    "beta",
		Extensions: []string{".md"},
	})
	if err == nil {
		t.Fatal("expected a read error")
	}
	if !strings.Contains(err.Error(), `search "`+missing+`"`) {
		t.Fatalf("expected the failing path to be named, got %v", err)
	}
}

func TestHasSearchExtensionCaseInsensitive(t *testing.T) {
	if !hasSearchExtension("dir/NOTE.MD", []string{".md"}) {
		t.Fatal("expected an upper-case extension to match")
	}
	if hasSearchExtension("dir/note.md.bak", []string{".md"}) {
		t.Fatal("expected a suffix after the extension not to match")
	}
}

func TestCompileSearchPatternCaseInsensitivePrefix(t *testing.T) {
	regex, err := compileSearchPattern("alpha", false)
	if err != nil {
		t.Fatalf("compile: %v", err)
	}
	if regex.String() != "(?i)alpha" {
		t.Fatalf("expected a case-insensitive expression, got %q", regex.String())
	}
}
