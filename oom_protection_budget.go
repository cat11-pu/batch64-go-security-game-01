package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// OomProtectionBudget owns memory groups, their protection floors and the
// pressure driven victim selection.
type OomProtectionBudget struct {
	cfg OomConfig
	mu  sync.Mutex
}

// NewOomProtectionBudget builds an empty budget with the given limits.
func NewOomProtectionBudget(cfg OomConfig) *OomProtectionBudget {
	return &OomProtectionBudget{cfg: cfg}
}

// Config returns the limits the budget was built with.
func (b *OomProtectionBudget) Config() OomConfig {
	return b.cfg
}

// CreateGroup registers one memory group below parentID. An empty parentID
// creates a root group.
func (b *OomProtectionBudget) CreateGroup(groupID, parentID string, hardLimitBytes int64) error {
	return errNotImplemented
}

// GrantProtection sets or adjusts the protection floor of one group. Only a
// privileged request may change the floor.
func (b *OomProtectionBudget) GrantProtection(groupID string, floorBytes int64, privileged bool) error {
	return errNotImplemented
}

// RevokeProtection clears the protection floor of one group.
func (b *OomProtectionBudget) RevokeProtection(groupID string) error {
	return errNotImplemented
}

// ChargeUsage records a positive allocation against one group.
func (b *OomProtectionBudget) ChargeUsage(groupID string, bytes int64) error {
	return errNotImplemented
}

// ReleaseUsage returns previously charged bytes to one group.
func (b *OomProtectionBudget) ReleaseUsage(groupID string, bytes int64) error {
	return errNotImplemented
}

// RecordSwap replaces the swap usage reported for one group.
func (b *OomProtectionBudget) RecordSwap(groupID string, swapBytes int64) error {
	return errNotImplemented
}

// SetPressure sets the current memory pressure value.
func (b *OomProtectionBudget) SetPressure(pressure int64) error {
	return errNotImplemented
}

// SelectVictim chooses and terminates one group under memory pressure.
func (b *OomProtectionBudget) SelectVictim() (Victim, error) {
	return Victim{}, errNotImplemented
}

// GroupStatus returns a copy of one group state.
func (b *OomProtectionBudget) GroupStatus(groupID string) (GroupStatus, bool) {
	return GroupStatus{}, false
}

// Stats reports the current occupancy of the budget.
func (b *OomProtectionBudget) Stats() OomStats {
	return OomStats{}
}

// Snapshot exports the complete budget state.
func (b *OomProtectionBudget) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole budget state from a snapshot.
func (b *OomProtectionBudget) Restore(data []byte) error {
	return errNotImplemented
}
