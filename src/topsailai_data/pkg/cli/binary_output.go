// Binary output safety for commands that stream object content to stdout.
//
// A terminal cannot display arbitrary bytes: printing binary content floods the
// screen and can leave the terminal in a broken state while the command still
// reports success. These helpers refuse binary content when stdout is an
// interactive terminal, and write to a named local file atomically when the
// caller asks for one.
package cli

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"unicode/utf8"
)

// terminalBinaryError marks a refusal caused by binary content on an
// interactive terminal, so the copy helper can return the command-specific
// message instead of wrapping it as a write failure.
type terminalBinaryError struct {
	err error
}

// Error returns the command-specific refusal message.
func (e *terminalBinaryError) Error() string { return e.err.Error() }

// Unwrap returns the wrapped command-specific error.
func (e *terminalBinaryError) Unwrap() error { return e.err }

// looksBinary reports whether a byte sample is unlikely to be readable text. A
// NUL byte or a sequence that is not valid UTF-8 marks binary content. A sample
// cut from a longer file may end inside a multi-byte rune, so one incomplete
// trailing rune is dropped before the sample is judged. Only the trailing rune
// is dropped: stripping further would turn a genuinely invalid sample into an
// empty, valid one and misreport binary data as text.
func looksBinary(sample []byte) bool {
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	if utf8.Valid(sample) {
		return false
	}
	if tail := incompleteRuneTail(sample); tail > 0 {
		return !utf8.Valid(sample[:len(sample)-tail])
	}
	return true
}

// incompleteRuneTail returns the length of a trailing incomplete UTF-8 rune, or
// zero when the data does not end inside a rune. A trailing byte that cannot
// start a rune at all is not an incomplete rune, so it stays in the data and is
// reported as invalid instead of being silently dropped.
func incompleteRuneTail(data []byte) int {
	for i := 1; i < utf8.UTFMax && i <= len(data); i++ {
		if !utf8.RuneStart(data[len(data)-i]) {
			continue
		}
		if incompleteRunePrefix(data[len(data)-i:]) {
			return i
		}
		return 0
	}
	return 0
}

// incompleteRunePrefix reports whether s is a valid but unfinished UTF-8 rune.
func incompleteRunePrefix(s []byte) bool {
	if len(s) == 0 {
		return false
	}
	var need int
	switch b := s[0]; {
	case b < 0x80:
		return false
	case b&0xE0 == 0xC0:
		need = 2
	case b&0xF0 == 0xE0:
		need = 3
	case b&0xF8 == 0xF0:
		need = 4
	default:
		return false
	}
	if len(s) >= need {
		return false
	}
	for _, c := range s[1:] {
		if c&0xC0 != 0x80 {
			return false
		}
	}
	return true
}

// binaryScanner detects binary content across a stream of chunks. A rune cut by
// a chunk boundary is carried to the next chunk instead of being judged
// invalid, so a text stream split at an arbitrary offset is not misreported as
// binary.
type binaryScanner struct {
	pending []byte
}

// check reports whether the next chunk makes the stream binary. It keeps an
// incomplete trailing rune for the following chunk.
func (s *binaryScanner) check(p []byte) bool {
	data := p
	if len(s.pending) > 0 {
		data = append(append([]byte(nil), s.pending...), p...)
		s.pending = nil
	}
	if looksBinary(data) {
		return true
	}
	if tail := incompleteRuneTail(data); tail > 0 {
		s.pending = append([]byte(nil), data[len(data)-tail:]...)
	}
	return false
}

// terminalBinaryGuard refuses binary content written to an interactive
// terminal. Every chunk is inspected, so a text prefix cannot hide binary data
// that appears later in the stream.
type terminalBinaryGuard struct {
	w       io.Writer
	scanner binaryScanner
	err     error
}

// Write inspects the chunk and forwards it to w when it is text.
func (g *terminalBinaryGuard) Write(p []byte) (int, error) {
	if g.scanner.check(p) {
		return 0, &terminalBinaryError{err: g.err}
	}
	return g.w.Write(p)
}

// copyToStdout copies r to stdout. When stdout is an interactive terminal,
// binary content is refused with binaryErr instead of printed. A redirected or
// piped stdout receives the raw bytes unchanged.
func copyToStdout(r io.Reader, command string, binaryErr error) error {
	var w io.Writer = os.Stdout
	if stdoutIsTerminal() {
		w = &terminalBinaryGuard{w: os.Stdout, err: binaryErr}
	}
	if _, err := io.Copy(w, r); err != nil {
		var refusal *terminalBinaryError
		if errors.As(err, &refusal) {
			return refusal.err
		}
		return fmt.Errorf("%s: copy to stdout: %w", command, err)
	}
	return nil
}

// writeFileAtomic writes r to target through a temporary file beside it and
// publishes it by rename, so a failure leaves any existing file untouched.
func writeFileAtomic(target string, r io.Reader, perm os.FileMode) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".topsailai-get-*")
	if err != nil {
		return fmt.Errorf("create temporary file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			removeTempFile(tmpPath)
		}
	}()
	if err := tmp.Chmod(perm); err != nil {
		return fmt.Errorf("set output mode: %w", err)
	}
	if _, err := io.Copy(tmp, r); err != nil {
		return fmt.Errorf("write output: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close output: %w", err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("publish output: %w", err)
	}
	cleanup = false
	return nil
}
