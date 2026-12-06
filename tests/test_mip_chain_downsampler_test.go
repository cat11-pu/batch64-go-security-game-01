package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch64-go-game-render-08"
)

func mipConfig() impl.MipChainConfig {
	return impl.MipChainConfig{
		MaxLevels:      8,
		MaxTotalPixels: 1000,
		SRGB:           false,
	}
}

func newMip(cfg impl.MipChainConfig) *impl.MipChainDownsampler {
	return impl.NewMipChainDownsampler(cfg)
}

func solidPixels(width, height int, pixel impl.MipPixel) []impl.MipPixel {
	pixels := make([]impl.MipPixel, width*height)
	for i := range pixels {
		pixels[i] = pixel
	}
	return pixels
}

func checkerPixels() []impl.MipPixel {
	black := impl.MipPixel{R: 0, G: 0, B: 0, A: 1}
	white := impl.MipPixel{R: 1, G: 1, B: 1, A: 1}
	return []impl.MipPixel{black, white, white, black}
}

func mustSource(t *testing.T, d *impl.MipChainDownsampler, width, height int, pixels []impl.MipPixel) {
	t.Helper()
	if err := d.SetSource(width, height, pixels); err != nil {
		t.Fatalf("SetSource(%d, %d, %d pixels) failed: %v", width, height, len(pixels), err)
	}
}

func mustGenerate(t *testing.T, d *impl.MipChainDownsampler) impl.LayerInfo {
	t.Helper()
	info, err := d.GenerateLevel()
	if err != nil {
		t.Fatalf("GenerateLevel failed: %v", err)
	}
	return info
}

func nearly(got, want float64) bool {
	return math.Abs(got-want) < 1e-9
}

func TestSetSourceValidates(t *testing.T) {
	d := newMip(mipConfig())
	if err := d.SetSource(0, 4, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero width error = %v, want ErrInvalidRequest", err)
	}
	if err := d.SetSource(2, 2, make([]impl.MipPixel, 3)); !errors.Is(err, impl.ErrPixelCount) {
		t.Fatalf("pixel count mismatch error = %v, want ErrPixelCount", err)
	}
	mustSource(t, d, 2, 2, solidPixels(2, 2, impl.MipPixel{A: 1}))
	width, height := d.SourceSize()
	if width != 2 || height != 2 {
		t.Fatalf("source size = %dx%d, want 2x2", width, height)
	}
}

func TestSetSourceResetsChain(t *testing.T) {
	d := newMip(mipConfig())
	mustSource(t, d, 4, 4, solidPixels(4, 4, impl.MipPixel{R: 0.5, G: 0.5, B: 0.5, A: 1}))
	mustGenerate(t, d)
	mustGenerate(t, d)
	if got := d.LevelCount(); got != 2 {
		t.Fatalf("level count = %d, want 2", got)
	}
	mustSource(t, d, 2, 2, solidPixels(2, 2, impl.MipPixel{R: 1, A: 1}))
	if got := d.LevelCount(); got != 0 {
		t.Fatalf("level count after reset = %d, want 0", got)
	}
	if _, err := d.Layer(1); !errors.Is(err, impl.ErrLevelUndefined) {
		t.Fatalf("layer after reset error = %v, want ErrLevelUndefined", err)
	}
	if width, height := d.SourceSize(); width != 2 || height != 2 {
		t.Fatalf("source size after reset = %dx%d, want 2x2", width, height)
	}
}

func TestSourceLayerPixels(t *testing.T) {
	d := newMip(mipConfig())
	pixels := []impl.MipPixel{
		{R: 0.1, G: 0.2, B: 0.3, A: 1},
		{R: 0.4, G: 0.5, B: 0.6, A: 0.9},
		{R: 0.7, G: 0.8, B: 0.9, A: 0.8},
		{R: 1, G: 0, B: 0, A: 0.7},
	}
	mustSource(t, d, 2, 2, pixels)
	for i, want := range pixels {
		got, err := d.PixelAt(0, i%2, i/2)
		if err != nil {
			t.Fatalf("PixelAt(0, %d, %d) failed: %v", i%2, i/2, err)
		}
		if got != want {
			t.Fatalf("source pixel %d = %+v, want %+v", i, got, want)
		}
	}
}

func TestGenerateLevelHalvesEvenDimensions(t *testing.T) {
	d := newMip(mipConfig())
	mustSource(t, d, 4, 4, solidPixels(4, 4, impl.MipPixel{R: 0.5, G: 0.5, B: 0.5, A: 1}))
	first := mustGenerate(t, d)
	if first.Level != 1 || first.Width != 2 || first.Height != 2 || first.Pixels != 4 || !first.Complete {
		t.Fatalf("first layer = %+v, want level 1 of 2x2 with four pixels", first)
	}
	if got := d.LevelCount(); got != 1 {
		t.Fatalf("level count = %d, want 1", got)
	}
	second := mustGenerate(t, d)
	if second.Level != 2 || second.Width != 1 || second.Height != 1 || !second.Complete {
		t.Fatalf("second layer = %+v, want level 2 of 1x1", second)
	}
	if got := d.LevelCount(); got != 2 {
		t.Fatalf("level count = %d, want 2", got)
	}
}

func TestBoxAverageOfFourSamples(t *testing.T) {
	d := newMip(mipConfig())
	mustSource(t, d, 2, 2, checkerPixels())
	mustGenerate(t, d)
	pixel, err := d.PixelAt(1, 0, 0)
	if err != nil {
		t.Fatalf("PixelAt(1, 0, 0) failed: %v", err)
	}
	if !nearly(pixel.R, 0.5) || !nearly(pixel.G, 0.5) || !nearly(pixel.B, 0.5) {
		t.Fatalf("downsampled colour = %+v, want 0.5 in every colour channel", pixel)
	}
	if !nearly(pixel.A, 1) {
		t.Fatalf("downsampled alpha = %v, want 1", pixel.A)
	}
}

func TestGenerateLevelRespectsLevelLimit(t *testing.T) {
	cfg := mipConfig()
	cfg.MaxLevels = 1
	d := newMip(cfg)
	mustSource(t, d, 4, 4, solidPixels(4, 4, impl.MipPixel{A: 1}))
	mustGenerate(t, d)
	if _, err := d.GenerateLevel(); !errors.Is(err, impl.ErrLevelLimit) {
		t.Fatalf("second level error = %v, want ErrLevelLimit", err)
	}
	if got := d.LevelCount(); got != 1 {
		t.Fatalf("level count = %d, want 1", got)
	}
}

func TestGenerateLevelRespectsPixelBudget(t *testing.T) {
	cfg := mipConfig()
	cfg.MaxTotalPixels = 1
	d := newMip(cfg)
	mustSource(t, d, 4, 4, solidPixels(4, 4, impl.MipPixel{A: 1}))
	if _, err := d.GenerateLevel(); !errors.Is(err, impl.ErrPixelBudget) {
		t.Fatalf("over budget level error = %v, want ErrPixelBudget", err)
	}
	if got := d.LevelCount(); got != 0 {
		t.Fatalf("level count after budget rejection = %d, want 0", got)
	}
	stats := d.Stats()
	if stats.GeneratedPixels != 0 || stats.BudgetRemaining != 1 {
		t.Fatalf("stats after budget rejection = %+v, want zero written and one remaining", stats)
	}
}

func TestGenerateRowsPartial(t *testing.T) {
	d := newMip(mipConfig())
	mustSource(t, d, 4, 4, solidPixels(4, 4, impl.MipPixel{R: 0.25, G: 0.25, B: 0.25, A: 1}))
	info, err := d.BeginNextLevel()
	if err != nil {
		t.Fatalf("BeginNextLevel failed: %v", err)
	}
	if info.Level != 1 || info.Width != 2 || info.Height != 2 || info.Complete {
		t.Fatalf("open layer = %+v, want level 1 of 2x2 and incomplete", info)
	}
	written, err := d.GenerateRows(1)
	if err != nil || written != 1 {
		t.Fatalf("GenerateRows(1) = %d/%v, want 1 row", written, err)
	}
	layer, err := d.Layer(1)
	if err != nil || layer.Complete {
		t.Fatalf("layer after one row = %+v/%v, want incomplete", layer, err)
	}
	written, err = d.GenerateRows(5)
	if err != nil || written != 1 {
		t.Fatalf("GenerateRows(5) = %d/%v, want the remaining row", written, err)
	}
	layer, err = d.Layer(1)
	if err != nil || !layer.Complete {
		t.Fatalf("layer after all rows = %+v/%v, want complete", layer, err)
	}
	if _, ok := d.PendingLevel(); ok {
		t.Fatal("PendingLevel still reports an open layer after completion")
	}
	if _, err := d.GenerateRows(1); !errors.Is(err, impl.ErrNoOpenLevel) {
		t.Fatalf("rows without open layer error = %v, want ErrNoOpenLevel", err)
	}
}

func TestGenerateRowsValidates(t *testing.T) {
	d := newMip(mipConfig())
	mustSource(t, d, 4, 4, solidPixels(4, 4, impl.MipPixel{A: 1}))
	if _, err := d.BeginNextLevel(); err != nil {
		t.Fatalf("BeginNextLevel failed: %v", err)
	}
	if _, err := d.GenerateRows(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero rows error = %v, want ErrInvalidRequest", err)
	}
	if _, err := d.GenerateRows(-2); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative rows error = %v, want ErrInvalidRequest", err)
	}
	written, err := d.GenerateRows(1)
	if err != nil || written != 1 {
		t.Fatalf("valid GenerateRows(1) = %d/%v, want 1 row", written, err)
	}
}

func TestBeginNextLevelWhileOpenFails(t *testing.T) {
	d := newMip(mipConfig())
	mustSource(t, d, 4, 4, solidPixels(4, 4, impl.MipPixel{A: 1}))
	if _, err := d.BeginNextLevel(); err != nil {
		t.Fatalf("first BeginNextLevel failed: %v", err)
	}
	if _, err := d.BeginNextLevel(); !errors.Is(err, impl.ErrLevelOpen) {
		t.Fatalf("second BeginNextLevel error = %v, want ErrLevelOpen", err)
	}
	if got := d.LevelCount(); got != 1 {
		t.Fatalf("level count = %d, want 1", got)
	}
}

func TestPixelAtUndefinedAndOutOfRange(t *testing.T) {
	d := newMip(mipConfig())
	mustSource(t, d, 4, 4, solidPixels(4, 4, impl.MipPixel{A: 1}))
	if _, err := d.PixelAt(1, 0, 0); !errors.Is(err, impl.ErrLevelUndefined) {
		t.Fatalf("undefined level error = %v, want ErrLevelUndefined", err)
	}
	mustGenerate(t, d)
	if _, err := d.PixelAt(1, 2, 0); !errors.Is(err, impl.ErrPixelOutOfRange) {
		t.Fatalf("x at layer width error = %v, want ErrPixelOutOfRange", err)
	}
	if _, err := d.PixelAt(1, 0, 2); !errors.Is(err, impl.ErrPixelOutOfRange) {
		t.Fatalf("y at layer height error = %v, want ErrPixelOutOfRange", err)
	}
	if _, err := d.PixelAt(0, 4, 0); !errors.Is(err, impl.ErrPixelOutOfRange) {
		t.Fatalf("source x at width error = %v, want ErrPixelOutOfRange", err)
	}
}

func TestSRGBColorAverageAbovePlainMean(t *testing.T) {
	linearCfg := mipConfig()
	linear := newMip(linearCfg)
	mustSource(t, linear, 2, 2, checkerPixels())
	mustGenerate(t, linear)
	plain, err := linear.PixelAt(1, 0, 0)
	if err != nil {
		t.Fatalf("linear PixelAt failed: %v", err)
	}
	if !nearly(plain.R, 0.5) {
		t.Fatalf("linear average = %v, want 0.5", plain.R)
	}
	srgbCfg := mipConfig()
	srgbCfg.SRGB = true
	encoded := newMip(srgbCfg)
	mustSource(t, encoded, 2, 2, checkerPixels())
	mustGenerate(t, encoded)
	pixel, err := encoded.PixelAt(1, 0, 0)
	if err != nil {
		t.Fatalf("sRGB PixelAt failed: %v", err)
	}
	if pixel.R <= 0.5 {
		t.Fatalf("sRGB average = %v, want a value above the plain mean", pixel.R)
	}
	if pixel.R >= 1 {
		t.Fatalf("sRGB average = %v, want a value below 1", pixel.R)
	}
}

func TestConstantColorSurvivesDownsample(t *testing.T) {
	cfg := mipConfig()
	cfg.SRGB = true
	d := newMip(cfg)
	source := impl.MipPixel{R: 0.25, G: 0.5, B: 0.75, A: 0.5}
	mustSource(t, d, 4, 4, solidPixels(4, 4, source))
	mustGenerate(t, d)
	mustGenerate(t, d)
	pixel, err := d.PixelAt(2, 0, 0)
	if err != nil {
		t.Fatalf("PixelAt(2, 0, 0) failed: %v", err)
	}
	if !nearly(pixel.R, source.R) || !nearly(pixel.G, source.G) || !nearly(pixel.B, source.B) {
		t.Fatalf("constant colour after two levels = %+v, want %+v", pixel, source)
	}
	if !nearly(pixel.A, source.A) {
		t.Fatalf("constant alpha after two levels = %v, want %v", pixel.A, source.A)
	}
}

func TestSnapshotRestoreMidLevel(t *testing.T) {
	d := newMip(mipConfig())
	mustSource(t, d, 4, 4, solidPixels(4, 4, impl.MipPixel{R: 0.25, G: 0.5, B: 0.75, A: 1}))
	if _, err := d.BeginNextLevel(); err != nil {
		t.Fatalf("BeginNextLevel failed: %v", err)
	}
	if written, err := d.GenerateRows(1); err != nil || written != 1 {
		t.Fatalf("GenerateRows(1) = %d/%v, want 1 row", written, err)
	}
	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMip(mipConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	info, ok := restored.PendingLevel()
	if !ok || info.Level != 1 || info.Complete {
		t.Fatalf("restored pending layer = %+v/%v, want incomplete level 1", info, ok)
	}
	if got := restored.Stats().OpenRow; got != 1 {
		t.Fatalf("restored row cursor = %d, want 1", got)
	}
	if written, err := restored.GenerateRows(5); err != nil || written != 1 {
		t.Fatalf("GenerateRows(5) after restore = %d/%v, want the remaining row", written, err)
	}
	layer, err := restored.Layer(1)
	if err != nil || !layer.Complete {
		t.Fatalf("restored layer after completion = %+v/%v, want complete", layer, err)
	}
	fresh := newMip(mipConfig())
	mustSource(t, fresh, 4, 4, solidPixels(4, 4, impl.MipPixel{R: 0.25, G: 0.5, B: 0.75, A: 1}))
	mustGenerate(t, fresh)
	for y := 0; y < 2; y++ {
		for x := 0; x < 2; x++ {
			got, err := restored.PixelAt(1, x, y)
			if err != nil {
				t.Fatalf("restored PixelAt(1, %d, %d) failed: %v", x, y, err)
			}
			want, err := fresh.PixelAt(1, x, y)
			if err != nil {
				t.Fatalf("fresh PixelAt(1, %d, %d) failed: %v", x, y, err)
			}
			if got != want {
				t.Fatalf("pixel (1,%d,%d) = %+v, want %+v", x, y, got, want)
			}
		}
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	d := newMip(mipConfig())
	mustSource(t, d, 4, 4, solidPixels(4, 4, impl.MipPixel{R: 0.5, G: 0.5, B: 0.5, A: 1}))
	mustGenerate(t, d)
	before, err := d.PixelAt(1, 0, 0)
	if err != nil {
		t.Fatalf("PixelAt(1, 0, 0) failed: %v", err)
	}
	if err := d.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := d.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := d.LevelCount(); got != 1 {
		t.Fatalf("level count after bad restore = %d, want 1", got)
	}
	after, err := d.PixelAt(1, 0, 0)
	if err != nil || after != before {
		t.Fatalf("pixel after bad restore = %+v/%v, want %+v", after, err, before)
	}
}
