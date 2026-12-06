package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering units and advancing think frames.
var (
	ErrInvalidConfig  = errors.New("invalid think config")
	ErrInvalidRequest = errors.New("invalid think request")
	ErrDuplicateUnit  = errors.New("think unit already registered")
	ErrUnknownUnit    = errors.New("think unit not found")
	ErrFrameOrder     = errors.New("think frame order violated")
	ErrBadSnapshot    = errors.New("malformed think snapshot")
)

// Kinds of think decisions.
const (
	ThinkNormal = "normal"
	ThinkUrgent = "urgent"
)

// ThinkConfig carries the phase period and the per frame budgets.
type ThinkConfig struct {
	PhasePeriodFrames    int
	NormalBudgetPerFrame int
	UrgentBudgetPerFrame int
}

// UrgentEvent asks for an immediate think of one unit.
type UrgentEvent struct {
	UnitID string
}

// DeferredThink is one candidate that missed the normal budget.
type DeferredThink struct {
	UnitID   string
	DueFrame int
	Phase    int
}

// ThinkDecision is one settled think.
type ThinkDecision struct {
	UnitID string
	Frame  int
	Kind   string
}

// ThinkResult is the outcome of one advanced frame.
type ThinkResult struct {
	Frame         int
	Decided       []ThinkDecision
	Deferred      []DeferredThink
	UrgentDropped []string
}

// ThinkStats reports registered units and cumulative counters.
type ThinkStats struct {
	Units           int
	Frames          int
	NormalDecisions int
	UrgentDecisions int
	Deferred        int
	UrgentDropped   int
	PhaseResets     int
}

// ThinkBudgetStagger owns per unit think phases, the deferred candidates and
// the frame budgets.
type ThinkBudgetStagger struct {
	cfg ThinkConfig
	mu  sync.Mutex
}

// NewThinkBudgetStagger builds an empty stagger with the given bounds.
func NewThinkBudgetStagger(cfg ThinkConfig) (*ThinkBudgetStagger, error) {
	return &ThinkBudgetStagger{cfg: cfg}, nil
}

// Config returns the limits the stagger was built with.
func (s *ThinkBudgetStagger) Config() ThinkConfig {
	return s.cfg
}

// RegisterUnit registers one unit and returns its first candidate frame.
func (s *ThinkBudgetStagger) RegisterUnit(unitID string, frame int) (int, error) {
	return 0, errNotImplemented
}

// UnregisterUnit removes one unit and any deferred candidate of it.
func (s *ThinkBudgetStagger) UnregisterUnit(unitID string) error {
	return errNotImplemented
}

// PhaseOf returns the stable think phase derived from one unit identifier.
func (s *ThinkBudgetStagger) PhaseOf(unitID string) int {
	return -1
}

// NextCandidate returns the next candidate frame of one unit.
func (s *ThinkBudgetStagger) NextCandidate(unitID string) (int, bool) {
	return 0, false
}

// Tick advances one frame, applies urgent events and settles the normal
// candidates that fit the frame budget.
func (s *ThinkBudgetStagger) Tick(frame int, urgent []UrgentEvent) (ThinkResult, error) {
	return ThinkResult{}, errNotImplemented
}

// Pending returns the deferred candidates in their original order.
func (s *ThinkBudgetStagger) Pending() []DeferredThink {
	return nil
}

// Stats reports registered units and cumulative counters.
func (s *ThinkBudgetStagger) Stats() ThinkStats {
	return ThinkStats{}
}

// Snapshot exports units, phases, deferred candidates and counters.
func (s *ThinkBudgetStagger) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole stagger state from a snapshot.
func (s *ThinkBudgetStagger) Restore(data []byte) error {
	return errNotImplemented
}
