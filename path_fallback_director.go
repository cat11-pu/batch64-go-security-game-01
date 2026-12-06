package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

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

// HoldReasonDirectExhausted explains why a unit entered the hold level: the
// direct approach spent its whole recompute budget.
const HoldReasonDirectExhausted = "direct_recompute_budget_exhausted"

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
	cfg        PathConfig
	mu         sync.Mutex
	units      map[string]PathState
	reports    []HoldReport
	reported   map[string]bool
	recomputes int
	lastFrame  int
}

// NewPathFallbackDirector builds an empty director with the given bounds.
func NewPathFallbackDirector(cfg PathConfig) (*PathFallbackDirector, error) {
	if cfg.FullIntervalFrames <= 0 || cfg.DetourIntervalFrames <= 0 || cfg.DirectIntervalFrames <= 0 {
		return nil, ErrInvalidConfig
	}
	if cfg.FullRecomputeLimit < 1 || cfg.DetourRecomputeLimit < 1 || cfg.DirectRecomputeLimit < 1 {
		return nil, ErrInvalidConfig
	}
	return &PathFallbackDirector{
		cfg:      cfg,
		units:    make(map[string]PathState),
		reported: make(map[string]bool),
	}, nil
}

// Config returns the limits the director was built with.
func (d *PathFallbackDirector) Config() PathConfig {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.cfg
}

// RegisterUnit starts one unit at the full path level.
func (d *PathFallbackDirector) RegisterUnit(unitID string, frame int) (PathState, error) {
	if unitID == "" || unitID != trimSpace(unitID) {
		return PathState{}, ErrInvalidRequest
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.units[unitID]; ok {
		return PathState{}, ErrDuplicateUnit
	}
	if frame < d.lastFrame {
		return PathState{}, ErrFrameOrder
	}
	state := PathState{
		UnitID:             unitID,
		Level:              LevelFull,
		NextRecomputeFrame: frame + d.cfg.FullIntervalFrames,
	}
	d.units[unitID] = state
	if frame > d.lastFrame {
		d.lastFrame = frame
	}
	return state, nil
}

// UnregisterUnit removes one unit and its state.
func (d *PathFallbackDirector) UnregisterUnit(unitID string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.units[unitID]; !ok {
		return ErrUnknownUnit
	}
	delete(d.units, unitID)
	if d.reported[unitID] {
		delete(d.reported, unitID)
		kept := d.reports[:0]
		for _, report := range d.reports {
			if report.UnitID != unitID {
				kept = append(kept, report)
			}
		}
		d.reports = kept
	}
	return nil
}

// StateOf returns the current state of one path unit.
func (d *PathFallbackDirector) StateOf(unitID string) (PathState, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	state, ok := d.units[unitID]
	return state, ok
}

// Evaluate applies one recompute outcome and reports the resulting state and
// any level change. All mutations are applied together after validation so a
// rejected call leaves the unit state untouched.
func (d *PathFallbackDirector) Evaluate(outcome PathOutcome, frame int) (PathState, []PathTransition, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	state, ok := d.units[outcome.UnitID]
	if !ok {
		return PathState{}, nil, ErrUnknownUnit
	}
	if frame < state.NextRecomputeFrame {
		return PathState{}, nil, ErrNotDue
	}

	next := state
	var transitions []PathTransition
	addTransition := func(to string) {
		transitions = append(transitions, PathTransition{
			UnitID: state.UnitID,
			From:   state.Level,
			To:     to,
			Frame:  frame,
		})
	}

	switch state.Level {
	case LevelFull:
		if outcome.FullPathFound {
			next.FullAttempts = 0
			next.NextRecomputeFrame = frame + d.cfg.FullIntervalFrames
		} else {
			next.FullAttempts++
			if next.FullAttempts >= d.cfg.FullRecomputeLimit {
				next.Level = LevelDetour
				next.Degradations++
				next.NextRecomputeFrame = frame + d.cfg.DetourIntervalFrames
				addTransition(LevelDetour)
			} else {
				next.NextRecomputeFrame = frame + d.cfg.FullIntervalFrames
			}
		}
	case LevelDetour:
		switch {
		case outcome.FullPathFound:
			next.Level = LevelFull
			next.FullAttempts = 0
			next.NextRecomputeFrame = frame + d.cfg.FullIntervalFrames
			addTransition(LevelFull)
		case outcome.DetourPathFound:
			next.DetourAttempts = 0
			next.NextRecomputeFrame = frame + d.cfg.DetourIntervalFrames
		default:
			next.DetourAttempts++
			if next.DetourAttempts >= d.cfg.DetourRecomputeLimit {
				next.Level = LevelDirect
				next.Degradations++
				next.NextRecomputeFrame = frame + d.cfg.DirectIntervalFrames
				addTransition(LevelDirect)
			} else {
				next.NextRecomputeFrame = frame + d.cfg.DetourIntervalFrames
			}
		}
	case LevelDirect:
		switch {
		case outcome.DetourPathFound:
			next.Level = LevelDetour
			next.DetourAttempts = 0
			next.NextRecomputeFrame = frame + d.cfg.DetourIntervalFrames
			addTransition(LevelDetour)
		case outcome.DirectReached:
			next.DirectAttempts = 0
			next.NextRecomputeFrame = frame + d.cfg.DirectIntervalFrames
		default:
			next.DirectAttempts++
			if next.DirectAttempts >= d.cfg.DirectRecomputeLimit {
				next.Level = LevelHold
				next.Holding = true
				next.Degradations++
				next.NextRecomputeFrame = frame + d.cfg.DirectIntervalFrames
				addTransition(LevelHold)
				if !d.reported[state.UnitID] {
					d.reports = append(d.reports, HoldReport{
						UnitID: state.UnitID,
						Frame:  frame,
						Reason: HoldReasonDirectExhausted,
					})
					d.reported[state.UnitID] = true
				}
			} else {
				next.NextRecomputeFrame = frame + d.cfg.DirectIntervalFrames
			}
		}
	case LevelHold:
		if outcome.DirectReached {
			next.Level = LevelDirect
			next.Holding = false
			next.DirectAttempts = 0
			next.NextRecomputeFrame = frame + d.cfg.DirectIntervalFrames
			addTransition(LevelDirect)
		} else {
			next.NextRecomputeFrame = frame + d.cfg.DirectIntervalFrames
		}
	default:
		return PathState{}, nil, ErrInvalidConfig
	}

	if !validLevel(next.Level) {
		return PathState{}, nil, ErrInvalidConfig
	}
	d.units[outcome.UnitID] = next
	d.recomputes++
	if frame > d.lastFrame {
		d.lastFrame = frame
	}
	return next, transitions, nil
}

// HoldReports returns the recorded entries into the hold level.
func (d *PathFallbackDirector) HoldReports() []HoldReport {
	d.mu.Lock()
	defer d.mu.Unlock()
	reports := make([]HoldReport, len(d.reports))
	copy(reports, d.reports)
	return reports
}

// Stats reports the unit distribution and cumulative counters.
func (d *PathFallbackDirector) Stats() PathStats {
	d.mu.Lock()
	defer d.mu.Unlock()
	stats := PathStats{
		Units:       len(d.units),
		Recomputes:  d.recomputes,
		HoldReports: len(d.reports),
	}
	for _, state := range d.units {
		switch state.Level {
		case LevelFull:
			stats.Full++
		case LevelDetour:
			stats.Detour++
		case LevelDirect:
			stats.Direct++
		case LevelHold:
			stats.Hold++
		}
		stats.Degradations += state.Degradations
	}
	return stats
}

// Frame returns the last frame the director advanced to.
func (d *PathFallbackDirector) Frame() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lastFrame
}

const pathSnapshotKind = "path-fallback-director-snapshot-v1"

type pathSnapshot struct {
	Kind       string               `json:"kind"`
	Config     PathConfig           `json:"config"`
	LastFrame  int                  `json:"last_frame"`
	Recomputes int                  `json:"recomputes"`
	Units      map[string]PathState `json:"units"`
	Reports    []HoldReport         `json:"reports"`
	Reported   map[string]bool      `json:"reported"`
}

// Snapshot exports units, levels, attempts and hold reports.
func (d *PathFallbackDirector) Snapshot() ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	units := make(map[string]PathState, len(d.units))
	for unitID, state := range d.units {
		units[unitID] = state
	}
	reports := make([]HoldReport, len(d.reports))
	copy(reports, d.reports)
	reported := make(map[string]bool, len(d.reported))
	for unitID, ok := range d.reported {
		reported[unitID] = ok
	}
	payload, err := json.Marshal(pathSnapshot{
		Kind:       pathSnapshotKind,
		Config:     d.cfg,
		LastFrame:  d.lastFrame,
		Recomputes: d.recomputes,
		Units:      units,
		Reports:    reports,
		Reported:   reported,
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return payload, nil
}

// Restore replaces the whole director state from a snapshot. The payload is
// fully decoded and validated before any field is replaced, so a malformed
// snapshot leaves the current state untouched.
func (d *PathFallbackDirector) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot pathSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if snapshot.Kind != pathSnapshotKind || snapshot.Config != d.cfg {
		return ErrBadSnapshot
	}
	units := make(map[string]PathState, len(snapshot.Units))
	for unitID, state := range snapshot.Units {
		if unitID == "" || unitID != state.UnitID || !validLevel(state.Level) {
			return ErrBadSnapshot
		}
		units[unitID] = state
	}
	reported := make(map[string]bool, len(snapshot.Reported))
	for unitID, ok := range snapshot.Reported {
		if unitID == "" || !ok {
			return ErrBadSnapshot
		}
		reported[unitID] = true
	}
	for _, report := range snapshot.Reports {
		if report.UnitID == "" || !reported[report.UnitID] {
			return ErrBadSnapshot
		}
	}

	d.mu.Lock()
	defer d.mu.Unlock()
	d.units = units
	d.reports = append([]HoldReport(nil), snapshot.Reports...)
	d.reported = reported
	d.recomputes = snapshot.Recomputes
	d.lastFrame = snapshot.LastFrame
	return nil
}

func validLevel(level string) bool {
	switch level {
	case LevelFull, LevelDetour, LevelDirect, LevelHold:
		return true
	default:
		return false
	}
}

func trimSpace(value string) string {
	start := 0
	for start < len(value) && isSpace(value[start]) {
		start++
	}
	end := len(value)
	for end > start && isSpace(value[end-1]) {
		end--
	}
	return value[start:end]
}

func isSpace(char byte) bool {
	switch char {
	case ' ', '\t', '\n', '\v', '\f', '\r':
		return true
	default:
		return false
	}
}
