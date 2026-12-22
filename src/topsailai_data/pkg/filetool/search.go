package filetool

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// ContentSearchOptions controls a content search over several files.
type ContentSearchOptions struct {
	// Pattern is a regular expression matched against each line.
	Pattern string

	// ContextNum is the number of lines shown before and after each match.
	// Values <= 0 show only matching lines.
	ContextNum int

	// CaseSensitive enables case-sensitive matching when true.
	CaseSensitive bool

	// Extensions limits the search to files whose name ends with one of these
	// suffixes, compared case-insensitively. An empty list searches every file.
	// A file outside the list is never opened.
	Extensions []string

	// FS is the file system to read from. A nil value uses the operating
	// system file system.
	FS FS
}

// FileMatch holds the matching lines of one file.
type FileMatch struct {
	// Path is the file path exactly as it was given to the search.
	Path string

	// Matches holds the formatted lines: "{n}:{line}" for a matching line and
	// "{n}-{line}" for a context line, ordered by line number.
	Matches []string
}

// SearchFilesWithContext searches several files for one pattern.
//
// The pattern is compiled once before any file is opened, so an invalid
// expression is reported even when no file matches the extension filter. Files
// are scanned in the order given and only files with at least one match appear
// in the result; a file that is filtered out by extension is never opened. A
// read failure stops the search and names the file, so a partial result cannot
// pass for a complete one.
func SearchFilesWithContext(paths []string, opts ContentSearchOptions) ([]FileMatch, error) {
	regex, err := compileSearchPattern(opts.Pattern, opts.CaseSensitive)
	if err != nil {
		return nil, err
	}
	contextNum := opts.ContextNum
	if contextNum < 0 {
		contextNum = 0
	}

	results := make([]FileMatch, 0, len(paths))
	for _, filePath := range paths {
		if !hasSearchExtension(filePath, opts.Extensions) {
			continue
		}
		lines, err := scanLinesWithContext(filePath, regex, contextNum, opts.FS)
		if err != nil {
			return nil, fmt.Errorf("search %q: %w", filePath, err)
		}
		if len(lines) == 0 {
			continue
		}
		results = append(results, FileMatch{Path: filePath, Matches: lines})
	}
	return results, nil
}

// ValidateContentSearchPattern reports whether a pattern is a usable regular
// expression with the chosen case handling. It exists so a command can refuse
// an invalid pattern before it reads any object.
func ValidateContentSearchPattern(pattern string, caseSensitive bool) error {
	_, err := compileSearchPattern(pattern, caseSensitive)
	return err
}

// compileSearchPattern compiles the regular expression used by both the
// single-file and the multi-file content search, so the two agree on case
// handling and error text.
func compileSearchPattern(pattern string, caseSensitive bool) (*regexp.Regexp, error) {
	expression := pattern
	if !caseSensitive {
		expression = "(?i)" + expression
	}
	regex, err := regexp.Compile(expression)
	if err != nil {
		return nil, invalidParameter("pattern", pattern, fmt.Sprintf("invalid regular expression: %v", err))
	}
	return regex, nil
}

// hasSearchExtension reports whether the file name ends with one of the
// allowed suffixes. An empty list allows every file.
func hasSearchExtension(filePath string, extensions []string) bool {
	if len(extensions) == 0 {
		return true
	}
	base := path.Base(filePath)
	for _, extension := range extensions {
		if extension == "" {
			continue
		}
		if strings.HasSuffix(strings.ToLower(base), strings.ToLower(extension)) {
			return true
		}
	}
	return false
}

// scanLinesWithContext returns the formatted matching lines of one file.
//
// Matching lines are marked with ":" and context lines with "-". Context lines
// are deduplicated when matches are close together and the output is ordered by
// line number. No match yields an empty slice.
func scanLinesWithContext(filePath string, regex *regexp.Regexp, contextNum int, fs FS) ([]string, error) {
	if filePath == "" {
		return nil, invalidParameter("file_path", filePath, "must be a non-empty string")
	}

	reader, err := openLineReader(filePath, fs)
	if err != nil {
		return nil, err
	}
	defer reader.Close()

	matches := make(map[int]string)
	var window []int
	windowLines := make(map[int]string)
	postRemaining := 0
	lineNum := 0

	for {
		line, ok, err := reader.next()
		if err != nil {
			return nil, err
		}
		if !ok {
			break
		}
		lineNum++

		if regex.MatchString(line) {
			for _, ln := range window {
				matches[ln] = fmt.Sprintf("%d-%s", ln, windowLines[ln])
			}
			matches[lineNum] = fmt.Sprintf("%d:%s", lineNum, line)
			postRemaining = contextNum
			window = window[:0]
			windowLines = make(map[int]string)
			continue
		}

		if postRemaining > 0 {
			matches[lineNum] = fmt.Sprintf("%d-%s", lineNum, line)
			postRemaining--
		}

		if contextNum > 0 {
			window = append(window, lineNum)
			windowLines[lineNum] = line
			if len(window) > contextNum {
				delete(windowLines, window[0])
				window = window[1:]
			}
		}
	}

	if len(matches) == 0 {
		return nil, nil
	}

	numbers := make([]int, 0, len(matches))
	for number := range matches {
		numbers = append(numbers, number)
	}
	sort.Ints(numbers)

	output := make([]string, 0, len(numbers))
	for _, number := range numbers {
		output = append(output, matches[number])
	}
	return output, nil
}
