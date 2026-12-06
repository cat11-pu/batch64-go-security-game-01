package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while building the control group tree, attaching tasks and
// migrating them between groups.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrGroupExists     = errors.New("control group already exists")
	ErrGroupNotFound   = errors.New("control group not found")
	ErrGroupBudget     = errors.New("control group budget exhausted")
	ErrGroupTaskBudget = errors.New("control group task budget exhausted")
	ErrInvalidCPU      = errors.New("invalid processor id")
	ErrInvalidNode     = errors.New("invalid memory node id")
	ErrTaskExists      = errors.New("task already exists")
	ErrTaskNotFound    = errors.New("task not found")
	ErrTaskBudget      = errors.New("task budget exhausted")
	ErrPageBudget      = errors.New("task memory page budget exhausted")
	ErrEmptyCPUSet     = errors.New("effective processor set is empty")
	ErrEmptyNodeSet    = errors.New("effective memory node set is empty")
	ErrPageNodeFence   = errors.New("task memory page node outside target set")
	ErrBadSnapshot     = errors.New("malformed cpuset snapshot")
)

// CpusetConfig carries the bounds used by the fence. A non-positive bound means
// no bound.
type CpusetConfig struct {
	MaxGroups        int
	MaxTasks         int
	MaxCPUs          int
	MaxNodes         int
	MaxTasksPerGroup int
	MaxPagesPerTask  int
}

// PageRef pins one task memory page to a memory node.
type PageRef struct {
	PageID string
	Node   int
}

// GroupStatus is the observable state of one control group.
type GroupStatus struct {
	GroupID        string
	ParentID       string
	CPUs           []int
	Nodes          []int
	EffectiveCPUs  []int
	EffectiveNodes []int
	Tasks          int
}

// TaskStatus is the observable state of one task.
type TaskStatus struct {
	TaskID  string
	GroupID string
	CPUs    []int
	Nodes   []int
	Pages   []PageRef
}

// MigrationResult records one committed migration.
type MigrationResult struct {
	TaskID    string
	FromGroup string
	ToGroup   string
	CPUs      []int
	Nodes     []int
}

// CpusetStats reports group, task and migration counters.
type CpusetStats struct {
	Groups     int
	Tasks      int
	Migrations int
	Rejections int
}

// CpusetMigrationFence owns the control group tree, its processor and memory
// node sets and the tasks attached to groups.
type CpusetMigrationFence struct {
	cfg CpusetConfig
	mu  sync.Mutex
}

// NewCpusetMigrationFence builds a fence with a root group that owns every
// processor and memory node from 0 up to a configured bound.
func NewCpusetMigrationFence(cfg CpusetConfig) *CpusetMigrationFence {
	return &CpusetMigrationFence{cfg: cfg}
}

// Config returns the bounds the fence was built with.
func (f *CpusetMigrationFence) Config() CpusetConfig {
	return f.cfg
}

// CreateGroup registers one control group below parentID.
func (f *CpusetMigrationFence) CreateGroup(groupID, parentID string) error {
	return errNotImplemented
}

// SetCPUs replaces the processors allowed directly by one group.
func (f *CpusetMigrationFence) SetCPUs(groupID string, cpus []int) error {
	return errNotImplemented
}

// SetMemoryNodes replaces the memory nodes allowed directly by one group.
func (f *CpusetMigrationFence) SetMemoryNodes(groupID string, nodes []int) error {
	return errNotImplemented
}

// Effective returns the intersection of a group and all its ancestors, ordered
// ascending.
func (f *CpusetMigrationFence) Effective(groupID string) ([]int, []int, error) {
	return nil, nil, errNotImplemented
}

// AttachTask binds one task to a group and pins its memory pages.
func (f *CpusetMigrationFence) AttachTask(taskID, groupID string, pages []PageRef) error {
	return errNotImplemented
}

// Migrate commits processor affinity, memory node affinity and group
// membership in one step.
func (f *CpusetMigrationFence) Migrate(taskID, targetGroupID string) (MigrationResult, error) {
	return MigrationResult{}, errNotImplemented
}

// Task returns one task.
func (f *CpusetMigrationFence) Task(taskID string) (TaskStatus, bool) {
	return TaskStatus{}, false
}

// Group returns one control group.
func (f *CpusetMigrationFence) Group(groupID string) (GroupStatus, bool) {
	return GroupStatus{}, false
}

// SetCPUOnline removes one processor from the online set or adds it back.
func (f *CpusetMigrationFence) SetCPUOnline(cpu int, online bool) error {
	return errNotImplemented
}

// Stats reports group, task, migration and rejection counters.
func (f *CpusetMigrationFence) Stats() CpusetStats {
	return CpusetStats{}
}

// Snapshot exports groups, allowed sets, online processors, tasks and
// migration counters.
func (f *CpusetMigrationFence) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces fence state from a snapshot.
func (f *CpusetMigrationFence) Restore(data []byte) error {
	return errNotImplemented
}
