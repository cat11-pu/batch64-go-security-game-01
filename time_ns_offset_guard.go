package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
}

// NewTimeNsOffsetGuard builds a guard with a root process and no namespaces.
func NewTimeNsOffsetGuard(cfg TimeNsConfig) *TimeNsOffsetGuard {
	return &TimeNsOffsetGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *TimeNsOffsetGuard) Config() TimeNsConfig {
	return g.cfg
}

// CreateNamespace registers one time namespace below parentID. An empty parent
// creates a top-level namespace.
func (g *TimeNsOffsetGuard) CreateNamespace(parentID, namespaceID string) error {
	return errNotImplemented
}

// SetOffset sets the boot clock offset of an unfrozen, memberless namespace.
func (g *TimeNsOffsetGuard) SetOffset(namespaceID string, offset int64) error {
	return errNotImplemented
}

// Join moves a process into a namespace after checking its monotonic reading.
func (g *TimeNsOffsetGuard) Join(namespaceID, processID string, monotonic int64) (ClockReading, error) {
	return ClockReading{}, errNotImplemented
}

// Leave removes a process from its namespace.
func (g *TimeNsOffsetGuard) Leave(processID string) error {
	return errNotImplemented
}

// Spawn derives a process that inherits the namespace and reading of its
// parent.
func (g *TimeNsOffsetGuard) Spawn(parentProcessID, childProcessID string) error {
	return errNotImplemented
}

// Tick advances the namespace monotonic clock and returns the converted
// reading.
func (g *TimeNsOffsetGuard) Tick(namespaceID string, delta int64) (ClockReading, error) {
	return ClockReading{}, errNotImplemented
}

// Read returns the current converted reading of one namespace.
func (g *TimeNsOffsetGuard) Read(namespaceID string) (ClockReading, error) {
	return ClockReading{}, errNotImplemented
}

// Namespace returns one time namespace.
func (g *TimeNsOffsetGuard) Namespace(namespaceID string) (NamespaceStatus, bool) {
	return NamespaceStatus{}, false
}

// Process returns one process.
func (g *TimeNsOffsetGuard) Process(processID string) (ProcessStatus, bool) {
	return ProcessStatus{}, false
}

// Stats reports namespace, freeze and member counters.
func (g *TimeNsOffsetGuard) Stats() TimeNsStats {
	return TimeNsStats{}
}

// Snapshot exports namespaces, offsets, freeze state, members and process
// readings.
func (g *TimeNsOffsetGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces guard state from a snapshot without unfreezing a namespace
// that is currently frozen.
func (g *TimeNsOffsetGuard) Restore(data []byte) error {
	return errNotImplemented
}
