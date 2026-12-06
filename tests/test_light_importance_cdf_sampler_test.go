package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-game-render-04"
)

func cdfConfig() impl.CdfConfig {
	return impl.CdfConfig{
		WeightScale:         1,
		Layers:              8,
		MaxLightsPerRebuild: 8,
		MaxRequestsPerFrame: 100,
	}
}

func newCdfSampler(t *testing.T) *impl.LightImportanceCdfSampler {
	t.Helper()
	return impl.NewLightImportanceCdfSampler(cdfConfig())
}

func upsertCdfLight(t *testing.T, s *impl.LightImportanceCdfSampler, id string, power float64) {
	t.Helper()
	if err := s.UpsertLight(id, power); err != nil {
		t.Fatalf("UpsertLight(%q, %v) failed: %v", id, power, err)
	}
}

func rebuildCdf(t *testing.T, s *impl.LightImportanceCdfSampler) {
	t.Helper()
	if err := s.Rebuild(); err != nil {
		t.Fatalf("Rebuild failed: %v", err)
	}
}

func drawCdf(t *testing.T, s *impl.LightImportanceCdfSampler, seq int64) impl.CdfSample {
	t.Helper()
	sample, err := s.Sample(seq)
	if err != nil {
		t.Fatalf("Sample(%d) failed: %v", seq, err)
	}
	return sample
}

func TestNewCdfSamplerConfigAndEmptyState(t *testing.T) {
	cfg := cdfConfig()
	s := impl.NewLightImportanceCdfSampler(cfg)
	if s.Config() != cfg {
		t.Fatalf("Config() = %+v, want %+v", s.Config(), cfg)
	}
	if s.Generation() != 0 || s.TotalWeight() != 0 || len(s.Lights()) != 0 {
		t.Fatalf("initial table: generation %d, total %d, lights %d", s.Generation(), s.TotalWeight(), len(s.Lights()))
	}
	if stats := s.Stats(); stats != (impl.CdfStats{}) {
		t.Fatalf("initial stats = %+v, want zero", stats)
	}
	upsertCdfLight(t, s, "fill", 2)
	stats := s.Stats()
	if !stats.Dirty || stats.Lights != 0 {
		t.Fatalf("stats after registration = %+v, want a dirty sampler without a committed table", stats)
	}
}

func TestUpsertLightValidatesAndRoundsWeight(t *testing.T) {
	s := newCdfSampler(t)
	if err := s.UpsertLight(" ", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank light error = %v, want ErrInvalidRequest", err)
	}
	if err := s.UpsertLight("fill", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative power error = %v, want ErrInvalidRequest", err)
	}
	if err := s.UpsertLight("fill", 1); err != nil {
		t.Fatalf("valid light failed: %v", err)
	}
	upsertCdfLight(t, s, "key", 2.9)
	rebuildCdf(t, s)
	lights := s.Lights()
	if len(lights) != 2 {
		t.Fatalf("lights = %d, want 2", len(lights))
	}
	if lights[1].LightID != "key" || lights[1].Weight != 2 || lights[1].Prefix != 3 {
		t.Fatalf("key entry = %+v, want weight 2 and prefix 3", lights[1])
	}
	if got := s.TotalWeight(); got != 3 {
		t.Fatalf("total weight = %d, want 3", got)
	}
}

func TestUpsertInvalidatesUntilRebuild(t *testing.T) {
	s := newCdfSampler(t)
	upsertCdfLight(t, s, "fill", 1)
	rebuildCdf(t, s)
	first := drawCdf(t, s, 0)
	if first.LightID == "" {
		t.Fatal("first sample returned no light")
	}
	upsertCdfLight(t, s, "fill", 2)
	if !s.Stats().Dirty {
		t.Fatal("weight change did not invalidate the table")
	}
	if sample := drawCdf(t, s, 1); sample.LightID != "" {
		t.Fatalf("sample before rebuild = %+v, want an empty light", sample)
	}
	if got := s.Stats().Issued; got != 1 {
		t.Fatalf("issued after rejected sample = %d, want 1", got)
	}
	rebuildCdf(t, s)
	if got := s.Generation(); got != 2 {
		t.Fatalf("generation after second rebuild = %d, want 2", got)
	}
	again := drawCdf(t, s, 0)
	if again.LightID != "fill" {
		t.Fatalf("sample after rebuild = %+v, want fill", again)
	}
}

func TestRemoveLightInvalidatesAndDropsEntry(t *testing.T) {
	s := newCdfSampler(t)
	upsertCdfLight(t, s, "fill", 1)
	upsertCdfLight(t, s, "key", 2)
	rebuildCdf(t, s)
	if err := s.RemoveLight("fill"); err != nil {
		t.Fatalf("RemoveLight(fill) failed: %v", err)
	}
	if !s.Stats().Dirty {
		t.Fatal("removal did not invalidate the table")
	}
	if err := s.RemoveLight("ghost"); !errors.Is(err, impl.ErrLightNotFound) {
		t.Fatalf("unknown light remove error = %v, want ErrLightNotFound", err)
	}
	rebuildCdf(t, s)
	lights := s.Lights()
	if len(lights) != 1 || lights[0].LightID != "key" {
		t.Fatalf("lights after removal = %+v, want only key", lights)
	}
	if got := s.TotalWeight(); got != 2 {
		t.Fatalf("total weight = %d, want 2", got)
	}
}

func TestRebuildBuildsStrictPrefixTable(t *testing.T) {
	s := newCdfSampler(t)
	upsertCdfLight(t, s, "key", 3)
	upsertCdfLight(t, s, "fill", 1)
	rebuildCdf(t, s)
	lights := s.Lights()
	if len(lights) != 2 {
		t.Fatalf("lights = %d, want 2", len(lights))
	}
	if lights[0].LightID != "fill" || lights[0].Weight != 1 || lights[0].Prefix != 1 {
		t.Fatalf("first entry = %+v, want fill/1/1", lights[0])
	}
	if lights[1].LightID != "key" || lights[1].Weight != 3 || lights[1].Prefix != 4 {
		t.Fatalf("second entry = %+v, want key/3/4", lights[1])
	}
	if got := s.TotalWeight(); got != 4 {
		t.Fatalf("total weight = %d, want 4", got)
	}
	if got := s.Generation(); got != 1 {
		t.Fatalf("generation = %d, want 1", got)
	}
	if s.Stats().Dirty {
		t.Fatal("successful rebuild left the sampler dirty")
	}
}

func TestSampleUsesLayerAndPrefixInterval(t *testing.T) {
	s := newCdfSampler(t)
	upsertCdfLight(t, s, "fill", 1)
	upsertCdfLight(t, s, "key", 3)
	rebuildCdf(t, s)
	s.BeginFrame()
	for seq := int64(0); seq < 8; seq++ {
		sample := drawCdf(t, s, seq)
		if sample.Layer != int(seq)%8 {
			t.Fatalf("seq %d layer = %d, want %d", seq, sample.Layer, int(seq)%8)
		}
		if sample.Total != 4 {
			t.Fatalf("seq %d total = %d, want 4", seq, sample.Total)
		}
		if sample.Offset < 0 || sample.Offset >= 4 {
			t.Fatalf("seq %d offset = %d, want inside 0..3", seq, sample.Offset)
		}
		switch sample.LightID {
		case "fill":
			if sample.Offset >= 1 || sample.Weight != 1 || sample.Prefix != 1 {
				t.Fatalf("seq %d fill sample = %+v, want offset below prefix 1", seq, sample)
			}
		case "key":
			if sample.Offset < 1 || sample.Weight != 3 || sample.Prefix != 4 {
				t.Fatalf("seq %d key sample = %+v, want offset inside 1..3", seq, sample)
			}
		default:
			t.Fatalf("seq %d returned unknown light %q", seq, sample.LightID)
		}
	}
}

func TestSampleRequiresSequentialSequence(t *testing.T) {
	s := newCdfSampler(t)
	upsertCdfLight(t, s, "fill", 1)
	upsertCdfLight(t, s, "key", 3)
	rebuildCdf(t, s)
	s.BeginFrame()
	drawCdf(t, s, 0)
	drawCdf(t, s, 1)
	if _, err := s.Sample(3); !errors.Is(err, impl.ErrSequence) {
		t.Fatalf("skipped sequence error = %v, want ErrSequence", err)
	}
	if got := s.Stats().Issued; got != 2 {
		t.Fatalf("issued after rejected sequence = %d, want 2", got)
	}
	if sample := drawCdf(t, s, 2); sample.Seq != 2 {
		t.Fatalf("resumed sample = %+v, want seq 2", sample)
	}
}

func TestSampleBeforeRebuildReturnsEmptyLight(t *testing.T) {
	s := newCdfSampler(t)
	upsertCdfLight(t, s, "fill", 1)
	s.BeginFrame()
	sample, err := s.Sample(0)
	if err != nil {
		t.Fatalf("Sample before rebuild failed: %v", err)
	}
	if sample.LightID != "" {
		t.Fatalf("sample before rebuild = %+v, want an empty light", sample)
	}
	stats := s.Stats()
	if stats.Issued != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want an unadvanced sequence and one rejection", stats)
	}
	if len(s.Lights()) != 0 {
		t.Fatalf("lights before rebuild = %d, want 0", len(s.Lights()))
	}
}

func TestRebuildBudgetBlocksSampling(t *testing.T) {
	cfg := cdfConfig()
	cfg.MaxLightsPerRebuild = 2
	s := impl.NewLightImportanceCdfSampler(cfg)
	for _, id := range []string{"a", "b", "c"} {
		upsertCdfLight(t, s, id, 1)
	}
	if err := s.Rebuild(); !errors.Is(err, impl.ErrRebuildBudget) {
		t.Fatalf("over budget rebuild error = %v, want ErrRebuildBudget", err)
	}
	if !s.Stats().Dirty || s.Generation() != 0 {
		t.Fatalf("stats after failed rebuild: generation %d, dirty %v", s.Generation(), s.Stats().Dirty)
	}
	if sample := drawCdf(t, s, 0); sample.LightID != "" {
		t.Fatalf("sample after failed rebuild = %+v, want an empty light", sample)
	}
	if err := s.RemoveLight("c"); err != nil {
		t.Fatalf("RemoveLight failed: %v", err)
	}
	rebuildCdf(t, s)
	if got := s.Generation(); got != 1 {
		t.Fatalf("generation after recovered rebuild = %d, want 1", got)
	}
	if sample := drawCdf(t, s, 0); sample.LightID == "" {
		t.Fatal("sampling did not recover after a successful rebuild")
	}
}

func TestRequestBudgetPerFrame(t *testing.T) {
	cfg := cdfConfig()
	cfg.MaxRequestsPerFrame = 2
	s := impl.NewLightImportanceCdfSampler(cfg)
	upsertCdfLight(t, s, "fill", 1)
	upsertCdfLight(t, s, "key", 3)
	rebuildCdf(t, s)
	s.BeginFrame()
	drawCdf(t, s, 0)
	drawCdf(t, s, 1)
	sample, err := s.Sample(2)
	if err != nil {
		t.Fatalf("over budget sample error = %v, want nil", err)
	}
	if sample.LightID != "" {
		t.Fatalf("over budget sample = %+v, want an empty light", sample)
	}
	stats := s.Stats()
	if stats.Rejected != 1 || stats.Issued != 2 {
		t.Fatalf("stats = %+v, want one rejection and two issued samples", stats)
	}
	s.BeginFrame()
	if resumed := drawCdf(t, s, 2); resumed.Seq != 2 {
		t.Fatalf("sample after BeginFrame = %+v, want seq 2", resumed)
	}
}

func TestRebuildResetsIssuedSequence(t *testing.T) {
	s := newCdfSampler(t)
	upsertCdfLight(t, s, "fill", 1)
	rebuildCdf(t, s)
	s.BeginFrame()
	drawCdf(t, s, 0)
	drawCdf(t, s, 1)
	rebuildCdf(t, s)
	if got := s.Generation(); got != 2 {
		t.Fatalf("generation = %d, want 2", got)
	}
	if got := s.Stats().Issued; got != 0 {
		t.Fatalf("issued after rebuild = %d, want 0", got)
	}
	drawCdf(t, s, 0)
	if _, err := s.Sample(2); !errors.Is(err, impl.ErrSequence) {
		t.Fatalf("skipped sequence after rebuild error = %v, want ErrSequence", err)
	}
}

func TestDistributionMatchesWeights(t *testing.T) {
	s := newCdfSampler(t)
	upsertCdfLight(t, s, "fill", 1)
	upsertCdfLight(t, s, "key", 3)
	rebuildCdf(t, s)
	s.BeginFrame()
	const requests = 800
	counts := map[string]int{}
	for seq := int64(0); seq < requests; seq++ {
		sample := drawCdf(t, s, seq)
		counts[sample.LightID]++
		if sample.Offset < 0 || sample.Offset >= 4 {
			t.Fatalf("seq %d offset = %d, want inside 0..3", seq, sample.Offset)
		}
	}
	if counts["fill"] < 120 || counts["fill"] > 280 {
		t.Fatalf("fill hits = %d, want about a quarter of %d", counts["fill"], requests)
	}
	if counts["key"] < 520 || counts["key"] > 680 {
		t.Fatalf("key hits = %d, want about three quarters of %d", counts["key"], requests)
	}
	if counts["fill"]+counts["key"] != requests {
		t.Fatalf("hit count sum = %d, want %d", counts["fill"]+counts["key"], requests)
	}
}

func TestSamplesReproducibleAcrossSamplers(t *testing.T) {
	build := func() *impl.LightImportanceCdfSampler {
		s := newCdfSampler(t)
		upsertCdfLight(t, s, "fill", 1)
		upsertCdfLight(t, s, "key", 3)
		rebuildCdf(t, s)
		s.BeginFrame()
		return s
	}
	first := build()
	second := build()
	for seq := int64(0); seq < 64; seq++ {
		a := drawCdf(t, first, seq)
		b := drawCdf(t, second, seq)
		if a != b {
			t.Fatalf("seq %d diverged: %+v vs %+v", seq, a, b)
		}
	}
}

func TestSnapshotRestorePreservesTableAndCursor(t *testing.T) {
	s := newCdfSampler(t)
	upsertCdfLight(t, s, "fill", 1)
	upsertCdfLight(t, s, "key", 3)
	rebuildCdf(t, s)
	s.BeginFrame()
	drawCdf(t, s, 0)
	drawCdf(t, s, 1)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewLightImportanceCdfSampler(impl.CdfConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), s.Config())
	}
	if !reflect.DeepEqual(restored.Lights(), s.Lights()) {
		t.Fatalf("restored lights = %+v, want %+v", restored.Lights(), s.Lights())
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	got := drawCdf(t, restored, 2)
	if got.Seq != 2 || got.LightID == "" {
		t.Fatalf("sample after restore = %+v, want seq 2 with a light", got)
	}
}

func TestRestoreRejectsMalformedAndResetClears(t *testing.T) {
	s := newCdfSampler(t)
	upsertCdfLight(t, s, "fill", 1)
	rebuildCdf(t, s)
	s.BeginFrame()
	drawCdf(t, s, 0)
	beforeStats := s.Stats()
	beforeLights := s.Lights()
	if err := s.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if s.Stats() != beforeStats || !reflect.DeepEqual(s.Lights(), beforeLights) {
		t.Fatal("a rejected restore changed the sampler state")
	}
	if err := s.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if stats := s.Stats(); stats != (impl.CdfStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", stats)
	}
	if len(s.Lights()) != 0 || s.TotalWeight() != 0 || s.Generation() != 0 {
		t.Fatalf("table after reset: %d lights, total %d, generation %d", len(s.Lights()), s.TotalWeight(), s.Generation())
	}
	if sample := drawCdf(t, s, 0); sample.LightID != "" {
		t.Fatalf("sample after reset = %+v, want an empty light", sample)
	}
}
