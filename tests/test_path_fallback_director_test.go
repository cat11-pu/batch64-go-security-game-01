package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-dev-17"
)

func pathTestConfig() impl.PathConfig {
	return impl.PathConfig{
		FullIntervalFrames:   10,
		DetourIntervalFrames: 4,
		DirectIntervalFrames: 2,
		FullRecomputeLimit:   3,
		DetourRecomputeLimit: 2,
		DirectRecomputeLimit: 2,
	}
}

func newPathDirector(t *testing.T, cfg impl.PathConfig) *impl.PathFallbackDirector {
	t.Helper()
	d, err := impl.NewPathFallbackDirector(cfg)
	if err != nil {
		t.Fatalf("NewPathFallbackDirector() error = %v", err)
	}
	return d
}

func mustRegisterPathUnit(t *testing.T, d *impl.PathFallbackDirector, unitID string, frame int) impl.PathState {
	t.Helper()
	state, err := d.RegisterUnit(unitID, frame)
	if err != nil {
		t.Fatalf("RegisterUnit(%q, %d) error = %v", unitID, frame, err)
	}
	return state
}

func mustEvaluatePath(t *testing.T, d *impl.PathFallbackDirector, outcome impl.PathOutcome, frame int) (impl.PathState, []impl.PathTransition) {
	t.Helper()
	state, transitions, err := d.Evaluate(outcome, frame)
	if err != nil {
		t.Fatalf("Evaluate(%+v, %d) error = %v", outcome, frame, err)
	}
	return state, transitions
}

func TestPathRejectsInvalidConfig(t *testing.T) {
	bad := []impl.PathConfig{
		{FullIntervalFrames: 0, DetourIntervalFrames: 4, DirectIntervalFrames: 2, FullRecomputeLimit: 1, DetourRecomputeLimit: 1, DirectRecomputeLimit: 1},
		{FullIntervalFrames: 10, DetourIntervalFrames: 0, DirectIntervalFrames: 2, FullRecomputeLimit: 1, DetourRecomputeLimit: 1, DirectRecomputeLimit: 1},
		{FullIntervalFrames: 10, DetourIntervalFrames: 4, DirectIntervalFrames: 0, FullRecomputeLimit: 1, DetourRecomputeLimit: 1, DirectRecomputeLimit: 1},
		{FullIntervalFrames: 10, DetourIntervalFrames: 4, DirectIntervalFrames: 2, FullRecomputeLimit: 0, DetourRecomputeLimit: 1, DirectRecomputeLimit: 1},
		{FullIntervalFrames: 10, DetourIntervalFrames: 4, DirectIntervalFrames: 2, FullRecomputeLimit: 1, DetourRecomputeLimit: 0, DirectRecomputeLimit: 1},
		{FullIntervalFrames: 10, DetourIntervalFrames: 4, DirectIntervalFrames: 2, FullRecomputeLimit: 1, DetourRecomputeLimit: 1, DirectRecomputeLimit: 0},
	}
	for i, cfg := range bad {
		if _, err := impl.NewPathFallbackDirector(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("bad config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	valid := pathTestConfig()
	d := newPathDirector(t, valid)
	if d.Config() != valid {
		t.Fatalf("Config() = %+v, want %+v", d.Config(), valid)
	}
}

func TestPathRegisterValidatesUnit(t *testing.T) {
	d := newPathDirector(t, pathTestConfig())
	if _, err := d.RegisterUnit(" ", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank unit error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterPathUnit(t, d, "unit-a", 10)
	if _, err := d.RegisterUnit("unit-a", 12); !errors.Is(err, impl.ErrDuplicateUnit) {
		t.Fatalf("duplicate unit error = %v, want ErrDuplicateUnit", err)
	}
	if _, err := d.RegisterUnit("unit-b", 5); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale register frame error = %v, want ErrFrameOrder", err)
	}
	if _, ok := d.StateOf("unit-ghost"); ok {
		t.Fatal("StateOf reported an unknown unit")
	}
}

func TestPathRegisterSchedulesFirstRecompute(t *testing.T) {
	d := newPathDirector(t, pathTestConfig())
	state := mustRegisterPathUnit(t, d, "unit-a", 10)
	if state.Level != impl.LevelFull || state.NextRecomputeFrame != 20 {
		t.Fatalf("registered state = %+v, want full level and next frame 20", state)
	}
	again, ok := d.StateOf("unit-a")
	if !ok || again != state {
		t.Fatalf("StateOf = %+v/%v, want %+v", again, ok, state)
	}
}

func TestPathEvaluateRejectsEarlyFrame(t *testing.T) {
	d := newPathDirector(t, pathTestConfig())
	mustRegisterPathUnit(t, d, "unit-a", 0)
	if _, _, err := d.Evaluate(impl.PathOutcome{UnitID: "unit-a"}, 9); !errors.Is(err, impl.ErrNotDue) {
		t.Fatalf("early evaluate error = %v, want ErrNotDue", err)
	}
	state, ok := d.StateOf("unit-a")
	if !ok || state.Level != impl.LevelFull || state.NextRecomputeFrame != 10 || state.FullAttempts != 0 {
		t.Fatalf("state after early evaluate = %+v/%v, want unchanged", state, ok)
	}
}

func TestPathEvaluateRejectsUnknownUnit(t *testing.T) {
	d := newPathDirector(t, pathTestConfig())
	if _, _, err := d.Evaluate(impl.PathOutcome{UnitID: "unit-ghost"}, 10); !errors.Is(err, impl.ErrUnknownUnit) {
		t.Fatalf("unknown unit evaluate error = %v, want ErrUnknownUnit", err)
	}
	if stats := d.Stats(); stats != (impl.PathStats{}) {
		t.Fatalf("stats after unknown evaluate = %+v, want zero", stats)
	}
}

func TestPathFullSuccessStaysFull(t *testing.T) {
	d := newPathDirector(t, pathTestConfig())
	mustRegisterPathUnit(t, d, "unit-a", 0)
	state, transitions := mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a", FullPathFound: true}, 10)
	if state.Level != impl.LevelFull || state.FullAttempts != 0 || state.NextRecomputeFrame != 20 {
		t.Fatalf("state = %+v, want full level with next frame 20", state)
	}
	if len(transitions) != 0 {
		t.Fatalf("transitions = %+v, want none", transitions)
	}
	if frame := d.Frame(); frame != 10 {
		t.Fatalf("Frame() = %d, want 10", frame)
	}
}

func TestPathFullFailureCountsAttempts(t *testing.T) {
	d := newPathDirector(t, pathTestConfig())
	mustRegisterPathUnit(t, d, "unit-a", 0)
	state, transitions := mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a"}, 10)
	if state.Level != impl.LevelFull || state.FullAttempts != 1 || state.NextRecomputeFrame != 20 {
		t.Fatalf("first failure state = %+v, want full level with one attempt", state)
	}
	if len(transitions) != 0 {
		t.Fatalf("first failure transitions = %+v, want none", transitions)
	}
	state, _ = mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a"}, 20)
	if state.Level != impl.LevelFull || state.FullAttempts != 2 || state.NextRecomputeFrame != 30 {
		t.Fatalf("second failure state = %+v, want full level with two attempts", state)
	}
}

func TestPathFullBudgetDegradesOneLevel(t *testing.T) {
	cfg := pathTestConfig()
	cfg.FullRecomputeLimit = 2
	d := newPathDirector(t, cfg)
	mustRegisterPathUnit(t, d, "unit-a", 0)
	mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a"}, 10)
	state, transitions := mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a"}, 20)
	if state.Level != impl.LevelDetour {
		t.Fatalf("level after exhausted full budget = %q, want detour", state.Level)
	}
	if state.DetourAttempts != 0 || state.FullAttempts != 2 {
		t.Fatalf("attempt counters = %+v, want full attempts kept and detour reset", state)
	}
	if state.Degradations != 1 || state.NextRecomputeFrame != 24 {
		t.Fatalf("degraded state = %+v, want one degradation and next frame 24", state)
	}
	if len(transitions) != 1 || transitions[0].From != impl.LevelFull || transitions[0].To != impl.LevelDetour || transitions[0].Frame != 20 {
		t.Fatalf("transitions = %+v, want full to detour at frame 20", transitions)
	}
}

func TestPathDetourFailureStaysDetour(t *testing.T) {
	cfg := pathTestConfig()
	cfg.FullRecomputeLimit = 1
	d := newPathDirector(t, cfg)
	mustRegisterPathUnit(t, d, "unit-a", 0)
	mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a"}, 10)
	state, transitions := mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a"}, 14)
	if state.Level != impl.LevelDetour || state.DetourAttempts != 1 || state.NextRecomputeFrame != 18 {
		t.Fatalf("detour failure state = %+v, want detour level with one attempt", state)
	}
	if len(transitions) != 0 {
		t.Fatalf("detour failure transitions = %+v, want none before the budget is spent", transitions)
	}
}

func TestPathUnregisterAndReregister(t *testing.T) {
	cfg := pathTestConfig()
	cfg.FullRecomputeLimit = 1
	d := newPathDirector(t, cfg)
	mustRegisterPathUnit(t, d, "unit-a", 0)
	mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a"}, 10)
	if err := d.UnregisterUnit("unit-a"); err != nil {
		t.Fatalf("UnregisterUnit() error = %v", err)
	}
	if _, ok := d.StateOf("unit-a"); ok {
		t.Fatal("StateOf reported a unit after unregistration")
	}
	if _, _, err := d.Evaluate(impl.PathOutcome{UnitID: "unit-a"}, 12); !errors.Is(err, impl.ErrUnknownUnit) {
		t.Fatalf("evaluate after unregister error = %v, want ErrUnknownUnit", err)
	}
	state := mustRegisterPathUnit(t, d, "unit-a", 20)
	if state.Level != impl.LevelFull || state.Degradations != 0 || state.NextRecomputeFrame != 30 {
		t.Fatalf("re-registered state = %+v, want a fresh full level unit", state)
	}
}

func TestPathUnitsAreIsolated(t *testing.T) {
	d := newPathDirector(t, pathTestConfig())
	mustRegisterPathUnit(t, d, "unit-a", 0)
	mustRegisterPathUnit(t, d, "unit-b", 0)
	mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a", FullPathFound: true}, 10)
	state, ok := d.StateOf("unit-b")
	if !ok || state.Level != impl.LevelFull || state.NextRecomputeFrame != 10 || state.FullAttempts != 0 {
		t.Fatalf("unit-b state = %+v/%v, want untouched", state, ok)
	}
	if stats := d.Stats(); stats.Recomputes != 1 || stats.Full != 2 {
		t.Fatalf("stats = %+v, want one recompute and two full units", stats)
	}
}

func TestPathStats(t *testing.T) {
	cfg := pathTestConfig()
	cfg.FullRecomputeLimit = 1
	d := newPathDirector(t, cfg)
	mustRegisterPathUnit(t, d, "unit-a", 0)
	mustRegisterPathUnit(t, d, "unit-b", 0)
	mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a"}, 10)
	mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-b", FullPathFound: true}, 10)
	stats := d.Stats()
	if stats.Units != 2 || stats.Full != 1 || stats.Detour != 1 || stats.Recomputes != 2 {
		t.Fatalf("stats = %+v, want two units split across full and detour", stats)
	}
	if stats.Degradations != 1 || stats.HoldReports != 0 || stats.Direct != 0 || stats.Hold != 0 {
		t.Fatalf("counter stats = %+v, want one degradation and no hold reports", stats)
	}
}

func TestPathConcurrentEvaluates(t *testing.T) {
	d := newPathDirector(t, pathTestConfig())
	const units = 16
	for i := 0; i < units; i++ {
		mustRegisterPathUnit(t, d, "unit-"+string(rune('a'+i)), 0)
	}
	var wg sync.WaitGroup
	errs := make(chan error, units)
	for i := 0; i < units; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, _, err := d.Evaluate(impl.PathOutcome{UnitID: "unit-" + string(rune('a'+i)), FullPathFound: true}, 10)
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent evaluate error = %v, want nil", err)
		}
	}
	if stats := d.Stats(); stats.Recomputes != units || stats.Full != units {
		t.Fatalf("stats = %+v, want %d recomputes on the full level", stats, units)
	}
}

func TestPathSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := pathTestConfig()
	cfg.FullRecomputeLimit = 1
	d := newPathDirector(t, cfg)
	mustRegisterPathUnit(t, d, "unit-a", 0)
	mustRegisterPathUnit(t, d, "unit-b", 0)
	mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-a"}, 10)
	mustEvaluatePath(t, d, impl.PathOutcome{UnitID: "unit-b", FullPathFound: true}, 10)
	beforeA, _ := d.StateOf("unit-a")
	beforeB, _ := d.StateOf("unit-b")
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	restored := newPathDirector(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if restored.Frame() != d.Frame() {
		t.Fatalf("restored frame = %d, want %d", restored.Frame(), d.Frame())
	}
	if state, _ := restored.StateOf("unit-a"); state != beforeA {
		t.Fatalf("restored unit-a = %+v, want %+v", state, beforeA)
	}
	if state, _ := restored.StateOf("unit-b"); state != beforeB {
		t.Fatalf("restored unit-b = %+v, want %+v", state, beforeB)
	}
	if stats := restored.Stats(); stats != d.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", stats, d.Stats())
	}
	state, _ := mustEvaluatePath(t, restored, impl.PathOutcome{UnitID: "unit-a"}, 14)
	if state.Level != impl.LevelDetour || state.DetourAttempts != 1 || state.NextRecomputeFrame != 18 {
		t.Fatalf("restored detour continuation = %+v, want next detour frame 18", state)
	}
}

func TestPathRestoreRejectsMalformed(t *testing.T) {
	d := newPathDirector(t, pathTestConfig())
	mustRegisterPathUnit(t, d, "unit-a", 0)
	before := d.Stats()
	if err := d.Restore([]byte("not-a-path-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := d.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := d.StateOf("unit-a"); !ok {
		t.Fatal("bad restore dropped the registered unit")
	}
	if after := d.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}
