package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while exporting and importing loadout share codes.
var (
	ErrInvalidLoadout   = errors.New("invalid loadout")
	ErrCodeTooLong      = errors.New("share code too long")
	ErrMalformedCode    = errors.New("malformed share code")
	ErrDigestMismatch   = errors.New("share code digest mismatch")
	ErrVersionRejected  = errors.New("share code version rejected")
	ErrMigrationMissing = errors.New("migration step missing")
	ErrMigrationExists  = errors.New("migration already registered")
	ErrInvalidMigration = errors.New("invalid migration")
	ErrBadSnapshot      = errors.New("malformed codec snapshot")
)

// LoadoutItem is one item carried in one loadout slot.
type LoadoutItem struct {
	Slot  string
	Item  string
	Count int
}

// Loadout is one named set of slot items.
type Loadout struct {
	Name  string
	Items []LoadoutItem
}

// ShareCodecConfig carries the current version and the three hard limits.
type ShareCodecConfig struct {
	CurrentVersion int
	MaxCodeLength  int
	MaxSlots       int
	MaxMigrations  int
}

// LoadoutMigration is one registered single-step migration between adjacent
// code versions.
type LoadoutMigration struct {
	FromVersion int
	ToVersion   int
	SlotRenames map[string]string
	ItemRenames map[string]string
	DropSlots   []string
}

// ImportResult reports one successful import.
type ImportResult struct {
	Version     int
	FromVersion int
	Migrated    bool
	Steps       int
	Slots       int
	CodeLength  int
}

// ShareCodecStats reports export, import and migration counters.
type ShareCodecStats struct {
	Exports         int
	Imports         int
	Rejected        int
	CachedImports   int
	MigratedImports int
}

// LoadoutShareCodec owns the local loadout, the migration chain and the
// repeated-import result cache.
type LoadoutShareCodec struct {
	cfg        ShareCodecConfig
	mu         sync.Mutex
	local      Loadout
	migrations map[int]LoadoutMigration
	cache      map[string]ImportResult
	stats      ShareCodecStats
}

// NewLoadoutShareCodec builds an empty codec with the given config.
func NewLoadoutShareCodec(cfg ShareCodecConfig) *LoadoutShareCodec {
	return &LoadoutShareCodec{
		cfg:        cfg,
		migrations: make(map[int]LoadoutMigration),
		cache:      make(map[string]ImportResult),
	}
}

// Config returns the limits the codec was built with.
func (c *LoadoutShareCodec) Config() ShareCodecConfig {
	return c.cfg
}

// Validate checks a loadout against the slot limit, item counts and duplicate
// rules.
func (c *LoadoutShareCodec) Validate(loadout Loadout) error {
	return errNotImplemented
}

// Export encodes a loadout at the current code version.
func (c *LoadoutShareCodec) Export(loadout Loadout) (string, error) {
	return "", errNotImplemented
}

// ExportVersion encodes a loadout at one historical code version.
func (c *LoadoutShareCodec) ExportVersion(loadout Loadout, version int) (string, error) {
	return "", errNotImplemented
}

// Import validates, migrates and atomically applies one share code.
func (c *LoadoutShareCodec) Import(code string) (ImportResult, error) {
	return ImportResult{}, errNotImplemented
}

// CodeVersion returns the version written in a share code header.
func (c *LoadoutShareCodec) CodeVersion(code string) (int, error) {
	return 0, errNotImplemented
}

// RegisterMigration appends one adjacent version migration step.
func (c *LoadoutShareCodec) RegisterMigration(migration LoadoutMigration) error {
	return errNotImplemented
}

// Migrations returns the registered migration steps ordered by source
// version.
func (c *LoadoutShareCodec) Migrations() []LoadoutMigration {
	return nil
}

// SetLocalLoadout replaces the local loadout.
func (c *LoadoutShareCodec) SetLocalLoadout(loadout Loadout) error {
	return errNotImplemented
}

// LocalLoadout returns a copy of the local loadout.
func (c *LoadoutShareCodec) LocalLoadout() Loadout {
	return Loadout{}
}

// Stats reports export, import, rejection and cache counters.
func (c *LoadoutShareCodec) Stats() ShareCodecStats {
	return ShareCodecStats{}
}

// Snapshot exports the local loadout, migration chain, import cache and
// counters.
func (c *LoadoutShareCodec) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole codec state from a snapshot.
func (c *LoadoutShareCodec) Restore(data []byte) error {
	return errNotImplemented
}
