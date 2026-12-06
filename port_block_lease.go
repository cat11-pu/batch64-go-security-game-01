package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while leasing port blocks and mapping ports.
var (
	ErrInvalidLease    = errors.New("invalid lease request")
	ErrBlockNotFound   = errors.New("port block not found")
	ErrBlockBudget     = errors.New("port block budget exhausted")
	ErrBlockQuarantine = errors.New("port block is quarantined")
	ErrBlockDraining   = errors.New("port block is draining")
	ErrBlockInUse      = errors.New("port block still has active mappings")
	ErrPortOutOfBlock  = errors.New("port outside the leased block")
	ErrPortInUse       = errors.New("port already bound")
	ErrPortNotMapped   = errors.New("port is not mapped")
	ErrMappingBudget   = errors.New("mapping budget exhausted")
	ErrBadSnapshot     = errors.New("malformed lease snapshot")
)

// Block states reported by PortBlock.
const (
	BlockLeased     = "leased"
	BlockInUse      = "in-use"
	BlockDraining   = "draining"
	BlockQuarantine = "quarantine"
)

const snapshotVersion = 1

// LeaseConfig holds the block geometry, the lease timing and the bounds.
type LeaseConfig struct {
	BasePort            int
	BlockLength         int
	LeaseTTL            time.Duration
	QuarantineTTL       time.Duration
	MaxBlocks           int
	MaxMappingsPerBlock int
}

// PortBlock is one contiguous port block leased to one subscriber on one
// external address.
type PortBlock struct {
	SubscriberID    string
	ExternalAddr    string
	StartPort       int
	Length          int
	LeasedAt        time.Time
	ExpiresAt       time.Time
	QuarantineUntil time.Time
	State           string
	ActiveMappings  int
}

// PortMapping is one external port bound inside a leased block.
type PortMapping struct {
	SubscriberID string
	ExternalAddr string
	ExternalPort int
	CreatedAt    time.Time
}

// LeaseStats reports the current block and mapping occupancy.
type LeaseStats struct {
	Blocks         int
	ActiveMappings int
	Quarantined    int
	Draining       int
}

type blockRecord struct {
	block    PortBlock
	mappings map[int]PortMapping
}

type quarantineRange struct {
	SubscriberID string    `json:"subscriber_id"`
	ExternalAddr string    `json:"external_addr"`
	StartPort    int       `json:"start_port"`
	Length       int       `json:"length"`
	StartedAt    time.Time `json:"started_at"`
	Until        time.Time `json:"until"`
}

type snapshotBlock struct {
	Block    PortBlock     `json:"block"`
	Mappings []PortMapping `json:"mappings"`
}

type snapshotData struct {
	Version     int               `json:"version"`
	Config      LeaseConfig       `json:"config"`
	Now         time.Time         `json:"now"`
	Blocks      []snapshotBlock   `json:"blocks"`
	Quarantines []quarantineRange `json:"quarantines"`
}

type portInterval struct {
	externalAddr string
	startPort    int
	endPort      int
}

// PortBlockLease owns the port blocks, the mappings and the quarantine range.
type PortBlockLease struct {
	cfg         LeaseConfig
	now         time.Time
	mu          sync.Mutex
	blocks      map[string]*blockRecord
	owners      map[string]map[int]string
	quarantines []*quarantineRange
}

// NewPortBlockLease builds an empty lease table.
func NewPortBlockLease(cfg LeaseConfig) *PortBlockLease {
	return &PortBlockLease{
		cfg:    cfg,
		blocks: make(map[string]*blockRecord),
		owners: make(map[string]map[int]string),
	}
}

// Config returns the geometry and limits the table was built with.
func (l *PortBlockLease) Config() LeaseConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// SetNow moves the module clock used for lease and quarantine boundaries.
func (l *PortBlockLease) SetNow(now time.Time) {
	l.mu.Lock()
	l.now = now
	l.mu.Unlock()
}

func (l *PortBlockLease) clockLocked() time.Time {
	if l.now.IsZero() {
		return time.Now()
	}
	return l.now
}

func validIdentity(subscriberID, externalAddr string) bool {
	return strings.TrimSpace(subscriberID) != "" && strings.TrimSpace(externalAddr) != ""
}

func validSubscriberIDOnly(subscriberID string) bool {
	return strings.TrimSpace(subscriberID) != ""
}

func validBlockGeometry(cfg LeaseConfig, length int) bool {
	if length <= 0 || cfg.BasePort < 0 || cfg.BasePort > 65535 {
		return false
	}
	return cfg.BasePort+length-1 <= 65535
}

func blockView(record *blockRecord) PortBlock {
	view := record.block
	view.ActiveMappings = len(record.mappings)
	if view.State != BlockDraining {
		if len(record.mappings) == 0 {
			view.State = BlockLeased
		} else {
			view.State = BlockInUse
		}
	}
	return view
}

func (l *PortBlockLease) sweepQuarantineLocked(now time.Time) {
	kept := l.quarantines[:0]
	for _, quarantined := range l.quarantines {
		if now.Before(quarantined.Until) {
			kept = append(kept, quarantined)
		}
	}
	l.quarantines = kept
}

// enterQuarantineLocked removes a subscriber block from the active index and
// records its port interval as quarantined. The caller must hold l.mu.
func (l *PortBlockLease) enterQuarantineLocked(record *blockRecord, startedAt time.Time) {
	block := record.block
	delete(l.blocks, block.SubscriberID)

	if ports := l.owners[block.ExternalAddr]; ports != nil {
		for port := range record.mappings {
			delete(ports, port)
		}
		if len(ports) == 0 {
			delete(l.owners, block.ExternalAddr)
		}
	}

	l.quarantines = append(l.quarantines, &quarantineRange{
		SubscriberID: block.SubscriberID,
		ExternalAddr: block.ExternalAddr,
		StartPort:    block.StartPort,
		Length:       block.Length,
		StartedAt:    startedAt,
		Until:        startedAt.Add(l.cfg.QuarantineTTL),
	})
}

// reconcileLocked applies lazy lease expiry and quarantine deadlines. The
// mutex must be held by the caller.
func (l *PortBlockLease) reconcileLocked(now time.Time) {
	l.sweepQuarantineLocked(now)

	for _, record := range l.blocks {
		block := &record.block
		switch block.State {
		case BlockDraining:
			if len(record.mappings) == 0 {
				l.enterQuarantineLocked(record, now)
			}
		case BlockLeased, BlockInUse:
			if now.Before(block.ExpiresAt) {
				continue
			}
			if len(record.mappings) == 0 {
				l.enterQuarantineLocked(record, block.ExpiresAt)
			} else {
				block.State = BlockDraining
				block.ActiveMappings = len(record.mappings)
			}
		}
	}

	l.sweepQuarantineLocked(now)
}

// findContiguousRangeLocked returns the earliest available interval of the
// requested length on one external address. Active and unexpired quarantine
// ranges are both busy.
func (l *PortBlockLease) findContiguousRangeLocked(externalAddr string, length int, now time.Time) (int, error) {
	busy := make([]portInterval, 0, len(l.blocks)+len(l.quarantines))

	for _, record := range l.blocks {
		block := record.block
		if block.ExternalAddr != externalAddr {
			continue
		}
		busy = append(busy, portInterval{
			externalAddr: externalAddr,
			startPort:    block.StartPort,
			endPort:      block.StartPort + block.Length - 1,
		})
	}

	for _, quarantined := range l.quarantines {
		if quarantined.ExternalAddr != externalAddr || !now.Before(quarantined.Until) {
			continue
		}
		busy = append(busy, portInterval{
			externalAddr: externalAddr,
			startPort:    quarantined.StartPort,
			endPort:      quarantined.StartPort + quarantined.Length - 1,
		})
	}

	sort.Slice(busy, func(i, j int) bool {
		if busy[i].startPort != busy[j].startPort {
			return busy[i].startPort < busy[j].startPort
		}
		return busy[i].endPort < busy[j].endPort
	})

	cursor := l.cfg.BasePort
	for _, interval := range busy {
		if interval.endPort < cursor {
			continue
		}
		if interval.startPort > cursor && cursor+length-1 < interval.startPort {
			return cursor, nil
		}
		if interval.endPort >= cursor {
			cursor = interval.endPort + 1
		}
		if cursor+length-1 > 65535 {
			return 0, ErrBlockBudget
		}
	}

	if cursor+length-1 <= 65535 {
		return cursor, nil
	}
	return 0, ErrBlockBudget
}

// LeaseBlock leases one contiguous block to a subscriber on an external
// address. Leasing again returns the block already held.
func (l *PortBlockLease) LeaseBlock(subscriberID, externalAddr string) (PortBlock, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validIdentity(subscriberID, externalAddr) || !validBlockGeometry(l.cfg, l.cfg.BlockLength) {
		return PortBlock{}, ErrInvalidLease
	}

	now := l.clockLocked()
	l.reconcileLocked(now)

	if record, exists := l.blocks[subscriberID]; exists {
		return blockView(record), nil
	}

	if l.cfg.MaxBlocks > 0 && len(l.blocks) >= l.cfg.MaxBlocks {
		return PortBlock{}, ErrBlockBudget
	}

	startPort, err := l.findContiguousRangeLocked(externalAddr, l.cfg.BlockLength, now)
	if err != nil {
		return PortBlock{}, err
	}

	block := PortBlock{
		SubscriberID: subscriberID,
		ExternalAddr: externalAddr,
		StartPort:    startPort,
		Length:       l.cfg.BlockLength,
		LeasedAt:     now,
		ExpiresAt:    now.Add(l.cfg.LeaseTTL),
		State:        BlockLeased,
	}
	record := &blockRecord{
		block:    block,
		mappings: make(map[int]PortMapping),
	}
	l.blocks[subscriberID] = record
	return blockView(record), nil
}

// RenewBlock extends the lease of a subscriber block from the current clock.
func (l *PortBlockLease) RenewBlock(subscriberID string) (PortBlock, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validSubscriberIDOnly(subscriberID) {
		return PortBlock{}, ErrInvalidLease
	}

	now := l.clockLocked()
	l.reconcileLocked(now)

	record, exists := l.blocks[subscriberID]
	if !exists {
		return PortBlock{}, ErrBlockNotFound
	}
	if record.block.State == BlockDraining {
		return PortBlock{}, ErrBlockDraining
	}

	record.block.ExpiresAt = now.Add(l.cfg.LeaseTTL)
	if len(record.mappings) > 0 {
		record.block.State = BlockInUse
	} else {
		record.block.State = BlockLeased
	}
	return blockView(record), nil
}

// ResizeBlock moves a subscriber to a whole new block of the requested
// length; partial growth of the current block is never allowed.
func (l *PortBlockLease) ResizeBlock(subscriberID string, length int) (PortBlock, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validSubscriberIDOnly(subscriberID) || !validBlockGeometry(l.cfg, length) {
		return PortBlock{}, ErrInvalidLease
	}

	now := l.clockLocked()
	l.reconcileLocked(now)

	oldRecord, exists := l.blocks[subscriberID]
	if !exists {
		return PortBlock{}, ErrBlockNotFound
	}
	if len(oldRecord.mappings) > 0 {
		return PortBlock{}, ErrBlockInUse
	}

	newStart, err := l.findContiguousRangeLocked(oldRecord.block.ExternalAddr, length, now)
	if err != nil {
		return PortBlock{}, err
	}

	l.enterQuarantineLocked(oldRecord, now)

	newBlock := PortBlock{
		SubscriberID: oldRecord.block.SubscriberID,
		ExternalAddr: oldRecord.block.ExternalAddr,
		StartPort:    newStart,
		Length:       length,
		LeasedAt:     now,
		ExpiresAt:    now.Add(l.cfg.LeaseTTL),
		State:        BlockLeased,
	}
	newRecord := &blockRecord{
		block:    newBlock,
		mappings: make(map[int]PortMapping),
	}
	l.blocks[subscriberID] = newRecord
	return blockView(newRecord), nil
}

// ReleaseBlock returns a block to quarantine. A block that still has active
// mappings is drained first.
func (l *PortBlockLease) ReleaseBlock(subscriberID string) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validSubscriberIDOnly(subscriberID) {
		return ErrInvalidLease
	}

	now := l.clockLocked()
	l.reconcileLocked(now)

	record, exists := l.blocks[subscriberID]
	if !exists {
		return ErrBlockNotFound
	}

	if len(record.mappings) > 0 {
		record.block.State = BlockDraining
		record.block.ActiveMappings = len(record.mappings)
		return nil
	}

	l.enterQuarantineLocked(record, now)
	return nil
}

// MapPort maps one external port inside the subscriber block.
func (l *PortBlockLease) MapPort(subscriberID string, externalPort int) (PortMapping, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validSubscriberIDOnly(subscriberID) {
		return PortMapping{}, ErrInvalidLease
	}

	now := l.clockLocked()
	l.reconcileLocked(now)

	record, exists := l.blocks[subscriberID]
	if !exists {
		return PortMapping{}, ErrBlockNotFound
	}

	block := record.block
	if block.State == BlockDraining {
		return PortMapping{}, ErrBlockDraining
	}

	blockEnd := block.StartPort + block.Length - 1
	if externalPort < block.StartPort || externalPort > blockEnd {
		return PortMapping{}, ErrPortOutOfBlock
	}

	if _, mapped := record.mappings[externalPort]; mapped {
		return PortMapping{}, ErrPortInUse
	}
	if owners, exists := l.owners[block.ExternalAddr]; exists {
		if owner, owned := owners[externalPort]; owned && owner != subscriberID {
			return PortMapping{}, ErrPortInUse
		}
	}

	if l.cfg.MaxMappingsPerBlock > 0 && len(record.mappings) >= l.cfg.MaxMappingsPerBlock {
		return PortMapping{}, ErrMappingBudget
	}

	mapping := PortMapping{
		SubscriberID: subscriberID,
		ExternalAddr: block.ExternalAddr,
		ExternalPort: externalPort,
		CreatedAt:    now,
	}
	record.mappings[externalPort] = mapping

	if l.owners[block.ExternalAddr] == nil {
		l.owners[block.ExternalAddr] = make(map[int]string)
	}
	l.owners[block.ExternalAddr][externalPort] = subscriberID

	record.block.ActiveMappings = len(record.mappings)
	record.block.State = BlockInUse
	return mapping, nil
}

// UnmapPort releases one external port of the subscriber block.
func (l *PortBlockLease) UnmapPort(subscriberID string, externalPort int) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if !validSubscriberIDOnly(subscriberID) {
		return ErrPortNotMapped
	}

	now := l.clockLocked()
	l.reconcileLocked(now)

	record, exists := l.blocks[subscriberID]
	if !exists {
		return ErrPortNotMapped
	}

	mapping, mapped := record.mappings[externalPort]
	if !mapped {
		return ErrPortNotMapped
	}

	delete(record.mappings, externalPort)
	if owners := l.owners[mapping.ExternalAddr]; owners != nil {
		delete(owners, externalPort)
		if len(owners) == 0 {
			delete(l.owners, mapping.ExternalAddr)
		}
	}

	record.block.ActiveMappings = len(record.mappings)
	switch {
	case record.block.State == BlockDraining && len(record.mappings) == 0:
		l.enterQuarantineLocked(record, now)
	case len(record.mappings) == 0:
		record.block.State = BlockLeased
	case record.block.State != BlockDraining:
		record.block.State = BlockInUse
	}
	return nil
}

// LookupPort reports the mapping of one external port of a subscriber.
func (l *PortBlockLease) LookupPort(subscriberID string, externalPort int) (PortMapping, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.reconcileLocked(l.clockLocked())
	record, exists := l.blocks[subscriberID]
	if !exists {
		return PortMapping{}, false
	}
	mapping, exists := record.mappings[externalPort]
	return mapping, exists
}

// Owner reports the subscriber that currently owns an external address and
// port pair.
func (l *PortBlockLease) Owner(externalAddr string, port int) (string, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.reconcileLocked(l.clockLocked())
	owners := l.owners[externalAddr]
	owner, exists := owners[port]
	return owner, exists
}

// Block reports the block currently held by a subscriber.
func (l *PortBlockLease) Block(subscriberID string) (PortBlock, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.reconcileLocked(l.clockLocked())
	record, exists := l.blocks[subscriberID]
	if !exists {
		return PortBlock{}, false
	}
	return blockView(record), true
}

// Stats reports active blocks, active mappings, quarantined blocks and
// draining blocks.
func (l *PortBlockLease) Stats() LeaseStats {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.reconcileLocked(l.clockLocked())
	stats := LeaseStats{Quarantined: len(l.quarantines)}
	for _, record := range l.blocks {
		stats.Blocks++
		stats.ActiveMappings += len(record.mappings)
		if record.block.State == BlockDraining {
			stats.Draining++
		}
	}
	return stats
}

// Snapshot exports blocks, mappings, quarantine ranges and the clock.
func (l *PortBlockLease) Snapshot() ([]byte, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := l.clockLocked()
	l.reconcileLocked(now)

	snapshot := snapshotData{
		Version:     snapshotVersion,
		Config:      l.cfg,
		Now:         now,
		Blocks:      make([]snapshotBlock, 0, len(l.blocks)),
		Quarantines: make([]quarantineRange, 0, len(l.quarantines)),
	}

	for _, record := range l.blocks {
		entry := snapshotBlock{
			Block:    blockView(record),
			Mappings: make([]PortMapping, 0, len(record.mappings)),
		}
		for _, mapping := range record.mappings {
			entry.Mappings = append(entry.Mappings, mapping)
		}
		sort.Slice(entry.Mappings, func(i, j int) bool {
			return entry.Mappings[i].ExternalPort < entry.Mappings[j].ExternalPort
		})
		snapshot.Blocks = append(snapshot.Blocks, entry)
	}

	sort.Slice(snapshot.Blocks, func(i, j int) bool {
		left := snapshot.Blocks[i].Block
		right := snapshot.Blocks[j].Block
		if left.ExternalAddr != right.ExternalAddr {
			return left.ExternalAddr < right.ExternalAddr
		}
		if left.StartPort != right.StartPort {
			return left.StartPort < right.StartPort
		}
		return left.SubscriberID < right.SubscriberID
	})

	for _, quarantined := range l.quarantines {
		snapshot.Quarantines = append(snapshot.Quarantines, *quarantined)
	}
	sort.Slice(snapshot.Quarantines, func(i, j int) bool {
		left := snapshot.Quarantines[i]
		right := snapshot.Quarantines[j]
		if left.ExternalAddr != right.ExternalAddr {
			return left.ExternalAddr < right.ExternalAddr
		}
		if left.StartPort != right.StartPort {
			return left.StartPort < right.StartPort
		}
		return left.SubscriberID < right.SubscriberID
	})

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode lease snapshot: %w", err)
	}
	return data, nil
}

func badSnapshot(detail string) error {
	return fmt.Errorf("%w: %s", ErrBadSnapshot, detail)
}

// Restore replaces the whole lease table from a snapshot. Invalid snapshots
// leave the current table untouched.
func (l *PortBlockLease) Restore(data []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if len(bytes.TrimSpace(data)) == 0 {
		return badSnapshot("empty snapshot")
	}

	var snapshot snapshotData
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snapshot); err != nil {
		return badSnapshot(fmt.Sprintf("decode snapshot: %v", err))
	}

	var trailing json.RawMessage
	if err := decoder.Decode(&trailing); err != io.EOF {
		return badSnapshot("snapshot contains trailing data")
	}

	if snapshot.Version != snapshotVersion {
		return badSnapshot("unsupported snapshot version")
	}
	if snapshot.Now.IsZero() || !validBlockGeometry(snapshot.Config, snapshot.Config.BlockLength) {
		return badSnapshot("invalid snapshot clock or configuration")
	}

	type interval struct {
		externalAddr string
		startPort    int
		endPort      int
	}

	blocks := make(map[string]*blockRecord, len(snapshot.Blocks))
	owners := make(map[string]map[int]string)
	intervals := make([]interval, 0, len(snapshot.Blocks)+len(snapshot.Quarantines))

	for i := range snapshot.Blocks {
		entry := &snapshot.Blocks[i]
		block := entry.Block
		blockEnd := block.StartPort + block.Length - 1

		if !validIdentity(block.SubscriberID, block.ExternalAddr) ||
			block.Length <= 0 || block.StartPort < 0 || blockEnd > 65535 ||
			block.LeasedAt.IsZero() || block.ExpiresAt.IsZero() {
			return badSnapshot("invalid block record")
		}
		if block.State != BlockLeased && block.State != BlockInUse && block.State != BlockDraining {
			return badSnapshot("unknown block state")
		}
		if _, duplicate := blocks[block.SubscriberID]; duplicate {
			return badSnapshot("duplicate subscriber block")
		}

		mappings := make(map[int]PortMapping, len(entry.Mappings))
		for _, mapping := range entry.Mappings {
			if mapping.SubscriberID != block.SubscriberID || mapping.ExternalAddr != block.ExternalAddr {
				return badSnapshot("mapping does not belong to its block")
			}
			if mapping.ExternalPort < block.StartPort || mapping.ExternalPort > blockEnd {
				return badSnapshot("mapping outside block")
			}
			if _, duplicate := mappings[mapping.ExternalPort]; duplicate {
				return badSnapshot("duplicate mapping port")
			}
			if owners[block.ExternalAddr] == nil {
				owners[block.ExternalAddr] = make(map[int]string)
			}
			if owner, exists := owners[block.ExternalAddr][mapping.ExternalPort]; exists && owner != block.SubscriberID {
				return badSnapshot("conflicting port owner")
			}
			owners[block.ExternalAddr][mapping.ExternalPort] = block.SubscriberID
			mappings[mapping.ExternalPort] = mapping
		}

		if block.State == BlockDraining && len(mappings) == 0 {
			return badSnapshot("draining block has no mappings")
		}
		block.ActiveMappings = len(mappings)
		if block.State != BlockDraining {
			if len(mappings) == 0 {
				block.State = BlockLeased
			} else {
				block.State = BlockInUse
			}
		}

		blocks[block.SubscriberID] = &blockRecord{block: block, mappings: mappings}
		intervals = append(intervals, interval{
			externalAddr: block.ExternalAddr,
			startPort:    block.StartPort,
			endPort:      blockEnd,
		})
	}

	quarantines := make([]*quarantineRange, 0, len(snapshot.Quarantines))
	for i := range snapshot.Quarantines {
		quarantined := snapshot.Quarantines[i]
		quarantineEnd := quarantined.StartPort + quarantined.Length - 1
		if !validIdentity(quarantined.SubscriberID, quarantined.ExternalAddr) ||
			quarantined.Length <= 0 || quarantined.StartPort < 0 || quarantineEnd > 65535 ||
			quarantined.StartedAt.IsZero() || quarantined.Until.IsZero() {
			return badSnapshot("invalid quarantine record")
		}
		quarantineCopy := quarantined
		quarantines = append(quarantines, &quarantineCopy)
		intervals = append(intervals, interval{
			externalAddr: quarantined.ExternalAddr,
			startPort:    quarantined.StartPort,
			endPort:      quarantineEnd,
		})
	}

	sort.Slice(intervals, func(i, j int) bool {
		if intervals[i].externalAddr != intervals[j].externalAddr {
			return intervals[i].externalAddr < intervals[j].externalAddr
		}
		return intervals[i].startPort < intervals[j].startPort
	})
	for i := 1; i < len(intervals); i++ {
		current := intervals[i]
		previous := intervals[i-1]
		if current.externalAddr == previous.externalAddr && current.startPort <= previous.endPort {
			return badSnapshot("overlapping leased or quarantined ranges")
		}
	}

	l.cfg = snapshot.Config
	l.now = snapshot.Now
	l.blocks = blocks
	l.owners = owners
	l.quarantines = quarantines
	l.reconcileLocked(snapshot.Now)
	return nil
}
