package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-game-av-02"
)

func baseGridderConfig() impl.GridderConfig {
	return impl.GridderConfig{
		WindowSize:      4,
		FluxThreshold:   5,
		MinSpacing:      4,
		MaxOverlap:      2,
		MaxSlices:       4,
		MaxTotalOverlap: 10,
	}
}

func newGridder(t *testing.T, cfg impl.GridderConfig) *impl.SampleSliceGridder {
	t.Helper()
	g, err := impl.NewSampleSliceGridder(cfg)
	if err != nil {
		t.Fatalf("NewSampleSliceGridder(%+v) failed: %v", cfg, err)
	}
	return g
}

func scanAll(t *testing.T, g *impl.SampleSliceGridder) int {
	t.Helper()
	count := 0
	for {
		more, err := g.ScanWindow()
		if err != nil {
			t.Fatalf("ScanWindow failed after %d windows: %v", count, err)
		}
		if !more {
			return count
		}
		count++
	}
}

func twoBurstSamples() []int {
	return []int{0, 0, 0, 0, 1, 2, 3, 4, 5, 6, 7, 8, 0, 0, 0, 0}
}

func threeBurstSamples() []int {
	return []int{0, 0, 0, 0, 1, 1, 1, 1, 1, 2, 3, 4, 7, 8, 7, 8, 1, 1, 0, 0}
}

func TestNewSampleSliceGridderValidatesConfig(t *testing.T) {
	invalid := []impl.GridderConfig{
		{WindowSize: 0, FluxThreshold: 1, MinSpacing: 0, MaxOverlap: 0, MaxSlices: 1, MaxTotalOverlap: 0},
		{WindowSize: -2, FluxThreshold: 1, MinSpacing: 0, MaxOverlap: 0, MaxSlices: 1, MaxTotalOverlap: 0},
		{WindowSize: 4, FluxThreshold: -1, MinSpacing: 0, MaxOverlap: 0, MaxSlices: 1, MaxTotalOverlap: 0},
		{WindowSize: 4, FluxThreshold: 1, MinSpacing: -1, MaxOverlap: 0, MaxSlices: 1, MaxTotalOverlap: 0},
		{WindowSize: 4, FluxThreshold: 1, MinSpacing: 0, MaxOverlap: -1, MaxSlices: 1, MaxTotalOverlap: 0},
		{WindowSize: 4, FluxThreshold: 1, MinSpacing: 0, MaxOverlap: 0, MaxSlices: 0, MaxTotalOverlap: 0},
		{WindowSize: 4, FluxThreshold: 1, MinSpacing: 0, MaxOverlap: 0, MaxSlices: 1, MaxTotalOverlap: -1},
	}
	for _, cfg := range invalid {
		if _, err := impl.NewSampleSliceGridder(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("NewSampleSliceGridder(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	want := baseGridderConfig()
	g := newGridder(t, want)
	if got := g.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
}

func TestLoadRejectsEmptySamples(t *testing.T) {
	g := newGridder(t, baseGridderConfig())
	if err := g.Load(nil); !errors.Is(err, impl.ErrNoSamples) {
		t.Fatalf("nil load error = %v, want ErrNoSamples", err)
	}
	if err := g.Load([]int{}); !errors.Is(err, impl.ErrNoSamples) {
		t.Fatalf("empty load error = %v, want ErrNoSamples", err)
	}
	if err := g.Load([]int{1, 2, 3, 4}); err != nil {
		t.Fatalf("valid load failed: %v", err)
	}
	if got := g.WindowCursor(); got != 0 {
		t.Fatalf("cursor after load = %d, want 0", got)
	}
}

func TestScanWindowRequiresLoadedSamples(t *testing.T) {
	g := newGridder(t, baseGridderConfig())
	more, err := g.ScanWindow()
	if !errors.Is(err, impl.ErrNoSamples) {
		t.Fatalf("scan without samples error = %v, want ErrNoSamples", err)
	}
	if more {
		t.Fatal("scan without samples reported a window")
	}
}

func TestScanWindowStopsAtEnd(t *testing.T) {
	g := newGridder(t, baseGridderConfig())
	if err := g.Load(make([]int, 16)); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	for i := 0; i < 4; i++ {
		more, err := g.ScanWindow()
		if err != nil {
			t.Fatalf("window %d failed: %v", i, err)
		}
		if !more {
			t.Fatalf("window %d reported exhausted early", i)
		}
	}
	more, err := g.ScanWindow()
	if err != nil {
		t.Fatalf("scan past end failed: %v", err)
	}
	if more {
		t.Fatal("scan past end reported another window")
	}
	if got := g.WindowCursor(); got != 4 {
		t.Fatalf("cursor = %d, want 4", got)
	}
	if got := g.Stats().Windows; got != 4 {
		t.Fatalf("windows = %d, want 4", got)
	}
}

func TestCandidatesAreOrderedByFluxDescending(t *testing.T) {
	g := newGridder(t, baseGridderConfig())
	if err := g.Load(twoBurstSamples()); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	scanAll(t, g)
	candidates := g.Candidates()
	if len(candidates) != 2 {
		t.Fatalf("candidates = %+v, want two entries", candidates)
	}
	if candidates[0].Peak != 8 || candidates[0].Flux != 16 || candidates[0].Energy != 26 || candidates[0].Window != 2 {
		t.Fatalf("first candidate = %+v, want peak 8 with flux 16", candidates[0])
	}
	if candidates[1].Peak != 4 || candidates[1].Flux != 10 || candidates[1].Energy != 10 || candidates[1].Window != 1 {
		t.Fatalf("second candidate = %+v, want peak 4 with flux 10", candidates[1])
	}
}

func TestBuildGridKeepsSteadySignalWhole(t *testing.T) {
	g := newGridder(t, baseGridderConfig())
	samples := make([]int, 32)
	for i := range samples {
		samples[i] = 100
	}
	if err := g.Load(samples); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got := scanAll(t, g); got != 8 {
		t.Fatalf("scanned windows = %d, want 8", got)
	}
	if got := g.Candidates(); len(got) != 0 {
		t.Fatalf("candidates = %+v, want none", got)
	}
	grid, err := g.BuildGrid()
	if err != nil {
		t.Fatalf("BuildGrid failed: %v", err)
	}
	if grid.Total != 1 || len(grid.Slices) != 1 {
		t.Fatalf("grid = %+v, want one slice", grid)
	}
	slice := grid.Slices[0]
	if slice.Start != 0 || slice.End != 32 || slice.Peak != 0 || slice.Flux != 0 || slice.Overlap != 0 {
		t.Fatalf("steady slice = %+v, want the whole buffer", slice)
	}
	if grid.Dropped != 0 {
		t.Fatalf("dropped = %d, want 0", grid.Dropped)
	}
}

func TestMinimumSpacingKeepsEqualDistance(t *testing.T) {
	g := newGridder(t, baseGridderConfig())
	if err := g.Load(twoBurstSamples()); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	scanAll(t, g)
	grid, err := g.BuildGrid()
	if err != nil {
		t.Fatalf("BuildGrid failed: %v", err)
	}
	if grid.Total != 2 || len(grid.Slices) != 2 {
		t.Fatalf("grid = %+v, want two slices", grid)
	}
	if grid.Slices[0].Start != 4 || grid.Slices[0].End != 10 || grid.Slices[0].Overlap != 2 {
		t.Fatalf("first slice = %+v, want [4,10) with overlap 2", grid.Slices[0])
	}
	if grid.Slices[1].Start != 8 || grid.Slices[1].End != 16 || grid.Slices[1].Overlap != 0 {
		t.Fatalf("second slice = %+v, want [8,16) with no overlap", grid.Slices[1])
	}
	if grid.Dropped != 0 {
		t.Fatalf("dropped = %d, want 0", grid.Dropped)
	}
}

func TestSliceBudgetDropsLowestFluxCandidate(t *testing.T) {
	cfg := impl.GridderConfig{
		WindowSize:      4,
		FluxThreshold:   3,
		MinSpacing:      4,
		MaxOverlap:      0,
		MaxSlices:       2,
		MaxTotalOverlap: 10,
	}
	g := newGridder(t, cfg)
	if err := g.Load(threeBurstSamples()); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	scanAll(t, g)
	grid, err := g.BuildGrid()
	if err != nil {
		t.Fatalf("BuildGrid failed: %v", err)
	}
	if grid.Total != 2 || len(grid.Slices) != 2 {
		t.Fatalf("grid = %+v, want two slices", grid)
	}
	if grid.Slices[0].Start != 8 || grid.Slices[1].Start != 12 {
		t.Fatalf("slice starts = %d/%d, want 8/12", grid.Slices[0].Start, grid.Slices[1].Start)
	}
	if grid.Slices[1].End != 20 {
		t.Fatalf("last slice end = %d, want 20", grid.Slices[1].End)
	}
	if grid.Dropped != 1 {
		t.Fatalf("dropped = %d, want 1", grid.Dropped)
	}
	if got := g.Stats().Dropped; got != 1 {
		t.Fatalf("stats dropped = %d, want 1", got)
	}
}

func TestOverlapBudgetIsSharedAcrossSlices(t *testing.T) {
	cfg := impl.GridderConfig{
		WindowSize:      4,
		FluxThreshold:   3,
		MinSpacing:      4,
		MaxOverlap:      3,
		MaxSlices:       4,
		MaxTotalOverlap: 4,
	}
	g := newGridder(t, cfg)
	if err := g.Load(threeBurstSamples()); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	scanAll(t, g)
	grid, err := g.BuildGrid()
	if err != nil {
		t.Fatalf("BuildGrid failed: %v", err)
	}
	if grid.Total != 3 || len(grid.Slices) != 3 {
		t.Fatalf("grid = %+v, want three slices", grid)
	}
	wantOverlaps := []int{3, 1, 0}
	wantEnds := []int{11, 13, 20}
	for i, slice := range grid.Slices {
		if slice.Overlap != wantOverlaps[i] {
			t.Fatalf("slice %d overlap = %d, want %d", i, slice.Overlap, wantOverlaps[i])
		}
		if slice.End != wantEnds[i] {
			t.Fatalf("slice %d end = %d, want %d", i, slice.End, wantEnds[i])
		}
	}
	if got := g.Stats().Overlap; got != 4 {
		t.Fatalf("overlap samples = %d, want 4", got)
	}
}

func TestSliceSpansFromTransientToBufferEnd(t *testing.T) {
	g := newGridder(t, baseGridderConfig())
	if err := g.Load([]int{0, 0, 0, 0, 1, 2, 3, 4, 0, 0, 0, 0, 0, 0, 0, 0}); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	scanAll(t, g)
	grid, err := g.BuildGrid()
	if err != nil {
		t.Fatalf("BuildGrid failed: %v", err)
	}
	if grid.Total != 1 || len(grid.Slices) != 1 {
		t.Fatalf("grid = %+v, want one slice", grid)
	}
	slice := grid.Slices[0]
	if slice.Start != 4 || slice.End != 16 || slice.Peak != 4 || slice.Flux != 10 || slice.Overlap != 0 {
		t.Fatalf("slice = %+v, want [4,16) from the transient", slice)
	}
}

func TestResetClearsScanStateButKeepsSamples(t *testing.T) {
	g := newGridder(t, baseGridderConfig())
	if err := g.Load(twoBurstSamples()); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := g.ScanWindow(); err != nil {
			t.Fatalf("window %d failed: %v", i, err)
		}
	}
	if got := len(g.Candidates()); got != 1 {
		t.Fatalf("candidates before reset = %d, want 1", got)
	}
	if err := g.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if got := g.WindowCursor(); got != 0 {
		t.Fatalf("cursor after reset = %d, want 0", got)
	}
	if got := g.Candidates(); len(got) != 0 {
		t.Fatalf("candidates after reset = %+v, want none", got)
	}
	if got := g.Stats().Windows; got != 0 {
		t.Fatalf("windows after reset = %d, want 0", got)
	}
	if err := g.Reset(); err != nil {
		t.Fatalf("second reset failed: %v", err)
	}
	if got := scanAll(t, g); got != 4 {
		t.Fatalf("windows after second scan = %d, want 4", got)
	}
}

func TestSnapshotRestoreContinuesScanning(t *testing.T) {
	source := newGridder(t, baseGridderConfig())
	if err := source.Load(twoBurstSamples()); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	for i := 0; i < 2; i++ {
		if _, err := source.ScanWindow(); err != nil {
			t.Fatalf("source window %d failed: %v", i, err)
		}
	}
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGridder(t, baseGridderConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.WindowCursor() != source.WindowCursor() {
		t.Fatalf("restored cursor = %d, want %d", restored.WindowCursor(), source.WindowCursor())
	}
	if !reflect.DeepEqual(restored.Candidates(), source.Candidates()) {
		t.Fatalf("restored candidates = %+v, want %+v", restored.Candidates(), source.Candidates())
	}
	for {
		sourceMore, err := source.ScanWindow()
		if err != nil {
			t.Fatalf("source scan failed: %v", err)
		}
		restoredMore, err := restored.ScanWindow()
		if err != nil {
			t.Fatalf("restored scan failed: %v", err)
		}
		if sourceMore != restoredMore {
			t.Fatalf("scan mismatch: source %v restored %v", sourceMore, restoredMore)
		}
		if !sourceMore {
			break
		}
	}
	if !reflect.DeepEqual(restored.Candidates(), source.Candidates()) {
		t.Fatalf("candidates diverged after restore: %+v vs %+v", restored.Candidates(), source.Candidates())
	}
	sourceGrid, err := source.BuildGrid()
	if err != nil {
		t.Fatalf("source BuildGrid failed: %v", err)
	}
	restoredGrid, err := restored.BuildGrid()
	if err != nil {
		t.Fatalf("restored BuildGrid failed: %v", err)
	}
	if !reflect.DeepEqual(restoredGrid, sourceGrid) {
		t.Fatalf("grids differ: %+v vs %+v", restoredGrid, sourceGrid)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newGridder(t, baseGridderConfig())
	if err := g.Load(twoBurstSamples()); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if _, err := g.ScanWindow(); err != nil {
		t.Fatalf("ScanWindow failed: %v", err)
	}
	before := g.Candidates()
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := g.WindowCursor(); got != 1 {
		t.Fatalf("cursor after bad restore = %d, want 1", got)
	}
	if !reflect.DeepEqual(g.Candidates(), before) {
		t.Fatalf("candidates after bad restore = %+v, want %+v", g.Candidates(), before)
	}
}

func TestStatsReportWindowsCandidatesAndSlices(t *testing.T) {
	cfg := impl.GridderConfig{
		WindowSize:      4,
		FluxThreshold:   3,
		MinSpacing:      4,
		MaxOverlap:      2,
		MaxSlices:       4,
		MaxTotalOverlap: 10,
	}
	g := newGridder(t, cfg)
	if err := g.Load(threeBurstSamples()); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if got := scanAll(t, g); got != 5 {
		t.Fatalf("windows = %d, want 5", got)
	}
	if _, err := g.BuildGrid(); err != nil {
		t.Fatalf("BuildGrid failed: %v", err)
	}
	stats := g.Stats()
	if stats.Windows != 5 || stats.Candidates != 3 || stats.Slices != 3 || stats.Dropped != 0 || stats.Overlap != 4 {
		t.Fatalf("stats = %+v, want 5 windows, 3 candidates, 3 slices and 4 overlap samples", stats)
	}
}

func TestGridAndCandidatesAreDeterministic(t *testing.T) {
	run := func() ([]impl.Candidate, impl.SliceGrid) {
		g := newGridder(t, baseGridderConfig())
		if err := g.Load(twoBurstSamples()); err != nil {
			t.Fatalf("Load failed: %v", err)
		}
		scanAll(t, g)
		grid, err := g.BuildGrid()
		if err != nil {
			t.Fatalf("BuildGrid failed: %v", err)
		}
		return g.Candidates(), grid
	}
	firstCandidates, firstGrid := run()
	secondCandidates, secondGrid := run()
	if !reflect.DeepEqual(firstCandidates, secondCandidates) {
		t.Fatalf("candidates differ: %+v vs %+v", firstCandidates, secondCandidates)
	}
	if !reflect.DeepEqual(firstGrid, secondGrid) {
		t.Fatalf("grids differ: %+v vs %+v", firstGrid, secondGrid)
	}
}
