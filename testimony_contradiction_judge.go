package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading testimony, registering evidence and settling
// contradiction requests.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrEvidenceExists   = errors.New("evidence already exists")
	ErrEvidenceNotFound = errors.New("evidence not found")
	ErrEntryNotFound    = errors.New("entry not found")
	ErrEntryLocked      = errors.New("entry is locked")
	ErrEntryRewritten   = errors.New("entry already rewritten")
	ErrEvidenceUsed     = errors.New("evidence already used")
	ErrNoTestimony      = errors.New("no testimony loaded")
	ErrNoSession        = errors.New("no active session")
	ErrSessionActive    = errors.New("session already active")
	ErrSessionVoided    = errors.New("session voided")
	ErrSessionCompleted = errors.New("session completed")
	ErrFrameOrder       = errors.New("frame order violated")
	ErrBadSnapshot      = errors.New("malformed testimony snapshot")
)

// TestimonyConfig carries the mistake budget and the entry count bound.
type TestimonyConfig struct {
	MistakeLimit int
	MaxEntries   int
}

// EntrySpec is one testimony entry as loaded into the judge.
type EntrySpec struct {
	EntryID      string
	AssertionKey string
}

// EntryState is the observable state of one testimony entry.
type EntryState struct {
	EntryID      string
	AssertionKey string
	Index        int
	Rewritten    bool
	Unlocked     bool
}

// PresentRequest is one evidence presentation against one entry.
type PresentRequest struct {
	RequestID  int
	EntryID    string
	EvidenceID string
}

// PresentResult records how one presentation was settled.
type PresentResult struct {
	RequestID     int
	EntryID       string
	EvidenceID    string
	Applied       bool
	Matched       bool
	Mistake       bool
	Rewritten     bool
	UnlockedEntry string
	Voided        bool
	Reason        string
	Mistakes      int
}

// FrameReport is the outcome of one Submit call.
type FrameReport struct {
	Frame     int
	Results   []PresentResult
	Mistakes  int
	Voided    bool
	Completed bool
	Ignored   int
}

// SessionStatus is the state of the current testimony session.
type SessionStatus string

// Session statuses reported by Status.
const (
	StatusIdle      SessionStatus = "idle"
	StatusActive    SessionStatus = "active"
	StatusVoided    SessionStatus = "voided"
	StatusCompleted SessionStatus = "completed"
)

// JudgeStats reports the aggregate counters of the judge.
type JudgeStats struct {
	Entries      int
	Rewritten    int
	Evidence     int
	UsedEvidence int
	MistakeLimit int
}

// TestimonyContradictionJudge owns testimony entries, evidence and the
// contradiction session state.
type TestimonyContradictionJudge struct {
	cfg TestimonyConfig
	mu  sync.Mutex
}

// NewTestimonyContradictionJudge builds an empty judge with the given config.
func NewTestimonyContradictionJudge(cfg TestimonyConfig) *TestimonyContradictionJudge {
	return &TestimonyContradictionJudge{cfg: cfg}
}

// Config returns the configuration the judge was built with.
func (j *TestimonyContradictionJudge) Config() TestimonyConfig {
	return j.cfg
}

// LoadTestimony replaces the testimony entries of the judge.
func (j *TestimonyContradictionJudge) LoadTestimony(entries []EntrySpec) error {
	return errNotImplemented
}

// RegisterEvidence adds one evidence item with its contradiction key.
func (j *TestimonyContradictionJudge) RegisterEvidence(evidenceID, contradictionKey string) error {
	return errNotImplemented
}

// BeginSession starts a testimony session and records the entry snapshot.
func (j *TestimonyContradictionJudge) BeginSession() error {
	return errNotImplemented
}

// Submit settles one frame of presentation requests.
func (j *TestimonyContradictionJudge) Submit(frame int, requests []PresentRequest) (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// Entry returns one testimony entry.
func (j *TestimonyContradictionJudge) Entry(entryID string) (EntryState, bool) {
	return EntryState{}, false
}

// Entries returns all testimony entries ordered by index.
func (j *TestimonyContradictionJudge) Entries() []EntryState {
	return nil
}

// Mistakes returns the current mistake count of the session.
func (j *TestimonyContradictionJudge) Mistakes() int {
	return 0
}

// EvidenceAvailable reports whether one evidence item can still be used in the
// current session.
func (j *TestimonyContradictionJudge) EvidenceAvailable(evidenceID string) (bool, error) {
	return false, errNotImplemented
}

// Status returns the current session status.
func (j *TestimonyContradictionJudge) Status() SessionStatus {
	return StatusIdle
}

// Stats reports entries, rewrites, registered evidence and used evidence.
func (j *TestimonyContradictionJudge) Stats() JudgeStats {
	return JudgeStats{}
}

// Snapshot exports the full judge state.
func (j *TestimonyContradictionJudge) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole judge state from a snapshot.
func (j *TestimonyContradictionJudge) Restore(data []byte) error {
	return errNotImplemented
}
