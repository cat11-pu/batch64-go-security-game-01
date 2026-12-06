package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors reported while advancing a guarded four-way handshake.
var (
	ErrInvalidMessage   = errors.New("invalid handshake message")
	ErrUnexpectedStep   = errors.New("unexpected handshake step")
	ErrReplayCounter    = errors.New("replay counter did not advance")
	ErrGroupKeyRejected = errors.New("group key rejected")
	ErrBadSnapshot      = errors.New("malformed four-way snapshot")
)

// FourwayState is the position of one guarded four-way exchange.
type FourwayState int

const (
	StateUnknown FourwayState = iota
	StateIdle
	StateFirstSecond
	StateThirdFourth
	StatePairwiseInstalled
	StateCompleted
)

// InstallOutcome reports what a third message produced.
type InstallOutcome struct {
	ResponseStep      int
	PairwiseInstalled bool
	Repeated          bool
}

// FourwayStats counts accepted and dropped messages and key installations.
type FourwayStats struct {
	Accepted      int
	Dropped       int
	Installations int
	GroupInstalls int
}

// WpaFourwayGuard tracks one four-way handshake on the receiving side:
// authenticator nonce, supplicant nonce, replay counters, pairwise key install
// state and the separately installed group key.
type WpaFourwayGuard struct {
	mu                 sync.Mutex
	state              FourwayState
	authenticatorNonce string
	supplicantNonce    string
	lastReplay         uint64
	pairwiseInstalled  bool
	groupInstalled     bool
	installCount       int
	groupCount         int
	accepted           int
	dropped            int
}

// NewWpaFourwayGuard returns a guard that has not seen any message yet.
func NewWpaFourwayGuard() *WpaFourwayGuard {
	return &WpaFourwayGuard{state: StateIdle}
}

func blank(s string) bool {
	return strings.TrimSpace(s) == ""
}

// Start consumes the first message, whose replay counter starts the sequence.
func (g *WpaFourwayGuard) Start(authenticatorNonce string, replay uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if blank(authenticatorNonce) {
		g.dropped++
		return ErrInvalidMessage
	}
	if replay == 0 || replay <= g.lastReplay {
		g.dropped++
		return ErrReplayCounter
	}
	if g.state != StateIdle {
		g.dropped++
		return ErrUnexpectedStep
	}
	g.authenticatorNonce = authenticatorNonce
	g.lastReplay = replay
	g.state = StateFirstSecond
	g.accepted++
	return nil
}

// AcceptSupplicantNonce consumes the second message and its supplicant nonce.
func (g *WpaFourwayGuard) AcceptSupplicantNonce(supplicantNonce string, replay uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if blank(supplicantNonce) {
		g.dropped++
		return ErrInvalidMessage
	}
	if replay <= g.lastReplay {
		g.dropped++
		return ErrReplayCounter
	}
	if g.state != StateFirstSecond {
		g.dropped++
		return ErrUnexpectedStep
	}
	g.supplicantNonce = supplicantNonce
	g.lastReplay = replay
	g.state = StateThirdFourth
	g.accepted++
	return nil
}

// InstallPairwise consumes the third message and returns the reply step that
// the peer should receive.
func (g *WpaFourwayGuard) InstallPairwise(keyMaterial string, replay uint64) (InstallOutcome, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if blank(keyMaterial) {
		g.dropped++
		return InstallOutcome{}, ErrInvalidMessage
	}
	if replay <= g.lastReplay {
		g.dropped++
		return InstallOutcome{}, ErrReplayCounter
	}
	if g.authenticatorNonce == "" || g.supplicantNonce == "" ||
		(g.state != StateThirdFourth && g.state != StatePairwiseInstalled && g.state != StateCompleted) {
		g.dropped++
		return InstallOutcome{}, ErrUnexpectedStep
	}
	g.lastReplay = replay
	g.accepted++
	if g.pairwiseInstalled {
		return InstallOutcome{ResponseStep: 4, PairwiseInstalled: true, Repeated: true}, nil
	}
	g.pairwiseInstalled = true
	g.installCount++
	g.state = StatePairwiseInstalled
	return InstallOutcome{ResponseStep: 4, PairwiseInstalled: true, Repeated: false}, nil
}

// Complete consumes the fourth message and closes the exchange.
func (g *WpaFourwayGuard) Complete(replay uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if replay <= g.lastReplay {
		g.dropped++
		return ErrReplayCounter
	}
	if !g.pairwiseInstalled {
		g.dropped++
		return ErrUnexpectedStep
	}
	g.lastReplay = replay
	g.state = StateCompleted
	g.accepted++
	return nil
}

// InstallGroupKey installs the group key separately from the pairwise key.
func (g *WpaFourwayGuard) InstallGroupKey(keyMaterial string) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if blank(keyMaterial) {
		g.dropped++
		return ErrGroupKeyRejected
	}
	if !g.pairwiseInstalled {
		g.dropped++
		return ErrUnexpectedStep
	}
	g.groupInstalled = true
	g.groupCount++
	g.accepted++
	return nil
}

// State reports the current handshake position.
func (g *WpaFourwayGuard) State() FourwayState {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.state
}

// PairwiseInstalled reports whether the pairwise key was installed.
func (g *WpaFourwayGuard) PairwiseInstalled() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.pairwiseInstalled
}

// GroupKeyInstalled reports whether the group key was installed.
func (g *WpaFourwayGuard) GroupKeyInstalled() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.groupInstalled
}

// InstallCount reports how many times a pairwise key was installed.
func (g *WpaFourwayGuard) InstallCount() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.installCount
}

// LastReplay reports the last accepted replay counter.
func (g *WpaFourwayGuard) LastReplay() uint64 {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.lastReplay
}

// Dropped reports how many messages were rejected.
func (g *WpaFourwayGuard) Dropped() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.dropped
}

// Stats reports accepted and dropped messages plus installation counters.
func (g *WpaFourwayGuard) Stats() FourwayStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return FourwayStats{
		Accepted:      g.accepted,
		Dropped:       g.dropped,
		Installations: g.installCount,
		GroupInstalls: g.groupCount,
	}
}

type fourwaySnapshot struct {
	State              FourwayState `json:"state"`
	AuthenticatorNonce string       `json:"authenticator_nonce"`
	SupplicantNonce    string       `json:"supplicant_nonce"`
	LastReplay         uint64       `json:"last_replay"`
	PairwiseInstalled  bool         `json:"pairwise_installed"`
	GroupInstalled     bool         `json:"group_installed"`
	InstallCount       int          `json:"install_count"`
	GroupCount         int          `json:"group_count"`
	Accepted           int          `json:"accepted"`
	Dropped            int          `json:"dropped"`
}

// Snapshot exports the handshake state and counters.
func (g *WpaFourwayGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	snap := fourwaySnapshot{
		State:              g.state,
		AuthenticatorNonce: g.authenticatorNonce,
		SupplicantNonce:    g.supplicantNonce,
		LastReplay:         g.lastReplay,
		PairwiseInstalled:  g.pairwiseInstalled,
		GroupInstalled:     g.groupInstalled,
		InstallCount:       g.installCount,
		GroupCount:         g.groupCount,
		Accepted:           g.accepted,
		Dropped:            g.dropped,
	}
	g.mu.Unlock()
	return json.Marshal(snap)
}

// Restore replaces the handshake state and counters from a snapshot.
func (g *WpaFourwayGuard) Restore(data []byte) error {
	var snap fourwaySnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.State < StateIdle || snap.State > StateCompleted {
		return ErrBadSnapshot
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state = snap.State
	g.authenticatorNonce = snap.AuthenticatorNonce
	g.supplicantNonce = snap.SupplicantNonce
	g.lastReplay = snap.LastReplay
	g.pairwiseInstalled = snap.PairwiseInstalled
	g.groupInstalled = snap.GroupInstalled
	g.installCount = snap.InstallCount
	g.groupCount = snap.GroupCount
	g.accepted = snap.Accepted
	g.dropped = snap.Dropped
	return nil
}

// Reset returns the guard to the idle state for a new exchange.
func (g *WpaFourwayGuard) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.state = StateIdle
	g.authenticatorNonce = ""
	g.supplicantNonce = ""
	g.lastReplay = 0
	g.pairwiseInstalled = false
	g.groupInstalled = false
	g.installCount = 0
	g.groupCount = 0
	g.accepted = 0
	g.dropped = 0
}
