package local

import "errors"

// errDirectoryExchangeUnsupported reports that the platform cannot exchange two
// directories atomically, so the caller publishes by rename instead.
var errDirectoryExchangeUnsupported = errors.New("directory exchange is not supported on this platform")
