package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoadDefaults(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, key := range []string{
		EnvPrefix + "ROOT",
		EnvPrefix + "METADATA_ADAPTER",
		EnvPrefix + "ACTUAL_DATA_ADAPTER",
		EnvPrefix + "READ_LOCK",
		EnvPrefix + "INCLUDE_DELETED",
		EnvPrefix + "CEASED_RETENTION_DAYS",
		EnvPrefix + "LOG_LEVEL",
		EnvPrefix + "TRACK_STAT",
		EnvPrefix + "STAT_FLUSH",
		EnvPrefix + "GIT_AUDIT_AUTO_COMMIT",
		EnvPrefix + "GIT_AUDIT_AUTHOR_NAME",
	} {
		t.Setenv(key, "")
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.MetadataAdapter != "local" {
		t.Fatalf("expected default metadata adapter local, got %q", cfg.MetadataAdapter)
	}
	if cfg.ActualDataAdapter != "local" {
		t.Fatalf("expected default actual-data adapter local, got %q", cfg.ActualDataAdapter)
	}
	if cfg.CeasedRetentionDays != DefaultCeasedRetentionDays {
		t.Fatalf("expected default retention %d, got %d", DefaultCeasedRetentionDays, cfg.CeasedRetentionDays)
	}
	if cfg.LogLevel != DefaultLogLevel {
		t.Fatalf("expected default log level %q, got %q", DefaultLogLevel, cfg.LogLevel)
	}
	if cfg.ReadLock {
		t.Fatal("expected ReadLock to be false by default")
	}
	if cfg.IncludeDeleted {
		t.Fatal("expected IncludeDeleted to be false by default")
	}
	if !cfg.TrackStat {
		t.Fatal("expected TrackStat to be true by default")
	}
	if cfg.StatFlush != DefaultStatFlush {
		t.Fatalf("expected default stat flush %q, got %q", DefaultStatFlush, cfg.StatFlush)
	}
	if cfg.GitAuditAutoCommit {
		t.Fatal("expected GitAuditAutoCommit to be false by default")
	}
	if cfg.GitAuditAuthorName != DefaultGitAuditAuthorName {
		t.Fatalf("expected default audit author %q, got %q", DefaultGitAuditAuthorName, cfg.GitAuditAuthorName)
	}

	home, _ := os.UserHomeDir()
	wantRoot := filepath.Join(home, ".topsailai", "data")
	if cfg.Root != wantRoot {
		t.Fatalf("expected default root %q, got %q", wantRoot, cfg.Root)
	}
}

func TestLoadFromEnv(t *testing.T) {
	root := t.TempDir()
	t.Setenv(EnvPrefix+"ROOT", root)
	t.Setenv(EnvPrefix+"METADATA_ADAPTER", "postgres")
	t.Setenv(EnvPrefix+"ACTUAL_DATA_ADAPTER", "s3")
	t.Setenv(EnvPrefix+"READ_LOCK", "1")
	t.Setenv(EnvPrefix+"INCLUDE_DELETED", "true")
	t.Setenv(EnvPrefix+"CEASED_RETENTION_DAYS", "7")
	t.Setenv(EnvPrefix+"LOG_LEVEL", "debug")
	t.Setenv(EnvPrefix+"TRACK_STAT", "0")
	t.Setenv(EnvPrefix+"STAT_FLUSH", "ASYNC")
	t.Setenv(EnvPrefix+"GIT_AUDIT_AUTO_COMMIT", "true")
	t.Setenv(EnvPrefix+"GIT_AUDIT_AUTHOR_NAME", " DawsonLin--topsailai-data ")
	t.Setenv(EnvPrefix+"ADAPTER_BUCKET", "my-bucket")
	t.Setenv(EnvPrefix+"ADAPTER_DSN", "postgres://localhost")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}

	if cfg.Root != root {
		t.Fatalf("expected root %q, got %q", root, cfg.Root)
	}
	if cfg.MetadataAdapter != "postgres" {
		t.Fatalf("expected metadata adapter postgres, got %q", cfg.MetadataAdapter)
	}
	if cfg.ActualDataAdapter != "s3" {
		t.Fatalf("expected actual-data adapter s3, got %q", cfg.ActualDataAdapter)
	}
	if !cfg.ReadLock {
		t.Fatal("expected ReadLock to be true")
	}
	if !cfg.IncludeDeleted {
		t.Fatal("expected IncludeDeleted to be true")
	}
	if cfg.CeasedRetentionDays != 7 {
		t.Fatalf("expected retention 7, got %d", cfg.CeasedRetentionDays)
	}
	if cfg.LogLevel != "DEBUG" {
		t.Fatalf("expected log level DEBUG, got %q", cfg.LogLevel)
	}
	if cfg.TrackStat {
		t.Fatal("expected TrackStat to be false")
	}
	if cfg.StatFlush != "async" {
		t.Fatalf("expected stat flush async, got %q", cfg.StatFlush)
	}
	if !cfg.GitAuditAutoCommit {
		t.Fatal("expected GitAuditAutoCommit to be true when set")
	}
	if cfg.GitAuditAuthorName != "DawsonLin--topsailai-data" {
		t.Fatalf("expected audit author DawsonLin--topsailai-data, got %q", cfg.GitAuditAuthorName)
	}
	if cfg.AdapterConfig["bucket"] != "my-bucket" {
		t.Fatalf("expected adapter bucket my-bucket, got %q", cfg.AdapterConfig["bucket"])
	}
	if cfg.AdapterConfig["dsn"] != "postgres://localhost" {
		t.Fatalf("expected adapter dsn postgres://localhost, got %q", cfg.AdapterConfig["dsn"])
	}
}

// TestLoadGitAuditAuthorNameBlankFallsBackToDefault keeps the audit author
// usable when the variable is set to nothing: Git rejects an empty author name,
// so a blank value must resolve to the default instead of breaking every commit.
func TestLoadGitAuditAuthorNameBlankFallsBackToDefault(t *testing.T) {
	t.Setenv(EnvPrefix+"GIT_AUDIT_AUTHOR_NAME", "   ")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.GitAuditAuthorName != DefaultGitAuditAuthorName {
		t.Fatalf("expected blank author to fall back to %q, got %q", DefaultGitAuditAuthorName, cfg.GitAuditAuthorName)
	}
}

func TestLoadInvalidCeasedRetentionDays(t *testing.T) {
	t.Setenv(EnvPrefix+"CEASED_RETENTION_DAYS", "not-a-number")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for invalid CEASED_RETENTION_DAYS")
	}
	// The message must name the variable and quote the offending value so an
	// operator can fix the configuration without re-running the CLI.
	if !strings.Contains(err.Error(), "CEASED_RETENTION_DAYS") {
		t.Fatalf("error should name the variable, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), `"not-a-number"`) {
		t.Fatalf("error should quote the offending value, got %q", err.Error())
	}
}

func TestLoadNegativeCeasedRetentionDays(t *testing.T) {
	t.Setenv(EnvPrefix+"CEASED_RETENTION_DAYS", "-1")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for negative CEASED_RETENTION_DAYS")
	}
	// A negative value has no wrapped cause, so the message must stand on its
	// own instead of rendering a nil wrap verb such as "%!w(<nil>)".
	if strings.Contains(err.Error(), "%!") {
		t.Fatalf("error must not render a nil wrap verb, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), "must be non-negative") {
		t.Fatalf("error should explain the constraint, got %q", err.Error())
	}
	if !strings.Contains(err.Error(), `"-1"`) {
		t.Fatalf("error should quote the offending value, got %q", err.Error())
	}
}

func TestLoadInvalidStatFlush(t *testing.T) {
	t.Setenv(EnvPrefix+"STAT_FLUSH", "later")

	_, err := Load()
	if err == nil {
		t.Fatal("expected error for invalid STAT_FLUSH")
	}
}

func TestLoadDotEnv(t *testing.T) {
	tmp := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() { _ = os.Chdir(wd) }()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	if err := os.WriteFile(filepath.Join(tmp, ".env"), []byte("TOPSAILAI_DATA_LOG_LEVEL=warn\nTOPSAILAI_DATA_READ_LOCK=1\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.LogLevel != "WARN" {
		t.Fatalf("expected log level WARN from .env, got %q", cfg.LogLevel)
	}
	if !cfg.ReadLock {
		t.Fatal("expected ReadLock true from .env")
	}
}

func TestLoadDotEnvDoesNotOverrideExistingEnv(t *testing.T) {
	tmp := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() { _ = os.Chdir(wd) }()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	t.Setenv(EnvPrefix+"LOG_LEVEL", "ERROR")
	if err := os.WriteFile(filepath.Join(tmp, ".env"), []byte("TOPSAILAI_DATA_LOG_LEVEL=warn\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.LogLevel != "ERROR" {
		t.Fatalf("expected existing env to take precedence, got %q", cfg.LogLevel)
	}
}

func TestLoadDotEnvLocalOverridesEnv(t *testing.T) {
	tmp := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() { _ = os.Chdir(wd) }()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	const key = "TOPSAILAI_DATA_TEST_DOTENV_PRECEDENCE"
	_ = os.Unsetenv(key)
	t.Cleanup(func() { _ = os.Unsetenv(key) })

	if err := os.WriteFile(filepath.Join(tmp, ".env"), []byte(key+"=from-env\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".env.local"), []byte(key+"=from-env-local\n"), 0o644); err != nil {
		t.Fatalf("write .env.local: %v", err)
	}

	if err := loadDotEnv(); err != nil {
		t.Fatalf("loadDotEnv failed: %v", err)
	}
	if got := os.Getenv(key); got != "from-env-local" {
		t.Fatalf("expected .env.local to override .env, got %q", got)
	}
}

func TestLoadDotEnvFillsKeysMissingFromLocal(t *testing.T) {
	tmp := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() { _ = os.Chdir(wd) }()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	const localKey = "TOPSAILAI_DATA_TEST_DOTENV_LOCAL_ONLY"
	const envKey = "TOPSAILAI_DATA_TEST_DOTENV_ENV_ONLY"
	_ = os.Unsetenv(localKey)
	_ = os.Unsetenv(envKey)
	t.Cleanup(func() {
		_ = os.Unsetenv(localKey)
		_ = os.Unsetenv(envKey)
	})

	if err := os.WriteFile(filepath.Join(tmp, ".env"), []byte(envKey+"=from-env\n"), 0o644); err != nil {
		t.Fatalf("write .env: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, ".env.local"), []byte(localKey+"=from-env-local\n"), 0o644); err != nil {
		t.Fatalf("write .env.local: %v", err)
	}

	if err := loadDotEnv(); err != nil {
		t.Fatalf("loadDotEnv failed: %v", err)
	}
	if got := os.Getenv(localKey); got != "from-env-local" {
		t.Fatalf("expected .env.local key to load, got %q", got)
	}
	if got := os.Getenv(envKey); got != "from-env" {
		t.Fatalf("expected .env to fill a key .env.local does not define, got %q", got)
	}
}

func TestLoadDotEnvLocalDoesNotOverrideExistingEnv(t *testing.T) {
	tmp := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	defer func() { _ = os.Chdir(wd) }()
	if err := os.Chdir(tmp); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	const key = "TOPSAILAI_DATA_TEST_DOTENV_PROCESS_WINS"
	t.Setenv(key, "from-process")

	if err := os.WriteFile(filepath.Join(tmp, ".env.local"), []byte(key+"=from-env-local\n"), 0o644); err != nil {
		t.Fatalf("write .env.local: %v", err)
	}

	if err := loadDotEnv(); err != nil {
		t.Fatalf("loadDotEnv failed: %v", err)
	}
	if got := os.Getenv(key); got != "from-process" {
		t.Fatalf("expected process environment to win over .env.local, got %q", got)
	}
}

func TestConfigValidate(t *testing.T) {
	cfg := &Config{
		Root:                t.TempDir(),
		MetadataAdapter:     "local",
		ActualDataAdapter:   "local",
		CeasedRetentionDays: 30,
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate failed: %v", err)
	}
	if !filepath.IsAbs(cfg.Root) {
		t.Fatalf("expected root to be absolute after validation, got %q", cfg.Root)
	}
}

func TestConfigValidateMissingRoot(t *testing.T) {
	cfg := &Config{
		Root:                "",
		MetadataAdapter:     "local",
		ActualDataAdapter:   "local",
		CeasedRetentionDays: 30,
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error for missing root")
	}
}

func TestConfigValidateMissingAdapters(t *testing.T) {
	cfg := &Config{
		Root:                t.TempDir(),
		MetadataAdapter:     "",
		ActualDataAdapter:   "local",
		CeasedRetentionDays: 30,
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error for missing metadata adapter")
	}

	cfg.MetadataAdapter = "local"
	cfg.ActualDataAdapter = ""
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error for missing actual-data adapter")
	}
}

func TestConfigValidateNegativeRetention(t *testing.T) {
	cfg := &Config{
		Root:                t.TempDir(),
		MetadataAdapter:     "local",
		ActualDataAdapter:   "local",
		CeasedRetentionDays: -1,
	}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected error for negative retention")
	}
}

func TestCeasedRetentionDuration(t *testing.T) {
	cfg := &Config{CeasedRetentionDays: 2}
	if got := cfg.CeasedRetentionDuration(); got != 48*time.Hour {
		t.Fatalf("expected 48h, got %v", got)
	}
}

func TestParseBool(t *testing.T) {
	cases := []struct {
		input string
		want  bool
	}{
		{"1", true},
		{"true", true},
		{"True", true},
		{"yes", true},
		{"on", true},
		{"0", false},
		{"false", false},
		{"no", false},
		{"off", false},
		{"", false},
		{"maybe", false},
	}

	for _, tc := range cases {
		t.Run(tc.input, func(t *testing.T) {
			if got := parseBool(tc.input); got != tc.want {
				t.Fatalf("parseBool(%q) = %v, want %v", tc.input, got, tc.want)
			}
		})
	}
}

// clearDotEnvKeys removes the given keys from the process environment for the
// duration of the test, so a dotenv lookup starts from an empty value.
func clearDotEnvKeys(t *testing.T, keys ...string) {
	t.Helper()
	for _, key := range keys {
		key := key
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
		t.Cleanup(func() { _ = os.Unsetenv(key) })
	}
}

// writeDotEnv writes one dotenv file into dir.
func writeDotEnv(t *testing.T, dir, name, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
}

func TestLoadDotEnvFromLocationsWorkingDirectoryWins(t *testing.T) {
	clearDotEnvKeys(t, EnvPrefix+"LOG_LEVEL", EnvPrefix+"ROOT")
	work := t.TempDir()
	exe := t.TempDir()
	root := t.TempDir()

	writeDotEnv(t, work, ".env", EnvPrefix+"LOG_LEVEL=warn\n")
	writeDotEnv(t, exe, ".env", EnvPrefix+"LOG_LEVEL=error\n")
	writeDotEnv(t, root, ".env", EnvPrefix+"LOG_LEVEL=debug\n")
	t.Setenv(EnvPrefix+"ROOT", root)

	if err := loadDotEnvFromLocations(work, exe); err != nil {
		t.Fatalf("loadDotEnvFromLocations: %v", err)
	}
	if got := os.Getenv(EnvPrefix + "LOG_LEVEL"); got != "warn" {
		t.Fatalf("expected working directory to win, got %q", got)
	}
}

func TestLoadDotEnvFromLocationsExecutableDirectoryFallback(t *testing.T) {
	clearDotEnvKeys(t, EnvPrefix+"LOG_LEVEL", EnvPrefix+"ROOT")
	work := t.TempDir()
	exe := t.TempDir()
	root := t.TempDir()

	writeDotEnv(t, exe, ".env", EnvPrefix+"LOG_LEVEL=error\n")
	writeDotEnv(t, root, ".env", EnvPrefix+"LOG_LEVEL=debug\n")
	t.Setenv(EnvPrefix+"ROOT", root)

	if err := loadDotEnvFromLocations(work, exe); err != nil {
		t.Fatalf("loadDotEnvFromLocations: %v", err)
	}
	if got := os.Getenv(EnvPrefix + "LOG_LEVEL"); got != "error" {
		t.Fatalf("expected executable directory to supply the value, got %q", got)
	}
}

func TestLoadDotEnvFromLocationsRootFallback(t *testing.T) {
	clearDotEnvKeys(t, EnvPrefix+"LOG_LEVEL", EnvPrefix+"ROOT")
	work := t.TempDir()
	exe := t.TempDir()
	root := t.TempDir()

	writeDotEnv(t, root, ".env", EnvPrefix+"LOG_LEVEL=debug\n")
	t.Setenv(EnvPrefix+"ROOT", root)

	if err := loadDotEnvFromLocations(work, exe); err != nil {
		t.Fatalf("loadDotEnvFromLocations: %v", err)
	}
	if got := os.Getenv(EnvPrefix + "LOG_LEVEL"); got != "debug" {
		t.Fatalf("expected store root to supply the value, got %q", got)
	}
}

func TestLoadDotEnvFromLocationsLocalOverridesEnvPerLocation(t *testing.T) {
	clearDotEnvKeys(t, EnvPrefix+"LOG_LEVEL", EnvPrefix+"ROOT")
	work := t.TempDir()
	exe := t.TempDir()
	root := t.TempDir()

	writeDotEnv(t, work, ".env", EnvPrefix+"LOG_LEVEL=warn\n")
	writeDotEnv(t, work, ".env.local", EnvPrefix+"LOG_LEVEL=info\n")
	t.Setenv(EnvPrefix+"ROOT", root)

	if err := loadDotEnvFromLocations(work, exe); err != nil {
		t.Fatalf("loadDotEnvFromLocations: %v", err)
	}
	if got := os.Getenv(EnvPrefix + "LOG_LEVEL"); got != "info" {
		t.Fatalf("expected .env.local to win inside one location, got %q", got)
	}
}

func TestLoadDotEnvFromLocationsRootDeclaredInWorkingDirectory(t *testing.T) {
	clearDotEnvKeys(t, EnvPrefix+"LOG_LEVEL", EnvPrefix+"ROOT")
	work := t.TempDir()
	exe := t.TempDir()
	root := t.TempDir()

	// The working directory declares the store root, and the store root holds
	// the value that must be picked up from the third location.
	writeDotEnv(t, work, ".env", EnvPrefix+"ROOT="+root+"\n")
	writeDotEnv(t, root, ".env", EnvPrefix+"LOG_LEVEL=debug\n")

	if err := loadDotEnvFromLocations(work, exe); err != nil {
		t.Fatalf("loadDotEnvFromLocations: %v", err)
	}
	if got := os.Getenv(EnvPrefix + "LOG_LEVEL"); got != "debug" {
		t.Fatalf("expected the root declared in the working directory to be used, got %q", got)
	}
}

func TestLoadDotEnvFromLocationsSkipsOverlappingDirectories(t *testing.T) {
	clearDotEnvKeys(t, EnvPrefix+"LOG_LEVEL", EnvPrefix+"ROOT")
	dir := t.TempDir()

	writeDotEnv(t, dir, ".env", EnvPrefix+"LOG_LEVEL=warn\n")
	t.Setenv(EnvPrefix+"ROOT", dir)

	// The same directory is supplied as working directory, executable
	// directory, and store root; it must be applied once without error.
	if err := loadDotEnvFromLocations(dir, dir); err != nil {
		t.Fatalf("loadDotEnvFromLocations: %v", err)
	}
	if got := os.Getenv(EnvPrefix + "LOG_LEVEL"); got != "warn" {
		t.Fatalf("expected the shared directory to supply the value, got %q", got)
	}
}

func TestLoadDotEnvFromLocationsMissingDirectoriesAreNotErrors(t *testing.T) {
	clearDotEnvKeys(t, EnvPrefix+"LOG_LEVEL", EnvPrefix+"ROOT")
	missing := filepath.Join(t.TempDir(), "does-not-exist")
	t.Setenv(EnvPrefix+"ROOT", missing)

	if err := loadDotEnvFromLocations(missing, missing); err != nil {
		t.Fatalf("expected missing directories to be tolerated, got %v", err)
	}
}

func TestLoadTransferTimeoutDefaults(t *testing.T) {
	t.Setenv(EnvPrefix+"ROOT", t.TempDir())
	t.Setenv(EnvPrefix+"HTTP_TIMEOUT", "")
	t.Setenv(EnvPrefix+"SERVER_READ_TIMEOUT", "")
	t.Setenv(EnvPrefix+"SERVER_WRITE_TIMEOUT", "")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPTimeout != 5*time.Minute || cfg.ServerReadTimeout != 5*time.Minute || cfg.ServerWriteTimeout != 5*time.Minute {
		t.Fatalf("timeouts = client %s read %s write %s", cfg.HTTPTimeout, cfg.ServerReadTimeout, cfg.ServerWriteTimeout)
	}
}

func TestLoadTransferTimeoutsFromEnvironment(t *testing.T) {
	t.Setenv(EnvPrefix+"ROOT", t.TempDir())
	t.Setenv(EnvPrefix+"HTTP_TIMEOUT", "7m")
	t.Setenv(EnvPrefix+"SERVER_READ_TIMEOUT", "8m")
	t.Setenv(EnvPrefix+"SERVER_WRITE_TIMEOUT", "9m")
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.HTTPTimeout != 7*time.Minute || cfg.ServerReadTimeout != 8*time.Minute || cfg.ServerWriteTimeout != 9*time.Minute {
		t.Fatalf("timeouts = client %s read %s write %s", cfg.HTTPTimeout, cfg.ServerReadTimeout, cfg.ServerWriteTimeout)
	}
}

func TestLoadRejectsInvalidTransferTimeout(t *testing.T) {
	t.Setenv(EnvPrefix+"ROOT", t.TempDir())
	t.Setenv(EnvPrefix+"HTTP_TIMEOUT", "0s")
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "HTTP_TIMEOUT") {
		t.Fatalf("Load error = %v, want HTTP_TIMEOUT validation", err)
	}
}
