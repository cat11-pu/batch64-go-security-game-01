package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// PidfdGenerationGuard owns process records, start generations, process
// handles and wait receipts.
type PidfdGenerationGuard struct {
	cfg PidfdConfig
	mu  sync.Mutex
}

// NewPidfdGenerationGuard builds an empty guard with the given limits.
func NewPidfdGenerationGuard(cfg PidfdConfig) *PidfdGenerationGuard {
	return &PidfdGenerationGuard{cfg: cfg}
}

// Config returns the limits the guard was built with.
func (g *PidfdGenerationGuard) Config() PidfdConfig {
	return g.cfg
}

// Spawn registers one running process with a fresh start generation.
func (g *PidfdGenerationGuard) Spawn(pid int) (ProcessInfo, error) {
	return ProcessInfo{}, errNotImplemented
}

// Exit marks one process exited and invalidates its generation handles.
func (g *PidfdGenerationGuard) Exit(pid int, exitCode int) error {
	return errNotImplemented
}

// OpenHandle opens one guard handle for a running process.
func (g *PidfdGenerationGuard) OpenHandle(pid int) (HandleInfo, error) {
	return HandleInfo{}, errNotImplemented
}

// DupHandle duplicates one handle copy sharing the same invalidation state.
func (g *PidfdGenerationGuard) DupHandle(handleID uint64) (HandleInfo, error) {
	return HandleInfo{}, errNotImplemented
}

// CloseHandle releases one handle copy.
func (g *PidfdGenerationGuard) CloseHandle(handleID uint64) error {
	return errNotImplemented
}

// Signal sends one signal through an active handle.
func (g *PidfdGenerationGuard) Signal(handleID uint64, signal int) (SignalResult, error) {
	return SignalResult{}, errNotImplemented
}

// SignalProcess sends one signal after matching pid and start generation.
func (g *PidfdGenerationGuard) SignalProcess(pid int, startGeneration uint64, signal int) (SignalResult, error) {
	return SignalResult{}, errNotImplemented
}

// Wait registers a bounded wait receipt for one handle.
func (g *PidfdGenerationGuard) Wait(handleID uint64) (WaitReceipt, error) {
	return WaitReceipt{}, errNotImplemented
}

// PollWait reports one receipt and removes it once it is resolved.
func (g *PidfdGenerationGuard) PollWait(receiptID uint64) (WaitReceipt, bool) {
	return WaitReceipt{}, false
}

// CancelWait removes one unresolved wait receipt.
func (g *PidfdGenerationGuard) CancelWait(receiptID uint64) error {
	return errNotImplemented
}

// HandleStatus returns a copy of one handle state.
func (g *PidfdGenerationGuard) HandleStatus(handleID uint64) (HandleInfo, bool) {
	return HandleInfo{}, false
}

// ProcessStatus returns a copy of one process record.
func (g *PidfdGenerationGuard) ProcessStatus(pid int) (ProcessInfo, bool) {
	return ProcessInfo{}, false
}

// Stats reports process, handle and wait occupancy.
func (g *PidfdGenerationGuard) Stats() PidfdStats {
	return PidfdStats{}
}

// Snapshot exports process records, handles and wait receipts.
func (g *PidfdGenerationGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *PidfdGenerationGuard) Restore(data []byte) error {
	return errNotImplemented
}
