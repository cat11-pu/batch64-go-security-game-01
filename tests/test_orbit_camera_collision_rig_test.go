package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch64-go-game-render-02"
)

func defaultOrbitConfig() impl.CameraConfig {
	return impl.CameraConfig{
		MinPitch:      -30,
		MaxPitch:      60,
		MinDistance:   1,
		MaxDistance:   10,
		StartDistance: 7,
		SampleSpacing: 1,
		MaxSamples:    10,
		MinClearance:  0.25,
		ExtendStep:    0.5,
		ClearFrames:   3,
	}
}

func orbitTarget() impl.Vec3 {
	return impl.Vec3{X: 1, Y: 2, Z: 3}
}

func newOrbitRig(t *testing.T) *impl.OrbitCameraCollisionRig {
	t.Helper()
	return impl.NewOrbitCameraCollisionRig(defaultOrbitConfig(), orbitTarget())
}

func mustApplyOrbitInput(t *testing.T, r *impl.OrbitCameraCollisionRig, in impl.OrbitInput) {
	t.Helper()
	if err := r.ApplyInput(in); err != nil {
		t.Fatalf("ApplyInput(%+v) failed: %v", in, err)
	}
}

func mustTickOrbitRig(t *testing.T, r *impl.OrbitCameraCollisionRig) impl.CameraState {
	t.Helper()
	state, err := r.Tick()
	if err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	return state
}

func orbitApprox(got, want float64) bool {
	return math.Abs(got-want) <= 1e-9
}

func TestNewOrbitRigInitialState(t *testing.T) {
	cfg := defaultOrbitConfig()
	r := impl.NewOrbitCameraCollisionRig(cfg, orbitTarget())
	if r.Config() != cfg {
		t.Fatalf("Config() = %+v, want %+v", r.Config(), cfg)
	}
	state := r.State()
	if state.Yaw != 0 || state.Pitch != 0 || state.Frame != 0 {
		t.Fatalf("initial angles or frame = %+v, want zero", state)
	}
	if !orbitApprox(state.Desired, 7) || !orbitApprox(state.Actual, 7) {
		t.Fatalf("initial arm lengths = %+v, want 7 and 7", state)
	}
	dir := r.ArmDirection()
	if !orbitApprox(dir.X, 0) || !orbitApprox(dir.Y, 0) || !orbitApprox(dir.Z, 1) {
		t.Fatalf("initial arm direction = %+v, want +Z", dir)
	}
	eye := r.EyePosition()
	if !orbitApprox(eye.X, 1) || !orbitApprox(eye.Y, 2) || !orbitApprox(eye.Z, 10) {
		t.Fatalf("initial eye position = %+v, want (1, 2, 10)", eye)
	}
}

func TestApplyInputClampsPitchAndWrapsYaw(t *testing.T) {
	r := newOrbitRig(t)
	mustApplyOrbitInput(t, r, impl.OrbitInput{YawDelta: -30, PitchDelta: 100})
	state := mustTickOrbitRig(t, r)
	if !orbitApprox(state.Yaw, 330) {
		t.Fatalf("yaw = %v, want 330", state.Yaw)
	}
	if !orbitApprox(state.Pitch, 60) {
		t.Fatalf("pitch = %v, want 60", state.Pitch)
	}
}

func TestZoomClampsDesiredArm(t *testing.T) {
	r := newOrbitRig(t)
	mustApplyOrbitInput(t, r, impl.OrbitInput{ZoomDelta: 100})
	if got := r.State().Desired; !orbitApprox(got, 10) {
		t.Fatalf("desired after zoom in = %v, want 10", got)
	}
	mustApplyOrbitInput(t, r, impl.OrbitInput{ZoomDelta: -1000})
	if got := r.State().Desired; !orbitApprox(got, 1) {
		t.Fatalf("desired after zoom out = %v, want 1", got)
	}
	state := mustTickOrbitRig(t, r)
	if !orbitApprox(state.Actual, 1) {
		t.Fatalf("actual after shrinking desired = %v, want 1", state.Actual)
	}
}

func TestTickWithoutObstructionKeepsDesiredArm(t *testing.T) {
	r := newOrbitRig(t)
	state := mustTickOrbitRig(t, r)
	if !orbitApprox(state.Actual, 7) || !orbitApprox(state.Desired, 7) {
		t.Fatalf("state = %+v, want arm 7", state)
	}
	stats := r.Stats()
	if stats.Frames != 1 || stats.Retractions != 0 || stats.Extensions != 0 {
		t.Fatalf("stats = %+v, want one frame without movement", stats)
	}
}

func TestObstructionRetractsActualArmSameFrame(t *testing.T) {
	r := newOrbitRig(t)
	mustApplyOrbitInput(t, r, impl.OrbitInput{ZoomDelta: -2})
	profile := []impl.ArmSample{{}, {}, {Distance: 3, Hit: true}}
	if err := r.SetObstructionProfile(profile); err != nil {
		t.Fatalf("SetObstructionProfile failed: %v", err)
	}
	state := mustTickOrbitRig(t, r)
	if !orbitApprox(state.Actual, 2.75) {
		t.Fatalf("actual after obstruction = %v, want 2.75", state.Actual)
	}
	stats := r.Stats()
	if stats.Retractions != 1 || stats.SamplesTaken != 3 {
		t.Fatalf("stats = %+v, want one retraction and three samples", stats)
	}
}

func TestFirstApplicableHitWinsAlongArm(t *testing.T) {
	r := newOrbitRig(t)
	mustApplyOrbitInput(t, r, impl.OrbitInput{ZoomDelta: -2})
	profile := []impl.ArmSample{{}, {Distance: 2, Hit: true}, {Distance: 1, Hit: true}}
	if err := r.SetObstructionProfile(profile); err != nil {
		t.Fatalf("SetObstructionProfile failed: %v", err)
	}
	state := mustTickOrbitRig(t, r)
	if !orbitApprox(state.Actual, 1.75) {
		t.Fatalf("actual = %v, want 1.75 from the first applicable hit", state.Actual)
	}
}

func TestSamplingBudgetLimitsArmReach(t *testing.T) {
	cfg := defaultOrbitConfig()
	cfg.StartDistance = 10
	cfg.MaxSamples = 2
	r := impl.NewOrbitCameraCollisionRig(cfg, orbitTarget())
	profile := []impl.ArmSample{{}, {}, {}, {}, {Distance: 5, Hit: true}}
	if err := r.SetObstructionProfile(profile); err != nil {
		t.Fatalf("SetObstructionProfile failed: %v", err)
	}
	state := mustTickOrbitRig(t, r)
	if !orbitApprox(state.Actual, 10) {
		t.Fatalf("actual = %v, want 10 when the hit sits beyond the sample budget", state.Actual)
	}
	stats := r.Stats()
	if stats.SamplesTaken != 2 || stats.Extensions != 0 {
		t.Fatalf("stats = %+v, want two samples and no extension", stats)
	}
}

func TestSamplingBudgetBlocksExtension(t *testing.T) {
	cfg := defaultOrbitConfig()
	cfg.StartDistance = 10
	cfg.MaxSamples = 2
	cfg.ClearFrames = 1
	r := impl.NewOrbitCameraCollisionRig(cfg, orbitTarget())
	if err := r.SetObstructionProfile([]impl.ArmSample{{Distance: 1, Hit: true}}); err != nil {
		t.Fatalf("SetObstructionProfile failed: %v", err)
	}
	mustTickOrbitRig(t, r)
	if err := r.SetObstructionProfile(nil); err != nil {
		t.Fatalf("clearing the profile failed: %v", err)
	}
	state := mustTickOrbitRig(t, r)
	if !orbitApprox(state.Actual, 0.75) {
		t.Fatalf("actual = %v, want 0.75 while the far segment is unverified", state.Actual)
	}
	if stats := r.Stats(); stats.Extensions != 0 {
		t.Fatalf("extensions = %d, want 0 when the sampling budget cannot cover the arm", stats.Extensions)
	}
}

func TestExtensionUsesConfiguredStep(t *testing.T) {
	cfg := defaultOrbitConfig()
	cfg.ClearFrames = 1
	r := impl.NewOrbitCameraCollisionRig(cfg, orbitTarget())
	mustApplyOrbitInput(t, r, impl.OrbitInput{ZoomDelta: -2})
	if err := r.SetObstructionProfile([]impl.ArmSample{{}, {}, {Distance: 3, Hit: true}}); err != nil {
		t.Fatalf("SetObstructionProfile failed: %v", err)
	}
	mustTickOrbitRig(t, r)
	if err := r.SetObstructionProfile(nil); err != nil {
		t.Fatalf("clearing the profile failed: %v", err)
	}
	first := mustTickOrbitRig(t, r)
	if !orbitApprox(first.Actual, 3.25) {
		t.Fatalf("actual after first clear frame = %v, want 3.25", first.Actual)
	}
	second := mustTickOrbitRig(t, r)
	if !orbitApprox(second.Actual, 3.75) {
		t.Fatalf("actual after second clear frame = %v, want 3.75", second.Actual)
	}
	if stats := r.Stats(); stats.Extensions != 2 {
		t.Fatalf("extensions = %d, want 2", stats.Extensions)
	}
}

func TestResetReturnsRigToInitialState(t *testing.T) {
	r := newOrbitRig(t)
	mustApplyOrbitInput(t, r, impl.OrbitInput{YawDelta: 50, ZoomDelta: -2})
	if err := r.SetObstructionProfile([]impl.ArmSample{{}, {}, {Distance: 3, Hit: true}}); err != nil {
		t.Fatalf("SetObstructionProfile failed: %v", err)
	}
	mustTickOrbitRig(t, r)
	if err := r.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	state := r.State()
	if state.Yaw != 0 || state.Pitch != 0 || state.Frame != 0 || state.ClearRun != 0 {
		t.Fatalf("state after reset = %+v, want zero angles and frame", state)
	}
	if !orbitApprox(state.Desired, 7) || !orbitApprox(state.Actual, 7) {
		t.Fatalf("arms after reset = %v/%v, want 7/7", state.Desired, state.Actual)
	}
	if stats := r.Stats(); stats != (impl.CameraStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", stats)
	}
}

func TestArmDirectionFollowsYawAndPitch(t *testing.T) {
	r := newOrbitRig(t)
	mustApplyOrbitInput(t, r, impl.OrbitInput{YawDelta: 90, PitchDelta: 45})
	mustTickOrbitRig(t, r)
	dir := r.ArmDirection()
	want := math.Sqrt2 / 2
	if !orbitApprox(dir.X, want) || !orbitApprox(dir.Y, want) || !orbitApprox(dir.Z, 0) {
		t.Fatalf("direction = %+v, want (%v, %v, 0)", dir, want, want)
	}
	length := math.Sqrt(dir.X*dir.X + dir.Y*dir.Y + dir.Z*dir.Z)
	if !orbitApprox(length, 1) {
		t.Fatalf("direction length = %v, want 1", length)
	}
}

func TestEyePositionUsesActualArm(t *testing.T) {
	r := newOrbitRig(t)
	mustApplyOrbitInput(t, r, impl.OrbitInput{ZoomDelta: -2})
	if err := r.SetObstructionProfile([]impl.ArmSample{{}, {}, {Distance: 3, Hit: true}}); err != nil {
		t.Fatalf("SetObstructionProfile failed: %v", err)
	}
	mustTickOrbitRig(t, r)
	eye := r.EyePosition()
	want := impl.Vec3{X: 1, Y: 2, Z: 5.75}
	if !orbitApprox(eye.X, want.X) || !orbitApprox(eye.Y, want.Y) || !orbitApprox(eye.Z, want.Z) {
		t.Fatalf("eye = %+v, want %+v", eye, want)
	}
	dx := eye.X - 1
	dy := eye.Y - 2
	dz := eye.Z - 3
	distance := math.Sqrt(dx*dx + dy*dy + dz*dz)
	if !orbitApprox(distance, r.State().Actual) {
		t.Fatalf("eye distance = %v, want actual arm %v", distance, r.State().Actual)
	}
}

func TestCameraInputValidation(t *testing.T) {
	r := newOrbitRig(t)
	if err := r.SetObstructionProfile([]impl.ArmSample{{Hit: true, Distance: 0}}); !errors.Is(err, impl.ErrInvalidProfile) {
		t.Fatalf("zero hit distance error = %v, want ErrInvalidProfile", err)
	}
	if err := r.SetObstructionProfile([]impl.ArmSample{{Hit: true, Distance: math.NaN()}}); !errors.Is(err, impl.ErrInvalidProfile) {
		t.Fatalf("NaN hit distance error = %v, want ErrInvalidProfile", err)
	}
	if err := r.SetTarget(impl.Vec3{X: math.Inf(1)}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("infinite target error = %v, want ErrInvalidInput", err)
	}
	if err := r.ApplyInput(impl.OrbitInput{PitchDelta: math.NaN()}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("NaN input error = %v, want ErrInvalidInput", err)
	}
	state := r.State()
	if state.Frame != 0 || !orbitApprox(state.Desired, 7) {
		t.Fatalf("state after rejected input = %+v, want unchanged initial state", state)
	}
}

func TestSnapshotRestorePreservesCameraState(t *testing.T) {
	r := newOrbitRig(t)
	mustApplyOrbitInput(t, r, impl.OrbitInput{ZoomDelta: -2})
	if err := r.SetObstructionProfile([]impl.ArmSample{{}, {}, {Distance: 3, Hit: true}}); err != nil {
		t.Fatalf("SetObstructionProfile failed: %v", err)
	}
	mustTickOrbitRig(t, r)
	mustApplyOrbitInput(t, r, impl.OrbitInput{YawDelta: 20})
	mustTickOrbitRig(t, r)
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewOrbitCameraCollisionRig(impl.CameraConfig{}, impl.Vec3{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != r.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), r.Config())
	}
	if restored.State() != r.State() {
		t.Fatalf("restored state = %+v, want %+v", restored.State(), r.State())
	}
	if restored.Stats() != r.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
	before := r.State()
	if err := r.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if r.State() != before {
		t.Fatal("a rejected restore changed the camera state")
	}
	wantNext := mustTickOrbitRig(t, r)
	gotNext := mustTickOrbitRig(t, restored)
	if gotNext != wantNext {
		t.Fatalf("next frame after restore = %+v, want %+v", gotNext, wantNext)
	}
}

func TestFramesAreDeterministicAcrossRigs(t *testing.T) {
	profile := []impl.ArmSample{{}, {}, {Distance: 2.5, Hit: true}}
	first := newOrbitRig(t)
	second := newOrbitRig(t)
	for _, r := range []*impl.OrbitCameraCollisionRig{first, second} {
		if err := r.SetObstructionProfile(profile); err != nil {
			t.Fatalf("SetObstructionProfile failed: %v", err)
		}
		mustApplyOrbitInput(t, r, impl.OrbitInput{YawDelta: 5, PitchDelta: 30, ZoomDelta: -1})
	}
	for frame := 0; frame < 6; frame++ {
		a := mustTickOrbitRig(t, first)
		b := mustTickOrbitRig(t, second)
		if a != b {
			t.Fatalf("frame %d diverged: %+v vs %+v", frame, a, b)
		}
		if a.Frame != frame+1 {
			t.Fatalf("frame counter = %d, want %d", a.Frame, frame+1)
		}
	}
}
