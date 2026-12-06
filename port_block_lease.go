package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// PortBlockLease owns the port blocks, the mappings and the quarantine range.
type PortBlockLease struct {
	cfg LeaseConfig
	now time.Time
	mu  sync.Mutex
}

// NewPortBlockLease builds an empty lease table.
func NewPortBlockLease(cfg LeaseConfig) *PortBlockLease {
	return &PortBlockLease{cfg: cfg}
}

// Config returns the geometry and limits the table was built with.
func (l *PortBlockLease) Config() LeaseConfig {
	l.mu.Lock()
	defer l.mu.Unlock()
	return LeaseConfig{}
}

// SetNow moves the module clock used for lease and quarantine boundaries.
func (l *PortBlockLease) SetNow(now time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.now = now
}

// LeaseBlock leases one contiguous block to a subscriber on an external
// address. Leasing again returns the block already held.
func (l *PortBlockLease) LeaseBlock(subscriberID, externalAddr string) (PortBlock, error) {
	return PortBlock{}, errNotImplemented
}

// RenewBlock extends the lease of a subscriber block from the current clock.
func (l *PortBlockLease) RenewBlock(subscriberID string) (PortBlock, error) {
	return PortBlock{}, errNotImplemented
}

// ResizeBlock moves a subscriber to a whole new block of the requested
// length; partial growth of the current block is never allowed.
func (l *PortBlockLease) ResizeBlock(subscriberID string, length int) (PortBlock, error) {
	return PortBlock{}, errNotImplemented
}

// ReleaseBlock returns a block to quarantine. A block that still has active
// mappings is drained first.
func (l *PortBlockLease) ReleaseBlock(subscriberID string) error {
	return errNotImplemented
}

// MapPort maps one external port inside the subscriber block.
func (l *PortBlockLease) MapPort(subscriberID string, externalPort int) (PortMapping, error) {
	return PortMapping{}, errNotImplemented
}

// UnmapPort releases one external port of the subscriber block.
func (l *PortBlockLease) UnmapPort(subscriberID string, externalPort int) error {
	return errNotImplemented
}

// LookupPort reports the mapping of one external port of a subscriber.
func (l *PortBlockLease) LookupPort(subscriberID string, externalPort int) (PortMapping, bool) {
	return PortMapping{}, false
}

// Owner reports the subscriber that currently owns an external address and
// port pair.
func (l *PortBlockLease) Owner(externalAddr string, port int) (string, bool) {
	return "", false
}

// Block reports the block currently held by a subscriber.
func (l *PortBlockLease) Block(subscriberID string) (PortBlock, bool) {
	return PortBlock{}, false
}

// Stats reports active blocks, active mappings, quarantined blocks and
// draining blocks.
func (l *PortBlockLease) Stats() LeaseStats {
	return LeaseStats{}
}

// Snapshot exports blocks, mappings, quarantine ranges and the clock.
func (l *PortBlockLease) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole lease table from a snapshot.
func (l *PortBlockLease) Restore(data []byte) error {
	return errNotImplemented
}
