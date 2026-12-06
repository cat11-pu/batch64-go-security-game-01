package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering bodies and while resolving knockback.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBodyExists     = errors.New("body already exists")
	ErrBodyNotFound   = errors.New("body not found")
	ErrBadSnapshot    = errors.New("malformed knockback snapshot")
)

// KnockConfig carries the field bounds, the chain depth bound, the per-frame
// displacement bound and the boundary reflection factor.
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

// KnockbackChainResolver owns body positions and resolves knockback chains
// into deterministic per-frame displacements.
type KnockbackChainResolver struct {
	cfg KnockConfig
	mu  sync.Mutex
}

// NewKnockbackChainResolver builds an empty resolver with the given config.
func NewKnockbackChainResolver(cfg KnockConfig) *KnockbackChainResolver {
	return &KnockbackChainResolver{cfg: cfg}
}

// Config returns the configuration the resolver was built with.
func (r *KnockbackChainResolver) Config() KnockConfig {
	return r.cfg
}

// RegisterBody adds one body with the given mass and position.
func (r *KnockbackChainResolver) RegisterBody(bodyID string, mass, position int) error {
	return errNotImplemented
}

// SetPosition moves one body to a new position between frames.
func (r *KnockbackChainResolver) SetPosition(bodyID string, position int) error {
	return errNotImplemented
}

// Body returns one registered body.
func (r *KnockbackChainResolver) Body(bodyID string) (BodyState, bool) {
	return BodyState{}, false
}

// Bodies returns all registered bodies ordered by identifier.
func (r *KnockbackChainResolver) Bodies() []BodyState {
	return nil
}

// ResolveFrame settles one frame of knockback requests.
func (r *KnockbackChainResolver) ResolveFrame(requests []KnockRequest) (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// LastFrame returns the report of the most recently settled frame.
func (r *KnockbackChainResolver) LastFrame() (FrameReport, bool) {
	return FrameReport{}, false
}

// Stats reports registered bodies, settled chains and boundary bounces.
func (r *KnockbackChainResolver) Stats() KnockStats {
	return KnockStats{}
}

// Snapshot exports the full resolver state.
func (r *KnockbackChainResolver) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole resolver state from a snapshot.
func (r *KnockbackChainResolver) Restore(data []byte) error {
	return errNotImplemented
}
