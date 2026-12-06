package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering path units and evaluating recomputes.
var (
	ErrInvalidConfig  = errors.New("invalid path config")
	ErrInvalidRequest = errors.New("invalid path request")
	ErrDuplicateUnit  = errors.New("path unit already registered")
	ErrUnknownUnit    = errors.New("path unit not found")
	ErrFrameOrder     = errors.New("path frame order violated")
	ErrNotDue         = errors.New("path recompute not due")
	ErrBadSnapshot    = errors.New("malformed path snapshot")
)

// Fallback levels of one path unit, ordered from richest to poorest.
const (
	LevelFull   = "full"
	LevelDetour = "detour"
	LevelDirect = "direct"
	LevelHold   = "hold"
)

// PathConfig carries the per level recompute intervals and limits.
type PathConfig struct {
	FullIntervalFrames   int
	DetourIntervalFrames int
	DirectIntervalFrames int
	FullRecomputeLimit   int
	DetourRecomputeLimit int
	DirectRecomputeLimit int
}

// PathOutcome is the result of one recompute attempt.
type PathOutcome struct {
	UnitID          string
	FullPathFound   bool
	DetourPathFound bool
	DirectReached   bool
}

// PathState is the persisted state of one path unit.
type PathState struct {
	UnitID             string
	Level              string
	NextRecomputeFrame int
	FullAttempts       int
	DetourAttempts     int
	DirectAttempts     int
	Degradations       int
	Holding            bool
}

// PathTransition records one level change.
type PathTransition struct {
	UnitID string
	From   string
	To     string
	Frame  int
}

// HoldReport records one entry into the hold level.
type HoldReport struct {
	UnitID string
	Frame  int
	Reason string
}

// PathStats reports the current unit distribution and counters.
type PathStats struct {
	Units        int
	Full         int
	Detour       int
	Direct       int
	Hold         int
	Recomputes   int
	Degradations int
	HoldReports  int
}

// PathFallbackDirector owns the path levels, their recompute budgets and the
// hold reports of all registered units.
type PathFallbackDirector struct {
	cfg PathConfig
	mu  sync.Mutex
}

// NewPathFallbackDirector builds an empty director with the given bounds.
func NewPathFallbackDirector(cfg PathConfig) (*PathFallbackDirector, error) {
	return &PathFallbackDirector{cfg: cfg}, nil
}

// Config returns the limits the director was built with.
func (d *PathFallbackDirector) Config() PathConfig {
	return d.cfg
}

// RegisterUnit starts one unit at the full path level.
func (d *PathFallbackDirector) RegisterUnit(unitID string, frame int) (PathState, error) {
	return PathState{}, errNotImplemented
}

// UnregisterUnit removes one unit and its state.
func (d *PathFallbackDirector) UnregisterUnit(unitID string) error {
	return errNotImplemented
}

// StateOf returns the current state of one unit.
func (d *PathFallbackDirector) StateOf(unitID string) (PathState, bool) {
	return PathState{}, false
}

// Evaluate applies one recompute outcome and reports the resulting state and
// any level change.
func (d *PathFallbackDirector) Evaluate(outcome PathOutcome, frame int) (PathState, []PathTransition, error) {
	return PathState{}, nil, errNotImplemented
}

// HoldReports returns the recorded entries into the hold level.
func (d *PathFallbackDirector) HoldReports() []HoldReport {
	return nil
}

// Stats reports the unit distribution and cumulative counters.
func (d *PathFallbackDirector) Stats() PathStats {
	return PathStats{}
}

// Frame returns the last frame the director advanced to.
func (d *PathFallbackDirector) Frame() int {
	return 0
}

// Snapshot exports units, levels, attempts and hold reports.
func (d *PathFallbackDirector) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole director state from a snapshot.
func (d *PathFallbackDirector) Restore(data []byte) error {
	return errNotImplemented
}
