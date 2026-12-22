package cli

import (
	"context"
	"fmt"
	"sort"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/filetool"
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
		"succeeds.",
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
	Object  string   `json:"object" yaml:"object"`
	File    string   `json:"file" yaml:"file"`
	Matches []string `json:"matches" yaml:"matches"`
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

	results := make([]contentSearchFile, 0)
	for _, id := range ids {
		files, err := b.ListActualFiles(ctx, models.ObjectID(id))
		if err != nil {
			return fmt.Errorf("search-content: %w", err)
		}
		sort.Strings(files)

		target, err := objectfs.New(ctx, b, models.ObjectID(id))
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
	return printStructured(*format, results)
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
