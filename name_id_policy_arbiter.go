package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const (
	snapshotFormat  = "gsb-batch64-go-safety-auth-02"
	snapshotVersion = 1
)

// bindingKey identifies the single active identifier of one principal at one
// service.
type bindingKey struct {
	serviceID   string
	principalID string
}

// snapshotIdentifier is the portable record of one active identifier.
type snapshotIdentifier struct {
	PrincipalID     string    `json:"principal_id"`
	ServiceID       string    `json:"service_id"`
	Format          string    `json:"format"`
	Value           string    `json:"value"`
	SPNameQualifier string    `json:"sp_name_qualifier"`
	Generation      int       `json:"generation"`
	IssuedAt        time.Time `json:"issued_at"`
}

// snapshotGeneration records the latest generation assigned to one binding so
// that a re-created identifier keeps incrementing instead of restarting.
type snapshotGeneration struct {
	ServiceID   string `json:"service_id"`
	PrincipalID string `json:"principal_id"`
	Generation  int    `json:"generation"`
}

// snapshotPayload is the versioned, self-describing arbiter state envelope.
type snapshotPayload struct {
	Format      string               `json:"format"`
	Version     int                  `json:"version"`
	Config      NameIdPolicyConfig   `json:"config"`
	Services    map[string][]string  `json:"services"`
	Principals  []string             `json:"principals"`
	Identifiers []snapshotIdentifier `json:"identifiers"`
	Generations []snapshotGeneration `json:"generations"`
	Seq         int                  `json:"seq"`
	Revoked     int                  `json:"revoked"`
	UsedValues  []string             `json:"used_values"`
}

// NameIdPolicyArbiter owns service format sets, principals and the identifiers
// issued per service and principal. Every state transition is serialized by
// mu so that concurrent requests for one binding produce exactly one
// identifier.
type NameIdPolicyArbiter struct {
	cfg NameIdPolicyConfig
	now time.Time
	mu  sync.Mutex

	services    map[string]map[string]struct{}
	principals  map[string]struct{}
	identifiers map[bindingKey]NameIdentifier
	generations map[bindingKey]int
	seq         int
	revoked     int
	usedValues  map[string]struct{}
}

// NewNameIdPolicyArbiter builds an empty arbiter with the given default format.
func NewNameIdPolicyArbiter(cfg NameIdPolicyConfig) *NameIdPolicyArbiter {
	return &NameIdPolicyArbiter{
		cfg:         cfg,
		services:    make(map[string]map[string]struct{}),
		principals:  make(map[string]struct{}),
		identifiers: make(map[bindingKey]NameIdentifier),
		generations: make(map[bindingKey]int),
		usedValues:  make(map[string]struct{}),
	}
}

// Config returns the default format the arbiter was built with.
func (a *NameIdPolicyArbiter) Config() NameIdPolicyConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the module clock used for identifier issuance records.
func (a *NameIdPolicyArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// currentTimeLocked returns the configured clock instant, falling back to the
// wall clock when no clock has been injected. The caller must hold mu.
func (a *NameIdPolicyArbiter) currentTimeLocked() time.Time {
	if !a.now.IsZero() {
		return a.now
	}
	return time.Now()
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

// identifierValue derives the globally unique value from the global issuance
// sequence only, so the value never depends on registration or map order.
func identifierValue(seq int) string {
	return fmt.Sprintf("nameid-%08d", seq)
}

// sortedFormatList returns the formats of a service set in stable order.
func sortedFormatList(formats map[string]struct{}) []string {
	out := make([]string, 0, len(formats))
	for format := range formats {
		out = append(out, format)
	}
	sort.Strings(out)
	return out
}

// RegisterService records one service and the formats it accepts.
func (a *NameIdPolicyArbiter) RegisterService(serviceID string, formats []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(serviceID) || len(formats) == 0 {
		return ErrInvalidRequest
	}
	accepted := make(map[string]struct{}, len(formats))
	for _, format := range formats {
		if isBlank(format) {
			return ErrInvalidRequest
		}
		accepted[format] = struct{}{}
	}
	if _, exists := a.services[serviceID]; exists {
		return ErrServiceExists
	}
	a.services[serviceID] = accepted
	return nil
}

// RegisterPrincipal records one principal.
func (a *NameIdPolicyArbiter) RegisterPrincipal(principalID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(principalID) {
		return ErrInvalidRequest
	}
	if _, exists := a.principals[principalID]; exists {
		return ErrPrincipalExists
	}
	a.principals[principalID] = struct{}{}
	return nil
}

// RequestIdentifier resolves the policy of one request and returns the
// existing identifier or creates a new one. The whole decision
// (validation, format intersection, existing binding and creation) runs
// under one lock, making the check-then-create sequence atomic.
func (a *NameIdPolicyArbiter) RequestIdentifier(serviceID, principalID string, policy NameIdPolicy) (NameIdentifier, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(serviceID) || isBlank(principalID) {
		return NameIdentifier{}, ErrInvalidRequest
	}
	serviceFormats, serviceKnown := a.services[serviceID]
	if !serviceKnown {
		return NameIdentifier{}, ErrServiceUnknown
	}
	if _, principalKnown := a.principals[principalID]; !principalKnown {
		return NameIdentifier{}, ErrPrincipalUnknown
	}

	// An empty request format means "use the server default"; it is still
	// intersected with the service's declared format set below.
	format := strings.TrimSpace(policy.Format)
	if format == "" {
		format = a.cfg.DefaultFormat
	}
	if _, accepted := serviceFormats[format]; !accepted {
		return NameIdentifier{}, ErrFormatUnsupported
	}

	key := bindingKey{serviceID: serviceID, principalID: principalID}
	if existing, exists := a.identifiers[key]; exists {
		if existing.Format != format {
			return NameIdentifier{}, ErrIdentifierFormatMismatch
		}
		// Return the original record verbatim: value, issuance instant and
		// generation are preserved, even when creation is not allowed.
		return existing, nil
	}

	if !policy.AllowCreate {
		return NameIdentifier{}, ErrCreationForbidden
	}

	a.seq++
	generation := a.generations[key] + 1
	a.generations[key] = generation

	value := identifierValue(a.seq)

	identifier := NameIdentifier{
		PrincipalID:     principalID,
		ServiceID:       serviceID,
		Format:          format,
		Value:           value,
		SPNameQualifier: policy.SPNameQualifier,
		Generation:      generation,
		IssuedAt:        a.currentTimeLocked(),
	}
	a.identifiers[key] = identifier
	a.usedValues[value] = struct{}{}
	return identifier, nil
}

// Lookup returns the current identifier of a principal for one service.
func (a *NameIdPolicyArbiter) Lookup(serviceID, principalID string) (NameIdentifier, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	identifier, ok := a.identifiers[bindingKey{serviceID: serviceID, principalID: principalID}]
	return identifier, ok
}

// RevokeIdentifier removes the identifier of a principal for one service.
// The generation counter and issued-value history are retained so a later
// re-creation advances the generation and never reuses a historical value.
func (a *NameIdPolicyArbiter) RevokeIdentifier(serviceID, principalID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if isBlank(serviceID) || isBlank(principalID) {
		return ErrInvalidRequest
	}
	if _, known := a.services[serviceID]; !known {
		return ErrServiceUnknown
	}
	if _, known := a.principals[principalID]; !known {
		return ErrPrincipalUnknown
	}

	key := bindingKey{serviceID: serviceID, principalID: principalID}
	if _, exists := a.identifiers[key]; !exists {
		return ErrIdentifierNotFound
	}
	delete(a.identifiers, key)
	a.revoked++
	return nil
}

// Stats reports services, principals, active identifiers and revocations.
func (a *NameIdPolicyArbiter) Stats() NameIdStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return NameIdStats{
		Services:    len(a.services),
		Principals:  len(a.principals),
		Identifiers: len(a.identifiers),
		Revoked:     a.revoked,
	}
}

// Snapshot exports services, principals, identifiers, generations and the
// issuance sequence counter as a versioned JSON envelope.
func (a *NameIdPolicyArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := snapshotPayload{
		Format:      snapshotFormat,
		Version:     snapshotVersion,
		Config:      a.cfg,
		Services:    make(map[string][]string, len(a.services)),
		Principals:  make([]string, 0, len(a.principals)),
		Identifiers: make([]snapshotIdentifier, 0, len(a.identifiers)),
		Generations: make([]snapshotGeneration, 0, len(a.generations)),
		Seq:         a.seq,
		Revoked:     a.revoked,
		UsedValues:  make([]string, 0, len(a.usedValues)),
	}

	for serviceID, formats := range a.services {
		payload.Services[serviceID] = sortedFormatList(formats)
	}
	for principalID := range a.principals {
		payload.Principals = append(payload.Principals, principalID)
	}
	sort.Strings(payload.Principals)

	bindingKeys := make([]bindingKey, 0, len(a.identifiers))
	for key := range a.identifiers {
		bindingKeys = append(bindingKeys, key)
	}
	sortBindingKeys(bindingKeys)
	for _, key := range bindingKeys {
		identifier := a.identifiers[key]
		payload.Identifiers = append(payload.Identifiers, snapshotIdentifier{
			PrincipalID:     identifier.PrincipalID,
			ServiceID:       identifier.ServiceID,
			Format:          identifier.Format,
			Value:           identifier.Value,
			SPNameQualifier: identifier.SPNameQualifier,
			Generation:      identifier.Generation,
			IssuedAt:        identifier.IssuedAt,
		})
	}

	generationKeys := make([]bindingKey, 0, len(a.generations))
	for key := range a.generations {
		generationKeys = append(generationKeys, key)
	}
	sortBindingKeys(generationKeys)
	for _, key := range generationKeys {
		payload.Generations = append(payload.Generations, snapshotGeneration{
			ServiceID:   key.serviceID,
			PrincipalID: key.principalID,
			Generation:  a.generations[key],
		})
	}

	for value := range a.usedValues {
		payload.UsedValues = append(payload.UsedValues, value)
	}
	sort.Strings(payload.UsedValues)

	return json.Marshal(payload)
}

// Restore replaces the whole arbiter state from a snapshot. The payload is
// fully decoded and validated before any live state is touched, so a rejected
// snapshot leaves the current arbiter untouched.
func (a *NameIdPolicyArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if payload.Seq < 0 || payload.Revoked < 0 {
		return ErrBadSnapshot
	}

	services := make(map[string]map[string]struct{}, len(payload.Services))
	for serviceID, formats := range payload.Services {
		if isBlank(serviceID) || len(formats) == 0 {
			return ErrBadSnapshot
		}
		accepted := make(map[string]struct{}, len(formats))
		for _, format := range formats {
			if isBlank(format) {
				return ErrBadSnapshot
			}
			accepted[format] = struct{}{}
		}
		services[serviceID] = accepted
	}

	principals := make(map[string]struct{}, len(payload.Principals))
	for _, principalID := range payload.Principals {
		if isBlank(principalID) {
			return ErrBadSnapshot
		}
		if _, exists := principals[principalID]; exists {
			return ErrBadSnapshot
		}
		principals[principalID] = struct{}{}
	}

	usedValues := make(map[string]struct{}, len(payload.UsedValues))
	for _, value := range payload.UsedValues {
		if value == "" {
			return ErrBadSnapshot
		}
		if _, exists := usedValues[value]; exists {
			return ErrBadSnapshot
		}
		usedValues[value] = struct{}{}
	}

	identifiers := make(map[bindingKey]NameIdentifier, len(payload.Identifiers))
	activeValues := make(map[string]struct{}, len(payload.Identifiers))
	for _, record := range payload.Identifiers {
		if isBlank(record.ServiceID) || isBlank(record.PrincipalID) ||
			record.Format == "" || record.Value == "" || record.Generation <= 0 {
			return ErrBadSnapshot
		}
		acceptedFormats, serviceKnown := services[record.ServiceID]
		if !serviceKnown {
			return ErrBadSnapshot
		}
		if _, principalKnown := principals[record.PrincipalID]; !principalKnown {
			return ErrBadSnapshot
		}
		if _, formatAccepted := acceptedFormats[record.Format]; !formatAccepted {
			return ErrBadSnapshot
		}
		key := bindingKey{serviceID: record.ServiceID, principalID: record.PrincipalID}
		if _, exists := identifiers[key]; exists {
			return ErrBadSnapshot
		}
		if _, duplicated := activeValues[record.Value]; duplicated {
			return ErrBadSnapshot
		}
		activeValues[record.Value] = struct{}{}
		usedValues[record.Value] = struct{}{}
		identifiers[key] = NameIdentifier{
			PrincipalID:     record.PrincipalID,
			ServiceID:       record.ServiceID,
			Format:          record.Format,
			Value:           record.Value,
			SPNameQualifier: record.SPNameQualifier,
			Generation:      record.Generation,
			IssuedAt:        record.IssuedAt,
		}
	}

	generations := make(map[bindingKey]int, len(payload.Generations))
	for _, entry := range payload.Generations {
		if isBlank(entry.ServiceID) || isBlank(entry.PrincipalID) || entry.Generation <= 0 {
			return ErrBadSnapshot
		}
		key := bindingKey{serviceID: entry.ServiceID, principalID: entry.PrincipalID}
		if _, exists := generations[key]; exists {
			return ErrBadSnapshot
		}
		generations[key] = entry.Generation
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = payload.Config
	a.services = services
	a.principals = principals
	a.identifiers = identifiers
	a.generations = generations
	a.usedValues = usedValues
	a.seq = payload.Seq
	a.revoked = payload.Revoked
	return nil
}

// sortBindingKeys orders binding keys deterministically by service then
// principal identifier.
func sortBindingKeys(keys []bindingKey) {
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].serviceID != keys[j].serviceID {
			return keys[i].serviceID < keys[j].serviceID
		}
		return keys[i].principalID < keys[j].principalID
	})
}
