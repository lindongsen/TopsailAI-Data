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

	// DefaultFileMaxBytes is the default message size limit for file reads.
	DefaultFileMaxBytes = 30000
)

// Config holds the runtime configuration for topsailai_data.
type Config struct {
	// Root is the root directory for local storage adapters.
	Root string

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

	// FileMaxBytes is the message size limit applied when reading a file whose
	// extension is not whitelisted.
	FileMaxBytes int

	// FileNoTruncateExtensions overrides the built-in no-truncate extension
	// whitelist. "*" disables truncation and "!*" forces it.
	FileNoTruncateExtensions []string

	// AdapterConfig holds adapter-specific key-value settings.
	AdapterConfig map[string]string
}

// Load reads configuration from environment variables and optional .env files.
func Load() (*Config, error) {
	_ = loadDotEnv()

	cfg := &Config{
		Root:                os.Getenv(EnvPrefix + "ROOT"),
		MetadataAdapter:     os.Getenv(EnvPrefix + "METADATA_ADAPTER"),
		ActualDataAdapter:   os.Getenv(EnvPrefix + "ACTUAL_DATA_ADAPTER"),
		CeasedRetentionDays: DefaultCeasedRetentionDays,
		LogLevel:            DefaultLogLevel,
		TrackStat:           true,
		StatFlush:           DefaultStatFlush,
		FileMaxBytes:        DefaultFileMaxBytes,
		AdapterConfig:       make(map[string]string),
	}

	if cfg.Root == "" {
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
	if v := os.Getenv(EnvPrefix + "FILE_MAX_BYTES"); v != "" {
		limit, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || limit <= 0 {
			return nil, fmt.Errorf("invalid %sFILE_MAX_BYTES: must be a positive integer", EnvPrefix)
		}
		cfg.FileMaxBytes = limit
	}
	if v := os.Getenv(EnvPrefix + "FILE_WHITE_LIST_NO_TRUNCATE_EXT"); v != "" {
		cfg.FileNoTruncateExtensions = splitExtensions(v)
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

// Validate checks that the configuration is usable.
func (c *Config) Validate() error {
	if c.Root == "" {
		return fmt.Errorf("%sROOT is required", EnvPrefix)
	}
	absRoot, err := filepath.Abs(c.Root)
	if err != nil {
		return fmt.Errorf("invalid %sROOT: %w", EnvPrefix, err)
	}
	c.Root = absRoot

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
	if c.FileMaxBytes == 0 {
		c.FileMaxBytes = DefaultFileMaxBytes
	}
	if c.FileMaxBytes < 0 {
		return fmt.Errorf("%sFILE_MAX_BYTES must be positive", EnvPrefix)
	}
	return nil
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

// loadDotEnv attempts to load .env.local and .env files from the working
// directory. Files are applied in dotEnvFiles order and a key is only set when
// it is still empty, so .env.local takes precedence over .env.
func loadDotEnv() error {
	for _, name := range dotEnvFiles {
		if _, err := os.Stat(name); err == nil {
			data, err := os.ReadFile(name)
			if err != nil {
				return err
			}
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
					os.Setenv(key, strings.Trim(value, `"'`))
				}
			}
		}
	}
	return nil
}

func parseBool(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return v == "1" || v == "true" || v == "yes" || v == "on"
}
