package local

import "io"

// tarTrailerBytes is the size of the two zero blocks that end a tar archive.
const tarTrailerBytes = 1024

// archiveTrailerReader records the tail of the stream it passes through so the
// caller can tell a complete archive from one that was cut at a block boundary.
// A tar reader reports a clean io.EOF for a stream that ends after a complete
// entry, so the trailer is the only evidence that the whole archive arrived.
type archiveTrailerReader struct {
	r     io.Reader
	tail  []byte
	total int64
}

// Read passes the stream through and keeps the most recent bytes.
func (t *archiveTrailerReader) Read(p []byte) (int, error) {
	n, err := t.r.Read(p)
	if n > 0 {
		t.total += int64(n)
		t.tail = append(t.tail, p[:n]...)
		if len(t.tail) > tarTrailerBytes {
			t.tail = t.tail[len(t.tail)-tarTrailerBytes:]
		}
	}
	return n, err
}

// hasTrailer reports whether the stream ended with the two zero blocks that
// terminate a tar archive.
func (t *archiveTrailerReader) hasTrailer() bool {
	if t.total < tarTrailerBytes || len(t.tail) < tarTrailerBytes {
		return false
	}
	for _, b := range t.tail {
		if b != 0 {
			return false
		}
	}
	return true
}
