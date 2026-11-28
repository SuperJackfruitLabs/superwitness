// Package auth holds identity: caller principals, the outbound service-token client,
// and offline verification of issuer-signed JWTs (the hub's or the organization plane's).
package auth

import (
	"context"
	"errors"
	"slices"
)

type PrincipalKind string

const (
	KindHuman   PrincipalKind = "human"
	KindAgent   PrincipalKind = "agent"
	KindService PrincipalKind = "service"
)

// Principal is an authenticated caller. Kind is the hub-signed principalKind claim,
// which the hub sets from the principal record when it mints the token.
//
// Tenant is the caller's workspace: the organization plane's org claim, or the hub's tenant. It
// comes only from the verified token (or the session made from one). Everything superwitness
// stores belongs to one workspace, and a caller reads and writes its own workspace's and no other.
type Principal struct {
	ID     string
	Kind   PrincipalKind
	Tenant string
	Actor  string   // RFC 8693 act.sub when a service spoke for the subject; recorded, never trusted for reach
	Scopes []string // the hub's space-delimited scope claim, split; empty when the token carries none
	Email  string   // the hub's email claim; empty when the token carries none
}

// HasScope reports whether the token was granted scope s. Scopes compare exactly.
func (p Principal) HasScope(s string) bool { return s != "" && slices.Contains(p.Scopes, s) }

// PrincipalRecord is the hub's principal record as superwitness needs it.
type PrincipalRecord struct {
	ID        string // prn_…
	Kind      PrincipalKind
	Suspended bool
}

// PrincipalLookup reads a principal record from the hub's principals route. It accepts a
// prn_… id or a hub auth user id (superpipeline's decided_by_hub_sub) and always answers with the prn_….
type PrincipalLookup interface {
	Lookup(ctx context.Context, idOrHubSub string) (PrincipalRecord, error)
}

var (
	ErrPrincipalNotFound = errors.New("principal not found")
	ErrLookupUnavailable = errors.New("principal lookup unavailable")
)

type ctxKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(ctxKey{}).(Principal)
	return p, ok
}
