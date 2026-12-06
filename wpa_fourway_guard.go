package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return &WpaFourwayGuard{}
}

// Start consumes the first message, whose replay counter starts the sequence.
func (g *WpaFourwayGuard) Start(authenticatorNonce string, replay uint64) error {
	return errNotImplemented
}

// AcceptSupplicantNonce consumes the second message and its supplicant nonce.
func (g *WpaFourwayGuard) AcceptSupplicantNonce(supplicantNonce string, replay uint64) error {
	return errNotImplemented
}

// InstallPairwise consumes the third message and returns the reply step that
// the peer should receive.
func (g *WpaFourwayGuard) InstallPairwise(keyMaterial string, replay uint64) (InstallOutcome, error) {
	return InstallOutcome{}, errNotImplemented
}

// Complete consumes the fourth message and closes the exchange.
func (g *WpaFourwayGuard) Complete(replay uint64) error {
	return errNotImplemented
}

// InstallGroupKey installs the group key separately from the pairwise key.
func (g *WpaFourwayGuard) InstallGroupKey(keyMaterial string) error {
	return errNotImplemented
}

// State reports the current handshake position.
func (g *WpaFourwayGuard) State() FourwayState {
	return StateUnknown
}

// PairwiseInstalled reports whether the pairwise key was installed.
func (g *WpaFourwayGuard) PairwiseInstalled() bool {
	return false
}

// GroupKeyInstalled reports whether the group key was installed.
func (g *WpaFourwayGuard) GroupKeyInstalled() bool {
	return false
}

// InstallCount reports how many times a pairwise key was installed.
func (g *WpaFourwayGuard) InstallCount() int {
	return 0
}

// LastReplay reports the last accepted replay counter.
func (g *WpaFourwayGuard) LastReplay() uint64 {
	return 0
}

// Dropped reports how many messages were rejected.
func (g *WpaFourwayGuard) Dropped() int {
	return 0
}

// Stats reports accepted and dropped messages plus installation counters.
func (g *WpaFourwayGuard) Stats() FourwayStats {
	return FourwayStats{}
}

// Snapshot exports the handshake state and counters.
func (g *WpaFourwayGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the handshake state and counters from a snapshot.
func (g *WpaFourwayGuard) Restore(data []byte) error {
	return errNotImplemented
}

// Reset returns the guard to the idle state for a new exchange.
func (g *WpaFourwayGuard) Reset() {
}
