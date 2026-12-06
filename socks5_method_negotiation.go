package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported during method negotiation and user name / password
// sub-negotiation.
var (
	ErrInvalidConnection    = errors.New("invalid connection identifier")
	ErrConnectionExists     = errors.New("connection already opened")
	ErrConnectionUnknown    = errors.New("connection is not tracked")
	ErrConnectionBudget     = errors.New("connection budget exhausted")
	ErrConnectionClosed     = errors.New("connection is closed")
	ErrInvalidState         = errors.New("method negotiation already started")
	ErrNoAcceptableMethod   = errors.New("no acceptable authentication method")
	ErrMethodNotSelected    = errors.New("user name / password method is not selected")
	ErrSubNegotiationUsed   = errors.New("sub-negotiation already used")
	ErrMalformedCredentials = errors.New("malformed credential payload")
	ErrAuthFailed           = errors.New("credential check failed")
	ErrBadSnapshot          = errors.New("malformed negotiation snapshot")
)

// Authentication method identifiers carried on the wire.
const (
	MethodNoAuth   = byte(0x00)
	MethodUserPass = byte(0x02)
)

// Connection states reported by ConnState.
const (
	ConnOpened         = "opened"
	ConnMethodSelected = "method-selected"
	ConnAuthenticated  = "authenticated"
	ConnClosed         = "closed"
)

// NegotiationConfig holds the server supported methods, the credential table
// and the connection bound.
type NegotiationConfig struct {
	Supported      []byte
	Credentials    map[string]string
	MaxConnections int
}

// ConnState is the negotiation state of one connection.
type ConnState struct {
	ConnID          string
	State           string
	SelectedMethod  byte
	Offered         []byte
	SubNegotiations int
	Authenticated   bool
}

// Selection is the outcome of one method list offer.
type Selection struct {
	ConnID string
	Method byte
	NoAuth bool
}

// AuthResult is the final result of the credential sub-negotiation.
type AuthResult struct {
	ConnID   string
	Username string
	OK       bool
	Reason   string
}

// NegotiationStats reports the connection and authentication counters.
type NegotiationStats struct {
	Connections   int
	Open          int
	Authenticated int
	Failed        int
	Closed        int
}

// Socks5MethodNegotiation owns proxy connection negotiation states.
type Socks5MethodNegotiation struct {
	cfg NegotiationConfig
	mu  sync.Mutex
}

// NewSocks5MethodNegotiation builds an empty negotiation table.
func NewSocks5MethodNegotiation(cfg NegotiationConfig) *Socks5MethodNegotiation {
	return &Socks5MethodNegotiation{cfg: cfg}
}

// Config returns the supported methods, credentials and limits.
func (n *Socks5MethodNegotiation) Config() NegotiationConfig {
	n.mu.Lock()
	defer n.mu.Unlock()
	return NegotiationConfig{}
}

// Open registers one new connection in the opened state.
func (n *Socks5MethodNegotiation) Open(connID string) (ConnState, error) {
	return ConnState{}, errNotImplemented
}

// OfferMethods receives the caller method list and selects one method.
func (n *Socks5MethodNegotiation) OfferMethods(connID string, methods []byte) (Selection, error) {
	return Selection{}, errNotImplemented
}

// SubNegotiate processes one user name / password payload on a connection
// whose selected method is MethodUserPass.
func (n *Socks5MethodNegotiation) SubNegotiate(connID string, payload []byte) error {
	return errNotImplemented
}

// Close closes one connection and releases its budget slot.
func (n *Socks5MethodNegotiation) Close(connID string) error {
	return errNotImplemented
}

// State reports the negotiation state of one connection.
func (n *Socks5MethodNegotiation) State(connID string) (ConnState, bool) {
	return ConnState{}, false
}

// AuthResult reports the credential outcome of one connection.
func (n *Socks5MethodNegotiation) AuthResult(connID string) (AuthResult, bool) {
	return AuthResult{}, false
}

// Stats reports opened, open, authenticated, failed and closed counters.
func (n *Socks5MethodNegotiation) Stats() NegotiationStats {
	return NegotiationStats{}
}

// Snapshot exports connection states, selections and counters.
func (n *Socks5MethodNegotiation) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole negotiation state from a snapshot.
func (n *Socks5MethodNegotiation) Restore(data []byte) error {
	return errNotImplemented
}
