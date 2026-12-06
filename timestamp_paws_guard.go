package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while tracking connections and checking timestamps.
var (
	ErrInvalidPeer       = errors.New("invalid peer identifier")
	ErrPeerUnknown       = errors.New("peer is not tracked")
	ErrPeerBudget        = errors.New("peer budget exhausted")
	ErrAlreadyNegotiated = errors.New("timestamp option already negotiated")
	ErrBadSnapshot       = errors.New("malformed timestamp snapshot")
)

// PawsConfig holds the timestamp requirement default and the connection bound.
type PawsConfig struct {
	RequireTimestamp bool
	MaxPeers         int
}

// PawsState is the timestamp state of one tracked connection.
type PawsState struct {
	PeerID           string
	Opened           bool
	Negotiated       bool
	RequireTimestamp bool
	LastTimestamp    uint32
	WrapBase         uint32
	Watermark        uint64
	Accepted         int
	Rejected         int
	Duplicates       int
	ZeroAccepted     int
}

// Decision is the outcome of offering one timestamp to a connection.
type Decision struct {
	PeerID    string
	Accepted  bool
	Duplicate bool
	Wrapped   bool
	Reason    string
	Watermark uint64
}

// PawsStats reports the tracked connections and the global counters.
type PawsStats struct {
	Peers      int
	Negotiated int
	Accepted   int
	Rejected   int
	Duplicates int
}

// TimestampPawsGuard owns the per-connection timestamp watermarks and the
// extension across the 32-bit wrap.
type TimestampPawsGuard struct {
	cfg PawsConfig
	mu  sync.Mutex
}

// NewTimestampPawsGuard builds an empty guard with the given bound.
func NewTimestampPawsGuard(cfg PawsConfig) *TimestampPawsGuard {
	return &TimestampPawsGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *TimestampPawsGuard) Config() PawsConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return PawsConfig{}
}

// OpenPeer starts tracking one connection. Opening an already tracked peer
// keeps its current timestamp state.
func (g *TimestampPawsGuard) OpenPeer(peerID string) error {
	return errNotImplemented
}

// Negotiate records the timestamp requirement for one connection. It is
// accepted once per connection.
func (g *TimestampPawsGuard) Negotiate(peerID string, requireTimestamp bool) error {
	return errNotImplemented
}

// Admit offers one received timestamp to the connection and reports whether
// the packet may be accepted.
func (g *TimestampPawsGuard) Admit(peerID string, timestamp uint32) (Decision, error) {
	return Decision{}, errNotImplemented
}

// State reports the timestamp state of one connection.
func (g *TimestampPawsGuard) State(peerID string) (PawsState, bool) {
	return PawsState{}, false
}

// Watermark reports the extended watermark of one connection.
func (g *TimestampPawsGuard) Watermark(peerID string) (uint64, bool) {
	return 0, false
}

// ClosePeer stops tracking one connection and releases its budget slot.
func (g *TimestampPawsGuard) ClosePeer(peerID string) error {
	return errNotImplemented
}

// Stats reports tracked, negotiated, accepted, rejected and duplicate counts.
func (g *TimestampPawsGuard) Stats() PawsStats {
	return PawsStats{}
}

// Snapshot exports the negotiated switches, watermarks, wrap bases and counts.
func (g *TimestampPawsGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *TimestampPawsGuard) Restore(data []byte) error {
	return errNotImplemented
}
