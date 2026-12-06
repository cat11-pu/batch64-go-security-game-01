package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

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

// PromptSetArbiter owns open sessions, their consent records and account
// selections and arbitrates prompt sets against them.
type PromptSetArbiter struct {
	cfg PromptConfig
	now time.Time
	mu  sync.Mutex
}

// NewPromptSetArbiter builds an empty arbiter with the given consent
// requirement.
func NewPromptSetArbiter(cfg PromptConfig) *PromptSetArbiter {
	return &PromptSetArbiter{cfg: cfg}
}

// Config returns the consent requirement the arbiter was built with.
func (a *PromptSetArbiter) Config() PromptConfig {
	return a.cfg
}

// SetNow moves the module clock used for session expiry checks.
func (a *PromptSetArbiter) SetNow(now time.Time) {
	a.now = now
}

// ParsePrompt splits a prompt parameter into a de-duplicated ordered set.
func (a *PromptSetArbiter) ParsePrompt(prompt string) ([]string, error) {
	return nil, errNotImplemented
}

// OpenSession records one authenticated session.
func (a *PromptSetArbiter) OpenSession(sessionID, acr string, expiresAt time.Time) (SessionInfo, error) {
	return SessionInfo{}, errNotImplemented
}

// Session returns one open session.
func (a *PromptSetArbiter) Session(sessionID string) (SessionInfo, bool) {
	return SessionInfo{}, false
}

// GrantConsent records the consent version reached by a session.
func (a *PromptSetArbiter) GrantConsent(sessionID string, version int) error {
	return errNotImplemented
}

// SelectAccount records the account chosen by a session.
func (a *PromptSetArbiter) SelectAccount(sessionID, accountID string) error {
	return errNotImplemented
}

// Decide arbitrates a prompt parameter against one session.
func (a *PromptSetArbiter) Decide(sessionID, prompt string) (PromptDecision, error) {
	return PromptDecision{}, errNotImplemented
}

// Stats reports sessions, consent records, selections and cumulative
// decisions.
func (a *PromptSetArbiter) Stats() PromptStats {
	return PromptStats{}
}

// Snapshot exports sessions, consent records, selections and counters.
func (a *PromptSetArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *PromptSetArbiter) Restore(data []byte) error {
	return errNotImplemented
}
