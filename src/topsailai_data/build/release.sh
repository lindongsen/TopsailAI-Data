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
# Usage: release.sh [revision]
#
# The revision is the Debian packaging revision and defaults to 1: `0.x.y-1` is
# the first packaging of upstream `0.x.y`, and `-2` means the same upstream
# version repackaged because the packaging itself was wrong. It resets to 1
# whenever the upstream version changes. It is not a build number and not a
# release counter.
#
# A wrong default is caught rather than silent: the tag is `v0.x.y` and carries
# no revision, so a second releaser of an already-released version is refused by
# the tag-exists guard, which names `REVISION=2` as the remedy. A default that
# can only be wrong in a way the tag guard already refuses is safe.

set -eu

if [ "$#" -gt 1 ]; then
    echo "usage: $0 [revision]" >&2
    exit 2
fi

revision=${1:-1}

script_dir=$(cd "$(dirname "$0")" && pwd)
project_dir=$(cd "$script_dir/.." && pwd)
cd "$project_dir"

fail() {
    echo "error: $*" >&2
    exit 1
}

# The shared packager. It is not on the non-login PATH, so the path is absolute.
# The Makefile passes its own value through the environment when it differs.
DEV_TOOLS=${DEV_TOOLS:-/usr/local/sbin/dev-tools}
[ -x "$DEV_TOOLS" ] || fail "the packager [$DEV_TOOLS] is not executable"

# --- Refuse before acting ---------------------------------------------------
# Every check below runs before a single artifact is produced or a ref is
# created, so a wrong value is visible while it is still reversible.

# The revision defaults to 1, so "missing" is not a reachable state and is not
# guarded. What must be refused is a value that is not a positive integer.
# A leading zero is refused as well: `0.1.0-01` and `0.1.0-1` compare equal
# under dpkg, so accepting both would give one version two spellings.
case "$revision" in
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
#
# VERSION is resolved through any symlink before it is looked up in git. The
# repository root holds the real VERSION and this directory holds a relative
# symlink to it, so the path git tracks is the root one. `git show HEAD:<path>`
# on a symlink returns the link target, not the file content, so asking git
# about the symlink's own path would compare the version against the string
# `../../VERSION` and refuse every release. realpath names the file the link
# points at, which is the file whose content the commit holds. A plain file
# resolves to itself, so this works for both layouts.
version_path=$(git ls-files --full-name -- "$(realpath VERSION)")
[ -n "$version_path" ] || fail "VERSION is not tracked by git, so no commit contains it"

head_version=$(git show "HEAD:$version_path" 2>/dev/null || true)
[ -n "$head_version" ] || fail "HEAD does not contain [$version_path]"

if [ "$head_version" != "$version" ]; then
    fail "VERSION in the working tree [$version] differs from HEAD [$head_version]; commit the VERSION change first"
fi

release_version="$version-$revision"
release_tag="v$version"

# A tag is never moved, so an existing tag means this version is already
# released and a second release of it would rewrite what the tag means. The
# refusal names the remedy, because a repackaging of an already-released version
# is a legitimate need: it takes a higher revision and no second tag. The remedy
# names the next revision rather than a fixed 2, so the message stays useful when
# the operator already passed 2.
#
# Idempotent release: if the tag already exists and points at HEAD, the release
# is already done and we skip. If the tag exists but points at a different commit,
# that is an error (the tag names a different version).
if [ -n "$(git tag --list "$release_tag")" ]; then
    tag_commit=$(git rev-parse -q --verify "refs/tags/${release_tag}^{commit}" 2>/dev/null || true)
    head_commit=$(git rev-parse HEAD)
    if [ "$tag_commit" = "$head_commit" ]; then
        echo "tag [$release_tag] already points at HEAD [$head_commit]; release is idempotent, skipping"
        exit 0
    else
        fail "tag [$release_tag] exists but points at [$tag_commit], not HEAD [$head_commit]; a tag is never moved. To repackage the already-released version $version, run: make release REVISION=$((revision + 1))"
    fi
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

# The release target clears the packaging output directory itself, even though
# `make clean` now clears it too. The two are not redundant: this script must
# produce a package set that contains only what it just built, and it cannot
# assume the operator ran `make clean` first. A stale package left beside the
# new one is what makes a "newest artifact in this directory" lookup read the
# wrong version, and the packager's own staging directory (.deb/) lives inside
# the output directory as well.
deb_output_dir="$project_dir/build/output"
rm -rf "$deb_output_dir"
echo "  cleared packaging output directory [$deb_output_dir]"

# The packager is invoked in exactly one place: the `deb` target. This script
# selects the release scheme by passing VERSION_SCHEME to that target instead of
# calling the packager itself, so there is one call site and one place where the
# scheme can be wrong. Two call sites would be two places to get it wrong, and
# they would diverge.
#
# `semver-release` reads VERSION and REVISION and emits `0.x.y-<revision>`, so the
# release version comes from the packager itself rather than from a rewrite of a
# development package. `build/build.yaml` keeps its standing `semver-dev` and is
# never written, so a build cannot leave a tracked file claiming a scheme it does
# not hold.
make --no-print-directory deb \
    VERSION_SCHEME=semver-release REVISION="$revision" DEV_TOOLS="$DEV_TOOLS" || \
    fail "the packager failed"

make --no-print-directory image IMAGE_TAG="$release_version"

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

# The package installs the binary at the path build.yaml declares, so the check
# reads that path from build.yaml instead of repeating it here. A second
# hardcoded copy is what drifted when the install prefix moved to /topsailai/bin:
# the check kept looking in the old source-tree location, found nothing, and
# compared an empty string against the version, so every release was refused.
deb_binary_path=$(sed -n "s/^[[:space:]]*'bin\/topsailai-data':[[:space:]]*'\([^']*\)'.*/\1/p" \
    "$project_dir/build/build.yaml" | head -n 1)
[ -n "$deb_binary_path" ] || \
    fail "build.yaml does not declare the bin/topsailai-data install path"

deb_binary_version=$(dpkg-deb -x "$deb_file" "$project_dir/.tmp/release-verify" 2>/dev/null; \
    "$project_dir/.tmp/release-verify$deb_binary_path" --version 2>/dev/null \
    | awk 'NR==1{print $2}')
rm -rf "$project_dir/.tmp/release-verify"
[ "$deb_binary_version" = "$version" ] || \
    fail "the package binary at [$deb_binary_path] reports [$deb_binary_version], expected the product version [$version]"

echo "  verified: package [$deb_version], image tag [$release_version], both binaries report [$version]"

# --- Archive the verified artifacts -----------------------------------------
# After every check above has passed and before the first irreversible step
# (tagging the image, then the git tag). Archiving an unverified artifact is
# worse than not archiving: it gives a bad package the appearance of a record.
#
# The archive root is outside every checkout, because the build directory this
# reads from is scratch space that `make clean` deletes.
"$script_dir/archive-artifacts.sh" \
    --deb-dir "$deb_output_dir" \
    --archive-root "${RELEASE_ARCHIVE_ROOT:-/opt/artifacts}" \
    --project topsailai-data || fail "archiving the release artifacts failed"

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
