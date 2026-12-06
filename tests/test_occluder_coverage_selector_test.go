package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-game-render-07"
)

func coverageConfig() impl.CoverageConfig {
	return impl.CoverageConfig{
		GridWidth:           8,
		GridHeight:          8,
		MaxRasterCost:       100,
		MaxSelected:         10,
		MinNewCells:         1,
		ProjectionThreshold: 0.5,
	}
}

func newCoverage(cfg impl.CoverageConfig) *impl.OccluderCoverageSelector {
	return impl.NewOccluderCoverageSelector(cfg)
}

func cellRange(start, count int) []int {
	cells := make([]int, 0, count)
	for i := 0; i < count; i++ {
		cells = append(cells, start+i)
	}
	return cells
}

func mustRegister(t *testing.T, s *impl.OccluderCoverageSelector, id int, cells []int, cost int) {
	t.Helper()
	if err := s.RegisterOccluder(id, cells, cost); err != nil {
		t.Fatalf("RegisterOccluder(%d, %v, %d) failed: %v", id, cells, cost, err)
	}
}

func mustSelect(t *testing.T, s *impl.OccluderCoverageSelector) impl.CoverageSelection {
	t.Helper()
	sel, err := s.Select()
	if err != nil {
		t.Fatalf("Select failed: %v", err)
	}
	return sel
}

func TestRegisterOccluderValidates(t *testing.T) {
	s := newCoverage(coverageConfig())
	if err := s.RegisterOccluder(0, []int{0}, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero id error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterOccluder(1, nil, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty cell set error = %v, want ErrInvalidRequest", err)
	}
	if err := s.RegisterOccluder(1, []int{-1}, 1); !errors.Is(err, impl.ErrCellOutOfRange) {
		t.Fatalf("negative cell error = %v, want ErrCellOutOfRange", err)
	}
	if err := s.RegisterOccluder(1, []int{64}, 1); !errors.Is(err, impl.ErrCellOutOfRange) {
		t.Fatalf("cell at grid size error = %v, want ErrCellOutOfRange", err)
	}
	if err := s.RegisterOccluder(1, []int{0}, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero cost error = %v, want ErrInvalidRequest", err)
	}
	mustRegister(t, s, 1, []int{0}, 1)
	if err := s.RegisterOccluder(1, []int{1}, 1); !errors.Is(err, impl.ErrOccluderExists) {
		t.Fatalf("duplicate id error = %v, want ErrOccluderExists", err)
	}
	if got := s.Stats().Candidates; got != 1 {
		t.Fatalf("candidates = %d, want 1", got)
	}
}

func TestRegisterDeduplicatesCells(t *testing.T) {
	s := newCoverage(coverageConfig())
	mustRegister(t, s, 1, []int{0, 0, 1, 2, 2}, 1)
	sel := mustSelect(t, s)
	if !reflect.DeepEqual(sel.Selected, []int{1}) {
		t.Fatalf("selection = %v, want [1]", sel.Selected)
	}
	if got := s.Occupied(); !reflect.DeepEqual(got, []int{0, 1, 2}) {
		t.Fatalf("occupied cells = %v, want [0 1 2]", got)
	}
	if sel.CoveredCells != 3 {
		t.Fatalf("covered cells = %d, want 3", sel.CoveredCells)
	}
}

func TestRegisterRejectsUnknownUpdates(t *testing.T) {
	s := newCoverage(coverageConfig())
	mustRegister(t, s, 1, []int{0}, 1)
	if err := s.RegisterOccluder(1, []int{1}, 1); !errors.Is(err, impl.ErrOccluderExists) {
		t.Fatalf("duplicate id error = %v, want ErrOccluderExists", err)
	}
	if err := s.MoveOccluder(9, []int{0}); !errors.Is(err, impl.ErrOccluderMissing) {
		t.Fatalf("move unknown id error = %v, want ErrOccluderMissing", err)
	}
	if err := s.MoveOccluder(1, []int{64}); !errors.Is(err, impl.ErrCellOutOfRange) {
		t.Fatalf("move out of range error = %v, want ErrCellOutOfRange", err)
	}
	if err := s.RemoveOccluder(9); !errors.Is(err, impl.ErrOccluderMissing) {
		t.Fatalf("remove unknown id error = %v, want ErrOccluderMissing", err)
	}
	if got := s.Stats().Candidates; got != 1 {
		t.Fatalf("candidates after rejected updates = %d, want 1", got)
	}
}

func TestSelectionPrefersHigherCoverageDensity(t *testing.T) {
	s := newCoverage(coverageConfig())
	mustRegister(t, s, 1, cellRange(0, 4), 2)
	mustRegister(t, s, 2, cellRange(4, 4), 1)
	mustRegister(t, s, 3, cellRange(8, 3), 1)
	sel := mustSelect(t, s)
	if !reflect.DeepEqual(sel.Selected, []int{2, 3, 1}) {
		t.Fatalf("selected = %v, want [2 3 1]", sel.Selected)
	}
	if sel.RasterCost != 4 {
		t.Fatalf("raster cost = %d, want 4", sel.RasterCost)
	}
	if sel.CoveredCells != 11 {
		t.Fatalf("covered cells = %d, want 11", sel.CoveredCells)
	}
	if got := s.Selected(); !reflect.DeepEqual(got, []int{2, 3, 1}) {
		t.Fatalf("Selected = %v, want [2 3 1]", got)
	}
}

func TestSelectionHonoursRasterBudget(t *testing.T) {
	cfg := coverageConfig()
	cfg.MaxRasterCost = 2
	s := newCoverage(cfg)
	mustRegister(t, s, 1, cellRange(0, 4), 1)
	mustRegister(t, s, 2, cellRange(4, 3), 1)
	mustRegister(t, s, 3, cellRange(7, 2), 1)
	sel := mustSelect(t, s)
	if !reflect.DeepEqual(sel.Selected, []int{1, 2}) {
		t.Fatalf("selected = %v, want [1 2]", sel.Selected)
	}
	if sel.RasterCost != 2 {
		t.Fatalf("raster cost = %d, want 2", sel.RasterCost)
	}
	if got := s.Stats().RasterCostUsed; got != 2 {
		t.Fatalf("stats raster cost = %d, want 2", got)
	}
}

func TestSelectionHonoursMaxSelected(t *testing.T) {
	cfg := coverageConfig()
	cfg.MaxSelected = 1
	s := newCoverage(cfg)
	mustRegister(t, s, 1, cellRange(0, 4), 1)
	mustRegister(t, s, 2, cellRange(4, 3), 1)
	mustRegister(t, s, 3, cellRange(7, 2), 1)
	sel := mustSelect(t, s)
	if !reflect.DeepEqual(sel.Selected, []int{1}) {
		t.Fatalf("selected = %v, want [1]", sel.Selected)
	}
	if got := s.Stats().Selected; got != 1 {
		t.Fatalf("stats selected = %d, want 1", got)
	}
}

func TestSelectionStopsBelowMinimumNewCells(t *testing.T) {
	cfg := coverageConfig()
	cfg.MinNewCells = 3
	s := newCoverage(cfg)
	mustRegister(t, s, 1, cellRange(0, 5), 1)
	mustRegister(t, s, 2, cellRange(5, 2), 1)
	sel := mustSelect(t, s)
	if !reflect.DeepEqual(sel.Selected, []int{1}) {
		t.Fatalf("selected = %v, want [1]", sel.Selected)
	}
	if got := s.IsSelected(2); got {
		t.Fatal("candidate below the new cell threshold was selected")
	}
	if got := s.Stats().Selected; got != 1 {
		t.Fatalf("stats selected = %d, want 1", got)
	}
}

func TestSelectWithoutCandidates(t *testing.T) {
	s := newCoverage(coverageConfig())
	sel := mustSelect(t, s)
	if len(sel.Selected) != 0 || sel.RasterCost != 0 || sel.CoveredCells != 0 {
		t.Fatalf("empty selection = %+v, want zero values", sel)
	}
	if len(s.Selected()) != 0 || len(s.Occupied()) != 0 {
		t.Fatalf("empty selector lists = %v/%v, want empty", s.Selected(), s.Occupied())
	}
}

func TestOccupiedMaskMatchesSelectedUnion(t *testing.T) {
	s := newCoverage(coverageConfig())
	mustRegister(t, s, 1, []int{0, 1, 2}, 1)
	mustRegister(t, s, 2, []int{2, 3}, 1)
	sel := mustSelect(t, s)
	if !reflect.DeepEqual(sel.Selected, []int{1, 2}) {
		t.Fatalf("selected = %v, want [1 2]", sel.Selected)
	}
	if got := s.Occupied(); !reflect.DeepEqual(got, []int{0, 1, 2, 3}) {
		t.Fatalf("occupied cells = %v, want [0 1 2 3]", got)
	}
	if got := s.Stats().OccupiedCells; got != 4 {
		t.Fatalf("stats occupied cells = %d, want 4", got)
	}
}

func TestIsSelectedReflectsCommittedSelection(t *testing.T) {
	cfg := coverageConfig()
	cfg.MaxSelected = 2
	s := newCoverage(cfg)
	mustRegister(t, s, 1, cellRange(0, 4), 1)
	mustRegister(t, s, 2, cellRange(4, 3), 1)
	mustRegister(t, s, 3, cellRange(7, 2), 1)
	sel := mustSelect(t, s)
	if !reflect.DeepEqual(sel.Selected, []int{1, 2}) {
		t.Fatalf("selected = %v, want [1 2]", sel.Selected)
	}
	if !s.IsSelected(1) || !s.IsSelected(2) {
		t.Fatalf("IsSelected rejected committed ids, selection = %v", s.Selected())
	}
	if s.IsSelected(3) {
		t.Fatal("IsSelected accepted an unselected occluder")
	}
}

func TestProjectionBeyondThresholdRebuilds(t *testing.T) {
	s := newCoverage(coverageConfig())
	if _, err := s.SetProjection(0); err != nil {
		t.Fatalf("initial SetProjection failed: %v", err)
	}
	mustRegister(t, s, 1, cellRange(0, 4), 1)
	mustSelect(t, s)
	rebuilt, err := s.SetProjection(1)
	if err != nil {
		t.Fatalf("SetProjection(1) failed: %v", err)
	}
	if !rebuilt {
		t.Fatal("projection change beyond the threshold did not force a rebuild")
	}
	sel := mustSelect(t, s)
	if !sel.Rebuilt {
		t.Fatal("selection after a forced rebuild was not marked as rebuilt")
	}
}

func TestStatsReportsCounts(t *testing.T) {
	cfg := coverageConfig()
	cfg.MaxSelected = 2
	s := newCoverage(cfg)
	mustRegister(t, s, 1, []int{0, 1, 2}, 1)
	mustRegister(t, s, 2, []int{2, 3}, 1)
	mustRegister(t, s, 3, []int{4, 5}, 1)
	mustSelect(t, s)
	stats := s.Stats()
	if stats.Candidates != 3 {
		t.Fatalf("candidates = %d, want 3", stats.Candidates)
	}
	if stats.Selected != 2 {
		t.Fatalf("selected = %d, want 2", stats.Selected)
	}
	if stats.OccupiedCells != 5 {
		t.Fatalf("occupied cells = %d, want 5", stats.OccupiedCells)
	}
	if stats.RasterCostUsed != 2 {
		t.Fatalf("raster cost used = %d, want 2", stats.RasterCostUsed)
	}
}

func TestSelectionCommitsMaskAndSelectionTogether(t *testing.T) {
	cfg := coverageConfig()
	cfg.MaxRasterCost = 2
	s := newCoverage(cfg)
	mustRegister(t, s, 1, cellRange(0, 4), 1)
	mustRegister(t, s, 2, cellRange(4, 3), 1)
	mustRegister(t, s, 3, cellRange(7, 2), 1)
	sel := mustSelect(t, s)
	if !reflect.DeepEqual(sel.Selected, []int{1, 2}) {
		t.Fatalf("selected = %v, want [1 2]", sel.Selected)
	}
	occupied := s.Occupied()
	if len(occupied) != 7 {
		t.Fatalf("occupied cells = %v, want seven cells", occupied)
	}
	for _, cell := range occupied {
		if cell == 7 || cell == 8 {
			t.Fatalf("occupied mask contains cell %d of the unselected candidate", cell)
		}
	}
}

func TestSnapshotRestorePreservesSelection(t *testing.T) {
	s := newCoverage(coverageConfig())
	mustRegister(t, s, 1, cellRange(0, 4), 2)
	mustRegister(t, s, 2, cellRange(4, 4), 1)
	mustRegister(t, s, 3, cellRange(8, 3), 1)
	mustSelect(t, s)
	selectedBefore := append([]int(nil), s.Selected()...)
	occupiedBefore := append([]int(nil), s.Occupied()...)
	statsBefore := s.Stats()
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCoverage(coverageConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Selected(), selectedBefore) {
		t.Fatalf("restored selection = %v, want %v", restored.Selected(), selectedBefore)
	}
	if !reflect.DeepEqual(restored.Occupied(), occupiedBefore) {
		t.Fatalf("restored occupied cells = %v, want %v", restored.Occupied(), occupiedBefore)
	}
	if got := restored.Stats(); got != statsBefore {
		t.Fatalf("restored stats = %+v, want %+v", got, statsBefore)
	}
	again := mustSelect(t, restored)
	if !reflect.DeepEqual(again.Selected, selectedBefore) {
		t.Fatalf("selection after restore = %v, want %v", again.Selected, selectedBefore)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := newCoverage(coverageConfig())
	mustRegister(t, s, 1, cellRange(0, 4), 1)
	mustRegister(t, s, 2, cellRange(4, 4), 1)
	mustSelect(t, s)
	before := append([]int(nil), s.Selected()...)
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(s.Selected(), before) {
		t.Fatalf("selection after bad restore = %v, want %v", s.Selected(), before)
	}
	if got := s.Stats().Candidates; got != 2 {
		t.Fatalf("candidates after bad restore = %d, want 2", got)
	}
}
