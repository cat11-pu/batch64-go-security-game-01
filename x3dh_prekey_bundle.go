package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// X3dhPrekeyBundle owns published identity keys, signed prekeys and the
// one-time prekeys that may be consumed at most once.
type X3dhPrekeyBundle struct {
	cfg PrekeyConfig
	now time.Time
	mu  sync.Mutex
}

// NewX3dhPrekeyBundle builds an empty registry with the given bounds.
func NewX3dhPrekeyBundle(cfg PrekeyConfig) *X3dhPrekeyBundle {
	return &X3dhPrekeyBundle{cfg: cfg}
}

// Config returns the bounds and verification function the registry was built
// with.
func (b *X3dhPrekeyBundle) Config() PrekeyConfig {
	return b.cfg
}

// SetNow moves the module clock recorded on claimed bundles.
func (b *X3dhPrekeyBundle) SetNow(now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.now = now
}

// Publish registers one identity key, its signed prekey and an ordered group
// of one-time prekeys. One-time prekeys are numbered from one.
func (b *X3dhPrekeyBundle) Publish(identityKey, signedPreKey, signature string, oneTime []string) error {
	return errNotImplemented
}

// Refill appends one-time prekeys to a published bundle without reusing the
// identifier of any key that is still available.
func (b *X3dhPrekeyBundle) Refill(identityKey string, oneTime []string) error {
	return errNotImplemented
}

// RotateSignedPrekey replaces the signed prekey and its signature.
func (b *X3dhPrekeyBundle) RotateSignedPrekey(identityKey, signedPreKey, signature string) error {
	return errNotImplemented
}

// Claim verifies the signed prekey and atomically consumes one available
// one-time prekey. When none is left the bundle is returned without one.
func (b *X3dhPrekeyBundle) Claim(identityKey string) (PrekeyBundle, error) {
	return PrekeyBundle{}, errNotImplemented
}

// Consume explicitly consumes one numbered one-time prekey.
func (b *X3dhPrekeyBundle) Consume(identityKey string, oneTimeID int) error {
	return errNotImplemented
}

// Remaining reports how many one-time prekeys are still available.
func (b *X3dhPrekeyBundle) Remaining(identityKey string) int {
	return 0
}

// IsConsumed reports whether one numbered one-time prekey was consumed.
func (b *X3dhPrekeyBundle) IsConsumed(identityKey string, oneTimeID int) bool {
	return false
}

// Stats reports published bundles, claims, consumed keys, failed signature
// checks and claims that found the bundle exhausted.
func (b *X3dhPrekeyBundle) Stats() PrekeyStats {
	return PrekeyStats{}
}

// Snapshot exports bundles, one-time prekeys and consumption records.
func (b *X3dhPrekeyBundle) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (b *X3dhPrekeyBundle) Restore(data []byte) error {
	return errNotImplemented
}
