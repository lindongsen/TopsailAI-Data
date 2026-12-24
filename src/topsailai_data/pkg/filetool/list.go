package filetool

import "sort"

// ListFilesOptions controls immediate folder file listing.
type ListFilesOptions struct {
	Sort  string
	Limit int
	FS    FS
}

// FileList is a bounded immediate folder listing. Total is the number of
// regular files before Limit is applied.
type FileList struct {
	Folder string   `json:"folder" yaml:"folder"`
	Files  []string `json:"files" yaml:"files"`
	Total  int      `json:"total" yaml:"total"`
}

// ListFiles lists immediate regular files in one folder. Child folders are not
// returned and are not traversed.
func ListFiles(folder string, opts ListFilesOptions) (FileList, error) {
	if opts.Limit < 0 {
		return FileList{}, invalidParameter("limit", opts.Limit, "must be zero or positive")
	}
	order := opts.Sort
	if order == "" {
		order = "name:asc"
	}
	if order != "name:asc" && order != "name:desc" {
		return FileList{}, invalidParameter("sort", order, "must be name:asc or name:desc")
	}
	target := resolveFS(opts.FS)
	path := folder
	if path == "" {
		if opts.FS == nil {
			return FileList{}, invalidParameter("folder", folder, "must be a non-empty string")
		}
		path = "."
	}
	entries, err := target.ReadDir(path)
	if err != nil {
		return FileList{}, err
	}
	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			return FileList{}, err
		}
		if info.Mode().IsRegular() {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)
	if order == "name:desc" {
		for left, right := 0, len(files)-1; left < right; left, right = left+1, right-1 {
			files[left], files[right] = files[right], files[left]
		}
	}
	result := FileList{Folder: folder, Files: files, Total: len(files)}
	if opts.Limit > 0 && len(result.Files) > opts.Limit {
		result.Files = result.Files[:opts.Limit]
	}
	return result, nil
}
