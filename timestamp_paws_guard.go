package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors reported while tracking connections and checking timestamps.
var (
	ErrInvalidPeer       = errors.New("invalid peer identifier")
	ErrPeerUnknown       = errors.New("peer is not tracked")
	ErrPeerBudget        = errors.New("peer budget exhausted")
	ErrAlreadyNegotiated = errors.New("timestamp option already negotiated")
	ErrBadSnapshot       = errors.New("malformed timestamp snapshot")
)

// halfSpace is half of the 32-bit timestamp space; differences at or above
// it are treated as stale rather than as updates.
const halfSpace = uint32(1) << 31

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

// peerState is the mutable per-connection timestamp record.
type peerState struct {
	negotiated       bool
	requireTimestamp bool
	established      bool
	lastTimestamp    uint32
	wrapBase         uint32
	accepted         int
	rejected         int
	duplicates       int
	zeroAccepted     int
}

// watermark returns the extended 64-bit watermark of the connection.
func (p *peerState) watermark() uint64 {
	if !p.established {
		return 0
	}
	return (uint64(p.wrapBase) << 32) | uint64(p.lastTimestamp)
}

// TimestampPawsGuard owns the per-connection timestamp watermarks and the
// extension across the 32-bit wrap.
type TimestampPawsGuard struct {
	cfg   PawsConfig
	mu    sync.Mutex
	peers map[string]*peerState
}

// NewTimestampPawsGuard builds an empty guard with the given bound.
func NewTimestampPawsGuard(cfg PawsConfig) *TimestampPawsGuard {
	return &TimestampPawsGuard{cfg: cfg, peers: make(map[string]*peerState)}
}

// Config returns the limits the guard was built with.
func (g *TimestampPawsGuard) Config() PawsConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// OpenPeer starts tracking one connection. Opening an already tracked peer
// keeps its current timestamp state.
func (g *TimestampPawsGuard) OpenPeer(peerID string) error {
	if strings.TrimSpace(peerID) == "" {
		return ErrInvalidPeer
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.peers[peerID]; ok {
		return nil
	}
	if g.cfg.MaxPeers > 0 && len(g.peers) >= g.cfg.MaxPeers {
		return ErrPeerBudget
	}
	g.peers[peerID] = &peerState{}
	return nil
}

// Negotiate records the timestamp requirement for one connection. It is
// accepted once per connection.
func (g *TimestampPawsGuard) Negotiate(peerID string, requireTimestamp bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	peer, ok := g.peers[peerID]
	if !ok {
		return ErrPeerUnknown
	}
	if peer.negotiated {
		return ErrAlreadyNegotiated
	}
	peer.negotiated = true
	peer.requireTimestamp = requireTimestamp
	return nil
}

// Admit offers one received timestamp to the connection and reports whether
// the packet may be accepted.
func (g *TimestampPawsGuard) Admit(peerID string, timestamp uint32) (Decision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	peer, ok := g.peers[peerID]
	if !ok {
		return Decision{}, ErrPeerUnknown
	}
	decision := Decision{PeerID: peerID}
	if !peer.negotiated {
		peer.accepted++
		decision.Accepted = true
		return decision, nil
	}
	decision.Watermark = peer.watermark()
	if timestamp == 0 {
		if peer.requireTimestamp {
			peer.rejected++
			decision.Reason = "timestamp required"
			return decision, nil
		}
		peer.accepted++
		peer.zeroAccepted++
		decision.Accepted = true
		return decision, nil
	}
	if !peer.established {
		peer.established = true
		peer.lastTimestamp = timestamp
		peer.accepted++
		decision.Accepted = true
		decision.Watermark = peer.watermark()
		return decision, nil
	}
	diff := timestamp - peer.lastTimestamp
	switch {
	case diff == 0:
		peer.duplicates++
		decision.Duplicate = true
		decision.Reason = "duplicate timestamp"
	case diff < halfSpace:
		if timestamp < peer.lastTimestamp {
			peer.wrapBase++
			decision.Wrapped = true
		}
		peer.lastTimestamp = timestamp
		peer.accepted++
		decision.Accepted = true
		decision.Watermark = peer.watermark()
	default:
		peer.rejected++
		decision.Reason = "stale timestamp"
	}
	return decision, nil
}

// State reports the timestamp state of one connection.
func (g *TimestampPawsGuard) State(peerID string) (PawsState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	peer, ok := g.peers[peerID]
	if !ok {
		return PawsState{}, false
	}
	return PawsState{
		PeerID:           peerID,
		Opened:           true,
		Negotiated:       peer.negotiated,
		RequireTimestamp: peer.requireTimestamp,
		LastTimestamp:    peer.lastTimestamp,
		WrapBase:         peer.wrapBase,
		Watermark:        peer.watermark(),
		Accepted:         peer.accepted,
		Rejected:         peer.rejected,
		Duplicates:       peer.duplicates,
		ZeroAccepted:     peer.zeroAccepted,
	}, true
}

// Watermark reports the extended watermark of one connection.
func (g *TimestampPawsGuard) Watermark(peerID string) (uint64, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	peer, ok := g.peers[peerID]
	if !ok {
		return 0, false
	}
	return peer.watermark(), true
}

// ClosePeer stops tracking one connection and releases its budget slot.
func (g *TimestampPawsGuard) ClosePeer(peerID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, ok := g.peers[peerID]; !ok {
		return ErrPeerUnknown
	}
	delete(g.peers, peerID)
	return nil
}

// Stats reports tracked, negotiated, accepted, rejected and duplicate counts.
func (g *TimestampPawsGuard) Stats() PawsStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := PawsStats{Peers: len(g.peers)}
	for _, peer := range g.peers {
		if peer.negotiated {
			stats.Negotiated++
		}
		stats.Accepted += peer.accepted
		stats.Rejected += peer.rejected
		stats.Duplicates += peer.duplicates
	}
	return stats
}

// snapshotPeer is the serialized form of one connection record.
type snapshotPeer struct {
	Negotiated       bool   `json:"negotiated"`
	RequireTimestamp bool   `json:"requireTimestamp"`
	Established      bool   `json:"established"`
	LastTimestamp    uint32 `json:"lastTimestamp"`
	WrapBase         uint32 `json:"wrapBase"`
	Accepted         int    `json:"accepted"`
	Rejected         int    `json:"rejected"`
	Duplicates       int    `json:"duplicates"`
	ZeroAccepted     int    `json:"zeroAccepted"`
}

// snapshot is the serialized form of the whole guard.
type snapshot struct {
	Config PawsConfig              `json:"config"`
	Peers  map[string]snapshotPeer `json:"peers"`
}

// Snapshot exports the negotiated switches, watermarks, wrap bases and counts.
func (g *TimestampPawsGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snap := snapshot{Config: g.cfg, Peers: make(map[string]snapshotPeer, len(g.peers))}
	for peerID, peer := range g.peers {
		snap.Peers[peerID] = snapshotPeer{
			Negotiated:       peer.negotiated,
			RequireTimestamp: peer.requireTimestamp,
			Established:      peer.established,
			LastTimestamp:    peer.lastTimestamp,
			WrapBase:         peer.wrapBase,
			Accepted:         peer.accepted,
			Rejected:         peer.rejected,
			Duplicates:       peer.duplicates,
			ZeroAccepted:     peer.zeroAccepted,
		}
	}
	return json.Marshal(snap)
}

// Restore replaces the whole guard state from a snapshot.
func (g *TimestampPawsGuard) Restore(data []byte) error {
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	peers := make(map[string]*peerState, len(snap.Peers))
	for peerID, saved := range snap.Peers {
		peers[peerID] = &peerState{
			negotiated:       saved.Negotiated,
			requireTimestamp: saved.RequireTimestamp,
			established:      saved.Established,
			lastTimestamp:    saved.LastTimestamp,
			wrapBase:         saved.WrapBase,
			accepted:         saved.Accepted,
			rejected:         saved.Rejected,
			duplicates:       saved.Duplicates,
			zeroAccepted:     saved.ZeroAccepted,
		}
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cfg = snap.Config
	g.peers = peers
	return nil
}
