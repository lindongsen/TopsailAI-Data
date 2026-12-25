//go:build linux

package local

import (
	"errors"

	"golang.org/x/sys/unix"
)

// exchangeDirectories swaps two existing directories in one renameat2 call so
// the object directory is never absent during publication. A missing
// destination is reported as unsupported so the caller publishes by rename.
func exchangeDirectories(staging, ref string) error {
	err := unix.Renameat2(unix.AT_FDCWD, staging, unix.AT_FDCWD, ref, unix.RENAME_EXCHANGE)
	if err == nil {
		return nil
	}
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EOPNOTSUPP) {
		return errDirectoryExchangeUnsupported
	}
	return err
}
