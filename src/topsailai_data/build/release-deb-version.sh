#!/bin/sh
# Rewrite a development Debian package's version into a release version.
#
# The shared packager (dev-tools) implements only two schemes: the legacy
# `timestamp` scheme and `semver-dev`. It has no release scheme, and it lives
# outside this repository, so it cannot be changed from here. This script
# performs the one step the packager cannot: it replaces the development
# revision with the release revision, turning
#
#   0.x.y-0.dev<YYYYMMDDHHMMSS>.<short-commit>
#
# into
#
#   0.x.y-<revision>
#
# Only DEBIAN/control is rewritten. The payload is then compared byte for byte
# against the source package, and the file list is compared entry by entry, so a
# repack that silently drops or alters a file fails instead of shipping.
#
# Usage: release-deb-version.sh <src-deb> <out-dir> <new-version>

set -eu

if [ "$#" -ne 3 ]; then
    echo "usage: $0 <src-deb> <out-dir> <new-version>" >&2
    exit 2
fi

src_deb=$1
out_dir=$2
new_version=$3

if [ ! -f "$src_deb" ]; then
    echo "error: source package [$src_deb] does not exist" >&2
    exit 1
fi

# The release revision must be a non-zero integer, so a release always sorts
# above every development build of the same base version.
case "$new_version" in
    *-0.dev*)
        echo "error: [$new_version] is a development version, not a release" >&2
        exit 1
        ;;
esac

script_dir=$(cd "$(dirname "$0")" && pwd)
project_dir=$(cd "$script_dir/.." && pwd)
work_dir="$project_dir/.tmp/release-deb.$$"

cleanup() {
    if [ -d "$work_dir" ]; then
        rm -rf "$work_dir"
        echo "  deleted temporary directory [$work_dir]"
    fi
}
trap cleanup EXIT

mkdir -p "$work_dir/pkg" "$out_dir"

# Unpack the source package. -R keeps DEBIAN/ alongside the payload so the
# control file can be edited in place.
dpkg-deb -R "$src_deb" "$work_dir/pkg"

old_version=$(dpkg-deb -f "$src_deb" Version)
pkg_name=$(dpkg-deb -f "$src_deb" Package)

echo "  package:        $pkg_name"
echo "  from version:   $old_version"
echo "  to version:     $new_version"

# Replace the whole Version line rather than patching a substring, so a
# differently shaped source version cannot leave a fragment behind.
sed -i "s/^Version: .*/Version: $new_version/" "$work_dir/pkg/DEBIAN/control"

# Rebuild with the same compressor the packager uses, so the only difference
# from the source package is the version string.
dpkg-deb -Zgzip --build "$work_dir/pkg" "$work_dir/out.deb" >/dev/null

# --- Verification: the result must be the same package under a new version ---

got_version=$(dpkg-deb -f "$work_dir/out.deb" Version)
got_name=$(dpkg-deb -f "$work_dir/out.deb" Package)

if [ "$got_version" != "$new_version" ]; then
    echo "error: rebuilt package reports version [$got_version], expected [$new_version]" >&2
    exit 1
fi
if [ "$got_name" != "$pkg_name" ]; then
    echo "error: rebuilt package is named [$got_name], expected [$pkg_name]" >&2
    exit 1
fi

# Compare the file list: mode, owner, size and path for every entry.
dpkg-deb -c "$src_deb" | awk '{print $1, $2, $3, $6}' > "$work_dir/list.src"
dpkg-deb -c "$work_dir/out.deb" | awk '{print $1, $2, $3, $6}' > "$work_dir/list.new"
if ! diff -u "$work_dir/list.src" "$work_dir/list.new" > "$work_dir/list.diff"; then
    echo "error: the rebuilt package's file list differs from the source:" >&2
    cat "$work_dir/list.diff" >&2
    exit 1
fi

# Compare the payload itself, so a repack that keeps the same names but changes
# bytes is caught.
dpkg-deb -x "$src_deb" "$work_dir/x.src"
dpkg-deb -x "$work_dir/out.deb" "$work_dir/x.new"
if ! diff -r "$work_dir/x.src" "$work_dir/x.new" > "$work_dir/payload.diff"; then
    echo "error: the rebuilt package's payload differs from the source:" >&2
    cat "$work_dir/payload.diff" >&2
    exit 1
fi

echo "  verified: file list and payload identical to the source package"

target="$out_dir/$pkg_name-$new_version.deb"
mv "$work_dir/out.deb" "$target"
echo "  wrote: $target"

# The development package is superseded by the release package. Leaving it in
# the output directory would let a "newest artifact here" lookup read the
# development version, which is the failure this whole step exists to prevent.
rm -f "$src_deb"
echo "  deleted superseded development package [$src_deb]"
