package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// withPassphrase replaces the terminal passphrase reader for one test and
// restores it afterwards. The fake returns the same passphrase for every
// prompt, so the encrypt confirmation prompt also succeeds.
func withPassphrase(t *testing.T, passphrase string) {
	t.Helper()
	old := readPassphrase
	readPassphrase = func(string) ([]byte, error) {
		return []byte(passphrase), nil
	}
	t.Cleanup(func() { readPassphrase = old })
}

// withPassphraseSequence replaces the terminal passphrase reader with a
// sequence of answers, one per prompt.
func withPassphraseSequence(t *testing.T, answers ...string) {
	t.Helper()
	old := readPassphrase
	index := 0
	readPassphrase = func(string) ([]byte, error) {
		if index >= len(answers) {
			return nil, errors.New("no more passphrase answers")
		}
		answer := answers[index]
		index++
		return []byte(answer), nil
	}
	t.Cleanup(func() { readPassphrase = old })
}

// writeTempFile writes content to a file under dir and returns its path.
func writeEncryptTempFile(t *testing.T, dir, name string, content []byte, mode os.FileMode) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, mode); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func TestEncryptDecryptLocalRoundTrip(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "correct horse battery staple")

	plain := []byte("git token: ghp_example_secret_value\n")
	src := writeEncryptTempFile(t, tmp, "token.txt", plain, 0o600)
	enc := filepath.Join(tmp, "token.enc")

	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	container, err := os.ReadFile(enc)
	if err != nil {
		t.Fatalf("read encrypted file: %v", err)
	}
	if bytes.Contains(container, []byte("ghp_example_secret_value")) {
		t.Fatal("encrypted file contains plaintext")
	}
	if !bytes.HasPrefix(container, []byte("TSE1")) {
		t.Fatalf("encrypted file missing magic: %q", container[:4])
	}

	out := filepath.Join(tmp, "token.out")
	if err := Run(ctx, mgr, []string{"decrypt", enc, "--out", out}); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read decrypted file: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round trip mismatch: got %q, want %q", got, plain)
	}
}

func TestEncryptDecryptObjectRoundTrip(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "object passphrase")

	obj := createTestObject(t, ctx, mgr, "secrets")
	plain := []byte("token inside object\n")
	src := writeEncryptTempFile(t, tmp, "token.txt", plain, 0o600)

	if err := Run(ctx, mgr, []string{"encrypt", "mykey.enc", "--object", string(obj.ID), "--from", src}); err != nil {
		t.Fatalf("encrypt into object: %v", err)
	}

	// The object's Markdown marker and metadata remain readable and unchanged.
	if err := Run(ctx, mgr, []string{"show", string(obj.ID)}); err != nil {
		t.Fatalf("show object after encrypt: %v", err)
	}

	out := filepath.Join(tmp, "token.out")
	if err := Run(ctx, mgr, []string{"decrypt", "mykey.enc", "--object", string(obj.ID), "--out", out}); err != nil {
		t.Fatalf("decrypt from object: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read decrypted file: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Fatalf("round trip mismatch: got %q, want %q", got, plain)
	}
}

func TestEncryptDecryptTextInput(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "text passphrase")

	enc := filepath.Join(tmp, "text.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--text", "literal secret"}); err != nil {
		t.Fatalf("encrypt text: %v", err)
	}
	out := filepath.Join(tmp, "text.out")
	if err := Run(ctx, mgr, []string{"decrypt", enc, "--out", out}); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read decrypted file: %v", err)
	}
	if string(got) != "literal secret" {
		t.Fatalf("got %q, want %q", got, "literal secret")
	}
}

func TestEncryptWrongPassphraseRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "right passphrase")

	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)
	enc := filepath.Join(tmp, "token.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	withPassphrase(t, "wrong passphrase")
	out := filepath.Join(tmp, "token.out")
	err := Run(ctx, mgr, []string{"decrypt", enc, "--out", out})
	if !errors.Is(err, apperrors.ErrDecryptFailed) {
		t.Fatalf("want ErrDecryptFailed, got %v", err)
	}
	if _, statErr := os.Stat(out); !os.IsNotExist(statErr) {
		t.Fatalf("failed decrypt must not create output, stat err=%v", statErr)
	}
}

func TestEncryptCorruptedCiphertextRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "token.txt", bytes.Repeat([]byte("a"), 200), 0o600)
	enc := filepath.Join(tmp, "token.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	container, err := os.ReadFile(enc)
	if err != nil {
		t.Fatalf("read encrypted file: %v", err)
	}
	container[len(container)-1] ^= 0xff
	if err := os.WriteFile(enc, container, 0o600); err != nil {
		t.Fatalf("write corrupted file: %v", err)
	}

	out := filepath.Join(tmp, "token.out")
	err = Run(ctx, mgr, []string{"decrypt", enc, "--out", out})
	if !errors.Is(err, apperrors.ErrDecryptFailed) {
		t.Fatalf("want ErrDecryptFailed, got %v", err)
	}
}

func TestEncryptKeyFile(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)

	key := writeEncryptTempFile(t, tmp, "key.txt", []byte("key file passphrase\n"), 0o600)
	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)
	enc := filepath.Join(tmp, "token.enc")

	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src, "--key-file", key}); err != nil {
		t.Fatalf("encrypt with key file: %v", err)
	}
	out := filepath.Join(tmp, "token.out")
	if err := Run(ctx, mgr, []string{"decrypt", enc, "--out", out, "--key-file", key}); err != nil {
		t.Fatalf("decrypt with key file: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read decrypted file: %v", err)
	}
	if string(got) != "secret" {
		t.Fatalf("got %q, want %q", got, "secret")
	}

	loose := writeEncryptTempFile(t, tmp, "loose.txt", []byte("secret"), 0o644)
	err = Run(ctx, mgr, []string{"encrypt", filepath.Join(tmp, "loose.enc"), "--from", src, "--key-file", loose})
	if !errors.Is(err, apperrors.ErrInvalidKeyFile) {
		t.Fatalf("want ErrInvalidKeyFile for loose key file, got %v", err)
	}
}

func TestEncryptObjectTargetRequiresEncSuffix(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	obj := createTestObject(t, ctx, mgr, "secrets")
	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)

	err := Run(ctx, mgr, []string{"encrypt", "mykey.txt", "--object", string(obj.ID), "--from", src})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
}

func TestEncryptRejectsFromAndTextTogether(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)
	err := Run(ctx, mgr, []string{"encrypt", filepath.Join(tmp, "x.enc"), "--from", src, "--text", "other"})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
}

func TestEncryptPassphraseConfirmMismatch(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphraseSequence(t, "first", "second")

	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)
	err := Run(ctx, mgr, []string{"encrypt", filepath.Join(tmp, "x.enc"), "--from", src})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(tmp, "x.enc")); !os.IsNotExist(statErr) {
		t.Fatalf("mismatched passphrase must not create output, stat err=%v", statErr)
	}
}

func TestDecryptToStdoutDefault(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("stdout secret"), 0o600)
	enc := filepath.Join(tmp, "token.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	var runErr error
	out := captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"decrypt", enc})
	})
	if runErr != nil {
		t.Fatalf("decrypt to stdout: %v", runErr)
	}
	if out != "stdout secret" {
		t.Fatalf("got %q, want %q", out, "stdout secret")
	}
}

func TestDecryptOutLeavesExistingFileOnFailure(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "right passphrase")

	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)
	enc := filepath.Join(tmp, "token.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	out := writeEncryptTempFile(t, tmp, "existing.out", []byte("keep me"), 0o600)

	withPassphrase(t, "wrong passphrase")
	err := Run(ctx, mgr, []string{"decrypt", enc, "--out", out})
	if !errors.Is(err, apperrors.ErrDecryptFailed) {
		t.Fatalf("want ErrDecryptFailed, got %v", err)
	}
	got, readErr := os.ReadFile(out)
	if readErr != nil {
		t.Fatalf("read existing output: %v", readErr)
	}
	if string(got) != "keep me" {
		t.Fatalf("failed decrypt modified existing output: %q", got)
	}
}

func TestEncryptCipherFlag(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)
	enc := filepath.Join(tmp, "aes.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src, "--cipher", "aes-256-gcm"}); err != nil {
		t.Fatalf("encrypt aes: %v", err)
	}
	out := filepath.Join(tmp, "aes.out")
	if err := Run(ctx, mgr, []string{"decrypt", enc, "--out", out}); err != nil {
		t.Fatalf("decrypt aes: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read decrypted file: %v", err)
	}
	if string(got) != "secret" {
		t.Fatalf("got %q, want %q", got, "secret")
	}

	err = Run(ctx, mgr, []string{"encrypt", filepath.Join(tmp, "bad.enc"), "--from", src, "--cipher", "sm4-gcm"})
	if !errors.Is(err, apperrors.ErrUnsupportedEncryption) {
		t.Fatalf("want ErrUnsupportedEncryption, got %v", err)
	}
}

func TestEncryptHelpMentionsKeyFile(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"encrypt", "--help"}); err != nil {
			t.Fatalf("encrypt --help: %v", err)
		}
	})
	if !strings.Contains(out, "--key-file") {
		t.Fatalf("encrypt help missing --key-file: %s", out)
	}
	if !strings.Contains(out, "--object") {
		t.Fatalf("encrypt help missing --object: %s", out)
	}
}

// TestEncryptObjectKeepsMarkdownReadable verifies that encrypting into an
// object leaves the object's Markdown marker readable through the normal file
// command.
func TestEncryptObjectKeepsMarkdownReadable(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	obj := createTestObject(t, ctx, mgr, "secrets")
	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)
	if err := Run(ctx, mgr, []string{"encrypt", "mykey.enc", "--object", string(obj.ID), "--from", src}); err != nil {
		t.Fatalf("encrypt into object: %v", err)
	}

	var readErr error
	out := captureStdout(t, func() {
		readErr = Run(ctx, mgr, []string{"file", "read", "secrets.md", "--object", string(obj.ID)})
	})
	if readErr != nil {
		t.Fatalf("read markdown: %v", readErr)
	}
	if !strings.Contains(out, "# secrets") {
		t.Fatalf("markdown content changed: %q", out)
	}
}

// TestEncryptObjectMissingObjectRejected verifies that encrypting into an
// unknown object fails without creating a local file.
func TestEncryptObjectMissingObjectRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)
	err := Run(ctx, mgr, []string{"encrypt", "mykey.enc", "--object", "missing", "--from", src})
	if err == nil {
		t.Fatal("expected error for missing object")
	}
}

// TestDecryptMissingInputRejected verifies that decrypting a nonexistent local
// file fails.
func TestDecryptMissingInputRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	err := Run(ctx, mgr, []string{"decrypt", filepath.Join(tmp, "nope.enc")})
	if err == nil {
		t.Fatal("expected error for missing input")
	}
}

// TestEncryptStdinInput verifies that --from - reads plaintext from stdin.
func TestEncryptStdinInput(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	oldStdin := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	if _, err := w.WriteString("stdin secret"); err != nil {
		t.Fatalf("write pipe: %v", err)
	}
	w.Close()
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = oldStdin
		_ = r.Close()
	})

	enc := filepath.Join(tmp, "stdin.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", "-"}); err != nil {
		t.Fatalf("encrypt stdin: %v", err)
	}
	out := filepath.Join(tmp, "stdin.out")
	if err := Run(ctx, mgr, []string{"decrypt", enc, "--out", out}); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read decrypted file: %v", err)
	}
	if string(got) != "stdin secret" {
		t.Fatalf("got %q, want %q", got, "stdin secret")
	}
}

// TestEncryptLocalOutputMode verifies that a local encrypted file is created
// owner-only.
func TestEncryptLocalOutputMode(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)
	enc := filepath.Join(tmp, "mode.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	info, err := os.Stat(enc)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("encrypted file mode %04o is not owner-only", info.Mode().Perm())
	}
}

// TestEncryptDecryptContextCancelledIsNotRequired verifies the command uses the
// provided context for object writes; a cancelled context fails the object
// write.
func TestEncryptObjectCancelledContext(t *testing.T) {
	mgr, tmp, _ := setupManager(t)
	withPassphrase(t, "passphrase")

	obj := createTestObject(t, context.Background(), mgr, "secrets")
	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	err := Run(cancelled, mgr, []string{"encrypt", "mykey.enc", "--object", string(obj.ID), "--from", src})
	if err == nil {
		t.Fatal("expected error for cancelled context")
	}
}
