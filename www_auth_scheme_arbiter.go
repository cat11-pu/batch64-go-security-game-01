package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering authentication schemes and matching a
// presented credential against the selected scheme.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrSchemeExists       = errors.New("scheme already registered")
	ErrSchemeBudget       = errors.New("scheme budget exhausted")
	ErrSchemeUnregistered = errors.New("scheme is not registered")
	ErrSchemeMismatch     = errors.New("credential type does not match the selected scheme")
	ErrCredentialMissing  = errors.New("credential is missing")
	ErrCredentialInvalid  = errors.New("credential is invalid")
	ErrScopeDenied        = errors.New("granted scope does not cover the required scopes")
	ErrBadState           = errors.New("malformed scheme arbiter state")
)

// CredentialType is the kind of credential a scheme accepts.
type CredentialType string

// Credential kinds understood by the arbiter.
const (
	CredentialBearer      CredentialType = "bearer"
	CredentialDPoP        CredentialType = "dpop"
	CredentialCertificate CredentialType = "certificate"
)

// SchemeSpec is one registered authentication scheme together with its policy
// position, accepted credential type, scopes and challenge parameters.
type SchemeSpec struct {
	Name    string
	Order   int
	Accepts CredentialType
	Scopes  []string
	Params  map[string]string
}

// Credential is what the caller presents after choosing one scheme.
type Credential struct {
	Scheme string
	Type   CredentialType
	Value  string
	Scopes []string
	Valid  bool
}

// Challenge is one scheme challenge sent to the caller.
type Challenge struct {
	Scheme    string
	Params    map[string]string
	Scopes    []string
	ErrorCode string
}

// AuthDecision is the outcome of one authentication attempt. Failures still
// carry the complete challenge set and an error code.
type AuthDecision struct {
	Accepted   bool
	Scheme     string
	Granted    []string
	ErrorCode  string
	Challenges []Challenge
}

// ArbiterConfig carries the scopes every accepted credential must cover and
// the scheme budget.
type ArbiterConfig struct {
	RequiredScopes []string
	MaxSchemes     int
}

// ArbiterStats reports registered schemes and decision counters.
type ArbiterStats struct {
	Schemes    int
	Challenges int
	Accepted   int
	Rejected   int
}

// AuditEntry is one line of the audit trail kept by the arbiter.
type AuditEntry struct {
	Scheme    string
	ErrorCode string
	Accepted  bool
}

// WwwAuthSchemeArbiter owns the registered schemes, their policy order and the
// challenge set handed to callers.
type WwwAuthSchemeArbiter struct {
	cfg ArbiterConfig
	mu  sync.Mutex
}

// NewWwwAuthSchemeArbiter builds an empty arbiter with the given policy.
func NewWwwAuthSchemeArbiter(cfg ArbiterConfig) *WwwAuthSchemeArbiter {
	return &WwwAuthSchemeArbiter{cfg: cfg}
}

// Config returns the policy the arbiter was built with.
func (a *WwwAuthSchemeArbiter) Config() ArbiterConfig {
	return a.cfg
}

// RegisterScheme adds one scheme to the registry.
func (a *WwwAuthSchemeArbiter) RegisterScheme(spec SchemeSpec) error {
	return errNotImplemented
}

// Schemes returns the registered schemes in policy order.
func (a *WwwAuthSchemeArbiter) Schemes() []SchemeSpec {
	return nil
}

// Challenge returns the complete challenge set built from registered schemes.
func (a *WwwAuthSchemeArbiter) Challenge() []Challenge {
	return nil
}

// Authenticate matches one presented credential against the scheme it names.
func (a *WwwAuthSchemeArbiter) Authenticate(cred Credential) (AuthDecision, error) {
	return AuthDecision{}, errNotImplemented
}

// IntersectScopes returns the sorted intersection of two scope sets.
func (a *WwwAuthSchemeArbiter) IntersectScopes(left, right []string) []string {
	return nil
}

// Stats reports schemes and decision counters.
func (a *WwwAuthSchemeArbiter) Stats() ArbiterStats {
	return ArbiterStats{}
}

// Audit returns the audit trail of decisions.
func (a *WwwAuthSchemeArbiter) Audit() []AuditEntry {
	return nil
}

// Snapshot serialises the registered schemes, policy and counters.
func (a *WwwAuthSchemeArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the registered schemes, policy and counters.
func (a *WwwAuthSchemeArbiter) Restore(data []byte) error {
	return errNotImplemented
}
