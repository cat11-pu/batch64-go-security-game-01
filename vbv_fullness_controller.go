package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while beginning and committing frames and while resizing
// the credit buffer.
var (
	ErrInvalidConfig = errors.New("invalid vbv config")
	ErrFrameOrder    = errors.New("frame order violated")
	ErrFrameBudget   = errors.New("frame budget exhausted")
	ErrFrameOverflow = errors.New("frame bits above target")
)

// VbvConfig carries the rate, buffer and adjustment limits of the credit
// buffer.
type VbvConfig struct {
	BitRatePerSecond       int
	FramesPerSecond        int
	BufferMillis           int
	TotalFrames            int
	InitialCredit          int
	LowWatermark           int
	HighWatermark          int
	DownPermille           int
	UpPermille             int
	MaxAdjustmentBits      int
	MaxConsecutiveStuffing int
}

// FramePlan is the target and buffer state committed at the start of one
// frame.
type FramePlan struct {
	FrameID        int
	Refill         int
	CreditBefore   int
	Provisional    int
	TargetBits     int
	PreviousTarget int
}

// FrameRecord is the closed record of one encoded frame.
type FrameRecord struct {
	FrameID      int
	Refill       int
	TargetBits   int
	ActualBits   int
	StuffingBits int
	CreditAfter  int
	Stuffed      bool
	Truncated    bool
}

// VbvStats reports the frame and stuffing counters plus the current credit.
type VbvStats struct {
	FramesBegun       int
	FramesCommitted   int
	StuffingFrames    int
	TruncatedFrames   int
	TotalStuffingBits int
	Credit            int
}

// VbvFullnessController owns the credit buffer, the per-frame target bits and
// the frame records.
type VbvFullnessController struct {
	cfg VbvConfig
	mu  sync.Mutex
}

// NewVbvFullnessController builds a controller with the given limits.
func NewVbvFullnessController(cfg VbvConfig) (*VbvFullnessController, error) {
	return nil, errNotImplemented
}

// Config returns the limits the controller was built with.
func (c *VbvFullnessController) Config() VbvConfig {
	return VbvConfig{}
}

// BufferMax returns the credit buffer bound derived from the config.
func (c *VbvFullnessController) BufferMax() int {
	return 0
}

// Credit returns the current credit remaining in the buffer.
func (c *VbvFullnessController) Credit() int {
	return 0
}

// BeginFrame refills the buffer and commits the target bits of one frame.
func (c *VbvFullnessController) BeginFrame(frameID int) (FramePlan, error) {
	return FramePlan{}, errNotImplemented
}

// CommitFrame deducts the actual bits, records overflow stuffing and closes
// the frame.
func (c *VbvFullnessController) CommitFrame(frameID, actualBits int) (FrameRecord, error) {
	return FrameRecord{}, errNotImplemented
}

// ResizeBuffer recomputes the buffer bound from a new duration.
func (c *VbvFullnessController) ResizeBuffer(durationMillis int) error {
	return errNotImplemented
}

// Records returns the closed frame records in commit order.
func (c *VbvFullnessController) Records() []FrameRecord {
	return nil
}

// PendingFrame reports the frame plan waiting for commit.
func (c *VbvFullnessController) PendingFrame() (FramePlan, bool) {
	return FramePlan{}, false
}

// Stats reports frame counts, stuffing totals and the current credit.
func (c *VbvFullnessController) Stats() VbvStats {
	return VbvStats{}
}
