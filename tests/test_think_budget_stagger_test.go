package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-dev-18"
)

func thinkTestConfig() impl.ThinkConfig {
	return impl.ThinkConfig{
		PhasePeriodFrames:    100,
		NormalBudgetPerFrame: 2,
		UrgentBudgetPerFrame: 2,
	}
}

func newThinkStagger(t *testing.T, cfg impl.ThinkConfig) *impl.ThinkBudgetStagger {
	t.Helper()
	s, err := impl.NewThinkBudgetStagger(cfg)
	if err != nil {
		t.Fatalf("NewThinkBudgetStagger() error = %v", err)
	}
	return s
}

func mustRegisterThinkUnit(t *testing.T, s *impl.ThinkBudgetStagger, unitID string, frame int) int {
	t.Helper()
	next, err := s.RegisterUnit(unitID, frame)
	if err != nil {
		t.Fatalf("RegisterUnit(%q, %d) error = %v", unitID, frame, err)
	}
	return next
}

func mustTickThink(t *testing.T, s *impl.ThinkBudgetStagger, frame int, urgent []impl.UrgentEvent) impl.ThinkResult {
	t.Helper()
	result, err := s.Tick(frame, urgent)
	if err != nil {
		t.Fatalf("Tick(%d, %d urgent) error = %v", frame, len(urgent), err)
	}
	return result
}

func TestThinkRejectsInvalidConfig(t *testing.T) {
	bad := []impl.ThinkConfig{
		{PhasePeriodFrames: 0, NormalBudgetPerFrame: 1, UrgentBudgetPerFrame: 1},
		{PhasePeriodFrames: 10, NormalBudgetPerFrame: 0, UrgentBudgetPerFrame: 1},
		{PhasePeriodFrames: 10, NormalBudgetPerFrame: 1, UrgentBudgetPerFrame: 0},
	}
	for i, cfg := range bad {
		if _, err := impl.NewThinkBudgetStagger(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("bad config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	valid := thinkTestConfig()
	s := newThinkStagger(t, valid)
	if s.Config() != valid {
		t.Fatalf("Config() = %+v, want %+v", s.Config(), valid)
	}
}

func TestThinkRegisterValidatesUnit(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	if _, err := s.RegisterUnit(" ", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank unit error = %v, want ErrInvalidRequest", err)
	}
	first := mustRegisterThinkUnit(t, s, "unit-a", 0)
	if first <= 0 {
		t.Fatalf("first candidate = %d, want a frame after registration", first)
	}
	if _, err := s.RegisterUnit("unit-a", 5); !errors.Is(err, impl.ErrDuplicateUnit) {
		t.Fatalf("duplicate unit error = %v, want ErrDuplicateUnit", err)
	}
	if _, err := s.RegisterUnit("unit-b", -1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale register frame error = %v, want ErrFrameOrder", err)
	}
}

func TestThinkPhaseOfIsStable(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	phase := s.PhaseOf("unit-alpha")
	if phase < 0 || phase >= 100 {
		t.Fatalf("PhaseOf = %d, want 0..99", phase)
	}
	if again := s.PhaseOf("unit-alpha"); again != phase {
		t.Fatalf("PhaseOf repeated = %d, want %d", again, phase)
	}
	if blank := s.PhaseOf(" "); blank != -1 {
		t.Fatalf("PhaseOf(blank) = %d, want -1", blank)
	}
}

func TestThinkNextCandidateMatchesPhase(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	if _, ok := s.NextCandidate("unit-a"); ok {
		t.Fatal("NextCandidate reported an unregistered unit")
	}
	first := mustRegisterThinkUnit(t, s, "unit-a", 10)
	if first <= 10 || first%100 != s.PhaseOf("unit-a") {
		t.Fatalf("first candidate = %d, want a frame after 10 matching phase %d", first, s.PhaseOf("unit-a"))
	}
	next, ok := s.NextCandidate("unit-a")
	if !ok || next != first {
		t.Fatalf("NextCandidate = %d/%v, want %d", next, ok, first)
	}
	if err := s.UnregisterUnit("unit-a"); err != nil {
		t.Fatalf("UnregisterUnit() error = %v", err)
	}
	if _, ok := s.NextCandidate("unit-a"); ok {
		t.Fatal("NextCandidate reported a unit after unregistration")
	}
}

func TestThinkTickRejectsFrameOrder(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	mustTickThink(t, s, 0, nil)
	if _, err := s.Tick(0, nil); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := s.Tick(-1, nil); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("backward frame error = %v, want ErrFrameOrder", err)
	}
}

func TestThinkTickWithoutCandidates(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	result := mustTickThink(t, s, 10, nil)
	if result.Frame != 10 || len(result.Decided) != 0 || len(result.Deferred) != 0 || len(result.UrgentDropped) != 0 {
		t.Fatalf("result = %+v, want an empty frame 10 result", result)
	}
	if stats := s.Stats(); stats.Frames != 1 || stats.Units != 0 {
		t.Fatalf("stats = %+v, want one frame and no units", stats)
	}
}

func TestThinkNormalBudgetDefersOverflow(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	for i := 0; i < 4; i++ {
		mustRegisterThinkUnit(t, s, fmt.Sprintf("unit-%d", i), 0)
	}
	result := mustTickThink(t, s, 500, nil)
	if len(result.Decided) != 2 || len(result.Deferred) != 2 {
		t.Fatalf("result = %+v, want two decided and two deferred", result)
	}
	if pending := s.Pending(); len(pending) != 2 {
		t.Fatalf("pending = %+v, want two deferred candidates", pending)
	}
	seen := map[string]bool{}
	for _, decision := range result.Decided {
		seen[decision.UnitID] = true
	}
	for _, deferred := range result.Deferred {
		seen[deferred.UnitID] = true
	}
	if len(seen) != 4 {
		t.Fatalf("distinct units = %d, want 4", len(seen))
	}
	if stats := s.Stats(); stats.Deferred != 2 || stats.NormalDecisions != 2 {
		t.Fatalf("stats = %+v, want two decisions and two deferred", stats)
	}
}

func TestThinkDeferredCandidatesSettleNextFrame(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	for i := 0; i < 4; i++ {
		mustRegisterThinkUnit(t, s, fmt.Sprintf("unit-%d", i), 0)
	}
	mustTickThink(t, s, 500, nil)
	result := mustTickThink(t, s, 501, nil)
	if len(result.Decided) != 2 || len(result.Deferred) != 0 {
		t.Fatalf("second frame result = %+v, want the two deferred candidates decided", result)
	}
	if pending := s.Pending(); len(pending) != 0 {
		t.Fatalf("pending after second frame = %+v, want none", pending)
	}
	if stats := s.Stats(); stats.NormalDecisions != 4 {
		t.Fatalf("normal decisions = %d, want 4", stats.NormalDecisions)
	}
}

func TestThinkNextCandidateAdvancesAfterThink(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	due := mustRegisterThinkUnit(t, s, "unit-a", 0)
	result := mustTickThink(t, s, due, nil)
	if len(result.Decided) != 1 || result.Decided[0].Kind != impl.ThinkNormal {
		t.Fatalf("decision = %+v, want one normal decision", result.Decided)
	}
	next, ok := s.NextCandidate("unit-a")
	if !ok || next <= due || next%100 != s.PhaseOf("unit-a") {
		t.Fatalf("next candidate = %d/%v, want a later frame matching phase %d", next, ok, s.PhaseOf("unit-a"))
	}
	if _, err := s.Tick(due, nil); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated think frame error = %v, want ErrFrameOrder", err)
	}
}

func TestThinkUnregisterRemovesUnit(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	mustRegisterThinkUnit(t, s, "unit-a", 0)
	if err := s.UnregisterUnit("unit-a"); err != nil {
		t.Fatalf("UnregisterUnit() error = %v", err)
	}
	if err := s.UnregisterUnit("unit-a"); !errors.Is(err, impl.ErrUnknownUnit) {
		t.Fatalf("second unregister error = %v, want ErrUnknownUnit", err)
	}
	result := mustTickThink(t, s, 500, nil)
	if len(result.Decided) != 0 {
		t.Fatalf("decisions after unregister = %+v, want none", result.Decided)
	}
	if stats := s.Stats(); stats.Units != 0 {
		t.Fatalf("units = %d, want 0", stats.Units)
	}
}

func TestThinkUrgentUnknownUnitRejectedAtomically(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	due := mustRegisterThinkUnit(t, s, "unit-a", 0)
	if _, err := s.Tick(due, []impl.UrgentEvent{{UnitID: "unit-ghost"}}); !errors.Is(err, impl.ErrUnknownUnit) {
		t.Fatalf("unknown urgent unit error = %v, want ErrUnknownUnit", err)
	}
	if next, ok := s.NextCandidate("unit-a"); !ok || next != due {
		t.Fatalf("next candidate after rejected tick = %d/%v, want %d", next, ok, due)
	}
	if stats := s.Stats(); stats.Frames != 0 || stats.NormalDecisions != 0 || stats.UrgentDecisions != 0 {
		t.Fatalf("stats after rejected tick = %+v, want unchanged", stats)
	}
	result := mustTickThink(t, s, due, nil)
	if len(result.Decided) != 1 || result.Decided[0].UnitID != "unit-a" {
		t.Fatalf("decision after rejected tick = %+v, want unit-a", result.Decided)
	}
}

func TestThinkStats(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	mustRegisterThinkUnit(t, s, "unit-a", 0)
	mustRegisterThinkUnit(t, s, "unit-b", 0)
	result := mustTickThink(t, s, 500, nil)
	if len(result.Decided) != 2 {
		t.Fatalf("decisions = %+v, want two", result.Decided)
	}
	stats := s.Stats()
	if stats.Units != 2 || stats.Frames != 1 || stats.NormalDecisions != 2 || stats.Deferred != 0 {
		t.Fatalf("stats = %+v, want two units and two normal decisions", stats)
	}
	if stats.UrgentDecisions != 0 || stats.UrgentDropped != 0 || stats.PhaseResets != 0 {
		t.Fatalf("urgent stats = %+v, want zero", stats)
	}
}

func TestThinkSnapshotRestoreRoundTrip(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	for i := 0; i < 4; i++ {
		mustRegisterThinkUnit(t, s, fmt.Sprintf("unit-%d", i), 0)
	}
	mustTickThink(t, s, 500, nil)
	pendingBefore := s.Pending()
	statsBefore := s.Stats()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	restored := newThinkStagger(t, thinkTestConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if pending := restored.Pending(); len(pending) != len(pendingBefore) {
		t.Fatalf("restored pending = %+v, want %+v", pending, pendingBefore)
	}
	if stats := restored.Stats(); stats != statsBefore {
		t.Fatalf("restored stats = %+v, want %+v", stats, statsBefore)
	}
	result := mustTickThink(t, restored, 501, nil)
	if len(result.Decided) != 2 || len(restored.Pending()) != 0 {
		t.Fatalf("restored next frame = %+v, want two deferred candidates settled", result)
	}
	beforeBad := restored.Stats()
	if err := restored.Restore([]byte("not-a-think-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := restored.Stats(); after != beforeBad {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, beforeBad)
	}
}

func TestThinkUnregisterPendingUnit(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	for i := 0; i < 4; i++ {
		mustRegisterThinkUnit(t, s, fmt.Sprintf("unit-%d", i), 0)
	}
	mustTickThink(t, s, 500, nil)
	pending := s.Pending()
	if len(pending) != 2 {
		t.Fatalf("pending = %+v, want two candidates", pending)
	}
	if err := s.UnregisterUnit(pending[0].UnitID); err != nil {
		t.Fatalf("UnregisterUnit(pending) error = %v", err)
	}
	if remaining := s.Pending(); len(remaining) != 1 {
		t.Fatalf("pending after unregister = %+v, want one candidate", remaining)
	}
	result := mustTickThink(t, s, 501, nil)
	if len(result.Decided) != 1 {
		t.Fatalf("decisions = %+v, want the remaining pending candidate", result.Decided)
	}
	if stats := s.Stats(); stats.Units != 3 {
		t.Fatalf("units = %d, want 3", stats.Units)
	}
}

func TestThinkConcurrentRegister(t *testing.T) {
	s := newThinkStagger(t, thinkTestConfig())
	const units = 32
	var wg sync.WaitGroup
	errs := make(chan error, units)
	for i := 0; i < units; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			unitID := fmt.Sprintf("unit-%02d", i)
			if _, err := s.RegisterUnit(unitID, 0); err != nil {
				errs <- err
				return
			}
			if phase := s.PhaseOf(unitID); phase < 0 || phase >= 100 {
				errs <- fmt.Errorf("phase %d out of range for %s", phase, unitID)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent register error = %v, want nil", err)
	}
	if stats := s.Stats(); stats.Units != units {
		t.Fatalf("units = %d, want %d", stats.Units, units)
	}
}
