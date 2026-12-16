package main

import (
	"reflect"
	"testing"

	"github.com/topsailai/topsailai_data/pkg/backend"
	"github.com/topsailai/topsailai_data/pkg/config"
)

// stubBackend identifies a backend instance. It embeds the interface so it
// satisfies backend.Backend without reimplementing every method; the tests only
// compare which instance was selected and never call a method on it.
type stubBackend struct {
	backend.Backend
	name string
}

// configBackend supplies only the configuration method used during selection.
type configBackend struct {
	backend.Backend
	config *config.Config
}

func (b configBackend) Config() *config.Config { return b.config }

// TestParseTarget verifies that -t/--target selects the target, is removed from
// the remaining arguments, and defaults to local.
func TestParseTarget(t *testing.T) {
	cases := []struct {
		name     string
		args     []string
		want     string
		wantRest []string
	}{
		{name: "no arguments defaults to local", args: nil, want: "local", wantRest: []string{}},
		{name: "plain command defaults to local", args: []string{"list"}, want: "local", wantRest: []string{"list"}},
		{name: "short flag with separate value", args: []string{"-t", "server", "list"}, want: "server", wantRest: []string{"list"}},
		{name: "long flag with separate value", args: []string{"--target", "server", "list"}, want: "server", wantRest: []string{"list"}},
		{name: "short flag with equals", args: []string{"-t=server", "list"}, want: "server", wantRest: []string{"list"}},
		{name: "long flag with equals", args: []string{"--target=server", "list"}, want: "server", wantRest: []string{"list"}},
		{name: "explicit local", args: []string{"-t", "local", "list"}, want: "local", wantRest: []string{"list"}},
		{name: "flag after subcommand", args: []string{"list", "-t", "server"}, want: "server", wantRest: []string{"list"}},
		{name: "flag only", args: []string{"-t", "server"}, want: "server", wantRest: []string{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, rest, err := parseTarget(tc.args)
			if err != nil {
				t.Fatalf("parseTarget() error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("target = %q, want %q", got, tc.want)
			}
			if !reflect.DeepEqual(rest, tc.wantRest) {
				t.Fatalf("rest = %v, want %v", rest, tc.wantRest)
			}
		})
	}
}

// TestParseTargetRejectsInvalid verifies that a missing or unknown target value
// is rejected instead of silently falling back to local.
func TestParseTargetRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		args []string
	}{
		{name: "missing value", args: []string{"list", "-t"}},
		{name: "missing value for long flag", args: []string{"--target"}},
		{name: "unknown value", args: []string{"-t", "remote", "list"}},
		{name: "empty value", args: []string{"--target=", "list"}},
		{name: "wrong case", args: []string{"-t", "SERVER"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, err := parseTarget(tc.args); err == nil {
				t.Fatalf("parseTarget(%v) error = nil, want an error", tc.args)
			}
		})
	}
}

// TestSelectBackend verifies the selection rule: only -t server reaches the HTTP
// backend, the default stays local even when the server environment is fully
// configured, and local-only commands ignore the target.
func TestSelectBackend(t *testing.T) {
	clientConfig := &config.Config{FileMaxBytes: 17}
	local := &stubBackend{Backend: configBackend{config: clientConfig}, name: "local"}
	remote := &stubBackend{name: "remote"}
	var gotURL, gotToken, gotUserID string
	var gotConfig *config.Config
	newRemote := func(url, token, userID string, cfg *config.Config) backend.Backend {
		gotURL, gotToken, gotUserID, gotConfig = url, token, userID, cfg
		return remote
	}

	cases := []struct {
		name      string
		target    string
		args      []string
		serverURL string
		token     string
		userID    string
		want      *stubBackend
		wantErr   bool
	}{
		{name: "default target keeps local with url configured", target: "local", args: []string{"list"}, serverURL: "http://127.0.0.1:8080", want: local},
		{name: "explicit local keeps local", target: "local", args: []string{"list"}, serverURL: "http://127.0.0.1:8080", want: local},
		{name: "server target selects remote", target: "server", args: []string{"list"}, serverURL: "http://127.0.0.1:8080", token: "secret", userID: "user-1", want: remote},
		{name: "server target with show", target: "server", args: []string{"show", "demo"}, serverURL: "http://127.0.0.1:8080", want: remote},
		{name: "server target with gc", target: "server", args: []string{"gc", "--status", "creating"}, serverURL: "http://127.0.0.1:8080", want: remote},
		{name: "server target without url is an error", target: "server", args: []string{"list"}, wantErr: true},
		{name: "serve stays local", target: "server", args: []string{"serve"}, serverURL: "http://127.0.0.1:8080", want: local},
		{name: "push stays local", target: "server", args: []string{"push", "demo"}, serverURL: "http://127.0.0.1:8080", want: local},
		{name: "pull stays local", target: "server", args: []string{"pull", "demo"}, serverURL: "http://127.0.0.1:8080", want: local},
		{name: "sync stays local", target: "server", args: []string{"sync", "demo"}, serverURL: "http://127.0.0.1:8080", want: local},
		{name: "no arguments keeps local", target: "local", args: nil, serverURL: "http://127.0.0.1:8080", want: local},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotURL, gotToken, gotUserID = "", "", ""
			t.Setenv("TOPSAILAI_DATA_SERVER_URL", tc.serverURL)
			t.Setenv("TOPSAILAI_DATA_SERVER_TOKEN", tc.token)
			t.Setenv("TOPSAILAI_DATA_SERVER_USER_ID", tc.userID)

			got, err := selectBackend(tc.target, tc.args, local, newRemote)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("selectBackend() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("selectBackend() error = %v", err)
			}
			if got != tc.want {
				t.Fatalf("selected backend = %v, want %v", got, tc.want)
			}
			if tc.want == remote {
				if gotURL != tc.serverURL {
					t.Fatalf("remote url = %q, want %q", gotURL, tc.serverURL)
				}
				if gotToken != tc.token {
					t.Fatalf("remote token = %q, want %q", gotToken, tc.token)
				}
				if gotUserID != tc.userID {
					t.Fatalf("remote user id = %q, want %q", gotUserID, tc.userID)
				}
				if gotConfig != clientConfig {
					t.Fatalf("remote config = %p, want %p", gotConfig, clientConfig)
				}
			}
		})
	}
}

// TestSelectBackendWithoutRemoteFactory verifies that a nil remote factory never
// panics and keeps the local backend.
func TestSelectBackendWithoutRemoteFactory(t *testing.T) {
	local := &stubBackend{name: "local"}
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")

	got, err := selectBackend("server", []string{"list"}, local, nil)
	if err != nil {
		t.Fatalf("selectBackend() error = %v", err)
	}
	if got != local {
		t.Fatalf("selected backend = %v, want local", got)
	}
}
