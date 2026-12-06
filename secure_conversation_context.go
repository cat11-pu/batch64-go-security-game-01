package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// Errors reported while establishing, renewing and cancelling a secure
// conversation context.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInvalidConfig      = errors.New("invalid conversation config")
	ErrContextExists      = errors.New("conversation context already exists")
	ErrContextNotFound    = errors.New("conversation context not found")
	ErrContextExpired     = errors.New("conversation context expired")
	ErrContextCancelled   = errors.New("conversation context cancelled")
	ErrInvalidInstance    = errors.New("invalid instance number")
	ErrInstanceReused     = errors.New("instance number already used")
	ErrRenewalNotExtended = errors.New("renewal does not extend expiry")
	ErrRenewalBeyondMax   = errors.New("renewal beyond maximum lifetime")
	ErrBadSnapshot        = errors.New("malformed conversation snapshot")
)

// Lifecycle states of a conversation context.
const (
	StateActive    = "active"
	StateExpired   = "expired"
	StateCancelled = "cancelled"
)

// snapshotVersion identifies the snapshot payload format produced by this
// package. Unknown versions are rejected by Restore.
const snapshotVersion = "secure-conversation-context/v1"

// ConversationConfig carries the default lifetime and the maximum lifetime of
// one conversation context.
type ConversationConfig struct {
	DefaultLifetime time.Duration
	MaxLifetime     time.Duration
}

// ConversationContext is one established secure conversation.
type ConversationContext struct {
	ContextID     string
	Initiator     string
	Receiver      string
	Instance      uint64
	EstablishedAt time.Time
	ExpiresAt     time.Time
	State         string
	Messages      int
}

// MessageKey is the key derived for one message instance.
type MessageKey struct {
	ContextID string
	Instance  uint64
	Key       string
	DerivedAt time.Time
}

// ConversationStats reports the state of all conversation contexts.
type ConversationStats struct {
	Contexts  int
	Active    int
	Expired   int
	Cancelled int
	Messages  int
}

// conversationRecord is the internal, mutex-protected representation of one
// conversation context.
type conversationRecord struct {
	ContextID     string    `json:"context_id"`
	Initiator     string    `json:"initiator"`
	Receiver      string    `json:"receiver"`
	Instance      uint64    `json:"instance"`
	EstablishedAt time.Time `json:"established_at"`
	ExpiresAt     time.Time `json:"expires_at"`
	State         string    `json:"state"`
	Messages      int       `json:"messages"`
}

// snapshotPayload is the on-the-wire representation used by Snapshot/Restore.
type snapshotPayload struct {
	Version    string               `json:"version"`
	Contexts   []conversationRecord `json:"contexts"`
	ExportedAt time.Time            `json:"exported_at"`
}

// SecureConversationContext owns conversation contexts, their instance
// counters and their derived message keys.
type SecureConversationContext struct {
	cfg      ConversationConfig
	now      time.Time
	mu       sync.Mutex
	contexts map[string]*conversationRecord
}

// NewSecureConversationContext builds an empty conversation store with the
// given lifetimes.
func NewSecureConversationContext(cfg ConversationConfig) *SecureConversationContext {
	return &SecureConversationContext{
		cfg:      cfg,
		contexts: make(map[string]*conversationRecord),
	}
}

// Config returns the lifetimes the store was built with.
func (s *SecureConversationContext) Config() ConversationConfig {
	return s.cfg
}

// SetNow moves the module clock used for expiry and renewal checks.
func (s *SecureConversationContext) SetNow(now time.Time) {
	s.mu.Lock()
	s.now = now
	s.mu.Unlock()
}

// currentNow returns the module clock, falling back to wall-clock time when
// the clock has never been moved with SetNow.
func (s *SecureConversationContext) currentNow() time.Time {
	if s.now.IsZero() {
		return time.Now()
	}
	return s.now
}

// refreshExpiryLocked transitions an active context to the expired state once
// the current clock reaches its expiry. Expiry is permanent: renewed contexts
// never fall back into an expired record here, and cancelled contexts keep
// their cancelled state. The caller must hold s.mu.
func (s *SecureConversationContext) refreshExpiryLocked(record *conversationRecord) {
	if record.State == StateActive && !s.currentNow().Before(record.ExpiresAt) {
		record.State = StateExpired
	}
}

// snapshotLocked returns a value copy of a record so callers can release the
// lock without exposing the mutable internal state. The caller must hold s.mu.
func snapshotLocked(record *conversationRecord) ConversationContext {
	return ConversationContext{
		ContextID:     record.ContextID,
		Initiator:     record.Initiator,
		Receiver:      record.Receiver,
		Instance:      record.Instance,
		EstablishedAt: record.EstablishedAt,
		ExpiresAt:     record.ExpiresAt,
		State:         record.State,
		Messages:      record.Messages,
	}
}

// Establish creates one secure conversation context between two peers.
func (s *SecureConversationContext) Establish(contextID, initiator, receiver string) (ConversationContext, error) {
	if strings.TrimSpace(contextID) == "" || strings.TrimSpace(initiator) == "" ||
		strings.TrimSpace(receiver) == "" || initiator == receiver {
		return ConversationContext{}, ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.cfg.DefaultLifetime <= 0 || s.cfg.MaxLifetime < s.cfg.DefaultLifetime {
		return ConversationContext{}, ErrInvalidConfig
	}
	if _, exists := s.contexts[contextID]; exists {
		return ConversationContext{}, ErrContextExists
	}

	now := s.currentNow()
	record := &conversationRecord{
		ContextID:     contextID,
		Initiator:     initiator,
		Receiver:      receiver,
		Instance:      0,
		EstablishedAt: now,
		ExpiresAt:     now.Add(s.cfg.DefaultLifetime),
		State:         StateActive,
		Messages:      0,
	}
	s.contexts[contextID] = record
	return snapshotLocked(record), nil
}

// ContextState returns one conversation context. Active contexts whose expiry
// has been reached are reported as expired.
func (s *SecureConversationContext) ContextState(contextID string) (ConversationContext, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.contexts[contextID]
	if !ok {
		return ConversationContext{}, false
	}
	s.refreshExpiryLocked(record)
	return snapshotLocked(record), true
}

// deriveKey binds the context identifier, both peers and the instance number
// into one deterministic key. Identical inputs always produce the same key,
// while different instances (or contexts, or peers) cannot collide.
func deriveKey(record *conversationRecord, instance uint64) string {
	mac := hmac.New(sha256.New, []byte("secure-conversation-context/message-key/v1"))
	mac.Write([]byte(record.ContextID))
	mac.Write([]byte{0})
	mac.Write([]byte(record.Initiator))
	mac.Write([]byte{0})
	mac.Write([]byte(record.Receiver))
	mac.Write([]byte{0})
	var instanceBytes [8]byte
	for i := 0; i < 8; i++ {
		instanceBytes[i] = byte(instance >> (56 - 8*i))
	}
	mac.Write(instanceBytes[:])
	return hex.EncodeToString(mac.Sum(nil))
}

// Derive derives the message key for one instance and advances the context
// instance counter. Instance numbers must be strictly increasing; zero,
// reused and rolled-back instances fail closed.
func (s *SecureConversationContext) Derive(contextID string, instance uint64) (MessageKey, error) {
	if strings.TrimSpace(contextID) == "" {
		return MessageKey{}, ErrInvalidRequest
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.contexts[contextID]
	if !ok {
		return MessageKey{}, ErrContextNotFound
	}
	s.refreshExpiryLocked(record)

	switch record.State {
	case StateCancelled:
		return MessageKey{}, ErrContextCancelled
	case StateExpired:
		return MessageKey{}, ErrContextExpired
	}

	if instance == 0 {
		return MessageKey{}, ErrInvalidInstance
	}
	if instance <= record.Instance {
		return MessageKey{}, ErrInstanceReused
	}

	key := deriveKey(record, instance)
	record.Instance = instance
	record.Messages++
	return MessageKey{
		ContextID: record.ContextID,
		Instance:  instance,
		Key:       key,
		DerivedAt: s.currentNow(),
	}, nil
}

// Renew extends the expiry of one conversation context. It never resets the
// instance counter and never changes the context identifier or peers. The new
// expiry must extend the current one and stay inside the MaxLifetime budget
// measured from establishment.
func (s *SecureConversationContext) Renew(contextID string, until time.Time) (ConversationContext, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	record, ok := s.contexts[contextID]
	if !ok {
		return ConversationContext{}, ErrContextNotFound
	}
	s.refreshExpiryLocked(record)

	switch record.State {
	case StateCancelled:
		return ConversationContext{}, ErrContextCancelled
	case StateExpired:
		return ConversationContext{}, ErrContextExpired
	}

	if !until.After(record.ExpiresAt) {
		return ConversationContext{}, ErrRenewalNotExtended
	}
	maxExpiry := record.EstablishedAt.Add(s.cfg.MaxLifetime)
	if until.After(maxExpiry) {
		return ConversationContext{}, ErrRenewalBeyondMax
	}

	record.ExpiresAt = until
	return snapshotLocked(record), nil
}

// Cancel makes every instance of one conversation context unusable. Cancelling
// an already cancelled context is idempotent and returns nil.
func (s *SecureConversationContext) Cancel(contextID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.contexts[contextID]
	if !ok {
		return ErrContextNotFound
	}
	record.State = StateCancelled
	return nil
}

// Peers returns the two peers of one conversation context.
func (s *SecureConversationContext) Peers(contextID string) ([2]string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.contexts[contextID]
	if !ok {
		return [2]string{}, false
	}
	return [2]string{record.Initiator, record.Receiver}, true
}

// Expiry returns the expiry time of one conversation context.
func (s *SecureConversationContext) Expiry(contextID string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	record, ok := s.contexts[contextID]
	if !ok {
		return time.Time{}, false
	}
	return record.ExpiresAt, true
}

// Stats reports contexts, states and derived messages.
func (s *SecureConversationContext) Stats() ConversationStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	stats := ConversationStats{Contexts: len(s.contexts)}
	for _, record := range s.contexts {
		s.refreshExpiryLocked(record)
		switch record.State {
		case StateActive:
			stats.Active++
		case StateExpired:
			stats.Expired++
		case StateCancelled:
			stats.Cancelled++
		}
		stats.Messages += record.Messages
	}
	return stats
}

// Snapshot exports every conversation context and its instance counter so that
// instance numbers, expiry and state round-trip through Restore.
func (s *SecureConversationContext) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	records := make([]conversationRecord, 0, len(s.contexts))
	for _, record := range s.contexts {
		s.refreshExpiryLocked(record)
		records = append(records, *record)
	}
	payload := snapshotPayload{
		Version:    snapshotVersion,
		Contexts:   records,
		ExportedAt: s.currentNow(),
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole conversation state from a snapshot. Empty or
// unrecognised payloads return ErrBadSnapshot and leave the existing state
// untouched.
func (s *SecureConversationContext) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	restored := make(map[string]*conversationRecord, len(payload.Contexts))
	for i := range payload.Contexts {
		record := payload.Contexts[i]
		if strings.TrimSpace(record.ContextID) == "" ||
			strings.TrimSpace(record.Initiator) == "" ||
			strings.TrimSpace(record.Receiver) == "" ||
			record.Initiator == record.Receiver ||
			record.EstablishedAt.IsZero() ||
			record.ExpiresAt.IsZero() ||
			record.Messages < 0 {
			return ErrBadSnapshot
		}
		switch record.State {
		case StateActive, StateExpired, StateCancelled:
		default:
			return ErrBadSnapshot
		}
		if _, duplicate := restored[record.ContextID]; duplicate {
			return ErrBadSnapshot
		}
		copyRecord := record
		restored[record.ContextID] = &copyRecord
	}

	s.mu.Lock()
	s.contexts = restored
	s.mu.Unlock()
	return nil
}
