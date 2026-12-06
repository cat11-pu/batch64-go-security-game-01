package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-game-av-04"
)

func baseGuardConfig() impl.GuardConfig {
	return impl.GuardConfig{
		MaxRunFrames:           16,
		MaxRepairsPerRun:       2,
		DiscontinuityThreshold: 5000,
		MinTick:                1,
	}
}

func newGuard(t *testing.T, cfg impl.GuardConfig) *impl.TimebaseRescaleGuard {
	t.Helper()
	g, err := impl.NewTimebaseRescaleGuard(cfg)
	if err != nil {
		t.Fatalf("NewTimebaseRescaleGuard(%+v) failed: %v", cfg, err)
	}
	return g
}

func newNTSCGuard(t *testing.T, cfg impl.GuardConfig) *impl.TimebaseRescaleGuard {
	t.Helper()
	g := newGuard(t, cfg)
	if err := g.RegisterTrack("track-a", impl.Timebase{Num: 30000, Den: 1001}, impl.Timebase{Num: 1000, Den: 1}); err != nil {
		t.Fatalf("RegisterTrack failed: %v", err)
	}
	return g
}

func TestNewTimebaseRescaleGuardValidatesConfig(t *testing.T) {
	invalid := []impl.GuardConfig{
		{MaxRunFrames: 0, MaxRepairsPerRun: 0, DiscontinuityThreshold: 5000, MinTick: 1},
		{MaxRunFrames: -2, MaxRepairsPerRun: 0, DiscontinuityThreshold: 5000, MinTick: 1},
		{MaxRunFrames: 16, MaxRepairsPerRun: -1, DiscontinuityThreshold: 5000, MinTick: 1},
		{MaxRunFrames: 16, MaxRepairsPerRun: 0, DiscontinuityThreshold: 0, MinTick: 1},
		{MaxRunFrames: 16, MaxRepairsPerRun: 0, DiscontinuityThreshold: -5, MinTick: 1},
		{MaxRunFrames: 16, MaxRepairsPerRun: 0, DiscontinuityThreshold: 5000, MinTick: 0},
		{MaxRunFrames: 16, MaxRepairsPerRun: 0, DiscontinuityThreshold: 5000, MinTick: -1},
	}
	for _, cfg := range invalid {
		if _, err := impl.NewTimebaseRescaleGuard(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("NewTimebaseRescaleGuard(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	want := baseGuardConfig()
	g := newGuard(t, want)
	if got := g.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
}

func TestRegisterTrackValidatesIdentifierAndTimebase(t *testing.T) {
	g := newGuard(t, baseGuardConfig())
	src := impl.Timebase{Num: 30000, Den: 1001}
	dst := impl.Timebase{Num: 1000, Den: 1}
	if err := g.RegisterTrack(" ", src, dst); !errors.Is(err, impl.ErrInvalidTrack) {
		t.Fatalf("blank track error = %v, want ErrInvalidTrack", err)
	}
	if err := g.RegisterTrack("track-a", impl.Timebase{Num: 0, Den: 1}, dst); !errors.Is(err, impl.ErrInvalidTimebase) {
		t.Fatalf("zero numerator error = %v, want ErrInvalidTimebase", err)
	}
	if err := g.RegisterTrack("track-a", src, impl.Timebase{Num: 1000, Den: 0}); !errors.Is(err, impl.ErrInvalidTimebase) {
		t.Fatalf("zero denominator error = %v, want ErrInvalidTimebase", err)
	}
	if err := g.RegisterTrack("track-a", src, dst); err != nil {
		t.Fatalf("valid registration failed: %v", err)
	}
	if err := g.RegisterTrack("track-a", src, dst); !errors.Is(err, impl.ErrTrackExists) {
		t.Fatalf("duplicate track error = %v, want ErrTrackExists", err)
	}
	if got := g.Stats().Tracks; got != 1 {
		t.Fatalf("tracks = %d, want 1", got)
	}
}

func TestTracksAreSortedAndStateStartsEmpty(t *testing.T) {
	g := newGuard(t, baseGuardConfig())
	src := impl.Timebase{Num: 30000, Den: 1001}
	dst := impl.Timebase{Num: 1000, Den: 1}
	if err := g.RegisterTrack("track-b", src, dst); err != nil {
		t.Fatalf("register track-b failed: %v", err)
	}
	if err := g.RegisterTrack("track-a", src, dst); err != nil {
		t.Fatalf("register track-a failed: %v", err)
	}
	if got := g.Tracks(); !reflect.DeepEqual(got, []string{"track-a", "track-b"}) {
		t.Fatalf("Tracks() = %v, want [track-a track-b]", got)
	}
	state, ok := g.TrackState("track-a")
	if !ok {
		t.Fatal("TrackState missed a registered track")
	}
	if state.Remainder != 0 || state.LastSrc != 0 || state.LastOut != 0 || state.Frames != 0 || state.Repairs != 0 || state.Discontinuities != 0 {
		t.Fatalf("initial state = %+v, want all zero", state)
	}
}

func TestFirstFrameConvertsFromOrigin(t *testing.T) {
	g := newNTSCGuard(t, baseGuardConfig())
	stamp, err := g.Rescale("track-a", 30)
	if err != nil {
		t.Fatalf("Rescale failed: %v", err)
	}
	if stamp.Src != 30 || stamp.Out != 1001 {
		t.Fatalf("stamp = %+v, want source 30 and output 1001", stamp)
	}
	if stamp.Repaired || stamp.Discontinuity {
		t.Fatalf("stamp flags = %+v, want no repair", stamp)
	}
	state, _ := g.TrackState("track-a")
	if state.Remainder != 0 || state.LastOut != 1001 || state.Frames != 1 {
		t.Fatalf("state = %+v, want remainder 0 and output 1001", state)
	}
}

func TestSuccessiveFramesCarryRemainder(t *testing.T) {
	g := newNTSCGuard(t, baseGuardConfig())
	stamps, err := g.RescaleFrames("track-a", []int64{0, 1, 2, 3})
	if err != nil {
		t.Fatalf("RescaleFrames failed: %v", err)
	}
	want := []int64{0, 33, 66, 100}
	if len(stamps) != len(want) {
		t.Fatalf("stamps = %+v, want %d entries", stamps, len(want))
	}
	for i, out := range want {
		if stamps[i].Out != out {
			t.Fatalf("stamp %d output = %d, want %d", i, stamps[i].Out, out)
		}
		if stamps[i].Repaired {
			t.Fatalf("stamp %d was repaired, want plain conversion", i)
		}
	}
	state, _ := g.TrackState("track-a")
	if state.Remainder != 3 || state.LastSrc != 3 || state.LastOut != 100 || state.Frames != 4 {
		t.Fatalf("state = %+v, want remainder 3 and last output 100", state)
	}
}

func TestLongRunHasNoDrift(t *testing.T) {
	g := newNTSCGuard(t, baseGuardConfig())
	var last impl.FrameStamp
	for src := int64(0); src < 1000; src++ {
		stamp, err := g.Rescale("track-a", src)
		if err != nil {
			t.Fatalf("Rescale(%d) failed: %v", src, err)
		}
		last = stamp
	}
	if last.Out != 33333 {
		t.Fatalf("last output = %d, want 33333", last.Out)
	}
	if got := g.Stats().Frames; got != 1000 {
		t.Fatalf("frames = %d, want 1000", got)
	}
}

func TestRunMatchesSingleCalls(t *testing.T) {
	srcs := []int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	runGuard := newNTSCGuard(t, baseGuardConfig())
	runStamps, err := runGuard.RescaleFrames("track-a", srcs)
	if err != nil {
		t.Fatalf("RescaleFrames failed: %v", err)
	}
	singleGuard := newNTSCGuard(t, baseGuardConfig())
	singleStamps := make([]impl.FrameStamp, 0, len(srcs))
	for _, src := range srcs {
		stamp, err := singleGuard.Rescale("track-a", src)
		if err != nil {
			t.Fatalf("Rescale(%d) failed: %v", src, err)
		}
		singleStamps = append(singleStamps, stamp)
	}
	if !reflect.DeepEqual(runStamps, singleStamps) {
		t.Fatalf("run stamps = %+v, want %+v", runStamps, singleStamps)
	}
}

func TestTrackStateReportsRemainder(t *testing.T) {
	g := newNTSCGuard(t, baseGuardConfig())
	stamp, err := g.Rescale("track-a", 31)
	if err != nil {
		t.Fatalf("Rescale failed: %v", err)
	}
	if stamp.Out != 1034 {
		t.Fatalf("output = %d, want 1034", stamp.Out)
	}
	state, ok := g.TrackState("track-a")
	if !ok {
		t.Fatal("TrackState missed the track")
	}
	if state.Remainder != 11 {
		t.Fatalf("remainder = %d, want 11", state.Remainder)
	}
	if state.LastSrc != 31 || state.LastOut != 1034 || state.Frames != 1 {
		t.Fatalf("state = %+v, want last source 31 and output 1034", state)
	}
}

func TestRunFrameBudgetStopsRun(t *testing.T) {
	cfg := baseGuardConfig()
	cfg.MaxRunFrames = 3
	g := newNTSCGuard(t, cfg)
	stamps, err := g.RescaleFrames("track-a", []int64{0, 1, 2, 3, 4})
	if !errors.Is(err, impl.ErrRunBudget) {
		t.Fatalf("run error = %v, want ErrRunBudget", err)
	}
	if len(stamps) != 3 {
		t.Fatalf("stamps = %+v, want three entries", stamps)
	}
	stats := g.Stats()
	if stats.Frames != 3 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want three frames and one rejection", stats)
	}
	state, _ := g.TrackState("track-a")
	if state.Frames != 3 || state.LastSrc != 2 || state.LastOut != 66 {
		t.Fatalf("state after budget stop = %+v, want source 2 and output 66", state)
	}
}

func TestRejectedFrameDoesNotAdvanceState(t *testing.T) {
	cfg := baseGuardConfig()
	cfg.MaxRunFrames = 3
	g := newNTSCGuard(t, cfg)
	if _, err := g.RescaleFrames("track-a", []int64{0, 1, 2, 3, 4}); !errors.Is(err, impl.ErrRunBudget) {
		t.Fatalf("run error = %v, want ErrRunBudget", err)
	}
	stamp, err := g.Rescale("track-a", 3)
	if err != nil {
		t.Fatalf("Rescale(3) failed: %v", err)
	}
	if stamp.Out != 100 {
		t.Fatalf("output after rejected frame = %d, want 100", stamp.Out)
	}
	state, _ := g.TrackState("track-a")
	if state.Remainder != 3 || state.LastSrc != 3 || state.Frames != 4 {
		t.Fatalf("state = %+v, want remainder 3 and four frames", state)
	}
}

func TestForwardDiscontinuityResetsRemainder(t *testing.T) {
	g := newNTSCGuard(t, baseGuardConfig())
	first, err := g.Rescale("track-a", 100)
	if err != nil {
		t.Fatalf("Rescale(100) failed: %v", err)
	}
	if first.Out != 3336 {
		t.Fatalf("first output = %d, want 3336", first.Out)
	}
	second, err := g.Rescale("track-a", 100000)
	if err != nil {
		t.Fatalf("Rescale(100000) failed: %v", err)
	}
	if !second.Discontinuity {
		t.Fatalf("second stamp = %+v, want a discontinuity", second)
	}
	if second.Out != 3336666 {
		t.Fatalf("second output = %d, want 3336666", second.Out)
	}
	state, _ := g.TrackState("track-a")
	if state.Remainder != 0 || state.Discontinuities != 1 {
		t.Fatalf("state = %+v, want remainder 0 and one discontinuity", state)
	}
	if got := g.Stats().Discontinuities; got != 1 {
		t.Fatalf("stats discontinuities = %d, want 1", got)
	}
}

func TestResetTrackRestartsConversion(t *testing.T) {
	g := newNTSCGuard(t, baseGuardConfig())
	stamps, err := g.RescaleFrames("track-a", []int64{0, 1})
	if err != nil {
		t.Fatalf("RescaleFrames failed: %v", err)
	}
	if stamps[1].Out != 33 {
		t.Fatalf("second output = %d, want 33", stamps[1].Out)
	}
	if err := g.ResetTrack("track-a"); err != nil {
		t.Fatalf("ResetTrack failed: %v", err)
	}
	state, _ := g.TrackState("track-a")
	if state.Frames != 0 || state.Remainder != 0 || state.LastOut != 0 {
		t.Fatalf("state after reset = %+v, want all zero", state)
	}
	stamp, err := g.Rescale("track-a", 0)
	if err != nil {
		t.Fatalf("Rescale after reset failed: %v", err)
	}
	if stamp.Out != 0 {
		t.Fatalf("output after reset = %d, want 0", stamp.Out)
	}
	if err := g.ResetTrack("track-ghost"); !errors.Is(err, impl.ErrTrackNotFound) {
		t.Fatalf("unknown reset error = %v, want ErrTrackNotFound", err)
	}
}

func TestSnapshotRestorePreservesTracks(t *testing.T) {
	source := newNTSCGuard(t, baseGuardConfig())
	for src := int64(0); src < 5; src++ {
		if _, err := source.Rescale("track-a", src); err != nil {
			t.Fatalf("source Rescale(%d) failed: %v", src, err)
		}
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNTSCGuard(t, baseGuardConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	wantState, ok := source.TrackState("track-a")
	if !ok {
		t.Fatal("source lost the track")
	}
	gotState, ok := restored.TrackState("track-a")
	if !ok || !reflect.DeepEqual(gotState, wantState) {
		t.Fatalf("restored state = %+v/%v, want %+v", gotState, ok, wantState)
	}
	if !reflect.DeepEqual(restored.Tracks(), source.Tracks()) {
		t.Fatalf("restored tracks = %v, want %v", restored.Tracks(), source.Tracks())
	}
	for src := int64(5); src < 15; src++ {
		sourceStamp, err := source.Rescale("track-a", src)
		if err != nil {
			t.Fatalf("source Rescale(%d) failed: %v", src, err)
		}
		restoredStamp, err := restored.Rescale("track-a", src)
		if err != nil {
			t.Fatalf("restored Rescale(%d) failed: %v", src, err)
		}
		if sourceStamp != restoredStamp {
			t.Fatalf("stamp %d differs: %+v vs %+v", src, restoredStamp, sourceStamp)
		}
	}
	if restored.Stats() != source.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), source.Stats())
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newNTSCGuard(t, baseGuardConfig())
	if _, err := g.Rescale("track-a", 0); err != nil {
		t.Fatalf("Rescale failed: %v", err)
	}
	before, _ := g.TrackState("track-a")
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, _ := g.TrackState("track-a")
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("state after bad restore = %+v, want %+v", after, before)
	}
	stamp, err := g.Rescale("track-a", 1)
	if err != nil {
		t.Fatalf("Rescale after bad restore failed: %v", err)
	}
	if stamp.Out != 33 {
		t.Fatalf("output after bad restore = %d, want 33", stamp.Out)
	}
}

func TestStatsCountFramesAndRejections(t *testing.T) {
	cfg := baseGuardConfig()
	cfg.MaxRunFrames = 4
	g := newNTSCGuard(t, cfg)
	stamps, err := g.RescaleFrames("track-a", []int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9})
	if !errors.Is(err, impl.ErrRunBudget) {
		t.Fatalf("run error = %v, want ErrRunBudget", err)
	}
	if len(stamps) != 4 {
		t.Fatalf("stamps = %+v, want four entries", stamps)
	}
	stats := g.Stats()
	if stats.Tracks != 1 || stats.Frames != 4 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one track, four frames and one rejection", stats)
	}
	if stats.Repairs != 0 || stats.Discontinuities != 0 {
		t.Fatalf("stats = %+v, want no repairs and no discontinuities", stats)
	}
}
