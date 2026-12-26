package config

import (
	"os"
	"path/filepath"
	"testing"
)

// clearCloudOnlyEnv removes every environment key that could select cloud-only
// mode or supply a root, so each case starts from the documented defaults.
func clearCloudOnlyEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		EnvPrefix + "CLOUD_ONLY",
		EnvPrefix + "ROOT",
		EnvPrefix + "METADATA_ADAPTER",
		EnvPrefix + "ACTUAL_DATA_ADAPTER",
	} {
		t.Setenv(key, "")
	}
}

// TestCloudOnlyDefaultsOff verifies that cloud-only mode is off unless it is
// explicitly enabled, so an ordinary installation keeps its local store.
func TestCloudOnlyDefaultsOff(t *testing.T) {
	clearCloudOnlyEnv(t)
	t.Setenv("HOME", t.TempDir())

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.CloudOnly {
		t.Fatal("expected CloudOnly to be false by default")
	}
	if cfg.Root == "" {
		t.Fatal("expected a default local root when cloud-only mode is off")
	}
}

// TestCloudOnlyFromEnv verifies that TOPSAILAI_DATA_CLOUD_ONLY enables the mode
// and that the local root is no longer required.
func TestCloudOnlyFromEnv(t *testing.T) {
	clearCloudOnlyEnv(t)
	t.Setenv("HOME", "")
	t.Setenv(EnvPrefix+"CLOUD_ONLY", "1")

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !cfg.CloudOnly {
		t.Fatal("expected CloudOnly to be true")
	}
	if cfg.Root != "" {
		t.Fatalf("expected no root to be derived in cloud-only mode, got %q", cfg.Root)
	}
}

// TestCloudOnlyFromDotEnv verifies that a dotenv file can enable the mode, so a
// project directory can pin its commands to the server.
func TestCloudOnlyFromDotEnv(t *testing.T) {
	clearCloudOnlyEnv(t)
	t.Setenv("HOME", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(EnvPrefix+"CLOUD_ONLY=true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	restore := chdir(t, dir)
	defer restore()

	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if !cfg.CloudOnly {
		t.Fatal("expected CloudOnly to be true from .env")
	}
}

// TestCloudOnlyOverrideWins verifies that the command-line selection wins over
// the environment in both directions.
func TestCloudOnlyOverrideWins(t *testing.T) {
	clearCloudOnlyEnv(t)
	t.Setenv("HOME", t.TempDir())
	t.Setenv(EnvPrefix+"CLOUD_ONLY", "1")

	off := false
	cfg, err := LoadWithOverrides(Overrides{CloudOnly: &off})
	if err != nil {
		t.Fatalf("LoadWithOverrides failed: %v", err)
	}
	if cfg.CloudOnly {
		t.Fatal("expected the override to disable cloud-only mode")
	}
	if cfg.Root == "" {
		t.Fatal("expected a local root once cloud-only mode is disabled")
	}

	clearCloudOnlyEnv(t)
	t.Setenv("HOME", "")
	on := true
	cfg, err = LoadWithOverrides(Overrides{CloudOnly: &on})
	if err != nil {
		t.Fatalf("LoadWithOverrides failed: %v", err)
	}
	if !cfg.CloudOnly {
		t.Fatal("expected the override to enable cloud-only mode")
	}
}

// TestCloudOnlyValidateAcceptsEmptyRoot verifies that validation accepts an
// empty root in cloud-only mode while still rejecting it otherwise.
func TestCloudOnlyValidateAcceptsEmptyRoot(t *testing.T) {
	base := Config{
		MetadataAdapter:     "local",
		ActualDataAdapter:   "local",
		CeasedRetentionDays: DefaultCeasedRetentionDays,
		StatFlush:           DefaultStatFlush,
	}

	cloudOnly := base
	cloudOnly.CloudOnly = true
	if err := cloudOnly.Validate(); err != nil {
		t.Fatalf("cloud-only Validate() error = %v", err)
	}

	local := base
	if err := local.Validate(); err == nil {
		t.Fatal("expected Validate() to reject an empty root when cloud-only mode is off")
	}
}

// TestCloudOnlyValidateKeepsConfiguredRoot verifies that a configured root is
// left untouched in cloud-only mode, because no local store is opened.
func TestCloudOnlyValidateKeepsConfiguredRoot(t *testing.T) {
	cfg := Config{
		Root:                "relative/store",
		CloudOnly:           true,
		MetadataAdapter:     "local",
		ActualDataAdapter:   "local",
		CeasedRetentionDays: DefaultCeasedRetentionDays,
		StatFlush:           DefaultStatFlush,
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
	if cfg.Root != "relative/store" {
		t.Fatalf("expected the configured root to stay untouched, got %q", cfg.Root)
	}
}

// chdir changes the working directory for the duration of one test and returns
// a function that restores the previous directory.
func chdir(t *testing.T, dir string) func() {
	t.Helper()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	return func() {
		if err := os.Chdir(previous); err != nil {
			t.Fatalf("restore working directory: %v", err)
		}
	}
}
