package filetool

// DeleteFile removes one file.
//
// A missing file is reported as ErrFileNotFound, which lets a caller
// distinguish an absent file from a failed removal.
func DeleteFile(path string) error {
	return DeletePathWithFS(path, false, nil)
}

// DeleteFileWithFS removes one file or empty folder through the given file
// system. A nil file system uses the operating system file system.
func DeleteFileWithFS(path string, fs FS) error {
	return DeletePathWithFS(path, false, fs)
}

// DeletePathWithFS removes a file or folder with explicit recursive intent.
// A non-empty folder must be refused when recursive is false.
func DeletePathWithFS(path string, recursive bool, fs FS) error {
	if path == "" && fs == nil {
		return invalidParameter("file_path", path, "must be a non-empty string")
	}
	target := resolveFS(fs)
	if deleter, ok := target.(PathDeleter); ok {
		return deleter.DeletePath(path, recursive)
	}
	return target.DeleteFile(path)
}
