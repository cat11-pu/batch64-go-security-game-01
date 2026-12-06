package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch64-go-game-render-06"
)

func dofConfig() impl.DepthOfFieldConfig {
	return impl.DepthOfFieldConfig{
		FocusDistance:     10,
		FocusTolerance:    0.5,
		Aperture:          2,
		NearMaxRadius:     6,
		FarMaxRadius:      4,
		TileWidth:         2,
		TileHeight:        2,
		MaxPixelsPerFrame: 100,
		MaxTapsPerTile:    9,
		RadiusBreaks:      []float64{1, 3, 5},
		TapCounts:         []int{1, 3, 5, 9},
	}
}

func newDoF(cfg impl.DepthOfFieldConfig) *impl.DepthOfFieldPlanner {
	return impl.NewDepthOfFieldPlanner(cfg)
}

func mustBeginDoF(t *testing.T, p *impl.DepthOfFieldPlanner, frameID, width, height int) {
	t.Helper()
	if err := p.BeginFrame(frameID, width, height); err != nil {
		t.Fatalf("BeginFrame(%d, %d, %d) failed: %v", frameID, width, height, err)
	}
}

func mustDepth(t *testing.T, p *impl.DepthOfFieldPlanner, x, y int, depth float64) {
	t.Helper()
	if err := p.SetDepth(x, y, depth); err != nil {
		t.Fatalf("SetDepth(%d, %d, %v) failed: %v", x, y, depth, err)
	}
}

func mustConvertDoF(t *testing.T, p *impl.DepthOfFieldPlanner) int {
	t.Helper()
	n, err := p.ConvertPending()
	if err != nil {
		t.Fatalf("ConvertPending failed: %v", err)
	}
	return n
}

func mustRadius(t *testing.T, p *impl.DepthOfFieldPlanner, x, y int) impl.PixelCoC {
	t.Helper()
	coc, err := p.RadiusAt(x, y)
	if err != nil {
		t.Fatalf("RadiusAt(%d, %d) failed: %v", x, y, err)
	}
	return coc
}

func mustTile(t *testing.T, p *impl.DepthOfFieldPlanner, tileX, tileY int) impl.TilePlan {
	t.Helper()
	plan, err := p.TilePlanAt(tileX, tileY)
	if err != nil {
		t.Fatalf("TilePlanAt(%d, %d) failed: %v", tileX, tileY, err)
	}
	return plan
}

func fillDepths(t *testing.T, p *impl.DepthOfFieldPlanner, width, height int, depth float64) {
	t.Helper()
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			mustDepth(t, p, x, y, depth)
		}
	}
}

func TestBeginFrameValidatesConfiguration(t *testing.T) {
	bad := dofConfig()
	bad.TileWidth = 0
	if err := newDoF(bad).BeginFrame(1, 4, 4); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero tile width error = %v, want ErrInvalidConfig", err)
	}
	bad = dofConfig()
	bad.TapCounts = []int{1, 3, 5}
	if err := newDoF(bad).BeginFrame(1, 4, 4); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("mismatched tap count error = %v, want ErrInvalidConfig", err)
	}
	p := newDoF(dofConfig())
	if err := p.BeginFrame(1, 0, 4); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero width error = %v, want ErrInvalidRequest", err)
	}
	mustBeginDoF(t, p, 1, 4, 4)
	if p.FrameID() != 1 {
		t.Fatalf("FrameID = %d, want 1", p.FrameID())
	}
}

func TestFocusToleranceBandClearsRadius(t *testing.T) {
	p := newDoF(dofConfig())
	mustBeginDoF(t, p, 1, 4, 4)
	mustDepth(t, p, 0, 0, 10.25)
	mustDepth(t, p, 1, 0, 12)
	if got := mustConvertDoF(t, p); got != 2 {
		t.Fatalf("converted pixels = %d, want 2", got)
	}
	inside := mustRadius(t, p, 0, 0)
	if inside.Radius != 0 {
		t.Fatalf("radius inside tolerance = %v, want 0", inside.Radius)
	}
	if inside.Clipped {
		t.Fatalf("inside tolerance marker = %+v, want no clip marker", inside)
	}
	outside := mustRadius(t, p, 1, 0)
	if outside.Radius <= 0 {
		t.Fatalf("radius beyond focus = %v, want a positive far radius", outside.Radius)
	}
}

func TestRadiusSignFollowsDepthSide(t *testing.T) {
	p := newDoF(dofConfig())
	mustBeginDoF(t, p, 1, 4, 4)
	mustDepth(t, p, 0, 0, 4)
	mustDepth(t, p, 1, 0, 20)
	if got := mustConvertDoF(t, p); got != 2 {
		t.Fatalf("converted pixels = %d, want 2", got)
	}
	near := mustRadius(t, p, 0, 0)
	if near.Radius >= 0 {
		t.Fatalf("near radius = %v, want a negative radius", near.Radius)
	}
	far := mustRadius(t, p, 1, 0)
	if far.Radius <= 0 {
		t.Fatalf("far radius = %v, want a positive radius", far.Radius)
	}
}

func TestNearRadiusClampsAtNearLimit(t *testing.T) {
	cfg := dofConfig()
	cfg.Aperture = 20
	p := newDoF(cfg)
	mustBeginDoF(t, p, 1, 4, 4)
	mustDepth(t, p, 0, 0, 1)
	if got := mustConvertDoF(t, p); got != 1 {
		t.Fatalf("converted pixels = %d, want 1", got)
	}
	near := mustRadius(t, p, 0, 0)
	if near.Radius != -cfg.NearMaxRadius {
		t.Fatalf("clamped near radius = %v, want %v", near.Radius, -cfg.NearMaxRadius)
	}
	if !near.Clipped {
		t.Fatalf("near clip marker = %+v, want a clip marker", near)
	}
}

func TestFarRadiusClampsAtFarLimit(t *testing.T) {
	cfg := dofConfig()
	cfg.Aperture = 20
	p := newDoF(cfg)
	mustBeginDoF(t, p, 1, 4, 4)
	mustDepth(t, p, 0, 0, 30)
	if got := mustConvertDoF(t, p); got != 1 {
		t.Fatalf("converted pixels = %d, want 1", got)
	}
	far := mustRadius(t, p, 0, 0)
	if far.Radius != cfg.FarMaxRadius {
		t.Fatalf("clamped far radius = %v, want %v", far.Radius, cfg.FarMaxRadius)
	}
	if !far.Clipped {
		t.Fatalf("far clip marker = %+v, want a clip marker", far)
	}
}

func TestSetDepthValidatesPixelAndDepth(t *testing.T) {
	p := newDoF(dofConfig())
	mustBeginDoF(t, p, 1, 4, 4)
	if err := p.SetDepth(-1, 0, 12); !errors.Is(err, impl.ErrPixelOutOfRange) {
		t.Fatalf("negative x error = %v, want ErrPixelOutOfRange", err)
	}
	if err := p.SetDepth(0, 4, 12); !errors.Is(err, impl.ErrPixelOutOfRange) {
		t.Fatalf("y at height error = %v, want ErrPixelOutOfRange", err)
	}
	if err := p.SetDepth(0, 0, 0); !errors.Is(err, impl.ErrInvalidDepth) {
		t.Fatalf("zero depth error = %v, want ErrInvalidDepth", err)
	}
	if err := p.SetDepth(0, 0, math.NaN()); !errors.Is(err, impl.ErrInvalidDepth) {
		t.Fatalf("NaN depth error = %v, want ErrInvalidDepth", err)
	}
	if got := p.PendingDepthCount(); got != 0 {
		t.Fatalf("pending depths after rejected sets = %d, want 0", got)
	}
	mustDepth(t, p, 0, 0, 12)
	if got := p.PendingDepthCount(); got != 1 {
		t.Fatalf("pending depths = %d, want 1", got)
	}
}

func TestConvertPendingHonoursPixelBudget(t *testing.T) {
	cfg := dofConfig()
	cfg.MaxPixelsPerFrame = 3
	p := newDoF(cfg)
	mustBeginDoF(t, p, 1, 4, 4)
	fillDepths(t, p, 4, 4, 12)
	if got := mustConvertDoF(t, p); got != 3 {
		t.Fatalf("first conversion = %d pixels, want 3", got)
	}
	if got := p.PendingDepthCount(); got != 13 {
		t.Fatalf("pending after first conversion = %d, want 13", got)
	}
	total := 3
	for i := 0; i < 8; i++ {
		n := mustConvertDoF(t, p)
		total += n
		if p.PendingDepthCount() == 0 {
			break
		}
	}
	if total != 16 {
		t.Fatalf("converted pixels over frame = %d, want 16", total)
	}
	if got := mustConvertDoF(t, p); got != 0 {
		t.Fatalf("conversion beyond budget = %d pixels, want 0", got)
	}
	if !p.Stats().BudgetExhausted {
		t.Fatal("stats do not report an exhausted pixel budget")
	}
}

func TestRadiusAtRequiresConvertedDepth(t *testing.T) {
	p := newDoF(dofConfig())
	mustBeginDoF(t, p, 1, 2, 2)
	if _, err := p.RadiusAt(0, 0); !errors.Is(err, impl.ErrDepthMissing) {
		t.Fatalf("radius without depth error = %v, want ErrDepthMissing", err)
	}
	mustDepth(t, p, 0, 0, 12)
	if _, err := p.RadiusAt(0, 0); !errors.Is(err, impl.ErrDepthNotConverted) {
		t.Fatalf("radius before conversion error = %v, want ErrDepthNotConverted", err)
	}
	if got := mustConvertDoF(t, p); got != 1 {
		t.Fatalf("converted pixels = %d, want 1", got)
	}
	if coc := mustRadius(t, p, 0, 0); coc.Depth != 12 {
		t.Fatalf("radius depth = %v, want 12", coc.Depth)
	}
}

func TestTilePlansAggregateMaxRadius(t *testing.T) {
	p := newDoF(dofConfig())
	mustBeginDoF(t, p, 1, 4, 4)
	mustDepth(t, p, 0, 0, 8)
	mustDepth(t, p, 1, 0, 20)
	mustDepth(t, p, 0, 1, 12)
	mustDepth(t, p, 1, 1, 11)
	if got := mustConvertDoF(t, p); got != 4 {
		t.Fatalf("converted pixels = %d, want 4", got)
	}
	plans, err := p.BuildTilePlans()
	if err != nil {
		t.Fatalf("BuildTilePlans failed: %v", err)
	}
	if len(plans) != 4 {
		t.Fatalf("tile plan count = %d, want 4", len(plans))
	}
	plan := mustTile(t, p, 0, 0)
	if plan.MaxRadius != 2 {
		t.Fatalf("tile max radius = %v, want 2", plan.MaxRadius)
	}
	if plan.Taps != 3 {
		t.Fatalf("tile taps = %d, want 3", plan.Taps)
	}
	empty := mustTile(t, p, 1, 0)
	if empty.MaxRadius != 0 || empty.Taps != 1 {
		t.Fatalf("empty tile plan = %+v, want zero radius and one tap", empty)
	}
}

func TestTileTapsFollowRadiusBreaks(t *testing.T) {
	cfg := dofConfig()
	cfg.NearMaxRadius = 100
	cfg.FarMaxRadius = 100
	p := newDoF(cfg)
	mustBeginDoF(t, p, 1, 4, 4)
	fillDepths(t, p, 4, 4, 11)
	mustDepth(t, p, 0, 0, 15)
	mustDepth(t, p, 2, 0, 25)
	mustDepth(t, p, 0, 2, 35)
	mustDepth(t, p, 2, 2, 45)
	if got := mustConvertDoF(t, p); got != 16 {
		t.Fatalf("converted pixels = %d, want 16", got)
	}
	if _, err := p.BuildTilePlans(); err != nil {
		t.Fatalf("BuildTilePlans failed: %v", err)
	}
	cases := []struct {
		tileX, tileY int
		wantTaps     int
		wantRadius   float64
	}{
		{0, 0, 1, 1},
		{1, 0, 3, 3},
		{0, 1, 5, 5},
		{1, 1, 9, 7},
	}
	for _, tc := range cases {
		plan := mustTile(t, p, tc.tileX, tc.tileY)
		if plan.MaxRadius != tc.wantRadius {
			t.Fatalf("tile (%d,%d) max radius = %v, want %v", tc.tileX, tc.tileY, plan.MaxRadius, tc.wantRadius)
		}
		if plan.Taps != tc.wantTaps {
			t.Fatalf("tile (%d,%d) taps = %d, want %d", tc.tileX, tc.tileY, plan.Taps, tc.wantTaps)
		}
		if plan.Fallback {
			t.Fatalf("tile (%d,%d) fell back without a tap limit", tc.tileX, tc.tileY)
		}
	}
}

func TestTapBudgetFallsBackToPreviousInterval(t *testing.T) {
	cfg := dofConfig()
	cfg.MaxTapsPerTile = 5
	cfg.NearMaxRadius = 100
	cfg.FarMaxRadius = 100
	p := newDoF(cfg)
	mustBeginDoF(t, p, 1, 4, 4)
	fillDepths(t, p, 4, 4, 11)
	mustDepth(t, p, 0, 0, 45)
	if got := mustConvertDoF(t, p); got != 16 {
		t.Fatalf("converted pixels = %d, want 16", got)
	}
	if _, err := p.BuildTilePlans(); err != nil {
		t.Fatalf("BuildTilePlans failed: %v", err)
	}
	plan := mustTile(t, p, 0, 0)
	if plan.Taps != 5 {
		t.Fatalf("fallback taps = %d, want 5", plan.Taps)
	}
	if !plan.Fallback {
		t.Fatal("fallback tile was not marked")
	}
	if got := p.Stats().FallbackTiles; got != 1 {
		t.Fatalf("stats fallback tiles = %d, want 1", got)
	}
}

func TestTileQueriesRequireBuiltPlans(t *testing.T) {
	p := newDoF(dofConfig())
	mustBeginDoF(t, p, 1, 4, 4)
	if _, err := p.TilePlanAt(0, 0); !errors.Is(err, impl.ErrTileNotBuilt) {
		t.Fatalf("query before build error = %v, want ErrTileNotBuilt", err)
	}
	fillDepths(t, p, 4, 4, 12)
	if got := mustConvertDoF(t, p); got != 16 {
		t.Fatalf("converted pixels = %d, want 16", got)
	}
	if _, err := p.BuildTilePlans(); err != nil {
		t.Fatalf("BuildTilePlans failed: %v", err)
	}
	if _, err := p.TilePlanAt(2, 0); !errors.Is(err, impl.ErrTileOutOfRange) {
		t.Fatalf("tile x at grid width error = %v, want ErrTileOutOfRange", err)
	}
	if _, err := p.TilePlanAt(0, -1); !errors.Is(err, impl.ErrTileOutOfRange) {
		t.Fatalf("negative tile y error = %v, want ErrTileOutOfRange", err)
	}
}

func TestStatsAndFrameReset(t *testing.T) {
	p := newDoF(dofConfig())
	mustBeginDoF(t, p, 1, 4, 4)
	mustDepth(t, p, 0, 0, 12)
	mustDepth(t, p, 1, 0, 20)
	mustDepth(t, p, 0, 1, 8)
	mustDepth(t, p, 1, 1, 11)
	if got := mustConvertDoF(t, p); got != 4 {
		t.Fatalf("converted pixels = %d, want 4", got)
	}
	if _, err := p.BuildTilePlans(); err != nil {
		t.Fatalf("BuildTilePlans failed: %v", err)
	}
	stats := p.Stats()
	if stats.FrameID != 1 || stats.PixelsSet != 4 || stats.PixelsConverted != 4 {
		t.Fatalf("stats = %+v, want frame 1 with four set and converted pixels", stats)
	}
	if stats.PendingDepths != 0 || stats.Tiles != 4 {
		t.Fatalf("stats = %+v, want no pending depths and four tiles", stats)
	}
	mustBeginDoF(t, p, 2, 4, 4)
	stats = p.Stats()
	if p.FrameID() != 2 || stats.PixelsSet != 0 || stats.PendingDepths != 0 || stats.Tiles != 0 {
		t.Fatalf("stats after new frame = %+v with frame %d, want a clean frame 2", stats, p.FrameID())
	}
}

func TestSnapshotRestoreContinuesConversion(t *testing.T) {
	cfg := dofConfig()
	cfg.MaxPixelsPerFrame = 3
	p := newDoF(cfg)
	mustBeginDoF(t, p, 1, 4, 4)
	fillDepths(t, p, 4, 4, 12)
	if got := mustConvertDoF(t, p); got != 3 {
		t.Fatalf("first conversion = %d pixels, want 3", got)
	}
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newDoF(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.FrameID() != 1 || restored.PendingDepthCount() != 13 {
		t.Fatalf("restored frame = %d with %d pending, want frame 1 with 13", restored.FrameID(), restored.PendingDepthCount())
	}
	total := 0
	for i := 0; i < 8; i++ {
		n := mustConvertDoF(t, restored)
		total += n
		if restored.PendingDepthCount() == 0 {
			break
		}
	}
	if total != 13 {
		t.Fatalf("converted after restore = %d pixels, want 13", total)
	}
	fresh := newDoF(cfg)
	mustBeginDoF(t, fresh, 1, 4, 4)
	fillDepths(t, fresh, 4, 4, 12)
	for i := 0; i < 8 && fresh.PendingDepthCount() > 0; i++ {
		mustConvertDoF(t, fresh)
	}
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			got := mustRadius(t, restored, x, y)
			want := mustRadius(t, fresh, x, y)
			if got.Radius != want.Radius {
				t.Fatalf("radius at (%d,%d) = %v, want %v", x, y, got.Radius, want.Radius)
			}
		}
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	cfg := dofConfig()
	cfg.MaxPixelsPerFrame = 3
	p := newDoF(cfg)
	mustBeginDoF(t, p, 1, 4, 4)
	fillDepths(t, p, 4, 4, 12)
	if got := mustConvertDoF(t, p); got != 3 {
		t.Fatalf("first conversion = %d pixels, want 3", got)
	}
	before := mustRadius(t, p, 0, 0)
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if p.FrameID() != 1 || p.PendingDepthCount() != 13 {
		t.Fatalf("state after bad restore = frame %d with %d pending, want frame 1 with 13", p.FrameID(), p.PendingDepthCount())
	}
	after := mustRadius(t, p, 0, 0)
	if after.Radius != before.Radius || after.Depth != before.Depth {
		t.Fatalf("radius after bad restore = %+v, want %+v", after, before)
	}
}
