// Package version reports the build metadata of the topsailai-data CLI.
//
// The values are injected at build time through the linker, so the binary
// carries the version of the source it was compiled from instead of a
// hand-maintained constant. A plain `go build` leaves the variables empty and
// the package falls back to development markers, so a version query always
// answers successfully.
//
// The product version comes from the project-root VERSION file and is the base
// version only, for example 0.1.0. The Debian revision that a development
// package carries, for example 0.1.0-0.dev20261211172150.8345a8a, is packaging
// metadata and is deliberately not reported here.
package version

import (
	"fmt"
	"runtime"
)

const (
	// Name is the program name reported by a version query. It is required
	// because an operator who receives a pasted block must be able to tell
	// which program produced it.
	Name = "topsailai-data"

	// UnpackagedVersion is reported when no version was injected at build
	// time. It is not a plausible release number, so a local `go build` can
	// never be mistaken for a shipped version.
	UnpackagedVersion = "0.0.0-unpackaged"

	// UnknownCommit is reported when no commit was injected at build time.
	UnknownCommit = "unknown"

	// UnknownTreeState is reported when no tree state was injected at build
	// time.
	UnknownTreeState = "unknown"

	// UnknownBuildDate is reported when no build date was injected at build
	// time.
	UnknownBuildDate = "unknown"

	// TreeStateClean reports a build whose source matches the commit.
	TreeStateClean = "clean"

	// TreeStateDirty reports a build whose source contains changes that are
	// not in the commit. It is a separate field, never a commit suffix, so the
	// commit stays a pure hash that `git cat-file -t` accepts.
	TreeStateDirty = "dirty"
)

// Build metadata injected through `-ldflags -X`. The values stay empty for a
// plain `go build`, which is why every reader goes through Get.
var (
	// Version is the base product version from the project-root VERSION file.
	Version = ""

	// Commit is the full 40-character git commit the binary was built from.
	Commit = ""

	// TreeState is "clean" or "dirty".
	TreeState = ""

	// BuildDate is the UTC build timestamp in RFC3339 format.
	BuildDate = ""
)

// Info holds the resolved build metadata of the running binary. The field order
// is fixed by this declaration, so the JSON object has a stable key order that
// a script can rely on.
type Info struct {
	// Component is the binary name, with no directory and no extension.
	Component string `json:"component" yaml:"component"`

	// Version is the base product version, never the packaging revision.
	Version string `json:"version" yaml:"version"`

	// Commit is the full 40-character hash, with no suffix.
	Commit string `json:"commit" yaml:"commit"`

	// TreeState is "clean" or "dirty".
	TreeState string `json:"treeState" yaml:"treeState"`

	// BuildDate is the build timestamp in RFC3339 UTC, keeping the Z offset.
	BuildDate string `json:"buildDate" yaml:"buildDate"`

	// Toolchain is the toolchain's own version string, with no platform.
	Toolchain string `json:"toolchain" yaml:"toolchain"`

	// Compiler is the compiler that produced the binary, for example gc.
	Compiler string `json:"compiler" yaml:"compiler"`

	// OS is the target operating system.
	OS string `json:"os" yaml:"os"`

	// Arch is the target architecture.
	Arch string `json:"arch" yaml:"arch"`
}

// Get returns the build metadata of the running binary, substituting
// development markers for values that were not injected at build time. The
// toolchain, compiler, operating system and architecture are always known
// because they describe the running binary itself.
func Get() Info {
	return Info{
		Component: Name,
		Version:   valueOr(Version, UnpackagedVersion),
		Commit:    valueOr(Commit, UnknownCommit),
		TreeState: valueOr(TreeState, UnknownTreeState),
		BuildDate: valueOr(BuildDate, UnknownBuildDate),
		Toolchain: runtime.Version(),
		Compiler:  runtime.Compiler,
		OS:        runtime.GOOS,
		Arch:      runtime.GOARCH,
	}
}

// Text renders the metadata as the human-readable block. The first line carries
// the component name and the version, because the two most common machine uses
// are `head -1` and `awk 'NR==1{print $2}'`. Labels are padded so every value
// starts in the same column; the longest label, treeState, fixes that column.
func (i Info) Text() string {
	return fmt.Sprintf("%s %s\n"+
		"  commit:    %s\n"+
		"  treeState: %s\n"+
		"  buildDate: %s\n"+
		"  toolchain: %s %s/%s\n"+
		"  compiler:  %s",
		i.Component, i.Version,
		i.Commit,
		i.TreeState,
		i.BuildDate,
		i.Toolchain, i.OS, i.Arch,
		i.Compiler)
}

// valueOr returns value when it is non-empty, otherwise fallback.
func valueOr(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
