// Package config loads and validates topsailai_data configuration.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// EnvPrefix is the prefix for all environment variables used by this project.
	EnvPrefix = "TOPSAILAI_DATA_"

	// DefaultCeasedRetentionDays is the default retention window for ceased metadata.
	DefaultCeasedRetentionDays = 30

	// DefaultLogLevel is the default log level.
	DefaultLogLevel = "INFO"

	// DefaultStatFlush is the default object-stat flush mode.
	DefaultStatFlush = "sync"

	// DefaultGitAuditAuthorName is the author name recorded by a store Git
	// audit commit when TOPSAILAI_DATA_GIT_AUDIT_AUTHOR_NAME is not set.
	DefaultGitAuditAuthorName = "topsailai-data"

	// DefaultFileMaxBytes is the default message size limit for file reads.
	DefaultFileMaxBytes = 30000

	// DefaultSearchContentMaxBytes is the default byte budget of the match
	// lines emitted by search-content. A broad single-word pattern over a large
	// object still exceeds it and is truncated with complete counts, so the
	// budget stays bounded while ordinary narrowed searches fit in full.
	DefaultSearchContentMaxBytes = 65536

	// DefaultHTTPTimeout bounds one client request, including whole-object transfers.
	DefaultHTTPTimeout = 5 * time.Minute
	// DefaultServerReadTimeout bounds reading one complete HTTP request.
	DefaultServerReadTimeout = 5 * time.Minute
	// DefaultServerWriteTimeout bounds writing one complete HTTP response.
	DefaultServerWriteTimeout = 5 * time.Minute
)

// Config holds the runtime configuration for topsailai_data.
type Config struct {
	// Root is the root directory for local storage adapters. It is ignored and
	// may stay empty when CloudOnly is true, because no local store is opened.
	Root string

	// CloudOnly disables the local store: every command operates on the server
	// named by TOPSAILAI_DATA_SERVER_URL and -t/--target needs no value.
	CloudOnly bool

	// MetadataAdapter is the name of the registered metadata adapter.
	MetadataAdapter string

	// ActualDataAdapter is the name of the registered actual-data adapter.
	ActualDataAdapter string

	// ReadLock indicates whether read operations should acquire advisory locks.
	ReadLock bool

	// IncludeDeleted indicates whether list/search operations include deleted/ceased objects.
	IncludeDeleted bool

	// CeasedRetentionDays is the number of days to retain ceased metadata before cleanup.
	CeasedRetentionDays int

	// LogLevel is the log level for the CLI.
	LogLevel string

	// TrackStat indicates whether successful object operations update usage stats.
	TrackStat bool

	// StatFlush controls object-stat persistence and accepts sync or async.
	StatFlush string

	// GitAuditAutoCommit enables automatic local Git audit commits after
	// successful mutations. It is off by default: an automatic commit is only
	// safe when the store can guarantee the snapshot contains no half-written
	// or foreign work, so operators opt in explicitly.
	GitAuditAutoCommit bool

	// GitAuditAuthorName is the author name recorded by a store Git audit
	// commit. It lets one host label its own audit history, for example with
	// the operator or machine name, without changing the audit rules.
	GitAuditAuthorName string

	// FileMaxBytes is the message size limit applied when reading a file whose
	// extension is not whitelisted.
	FileMaxBytes int

	// SearchContentMaxBytes is the maximum serialized output size for search-content.
	SearchContentMaxBytes int

	// FileNoTruncateExtensions overrides the built-in no-truncate extension
	// whitelist. "*" disables truncation and "!*" forces it.
	FileNoTruncateExtensions []string

	// HTTPTimeout bounds one client HTTP request.
	HTTPTimeout time.Duration

	// ServerReadTimeout and ServerWriteTimeout bound complete server requests.
	ServerReadTimeout  time.Duration
	ServerWriteTimeout time.Duration

	// AdapterConfig holds adapter-specific key-value settings.
	AdapterConfig map[string]string
}

// Overrides carries command-line selections that take precedence over the
// environment and dotenv files. A nil field means the flag was not given.
type Overrides struct {
	// CloudOnly forces cloud-only mode on or off when non-nil.
	CloudOnly *bool
}

// Load reads configuration from environment variables and optional .env files.
func Load() (*Config, error) {
	return LoadWithOverrides(Overrides{})
}

// LoadWithOverrides reads configuration like Load and then applies the
// command-line selections in o, which win over every environment source.
func LoadWithOverrides(o Overrides) (*Config, error) {
	_ = loadDotEnv()

	cfg := &Config{
		Root:                  os.Getenv(EnvPrefix + "ROOT"),
		CloudOnly:             parseBool(os.Getenv(EnvPrefix + "CLOUD_ONLY")),
		MetadataAdapter:       os.Getenv(EnvPrefix + "METADATA_ADAPTER"),
		ActualDataAdapter:     os.Getenv(EnvPrefix + "ACTUAL_DATA_ADAPTER"),
		CeasedRetentionDays:   DefaultCeasedRetentionDays,
		LogLevel:              DefaultLogLevel,
		TrackStat:             true,
		StatFlush:             DefaultStatFlush,
		GitAuditAuthorName:    DefaultGitAuditAuthorName,
		FileMaxBytes:          DefaultFileMaxBytes,
		SearchContentMaxBytes: DefaultSearchContentMaxBytes,
		HTTPTimeout:           DefaultHTTPTimeout,
		ServerReadTimeout:     DefaultServerReadTimeout,
		ServerWriteTimeout:    DefaultServerWriteTimeout,
		AdapterConfig:         make(map[string]string),
	}
	if o.CloudOnly != nil {
		cfg.CloudOnly = *o.CloudOnly
	}

	// Cloud-only mode opens no local store, so the default root is not needed
	// and an unset HOME must not stop the command.
	if cfg.Root == "" && !cfg.CloudOnly {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("cannot determine home directory for default %sROOT: %w", EnvPrefix, err)
		}
		cfg.Root = filepath.Join(home, ".topsailai", "data")
	}

	if cfg.MetadataAdapter == "" {
		cfg.MetadataAdapter = "local"
	}
	if cfg.ActualDataAdapter == "" {
		cfg.ActualDataAdapter = "local"
	}

	if v := os.Getenv(EnvPrefix + "READ_LOCK"); v != "" {
		cfg.ReadLock = parseBool(v)
	}
	if v := os.Getenv(EnvPrefix + "INCLUDE_DELETED"); v != "" {
		cfg.IncludeDeleted = parseBool(v)
	}
	if v := os.Getenv(EnvPrefix + "CEASED_RETENTION_DAYS"); v != "" {
		days, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("invalid %sCEASED_RETENTION_DAYS %q: %w", EnvPrefix, v, err)
		}
		if days < 0 {
			return nil, fmt.Errorf("invalid %sCEASED_RETENTION_DAYS %q: must be non-negative", EnvPrefix, v)
		}
		cfg.CeasedRetentionDays = days
	}
	if v := os.Getenv(EnvPrefix + "LOG_LEVEL"); v != "" {
		cfg.LogLevel = strings.ToUpper(v)
	}
	if v := os.Getenv(EnvPrefix + "TRACK_STAT"); v != "" {
		cfg.TrackStat = parseBool(v)
	}
	if v := os.Getenv(EnvPrefix + "STAT_FLUSH"); v != "" {
		cfg.StatFlush = strings.ToLower(strings.TrimSpace(v))
	}
	if v := os.Getenv(EnvPrefix + "GIT_AUDIT_AUTO_COMMIT"); v != "" {
		cfg.GitAuditAutoCommit = parseBool(v)
	}
	if v := os.Getenv(EnvPrefix + "GIT_AUDIT_AUTHOR_NAME"); v != "" {
		cfg.GitAuditAuthorName = strings.TrimSpace(v)
	}
	if v := os.Getenv(EnvPrefix + "FILE_MAX_BYTES"); v != "" {
		limit, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || limit <= 0 {
			return nil, fmt.Errorf("invalid %sFILE_MAX_BYTES: must be a positive integer", EnvPrefix)
		}
		cfg.FileMaxBytes = limit
	}
	if v := os.Getenv(EnvPrefix + "SEARCH_CONTENT_MAX_BYTES"); v != "" {
		limit, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || limit < 1024 {
			return nil, fmt.Errorf("invalid %sSEARCH_CONTENT_MAX_BYTES: must be an integer of at least 1024", EnvPrefix)
		}
		cfg.SearchContentMaxBytes = limit
	}
	if v := os.Getenv(EnvPrefix + "FILE_WHITE_LIST_NO_TRUNCATE_EXT"); v != "" {
		cfg.FileNoTruncateExtensions = splitExtensions(v)
	}
	var err error
	if cfg.HTTPTimeout, err = durationFromEnv(EnvPrefix+"HTTP_TIMEOUT", cfg.HTTPTimeout); err != nil {
		return nil, err
	}
	if cfg.ServerReadTimeout, err = durationFromEnv(EnvPrefix+"SERVER_READ_TIMEOUT", cfg.ServerReadTimeout); err != nil {
		return nil, err
	}
	if cfg.ServerWriteTimeout, err = durationFromEnv(EnvPrefix+"SERVER_WRITE_TIMEOUT", cfg.ServerWriteTimeout); err != nil {
		return nil, err
	}

	for _, e := range os.Environ() {
		key, value, ok := strings.Cut(e, "=")
		if !ok {
			continue
		}
		if strings.HasPrefix(key, EnvPrefix+"ADAPTER_") {
			adapterKey := strings.TrimPrefix(key, EnvPrefix+"ADAPTER_")
			cfg.AdapterConfig[strings.ToLower(adapterKey)] = value
		}
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// Validate checks that the configuration is usable. In cloud-only mode no
// local store is opened, so the root is neither required nor resolved.
func (c *Config) Validate() error {
	if c.CloudOnly {
		return c.validateAdapters()
	}
	if c.Root == "" {
		return fmt.Errorf("%sROOT is required", EnvPrefix)
	}
	absRoot, err := filepath.Abs(c.Root)
	if err != nil {
		return fmt.Errorf("invalid %sROOT: %w", EnvPrefix, err)
	}
	c.Root = absRoot
	return c.validateAdapters()
}

// validateAdapters checks the settings that apply to every mode.
func (c *Config) validateAdapters() error {
	if c.MetadataAdapter == "" {
		return fmt.Errorf("%sMETADATA_ADAPTER is required", EnvPrefix)
	}
	if c.ActualDataAdapter == "" {
		return fmt.Errorf("%sACTUAL_DATA_ADAPTER is required", EnvPrefix)
	}
	if c.CeasedRetentionDays < 0 {
		return fmt.Errorf("%sCEASED_RETENTION_DAYS must be non-negative", EnvPrefix)
	}
	if c.StatFlush == "" {
		c.StatFlush = DefaultStatFlush
	}
	if c.StatFlush != "sync" && c.StatFlush != "async" {
		return fmt.Errorf("%sSTAT_FLUSH must be sync or async", EnvPrefix)
	}
	if c.GitAuditAuthorName == "" {
		c.GitAuditAuthorName = DefaultGitAuditAuthorName
	}
	if c.FileMaxBytes == 0 {
		c.FileMaxBytes = DefaultFileMaxBytes
	}
	if c.FileMaxBytes < 0 {
		return fmt.Errorf("%sFILE_MAX_BYTES must be positive", EnvPrefix)
	}
	if c.SearchContentMaxBytes == 0 {
		c.SearchContentMaxBytes = DefaultSearchContentMaxBytes
	}
	if c.SearchContentMaxBytes < 1024 {
		return fmt.Errorf("%sSEARCH_CONTENT_MAX_BYTES must be at least 1024", EnvPrefix)
	}
	if c.HTTPTimeout == 0 {
		c.HTTPTimeout = DefaultHTTPTimeout
	}
	if c.HTTPTimeout < 0 {
		return fmt.Errorf("%sHTTP_TIMEOUT must be positive", EnvPrefix)
	}
	if c.ServerReadTimeout == 0 {
		c.ServerReadTimeout = DefaultServerReadTimeout
	}
	if c.ServerReadTimeout < 0 {
		return fmt.Errorf("%sSERVER_READ_TIMEOUT must be positive", EnvPrefix)
	}
	if c.ServerWriteTimeout == 0 {
		c.ServerWriteTimeout = DefaultServerWriteTimeout
	}
	if c.ServerWriteTimeout < 0 {
		return fmt.Errorf("%sSERVER_WRITE_TIMEOUT must be positive", EnvPrefix)
	}
	return nil
}

// durationFromEnv parses one positive Go duration while preserving its default.
func durationFromEnv(name string, defaultValue time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return defaultValue, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("invalid %s %q: must be a positive duration", name, raw)
	}
	return value, nil
}

// splitExtensions splits a comma-separated extension list, trimming whitespace
// and dropping empty entries.
func splitExtensions(value string) []string {
	parts := strings.Split(value, ",")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// CeasedRetentionDuration returns the retention window as a time.Duration.
func (c *Config) CeasedRetentionDuration() time.Duration {
	return time.Duration(c.CeasedRetentionDays) * 24 * time.Hour
}

// dotEnvFiles lists the dotenv files in precedence order. The first file that
// defines a key wins, so .env.local overrides .env. A non-empty process
// environment variable still wins over both.
var dotEnvFiles = []string{".env.local", ".env"}

// loadDotEnv applies dotenv files from three locations in order: the current
// working directory, the directory holding the running executable, and the
// configured store root. Each location is read in dotEnvFiles order, and a key
// is only set when it is still empty, so an earlier location wins over a later
// one and .env.local wins over .env inside one location.
//
// The store root is resolved only after the first two locations have been
// applied, because a dotenv file in either of them may declare
// TOPSAILAI_DATA_ROOT and thereby select the third location. When the root is
// not declared anywhere, the built-in default is used, so the third location is
// the default store root.
func loadDotEnv() error {
	exeDir, err := executableDir()
	if err != nil {
		exeDir = ""
	}
	return loadDotEnvFromLocations(".", exeDir)
}

// loadDotEnvFromLocations applies the dotenv files of the working directory,
// the executable directory, and the store root, in that order. The directories
// are parameters so a caller can supply them explicitly instead of relying on
// process-wide state.
func loadDotEnvFromLocations(workDir, exeDir string) error {
	seen := make(map[string]bool)

	if err := loadDotEnvFrom(workDir, seen); err != nil {
		return err
	}
	if exeDir != "" {
		if err := loadDotEnvFrom(exeDir, seen); err != nil {
			return err
		}
	}

	root := os.Getenv(EnvPrefix + "ROOT")
	if root == "" {
		if home, err := os.UserHomeDir(); err == nil {
			root = filepath.Join(home, ".topsailai", "data")
		}
	}
	if root == "" {
		return nil
	}
	return loadDotEnvFrom(root, seen)
}

// executableDir returns the directory holding the running executable. A
// symlinked executable is resolved so the real installation directory is used
// rather than the directory of the link.
func executableDir() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return filepath.Dir(exe), nil
}

// loadDotEnvFrom applies the dotenv files of one directory. A directory that
// was already applied is skipped, so overlapping locations are read once. A
// missing directory or file is not an error, because the fallback locations are
// optional.
func loadDotEnvFrom(dir string, seen map[string]bool) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	if seen[abs] {
		return nil
	}
	seen[abs] = true

	for _, name := range dotEnvFiles {
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		applyDotEnvData(data)
	}
	return nil
}

// applyDotEnvData sets every KEY=VALUE pair that is not already present in the
// process environment. Blank lines, comments, and lines without "=" are
// skipped, and surrounding quotes are stripped from the value.
func applyDotEnvData(data []byte) {
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		if os.Getenv(key) == "" {
			os.Setenv(key, strings.Trim(value, `"\'`))
		}
	}
}

func parseBool(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}
