package encfile

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"io"

	"golang.org/x/crypto/argon2"
	"golang.org/x/crypto/chacha20poly1305"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// derivationSlots bounds how many Argon2id derivations run at once. Each slot
// may hold up to MaxMemoryKiB, so two slots bound concurrent KDF memory to
// 512 MiB even when several commands run in one process.
var derivationSlots = make(chan struct{}, 2)

// EncryptOptions configures one encryption. Zero values select the defaults.
type EncryptOptions struct {
	Cipher      CipherID
	ChunkSize   uint32
	MemoryKiB   uint32
	Time        uint32
	Parallelism uint8
	Passphrase  []byte
}

// withDefaults fills unset options with the format defaults.
func (o EncryptOptions) withDefaults() EncryptOptions {
	if o.Cipher == 0 {
		o.Cipher = CipherXChaCha20Poly1305
	}
	if o.ChunkSize == 0 {
		o.ChunkSize = DefaultChunkSize
	}
	if o.MemoryKiB == 0 {
		o.MemoryKiB = DefaultMemoryKiB
	}
	if o.Time == 0 {
		o.Time = DefaultTime
	}
	if o.Parallelism == 0 {
		o.Parallelism = DefaultParallelism
	}
	return o
}

// Zero overwrites a secret byte slice. Go offers no guaranteed zeroization, so
// this is best effort: it removes the secret from the slice the caller holds.
func Zero(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

// deriveKey runs Argon2id under the process-wide derivation bound.
func deriveKey(passphrase, salt []byte, time, memoryKiB uint32, parallelism uint8) []byte {
	derivationSlots <- struct{}{}
	defer func() { <-derivationSlots }()
	return argon2.IDKey(passphrase, salt, time, memoryKiB, parallelism, KeySize)
}

// newAEAD builds the AEAD for the cipher and key.
func newAEAD(cipherID CipherID, key []byte) (cipher.AEAD, error) {
	switch cipherID {
	case CipherXChaCha20Poly1305:
		return chacha20poly1305.NewX(key)
	case CipherAES256GCM:
		block, err := aes.NewCipher(key)
		if err != nil {
			return nil, fmt.Errorf("aes cipher: %w", err)
		}
		return cipher.NewGCM(block)
	default:
		return nil, fmt.Errorf("%w: cipher id %d", apperrors.ErrUnsupportedEncryption, cipherID)
	}
}

// chunkNonce derives the nonce for one chunk: the base nonce's prefix followed
// by the chunk index in little-endian order. A fresh random base nonce is
// generated for every encryption, so a key+nonce pair is never reused across
// files, and the index is unique within one file.
func chunkNonce(base []byte, index uint64) []byte {
	nonce := make([]byte, len(base))
	copy(nonce, base)
	binary.LittleEndian.PutUint64(nonce[len(nonce)-8:], index)
	return nonce
}

// chunkAAD binds the exact header bytes, the chunk index, the final flag, and
// the chunk plaintext length.
func chunkAAD(headerRaw []byte, index uint64, final bool, plaintextLen uint64) []byte {
	aad := make([]byte, 0, len(headerRaw)+17)
	aad = append(aad, headerRaw...)
	aad = binary.LittleEndian.AppendUint64(aad, index)
	if final {
		aad = append(aad, 1)
	} else {
		aad = append(aad, 0)
	}
	aad = binary.LittleEndian.AppendUint64(aad, plaintextLen)
	return aad
}

// Encrypt reads plaintext from r and writes the encrypted container to w.
//
// The plaintext is streamed in fixed-size chunks, so memory stays bounded by
// one chunk plus the KDF memory. An empty plaintext still produces one
// authenticated final chunk.
func Encrypt(r io.Reader, w io.Writer, opts EncryptOptions) error {
	opts = opts.withDefaults()
	if len(opts.Passphrase) == 0 {
		return apperrors.ErrEncryptionKeyRequired
	}
	if _, err := opts.Cipher.NonceSize(); err != nil {
		return err
	}
	if opts.ChunkSize < MinChunkSize || opts.ChunkSize > MaxChunkSize {
		return fmt.Errorf("%w: chunk size %d outside [%d, %d]", apperrors.ErrInvalidArgument, opts.ChunkSize, MinChunkSize, MaxChunkSize)
	}
	if opts.Parallelism > MaxParallelism || opts.Time > MaxTime || opts.MemoryKiB > MaxMemoryKiB {
		return fmt.Errorf("%w: memory=%d KiB time=%d parallelism=%d (caps: %d KiB, %d, %d)",
			apperrors.ErrKDFParamsExceeded, opts.MemoryKiB, opts.Time, opts.Parallelism, MaxMemoryKiB, MaxTime, MaxParallelism)
	}

	salt := make([]byte, SaltSize)
	if _, err := rand.Read(salt); err != nil {
		return fmt.Errorf("generate salt: %w", err)
	}
	nonceSize, _ := opts.Cipher.NonceSize()
	baseNonce := make([]byte, nonceSize)
	if _, err := rand.Read(baseNonce); err != nil {
		return fmt.Errorf("generate nonce: %w", err)
	}

	h := &Header{
		Version:     FormatVersion,
		Cipher:      opts.Cipher,
		KDF:         KDFArgon2id,
		ChunkSize:   opts.ChunkSize,
		Salt:        salt,
		MemoryKiB:   opts.MemoryKiB,
		Time:        opts.Time,
		Parallelism: opts.Parallelism,
		KeyLen:      KeySize,
		NonceLen:    uint8(nonceSize),
		BaseNonce:   baseNonce,
	}
	headerRaw := h.Encode()
	if _, err := w.Write(headerRaw); err != nil {
		return fmt.Errorf("write header: %w", err)
	}

	key := deriveKey(opts.Passphrase, salt, opts.Time, opts.MemoryKiB, opts.Parallelism)
	defer Zero(key)
	aead, err := newAEAD(opts.Cipher, key)
	if err != nil {
		return err
	}

	plain := make([]byte, opts.ChunkSize)
	for index := uint64(0); ; index++ {
		n, readErr := io.ReadFull(r, plain)
		if readErr != nil && readErr != io.EOF && readErr != io.ErrUnexpectedEOF {
			return fmt.Errorf("read plaintext chunk %d: %w", index, readErr)
		}
		final := readErr == io.EOF || readErr == io.ErrUnexpectedEOF
		if err := writeChunk(w, aead, baseNonce, headerRaw, index, final, plain[:n]); err != nil {
			return err
		}
		if final {
			return nil
		}
	}
}

// writeChunk seals and writes one chunk record: a flags byte, a four-byte
// little-endian sealed length, then the sealed bytes.
func writeChunk(w io.Writer, aead cipher.AEAD, baseNonce, headerRaw []byte, index uint64, final bool, plain []byte) error {
	nonce := chunkNonce(baseNonce, index)
	aad := chunkAAD(headerRaw, index, final, uint64(len(plain)))
	sealed := aead.Seal(nil, nonce, plain, aad)

	var flags byte
	if final {
		flags = chunkFinalFlag
	}
	record := make([]byte, chunkFlagsSize+chunkLengthSize+len(sealed))
	record[0] = flags
	binary.LittleEndian.PutUint32(record[chunkFlagsSize:chunkFlagsSize+chunkLengthSize], uint32(len(sealed)))
	copy(record[chunkFlagsSize+chunkLengthSize:], sealed)
	if _, err := w.Write(record); err != nil {
		return fmt.Errorf("write chunk %d: %w", index, err)
	}
	return nil
}

// Decrypt reads an encrypted container from r and writes the verified plaintext
// to w. A wrong passphrase and any modified header or ciphertext return the
// same ErrDecryptFailed error, so the failure is not an oracle.
func Decrypt(r io.Reader, w io.Writer, passphrase []byte) error {
	if len(passphrase) == 0 {
		return apperrors.ErrEncryptionKeyRequired
	}
	h, err := ReadHeader(r)
	if err != nil {
		return err
	}
	headerRaw := h.rawHeader()

	key := deriveKey(passphrase, h.Salt, h.Time, h.MemoryKiB, h.Parallelism)
	defer Zero(key)
	aead, err := newAEAD(h.Cipher, key)
	if err != nil {
		return err
	}

	for index := uint64(0); ; index++ {
		flags, sealed, err := readChunkRecord(r, index, h.ChunkSize)
		if err != nil {
			return err
		}
		final := flags&chunkFinalFlag != 0
		if flags&^chunkFinalFlag != 0 {
			return fmt.Errorf("%w: chunk %d has unknown flags %d", apperrors.ErrInvalidEncryptedFile, index, flags)
		}
		plainLen := uint64(len(sealed)) - TagSize
		if !final && plainLen != uint64(h.ChunkSize) {
			return fmt.Errorf("%w: non-final chunk %d has plaintext length %d", apperrors.ErrInvalidEncryptedFile, index, plainLen)
		}
		nonce := chunkNonce(h.BaseNonce, index)
		aad := chunkAAD(headerRaw, index, final, plainLen)
		plain, err := aead.Open(nil, nonce, sealed, aad)
		if err != nil {
			return fmt.Errorf("%w: chunk %d authentication failed", apperrors.ErrDecryptFailed, index)
		}
		if final {
			var trailing [1]byte
			if n, err := r.Read(trailing[:]); n > 0 || (err != nil && err != io.EOF) {
				return fmt.Errorf("%w: trailing bytes after final chunk", apperrors.ErrInvalidEncryptedFile)
			}
		}
		if _, err := w.Write(plain); err != nil {
			return fmt.Errorf("write plaintext chunk %d: %w", index, err)
		}
		if final {
			break
		}
	}
	return nil
}

// readChunkRecord reads one chunk record and validates its length against the
// header's chunk size before allocating the sealed buffer.
func readChunkRecord(r io.Reader, index uint64, chunkSize uint32) (byte, []byte, error) {
	var head [chunkFlagsSize + chunkLengthSize]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return 0, nil, fmt.Errorf("%w: read chunk %d header: %v", apperrors.ErrDecryptFailed, index, err)
	}
	flags := head[0]
	sealedLen := binary.LittleEndian.Uint32(head[chunkFlagsSize:])
	maxSealed := uint64(chunkSize) + TagSize
	if uint64(sealedLen) < TagSize || uint64(sealedLen) > maxSealed {
		return 0, nil, fmt.Errorf("%w: chunk %d sealed length %d outside [%d, %d]",
			apperrors.ErrInvalidEncryptedFile, index, sealedLen, TagSize, maxSealed)
	}
	sealed := make([]byte, sealedLen)
	if _, err := io.ReadFull(r, sealed); err != nil {
		return 0, nil, fmt.Errorf("%w: read chunk %d: %v", apperrors.ErrDecryptFailed, index, err)
	}
	return flags, sealed, nil
}
