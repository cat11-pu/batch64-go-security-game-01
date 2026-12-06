package task

import (
	"errors"
	"math"
	"testing"

	impl "gsb/batch64-go-game-render-09"
)

func solverConfig() impl.SolverConfig {
	return impl.SolverConfig{
		Damping:          1,
		MaxImpulse:       1,
		MaxPairsPerFrame: 0,
	}
}

func newSolver(cfg impl.SolverConfig) *impl.ParticleForceFieldSolver {
	return impl.NewParticleForceFieldSolver(cfg)
}

func mustField(t *testing.T, s *impl.ParticleForceFieldSolver, field impl.ForceField) {
	t.Helper()
	if err := s.AddField(field); err != nil {
		t.Fatalf("AddField(%+v) failed: %v", field, err)
	}
}

func mustParticleAdd(t *testing.T, s *impl.ParticleForceFieldSolver, particle impl.Particle) {
	t.Helper()
	if err := s.AddParticle(particle); err != nil {
		t.Fatalf("AddParticle(%+v) failed: %v", particle, err)
	}
}

func mustStep(t *testing.T, s *impl.ParticleForceFieldSolver, dt float64) impl.StepResult {
	t.Helper()
	result, err := s.Step(dt)
	if err != nil {
		t.Fatalf("Step(%v) failed: %v", dt, err)
	}
	return result
}

func mustParticle(t *testing.T, s *impl.ParticleForceFieldSolver, id int) impl.Particle {
	t.Helper()
	particle, ok := s.Particle(id)
	if !ok {
		t.Fatalf("Particle(%d) is missing", id)
	}
	return particle
}

func TestAddFieldValidates(t *testing.T) {
	s := newSolver(solverConfig())
	if err := s.AddField(impl.ForceField{ID: 0, Radius: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero field id error = %v, want ErrInvalidRequest", err)
	}
	if err := s.AddField(impl.ForceField{ID: 1, Radius: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero radius error = %v, want ErrInvalidRequest", err)
	}
	if err := s.AddField(impl.ForceField{ID: 1, X: math.NaN(), Radius: 1}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("NaN centre error = %v, want ErrInvalidRequest", err)
	}
	mustField(t, s, impl.ForceField{ID: 1, Radius: 10})
	if err := s.AddField(impl.ForceField{ID: 1, Radius: 5}); !errors.Is(err, impl.ErrFieldExists) {
		t.Fatalf("duplicate field error = %v, want ErrFieldExists", err)
	}
	if got := s.FieldCount(); got != 1 {
		t.Fatalf("field count = %d, want 1", got)
	}
}

func TestRemoveField(t *testing.T) {
	s := newSolver(solverConfig())
	mustField(t, s, impl.ForceField{ID: 1, Radius: 10})
	if _, ok := s.Field(1); !ok {
		t.Fatal("Field(1) is missing after registration")
	}
	if err := s.RemoveField(1); err != nil {
		t.Fatalf("RemoveField(1) failed: %v", err)
	}
	if _, ok := s.Field(1); ok {
		t.Fatal("Field(1) still exists after removal")
	}
	if got := s.FieldCount(); got != 0 {
		t.Fatalf("field count = %d, want 0", got)
	}
	if err := s.RemoveField(1); !errors.Is(err, impl.ErrFieldMissing) {
		t.Fatalf("second removal error = %v, want ErrFieldMissing", err)
	}
}

func TestAddParticleValidates(t *testing.T) {
	s := newSolver(solverConfig())
	if err := s.AddParticle(impl.Particle{ID: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero particle id error = %v, want ErrInvalidRequest", err)
	}
	if err := s.AddParticle(impl.Particle{ID: 1, X: math.NaN()}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("NaN position error = %v, want ErrInvalidRequest", err)
	}
	mustParticleAdd(t, s, impl.Particle{ID: 1, X: 5})
	if err := s.AddParticle(impl.Particle{ID: 1, X: 6}); !errors.Is(err, impl.ErrParticleExists) {
		t.Fatalf("duplicate particle error = %v, want ErrParticleExists", err)
	}
	particle := mustParticle(t, s, 1)
	if particle.X != 5 {
		t.Fatalf("particle x = %v, want 5", particle.X)
	}
	if got := s.ParticleCount(); got != 1 {
		t.Fatalf("particle count = %d, want 1", got)
	}
}

func TestStepValidates(t *testing.T) {
	s := newSolver(solverConfig())
	if _, err := s.Step(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero dt error = %v, want ErrInvalidRequest", err)
	}
	bad := solverConfig()
	bad.Damping = 0
	s = newSolver(bad)
	mustParticleAdd(t, s, impl.Particle{ID: 1})
	if _, err := s.Step(1); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero damping error = %v, want ErrInvalidConfig", err)
	}
	bad.Damping = 1.5
	s = newSolver(bad)
	mustParticleAdd(t, s, impl.Particle{ID: 1})
	if _, err := s.Step(1); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("damping above one error = %v, want ErrInvalidConfig", err)
	}
	s = newSolver(solverConfig())
	mustParticleAdd(t, s, impl.Particle{ID: 1})
	if _, err := s.Step(1); err != nil {
		t.Fatalf("valid Step failed: %v", err)
	}
}

func TestParticleBeyondRadiusKeepsVelocity(t *testing.T) {
	s := newSolver(solverConfig())
	mustField(t, s, impl.ForceField{ID: 1, X: 0, Y: 0, Radius: 1, Radial: 5})
	mustParticleAdd(t, s, impl.Particle{ID: 1, X: 5, Y: 0, VX: 1})
	mustStep(t, s, 0.5)
	particle := mustParticle(t, s, 1)
	if particle.VX != 1 {
		t.Fatalf("velocity x = %v, want 1 unchanged", particle.VX)
	}
	if particle.VY != 0 {
		t.Fatalf("velocity y = %v, want 0", particle.VY)
	}
	if particle.X != 5.5 {
		t.Fatalf("position x = %v, want 5.5", particle.X)
	}
}

func TestRadialForcePullsTowardCentre(t *testing.T) {
	s := newSolver(solverConfig())
	mustField(t, s, impl.ForceField{ID: 1, X: 0, Y: 0, Radius: 10, Radial: 2})
	mustParticleAdd(t, s, impl.Particle{ID: 1, X: 5, Y: 0})
	mustStep(t, s, 0.1)
	particle := mustParticle(t, s, 1)
	if particle.VX >= 0 {
		t.Fatalf("velocity x = %v, want a negative value toward the centre", particle.VX)
	}
	if particle.VY != 0 {
		t.Fatalf("velocity y = %v, want 0", particle.VY)
	}
}

func TestTangentialForceIsPerpendicular(t *testing.T) {
	s := newSolver(solverConfig())
	mustField(t, s, impl.ForceField{ID: 1, X: 0, Y: 0, Radius: 10, Tangential: 1})
	mustParticleAdd(t, s, impl.Particle{ID: 1, X: 5, Y: 0})
	mustStep(t, s, 0.1)
	particle := mustParticle(t, s, 1)
	if math.Abs(particle.VX) > 1e-12 {
		t.Fatalf("velocity x = %v, want no radial component", particle.VX)
	}
	if particle.VY <= 0 {
		t.Fatalf("velocity y = %v, want a counter clockwise tangential value", particle.VY)
	}
}

func TestFalloffDecreasesWithDistance(t *testing.T) {
	near := newSolver(solverConfig())
	mustField(t, near, impl.ForceField{ID: 1, X: 0, Y: 0, Radius: 10, Radial: 1})
	mustParticleAdd(t, near, impl.Particle{ID: 1, X: 2, Y: 0})
	mustStep(t, near, 0.1)
	nearParticle := mustParticle(t, near, 1)

	far := newSolver(solverConfig())
	mustField(t, far, impl.ForceField{ID: 1, X: 0, Y: 0, Radius: 10, Radial: 1})
	mustParticleAdd(t, far, impl.Particle{ID: 1, X: 8, Y: 0})
	mustStep(t, far, 0.1)
	farParticle := mustParticle(t, far, 1)

	if math.Abs(nearParticle.VX) <= math.Abs(farParticle.VX) {
		t.Fatalf("near speed = %v must exceed far speed = %v", math.Abs(nearParticle.VX), math.Abs(farParticle.VX))
	}
}

func TestImpulseClampLimitsVelocityDelta(t *testing.T) {
	cfg := solverConfig()
	cfg.MaxImpulse = 0.05
	s := newSolver(cfg)
	mustField(t, s, impl.ForceField{ID: 1, X: 0, Y: 0, Radius: 10, Radial: 100})
	mustParticleAdd(t, s, impl.Particle{ID: 1, X: 5, Y: 0})
	result := mustStep(t, s, 1)
	particle := mustParticle(t, s, 1)
	speed := math.Hypot(particle.VX, particle.VY)
	if math.Abs(speed-cfg.MaxImpulse) > 1e-12 {
		t.Fatalf("clamped speed = %v, want %v", speed, cfg.MaxImpulse)
	}
	if result.Clamped != 1 {
		t.Fatalf("clamped count = %d, want 1", result.Clamped)
	}
}

func TestDampingAppliesWithoutFields(t *testing.T) {
	cfg := solverConfig()
	cfg.Damping = 0.5
	s := newSolver(cfg)
	mustParticleAdd(t, s, impl.Particle{ID: 1, X: 5, Y: 0, VX: 2})
	mustStep(t, s, 1)
	particle := mustParticle(t, s, 1)
	if particle.VX != 1 {
		t.Fatalf("damped velocity = %v, want 1", particle.VX)
	}
	if particle.X != 6 {
		t.Fatalf("damped position = %v, want 6", particle.X)
	}
}

func TestPairBudgetMarksUnforced(t *testing.T) {
	cfg := solverConfig()
	cfg.Damping = 0.5
	cfg.MaxPairsPerFrame = 2
	s := newSolver(cfg)
	mustField(t, s, impl.ForceField{ID: 1, X: 0, Y: 0, Radius: 100})
	mustField(t, s, impl.ForceField{ID: 2, X: 0, Y: 0, Radius: 100})
	mustParticleAdd(t, s, impl.Particle{ID: 1, X: 5, Y: 0, VX: 2})
	mustParticleAdd(t, s, impl.Particle{ID: 2, X: 6, Y: 0, VX: 2})
	result := mustStep(t, s, 1)
	if result.PairsUsed != 2 || result.ForcedParticles != 1 || result.UnforcedParticles != 1 {
		t.Fatalf("result = %+v, want two pairs, one forced and one unforced", result)
	}
	forced := mustParticle(t, s, 1)
	unforced := mustParticle(t, s, 2)
	if forced.VX != 2 {
		t.Fatalf("forced velocity = %v, want 2", forced.VX)
	}
	if unforced.VX != 1 {
		t.Fatalf("unforced velocity = %v, want damping only", unforced.VX)
	}
}

func TestOppositeTangentialFieldsCancel(t *testing.T) {
	s := newSolver(solverConfig())
	mustField(t, s, impl.ForceField{ID: 1, X: 1, Y: 0, Radius: 10, Tangential: 1})
	mustField(t, s, impl.ForceField{ID: 2, X: -1, Y: 0, Radius: 10, Tangential: 1})
	mustParticleAdd(t, s, impl.Particle{ID: 1, X: 0, Y: 0})
	mustStep(t, s, 0.1)
	particle := mustParticle(t, s, 1)
	if math.Abs(particle.VX) > 1e-12 || math.Abs(particle.VY) > 1e-12 {
		t.Fatalf("velocity after opposite tangential fields = (%v, %v), want zero", particle.VX, particle.VY)
	}
}

func TestFieldOrderDoesNotChangeResult(t *testing.T) {
	fieldA := impl.ForceField{ID: 1, X: 0, Y: 0, Radius: 10, Radial: 1}
	fieldB := impl.ForceField{ID: 2, X: 10, Y: 0, Radius: 10, Radial: 1}
	cfg := solverConfig()
	cfg.MaxImpulse = 10

	first := newSolver(cfg)
	mustField(t, first, fieldA)
	mustField(t, first, fieldB)
	mustParticleAdd(t, first, impl.Particle{ID: 1, X: 4, Y: 0})

	second := newSolver(cfg)
	mustField(t, second, fieldB)
	mustField(t, second, fieldA)
	mustParticleAdd(t, second, impl.Particle{ID: 1, X: 4, Y: 0})

	mustStep(t, first, 0.25)
	mustStep(t, second, 0.25)
	a := mustParticle(t, first, 1)
	b := mustParticle(t, second, 1)
	if a != b {
		t.Fatalf("particle after different field order = %+v, want %+v", b, a)
	}
}

func TestSnapshotRestorePreservesState(t *testing.T) {
	cfg := solverConfig()
	cfg.Damping = 0.9
	cfg.MaxImpulse = 5
	s := newSolver(cfg)
	mustField(t, s, impl.ForceField{ID: 1, X: 0, Y: 0, Radius: 10, Radial: 2})
	mustParticleAdd(t, s, impl.Particle{ID: 1, X: 3, Y: 0, VX: 1})
	mustStep(t, s, 0.5)
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSolver(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	mustStep(t, s, 0.5)
	mustStep(t, restored, 0.5)
	a := mustParticle(t, s, 1)
	b := mustParticle(t, restored, 1)
	if a != b {
		t.Fatalf("restored particle = %+v, want %+v", b, a)
	}
	if got := restored.Stats().Frame; got != s.Stats().Frame {
		t.Fatalf("restored frame = %d, want %d", got, s.Stats().Frame)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	s := newSolver(solverConfig())
	mustField(t, s, impl.ForceField{ID: 1, X: 0, Y: 0, Radius: 10, Radial: 1})
	mustParticleAdd(t, s, impl.Particle{ID: 1, X: 5, Y: 0})
	mustStep(t, s, 0.5)
	before := mustParticle(t, s, 1)
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := mustParticle(t, s, 1); got != before {
		t.Fatalf("particle after bad restore = %+v, want %+v", got, before)
	}
	if got := s.Stats().Frame; got != 1 {
		t.Fatalf("frame after bad restore = %d, want 1", got)
	}
}
