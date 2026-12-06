package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering services and principals and while
// arbitrating name identifier policies.
var (
	ErrInvalidRequest           = errors.New("invalid request")
	ErrServiceExists            = errors.New("service already registered")
	ErrServiceUnknown           = errors.New("service unknown")
	ErrPrincipalExists          = errors.New("principal already registered")
	ErrPrincipalUnknown         = errors.New("principal unknown")
	ErrFormatUnsupported        = errors.New("name identifier format unsupported")
	ErrCreationForbidden        = errors.New("identifier creation forbidden")
	ErrIdentifierFormatMismatch = errors.New("existing identifier uses another format")
	ErrIdentifierNotFound       = errors.New("name identifier not found")
	ErrBadSnapshot              = errors.New("malformed name id snapshot")
)

// NameIdPolicyConfig carries the format used when a request leaves the format
// unspecified.
type NameIdPolicyConfig struct {
	DefaultFormat string
}

// NameIdPolicy is one request for a name identifier.
type NameIdPolicy struct {
	Format          string
	AllowCreate     bool
	SPNameQualifier string
}

// NameIdentifier is one identifier issued to a principal for one service.
type NameIdentifier struct {
	PrincipalID     string
	ServiceID       string
	Format          string
	Value           string
	SPNameQualifier string
	Generation      int
	IssuedAt        time.Time
}

// NameIdStats reports arbiter occupancy.
type NameIdStats struct {
	Services    int
	Principals  int
	Identifiers int
	Revoked     int
}

// NameIdPolicyArbiter owns service format sets, principals and the identifiers
// issued per service and principal.
type NameIdPolicyArbiter struct {
	cfg NameIdPolicyConfig
	now time.Time
	mu  sync.Mutex
}

// NewNameIdPolicyArbiter builds an empty arbiter with the given default format.
func NewNameIdPolicyArbiter(cfg NameIdPolicyConfig) *NameIdPolicyArbiter {
	return &NameIdPolicyArbiter{cfg: cfg}
}

// Config returns the default format the arbiter was built with.
func (a *NameIdPolicyArbiter) Config() NameIdPolicyConfig {
	return a.cfg
}

// SetNow moves the module clock used for identifier issuance records.
func (a *NameIdPolicyArbiter) SetNow(now time.Time) {
	a.now = now
}

// RegisterService records one service and the formats it accepts.
func (a *NameIdPolicyArbiter) RegisterService(serviceID string, formats []string) error {
	return errNotImplemented
}

// RegisterPrincipal records one principal.
func (a *NameIdPolicyArbiter) RegisterPrincipal(principalID string) error {
	return errNotImplemented
}

// RequestIdentifier resolves the policy of one request and returns the
// existing identifier or creates a new one.
func (a *NameIdPolicyArbiter) RequestIdentifier(serviceID, principalID string, policy NameIdPolicy) (NameIdentifier, error) {
	return NameIdentifier{}, errNotImplemented
}

// Lookup returns the current identifier of a principal for one service.
func (a *NameIdPolicyArbiter) Lookup(serviceID, principalID string) (NameIdentifier, bool) {
	return NameIdentifier{}, false
}

// RevokeIdentifier removes the identifier of a principal for one service.
func (a *NameIdPolicyArbiter) RevokeIdentifier(serviceID, principalID string) error {
	return errNotImplemented
}

// Stats reports services, principals, active identifiers and revocations.
func (a *NameIdPolicyArbiter) Stats() NameIdStats {
	return NameIdStats{}
}

// Snapshot exports services, principals, identifiers, generations and the
// issuance counter.
func (a *NameIdPolicyArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *NameIdPolicyArbiter) Restore(data []byte) error {
	return errNotImplemented
}
