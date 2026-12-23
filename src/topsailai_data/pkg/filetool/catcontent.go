package filetool

import (
	"io"
)

// ReadTextWindow reads at most maxBytes bytes of a text stream.
//
// It exists for commands that print file content to a terminal: the ordinary
// read returns a whitelisted extension such as .md in full, so one large file
// could flood the output. The window is always bounded, the cut falls on a
// complete UTF-8 rune, and TruncateSuffix is appended so a truncated read is
// never mistaken for the whole file.
//
// The binary flag reports whether the window looks like binary content instead
// of text. It is checked on the raw bytes before decoding, so a binary payload
// is never printed as decoded text. A maxBytes value <= 0 falls back to
// DefaultTruncateLimit.
func ReadTextWindow(r io.Reader, maxBytes int) (text string, truncated bool, binary bool, err error) {
	if maxBytes <= 0 {
		maxBytes = DefaultTruncateLimit
	}
	data, err := io.ReadAll(io.LimitReader(r, int64(maxBytes)+1))
	if err != nil {
		return "", false, false, err
	}
	truncated = len(data) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	// A rune cut by the window edge is carried away before the binary test, so
	// a text file cut at an arbitrary byte is not reported as binary.
	if tail := incompleteRuneTail(data); tail > 0 {
		data = data[:len(data)-tail]
	}
	if looksBinarySample(data) {
		return "", false, true, nil
	}
	if truncated {
		return decodeBytes(data) + TruncateSuffix, true, false, nil
	}
	return decodeBytes(data), false, false, nil
}
