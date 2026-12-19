package encfile

import (
	"fmt"
	"os"
	"runtime"

	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
)

// ReadKeyFile reads a passphrase from a key file.
//
// The file must be a regular file with no group or world permission bits on
// POSIX systems, so a secret is never readable by other users. The returned
// bytes are the file content with one trailing newline removed, which lets a
// key file be created with a text editor or `echo`.
func ReadKeyFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", apperrors.ErrInvalidKeyFile, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %q is not a regular file", apperrors.ErrInvalidKeyFile, path)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%w: %q has permissions %04o; require owner-only (0600)",
			apperrors.ErrInvalidKeyFile, path, info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", apperrors.ErrInvalidKeyFile, err)
	}
	if len(data) > 0 && data[len(data)-1] == '\n' {
		data = data[:len(data)-1]
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("%w: %q is empty", apperrors.ErrInvalidKeyFile, path)
	}
	return data, nil
}
