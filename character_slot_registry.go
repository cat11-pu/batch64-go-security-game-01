package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while creating, deleting, restoring and finalising
// characters.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrSlotOutOfRange     = errors.New("slot out of range")
	ErrSlotOccupied       = errors.New("slot occupied")
	ErrNameTaken          = errors.New("name already taken")
	ErrNameTooLong        = errors.New("name too long")
	ErrCharacterNotFound  = errors.New("character not found")
	ErrCharacterNotActive = errors.New("character not active")
	ErrRetentionExpired   = errors.New("retention period expired")
	ErrRequestConflict    = errors.New("request id reused with different content")
	ErrFrameRegression    = errors.New("frame moved backwards")
	ErrBadSnapshot        = errors.New("malformed registry snapshot")
)

// CharacterStatus is the state of one character in an account slot.
type CharacterStatus int

const (
	// CharacterActive characters can log in.
	CharacterActive CharacterStatus = iota
	// CharacterRetained characters sit out the deletion retention period.
	CharacterRetained
)

// CharacterSlotConfig bounds slots per account, the deletion retention period
// and the character name length.
type CharacterSlotConfig struct {
	SlotsPerAccount int
	RetentionFrames int64
	MaxNameLength   int
}

// Character is one created character bound to one account slot.
type Character struct {
	AccountID            string
	Slot                 int
	Name                 string
	Status               CharacterStatus
	CreatedAtFrame       int64
	DeletedAtFrame       int64
	RestoreDeadlineFrame int64
}

// CreateCharacterRequest is one idempotent creation request.
type CreateCharacterRequest struct {
	RequestID string
	AccountID string
	Slot      int
	Name      string
}

// CharacterRegistryStats reports current registry occupancy.
type CharacterRegistryStats struct {
	Accounts  int
	Active    int
	Retained  int
	Finalized int
	Names     int
}

type slotRef struct {
	AccountID string
	Slot      int
}

type requestRecord struct {
	Request   CreateCharacterRequest
	Character Character
}

// CharacterSlotRegistry owns account character slots, the global name
// registry, the deletion retention period and request idempotency records.
type CharacterSlotRegistry struct {
	cfg       CharacterSlotConfig
	mu        sync.Mutex
	frame     int64
	accounts  map[string]map[int]*Character
	names     map[string]slotRef
	requests  map[string]requestRecord
	finalized int
}

// NewCharacterSlotRegistry builds an empty registry with the given config.
func NewCharacterSlotRegistry(cfg CharacterSlotConfig) *CharacterSlotRegistry {
	return &CharacterSlotRegistry{
		cfg:      cfg,
		accounts: make(map[string]map[int]*Character),
		names:    make(map[string]slotRef),
		requests: make(map[string]requestRecord),
	}
}

// Config returns the limits the registry was built with.
func (r *CharacterSlotRegistry) Config() CharacterSlotConfig {
	return r.cfg
}

// SetFrame moves the logical frame clock forward.
func (r *CharacterSlotRegistry) SetFrame(frame int64) error {
	return errNotImplemented
}

// CreateCharacter atomically occupies one slot and registers one name.
func (r *CharacterSlotRegistry) CreateCharacter(req CreateCharacterRequest) (Character, error) {
	return Character{}, errNotImplemented
}

// DeleteCharacter moves an active character into the deletion retention
// period while keeping its slot occupied.
func (r *CharacterSlotRegistry) DeleteCharacter(accountID string, slot int) (Character, error) {
	return Character{}, errNotImplemented
}

// RestoreCharacter returns a retained character to the active state without
// consuming a new slot.
func (r *CharacterSlotRegistry) RestoreCharacter(accountID string, slot int) (Character, error) {
	return Character{}, errNotImplemented
}

// FinalizeDeletions permanently deletes every retained character whose
// retention deadline has been reached and releases its slot and name.
func (r *CharacterSlotRegistry) FinalizeDeletions() int {
	return 0
}

// CharacterAt returns the character in one account slot, active or retained.
func (r *CharacterSlotRegistry) CharacterAt(accountID string, slot int) (Character, bool) {
	return Character{}, false
}

// NameOwner returns the account and slot currently holding one name.
func (r *CharacterSlotRegistry) NameOwner(name string) (string, int, bool) {
	return "", 0, false
}

// NameAvailable reports whether a name can be registered.
func (r *CharacterSlotRegistry) NameAvailable(name string) bool {
	return false
}

// Stats reports accounts, active and retained characters, permanent deletions
// and registered names.
func (r *CharacterSlotRegistry) Stats() CharacterRegistryStats {
	return CharacterRegistryStats{}
}

// Snapshot exports the frame clock, every slot, the name registry, request
// records and the permanent deletion counter.
func (r *CharacterSlotRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *CharacterSlotRegistry) Restore(data []byte) error {
	return errNotImplemented
}
