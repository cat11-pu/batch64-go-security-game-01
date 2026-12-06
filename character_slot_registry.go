package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"
)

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

const snapshotVersion = 1

type snapshotOwner struct {
	AccountID string `json:"accountID"`
	Slot      int    `json:"slot"`
}

type snapshotRequest struct {
	Request   CreateCharacterRequest `json:"request"`
	Character Character              `json:"character"`
}

type registrySnapshot struct {
	Version    int                      `json:"version"`
	Frame      int64                    `json:"frame"`
	Finalized  int                      `json:"finalized"`
	Characters []Character              `json:"characters"`
	Names      map[string]snapshotOwner `json:"names"`
	Requests   []snapshotRequest        `json:"requests"`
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
	r.mu.Lock()
	defer r.mu.Unlock()
	if frame < 0 || frame < r.frame {
		return ErrFrameRegression
	}
	r.frame = frame
	return nil
}

// CreateCharacter atomically occupies one slot and registers one name.
func (r *CharacterSlotRegistry) CreateCharacter(req CreateCharacterRequest) (Character, error) {
	if err := r.validateCreateRequest(req); err != nil {
		return Character{}, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if record, ok := r.requests[req.RequestID]; ok {
		if record.Request == req {
			return record.Character, nil
		}
		return Character{}, ErrRequestConflict
	}

	slots := r.accounts[req.AccountID]
	if slots != nil {
		if _, occupied := slots[req.Slot]; occupied {
			return Character{}, ErrSlotOccupied
		}
	}
	if _, taken := r.names[req.Name]; taken {
		return Character{}, ErrNameTaken
	}

	character := Character{
		AccountID:      req.AccountID,
		Slot:           req.Slot,
		Name:           req.Name,
		Status:         CharacterActive,
		CreatedAtFrame: r.frame,
	}
	if slots == nil {
		slots = make(map[int]*Character)
		r.accounts[req.AccountID] = slots
	}
	stored := character
	slots[req.Slot] = &stored
	r.names[req.Name] = slotRef{AccountID: req.AccountID, Slot: req.Slot}
	r.requests[req.RequestID] = requestRecord{Request: req, Character: character}
	return character, nil
}

// DeleteCharacter moves an active character into the deletion retention
// period while keeping its slot occupied.
func (r *CharacterSlotRegistry) DeleteCharacter(accountID string, slot int) (Character, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	character, ok := r.characterAtLocked(accountID, slot)
	if !ok {
		return Character{}, ErrCharacterNotFound
	}
	if character.Status != CharacterActive {
		return Character{}, ErrCharacterNotActive
	}

	character.Status = CharacterRetained
	character.DeletedAtFrame = r.frame
	character.RestoreDeadlineFrame = r.frame + r.cfg.RetentionFrames
	return *character, nil
}

// RestoreCharacter returns a retained character to the active state without
// consuming a new slot.
func (r *CharacterSlotRegistry) RestoreCharacter(accountID string, slot int) (Character, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	character, ok := r.characterAtLocked(accountID, slot)
	if !ok {
		return Character{}, ErrCharacterNotFound
	}
	if character.Status != CharacterRetained {
		return Character{}, ErrCharacterNotActive
	}
	if r.frame >= character.RestoreDeadlineFrame {
		return Character{}, ErrRetentionExpired
	}

	character.Status = CharacterActive
	character.DeletedAtFrame = 0
	character.RestoreDeadlineFrame = 0
	return *character, nil
}

// FinalizeDeletions permanently deletes every retained character whose
// retention deadline has been reached and releases its slot and name.
func (r *CharacterSlotRegistry) FinalizeDeletions() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	removed := 0
	for accountID, slots := range r.accounts {
		for slot, character := range slots {
			if character.Status != CharacterRetained || r.frame < character.RestoreDeadlineFrame {
				continue
			}
			delete(slots, slot)
			if owner, ok := r.names[character.Name]; ok && owner.AccountID == accountID && owner.Slot == slot {
				delete(r.names, character.Name)
			}
			removed++
		}
		if len(slots) == 0 {
			delete(r.accounts, accountID)
		}
	}
	r.finalized += removed
	return removed
}

// CharacterAt returns the character in one account slot, active or retained.
func (r *CharacterSlotRegistry) CharacterAt(accountID string, slot int) (Character, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	character, ok := r.characterAtLocked(accountID, slot)
	if !ok {
		return Character{}, false
	}
	return *character, true
}

// NameOwner returns the account and slot currently holding one name.
func (r *CharacterSlotRegistry) NameOwner(name string) (string, int, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	owner, ok := r.names[name]
	if !ok {
		return "", 0, false
	}
	return owner.AccountID, owner.Slot, true
}

// NameAvailable reports whether a name can be registered.
func (r *CharacterSlotRegistry) NameAvailable(name string) bool {
	if isBlank(name) || utf8.RuneCountInString(name) > r.cfg.MaxNameLength {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, taken := r.names[name]
	return !taken
}

// Stats reports accounts, active and retained characters, permanent deletions
// and registered names.
func (r *CharacterSlotRegistry) Stats() CharacterRegistryStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := CharacterRegistryStats{
		Accounts:  len(r.accounts),
		Finalized: r.finalized,
		Names:     len(r.names),
	}
	for _, slots := range r.accounts {
		for _, character := range slots {
			if character.Status == CharacterRetained {
				stats.Retained++
			} else {
				stats.Active++
			}
		}
	}
	return stats
}

// Snapshot exports the frame clock, every slot, the name registry, request
// records and the permanent deletion counter.
func (r *CharacterSlotRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	accountIDs := make([]string, 0, len(r.accounts))
	for accountID := range r.accounts {
		accountIDs = append(accountIDs, accountID)
	}
	sort.Strings(accountIDs)

	characters := make([]Character, 0, len(r.names))
	for _, accountID := range accountIDs {
		slots := r.accounts[accountID]
		slotNumbers := make([]int, 0, len(slots))
		for slot := range slots {
			slotNumbers = append(slotNumbers, slot)
		}
		sort.Ints(slotNumbers)
		for _, slot := range slotNumbers {
			characters = append(characters, *slots[slot])
		}
	}

	names := make(map[string]snapshotOwner, len(r.names))
	for name, owner := range r.names {
		names[name] = snapshotOwner{AccountID: owner.AccountID, Slot: owner.Slot}
	}

	requestIDs := make([]string, 0, len(r.requests))
	for requestID := range r.requests {
		requestIDs = append(requestIDs, requestID)
	}
	sort.Strings(requestIDs)
	requests := make([]snapshotRequest, 0, len(requestIDs))
	for _, requestID := range requestIDs {
		record := r.requests[requestID]
		requests = append(requests, snapshotRequest{Request: record.Request, Character: record.Character})
	}

	payload, err := json.Marshal(registrySnapshot{
		Version:    snapshotVersion,
		Frame:      r.frame,
		Finalized:  r.finalized,
		Characters: characters,
		Names:      names,
		Requests:   requests,
	})
	if err != nil {
		return nil, err
	}
	return payload, nil
}

// Restore replaces the whole registry state from a snapshot.
func (r *CharacterSlotRegistry) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var snapshot registrySnapshot
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	var trailing interface{}
	if err := decoder.Decode(&trailing); err != io.EOF {
		return ErrBadSnapshot
	}

	accounts, names, requests, ok := r.stateFromSnapshot(snapshot)
	if !ok {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.frame = snapshot.Frame
	r.finalized = snapshot.Finalized
	r.accounts = accounts
	r.names = names
	r.requests = requests
	return nil
}

func (r *CharacterSlotRegistry) validateCreateRequest(req CreateCharacterRequest) error {
	if isBlank(req.RequestID) || isBlank(req.AccountID) || isBlank(req.Name) {
		return ErrInvalidRequest
	}
	if req.Slot < 0 || req.Slot >= r.cfg.SlotsPerAccount {
		return ErrSlotOutOfRange
	}
	if utf8.RuneCountInString(req.Name) > r.cfg.MaxNameLength {
		return ErrNameTooLong
	}
	return nil
}

func (r *CharacterSlotRegistry) characterAtLocked(accountID string, slot int) (*Character, bool) {
	slots := r.accounts[accountID]
	if slots == nil {
		return nil, false
	}
	character, ok := slots[slot]
	return character, ok
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func (r *CharacterSlotRegistry) stateFromSnapshot(snapshot registrySnapshot) (map[string]map[int]*Character, map[string]slotRef, map[string]requestRecord, bool) {
	if snapshot.Version != snapshotVersion || snapshot.Frame < 0 || snapshot.Finalized < 0 ||
		snapshot.Characters == nil || snapshot.Names == nil || snapshot.Requests == nil {
		return nil, nil, nil, false
	}

	accounts := make(map[string]map[int]*Character)
	seenNames := make(map[string]struct{}, len(snapshot.Characters))
	for _, character := range snapshot.Characters {
		if !r.validCharacterSnapshot(character, snapshot.Frame) {
			return nil, nil, nil, false
		}
		slots := accounts[character.AccountID]
		if slots == nil {
			slots = make(map[int]*Character)
			accounts[character.AccountID] = slots
		}
		if _, occupied := slots[character.Slot]; occupied {
			return nil, nil, nil, false
		}
		if _, duplicate := seenNames[character.Name]; duplicate {
			return nil, nil, nil, false
		}
		stored := character
		slots[character.Slot] = &stored
		seenNames[character.Name] = struct{}{}
	}

	names := make(map[string]slotRef, len(snapshot.Names))
	for name, owner := range snapshot.Names {
		if isBlank(name) || utf8.RuneCountInString(name) > r.cfg.MaxNameLength {
			return nil, nil, nil, false
		}
		if isBlank(owner.AccountID) || owner.Slot < 0 || owner.Slot >= r.cfg.SlotsPerAccount {
			return nil, nil, nil, false
		}
		slots := accounts[owner.AccountID]
		if slots == nil {
			return nil, nil, nil, false
		}
		character := slots[owner.Slot]
		if character == nil || character.Name != name {
			return nil, nil, nil, false
		}
		names[name] = slotRef{AccountID: owner.AccountID, Slot: owner.Slot}
	}
	if len(names) != len(seenNames) {
		return nil, nil, nil, false
	}

	requests := make(map[string]requestRecord, len(snapshot.Requests))
	for _, record := range snapshot.Requests {
		req := record.Request
		if err := r.validateCreateRequest(req); err != nil {
			return nil, nil, nil, false
		}
		if _, duplicate := requests[req.RequestID]; duplicate {
			return nil, nil, nil, false
		}
		if record.Character.AccountID != req.AccountID || record.Character.Slot != req.Slot || record.Character.Name != req.Name ||
			record.Character.Status != CharacterActive || record.Character.DeletedAtFrame != 0 || record.Character.RestoreDeadlineFrame != 0 ||
			record.Character.CreatedAtFrame < 0 || record.Character.CreatedAtFrame > snapshot.Frame {
			return nil, nil, nil, false
		}
		requests[req.RequestID] = requestRecord{Request: req, Character: record.Character}
	}

	return accounts, names, requests, true
}

func (r *CharacterSlotRegistry) validCharacterSnapshot(character Character, frame int64) bool {
	if isBlank(character.AccountID) || isBlank(character.Name) || character.Slot < 0 || character.Slot >= r.cfg.SlotsPerAccount {
		return false
	}
	if utf8.RuneCountInString(character.Name) > r.cfg.MaxNameLength || character.CreatedAtFrame < 0 || character.CreatedAtFrame > frame {
		return false
	}

	switch character.Status {
	case CharacterActive:
		return character.DeletedAtFrame == 0 && character.RestoreDeadlineFrame == 0
	case CharacterRetained:
		return character.DeletedAtFrame >= 0 && character.DeletedAtFrame <= frame &&
			character.RestoreDeadlineFrame == character.DeletedAtFrame+r.cfg.RetentionFrames
	default:
		return false
	}
}
