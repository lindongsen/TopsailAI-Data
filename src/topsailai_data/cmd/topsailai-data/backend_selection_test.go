package main

import (
	"testing"

	"github.com/topsailai/topsailai_data/pkg/backend"
)

// stubBackend identifies a backend instance. It embeds the interface so it
// satisfies backend.Backend without reimplementing every method; the tests only
// compare which instance was selected and never call a method on it.
type stubBackend struct {
	backend.Backend
	name string
}

// TestSelectBackend verifies the backend selection rule from the plan: a
// configured server URL switches commands to the HTTP backend, while local-only
// commands and an unset URL keep the local backend.
func TestSelectBackend(t *testing.T) {
	local := &stubBackend{name: "local"}
	remote := &stubBackend{name: "remote"}
	var gotURL, gotToken string
	newRemote := func(url, token string) backend.Backend {
		gotURL, gotToken = url, token
		return remote
	}

	cases := []struct {
		name      string
		args      []string
		serverURL string
		token     string
		want      *stubBackend
	}{
		{name: "no arguments keeps local", args: nil, serverURL: "http://127.0.0.1:8080", want: local},
		{name: "unset url keeps local", args: []string{"list"}, want: local},
		{name: "configured url selects remote", args: []string{"list"}, serverURL: "http://127.0.0.1:8080", token: "secret", want: remote},
		{name: "show selects remote", args: []string{"show", "demo"}, serverURL: "http://127.0.0.1:8080", want: remote},
		{name: "gc selects remote", args: []string{"gc", "--status", "creating"}, serverURL: "http://127.0.0.1:8080", want: remote},
		{name: "serve stays local", args: []string{"serve"}, serverURL: "http://127.0.0.1:8080", want: local},
		{name: "push stays local", args: []string{"push", "demo"}, serverURL: "http://127.0.0.1:8080", want: local},
		{name: "pull stays local", args: []string{"pull", "demo"}, serverURL: "http://127.0.0.1:8080", want: local},
		{name: "sync stays local", args: []string{"sync", "demo"}, serverURL: "http://127.0.0.1:8080", want: local},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotURL, gotToken = "", ""
			t.Setenv("TOPSAILAI_DATA_SERVER_URL", tc.serverURL)
			t.Setenv("TOPSAILAI_DATA_SERVER_TOKEN", tc.token)

			got := selectBackend(tc.args, local, newRemote)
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
			}
		})
	}
}

// TestSelectBackendWithoutRemoteFactory verifies that a nil remote factory
// never panics and keeps the local backend.
func TestSelectBackendWithoutRemoteFactory(t *testing.T) {
	local := &stubBackend{name: "local"}
	t.Setenv("TOPSAILAI_DATA_SERVER_URL", "http://127.0.0.1:8080")

	if got := selectBackend([]string{"list"}, local, nil); got != local {
		t.Fatalf("selected backend = %v, want local", got)
	}
}
