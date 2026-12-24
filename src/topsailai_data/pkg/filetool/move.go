package filetool

// MoveFile renames one regular file through the operating-system file system.
func MoveFile(source string, destination string, overwrite bool) error {
	return MoveFileWithFS(source, destination, overwrite, nil)
}

// MoveFileWithFS renames one regular file through the supplied file system. A
// nil file system uses the operating-system file system.
func MoveFileWithFS(source string, destination string, overwrite bool, fs FS) error {
	if source == "" {
		return invalidParameter("source", source, "must be a non-empty string")
	}
	if destination == "" {
		return invalidParameter("destination", destination, "must be a non-empty string")
	}
	return resolveFS(fs).MoveFile(source, destination, overwrite)
}
