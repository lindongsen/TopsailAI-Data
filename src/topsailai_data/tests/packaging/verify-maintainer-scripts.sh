#!/bin/sh
#
# Verify the maintainer scripts of a built package without installing it.
#
# Why this exists: the postinst and prerm are the only part of the package that
# runs on the target host, and they are the only part that a `dpkg-deb -c`
# listing cannot show. A package can list the right files and still fail to link
# the skill, or remove a link it never created. Neither shows up in an install
# log, so the behaviour is exercised here instead.
#
# The scripts are rendered exactly as the packager renders them (Python's
# string.Template with the parameters from build/build.yaml), then run against a
# temporary root. The install paths are relocated into that root, because running
# the real script would create /topsailai/bin on this host and repoint a tracked
# symlink inside the source tree. Relocating the paths tests the logic; it does
# not test the literal path, which tests/packaging/packaging_test.go asserts.
#
# Usage: verify-maintainer-scripts.sh <package.deb>
#
# Exit status is 0 only when every check passes.

set -eu

if [ "$#" -ne 1 ]; then
    echo "usage: $0 <package.deb>" >&2
    exit 2
fi

deb_file=$1
[ -f "$deb_file" ] || { echo "error: [$deb_file] does not exist" >&2; exit 1; }

script_dir=$(cd "$(dirname "$0")" && pwd)
project_dir=$(cd "$script_dir/../.." && pwd)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT INT TERM

fail() {
    echo "FAIL: $*" >&2
    exit 1
}

pass() {
    echo "PASS: $*"
}

# --- Extract the package -----------------------------------------------------

mkdir -p "$work/root" "$work/control"
dpkg-deb -x "$deb_file" "$work/root"
dpkg-deb -e "$deb_file" "$work/control"

[ -f "$work/control/postinst" ] || fail "the package has no postinst"
[ -f "$work/control/prerm" ] || fail "the package has no prerm"

# --- Render the templates the way the packager does --------------------------
#
# The parameters are read from build/build.yaml so this script cannot drift from
# the package definition. Only the four keys the templates use are read.

render() {
    # Names are prefixed because POSIX sh has no function-local scope: reusing
    # the caller's names would overwrite the global link_bin when the prerm is
    # rendered without a third argument.
    _tpl=$1
    _skill=$2
    # The prerm template does not use link_bin, so the caller may omit it.
    _link=${3:-no}
    python3 - "$project_dir/$_tpl" "$_skill" "$_link" "$work" <<'PY'
import sys
from string import Template

template_path, skill_name, link_bin, work = sys.argv[1:5]
with open(template_path) as handle:
    text = handle.read()

params = {
    "skill_name": skill_name,
    "lib_home": work + "/root/TopsailAI/src/topsailai_data",
    "bin_dir": work + "/root/topsailai/bin",
    "link_bin": link_bin,
}
sys.stdout.write(Template(text).safe_substitute(params))
PY
}

# The client package owns the binary, so it repoints the skill's bin link. The
# server package installs no executable and must not touch that link.
case "$(basename "$deb_file")" in
    topsailai-data-server-*) skill_name=topsailai-data-server; link_bin=no ;;
    topsailai-data-*)        skill_name=topsailai-data;        link_bin=yes ;;
    *) fail "unrecognised package name [$(basename "$deb_file")]" ;;
esac

render build/template/postinst "$skill_name" "$link_bin" > "$work/postinst"
render build/template/prerm "$skill_name" > "$work/prerm"
chmod 755 "$work/postinst" "$work/prerm"

# The rendered script must be valid shell before it is run, because a syntax
# error in a maintainer script makes dpkg leave the package half-configured.
sh -n "$work/postinst" || fail "the rendered postinst is not valid shell"
sh -n "$work/prerm" || fail "the rendered prerm is not valid shell"
pass "rendered maintainer scripts are valid shell"

# --- Run the postinst with an explicit TOPSAILAI_HOME ------------------------

home="$work/home"
mkdir -p "$home"

TOPSAILAI_HOME="$home" HOME="$work/ignored-home" "$work/postinst" configure > "$work/postinst.out" 2>&1 \
    || { cat "$work/postinst.out" >&2; fail "the postinst exited non-zero"; }

link="$home/skill/$skill_name"
[ -L "$link" ] || fail "the postinst did not create the skill link [$link]"
pass "the postinst created the skill link [$link]"

# The link must point at the skill inside the package, not at a source tree.
target=$(readlink "$link")
expected="$work/root/TopsailAI/src/topsailai_data/skills/$skill_name"
[ "$target" = "$expected" ] || fail "the skill link points at [$target], expected [$expected]"
pass "the skill link points at the packaged skill"

# The binary directory must exist after configure, because the PATH entry and
# the service job both name it.
[ -d "$work/root/topsailai/bin" ] || fail "the postinst did not create the binary directory"
pass "the postinst created the binary directory"

# Only the package that owns the binary repoints the skill's bin link.
skill_bin="$work/root/TopsailAI/src/topsailai_data/skills/$skill_name/bin/topsailai-data"
if [ "$link_bin" = "yes" ]; then
    [ -L "$skill_bin" ] || fail "the client postinst did not repoint the skill bin link"
    bin_target=$(readlink "$skill_bin")
    [ "$bin_target" = "$work/root/topsailai/bin/topsailai-data" ] \
        || fail "the skill bin link points at [$bin_target], expected the installed binary"
    pass "the client postinst repointed the skill bin link at the installed binary"
else
    [ -e "$skill_bin" ] && fail "the server postinst touched the skill bin link, which the client package owns"
    pass "the server postinst left the skill bin link alone"
fi

# --- Run the postinst again, as an upgrade does ------------------------------
#
# An upgrade runs configure again on the new package. A postinst that fails when
# the link already exists would break every upgrade, so idempotence is checked
# rather than assumed.

TOPSAILAI_HOME="$home" HOME="$work/ignored-home" "$work/postinst" configure > "$work/postinst2.out" 2>&1 \
    || { cat "$work/postinst2.out" >&2; fail "the postinst failed on a second configure"; }
[ -L "$link" ] || fail "the skill link disappeared on a second configure"
pass "the postinst is idempotent across an upgrade"

# --- Run the prerm -----------------------------------------------------------

TOPSAILAI_HOME="$home" HOME="$work/ignored-home" "$work/prerm" remove > "$work/prerm.out" 2>&1 \
    || { cat "$work/prerm.out" >&2; fail "the prerm exited non-zero"; }

[ -L "$link" ] && fail "the prerm did not remove the skill link"
pass "the prerm removed the skill link"

# A real directory at that path belongs to the operator and must survive.
mkdir -p "$home/skill/$skill_name"
TOPSAILAI_HOME="$home" HOME="$work/ignored-home" "$work/prerm" remove > "$work/prerm2.out" 2>&1 \
    || { cat "$work/prerm2.out" >&2; fail "the prerm failed when the path was a real directory"; }
[ -d "$home/skill/$skill_name" ] || fail "the prerm deleted a real directory it did not create"
pass "the prerm kept a real directory it did not create"

echo
echo "all maintainer-script checks passed for $(basename "$deb_file")"
