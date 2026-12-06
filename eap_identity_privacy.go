package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while opening tunnels, revealing the inner identity and
// checking that both identities belong to the same authentication domain.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrOuterLeaksIdentity = errors.New("outer identity carries a user identifier")
	ErrUnknownDomain      = errors.New("authentication domain is not registered")
	ErrTunnelBudget       = errors.New("tunnel budget exhausted")
	ErrIdentityTooLong    = errors.New("identity exceeds the length budget")
	ErrSessionNotFound    = errors.New("tunnel session not found")
	ErrInvalidTransition  = errors.New("invalid tunnel state transition")
	ErrTunnelNotReady     = errors.New("tunnel is not established yet")
	ErrDomainMismatch     = errors.New("inner identity belongs to another domain")
	ErrSessionTerminated  = errors.New("tunnel session already terminated")
	ErrBadState           = errors.New("malformed identity privacy state")
)

// TunnelState tracks one tunnel from outer identity to authenticated session.
type TunnelState string

// Tunnel states.
const (
	TunnelOpened        TunnelState = "opened"
	TunnelEstablished   TunnelState = "established"
	TunnelAuthenticated TunnelState = "authenticated"
	TunnelTerminated    TunnelState = "terminated"
)

// OuterIdentity is the routing-only identity seen before the tunnel exists.
type OuterIdentity struct {
	Value  string
	Domain string
	Anon   bool
}

// Session is one tunnel together with the identities known so far.
type Session struct {
	ID           string
	Outer        string
	Domain       string
	Inner        string
	State        TunnelState
	TerminatedBy string
	OpenedAt     time.Time
}

// RealmConfig carries the registered domains, the default domain for
// anonymous outer identities and the two budgets.
type RealmConfig struct {
	Domains        []string
	DefaultDomain  string
	MaxTunnels     int
	MaxIdentityLen int
}

// PrivacyStats reports tunnel outcomes.
type PrivacyStats struct {
	Opens         int
	Established   int
	Authenticated int
	Terminated    int
	Rejected      int
}

// EapIdentityPrivacy owns the outer and inner identity mapping and the tunnel
// state machine that keeps them separate.
type EapIdentityPrivacy struct {
	cfg RealmConfig
	now time.Time
	mu  sync.Mutex
}

// NewEapIdentityPrivacy builds an empty tunnel table with the given config.
func NewEapIdentityPrivacy(cfg RealmConfig) *EapIdentityPrivacy {
	return &EapIdentityPrivacy{cfg: cfg}
}

// Config returns the configuration the module was built with.
func (e *EapIdentityPrivacy) Config() RealmConfig {
	return e.cfg
}

// SetNow moves the module clock used for session records.
func (e *EapIdentityPrivacy) SetNow(now time.Time) {
	e.now = now
}

// ParseOuterIdentity parses a routing-only outer identity.
func (e *EapIdentityPrivacy) ParseOuterIdentity(value string) (OuterIdentity, error) {
	return OuterIdentity{}, errNotImplemented
}

// OpenTunnel validates the outer identity and opens a tunnel in the opened
// state.
func (e *EapIdentityPrivacy) OpenTunnel(outer string) (Session, error) {
	return Session{}, errNotImplemented
}

// EstablishTunnel moves an opened tunnel to the established state without
// touching the inner identity.
func (e *EapIdentityPrivacy) EstablishTunnel(sessionID string) error {
	return errNotImplemented
}

// RevealInner supplies the inner identity after the tunnel is established and
// verifies that it belongs to the outer-selected domain.
func (e *EapIdentityPrivacy) RevealInner(sessionID, inner string) (Session, error) {
	return Session{}, errNotImplemented
}

// Terminate moves a session to the terminated state and frees its budget.
func (e *EapIdentityPrivacy) Terminate(sessionID, reason string) error {
	return errNotImplemented
}

// Session returns one session copy.
func (e *EapIdentityPrivacy) Session(sessionID string) (Session, bool) {
	return Session{}, false
}

// ActiveTunnels returns every non terminated session ordered by session ID.
func (e *EapIdentityPrivacy) ActiveTunnels() []Session {
	return nil
}

// Stats reports tunnel outcomes.
func (e *EapIdentityPrivacy) Stats() PrivacyStats {
	return PrivacyStats{}
}

// Snapshot serialises every session and the counters.
func (e *EapIdentityPrivacy) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces every session and the counters from a snapshot.
func (e *EapIdentityPrivacy) Restore(data []byte) error {
	return errNotImplemented
}
