package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering groups and skills and while settling
// cooldown groups.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrGroupExists    = errors.New("group already exists")
	ErrGroupNotFound  = errors.New("group not found")
	ErrSkillExists    = errors.New("skill already exists")
	ErrSkillNotFound  = errors.New("skill not found")
	ErrInvalidSkill   = errors.New("invalid skill configuration")
	ErrNotReady       = errors.New("skill not ready")
	ErrFrameOrder     = errors.New("frame order violated")
	ErrFrameBudget    = errors.New("frame budget exhausted")
	ErrBadSnapshot    = errors.New("malformed cooldown snapshot")
)

// CooldownConfig carries the per-frame cast budget.
type CooldownConfig struct {
	MaxCastsPerFrame int
}

// SkillSpec describes one skill, its cooldown group, its personal cooldown and
// its minimum cooldown after reductions.
type SkillSpec struct {
	SkillID     string
	GroupID     string
	Cooldown    int
	MinCooldown int
}

// CastResult records the cooldowns opened by one cast.
type CastResult struct {
	SkillID      string
	Frame        int
	RequestSeq   int
	PersonalLeft int
	GroupLeft    int
}

// RemainingResult reports the personal, group and effective cooldown left.
type RemainingResult struct {
	SkillID   string
	Personal  int
	Group     int
	Effective int
}

// ReductionResult records one cooldown reduction.
type ReductionResult struct {
	SkillID string
	Before  int
	After   int
	Minimum int
	Applied int
}

// CooldownStats reports the aggregate counters of the registry.
type CooldownStats struct {
	Groups  int
	Skills  int
	Ready   int
	Cooling int
}

// CooldownGroupRegistry owns cooldown groups, skill cooldowns and reduction
// settlement.
type CooldownGroupRegistry struct {
	cfg CooldownConfig
	mu  sync.Mutex
}

// NewCooldownGroupRegistry builds an empty registry with the given config.
func NewCooldownGroupRegistry(cfg CooldownConfig) *CooldownGroupRegistry {
	return &CooldownGroupRegistry{cfg: cfg}
}

// Config returns the configuration the registry was built with.
func (r *CooldownGroupRegistry) Config() CooldownConfig {
	return r.cfg
}

// RegisterGroup registers one cooldown group with its group cooldown.
func (r *CooldownGroupRegistry) RegisterGroup(groupID string, cooldown int) error {
	return errNotImplemented
}

// RegisterSkill registers one skill and binds it to an existing group.
func (r *CooldownGroupRegistry) RegisterSkill(spec SkillSpec) error {
	return errNotImplemented
}

// Cast casts one skill and opens its personal and group cooldowns.
func (r *CooldownGroupRegistry) Cast(skillID string, frame, requestSeq int) (CastResult, error) {
	return CastResult{}, errNotImplemented
}

// Remaining reports the personal, group and effective cooldowns left.
func (r *CooldownGroupRegistry) Remaining(skillID string) (RemainingResult, error) {
	return RemainingResult{}, errNotImplemented
}

// GroupRemaining reports the cooldown left on one group.
func (r *CooldownGroupRegistry) GroupRemaining(groupID string) (int, error) {
	return 0, errNotImplemented
}

// Ready reports whether a skill can be cast right now.
func (r *CooldownGroupRegistry) Ready(skillID string) (bool, error) {
	return false, errNotImplemented
}

// AdvanceFrames advances every personal and group cooldown.
func (r *CooldownGroupRegistry) AdvanceFrames(frames int) error {
	return errNotImplemented
}

// ApplyReduction applies a flat reduction followed by a percentage reduction to
// the personal cooldown of one skill.
func (r *CooldownGroupRegistry) ApplyReduction(skillID string, flat, percent int) (ReductionResult, error) {
	return ReductionResult{}, errNotImplemented
}

// ResetPersonal clears the personal cooldown of one skill only.
func (r *CooldownGroupRegistry) ResetPersonal(skillID string) error {
	return errNotImplemented
}

// Stats reports groups, skills, ready skills and cooling skills.
func (r *CooldownGroupRegistry) Stats() CooldownStats {
	return CooldownStats{}
}

// Snapshot exports the full registry state.
func (r *CooldownGroupRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *CooldownGroupRegistry) Restore(data []byte) error {
	return errNotImplemented
}
