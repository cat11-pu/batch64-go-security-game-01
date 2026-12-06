package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"sync"
)

// Errors returned by the process handle guard.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrProcessExists       = errors.New("process is already running")
	ErrProcessNotFound     = errors.New("process record not found")
	ErrProcessExited       = errors.New("process has exited")
	ErrAlreadyExited       = errors.New("process already exited")
	ErrGenerationExhausted = errors.New("start generation exhausted")
	ErrGenerationMismatch  = errors.New("start generation mismatch")
	ErrHandleNotFound      = errors.New("process handle not found")
	ErrHandleBudget        = errors.New("process handle budget exhausted")
	ErrWaiterBudget        = errors.New("wait receipt budget exhausted")
	ErrReceiptNotFound     = errors.New("wait receipt not found")
	ErrBadSnapshot         = errors.New("malformed pidfd snapshot")
)

const snapshotMagic = "pidfd-generation-guard/v1"

// PidfdConfig carries the limits used by one guard instance.
type PidfdConfig struct {
	MaxHandlesPerProcess int
	MaxGeneration        uint64
	MaxWaiters           int
}

// ProcessInfo is the observable state of one process record.
type ProcessInfo struct {
	PID             int
	StartGeneration uint64
	Exited          bool
	ExitCode        int
	Handles         int
}

// HandleInfo is the observable state of one process handle copy.
type HandleInfo struct {
	HandleID        uint64
	PID             int
	StartGeneration uint64
	OpenGeneration  uint64
	Active          bool
	Exited          bool
	Copies          int
}

// SignalResult reports one signal attempt.
type SignalResult struct {
	PID             int
	StartGeneration uint64
	Signal          int
	Delivered       bool
	Exited          bool
}

// WaitReceipt is one registered or resolved wait observation.
type WaitReceipt struct {
	ReceiptID       uint64
	HandleID        uint64
	PID             int
	StartGeneration uint64
	Exited          bool
	ExitCode        int
}

// PidfdStats summarises one guard instance.
type PidfdStats struct {
	Processes     int
	Running       int
	Exited        int
	Handles       int
	ActiveHandles int
	Signals       int
	DeniedOps     int
	Waiters       int
}

type processRecord struct {
	pid             int
	startGeneration uint64
	exited          bool
	exitCode        int
	handleCount     int
	activeHandles   int
}

// Copies of one opened handle share this record. Closing one copy only removes
// its ID; exiting a process changes the shared group state exactly once.
type handleGroup struct {
	pid             int
	startGeneration uint64
	openGeneration  uint64
	active          bool
	exited          bool
	exitCode        int
	copies          map[uint64]struct{}
}

type receiptRecord struct {
	id              uint64
	handleID        uint64
	pid             int
	startGeneration uint64
	resolved        bool
	exited          bool
	exitCode        int
}

// PidfdGenerationGuard owns process records, start generations, process
// handles and wait receipts.
type PidfdGenerationGuard struct {
	cfg PidfdConfig

	mu                  sync.Mutex
	processes           map[int]*processRecord
	handles             map[uint64]*handleGroup
	receipts            map[uint64]*receiptRecord
	lastStartGeneration uint64
	lastOpenGeneration  uint64
	nextHandleID        uint64
	nextReceiptID       uint64
	signals             int
	deniedOps           int
	activeWaiters       int
}

type snapshotProcess struct {
	PID             int    `json:"pid"`
	StartGeneration uint64 `json:"start_generation"`
	Exited          bool   `json:"exited"`
	ExitCode        int    `json:"exit_code"`
}

type snapshotHandleGroup struct {
	PID             int      `json:"pid"`
	StartGeneration uint64   `json:"start_generation"`
	OpenGeneration  uint64   `json:"open_generation"`
	Active          bool     `json:"active"`
	Exited          bool     `json:"exited"`
	ExitCode        int      `json:"exit_code"`
	CopyIDs         []uint64 `json:"copy_ids"`
}

type snapshotReceipt struct {
	ReceiptID       uint64 `json:"receipt_id"`
	HandleID        uint64 `json:"handle_id"`
	PID             int    `json:"pid"`
	StartGeneration uint64 `json:"start_generation"`
	Resolved        bool   `json:"resolved"`
	Exited          bool   `json:"exited"`
	ExitCode        int    `json:"exit_code"`
}

type snapshotState struct {
	Magic               string                `json:"magic"`
	Processes           []snapshotProcess     `json:"processes"`
	Handles             []snapshotHandleGroup `json:"handles"`
	Receipts            []snapshotReceipt     `json:"receipts"`
	LastStartGeneration uint64                `json:"last_start_generation"`
	LastOpenGeneration  uint64                `json:"last_open_generation"`
	NextHandleID        uint64                `json:"next_handle_id"`
	NextReceiptID       uint64                `json:"next_receipt_id"`
	Signals             int                   `json:"signals"`
	DeniedOps           int                   `json:"denied_ops"`
}

// NewPidfdGenerationGuard builds an empty guard with the given limits.
func NewPidfdGenerationGuard(cfg PidfdConfig) *PidfdGenerationGuard {
	return &PidfdGenerationGuard{
		cfg:           cfg,
		processes:     make(map[int]*processRecord),
		handles:       make(map[uint64]*handleGroup),
		receipts:      make(map[uint64]*receiptRecord),
		nextHandleID:  1,
		nextReceiptID: 1,
	}
}

// Config returns the limits the guard was built with.
func (g *PidfdGenerationGuard) Config() PidfdConfig {
	return g.cfg
}

// Spawn registers one running process with a fresh start generation.
func (g *PidfdGenerationGuard) Spawn(pid int) (ProcessInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if pid <= 0 {
		return ProcessInfo{}, ErrInvalidRequest
	}
	if current, ok := g.processes[pid]; ok && !current.exited {
		return ProcessInfo{}, ErrProcessExists
	}
	if g.cfg.MaxGeneration > 0 && g.lastStartGeneration >= g.cfg.MaxGeneration {
		return ProcessInfo{}, ErrGenerationExhausted
	}
	if g.lastStartGeneration == ^uint64(0) {
		return ProcessInfo{}, ErrGenerationExhausted
	}

	generation := g.lastStartGeneration + 1
	record := &processRecord{pid: pid, startGeneration: generation}
	g.processes[pid] = record
	g.lastStartGeneration = generation
	return processInfo(record), nil
}

// Exit marks one process exited and invalidates its generation handles.
func (g *PidfdGenerationGuard) Exit(pid int, exitCode int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.processes[pid]
	if !ok {
		return ErrProcessNotFound
	}
	if record.exited {
		return ErrAlreadyExited
	}

	record.exited = true
	record.exitCode = exitCode
	record.activeHandles = 0

	for _, group := range g.handles {
		if group.pid != pid || group.startGeneration != record.startGeneration {
			continue
		}
		group.active = false
		group.exited = true
		group.exitCode = exitCode
	}
	for _, receipt := range g.receipts {
		if receipt.pid != pid || receipt.startGeneration != record.startGeneration || receipt.resolved {
			continue
		}
		receipt.resolved = true
		receipt.exited = true
		receipt.exitCode = exitCode
		if g.activeWaiters > 0 {
			g.activeWaiters--
		}
	}
	return nil
}

// OpenHandle opens one guard handle for a running process.
func (g *PidfdGenerationGuard) OpenHandle(pid int) (HandleInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if pid <= 0 {
		return HandleInfo{}, ErrInvalidRequest
	}
	record, ok := g.processes[pid]
	if !ok {
		return HandleInfo{}, ErrProcessNotFound
	}
	if record.exited {
		return HandleInfo{}, ErrProcessExited
	}
	if g.cfg.MaxHandlesPerProcess > 0 && record.activeHandles >= g.cfg.MaxHandlesPerProcess {
		return HandleInfo{}, ErrHandleBudget
	}
	if g.nextHandleID == 0 || g.nextHandleID == ^uint64(0) {
		return HandleInfo{}, ErrGenerationExhausted
	}
	if g.lastOpenGeneration == ^uint64(0) {
		return HandleInfo{}, ErrGenerationExhausted
	}

	handleID := g.nextHandleID
	openGeneration := g.lastOpenGeneration + 1
	g.nextHandleID++
	g.lastOpenGeneration = openGeneration

	group := &handleGroup{
		pid:             pid,
		startGeneration: record.startGeneration,
		openGeneration:  openGeneration,
		active:          true,
		copies:          map[uint64]struct{}{handleID: {}},
	}
	g.handles[handleID] = group
	record.handleCount++
	record.activeHandles++
	return groupInfo(handleID, group), nil
}

// DupHandle duplicates one handle copy sharing the same invalidation state.
func (g *PidfdGenerationGuard) DupHandle(handleID uint64) (HandleInfo, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	group, ok := g.handles[handleID]
	if !ok {
		return HandleInfo{}, ErrHandleNotFound
	}
	if group.active {
		if record, ok := g.runningRecord(group.pid, group.startGeneration); ok &&
			g.cfg.MaxHandlesPerProcess > 0 &&
			record.activeHandles >= g.cfg.MaxHandlesPerProcess {
			return HandleInfo{}, ErrHandleBudget
		}
	}
	if g.nextHandleID == 0 || g.nextHandleID == ^uint64(0) {
		return HandleInfo{}, ErrGenerationExhausted
	}

	copyID := g.nextHandleID
	g.nextHandleID++
	group.copies[copyID] = struct{}{}
	g.handles[copyID] = group
	if record, ok := g.currentRecord(group.pid, group.startGeneration); ok {
		record.handleCount++
		if group.active {
			if running, ok := g.runningRecord(group.pid, group.startGeneration); ok {
				running.activeHandles++
			}
		}
	}
	return groupInfo(copyID, group), nil
}

// CloseHandle releases one handle copy.
func (g *PidfdGenerationGuard) CloseHandle(handleID uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	group, ok := g.handles[handleID]
	if !ok {
		return ErrHandleNotFound
	}
	delete(group.copies, handleID)
	delete(g.handles, handleID)
	if record, ok := g.currentRecord(group.pid, group.startGeneration); ok {
		if record.handleCount > 0 {
			record.handleCount--
		}
		if group.active && record.activeHandles > 0 {
			record.activeHandles--
		}
	}
	return nil
}

// Signal sends one signal through an active handle.
func (g *PidfdGenerationGuard) Signal(handleID uint64, signal int) (SignalResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	group, ok := g.handles[handleID]
	if !ok {
		return SignalResult{}, ErrHandleNotFound
	}
	result := SignalResult{
		PID:             group.pid,
		StartGeneration: group.startGeneration,
		Signal:          signal,
	}
	if signal <= 0 {
		return result, ErrInvalidRequest
	}
	if !group.active || group.exited {
		g.deniedOps++
		result.Exited = true
		return result, ErrProcessExited
	}
	g.signals++
	result.Delivered = true
	return result, nil
}

// SignalProcess sends one signal after matching pid and start generation.
func (g *PidfdGenerationGuard) SignalProcess(pid int, startGeneration uint64, signal int) (SignalResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	result := SignalResult{PID: pid, StartGeneration: startGeneration, Signal: signal}
	if signal <= 0 {
		return result, ErrInvalidRequest
	}
	record, ok := g.processes[pid]
	if !ok {
		return result, ErrProcessNotFound
	}
	if record.startGeneration != startGeneration {
		g.deniedOps++
		return result, ErrGenerationMismatch
	}
	if record.exited {
		g.deniedOps++
		result.Exited = true
		return result, ErrProcessExited
	}
	g.signals++
	result.Delivered = true
	return result, nil
}

// Wait registers a bounded wait receipt for one handle.
func (g *PidfdGenerationGuard) Wait(handleID uint64) (WaitReceipt, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	group, ok := g.handles[handleID]
	if !ok {
		return WaitReceipt{}, ErrHandleNotFound
	}
	if g.nextReceiptID == 0 || g.nextReceiptID == ^uint64(0) {
		return WaitReceipt{}, ErrGenerationExhausted
	}
	if group.exited {
		receipt := &receiptRecord{
			id:              g.nextReceiptID,
			handleID:        handleID,
			pid:             group.pid,
			startGeneration: group.startGeneration,
			resolved:        true,
			exited:          true,
			exitCode:        group.exitCode,
		}
		g.nextReceiptID++
		g.receipts[receipt.id] = receipt
		return receiptInfo(receipt), nil
	}
	if g.cfg.MaxWaiters > 0 && g.activeWaiters >= g.cfg.MaxWaiters {
		return WaitReceipt{}, ErrWaiterBudget
	}

	receipt := &receiptRecord{
		id:              g.nextReceiptID,
		handleID:        handleID,
		pid:             group.pid,
		startGeneration: group.startGeneration,
	}
	g.nextReceiptID++
	g.receipts[receipt.id] = receipt
	g.activeWaiters++
	return receiptInfo(receipt), nil
}

// PollWait reports one receipt and removes it once it is resolved.
func (g *PidfdGenerationGuard) PollWait(receiptID uint64) (WaitReceipt, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	receipt, ok := g.receipts[receiptID]
	if !ok {
		return WaitReceipt{}, false
	}
	info := receiptInfo(receipt)
	if receipt.resolved {
		delete(g.receipts, receiptID)
	}
	return info, true
}

// CancelWait removes one unresolved wait receipt.
func (g *PidfdGenerationGuard) CancelWait(receiptID uint64) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	receipt, ok := g.receipts[receiptID]
	if !ok {
		return ErrReceiptNotFound
	}
	if !receipt.resolved && g.activeWaiters > 0 {
		g.activeWaiters--
	}
	delete(g.receipts, receiptID)
	return nil
}

// HandleStatus returns a copy of one handle state.
func (g *PidfdGenerationGuard) HandleStatus(handleID uint64) (HandleInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	group, ok := g.handles[handleID]
	if !ok {
		return HandleInfo{}, false
	}
	return groupInfo(handleID, group), true
}

// ProcessStatus returns a copy of one process record.
func (g *PidfdGenerationGuard) ProcessStatus(pid int) (ProcessInfo, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.processes[pid]
	if !ok {
		return ProcessInfo{}, false
	}
	return processInfo(record), true
}

// Stats reports process, handle and wait occupancy.
func (g *PidfdGenerationGuard) Stats() PidfdStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := PidfdStats{
		Processes: len(g.processes),
		Signals:   g.signals,
		DeniedOps: g.deniedOps,
		Waiters:   g.activeWaiters,
	}
	for _, record := range g.processes {
		if record.exited {
			stats.Exited++
		} else {
			stats.Running++
		}
	}
	for _, group := range g.handles {
		stats.Handles++
		if group.active {
			stats.ActiveHandles++
		}
	}
	return stats
}

// Snapshot exports process records, handles and wait receipts.
func (g *PidfdGenerationGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	state := snapshotState{
		Magic:               snapshotMagic,
		LastStartGeneration: g.lastStartGeneration,
		LastOpenGeneration:  g.lastOpenGeneration,
		NextHandleID:        g.nextHandleID,
		NextReceiptID:       g.nextReceiptID,
		Signals:             g.signals,
		DeniedOps:           g.deniedOps,
	}
	for _, record := range g.processes {
		state.Processes = append(state.Processes, snapshotProcess{
			PID:             record.pid,
			StartGeneration: record.startGeneration,
			Exited:          record.exited,
			ExitCode:        record.exitCode,
		})
	}
	seen := make(map[*handleGroup]struct{})
	for _, group := range g.handles {
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		ids := make([]uint64, 0, len(group.copies))
		for id := range group.copies {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		state.Handles = append(state.Handles, snapshotHandleGroup{
			PID:             group.pid,
			StartGeneration: group.startGeneration,
			OpenGeneration:  group.openGeneration,
			Active:          group.active,
			Exited:          group.exited,
			ExitCode:        group.exitCode,
			CopyIDs:         ids,
		})
	}
	for _, receipt := range g.receipts {
		state.Receipts = append(state.Receipts, snapshotReceipt{
			ReceiptID:       receipt.id,
			HandleID:        receipt.handleID,
			PID:             receipt.pid,
			StartGeneration: receipt.startGeneration,
			Resolved:        receipt.resolved,
			Exited:          receipt.exited,
			ExitCode:        receipt.exitCode,
		})
	}
	sort.Slice(state.Processes, func(i, j int) bool { return state.Processes[i].PID < state.Processes[j].PID })
	sort.Slice(state.Handles, func(i, j int) bool { return state.Handles[i].OpenGeneration < state.Handles[j].OpenGeneration })
	sort.Slice(state.Receipts, func(i, j int) bool { return state.Receipts[i].ReceiptID < state.Receipts[j].ReceiptID })
	return json.Marshal(state)
}

// Restore replaces the whole guard state from a snapshot.
func (g *PidfdGenerationGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var state snapshotState
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&state); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if state.Magic != snapshotMagic {
		return ErrBadSnapshot
	}

	processes := make(map[int]*processRecord, len(state.Processes))
	startGenerations := make(map[uint64]struct{}, len(state.Processes))
	var processGenerationSeen uint64
	for _, saved := range state.Processes {
		if saved.PID <= 0 || saved.StartGeneration == 0 || saved.StartGeneration > state.LastStartGeneration {
			return ErrBadSnapshot
		}
		if _, ok := processes[saved.PID]; ok {
			return ErrBadSnapshot
		}
		if _, ok := startGenerations[saved.StartGeneration]; ok {
			return ErrBadSnapshot
		}
		startGenerations[saved.StartGeneration] = struct{}{}
		if saved.StartGeneration > processGenerationSeen {
			processGenerationSeen = saved.StartGeneration
		}
		processes[saved.PID] = &processRecord{
			pid:             saved.PID,
			startGeneration: saved.StartGeneration,
			exited:          saved.Exited,
			exitCode:        saved.ExitCode,
		}
	}
	if state.LastStartGeneration != processGenerationSeen && processGenerationSeen != 0 {
		return ErrBadSnapshot
	}

	if state.NextHandleID == 0 || state.NextReceiptID == 0 {
		return ErrBadSnapshot
	}
	handles := make(map[uint64]*handleGroup)
	openGenerations := make(map[uint64]struct{}, len(state.Handles))
	var openGenerationSeen uint64
	for _, saved := range state.Handles {
		if saved.PID <= 0 || saved.StartGeneration == 0 || saved.OpenGeneration == 0 ||
			saved.OpenGeneration > state.LastOpenGeneration || len(saved.CopyIDs) == 0 {
			return ErrBadSnapshot
		}
		if saved.Active && saved.Exited {
			return ErrBadSnapshot
		}
		if !saved.Exited && !saved.Active {
			return ErrBadSnapshot
		}
		if _, ok := openGenerations[saved.OpenGeneration]; ok {
			return ErrBadSnapshot
		}
		openGenerations[saved.OpenGeneration] = struct{}{}
		if saved.OpenGeneration > openGenerationSeen {
			openGenerationSeen = saved.OpenGeneration
		}
		group := &handleGroup{
			pid:             saved.PID,
			startGeneration: saved.StartGeneration,
			openGeneration:  saved.OpenGeneration,
			active:          saved.Active,
			exited:          saved.Exited,
			exitCode:        saved.ExitCode,
			copies:          make(map[uint64]struct{}, len(saved.CopyIDs)),
		}
		for _, id := range saved.CopyIDs {
			if id == 0 || id >= state.NextHandleID {
				return ErrBadSnapshot
			}
			if _, ok := handles[id]; ok {
				return ErrBadSnapshot
			}
			group.copies[id] = struct{}{}
			handles[id] = group
		}
	}
	if openGenerationSeen > state.LastOpenGeneration {
		return ErrBadSnapshot
	}
	if max := maxHandleID(handles); max != 0 && state.NextHandleID <= max {
		return ErrBadSnapshot
	}

	receipts := make(map[uint64]*receiptRecord, len(state.Receipts))
	activeWaiters := 0
	var maxReceiptID uint64
	for _, saved := range state.Receipts {
		if saved.ReceiptID == 0 || saved.ReceiptID >= state.NextReceiptID ||
			saved.HandleID == 0 || saved.PID <= 0 || saved.StartGeneration == 0 {
			return ErrBadSnapshot
		}
		if _, ok := receipts[saved.ReceiptID]; ok {
			return ErrBadSnapshot
		}
		if saved.Resolved && !saved.Exited {
			return ErrBadSnapshot
		}
		if !saved.Resolved && saved.Exited {
			return ErrBadSnapshot
		}
		receipts[saved.ReceiptID] = &receiptRecord{
			id:              saved.ReceiptID,
			handleID:        saved.HandleID,
			pid:             saved.PID,
			startGeneration: saved.StartGeneration,
			resolved:        saved.Resolved,
			exited:          saved.Exited,
			exitCode:        saved.ExitCode,
		}
		if !saved.Resolved {
			activeWaiters++
		}
		if saved.ReceiptID > maxReceiptID {
			maxReceiptID = saved.ReceiptID
		}
	}
	if maxReceiptID != 0 && state.NextReceiptID <= maxReceiptID {
		return ErrBadSnapshot
	}
	if state.Signals < 0 || state.DeniedOps < 0 {
		return ErrBadSnapshot
	}

	for _, group := range uniqueGroups(handles) {
		record, ok := processes[group.pid]
		runningMatch := ok && record.startGeneration == group.startGeneration && !record.exited
		if runningMatch {
			if !group.active || group.exited {
				return ErrBadSnapshot
			}
			record.handleCount += len(group.copies)
			record.activeHandles += len(group.copies)
			continue
		}
		if group.active || !group.exited {
			return ErrBadSnapshot
		}
		if ok && record.startGeneration == group.startGeneration {
			record.handleCount += len(group.copies)
		}
	}
	for _, receipt := range receipts {
		record, ok := processes[receipt.pid]
		matching := ok && record.startGeneration == receipt.startGeneration
		if !receipt.resolved {
			if matching && record.exited {
				return ErrBadSnapshot
			}
		} else if matching && !record.exited {
			return ErrBadSnapshot
		}
	}

	g.processes = processes
	g.handles = handles
	g.receipts = receipts
	g.lastStartGeneration = state.LastStartGeneration
	g.lastOpenGeneration = state.LastOpenGeneration
	g.nextHandleID = state.NextHandleID
	g.nextReceiptID = state.NextReceiptID
	g.signals = state.Signals
	g.deniedOps = state.DeniedOps
	g.activeWaiters = activeWaiters
	return nil
}

func processInfo(record *processRecord) ProcessInfo {
	return ProcessInfo{
		PID:             record.pid,
		StartGeneration: record.startGeneration,
		Exited:          record.exited,
		ExitCode:        record.exitCode,
		Handles:         record.handleCount,
	}
}

func groupInfo(handleID uint64, group *handleGroup) HandleInfo {
	return HandleInfo{
		HandleID:        handleID,
		PID:             group.pid,
		StartGeneration: group.startGeneration,
		OpenGeneration:  group.openGeneration,
		Active:          group.active,
		Exited:          group.exited,
		Copies:          len(group.copies),
	}
}

func receiptInfo(receipt *receiptRecord) WaitReceipt {
	return WaitReceipt{
		ReceiptID:       receipt.id,
		HandleID:        receipt.handleID,
		PID:             receipt.pid,
		StartGeneration: receipt.startGeneration,
		Exited:          receipt.exited,
		ExitCode:        receipt.exitCode,
	}
}

func (g *PidfdGenerationGuard) currentRecord(pid int, generation uint64) (*processRecord, bool) {
	record, ok := g.processes[pid]
	if !ok || record.startGeneration != generation {
		return nil, false
	}
	return record, true
}

func (g *PidfdGenerationGuard) runningRecord(pid int, generation uint64) (*processRecord, bool) {
	record, ok := g.currentRecord(pid, generation)
	if !ok || record.exited {
		return nil, false
	}
	return record, true
}

func maxHandleID(handles map[uint64]*handleGroup) uint64 {
	var max uint64
	for id := range handles {
		if id > max {
			max = id
		}
	}
	return max
}

func uniqueGroups(handles map[uint64]*handleGroup) []*handleGroup {
	seen := make(map[*handleGroup]struct{})
	groups := make([]*handleGroup, 0, len(handles))
	for _, group := range handles {
		if _, ok := seen[group]; ok {
			continue
		}
		seen[group] = struct{}{}
		groups = append(groups, group)
	}
	return groups
}
