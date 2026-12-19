// Encrypted-file commands: encrypt and decrypt.
//
// Encryption applies to one standalone payload file, not to the object model.
// An object keeps its normal Markdown marker, metadata, tags, and lifecycle;
// the encrypted bytes live in a separate file inside the object, conventionally
// with the .enc extension. The same commands also work on local paths.
package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/encfile"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/models"
	"golang.org/x/term"
)

// readPassphrase reads a passphrase from the terminal without echoing it.
// It is a variable so tests can supply a passphrase without a terminal; the
// default implementation is the only production path.
var readPassphrase = func(prompt string) ([]byte, error) {
	if os.Stdin == nil || !term.IsTerminal(int(os.Stdin.Fd())) {
		return nil, fmt.Errorf("%w: stdin is not a terminal; use --key-file", apperrors.ErrEncryptionKeyRequired)
	}
	fmt.Fprint(os.Stderr, prompt)
	pw, err := term.ReadPassword(int(os.Stdin.Fd()))
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return nil, fmt.Errorf("read passphrase: %w", err)
	}
	if len(pw) == 0 {
		return nil, fmt.Errorf("%w: empty passphrase", apperrors.ErrEncryptionKeyRequired)
	}
	return pw, nil
}

// resolvePassphrase returns the passphrase from --key-file or the terminal.
// When confirm is true the terminal prompt asks twice and requires a match.
func resolvePassphrase(keyFile string, confirm bool) ([]byte, error) {
	if keyFile != "" {
		return encfile.ReadKeyFile(keyFile)
	}
	first, err := readPassphrase("Passphrase: ")
	if err != nil {
		return nil, err
	}
	if !confirm {
		return first, nil
	}
	second, err := readPassphrase("Confirm passphrase: ")
	if err != nil {
		encfile.Zero(first)
		return nil, err
	}
	if string(first) != string(second) {
		encfile.Zero(first)
		encfile.Zero(second)
		return nil, fmt.Errorf("%w: passphrases do not match", apperrors.ErrInvalidArgument)
	}
	encfile.Zero(second)
	return first, nil
}

// declareEncryptFlags declares the flags of the "encrypt" command.
func declareEncryptFlags(fs *pflag.FlagSet) (from, text, objectID, cipher, keyFile *string) {
	return fs.String("from", "", "local file to encrypt (use - for stdin)"),
		fs.String("text", "", "literal text to encrypt; prefer --from - for sensitive text so it is not in process arguments"),
		fs.String("object", "", "write the encrypted file into this object instead of a local path"),
		fs.String("cipher", "xchacha20-poly1305", "AEAD cipher: xchacha20-poly1305 or aes-256-gcm"),
		fs.String("key-file", "", "read the passphrase from this owner-only (0600) file instead of prompting")
}

// runEncrypt implements the "encrypt" command.
func runEncrypt(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("encrypt")
	from, text, objectID, cipherName, keyFile := declareEncryptFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	target := remaining[0]

	if *from != "" && fs.Changed("text") {
		return fmt.Errorf("encrypt: %w: use either --from or --text, not both", apperrors.ErrInvalidArgument)
	}
	if *objectID != "" && !strings.HasSuffix(target, ".enc") {
		return fmt.Errorf("encrypt: %w: object target %q must end with .enc", apperrors.ErrInvalidArgument, target)
	}
	cipherID, err := encfile.ParseCipher(*cipherName)
	if err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}

	passphrase, err := resolvePassphrase(*keyFile, true)
	if err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	defer encfile.Zero(passphrase)

	input, closeInput, err := openEncryptInput(*from, *text, fs.Changed("text"))
	if err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	defer closeInput()

	opts := encfile.EncryptOptions{Cipher: cipherID, Passphrase: passphrase}
	if *objectID != "" {
		return encryptIntoObject(ctx, b, models.ObjectID(*objectID), target, input, opts)
	}
	return encryptToLocalPath(target, input, opts)
}

// openEncryptInput selects the plaintext source: --from, --text, or redirected
// stdin. It returns a closer for the source.
func openEncryptInput(from, text string, textSet bool) (io.Reader, func(), error) {
	if from != "" {
		r, err := openInput(from)
		if err != nil {
			return nil, nil, fmt.Errorf("open input: %w", err)
		}
		return r, func() { _ = r.Close() }, nil
	}
	if textSet {
		return strings.NewReader(text), func() {}, nil
	}
	if stdinIsTerminal() {
		return nil, nil, fmt.Errorf("%w: provide --from, --text, or redirect stdin", apperrors.ErrInvalidArgument)
	}
	return os.Stdin, func() {}, nil
}

// encryptToLocalPath encrypts into a temporary file beside the destination and
// publishes it by rename, so a failure leaves any existing file untouched.
func encryptToLocalPath(target string, input io.Reader, opts encfile.EncryptOptions) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".topsailai-encrypt-*")
	if err != nil {
		return fmt.Errorf("encrypt: create temporary file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			removeTempFile(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("encrypt: set output mode: %w", err)
	}
	if err := encfile.Encrypt(input, tmp, opts); err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("encrypt: close output: %w", err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("encrypt: publish output: %w", err)
	}
	cleanup = false
	fmt.Printf("encrypted %s\n", target)
	return nil
}

// encryptIntoObject encrypts into a temporary file and writes it into the
// object through the backend, so object custody and statistics apply.
func encryptIntoObject(ctx context.Context, b backend.Backend, id models.ObjectID, filename string, input io.Reader, opts encfile.EncryptOptions) error {
	tmp, err := os.CreateTemp("", "topsailai-encrypt-*")
	if err != nil {
		return fmt.Errorf("encrypt: create temporary file: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		removeTempFile(tmpPath)
	}()
	if err := encfile.Encrypt(input, tmp, opts); err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("encrypt: rewind temporary file: %w", err)
	}
	if err := b.WriteActualFile(ctx, id, filename, tmp); err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	fmt.Printf("encrypted %s into object %s\n", filename, id)
	return nil
}

// removeTempFile deletes a temporary file and logs the deletion.
func removeTempFile(path string) {
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		slog.Warn("remove temporary encrypted file", "path", path, "error", err)
		return
	}
	slog.Debug("removed temporary encrypted file", "path", path)
}

// declareDecryptFlags declares the flags of the "decrypt" command.
func declareDecryptFlags(fs *pflag.FlagSet) (objectID, out, keyFile *string) {
	return fs.String("object", "", "read the encrypted file from this object instead of a local path"),
		fs.String("out", "", "local file to write plaintext to; default is stdout"),
		fs.String("key-file", "", "read the passphrase from this owner-only (0600) file instead of prompting")
}

// runDecrypt implements the "decrypt" command.
func runDecrypt(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("decrypt")
	objectID, out, keyFile := declareDecryptFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	source := remaining[0]

	passphrase, err := resolvePassphrase(*keyFile, false)
	if err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	defer encfile.Zero(passphrase)

	var input io.ReadCloser
	if *objectID != "" {
		input, err = b.ReadActualFile(ctx, models.ObjectID(*objectID), source)
		if err != nil {
			return fmt.Errorf("decrypt: %w", err)
		}
	} else {
		input, err = os.Open(source)
		if err != nil {
			return fmt.Errorf("decrypt: open input: %w", err)
		}
	}
	defer input.Close()

	if *out == "" {
		return decryptToStdout(input, passphrase)
	}
	return decryptToLocalPath(*out, input, passphrase)
}

// decryptToStdout writes verified plaintext to stdout. When stdout is a
// terminal, the first chunk is inspected and binary content is refused, so a
// terminal is never filled with unreadable bytes.
func decryptToStdout(input io.Reader, passphrase []byte) error {
	var w io.Writer = os.Stdout
	if stdoutIsTerminal() {
		w = &terminalBinaryGuard{w: os.Stdout}
	}
	if err := encfile.Decrypt(input, w, passphrase); err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	return nil
}

// terminalBinaryGuard refuses the first write when it looks like binary data.
type terminalBinaryGuard struct {
	w       io.Writer
	checked bool
}

// Write checks the first sample for binary content, then forwards to w.
func (g *terminalBinaryGuard) Write(p []byte) (int, error) {
	if !g.checked {
		g.checked = true
		sample := p
		if len(sample) > binaryPrefixBytes {
			sample = sample[:binaryPrefixBytes]
		}
		if looksBinary(sample) {
			return 0, fmt.Errorf("%w: decrypted content looks like binary data; use --out to write it to a file", apperrors.ErrInvalidArgument)
		}
	}
	return g.w.Write(p)
}

// decryptToLocalPath decrypts into a temporary file beside the destination and
// publishes it by rename, so a wrong passphrase or corrupt input leaves any
// existing destination untouched.
func decryptToLocalPath(target string, input io.Reader, passphrase []byte) error {
	dir := filepath.Dir(target)
	tmp, err := os.CreateTemp(dir, ".topsailai-decrypt-*")
	if err != nil {
		return fmt.Errorf("decrypt: create temporary file: %w", err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		_ = tmp.Close()
		if cleanup {
			removeTempFile(tmpPath)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("decrypt: set output mode: %w", err)
	}
	if err := encfile.Decrypt(input, tmp, passphrase); err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("decrypt: close output: %w", err)
	}
	if err := os.Rename(tmpPath, target); err != nil {
		return fmt.Errorf("decrypt: publish output: %w", err)
	}
	cleanup = false
	fmt.Printf("decrypted %s\n", target)
	return nil
}
