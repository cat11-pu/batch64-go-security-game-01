package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
)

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

// snapshotMagic identifies snapshots produced by this solver.
const snapshotMagic = "gsb.particle-force-field-solver"

// snapshotVersion is the supported snapshot schema version.
const snapshotVersion = 1

// snapshotPayload is the serialised solver state.
type snapshotPayload struct {
	Version   int          `json:"version"`
	Frame     int          `json:"frame"`
	PairsUsed int          `json:"pairs_used"`
	Unforced  int          `json:"unforced"`
	Clamps    int          `json:"clamps"`
	Fields    []ForceField `json:"fields"`
	Particles []Particle   `json:"particles"`
}

// snapshotEnvelope wraps the payload with a recognisable magic marker.
type snapshotEnvelope struct {
	Magic   string          `json:"magic"`
	Version int             `json:"version"`
	Payload json.RawMessage `json:"payload"`
}

// ParticleForceFieldSolver owns the force field table, the particle states and
// the per frame pair budget.
type ParticleForceFieldSolver struct {
	cfg       SolverConfig
	fields    map[int]ForceField
	particles map[int]Particle

	frame         int
	pairsTotal    int
	unforcedTotal int
	clampsTotal   int
}

// NewParticleForceFieldSolver builds an empty solver with the given limits.
func NewParticleForceFieldSolver(cfg SolverConfig) *ParticleForceFieldSolver {
	return &ParticleForceFieldSolver{
		cfg:       cfg,
		fields:    make(map[int]ForceField),
		particles: make(map[int]Particle),
	}
}

// Config returns the configuration the solver was built with.
func (s *ParticleForceFieldSolver) Config() SolverConfig {
	return s.cfg
}

// AddField registers one force field.
func (s *ParticleForceFieldSolver) AddField(f ForceField) error {
	if f.ID <= 0 || f.Radius <= 0 ||
		!isFinite(f.X) || !isFinite(f.Y) || !isFinite(f.Radius) ||
		!isFinite(f.Radial) || !isFinite(f.Tangential) {
		return ErrInvalidRequest
	}
	if _, exists := s.fields[f.ID]; exists {
		return ErrFieldExists
	}
	s.fields[f.ID] = f
	return nil
}

// RemoveField drops one registered force field.
func (s *ParticleForceFieldSolver) RemoveField(id int) error {
	if _, ok := s.fields[id]; !ok {
		return ErrFieldMissing
	}
	delete(s.fields, id)
	return nil
}

// Field returns one registered force field.
func (s *ParticleForceFieldSolver) Field(id int) (ForceField, bool) {
	f, ok := s.fields[id]
	return f, ok
}

// FieldCount returns how many force fields are registered.
func (s *ParticleForceFieldSolver) FieldCount() int {
	return len(s.fields)
}

// AddParticle registers one particle.
func (s *ParticleForceFieldSolver) AddParticle(p Particle) error {
	if p.ID <= 0 ||
		!isFinite(p.X) || !isFinite(p.Y) ||
		!isFinite(p.VX) || !isFinite(p.VY) {
		return ErrInvalidRequest
	}
	if _, exists := s.particles[p.ID]; exists {
		return ErrParticleExists
	}
	s.particles[p.ID] = p
	return nil
}

// RemoveParticle drops one registered particle.
func (s *ParticleForceFieldSolver) RemoveParticle(id int) error {
	if _, ok := s.particles[id]; !ok {
		return ErrParticleMissing
	}
	delete(s.particles, id)
	return nil
}

// Particle returns one registered particle.
func (s *ParticleForceFieldSolver) Particle(id int) (Particle, bool) {
	p, ok := s.particles[id]
	return p, ok
}

// ParticleCount returns how many particles are registered.
func (s *ParticleForceFieldSolver) ParticleCount() int {
	return len(s.particles)
}

// Step advances every particle by one frame of the given duration.
func (s *ParticleForceFieldSolver) Step(dt float64) (StepResult, error) {
	if !isFinite(dt) || dt <= 0 {
		return StepResult{}, ErrInvalidRequest
	}
	if err := validateConfig(s.cfg); err != nil {
		return StepResult{}, err
	}

	fields := orderedFields(s.fields)
	particleIDs := sortedMapKeys(s.particles)

	s.frame++
	result := StepResult{Frame: s.frame}

	// drift applies damping to the existing velocity and integrates position
	// with the resulting velocity. It is used when no field exists or when the
	// frame pair budget cannot cover every field of a particle.
	drift := func(p *Particle) {
		p.VX *= s.cfg.Damping
		p.VY *= s.cfg.Damping
		p.X += p.VX * dt
		p.Y += p.VY * dt
		result.UnforcedParticles++
		s.unforcedTotal++
	}

	if len(fields) == 0 {
		for _, id := range particleIDs {
			particle := s.particles[id]
			drift(&particle)
			s.particles[id] = particle
		}
		s.pairsTotal += result.PairsUsed
		return result, nil
	}

	fieldCount := len(fields)
	for _, id := range particleIDs {
		particle := s.particles[id]

		// The budget is an all-or-nothing gate per particle: either every
		// field combination of this particle is computed, or none is and the
		// particle only drifts. Skipped particles consume no budget.
		if s.cfg.MaxPairsPerFrame > 0 &&
			result.PairsUsed+fieldCount > s.cfg.MaxPairsPerFrame {
			drift(&particle)
			s.particles[id] = particle
			continue
		}

		var accelX, accelY float64
		for _, field := range fields {
			result.PairsUsed++

			dx := particle.X - field.X
			dy := particle.Y - field.Y
			distance := math.Hypot(dx, dy)

			// Strictly outside the radius the field contributes nothing.
			// At exactly the radius the linear falloff is zero but the pair
			// has already been counted as a computed combination.
			if distance > field.Radius {
				continue
			}

			falloff := (field.Radius - distance) / field.Radius
			if falloff < 0 {
				falloff = 0
			}

			if distance == 0 {
				// The radial direction is undefined at the centre, so the
				// radial term contributes nothing. The counter-clockwise
				// tangent is anchored to the fixed +X reference axis, whose
				// CCW perpendicular points along +Y, avoiding a zero vector.
				accelY += field.Tangential * falloff
				continue
			}

			invDistance := 1 / distance

			// Radial acceleration: a positive strength points toward the
			// centre; a negative strength reverses the sign (repulsion) while
			// keeping the same linear decay.
			radial := field.Radial * falloff
			accelX += radial * (-dx * invDistance)
			accelY += radial * (-dy * invDistance)

			// Tangential acceleration along the counter-clockwise tangent
			// (-dy, dx) around the field centre.
			tangent := field.Tangential * falloff
			accelX += tangent * (-dy * invDistance)
			accelY += tangent * (dx * invDistance)
		}

		// Summed acceleration becomes this frame's impulse, which is clamped
		// to the per-frame impulse cap before damping is applied.
		impulseX := accelX * dt
		impulseY := accelY * dt
		impulseMagnitude := math.Hypot(impulseX, impulseY)
		if impulseMagnitude > s.cfg.MaxImpulse {
			scale := s.cfg.MaxImpulse / impulseMagnitude
			impulseX *= scale
			impulseY *= scale
			result.Clamped++
			s.clampsTotal++
		}

		particle.VX += impulseX * s.cfg.Damping
		particle.VY += impulseY * s.cfg.Damping
		particle.X += particle.VX * dt
		particle.Y += particle.VY * dt

		s.particles[id] = particle
		result.ForcedParticles++
	}

	s.pairsTotal += result.PairsUsed
	return result, nil
}

// Stats reports the accumulated solver counters.
func (s *ParticleForceFieldSolver) Stats() SolverStats {
	return SolverStats{
		Frame:     s.frame,
		Fields:    len(s.fields),
		Particles: len(s.particles),
		PairsUsed: s.pairsTotal,
		Unforced:  s.unforcedTotal,
		Clamps:    s.clampsTotal,
	}
}

// Snapshot exports particles, force fields, frame number and counters.
func (s *ParticleForceFieldSolver) Snapshot() ([]byte, error) {
	payload := snapshotPayload{
		Version:   snapshotVersion,
		Frame:     s.frame,
		PairsUsed: s.pairsTotal,
		Unforced:  s.unforcedTotal,
		Clamps:    s.clampsTotal,
		Fields:    orderedFields(s.fields),
		Particles: orderedParticles(s.particles),
	}
	rawPayload, err := json.Marshal(&payload)
	if err != nil {
		return nil, err
	}
	envelope := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Payload: rawPayload,
	}
	return json.Marshal(&envelope)
}

// Restore replaces the whole solver state from a snapshot. Malformed or
// unrecognised payloads leave the existing state untouched.
func (s *ParticleForceFieldSolver) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic ||
		envelope.Version != snapshotVersion ||
		len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion ||
		payload.Frame < 0 || payload.PairsUsed < 0 ||
		payload.Unforced < 0 || payload.Clamps < 0 {
		return ErrBadSnapshot
	}

	fields := make(map[int]ForceField, len(payload.Fields))
	for _, field := range payload.Fields {
		if field.ID <= 0 || field.Radius <= 0 ||
			!isFinite(field.X) || !isFinite(field.Y) || !isFinite(field.Radius) ||
			!isFinite(field.Radial) || !isFinite(field.Tangential) {
			return ErrBadSnapshot
		}
		if _, duplicate := fields[field.ID]; duplicate {
			return ErrBadSnapshot
		}
		fields[field.ID] = field
	}

	particles := make(map[int]Particle, len(payload.Particles))
	for _, particle := range payload.Particles {
		if particle.ID <= 0 ||
			!isFinite(particle.X) || !isFinite(particle.Y) ||
			!isFinite(particle.VX) || !isFinite(particle.VY) {
			return ErrBadSnapshot
		}
		if _, duplicate := particles[particle.ID]; duplicate {
			return ErrBadSnapshot
		}
		particles[particle.ID] = particle
	}

	s.fields = fields
	s.particles = particles
	s.frame = payload.Frame
	s.pairsTotal = payload.PairsUsed
	s.unforcedTotal = payload.Unforced
	s.clampsTotal = payload.Clamps
	return nil
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func validateConfig(cfg SolverConfig) error {
	if !isFinite(cfg.Damping) || cfg.Damping <= 0 || cfg.Damping > 1 {
		return ErrInvalidConfig
	}
	if !isFinite(cfg.MaxImpulse) || cfg.MaxImpulse <= 0 {
		return ErrInvalidConfig
	}
	if cfg.MaxPairsPerFrame < 0 {
		return ErrInvalidConfig
	}
	return nil
}

func sortedMapKeys[V any](items map[int]V) []int {
	keys := make([]int, 0, len(items))
	for id := range items {
		keys = append(keys, id)
	}
	sort.Ints(keys)
	return keys
}

func orderedFields(fields map[int]ForceField) []ForceField {
	ordered := make([]ForceField, 0, len(fields))
	for _, id := range sortedMapKeys(fields) {
		ordered = append(ordered, fields[id])
	}
	return ordered
}

func orderedParticles(particles map[int]Particle) []Particle {
	ordered := make([]Particle, 0, len(particles))
	for _, id := range sortedMapKeys(particles) {
		ordered = append(ordered, particles[id])
	}
	return ordered
}
