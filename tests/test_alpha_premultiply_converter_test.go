package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-av-06"
)

func newAlphaConverter(budget int) *impl.AlphaPremultiplyConverter {
	return impl.NewAlphaPremultiplyConverter(impl.AlphaConverterConfig{MaxPixelsPerFrame: budget})
}

func alphaFrame(id string, width, height int, mode, target impl.AlphaMode, pixels []impl.Pixel) impl.Frame {
	return impl.Frame{ID: id, Width: width, Height: height, Mode: mode, Target: target, Pixels: pixels}
}

func solidAlphaPixels(width, height int, r, g, b, a uint8) []impl.Pixel {
	pixels := make([]impl.Pixel, width*height)
	for i := range pixels {
		pixels[i] = impl.Pixel{R: r, G: g, B: b, A: a}
	}
	return pixels
}

func mustRegisterAlphaFrame(t *testing.T, c *impl.AlphaPremultiplyConverter, frame impl.Frame) {
	t.Helper()
	if err := c.RegisterFrame(frame); err != nil {
		t.Fatalf("RegisterFrame(%q) failed: %v", frame.ID, err)
	}
}

func mustAlphaPixels(t *testing.T, c *impl.AlphaPremultiplyConverter, frameID string) []impl.Pixel {
	t.Helper()
	pixels, err := c.FramePixels(frameID)
	if err != nil {
		t.Fatalf("FramePixels(%q) failed: %v", frameID, err)
	}
	return pixels
}

func requireRGB(t *testing.T, pixel impl.Pixel, r, g, b uint8) {
	t.Helper()
	if pixel.R != r || pixel.G != g || pixel.B != b {
		t.Fatalf("RGB = (%d,%d,%d), want (%d,%d,%d)", pixel.R, pixel.G, pixel.B, r, g, b)
	}
}

func TestRegisterFrameValidation(t *testing.T) {
	c := newAlphaConverter(32)
	base := alphaFrame("frame-a", 2, 1, impl.AlphaStraight, impl.AlphaPremultiplied, solidAlphaPixels(2, 1, 10, 20, 30, 128))

	bad := base
	bad.ID = " "
	if err := c.RegisterFrame(bad); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("blank frame ID error = %v, want ErrInvalidFrame", err)
	}
	bad = base
	bad.Width = 0
	if err := c.RegisterFrame(bad); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("zero width error = %v, want ErrInvalidFrame", err)
	}
	bad = base
	bad.Pixels = bad.Pixels[:1]
	if err := c.RegisterFrame(bad); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("pixel count mismatch error = %v, want ErrInvalidFrame", err)
	}
	bad = base
	bad.Target = impl.AlphaMode(7)
	if err := c.RegisterFrame(bad); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("invalid target mode error = %v, want ErrInvalidFrame", err)
	}
	bad = base
	bad.Mode = impl.AlphaMode(-1)
	if err := c.RegisterFrame(bad); !errors.Is(err, impl.ErrInvalidFrame) {
		t.Fatalf("invalid source mode error = %v, want ErrInvalidFrame", err)
	}
	if err := c.RegisterFrame(base); err != nil {
		t.Fatalf("valid RegisterFrame failed: %v", err)
	}
}

func TestRegisterFrameDuplicateAndLookup(t *testing.T) {
	c := newAlphaConverter(16)
	frame := alphaFrame("frame-a", 2, 2, impl.AlphaStraight, impl.AlphaPremultiplied, solidAlphaPixels(2, 2, 1, 2, 3, 200))
	mustRegisterAlphaFrame(t, c, frame)
	if err := c.RegisterFrame(frame); !errors.Is(err, impl.ErrFrameExists) {
		t.Fatalf("duplicate frame error = %v, want ErrFrameExists", err)
	}
	mode, ok := c.FrameMode("frame-a")
	if !ok || mode != impl.AlphaStraight {
		t.Fatalf("FrameMode = %v/%v, want straight/true", mode, ok)
	}
	if pixels := mustAlphaPixels(t, c, "frame-a"); len(pixels) != 4 {
		t.Fatalf("pixel count = %d, want 4", len(pixels))
	}
}

func TestConvertStraightToPremultipliedRounds(t *testing.T) {
	c := newAlphaConverter(100)
	frame := alphaFrame("frame-a", 3, 1, impl.AlphaStraight, impl.AlphaPremultiplied, []impl.Pixel{
		{R: 200, G: 100, B: 50, A: 128},
		{R: 255, G: 0, B: 64, A: 255},
		{R: 10, G: 20, B: 30, A: 1},
	})
	mustRegisterAlphaFrame(t, c, frame)
	result, err := c.ConvertFrame("frame-a")
	if err != nil {
		t.Fatalf("ConvertFrame failed: %v", err)
	}
	if result.ConvertedRows != 1 || result.SkippedRows != 0 || result.ConvertedPixels != 3 {
		t.Fatalf("row/pixel counts = %+v, want one row and three pixels", result)
	}
	if result.RemainingBudget != 97 || result.BudgetExhausted {
		t.Fatalf("budget report = %+v, want 97 remaining and no exhaustion", result)
	}
	if result.Mode != impl.AlphaPremultiplied {
		t.Fatalf("result mode = %v, want premultiplied", result.Mode)
	}
	pixels := mustAlphaPixels(t, c, "frame-a")
	requireRGB(t, pixels[0], 100, 50, 25)
	requireRGB(t, pixels[1], 255, 0, 64)
	requireRGB(t, pixels[2], 0, 0, 0)
}

func TestConvertPremultipliedToStraightRounds(t *testing.T) {
	c := newAlphaConverter(100)
	frame := alphaFrame("frame-a", 3, 1, impl.AlphaPremultiplied, impl.AlphaStraight, []impl.Pixel{
		{R: 100, G: 50, B: 25, A: 128},
		{R: 255, G: 255, B: 255, A: 255},
		{R: 64, G: 128, B: 0, A: 64},
	})
	mustRegisterAlphaFrame(t, c, frame)
	if _, err := c.ConvertFrame("frame-a"); err != nil {
		t.Fatalf("ConvertFrame failed: %v", err)
	}
	pixels := mustAlphaPixels(t, c, "frame-a")
	requireRGB(t, pixels[0], 199, 100, 50)
	requireRGB(t, pixels[1], 255, 255, 255)
	requireRGB(t, pixels[2], 255, 255, 0)
}

func TestUnknownFrameErrors(t *testing.T) {
	c := newAlphaConverter(10)
	if _, err := c.ConvertFrame("ghost"); !errors.Is(err, impl.ErrFrameNotFound) {
		t.Fatalf("ConvertFrame error = %v, want ErrFrameNotFound", err)
	}
	if _, err := c.FramePixels("ghost"); !errors.Is(err, impl.ErrFrameNotFound) {
		t.Fatalf("FramePixels error = %v, want ErrFrameNotFound", err)
	}
	if _, err := c.PendingRows("ghost"); !errors.Is(err, impl.ErrFrameNotFound) {
		t.Fatalf("PendingRows error = %v, want ErrFrameNotFound", err)
	}
	if _, ok := c.FrameMode("ghost"); ok {
		t.Fatal("FrameMode reported an unknown frame")
	}
}

func TestBudgetPartialRowsKeepsMode(t *testing.T) {
	c := newAlphaConverter(4)
	frame := alphaFrame("frame-a", 2, 3, impl.AlphaStraight, impl.AlphaPremultiplied, solidAlphaPixels(2, 3, 200, 100, 50, 128))
	mustRegisterAlphaFrame(t, c, frame)
	result, err := c.ConvertFrame("frame-a")
	if err != nil {
		t.Fatalf("ConvertFrame failed: %v", err)
	}
	if result.ConvertedRows != 2 || result.SkippedRows != 1 || result.ConvertedPixels != 4 {
		t.Fatalf("partial result = %+v, want two converted rows and one skipped row", result)
	}
	if result.RemainingBudget != 0 || !result.BudgetExhausted {
		t.Fatalf("budget report = %+v, want exhausted with zero remaining", result)
	}
	if result.Mode != impl.AlphaStraight {
		t.Fatalf("mode after partial conversion = %v, want straight", result.Mode)
	}
	if mode, _ := c.FrameMode("frame-a"); mode != impl.AlphaStraight {
		t.Fatalf("FrameMode = %v, want straight", mode)
	}
	pending, err := c.PendingRows("frame-a")
	if err != nil || pending != 1 {
		t.Fatalf("PendingRows = %d/%v, want 1", pending, err)
	}
	pixels := mustAlphaPixels(t, c, "frame-a")
	for i := 0; i < 4; i++ {
		requireRGB(t, pixels[i], 100, 50, 25)
	}
	for i := 4; i < 6; i++ {
		requireRGB(t, pixels[i], 200, 100, 50)
	}
}

func TestBudgetExactFitFlipsMode(t *testing.T) {
	c := newAlphaConverter(6)
	frame := alphaFrame("frame-a", 2, 3, impl.AlphaStraight, impl.AlphaPremultiplied, solidAlphaPixels(2, 3, 200, 100, 50, 128))
	mustRegisterAlphaFrame(t, c, frame)
	result, err := c.ConvertFrame("frame-a")
	if err != nil {
		t.Fatalf("ConvertFrame failed: %v", err)
	}
	if result.ConvertedRows != 3 || result.SkippedRows != 0 || result.BudgetExhausted {
		t.Fatalf("exact fit result = %+v, want all rows converted without exhaustion", result)
	}
	if result.Mode != impl.AlphaPremultiplied {
		t.Fatalf("mode = %v, want premultiplied", result.Mode)
	}
	if pending, _ := c.PendingRows("frame-a"); pending != 0 {
		t.Fatalf("PendingRows = %d, want 0", pending)
	}
	pixels := mustAlphaPixels(t, c, "frame-a")
	for i := range pixels {
		requireRGB(t, pixels[i], 100, 50, 25)
	}
}

func TestZeroAlphaFallsBackToRightNeighbor(t *testing.T) {
	c := newAlphaConverter(100)
	frame := alphaFrame("frame-a", 2, 2, impl.AlphaPremultiplied, impl.AlphaStraight, []impl.Pixel{
		{R: 0, G: 0, B: 0, A: 0},
		{R: 0, G: 100, B: 50, A: 200},
		{R: 10, G: 20, B: 30, A: 255},
		{R: 40, G: 50, B: 60, A: 255},
	})
	mustRegisterAlphaFrame(t, c, frame)
	if _, err := c.ConvertFrame("frame-a"); err != nil {
		t.Fatalf("ConvertFrame failed: %v", err)
	}
	requireRGB(t, mustAlphaPixels(t, c, "frame-a")[0], 0, 100, 50)
}

func TestZeroAlphaScanOrderPrefersUp(t *testing.T) {
	c := newAlphaConverter(100)
	pixels := solidAlphaPixels(3, 3, 9, 9, 9, 255)
	pixels[4] = impl.Pixel{A: 0}
	pixels[1] = impl.Pixel{R: 20, G: 40, B: 60, A: 128}
	pixels[5] = impl.Pixel{R: 200, G: 0, B: 0, A: 128}
	pixels[7] = impl.Pixel{R: 0, G: 200, B: 0, A: 128}
	pixels[3] = impl.Pixel{R: 0, G: 0, B: 200, A: 128}
	mustRegisterAlphaFrame(t, c, alphaFrame("frame-a", 3, 3, impl.AlphaPremultiplied, impl.AlphaStraight, pixels))
	if _, err := c.ConvertFrame("frame-a"); err != nil {
		t.Fatalf("ConvertFrame failed: %v", err)
	}
	requireRGB(t, mustAlphaPixels(t, c, "frame-a")[4], 20, 40, 60)
}

func TestZeroAlphaSkipsZeroNeighbors(t *testing.T) {
	c := newAlphaConverter(100)
	pixels := solidAlphaPixels(3, 3, 9, 9, 9, 255)
	pixels[4] = impl.Pixel{A: 0}
	pixels[1] = impl.Pixel{A: 0}
	pixels[5] = impl.Pixel{A: 0}
	pixels[3] = impl.Pixel{A: 0}
	pixels[7] = impl.Pixel{R: 11, G: 22, B: 33, A: 128}
	mustRegisterAlphaFrame(t, c, alphaFrame("frame-a", 3, 3, impl.AlphaPremultiplied, impl.AlphaStraight, pixels))
	if _, err := c.ConvertFrame("frame-a"); err != nil {
		t.Fatalf("ConvertFrame failed: %v", err)
	}
	requireRGB(t, mustAlphaPixels(t, c, "frame-a")[4], 11, 22, 33)
}

func TestUnpremultiplyClampsToChannelMax(t *testing.T) {
	c := newAlphaConverter(10)
	frame := alphaFrame("frame-a", 1, 1, impl.AlphaPremultiplied, impl.AlphaStraight, []impl.Pixel{
		{R: 250, G: 1, B: 128, A: 1},
	})
	mustRegisterAlphaFrame(t, c, frame)
	result, err := c.ConvertFrame("frame-a")
	if err != nil {
		t.Fatalf("ConvertFrame failed: %v", err)
	}
	if result.Mode != impl.AlphaStraight {
		t.Fatalf("mode = %v, want straight", result.Mode)
	}
	requireRGB(t, mustAlphaPixels(t, c, "frame-a")[0], 255, 255, 255)
}

func TestSnapshotRestorePreservesConverter(t *testing.T) {
	c := newAlphaConverter(5)
	frameA := alphaFrame("frame-a", 2, 2, impl.AlphaStraight, impl.AlphaPremultiplied, solidAlphaPixels(2, 2, 200, 100, 50, 128))
	frameB := alphaFrame("frame-b", 2, 3, impl.AlphaPremultiplied, impl.AlphaStraight, []impl.Pixel{
		{R: 0, G: 0, B: 0, A: 0},
		{R: 0, G: 100, B: 50, A: 200},
		{R: 10, G: 20, B: 30, A: 255},
		{R: 40, G: 50, B: 60, A: 255},
		{R: 70, G: 80, B: 90, A: 255},
		{R: 100, G: 110, B: 120, A: 255},
	})
	mustRegisterAlphaFrame(t, c, frameA)
	mustRegisterAlphaFrame(t, c, frameB)
	if _, err := c.ConvertFrame("frame-a"); err != nil {
		t.Fatalf("frame-a conversion failed: %v", err)
	}
	if _, err := c.ConvertFrame("frame-b"); err != nil {
		t.Fatalf("frame-b conversion failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAlphaConverter(5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if mode, ok := restored.FrameMode("frame-a"); !ok || mode != impl.AlphaPremultiplied {
		t.Fatalf("restored frame-a mode = %v/%v, want premultiplied", mode, ok)
	}
	if mode, ok := restored.FrameMode("frame-b"); !ok || mode != impl.AlphaPremultiplied {
		t.Fatalf("restored frame-b mode = %v/%v, want premultiplied", mode, ok)
	}
	if budget := restored.RemainingBudget("frame-a"); budget != 1 {
		t.Fatalf("restored frame-a budget = %d, want 1", budget)
	}
	if budget := restored.RemainingBudget("frame-b"); budget != 1 {
		t.Fatalf("restored frame-b budget = %d, want 1", budget)
	}
	if pending, err := restored.PendingRows("frame-b"); err != nil || pending != 1 {
		t.Fatalf("restored frame-b pending = %d/%v, want 1", pending, err)
	}
	if restored.Stats() != c.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), c.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	c := newAlphaConverter(10)
	frame := alphaFrame("frame-a", 2, 2, impl.AlphaStraight, impl.AlphaPremultiplied, solidAlphaPixels(2, 2, 200, 100, 50, 128))
	mustRegisterAlphaFrame(t, c, frame)
	if _, err := c.ConvertFrame("frame-a"); err != nil {
		t.Fatalf("ConvertFrame failed: %v", err)
	}
	before := mustAlphaPixels(t, c, "frame-a")
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if mode, ok := c.FrameMode("frame-a"); !ok || mode != impl.AlphaPremultiplied {
		t.Fatalf("mode after bad restore = %v/%v, want premultiplied", mode, ok)
	}
	after := mustAlphaPixels(t, c, "frame-a")
	for i := range before {
		requireRGB(t, after[i], before[i].R, before[i].G, before[i].B)
	}
}

func TestStatsAfterConversions(t *testing.T) {
	c := newAlphaConverter(4)
	frameA := alphaFrame("frame-a", 2, 2, impl.AlphaStraight, impl.AlphaPremultiplied, solidAlphaPixels(2, 2, 200, 100, 50, 128))
	frameB := alphaFrame("frame-b", 2, 3, impl.AlphaStraight, impl.AlphaPremultiplied, solidAlphaPixels(2, 3, 200, 100, 50, 128))
	mustRegisterAlphaFrame(t, c, frameA)
	mustRegisterAlphaFrame(t, c, frameB)
	if _, err := c.ConvertFrame("frame-a"); err != nil {
		t.Fatalf("frame-a conversion failed: %v", err)
	}
	if _, err := c.ConvertFrame("frame-b"); err != nil {
		t.Fatalf("frame-b conversion failed: %v", err)
	}
	want := impl.AlphaConverterStats{Frames: 2, ConvertedFrames: 1, ConvertedPixels: 8, ExhaustedFrames: 1}
	if got := c.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
}

func TestConcurrentConvertFlipsModeOnce(t *testing.T) {
	c := newAlphaConverter(4)
	frame := alphaFrame("frame-a", 2, 2, impl.AlphaStraight, impl.AlphaPremultiplied, solidAlphaPixels(2, 2, 200, 100, 50, 128))
	mustRegisterAlphaFrame(t, c, frame)

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := c.ConvertFrame("frame-a")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent conversion error = %v", err)
		}
	}
	if mode, ok := c.FrameMode("frame-a"); !ok || mode != impl.AlphaPremultiplied {
		t.Fatalf("final mode = %v/%v, want premultiplied", mode, ok)
	}
	pixels := mustAlphaPixels(t, c, "frame-a")
	for i := range pixels {
		requireRGB(t, pixels[i], 100, 50, 25)
	}
	if stats := c.Stats(); stats.ConvertedFrames != 1 || stats.ConvertedPixels != 4 {
		t.Fatalf("stats = %+v, want one converted frame and four pixels", stats)
	}
}
