package task

import (
	"errors"
	"math"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-render-03"
)

func defaultCoatConfig() impl.CoatConfig {
	return impl.CoatConfig{MinCoatRoughness: 0.05, MaxMaterialsPerFrame: 2}
}

func testCoatMaterial(name string) impl.CoatMaterial {
	return impl.CoatMaterial{
		Name:               name,
		BaseColor:          impl.RGB{R: 0.8, G: 0.6, B: 0.4},
		CoatColor:          impl.RGB{R: 0.9, G: 0.9, B: 0.9},
		BaseRoughness:      0.4,
		CoatRoughness:      0.3,
		CoatNormalStrength: 0.5,
		CoatF0:             0.04,
	}
}

func registerCoatMaterial(t *testing.T, e *impl.ClearcoatResponseEvaluator, m impl.CoatMaterial) {
	t.Helper()
	if err := e.RegisterMaterial(m); err != nil {
		t.Fatalf("RegisterMaterial(%q) failed: %v", m.Name, err)
	}
}

func coatSample(name string) impl.CoatSample {
	return impl.CoatSample{
		Material:        name,
		GeometricNormal: impl.Vec3{Z: 1},
		CoatNormal:      impl.Vec3{Z: 1},
		ViewDir:         impl.Vec3{Z: 1},
	}
}

func coatApprox(got, want float64) bool {
	return math.Abs(got-want) <= 1e-9
}

func rgbApprox(got, want impl.RGB) bool {
	return coatApprox(got.R, want.R) && coatApprox(got.G, want.G) && coatApprox(got.B, want.B)
}

func TestNewCoatEvaluatorConfigAndRegistration(t *testing.T) {
	cfg := defaultCoatConfig()
	e := impl.NewClearcoatResponseEvaluator(cfg)
	if e.Config() != cfg {
		t.Fatalf("Config() = %+v, want %+v", e.Config(), cfg)
	}
	material := testCoatMaterial("paint-a")
	registerCoatMaterial(t, e, material)
	got, ok := e.Material("paint-a")
	if !ok || got != material {
		t.Fatalf("Material(paint-a) = %+v/%v, want %+v", got, ok, material)
	}
	if stats := e.Stats(); stats.Materials != 1 || stats.Evaluations != 0 {
		t.Fatalf("stats = %+v, want one material and no evaluations", stats)
	}
}

func TestRegisterMaterialValidationAndDuplicates(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	invalid := []impl.CoatMaterial{
		{},
		{Name: "bad-roughness", BaseRoughness: -0.1, CoatRoughness: 0.2},
		{Name: "bad-f0", CoatF0: 2},
		{Name: "bad-color", BaseColor: impl.RGB{R: 1.5}},
		{Name: "bad-strength", CoatNormalStrength: 1.5},
	}
	for _, m := range invalid {
		if err := e.RegisterMaterial(m); !errors.Is(err, impl.ErrInvalidMaterial) {
			t.Fatalf("RegisterMaterial(%+v) error = %v, want ErrInvalidMaterial", m, err)
		}
	}
	material := testCoatMaterial("paint-a")
	registerCoatMaterial(t, e, material)
	if err := e.RegisterMaterial(material); !errors.Is(err, impl.ErrMaterialExists) {
		t.Fatalf("duplicate material error = %v, want ErrMaterialExists", err)
	}
	if got, ok := e.Material("paint-a"); !ok || got != material {
		t.Fatalf("duplicate registration changed material to %+v", got)
	}
}

func TestMaterialLookupAndRemove(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	material := testCoatMaterial("paint-a")
	registerCoatMaterial(t, e, material)
	if _, ok := e.Material("paint-b"); ok {
		t.Fatal("Material(paint-b) reported an unregistered material")
	}
	if err := e.RemoveMaterial("paint-a"); err != nil {
		t.Fatalf("RemoveMaterial failed: %v", err)
	}
	if _, ok := e.Material("paint-a"); ok {
		t.Fatal("Material(paint-a) still exists after removal")
	}
	if err := e.RemoveMaterial("paint-a"); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("second remove error = %v, want ErrMaterialNotFound", err)
	}
}

func TestBlendNormalUsesFullCoatStrength(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	material := testCoatMaterial("full-coat")
	material.CoatNormalStrength = 1
	registerCoatMaterial(t, e, material)
	blended, err := e.BlendNormal("full-coat", impl.Vec3{Z: 1}, impl.Vec3{X: 1})
	if err != nil {
		t.Fatalf("BlendNormal failed: %v", err)
	}
	if !coatApprox(blended.X, 1) || !coatApprox(blended.Y, 0) || !coatApprox(blended.Z, 0) {
		t.Fatalf("blended normal = %+v, want the coat normal", blended)
	}
}

func TestBlendNormalMidStrengthNormalizes(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	material := testCoatMaterial("quarter-coat")
	material.CoatNormalStrength = 0.25
	registerCoatMaterial(t, e, material)
	blended, err := e.BlendNormal("quarter-coat", impl.Vec3{Z: 1}, impl.Vec3{X: 1})
	if err != nil {
		t.Fatalf("BlendNormal failed: %v", err)
	}
	length := math.Sqrt(blended.X*blended.X + blended.Y*blended.Y + blended.Z*blended.Z)
	if !coatApprox(length, 1) {
		t.Fatalf("blended normal length = %v, want 1", length)
	}
	if !coatApprox(blended.X/blended.Z, 0.25) {
		t.Fatalf("blend ratio = %v, want 0.25", blended.X/blended.Z)
	}
	if _, err := e.BlendNormal("quarter-coat", impl.Vec3{}, impl.Vec3{Z: 1}); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("zero geometric normal error = %v, want ErrInvalidSample", err)
	}
	if _, err := e.BlendNormal("missing", impl.Vec3{Z: 1}, impl.Vec3{Z: 1}); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown material blend error = %v, want ErrMaterialNotFound", err)
	}
}

func TestFresnelWeightEndpoints(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	registerCoatMaterial(t, e, testCoatMaterial("paint-a"))
	cases := []struct {
		cos  float64
		want float64
	}{
		{cos: 1, want: 0.04},
		{cos: 0, want: 1},
		{cos: -3, want: 1},
		{cos: 3, want: 0.04},
	}
	for _, tc := range cases {
		got, err := e.FresnelWeight("paint-a", tc.cos)
		if err != nil {
			t.Fatalf("FresnelWeight(%v) failed: %v", tc.cos, err)
		}
		if !coatApprox(got, tc.want) {
			t.Fatalf("FresnelWeight(%v) = %v, want %v", tc.cos, got, tc.want)
		}
	}
	if _, err := e.FresnelWeight("missing", 1); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown material fresnel error = %v, want ErrMaterialNotFound", err)
	}
}

func TestFresnelWeightIsMonotonic(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	registerCoatMaterial(t, e, testCoatMaterial("paint-a"))
	previous, err := e.FresnelWeight("paint-a", 1)
	if err != nil {
		t.Fatalf("FresnelWeight failed: %v", err)
	}
	for step := 1; step <= 20; step++ {
		cos := 1 - float64(step)*0.05
		weight, err := e.FresnelWeight("paint-a", cos)
		if err != nil {
			t.Fatalf("FresnelWeight(%v) failed: %v", cos, err)
		}
		if weight < previous-1e-12 {
			t.Fatalf("weight dropped from %v to %v at cosine %v", previous, weight, cos)
		}
		previous = weight
	}
	if !coatApprox(previous, 1) {
		t.Fatalf("grazing weight = %v, want 1", previous)
	}
}

func TestEvaluateProducesTwoLayerResponse(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	registerCoatMaterial(t, e, testCoatMaterial("paint-a"))
	response, err := e.Evaluate(coatSample("paint-a"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !response.Updated || response.Material != "paint-a" {
		t.Fatalf("response header = %+v, want an updated paint-a response", response)
	}
	if !rgbApprox(response.CoatReflect, impl.RGB{R: 0.036, G: 0.036, B: 0.036}) {
		t.Fatalf("coat reflect = %+v, want 0.036 per channel", response.CoatReflect)
	}
	if !rgbApprox(response.BaseReflect, impl.RGB{R: 0.768, G: 0.576, B: 0.384}) {
		t.Fatalf("base reflect = %+v, want the base color scaled by 0.96", response.BaseReflect)
	}
	if !rgbApprox(response.BaseDiffuse, impl.RGB{R: 0.8, G: 0.6, B: 0.4}) {
		t.Fatalf("base diffuse = %+v, want the full base color", response.BaseDiffuse)
	}
	if !coatApprox(response.Energy, 1) {
		t.Fatalf("energy = %v, want 1", response.Energy)
	}
	if !coatApprox(response.BaseWidth, 0.4) || !coatApprox(response.CoatWidth, 0.3) {
		t.Fatalf("widths = %v/%v, want 0.4/0.3", response.BaseWidth, response.CoatWidth)
	}
}

func TestEvaluateRejectsUnknownAndInvalidInput(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	registerCoatMaterial(t, e, testCoatMaterial("paint-a"))
	if _, err := e.Evaluate(coatSample("paint-b")); !errors.Is(err, impl.ErrMaterialNotFound) {
		t.Fatalf("unknown material error = %v, want ErrMaterialNotFound", err)
	}
	bad := coatSample("paint-a")
	bad.ViewDir = impl.Vec3{}
	if _, err := e.Evaluate(bad); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("zero view error = %v, want ErrInvalidSample", err)
	}
	bad = coatSample("paint-a")
	bad.GeometricNormal = impl.Vec3{}
	if _, err := e.Evaluate(bad); !errors.Is(err, impl.ErrInvalidSample) {
		t.Fatalf("zero normal error = %v, want ErrInvalidSample", err)
	}
	if stats := e.Stats(); stats.Evaluations != 0 {
		t.Fatalf("evaluations after rejected samples = %d, want 0", stats.Evaluations)
	}
}

func TestEnergyNeverExceedsIncident(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	registerCoatMaterial(t, e, testCoatMaterial("paint-a"))
	sample := coatSample("paint-a")
	sample.ViewDir = impl.Vec3{X: 1}
	response, err := e.Evaluate(sample)
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if response.Energy > 1+1e-9 || response.Energy < 0 {
		t.Fatalf("grazing energy = %v, want inside the incident energy", response.Energy)
	}
	if !coatApprox(response.CoatReflect.R, 0.9) {
		t.Fatalf("grazing coat reflect = %v, want the full coat color", response.CoatReflect.R)
	}
}

func TestHighlightWidthsFollowRoughness(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	material := testCoatMaterial("paint-a")
	material.BaseRoughness = 0.55
	material.CoatRoughness = 0.22
	registerCoatMaterial(t, e, material)
	response, err := e.Evaluate(coatSample("paint-a"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	if !coatApprox(response.BaseWidth, 0.55) {
		t.Fatalf("base width = %v, want 0.55", response.BaseWidth)
	}
	if !coatApprox(response.CoatWidth, 0.22) {
		t.Fatalf("coat width = %v, want 0.22", response.CoatWidth)
	}
}

func TestEvaluateFrameHonorsMaterialBudget(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	for _, name := range []string{"paint-a", "paint-b", "paint-c"} {
		registerCoatMaterial(t, e, testCoatMaterial(name))
	}
	samples := []impl.CoatSample{coatSample("paint-a"), coatSample("paint-b"), coatSample("paint-c")}
	responses, err := e.EvaluateFrame(samples)
	if err != nil {
		t.Fatalf("EvaluateFrame failed: %v", err)
	}
	if len(responses) != 3 {
		t.Fatalf("responses = %d, want 3", len(responses))
	}
	if !responses[0].Updated || !responses[1].Updated {
		t.Fatalf("first two responses = %+v/%+v, want updated", responses[0], responses[1])
	}
	if responses[2].Updated {
		t.Fatalf("third response = %+v, want a budget skip", responses[2])
	}
	stats := e.Stats()
	if stats.BudgetSkipped != 1 || stats.Frame != 1 || stats.FrameEvaluations != 2 {
		t.Fatalf("stats = %+v, want one skip and two frame evaluations", stats)
	}
}

func TestEvaluateFrameKeepsLastResponseForSkipped(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	for _, name := range []string{"paint-a", "paint-b", "paint-c"} {
		registerCoatMaterial(t, e, testCoatMaterial(name))
	}
	if _, err := e.Evaluate(coatSample("paint-c")); err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	last, ok := e.LastResponse("paint-c")
	if !ok {
		t.Fatal("LastResponse missed the evaluated material")
	}
	responses, err := e.EvaluateFrame([]impl.CoatSample{coatSample("paint-a"), coatSample("paint-b"), coatSample("paint-c")})
	if err != nil {
		t.Fatalf("EvaluateFrame failed: %v", err)
	}
	want := last
	want.Updated = false
	if responses[2] != want {
		t.Fatalf("skipped response = %+v, want the last response %+v", responses[2], want)
	}
}

func TestConcurrentEvaluateIsAtomic(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	registerCoatMaterial(t, e, testCoatMaterial("paint-a"))
	const workers = 32
	var wg sync.WaitGroup
	responses := make(chan impl.CoatResponse, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			response, err := e.Evaluate(coatSample("paint-a"))
			responses <- response
			errs <- err
		}()
	}
	wg.Wait()
	close(responses)
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent evaluate error = %v, want nil", err)
		}
	}
	var first impl.CoatResponse
	count := 0
	for response := range responses {
		if !response.Updated {
			t.Fatal("concurrent evaluate returned a non updated response")
		}
		if count == 0 {
			first = response
		} else if response != first {
			t.Fatalf("responses diverged: %+v vs %+v", response, first)
		}
		count++
	}
	if count != workers {
		t.Fatalf("responses = %d, want %d", count, workers)
	}
	if stats := e.Stats(); stats.Evaluations != workers {
		t.Fatalf("evaluations = %d, want %d", stats.Evaluations, workers)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	e := impl.NewClearcoatResponseEvaluator(defaultCoatConfig())
	registerCoatMaterial(t, e, testCoatMaterial("paint-a"))
	registerCoatMaterial(t, e, testCoatMaterial("paint-b"))
	first, err := e.Evaluate(coatSample("paint-a"))
	if err != nil {
		t.Fatalf("Evaluate failed: %v", err)
	}
	data, err := e.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewClearcoatResponseEvaluator(impl.CoatConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != e.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), e.Config())
	}
	gotMaterial, ok := restored.Material("paint-a")
	if !ok || gotMaterial != testCoatMaterial("paint-a") {
		t.Fatalf("restored material = %+v/%v, want the registered material", gotMaterial, ok)
	}
	gotLast, ok := restored.LastResponse("paint-a")
	if !ok || gotLast != first {
		t.Fatalf("restored last response = %+v/%v, want %+v", gotLast, ok, first)
	}
	if restored.Stats() != e.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), e.Stats())
	}
	before := restored.Stats()
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Stats() != before {
		t.Fatal("a rejected restore changed the evaluator state")
	}
	source, err := e.Evaluate(coatSample("paint-b"))
	if err != nil {
		t.Fatalf("source evaluate failed: %v", err)
	}
	clone, err := restored.Evaluate(coatSample("paint-b"))
	if err != nil {
		t.Fatalf("restored evaluate failed: %v", err)
	}
	if clone != source {
		t.Fatalf("restored response = %+v, want %+v", clone, source)
	}
}
