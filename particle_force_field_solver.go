package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while advancing particles through the force fields.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid solver config")
	ErrFieldExists     = errors.New("force field already registered")
	ErrFieldMissing    = errors.New("force field not found")
	ErrParticleExists  = errors.New("particle already registered")
	ErrParticleMissing = errors.New("particle not found")
	ErrBadSnapshot     = errors.New("malformed particle solver snapshot")
)

// ForceField is one radial and tangential influence region.
type ForceField struct {
	ID         int
	X          float64
	Y          float64
	Radius     float64
	Radial     float64
	Tangential float64
}

// Particle is the position and velocity of one particle.
type Particle struct {
	ID int
	X  float64
	Y  float64
	VX float64
	VY float64
}

// SolverConfig carries the damping, the per frame impulse cap and the pair
// budget of one frame.
type SolverConfig struct {
	Damping          float64
	MaxImpulse       float64
	MaxPairsPerFrame int
}

// StepResult reports what one frame advanced.
type StepResult struct {
	Frame             int
	PairsUsed         int
	ForcedParticles   int
	UnforcedParticles int
	Clamped           int
}

// SolverStats reports the accumulated solver counters.
type SolverStats struct {
	Frame     int
	Fields    int
	Particles int
	PairsUsed int
	Unforced  int
	Clamps    int
}

// ParticleForceFieldSolver owns the force field table, the particle states and
// the per frame pair budget.
type ParticleForceFieldSolver struct {
	cfg SolverConfig
}

// NewParticleForceFieldSolver builds an empty solver with the given limits.
func NewParticleForceFieldSolver(cfg SolverConfig) *ParticleForceFieldSolver {
	return &ParticleForceFieldSolver{cfg: cfg}
}

// Config returns the configuration the solver was built with.
func (s *ParticleForceFieldSolver) Config() SolverConfig {
	return s.cfg
}

// AddField registers one force field.
func (s *ParticleForceFieldSolver) AddField(f ForceField) error {
	return errNotImplemented
}

// RemoveField drops one registered force field.
func (s *ParticleForceFieldSolver) RemoveField(id int) error {
	return errNotImplemented
}

// Field returns one registered force field.
func (s *ParticleForceFieldSolver) Field(id int) (ForceField, bool) {
	return ForceField{}, false
}

// FieldCount returns how many force fields are registered.
func (s *ParticleForceFieldSolver) FieldCount() int {
	return 0
}

// AddParticle registers one particle.
func (s *ParticleForceFieldSolver) AddParticle(p Particle) error {
	return errNotImplemented
}

// RemoveParticle drops one registered particle.
func (s *ParticleForceFieldSolver) RemoveParticle(id int) error {
	return errNotImplemented
}

// Particle returns one registered particle.
func (s *ParticleForceFieldSolver) Particle(id int) (Particle, bool) {
	return Particle{}, false
}

// ParticleCount returns how many particles are registered.
func (s *ParticleForceFieldSolver) ParticleCount() int {
	return 0
}

// Step advances every particle by one frame of the given duration.
func (s *ParticleForceFieldSolver) Step(dt float64) (StepResult, error) {
	return StepResult{}, errNotImplemented
}

// Stats reports the accumulated solver counters.
func (s *ParticleForceFieldSolver) Stats() SolverStats {
	return SolverStats{}
}

// Snapshot exports particles, force fields, frame number and counters.
func (s *ParticleForceFieldSolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole solver state from a snapshot.
func (s *ParticleForceFieldSolver) Restore(data []byte) error {
	return errNotImplemented
}
