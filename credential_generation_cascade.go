package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while issuing credentials, rotating generations, binding
// sessions and revoking one generation.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrCredentialExists   = errors.New("credential already exists")
	ErrCredentialNotFound = errors.New("credential not found")
	ErrGenerationNotFound = errors.New("generation not found")
	ErrGenerationRevoked  = errors.New("generation revoked")
	ErrGenerationExpired  = errors.New("generation expired")
	ErrGenerationClosed   = errors.New("generation closed for new sessions")
	ErrGenerationActive   = errors.New("generation still active")
	ErrGenerationBudget   = errors.New("generation budget exhausted")
	ErrBadSnapshot        = errors.New("malformed cascade snapshot")
)

// CascadeConfig carries the overlap window kept for a retired generation and
// the bound on active plus overlapping generations of one credential. A
// non-positive value means no bound.
type CascadeConfig struct {
	OverlapWindow  time.Duration
	MaxGenerations int
}

// Generation is one generation of one credential.
type Generation struct {
	CredentialID string
	Number       int
	State        string
	CreatedAt    time.Time
	OverlapUntil time.Time
}

// SessionBinding records the generation a session was authenticated against.
type SessionBinding struct {
	SessionID    string
	CredentialID string
	Generation   int
	BoundAt      time.Time
	Active       bool
}

// CascadeStats reports the current credential generation occupancy.
type CascadeStats struct {
	Credentials        int
	ActiveGenerations  int
	OverlapGenerations int
	RevokedGenerations int
	ActiveSessions     int
	RevokedSessions    int
}

// CredentialGenerationCascade owns credential generations and the sessions
// bound to each generation.
type CredentialGenerationCascade struct {
	cfg CascadeConfig
	now time.Time
	mu  sync.Mutex
}

// NewCredentialGenerationCascade builds an empty cascade with the given
// overlap window and generation bound.
func NewCredentialGenerationCascade(cfg CascadeConfig) *CredentialGenerationCascade {
	return &CredentialGenerationCascade{cfg: cfg}
}

// Config returns the limits the cascade was built with.
func (c *CredentialGenerationCascade) Config() CascadeConfig {
	return c.cfg
}

// SetNow moves the module clock used for overlap deadlines and binding times.
func (c *CredentialGenerationCascade) SetNow(now time.Time) {
	c.now = now
}

// IssueCredential signs the first generation of a credential.
func (c *CredentialGenerationCascade) IssueCredential(credentialID string) (Generation, error) {
	return Generation{}, errNotImplemented
}

// Rotate turns the current active generation into an overlapping generation
// and signs the next generation.
func (c *CredentialGenerationCascade) Rotate(credentialID string) (Generation, error) {
	return Generation{}, errNotImplemented
}

// Retire closes an overlapping generation before its overlap deadline.
func (c *CredentialGenerationCascade) Retire(credentialID string, generation int) error {
	return errNotImplemented
}

// Authenticate binds a session to one generation, or refreshes the binding of
// a session that already uses that generation.
func (c *CredentialGenerationCascade) Authenticate(credentialID string, generation int, sessionID string) (SessionBinding, error) {
	return SessionBinding{}, errNotImplemented
}

// Revoke revokes one generation, tombstones it and invalidates only the
// sessions bound to it.
func (c *CredentialGenerationCascade) Revoke(credentialID string, generation int) (int, error) {
	return 0, errNotImplemented
}

// SessionState returns the binding of one session.
func (c *CredentialGenerationCascade) SessionState(sessionID string) (SessionBinding, bool) {
	return SessionBinding{}, false
}

// GenerationState returns one generation of one credential.
func (c *CredentialGenerationCascade) GenerationState(credentialID string, generation int) (Generation, bool) {
	return Generation{}, false
}

// Tombstones returns the revoked generation numbers of one credential in
// ascending order.
func (c *CredentialGenerationCascade) Tombstones(credentialID string) []int {
	return nil
}

// Stats reports credentials, generations, sessions and tombstones.
func (c *CredentialGenerationCascade) Stats() CascadeStats {
	return CascadeStats{}
}

// Snapshot exports generations, tombstones and session bindings.
func (c *CredentialGenerationCascade) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole cascade state from a snapshot.
func (c *CredentialGenerationCascade) Restore(data []byte) error {
	return errNotImplemented
}
