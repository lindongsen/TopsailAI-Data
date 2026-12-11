#!/bin/sh
# Release one version: build the package and the image from the current commit
# with the release version, tag that commit, and push the tag.
#
# This is the only release entry point. `make deb` and `make image` are
# development builds and cannot produce a release version, so there is no flag
# that turns one of them into a release.
#
# A release needs two conditions, and this script can enforce only the first:
#
#   1. VERSION holds the intended 0.x.y and that value is committed.
#   2. A human explicitly approved this release.
#
# The script proves that someone ran it, never who. Approval stays a human
# decision and is not machine-guaranteed.
#
# Usage: release.sh <revision>

set -eu

if [ "$#" -ne 1 ]; then
    echo "usage: $0 <revision>" >&2
    exit 2
fi

revision=$1

script_dir=$(cd "$(dirname "$0")" && pwd)
project_dir=$(cd "$script_dir/.." && pwd)
cd "$project_dir"

fail() {
    echo "error: $*" >&2
    exit 1
}

# --- Refuse before acting ---------------------------------------------------
# Every check below runs before a single artifact is produced or a ref is
# created, so a wrong value is visible while it is still reversible.

# REVISION is mandatory and has no default: a default would let two people
# release the same version with different revisions and neither would notice.
case "$revision" in
    '')
        fail "REVISION is required, for example: make release REVISION=1"
        ;;
    *[!0-9]*)
        fail "REVISION [$revision] must be a positive integer"
        ;;
    0|0*)
        fail "REVISION [$revision] must be a non-zero integer without a leading zero, so a release sorts above every development build"
        ;;
esac

[ -f VERSION ] || fail "VERSION is missing from the project folder"
version=$(cat VERSION)
case "$version" in
    *[!0-9.]*|'')
        fail "VERSION holds [$version], not a 0.x.y product version"
        ;;
esac
case "$version" in
    *.*.*.*)
        fail "VERSION holds [$version], which has more than three components"
        ;;
esac

# A dirty tree means the artifacts would contain code that is not in the commit
# the tag points at, so the tag would name source that does not match the bytes.
if [ -n "$(git status --porcelain)" ]; then
    echo "error: the working tree is dirty; a release must be built from a commit" >&2
    git status --porcelain >&2
    exit 1
fi

# The tag must point at a commit that contains the released VERSION value.
version_path=$(git ls-files --full-name VERSION)
[ -n "$version_path" ] || fail "VERSION is not tracked by git, so no commit contains it"

head_version=$(git show "HEAD:$version_path" 2>/dev/null || true)
[ -n "$head_version" ] || fail "HEAD does not contain [$version_path]"

if [ "$head_version" != "$version" ]; then
    fail "VERSION in the working tree [$version] differs from HEAD [$head_version]; commit the VERSION change first"
fi

release_version="$version-$revision"
release_tag="v$version"

# A tag is never moved, so an existing tag means this version is already
# released and a second release of it would rewrite what the tag means.
if [ -n "$(git tag --list "$release_tag")" ]; then
    fail "tag [$release_tag] already exists; a tag is never moved, ship a new version instead"
fi

commit=$(git rev-parse HEAD)
short_commit=$(git rev-parse --short HEAD)

# Print the version before creating the tag, so a wrong value is visible while
# it is still reversible.
echo
echo "  releasing:  $release_version"
echo "  tag:        $release_tag"
echo "  commit:     $commit"
echo "  revision:   $revision"
echo

# --- Build both artifacts from this commit ----------------------------------

# The release target clears the packaging output directory itself. `make clean`
# removes only ./bin and the Go test cache, so a stale package survives it and a
# "newest artifact in this directory" lookup can read the old value.
deb_output_dir="$project_dir/build/output"
rm -rf "$deb_output_dir"
echo "  cleared packaging output directory [$deb_output_dir]"

make --no-print-directory deb
make --no-print-directory image IMAGE_TAG="$release_version"

# The packager implements only the legacy `timestamp` scheme and `semver-dev`,
# so it produces a development version. Rewriting that revision into the release
# revision is the one step it cannot do; the script verifies the payload is
# unchanged while doing it.
dev_deb=$(ls "$deb_output_dir"/*.deb 2>/dev/null || true)
[ -n "$dev_deb" ] || fail "the packager produced no package in [$deb_output_dir]"
dev_deb_count=$(printf '%s\n' "$dev_deb" | wc -l)
[ "$dev_deb_count" -eq 1 ] || fail "expected exactly one package in [$deb_output_dir], found [$dev_deb_count]"

"$script_dir/release-deb-version.sh" "$dev_deb" "$deb_output_dir" "$release_version"

# --- Verify both artifacts tell the same story ------------------------------

deb_file="$deb_output_dir/topsailai-data-$release_version.deb"
[ -f "$deb_file" ] || fail "the release package [$deb_file] was not produced"

deb_version=$(dpkg-deb -f "$deb_file" Version)
[ "$deb_version" = "$release_version" ] || \
    fail "the package reports [$deb_version], expected [$release_version]"

# The image tag is the same string as the package version, so an operator can
# match a running container to an installed package without a lookup table.
image_tag=$(docker image inspect "topsailai-data:$release_version" \
    --format '{{index .Config.Labels "org.opencontainers.image.revision"}}' 2>/dev/null || true)
[ -n "$image_tag" ] || fail "the image [topsailai-data:$release_version] was not produced"

image_revision=$(docker image inspect "topsailai-data:$release_version" \
    --format '{{index .Config.Labels "org.opencontainers.image.revision"}}')
[ "$image_revision" = "$commit" ] || \
    fail "the image label revision [$image_revision] does not match the commit [$commit]"

# The binary reports the base product version, never the packaging revision, so
# the check is against VERSION rather than against the release string.
image_binary_version=$(docker run --rm "topsailai-data:$release_version" --version 2>/dev/null \
    | awk 'NR==1{print $2}')
[ "$image_binary_version" = "$version" ] || \
    fail "the image binary reports [$image_binary_version], expected the product version [$version]"

deb_binary_version=$(dpkg-deb -x "$deb_file" "$project_dir/.tmp/release-verify" 2>/dev/null; \
    "$project_dir/.tmp/release-verify/TopsailAI/src/topsailai_data/bin/topsailai-data" --version 2>/dev/null \
    | awk 'NR==1{print $2}')
rm -rf "$project_dir/.tmp/release-verify"
[ "$deb_binary_version" = "$version" ] || \
    fail "the package binary reports [$deb_binary_version], expected the product version [$version]"

echo "  verified: package [$deb_version], image tag [$release_version], both binaries report [$version]"

# A release publishes the immutable release tag and the movable `latest`, plus a
# commit-addressed tag. `latest` is a convenience pointer, never a deploy target.
docker tag "topsailai-data:$release_version" "topsailai-data:sha-$short_commit"
docker tag "topsailai-data:$release_version" "topsailai-data:latest"
echo "  tagged image: $release_version, sha-$short_commit, latest"

# --- Tag and push -----------------------------------------------------------

# Annotated, so the release record carries its own author, date and message and
# survives independently of the commit.
git tag -a "$release_tag" -m "release $version" "$commit"
echo "  created annotated tag [$release_tag] on [$commit]"

# A command named release that leaves the tag local has not released anything,
# because a local tag is invisible to every other checkout and to CI.
git push origin "$release_tag"

# Verify against the remote rather than the local ref, because a local-only tag
# is not a release whatever `git tag --list` says.
remote_tag=$(git ls-remote --tags origin "refs/tags/$release_tag" | awk '{print $1}')
[ -n "$remote_tag" ] || fail "tag [$release_tag] is not on the remote after pushing it"

echo "  verified: [$release_tag] is on origin at [$remote_tag]"
echo
echo "  released $release_version"
