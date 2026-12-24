package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/config"
	"github.com/topsailai/topsailai_data/pkg/filetool"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
	"github.com/topsailai/topsailai_data/pkg/objectfs"
)

// markdownExtensions are the payload file suffixes search-content searches.
// Only these files are opened, so a binary or encrypted payload is never read.
var markdownExtensions = []string{".md"}

// searchContentDetails documents the flags and the non-obvious behavior of
// "search-content".
func searchContentDetails() []string {
	return []string{
		"Search the text inside the Markdown files of one or more objects.",
		"",
		"Flags:",
		"  --object <id>[,<id>...]  objects to search (required); repeat the flag or",
		"                           separate ids with commas",
		"  --context <lines>        lines of context around each match (default 0)",
		"  --case-sensitive         match case-sensitively",
		"  --format yaml|json       output format (default yaml)",
		"",
		"<pattern> is a regular expression matched against each line of every",
		"payload file whose name ends with .md, at any depth, including the",
		"object's own <id>.md. Files with any other extension are never opened.",
		"",
		"Matching is identical to `file read-context`: case-insensitive unless",
		"--case-sensitive is given, and each result line is formatted {n}:line for",
		"a match and {n}-line for a context line. Every result names the object id",
		"and the file path inside that object. No match prints an empty list and",
		"succeeds. Output is bounded by TOPSAILAI_DATA_SEARCH_CONTENT_MAX_BYTES",
		"(default 65536). A truncated result ends with a summary that reports the",
		"shown and total output lines and matching lines.",
		"",
		"The pattern is compiled before any object is read, and every object id is",
		"resolved before any file is scanned, so an invalid pattern or an unknown",
		"object id is reported as an error instead of an empty result.",
		"",
		"This scans every Markdown file of the named objects on each run; there is",
		"no index. Use `search` for name, tag, and classify-path matching, which",
		"reads no payload content.",
	}
}

// declareSearchContentFlags declares the flags of "search-content".
func declareSearchContentFlags(fs *pflag.FlagSet) (objects *[]string, contextNum *int, caseSensitive *bool, format *string) {
	return fs.StringArray("object", nil, "data objects to search; repeat the flag or separate ids with commas (required)"),
		fs.Int("context", 0, "lines of context before and after each match"),
		fs.Bool("case-sensitive", false, "match case-sensitively"),
		fs.String("format", "yaml", "output format: yaml or json")
}

// contentSearchFile is one file's match result in the command output.
type contentSearchFile struct {
	Object             string   `json:"object,omitempty" yaml:"object,omitempty"`
	File               string   `json:"file,omitempty" yaml:"file,omitempty"`
	Matches            []string `json:"matches,omitempty" yaml:"matches,omitempty"`
	Truncated          bool     `json:"truncated,omitempty" yaml:"truncated,omitempty"`
	ShownLines         int      `json:"shown_lines,omitempty" yaml:"shown_lines,omitempty"`
	TotalLines         int      `json:"total_lines,omitempty" yaml:"total_lines,omitempty"`
	ShownMatchingLines int      `json:"shown_matching_lines,omitempty" yaml:"shown_matching_lines,omitempty"`
	TotalMatchingLines int      `json:"total_matching_lines,omitempty" yaml:"total_matching_lines,omitempty"`
	Message            string   `json:"message,omitempty" yaml:"message,omitempty"`
}

// runSearchContent implements "search-content".
func runSearchContent(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("search-content")
	objects, contextNum, caseSensitive, format := declareSearchContentFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if len(remaining) == 0 {
		return fmt.Errorf("search-content: <pattern> is required")
	}
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("search-content: %w", err)
	}
	if err := validateListFormat(*format); err != nil {
		return fmt.Errorf("search-content: %w", err)
	}

	ids := objectIDs(*objects)
	if len(ids) == 0 {
		return fmt.Errorf("search-content: --object <id> is required")
	}
	if b == nil {
		return fmt.Errorf("search-content: --object requires a configured manager")
	}

	// The pattern is validated before any object is read, so a bad expression
	// can never look like "no match".
	if err := filetool.ValidateContentSearchPattern(remaining[0], *caseSensitive); err != nil {
		return fmt.Errorf("search-content: %w", err)
	}

	// Every object id is resolved before any file is scanned, so a typo names
	// the object instead of reading as an empty result.
	for _, id := range ids {
		if _, err := b.GetObject(ctx, models.ObjectID(id), false); err != nil {
			return fmt.Errorf("search-content: %w", err)
		}
	}

	// Searching is discovery, not an explicit object read. Suppress read
	// statistics for both file enumeration and every Markdown stream opened by
	// the scan. HTTP backends carry this intent to the server.
	searchCtx := manager.WithoutReadTracking(ctx)
	results := make([]contentSearchFile, 0)
	for _, id := range ids {
		files, err := b.ListActualFiles(searchCtx, models.ObjectID(id))
		if err != nil {
			return fmt.Errorf("search-content: %w", err)
		}
		sort.Strings(files)

		target, err := objectfs.New(searchCtx, b, models.ObjectID(id))
		if err != nil {
			return fmt.Errorf("search-content: %w", err)
		}
		matches, err := filetool.SearchFilesWithContext(files, filetool.ContentSearchOptions{
			Pattern:       remaining[0],
			ContextNum:    *contextNum,
			CaseSensitive: *caseSensitive,
			Extensions:    markdownExtensions,
			FS:            target,
		})
		if err != nil {
			return fmt.Errorf("search-content: object %q: %w", id, err)
		}
		for _, match := range matches {
			results = append(results, contentSearchFile{Object: id, File: match.Path, Matches: match.Matches})
		}
	}
	return printBoundedContentSearch(*format, results, searchContentMaxBytes(b))
}

// searchContentMaxBytes returns the configured output budget.
func searchContentMaxBytes(b backend.Backend) int {
	if b != nil && b.Config() != nil && b.Config().SearchContentMaxBytes > 0 {
		return b.Config().SearchContentMaxBytes
	}
	return config.DefaultSearchContentMaxBytes
}

// printBoundedContentSearch preserves valid YAML or JSON while keeping output
// within maxBytes. When all lines do not fit, the last list item summarizes the
// omitted content so callers still know the complete result size.
func printBoundedContentSearch(format string, results []contentSearchFile, maxBytes int) error {
	full, err := marshalContentSearch(format, results)
	if err != nil {
		return err
	}
	if len(full) <= maxBytes {
		_, err = os.Stdout.Write(full)
		return err
	}

	totalLines, totalMatching := countContentSearchLines(results)
	kept := make([]contentSearchFile, 0, len(results)+1)
	shownLines, shownMatching := 0, 0
	fullOutput := false
	for _, result := range results {
		partial := contentSearchFile{Object: result.Object, File: result.File}
		for _, line := range result.Matches {
			partial.Matches = append(partial.Matches, line)
			candidate := appendContentSearchResult(kept, partial)
			nextShownMatching := shownMatching
			if isMatchingOutputLine(line) {
				nextShownMatching++
			}
			summary := truncationSummary(shownLines+1, totalLines, nextShownMatching, totalMatching)
			candidate = append(candidate, summary)
			encoded, marshalErr := marshalContentSearch(format, candidate)
			if marshalErr != nil {
				return marshalErr
			}
			if len(encoded) > maxBytes {
				partial.Matches = partial.Matches[:len(partial.Matches)-1]
				fullOutput = true
				break
			}
			shownLines++
			shownMatching = nextShownMatching
		}
		if len(partial.Matches) > 0 {
			kept = append(kept, partial)
		}
		if fullOutput {
			break
		}
	}
	kept = append(kept, truncationSummary(shownLines, totalLines, shownMatching, totalMatching))
	bounded, err := marshalContentSearch(format, kept)
	if err != nil {
		return err
	}
	if len(bounded) > maxBytes {
		return fmt.Errorf("search-content: output budget %d is too small for the truncation summary", maxBytes)
	}
	_, err = os.Stdout.Write(bounded)
	return err
}

// appendContentSearchResult returns a detached candidate slice.
func appendContentSearchResult(results []contentSearchFile, result contentSearchFile) []contentSearchFile {
	candidate := make([]contentSearchFile, len(results), len(results)+1)
	copy(candidate, results)
	return append(candidate, result)
}

// truncationSummary builds the final machine-readable truncation item.
func truncationSummary(shown, total, shownMatching, totalMatching int) contentSearchFile {
	return contentSearchFile{
		Truncated:          true,
		ShownLines:         shown,
		TotalLines:         total,
		ShownMatchingLines: shownMatching,
		TotalMatchingLines: totalMatching,
		Message:            fmt.Sprintf("output truncated: showing %d of %d output lines and %d of %d matching lines", shown, total, shownMatching, totalMatching),
	}
}

// countContentSearchLines counts context plus matching lines and matching lines alone.
func countContentSearchLines(results []contentSearchFile) (int, int) {
	total, matching := 0, 0
	for _, result := range results {
		for _, line := range result.Matches {
			total++
			if isMatchingOutputLine(line) {
				matching++
			}
		}
	}
	return total, matching
}

// isMatchingOutputLine distinguishes the read-context ':' marker from '-'.
func isMatchingOutputLine(line string) bool {
	separator := strings.IndexAny(line, ":-")
	return separator > 0 && line[separator] == ':'
}

// marshalContentSearch serializes the complete list without printing it.
func marshalContentSearch(format string, results []contentSearchFile) ([]byte, error) {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "", "yaml":
		return yaml.Marshal(results)
	case "json":
		out, err := json.MarshalIndent(results, "", "  ")
		if err != nil {
			return nil, err
		}
		return append(out, '\n'), nil
	default:
		return nil, fmt.Errorf("invalid --format %q: must be yaml or json", format)
	}
}

// objectIDs expands the --object values into an ordered, de-duplicated id list.
//
// The flag is repeatable and each value may be a comma-separated list, so both
// spellings name the same set. Duplicates keep their first position.
func objectIDs(values []string) []string {
	seen := make(map[string]bool)
	ids := make([]string, 0, len(values))
	for _, value := range values {
		for _, id := range splitList(value) {
			if seen[id] {
				continue
			}
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// searchContentUsage returns the one-line usage of "search-content".
func searchContentUsage() string {
	return "search-content <pattern> --object <id>[,<id>...] [--context n] [--case-sensitive] [--format yaml|json]"
}

// searchContentCommand builds the registered "search-content" command.
func searchContentCommand() Command {
	return Command{
		Name:    "search-content",
		Usage:   searchContentUsage(),
		Details: searchContentDetails(),
		Run:     runSearchContent,
	}
}
