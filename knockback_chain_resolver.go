package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering bodies and while resolving knockback.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBodyExists     = errors.New("body already exists")
	ErrBodyNotFound   = errors.New("body not found")
	ErrBadSnapshot    = errors.New("malformed knockback snapshot")
)

// KnockConfig carries the field bounds, the chain depth bound, the per-frame
// displacement bound and the boundary reflection factor (permille).
type KnockConfig struct {
	FieldLength        int
	MaxChainDepth      int
	MaxFrameDistance   int
	ReflectionPermille int
}

// BodyState is the position and mass of one pushable body.
type BodyState struct {
	BodyID   string
	Mass     int
	Position int
}

// KnockRequest is one knockback chain request.
type KnockRequest struct {
	SourceSeq int
	SourceID  string
	TargetID  string
	Impulse   int
}

// ChainStep records one displacement inside a knockback chain.
type ChainStep struct {
	BodyID       string
	From         int
	To           int
	Impulse      int
	Retained     int
	CollidedWith string
	Boundary     bool
	Reflected    bool
}

// FrameReport is the outcome of one ResolveFrame call.
type FrameReport struct {
	Steps        []ChainStep
	Moved        int
	Chains       int
	Rejected     int
	DepthLimited int
}

// KnockStats reports the aggregate counters of the resolver.
type KnockStats struct {
	Bodies          int
	Chains          int
	BoundaryBounces int
}

const (
	snapshotMagic   = "gsb/batch64-go-game-dev-03/knockback-chain-resolver"
	snapshotVersion = 1
)

// snapshotFile is the deterministic serialized representation of the
// resolver state that Snapshot/Restore exchange.
type snapshotFile struct {
	Magic       string      `json:"magic"`
	Version     int         `json:"version"`
	FieldLength int         `json:"field_length"`
	Bodies      []BodyState `json:"bodies"`
	Stats       KnockStats  `json:"stats"`
}

// KnockbackChainResolver owns body positions and resolves knockback chains
// into deterministic per-frame displacements.
type KnockbackChainResolver struct {
	cfg       KnockConfig
	mu        sync.Mutex
	bodies    map[string]BodyState
	chains    int
	bounces   int
	lastFrame FrameReport
	hasLast   bool
}

// NewKnockbackChainResolver builds an empty resolver with the given config.
func NewKnockbackChainResolver(cfg KnockConfig) *KnockbackChainResolver {
	return &KnockbackChainResolver{
		cfg:    cfg,
		bodies: make(map[string]BodyState),
	}
}

// Config returns the configuration the resolver was built with.
func (r *KnockbackChainResolver) Config() KnockConfig {
	return r.cfg
}

func validBodyID(bodyID string) bool {
	return strings.TrimSpace(bodyID) != ""
}

func positionInField(position, fieldLength int) bool {
	return position >= 0 && position <= fieldLength
}

// RegisterBody adds one body with the given mass and position.
func (r *KnockbackChainResolver) RegisterBody(bodyID string, mass, position int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if !validBodyID(bodyID) || mass <= 0 || !positionInField(position, r.cfg.FieldLength) {
		return ErrInvalidRequest
	}
	if _, exists := r.bodies[bodyID]; exists {
		return ErrBodyExists
	}
	for _, body := range r.bodies {
		if body.Position == position {
			return ErrInvalidRequest
		}
	}
	r.bodies[bodyID] = BodyState{BodyID: bodyID, Mass: mass, Position: position}
	return nil
}

// SetPosition moves one body to a new position between frames.
func (r *KnockbackChainResolver) SetPosition(bodyID string, position int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	body, ok := r.bodies[bodyID]
	if !ok {
		return ErrBodyNotFound
	}
	if !positionInField(position, r.cfg.FieldLength) {
		return ErrInvalidRequest
	}
	for id, other := range r.bodies {
		if id != bodyID && other.Position == position {
			return ErrInvalidRequest
		}
	}
	body.Position = position
	r.bodies[bodyID] = body
	return nil
}

// Body returns one registered body.
func (r *KnockbackChainResolver) Body(bodyID string) (BodyState, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	body, ok := r.bodies[bodyID]
	return body, ok
}

// Bodies returns all registered bodies ordered by identifier.
func (r *KnockbackChainResolver) Bodies() []BodyState {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sortedBodiesLocked()
}

func (r *KnockbackChainResolver) sortedBodiesLocked() []BodyState {
	bodies := make([]BodyState, 0, len(r.bodies))
	for _, body := range r.bodies {
		bodies = append(bodies, body)
	}
	sort.Slice(bodies, func(i, j int) bool {
		return bodies[i].BodyID < bodies[j].BodyID
	})
	return bodies
}

// ResolveFrame settles one frame of knockback requests.
func (r *KnockbackChainResolver) ResolveFrame(requests []KnockRequest) (FrameReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	// Whole-frame validation runs before any mutation: a single bad request
	// rejects the entire frame and leaves every position untouched.
	for _, request := range requests {
		if request.Impulse <= 0 {
			return FrameReport{}, ErrInvalidRequest
		}
		if _, ok := r.bodies[request.SourceID]; !ok {
			return FrameReport{}, ErrInvalidRequest
		}
		if _, ok := r.bodies[request.TargetID]; !ok {
			return FrameReport{}, ErrInvalidRequest
		}
	}

	// Settlement follows SourceSeq ascending; a stable sort keeps the input
	// order for equal sequence numbers so the first request wins.
	ordered := make([]KnockRequest, len(requests))
	copy(ordered, requests)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].SourceSeq < ordered[j].SourceSeq
	})

	report := FrameReport{Steps: make([]ChainStep, 0)}
	settled := make(map[string]bool)
	seenSeq := make(map[int]bool)
	movedBodies := make(map[string]struct{})

	for _, request := range ordered {
		// Duplicate source sequence numbers settle only the first request.
		if seenSeq[request.SourceSeq] {
			continue
		}
		seenSeq[request.SourceSeq] = true

		// A body already settled earlier in this frame cannot be pushed by
		// a later chain; the request is counted as rejected.
		if settled[request.TargetID] {
			report.Rejected++
			continue
		}

		steps, depthLimited, bounces := r.simulateChainLocked(request, settled)

		// The chain was simulated to completion against the committed state;
		// commit all of its displacements together so the chain is atomic.
		for _, step := range steps {
			current := r.bodies[step.BodyID]
			current.Position = step.To
			r.bodies[step.BodyID] = current
			settled[step.BodyID] = true
			if step.From != step.To {
				movedBodies[step.BodyID] = struct{}{}
			}
		}

		report.Steps = append(report.Steps, steps...)
		report.Chains++
		report.DepthLimited += depthLimited
		r.chains++
		r.bounces += bounces
	}

	report.Moved = len(movedBodies)
	r.lastFrame = cloneFrameReport(report)
	r.hasLast = true
	return report, nil
}

// LastFrame returns the report of the most recently settled frame.
func (r *KnockbackChainResolver) LastFrame() (FrameReport, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneFrameReport(r.lastFrame), r.hasLast
}

// Stats reports registered bodies, settled chains and boundary bounces.
func (r *KnockbackChainResolver) Stats() KnockStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return KnockStats{
		Bodies:          len(r.bodies),
		Chains:          r.chains,
		BoundaryBounces: r.bounces,
	}
}

// Snapshot exports the full resolver state: every body's mass and position
// together with the aggregate counters.
func (r *KnockbackChainResolver) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	snapshot := snapshotFile{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		FieldLength: r.cfg.FieldLength,
		Bodies:      r.sortedBodiesLocked(),
		Stats: KnockStats{
			Bodies:          len(r.bodies),
			Chains:          r.chains,
			BoundaryBounces: r.bounces,
		},
	}
	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole resolver state from a snapshot. An empty or
// unrecognized payload returns ErrBadSnapshot and leaves the current state
// untouched.
func (r *KnockbackChainResolver) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	// Decode and validate into temporary storage first; only swap the live
	// state once the whole payload is known to be consistent.
	bodies := make(map[string]BodyState, len(snapshot.Bodies))
	positions := make(map[int]string, len(snapshot.Bodies))
	for _, body := range snapshot.Bodies {
		if !validBodyID(body.BodyID) || body.Mass <= 0 {
			return ErrBadSnapshot
		}
		if !positionInField(body.Position, r.cfg.FieldLength) {
			return ErrBadSnapshot
		}
		if _, duplicate := bodies[body.BodyID]; duplicate {
			return ErrBadSnapshot
		}
		if owner, occupied := positions[body.Position]; occupied && owner != body.BodyID {
			return ErrBadSnapshot
		}
		bodies[body.BodyID] = body
		positions[body.Position] = body.BodyID
	}

	r.bodies = bodies
	r.chains = snapshot.Stats.Chains
	r.bounces = snapshot.Stats.BoundaryBounces
	r.lastFrame = FrameReport{}
	r.hasLast = false
	return nil
}

// simulateChainLocked computes every step of one knockback chain without
// mutating resolver state. The caller holds r.mu. settled lists the bodies
// already committed by earlier chains of the current frame.
func (r *KnockbackChainResolver) simulateChainLocked(request KnockRequest, settled map[string]bool) ([]ChainStep, int, int) {
	config := r.cfg
	source := r.bodies[request.SourceID]
	target := r.bodies[request.TargetID]
	direction := signInt(target.Position - source.Position)

	steps := make([]ChainStep, 0, 2)
	depthLimited := 0
	bounces := 0

	currentID := request.TargetID
	carried := request.Impulse
	segmentDepth := 0

	for {
		body := r.bodies[currentID]

		// Initial displacement is floor(impulse / mass), capped by the
		// per-frame distance budget.
		budget := carried / body.Mass
		if budget > config.MaxFrameDistance {
			budget = config.MaxFrameDistance
		}
		if budget < 0 {
			budget = 0
		}

		from := body.Position
		position := from
		traveled := 0
		collidedWith := ""
		boundaryHit := false

		// Integer-tick sweep along source -> target.
		for direction != 0 && traveled < budget {
			next := position + direction
			if next < 0 || next > config.FieldLength {
				// Impassable boundary: reflect the unspent ticks by the
				// permille factor and terminate the chain. The reflected
				// segment is a pure repositioning and never collides.
				boundaryHit = true
				unspent := budget - traveled
				bounceDistance := unspent * config.ReflectionPermille / 1000
				if bounceDistance < 0 {
					bounceDistance = 0
				}
				if direction > 0 {
					if bounceDistance > position {
						bounceDistance = position
					}
					position -= bounceDistance
				} else {
					room := config.FieldLength - position
					if bounceDistance > room {
						bounceDistance = room
					}
					position += bounceDistance
				}
				bounces++
				break
			}

			if occupant, ok := r.occupantAtLocked(next, currentID); ok {
				// Stop at the contact cell immediately before the body.
				collidedWith = occupant
				break
			}

			position = next
			traveled++
		}

		step := ChainStep{
			BodyID:  currentID,
			From:    from,
			To:      position,
			Impulse: carried,
		}

		if boundaryHit {
			step.Boundary = true
			step.Reflected = true
			steps = append(steps, step)
			return steps, depthLimited, bounces
		}

		if collidedWith == "" {
			steps = append(steps, step)
			return steps, depthLimited, bounces
		}

		step.CollidedWith = collidedWith
		struck := r.bodies[collidedWith]

		// Allocate the carried impulse by inverse mass: the mover keeps the
		// share proportional to the struck mass; the remainder is carried
		// by the struck body. The retained share is bookkeeping only and
		// produces no further displacement this frame.
		retained := carried * struck.Mass / (body.Mass + struck.Mass)
		passed := carried - retained
		step.Retained = retained
		steps = append(steps, step)

		// The struck body was already settled by an earlier chain: its share
		// is discarded and is never forwarded to another body.
		if settled[collidedWith] {
			return steps, depthLimited, bounces
		}

		// The transfer depth is bounded; reaching the cap drops the remaining
		// share and terminates the chain.
		if segmentDepth+1 >= config.MaxChainDepth {
			depthLimited++
			return steps, depthLimited, bounces
		}

		currentID = collidedWith
		carried = passed
		segmentDepth++
	}
}

// occupantAtLocked returns the body (other than excludeID) occupying position.
// Positions are unique by the registration and move invariants, so at most
// one occupant can match. The caller holds r.mu.
func (r *KnockbackChainResolver) occupantAtLocked(position int, excludeID string) (string, bool) {
	for id, body := range r.bodies {
		if id == excludeID {
			continue
		}
		if body.Position == position {
			return id, true
		}
	}
	return "", false
}

func signInt(value int) int {
	if value > 0 {
		return 1
	}
	if value < 0 {
		return -1
	}
	return 0
}

func cloneFrameReport(report FrameReport) FrameReport {
	clone := report
	if report.Steps != nil {
		clone.Steps = append(make([]ChainStep, 0, len(report.Steps)), report.Steps...)
	}
	return clone
}
