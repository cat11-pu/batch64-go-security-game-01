package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch64-go-game-render-05"
)

func penumbraConfig() impl.PenumbraConfig {
	return impl.PenumbraConfig{
		SearchRadius:         1,
		MaxReceiversPerFrame: 2,
		MaxSamplesPerPixel:   8,
		MinSamples:           2,
		MaxSamples:           8,
		LightSize:            0.5,
		BandWidth:            0.125,
	}
}

func newPenumbraScheduler(t *testing.T) *impl.PenumbraSampleScheduler {
	t.Helper()
	return impl.NewPenumbraSampleScheduler(penumbraConfig())
}

func uniformDepth(width, height int, depth float64) []float64 {
	out := make([]float64, width*height)
	for i := range out {
		out[i] = depth
	}
	return out
}

func mustSetShadowMap(t *testing.T, s *impl.PenumbraSampleScheduler, width, height int, depth []float64) {
	t.Helper()
	if err := s.SetShadowMap(width, height, depth); err != nil {
		t.Fatalf("SetShadowMap(%d, %d) failed: %v", width, height, err)
	}
}

func mustAddReceiver(t *testing.T, s *impl.PenumbraSampleScheduler, x, y int, depth float64) int {
	t.Helper()
	id, err := s.AddReceiver(x, y, depth)
	if err != nil {
		t.Fatalf("AddReceiver(%d, %d, %v) failed: %v", x, y, depth, err)
	}
	return id
}

func mustProcessReceiver(t *testing.T, s *impl.PenumbraSampleScheduler, id int) impl.PenumbraResult {
	t.Helper()
	result, err := s.ProcessReceiver(id)
	if err != nil {
		t.Fatalf("ProcessReceiver(%d) failed: %v", id, err)
	}
	return result
}

func TestNewSchedulerConfigAndShadowMap(t *testing.T) {
	cfg := penumbraConfig()
	s := impl.NewPenumbraSampleScheduler(cfg)
	if s.Config() != cfg {
		t.Fatalf("Config() = %+v, want %+v", s.Config(), cfg)
	}
	if s.Generation() != 0 {
		t.Fatalf("initial generation = %d, want 0", s.Generation())
	}
	if stats := s.Stats(); stats != (impl.PenumbraStats{}) {
		t.Fatalf("initial stats = %+v, want zero", stats)
	}
	mustSetShadowMap(t, s, 5, 5, uniformDepth(5, 5, 0.2))
	if got := s.Generation(); got != 1 {
		t.Fatalf("generation after map set = %d, want 1", got)
	}
	stats := s.Stats()
	if stats.MapGeneration != 1 || stats.MapWidth != 5 || stats.MapHeight != 5 {
		t.Fatalf("stats after map set = %+v, want a 5x5 generation 1 map", stats)
	}
}

func TestSetShadowMapValidatesLayout(t *testing.T) {
	s := newPenumbraScheduler(t)
	if err := s.SetShadowMap(2, 2, make([]float64, 3)); !errors.Is(err, impl.ErrInvalidShadowMap) {
		t.Fatalf("short depth array error = %v, want ErrInvalidShadowMap", err)
	}
	if err := s.SetShadowMap(0, 2, nil); !errors.Is(err, impl.ErrInvalidShadowMap) {
		t.Fatalf("zero width error = %v, want ErrInvalidShadowMap", err)
	}
	bad := uniformDepth(2, 2, 0.5)
	bad[1] = 0
	if err := s.SetShadowMap(2, 2, bad); !errors.Is(err, impl.ErrInvalidShadowMap) {
		t.Fatalf("zero depth error = %v, want ErrInvalidShadowMap", err)
	}
	bad[1] = 1.5
	if err := s.SetShadowMap(2, 2, bad); !errors.Is(err, impl.ErrInvalidShadowMap) {
		t.Fatalf("depth above one error = %v, want ErrInvalidShadowMap", err)
	}
	mustSetShadowMap(t, s, 3, 3, uniformDepth(3, 3, 0.5))
	mustSetShadowMap(t, s, 3, 3, uniformDepth(3, 3, 0.6))
	if got := s.Generation(); got != 2 {
		t.Fatalf("generation after two maps = %d, want 2", got)
	}
}

func TestAddReceiverValidatesBoundsAndDepth(t *testing.T) {
	s := newPenumbraScheduler(t)
	if _, err := s.AddReceiver(0, 0, 0.5); !errors.Is(err, impl.ErrNoShadowMap) {
		t.Fatalf("receiver without map error = %v, want ErrNoShadowMap", err)
	}
	mustSetShadowMap(t, s, 5, 5, uniformDepth(5, 5, 0.2))
	if _, err := s.AddReceiver(-1, 0, 0.5); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("negative x error = %v, want ErrOutOfBounds", err)
	}
	if _, err := s.AddReceiver(5, 0, 0.5); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("x at width error = %v, want ErrOutOfBounds", err)
	}
	if _, err := s.AddReceiver(0, 5, 0.5); !errors.Is(err, impl.ErrOutOfBounds) {
		t.Fatalf("y at height error = %v, want ErrOutOfBounds", err)
	}
	if _, err := s.AddReceiver(0, 0, 0); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("zero receiver depth error = %v, want ErrInvalidInput", err)
	}
	if _, err := s.AddReceiver(0, 0, 1.1); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("receiver depth above one error = %v, want ErrInvalidInput", err)
	}
	first := mustAddReceiver(t, s, 2, 2, 0.5)
	second := mustAddReceiver(t, s, 3, 3, 0.6)
	if first != 0 || second != 1 {
		t.Fatalf("receiver ids = %d/%d, want 0/1", first, second)
	}
}

func TestReceiverLookupReturnsRegisteredPoint(t *testing.T) {
	s := newPenumbraScheduler(t)
	mustSetShadowMap(t, s, 5, 5, uniformDepth(5, 5, 0.2))
	mustAddReceiver(t, s, 2, 3, 0.55)
	receiver, ok := s.Receiver(0)
	if !ok {
		t.Fatal("Receiver(0) missed the registered receiver")
	}
	want := impl.Receiver{ID: 0, X: 2, Y: 3, Depth: 0.55}
	if receiver != want {
		t.Fatalf("Receiver(0) = %+v, want %+v", receiver, want)
	}
	if _, ok := s.Receiver(1); ok {
		t.Fatal("Receiver(1) reported an unregistered receiver")
	}
}

func TestCloseOccluderUsesLowestSampleBand(t *testing.T) {
	s := newPenumbraScheduler(t)
	mustSetShadowMap(t, s, 7, 7, uniformDepth(7, 7, 0.45))
	mustAddReceiver(t, s, 3, 3, 0.5)
	result := mustProcessReceiver(t, s, 0)
	if result.Occluders != 8 {
		t.Fatalf("occluders = %d, want the eight neighbours", result.Occluders)
	}
	if !result.Updated || result.ReceiverID != 0 {
		t.Fatalf("result header = %+v, want an updated receiver 0 result", result)
	}
	if result.PenumbraWidth <= 0 || result.PenumbraWidth >= 0.125 {
		t.Fatalf("penumbra width = %v, want a thin penumbra below one band", result.PenumbraWidth)
	}
	if result.SampleCount != 2 {
		t.Fatalf("sample count = %d, want the minimum band 2", result.SampleCount)
	}
	if result.LitFraction != 0 {
		t.Fatalf("lit fraction = %v, want 0 for fully closer neighbours", result.LitFraction)
	}
}

func TestDistantOccluderRaisesSampleBand(t *testing.T) {
	s := newPenumbraScheduler(t)
	mustSetShadowMap(t, s, 7, 7, uniformDepth(7, 7, 0.25))
	mustAddReceiver(t, s, 3, 3, 0.5)
	result := mustProcessReceiver(t, s, 0)
	if !floatApprox(result.AverageOccluderDepth, 0.25) {
		t.Fatalf("average occluder depth = %v, want 0.25", result.AverageOccluderDepth)
	}
	if !floatApprox(result.PenumbraWidth, 0.5) {
		t.Fatalf("penumbra width = %v, want 0.5", result.PenumbraWidth)
	}
	if result.SampleCount != 6 {
		t.Fatalf("sample count = %d, want band 6", result.SampleCount)
	}
}

func TestSampleCountCappedByPixelBudget(t *testing.T) {
	cfg := penumbraConfig()
	cfg.MaxSamplesPerPixel = 3
	s := impl.NewPenumbraSampleScheduler(cfg)
	mustSetShadowMap(t, s, 7, 7, uniformDepth(7, 7, 0.25))
	mustAddReceiver(t, s, 3, 3, 0.5)
	result := mustProcessReceiver(t, s, 0)
	if result.SampleCount != 3 {
		t.Fatalf("sample count = %d, want the per pixel cap 3", result.SampleCount)
	}
}

func TestAllCloserNeighboursAreFullyOccluded(t *testing.T) {
	s := newPenumbraScheduler(t)
	mustSetShadowMap(t, s, 7, 7, uniformDepth(7, 7, 0.2))
	mustAddReceiver(t, s, 3, 3, 0.6)
	result := mustProcessReceiver(t, s, 0)
	if result.SampleCount != 8 {
		t.Fatalf("sample count = %d, want the maximum band 8", result.SampleCount)
	}
	if result.LitFraction != 0 {
		t.Fatalf("lit fraction = %v, want 0", result.LitFraction)
	}
	if stats := s.Stats(); stats.Samples != 8 || stats.Processed != 1 {
		t.Fatalf("stats = %+v, want eight samples and one receiver", stats)
	}
}

func TestMixedNeighboursGivePartialLitFraction(t *testing.T) {
	s := newPenumbraScheduler(t)
	depth := make([]float64, 7*7)
	for y := 0; y < 7; y++ {
		for x := 0; x < 7; x++ {
			if (x+y)%2 == 0 {
				depth[y*7+x] = 0.2
			} else {
				depth[y*7+x] = 0.8
			}
		}
	}
	mustSetShadowMap(t, s, 7, 7, depth)
	mustAddReceiver(t, s, 3, 3, 0.5)
	result := mustProcessReceiver(t, s, 0)
	if result.Occluders != 4 {
		t.Fatalf("occluders = %d, want four closer neighbours", result.Occluders)
	}
	if result.LitFraction <= 0 || result.LitFraction >= 1 {
		t.Fatalf("lit fraction = %v, want a partial value", result.LitFraction)
	}
}

func TestProcessReceiverRejectsUnknownID(t *testing.T) {
	s := newPenumbraScheduler(t)
	mustSetShadowMap(t, s, 5, 5, uniformDepth(5, 5, 0.2))
	if _, err := s.ProcessReceiver(99); !errors.Is(err, impl.ErrReceiverNotFound) {
		t.Fatalf("unknown receiver error = %v, want ErrReceiverNotFound", err)
	}
	if _, ok := s.Result(99); ok {
		t.Fatal("Result(99) reported a result for an unknown receiver")
	}
}

func TestProcessFrameHonorsReceiverBudget(t *testing.T) {
	s := newPenumbraScheduler(t)
	mustSetShadowMap(t, s, 7, 7, uniformDepth(7, 7, 0.25))
	mustAddReceiver(t, s, 3, 3, 0.5)
	mustAddReceiver(t, s, 2, 2, 0.5)
	mustAddReceiver(t, s, 4, 4, 0.5)
	first, err := s.ProcessFrame()
	if err != nil {
		t.Fatalf("first ProcessFrame failed: %v", err)
	}
	if len(first) != 2 {
		t.Fatalf("first frame results = %d, want 2", len(first))
	}
	if _, ok := s.Result(2); ok {
		t.Fatal("the third receiver has a result before it was processed")
	}
	stats := s.Stats()
	if stats.FrameProcessed != 2 || stats.Skipped != 1 || stats.Processed != 2 {
		t.Fatalf("stats after first frame = %+v, want two processed and one skipped", stats)
	}
	second, err := s.ProcessFrame()
	if err != nil {
		t.Fatalf("second ProcessFrame failed: %v", err)
	}
	if len(second) != 1 || second[0].ReceiverID != 2 {
		t.Fatalf("second frame = %+v, want only receiver 2", second)
	}
	if stats := s.Stats(); stats.Skipped != 0 || stats.Processed != 3 {
		t.Fatalf("stats after second frame = %+v, want all receivers processed", stats)
	}
}

func TestBeginFrameResetsCursor(t *testing.T) {
	s := newPenumbraScheduler(t)
	mustSetShadowMap(t, s, 7, 7, uniformDepth(7, 7, 0.25))
	for i := 0; i < 3; i++ {
		mustAddReceiver(t, s, 2+i, 2+i, 0.5)
	}
	if _, err := s.ProcessFrame(); err != nil {
		t.Fatalf("first ProcessFrame failed: %v", err)
	}
	if _, err := s.ProcessFrame(); err != nil {
		t.Fatalf("second ProcessFrame failed: %v", err)
	}
	s.BeginFrame()
	frame, err := s.ProcessFrame()
	if err != nil {
		t.Fatalf("ProcessFrame after BeginFrame failed: %v", err)
	}
	if len(frame) != 2 || frame[0].ReceiverID != 0 {
		t.Fatalf("frame after BeginFrame = %+v, want receivers 0 and 1 again", frame)
	}
	if stats := s.Stats(); stats.FrameProcessed != 2 {
		t.Fatalf("frame processed = %d, want 2 after BeginFrame", stats.FrameProcessed)
	}
}

func TestRotationIsDeterministicAndBounded(t *testing.T) {
	s := newPenumbraScheduler(t)
	first := s.RotationFor(3, 3)
	second := s.RotationFor(3, 3)
	if first != second {
		t.Fatalf("rotation for one pixel changed: %v vs %v", first, second)
	}
	if first < 0 || first >= 2*math.Pi {
		t.Fatalf("rotation = %v, want inside one turn", first)
	}
	seen := map[float64]bool{}
	for _, pixel := range [][2]int{{0, 0}, {1, 0}, {2, 0}, {3, 1}, {5, 4}} {
		angle := s.RotationFor(pixel[0], pixel[1])
		if angle < 0 || angle >= 2*math.Pi {
			t.Fatalf("rotation at %v = %v, want inside one turn", pixel, angle)
		}
		seen[angle] = true
	}
	if len(seen) < 2 {
		t.Fatalf("all sampled pixels share rotation %v, want per pixel variation", seen)
	}
}

func TestSnapshotRestorePreservesSchedulerState(t *testing.T) {
	cfg := penumbraConfig()
	cfg.MaxReceiversPerFrame = 1
	s := impl.NewPenumbraSampleScheduler(cfg)
	mustSetShadowMap(t, s, 7, 7, uniformDepth(7, 7, 0.25))
	mustAddReceiver(t, s, 3, 3, 0.5)
	mustAddReceiver(t, s, 2, 2, 0.5)
	mustAddReceiver(t, s, 4, 4, 0.5)
	if _, err := s.ProcessFrame(); err != nil {
		t.Fatalf("ProcessFrame failed: %v", err)
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewPenumbraSampleScheduler(impl.PenumbraConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != s.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), s.Config())
	}
	if restored.Generation() != s.Generation() {
		t.Fatalf("restored generation = %d, want %d", restored.Generation(), s.Generation())
	}
	firstReceiver, ok := s.Receiver(1)
	if !ok {
		t.Fatal("source scheduler lost receiver 1")
	}
	gotReceiver, ok := restored.Receiver(1)
	if !ok || gotReceiver != firstReceiver {
		t.Fatalf("restored receiver = %+v/%v, want %+v", gotReceiver, ok, firstReceiver)
	}
	sourceResult, ok := s.Result(0)
	if !ok {
		t.Fatal("source scheduler has no result for receiver 0")
	}
	gotResult, ok := restored.Result(0)
	if !ok || gotResult != sourceResult {
		t.Fatalf("restored result = %+v/%v, want %+v", gotResult, ok, sourceResult)
	}
	if restored.Stats() != s.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), s.Stats())
	}
	next, err := restored.ProcessFrame()
	if err != nil {
		t.Fatalf("ProcessFrame after restore failed: %v", err)
	}
	if len(next) != 1 || next[0].ReceiverID != 1 {
		t.Fatalf("frame after restore = %+v, want receiver 1 from the restored cursor", next)
	}
	before := restored.Stats()
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != before {
		t.Fatal("a rejected restore changed the scheduler state")
	}
}

func TestSchedulingIsDeterministicAcrossSchedulers(t *testing.T) {
	depth := make([]float64, 7*7)
	for y := 0; y < 7; y++ {
		for x := 0; x < 7; x++ {
			if (x+y)%3 == 0 {
				depth[y*7+x] = 0.3
			} else {
				depth[y*7+x] = 0.7
			}
		}
	}
	build := func() *impl.PenumbraSampleScheduler {
		s := newPenumbraScheduler(t)
		mustSetShadowMap(t, s, 7, 7, depth)
		mustAddReceiver(t, s, 3, 3, 0.5)
		mustAddReceiver(t, s, 2, 2, 0.55)
		return s
	}
	first := build()
	second := build()
	if a, b := mustProcessReceiver(t, first, 0), mustProcessReceiver(t, second, 0); a != b {
		t.Fatalf("receiver results differ: %+v vs %+v", a, b)
	}
	a, err := first.ProcessFrame()
	if err != nil {
		t.Fatalf("first ProcessFrame failed: %v", err)
	}
	b, err := second.ProcessFrame()
	if err != nil {
		t.Fatalf("second ProcessFrame failed: %v", err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("frame results differ:\n%+v\n%+v", a, b)
	}
}

func floatApprox(got, want float64) bool {
	return math.Abs(got-want) <= 1e-9
}
