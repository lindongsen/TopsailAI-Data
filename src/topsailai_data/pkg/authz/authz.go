// Package authz defines the seam between the topsailai-data core and an
// external authorization provider.
//
// The core object store never implements permission, role, or tenant logic.
// When fine-grained authorization is required, the request path delegates the
// decision to a Provider that lives outside the core. This package defines only
// that boundary: the Provider interface, the decision it returns, and a helper
// that applies the fail-closed rule.
//
// Current phase: no concrete Provider is implemented and the request path does
// not call Authorize. The admission token (see pkg/server) is the sole gate, so
// an admitted caller may operate freely within its own space. The seam exists so
// a future deployment can plug in a Provider without changing core object
// logic; when a Provider is wired and it is unavailable or returns an error, the
// helper denies the request.
package authz

import "context"

// Decision is the outcome of an authorization check.
type Decision int

const (
	// Allow permits the requested action.
	Allow Decision = iota
	// Deny refuses the requested action. It is the fail-closed outcome when a
	// configured Provider is unavailable or returns an error.
	Deny
)

// String renders the decision for logs and tests.
func (d Decision) String() string {
	if d == Allow {
		return "allow"
	}
	return "deny"
}

// Request describes the action an external Provider would evaluate. The core
// fills these fields from the authenticated request; it never interprets them.
type Request struct {
	// Subject is the authenticated caller, i.e. the x-external-user-id value.
	Subject string
	// Action names the operation being attempted, for example "object:create".
	Action string
	// Resource identifies the target, for example an object ID. It may be empty
	// for collection-level actions.
	Resource string
}

// Provider decides whether a subject may perform an action on a resource.
// Implementations live outside the core; the core only defines this interface.
// A Provider MUST be safe for concurrent use.
type Provider interface {
	// Authorize evaluates the request and returns a decision. Returning an
	// error is treated as a failure to decide and causes the request to be
	// denied (fail-closed).
	Authorize(ctx context.Context, req Request) (Decision, error)
}

// Authorize consults the provider and applies the fail-closed rule.
//
// When p is nil no fine-grained provider is configured, so no restriction is
// applied beyond the admission gate and the request is allowed. When p returns
// an error the decision is denied, because an unavailable provider must never
// widen access.
func Authorize(ctx context.Context, p Provider, req Request) (Decision, error) {
	if p == nil {
		return Allow, nil
	}
	decision, err := p.Authorize(ctx, req)
	if err != nil {
		return Deny, err
	}
	return decision, nil
}
