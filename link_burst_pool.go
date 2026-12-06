package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering pairs and while settling link energy.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrPairExists      = errors.New("pair already exists")
	ErrPairNotFound    = errors.New("pair not found")
	ErrPlayerBound     = errors.New("player bound to another pair")
	ErrPlayerNotInPair = errors.New("player not in pair")
	ErrPartnerPresent  = errors.New("partner already present")
	ErrLinkNotReady    = errors.New("link burst not ready")
	ErrCooldownActive  = errors.New("link burst cooling down")
	ErrFrameOrder      = errors.New("frame order violated")
	ErrFrameBudget     = errors.New("frame budget exhausted")
	ErrBadSnapshot     = errors.New("malformed link snapshot")
)

// LinkConfig carries the personal energy bound, the burst cost, the damage to
// energy conversion, the single and per-frame injection limits, the cooldown
// length and the per-frame trigger budget.
type LinkConfig struct {
	PersonalCap         int
	BurstCost           int
	EnergyPerDamage     int
	SingleInjectCap     int
	FrameInjectCap      int
	CooldownFrames      int
	MaxTriggersPerFrame int
}

// InjectInput is one damage segment converted into link energy.
type InjectInput struct {
	Seq      int
	PlayerID string
	Damage   int
}

// InjectReport records how one injection segment was settled.
type InjectReport struct {
	Seq      int
	PlayerID string
	Energy   int
	Dropped  int
	Personal int
	Shared   int
	Ignored  bool
}

// InjectFrameReport is the outcome of one InjectFrame call.
type InjectFrameReport struct {
	Frame          int
	Injects        []InjectReport
	PersonalFirst  int
	PersonalSecond int
	Shared         int
	Dropped        int
	Ignored        int
}

// LinkState is the observable state of one pair.
type LinkState struct {
	PairID         string
	First          string
	Second         string
	PersonalFirst  int
	PersonalSecond int
	Shared         int
	CooldownLeft   int
	FirstPresent   bool
	SecondPresent  bool
	CanTrigger     bool
}

// TriggerResult records the outcome of one burst trigger request.
type TriggerResult struct {
	PairID         string
	RequestID      int
	Applied        bool
	PersonalFirst  int
	PersonalSecond int
	CooldownLeft   int
	Bursts         int
}

// LinkStats reports the aggregate counters of the pool.
type LinkStats struct {
	Pairs   int
	Bursts  int
	Shared  int
	Dropped int
}

// LinkBurstPool owns pair membership, personal link energy, the shared pool
// and the burst cooldown.
type LinkBurstPool struct {
	cfg LinkConfig
	mu  sync.Mutex
}

// NewLinkBurstPool builds an empty pool with the given configuration.
func NewLinkBurstPool(cfg LinkConfig) *LinkBurstPool {
	return &LinkBurstPool{cfg: cfg}
}

// Config returns the configuration the pool was built with.
func (p *LinkBurstPool) Config() LinkConfig {
	return p.cfg
}

// RegisterPair registers one pair of two distinct players.
func (p *LinkBurstPool) RegisterPair(pairID, firstPlayer, secondPlayer string) error {
	return errNotImplemented
}

// InjectFrame converts one frame of damage segments into personal and shared
// link energy.
func (p *LinkBurstPool) InjectFrame(pairID string, frame int, inputs []InjectInput) (InjectFrameReport, error) {
	return InjectFrameReport{}, errNotImplemented
}

// Trigger requests one link burst with the given request identifier.
func (p *LinkBurstPool) Trigger(pairID string, frame int, requestID int) (TriggerResult, error) {
	return TriggerResult{}, errNotImplemented
}

// LeavePartner marks one partner as away while keeping personal energy.
func (p *LinkBurstPool) LeavePartner(pairID, playerID string) error {
	return errNotImplemented
}

// RejoinPartner brings one partner back into the pair.
func (p *LinkBurstPool) RejoinPartner(pairID, playerID string) error {
	return errNotImplemented
}

// AdvanceFrames advances the pair cooldown by the given number of frames.
func (p *LinkBurstPool) AdvanceFrames(pairID string, frames int) (LinkState, error) {
	return LinkState{}, errNotImplemented
}

// Query returns the current observable state of one pair.
func (p *LinkBurstPool) Query(pairID string) (LinkState, bool) {
	return LinkState{}, false
}

// Stats reports pairs, successful bursts, shared energy and dropped energy.
func (p *LinkBurstPool) Stats() LinkStats {
	return LinkStats{}
}

// Snapshot exports the full pool state.
func (p *LinkBurstPool) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole pool state from a snapshot.
func (p *LinkBurstPool) Restore(data []byte) error {
	return errNotImplemented
}
