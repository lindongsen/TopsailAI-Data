package filetool

import (
	"errors"
	"fmt"
	"io"
	"os"
	"unicode/utf8"
)

// scanBlockSize is the block size used when scanning a stream for binary
// content. Scanning in blocks keeps memory constant for a large file.
const scanBlockSize = 32 * 1024

// binaryScanner detects binary content across a series of chunks.
//
// A NUL byte or a sequence that is not valid UTF-8 marks binary content. A
// rune cut by a chunk boundary is carried to the next chunk instead of being
// judged invalid, so a text stream split at an arbitrary offset is not
// misreported as binary. A trailing incomplete rune at the end of the stream
// is tolerated for the same reason: the last chunk may end inside a rune.
type binaryScanner struct {
	pending []byte
}

// check reports whether the next chunk makes the stream binary.
func (s *binaryScanner) check(p []byte) bool {
	data := p
	if len(s.pending) > 0 {
		data = append(append([]byte(nil), s.pending...), p...)
		s.pending = nil
	}
	if looksBinarySample(data) {
		return true
	}
	if tail := incompleteRuneTail(data); tail > 0 {
		s.pending = append([]byte(nil), data[len(data)-tail:]...)
	}
	return false
}

// looksBinarySample reports whether one byte sample looks like binary content.
func looksBinarySample(sample []byte) bool {
	if len(sample) == 0 {
		return false
	}
	for _, value := range sample {
		if value == 0 {
			return true
		}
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

// binaryRefusal builds the refusal for a file whose stored content is binary.
func binaryRefusal(path string) error {
	return fmt.Errorf("%w: %q looks like binary data; the file commands edit text only, use put to replace it or get to read it", ErrBinaryContent, path)
}

// binaryContentRefusal builds the refusal for binary replacement content.
func binaryContentRefusal() error {
	return fmt.Errorf("%w: content looks like binary data; the file commands edit text only", ErrBinaryContent)
}

// scanReaderForBinary reports whether the stream holds content that cannot be
// edited as text. Scanning stops at the first binary chunk.
func scanReaderForBinary(r io.Reader) error {
	var scanner binaryScanner
	buf := make([]byte, scanBlockSize)
	for {
		n, err := r.Read(buf)
		if n > 0 && scanner.check(buf[:n]) {
			return ErrBinaryContent
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
	}
}

// ensureTextTarget refuses a write when the existing target holds binary
// content, so a text command cannot corrupt a binary file.
//
// A target that cannot be opened, or that fails while being read, is left to the
// write path, which reports the authoritative error (a folder, for example)
// without this check changing its message.
func ensureTextTarget(target FS, path string) error {
	rc, err := target.Open(path)
	if err != nil {
		return nil
	}
	defer rc.Close()

	if err := scanReaderForBinary(rc); err != nil && errors.Is(err, ErrBinaryContent) {
		return binaryRefusal(path)
	}
	return nil
}

// ensureTextContent refuses binary replacement content.
func ensureTextContent(content string) error {
	var scanner binaryScanner
	if scanner.check([]byte(content)) {
		return binaryContentRefusal()
	}
	return nil
}

// textScanReader wraps a reader with the binary check so a scan that already
// reads every byte reports binary content without a second pass. The check stops
// the scan at the first binary chunk instead of decoding the rest.
type textScanReader struct {
	reader  io.Reader
	scanner binaryScanner
}

// Read forwards the next chunk and fails once that chunk shows binary content.
func (t *textScanReader) Read(p []byte) (int, error) {
	n, err := t.reader.Read(p)
	if n > 0 && t.scanner.check(p[:n]) {
		return 0, ErrBinaryContent
	}
	return n, err
}

// wrapTextScanReader makes a scanned stream refuse binary content.
func wrapTextScanReader(r io.Reader) io.Reader {
	return &textScanReader{reader: r}
}

// editScanError turns a binary refusal raised by the line scan into the
// file-specific message, and forwards any other scan error unchanged.
func editScanError(path string, err error) error {
	if errors.Is(err, ErrBinaryContent) {
		return binaryRefusal(path)
	}
	return err
}

// prepareTextStream checks streamed content for binary data before any byte is
// written, and returns a reader positioned at the start of that content with a
// cleanup function.
//
// A seekable source is scanned and rewound. A non-seekable source is copied
// into a temporary file while it is scanned, so the destination is never
// touched by content that is refused and an append cannot leave partial bytes
// behind.
func prepareTextStream(r io.Reader) (io.Reader, func(), error) {
	if seeker, ok := r.(io.ReadSeeker); ok {
		start, err := seeker.Seek(0, io.SeekCurrent)
		if err == nil {
			if err := scanReaderForBinary(seeker); err != nil {
				return nil, func() {}, wrapStreamRefusal(err)
			}
			if _, err := seeker.Seek(start, io.SeekStart); err != nil {
				return nil, func() {}, fmt.Errorf("rewind content stream: %w", err)
			}
			return r, func() {}, nil
		}
	}

	tmp, err := os.CreateTemp("", ".topsailai-file-text-*")
	if err != nil {
		return nil, func() {}, fmt.Errorf("create temporary file for content check: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		if removeErr := os.Remove(tmpPath); removeErr != nil && !os.IsNotExist(removeErr) {
			fmt.Fprintf(os.Stderr, "cleanup temporary file %s: %v\n", tmpPath, removeErr)
		}
	}

	var scanner binaryScanner
	buf := make([]byte, scanBlockSize)
	for {
		n, readErr := r.Read(buf)
		if n > 0 {
			if scanner.check(buf[:n]) {
				cleanup()
				return nil, func() {}, binaryContentRefusal()
			}
			if _, writeErr := tmp.Write(buf[:n]); writeErr != nil {
				cleanup()
				return nil, func() {}, fmt.Errorf("buffer content for check: %w", writeErr)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			cleanup()
			return nil, func() {}, wrapStreamRefusal(readErr)
		}
		if n == 0 {
			break
		}
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, func() {}, fmt.Errorf("rewind buffered content: %w", err)
	}
	return tmp, cleanup, nil
}

// wrapStreamRefusal turns the binary sentinel into the refusal message and
// forwards any other read error unchanged.
func wrapStreamRefusal(err error) error {
	if errors.Is(err, ErrBinaryContent) {
		return binaryContentRefusal()
	}
	return err
}
