package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"strings"
	"sync"
)

// Errors reported while building time namespaces, setting their offset,
// joining processes and moving state through snapshots.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrNamespaceExists   = errors.New("time namespace already exists")
	ErrNamespaceNotFound = errors.New("time namespace not found")
	ErrNamespaceFrozen   = errors.New("time namespace offset already frozen")
	ErrNamespaceBudget   = errors.New("time namespace budget exhausted")
	ErrDepthBudget       = errors.New("time namespace depth budget exhausted")
	ErrMemberBudget      = errors.New("time namespace member budget exhausted")
	ErrOffsetOutOfRange  = errors.New("time namespace offset out of range")
	ErrProcessExists     = errors.New("process already exists")
	ErrProcessNotFound   = errors.New("process not found")
	ErrMonotonicRegress  = errors.New("monotonic reading would regress")
	ErrBadSnapshot       = errors.New("malformed time namespace snapshot")
)

// TimeNsConfig carries the bounds used by the guard. A non-positive bound means
// no bound.
type TimeNsConfig struct {
	MaxNamespaces int
	MaxMembers    int
	MaxDepth      int
	MaxOffset     int64
}

// NamespaceStatus is the observable state of one time namespace.
type NamespaceStatus struct {
	NamespaceID      string
	ParentID         string
	Depth            int
	Offset           int64
	Monotonic        int64
	Frozen           bool
	FreezeGeneration int
	Members          int
}

// ClockReading is one clock value converted through the namespace offset. The
// raw offset itself is never part of the reading.
type ClockReading struct {
	NamespaceID      string
	Monotonic        int64
	Boot             int64
	FreezeGeneration int
}

// ProcessStatus is the observable state of one process.
type ProcessStatus struct {
	ProcessID   string
	NamespaceID string
	Reading     int64
}

// TimeNsStats reports namespace, freeze and member counters.
type TimeNsStats struct {
	Namespaces int
	Frozen     int
	Members    int
	Processes  int
	MaxDepth   int
}

// TimeNsOffsetGuard owns time namespaces, their offsets and the processes
// attached to them.
type TimeNsOffsetGuard struct {
	cfg TimeNsConfig
	mu  sync.Mutex

	namespaces map[string]*namespaceState
	processes  map[string]*processState
}

type namespaceState struct {
	parentID         string
	depth            int
	offset           int64
	monotonic        int64
	frozen           bool
	freezeGeneration int
	members          map[string]struct{}
}

type processState struct {
	namespaceID string
	reading     int64
}

const snapshotVersion = 1

type snapshotNamespace struct {
	NamespaceID      string   `json:"namespace_id"`
	ParentID         string   `json:"parent_id"`
	Depth            int      `json:"depth"`
	Offset           int64    `json:"offset"`
	Monotonic        int64    `json:"monotonic"`
	Frozen           bool     `json:"frozen"`
	FreezeGeneration int      `json:"freeze_generation"`
	Members          []string `json:"members"`
}

type snapshotProcess struct {
	ProcessID   string `json:"process_id"`
	NamespaceID string `json:"namespace_id"`
	Reading     int64  `json:"reading"`
}

type timeNsSnapshot struct {
	Version    int                 `json:"version"`
	Namespaces []snapshotNamespace `json:"namespaces"`
	Processes  []snapshotProcess   `json:"processes"`
}

// NewTimeNsOffsetGuard builds a guard with a root process and no namespaces.
func NewTimeNsOffsetGuard(cfg TimeNsConfig) *TimeNsOffsetGuard {
	g := &TimeNsOffsetGuard{
		cfg:        cfg,
		namespaces: make(map[string]*namespaceState),
		processes:  make(map[string]*processState),
	}
	g.processes["root"] = &processState{}
	return g
}

// Config returns the bounds the guard was built with.
func (g *TimeNsOffsetGuard) Config() TimeNsConfig {
	return g.cfg
}

// CreateNamespace registers one time namespace below parentID. An empty parent
// creates a top-level namespace.
func (g *TimeNsOffsetGuard) CreateNamespace(parentID, namespaceID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankID(namespaceID) {
		return ErrInvalidRequest
	}
	if _, exists := g.namespaces[namespaceID]; exists {
		return ErrNamespaceExists
	}

	depth := 0
	if parentID != "" {
		parent, exists := g.namespaces[parentID]
		if !exists {
			return ErrNamespaceNotFound
		}
		depth = parent.depth + 1
	}
	if g.cfg.MaxDepth > 0 && depth > g.cfg.MaxDepth {
		return ErrDepthBudget
	}
	if g.cfg.MaxNamespaces > 0 && len(g.namespaces) >= g.cfg.MaxNamespaces {
		return ErrNamespaceBudget
	}

	g.namespaces[namespaceID] = &namespaceState{
		parentID: parentID,
		depth:    depth,
		members:  make(map[string]struct{}),
	}
	return nil
}

// SetOffset sets the boot clock offset of an unfrozen, memberless namespace.
func (g *TimeNsOffsetGuard) SetOffset(namespaceID string, offset int64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankID(namespaceID) {
		return ErrInvalidRequest
	}
	ns, exists := g.namespaces[namespaceID]
	if !exists {
		return ErrNamespaceNotFound
	}
	if ns.frozen || len(ns.members) != 0 {
		return ErrNamespaceFrozen
	}
	if !offsetInRange(offset, g.cfg.MaxOffset) {
		return ErrOffsetOutOfRange
	}

	ns.offset = offset
	return nil
}

// Join moves a process into a namespace after checking its monotonic reading.
func (g *TimeNsOffsetGuard) Join(namespaceID, processID string, monotonic int64) (ClockReading, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankID(namespaceID) {
		return ClockReading{}, ErrInvalidRequest
	}
	ns, exists := g.namespaces[namespaceID]
	if !exists {
		return ClockReading{}, ErrNamespaceNotFound
	}
	if blankID(processID) {
		return ClockReading{}, ErrInvalidRequest
	}
	process, exists := g.processes[processID]
	if !exists {
		return ClockReading{}, ErrProcessNotFound
	}
	if monotonic < 0 {
		return ClockReading{}, ErrInvalidRequest
	}
	if monotonic < process.reading {
		return ClockReading{}, ErrMonotonicRegress
	}

	if process.namespaceID == namespaceID {
		process.reading = monotonic
		return clockReading(namespaceID, monotonic, ns), nil
	}

	if _, member := ns.members[processID]; !member &&
		g.cfg.MaxMembers > 0 && len(ns.members) >= g.cfg.MaxMembers {
		return ClockReading{}, ErrMemberBudget
	}

	if err := g.addMember(ns, processID); err != nil {
		return ClockReading{}, err
	}
	if process.namespaceID != "" {
		if previous, ok := g.namespaces[process.namespaceID]; ok {
			delete(previous.members, processID)
		}
	}
	process.namespaceID = namespaceID
	process.reading = monotonic
	return clockReading(namespaceID, monotonic, ns), nil
}

// Leave removes a process from its namespace.
func (g *TimeNsOffsetGuard) Leave(processID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, exists := g.processes[processID]
	if !exists {
		return ErrProcessNotFound
	}
	if process.namespaceID == "" {
		return nil
	}
	if ns, ok := g.namespaces[process.namespaceID]; ok {
		delete(ns.members, processID)
	}
	process.namespaceID = ""
	return nil
}

// Spawn derives a process that inherits the namespace and reading of its
// parent.
func (g *TimeNsOffsetGuard) Spawn(parentProcessID, childProcessID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankID(parentProcessID) {
		return ErrProcessNotFound
	}
	parent, exists := g.processes[parentProcessID]
	if !exists {
		return ErrProcessNotFound
	}
	if blankID(childProcessID) {
		return ErrInvalidRequest
	}
	if _, exists := g.processes[childProcessID]; exists {
		return ErrProcessExists
	}

	if parent.namespaceID != "" {
		ns, exists := g.namespaces[parent.namespaceID]
		if !exists {
			return ErrNamespaceNotFound
		}
		if g.cfg.MaxMembers > 0 && len(ns.members) >= g.cfg.MaxMembers {
			return ErrMemberBudget
		}
		if err := g.addMember(ns, childProcessID); err != nil {
			return err
		}
	}

	g.processes[childProcessID] = &processState{
		namespaceID: parent.namespaceID,
		reading:     parent.reading,
	}
	return nil
}

// Tick advances the namespace monotonic clock and returns the converted
// reading.
func (g *TimeNsOffsetGuard) Tick(namespaceID string, delta int64) (ClockReading, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankID(namespaceID) {
		return ClockReading{}, ErrInvalidRequest
	}
	ns, exists := g.namespaces[namespaceID]
	if !exists {
		return ClockReading{}, ErrNamespaceNotFound
	}
	if delta < 0 {
		return ClockReading{}, ErrInvalidRequest
	}
	if ns.monotonic > math.MaxInt64-delta {
		return ClockReading{}, ErrInvalidRequest
	}

	ns.monotonic += delta
	return clockReading(namespaceID, ns.monotonic, ns), nil
}

// Read returns the current converted reading of one namespace.
func (g *TimeNsOffsetGuard) Read(namespaceID string) (ClockReading, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankID(namespaceID) {
		return ClockReading{}, ErrInvalidRequest
	}
	ns, exists := g.namespaces[namespaceID]
	if !exists {
		return ClockReading{}, ErrNamespaceNotFound
	}
	return clockReading(namespaceID, ns.monotonic, ns), nil
}

// Namespace returns one time namespace.
func (g *TimeNsOffsetGuard) Namespace(namespaceID string) (NamespaceStatus, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ns, exists := g.namespaces[namespaceID]
	if !exists {
		return NamespaceStatus{}, false
	}
	return NamespaceStatus{
		NamespaceID:      namespaceID,
		ParentID:         ns.parentID,
		Depth:            ns.depth,
		Offset:           ns.offset,
		Monotonic:        ns.monotonic,
		Frozen:           ns.frozen,
		FreezeGeneration: ns.freezeGeneration,
		Members:          len(ns.members),
	}, true
}

// Process returns one process.
func (g *TimeNsOffsetGuard) Process(processID string) (ProcessStatus, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	process, exists := g.processes[processID]
	if !exists {
		return ProcessStatus{}, false
	}
	return ProcessStatus{
		ProcessID:   processID,
		NamespaceID: process.namespaceID,
		Reading:     process.reading,
	}, true
}

// Stats reports namespace, freeze and member counters.
func (g *TimeNsOffsetGuard) Stats() TimeNsStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := TimeNsStats{
		Namespaces: len(g.namespaces),
		Processes:  len(g.processes),
	}
	for _, ns := range g.namespaces {
		if ns.frozen {
			stats.Frozen++
		}
		stats.Members += len(ns.members)
		if ns.depth > stats.MaxDepth {
			stats.MaxDepth = ns.depth
		}
	}
	return stats
}

// Snapshot exports namespaces, offsets, freeze state, members and process
// readings.
func (g *TimeNsOffsetGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot := timeNsSnapshot{
		Version:    snapshotVersion,
		Namespaces: make([]snapshotNamespace, 0, len(g.namespaces)),
		Processes:  make([]snapshotProcess, 0, len(g.processes)),
	}
	for id, ns := range g.namespaces {
		members := make([]string, 0, len(ns.members))
		for processID := range ns.members {
			members = append(members, processID)
		}
		sort.Strings(members)
		snapshot.Namespaces = append(snapshot.Namespaces, snapshotNamespace{
			NamespaceID:      id,
			ParentID:         ns.parentID,
			Depth:            ns.depth,
			Offset:           ns.offset,
			Monotonic:        ns.monotonic,
			Frozen:           ns.frozen,
			FreezeGeneration: ns.freezeGeneration,
			Members:          members,
		})
	}
	sort.Slice(snapshot.Namespaces, func(i, j int) bool {
		return snapshot.Namespaces[i].NamespaceID < snapshot.Namespaces[j].NamespaceID
	})
	for id, process := range g.processes {
		snapshot.Processes = append(snapshot.Processes, snapshotProcess{
			ProcessID:   id,
			NamespaceID: process.namespaceID,
			Reading:     process.reading,
		})
	}
	sort.Slice(snapshot.Processes, func(i, j int) bool {
		return snapshot.Processes[i].ProcessID < snapshot.Processes[j].ProcessID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces guard state from a snapshot without unfreezing a namespace
// that is currently frozen.
func (g *TimeNsOffsetGuard) Restore(data []byte) error {
	snapshot, err := decodeSnapshot(data)
	if err != nil {
		return ErrBadSnapshot
	}
	namespaces, processes, err := g.validateSnapshot(snapshot)
	if err != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	for id, restored := range namespaces {
		current, exists := g.namespaces[id]
		if !exists || !current.frozen {
			continue
		}
		restored.frozen = true
		restored.offset = current.offset
		if restored.freezeGeneration < current.freezeGeneration {
			restored.freezeGeneration = current.freezeGeneration
		}
	}

	g.namespaces = namespaces
	g.processes = processes
	return nil
}

func blankID(id string) bool {
	return id == "" || strings.TrimSpace(id) == ""
}

func offsetInRange(offset, maxOffset int64) bool {
	if maxOffset <= 0 {
		return true
	}
	return offset >= -maxOffset && offset <= maxOffset
}

func clockReading(namespaceID string, monotonic int64, ns *namespaceState) ClockReading {
	return ClockReading{
		NamespaceID:      namespaceID,
		Monotonic:        monotonic,
		Boot:             monotonic + ns.offset,
		FreezeGeneration: ns.freezeGeneration,
	}
}

func (g *TimeNsOffsetGuard) addMember(ns *namespaceState, processID string) error {
	if _, exists := ns.members[processID]; exists {
		return nil
	}
	if g.cfg.MaxMembers > 0 && len(ns.members) >= g.cfg.MaxMembers {
		return ErrMemberBudget
	}
	if !ns.frozen {
		ns.frozen = true
		ns.freezeGeneration++
	}
	ns.members[processID] = struct{}{}
	return nil
}

func decodeSnapshot(data []byte) (timeNsSnapshot, error) {
	var snapshot timeNsSnapshot
	if len(bytes.TrimSpace(data)) == 0 {
		return snapshot, ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return snapshot, ErrBadSnapshot
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return snapshot, ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion {
		return snapshot, ErrBadSnapshot
	}
	return snapshot, nil
}

func (g *TimeNsOffsetGuard) validateSnapshot(snapshot timeNsSnapshot) (map[string]*namespaceState, map[string]*processState, error) {
	bad := errors.New("bad snapshot")
	namespaces := make(map[string]*namespaceState, len(snapshot.Namespaces))
	processes := make(map[string]*processState, len(snapshot.Processes))

	if g.cfg.MaxNamespaces > 0 && len(snapshot.Namespaces) > g.cfg.MaxNamespaces {
		return nil, nil, bad
	}
	for _, restored := range snapshot.Namespaces {
		if blankID(restored.NamespaceID) || restored.Depth < 0 || restored.Monotonic < 0 ||
			restored.FreezeGeneration < 0 || !offsetInRange(restored.Offset, g.cfg.MaxOffset) {
			return nil, nil, bad
		}
		if _, exists := namespaces[restored.NamespaceID]; exists {
			return nil, nil, bad
		}

		members := make(map[string]struct{}, len(restored.Members))
		for _, processID := range restored.Members {
			if blankID(processID) {
				return nil, nil, bad
			}
			if _, exists := members[processID]; exists {
				return nil, nil, bad
			}
			members[processID] = struct{}{}
		}
		if len(members) > 0 && (!restored.Frozen || restored.FreezeGeneration <= 0) {
			return nil, nil, bad
		}
		if restored.Frozen && restored.FreezeGeneration <= 0 {
			return nil, nil, bad
		}
		if !restored.Frozen && restored.FreezeGeneration != 0 {
			return nil, nil, bad
		}
		if g.cfg.MaxMembers > 0 && len(members) > g.cfg.MaxMembers {
			return nil, nil, bad
		}

		namespaces[restored.NamespaceID] = &namespaceState{
			parentID:         restored.ParentID,
			depth:            restored.Depth,
			offset:           restored.Offset,
			monotonic:        restored.Monotonic,
			frozen:           restored.Frozen,
			freezeGeneration: restored.FreezeGeneration,
			members:          members,
		}
	}

	for _, ns := range namespaces {
		if ns.parentID == "" {
			if ns.depth != 0 {
				return nil, nil, bad
			}
			continue
		}
		parent, exists := namespaces[ns.parentID]
		if !exists || parent.depth+1 != ns.depth {
			return nil, nil, bad
		}
		if g.cfg.MaxDepth > 0 && ns.depth > g.cfg.MaxDepth {
			return nil, nil, bad
		}
	}

	for _, restored := range snapshot.Processes {
		if blankID(restored.ProcessID) || restored.Reading < 0 {
			return nil, nil, bad
		}
		if _, exists := processes[restored.ProcessID]; exists {
			return nil, nil, bad
		}
		if restored.NamespaceID != "" {
			ns, exists := namespaces[restored.NamespaceID]
			if !exists {
				return nil, nil, bad
			}
			if _, member := ns.members[restored.ProcessID]; !member {
				return nil, nil, bad
			}
		}
		processes[restored.ProcessID] = &processState{
			namespaceID: restored.NamespaceID,
			reading:     restored.Reading,
		}
	}
	if _, exists := processes["root"]; !exists {
		return nil, nil, bad
	}

	for namespaceID, ns := range namespaces {
		for processID := range ns.members {
			process, exists := processes[processID]
			if !exists || process.namespaceID != namespaceID {
				return nil, nil, bad
			}
		}
	}
	return namespaces, processes, nil
}
