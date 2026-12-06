package task

import (
	"errors"
	"sync"
)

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

	bufferMax           int
	credit              int
	lastFrameID         int
	lastTarget          int
	hasPreviousTarget   bool
	consecutiveStuffing int
	pending             *FramePlan
	records             []FrameRecord
	framesBegun         int
	framesCommitted     int
	stuffingFrames      int
	truncatedFrames     int
	totalStuffingBits   int
}

// NewVbvFullnessController builds a controller with the given limits.
func NewVbvFullnessController(cfg VbvConfig) (*VbvFullnessController, error) {
	bufferMax := cfg.BitRatePerSecond * cfg.BufferMillis / 1000
	if cfg.BitRatePerSecond <= 0 ||
		cfg.FramesPerSecond <= 0 ||
		cfg.BufferMillis <= 0 ||
		cfg.TotalFrames <= 0 ||
		cfg.BitRatePerSecond < cfg.FramesPerSecond ||
		cfg.InitialCredit < 0 ||
		cfg.InitialCredit > bufferMax ||
		cfg.LowWatermark < 0 ||
		cfg.LowWatermark >= cfg.HighWatermark ||
		cfg.HighWatermark > bufferMax ||
		cfg.DownPermille <= 0 ||
		cfg.UpPermille <= 0 ||
		cfg.MaxAdjustmentBits < 0 ||
		cfg.MaxConsecutiveStuffing < 0 {
		return nil, ErrInvalidConfig
	}

	return &VbvFullnessController{
		cfg:       cfg,
		bufferMax: bufferMax,
		credit:    cfg.InitialCredit,
	}, nil
}

// Config returns the limits the controller was built with.
func (c *VbvFullnessController) Config() VbvConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// BufferMax returns the credit buffer bound derived from the config.
func (c *VbvFullnessController) BufferMax() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bufferMax
}

// Credit returns the current credit remaining in the buffer.
func (c *VbvFullnessController) Credit() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.credit
}

// BeginFrame refills the buffer and derives the target bits of one frame.
func (c *VbvFullnessController) BeginFrame(frameID int) (FramePlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.pending != nil || frameID <= c.lastFrameID {
		return FramePlan{}, ErrFrameOrder
	}
	if frameID > c.cfg.TotalFrames {
		return FramePlan{}, ErrFrameBudget
	}

	refill := c.cfg.BitRatePerSecond / c.cfg.FramesPerSecond
	creditBefore := c.credit
	provisional := creditBefore + refill
	remainingFrames := c.cfg.TotalFrames - frameID + 1
	baseTarget := provisional / remainingFrames

	desired := baseTarget
	switch {
	case provisional < c.cfg.LowWatermark:
		desired = baseTarget * c.cfg.DownPermille / 1000
	case provisional > c.cfg.HighWatermark:
		desired = baseTarget * c.cfg.UpPermille / 1000
	}

	reference := baseTarget
	previousTarget := baseTarget
	if c.hasPreviousTarget {
		reference = c.lastTarget
		previousTarget = c.lastTarget
	}

	target := desired
	if lowerBound := reference - c.cfg.MaxAdjustmentBits; target < lowerBound {
		target = lowerBound
	}
	if upperBound := reference + c.cfg.MaxAdjustmentBits; target > upperBound {
		target = upperBound
	}

	ceiling := provisional
	if c.bufferMax < ceiling {
		ceiling = c.bufferMax
	}
	if target > ceiling {
		target = ceiling
	}
	if target < 0 {
		target = 0
	}

	plan := FramePlan{
		FrameID:        frameID,
		Refill:         refill,
		CreditBefore:   creditBefore,
		Provisional:    provisional,
		TargetBits:     target,
		PreviousTarget: previousTarget,
	}
	c.pending = &plan
	c.lastFrameID = frameID
	c.framesBegun++

	return plan, nil
}

// CommitFrame deducts the actual bits, records overflow stuffing and closes
// the frame in a single atomic boundary.
func (c *VbvFullnessController) CommitFrame(frameID, actualBits int) (FrameRecord, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.pending == nil || c.pending.FrameID != frameID {
		return FrameRecord{}, ErrFrameOrder
	}
	plan := *c.pending
	if actualBits < 0 || actualBits > plan.TargetBits {
		return FrameRecord{}, ErrFrameOverflow
	}

	overflow := plan.Provisional - c.bufferMax
	stuffingBits := 0
	stuffed := false
	truncated := false
	nextConsecutiveStuffing := c.consecutiveStuffing

	if overflow > 0 {
		if c.consecutiveStuffing < c.cfg.MaxConsecutiveStuffing {
			stuffingBits = overflow
			stuffed = true
			nextConsecutiveStuffing = c.consecutiveStuffing + 1
		} else {
			truncated = true
		}
	} else {
		nextConsecutiveStuffing = 0
	}

	clampedFullness := plan.Provisional
	if c.bufferMax < clampedFullness {
		clampedFullness = c.bufferMax
	}
	creditAfter := clampedFullness - actualBits

	record := FrameRecord{
		FrameID:      frameID,
		Refill:       plan.Refill,
		TargetBits:   plan.TargetBits,
		ActualBits:   actualBits,
		StuffingBits: stuffingBits,
		CreditAfter:  creditAfter,
		Stuffed:      stuffed,
		Truncated:    truncated,
	}

	c.credit = creditAfter
	c.consecutiveStuffing = nextConsecutiveStuffing
	c.records = append(c.records, record)
	c.framesCommitted++
	if stuffed {
		c.stuffingFrames++
		c.totalStuffingBits += stuffingBits
	}
	if truncated {
		c.truncatedFrames++
	}
	c.lastTarget = plan.TargetBits
	c.hasPreviousTarget = true
	c.pending = nil

	return record, nil
}

// ResizeBuffer recomputes the buffer bound from a new duration and only
// affects frames begun afterwards.
func (c *VbvFullnessController) ResizeBuffer(durationMillis int) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if durationMillis <= 0 {
		return ErrInvalidConfig
	}

	c.cfg.BufferMillis = durationMillis
	c.bufferMax = c.cfg.BitRatePerSecond * durationMillis / 1000
	return nil
}

// Records returns the closed frame records in commit order.
func (c *VbvFullnessController) Records() []FrameRecord {
	c.mu.Lock()
	defer c.mu.Unlock()

	records := make([]FrameRecord, len(c.records))
	copy(records, c.records)
	return records
}

// PendingFrame reports the frame plan waiting for commit.
func (c *VbvFullnessController) PendingFrame() (FramePlan, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.pending == nil {
		return FramePlan{}, false
	}
	return *c.pending, true
}

// Stats reports frame counts, stuffing totals and the current credit.
func (c *VbvFullnessController) Stats() VbvStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	return VbvStats{
		FramesBegun:       c.framesBegun,
		FramesCommitted:   c.framesCommitted,
		StuffingFrames:    c.stuffingFrames,
		TruncatedFrames:   c.truncatedFrames,
		TotalStuffingBits: c.totalStuffingBits,
		Credit:            c.credit,
	}
}
