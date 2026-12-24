// Package cli implements the individual subcommands for topsailai_data.
package cli

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/backend"
	apperrors "github.com/topsailai/topsailai_data/pkg/errors"
	"github.com/topsailai/topsailai_data/pkg/manager"
	"github.com/topsailai/topsailai_data/pkg/models"
	"golang.org/x/term"
	"gopkg.in/yaml.v3"
)

// declareCreateFlags declares the flags of the "create" command.
func declareCreateFlags(fs *pflag.FlagSet) (classify, tags, description, from *string) {
	return fs.String("classify", "", "comma-separated classify directories after the time prefix"),
		fs.String("tag", "", "comma-separated tags for the object"),
		fs.String("description", "", "object description"),
		fs.String("from", "", "local file or tar archive to use as initial actual data (use - for stdin); markdown content is required")
}

// runCreate implements the "create" command.
func runCreate(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("create")
	classify, tags, description, from := declareCreateFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	remaining := fs.Args()
	if err := requireArgs(remaining, 1, 1); err != nil {
		return fmt.Errorf("create: %w", err)
	}
	if err := rejectEmptyFromFlag(fs, *from); err != nil {
		return fmt.Errorf("create: %w", err)
	}

	name := remaining[0]
	opts := manager.CreateObjectOptions{
		Classify:    flattenClassifyArgs(splitList(*classify)),
		Tags:        splitList(*tags),
		Description: *description,
	}

	var r io.ReadCloser
	src := *from
	if src != "" {
		var err error
		r, err = openInput(src)
		if err != nil {
			return fmt.Errorf("create: open input: %w", err)
		}
		defer r.Close()
	} else if !term.IsTerminal(int(os.Stdin.Fd())) {
		// No --from and stdin is redirected: read object.md content from stdin.
		r = io.NopCloser(os.Stdin)
	} else {
		return fmt.Errorf("create: %w: provide --from or redirect stdin with markdown content", apperrors.ErrMissingMarkdown)
	}

	buf, err := io.ReadAll(r)
	if err != nil {
		return fmt.Errorf("create: read input: %w", err)
	}
	if len(buf) == 0 {
		return fmt.Errorf("create: %w", apperrors.ErrMissingMarkdown)
	}
	if isTarBytes(buf) {
		opts.Data = bytes.NewReader(buf)
	} else {
		opts.Data = tarBytes(name+".md", buf)
	}

	obj, err := b.CreateObject(ctx, name, opts)
	if err != nil {
		return fmt.Errorf("create: %w", err)
	}
	fmt.Printf("created object %s at %s\n", obj.ID, obj.Path)
	return nil
}

// tarBytes returns a reader that yields a tar archive containing a single
// regular file with the given name and content.
func tarBytes(filename string, content []byte) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		tw := tar.NewWriter(pw)
		hdr := &tar.Header{
			Name: filename,
			Mode: 0o644,
			Size: int64(len(content)),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if _, err := tw.Write(content); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		if err := tw.Close(); err != nil {
			_ = pw.CloseWithError(err)
			return
		}
		_ = pw.Close()
	}()
	return pr
}

// runShow implements the "show" command.
func runShow(ctx context.Context, b backend.Backend, args []string) error {
	if err := requireArgs(args, 1, 1); err != nil {
		return fmt.Errorf("show: %w", err)
	}
	id := models.ObjectID(args[0])
	obj, err := b.GetObject(ctx, id, true)
	if err != nil {
		return fmt.Errorf("show: %w", err)
	}
	printObject(obj)
	stat, statErr := readObjectStat(ctx, b, obj)
	if statErr != nil {
		return fmt.Errorf("show: read stat: %w", statErr)
	}
	printStatHuman(stat)

	if obj.Status != models.ObjectStatusActive {
		fmt.Println()
		fmt.Printf("--- Actual data unavailable for %s object ---\n", obj.Status)
		return nil
	}

	fmt.Println()
	fmt.Println("--- Markdown ---")
	if err := printObjectMarkdown(ctx, b, id); err != nil {
		fmt.Fprintf(os.Stderr, "show: read object.md: %v\n", err)
	}

	fmt.Println()
	fmt.Println("--- folder structure ---")
	files, err := b.ListActualFiles(ctx, id)
	if err != nil {
		fmt.Fprintf(os.Stderr, "show: list files: %v\n", err)
		return nil
	}
	printFileTree(obj.Name, files)
	return nil
}

// printObjectMarkdown reads and prints the object's mandatory <id>.md file.
func printObjectMarkdown(ctx context.Context, b backend.Backend, id models.ObjectID) error {
	rc, err := b.ReadActualFile(ctx, id, string(id)+".md")
	if err != nil {
		return err
	}
	defer rc.Close()
	content, err := io.ReadAll(rc)
	if err != nil {
		return err
	}
	if len(content) == 0 {
		fmt.Println("(empty)")
		return nil
	}
	fmt.Print(string(content))
	if !bytes.HasSuffix(content, []byte("\n")) {
		fmt.Println()
	}
	return nil
}

// treeNode represents a node in the file tree structure.
type treeNode struct {
	name     string
	isDir    bool
	children map[string]*treeNode
}

// printFileTree prints a tree-style listing of files from a flat list.
// It builds a tree structure from the file paths and prints it with proper indentation.
func printFileTree(objectName string, files []string) {
	markerName := objectName + ".md"

	// Build tree structure from flat file list
	root := &treeNode{
		name:     objectName,
		isDir:    true,
		children: make(map[string]*treeNode),
	}

	for _, file := range files {
		// Skip the marker file for now, we'll add it first
		if file == markerName {
			continue
		}

		// Split path into components
		parts := strings.Split(file, "/")
		current := root

		for i, part := range parts {
			if part == "" {
				continue
			}

			isLast := i == len(parts)-1

			if child, exists := current.children[part]; exists {
				current = child
			} else {
				child := &treeNode{
					name:     part,
					isDir:    !isLast,
					children: make(map[string]*treeNode),
				}
				current.children[part] = child
				current = child
			}
		}
	}

	// Print tree
	fmt.Println(objectName + "/")

	// Check if there are any additional files
	if len(root.children) == 0 {
		fmt.Printf("└── %s\n", markerName)
		fmt.Println("no additional files")
		return
	}

	fmt.Printf("├── %s\n", markerName)

	// Print children recursively
	printTreeChildren(root, "")
}

// printTreeChildren recursively prints tree children with proper indentation.
func printTreeChildren(node *treeNode, prefix string) {
	// Sort children by name
	names := make([]string, 0, len(node.children))
	for name := range node.children {
		names = append(names, name)
	}
	sort.Strings(names)

	for i, name := range names {
		child := node.children[name]
		isLast := i == len(names)-1

		connector := "├── "
		if isLast {
			connector = "└── "
		}

		fmt.Printf("%s%s%s\n", prefix, connector, name)

		if child.isDir && len(child.children) > 0 {
			nextPrefix := prefix
			if isLast {
				nextPrefix += "    "
			} else {
				nextPrefix += "│   "
			}
			printTreeChildren(child, nextPrefix)
		}
	}
}

// printObjectTree prints a tree-style listing of the object directory,
// always including the mandatory object marker file as the first entry.
// Additional files and directories are listed after the marker.
func printObjectTree(objectName, dir string) error {
	markerName := objectName + ".md"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}

	// Filter internal temporary entries, keeping the mandatory object marker.
	var visible []os.DirEntry
	for _, entry := range entries {
		name := entry.Name()
		if name == markerName {
			continue
		}
		if isMetadataMarkerName(name) {
			continue
		}
		visible = append(visible, entry)
	}

	fmt.Println(objectName + "/")
	if len(visible) == 0 {
		fmt.Printf("└── %s\n", markerName)
		fmt.Println("no additional files")
		return nil
	}

	fmt.Printf("├── %s\n", markerName)
	return printObjectTreeEntries(dir, visible, "")
}

// printObjectTreeEntries recursively prints directory entries with tree connectors.
func printObjectTreeEntries(dir string, entries []os.DirEntry, prefix string) error {
	visible := make([]os.DirEntry, 0, len(entries))
	for _, entry := range entries {
		if isMetadataMarkerName(entry.Name()) {
			continue
		}
		visible = append(visible, entry)
	}
	for i, entry := range visible {
		isLast := i == len(visible)-1
		connector := "├── "
		if isLast {
			connector = "└── "
		}
		fmt.Printf("%s%s%s\n", prefix, connector, entry.Name())
		if entry.IsDir() {
			nextPrefix := prefix
			if isLast {
				nextPrefix += "    "
			} else {
				nextPrefix += "│   "
			}
			subEntries, err := os.ReadDir(filepath.Join(dir, entry.Name()))
			if err != nil {
				return err
			}
			if err := printObjectTreeEntries(filepath.Join(dir, entry.Name()), subEntries, nextPrefix); err != nil {
				return err
			}
		}
	}
	return nil
}

// isMetadataMarkerName reports reserved internal temporary entries only.
func isMetadataMarkerName(name string) bool {
	return strings.HasPrefix(name, ".topsailai-data-write-")
}

// runStat implements the "stat" command and its "top" subcommand.
func runStat(ctx context.Context, b backend.Backend, args []string) error {
	if len(args) > 0 && args[0] == "top" {
		return runStatTop(ctx, b, args[1:])
	}
	return runStatOne(ctx, b, args)
}

// declareStatOneFlags declares the flags of the "stat" command.
func declareStatOneFlags(fs *pflag.FlagSet) (format *string) {
	return fs.String("format", "yaml", "output format: yaml or json")
}

// runStatOne prints stat metrics for one object.
func runStatOne(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("stat")
	format := declareStatOneFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, 1); err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	if err := validateListFormat(*format); err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	obj, err := b.GetObject(ctx, models.ObjectID(fs.Args()[0]), true)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	stat, err := readObjectStat(ctx, b, obj)
	if err != nil {
		return fmt.Errorf("stat: %w", err)
	}
	if *format == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(stat)
	}
	out, err := yaml.Marshal(stat)
	if err != nil {
		return fmt.Errorf("stat: marshal yaml: %w", err)
	}
	_, err = os.Stdout.Write(out)
	return err
}

// statRankRow is one row in stat top output.
type statRankRow struct {
	Rank          int                 `json:"rank" yaml:"rank"`
	ID            string              `json:"id" yaml:"id"`
	Path          string              `json:"path" yaml:"path"`
	Status        models.ObjectStatus `json:"status" yaml:"status"`
	ReadCount     uint64              `json:"read_count" yaml:"read_count"`
	LastReadAt    *time.Time          `json:"last_read_at,omitempty" yaml:"last_read_at,omitempty"`
	WriteCount    uint64              `json:"write_count" yaml:"write_count"`
	LastWrittenAt *time.Time          `json:"last_written_at,omitempty" yaml:"last_written_at,omitempty"`
}

// declareStatTopFlags declares the flags of the "stat top" command.
func declareStatTopFlags(fs *pflag.FlagSet) (by, order *string, limit *int, status, format *string) {
	return fs.String("by", "read", "sort key: read, write, or last_read"),
		fs.String("order", "desc", "sort order: desc or asc"),
		fs.Int("limit", 10, "maximum number of rows"),
		fs.String("status", "active", "status filter: active, deleted, ceased, or all"),
		fs.String("format", "yaml", "output format: yaml or json")
}

// runStatTop ranks objects by a selected stat metric.
func runStatTop(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("stat top")
	by, order, limit, status, format := declareStatTopFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 0, 0); err != nil {
		return fmt.Errorf("stat top: %w", err)
	}
	if *by != "read" && *by != "write" && *by != "last_read" {
		return fmt.Errorf("stat top: invalid by %q", *by)
	}
	if *order != "desc" && *order != "asc" {
		return fmt.Errorf("stat top: invalid order %q", *order)
	}
	if *limit < 0 {
		return fmt.Errorf("stat top: limit must be non-negative")
	}
	if *status != "active" && *status != "deleted" && *status != "ceased" && *status != "all" {
		return fmt.Errorf("stat top: invalid status %q", *status)
	}
	if err := validateListFormat(*format); err != nil {
		return fmt.Errorf("stat top: %w", err)
	}

	objects, err := b.ListObjects(ctx, models.ListOptions{IncludeDeleted: *status != "active"})
	if err != nil {
		return fmt.Errorf("stat top: %w", err)
	}
	rows := make([]statRankRow, 0, len(objects))
	for _, obj := range objects {
		if *status != "all" && string(obj.Status) != *status {
			continue
		}
		stat, err := readObjectStat(ctx, b, obj)
		if err != nil {
			return fmt.Errorf("stat top: read %s: %w", obj.ID, err)
		}
		rows = append(rows, statRankRow{ID: string(obj.ID), Path: obj.Path, Status: obj.Status, ReadCount: stat.ReadCount, LastReadAt: stat.LastReadAt, WriteCount: stat.WriteCount, LastWrittenAt: stat.LastWrittenAt})
	}
	sort.SliceStable(rows, func(i, j int) bool {
		comparison := compareStatRows(rows[i], rows[j], *by)
		if comparison == 0 {
			return rows[i].ID < rows[j].ID
		}
		if *order == "asc" {
			return comparison < 0
		}
		return comparison > 0
	})
	if *limit < len(rows) {
		rows = rows[:*limit]
	}
	for i := range rows {
		rows[i].Rank = i + 1
	}
	if *format == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(rows)
	}
	out, err := yaml.Marshal(rows)
	if err != nil {
		return fmt.Errorf("stat top: marshal yaml: %w", err)
	}
	_, err = os.Stdout.Write(out)
	return err
}

// compareStatRows returns a negative, zero, or positive sort-key comparison.
func compareStatRows(a, b statRankRow, by string) int {
	switch by {
	case "write":
		if a.WriteCount != b.WriteCount {
			return compareUint64(a.WriteCount, b.WriteCount)
		}
		return compareTimePointers(a.LastWrittenAt, b.LastWrittenAt)
	case "last_read":
		return compareTimePointers(a.LastReadAt, b.LastReadAt)
	default:
		if a.ReadCount != b.ReadCount {
			return compareUint64(a.ReadCount, b.ReadCount)
		}
		return compareTimePointers(a.LastReadAt, b.LastReadAt)
	}
}

func compareUint64(a, b uint64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func compareTimePointers(a, b *time.Time) int {
	if a == nil && b == nil {
		return 0
	}
	if a == nil {
		return -1
	}
	if b == nil {
		return 1
	}
	if a.Before(*b) {
		return -1
	}
	if a.After(*b) {
		return 1
	}
	return 0
}

// readObjectStat resolves identity-addressed statistics independently of payload.
func readObjectStat(ctx context.Context, b backend.Backend, obj *models.Object) (*models.ObjectStat, error) {
	if obj == nil {
		return &models.ObjectStat{}, nil
	}
	return b.GetObjectStat(ctx, obj.ID)
}

// printStatHuman prints a human-readable stat section.
func printStatHuman(stat *models.ObjectStat) {
	fmt.Println()
	fmt.Println("Stat:")
	fmt.Printf("  ReadCount:     %d\n", stat.ReadCount)
	fmt.Printf("  LastReadAt:    %s\n", formatStatTime(stat.LastReadAt))
	fmt.Printf("  WriteCount:    %d\n", stat.WriteCount)
	fmt.Printf("  LastWrittenAt: %s\n", formatStatTime(stat.LastWrittenAt))
}

func formatStatTime(value *time.Time) string {
	if value == nil {
		return "never"
	}
	return value.Local().Format(time.RFC3339)
}

// declareListFlags declares the flags of the "list" command.
func declareListFlags(fs *pflag.FlagSet) (includeDeleted *bool, offset, limit *int, format, sort, tagList *string, withStat *bool) {
	return fs.Bool("include-deleted", false, "include deleted and ceased objects"),
		fs.Int("offset", 0, "number of results to skip"),
		fs.Int("limit", 0, "maximum number of results to return"),
		fs.String("format", "yaml", "output format: yaml or json"),
		fs.String("sort", "time:desc", "sort order: time:desc (newest first) or time:asc (oldest first)"),
		fs.String("tag", "", "comma-separated tags to filter results"),
		fs.Bool("with-stat", false, "include object stat fields")
}

// runList implements the "list" command.
func runList(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("list")
	includeDeleted, offset, limit, format, sort, tagList, withStat := declareListFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 0, 0); err != nil {
		return fmt.Errorf("list: %w", err)
	}
	if err := validateListFormat(*format); err != nil {
		return fmt.Errorf("list: %w", err)
	}
	if err := validateSortOption(*sort); err != nil {
		return fmt.Errorf("list: %w", err)
	}
	if err := validatePagination(*offset, *limit); err != nil {
		return fmt.Errorf("list: %w", err)
	}

	opts := models.ListOptions{
		IncludeDeleted: resolveIncludeDeleted(b, fs, *includeDeleted),
		Offset:         *offset,
		Limit:          *limit,
		Sort:           *sort,
		Tags:           parseTagList(*tagList),
	}
	objects, err := b.ListObjects(ctx, opts)
	if err != nil {
		return fmt.Errorf("list: %w", err)
	}
	if err := printObjectList(ctx, b, objects, *format, *withStat); err != nil {
		return fmt.Errorf("list: %w", err)
	}
	return nil
}

// parseTagList splits a comma-separated tag string into trimmed, non-empty tags.
func parseTagList(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

// declareUpdateFlags declares the flags of the "update" command.
func declareUpdateFlags(fs *pflag.FlagSet) (description *string) {
	return fs.String("description", "", "new object description")
}

// runUpdate implements the "update" command.
func runUpdate(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("update")
	description := declareUpdateFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, 1); err != nil {
		return fmt.Errorf("update: %w", err)
	}
	id := models.ObjectID(fs.Args()[0])

	opts := manager.UpdateObjectOptions{}
	if *description != "" || hasFlag(fs, "description") {
		opts.Description = description
	}

	obj, err := b.UpdateObject(ctx, id, opts)
	if err != nil {
		return fmt.Errorf("update: %w", err)
	}
	fmt.Printf("updated object %s\n", obj.ID)
	return nil
}

// hasFlag reports whether the named flag was explicitly provided on the
// command line.
func hasFlag(fs *pflag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *pflag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

// declareRecoverFlags declares the flags of the "recover" command.
func declareRecoverFlags(fs *pflag.FlagSet) (from *string) {
	return fs.String("from", "", "tar archive to restore as the object's actual data (use - for stdin)")
}

// runRecover implements the "recover" command.
func runRecover(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("recover")
	from := declareRecoverFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, 1); err != nil {
		return fmt.Errorf("recover: %w", err)
	}
	if err := rejectEmptyFromFlag(fs, *from); err != nil {
		return fmt.Errorf("recover: %w", err)
	}
	id := models.ObjectID(fs.Args()[0])

	var r io.Reader
	if *from != "" {
		in, err := openInput(*from)
		if err != nil {
			return fmt.Errorf("recover: open archive: %w", err)
		}
		defer in.Close()
		r = in
	}

	if err := b.RestoreObject(ctx, id, r); err != nil {
		return fmt.Errorf("recover: %w", err)
	}
	fmt.Printf("recovered object %s\n", id)
	return nil
}

// declareGCFlags declares the flags of the "gc" command.
func declareGCFlags(fs *pflag.FlagSet) (dryRun *bool, status *string) {
	return fs.Bool("dry-run", false, "list candidates without deleting"),
		fs.String("status", "", "filter by status: creating, deleted, or ceased")
}

// runGC implements the "gc" command.
func runGC(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("gc")
	dryRun, status := declareGCFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 0, 0); err != nil {
		return fmt.Errorf("gc: %w", err)
	}

	filter := strings.ToLower(strings.TrimSpace(*status))
	switch filter {
	case "", "creating", "deleted", "ceased":
	default:
		return fmt.Errorf("gc: invalid status %q", *status)
	}

	// Default GC scans creating and ceased objects, honoring retention for ceased.
	if filter == "" || filter == "ceased" {
		force := filter == "ceased"
		if *dryRun {
			fmt.Println("dry-run: would run GC for ceased objects")
		} else {
			if err := b.GCObjects(ctx, force); err != nil {
				return fmt.Errorf("gc: %w", err)
			}
			fmt.Println("gc completed for ceased objects")
		}
	}

	if filter == "" || filter == "creating" {
		objects, err := b.ListCreatingObjects(ctx)
		if err != nil {
			return fmt.Errorf("gc: list creating: %w", err)
		}
		if len(objects) == 0 && filter == "creating" {
			fmt.Println("no creating objects to gc")
			return nil
		}
		for _, obj := range objects {
			if *dryRun {
				fmt.Printf("dry-run: would clean up creating object %s at %s\n", obj.ID, obj.Path)
				continue
			}
			if err := b.CleanupCreatingObject(ctx, obj.ID); err != nil {
				return fmt.Errorf("gc: cleanup creating %s: %w", obj.ID, err)
			}
			fmt.Printf("cleaned up creating object %s\n", obj.ID)
		}
	}

	if filter == "" || filter == "deleted" {
		objects, err := b.ListDeletedObjects(ctx)
		if err != nil {
			return fmt.Errorf("gc: list deleted: %w", err)
		}
		if len(objects) == 0 && filter == "deleted" {
			fmt.Println("no deleted objects to gc")
			return nil
		}
		for _, obj := range objects {
			if *dryRun {
				fmt.Printf("dry-run: would finalize deleted object %s\n", obj.ID)
				continue
			}
			if err := b.DeleteObject(ctx, obj.ID); err != nil {
				fmt.Fprintf(os.Stderr, "gc: finalize %s: %v\n", obj.ID, err)
				continue
			}
			fmt.Printf("finalized deleted object %s\n", obj.ID)
		}
	}

	return nil
}

// declareSearchFlags declares the flags of the "search" command.
func declareSearchFlags(fs *pflag.FlagSet) (includeDeleted *bool, offset, limit *int, format, sort *string, withStat *bool) {
	return fs.Bool("include-deleted", false, "include deleted and ceased objects"),
		fs.Int("offset", 0, "number of results to skip"),
		fs.Int("limit", 0, "maximum number of results to return"),
		fs.String("format", "yaml", "output format: yaml or json"),
		fs.String("sort", "time:desc", "sort order: time:desc (newest first) or time:asc (oldest first)"),
		fs.Bool("with-stat", false, "include object stat fields")
}

// runSearch implements the "search" command.
func runSearch(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("search")
	includeDeleted, offset, limit, format, sort, withStat := declareSearchFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, 1); err != nil {
		return fmt.Errorf("search: %w", err)
	}
	if err := validateListFormat(*format); err != nil {
		return fmt.Errorf("search: %w", err)
	}
	if err := validateSortOption(*sort); err != nil {
		return fmt.Errorf("search: %w", err)
	}
	if err := validatePagination(*offset, *limit); err != nil {
		return fmt.Errorf("search: %w", err)
	}

	terms, err := parseSearchQuery(fs.Args()[0])
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}

	objects, err := b.SearchObjects(ctx, terms, models.ListOptions{
		IncludeDeleted: resolveIncludeDeleted(b, fs, *includeDeleted),
		Offset:         *offset,
		Limit:          *limit,
		Sort:           *sort,
	})
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	if err := printObjectList(ctx, b, objects, *format, *withStat); err != nil {
		return fmt.Errorf("search: %w", err)
	}
	return nil
}

// parseSearchQuery splits a raw search query into terms using '|' as the OR
// separator. It rejects whitespace and backslash escapes because the search
// command does not support quoting or escaping.
func parseSearchQuery(query string) ([]string, error) {
	terms, err := manager.ParseSearchQuery(query)
	if err != nil {
		// Translate sentinel into plain messages to preserve existing CLI error text.
		if errors.Is(err, apperrors.ErrInvalidSearchQuery) {
			if strings.ContainsRune(query, '\\') {
				return nil, fmt.Errorf("search query cannot contain backslash escapes")
			}
			if strings.ContainsRune(query, ' ') || strings.ContainsRune(query, '\t') {
				return nil, fmt.Errorf("search query cannot contain spaces or tabs")
			}
			return nil, fmt.Errorf("search query contains an empty term")
		}
		return nil, err
	}
	return terms, nil
}

// runTag implements the "tag" command.
func runTag(ctx context.Context, b backend.Backend, args []string) error {
	if err := requireArgs(args, 3, 3); err != nil {
		return fmt.Errorf("tag: %w", err)
	}
	sub := args[0]
	id := models.ObjectID(args[1])
	tags := splitList(args[2])
	if len(tags) == 0 {
		return fmt.Errorf("tag: at least one tag is required")
	}

	for _, tag := range tags {
		switch sub {
		case "add":
			if err := b.AddTag(ctx, id, tag); err != nil {
				return fmt.Errorf("tag add: %w", err)
			}
			fmt.Printf("added tag %q to %s\n", tag, id)
		case "remove":
			if err := b.RemoveTag(ctx, id, tag); err != nil {
				return fmt.Errorf("tag remove: %w", err)
			}
			fmt.Printf("removed tag %q from %s\n", tag, id)
		default:
			return fmt.Errorf("tag: unknown subcommand %q (expected add or remove)", sub)
		}
	}
	return nil
}

// runMove implements the "move" command.
func runMove(ctx context.Context, b backend.Backend, args []string) error {
	if err := requireArgs(args, 1, -1); err != nil {
		return fmt.Errorf("move: %w", err)
	}
	id := models.ObjectID(args[0])
	classify := flattenClassifyArgs(args[1:])
	if err := b.MoveObject(ctx, id, classify); err != nil {
		return fmt.Errorf("move: %w", err)
	}
	fmt.Printf("moved object %s\n", id)
	return nil
}

// flattenClassifyArgs expands any slash-separated classify segments into a
// flat list. This allows users to write either "move id a/b" or "move id a b".
func flattenClassifyArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for _, arg := range args {
		for _, seg := range strings.Split(arg, "/") {
			seg = strings.TrimSpace(seg)
			if seg != "" {
				out = append(out, seg)
			}
		}
	}
	return out
}

// runDelete implements the "delete" command.
func runDelete(ctx context.Context, b backend.Backend, args []string) error {
	if err := requireArgs(args, 1, 1); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	id := models.ObjectID(args[0])
	if err := b.DeleteObject(ctx, id); err != nil {
		return fmt.Errorf("delete: %w", err)
	}
	fmt.Printf("deleted object %s\n", id)
	return nil
}

// declareGetFlags declares the flags of the "get" command.
func declareGetFlags(fs *pflag.FlagSet) (out *string) {
	return fs.String("out", "", "local file to write the content to (use - for stdout); default is stdout for text content")
}

// runGet implements the "get" command.
//
// The second argument names a file inside the object, not a local destination.
// Content is written to stdout unless --out names a local file. Binary content
// requires --out: it is refused on the stdout path, whether stdout is a
// terminal, a pipe, or a redirect, because printing or piping raw bytes
// reports success while handing the caller unreadable data.
func runGet(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("get")
	out := declareGetFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 2, 2); err != nil {
		return fmt.Errorf("get: %w", err)
	}
	if err := rejectEmptyOutFlag(fs, *out); err != nil {
		return fmt.Errorf("get: %w", err)
	}
	id := models.ObjectID(fs.Args()[0])
	filename := fs.Args()[1]

	if *out != "" && *out != "-" {
		if err := rejectNonRegularTarget(*out); err != nil {
			return fmt.Errorf("get: %w", err)
		}
	}

	rc, err := b.ReadActualFile(ctx, id, filename)
	if err != nil {
		return fmt.Errorf("get: %w", err)
	}
	defer rc.Close()

	if *out != "" && *out != "-" {
		if err := writeFileAtomic(*out, rc, 0o644); err != nil {
			return fmt.Errorf("get: %w", err)
		}
		fmt.Printf("wrote %s\n", *out)
		return nil
	}

	binaryErr := fmt.Errorf("%w: %q is binary content and cannot be written to stdout; pass --out <path> to save it to a file", apperrors.ErrInvalidArgument, filename)
	return copyToStdout(rc, "get", binaryErr)
}

// declareGetArchiveFlags declares the flags of the "get-archive" command.
func declareGetArchiveFlags(fs *pflag.FlagSet) (out *string) {
	return fs.String("out", "", "local file to write the archive to (use - for stdout); required because the archive is binary")
}

// runGetArchive implements the "get-archive" command.
//
// The archive is a tar stream, so it is binary by nature. It cannot go to
// stdout; --out writes it to a local file atomically.
func runGetArchive(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("get-archive")
	out := declareGetArchiveFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 1, 1); err != nil {
		return fmt.Errorf("get-archive: %w", err)
	}
	if err := rejectEmptyOutFlag(fs, *out); err != nil {
		return fmt.Errorf("get-archive: %w", err)
	}
	id := models.ObjectID(fs.Args()[0])

	if *out != "" && *out != "-" {
		if err := rejectNonRegularTarget(*out); err != nil {
			return fmt.Errorf("get-archive: %w", err)
		}
	}

	rc, err := b.ReadActualArchive(ctx, id)
	if err != nil {
		return fmt.Errorf("get-archive: %w", err)
	}
	defer rc.Close()

	if *out != "" && *out != "-" {
		if err := writeFileAtomic(*out, rc, 0o644); err != nil {
			return fmt.Errorf("get-archive: %w", err)
		}
		fmt.Printf("wrote %s\n", *out)
		return nil
	}

	binaryErr := fmt.Errorf("%w: the archive is a binary tar stream and cannot be written to stdout; pass --out <path> to save it to a file", apperrors.ErrInvalidArgument)
	return copyToStdout(rc, "get-archive", binaryErr)
}

// declarePutFlags declares the flags of the "put" command.
func declarePutFlags(fs *pflag.FlagSet) (from *string, force *bool) {
	return fs.String("from", "", "local file to read (use - for stdin); default is stdin when stdin is redirected"),
		fs.Bool("force", false, "replace an existing destination file")
}

// runPut implements the "put" command.
func runPut(ctx context.Context, b backend.Backend, args []string) error {
	fs := newFlagSet("put")
	from, force := declarePutFlags(fs)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if err := requireArgs(fs.Args(), 2, 2); err != nil {
		return fmt.Errorf("put: %w", err)
	}
	if err := rejectEmptyFromFlag(fs, *from); err != nil {
		return fmt.Errorf("put: %w", err)
	}
	id := models.ObjectID(fs.Args()[0])
	filename := fs.Args()[1]

	src := *from
	if src == "" {
		if term.IsTerminal(int(os.Stdin.Fd())) {
			return fmt.Errorf("put: --from is required when stdin is a terminal")
		}
		src = "-"
	}
	r, err := openInput(src)
	if err != nil {
		return fmt.Errorf("put: open input: %w", err)
	}
	defer r.Close()
	if err := rejectDirectoryInput(r, src); err != nil {
		return fmt.Errorf("put: %w", err)
	}

	writer, ok := b.(backend.OverwriteBackend)
	if !ok {
		return fmt.Errorf("put: backend does not support safe whole-file writes")
	}
	if err := writer.WriteActualFileWithOverwrite(ctx, id, filename, r, *force); err != nil {
		return fmt.Errorf("put: %w", err)
	}
	fmt.Printf("wrote %s to object %s\n", filename, id)
	return nil
}

// openInput opens an input source. A path of "-" means stdin; the returned
// ReadCloser will not close stdin when closed.
func openInput(path string) (io.ReadCloser, error) {
	if path == "-" {
		return io.NopCloser(os.Stdin), nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	return f, nil
}

// runPutArchive implements the "put-archive" command.
func runPutArchive(ctx context.Context, b backend.Backend, args []string) error {
	if err := requireArgs(args, 2, 2); err != nil {
		return fmt.Errorf("put-archive: %w", err)
	}
	id := models.ObjectID(args[0])
	archivePath := args[1]

	r, err := openInput(archivePath)
	if err != nil {
		return fmt.Errorf("put-archive: open archive: %w", err)
	}
	defer r.Close()

	if err := b.UpdateActualData(ctx, id, r); err != nil {
		return fmt.Errorf("put-archive: %w", err)
	}
	fmt.Printf("wrote archive to object %s\n", id)
	return nil
}

// printObject prints a single object\'s metadata in a human-readable form.
func printObject(obj *models.Object) {
	fmt.Printf("ID:            %s\n", obj.ID)
	fmt.Printf("Name:          %s\n", obj.Name)
	fmt.Printf("Path:          %s\n", obj.Path)
	fmt.Printf("Description:   %s\n", obj.Description)
	fmt.Printf("Status:        %s\n", obj.Status)
	fmt.Printf("SchemaVersion: %d\n", obj.SchemaVersion)
	fmt.Printf("CreatedAt:     %s\n", obj.CreatedAt.Format(time.RFC3339))
	fmt.Printf("UpdatedAt:     %s\n", obj.UpdatedAt.Format(time.RFC3339))
	if obj.DeletedAt != nil {
		fmt.Printf("DeletedAt:     %s\n", obj.DeletedAt.Format(time.RFC3339))
	}
	if obj.CeasedAt != nil {
		fmt.Printf("CeasedAt:      %s\n", obj.CeasedAt.Format(time.RFC3339))
	}
	fmt.Printf("Tags:          %s\n", strings.Join(obj.Tags, ", "))
	fmt.Printf("DataRef:       %s\n", obj.DataRef)
}

// validateListFormat returns an error if format is not a supported list output format.
func validateListFormat(format string) error {
	switch format {
	case "yaml", "json":
		return nil
	default:
		return fmt.Errorf("unsupported format %q (expected yaml or json)", format)
	}
}

// validateSortOption returns an error if sort is not a supported sort option.
// Supported values are "time:desc" (newest first, default) and "time:asc"
// (oldest first), which order results by the YYYY/MMDD/HHMM prefix of the
// object path.
func validateSortOption(sort string) error {
	switch sort {
	case "time:desc", "time:asc":
		return nil
	default:
		return fmt.Errorf("unsupported sort %q (expected time:desc or time:asc)", sort)
	}
}

// validatePagination rejects negative offset or limit values. The metadata
// adapter silently clamps negative values, which would hide a caller mistake
// such as "--offset -1" behind an empty successful result.
func validatePagination(offset, limit int) error {
	if offset < 0 {
		return fmt.Errorf("invalid offset %d (must be zero or positive)", offset)
	}
	if limit < 0 {
		return fmt.Errorf("invalid limit %d (must be zero or positive)", limit)
	}
	return nil
}

// resolveIncludeDeleted combines the --include-deleted flag with the
// TOPSAILAI_DATA_INCLUDE_DELETED configuration value. The flag wins when it is
// set explicitly; otherwise the configured default applies. Without this the
// documented environment variable would be parsed but never take effect.
func resolveIncludeDeleted(b backend.Backend, fs *pflag.FlagSet, flagValue bool) bool {
	if fs.Changed("include-deleted") {
		return flagValue
	}
	if cfg := b.Config(); cfg != nil {
		return cfg.IncludeDeleted
	}
	return flagValue
}

// printObjectList prints objects using the requested format.
func printObjectList(ctx context.Context, b backend.Backend, objects []*models.Object, format string, withStat bool) error {
	items := make([]listObject, 0, len(objects))
	for _, obj := range objects {
		tags := obj.Tags
		if tags == nil {
			tags = []string{}
		}
		item := listObject{
			ID:            string(obj.ID),
			Name:          obj.Name,
			Path:          obj.Path,
			Description:   obj.Description,
			Status:        string(obj.Status),
			Tags:          tags,
			CreatedAt:     obj.CreatedAt,
			UpdatedAt:     obj.UpdatedAt,
			SchemaVersion: obj.SchemaVersion,
			DataRef:       obj.DataRef,
		}
		if withStat {
			stat, err := readObjectStat(ctx, b, obj)
			if err != nil {
				return err
			}
			item.ReadCount = &stat.ReadCount
			item.LastReadAt = stat.LastReadAt
			item.WriteCount = &stat.WriteCount
			item.LastWrittenAt = stat.LastWrittenAt
		}
		items = append(items, item)
	}

	if format == "json" {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(items)
	}
	out, err := yaml.Marshal(items)
	if err != nil {
		return fmt.Errorf("marshal yaml: %w", err)
	}
	_, err = os.Stdout.Write(out)
	return err
}

// listObject is the optional-stat representation used by list/search output.
type listObject struct {
	ID            string     `json:"id" yaml:"id"`
	Name          string     `json:"name" yaml:"name"`
	Path          string     `json:"path" yaml:"path"`
	Description   string     `json:"description" yaml:"description"`
	Status        string     `json:"status" yaml:"status"`
	Tags          []string   `json:"tags" yaml:"tags"`
	CreatedAt     time.Time  `json:"created_at" yaml:"created_at"`
	UpdatedAt     time.Time  `json:"updated_at" yaml:"updated_at"`
	SchemaVersion int        `json:"schema_version" yaml:"schema_version"`
	DataRef       string     `json:"data_ref" yaml:"data_ref"`
	ReadCount     *uint64    `json:"read_count,omitempty" yaml:"read_count,omitempty"`
	LastReadAt    *time.Time `json:"last_read_at,omitempty" yaml:"last_read_at,omitempty"`
	WriteCount    *uint64    `json:"write_count,omitempty" yaml:"write_count,omitempty"`
	LastWrittenAt *time.Time `json:"last_written_at,omitempty" yaml:"last_written_at,omitempty"`
}

// isTarBytes reports whether buf looks like a tar archive by inspecting its
// first bytes.
func isTarBytes(buf []byte) bool {
	tr := tar.NewReader(bytes.NewReader(buf))
	_, err := tr.Next()
	return err == nil
}

// isTarArchive reports whether a file looks like a tar archive by inspecting
// its first bytes.
func isTarArchive(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	tr := tar.NewReader(f)
	_, err = tr.Next()
	return err == nil
}
