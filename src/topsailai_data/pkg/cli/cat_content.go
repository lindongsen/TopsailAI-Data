package cli

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/filetool"
	"github.com/topsailai/topsailai_data/pkg/models"
)

// catContentDetails documents the flags and the non-obvious behavior of
// "cat-content".
func catContentDetails() []string {
	return []string{
		"Print the text of the Markdown files of one object.",
		"",
		"Flags:",
		"  --max-bytes <n>     byte budget for the whole output (default: the",
		"                      configured file read limit); -1 means no limit",
		"  --format <fmt>      text, yaml, or json (default text)",
		"",
		"Without file arguments every payload file whose name ends with .md is",
		"printed, at any depth, including the object's own <id>.md. Name files",
		"after the object id to print only those:",
		"",
		"  topsailai-data cat-content <id>",
		"  topsailai-data cat-content <id> notes/a.md notes/b.md",
		"",
		"Each file starts with a marker line `--- file: <path> ---` so several",
		"files stay distinguishable, and the paths are printed in sorted order.",
		"",
		"The output is bounded: the budget is spent in file order, a file that",
		"does not fit is cut on a complete character and ends with the truncation",
		"suffix, and the remaining files are reported as omitted instead of",
		"printed. Pass --max-bytes -1 to print everything.",
		"",
		"A file whose bytes are binary is skipped and reported, never printed as",
		"text. This is a read-only inspection: it does not change the object and",
		"does not advance its read counter.",
		"",
		"Use `search-content` to match a pattern across objects, `get` to save one",
		"file byte for byte, and `file read` to read one file of one object.",
	}
}

// declareCatContentFlags declares the flags of "cat-content".
func declareCatContentFlags(fs *pflag.FlagSet) (maxBytes *int, format *string) {
	return fs.Int("max-bytes", 0, "byte budget for the whole output; -1 means no limit"), fs.String("format", "text", "output format: text, yaml, or json")
}

// unlimitedCatContentBytes bounds a "no limit" read. It is large enough that no
// payload reaches it while staying far below the int64 limit the window reader
// adds one to.
const unlimitedCatContentBytes = 1 << 40

// catContentFile is one file's result in the structured output.
type catContentFile struct {
	File      string `json:"file" yaml:"file"`
	Content   string `json:"content" yaml:"content"`
	Truncated bool   `json:"truncated" yaml:"truncated"`
	Omitted   bool   `json:"omitted" yaml:"omitted"`
	Binary    bool   `json:"binary" yaml:"binary"`
}

// runCatContent implements "cat-content".
func runCatContent(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("cat-content")
	maxBytes, format := declareCatContentFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, -1); err != nil {
		return fmt.Errorf("cat-content: %w", err)
	}
	if err := validateContentFormat(*format); err != nil {
		return fmt.Errorf("cat-content: %w", err)
	}
	if b == nil {
		return fmt.Errorf("cat-content: a configured manager is required")
	}

	id := models.ObjectID(remaining[0])
	if _, err := b.GetObject(ctx, id, false); err != nil {
		return fmt.Errorf("cat-content: %w", err)
	}

	// The budget is resolved once: an explicit flag wins, otherwise the
	// configured file read limit applies so the output stays bounded by default.
	budget := *maxBytes
	if budget == 0 {
		budget = b.Config().FileMaxBytes
	}
	if budget == 0 {
		budget = filetool.DefaultTruncateLimit
	}

	paths, err := catContentPaths(ctx, b, id, remaining[1:])
	if err != nil {
		return fmt.Errorf("cat-content: %w", err)
	}

	results := make([]catContentFile, 0, len(paths))
	remainingBudget := budget
	for _, filePath := range paths {
		result := catContentFile{File: filePath}
		if budget >= 0 && remainingBudget <= 0 {
			result.Omitted = true
			results = append(results, result)
			continue
		}
		content, truncated, binary, err := readCatContentFile(ctx, b, id, filePath, remainingBudget)
		if err != nil {
			return fmt.Errorf("cat-content: object %q: %s: %w", id, filePath, err)
		}
		result.Content = content
		result.Truncated = truncated
		result.Binary = binary
		if budget >= 0 {
			remainingBudget -= len(content)
		}
		results = append(results, result)
	}

	if strings.EqualFold(strings.TrimSpace(*format), "text") {
		printCatContentText(results)
		return nil
	}
	return printStructured(*format, results)
}

// validateContentFormat accepts the output formats of cat-content.
func validateContentFormat(format string) error {
	switch strings.ToLower(strings.TrimSpace(format)) {
	case "text", "yaml", "json":
		return nil
	default:
		return fmt.Errorf("invalid --format %q: must be text, yaml, or json", format)
	}
}

// catContentPaths returns the files to print: the named files, or every
// Markdown payload file when no file is named.
func catContentPaths(ctx context.Context, b backend.Backend, id models.ObjectID, named []string) ([]string, error) {
	if len(named) > 0 {
		seen := make(map[string]bool)
		out := make([]string, 0, len(named))
		for _, name := range named {
			cleaned := strings.TrimPrefix(path.Clean("/"+name), "/")
			if cleaned == "." || cleaned == "" || seen[cleaned] {
				continue
			}
			seen[cleaned] = true
			out = append(out, cleaned)
		}
		sort.Strings(out)
		return out, nil
	}

	files, err := backend.ListActualFilesQuiet(ctx, b, id)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(files))
	for _, file := range files {
		if strings.HasSuffix(strings.ToLower(path.Base(file)), ".md") {
			out = append(out, file)
		}
	}
	sort.Strings(out)
	return out, nil
}

// readCatContentFile reads one file within the remaining budget.
func readCatContentFile(ctx context.Context, b backend.Backend, id models.ObjectID, filePath string, remainingBudget int) (string, bool, bool, error) {
	rc, err := backend.ReadActualFileQuiet(ctx, b, id, filePath)
	if err != nil {
		return "", false, false, err
	}
	defer rc.Close()

	limit := remainingBudget
	if limit < 0 {
		// A negative budget means "no limit": read the whole file through the
		// same window reader with a bound large enough to never cut a payload.
		limit = unlimitedCatContentBytes
	}
	text, truncated, binary, err := filetool.ReadTextWindow(rc, limit)
	if err != nil {
		return "", false, false, err
	}
	return text, truncated, binary, nil
}

// printCatContentText prints the human-readable form with a file marker.
func printCatContentText(results []catContentFile) {
	for _, result := range results {
		switch {
		case result.Binary:
			fmt.Printf("--- file: %s (skipped: binary content) ---\n", result.File)
		case result.Omitted:
			fmt.Printf("--- file: %s (omitted: output limit reached) ---\n", result.File)
		default:
			fmt.Printf("--- file: %s ---\n", result.File)
			fmt.Print(result.Content)
			if !strings.HasSuffix(result.Content, "\n") {
				fmt.Println()
			}
		}
	}
}

// catContentUsage returns the one-line usage of "cat-content".
func catContentUsage() string {
	return "cat-content <id> [file...] [--max-bytes n] [--format text|yaml|json]"
}

// catContentCommand builds the registered "cat-content" command.
func catContentCommand() Command {
	return Command{
		Name:    "cat-content",
		Usage:   catContentUsage(),
		Details: catContentDetails(),
		Run:     runCatContent,
	}
}
