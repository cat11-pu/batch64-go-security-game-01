package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

const thinkSnapshotMagic = "think-budget-stagger/v1"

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

type thinkUnit struct {
	phase     int
	nextFrame int
}

type thinkCounters struct {
	frames          int
	normalDecisions int
	urgentDecisions int
	urgentDropped   int
	phaseResets     int
}

type thinkCandidate struct {
	unitID   string
	dueFrame int
	phase    int
}

// ThinkBudgetStagger owns per unit think phases, the deferred candidates and
// the frame budgets.
type ThinkBudgetStagger struct {
	cfg ThinkConfig
	mu  sync.Mutex

	units       map[string]*thinkUnit
	deferred    map[string]DeferredThink
	lastFrame   int
	hasAdvanced bool
	counters    thinkCounters
}

type thinkSnapshot struct {
	Magic       string          `json:"magic"`
	Units       []snapshotUnit  `json:"units"`
	Deferred    []DeferredThink `json:"deferred"`
	LastFrame   int             `json:"last_frame"`
	HasAdvanced bool            `json:"has_advanced"`
	Stats       ThinkStats      `json:"stats"`
}

type snapshotUnit struct {
	UnitID    string `json:"unit_id"`
	Phase     int    `json:"phase"`
	NextFrame int    `json:"next_frame"`
}

// NewThinkBudgetStagger builds an empty stagger with the given bounds.
func NewThinkBudgetStagger(cfg ThinkConfig) (*ThinkBudgetStagger, error) {
	if cfg.PhasePeriodFrames <= 0 || cfg.NormalBudgetPerFrame <= 0 || cfg.UrgentBudgetPerFrame <= 0 {
		return nil, ErrInvalidConfig
	}
	return &ThinkBudgetStagger{
		cfg:      cfg,
		units:    make(map[string]*thinkUnit),
		deferred: make(map[string]DeferredThink),
	}, nil
}

// Config returns the limits the stagger was built with.
func (s *ThinkBudgetStagger) Config() ThinkConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// RegisterUnit registers one unit and returns its first candidate frame.
func (s *ThinkBudgetStagger) RegisterUnit(unitID string, frame int) (int, error) {
	if strings.TrimSpace(unitID) == "" {
		return 0, ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.units[unitID]; ok {
		return 0, ErrDuplicateUnit
	}
	if frame < s.lastFrame {
		return 0, ErrFrameOrder
	}

	phase := s.phaseOfLocked(unitID)
	next := nextPhaseFrame(frame, phase, s.cfg.PhasePeriodFrames)
	s.units[unitID] = &thinkUnit{phase: phase, nextFrame: next}
	return next, nil
}

// UnregisterUnit removes one unit and any deferred candidate of it.
func (s *ThinkBudgetStagger) UnregisterUnit(unitID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if _, ok := s.units[unitID]; !ok {
		return ErrUnknownUnit
	}
	delete(s.units, unitID)
	delete(s.deferred, unitID)
	return nil
}

// PhaseOf returns the stable think phase derived from one unit identifier.
func (s *ThinkBudgetStagger) PhaseOf(unitID string) int {
	if strings.TrimSpace(unitID) == "" {
		return -1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.phaseOfLocked(unitID)
}

// NextCandidate returns the next candidate frame of one unit.
func (s *ThinkBudgetStagger) NextCandidate(unitID string) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	unit, ok := s.units[unitID]
	if !ok {
		return 0, false
	}
	return unit.nextFrame, true
}

// Tick advances one frame, applies urgent events and settles the normal
// candidates that fit the frame budget.
func (s *ThinkBudgetStagger) Tick(frame int, urgent []UrgentEvent) (ThinkResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if frame < 0 || (s.hasAdvanced && frame <= s.lastFrame) {
		return ThinkResult{}, ErrFrameOrder
	}

	for _, event := range urgent {
		if _, ok := s.units[event.UnitID]; !ok {
			return ThinkResult{}, ErrUnknownUnit
		}
	}

	result := ThinkResult{
		Frame:         frame,
		Decided:       make([]ThinkDecision, 0, minInt(s.cfg.NormalBudgetPerFrame, len(s.units))+minInt(len(urgent), s.cfg.UrgentBudgetPerFrame)),
		Deferred:      make([]DeferredThink, 0),
		UrgentDropped: make([]string, 0),
	}

	sortedUrgent := append([]UrgentEvent(nil), urgent...)
	sort.SliceStable(sortedUrgent, func(i, j int) bool {
		return sortedUrgent[i].UnitID < sortedUrgent[j].UnitID
	})

	urgentDecided := make(map[string]struct{})
	for i, event := range sortedUrgent {
		if i >= s.cfg.UrgentBudgetPerFrame {
			result.UrgentDropped = append(result.UrgentDropped, event.UnitID)
			s.counters.urgentDropped++
			continue
		}
		unit := s.units[event.UnitID]
		unit.nextFrame = nextPhaseFrame(frame, unit.phase, s.cfg.PhasePeriodFrames)
		result.Decided = append(result.Decided, ThinkDecision{
			UnitID: event.UnitID,
			Frame:  frame,
			Kind:   ThinkUrgent,
		})
		urgentDecided[event.UnitID] = struct{}{}
		s.counters.urgentDecisions++
		s.counters.phaseResets++
	}

	candidates := make([]thinkCandidate, 0, len(s.units))
	for unitID, unit := range s.units {
		if _, decided := urgentDecided[unitID]; decided {
			continue
		}
		due := s.candidateFrameLocked(unitID, unit)
		if due > frame {
			continue
		}
		candidates = append(candidates, thinkCandidate{
			unitID:   unitID,
			dueFrame: due,
			phase:    unit.phase,
		})
	}
	sortThinkCandidates(candidates)

	for i, candidate := range candidates {
		if i < s.cfg.NormalBudgetPerFrame {
			unit := s.units[candidate.unitID]
			delete(s.deferred, candidate.unitID)
			unit.nextFrame = nextPhaseFrame(frame, unit.phase, s.cfg.PhasePeriodFrames)
			result.Decided = append(result.Decided, ThinkDecision{
				UnitID: candidate.unitID,
				Frame:  frame,
				Kind:   ThinkNormal,
			})
			s.counters.normalDecisions++
			continue
		}

		deferred := DeferredThink{
			UnitID:   candidate.unitID,
			DueFrame: candidate.dueFrame,
			Phase:    candidate.phase,
		}
		if existing, ok := s.deferred[candidate.unitID]; ok {
			deferred = existing
		} else {
			s.deferred[candidate.unitID] = deferred
		}
		result.Deferred = append(result.Deferred, deferred)
	}

	s.lastFrame = frame
	s.hasAdvanced = true
	s.counters.frames++
	return result, nil
}

// Pending returns the deferred candidates in their original order.
func (s *ThinkBudgetStagger) Pending() []DeferredThink {
	s.mu.Lock()
	defer s.mu.Unlock()

	pending := make([]DeferredThink, 0, len(s.deferred))
	for _, deferred := range s.deferred {
		pending = append(pending, deferred)
	}
	sortDeferred(pending)
	return pending
}

// Stats reports registered units and cumulative counters.
func (s *ThinkBudgetStagger) Stats() ThinkStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statsLocked()
}

// Snapshot exports units, phases, deferred candidates and counters.
func (s *ThinkBudgetStagger) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snapshot := thinkSnapshot{
		Magic:       thinkSnapshotMagic,
		Units:       make([]snapshotUnit, 0, len(s.units)),
		Deferred:    make([]DeferredThink, 0, len(s.deferred)),
		LastFrame:   s.lastFrame,
		HasAdvanced: s.hasAdvanced,
		Stats:       s.statsLocked(),
	}
	for unitID, unit := range s.units {
		snapshot.Units = append(snapshot.Units, snapshotUnit{
			UnitID:    unitID,
			Phase:     unit.phase,
			NextFrame: unit.nextFrame,
		})
	}
	sort.Slice(snapshot.Units, func(i, j int) bool {
		return snapshot.Units[i].UnitID < snapshot.Units[j].UnitID
	})
	for _, deferred := range s.deferred {
		snapshot.Deferred = append(snapshot.Deferred, deferred)
	}
	sortDeferred(snapshot.Deferred)

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: encode snapshot: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Restore replaces the whole stagger state from a snapshot.
func (s *ThinkBudgetStagger) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	var snapshot thinkSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: decode snapshot: %v", ErrBadSnapshot, err)
	}
	if snapshot.Magic != thinkSnapshotMagic {
		return fmt.Errorf("%w: unsupported snapshot", ErrBadSnapshot)
	}
	if s.cfg.PhasePeriodFrames <= 0 || s.cfg.NormalBudgetPerFrame <= 0 || s.cfg.UrgentBudgetPerFrame <= 0 {
		return ErrInvalidConfig
	}

	units := make(map[string]*thinkUnit, len(snapshot.Units))
	for _, saved := range snapshot.Units {
		if strings.TrimSpace(saved.UnitID) == "" {
			return fmt.Errorf("%w: blank unit", ErrBadSnapshot)
		}
		if _, exists := units[saved.UnitID]; exists {
			return fmt.Errorf("%w: duplicate unit", ErrBadSnapshot)
		}
		phase := s.phaseOfLocked(saved.UnitID)
		if saved.Phase != phase || saved.Phase < 0 || saved.Phase >= s.cfg.PhasePeriodFrames {
			return fmt.Errorf("%w: invalid phase", ErrBadSnapshot)
		}
		if saved.NextFrame < 0 || !frameMatchesPhase(saved.NextFrame, saved.Phase, s.cfg.PhasePeriodFrames) {
			return fmt.Errorf("%w: invalid next frame", ErrBadSnapshot)
		}
		units[saved.UnitID] = &thinkUnit{phase: saved.Phase, nextFrame: saved.NextFrame}
	}

	restoredDeferred := make(map[string]DeferredThink, len(snapshot.Deferred))
	for _, deferred := range snapshot.Deferred {
		unit, ok := units[deferred.UnitID]
		if !ok {
			return fmt.Errorf("%w: deferred unit is not registered", ErrBadSnapshot)
		}
		if _, exists := restoredDeferred[deferred.UnitID]; exists {
			return fmt.Errorf("%w: duplicate deferred unit", ErrBadSnapshot)
		}
		if deferred.Phase != unit.phase || deferred.DueFrame < 0 || !frameMatchesPhase(deferred.DueFrame, deferred.Phase, s.cfg.PhasePeriodFrames) {
			return fmt.Errorf("%w: invalid deferred candidate", ErrBadSnapshot)
		}
		if deferred.DueFrame > unit.nextFrame {
			return fmt.Errorf("%w: deferred candidate is newer than next frame", ErrBadSnapshot)
		}
		if snapshot.HasAdvanced && deferred.DueFrame > snapshot.LastFrame {
			return fmt.Errorf("%w: deferred candidate is in the future", ErrBadSnapshot)
		}
		restoredDeferred[deferred.UnitID] = deferred
	}

	if snapshot.LastFrame < 0 {
		return fmt.Errorf("%w: invalid last frame", ErrBadSnapshot)
	}
	if !snapshot.HasAdvanced {
		if snapshot.LastFrame != 0 || snapshot.Stats.Frames != 0 {
			return fmt.Errorf("%w: inconsistent frame state", ErrBadSnapshot)
		}
	} else if snapshot.Stats.Frames <= 0 {
		return fmt.Errorf("%w: inconsistent frame state", ErrBadSnapshot)
	}

	counters := thinkCounters{
		frames:          snapshot.Stats.Frames,
		normalDecisions: snapshot.Stats.NormalDecisions,
		urgentDecisions: snapshot.Stats.UrgentDecisions,
		urgentDropped:   snapshot.Stats.UrgentDropped,
		phaseResets:     snapshot.Stats.PhaseResets,
	}
	if snapshot.Stats.Units != len(units) || snapshot.Stats.Deferred != len(restoredDeferred) {
		return fmt.Errorf("%w: inconsistent unit counts", ErrBadSnapshot)
	}
	if counters.frames < 0 || counters.normalDecisions < 0 || counters.urgentDecisions < 0 || counters.urgentDropped < 0 || counters.phaseResets < 0 {
		return fmt.Errorf("%w: negative counter", ErrBadSnapshot)
	}
	if counters.normalDecisions > counters.frames*s.cfg.NormalBudgetPerFrame {
		return fmt.Errorf("%w: inconsistent counters", ErrBadSnapshot)
	}
	if counters.urgentDecisions > counters.frames*s.cfg.UrgentBudgetPerFrame || counters.phaseResets != counters.urgentDecisions {
		return fmt.Errorf("%w: inconsistent counters", ErrBadSnapshot)
	}

	s.units = units
	s.deferred = restoredDeferred
	s.lastFrame = snapshot.LastFrame
	s.hasAdvanced = snapshot.HasAdvanced
	s.counters = counters
	return nil
}

func (s *ThinkBudgetStagger) phaseOfLocked(unitID string) int {
	if strings.TrimSpace(unitID) == "" || s.cfg.PhasePeriodFrames <= 0 {
		return -1
	}

	const (
		offset64 = uint64(14695981039346656037)
		prime64  = uint64(1099511628211)
	)
	hash := offset64
	for i := 0; i < len(unitID); i++ {
		hash ^= uint64(unitID[i])
		hash *= prime64
	}
	return int(hash % uint64(s.cfg.PhasePeriodFrames))
}

func (s *ThinkBudgetStagger) candidateFrameLocked(unitID string, unit *thinkUnit) int {
	due := unit.nextFrame
	if deferred, ok := s.deferred[unitID]; ok && deferred.DueFrame < due {
		due = deferred.DueFrame
	}
	return due
}

func (s *ThinkBudgetStagger) statsLocked() ThinkStats {
	return ThinkStats{
		Units:           len(s.units),
		Frames:          s.counters.frames,
		NormalDecisions: s.counters.normalDecisions,
		UrgentDecisions: s.counters.urgentDecisions,
		Deferred:        len(s.deferred),
		UrgentDropped:   s.counters.urgentDropped,
		PhaseResets:     s.counters.phaseResets,
	}
}

func nextPhaseFrame(frame, phase, period int) int {
	if period <= 0 {
		return frame + 1
	}
	remainder := ((frame % period) + period) % period
	delta := phase - remainder
	if delta <= 0 {
		delta += period
	}
	return frame + delta
}

func frameMatchesPhase(frame, phase, period int) bool {
	if period <= 0 {
		return false
	}
	return ((frame%period)+period)%period == phase
}

func sortThinkCandidates(candidates []thinkCandidate) {
	sort.Slice(candidates, func(i, j int) bool {
		left, right := candidates[i], candidates[j]
		if left.dueFrame != right.dueFrame {
			return left.dueFrame < right.dueFrame
		}
		if left.phase != right.phase {
			return left.phase < right.phase
		}
		return left.unitID < right.unitID
	})
}

func sortDeferred(deferred []DeferredThink) {
	sort.Slice(deferred, func(i, j int) bool {
		left, right := deferred[i], deferred[j]
		if left.DueFrame != right.DueFrame {
			return left.DueFrame < right.DueFrame
		}
		if left.Phase != right.Phase {
			return left.Phase < right.Phase
		}
		return left.UnitID < right.UnitID
	})
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}
