// Version reporting for the topsailai-data CLI.
//
// The version query is answered before configuration loading and adapter
// initialization, so it works even when the store configuration is broken or
// the data root is unavailable.
package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/pflag"
	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/version"
	"gopkg.in/yaml.v3"
)

// versionFlagNames lists the top-level flag spellings that request the version.
// The GNU convention accepts both -v and --version; -version is kept because a
// single-dash long option is common in this CLI's own history.
var versionFlagNames = map[string]bool{
	"-v":        true,
	"--version": true,
	"-version":  true,
}

// valueTakingOptions lists every option that consumes the following argument as
// its value. The version scan needs it because `--tag -v` names a tag whose
// value happens to be "-v", which is not a version request. The list is checked
// against the actual flag declarations by TestValueTakingOptionsCoversEveryFlag,
// so a newly declared option cannot silently fall out of it.
var valueTakingOptions = map[string]bool{
	"addr":        true,
	"by":          true,
	"classify":    true,
	"content":     true,
	"context":     true,
	"description": true,
	"end":         true,
	"format":      true,
	"from":        true,
	"limit":       true,
	"max-body":    true,
	"object":      true,
	"offset":      true,
	"order":       true,
	"sort":        true,
	"start":       true,
	"status":      true,
	"tag":         true,
	"target":      true,
	"token":       true,
}

// booleanOptions lists every option that takes no value. It exists so the
// completeness test can prove that every option declared in a usage line is
// classified as either value-taking or boolean, which is what keeps the version
// scan correct when an option is added.
var booleanOptions = map[string]bool{
	"before":          true,
	"case-sensitive":  true,
	"dry-run":         true,
	"force":           true,
	"include-deleted": true,
	"insert":          true,
	"json":            true,
	"with-stat":       true,
}

// VersionRequest reports whether args ask for the CLI version instead of a data
// command. It accepts the "version" command and the top-level flag spellings,
// and it scans the raw arguments rather than only the first one, because a
// positional argument such as `list -v` would otherwise never reach the flag
// set.
func VersionRequest(args []string) bool {
	if len(args) == 0 {
		return false
	}
	if args[0] == "version" {
		return true
	}
	return versionFlagIndex(args) >= 0
}

// versionFlagIndex returns the index of the argument that requests the version,
// or -1 when no argument does. An option value is skipped, so `--tag -v` is not
// a version request, and everything after a `--` terminator is positional.
func versionFlagIndex(args []string) int {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return -1
		}
		if versionFlagNames[arg] {
			return i
		}
		if optionTakesValue(arg) {
			// Skip the value this option consumes, whatever it looks like.
			i++
		}
	}
	return -1
}

// optionTakesValue reports whether arg is an option that consumes the next
// argument. Both the "--name value" and "--name=value" spellings are handled;
// the latter consumes nothing extra.
func optionTakesValue(arg string) bool {
	if !strings.HasPrefix(arg, "-") || arg == "-" {
		return false
	}
	name := strings.TrimLeft(arg, "-")
	if strings.Contains(name, "=") {
		return false
	}
	return valueTakingOptions[name]
}

// versionArgs returns the arguments that follow the version request, with the
// request itself removed. The "version" command is dropped from the front; a
// version flag is dropped wherever it appears, so `list -v` and `-v` both leave
// the same remaining arguments.
func versionArgs(args []string) []string {
	if len(args) > 0 && args[0] == "version" {
		return args[1:]
	}
	index := versionFlagIndex(args)
	if index < 0 {
		return args
	}
	rest := make([]string, 0, len(args)-1)
	rest = append(rest, args[:index]...)
	rest = append(rest, args[index+1:]...)
	return rest
}

// jsonRequested reports whether the raw arguments ask for JSON output. It is
// parsed from the raw arguments for the same reason the version flag is: a
// positional argument stops the flag parser. An explicit --json=false is
// honoured, and everything after a `--` terminator is positional.
func jsonRequested(args []string) bool {
	requested := false
	for _, arg := range args {
		if arg == "--" {
			return requested
		}
		switch {
		case arg == "--json":
			requested = true
		case strings.HasPrefix(arg, "--json="):
			requested = strings.TrimPrefix(arg, "--json=") != "false"
		}
	}
	return requested
}

// stripJSONFlags removes the --json spellings from args so the flag parser does
// not reject an option it does not declare.
func stripJSONFlags(args []string) []string {
	rest := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--json" || strings.HasPrefix(arg, "--json=") {
			continue
		}
		rest = append(rest, arg)
	}
	return rest
}

// PrintVersion writes the build metadata report for a version request. args is
// the complete argument list, so the leading command or the version flag is
// removed before the remaining flags are parsed.
//
// A request that came from the "version" command rejects an unexpected
// positional argument, because the caller addressed the version command
// directly. A request that came from a version flag inside another command line,
// such as `list -v`, ignores the positional arguments: they belong to that other
// command, and the version flag is the whole request.
func PrintVersion(w io.Writer, args []string) error {
	fromCommand := len(args) > 0 && args[0] == "version"
	asJSON := jsonRequested(args)
	rest := stripJSONFlags(versionArgs(args))

	fs := pflag.NewFlagSet("version", pflag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	format := fs.String("format", "text", "output format: text, yaml, or json")
	if err := fs.Parse(rest); err != nil {
		return err
	}
	if fromCommand {
		if err := requireArgs(fs.Args(), 0, 0); err != nil {
			return fmt.Errorf("version: %w", err)
		}
	}

	// --json is the structured switch and wins over --format when both appear,
	// because it is the more specific request.
	if asJSON {
		*format = "json"
	}

	info := version.Get()
	switch *format {
	case "text":
		fmt.Fprintln(w, info.Text())
	case "json":
		// One line, so grep, cut, and jq all work on it.
		data, err := json.Marshal(info)
		if err != nil {
			return fmt.Errorf("version: encode json: %w", err)
		}
		fmt.Fprintln(w, string(data))
	case "yaml":
		data, err := yaml.Marshal(info)
		if err != nil {
			return fmt.Errorf("version: encode yaml: %w", err)
		}
		fmt.Fprint(w, string(data))
	default:
		return fmt.Errorf("version: invalid --format %q: must be text, yaml, or json", *format)
	}
	return nil
}

// runVersion implements the "version" command. The backend is unused because a
// version query must not depend on the store configuration.
func runVersion(_ context.Context, _ backend.Backend, args []string) error {
	return PrintVersion(os.Stdout, append([]string{"version"}, args...))
}
