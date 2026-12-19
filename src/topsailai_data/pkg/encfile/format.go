// Package encfile implements the versioned, chunked encrypted-file container.
//
// The container is a standalone binary file: a fixed header carrying the
// format version, cipher identifier, Argon2id parameters, salt, nonce length,
// and chunk size, followed by independently authenticated chunks. Every chunk's
// additional authenticated data binds the exact header bytes, the chunk index,
// the final-chunk flag, and the chunk plaintext length, so chunks cannot be
// reordered, duplicated, truncated, or transplanted.
package encfile

import (
	"encoding/binary"
	"fmt"
	"io"
	"strings"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// Container constants. The magic and format version identify the container
// independently of any object metadata, so a reader can detect an encrypted
// file from its first bytes alone.
const (
	Magic         = "TSE1"
	FormatVersion = 1

	// KDFArgon2id is the only key-derivation function in format version 1.
	KDFArgon2id = 1

	SaltSize = 16
	KeySize  = 32
	TagSize  = 16

	// DefaultChunkSize is the plaintext bytes per chunk used by new files.
	DefaultChunkSize = 64 * 1024
	// MinChunkSize and MaxChunkSize bound the chunk size a header may declare,
	// so a hostile header cannot force an unbounded per-chunk allocation.
	MinChunkSize = 4 * 1024
	MaxChunkSize = 8 * 1024 * 1024

	// Default Argon2id parameters follow RFC 9106's second recommended option.
	DefaultMemoryKiB   = 64 * 1024
	DefaultTime        = 3
	DefaultParallelism = 4

	// Decryption caps. A header above any of these is rejected before Argon2id
	// allocates memory, so a hostile header cannot exhaust the process.
	MaxMemoryKiB   = 256 * 1024
	MaxTime        = 6
	MaxParallelism = 8
)

// headerPrefixSize is the fixed part of the header before the variable-length
// base nonce.
const headerPrefixSize = 39

// Chunk record layout: one flags byte, a four-byte little-endian sealed length,
// then the sealed bytes (ciphertext plus the 16-byte tag).
const (
	chunkFlagsSize  = 1
	chunkLengthSize = 4
	chunkFinalFlag  = 1
)

// CipherID identifies the AEAD cipher used for every chunk.
type CipherID uint8

const (
	// CipherXChaCha20Poly1305 is XChaCha20-Poly1305 with a 24-byte nonce.
	CipherXChaCha20Poly1305 CipherID = 1
	// CipherAES256GCM is AES-256-GCM with a 12-byte nonce.
	CipherAES256GCM CipherID = 2
)

// NonceSize returns the nonce length required by the cipher, or an
// ErrUnsupportedEncryption error for an unknown identifier.
func (c CipherID) NonceSize() (int, error) {
	switch c {
	case CipherXChaCha20Poly1305:
		return 24, nil
	case CipherAES256GCM:
		return 12, nil
	default:
		return 0, fmt.Errorf("%w: cipher id %d", apperrors.ErrUnsupportedEncryption, c)
	}
}

// String returns the canonical CLI name of the cipher.
func (c CipherID) String() string {
	switch c {
	case CipherXChaCha20Poly1305:
		return "xchacha20-poly1305"
	case CipherAES256GCM:
		return "aes-256-gcm"
	default:
		return fmt.Sprintf("unknown(%d)", c)
	}
}

// ParseCipher maps a canonical cipher name to its identifier.
func ParseCipher(name string) (CipherID, error) {
	switch strings.TrimSpace(name) {
	case "xchacha20-poly1305":
		return CipherXChaCha20Poly1305, nil
	case "aes-256-gcm":
		return CipherAES256GCM, nil
	default:
		return 0, fmt.Errorf("%w: cipher %q (want xchacha20-poly1305 or aes-256-gcm)", apperrors.ErrUnsupportedEncryption, name)
	}
}

// Header is the authenticated container header. Raw holds the exact bytes read
// from or written to the file, which are bound into every chunk's AAD.
type Header struct {
	Version     uint8
	Cipher      CipherID
	KDF         uint8
	ChunkSize   uint32
	Salt        []byte
	MemoryKiB   uint32
	Time        uint32
	Parallelism uint8
	KeyLen      uint8
	NonceLen    uint8
	BaseNonce   []byte

	raw []byte
}

// Encode serializes the header into its on-disk byte form.
func (h *Header) Encode() []byte {
	buf := make([]byte, 0, headerPrefixSize+len(h.BaseNonce))
	buf = append(buf, Magic...)
	buf = append(buf, h.Version, byte(h.Cipher), h.KDF)
	buf = binary.LittleEndian.AppendUint32(buf, h.ChunkSize)
	buf = append(buf, byte(len(h.Salt)))
	buf = append(buf, h.Salt...)
	buf = binary.LittleEndian.AppendUint32(buf, h.MemoryKiB)
	buf = binary.LittleEndian.AppendUint32(buf, h.Time)
	buf = append(buf, h.Parallelism, h.KeyLen, h.NonceLen)
	buf = append(buf, h.BaseNonce...)
	return buf
}

// ReadHeader reads and validates one container header from r.
func ReadHeader(r io.Reader) (*Header, error) {
	prefix := make([]byte, headerPrefixSize)
	if _, err := io.ReadFull(r, prefix); err != nil {
		return nil, fmt.Errorf("%w: read header: %v", apperrors.ErrInvalidEncryptedFile, err)
	}
	if string(prefix[0:4]) != Magic {
		return nil, fmt.Errorf("%w: bad magic", apperrors.ErrInvalidEncryptedFile)
	}
	h := &Header{
		Version:     prefix[4],
		Cipher:      CipherID(prefix[5]),
		KDF:         prefix[6],
		ChunkSize:   binary.LittleEndian.Uint32(prefix[7:11]),
		MemoryKiB:   binary.LittleEndian.Uint32(prefix[28:32]),
		Time:        binary.LittleEndian.Uint32(prefix[32:36]),
		Parallelism: prefix[36],
		KeyLen:      prefix[37],
		NonceLen:    prefix[38],
	}
	saltLen := int(prefix[11])
	if saltLen != SaltSize {
		return nil, fmt.Errorf("%w: salt length %d", apperrors.ErrInvalidEncryptedFile, saltLen)
	}
	h.Salt = append([]byte(nil), prefix[12:28]...)

	if err := h.validateFixed(); err != nil {
		return nil, err
	}
	h.BaseNonce = make([]byte, h.NonceLen)
	if _, err := io.ReadFull(r, h.BaseNonce); err != nil {
		return nil, fmt.Errorf("%w: read nonce: %v", apperrors.ErrInvalidEncryptedFile, err)
	}
	h.raw = make([]byte, 0, len(prefix)+len(h.BaseNonce))
	h.raw = append(h.raw, prefix...)
	h.raw = append(h.raw, h.BaseNonce...)
	return h, nil
}

// validateFixed checks the header fields that do not depend on the base nonce.
// It runs before any key derivation or chunk allocation.
func (h *Header) validateFixed() error {
	if h.Version != FormatVersion {
		return fmt.Errorf("%w: format version %d", apperrors.ErrUnsupportedEncryption, h.Version)
	}
	if h.KDF != KDFArgon2id {
		return fmt.Errorf("%w: kdf id %d", apperrors.ErrUnsupportedEncryption, h.KDF)
	}
	nonceSize, err := h.Cipher.NonceSize()
	if err != nil {
		return err
	}
	if len(h.Salt) != SaltSize {
		return fmt.Errorf("%w: salt length %d", apperrors.ErrInvalidEncryptedFile, len(h.Salt))
	}
	if h.KeyLen != KeySize {
		return fmt.Errorf("%w: key length %d", apperrors.ErrInvalidEncryptedFile, h.KeyLen)
	}
	if int(h.NonceLen) != nonceSize {
		return fmt.Errorf("%w: nonce length %d", apperrors.ErrInvalidEncryptedFile, h.NonceLen)
	}
	if h.ChunkSize < MinChunkSize || h.ChunkSize > MaxChunkSize {
		return fmt.Errorf("%w: chunk size %d outside [%d, %d]", apperrors.ErrInvalidEncryptedFile, h.ChunkSize, MinChunkSize, MaxChunkSize)
	}
	if h.Parallelism == 0 || h.Time == 0 {
		return fmt.Errorf("%w: time and parallelism must be at least 1", apperrors.ErrInvalidEncryptedFile)
	}
	if h.Parallelism > MaxParallelism || h.Time > MaxTime || h.MemoryKiB > MaxMemoryKiB {
		return fmt.Errorf("%w: memory=%d KiB time=%d parallelism=%d (caps: %d KiB, %d, %d)",
			apperrors.ErrKDFParamsExceeded, h.MemoryKiB, h.Time, h.Parallelism, MaxMemoryKiB, MaxTime, MaxParallelism)
	}
	if h.MemoryKiB < 8*uint32(h.Parallelism) {
		return fmt.Errorf("%w: memory %d KiB is below 8*parallelism", apperrors.ErrInvalidEncryptedFile, h.MemoryKiB)
	}
	return nil
}

// rawHeader returns the exact header bytes bound into every chunk's AAD.
func (h *Header) rawHeader() []byte {
	if len(h.raw) > 0 {
		return h.raw
	}
	return h.Encode()
}
