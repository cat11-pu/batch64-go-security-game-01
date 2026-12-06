package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	cfg    CooldownConfig
	mu     sync.Mutex
	groups map[string]*cooldownGroup
	skills map[string]*cooldownSkill

	lastFrame      int
	frameCasts     int
	lastRequestSeq int
	lastCastSkill  string
	lastCast       CastResult
	hasLastCast    bool
}

type cooldownGroup struct {
	cooldown  int
	remaining int
}

type cooldownSkill struct {
	spec     SkillSpec
	personal int
}

// NewCooldownGroupRegistry builds an empty registry with the given config.
func NewCooldownGroupRegistry(cfg CooldownConfig) *CooldownGroupRegistry {
	return &CooldownGroupRegistry{
		cfg:    cfg,
		groups: make(map[string]*cooldownGroup),
		skills: make(map[string]*cooldownSkill),
	}
}

// Config returns the configuration the registry was built with.
func (r *CooldownGroupRegistry) Config() CooldownConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()
	return r.cfg
}

// RegisterGroup registers one cooldown group with its group cooldown.
func (r *CooldownGroupRegistry) RegisterGroup(groupID string, cooldown int) error {
	if !validID(groupID) || cooldown <= 0 {
		return ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()
	if _, ok := r.groups[groupID]; ok {
		return ErrGroupExists
	}
	r.groups[groupID] = &cooldownGroup{cooldown: cooldown}
	return nil
}

// RegisterSkill registers one skill and binds it to an existing group.
func (r *CooldownGroupRegistry) RegisterSkill(spec SkillSpec) error {
	if !validID(spec.SkillID) {
		return ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()
	if _, ok := r.skills[spec.SkillID]; ok {
		return ErrSkillExists
	}
	if _, ok := r.groups[spec.GroupID]; !ok {
		return ErrGroupNotFound
	}
	if !validSkillSpec(spec) {
		return ErrInvalidSkill
	}
	r.skills[spec.SkillID] = &cooldownSkill{spec: spec}
	return nil
}

// Cast casts one skill and opens its personal and group cooldowns.
func (r *CooldownGroupRegistry) Cast(skillID string, frame, requestSeq int) (CastResult, error) {
	if !validID(skillID) {
		return CastResult{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()

	skill, ok := r.skills[skillID]
	if !ok {
		return CastResult{}, ErrSkillNotFound
	}
	group, ok := r.groups[skill.spec.GroupID]
	if !ok {
		return CastResult{}, ErrGroupNotFound
	}

	if frame < r.lastFrame {
		return CastResult{}, ErrFrameOrder
	}
	if frame == r.lastFrame && r.hasLastCast {
		switch {
		case requestSeq == r.lastRequestSeq && skillID == r.lastCastSkill:
			return r.lastCast, nil
		case requestSeq < r.lastRequestSeq || requestSeq == r.lastRequestSeq:
			return CastResult{}, ErrFrameOrder
		}
	}

	castsThisFrame := 0
	if frame == r.lastFrame {
		castsThisFrame = r.frameCasts
	}
	if castsThisFrame >= r.cfg.MaxCastsPerFrame {
		return CastResult{}, ErrFrameBudget
	}

	if skill.personal > 0 || group.remaining > 0 {
		return CastResult{}, ErrNotReady
	}

	if !validSkillSpec(skill.spec) || skill.personal < 0 || skill.personal > skill.spec.Cooldown {
		return CastResult{}, ErrInvalidSkill
	}
	if group.cooldown <= 0 || group.remaining < 0 || group.remaining > group.cooldown {
		return CastResult{}, ErrInvalidSkill
	}
	for _, sibling := range r.skills {
		if sibling.spec.GroupID == skill.spec.GroupID && !validSkillSpec(sibling.spec) {
			return CastResult{}, ErrInvalidSkill
		}
	}

	if frame != r.lastFrame {
		r.lastFrame = frame
		r.frameCasts = 0
		r.hasLastCast = false
	}

	skill.personal = skill.spec.Cooldown
	group.remaining = group.cooldown
	r.frameCasts++

	result := CastResult{
		SkillID:      skillID,
		Frame:        frame,
		RequestSeq:   requestSeq,
		PersonalLeft: skill.personal,
		GroupLeft:    group.remaining,
	}
	r.lastRequestSeq = requestSeq
	r.lastCastSkill = skillID
	r.lastCast = result
	r.hasLastCast = true
	return result, nil
}

// Remaining reports the personal, group and effective cooldowns left.
func (r *CooldownGroupRegistry) Remaining(skillID string) (RemainingResult, error) {
	if !validID(skillID) {
		return RemainingResult{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()

	skill, ok := r.skills[skillID]
	if !ok {
		return RemainingResult{}, ErrSkillNotFound
	}
	group, ok := r.groups[skill.spec.GroupID]
	if !ok {
		return RemainingResult{}, ErrGroupNotFound
	}

	effective := skill.personal
	if group.remaining > effective {
		effective = group.remaining
	}
	return RemainingResult{
		SkillID:   skillID,
		Personal:  skill.personal,
		Group:     group.remaining,
		Effective: effective,
	}, nil
}

// GroupRemaining reports the cooldown left on one group.
func (r *CooldownGroupRegistry) GroupRemaining(groupID string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()

	group, ok := r.groups[groupID]
	if !ok {
		return 0, ErrGroupNotFound
	}
	return group.remaining, nil
}

// Ready reports whether a skill can be cast right now.
func (r *CooldownGroupRegistry) Ready(skillID string) (bool, error) {
	if !validID(skillID) {
		return false, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()

	skill, ok := r.skills[skillID]
	if !ok {
		return false, ErrSkillNotFound
	}
	group, ok := r.groups[skill.spec.GroupID]
	if !ok {
		return false, ErrGroupNotFound
	}
	return skill.personal == 0 && group.remaining == 0, nil
}

// AdvanceFrames advances every personal and group cooldown.
func (r *CooldownGroupRegistry) AdvanceFrames(frames int) error {
	if frames < 0 {
		return ErrInvalidRequest
	}
	if frames == 0 {
		return nil
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()

	if r.lastFrame > maxInt()-frames {
		return ErrInvalidRequest
	}
	r.lastFrame += frames

	for _, group := range r.groups {
		group.remaining = decrement(group.remaining, frames)
	}
	for _, skill := range r.skills {
		skill.personal = decrement(skill.personal, frames)
	}
	r.frameCasts = 0
	r.hasLastCast = false
	r.lastCast = CastResult{}
	r.lastCastSkill = ""
	r.lastRequestSeq = 0
	return nil
}

// ApplyReduction applies a flat reduction followed by a percentage reduction to
// the personal cooldown of one skill.
func (r *CooldownGroupRegistry) ApplyReduction(skillID string, flat, percent int) (ReductionResult, error) {
	if !validID(skillID) || flat < 0 || percent < 0 || percent > 100 {
		return ReductionResult{}, ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()

	skill, ok := r.skills[skillID]
	if !ok {
		return ReductionResult{}, ErrSkillNotFound
	}
	if !validSkillSpec(skill.spec) || skill.personal < 0 || skill.personal > skill.spec.Cooldown {
		return ReductionResult{}, ErrInvalidSkill
	}

	result := ReductionResult{
		SkillID: skillID,
		Before:  skill.personal,
		After:   skill.personal,
		Minimum: skill.spec.MinCooldown,
	}
	if skill.personal == 0 {
		return result, nil
	}

	afterFlat := skill.personal - flat
	if afterFlat < 0 {
		afterFlat = 0
	}
	afterPercent := scaleDown(afterFlat, 100-percent)
	if afterPercent < skill.spec.MinCooldown {
		afterPercent = skill.spec.MinCooldown
	}
	if afterPercent > skill.personal {
		afterPercent = skill.personal
	}

	skill.personal = afterPercent
	result.After = afterPercent
	result.Applied = result.Before - result.After
	return result, nil
}

// ResetPersonal clears the personal cooldown of one skill only.
func (r *CooldownGroupRegistry) ResetPersonal(skillID string) error {
	if !validID(skillID) {
		return ErrInvalidRequest
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()

	skill, ok := r.skills[skillID]
	if !ok {
		return ErrSkillNotFound
	}
	skill.personal = 0
	return nil
}

// Stats reports groups, skills, ready skills and cooling skills.
func (r *CooldownGroupRegistry) Stats() CooldownStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()

	stats := CooldownStats{
		Groups: len(r.groups),
		Skills: len(r.skills),
	}
	for _, skill := range r.skills {
		group := r.groups[skill.spec.GroupID]
		if group != nil && skill.personal == 0 && group.remaining == 0 {
			stats.Ready++
		} else {
			stats.Cooling++
		}
	}
	return stats
}

// Snapshot exports the full registry state.
func (r *CooldownGroupRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.ensureMaps()

	state := cooldownSnapshot{
		Version:        snapshotVersion,
		Config:         r.cfg,
		LastFrame:      r.lastFrame,
		FrameCasts:     r.frameCasts,
		HasLastCast:    r.hasLastCast,
		LastRequestSeq: r.lastRequestSeq,
		LastCastSkill:  r.lastCastSkill,
		LastCast:       r.lastCast,
	}
	for id, group := range r.groups {
		state.Groups = append(state.Groups, snapshotGroup{
			GroupID:   id,
			Cooldown:  group.cooldown,
			Remaining: group.remaining,
		})
	}
	for id, skill := range r.skills {
		state.Skills = append(state.Skills, snapshotSkill{
			SkillID:     id,
			GroupID:     skill.spec.GroupID,
			Cooldown:    skill.spec.Cooldown,
			MinCooldown: skill.spec.MinCooldown,
			Personal:    skill.personal,
		})
	}
	sort.Slice(state.Groups, func(i, j int) bool {
		return state.Groups[i].GroupID < state.Groups[j].GroupID
	})
	sort.Slice(state.Skills, func(i, j int) bool {
		return state.Skills[i].SkillID < state.Skills[j].SkillID
	})

	return json.Marshal(state)
}

// Restore replaces the whole registry state from a snapshot.
func (r *CooldownGroupRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var state cooldownSnapshot
	if err := json.Unmarshal(data, &state); err != nil || state.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	groups := make(map[string]*cooldownGroup, len(state.Groups))
	for _, saved := range state.Groups {
		if !validID(saved.GroupID) || saved.Cooldown <= 0 || saved.Remaining < 0 || saved.Remaining > saved.Cooldown {
			return ErrBadSnapshot
		}
		if _, exists := groups[saved.GroupID]; exists {
			return ErrBadSnapshot
		}
		groups[saved.GroupID] = &cooldownGroup{
			cooldown:  saved.Cooldown,
			remaining: saved.Remaining,
		}
	}

	skills := make(map[string]*cooldownSkill, len(state.Skills))
	for _, saved := range state.Skills {
		spec := SkillSpec{
			SkillID:     saved.SkillID,
			GroupID:     saved.GroupID,
			Cooldown:    saved.Cooldown,
			MinCooldown: saved.MinCooldown,
		}
		if !validID(saved.SkillID) || !validSkillSpec(spec) {
			return ErrBadSnapshot
		}
		if _, exists := skills[saved.SkillID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := groups[saved.GroupID]; !exists {
			return ErrBadSnapshot
		}
		if saved.Personal < 0 || saved.Personal > saved.Cooldown {
			return ErrBadSnapshot
		}
		skills[saved.SkillID] = &cooldownSkill{
			spec:     spec,
			personal: saved.Personal,
		}
	}

	if state.LastFrame < 0 || state.FrameCasts < 0 {
		return ErrBadSnapshot
	}
	maxCasts := state.Config.MaxCastsPerFrame
	if maxCasts < 0 {
		maxCasts = 0
	}
	if state.FrameCasts > maxCasts {
		return ErrBadSnapshot
	}
	if state.HasLastCast {
		skill, exists := skills[state.LastCastSkill]
		if !exists || state.FrameCasts == 0 {
			return ErrBadSnapshot
		}
		group, groupExists := groups[skill.spec.GroupID]
		if !groupExists ||
			state.LastCast.SkillID != state.LastCastSkill ||
			state.LastCast.Frame != state.LastFrame ||
			state.LastCast.RequestSeq != state.LastRequestSeq ||
			skill.spec.SkillID != state.LastCastSkill ||
			state.LastCast.PersonalLeft < 0 ||
			state.LastCast.PersonalLeft > skill.spec.Cooldown ||
			state.LastCast.GroupLeft < 0 ||
			state.LastCast.GroupLeft > group.cooldown {
			return ErrBadSnapshot
		}
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = state.Config
	r.groups = groups
	r.skills = skills
	r.lastFrame = state.LastFrame
	r.frameCasts = state.FrameCasts
	r.lastRequestSeq = state.LastRequestSeq
	r.lastCastSkill = state.LastCastSkill
	r.lastCast = state.LastCast
	r.hasLastCast = state.HasLastCast
	return nil
}

const snapshotVersion = 1

type cooldownSnapshot struct {
	Version        int             `json:"version"`
	Config         CooldownConfig  `json:"config"`
	Groups         []snapshotGroup `json:"groups"`
	Skills         []snapshotSkill `json:"skills"`
	LastFrame      int             `json:"last_frame"`
	FrameCasts     int             `json:"frame_casts"`
	HasLastCast    bool            `json:"has_last_cast"`
	LastRequestSeq int             `json:"last_request_seq"`
	LastCastSkill  string          `json:"last_cast_skill"`
	LastCast       CastResult      `json:"last_cast"`
}

type snapshotGroup struct {
	GroupID   string `json:"group_id"`
	Cooldown  int    `json:"cooldown"`
	Remaining int    `json:"remaining"`
}

type snapshotSkill struct {
	SkillID     string `json:"skill_id"`
	GroupID     string `json:"group_id"`
	Cooldown    int    `json:"cooldown"`
	MinCooldown int    `json:"min_cooldown"`
	Personal    int    `json:"personal"`
}

func (r *CooldownGroupRegistry) ensureMaps() {
	if r.groups == nil {
		r.groups = make(map[string]*cooldownGroup)
	}
	if r.skills == nil {
		r.skills = make(map[string]*cooldownSkill)
	}
}

func validID(id string) bool {
	return strings.TrimSpace(id) != ""
}

func validSkillSpec(spec SkillSpec) bool {
	return validID(spec.SkillID) &&
		spec.Cooldown > 0 &&
		spec.MinCooldown >= 0 &&
		spec.MinCooldown <= spec.Cooldown
}

func decrement(value, frames int) int {
	if frames >= value {
		return 0
	}
	return value - frames
}

func scaleDown(value, remainingPercent int) int {
	quotient := value / 100
	remainder := value % 100
	return quotient*remainingPercent + remainder*remainingPercent/100
}

func maxInt() int {
	return int(^uint(0) >> 1)
}
