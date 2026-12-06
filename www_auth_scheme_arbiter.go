package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

// snapshotMarker identifies payloads produced by Snapshot so that unrelated
// JSON (or plain text) cannot be accepted by Restore.
const snapshotMarker = "www-auth-scheme-arbiter/v1"

// persistedState is the on-the-wire representation of an arbiter.
type persistedState struct {
	Format         string        `json:"format"`
	Config         ArbiterConfig `json:"config"`
	Schemes        []SchemeSpec  `json:"schemes"`
	ChallengeCalls int           `json:"challenge_calls"`
	Accepted       int           `json:"accepted"`
	Rejected       int           `json:"rejected"`
	Audit          []AuditEntry  `json:"audit"`
}

// WwwAuthSchemeArbiter owns the registered schemes, their policy order and the
// challenge set handed to callers.
type WwwAuthSchemeArbiter struct {
	cfg            ArbiterConfig
	schemes        []SchemeSpec
	challengeCalls int
	accepted       int
	rejected       int
	audit          []AuditEntry
	mu             sync.Mutex
}

// NewWwwAuthSchemeArbiter builds an empty arbiter with the given policy.
func NewWwwAuthSchemeArbiter(cfg ArbiterConfig) *WwwAuthSchemeArbiter {
	return &WwwAuthSchemeArbiter{
		cfg: ArbiterConfig{
			RequiredScopes: cloneStrings(cfg.RequiredScopes),
			MaxSchemes:     cfg.MaxSchemes,
		},
	}
}

// Config returns the policy the arbiter was built with.
func (a *WwwAuthSchemeArbiter) Config() ArbiterConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ArbiterConfig{
		RequiredScopes: cloneStrings(a.cfg.RequiredScopes),
		MaxSchemes:     a.cfg.MaxSchemes,
	}
}

// RegisterScheme adds one scheme to the registry.
func (a *WwwAuthSchemeArbiter) RegisterScheme(spec SchemeSpec) error {
	if strings.TrimSpace(spec.Name) == "" || !knownCredentialType(spec.Accepts) {
		return ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, registered := range a.schemes {
		if registered.Name == spec.Name {
			return ErrSchemeExists
		}
	}
	if a.cfg.MaxSchemes > 0 && len(a.schemes) >= a.cfg.MaxSchemes {
		return ErrSchemeBudget
	}
	a.schemes = append(a.schemes, cloneSpec(spec))
	return nil
}

// Schemes returns the registered schemes in policy order.
func (a *WwwAuthSchemeArbiter) Schemes() []SchemeSpec {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.orderedSchemesLocked()
}

// Challenge returns the complete challenge set built from registered schemes.
func (a *WwwAuthSchemeArbiter) Challenge() []Challenge {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.challengeCalls++
	return a.buildChallengesLocked()
}

// Authenticate matches one presented credential against the scheme it names.
func (a *WwwAuthSchemeArbiter) Authenticate(cred Credential) (AuthDecision, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	reject := func(errorCode string, err error) (AuthDecision, error) {
		a.rejected++
		a.audit = append(a.audit, AuditEntry{
			Scheme:    cred.Scheme,
			ErrorCode: errorCode,
			Accepted:  false,
		})
		return AuthDecision{
			Accepted:   false,
			Scheme:     cred.Scheme,
			ErrorCode:  errorCode,
			Challenges: a.buildChallengesLocked(),
		}, err
	}

	if strings.TrimSpace(cred.Scheme) == "" {
		return reject("", ErrInvalidRequest)
	}
	spec, ok := a.findSchemeLocked(cred.Scheme)
	if !ok {
		return reject("", ErrSchemeUnregistered)
	}
	if cred.Type != spec.Accepts {
		return reject("invalid_scheme", ErrSchemeMismatch)
	}

	granted := a.IntersectScopes(spec.Scopes, cred.Scopes)
	if !coversScopes(granted, a.cfg.RequiredScopes) {
		return reject("", ErrScopeDenied)
	}
	if cred.Value == "" {
		return reject("credential_required", ErrCredentialMissing)
	}
	if !cred.Valid {
		return reject("credential_invalid", ErrCredentialInvalid)
	}

	a.accepted++
	a.audit = append(a.audit, AuditEntry{
		Scheme:   spec.Name,
		Accepted: true,
	})
	return AuthDecision{
		Accepted:   true,
		Scheme:     spec.Name,
		Granted:    cloneStrings(granted),
		Challenges: a.buildChallengesLocked(),
	}, nil
}

// IntersectScopes returns the sorted intersection of two scope sets.
func (a *WwwAuthSchemeArbiter) IntersectScopes(left, right []string) []string {
	if len(left) == 0 || len(right) == 0 {
		return []string{}
	}
	rightSet := make(map[string]struct{}, len(right))
	for _, scope := range right {
		rightSet[scope] = struct{}{}
	}
	seen := make(map[string]struct{})
	out := make([]string, 0)
	for _, scope := range left {
		if _, ok := rightSet[scope]; !ok {
			continue
		}
		if _, dup := seen[scope]; dup {
			continue
		}
		seen[scope] = struct{}{}
		out = append(out, scope)
	}
	sort.Strings(out)
	return out
}

// Stats reports schemes and decision counters.
func (a *WwwAuthSchemeArbiter) Stats() ArbiterStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return ArbiterStats{
		Schemes:    len(a.schemes),
		Challenges: a.challengeCalls,
		Accepted:   a.accepted,
		Rejected:   a.rejected,
	}
}

// Audit returns the audit trail of decisions.
func (a *WwwAuthSchemeArbiter) Audit() []AuditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]AuditEntry(nil), a.audit...)
}

// Snapshot serialises the registered schemes, policy and counters.
func (a *WwwAuthSchemeArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	state := persistedState{
		Format: snapshotMarker,
		Config: ArbiterConfig{
			RequiredScopes: cloneStrings(a.cfg.RequiredScopes),
			MaxSchemes:     a.cfg.MaxSchemes,
		},
		Schemes:        make([]SchemeSpec, len(a.schemes)),
		ChallengeCalls: a.challengeCalls,
		Accepted:       a.accepted,
		Rejected:       a.rejected,
		Audit:          append([]AuditEntry(nil), a.audit...),
	}
	for i, spec := range a.schemes {
		state.Schemes[i] = cloneSpec(spec)
	}
	data, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the registered schemes, policy and counters.
func (a *WwwAuthSchemeArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadState
	}
	var state persistedState
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadState
	}
	if state.Format != snapshotMarker {
		return ErrBadState
	}
	restoredSchemes := make([]SchemeSpec, 0, len(state.Schemes))
	knownNames := make(map[string]struct{}, len(state.Schemes))
	for _, spec := range state.Schemes {
		if strings.TrimSpace(spec.Name) == "" || !knownCredentialType(spec.Accepts) {
			return ErrBadState
		}
		if _, dup := knownNames[spec.Name]; dup {
			return ErrBadState
		}
		knownNames[spec.Name] = struct{}{}
		restoredSchemes = append(restoredSchemes, cloneSpec(spec))
	}
	restoredAudit := append([]AuditEntry(nil), state.Audit...)

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = ArbiterConfig{
		RequiredScopes: cloneStrings(state.Config.RequiredScopes),
		MaxSchemes:     state.Config.MaxSchemes,
	}
	a.schemes = restoredSchemes
	// A restored arbiter counts its own explicit Challenge() calls from zero;
	// the accepted/rejected counters and audit trail are carried over.
	a.challengeCalls = 0
	a.accepted = state.Accepted
	a.rejected = state.Rejected
	a.audit = restoredAudit
	return nil
}

func knownCredentialType(credentialType CredentialType) bool {
	switch credentialType {
	case CredentialBearer, CredentialDPoP, CredentialCertificate:
		return true
	default:
		return false
	}
}

func cloneStrings(values []string) []string {
	if values == nil {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneParams(params map[string]string) map[string]string {
	if params == nil {
		return nil
	}
	cloned := make(map[string]string, len(params))
	for key, value := range params {
		cloned[key] = value
	}
	return cloned
}

func cloneSpec(spec SchemeSpec) SchemeSpec {
	return SchemeSpec{
		Name:    spec.Name,
		Order:   spec.Order,
		Accepts: spec.Accepts,
		Scopes:  cloneStrings(spec.Scopes),
		Params:  cloneParams(spec.Params),
	}
}

func (a *WwwAuthSchemeArbiter) findSchemeLocked(name string) (SchemeSpec, bool) {
	for _, spec := range a.schemes {
		if spec.Name == name {
			return spec, true
		}
	}
	return SchemeSpec{}, false
}

func (a *WwwAuthSchemeArbiter) orderedSchemesLocked() []SchemeSpec {
	ordered := make([]SchemeSpec, len(a.schemes))
	for i, spec := range a.schemes {
		ordered[i] = cloneSpec(spec)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].Order != ordered[j].Order {
			return ordered[i].Order < ordered[j].Order
		}
		return ordered[i].Name < ordered[j].Name
	})
	return ordered
}

func (a *WwwAuthSchemeArbiter) buildChallengesLocked() []Challenge {
	ordered := a.orderedSchemesLocked()
	challenges := make([]Challenge, 0, len(ordered))
	for _, spec := range ordered {
		challenges = append(challenges, Challenge{
			Scheme:    spec.Name,
			Params:    cloneParams(spec.Params),
			Scopes:    cloneStrings(spec.Scopes),
			ErrorCode: "",
		})
	}
	return challenges
}

func coversScopes(granted, required []string) bool {
	grantedSet := make(map[string]struct{}, len(granted))
	for _, scope := range granted {
		grantedSet[scope] = struct{}{}
	}
	for _, scope := range required {
		if _, ok := grantedSet[scope]; !ok {
			return false
		}
	}
	return true
}
