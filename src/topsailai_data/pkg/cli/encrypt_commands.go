// Encrypted-file commands: encrypt and decrypt.
//
// Encryption applies to one standalone payload file, not to the object model.
// An object keeps its normal Markdown marker, metadata, tags, and lifecycle;
// the encrypted bytes live in a separate file inside the object, conventionally
// with the .enc extension. The same commands also work on local paths.
package cli

import (
	"bufio"
	"context"
	"errors"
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
	fd, closeInput, err := passphraseInput()
	if err != nil {
		return nil, err
	}
	defer closeInput()
	fmt.Fprint(os.Stderr, prompt)
	pw, err := term.ReadPassword(fd)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return nil, fmt.Errorf("read passphrase: %w", err)
	}
	if len(pw) == 0 {
		return nil, fmt.Errorf("%w: empty passphrase", apperrors.ErrEncryptionKeyRequired)
	}
	return pw, nil
}

// openControllingTerminal opens the controlling terminal for the passphrase
// prompt. It is a variable so tests can simulate a terminal or its absence.
var openControllingTerminal = func() (*os.File, error) {
	return os.OpenFile("/dev/tty", os.O_RDWR, 0)
}

// passphraseInput returns the file descriptor the passphrase prompt reads from.
// The controlling terminal is preferred, so a command whose payload comes from
// stdin (--from -) does not consume the passphrase from the same stream. When
// no terminal is available the caller must use --key-file.
func passphraseInput() (int, func(), error) {
	if tty, err := openControllingTerminal(); err == nil {
		return int(tty.Fd()), func() { _ = tty.Close() }, nil
	}
	if os.Stdin != nil && term.IsTerminal(int(os.Stdin.Fd())) {
		return int(os.Stdin.Fd()), func() {}, nil
	}
	return 0, nil, fmt.Errorf("%w: no terminal for the passphrase prompt; use --key-file", apperrors.ErrEncryptionKeyRequired)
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
func declareEncryptFlags(fs *pflag.FlagSet) (from, text, objectID, cipher, keyFile *string, force *bool) {
	return fs.String("from", "", "local file to encrypt (use - for stdin)"),
		fs.String("text", "", "literal text to encrypt; prefer --from - for sensitive text so it is not in process arguments"),
		fs.String("object", "", "write the encrypted file into this object instead of a local path"),
		fs.String("cipher", "xchacha20-poly1305", "AEAD cipher: xchacha20-poly1305 or aes-256-gcm"),
		fs.String("key-file", "", "read the passphrase from this owner-only (0600) file instead of prompting"),
		fs.Bool("force", false, "overwrite an existing target instead of refusing")
}

// runEncrypt implements the "encrypt" command.
func runEncrypt(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("encrypt")
	from, text, objectID, cipherName, keyFile, force := declareEncryptFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	target := remaining[0]
	if target == "" {
		return fmt.Errorf("encrypt: %w: empty output path", apperrors.ErrInvalidArgument)
	}
	if err := rejectEmptyKeyFileFlag(fs, *keyFile); err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	if err := rejectEmptyObjectFlag(fs, *objectID); err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}
	if err := rejectEmptyFromFlag(fs, *from); err != nil {
		return fmt.Errorf("encrypt: %w", err)
	}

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
	if *objectID == "" {
		if err := rejectSameLocalFile(*from, target); err != nil {
			return fmt.Errorf("encrypt: %w", err)
		}
		if err := rejectNonRegularTarget(target); err != nil {
			return fmt.Errorf("encrypt: %w", err)
		}
	}
	if !*force {
		if err := checkEncryptTargetAbsent(ctx, b, *objectID, target); err != nil {
			return err
		}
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

// rejectEmptyKeyFileFlag refuses --key-file with an empty value, so the error
// names the flag the caller passed instead of falling through to the terminal
// prompt and telling the caller to use --key-file.
func rejectEmptyKeyFileFlag(fs *pflag.FlagSet, keyFile string) error {
	if fs.Changed("key-file") && keyFile == "" {
		return fmt.Errorf("%w: --key-file requires a path", apperrors.ErrInvalidArgument)
	}
	return nil
}

// rejectEmptyObjectFlag refuses --object with an empty value, so an explicitly
// passed empty id never falls through to the local-path mode and writes a local
// file instead of addressing an object.
func rejectEmptyObjectFlag(fs *pflag.FlagSet, objectID string) error {
	if fs.Changed("object") && objectID == "" {
		return fmt.Errorf("%w: --object requires an object id", apperrors.ErrInvalidArgument)
	}
	return nil
}

// rejectEmptyOutFlag refuses --out with an empty value, so an empty shell
// variable never falls through to the stdout default and dumps plaintext into a
// pipeline. Use --out - to request stdout explicitly.
func rejectEmptyOutFlag(fs *pflag.FlagSet, out string) error {
	if fs.Changed("out") && out == "" {
		return fmt.Errorf("%w: --out requires a path (use - for stdout)", apperrors.ErrInvalidArgument)
	}
	return nil
}

// rejectEmptyFromFlag refuses --from with an empty value, so an empty shell
// variable never falls through to the stdin default and silently reads a
// different source than the caller meant. Use --from - to request stdin.
func rejectEmptyFromFlag(fs *pflag.FlagSet, from string) error {
	if fs.Changed("from") && from == "" {
		return fmt.Errorf("%w: --from requires a path (use - for stdin)", apperrors.ErrInvalidArgument)
	}
	return nil
}

// rejectSameLocalFile refuses a local source and destination that identify the
// same file, so encrypt and decrypt never overwrite their own input. A missing
// source or destination is left to the open path, which reports it.
func rejectSameLocalFile(source, target string) error {
	if source == "" || source == "-" || target == "" || target == "-" {
		return nil
	}
	sourceInfo, err := os.Stat(source)
	if err != nil {
		return nil
	}
	targetInfo, err := os.Stat(target)
	if err != nil {
		return nil
	}
	if os.SameFile(sourceInfo, targetInfo) {
		return fmt.Errorf("%w: %s", apperrors.ErrSourceDestinationSameFile, target)
	}
	return nil
}

// rejectNonRegularTarget refuses an existing destination that is not a regular
// file before a temporary file is created beside it, so the failure names the
// folder or special node instead of a rename error. A symlink to a regular file
// is followed and accepted, matching the rename publish that replaces the link.
func rejectNonRegularTarget(target string) error {
	info, err := os.Stat(target)
	if err != nil {
		return nil
	}
	if info.IsDir() {
		return fmt.Errorf("%w: %q is a folder, only files can be written", apperrors.ErrInvalidArgument, target)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %q is not a regular file, only regular files can be written", apperrors.ErrInvalidArgument, target)
	}
	return nil
}

// checkEncryptTargetAbsent refuses an existing output unless --force was given,
// so encrypting never silently replaces an earlier .enc file.
func checkEncryptTargetAbsent(ctx context.Context, b backend.Backend, objectID, target string) error {
	if objectID != "" {
		_, err := b.StatActualFile(ctx, models.ObjectID(objectID), target)
		if err == nil {
			return fmt.Errorf("encrypt: %w: object %s already has %q; use --force to overwrite", apperrors.ErrObjectExists, objectID, target)
		}
		if errors.Is(err, apperrors.ErrObjectNotFound) {
			return nil
		}
		return fmt.Errorf("encrypt: check target: %w", err)
	}
	if _, err := os.Lstat(target); err == nil {
		return fmt.Errorf("encrypt: %w: %s already exists; use --force to overwrite", apperrors.ErrObjectExists, target)
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("encrypt: check target: %w", err)
	}
	return nil
}

// openEncryptInput selects the plaintext source: --from, --text, or redirected
// stdin. It returns a closer for the source. A stdin source, whether selected
// by --from - or by omitting every source, must carry at least one byte, so an
// empty pipe is refused instead of encrypting nothing. A named file path is an
// explicit source and is read as it is.
func openEncryptInput(from, text string, textSet bool) (io.Reader, func(), error) {
	if from != "" && from != "-" {
		r, err := openInput(from)
		if err != nil {
			return nil, nil, fmt.Errorf("open input: %w", err)
		}
		if err := rejectDirectoryInput(r, from); err != nil {
			_ = r.Close()
			return nil, nil, err
		}
		return r, func() { _ = r.Close() }, nil
	}
	if textSet {
		return strings.NewReader(text), func() {}, nil
	}
	if from == "" && stdinIsTerminal() {
		return nil, nil, fmt.Errorf("%w: provide --from, --text, or redirect stdin", apperrors.ErrInvalidArgument)
	}
	reader := bufio.NewReader(os.Stdin)
	if _, err := reader.Peek(1); err != nil {
		if err == io.EOF {
			return nil, nil, fmt.Errorf("%w: no input: provide --from, --text, or pipe data to stdin", apperrors.ErrInvalidArgument)
		}
		return nil, nil, fmt.Errorf("read stdin: %w", err)
	}
	return reader, func() {}, nil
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
		slog.Warn("remove temporary file", "path", path, "error", err)
		return
	}
	slog.Debug("removed temporary file", "path", path)
}

// declareDecryptFlags declares the flags of the "decrypt" command.
func declareDecryptFlags(fs *pflag.FlagSet) (objectID, out, keyFile *string) {
	return fs.String("object", "", "read the encrypted file from this object instead of a local path"),
		fs.String("out", "", "local file to write plaintext to (use - for stdout); default is stdout"),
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
	if source == "" {
		return fmt.Errorf("decrypt: %w: empty input path", apperrors.ErrInvalidArgument)
	}
	if err := rejectEmptyKeyFileFlag(fs, *keyFile); err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	if err := rejectEmptyObjectFlag(fs, *objectID); err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	if err := rejectEmptyOutFlag(fs, *out); err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	if *objectID == "" {
		if err := rejectSameLocalFile(source, *out); err != nil {
			return fmt.Errorf("decrypt: %w", err)
		}
	}
	if *out != "" && *out != "-" {
		if err := rejectNonRegularTarget(*out); err != nil {
			return fmt.Errorf("decrypt: %w", err)
		}
	}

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
	if err := rejectDirectoryInput(input, source); err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}

	if *out == "" || *out == "-" {
		return decryptToStdout(input, passphrase)
	}
	return decryptToLocalPath(*out, input, passphrase)
}

// rejectDirectoryInput refuses a directory input before any header read, so the
// error names the object-relative path instead of exposing the host path that
// an operating-system read of a directory reports.
func rejectDirectoryInput(input io.ReadCloser, name string) error {
	statter, ok := input.(interface{ Stat() (os.FileInfo, error) })
	if !ok {
		return nil
	}
	info, err := statter.Stat()
	if err != nil {
		return nil
	}
	if info.IsDir() {
		return fmt.Errorf("%w: read %s: is a directory", apperrors.ErrInvalidArgument, name)
	}
	return nil
}

// decryptToStdout verifies the complete container in a temporary file before
// publishing any plaintext to stdout. This keeps a corrupt final record or
// trailing byte from leaking an authenticated prefix into a pipeline.
func decryptToStdout(input io.Reader, passphrase []byte) error {
	tmp, err := os.CreateTemp("", "topsailai-decrypt-stdout-*")
	if err != nil {
		return fmt.Errorf("decrypt: create verified output: %w", err)
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		removeTempFile(tmpPath)
	}()
	if err := tmp.Chmod(0o600); err != nil {
		return fmt.Errorf("decrypt: set verified output mode: %w", err)
	}
	if err := encfile.Decrypt(input, tmp, passphrase); err != nil {
		return fmt.Errorf("decrypt: %w", err)
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("decrypt: rewind verified output: %w", err)
	}
	binaryErr := fmt.Errorf("%w: the decrypted content is binary and cannot be written to stdout; pass --out <path> to save it to a file", apperrors.ErrInvalidArgument)
	if err := copyToStdout(tmp, "decrypt", binaryErr); err != nil {
		return err
	}
	return nil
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
