package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-av-07"
)

func sharpenConfig(strength, threshold, tileWidth, tileHeight, maxTiles, maxPixels int) impl.SharpenConfig {
	return impl.SharpenConfig{
		Strength:         strength,
		Threshold:        threshold,
		TileWidth:        tileWidth,
		TileHeight:       tileHeight,
		MaxTilesPerFrame: maxTiles,
		MaxPixelsPerTile: maxPixels,
	}
}

func sharpenerFrame(id string, width, height int, luma []uint8) impl.SharpenFrame {
	if luma == nil {
		luma = make([]uint8, width*height)
		for y := 0; y < height; y++ {
			for x := 0; x < width; x++ {
				luma[y*width+x] = uint8(60 + (x*13+y*7)%120)
			}
		}
	}
	chroma := make([]uint8, width*height)
	for i := range chroma {
		chroma[i] = uint8(40 + (i*11)%150)
	}
	return impl.SharpenFrame{ID: id, Width: width, Height: height, Luma: luma, ChromaU: chroma, ChromaV: chroma}
}

func mustRegisterSharpenFrame(t *testing.T, s *impl.EdgeAwareSharpener, frame impl.SharpenFrame) {
	t.Helper()
	if err := s.RegisterFrame(frame); err != nil {
		t.Fatalf("RegisterFrame(%q) failed: %v", frame.ID, err)
	}
}

func mustLuma(t *testing.T, s *impl.EdgeAwareSharpener, frameID string) []uint8 {
	t.Helper()
	luma, err := s.FrameLuma(frameID)
	if err != nil {
		t.Fatalf("FrameLuma(%q) failed: %v", frameID, err)
	}
	return luma
}

func mustSharpen(t *testing.T, s *impl.EdgeAwareSharpener, frameID string) impl.SharpenResult {
	t.Helper()
	result, err := s.SharpenFrame(frameID)
	if err != nil {
		t.Fatalf("SharpenFrame(%q) failed: %v", frameID, err)
	}
	return result
}

func TestRegisterFrameValidation(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(100, 20, 2, 2, 4, 4))
	badConfig := impl.NewEdgeAwareSharpener(sharpenConfig(100, 20, 0, 2, 4, 4))
	if err := badConfig.RegisterFrame(sharpenerFrame("frame-a", 2, 2, nil)); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("invalid config error = %v, want ErrInvalidConfig", err)
	}

	base := sharpenerFrame("frame-a", 3, 3, nil)
	bad := base
	bad.ID = " "
	if err := s.RegisterFrame(bad); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("blank frame ID error = %v, want ErrInvalidFrame", err)
	}
	bad = base
	bad.Width = 0
	if err := s.RegisterFrame(bad); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero width error = %v, want ErrInvalidFrame", err)
	}
	bad = base
	bad.Luma = bad.Luma[:4]
	if err := s.RegisterFrame(bad); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("luma length error = %v, want ErrInvalidFrame", err)
	}
	bad = base
	bad.ChromaU = bad.ChromaU[:8]
	if err := s.RegisterFrame(bad); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("chroma length error = %v, want ErrInvalidFrame", err)
	}
	if err := s.RegisterFrame(base); err != nil {
		t.Fatalf("valid RegisterFrame failed: %v", err)
	}
}

func TestRegisterFrameDuplicateAndPlanes(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(100, 20, 4, 4, 1, 16))
	frame := sharpenerFrame("frame-a", 3, 3, nil)
	mustRegisterSharpenFrame(t, s, frame)
	if err := s.RegisterFrame(frame); !errors.Is(err, impl.ErrFrameExists) {
		t.Fatalf("duplicate frame error = %v, want ErrFrameExists", err)
	}
	if luma := mustLuma(t, s, "frame-a"); len(luma) != 9 {
		t.Fatalf("luma length = %d, want 9", len(luma))
	}
	u, v, err := s.FrameChroma("frame-a")
	if err != nil {
		t.Fatalf("FrameChroma failed: %v", err)
	}
	if len(u) != 9 || len(v) != 9 {
		t.Fatalf("chroma lengths = %d/%d, want 9/9", len(u), len(v))
	}
}

func TestLowContrastRegionUnchanged(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(100, 30, 8, 8, 1, 100))
	luma := make([]uint8, 25)
	for i := range luma {
		luma[i] = 120
	}
	luma[2*5+2] = 125
	mustRegisterSharpenFrame(t, s, sharpenerFrame("frame-a", 5, 5, luma))
	result := mustSharpen(t, s, "frame-a")
	if result.SharpenedPixels != 0 {
		t.Fatalf("sharpened pixels = %d, want 0 in a low contrast region", result.SharpenedPixels)
	}
	if got := mustLuma(t, s, "frame-a")[2*5+2]; got != 125 {
		t.Fatalf("centre luma = %d, want 125 unchanged", got)
	}
}

func TestStrongEdgeClampedToLocalMax(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(200, 30, 3, 3, 1, 9))
	luma := make([]uint8, 9)
	for i := range luma {
		luma[i] = 100
	}
	luma[1] = 200
	luma[4] = 150
	mustRegisterSharpenFrame(t, s, sharpenerFrame("frame-a", 3, 3, luma))
	result := mustSharpen(t, s, "frame-a")
	if result.SharpenedPixels != 1 {
		t.Fatalf("sharpened pixels = %d, want 1", result.SharpenedPixels)
	}
	if got := mustLuma(t, s, "frame-a")[4]; got != 200 {
		t.Fatalf("centre luma = %d, want 200 clamped to the local maximum", got)
	}
}

func TestNegativeDeltaClampedToLocalMin(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(200, 30, 3, 3, 1, 9))
	luma := make([]uint8, 9)
	for i := range luma {
		luma[i] = 100
	}
	luma[1] = 50
	luma[3] = 200
	luma[4] = 100
	luma[5] = 200
	luma[7] = 50
	mustRegisterSharpenFrame(t, s, sharpenerFrame("frame-a", 3, 3, luma))
	if _, err := s.SharpenFrame("frame-a"); err != nil {
		t.Fatalf("SharpenFrame failed: %v", err)
	}
	if got := mustLuma(t, s, "frame-a")[4]; got != 50 {
		t.Fatalf("centre luma = %d, want 50 clamped to the local minimum", got)
	}
}

func TestStrengthScalesDelta(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(50, 30, 3, 3, 1, 9))
	luma := make([]uint8, 9)
	for i := range luma {
		luma[i] = 100
	}
	luma[4] = 120
	luma[5] = 150
	mustRegisterSharpenFrame(t, s, sharpenerFrame("frame-a", 3, 3, luma))
	if _, err := s.SharpenFrame("frame-a"); err != nil {
		t.Fatalf("SharpenFrame failed: %v", err)
	}
	if got := mustLuma(t, s, "frame-a")[4]; got != 135 {
		t.Fatalf("centre luma = %d, want 135", got)
	}
}

func TestBorderPixelsUnchanged(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(200, 10, 3, 3, 1, 9))
	luma := make([]uint8, 9)
	for i := range luma {
		luma[i] = 50
	}
	luma[4] = 200
	mustRegisterSharpenFrame(t, s, sharpenerFrame("frame-a", 3, 3, luma))
	if _, err := s.SharpenFrame("frame-a"); err != nil {
		t.Fatalf("SharpenFrame failed: %v", err)
	}
	got := mustLuma(t, s, "frame-a")
	for _, index := range []int{0, 1, 2, 3, 5, 6, 7, 8} {
		if got[index] != 50 {
			t.Fatalf("border pixel %d = %d, want 50 unchanged", index, got[index])
		}
	}
}

func TestTileBudgetProcessesLimitedTiles(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 2, 4))
	mustRegisterSharpenFrame(t, s, sharpenerFrame("frame-a", 4, 4, nil))
	first := mustSharpen(t, s, "frame-a")
	if first.ProcessedTiles != 2 || first.Done {
		t.Fatalf("first call = %+v, want two processed tiles and not done", first)
	}
	second := mustSharpen(t, s, "frame-a")
	if second.ProcessedTiles != 2 || !second.Done {
		t.Fatalf("second call = %+v, want two processed tiles and done", second)
	}
	third := mustSharpen(t, s, "frame-a")
	if third.ProcessedTiles != 0 || !third.Done {
		t.Fatalf("third call = %+v, want no work and done", third)
	}
}

func TestProgressAndStats(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 2, 4))
	mustRegisterSharpenFrame(t, s, sharpenerFrame("frame-a", 4, 4, nil))
	if _, err := s.SharpenFrame("frame-a"); err != nil {
		t.Fatalf("SharpenFrame failed: %v", err)
	}
	progress, err := s.FrameProgress("frame-a")
	if err != nil {
		t.Fatalf("FrameProgress failed: %v", err)
	}
	if progress.TotalTiles != 4 || progress.ProcessedTiles != 2 || progress.Cursor != 2 {
		t.Fatalf("progress = %+v, want four total, two processed and cursor two", progress)
	}
	if progress.RemainingTileBudget != 0 || progress.Done {
		t.Fatalf("progress budget = %+v, want no remaining budget and not done", progress)
	}
	wantStats := impl.SharpenStats{Frames: 1, CompletedFrames: 0, ProcessedTiles: 2, SkippedTiles: 0}
	if got := s.Stats(); got != wantStats {
		t.Fatalf("Stats = %+v, want %+v", got, wantStats)
	}
	mustSharpen(t, s, "frame-a")
	if got := s.Stats(); got.CompletedFrames != 1 || got.ProcessedTiles != 4 {
		t.Fatalf("Stats after completion = %+v, want one completed frame and four tiles", got)
	}
}

func TestPerTilePixelBudgetSkipsLargeTile(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 4, 3))
	frame := sharpenerFrame("frame-a", 4, 4, nil)
	before := append([]uint8(nil), frame.Luma...)
	mustRegisterSharpenFrame(t, s, frame)
	result := mustSharpen(t, s, "frame-a")
	if result.ProcessedTiles != 0 || result.SkippedTiles != 4 || !result.Done {
		t.Fatalf("result = %+v, want four skipped tiles and done", result)
	}
	got := mustLuma(t, s, "frame-a")
	for i := range before {
		if got[i] != before[i] {
			t.Fatalf("luma[%d] = %d, want %d unchanged in an over-budget tile", i, got[i], before[i])
		}
	}
}

func TestSkippedTileDoesNotConsumeTileBudget(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 1, 2))
	mustRegisterSharpenFrame(t, s, sharpenerFrame("frame-a", 5, 4, nil))
	result := mustSharpen(t, s, "frame-a")
	if result.SkippedTiles != 2 || result.ProcessedTiles != 1 {
		t.Fatalf("result = %+v, want two skipped and one processed tile", result)
	}
	progress, err := s.FrameProgress("frame-a")
	if err != nil {
		t.Fatalf("FrameProgress failed: %v", err)
	}
	if progress.Cursor != 3 || progress.Done {
		t.Fatalf("progress = %+v, want cursor three and not done", progress)
	}
}

func TestSnapshotRestoreResumesFromCursor(t *testing.T) {
	frame := sharpenerFrame("frame-a", 4, 4, nil)
	s := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 1, 4))
	mustRegisterSharpenFrame(t, s, frame)
	mustSharpen(t, s, "frame-a")
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}

	reference := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 4, 4))
	mustRegisterSharpenFrame(t, reference, frame)
	mustSharpen(t, reference, "frame-a")

	restored := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 1, 4))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	progress, err := restored.FrameProgress("frame-a")
	if err != nil {
		t.Fatalf("FrameProgress failed: %v", err)
	}
	if progress.ProcessedTiles != 1 || progress.Cursor != 1 || progress.RemainingTileBudget != 0 || progress.Done {
		t.Fatalf("restored progress = %+v, want one processed tile at cursor one", progress)
	}
	mustSharpen(t, restored, "frame-a")
	mustSharpen(t, restored, "frame-a")
	mustSharpen(t, restored, "frame-a")
	got := mustLuma(t, restored, "frame-a")
	want := mustLuma(t, reference, "frame-a")
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("luma[%d] = %d after resume, want %d", i, got[i], want[i])
		}
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 1, 4))
	mustRegisterSharpenFrame(t, s, sharpenerFrame("frame-a", 4, 4, nil))
	mustSharpen(t, s, "frame-a")
	before := mustLuma(t, s, "frame-a")
	beforeProgress, err := s.FrameProgress("frame-a")
	if err != nil {
		t.Fatalf("FrameProgress failed: %v", err)
	}
	if err := s.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after := mustLuma(t, s, "frame-a")
	for i := range before {
		if after[i] != before[i] {
			t.Fatalf("luma[%d] = %d after bad restore, want %d", i, after[i], before[i])
		}
	}
	afterProgress, err := s.FrameProgress("frame-a")
	if err != nil {
		t.Fatalf("FrameProgress after bad restore failed: %v", err)
	}
	if afterProgress != beforeProgress {
		t.Fatalf("progress after bad restore = %+v, want %+v", afterProgress, beforeProgress)
	}
}

func TestConcurrentSharpenMatchesSinglePass(t *testing.T) {
	frame := sharpenerFrame("frame-a", 6, 6, nil)
	single := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 9, 4))
	mustRegisterSharpenFrame(t, single, frame)
	mustSharpen(t, single, "frame-a")

	concurrent := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 1, 4))
	mustRegisterSharpenFrame(t, concurrent, frame)
	const workers = 9
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := concurrent.SharpenFrame("frame-a")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent sharpen error = %v", err)
		}
	}
	progress, err := concurrent.FrameProgress("frame-a")
	if err != nil {
		t.Fatalf("FrameProgress failed: %v", err)
	}
	if !progress.Done || progress.ProcessedTiles != 9 {
		t.Fatalf("progress = %+v, want nine processed tiles and done", progress)
	}
	got := mustLuma(t, concurrent, "frame-a")
	want := mustLuma(t, single, "frame-a")
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("luma[%d] = %d, want %d from the single pass", i, got[i], want[i])
		}
	}
}

func TestFrameLumaReturnsCopy(t *testing.T) {
	s := impl.NewEdgeAwareSharpener(sharpenConfig(100, 10, 2, 2, 1, 4))
	frame := sharpenerFrame("frame-a", 2, 2, nil)
	mustRegisterSharpenFrame(t, s, frame)
	luma := mustLuma(t, s, "frame-a")
	luma[0] = 7
	if got := mustLuma(t, s, "frame-a")[0]; got != frame.Luma[0] {
		t.Fatalf("luma[0] = %d after mutating the returned slice, want %d", got, frame.Luma[0])
	}
}
