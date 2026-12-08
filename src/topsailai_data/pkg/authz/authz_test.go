package authz

import (
	"context"
	"errors"
	"testing"
)

// stubProvider is a configurable Provider used to exercise the seam.
type stubProvider struct {
	decision Decision
	err      error
}

func (s *stubProvider) Authorize(ctx context.Context, req Request) (Decision, error) {
	return s.decision, s.err
}

func TestAuthorize_NilProviderAllows(t *testing.T) {
	// With no provider configured the core applies no fine-grained restriction;
	// the admission gate is the only control.
	decision, err := Authorize(context.Background(), nil, Request{Subject: "alice", Action: "object:create"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if decision != Allow {
		t.Errorf("decision = %v, want allow", decision)
	}
}

func TestAuthorize_ProviderAllow(t *testing.T) {
	p := &stubProvider{decision: Allow}
	decision, err := Authorize(context.Background(), p, Request{Subject: "alice"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if decision != Allow {
		t.Errorf("decision = %v, want allow", decision)
	}
}

func TestAuthorize_ProviderDeny(t *testing.T) {
	p := &stubProvider{decision: Deny}
	decision, err := Authorize(context.Background(), p, Request{Subject: "alice"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if decision != Deny {
		t.Errorf("decision = %v, want deny", decision)
	}
}

func TestAuthorize_ProviderErrorFailsClosed(t *testing.T) {
	// An unavailable or erroring provider must never widen access.
	boom := errors.New("provider unavailable")
	p := &stubProvider{err: boom}
	decision, err := Authorize(context.Background(), p, Request{Subject: "alice"})
	if !errors.Is(err, boom) {
		t.Fatalf("error = %v, want %v", err, boom)
	}
	if decision != Deny {
		t.Errorf("decision = %v, want deny (fail-closed)", decision)
	}
}

func TestDecision_String(t *testing.T) {
	if Allow.String() != "allow" {
		t.Errorf("Allow = %q, want allow", Allow.String())
	}
	if Deny.String() != "deny" {
		t.Errorf("Deny = %q, want deny", Deny.String())
	}
}
