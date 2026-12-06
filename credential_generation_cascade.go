package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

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

// Generation states stored in Generation.State.
const (
	stateActive  = "active"
	stateOverlap = "overlap"
	stateRetired = "retired"
	stateRevoked = "revoked"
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

type credentialState struct {
	generations map[int]*Generation
	tombstones  map[int]bool
	nextNumber  int
}

// CredentialGenerationCascade owns credential generations and the sessions
// bound to each generation.
type CredentialGenerationCascade struct {
	cfg CascadeConfig
	now time.Time

	mu          sync.Mutex
	credentials map[string]*credentialState
	sessions    map[string]*SessionBinding
}

// NewCredentialGenerationCascade builds an empty cascade with the given
// overlap window and generation bound.
func NewCredentialGenerationCascade(cfg CascadeConfig) *CredentialGenerationCascade {
	return &CredentialGenerationCascade{
		cfg:         cfg,
		credentials: make(map[string]*credentialState),
		sessions:    make(map[string]*SessionBinding),
	}
}

// Config returns the limits the cascade was built with.
func (c *CredentialGenerationCascade) Config() CascadeConfig {
	return c.cfg
}

// SetNow moves the module clock used for overlap deadlines and binding times.
func (c *CredentialGenerationCascade) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

func (c *CredentialGenerationCascade) clock() time.Time {
	if c.now.IsZero() {
		return time.Now()
	}
	return c.now
}

// sweepLocked retires overlapping generations whose deadline has passed.
func (c *CredentialGenerationCascade) sweepLocked(cred *credentialState) {
	now := c.clock()
	for _, gen := range cred.generations {
		if gen.State == stateOverlap && !gen.OverlapUntil.IsZero() && !now.Before(gen.OverlapUntil) {
			gen.State = stateRetired
		}
	}
}

// IssueCredential signs the first generation of a credential.
func (c *CredentialGenerationCascade) IssueCredential(credentialID string) (Generation, error) {
	if strings.TrimSpace(credentialID) == "" {
		return Generation{}, ErrInvalidRequest
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.credentials[credentialID]; ok {
		return Generation{}, ErrCredentialExists
	}
	gen := &Generation{
		CredentialID: credentialID,
		Number:       1,
		State:        stateActive,
		CreatedAt:    c.clock(),
	}
	cred := &credentialState{
		generations: map[int]*Generation{1: gen},
		tombstones:  make(map[int]bool),
		nextNumber:  2,
	}
	c.credentials[credentialID] = cred
	return *gen, nil
}

// Rotate turns the current active generation into an overlapping generation
// and signs the next generation.
func (c *CredentialGenerationCascade) Rotate(credentialID string) (Generation, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cred, ok := c.credentials[credentialID]
	if !ok {
		return Generation{}, ErrCredentialNotFound
	}
	c.sweepLocked(cred)
	if c.cfg.MaxGenerations > 0 {
		kept := 0
		for _, gen := range cred.generations {
			if gen.State == stateActive || gen.State == stateOverlap {
				kept++
			}
		}
		if kept >= c.cfg.MaxGenerations {
			return Generation{}, ErrGenerationBudget
		}
	}
	now := c.clock()
	for _, gen := range cred.generations {
		if gen.State != stateActive {
			continue
		}
		if c.cfg.OverlapWindow > 0 {
			gen.State = stateOverlap
			gen.OverlapUntil = now.Add(c.cfg.OverlapWindow)
		} else {
			gen.State = stateRetired
		}
	}
	gen := &Generation{
		CredentialID: credentialID,
		Number:       cred.nextNumber,
		State:        stateActive,
		CreatedAt:    now,
	}
	cred.generations[gen.Number] = gen
	cred.nextNumber++
	return *gen, nil
}

// Retire closes an overlapping generation before its overlap deadline.
func (c *CredentialGenerationCascade) Retire(credentialID string, generation int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	cred, ok := c.credentials[credentialID]
	if !ok {
		return ErrCredentialNotFound
	}
	c.sweepLocked(cred)
	gen, ok := cred.generations[generation]
	if !ok {
		return ErrGenerationNotFound
	}
	switch gen.State {
	case stateActive:
		return ErrGenerationActive
	case stateRevoked:
		return ErrGenerationRevoked
	case stateRetired:
		return nil
	}
	gen.State = stateRetired
	return nil
}

// Authenticate binds a session to one generation, or refreshes the binding of
// a session that already uses that generation.
func (c *CredentialGenerationCascade) Authenticate(credentialID string, generation int, sessionID string) (SessionBinding, error) {
	if strings.TrimSpace(credentialID) == "" || strings.TrimSpace(sessionID) == "" {
		return SessionBinding{}, ErrInvalidRequest
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	cred, ok := c.credentials[credentialID]
	if !ok {
		return SessionBinding{}, ErrCredentialNotFound
	}
	c.sweepLocked(cred)
	gen, ok := cred.generations[generation]
	if !ok {
		return SessionBinding{}, ErrGenerationNotFound
	}
	switch gen.State {
	case stateRevoked:
		return SessionBinding{}, ErrGenerationRevoked
	case stateRetired:
		return SessionBinding{}, ErrGenerationExpired
	}
	existing, bound := c.sessions[sessionID]
	sameGeneration := bound && existing.CredentialID == credentialID && existing.Generation == generation
	if gen.State == stateOverlap {
		if sameGeneration && existing.Active {
			return *existing, nil
		}
		return SessionBinding{}, ErrGenerationClosed
	}
	if sameGeneration && existing.Active {
		return *existing, nil
	}
	binding := &SessionBinding{
		SessionID:    sessionID,
		CredentialID: credentialID,
		Generation:   generation,
		BoundAt:      c.clock(),
		Active:       true,
	}
	c.sessions[sessionID] = binding
	return *binding, nil
}

// Revoke revokes one generation, tombstones it and invalidates only the
// sessions bound to it.
func (c *CredentialGenerationCascade) Revoke(credentialID string, generation int) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cred, ok := c.credentials[credentialID]
	if !ok {
		return 0, ErrCredentialNotFound
	}
	gen, ok := cred.generations[generation]
	if !ok {
		return 0, ErrGenerationNotFound
	}
	if gen.State == stateRevoked {
		return 0, ErrGenerationRevoked
	}
	gen.State = stateRevoked
	cred.tombstones[generation] = true
	invalidated := 0
	for _, binding := range c.sessions {
		if binding.Active && binding.CredentialID == credentialID && binding.Generation == generation {
			binding.Active = false
			invalidated++
		}
	}
	return invalidated, nil
}

// SessionState returns the binding of one session.
func (c *CredentialGenerationCascade) SessionState(sessionID string) (SessionBinding, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	binding, ok := c.sessions[sessionID]
	if !ok {
		return SessionBinding{}, false
	}
	return *binding, true
}

// GenerationState returns one generation of one credential.
func (c *CredentialGenerationCascade) GenerationState(credentialID string, generation int) (Generation, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cred, ok := c.credentials[credentialID]
	if !ok {
		return Generation{}, false
	}
	c.sweepLocked(cred)
	gen, ok := cred.generations[generation]
	if !ok {
		return Generation{}, false
	}
	return *gen, true
}

// Tombstones returns the revoked generation numbers of one credential in
// ascending order.
func (c *CredentialGenerationCascade) Tombstones(credentialID string) []int {
	c.mu.Lock()
	defer c.mu.Unlock()
	cred, ok := c.credentials[credentialID]
	if !ok {
		return nil
	}
	numbers := make([]int, 0, len(cred.tombstones))
	for number := range cred.tombstones {
		numbers = append(numbers, number)
	}
	sort.Ints(numbers)
	return numbers
}

// Stats reports credentials, generations, sessions and tombstones.
func (c *CredentialGenerationCascade) Stats() CascadeStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	stats := CascadeStats{Credentials: len(c.credentials)}
	for _, cred := range c.credentials {
		c.sweepLocked(cred)
		for _, gen := range cred.generations {
			switch gen.State {
			case stateActive:
				stats.ActiveGenerations++
			case stateOverlap:
				stats.OverlapGenerations++
			case stateRevoked:
				stats.RevokedGenerations++
			}
		}
	}
	for _, binding := range c.sessions {
		if binding.Active {
			stats.ActiveSessions++
		} else {
			stats.RevokedSessions++
		}
	}
	return stats
}

const snapshotMagic = "credential-generation-cascade/v1"

type credentialSnapshot struct {
	Generations []Generation `json:"generations"`
	Tombstones  []int        `json:"tombstones"`
	NextNumber  int          `json:"next_number"`
}

type cascadeSnapshot struct {
	Magic       string                        `json:"magic"`
	Credentials map[string]credentialSnapshot `json:"credentials"`
	Sessions    []SessionBinding              `json:"sessions"`
}

// Snapshot exports generations, tombstones and session bindings.
func (c *CredentialGenerationCascade) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	snap := cascadeSnapshot{
		Magic:       snapshotMagic,
		Credentials: make(map[string]credentialSnapshot, len(c.credentials)),
		Sessions:    make([]SessionBinding, 0, len(c.sessions)),
	}
	for id, cred := range c.credentials {
		entry := credentialSnapshot{
			Generations: make([]Generation, 0, len(cred.generations)),
			Tombstones:  make([]int, 0, len(cred.tombstones)),
			NextNumber:  cred.nextNumber,
		}
		for _, gen := range cred.generations {
			entry.Generations = append(entry.Generations, *gen)
		}
		sort.Slice(entry.Generations, func(i, j int) bool {
			return entry.Generations[i].Number < entry.Generations[j].Number
		})
		for number := range cred.tombstones {
			entry.Tombstones = append(entry.Tombstones, number)
		}
		sort.Ints(entry.Tombstones)
		snap.Credentials[id] = entry
	}
	for _, binding := range c.sessions {
		snap.Sessions = append(snap.Sessions, *binding)
	}
	sort.Slice(snap.Sessions, func(i, j int) bool {
		return snap.Sessions[i].SessionID < snap.Sessions[j].SessionID
	})
	return json.Marshal(snap)
}

// Restore replaces the whole cascade state from a snapshot.
func (c *CredentialGenerationCascade) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap cascadeSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Credentials == nil {
		return ErrBadSnapshot
	}
	credentials := make(map[string]*credentialState, len(snap.Credentials))
	for id, entry := range snap.Credentials {
		cred := &credentialState{
			generations: make(map[int]*Generation, len(entry.Generations)),
			tombstones:  make(map[int]bool, len(entry.Tombstones)),
			nextNumber:  entry.NextNumber,
		}
		highest := 0
		for _, gen := range entry.Generations {
			if gen.Number <= 0 {
				return ErrBadSnapshot
			}
			copied := gen
			cred.generations[gen.Number] = &copied
			if gen.Number > highest {
				highest = gen.Number
			}
		}
		for _, number := range entry.Tombstones {
			cred.tombstones[number] = true
			if number > highest {
				highest = number
			}
		}
		if cred.nextNumber <= highest {
			cred.nextNumber = highest + 1
		}
		credentials[id] = cred
	}
	sessions := make(map[string]*SessionBinding, len(snap.Sessions))
	for _, binding := range snap.Sessions {
		if binding.SessionID == "" {
			return ErrBadSnapshot
		}
		copied := binding
		sessions[binding.SessionID] = &copied
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.credentials = credentials
	c.sessions = sessions
	return nil
}
