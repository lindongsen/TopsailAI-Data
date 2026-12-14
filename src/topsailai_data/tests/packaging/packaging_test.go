// Package packaging_test verifies the Debian packaging contract without
// building a package.
//
// The defects this file exists to catch are all silent: dpkg reports success,
// the service reports running, and the wrong thing is installed. A path that
// disagrees between the package, the PATH entry and the service job keeps the
// previous binary running after an upgrade. A skill that ships in the wrong
// package is dead weight on every host that installs the other one. Neither
// shows up in an install log, so each is asserted here instead.
package packaging_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// projectRoot is the topsailai_data project folder, two levels above this file.
func projectRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatalf("cannot resolve the project root: %v", err)
	}
	return root
}

// readFile reads one project file and fails the test when it is missing.
func readFile(t *testing.T, relPath string) string {
	t.Helper()
	path := filepath.Join(projectRoot(t), relPath)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("cannot read %s: %v", relPath, err)
	}
	return string(data)
}

// installPrefixes returns every absolute install prefix declared in
// build/build.yaml, keyed by the package stanza that declares it.
//
// The file is parsed with a line scan rather than a YAML library because the
// project has no YAML dependency and adding one to assert three strings would
// be a larger change than the assertion. The scan is exact: it reads the
// `'<source>': '<destination>'` pairs under `non-src`, which is the only place
// an install path is declared.
func installPrefixes(t *testing.T) map[string][]string {
	t.Helper()
	content := readFile(t, "build/build.yaml")

	// A destination is the quoted absolute path on the right of a non-src pair.
	pairPattern := regexp.MustCompile(`^\s*'[^']+':\s*'([^']+)'\s*$`)
	stanzaPattern := regexp.MustCompile(`^([A-Za-z0-9][A-Za-z0-9-]*):\s*$`)

	result := make(map[string][]string)
	stanza := ""
	for _, line := range strings.Split(content, "\n") {
		if match := stanzaPattern.FindStringSubmatch(line); match != nil {
			stanza = match[1]
			continue
		}
		if match := pairPattern.FindStringSubmatch(line); match != nil {
			result[stanza] = append(result[stanza], match[1])
		}
	}
	return result
}

// TestBinaryInstallsIntoTheProductExecutableDirectory asserts that the client
// package installs the binary into /topsailai/bin.
//
// The value is asserted literally rather than read from a variable, because the
// point of the test is that the three files agree on one literal. A test that
// derived the expected value from one of the files would pass while all three
// were wrong together.
func TestBinaryInstallsIntoTheProductExecutableDirectory(t *testing.T) {
	const wantBinary = "/topsailai/bin/topsailai-data"

	prefixes := installPrefixes(t)
	destinations, ok := prefixes["topsailai-data"]
	if !ok {
		t.Fatalf("build/build.yaml declares no topsailai-data stanza")
	}

	found := false
	for _, destination := range destinations {
		if destination == wantBinary {
			found = true
		}
	}
	if !found {
		t.Fatalf("the topsailai-data package does not install %s; it installs %v",
			wantBinary, destinations)
	}
}

// TestPathEntryNamesTheInstallDirectory asserts that the PATH entry added by the
// package names the directory the binary is installed into.
//
// A PATH entry for a different directory is the failure this catches: the
// command is installed and still not found, and the package reports success.
func TestPathEntryNamesTheInstallDirectory(t *testing.T) {
	const wantDir = "/topsailai/bin"

	profile := readFile(t, "build/topsailai-data.sh")
	if !strings.Contains(profile, wantDir) {
		t.Fatalf("build/topsailai-data.sh does not add %s to PATH:\n%s", wantDir, profile)
	}

	// The entry must be the install directory and not a source tree, so a
	// leftover source path is refused explicitly rather than by omission.
	if strings.Contains(profile, "/TopsailAI/src/topsailai_data/bin") {
		t.Fatalf("build/topsailai-data.sh still adds the source tree to PATH:\n%s", profile)
	}
}

// TestServiceJobExecutesTheInstalledBinary asserts that the shipped upstart job
// executes the same path the package installs.
//
// This is the drift that produced a running service on the previous binary: the
// job named /usr/local/bin/topsailai-data while the package installed elsewhere,
// so `dpkg -i` replaced a file nothing executed.
func TestServiceJobExecutesTheInstalledBinary(t *testing.T) {
	const wantBinary = "/topsailai/bin/topsailai-data"

	job := readFile(t, "deploy/upstart/topsailai-data.conf")

	execPattern := regexp.MustCompile(`(?m)^exec\s+.*$`)
	execLine := execPattern.FindString(job)
	if execLine == "" {
		t.Fatalf("deploy/upstart/topsailai-data.conf has no exec line:\n%s", job)
	}
	if !strings.Contains(execLine, wantBinary) {
		t.Fatalf("the service job executes a different path than the package installs\n  exec: %s\n  want: %s",
			strings.TrimSpace(execLine), wantBinary)
	}

	// The job must run the server role, because the binary is also a client and
	// a job without a subcommand would print help and exit.
	if !strings.Contains(execLine, " serve") {
		t.Fatalf("the service job does not run the serve subcommand: %s", strings.TrimSpace(execLine))
	}
}

// TestClientPackageShipsOnlyTheClientSkill asserts that the client package does
// not carry the server skill.
//
// The binary serves both roles, but the documentation does not: a client-only
// host never runs `serve`, so the server skill there is a document that can only
// mislead. The split is by skill, not by binary, so one binary and one version
// remain.
func TestClientPackageShipsOnlyTheClientSkill(t *testing.T) {
	prefixes := installPrefixes(t)

	clientDestinations, ok := prefixes["topsailai-data"]
	if !ok {
		t.Fatalf("build/build.yaml declares no topsailai-data stanza")
	}
	for _, destination := range clientDestinations {
		if strings.Contains(destination, "topsailai-data-server") {
			t.Fatalf("the client package ships the server skill at %s", destination)
		}
	}

	// The client skill must still be present, or the split would have removed
	// both skills instead of moving one.
	clientSkill := false
	for _, destination := range clientDestinations {
		if strings.HasSuffix(destination, "/skills/topsailai-data") {
			clientSkill = true
		}
	}
	if !clientSkill {
		t.Fatalf("the client package does not ship the client skill; it ships %v", clientDestinations)
	}
}

// TestServerPackageShipsOnlyTheServerSkill asserts that the server skill has a
// package of its own and that the package installs no executable.
//
// A server package that also installed the binary would conflict with the client
// package over one file, and dpkg would refuse the second install or silently
// overwrite the first. The dependency on the client package is asserted too,
// because the server skill documents a subcommand only that binary provides.
func TestServerPackageShipsOnlyTheServerSkill(t *testing.T) {
	prefixes := installPrefixes(t)

	serverDestinations, ok := prefixes["topsailai-data-server"]
	if !ok {
		t.Fatalf("build/build.yaml declares no topsailai-data-server stanza")
	}

	serverSkill := false
	for _, destination := range serverDestinations {
		if strings.Contains(destination, "/bin/") {
			t.Fatalf("the server package installs an executable at %s, which conflicts with the client package",
				destination)
		}
		if strings.HasSuffix(destination, "/skills/topsailai-data-server") {
			serverSkill = true
		}
	}
	if !serverSkill {
		t.Fatalf("the server package does not ship the server skill; it ships %v", serverDestinations)
	}

	// The dependency is what makes the server skill usable: without the client
	// package there is no binary to run `serve` with.
	content := readFile(t, "build/build.yaml")
	dependsPattern := regexp.MustCompile(`depends:\s*'topsailai-data'`)
	if !dependsPattern.MatchString(content) {
		t.Fatalf("the server package does not depend on topsailai-data:\n%s", content)
	}
}

// stripShellComments removes whole-line shell comments, so an assertion reads
// executed code rather than prose.
//
// This matters because a comment that mentions a path or a variable is not a
// behaviour: asserting on the raw file makes a correct template fail because its
// explanation names the same string, and the natural repair is to delete the
// explanation instead of fixing the code.
func stripShellComments(content string) string {
	var kept []string
	for _, line := range strings.Split(content, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.Join(kept, "\n")
}

// TestPostinstResolvesTheProductHomeOrder asserts that the skill link is created
// under the same home the product resolves.
//
// The product resolves an explicit TOPSAILAI_HOME first, then the user's home,
// then /topsailai. A postinst with a different order creates a link the loader
// never reads, and the skill is installed yet undiscoverable.
func TestPostinstResolvesTheProductHomeOrder(t *testing.T) {
	postinst := stripShellComments(readFile(t, "build/template/postinst"))

	// The three branches must appear in the product's order. Comparing offsets
	// rather than presence is what makes this an order check. The shell
	// variables are written escaped, so the searched text carries the escape.
	explicit := strings.Index(postinst, "$${TOPSAILAI_HOME}")
	userHome := strings.Index(postinst, "$${HOME}")
	fallback := strings.Index(postinst, "'/topsailai'")

	if explicit < 0 || userHome < 0 || fallback < 0 {
		t.Fatalf("the postinst does not resolve all three home sources:\n%s", postinst)
	}
	if !(explicit < userHome && userHome < fallback) {
		t.Fatalf("the postinst resolves the home in the wrong order: TOPSAILAI_HOME=%d HOME=%d fallback=%d",
			explicit, userHome, fallback)
	}

	// The link must land in the plural skill directory of that home. The
	// singular `skill` is only a legacy fallback root, so a postinst that links
	// there installs a skill the loader's primary root never sees. The exact
	// expression is asserted rather than a bare "/skills", because the source
	// path $${LIB_HOME}/skills/$${SKILL_NAME} contains that substring too and
	// would satisfy a looser check while the link still landed in the wrong
	// directory.
	if !strings.Contains(postinst, `SKILL_HOME="$(resolve_home)/skills"`) {
		t.Fatalf("the postinst does not link into the plural skills directory:\n%s", postinst)
	}
}

// TestTemplatesEscapeShellVariables asserts that every shell variable in a
// rendered template is escaped as $${name}, and that every bare ${name} is a
// packager parameter.
//
// The templates are rendered by Python's string.Template, so a bare ${name} is
// substituted by the packager when the name matches a parameter and left as a
// literal otherwise. Both outcomes are wrong for a shell variable: one silently
// replaces a shell expansion with a value, the other leaves a variable that
// never expands. A bare ${name} is therefore only correct when it names a
// parameter this file is rendered with, which is what the allowlist asserts.
func TestTemplatesEscapeShellVariables(t *testing.T) {
	// The parameters build/build.yaml passes to these two templates. A bare
	// occurrence outside this set is a shell variable that lost its escape.
	params := map[string]bool{
		"skill_name": true,
		"lib_home":   true,
		"bin_dir":    true,
		"link_bin":   true,
	}

	bare := regexp.MustCompile(`(^|[^$])\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)

	for _, name := range []string{"build/template/postinst", "build/template/prerm"} {
		content := stripShellComments(readFile(t, name))

		for _, match := range bare.FindAllStringSubmatch(content, -1) {
			if !params[match[2]] {
				t.Fatalf("%s contains an unescaped shell variable ${%s}; write $${%s} so the packager leaves it alone",
					name, match[2], match[2])
			}
		}
	}
}
