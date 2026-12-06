package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

type groupState struct {
	id      string
	parent  string
	cpus    []int
	nodes   []int
	cpuSet  map[int]struct{}
	nodeSet map[int]struct{}
}

type taskState struct {
	id    string
	group string
	cpus  []int
	nodes []int
	pages []PageRef
}

// CpusetMigrationFence owns the control group tree, its processor and memory
// node sets and the tasks attached to groups.
type CpusetMigrationFence struct {
	cfg CpusetConfig
	mu  sync.Mutex

	groups     map[string]*groupState
	onlineCPUs map[int]bool
	tasks      map[string]*taskState
	migrations int
	rejections int
}

// NewCpusetMigrationFence builds a fence with a root group that owns every
// processor and memory node from 0 up to a configured bound.
func NewCpusetMigrationFence(cfg CpusetConfig) *CpusetMigrationFence {
	rootCPUs := indices(cfg.MaxCPUs)
	rootNodes := indices(cfg.MaxNodes)
	f := &CpusetMigrationFence{
		cfg:        cfg,
		groups:     make(map[string]*groupState),
		onlineCPUs: make(map[int]bool),
		tasks:      make(map[string]*taskState),
	}
	for _, cpu := range rootCPUs {
		f.onlineCPUs[cpu] = true
	}
	root := newGroupState("root", "")
	setGroupCPUs(root, rootCPUs)
	setGroupNodes(root, rootNodes)
	f.groups["root"] = root
	return f
}

// Config returns the bounds the fence was built with.
func (f *CpusetMigrationFence) Config() CpusetConfig {
	return f.cfg
}

// CreateGroup registers one control group below parentID.
func (f *CpusetMigrationFence) CreateGroup(groupID, parentID string) error {
	if isBlank(groupID) {
		return ErrInvalidRequest
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.groups[groupID]; ok {
		return ErrGroupExists
	}
	parent, ok := f.groups[parentID]
	if !ok {
		return ErrGroupNotFound
	}
	if f.cfg.MaxGroups > 0 && len(f.groups) >= f.cfg.MaxGroups {
		return ErrGroupBudget
	}

	root := f.groups["root"]
	group := newGroupState(groupID, parent.id)
	setGroupCPUs(group, root.cpus)
	setGroupNodes(group, root.nodes)
	f.groups[groupID] = group
	return nil
}

// SetCPUs replaces the processors allowed directly by one group.
func (f *CpusetMigrationFence) SetCPUs(groupID string, cpus []int) error {
	if isBlank(groupID) {
		return ErrInvalidRequest
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	group, ok := f.groups[groupID]
	if !ok {
		return ErrGroupNotFound
	}
	normalized, err := f.normalizeCPUs(cpus)
	if err != nil {
		return err
	}
	setGroupCPUs(group, normalized)
	return nil
}

// SetMemoryNodes replaces the memory nodes allowed directly by one group.
func (f *CpusetMigrationFence) SetMemoryNodes(groupID string, nodes []int) error {
	if isBlank(groupID) {
		return ErrInvalidRequest
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	group, ok := f.groups[groupID]
	if !ok {
		return ErrGroupNotFound
	}
	normalized, err := f.normalizeNodes(nodes)
	if err != nil {
		return err
	}
	setGroupNodes(group, normalized)
	return nil
}

// Effective returns the intersection of a group and all its ancestors, ordered
// ascending.
func (f *CpusetMigrationFence) Effective(groupID string) ([]int, []int, error) {
	if isBlank(groupID) {
		return nil, nil, ErrInvalidRequest
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	group, ok := f.groups[groupID]
	if !ok {
		return nil, nil, ErrGroupNotFound
	}
	cpus, nodes := f.effectiveGroup(group)
	return cpus, nodes, nil
}

// AttachTask binds one task to a group and pins its memory pages.
func (f *CpusetMigrationFence) AttachTask(taskID, groupID string, pages []PageRef) error {
	if isBlank(taskID) || isBlank(groupID) {
		return ErrInvalidRequest
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	group, ok := f.groups[groupID]
	if !ok {
		return ErrGroupNotFound
	}
	if _, exists := f.tasks[taskID]; exists {
		return ErrTaskExists
	}

	cpus, nodes := f.effectiveGroup(group)
	if len(cpus) == 0 {
		return ErrEmptyCPUSet
	}
	if len(nodes) == 0 {
		return ErrEmptyNodeSet
	}
	if f.cfg.MaxTasks > 0 && len(f.tasks) >= f.cfg.MaxTasks {
		return ErrTaskBudget
	}
	if f.cfg.MaxTasksPerGroup > 0 && f.taskCount(groupID) >= f.cfg.MaxTasksPerGroup {
		return ErrGroupTaskBudget
	}
	if f.cfg.MaxPagesPerTask > 0 && len(pages) > f.cfg.MaxPagesPerTask {
		return ErrPageBudget
	}
	for _, page := range pages {
		if !f.validNode(page.Node) {
			return ErrInvalidNode
		}
	}

	f.tasks[taskID] = &taskState{
		id:    taskID,
		group: groupID,
		cpus:  cpus,
		nodes: nodes,
		pages: clonePages(pages),
	}
	return nil
}

// Migrate commits processor affinity, memory node affinity and group
// membership in one step.
func (f *CpusetMigrationFence) Migrate(taskID, targetGroupID string) (MigrationResult, error) {
	if isBlank(taskID) || isBlank(targetGroupID) {
		return MigrationResult{}, ErrInvalidRequest
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	task, ok := f.tasks[taskID]
	if !ok {
		return MigrationResult{}, ErrTaskNotFound
	}
	target, ok := f.groups[targetGroupID]
	if !ok {
		return MigrationResult{}, ErrGroupNotFound
	}

	// The effective sets must be computed before their emptiness is checked:
	// a non-empty local set can still be fenced off by an ancestor or by CPUs
	// that are no longer online.
	cpus, nodes := f.effectiveGroup(target)
	if len(cpus) == 0 {
		f.rejections++
		return MigrationResult{}, ErrEmptyCPUSet
	}
	if len(nodes) == 0 {
		f.rejections++
		return MigrationResult{}, ErrEmptyNodeSet
	}
	nodeSet := make(map[int]struct{}, len(nodes))
	for _, node := range nodes {
		nodeSet[node] = struct{}{}
	}
	for _, page := range task.pages {
		if _, ok := nodeSet[page.Node]; !ok {
			f.rejections++
			return MigrationResult{}, ErrPageNodeFence
		}
	}
	if targetGroupID != task.group && f.cfg.MaxTasksPerGroup > 0 &&
		f.taskCount(targetGroupID) >= f.cfg.MaxTasksPerGroup {
		f.rejections++
		return MigrationResult{}, ErrGroupTaskBudget
	}

	from := task.group
	task.group = targetGroupID
	task.cpus = cpus
	task.nodes = nodes
	f.migrations++
	return MigrationResult{
		TaskID:    task.id,
		FromGroup: from,
		ToGroup:   targetGroupID,
		CPUs:      cloneInts(cpus),
		Nodes:     cloneInts(nodes),
	}, nil
}

// Task returns one task.
func (f *CpusetMigrationFence) Task(taskID string) (TaskStatus, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	task, ok := f.tasks[taskID]
	if !ok {
		return TaskStatus{}, false
	}
	return TaskStatus{
		TaskID:  task.id,
		GroupID: task.group,
		CPUs:    cloneInts(task.cpus),
		Nodes:   cloneInts(task.nodes),
		Pages:   clonePages(task.pages),
	}, true
}

// Group returns one control group.
func (f *CpusetMigrationFence) Group(groupID string) (GroupStatus, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	group, ok := f.groups[groupID]
	if !ok {
		return GroupStatus{}, false
	}
	effectiveCPUs, effectiveNodes := f.effectiveGroup(group)
	return GroupStatus{
		GroupID:        group.id,
		ParentID:       group.parent,
		CPUs:           cloneInts(group.cpus),
		Nodes:          cloneInts(group.nodes),
		EffectiveCPUs:  effectiveCPUs,
		EffectiveNodes: effectiveNodes,
		Tasks:          f.taskCount(groupID),
	}, true
}

// SetCPUOnline removes one processor from the online set or adds it back.
func (f *CpusetMigrationFence) SetCPUOnline(cpu int, online bool) error {
	if !f.validCPU(cpu) {
		return ErrInvalidCPU
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if online {
		f.onlineCPUs[cpu] = true
	} else {
		delete(f.onlineCPUs, cpu)
	}
	return nil
}

// Stats reports group, task, migration and rejection counters.
func (f *CpusetMigrationFence) Stats() CpusetStats {
	f.mu.Lock()
	defer f.mu.Unlock()

	return CpusetStats{
		Groups:     len(f.groups),
		Tasks:      len(f.tasks),
		Migrations: f.migrations,
		Rejections: f.rejections,
	}
}

type snapshotGroup struct {
	GroupID  string `json:"group_id"`
	ParentID string `json:"parent_id"`
	CPUs     []int  `json:"cpus"`
	Nodes    []int  `json:"nodes"`
}

type snapshotTask struct {
	TaskID  string    `json:"task_id"`
	GroupID string    `json:"group_id"`
	CPUs    []int     `json:"cpus"`
	Nodes   []int     `json:"nodes"`
	Pages   []PageRef `json:"pages"`
}

type cpusetSnapshot struct {
	Version    int             `json:"version"`
	Groups     []snapshotGroup `json:"groups"`
	OnlineCPUs []int           `json:"online_cpus"`
	Tasks      []snapshotTask  `json:"tasks"`
	Migrations int             `json:"migrations"`
	Rejections int             `json:"rejections"`
}

const cpusetSnapshotVersion = 1

// Snapshot exports groups, allowed sets, online processors, tasks and
// migration counters.
func (f *CpusetMigrationFence) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	groupIDs := make([]string, 0, len(f.groups))
	for groupID := range f.groups {
		groupIDs = append(groupIDs, groupID)
	}
	sort.Strings(groupIDs)

	groups := make([]snapshotGroup, 0, len(groupIDs))
	for _, groupID := range groupIDs {
		group := f.groups[groupID]
		groups = append(groups, snapshotGroup{
			GroupID:  group.id,
			ParentID: group.parent,
			CPUs:     cloneInts(group.cpus),
			Nodes:    cloneInts(group.nodes),
		})
	}

	online := make([]int, 0, len(f.onlineCPUs))
	for cpu, isOnline := range f.onlineCPUs {
		if isOnline {
			online = append(online, cpu)
		}
	}
	sort.Ints(online)

	taskIDs := make([]string, 0, len(f.tasks))
	for taskID := range f.tasks {
		taskIDs = append(taskIDs, taskID)
	}
	sort.Strings(taskIDs)

	tasks := make([]snapshotTask, 0, len(taskIDs))
	for _, taskID := range taskIDs {
		task := f.tasks[taskID]
		tasks = append(tasks, snapshotTask{
			TaskID:  task.id,
			GroupID: task.group,
			CPUs:    cloneInts(task.cpus),
			Nodes:   cloneInts(task.nodes),
			Pages:   clonePages(task.pages),
		})
	}

	data, err := json.Marshal(cpusetSnapshot{
		Version:    cpusetSnapshotVersion,
		Groups:     groups,
		OnlineCPUs: online,
		Tasks:      tasks,
		Migrations: f.migrations,
		Rejections: f.rejections,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces fence state from a snapshot.
func (f *CpusetMigrationFence) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap cpusetSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Version != cpusetSnapshotVersion || snap.Migrations < 0 || snap.Rejections < 0 {
		return ErrBadSnapshot
	}

	groups := make(map[string]*groupState, len(snap.Groups))
	for _, saved := range snap.Groups {
		if isBlank(saved.GroupID) {
			return ErrBadSnapshot
		}
		if _, exists := groups[saved.GroupID]; exists {
			return ErrBadSnapshot
		}
		cpus, err := f.normalizeCPUs(saved.CPUs)
		if err != nil {
			return ErrBadSnapshot
		}
		nodes, err := f.normalizeNodes(saved.Nodes)
		if err != nil {
			return ErrBadSnapshot
		}
		group := newGroupState(saved.GroupID, saved.ParentID)
		setGroupCPUs(group, cpus)
		setGroupNodes(group, nodes)
		groups[saved.GroupID] = group
	}

	root, ok := groups["root"]
	if !ok || root.parent != "" {
		return ErrBadSnapshot
	}
	if f.cfg.MaxGroups > 0 && len(groups) > f.cfg.MaxGroups {
		return ErrBadSnapshot
	}
	for groupID, group := range groups {
		if groupID == "root" {
			continue
		}
		if isBlank(group.parent) {
			return ErrBadSnapshot
		}
		if _, exists := groups[group.parent]; !exists {
			return ErrBadSnapshot
		}
	}
	for groupID := range groups {
		seen := make(map[string]struct{}, len(groups))
		current := groupID
		for {
			if _, repeated := seen[current]; repeated {
				return ErrBadSnapshot
			}
			seen[current] = struct{}{}
			if current == "root" {
				break
			}
			current = groups[current].parent
		}
	}

	onlineCPUs := make(map[int]bool, len(snap.OnlineCPUs))
	for _, cpu := range snap.OnlineCPUs {
		if !f.validCPU(cpu) {
			return ErrBadSnapshot
		}
		onlineCPUs[cpu] = true
	}
	if f.cfg.MaxTasks > 0 && len(snap.Tasks) > f.cfg.MaxTasks {
		return ErrBadSnapshot
	}

	tasks := make(map[string]*taskState, len(snap.Tasks))
	groupTaskCounts := make(map[string]int, len(groups))
	for _, saved := range snap.Tasks {
		if isBlank(saved.TaskID) {
			return ErrBadSnapshot
		}
		if _, exists := tasks[saved.TaskID]; exists {
			return ErrBadSnapshot
		}
		group, exists := groups[saved.GroupID]
		if !exists {
			return ErrBadSnapshot
		}
		if f.cfg.MaxPagesPerTask > 0 && len(saved.Pages) > f.cfg.MaxPagesPerTask {
			return ErrBadSnapshot
		}
		for _, page := range saved.Pages {
			if !f.validNode(page.Node) {
				return ErrBadSnapshot
			}
		}
		cpus, err := f.normalizeCPUs(saved.CPUs)
		if err != nil {
			return ErrBadSnapshot
		}
		nodes, err := f.normalizeNodes(saved.Nodes)
		if err != nil {
			return ErrBadSnapshot
		}
		tasks[saved.TaskID] = &taskState{
			id:    saved.TaskID,
			group: group.id,
			cpus:  cpus,
			nodes: nodes,
			pages: clonePages(saved.Pages),
		}
		groupTaskCounts[group.id]++
	}
	if f.cfg.MaxTasksPerGroup > 0 {
		for _, count := range groupTaskCounts {
			if count > f.cfg.MaxTasksPerGroup {
				return ErrBadSnapshot
			}
		}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.groups = groups
	f.onlineCPUs = onlineCPUs
	f.tasks = tasks
	f.migrations = snap.Migrations
	f.rejections = snap.Rejections
	return nil
}

func (f *CpusetMigrationFence) effectiveGroup(group *groupState) ([]int, []int) {
	cpus := cloneInts(group.cpus)
	nodes := cloneInts(group.nodes)

	seen := make(map[string]struct{}, len(f.groups))
	seen[group.id] = struct{}{}
	ancestor := group
	for ancestor.parent != "" {
		parent, ok := f.groups[ancestor.parent]
		if !ok {
			break
		}
		if _, repeated := seen[parent.id]; repeated {
			break
		}
		seen[parent.id] = struct{}{}
		cpus = intersectInts(cpus, parent.cpuSet)
		nodes = intersectInts(nodes, parent.nodeSet)
		ancestor = parent
	}

	online := make([]int, 0, len(cpus))
	for _, cpu := range cpus {
		if f.onlineCPUs[cpu] {
			online = append(online, cpu)
		}
	}
	return online, nodes
}

func (f *CpusetMigrationFence) taskCount(groupID string) int {
	count := 0
	for _, task := range f.tasks {
		if task.group == groupID {
			count++
		}
	}
	return count
}

func (f *CpusetMigrationFence) validCPU(cpu int) bool {
	return cpu >= 0 && (f.cfg.MaxCPUs <= 0 || cpu < f.cfg.MaxCPUs)
}

func (f *CpusetMigrationFence) validNode(node int) bool {
	return node >= 0 && (f.cfg.MaxNodes <= 0 || node < f.cfg.MaxNodes)
}

func (f *CpusetMigrationFence) normalizeCPUs(cpus []int) ([]int, error) {
	set := make(map[int]struct{}, len(cpus))
	for _, cpu := range cpus {
		if !f.validCPU(cpu) {
			return nil, ErrInvalidCPU
		}
		set[cpu] = struct{}{}
	}
	result := make([]int, 0, len(set))
	for cpu := range set {
		result = append(result, cpu)
	}
	sort.Ints(result)
	return result, nil
}

func (f *CpusetMigrationFence) normalizeNodes(nodes []int) ([]int, error) {
	set := make(map[int]struct{}, len(nodes))
	for _, node := range nodes {
		if !f.validNode(node) {
			return nil, ErrInvalidNode
		}
		set[node] = struct{}{}
	}
	result := make([]int, 0, len(set))
	for node := range set {
		result = append(result, node)
	}
	sort.Ints(result)
	return result, nil
}

func newGroupState(groupID, parentID string) *groupState {
	return &groupState{
		id:      groupID,
		parent:  parentID,
		cpuSet:  make(map[int]struct{}),
		nodeSet: make(map[int]struct{}),
	}
}

func setGroupCPUs(group *groupState, cpus []int) {
	group.cpus = cloneInts(cpus)
	group.cpuSet = make(map[int]struct{}, len(group.cpus))
	for _, cpu := range group.cpus {
		group.cpuSet[cpu] = struct{}{}
	}
}

func setGroupNodes(group *groupState, nodes []int) {
	group.nodes = cloneInts(nodes)
	group.nodeSet = make(map[int]struct{}, len(group.nodes))
	for _, node := range group.nodes {
		group.nodeSet[node] = struct{}{}
	}
}

func indices(bound int) []int {
	if bound <= 0 {
		return []int{}
	}
	result := make([]int, bound)
	for i := range result {
		result[i] = i
	}
	return result
}

func intersectInts(values []int, allowed map[int]struct{}) []int {
	result := make([]int, 0, len(values))
	for _, value := range values {
		if _, ok := allowed[value]; ok {
			result = append(result, value)
		}
	}
	return result
}

func cloneInts(values []int) []int {
	result := make([]int, len(values))
	copy(result, values)
	return result
}

func clonePages(pages []PageRef) []PageRef {
	result := make([]PageRef, len(pages))
	copy(result, pages)
	return result
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
