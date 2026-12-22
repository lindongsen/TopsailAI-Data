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

// TestEncryptRefusesExistingLocalTarget verifies that encrypting over an
// existing local file is refused unless --force is given, and that the
// existing file is left untouched.
func TestEncryptRefusesExistingLocalTarget(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("new secret"), 0o600)
	enc := writeEncryptTempFile(t, tmp, "token.enc", []byte("keep me"), 0o600)

	err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src})
	if !errors.Is(err, apperrors.ErrObjectExists) {
		t.Fatalf("want ErrObjectExists, got %v", err)
	}
	got, readErr := os.ReadFile(enc)
	if readErr != nil || string(got) != "keep me" {
		t.Fatalf("existing target changed: %q, %v", got, readErr)
	}

	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src, "--force"}); err != nil {
		t.Fatalf("encrypt --force: %v", err)
	}
	container, readErr := os.ReadFile(enc)
	if readErr != nil || !bytes.HasPrefix(container, []byte("TSE1")) {
		t.Fatalf("forced encrypt did not replace target: %v", readErr)
	}
}

// TestEncryptRefusesExistingObjectTarget verifies the same overwrite guard for
// a file inside an object.
func TestEncryptRefusesExistingObjectTarget(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	obj := createTestObject(t, ctx, mgr, "secrets")
	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("secret"), 0o600)
	if err := Run(ctx, mgr, []string{"encrypt", "mykey.enc", "--object", string(obj.ID), "--from", src}); err != nil {
		t.Fatalf("first encrypt: %v", err)
	}
	err := Run(ctx, mgr, []string{"encrypt", "mykey.enc", "--object", string(obj.ID), "--from", src})
	if !errors.Is(err, apperrors.ErrObjectExists) {
		t.Fatalf("want ErrObjectExists, got %v", err)
	}
	if err := Run(ctx, mgr, []string{"encrypt", "mykey.enc", "--object", string(obj.ID), "--from", src, "--force"}); err != nil {
		t.Fatalf("forced encrypt into object: %v", err)
	}
}

// TestDecryptOutDashWritesStdout verifies that --out - writes to stdout and
// does not create a file named "-".
func TestDecryptOutDashWritesStdout(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "token.txt", []byte("dash secret"), 0o600)
	enc := filepath.Join(tmp, "token.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })

	var runErr error
	out := captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"decrypt", enc, "--out", "-"})
	})
	if runErr != nil {
		t.Fatalf("decrypt --out -: %v", runErr)
	}
	if out != "dash secret" {
		t.Fatalf("got %q, want %q", out, "dash secret")
	}
	if _, statErr := os.Stat(filepath.Join(tmp, "-")); !os.IsNotExist(statErr) {
		t.Fatalf("--out - created a file named -: %v", statErr)
	}
}

// TestEncryptEmptyRedirectedStdinRejected verifies that an empty pipe is
// refused instead of silently encrypting nothing.
func TestEncryptEmptyRedirectedStdinRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	oldStdin := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	w.Close()
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = oldStdin
		_ = r.Close()
	})

	enc := filepath.Join(tmp, "empty.enc")
	err = Run(ctx, mgr, []string{"encrypt", enc})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if _, statErr := os.Stat(enc); !os.IsNotExist(statErr) {
		t.Fatalf("empty stdin created output: %v", statErr)
	}
}

// TestEncryptFromDashEmptyStdinRejected verifies that --from - with an empty
// pipe is refused instead of encrypting empty plaintext. This is the control
// for the shared stdin emptiness check: without it the --from - path bypasses
// the check and writes an 84-byte container for zero bytes of input.
func TestEncryptFromDashEmptyStdinRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	oldStdin := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	w.Close()
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = oldStdin
		_ = r.Close()
	})

	enc := filepath.Join(tmp, "dash-empty.enc")
	err = Run(ctx, mgr, []string{"encrypt", enc, "--from", "-"})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if _, statErr := os.Stat(enc); !os.IsNotExist(statErr) {
		t.Fatalf("empty --from - stdin created output: %v", statErr)
	}
}

// TestEncryptTextEmptyEncryptsEmptyContent verifies that --text "" remains the
// explicit way to encrypt empty plaintext, so the stdin refusal does not remove
// the ability to produce an empty container.
func TestEncryptTextEmptyEncryptsEmptyContent(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	enc := filepath.Join(tmp, "text-empty.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--text", ""}); err != nil {
		t.Fatalf("encrypt --text \"\": %v", err)
	}
	out := filepath.Join(tmp, "text-empty.out")
	if err := Run(ctx, mgr, []string{"decrypt", enc, "--out", out}); err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read decrypted file: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("got %d bytes, want 0", len(got))
	}
}

// TestEncryptHelpListsFlagsDefaultsAndExamples verifies that the help text
// names every flag, its default, and at least one example.
func TestEncryptHelpListsFlagsDefaultsAndExamples(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"encrypt", "--help"}); err != nil {
			t.Fatalf("encrypt --help: %v", err)
		}
	})
	for _, want := range []string{"--from", "--text", "--object", "--cipher", "--key-file", "--force", "xchacha20-poly1305 (default)", "Examples:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("encrypt help missing %q:\n%s", want, out)
		}
	}
}

// TestDecryptHelpListsFlagsDefaultsAndExamples verifies the decrypt help text.
func TestDecryptHelpListsFlagsDefaultsAndExamples(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	out := captureStdout(t, func() {
		if err := Run(ctx, mgr, []string{"decrypt", "--help"}); err != nil {
			t.Fatalf("decrypt --help: %v", err)
		}
	})
	for _, want := range []string{"--object", "--out", "--key-file", "stdout", "Examples:"} {
		if !strings.Contains(out, want) {
			t.Fatalf("decrypt help missing %q:\n%s", want, out)
		}
	}
}

// TestPassphraseInputPrefersControllingTerminal verifies that the passphrase
// prompt reads the controlling terminal rather than stdin, so --from - and the
// prompt do not share one stream.
func TestPassphraseInputPrefersControllingTerminal(t *testing.T) {
	tty, err := os.CreateTemp(t.TempDir(), "tty")
	if err != nil {
		t.Fatalf("create fake tty: %v", err)
	}
	oldOpen := openControllingTerminal
	openControllingTerminal = func() (*os.File, error) { return tty, nil }
	t.Cleanup(func() { openControllingTerminal = oldOpen })

	fd, closeInput, err := passphraseInput()
	if err != nil {
		t.Fatalf("passphraseInput: %v", err)
	}
	if fd != int(tty.Fd()) {
		t.Fatalf("fd = %d, want tty fd %d", fd, tty.Fd())
	}
	closeInput()
	if _, statErr := os.Stat(tty.Name()); statErr != nil {
		t.Fatalf("closeInput removed the tty file: %v", statErr)
	}
}

// TestPassphraseInputWithoutTerminalRejected verifies that a non-terminal
// stdin with no controlling terminal returns the key-required error.
func TestPassphraseInputWithoutTerminalRejected(t *testing.T) {
	oldOpen := openControllingTerminal
	openControllingTerminal = func() (*os.File, error) { return nil, errors.New("no tty") }
	t.Cleanup(func() { openControllingTerminal = oldOpen })

	oldStdin := os.Stdin
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("pipe: %v", err)
	}
	w.Close()
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = oldStdin
		_ = r.Close()
	})

	if _, _, err := passphraseInput(); !errors.Is(err, apperrors.ErrEncryptionKeyRequired) {
		t.Fatalf("want ErrEncryptionKeyRequired, got %v", err)
	}
}

// TestDecryptTrailingBytesWritesNothingToStdout verifies that a malformed
// multi-chunk container is fully checked before stdout receives plaintext.
func TestDecryptTrailingBytesWritesNothingToStdout(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	plain := bytes.Repeat([]byte("payload"), 20000)
	src := writeEncryptTempFile(t, tmp, "large.txt", plain, 0o600)
	enc := filepath.Join(tmp, "large.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	f, err := os.OpenFile(enc, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatalf("open encrypted file: %v", err)
	}
	if _, err := f.Write([]byte{0}); err != nil {
		_ = f.Close()
		t.Fatalf("append trailing byte: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close encrypted file: %v", err)
	}

	var runErr error
	out := captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"decrypt", enc})
	})
	if !errors.Is(runErr, apperrors.ErrInvalidEncryptedFile) {
		t.Fatalf("want ErrInvalidEncryptedFile, got %v", runErr)
	}
	if out != "" {
		t.Fatalf("malformed container wrote %d plaintext bytes", len(out))
	}
}

// TestEncryptHelpExamplesUseObjectID verifies the help examples name an object
// id instead of a classify path, which the CLI rejects as an object name.
func TestEncryptHelpExamplesUseObjectID(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	for _, command := range []string{"encrypt", "decrypt"} {
		out := captureStdout(t, func() {
			if err := Run(ctx, mgr, []string{command, "--help"}); err != nil {
				t.Fatalf("%s --help: %v", command, err)
			}
		})
		if strings.Contains(out, "2026/1209/1546/work/demo") {
			t.Errorf("%s help still shows a classify path as --object:\n%s", command, out)
		}
		if !strings.Contains(out, "--object demo") {
			t.Errorf("%s help missing --object demo example:\n%s", command, out)
		}
	}
}

// TestDecryptFolderReportsDirectory verifies decrypting a folder reports that
// it is a directory, and an object folder names the object-relative path
// instead of exposing the host path of the store.
func TestDecryptFolderReportsDirectory(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	folder := filepath.Join(tmp, "foldertest")
	if err := os.Mkdir(folder, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	err := Run(ctx, mgr, []string{"decrypt", folder})
	if err == nil || !strings.Contains(err.Error(), "is a directory") {
		t.Fatalf("decrypt local folder = %v, want is a directory", err)
	}

	obj := createTestObject(t, ctx, mgr, "secrets")
	if err := Run(ctx, mgr, []string{"file", "mkdirs", "foldertest", "--object", string(obj.ID)}); err != nil {
		t.Fatalf("mkdirs: %v", err)
	}
	err = Run(ctx, mgr, []string{"decrypt", "foldertest", "--object", string(obj.ID)})
	if err == nil || !strings.Contains(err.Error(), "is a directory") {
		t.Fatalf("decrypt object folder = %v, want is a directory", err)
	}
	if strings.Contains(err.Error(), tmp) {
		t.Errorf("error leaks host path: %v", err)
	}
	if !strings.Contains(err.Error(), "read foldertest: is a directory") {
		t.Errorf("error = %v, want object-relative name", err)
	}
}

// TestEncryptEmptyTargetRejected verifies an empty output path is refused with
// an argument error instead of a rename failure.
func TestEncryptEmptyTargetRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	err := Run(ctx, mgr, []string{"encrypt", "", "--from", src})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
}

// TestEncryptDirectoryTargetRejected verifies --force onto an existing folder
// reports the folder instead of a rename error.
func TestEncryptDirectoryTargetRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	outdir := filepath.Join(tmp, "outdir")
	if err := os.Mkdir(outdir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	err := Run(ctx, mgr, []string{"encrypt", outdir, "--from", src, "--force"})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "is a folder") {
		t.Errorf("error = %v, want is a folder", err)
	}
}

// TestEncryptSameFileRejected verifies encrypt never overwrites its own input.
func TestEncryptSameFileRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	same := writeEncryptTempFile(t, tmp, "same.txt", []byte("plaintext stays"), 0o600)
	err := Run(ctx, mgr, []string{"encrypt", same, "--from", same, "--force"})
	if !errors.Is(err, apperrors.ErrSourceDestinationSameFile) {
		t.Fatalf("want ErrSourceDestinationSameFile, got %v", err)
	}
	got, readErr := os.ReadFile(same)
	if readErr != nil || string(got) != "plaintext stays" {
		t.Fatalf("input changed: %q, %v", got, readErr)
	}
}

// TestDecryptSameFileRejected verifies decrypt never overwrites its own input.
func TestDecryptSameFileRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	enc := filepath.Join(tmp, "h.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	before, readErr := os.ReadFile(enc)
	if readErr != nil {
		t.Fatalf("read encrypted: %v", readErr)
	}
	err := Run(ctx, mgr, []string{"decrypt", enc, "--out", enc})
	if !errors.Is(err, apperrors.ErrSourceDestinationSameFile) {
		t.Fatalf("want ErrSourceDestinationSameFile, got %v", err)
	}
	after, readErr := os.ReadFile(enc)
	if readErr != nil || !bytes.Equal(before, after) {
		t.Fatalf("ciphertext changed: %v", readErr)
	}
}

// TestEncryptEmptyKeyFileRejected verifies --key-file with an empty value names
// the flag instead of falling through to the passphrase prompt.
func TestEncryptEmptyKeyFileRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	out := filepath.Join(tmp, "out.enc")
	err := Run(ctx, mgr, []string{"encrypt", out, "--from", src, "--key-file", ""})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "--key-file requires a path") {
		t.Errorf("error = %v, want --key-file requires a path", err)
	}
}

// TestEncryptEmptyObjectRejected verifies --object with an empty value is
// refused instead of falling through to the local-path mode and writing a local
// file the caller never asked for.
func TestEncryptEmptyObjectRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	out := filepath.Join(tmp, "objempty.enc")
	err := Run(ctx, mgr, []string{"encrypt", out, "--object", "", "--from", src})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "--object requires an object id") {
		t.Errorf("error = %v, want --object requires an object id", err)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatalf("encrypt wrote local file %s despite empty --object", out)
	}
}

// TestDecryptEmptyObjectRejected verifies --object with an empty value is
// refused instead of falling through to the local-path mode and printing
// plaintext to stdout.
func TestDecryptEmptyObjectRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	enc := filepath.Join(tmp, "a.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	var runErr error
	out := captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"decrypt", enc, "--object", ""})
	})
	if !errors.Is(runErr, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", runErr)
	}
	if out != "" {
		t.Fatalf("decrypt printed %q to stdout despite empty --object", out)
	}
}

// TestDecryptEmptyOutRejected verifies --out with an empty value is refused
// instead of falling through to the stdout default and dumping plaintext into a
// pipeline.
func TestDecryptEmptyOutRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	enc := filepath.Join(tmp, "a.enc")
	if err := Run(ctx, mgr, []string{"encrypt", enc, "--from", src}); err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	var runErr error
	out := captureStdout(t, func() {
		runErr = Run(ctx, mgr, []string{"decrypt", enc, "--out", ""})
	})
	if !errors.Is(runErr, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", runErr)
	}
	if !strings.Contains(runErr.Error(), "--out requires a path") {
		t.Errorf("error = %v, want --out requires a path", runErr)
	}
	if out != "" {
		t.Fatalf("decrypt printed %q to stdout despite empty --out", out)
	}
}

// TestEncryptDirectorySourceRejected verifies --from pointing at a directory is
// refused before any header read, naming the source instead of reporting a
// chunk read failure.
func TestEncryptDirectorySourceRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	dir := filepath.Join(tmp, "outdir")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	out := filepath.Join(tmp, "dirsrc.enc")
	err := Run(ctx, mgr, []string{"encrypt", out, "--from", dir})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "read "+dir+": is a directory") {
		t.Errorf("error = %v, want read %s: is a directory", err, dir)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatalf("encrypt wrote %s despite directory source", out)
	}
}

// TestDecryptObjectOutFolderReportsFolder verifies an object-backed decrypt
// refuses a folder --out with the folder message instead of a rename error,
// because --out is always a local path regardless of where the input lives.
func TestDecryptObjectOutFolderReportsFolder(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	obj := createTestObject(t, ctx, mgr, "secrets")
	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	if err := Run(ctx, mgr, []string{"encrypt", "mykey.enc", "--object", string(obj.ID), "--from", src}); err != nil {
		t.Fatalf("encrypt into object: %v", err)
	}
	outdir := filepath.Join(tmp, "outdir")
	if err := os.Mkdir(outdir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}

	err := Run(ctx, mgr, []string{"decrypt", "mykey.enc", "--object", string(obj.ID), "--out", outdir})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "is a folder") {
		t.Errorf("error = %v, want is a folder", err)
	}
	entries, readErr := os.ReadDir(outdir)
	if readErr != nil {
		t.Fatalf("read outdir: %v", readErr)
	}
	if len(entries) != 0 {
		t.Fatalf("folder changed after rejected decrypt: %v", entries)
	}
}

// TestDecryptOutSymlinkToFolderRejected verifies a symlink that resolves to a
// folder is refused and left in place instead of being replaced by a file.
func TestDecryptOutSymlinkToFolderRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	obj := createTestObject(t, ctx, mgr, "secrets")
	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	if err := Run(ctx, mgr, []string{"encrypt", "mykey.enc", "--object", string(obj.ID), "--from", src}); err != nil {
		t.Fatalf("encrypt into object: %v", err)
	}
	outdir := filepath.Join(tmp, "outdir")
	if err := os.Mkdir(outdir, 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	link := filepath.Join(tmp, "outlink")
	if err := os.Symlink(outdir, link); err != nil {
		t.Skipf("symlinks unsupported: %v", err)
	}

	err := Run(ctx, mgr, []string{"decrypt", "mykey.enc", "--object", string(obj.ID), "--out", link})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "is a folder") {
		t.Errorf("error = %v, want is a folder", err)
	}
	info, statErr := os.Lstat(link)
	if statErr != nil {
		t.Fatalf("stat link: %v", statErr)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("symlink was replaced by %v", info.Mode())
	}
}

// TestDecryptOutSpecialTargetRejected verifies a non-regular destination such
// as a named pipe is refused and left intact, so the rename publish never
// destroys a special node.
func TestDecryptOutSpecialTargetRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	obj := createTestObject(t, ctx, mgr, "secrets")
	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	if err := Run(ctx, mgr, []string{"encrypt", "mykey.enc", "--object", string(obj.ID), "--from", src}); err != nil {
		t.Fatalf("encrypt into object: %v", err)
	}
	special := makeSpecialTarget(t, tmp, "special.out")

	err := Run(ctx, mgr, []string{"decrypt", "mykey.enc", "--object", string(obj.ID), "--out", special})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "is not a regular file") {
		t.Errorf("error = %v, want is not a regular file", err)
	}
	info, statErr := os.Lstat(special)
	if statErr != nil {
		t.Fatalf("stat special target: %v", statErr)
	}
	if info.Mode().IsRegular() {
		t.Fatalf("special target was replaced by a regular file")
	}
}

// TestEncryptForceSpecialTargetRejected verifies --force onto a non-regular
// destination is refused and leaves the node intact.
func TestEncryptForceSpecialTargetRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	src := writeEncryptTempFile(t, tmp, "plain.txt", []byte("secret"), 0o600)
	special := makeSpecialTarget(t, tmp, "special.enc")

	err := Run(ctx, mgr, []string{"encrypt", special, "--from", src, "--force"})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "is not a regular file") {
		t.Errorf("error = %v, want is not a regular file", err)
	}
	info, statErr := os.Lstat(special)
	if statErr != nil {
		t.Fatalf("stat special target: %v", statErr)
	}
	if info.Mode().IsRegular() {
		t.Fatalf("special target was replaced by a regular file")
	}
}

// TestEncryptEmptyFromRejected verifies --from with an empty value is refused
// instead of falling through to the stdin default and consuming another source.
func TestEncryptEmptyFromRejected(t *testing.T) {
	mgr, tmp, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	out := filepath.Join(tmp, "a.enc")
	err := Run(ctx, mgr, []string{"encrypt", out, "--from", ""})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "--from requires a path") {
		t.Errorf("error = %v, want --from requires a path", err)
	}
	if _, statErr := os.Stat(out); statErr == nil {
		t.Fatalf("encrypt wrote %s despite empty --from", out)
	}
}

// TestDecryptEmptyInputRejected verifies an empty positional source is refused
// with the invalid-argument message instead of a raw OS open error.
func TestDecryptEmptyInputRejected(t *testing.T) {
	mgr, _, ctx := setupManager(t)
	withPassphrase(t, "passphrase")

	err := Run(ctx, mgr, []string{"decrypt", ""})
	if !errors.Is(err, apperrors.ErrInvalidArgument) {
		t.Fatalf("want ErrInvalidArgument, got %v", err)
	}
	if !strings.Contains(err.Error(), "empty input path") {
		t.Errorf("error = %v, want empty input path", err)
	}
}
