package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while stamping inode times, adjusting the module clock and
// moving state through snapshots.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInodeNotFound    = errors.New("inode not found")
	ErrInodeExists      = errors.New("inode already exists")
	ErrInodeBudget      = errors.New("inode budget exhausted")
	ErrTimeRollback     = errors.New("timestamp rollback rejected")
	ErrAuditBudget      = errors.New("audit entry budget exhausted")
	ErrGenerationBudget = errors.New("clock generation budget exhausted")
	ErrBadSnapshot      = errors.New("malformed inode time snapshot")
)

// InodeTimeConfig carries the bounds used by the guard. A non-positive bound
// means no bound.
type InodeTimeConfig struct {
	MaxInodes           int
	MaxAuditEntries     int
	MaxClockGenerations int
}

// InodeTimes is the observable timestamp set of one inode.
type InodeTimes struct {
	Path          string
	Atime         int64
	Mtime         int64
	Ctime         int64
	Generation    int
	PreAdjustment bool
}

// TimePoint pairs a clock generation with a logical tick. Ordering compares the
// generation before the tick.
type TimePoint struct {
	Generation int
	Tick       int64
}

// AuditEntry is one timestamp update tagged with the generation it happened in.
type AuditEntry struct {
	Kind       string
	Tick       int64
	Generation int
}

// InodeTimeStats reports inode count, clock generation and audit occupancy.
type InodeTimeStats struct {
	Inodes          int
	ClockGeneration int
	Adjustments     int
	AuditEntries    int
}

// InodeTimeMonotonicGuard owns inode timestamps and the module clock they are
// compared against.
type InodeTimeMonotonicGuard struct {
	cfg InodeTimeConfig
	mu  sync.Mutex
}

// NewInodeTimeMonotonicGuard builds an empty guard whose clock generation is 1.
func NewInodeTimeMonotonicGuard(cfg InodeTimeConfig) *InodeTimeMonotonicGuard {
	return &InodeTimeMonotonicGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *InodeTimeMonotonicGuard) Config() InodeTimeConfig {
	return g.cfg
}

// SetClock moves the module clock forward or backward without starting a new
// generation.
func (g *InodeTimeMonotonicGuard) SetClock(tick int64) error {
	return errNotImplemented
}

// AdjustClock applies a system clock adjustment, advances the clock generation
// and returns the new generation.
func (g *InodeTimeMonotonicGuard) AdjustClock(delta int64) (int, error) {
	return 0, errNotImplemented
}

// Create registers one inode and stamps all three times with tick.
func (g *InodeTimeMonotonicGuard) Create(path string, tick int64) error {
	return errNotImplemented
}

// Read returns the inode times and advances the access time when tick is later.
func (g *InodeTimeMonotonicGuard) Read(path string, tick int64) (InodeTimes, error) {
	return InodeTimes{}, errNotImplemented
}

// SetMtime advances the modification time of one inode.
func (g *InodeTimeMonotonicGuard) SetMtime(path string, tick int64) (InodeTimes, error) {
	return InodeTimes{}, errNotImplemented
}

// Chmod performs a metadata operation that advances the change time.
func (g *InodeTimeMonotonicGuard) Chmod(path string) (InodeTimes, error) {
	return InodeTimes{}, errNotImplemented
}

// Times returns the current timestamps of one inode.
func (g *InodeTimeMonotonicGuard) Times(path string) (InodeTimes, bool) {
	return InodeTimes{}, false
}

// Order compares two time points, generation first and tick second.
func (g *InodeTimeMonotonicGuard) Order(a, b TimePoint) int {
	return 0
}

// Timeline returns the audit entries of one inode in update order.
func (g *InodeTimeMonotonicGuard) Timeline(path string) []AuditEntry {
	return nil
}

// Stats reports inode count, clock generation, adjustments and audit entries.
func (g *InodeTimeMonotonicGuard) Stats() InodeTimeStats {
	return InodeTimeStats{}
}

// Snapshot exports inode times, inode generations, clock value and clock
// generation.
func (g *InodeTimeMonotonicGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces guard state from a snapshot without moving the clock
// generation backwards.
func (g *InodeTimeMonotonicGuard) Restore(data []byte) error {
	return errNotImplemented
}
