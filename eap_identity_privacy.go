package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
)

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

// snapshotFormat is the magic marker of the private JSON snapshot envelope.
const snapshotFormat = "eap-identity-privacy"

// snapshotVersion is the snapshot schema version written by this module.
const snapshotVersion = 1

// snapshotEnvelope is the on-disk/on-wire representation of all sessions
// and counters. It is private because callers only round-trip opaque bytes.
type snapshotEnvelope struct {
	Format   string       `json:"format"`
	Version  int          `json:"version"`
	Seq      uint64       `json:"seq"`
	Stats    PrivacyStats `json:"stats"`
	Sessions []Session    `json:"sessions"`
}

// EapIdentityPrivacy owns the outer and inner identity mapping and the tunnel
// state machine that keeps them separate.
type EapIdentityPrivacy struct {
	cfg      RealmConfig
	now      time.Time
	mu       sync.Mutex
	sessions map[string]*Session
	order    []string
	seq      uint64
	stats    PrivacyStats
}

// NewEapIdentityPrivacy builds an empty tunnel table with the given config.
func NewEapIdentityPrivacy(cfg RealmConfig) *EapIdentityPrivacy {
	return &EapIdentityPrivacy{
		cfg:      cfg,
		sessions: make(map[string]*Session),
	}
}

// Config returns the configuration the module was built with.
func (e *EapIdentityPrivacy) Config() RealmConfig {
	return e.cfg
}

// SetNow moves the module clock used for session records.
func (e *EapIdentityPrivacy) SetNow(now time.Time) {
	e.mu.Lock()
	e.now = now
	e.mu.Unlock()
}

// clockLocked returns the pinned clock, falling back to the wall clock when
// the module was never given a fixed time. Callers must hold e.mu.
func (e *EapIdentityPrivacy) clockLocked() time.Time {
	if e.now.IsZero() {
		return time.Now()
	}
	return e.now
}

// foldFullWidth maps full-width ASCII compatibility characters to their
// half-width equivalents, including the ideographic space U+3000.
func foldFullWidth(value string) string {
	var folded strings.Builder
	folded.Grow(len(value))
	for _, r := range value {
		switch {
		case r == '\u3000':
			folded.WriteRune(' ')
		case r >= '\uFF01' && r <= '\uFF5E':
			folded.WriteRune(r - 0xFEE0)
		default:
			folded.WriteRune(r)
		}
	}
	return folded.String()
}

// canonicalDomain applies outer-domain normalization: full-width folding,
// lower-casing and removal of trailing dots.
func canonicalDomain(value string) string {
	return strings.TrimRight(strings.ToLower(foldFullWidth(value)), ".")
}

// hasProtocolOrPath reports URL/protocol or path material that can never be a
// bare authentication domain.
func hasProtocolOrPath(value string) bool {
	return strings.ContainsAny(value, ":/\\")
}

// domainRegisteredLocked reports whether canonical matches a registered realm
// (configuration entries are normalized with the same rules). Callers hold e.mu.
func (e *EapIdentityPrivacy) domainRegisteredLocked(canonical string) bool {
	for _, registered := range e.cfg.Domains {
		if canonicalDomain(registered) == canonical {
			return true
		}
	}
	return false
}

// parseOuterLocked validates the routing-only outer identity and resolves the
// single authentication domain it is allowed to select. It never reads an
// inner user identifier. Callers must hold e.mu.
func (e *EapIdentityPrivacy) parseOuterLocked(value string) (OuterIdentity, error) {
	if value == "" || strings.TrimSpace(value) == "" {
		return OuterIdentity{}, ErrInvalidRequest
	}

	folded := foldFullWidth(value)
	if hasProtocolOrPath(folded) {
		return OuterIdentity{}, ErrInvalidRequest
	}
	if strings.Contains(folded, "@") {
		return OuterIdentity{}, ErrOuterLeaksIdentity
	}
	if strings.ContainsFunc(folded, unicode.IsSpace) {
		return OuterIdentity{}, ErrOuterLeaksIdentity
	}

	if folded == "anonymous" {
		defaultDomain := canonicalDomain(e.cfg.DefaultDomain)
		if defaultDomain == "" || !e.domainRegisteredLocked(defaultDomain) {
			return OuterIdentity{}, ErrUnknownDomain
		}
		return OuterIdentity{Value: "anonymous", Domain: defaultDomain, Anon: true}, nil
	}

	domain := canonicalDomain(folded)
	if !strings.Contains(domain, ".") {
		return OuterIdentity{}, ErrOuterLeaksIdentity
	}
	if !e.domainRegisteredLocked(domain) {
		return OuterIdentity{}, ErrUnknownDomain
	}
	return OuterIdentity{Value: domain, Domain: domain, Anon: false}, nil
}

// ParseOuterIdentity parses a routing-only outer identity.
func (e *EapIdentityPrivacy) ParseOuterIdentity(value string) (OuterIdentity, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.parseOuterLocked(value)
}

// activeTunnelCountLocked counts sessions that still hold the tunnel budget.
// Terminated sessions keep their records for audit and snapshots but free the
// budget. Callers must hold e.mu.
func (e *EapIdentityPrivacy) activeTunnelCountLocked() int {
	active := 0
	for _, session := range e.sessions {
		if session.State != TunnelTerminated {
			active++
		}
	}
	return active
}

// OpenTunnel validates the outer identity and opens a tunnel in the opened
// state.
func (e *EapIdentityPrivacy) OpenTunnel(outer string) (Session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	parsed, err := e.parseOuterLocked(outer)
	if err != nil {
		e.stats.Rejected++
		return Session{}, err
	}

	if e.cfg.MaxIdentityLen > 0 && len(outer) > e.cfg.MaxIdentityLen {
		e.stats.Rejected++
		return Session{}, ErrIdentityTooLong
	}

	if e.cfg.MaxTunnels > 0 && e.activeTunnelCountLocked() >= e.cfg.MaxTunnels {
		e.stats.Rejected++
		return Session{}, ErrTunnelBudget
	}

	e.seq++
	sessionID := fmt.Sprintf("tunnel-%06d", e.seq)
	session := &Session{
		ID:       sessionID,
		Outer:    parsed.Value,
		Domain:   parsed.Domain,
		State:    TunnelOpened,
		OpenedAt: e.clockLocked(),
	}
	e.sessions[sessionID] = session
	e.order = append(e.order, sessionID)
	e.stats.Opens++

	return *session, nil
}

// EstablishTunnel moves an opened tunnel to the established state without
// touching the inner identity.
func (e *EapIdentityPrivacy) EstablishTunnel(sessionID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	session, ok := e.sessions[sessionID]
	if !ok {
		e.stats.Rejected++
		return ErrSessionNotFound
	}
	if session.State != TunnelOpened {
		e.stats.Rejected++
		return ErrInvalidTransition
	}

	session.State = TunnelEstablished
	e.stats.Established++
	return nil
}

// validateInnerIdentity enforces the user@domain shape: exactly one "@",
// non-empty user and domain and no whitespace.
func validateInnerIdentity(inner string) (string, string, bool) {
	if inner == "" || strings.Count(inner, "@") != 1 {
		return "", "", false
	}
	if strings.ContainsFunc(inner, unicode.IsSpace) {
		return "", "", false
	}
	user, domain, ok := strings.Cut(inner, "@")
	if !ok || user == "" || domain == "" {
		return "", "", false
	}
	return user, domain, true
}

// terminateSessionLocked moves a session to terminated exactly once and records
// the audit reason. Callers must hold e.mu.
func (e *EapIdentityPrivacy) terminateSessionLocked(session *Session, reason string) {
	if session.State == TunnelTerminated {
		return
	}
	session.State = TunnelTerminated
	session.TerminatedBy = reason
	e.stats.Terminated++
}

// RevealInner supplies the inner identity after the tunnel is established and
// verifies that it belongs to the outer-selected domain.
func (e *EapIdentityPrivacy) RevealInner(sessionID, inner string) (Session, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	session, ok := e.sessions[sessionID]
	if !ok {
		e.stats.Rejected++
		return Session{}, ErrSessionNotFound
	}

	switch session.State {
	case TunnelOpened:
		// The tunnel does not exist yet: the inner value is deliberately not
		// read, validated or stored.
		e.stats.Rejected++
		return *session, ErrTunnelNotReady
	case TunnelEstablished:
		// The only state in which an inner identity may be processed.
	default:
		e.stats.Rejected++
		return *session, ErrInvalidTransition
	}

	_, innerDomain, valid := validateInnerIdentity(inner)
	if !valid {
		e.terminateSessionLocked(session, "invalid_inner")
		e.stats.Rejected++
		return *session, ErrInvalidRequest
	}

	if innerDomain != session.Domain {
		e.terminateSessionLocked(session, "domain_mismatch")
		e.stats.Rejected++
		return *session, ErrDomainMismatch
	}

	session.Inner = inner
	session.State = TunnelAuthenticated
	e.stats.Authenticated++
	return *session, nil
}

// Terminate moves a session to the terminated state and frees its budget.
func (e *EapIdentityPrivacy) Terminate(sessionID, reason string) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	session, ok := e.sessions[sessionID]
	if !ok {
		e.stats.Rejected++
		return ErrSessionNotFound
	}
	if session.State == TunnelTerminated {
		e.stats.Rejected++
		return ErrSessionTerminated
	}

	e.terminateSessionLocked(session, reason)
	return nil
}

// Session returns one session copy.
func (e *EapIdentityPrivacy) Session(sessionID string) (Session, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	session, ok := e.sessions[sessionID]
	if !ok {
		return Session{}, false
	}
	return *session, true
}

// ActiveTunnels returns every non terminated session ordered by session ID.
func (e *EapIdentityPrivacy) ActiveTunnels() []Session {
	e.mu.Lock()
	defer e.mu.Unlock()

	active := make([]Session, 0, len(e.order))
	for _, id := range e.order {
		session := e.sessions[id]
		if session.State != TunnelTerminated {
			active = append(active, *session)
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].ID < active[j].ID })
	return active
}

// Stats reports tunnel outcomes.
func (e *EapIdentityPrivacy) Stats() PrivacyStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.stats
}

// Snapshot serialises every session and the counters.
func (e *EapIdentityPrivacy) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	envelope := snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  snapshotVersion,
		Seq:      e.seq,
		Stats:    e.stats,
		Sessions: make([]Session, 0, len(e.order)),
	}
	for _, id := range e.order {
		envelope.Sessions = append(envelope.Sessions, *e.sessions[id])
	}
	return json.Marshal(envelope)
}

// decodeSnapshot parses and structurally validates a snapshot without touching
// the live module state.
func decodeSnapshot(data []byte) (snapshotEnvelope, error) {
	var envelope snapshotEnvelope
	if len(bytes.TrimSpace(data)) == 0 {
		return envelope, ErrBadState
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&envelope); err != nil {
		return envelope, err
	}
	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return envelope, ErrBadState
	}

	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion {
		return envelope, ErrBadState
	}
	if envelope.Stats.Opens < 0 || envelope.Stats.Established < 0 ||
		envelope.Stats.Authenticated < 0 || envelope.Stats.Terminated < 0 ||
		envelope.Stats.Rejected < 0 {
		return envelope, ErrBadState
	}
	return envelope, nil
}

// Restore replaces every session and the counters from a snapshot. Any
// unrecognised or malformed payload returns ErrBadState and leaves the current
// state untouched.
func (e *EapIdentityPrivacy) Restore(data []byte) error {
	envelope, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadState
	}

	sessions := make(map[string]*Session, len(envelope.Sessions))
	order := make([]string, 0, len(envelope.Sessions))
	seen := make(map[string]struct{}, len(envelope.Sessions))
	for i := range envelope.Sessions {
		record := envelope.Sessions[i]
		if record.ID == "" {
			return ErrBadState
		}
		if _, duplicate := seen[record.ID]; duplicate {
			return ErrBadState
		}
		switch record.State {
		case TunnelOpened, TunnelEstablished, TunnelAuthenticated, TunnelTerminated:
		default:
			return ErrBadState
		}
		seen[record.ID] = struct{}{}
		copied := record
		sessions[record.ID] = &copied
		order = append(order, record.ID)
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.sessions = sessions
	e.order = order
	e.seq = envelope.Seq
	e.stats = envelope.Stats
	return nil
}
