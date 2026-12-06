package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while publishing and claiming prekey bundles.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrBundleExists   = errors.New("prekey bundle already published")
	ErrBundleNotFound = errors.New("prekey bundle not found")
	ErrBadSignature   = errors.New("signed prekey verification failed")
	ErrPrekeyBudget   = errors.New("one-time prekey budget exhausted")
	ErrPrekeyNotFound = errors.New("one-time prekey not found")
	ErrPrekeyConsumed = errors.New("one-time prekey already consumed")
	ErrBadSnapshot    = errors.New("malformed prekey bundle snapshot")
)

// PrekeyConfig carries the one-time prekey bound and the signature check used
// for signed prekeys. A non-positive MaxOneTime means no bound. A nil Verify
// function rejects every claim.
type PrekeyConfig struct {
	MaxOneTime int
	Verify     func(identityKey, signedPreKey, signature string) bool
}

// PrekeyBundle is one claim result. OneTimePreKeyID is zero when the publisher
// has no one-time prekey left.
type PrekeyBundle struct {
	IdentityKey     string
	SignedPreKey    string
	Signature       string
	OneTimePreKeyID int
	OneTimePreKey   string
	Remaining       int
	CreatedAt       time.Time
}

// PrekeyStats reports bundle occupancy and claim counters.
type PrekeyStats struct {
	Bundles         int
	Claims          int
	Consumed        int
	FailedSignature int
	Exhausted       int
}

const (
	snapshotMagic   = "gsb/batch64-go-safety-auth-17:x3dh-prekey-bundle"
	snapshotVersion = 1
)

// oneTimeKeyRecord is one numbered one-time prekey together with its
// immutable-after-consumption state.
type oneTimeKeyRecord struct {
	ID       int    `json:"id"`
	Value    string `json:"value"`
	Consumed bool   `json:"consumed"`
}

// bundleRecord is the mutable registry state of one identity key.
type bundleRecord struct {
	IdentityKey  string             `json:"identityKey"`
	SignedPreKey string             `json:"signedPreKey"`
	Signature    string             `json:"signature"`
	CreatedAt    time.Time          `json:"createdAt"`
	NextID       int                `json:"nextID"`
	Keys         []oneTimeKeyRecord `json:"keys"`
}

// snapshotDTO is the self-describing, versioned serialized registry state.
type snapshotDTO struct {
	Magic   string         `json:"magic"`
	Version int            `json:"version"`
	Stats   PrekeyStats    `json:"stats"`
	Bundles []bundleRecord `json:"bundles"`
}

// X3dhPrekeyBundle owns published identity keys, signed prekeys and the
// one-time prekeys that may be consumed at most once. Every state transition
// is performed while holding mu, so consumption is atomic under concurrency.
type X3dhPrekeyBundle struct {
	cfg     PrekeyConfig
	now     time.Time
	mu      sync.Mutex
	bundles map[string]*bundleRecord
	stats   PrekeyStats
}

// NewX3dhPrekeyBundle builds an empty registry with the given bounds.
func NewX3dhPrekeyBundle(cfg PrekeyConfig) *X3dhPrekeyBundle {
	return &X3dhPrekeyBundle{
		cfg:     cfg,
		bundles: make(map[string]*bundleRecord),
	}
}

// Config returns the bounds and verification function the registry was built
// with.
func (b *X3dhPrekeyBundle) Config() PrekeyConfig {
	return b.cfg
}

// SetNow moves the module clock used to stamp newly published bundles.
func (b *X3dhPrekeyBundle) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

func isBlankValue(value string) bool {
	return strings.TrimSpace(value) == ""
}

// verifyLocked runs the configured signature check against the current signed
// prekey and signature. The caller must hold b.mu so verification and the
// subsequent consumption are one atomic step.
func (b *X3dhPrekeyBundle) verifyLocked(rec *bundleRecord) bool {
	if b.cfg.Verify == nil {
		return false
	}
	return b.cfg.Verify(rec.IdentityKey, rec.SignedPreKey, rec.Signature)
}

// remainingLocked counts the one-time prekeys that have not been consumed.
// The caller must hold b.mu.
func (r *bundleRecord) remainingLocked() int {
	remaining := 0
	for index := range r.Keys {
		if !r.Keys[index].Consumed {
			remaining++
		}
	}
	return remaining
}

// findKeyLocked returns the record with the given number, or nil when no key
// carries that identifier. The caller must hold b.mu.
func (r *bundleRecord) findKeyLocked(id int) *oneTimeKeyRecord {
	for index := range r.Keys {
		if r.Keys[index].ID == id {
			return &r.Keys[index]
		}
	}
	return nil
}

// highestIDLocked reports the largest assigned identifier.
func (r *bundleRecord) highestIDLocked() int {
	highest := 0
	for index := range r.Keys {
		if r.Keys[index].ID > highest {
			highest = r.Keys[index].ID
		}
	}
	return highest
}

// allocateID returns a fresh identifier that has never been recorded. Normal
// operation is monotonic numbering after the historical maximum; the
// collision guard keeps a numeric wrap from reusing an identifier that still
// belongs to a recorded key (consumed or available).
func (r *bundleRecord) allocateID() int {
	for {
		id := r.NextID
		r.NextID++
		if r.NextID <= 0 {
			r.NextID = 1
		}
		if id > 0 && r.findKeyLocked(id) == nil {
			return id
		}
	}
}

// Publish registers one identity key, its signed prekey and an ordered group
// of one-time prekeys. One-time prekeys are numbered from one. Validation and
// the budget check happen before any state is written, so a rejected publish
// leaves the registry untouched.
func (b *X3dhPrekeyBundle) Publish(identityKey, signedPreKey, signature string, oneTime []string) error {
	if isBlankValue(identityKey) || isBlankValue(signedPreKey) || isBlankValue(signature) {
		return ErrInvalidRequest
	}
	for _, keyValue := range oneTime {
		if isBlankValue(keyValue) {
			return ErrInvalidRequest
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, exists := b.bundles[identityKey]; exists {
		return ErrBundleExists
	}
	if b.cfg.MaxOneTime > 0 && len(oneTime) > b.cfg.MaxOneTime {
		return ErrPrekeyBudget
	}

	rec := &bundleRecord{
		IdentityKey:  identityKey,
		SignedPreKey: signedPreKey,
		Signature:    signature,
		CreatedAt:    b.now,
		NextID:       len(oneTime) + 1,
		Keys:         make([]oneTimeKeyRecord, 0, len(oneTime)),
	}
	for index, keyValue := range oneTime {
		rec.Keys = append(rec.Keys, oneTimeKeyRecord{ID: index + 1, Value: keyValue})
	}

	b.bundles[identityKey] = rec
	b.stats.Bundles++
	return nil
}

// Refill appends one-time prekeys to a published bundle. New identifiers
// continue after the historical maximum, including consumed identifiers, so
// old numbers are never reissued. The whole batch is rejected when its
// resulting available count would exceed MaxOneTime.
func (b *X3dhPrekeyBundle) Refill(identityKey string, oneTime []string) error {
	for _, keyValue := range oneTime {
		if isBlankValue(keyValue) {
			return ErrInvalidRequest
		}
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	rec, exists := b.bundles[identityKey]
	if !exists {
		return ErrBundleNotFound
	}
	if b.cfg.MaxOneTime > 0 && rec.remainingLocked()+len(oneTime) > b.cfg.MaxOneTime {
		return ErrPrekeyBudget
	}

	for _, keyValue := range oneTime {
		id := rec.allocateID()
		rec.Keys = append(rec.Keys, oneTimeKeyRecord{ID: id, Value: keyValue})
	}
	return nil
}

// RotateSignedPrekey replaces the signed prekey and its signature. The
// identity's one-time prekeys and consumption records are untouched; claims
// and explicit consumes afterwards verify against the new pair only.
func (b *X3dhPrekeyBundle) RotateSignedPrekey(identityKey, signedPreKey, signature string) error {
	if isBlankValue(identityKey) || isBlankValue(signedPreKey) || isBlankValue(signature) {
		return ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	rec, exists := b.bundles[identityKey]
	if !exists {
		return ErrBundleNotFound
	}
	rec.SignedPreKey = signedPreKey
	rec.Signature = signature
	return nil
}

// Claim verifies the signed prekey and atomically consumes the smallest-numbered
// available one-time prekey. When none is left the returned bundle carries
// the signed prekey only and is counted as an exhausted claim.
func (b *X3dhPrekeyBundle) Claim(identityKey string) (PrekeyBundle, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	rec, exists := b.bundles[identityKey]
	if !exists {
		return PrekeyBundle{}, ErrBundleNotFound
	}
	if !b.verifyLocked(rec) {
		b.stats.FailedSignature++
		return PrekeyBundle{}, ErrBadSignature
	}

	b.stats.Claims++

	selected := -1
	for index := range rec.Keys {
		if !rec.Keys[index].Consumed {
			selected = index
			break
		}
	}

	if selected == -1 {
		b.stats.Exhausted++
		return PrekeyBundle{
			IdentityKey:  rec.IdentityKey,
			SignedPreKey: rec.SignedPreKey,
			Signature:    rec.Signature,
			Remaining:    0,
			CreatedAt:    rec.CreatedAt,
		}, nil
	}

	key := &rec.Keys[selected]
	key.Consumed = true
	b.stats.Consumed++

	return PrekeyBundle{
		IdentityKey:     rec.IdentityKey,
		SignedPreKey:    rec.SignedPreKey,
		Signature:       rec.Signature,
		OneTimePreKeyID: key.ID,
		OneTimePreKey:   key.Value,
		Remaining:       rec.remainingLocked(),
		CreatedAt:       rec.CreatedAt,
	}, nil
}

// Consume explicitly consumes one numbered one-time prekey. A successful
// consume records the identifier exactly once; replaying the same identifier
// reports ErrPrekeyConsumed without changing any state or counter.
func (b *X3dhPrekeyBundle) Consume(identityKey string, oneTimeID int) error {
	b.mu.Lock()
	defer b.mu.Unlock()

	rec, exists := b.bundles[identityKey]
	if !exists {
		return ErrBundleNotFound
	}
	if !b.verifyLocked(rec) {
		b.stats.FailedSignature++
		return ErrBadSignature
	}
	if oneTimeID <= 0 || oneTimeID > rec.highestIDLocked() {
		return ErrPrekeyNotFound
	}

	key := rec.findKeyLocked(oneTimeID)
	if key == nil {
		return ErrPrekeyNotFound
	}
	if key.Consumed {
		return ErrPrekeyConsumed
	}

	key.Consumed = true
	b.stats.Consumed++
	return nil
}

// Remaining reports how many one-time prekeys are still available. Unknown
// identities report zero.
func (b *X3dhPrekeyBundle) Remaining(identityKey string) int {
	b.mu.Lock()
	defer b.mu.Unlock()

	rec, exists := b.bundles[identityKey]
	if !exists {
		return 0
	}
	return rec.remainingLocked()
}

// IsConsumed reports whether the numbered one-time prekey was successfully
// consumed. Identifiers that were never published and unknown identities are
// reported as not consumed.
func (b *X3dhPrekeyBundle) IsConsumed(identityKey string, oneTimeID int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	rec, exists := b.bundles[identityKey]
	if !exists {
		return false
	}
	key := rec.findKeyLocked(oneTimeID)
	return key != nil && key.Consumed
}

// Stats reports published bundles, successful claims, consumed keys, failed
// signature checks and exhausted claims.
func (b *X3dhPrekeyBundle) Stats() PrekeyStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.stats
}

// Snapshot exports all bundles, every one-time prekey and its consumption
// record together with the counters, as a self-describing JSON payload.
func (b *X3dhPrekeyBundle) Snapshot() ([]byte, error) {
	b.mu.Lock()
	bundles := make([]bundleRecord, 0, len(b.bundles))
	for _, rec := range b.bundles {
		copy := *rec
		copy.Keys = append(make([]oneTimeKeyRecord, 0, len(rec.Keys)), rec.Keys...)
		bundles = append(bundles, copy)
	}
	stats := b.stats
	b.mu.Unlock()

	sort.Slice(bundles, func(i, j int) bool {
		return bundles[i].IdentityKey < bundles[j].IdentityKey
	})

	payload := snapshotDTO{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Stats:   stats,
		Bundles: bundles,
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole registry state from a snapshot. The payload is
// fully decoded and validated before live state is touched, so an empty or
// unrecognized snapshot returns ErrBadSnapshot and leaves the registry unchanged.
// The construction-time configuration (bound and verifier) and the injected
// clock are retained by the receiving registry.
func (b *X3dhPrekeyBundle) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotDTO
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if payload.Stats.Bundles < 0 || payload.Stats.Claims < 0 || payload.Stats.Consumed < 0 ||
		payload.Stats.FailedSignature < 0 || payload.Stats.Exhausted < 0 ||
		payload.Stats.Bundles != len(payload.Bundles) {
		return ErrBadSnapshot
	}

	restored := make(map[string]*bundleRecord, len(payload.Bundles))
	for index := range payload.Bundles {
		shard := payload.Bundles[index]
		if isBlankValue(shard.IdentityKey) || isBlankValue(shard.SignedPreKey) || isBlankValue(shard.Signature) {
			return ErrBadSnapshot
		}
		if _, duplicate := restored[shard.IdentityKey]; duplicate {
			return ErrBadSnapshot
		}

		keys := append(make([]oneTimeKeyRecord, 0, len(shard.Keys)), shard.Keys...)
		seenIDs := make(map[int]struct{}, len(keys))
		highestID := 0
		for keyIndex := range keys {
			key := keys[keyIndex]
			if key.ID <= 0 || isBlankValue(key.Value) {
				return ErrBadSnapshot
			}
			if _, duplicate := seenIDs[key.ID]; duplicate {
				return ErrBadSnapshot
			}
			seenIDs[key.ID] = struct{}{}
			if key.ID > highestID {
				highestID = key.ID
			}
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i].ID < keys[j].ID })

		// Always continue past the highest recorded number, including consumed
		// ones, so restore can never resurrect an old identifier.
		nextID := shard.NextID
		if nextID <= highestID {
			nextID = highestID + 1
		}

		restored[shard.IdentityKey] = &bundleRecord{
			IdentityKey:  shard.IdentityKey,
			SignedPreKey: shard.SignedPreKey,
			Signature:    shard.Signature,
			CreatedAt:    shard.CreatedAt,
			NextID:       nextID,
			Keys:         keys,
		}
	}

	b.mu.Lock()
	b.bundles = restored
	b.stats = payload.Stats
	b.mu.Unlock()
	return nil
}
