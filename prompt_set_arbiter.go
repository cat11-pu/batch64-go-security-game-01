package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// Prompt values accepted in the request prompt parameter.
const (
	PromptNone          = "none"
	PromptLogin         = "login"
	PromptConsent       = "consent"
	PromptSelectAccount = "select_account"
)

// Errors reported while parsing prompt sets and while arbitrating a request
// against a session.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrSessionExists     = errors.New("session already open")
	ErrSessionUnknown    = errors.New("session unknown")
	ErrPromptConflict    = errors.New("prompt values conflict")
	ErrPromptUnknown     = errors.New("prompt value unknown")
	ErrLoginRequired     = errors.New("login required")
	ErrConsentRegression = errors.New("consent version would regress")
	ErrBadSnapshot       = errors.New("malformed prompt snapshot")
)

// snapshotKind marks payloads produced by Snapshot so Restore can reject
// unrecognized data instead of silently resetting the arbiter.
const snapshotKind = "prompt-set-arbiter"

// PromptConfig carries the consent version the relying party requires.
type PromptConfig struct {
	RequiredConsentVersion int
}

// SessionInfo describes one authentication session.
type SessionInfo struct {
	SessionID       string
	ACR             string
	ExpiresAt       time.Time
	CreatedAt       time.Time
	ConsentVersion  int
	AccountSelected bool
	AccountID       string
}

// PromptDecision reports the requirements produced by one prompt set.
type PromptDecision struct {
	Prompts               []string
	NeedsLogin            bool
	NeedsConsent          bool
	NeedsAccountSelection bool
	InvalidateSession     bool
}

// PromptStats reports session occupancy and cumulative decisions.
type PromptStats struct {
	Sessions          int
	ConsentRecords    int
	AccountSelections int
	Decisions         int
	Rejections        int
}

// snapshotPayload is the on-wire representation of arbiter state.
type snapshotPayload struct {
	Kind       string                 `json:"kind"`
	Config     PromptConfig           `json:"config"`
	Now        time.Time              `json:"now"`
	Sessions   map[string]SessionInfo `json:"sessions"`
	Decisions  int                    `json:"decisions"`
	Rejections int                    `json:"rejections"`
}

// PromptSetArbiter owns open sessions, their consent records and account
// selections and arbitrates prompt sets against them.
type PromptSetArbiter struct {
	cfg        PromptConfig
	now        time.Time
	sessions   map[string]SessionInfo
	decisions  int
	rejections int
	mu         sync.Mutex
}

// NewPromptSetArbiter builds an empty arbiter with the given consent
// requirement.
func NewPromptSetArbiter(cfg PromptConfig) *PromptSetArbiter {
	return &PromptSetArbiter{
		cfg:      cfg,
		sessions: make(map[string]SessionInfo),
	}
}

// Config returns the consent requirement the arbiter was built with.
func (a *PromptSetArbiter) Config() PromptConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetNow moves the module clock used for session expiry checks.
func (a *PromptSetArbiter) SetNow(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.now = now
}

// ParsePrompt splits a prompt parameter into a de-duplicated ordered set.
func (a *PromptSetArbiter) ParsePrompt(prompt string) ([]string, error) {
	values := strings.Fields(prompt)
	seen := make(map[string]struct{}, len(values))
	prompts := make([]string, 0, len(values))
	for _, value := range values {
		if !isKnownPrompt(value) {
			return nil, ErrPromptUnknown
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		prompts = append(prompts, value)
	}
	return prompts, nil
}

func isKnownPrompt(value string) bool {
	switch value {
	case PromptNone, PromptLogin, PromptConsent, PromptSelectAccount:
		return true
	default:
		return false
	}
}

func containsPrompt(prompts []string, target string) bool {
	for _, value := range prompts {
		if value == target {
			return true
		}
	}
	return false
}

// OpenSession records one authenticated session.
func (a *PromptSetArbiter) OpenSession(sessionID, acr string, expiresAt time.Time) (SessionInfo, error) {
	if strings.TrimSpace(sessionID) == "" {
		return SessionInfo{}, ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.sessions[sessionID]; ok {
		return SessionInfo{}, ErrSessionExists
	}
	session := SessionInfo{
		SessionID: sessionID,
		ACR:       acr,
		ExpiresAt: expiresAt,
		CreatedAt: a.now,
	}
	a.sessions[sessionID] = session
	return session, nil
}

// Session returns one open session. Expired and unknown sessions are both
// reported as unavailable; the stored record is left untouched.
func (a *PromptSetArbiter) Session(sessionID string) (SessionInfo, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	session, ok := a.sessions[sessionID]
	if !ok || a.isExpiredLocked(session) {
		return SessionInfo{}, false
	}
	return session, true
}

func (a *PromptSetArbiter) isExpiredLocked(session SessionInfo) bool {
	return !a.now.Before(session.ExpiresAt)
}

// GrantConsent records the consent version reached by a session. The version
// can only move upward; writing the current version again is idempotent.
func (a *PromptSetArbiter) GrantConsent(sessionID string, version int) error {
	if version <= 0 {
		return ErrInvalidRequest
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	session, ok := a.sessions[sessionID]
	if !ok {
		return ErrSessionUnknown
	}
	if version < session.ConsentVersion {
		return ErrConsentRegression
	}
	session.ConsentVersion = version
	a.sessions[sessionID] = session
	return nil
}

// SelectAccount records the account chosen by a session.
func (a *PromptSetArbiter) SelectAccount(sessionID, accountID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	session, ok := a.sessions[sessionID]
	if !ok {
		return ErrSessionUnknown
	}
	if strings.TrimSpace(accountID) == "" {
		return ErrInvalidRequest
	}
	session.AccountSelected = true
	session.AccountID = accountID
	a.sessions[sessionID] = session
	return nil
}

// Decide arbitrates a prompt parameter against one session.
func (a *PromptSetArbiter) Decide(sessionID, prompt string) (PromptDecision, error) {
	prompts, err := a.ParsePrompt(prompt)
	if err != nil {
		a.mu.Lock()
		a.rejections++
		a.mu.Unlock()
		return PromptDecision{}, err
	}
	if containsPrompt(prompts, PromptNone) && len(prompts) > 1 {
		a.mu.Lock()
		a.rejections++
		a.mu.Unlock()
		return PromptDecision{}, ErrPromptConflict
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	session, ok := a.sessions[sessionID]
	if !ok {
		a.rejections++
		return PromptDecision{}, ErrSessionUnknown
	}

	expired := a.isExpiredLocked(session)

	if containsPrompt(prompts, PromptNone) {
		if expired {
			a.rejections++
			return PromptDecision{}, ErrLoginRequired
		}
		a.decisions++
		return PromptDecision{Prompts: prompts}, nil
	}

	if containsPrompt(prompts, PromptLogin) {
		delete(a.sessions, sessionID)
		a.decisions++
		return PromptDecision{
			Prompts:           prompts,
			NeedsLogin:        true,
			InvalidateSession: true,
		}, nil
	}

	if expired {
		a.decisions++
		return PromptDecision{
			Prompts:           prompts,
			NeedsLogin:        true,
			InvalidateSession: true,
		}, nil
	}

	decision := PromptDecision{Prompts: prompts}
	if containsPrompt(prompts, PromptConsent) &&
		session.ConsentVersion < a.cfg.RequiredConsentVersion {
		decision.NeedsConsent = true
	}
	if containsPrompt(prompts, PromptSelectAccount) {
		decision.NeedsAccountSelection = true
	}
	a.decisions++
	return decision, nil
}

// Stats reports sessions, consent records, selections and cumulative
// decisions.
func (a *PromptSetArbiter) Stats() PromptStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	stats := PromptStats{
		Sessions:   len(a.sessions),
		Decisions:  a.decisions,
		Rejections: a.rejections,
	}
	for _, session := range a.sessions {
		if session.ConsentVersion > 0 {
			stats.ConsentRecords++
		}
		if session.AccountSelected {
			stats.AccountSelections++
		}
	}
	return stats
}

// Snapshot exports sessions, consent records, selections, config and
// counters.
func (a *PromptSetArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	sessions := make(map[string]SessionInfo, len(a.sessions))
	for id, session := range a.sessions {
		sessions[id] = session
	}
	payload := snapshotPayload{
		Kind:       snapshotKind,
		Config:     a.cfg,
		Now:        a.now,
		Sessions:   sessions,
		Decisions:  a.decisions,
		Rejections: a.rejections,
	}
	a.mu.Unlock()
	return json.Marshal(payload)
}

// Restore replaces the whole arbiter state from a snapshot. Malformed or
// unrecognized payloads are rejected with ErrBadSnapshot and leave the
// existing state untouched.
func (a *PromptSetArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Kind != snapshotKind || payload.Sessions == nil {
		return ErrBadSnapshot
	}

	sessions := make(map[string]SessionInfo, len(payload.Sessions))
	for id, session := range payload.Sessions {
		sessions[id] = session
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = payload.Config
	a.now = payload.Now
	a.sessions = sessions
	a.decisions = payload.Decisions
	a.rejections = payload.Rejections
	return nil
}
