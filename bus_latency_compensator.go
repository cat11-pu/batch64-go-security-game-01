package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering buses, changing latency and committing
// blocks of compensated mix output.
var (
	ErrInvalidConfig  = errors.New("invalid compensator config")
	ErrInvalidBus     = errors.New("invalid bus id")
	ErrBusExists      = errors.New("bus already registered")
	ErrBusNotFound    = errors.New("bus not found")
	ErrInvalidLatency = errors.New("invalid bus latency")
	ErrBlockOrder     = errors.New("block order violated")
)

// CompensatorConfig carries the block size, the per-bus history bound and the
// cap on compensation samples allowed in one block.
type CompensatorConfig struct {
	FramesPerBlock         int
	MaxHistorySamples      int
	MaxCompensationSamples int
}

// BlockPlan is the alignment target and the per-bus compensation committed at
// one block boundary.
type BlockPlan struct {
	BlockID   int
	Target    int
	Frames    int
	Offsets   map[string]int
	Unaligned []string
}

// CompensatorStats reports the current bus and block counters.
type CompensatorStats struct {
	Buses          int
	ActiveBuses    int
	BlocksBegun    int
	BlocksMixed    int
	FramesEmitted  int
	UnalignedBuses int
}

// BusLatencyCompensator owns the bus latency table, the alignment target and
// the per-bus compensation read offsets.
type BusLatencyCompensator struct {
	cfg CompensatorConfig
	mu  sync.Mutex
}

// NewBusLatencyCompensator builds a compensator with the given limits.
func NewBusLatencyCompensator(cfg CompensatorConfig) (*BusLatencyCompensator, error) {
	return nil, errNotImplemented
}

// Config returns the limits the compensator was built with.
func (c *BusLatencyCompensator) Config() CompensatorConfig {
	return CompensatorConfig{}
}

// RegisterBus adds one mix bus with its current processing latency in samples.
func (c *BusLatencyCompensator) RegisterBus(busID string, latency int) error {
	return errNotImplemented
}

// SetLatency records a new latency for one bus. The change becomes visible at
// the next block boundary.
func (c *BusLatencyCompensator) SetLatency(busID string, latency int) error {
	return errNotImplemented
}

// SetActive enables or disables one bus. The change becomes visible at the
// next block boundary.
func (c *BusLatencyCompensator) SetActive(busID string, active bool) error {
	return errNotImplemented
}

// Push appends input samples to the history of one bus.
func (c *BusLatencyCompensator) Push(busID string, samples []int) error {
	return errNotImplemented
}

// BeginBlock commits the alignment target and every bus offset for one block.
func (c *BusLatencyCompensator) BeginBlock(blockID int) (BlockPlan, error) {
	return BlockPlan{}, errNotImplemented
}

// MixBlock emits the compensated mix of the begun block.
func (c *BusLatencyCompensator) MixBlock(blockID int) ([]int, error) {
	return nil, errNotImplemented
}

// CurrentPlan returns the plan committed at the most recent block boundary.
func (c *BusLatencyCompensator) CurrentPlan() (BlockPlan, bool) {
	return BlockPlan{}, false
}

// Target returns the alignment target of the committed plan.
func (c *BusLatencyCompensator) Target() int {
	return 0
}

// Stats reports buses, active buses, blocks and unaligned bus blocks.
func (c *BusLatencyCompensator) Stats() CompensatorStats {
	return CompensatorStats{}
}
