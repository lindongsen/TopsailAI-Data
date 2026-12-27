// Flag declaration registry for the version scan.
//
// The version scan must know which options consume the following argument, so
// that `--tag -v` names a tag whose value happens to be "-v" instead of
// requesting the version. That knowledge is derived here from the same
// declare*Flags functions the commands themselves call, so a newly declared
// option is covered without editing a second list.
package cli

import (
	"github.com/spf13/pflag"
)

// flagDeclarer declares the flags of one command on a flag set. The
// declare*Flags functions return the pointers their command needs, so each
// registry entry wraps one in a closure that discards those returns; the
// declaration itself is the same call the command makes.
type flagDeclarer func(fs *pflag.FlagSet)

// commandFlagDeclarers maps a command name to the functions that declare its
// flags. A command with subcommands that declare different flags, such as
// "stat", lists every one of them.
var commandFlagDeclarers = map[string][]flagDeclarer{
	"create": {func(fs *pflag.FlagSet) { declareCreateFlags(fs) }},
	"stat": {
		func(fs *pflag.FlagSet) { declareStatOneFlags(fs) },
		func(fs *pflag.FlagSet) { declareStatTopFlags(fs) },
	},
	"list":           {func(fs *pflag.FlagSet) { declareListFlags(fs) }},
	"search":         {func(fs *pflag.FlagSet) { declareSearchFlags(fs) }},
	"search-content": {func(fs *pflag.FlagSet) { declareSearchContentFlags(fs) }},
	"cat-content":    {func(fs *pflag.FlagSet) { declareCatContentFlags(fs) }},
	"update":         {func(fs *pflag.FlagSet) { declareUpdateFlags(fs) }},
	"recover":        {func(fs *pflag.FlagSet) { declareRecoverFlags(fs) }},
	"gc":             {func(fs *pflag.FlagSet) { declareGCFlags(fs) }},
	"get":            {func(fs *pflag.FlagSet) { declareGetFlags(fs) }},
	"get-archive":    {func(fs *pflag.FlagSet) { declareGetArchiveFlags(fs) }},
	"put":            {func(fs *pflag.FlagSet) { declarePutFlags(fs) }},
	"serve":          {func(fs *pflag.FlagSet) { declareServeFlags(fs) }},
	"encrypt":        {func(fs *pflag.FlagSet) { declareEncryptFlags(fs) }},
	"decrypt":        {func(fs *pflag.FlagSet) { declareDecryptFlags(fs) }},
	"push":           {func(fs *pflag.FlagSet) { declarePushFlags(fs) }},
	"pull":           {func(fs *pflag.FlagSet) { declarePullFlags(fs) }},
	"sync":           {func(fs *pflag.FlagSet) { declareSyncFlags(fs) }},
	"version":        {func(fs *pflag.FlagSet) { declareVersionFlags(fs) }},

	"file read":            {func(fs *pflag.FlagSet) { declareFileReadFlags(fs) }},
	"file read-lines":      {func(fs *pflag.FlagSet) { declareFileReadLinesFlags(fs) }},
	"file read-around":     {func(fs *pflag.FlagSet) { declareFileReadAroundFlags(fs) }},
	"file read-context":    {func(fs *pflag.FlagSet) { declareFileReadContextFlags(fs) }},
	"file read-files":      {func(fs *pflag.FlagSet) { declareFileReadFilesFlags(fs) }},
	"file write":           {func(fs *pflag.FlagSet) { declareFileWriteFlags(fs) }},
	"file append":          {func(fs *pflag.FlagSet) { declareFileAppendFlags(fs) }},
	"file exists":          {func(fs *pflag.FlagSet) { declareFileExistsFlags(fs) }},
	"file mkdirs":          {func(fs *pflag.FlagSet) { declareFileMkdirsFlags(fs) }},
	"file list-dirs":       {func(fs *pflag.FlagSet) { declareFileListDirsFlags(fs) }},
	"file list":            {func(fs *pflag.FlagSet) { declareFileListFlags(fs) }},
	"file size":            {func(fs *pflag.FlagSet) { declareFileSizeFlags(fs) }},
	"file mv":              {func(fs *pflag.FlagSet) { declareFileMoveFlags(fs) }},
	"file overwrite-lines": {func(fs *pflag.FlagSet) { declareFileOverwriteLinesFlags(fs) }},
	"file insert":          {func(fs *pflag.FlagSet) { declareFileInsertFlags(fs) }},
	"file delete":          {func(fs *pflag.FlagSet) { declareFileDeleteFlags(fs) }},

	"git commit": {func(fs *pflag.FlagSet) { declareGitCommitFlags(fs) }},
	"git log":    {func(fs *pflag.FlagSet) { declareGitLogFlags(fs) }},
	"git status": {func(fs *pflag.FlagSet) { declareGitStatusFlags(fs) }},
	"git diff":   {func(fs *pflag.FlagSet) { declareGitDiffFlags(fs) }},
	"git show":   {func(fs *pflag.FlagSet) { declareGitShowFlags(fs) }},
	"git tree":   {func(fs *pflag.FlagSet) { declareGitTreeFlags(fs) }},
	"git cat":    {func(fs *pflag.FlagSet) { declareGitCatFlags(fs) }},
}

// globalFlagDeclarers declares the options accepted before or after the command
// name. They are not part of any single command's flag set, so they are
// declared separately.
var globalFlagDeclarers = []flagDeclarer{
	func(fs *pflag.FlagSet) { declareGlobalFlags(fs) },
}

// declareGlobalFlags declares the top-level options shared by every command.
// The dispatcher and the JSON scan handle these before a command's own flag set
// is built, so no command declares them; they are listed here because the
// version scan must still know that --target consumes a value.
func declareGlobalFlags(fs *pflag.FlagSet) {
	fs.String("target", "local", "which store to operate on: local or server")
	fs.Bool("cloud-only", false, "disable the local store and use only the server")
	fs.Bool("json", false, "print structured output")
}

// declaredOptions returns every option name the CLI declares, classified as
// value-taking or boolean. The classification comes from the flag's own value
// type, so it cannot disagree with the declaration.
func declaredOptions() (valueTaking, boolean map[string]bool) {
	valueTaking = map[string]bool{}
	boolean = map[string]bool{}

	record := func(fs *pflag.FlagSet) {
		fs.VisitAll(func(f *pflag.Flag) {
			if f.Value.Type() == "bool" {
				boolean[f.Name] = true
				return
			}
			valueTaking[f.Name] = true
		})
	}

	for _, declarers := range commandFlagDeclarers {
		for _, declare := range declarers {
			fs := pflag.NewFlagSet("declared", pflag.ContinueOnError)
			declare(fs)
			record(fs)
		}
	}
	for _, declare := range globalFlagDeclarers {
		fs := pflag.NewFlagSet("declared", pflag.ContinueOnError)
		declare(fs)
		record(fs)
	}
	return valueTaking, boolean
}
