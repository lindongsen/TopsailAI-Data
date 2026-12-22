package adapters

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/topsailai/topsailai_data/pkg/errors"
)

// ValidateActualFilename checks that filename is a safe relative path inside an
// object directory. It rejects an empty name, an absolute path, a Windows
// separator or drive colon, a control character, and any parent traversal
// segment. Adapters that reserve internal marker names check those separately.
//
// Both the local adapter and the HTTP client call this, so a filename that one
// target refuses is refused by the other before any request is sent.
func ValidateActualFilename(filename string) error {
	if filename == "" || filename == "." || strings.ContainsAny(filename, `\:`) {
		return fmt.Errorf("%w: empty filename", errors.ErrInvalidArgument)
	}
	if filepath.IsAbs(filename) {
		return fmt.Errorf("%w: filename must be relative", errors.ErrInvalidArgument)
	}
	// A control character breaks line-oriented listings and terminal output, so
	// reject it the same way object and classify segments already are.
	for _, r := range filename {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%w: filename contains a control character", errors.ErrInvalidArgument)
		}
	}
	clean := filepath.ToSlash(filepath.Clean(filename))
	if clean == "." {
		return fmt.Errorf("%w: empty filename", errors.ErrInvalidArgument)
	}
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return fmt.Errorf("%w: filename traverses outside object directory", errors.ErrInvalidPath)
	}
	// A parent segment in the middle of a path cleans away, so the raw segments
	// must be checked too: "a/../b" would otherwise pass as "b".
	for _, segment := range strings.Split(filepath.ToSlash(filename), "/") {
		if segment == ".." {
			return fmt.Errorf("%w: filename traverses outside object directory", errors.ErrInvalidPath)
		}
	}
	return nil
}
