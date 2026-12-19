package encfile

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// fastOptions returns encryption options with small KDF parameters so tests
// stay quick while exercising the same code path.
func fastOptions(cipher CipherID) EncryptOptions {
	return EncryptOptions{
		Cipher:      cipher,
		ChunkSize:   MinChunkSize,
		MemoryKiB:   8 * 1024,
		Time:        1,
		Parallelism: 1,
		Passphrase:  []byte("correct horse battery staple"),
	}
}

// encryptBytes encrypts plaintext with opts and returns the container bytes.
func encryptBytes(t *testing.T, plain []byte, opts EncryptOptions) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := Encrypt(bytes.NewReader(plain), &out, opts); err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	return out.Bytes()
}

// decryptBytes decrypts container bytes with passphrase.
func decryptBytes(container, passphrase []byte) ([]byte, error) {
	var out bytes.Buffer
	err := Decrypt(bytes.NewReader(container), &out, passphrase)
	return out.Bytes(), err
}

func TestRoundTripBothCiphers(t *testing.T) {
	plain := bytes.Repeat([]byte("secret payload line\n"), 500)
	for _, cipherID := range []CipherID{CipherXChaCha20Poly1305, CipherAES256GCM} {
		t.Run(cipherID.String(), func(t *testing.T) {
			opts := fastOptions(cipherID)
			container := encryptBytes(t, plain, opts)
			if bytes.Contains(container, []byte("secret payload")) {
				t.Fatal("ciphertext contains plaintext")
			}
			got, err := decryptBytes(container, opts.Passphrase)
			if err != nil {
				t.Fatalf("Decrypt: %v", err)
			}
			if !bytes.Equal(got, plain) {
				t.Fatal("round trip mismatch")
			}
		})
	}
}

func TestRoundTripEmptyAndExactChunkBoundary(t *testing.T) {
	cases := map[string][]byte{
		"empty":         {},
		"one byte":      {0x41},
		"exact chunk":   bytes.Repeat([]byte("a"), MinChunkSize),
		"chunk plus 1":  bytes.Repeat([]byte("b"), MinChunkSize+1),
		"two full":      bytes.Repeat([]byte("c"), 2*MinChunkSize),
		"two plus tail": bytes.Repeat([]byte("d"), 2*MinChunkSize+7),
	}
	for name, plain := range cases {
		t.Run(name, func(t *testing.T) {
			opts := fastOptions(CipherXChaCha20Poly1305)
			container := encryptBytes(t, plain, opts)
			got, err := decryptBytes(container, opts.Passphrase)
			if err != nil {
				t.Fatalf("Decrypt: %v", err)
			}
			if !bytes.Equal(got, plain) {
				t.Fatalf("round trip mismatch: got %d bytes, want %d", len(got), len(plain))
			}
		})
	}
}

func TestHeaderCarriesParameters(t *testing.T) {
	opts := fastOptions(CipherAES256GCM)
	container := encryptBytes(t, []byte("x"), opts)
	h, err := ReadHeader(bytes.NewReader(container))
	if err != nil {
		t.Fatalf("ReadHeader: %v", err)
	}
	if h.Version != FormatVersion || h.Cipher != CipherAES256GCM || h.KDF != KDFArgon2id {
		t.Fatalf("unexpected header identity: %+v", h)
	}
	if h.ChunkSize != opts.ChunkSize || h.MemoryKiB != opts.MemoryKiB || h.Time != opts.Time || h.Parallelism != opts.Parallelism {
		t.Fatalf("header parameters do not match options: %+v", h)
	}
	if len(h.Salt) != SaltSize || len(h.BaseNonce) != 12 || h.KeyLen != KeySize || h.NonceLen != 12 {
		t.Fatalf("unexpected header sizes: %+v", h)
	}
}

func TestWrongPassphraseRejected(t *testing.T) {
	opts := fastOptions(CipherXChaCha20Poly1305)
	container := encryptBytes(t, []byte("secret"), opts)
	_, err := decryptBytes(container, []byte("wrong passphrase"))
	if !errors.Is(err, apperrors.ErrDecryptFailed) {
		t.Fatalf("want ErrDecryptFailed, got %v", err)
	}
}

func TestCorruptedCiphertextRejected(t *testing.T) {
	opts := fastOptions(CipherXChaCha20Poly1305)
	container := encryptBytes(t, bytes.Repeat([]byte("z"), MinChunkSize*2), opts)
	// Flip a byte inside the first chunk's sealed bytes.
	headerLen := len(container) - (chunkFlagsSize + chunkLengthSize + MinChunkSize + TagSize) - (chunkFlagsSize + chunkLengthSize + MinChunkSize + TagSize)
	corrupt := append([]byte(nil), container...)
	corrupt[headerLen+chunkFlagsSize+chunkLengthSize+5] ^= 0xff
	_, err := decryptBytes(corrupt, opts.Passphrase)
	if !errors.Is(err, apperrors.ErrDecryptFailed) {
		t.Fatalf("want ErrDecryptFailed, got %v", err)
	}
}

func TestCorruptedHeaderRejected(t *testing.T) {
	opts := fastOptions(CipherXChaCha20Poly1305)
	container := encryptBytes(t, []byte("secret"), opts)

	mutations := map[string]func([]byte){
		"bad magic":          func(b []byte) { b[0] = 'X' },
		"unknown version":    func(b []byte) { b[4] = 99 },
		"unknown cipher":     func(b []byte) { b[5] = 99 },
		"unknown kdf":        func(b []byte) { b[6] = 99 },
		"bad salt length":    func(b []byte) { b[11] = 8 },
		"bad nonce length":   func(b []byte) { b[38] = 12 },
		"bad key length":     func(b []byte) { b[37] = 16 },
		"chunk size too low": func(b []byte) { binary.LittleEndian.PutUint32(b[7:11], 1) },
		"zero time":          func(b []byte) { binary.LittleEndian.PutUint32(b[32:36], 0) },
		"zero parallelism":   func(b []byte) { b[36] = 0 },
	}
	for name, mutate := range mutations {
		t.Run(name, func(t *testing.T) {
			corrupt := append([]byte(nil), container...)
			mutate(corrupt)
			_, err := decryptBytes(corrupt, opts.Passphrase)
			if err == nil {
				t.Fatal("expected rejection")
			}
			if errors.Is(err, apperrors.ErrDecryptFailed) {
				t.Fatalf("header corruption should be rejected before decryption, got %v", err)
			}
		})
	}
}

func TestHeaderTamperFailsAuthentication(t *testing.T) {
	opts := fastOptions(CipherXChaCha20Poly1305)
	container := encryptBytes(t, []byte("secret"), opts)
	// Change a KDF parameter within the caps: the header parses, but the AAD
	// bound into the chunk no longer matches, so authentication fails.
	corrupt := append([]byte(nil), container...)
	binary.LittleEndian.PutUint32(corrupt[28:32], opts.MemoryKiB+1024)
	_, err := decryptBytes(corrupt, opts.Passphrase)
	if !errors.Is(err, apperrors.ErrDecryptFailed) {
		t.Fatalf("want ErrDecryptFailed, got %v", err)
	}
}

func TestKDFParamsAboveCapsRejected(t *testing.T) {
	opts := fastOptions(CipherXChaCha20Poly1305)
	container := encryptBytes(t, []byte("secret"), opts)

	cases := map[string]func([]byte){
		"memory":      func(b []byte) { binary.LittleEndian.PutUint32(b[28:32], MaxMemoryKiB+1) },
		"time":        func(b []byte) { binary.LittleEndian.PutUint32(b[32:36], MaxTime+1) },
		"parallelism": func(b []byte) { b[36] = MaxParallelism + 1 },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			corrupt := append([]byte(nil), container...)
			mutate(corrupt)
			_, err := decryptBytes(corrupt, opts.Passphrase)
			if !errors.Is(err, apperrors.ErrKDFParamsExceeded) {
				t.Fatalf("want ErrKDFParamsExceeded, got %v", err)
			}
		})
	}
}

func TestEncryptRejectsParamsAboveCaps(t *testing.T) {
	opts := fastOptions(CipherXChaCha20Poly1305)
	opts.MemoryKiB = MaxMemoryKiB + 1
	var out bytes.Buffer
	err := Encrypt(bytes.NewReader([]byte("x")), &out, opts)
	if !errors.Is(err, apperrors.ErrKDFParamsExceeded) {
		t.Fatalf("want ErrKDFParamsExceeded, got %v", err)
	}
}

func TestChunkReorderDuplicateTruncateRejected(t *testing.T) {
	opts := fastOptions(CipherXChaCha20Poly1305)
	plain := bytes.Repeat([]byte("q"), MinChunkSize*2)
	container := encryptBytes(t, plain, opts)
	headerLen := len(container) - 2*(chunkFlagsSize+chunkLengthSize+MinChunkSize+TagSize)
	header := container[:headerLen]
	chunkLen := chunkFlagsSize + chunkLengthSize + MinChunkSize + TagSize
	first := container[headerLen : headerLen+chunkLen]
	second := container[headerLen+chunkLen:]

	t.Run("reorder", func(t *testing.T) {
		swapped := append(append(append([]byte(nil), header...), second...), first...)
		if _, err := decryptBytes(swapped, opts.Passphrase); err == nil {
			t.Fatal("reordered chunks accepted")
		}
	})
	t.Run("duplicate", func(t *testing.T) {
		dup := append(append(append([]byte(nil), header...), first...), first...)
		if _, err := decryptBytes(dup, opts.Passphrase); err == nil {
			t.Fatal("duplicated chunk accepted")
		}
	})
	t.Run("truncate", func(t *testing.T) {
		trunc := append(append([]byte(nil), header...), first...)
		if _, err := decryptBytes(trunc, opts.Passphrase); err == nil {
			t.Fatal("truncated container accepted")
		}
	})
	t.Run("trailing bytes", func(t *testing.T) {
		trailing := append(append([]byte(nil), container...), 0x00)
		if _, err := decryptBytes(trailing, opts.Passphrase); err == nil {
			t.Fatal("trailing bytes accepted")
		}
	})
}

func TestReadKeyFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "key")
	if err := os.WriteFile(good, []byte("my passphrase\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ReadKeyFile(good)
	if err != nil {
		t.Fatalf("ReadKeyFile: %v", err)
	}
	if string(got) != "my passphrase" {
		t.Fatalf("got %q", got)
	}

	loose := filepath.Join(dir, "loose")
	if err := os.WriteFile(loose, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadKeyFile(loose); !errors.Is(err, apperrors.ErrInvalidKeyFile) {
		t.Fatalf("want ErrInvalidKeyFile for loose permissions, got %v", err)
	}

	empty := filepath.Join(dir, "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadKeyFile(empty); !errors.Is(err, apperrors.ErrInvalidKeyFile) {
		t.Fatalf("want ErrInvalidKeyFile for empty file, got %v", err)
	}
}
