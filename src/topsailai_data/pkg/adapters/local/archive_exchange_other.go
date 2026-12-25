//go:build !linux

package local

// exchangeDirectories reports unsupported on non-Linux platforms because no
// portable atomic directory exchange exists.
func exchangeDirectories(staging, ref string) error {
	_ = staging
	_ = ref
	return errDirectoryExchangeUnsupported
}
