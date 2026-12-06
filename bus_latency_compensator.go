package task

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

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

// sampleHistory is a bounded chronological ring of the newest samples.
type sampleHistory struct {
	data []int
	head int
}

func (h *sampleHistory) push(samples []int, limit int) {
	for _, sample := range samples {
		if len(h.data) < limit {
			h.data = append(h.data, sample)
			continue
		}
		h.data[h.head] = sample
		h.head = (h.head + 1) % len(h.data)
	}
}

func (h *sampleHistory) length() int {
	return len(h.data)
}

func (h *sampleHistory) at(index int) int {
	return h.data[(h.head+index)%len(h.data)]
}

type busState struct {
	id             string
	latency        int
	pendingLatency int
	active         bool
	history        sampleHistory
}

type committedBlock struct {
	id    int
	plan  BlockPlan
	mixed bool
}

// BusLatencyCompensator owns the bus latency table, the alignment target and
// the per-bus compensation read offsets.
type BusLatencyCompensator struct {
	cfg CompensatorConfig

	mu sync.Mutex

	buses map[string]*busState

	current          *committedBlock
	lastBlockID      int
	hasPreviousBlock bool

	blocksBegun        int
	blocksMixed        int
	framesEmitted      int
	unalignedBusBlocks int
}

// NewBusLatencyCompensator builds a compensator with the given limits.
func NewBusLatencyCompensator(cfg CompensatorConfig) (*BusLatencyCompensator, error) {
	if cfg.FramesPerBlock <= 0 || cfg.MaxHistorySamples <= 0 || cfg.MaxCompensationSamples < 0 {
		return nil, fmt.Errorf("%w: frames per block and history must be positive and budget must be non-negative", ErrInvalidConfig)
	}

	return &BusLatencyCompensator{
		cfg:   cfg,
		buses: make(map[string]*busState),
	}, nil
}

// Config returns the limits the compensator was built with.
func (c *BusLatencyCompensator) Config() CompensatorConfig {
	return c.cfg
}

// RegisterBus adds one mix bus with its current processing latency in samples.
func (c *BusLatencyCompensator) RegisterBus(busID string, latency int) error {
	if !validBusID(busID) {
		return fmt.Errorf("%w: bus id must not be blank", ErrInvalidBus)
	}
	id := busID
	if !validLatency(latency, c.cfg.MaxHistorySamples) {
		return fmt.Errorf("%w: latency %d is outside [0, %d]", ErrInvalidLatency, latency, c.cfg.MaxHistorySamples)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	if _, exists := c.buses[id]; exists {
		return fmt.Errorf("%w: %q", ErrBusExists, id)
	}

	c.buses[id] = &busState{
		id:             id,
		latency:        latency,
		pendingLatency: latency,
		active:         true,
	}
	return nil
}

// SetLatency records a new latency for one bus. The change becomes visible at
// the next block boundary.
func (c *BusLatencyCompensator) SetLatency(busID string, latency int) error {
	if !validBusID(busID) {
		return fmt.Errorf("%w: bus id must not be blank", ErrInvalidBus)
	}
	id := busID
	if !validLatency(latency, c.cfg.MaxHistorySamples) {
		return fmt.Errorf("%w: latency %d is outside [0, %d]", ErrInvalidLatency, latency, c.cfg.MaxHistorySamples)
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	bus, exists := c.buses[id]
	if !exists {
		return fmt.Errorf("%w: %q", ErrBusNotFound, id)
	}

	bus.pendingLatency = latency
	return nil
}

// SetActive enables or disables one bus. The committed block plan is not
// changed; the new state is used at the next boundary.
func (c *BusLatencyCompensator) SetActive(busID string, active bool) error {
	if !validBusID(busID) {
		return fmt.Errorf("%w: bus id must not be blank", ErrInvalidBus)
	}
	id := busID

	c.mu.Lock()
	defer c.mu.Unlock()

	bus, exists := c.buses[id]
	if !exists {
		return fmt.Errorf("%w: %q", ErrBusNotFound, id)
	}

	bus.active = active
	return nil
}

// Push appends input samples to the history of one bus.
func (c *BusLatencyCompensator) Push(busID string, samples []int) error {
	if !validBusID(busID) {
		return fmt.Errorf("%w: bus id must not be blank", ErrInvalidBus)
	}
	id := busID

	c.mu.Lock()
	defer c.mu.Unlock()

	bus, exists := c.buses[id]
	if !exists {
		return fmt.Errorf("%w: %q", ErrBusNotFound, id)
	}

	bus.history.push(samples, c.cfg.MaxHistorySamples)
	return nil
}

// BeginBlock commits the alignment target and every bus offset for one block.
func (c *BusLatencyCompensator) BeginBlock(blockID int) (BlockPlan, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.hasPreviousBlock && blockID <= c.lastBlockID {
		return BlockPlan{}, fmt.Errorf("%w: block %d does not follow %d", ErrBlockOrder, blockID, c.lastBlockID)
	}

	for _, bus := range c.buses {
		bus.latency = bus.pendingLatency
	}

	activeIDs := make([]string, 0, len(c.buses))
	for id, bus := range c.buses {
		if bus.active {
			activeIDs = append(activeIDs, id)
		}
	}
	sort.Strings(activeIDs)

	target := 0
	for _, id := range activeIDs {
		if latency := c.buses[id].latency; latency > target {
			target = latency
		}
	}

	offsets := make(map[string]int, len(activeIDs))
	unaligned := make([]string, 0)
	budgetUsed := 0

	for _, id := range activeIDs {
		desired := target - c.buses[id].latency
		if desired <= 0 {
			offsets[id] = 0
			continue
		}

		if desired <= c.cfg.MaxCompensationSamples-budgetUsed {
			offsets[id] = desired
			budgetUsed += desired
			continue
		}

		offsets[id] = 0
		unaligned = append(unaligned, id)
	}

	plan := BlockPlan{
		BlockID:   blockID,
		Target:    target,
		Frames:    c.cfg.FramesPerBlock,
		Offsets:   offsets,
		Unaligned: unaligned,
	}

	committed := &committedBlock{
		id:    blockID,
		plan:  cloneBlockPlan(plan),
		mixed: false,
	}
	c.current = committed
	c.lastBlockID = blockID
	c.hasPreviousBlock = true
	c.blocksBegun++
	c.unalignedBusBlocks += len(unaligned)

	return cloneBlockPlan(plan), nil
}

// MixBlock emits the compensated mix of the begun block.
func (c *BusLatencyCompensator) MixBlock(blockID int) ([]int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	block := c.current
	if block == nil || block.id != blockID || block.mixed {
		return nil, fmt.Errorf("%w: block %d is not the current unmixed block", ErrBlockOrder, blockID)
	}

	frames := block.plan.Frames
	output := make([]int, frames)

	busIDs := make([]string, 0, len(block.plan.Offsets))
	for id := range block.plan.Offsets {
		busIDs = append(busIDs, id)
	}
	sort.Strings(busIDs)

	for _, id := range busIDs {
		bus := c.buses[id]
		if bus == nil {
			continue
		}

		offset := block.plan.Offsets[id]
		historyLength := bus.history.length()
		firstSource := historyLength - frames - offset

		for frame := 0; frame < frames; frame++ {
			sourceIndex := firstSource + frame
			if sourceIndex >= 0 && sourceIndex < historyLength {
				output[frame] += bus.history.at(sourceIndex)
			}
		}
	}

	block.mixed = true
	c.blocksMixed++
	c.framesEmitted += frames

	return output, nil
}

// CurrentPlan returns the plan committed at the most recent block boundary.
func (c *BusLatencyCompensator) CurrentPlan() (BlockPlan, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.current == nil {
		return BlockPlan{}, false
	}
	return cloneBlockPlan(c.current.plan), true
}

// Target returns the alignment target of the committed plan.
func (c *BusLatencyCompensator) Target() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.current == nil {
		return 0
	}
	return c.current.plan.Target
}

// Stats reports buses, active buses, blocks and unaligned bus blocks.
func (c *BusLatencyCompensator) Stats() CompensatorStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	stats := CompensatorStats{
		Buses:          len(c.buses),
		BlocksBegun:    c.blocksBegun,
		BlocksMixed:    c.blocksMixed,
		FramesEmitted:  c.framesEmitted,
		UnalignedBuses: c.unalignedBusBlocks,
	}

	for _, bus := range c.buses {
		if bus.active {
			stats.ActiveBuses++
		}
	}

	return stats
}

func validBusID(busID string) bool {
	return strings.TrimSpace(busID) != ""
}

func validLatency(latency int, maxHistory int) bool {
	return latency >= 0 && latency <= maxHistory
}

func cloneBlockPlan(plan BlockPlan) BlockPlan {
	offsets := make(map[string]int, len(plan.Offsets))
	for id, offset := range plan.Offsets {
		offsets[id] = offset
	}

	unaligned := make([]string, len(plan.Unaligned))
	copy(unaligned, plan.Unaligned)

	plan.Offsets = offsets
	plan.Unaligned = unaligned
	return plan
}
