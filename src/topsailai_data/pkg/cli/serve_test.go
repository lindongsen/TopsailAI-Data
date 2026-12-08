package cli

import (
	"testing"
)

// TestEnvOrDefault verifies the environment fallback helper.
func TestEnvOrDefault(t *testing.T) {
	t.Setenv("TSD_TEST_VAR", "custom")
	if got := envOrDefault("TSD_TEST_VAR", "fallback"); got != "custom" {
		t.Errorf("envOrDefault with set var = %q, want %q", got, "custom")
	}
	if got := envOrDefault("TSD_TEST_UNSET_VAR", "fallback"); got != "fallback" {
		t.Errorf("envOrDefault with unset var = %q, want %q", got, "fallback")
	}
	// An empty value is treated as unset.
	t.Setenv("TSD_TEST_EMPTY_VAR", "")
	if got := envOrDefault("TSD_TEST_EMPTY_VAR", "fallback"); got != "fallback" {
		t.Errorf("envOrDefault with empty var = %q, want %q", got, "fallback")
	}
}

// TestResolveServeDefaults verifies that serve configuration defaults come
// from the environment, which is how a container configures the server.
func TestResolveServeDefaults(t *testing.T) {
	// Clear all relevant variables for a clean baseline.
	t.Setenv("TOPSAILAI_DATA_SERVER_ADDR", "")
	t.Setenv("TOPSAILAI_DATA_SERVER_TOKEN", "")
	t.Setenv("TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES", "")

	// With nothing set, the documented defaults apply.
	addr, token, maxBodyMB := resolveServeDefaults()
	if addr != "127.0.0.1:8080" {
		t.Errorf("default addr = %q, want %q", addr, "127.0.0.1:8080")
	}
	if token != "" {
		t.Errorf("default token = %q, want empty", token)
	}
	if maxBodyMB != 32 {
		t.Errorf("default maxBodyMB = %d, want 32", maxBodyMB)
	}

	// Environment overrides the defaults.
	t.Setenv("TOPSAILAI_DATA_SERVER_ADDR", "0.0.0.0:9000")
	t.Setenv("TOPSAILAI_DATA_SERVER_TOKEN", "secret")
	t.Setenv("TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES", "67108864") // 64 MiB
	addr, token, maxBodyMB = resolveServeDefaults()
	if addr != "0.0.0.0:9000" {
		t.Errorf("addr = %q, want %q", addr, "0.0.0.0:9000")
	}
	if token != "secret" {
		t.Errorf("token = %q, want %q", token, "secret")
	}
	if maxBodyMB != 64 {
		t.Errorf("maxBodyMB = %d, want 64", maxBodyMB)
	}

	// An invalid or non-positive byte value falls back to the 32 MB default.
	t.Setenv("TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES", "not-a-number")
	if _, _, maxBodyMB = resolveServeDefaults(); maxBodyMB != 32 {
		t.Errorf("maxBodyMB with invalid value = %d, want 32", maxBodyMB)
	}
	t.Setenv("TOPSAILAI_DATA_SERVER_MAX_BODY_BYTES", "-5")
	if _, _, maxBodyMB = resolveServeDefaults(); maxBodyMB != 32 {
		t.Errorf("maxBodyMB with negative value = %d, want 32", maxBodyMB)
	}
}