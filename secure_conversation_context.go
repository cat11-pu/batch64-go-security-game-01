package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// SecureConversationContext owns conversation contexts, their instance
// counters and their derived message keys.
type SecureConversationContext struct {
	cfg ConversationConfig
	now time.Time
	mu  sync.Mutex
}

// NewSecureConversationContext builds an empty conversation store with the
// given lifetimes.
func NewSecureConversationContext(cfg ConversationConfig) *SecureConversationContext {
	return &SecureConversationContext{cfg: cfg}
}

// Config returns the lifetimes the store was built with.
func (s *SecureConversationContext) Config() ConversationConfig {
	return s.cfg
}

// SetNow moves the module clock used for expiry and renewal checks.
func (s *SecureConversationContext) SetNow(now time.Time) {
	s.now = now
}

// Establish creates one secure conversation context between two peers.
func (s *SecureConversationContext) Establish(contextID, initiator, receiver string) (ConversationContext, error) {
	return ConversationContext{}, errNotImplemented
}

// ContextState returns one conversation context.
func (s *SecureConversationContext) ContextState(contextID string) (ConversationContext, bool) {
	return ConversationContext{}, false
}

// Derive derives the message key for one instance and advances the context
// instance counter.
func (s *SecureConversationContext) Derive(contextID string, instance uint64) (MessageKey, error) {
	return MessageKey{}, errNotImplemented
}

// Renew extends the expiry of one conversation context.
func (s *SecureConversationContext) Renew(contextID string, until time.Time) (ConversationContext, error) {
	return ConversationContext{}, errNotImplemented
}

// Cancel makes every instance of one conversation context unusable.
func (s *SecureConversationContext) Cancel(contextID string) error {
	return errNotImplemented
}

// Peers returns the two peers of one conversation context.
func (s *SecureConversationContext) Peers(contextID string) ([2]string, bool) {
	return [2]string{}, false
}

// Expiry returns the expiry time of one conversation context.
func (s *SecureConversationContext) Expiry(contextID string) (time.Time, bool) {
	return time.Time{}, false
}

// Stats reports contexts, states and derived messages.
func (s *SecureConversationContext) Stats() ConversationStats {
	return ConversationStats{}
}

// Snapshot exports every conversation context and its instance counter.
func (s *SecureConversationContext) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole conversation state from a snapshot.
func (s *SecureConversationContext) Restore(data []byte) error {
	return errNotImplemented
}
