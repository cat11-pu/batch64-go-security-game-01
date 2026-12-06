package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors returned by the hierarchical OOM protection budget.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrGroupExists     = errors.New("memory group already exists")
	ErrGroupNotFound   = errors.New("memory group not found")
	ErrQuotaExceeded   = errors.New("hierarchical quota exceeded")
	ErrProtectionQuota = errors.New("protection quota exceeded")
	ErrNotPrivileged   = errors.New("protection floor requires privilege")
	ErrHardLimit       = errors.New("group hard limit reached")
	ErrGroupTerminated = errors.New("memory group terminated")
	ErrNoPressure      = errors.New("no memory pressure")
	ErrNoVictim        = errors.New("no eligible victim")
	ErrBadSnapshot     = errors.New("malformed oom budget snapshot")
)

const snapshotMagic = "oom-protection-budget-v1"

// OomConfig carries the limits used by one budget instance.
type OomConfig struct {
	MaxGroups          int
	IncludeSwapInScore bool
}

// GroupStatus is the observable state of one memory group.
type GroupStatus struct {
	GroupID            string
	ParentID           string
	HardLimit          int64
	Usage              int64
	SwapUsage          int64
	ProtectionFloor    int64
	Protected          bool
	Terminated         bool
	AllocationFailures int
}

// Victim reports the group chosen by a pressure kill decision.
type Victim struct {
	GroupID         string
	Score           int64
	Usage           int64
	ProtectionFloor int64
}

// OomStats summarises the whole budget instance.
type OomStats struct {
	Groups             int
	Protected          int
	Terminated         int
	UsageBytes         int64
	AllocationFailures int
	Kills              int
}

// memoryGroup is the internal mutable state of one registered group.
type memoryGroup struct {
	groupID       string
	parentID      string
	hardLimit     int64
	usage         int64
	swapUsage     int64
	floor         int64
	protected     bool
	terminated    bool
	failures      int
	childHardSum  int64
	childFloorSum int64
}

// OomProtectionBudget owns memory groups, their protection floors and the
// pressure driven victim selection.
type OomProtectionBudget struct {
	cfg      OomConfig
	mu       sync.Mutex
	groups   map[string]*memoryGroup
	pressure int64
	kills    int
}

// NewOomProtectionBudget builds an empty budget with the given limits.
func NewOomProtectionBudget(cfg OomConfig) *OomProtectionBudget {
	return &OomProtectionBudget{
		cfg:    cfg,
		groups: make(map[string]*memoryGroup),
	}
}

// Config returns the limits the budget was built with.
func (b *OomProtectionBudget) Config() OomConfig {
	return b.cfg
}

// CreateGroup registers one memory group below parentID. An empty parentID
// creates a root group.
func (b *OomProtectionBudget) CreateGroup(groupID, parentID string, hardLimitBytes int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if strings.TrimSpace(groupID) == "" {
		return ErrInvalidRequest
	}
	if hardLimitBytes <= 0 {
		return ErrInvalidRequest
	}
	if _, ok := b.groups[groupID]; ok {
		return ErrGroupExists
	}

	var parent *memoryGroup
	if parentID != "" {
		var exists bool
		parent, exists = b.groups[parentID]
		if !exists {
			return ErrGroupNotFound
		}
		if parent.terminated {
			return ErrGroupTerminated
		}
		if parent.childHardSum+hardLimitBytes > parent.hardLimit {
			return ErrQuotaExceeded
		}
	}

	if b.cfg.MaxGroups > 0 && len(b.groups) >= b.cfg.MaxGroups {
		return ErrQuotaExceeded
	}

	group := &memoryGroup{
		groupID:   groupID,
		parentID:  parentID,
		hardLimit: hardLimitBytes,
	}
	b.groups[groupID] = group
	if parent != nil {
		parent.childHardSum += hardLimitBytes
	}
	return nil
}

// GrantProtection sets or adjusts the protection floor of one group. Only a
// privileged request may change the floor.
func (b *OomProtectionBudget) GrantProtection(groupID string, floorBytes int64, privileged bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	group, ok := b.groups[groupID]
	if !ok {
		return ErrGroupNotFound
	}
	if group.terminated {
		return ErrGroupTerminated
	}
	if !privileged {
		return ErrNotPrivileged
	}
	if floorBytes <= 0 {
		return ErrInvalidRequest
	}
	if floorBytes > group.hardLimit {
		return ErrProtectionQuota
	}
	// Existing child floors must stay within the group's new floor.
	if group.childFloorSum > floorBytes {
		return ErrProtectionQuota
	}
	// The new floor must fit within the parent group's protection budget.
	if group.parentID != "" {
		parent := b.groups[group.parentID]
		capacity := parent.hardLimit
		if parent.protected {
			capacity = parent.floor
		}
		if parent.childFloorSum-group.floor+floorBytes > capacity {
			return ErrProtectionQuota
		}
	}

	// Commit the quota deduction and the new floor in one atomic step.
	if group.parentID != "" {
		b.groups[group.parentID].childFloorSum += floorBytes - group.floor
	}
	group.floor = floorBytes
	group.protected = true
	return nil
}

// RevokeProtection clears the protection floor of one group.
func (b *OomProtectionBudget) RevokeProtection(groupID string) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	group, ok := b.groups[groupID]
	if !ok {
		return ErrGroupNotFound
	}
	if group.terminated {
		return ErrGroupTerminated
	}
	if !group.protected {
		return nil
	}

	// Release the parent quota and reset the scoring baseline together.
	if group.parentID != "" {
		b.groups[group.parentID].childFloorSum -= group.floor
	}
	group.floor = 0
	group.protected = false
	return nil
}

// ChargeUsage records a positive allocation against one group.
func (b *OomProtectionBudget) ChargeUsage(groupID string, bytes int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	group, ok := b.groups[groupID]
	if !ok {
		return ErrGroupNotFound
	}
	if group.terminated {
		return ErrGroupTerminated
	}
	if bytes <= 0 {
		return ErrInvalidRequest
	}
	if bytes > group.hardLimit-group.usage {
		group.failures++
		return ErrHardLimit
	}
	group.usage += bytes
	return nil
}

// ReleaseUsage returns previously charged bytes to one group.
func (b *OomProtectionBudget) ReleaseUsage(groupID string, bytes int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	group, ok := b.groups[groupID]
	if !ok {
		return ErrGroupNotFound
	}
	if group.terminated {
		return ErrGroupTerminated
	}
	if bytes <= 0 || bytes > group.usage {
		return ErrInvalidRequest
	}
	group.usage -= bytes
	return nil
}

// RecordSwap replaces the swap usage reported for one group.
func (b *OomProtectionBudget) RecordSwap(groupID string, swapBytes int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	group, ok := b.groups[groupID]
	if !ok {
		return ErrGroupNotFound
	}
	if swapBytes < 0 {
		return ErrInvalidRequest
	}
	group.swapUsage = swapBytes
	return nil
}

// SetPressure sets the current memory pressure value.
func (b *OomProtectionBudget) SetPressure(pressure int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	if pressure < 0 {
		return ErrInvalidRequest
	}
	b.pressure = pressure
	return nil
}

// SelectVictim chooses and terminates one group under memory pressure.
func (b *OomProtectionBudget) SelectVictim() (Victim, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.pressure == 0 {
		return Victim{}, ErrNoPressure
	}

	var best *memoryGroup
	bestScore := int64(0)
	for _, group := range b.groups {
		if group.terminated {
			continue
		}
		base := group.usage
		if b.cfg.IncludeSwapInScore {
			base += group.swapUsage
		}
		score := base - group.floor
		if score <= 0 {
			continue
		}
		if best == nil || score > bestScore || (score == bestScore && group.groupID < best.groupID) {
			best = group
			bestScore = score
		}
	}
	if best == nil {
		return Victim{}, ErrNoVictim
	}

	victim := Victim{
		GroupID:         best.groupID,
		Score:           bestScore,
		Usage:           best.usage,
		ProtectionFloor: best.floor,
	}
	best.terminated = true
	best.usage = 0
	b.kills++
	return victim, nil
}

// GroupStatus returns a copy of one group state.
func (b *OomProtectionBudget) GroupStatus(groupID string) (GroupStatus, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	group, ok := b.groups[groupID]
	if !ok {
		return GroupStatus{}, false
	}
	return GroupStatus{
		GroupID:            group.groupID,
		ParentID:           group.parentID,
		HardLimit:          group.hardLimit,
		Usage:              group.usage,
		SwapUsage:          group.swapUsage,
		ProtectionFloor:    group.floor,
		Protected:          group.protected,
		Terminated:         group.terminated,
		AllocationFailures: group.failures,
	}, true
}

// Stats reports the current occupancy of the budget.
func (b *OomProtectionBudget) Stats() OomStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	stats := OomStats{Kills: b.kills}
	for _, group := range b.groups {
		stats.Groups++
		if group.protected {
			stats.Protected++
		}
		if group.terminated {
			stats.Terminated++
		}
		stats.UsageBytes += group.usage
		stats.AllocationFailures += group.failures
	}
	return stats
}

// snapshotGroup is the serialised form of one memory group.
type snapshotGroup struct {
	GroupID    string `json:"group_id"`
	ParentID   string `json:"parent_id"`
	HardLimit  int64  `json:"hard_limit"`
	Usage      int64  `json:"usage"`
	SwapUsage  int64  `json:"swap_usage"`
	Floor      int64  `json:"floor"`
	Protected  bool   `json:"protected"`
	Terminated bool   `json:"terminated"`
	Failures   int    `json:"failures"`
}

// snapshotPayload is the serialised form of the whole budget.
type snapshotPayload struct {
	Magic    string          `json:"magic"`
	Pressure int64           `json:"pressure"`
	Kills    int             `json:"kills"`
	Groups   []snapshotGroup `json:"groups"`
}

// Snapshot exports the complete budget state.
func (b *OomProtectionBudget) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	payload := snapshotPayload{
		Magic:    snapshotMagic,
		Pressure: b.pressure,
		Kills:    b.kills,
		Groups:   make([]snapshotGroup, 0, len(b.groups)),
	}
	for _, group := range b.groups {
		payload.Groups = append(payload.Groups, snapshotGroup{
			GroupID:    group.groupID,
			ParentID:   group.parentID,
			HardLimit:  group.hardLimit,
			Usage:      group.usage,
			SwapUsage:  group.swapUsage,
			Floor:      group.floor,
			Protected:  group.protected,
			Terminated: group.terminated,
			Failures:   group.failures,
		})
	}
	return json.Marshal(&payload)
}

// Restore replaces the whole budget state from a snapshot.
func (b *OomProtectionBudget) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Pressure < 0 || payload.Kills < 0 {
		return ErrBadSnapshot
	}

	groups := make(map[string]*memoryGroup, len(payload.Groups))
	for _, record := range payload.Groups {
		if strings.TrimSpace(record.GroupID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := groups[record.GroupID]; exists {
			return ErrBadSnapshot
		}
		if record.HardLimit <= 0 || record.Usage < 0 || record.SwapUsage < 0 || record.Floor < 0 || record.Failures < 0 {
			return ErrBadSnapshot
		}
		groups[record.GroupID] = &memoryGroup{
			groupID:    record.GroupID,
			parentID:   record.ParentID,
			hardLimit:  record.HardLimit,
			usage:      record.Usage,
			swapUsage:  record.SwapUsage,
			floor:      record.Floor,
			protected:  record.Protected,
			terminated: record.Terminated,
			failures:   record.Failures,
		}
	}
	for _, group := range groups {
		if group.parentID != "" {
			parent, ok := groups[group.parentID]
			if !ok {
				return ErrBadSnapshot
			}
			parent.childHardSum += group.hardLimit
			if group.floor > 0 {
				parent.childFloorSum += group.floor
			}
		}
	}

	b.mu.Lock()
	b.groups = groups
	b.pressure = payload.Pressure
	b.kills = payload.Kills
	b.mu.Unlock()
	return nil
}
