package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while filling and retiring reassembly slots.
var (
	ErrInvalidFragment      = errors.New("invalid fragment")
	ErrFirstFragmentMissing = errors.New("first fragment is missing")
	ErrSlotExists           = errors.New("reassembly slot already exists")
	ErrOverlap              = errors.New("fragment overlaps a received range")
	ErrFragmentTooLarge     = errors.New("fragment exceeds the slot limit")
	ErrByteBudget           = errors.New("reassembly byte budget exhausted")
	ErrSlotNotFound         = errors.New("reassembly slot not found")
	ErrBadSnapshot          = errors.New("malformed fragment snapshot")
)

// FragmentConfig holds the slot count bounds, the byte budgets and the slot
// idle deadline.
type FragmentConfig struct {
	MaxSlotsPerSource int
	MaxTotalBytes     int
	MaxSlotBytes      int
	SlotTTL           time.Duration
}

// FragmentRange is one contiguous received byte range inside a slot.
type FragmentRange struct {
	Start int
	End   int
}

// SlotInfo describes one reassembly slot.
type SlotInfo struct {
	Source        string
	FlowID        uint32
	TotalLength   int
	ReceivedBytes int
	Ranges        []FragmentRange
	CreatedAt     time.Time
	LastProgress  time.Time
	Complete      bool
}

// Delivery is the outcome of accepting one fragment.
type Delivery struct {
	Source   string
	FlowID   uint32
	Complete bool
	Data     []byte
	Bytes    int
	Evicted  int
}

// FragmentStats reports the current slot occupancy and the counters.
type FragmentStats struct {
	Slots     int
	Bytes     int
	Completed int
	Evicted   int
	Rejected  int
	Expired   int
}

// FragmentSlotBudget owns the reassembly slots together with the per-source
// and global byte budgets.
type FragmentSlotBudget struct {
	cfg FragmentConfig
	now time.Time
	mu  sync.Mutex
}

// NewFragmentSlotBudget builds an empty reassembly table.
func NewFragmentSlotBudget(cfg FragmentConfig) *FragmentSlotBudget {
	return &FragmentSlotBudget{cfg: cfg}
}

// Config returns the bounds the table was built with.
func (f *FragmentSlotBudget) Config() FragmentConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return FragmentConfig{}
}

// SetNow moves the module clock used for idle deadlines.
func (f *FragmentSlotBudget) SetNow(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = now
}

// Accept offers one fragment of a flow. Only an offset of zero may create a
// slot; overlapping fragments are rejected; the completed payload is
// delivered exactly once.
func (f *FragmentSlotBudget) Accept(source string, flowID uint32, offset int, more bool, payload []byte) (Delivery, error) {
	return Delivery{}, errNotImplemented
}

// Slot reports one reassembly slot.
func (f *FragmentSlotBudget) Slot(source string, flowID uint32) (SlotInfo, bool) {
	return SlotInfo{}, false
}

// Drop removes one unfinished slot and frees its bytes.
func (f *FragmentSlotBudget) Drop(source string, flowID uint32) error {
	return errNotImplemented
}

// ReapExpired removes slots that made no progress within SlotTTL and reports
// how many were removed.
func (f *FragmentSlotBudget) ReapExpired() int {
	return 0
}

// Stats reports slots, bytes, completed, evicted, rejected and expired
// counters.
func (f *FragmentSlotBudget) Stats() FragmentStats {
	return FragmentStats{}
}

// Snapshot exports the ranges, payloads, completed markers and counters.
func (f *FragmentSlotBudget) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole reassembly state from a snapshot.
func (f *FragmentSlotBudget) Restore(data []byte) error {
	return errNotImplemented
}
