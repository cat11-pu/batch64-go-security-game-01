package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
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

const (
	snapshotMagic          = "gsb/batch64-go-game-dev-05/testimony-contradiction-judge"
	snapshotVersion        = 1
	reasonKeyMismatch      = "contradiction key mismatch"
	reasonDuplicateRequest = "duplicate request identifier ignored"
	reasonDuplicateEntry   = "duplicate presentation for entry in frame"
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

type entryRecord struct {
	spec      EntrySpec
	index     int
	rewritten bool
	unlocked  bool
}

type evidenceRecord struct {
	id               string
	contradictionKey string
	used             bool
}

type snapshotEntry struct {
	EntryID      string `json:"entry_id"`
	AssertionKey string `json:"assertion_key"`
	Index        int    `json:"index"`
	Rewritten    bool   `json:"rewritten"`
	Unlocked     bool   `json:"unlocked"`
}

type snapshotEvidence struct {
	EvidenceID       string `json:"evidence_id"`
	ContradictionKey string `json:"contradiction_key"`
	Used             bool   `json:"used"`
}

type sessionSnapshot struct {
	Entries  []snapshotEntry    `json:"entries"`
	Evidence []snapshotEvidence `json:"evidence"`
}

type snapshotEnvelope struct {
	Magic     string             `json:"magic"`
	Version   int                `json:"version"`
	Config    TestimonyConfig    `json:"config"`
	Status    SessionStatus      `json:"status"`
	LastFrame int                `json:"last_frame"`
	FrameSeen bool               `json:"frame_seen"`
	Mistakes  int                `json:"mistakes"`
	Entries   []snapshotEntry    `json:"entries"`
	Evidence  []snapshotEvidence `json:"evidence"`
	Baseline  *sessionSnapshot   `json:"baseline,omitempty"`
}

// TestimonyContradictionJudge owns testimony entries, evidence and the
// contradiction session state.
type TestimonyContradictionJudge struct {
	cfg          TestimonyConfig
	mu           sync.Mutex
	entries      []*entryRecord
	entryByID    map[string]int
	evidence     []*evidenceRecord
	evidenceByID map[string]int
	status       SessionStatus
	lastFrame    int
	frameSeen    bool
	mistakes     int
	baseline     *sessionSnapshot
}

// NewTestimonyContradictionJudge builds an empty judge with the given config.
func NewTestimonyContradictionJudge(cfg TestimonyConfig) *TestimonyContradictionJudge {
	return &TestimonyContradictionJudge{
		cfg:          cfg,
		status:       StatusIdle,
		entryByID:    make(map[string]int),
		evidenceByID: make(map[string]int),
	}
}

// Config returns the configuration the judge was built with.
func (j *TestimonyContradictionJudge) Config() TestimonyConfig {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.cfg
}

// LoadTestimony replaces the testimony entries of the judge.
func (j *TestimonyContradictionJudge) LoadTestimony(entries []EntrySpec) error {
	j.mu.Lock()
	defer j.mu.Unlock()

	if len(entries) == 0 || len(entries) > j.cfg.MaxEntries {
		return ErrInvalidRequest
	}

	normalized := make([]EntrySpec, len(entries))
	seenEntryIDs := make(map[string]struct{}, len(entries))
	seenAssertionKeys := make(map[string]struct{}, len(entries))

	for i, spec := range entries {
		if strings.TrimSpace(spec.EntryID) == "" || strings.TrimSpace(spec.AssertionKey) == "" {
			return ErrInvalidRequest
		}
		if _, exists := seenEntryIDs[spec.EntryID]; exists {
			return ErrInvalidRequest
		}
		if _, exists := seenAssertionKeys[spec.AssertionKey]; exists {
			return ErrInvalidRequest
		}

		seenEntryIDs[spec.EntryID] = struct{}{}
		seenAssertionKeys[spec.AssertionKey] = struct{}{}
		normalized[i] = spec
	}

	nextEntries := make([]*entryRecord, len(normalized))
	nextEntryByID := make(map[string]int, len(normalized))
	for i, spec := range normalized {
		nextEntries[i] = &entryRecord{
			spec:     spec,
			index:    i,
			unlocked: i == 0,
		}
		nextEntryByID[spec.EntryID] = i
	}

	j.entries = nextEntries
	j.entryByID = nextEntryByID
	for _, evidence := range j.evidence {
		evidence.used = false
	}
	j.status = StatusIdle
	j.lastFrame = 0
	j.frameSeen = false
	j.mistakes = 0
	j.baseline = nil
	return nil
}

// RegisterEvidence adds one evidence item with its contradiction key.
func (j *TestimonyContradictionJudge) RegisterEvidence(evidenceID, contradictionKey string) error {
	if strings.TrimSpace(evidenceID) == "" || strings.TrimSpace(contradictionKey) == "" {
		return ErrInvalidRequest
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	if _, exists := j.evidenceByID[evidenceID]; exists {
		return ErrEvidenceExists
	}

	index := len(j.evidence)
	j.evidence = append(j.evidence, &evidenceRecord{
		id:               evidenceID,
		contradictionKey: contradictionKey,
	})
	j.evidenceByID[evidenceID] = index
	return nil
}

// BeginSession starts a testimony session and records the entry snapshot.
func (j *TestimonyContradictionJudge) BeginSession() error {
	j.mu.Lock()
	defer j.mu.Unlock()

	if len(j.entries) == 0 {
		return ErrNoTestimony
	}
	if j.status == StatusActive || j.status == StatusCompleted {
		return ErrSessionActive
	}

	for i, entry := range j.entries {
		entry.rewritten = false
		entry.unlocked = i == 0
	}
	for _, evidence := range j.evidence {
		evidence.used = false
	}

	j.mistakes = 0
	j.lastFrame = 0
	j.frameSeen = false
	j.status = StatusActive
	j.baseline = j.captureBaselineLocked()
	return nil
}

// Submit settles one frame of presentation requests.
func (j *TestimonyContradictionJudge) Submit(frame int, requests []PresentRequest) (FrameReport, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	switch j.status {
	case StatusActive:
	case StatusVoided:
		return FrameReport{}, ErrSessionVoided
	case StatusCompleted:
		return FrameReport{}, ErrSessionCompleted
	default:
		return FrameReport{}, ErrNoSession
	}

	if j.frameSeen && frame < j.lastFrame {
		return FrameReport{}, ErrFrameOrder
	}
	j.frameSeen = true
	j.lastFrame = frame

	ordered := make([]PresentRequest, len(requests))
	copy(ordered, requests)
	sort.SliceStable(ordered, func(i, other int) bool {
		return ordered[i].RequestID < ordered[other].RequestID
	})

	report := FrameReport{
		Frame:    frame,
		Results:  make([]PresentResult, 0, len(ordered)),
		Mistakes: j.mistakes,
	}
	seenRequestIDs := make(map[int]struct{}, len(ordered))
	settledEntries := make(map[string]struct{}, len(ordered))
	voidedInFrame := false

	for _, request := range ordered {
		result := PresentResult{
			RequestID:  request.RequestID,
			EntryID:    request.EntryID,
			EvidenceID: request.EvidenceID,
			Mistakes:   j.mistakes,
		}

		if _, duplicate := seenRequestIDs[request.RequestID]; duplicate {
			result.Reason = reasonDuplicateRequest
			report.Ignored++
			report.Results = append(report.Results, result)
			continue
		}
		seenRequestIDs[request.RequestID] = struct{}{}

		if _, duplicate := settledEntries[request.EntryID]; duplicate {
			result.Reason = reasonDuplicateEntry
			report.Ignored++
			report.Results = append(report.Results, result)
			continue
		}
		settledEntries[request.EntryID] = struct{}{}

		j.settleRequestLocked(request, &result)
		report.Results = append(report.Results, result)

		if result.Voided {
			voidedInFrame = true
			report.Voided = true
		}
	}

	if voidedInFrame {
		j.restoreBaselineLocked()
		j.status = StatusVoided
		report.Voided = true
		report.Completed = false
		report.Mistakes = j.mistakes
		return report, nil
	}

	report.Mistakes = j.mistakes
	if j.allEntriesRewrittenLocked() {
		j.status = StatusCompleted
		report.Completed = true
	}
	return report, nil
}

// Entry returns one testimony entry.
func (j *TestimonyContradictionJudge) Entry(entryID string) (EntryState, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()

	index, ok := j.entryByID[entryID]
	if !ok {
		return EntryState{}, false
	}
	entry := j.entries[index]
	return EntryState{
		EntryID:      entry.spec.EntryID,
		AssertionKey: entry.spec.AssertionKey,
		Index:        entry.index,
		Rewritten:    entry.rewritten,
		Unlocked:     entry.unlocked,
	}, true
}

// Entries returns all testimony entries ordered by index.
func (j *TestimonyContradictionJudge) Entries() []EntryState {
	j.mu.Lock()
	defer j.mu.Unlock()

	entries := make([]EntryState, 0, len(j.entries))
	for _, entry := range j.entries {
		entries = append(entries, EntryState{
			EntryID:      entry.spec.EntryID,
			AssertionKey: entry.spec.AssertionKey,
			Index:        entry.index,
			Rewritten:    entry.rewritten,
			Unlocked:     entry.unlocked,
		})
	}
	return entries
}

// Mistakes returns the current mistake count of the session.
func (j *TestimonyContradictionJudge) Mistakes() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.mistakes
}

// EvidenceAvailable reports whether one evidence item can still be used in the
// current session.
func (j *TestimonyContradictionJudge) EvidenceAvailable(evidenceID string) (bool, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	index, ok := j.evidenceByID[evidenceID]
	if !ok {
		return false, ErrEvidenceNotFound
	}
	return !j.evidence[index].used, nil
}

// Status returns the current session status.
func (j *TestimonyContradictionJudge) Status() SessionStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status
}

// Stats reports entries, rewrites, registered evidence and used evidence.
func (j *TestimonyContradictionJudge) Stats() JudgeStats {
	j.mu.Lock()
	defer j.mu.Unlock()

	stats := JudgeStats{
		Entries:      len(j.entries),
		Evidence:     len(j.evidence),
		MistakeLimit: j.cfg.MistakeLimit,
	}
	for _, entry := range j.entries {
		if entry.rewritten {
			stats.Rewritten++
		}
	}
	for _, evidence := range j.evidence {
		if evidence.used {
			stats.UsedEvidence++
		}
	}
	return stats
}

// Snapshot exports the full judge state.
func (j *TestimonyContradictionJudge) Snapshot() ([]byte, error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	envelope := snapshotEnvelope{
		Magic:     snapshotMagic,
		Version:   snapshotVersion,
		Config:    j.cfg,
		Status:    j.status,
		LastFrame: j.lastFrame,
		FrameSeen: j.frameSeen,
		Mistakes:  j.mistakes,
		Entries:   make([]snapshotEntry, 0, len(j.entries)),
		Evidence:  make([]snapshotEvidence, 0, len(j.evidence)),
		Baseline:  j.baseline,
	}

	for _, entry := range j.entries {
		envelope.Entries = append(envelope.Entries, snapshotEntry{
			EntryID:      entry.spec.EntryID,
			AssertionKey: entry.spec.AssertionKey,
			Index:        entry.index,
			Rewritten:    entry.rewritten,
			Unlocked:     entry.unlocked,
		})
	}
	for _, evidence := range j.evidence {
		envelope.Evidence = append(envelope.Evidence, snapshotEvidence{
			EvidenceID:       evidence.id,
			ContradictionKey: evidence.contradictionKey,
			Used:             evidence.used,
		})
	}

	return json.Marshal(envelope)
}

// Restore replaces the whole judge state from a snapshot.
func (j *TestimonyContradictionJudge) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshot(&envelope) {
		return ErrBadSnapshot
	}

	j.mu.Lock()
	defer j.mu.Unlock()

	entries := make([]*entryRecord, len(envelope.Entries))
	entryByID := make(map[string]int, len(envelope.Entries))
	for i, snapshotEntry := range envelope.Entries {
		entries[i] = &entryRecord{
			spec: EntrySpec{
				EntryID:      snapshotEntry.EntryID,
				AssertionKey: snapshotEntry.AssertionKey,
			},
			index:     snapshotEntry.Index,
			rewritten: snapshotEntry.Rewritten,
			unlocked:  snapshotEntry.Unlocked,
		}
		entryByID[snapshotEntry.EntryID] = i
	}

	evidence := make([]*evidenceRecord, len(envelope.Evidence))
	evidenceByID := make(map[string]int, len(envelope.Evidence))
	for i, snapshotEvidence := range envelope.Evidence {
		evidence[i] = &evidenceRecord{
			id:               snapshotEvidence.EvidenceID,
			contradictionKey: snapshotEvidence.ContradictionKey,
			used:             snapshotEvidence.Used,
		}
		evidenceByID[snapshotEvidence.EvidenceID] = i
	}

	j.cfg = envelope.Config
	j.entries = entries
	j.entryByID = entryByID
	j.evidence = evidence
	j.evidenceByID = evidenceByID
	j.status = envelope.Status
	j.lastFrame = envelope.LastFrame
	j.frameSeen = envelope.FrameSeen
	j.mistakes = envelope.Mistakes
	j.baseline = envelope.Baseline
	return nil
}

func (j *TestimonyContradictionJudge) settleRequestLocked(request PresentRequest, result *PresentResult) {
	result.Mistakes = j.mistakes

	entryIndex, entryExists := j.entryByID[request.EntryID]
	if !entryExists {
		result.Reason = ErrEntryNotFound.Error()
		return
	}
	entry := j.entries[entryIndex]

	if entry.rewritten {
		result.Reason = ErrEntryRewritten.Error()
		return
	}
	if !entry.unlocked {
		result.Reason = ErrEntryLocked.Error()
		return
	}

	evidenceIndex, evidenceExists := j.evidenceByID[request.EvidenceID]
	if !evidenceExists {
		result.Reason = ErrEvidenceNotFound.Error()
		return
	}
	evidence := j.evidence[evidenceIndex]

	if evidence.used {
		result.Reason = ErrEvidenceUsed.Error()
		return
	}

	if evidence.contradictionKey != entry.spec.AssertionKey {
		j.mistakes++
		result.Mistake = true
		result.Mistakes = j.mistakes
		result.Reason = reasonKeyMismatch
		if j.mistakes >= j.cfg.MistakeLimit {
			result.Voided = true
		}
		return
	}

	evidence.used = true
	entry.rewritten = true
	if entry.index+1 < len(j.entries) {
		nextEntry := j.entries[entry.index+1]
		nextEntry.unlocked = true
		result.UnlockedEntry = nextEntry.spec.EntryID
	}

	result.Applied = true
	result.Matched = true
	result.Rewritten = true
	result.Mistakes = j.mistakes
	result.Reason = ""
}

func (j *TestimonyContradictionJudge) allEntriesRewrittenLocked() bool {
	if len(j.entries) == 0 {
		return false
	}
	for _, entry := range j.entries {
		if !entry.rewritten {
			return false
		}
	}
	return true
}

func (j *TestimonyContradictionJudge) captureBaselineLocked() *sessionSnapshot {
	baseline := &sessionSnapshot{
		Entries:  make([]snapshotEntry, 0, len(j.entries)),
		Evidence: make([]snapshotEvidence, 0, len(j.evidence)),
	}
	for _, entry := range j.entries {
		baseline.Entries = append(baseline.Entries, snapshotEntry{
			EntryID:      entry.spec.EntryID,
			AssertionKey: entry.spec.AssertionKey,
			Index:        entry.index,
			Rewritten:    entry.rewritten,
			Unlocked:     entry.unlocked,
		})
	}
	for _, evidence := range j.evidence {
		baseline.Evidence = append(baseline.Evidence, snapshotEvidence{
			EvidenceID:       evidence.id,
			ContradictionKey: evidence.contradictionKey,
			Used:             evidence.used,
		})
	}
	return baseline
}

func (j *TestimonyContradictionJudge) restoreBaselineLocked() {
	if j.baseline != nil {
		for i, wanted := range j.baseline.Entries {
			if i >= len(j.entries) {
				break
			}
			entry := j.entries[i]
			entry.spec.EntryID = wanted.EntryID
			entry.spec.AssertionKey = wanted.AssertionKey
			entry.index = wanted.Index
			entry.rewritten = wanted.Rewritten
			entry.unlocked = wanted.Unlocked
		}
		for i, wanted := range j.baseline.Evidence {
			if i >= len(j.evidence) {
				break
			}
			j.evidence[i].used = wanted.Used
		}
	} else {
		for i, entry := range j.entries {
			entry.rewritten = false
			entry.unlocked = i == 0
		}
		for _, evidence := range j.evidence {
			evidence.used = false
		}
	}
	j.mistakes = 0
}

func validSnapshot(envelope *snapshotEnvelope) bool {
	if envelope == nil || envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return false
	}

	switch envelope.Status {
	case StatusIdle, StatusActive, StatusVoided, StatusCompleted:
	default:
		return false
	}

	entryIDs := make(map[string]struct{}, len(envelope.Entries))
	assertionKeys := make(map[string]struct{}, len(envelope.Entries))
	for i, entry := range envelope.Entries {
		if strings.TrimSpace(entry.EntryID) == "" || strings.TrimSpace(entry.AssertionKey) == "" || entry.Index != i {
			return false
		}
		if _, exists := entryIDs[entry.EntryID]; exists {
			return false
		}
		if _, exists := assertionKeys[entry.AssertionKey]; exists {
			return false
		}
		entryIDs[entry.EntryID] = struct{}{}
		assertionKeys[entry.AssertionKey] = struct{}{}
	}

	evidenceIDs := make(map[string]struct{}, len(envelope.Evidence))
	for _, evidence := range envelope.Evidence {
		if strings.TrimSpace(evidence.EvidenceID) == "" || strings.TrimSpace(evidence.ContradictionKey) == "" {
			return false
		}
		if _, exists := evidenceIDs[evidence.EvidenceID]; exists {
			return false
		}
		evidenceIDs[evidence.EvidenceID] = struct{}{}
	}

	if envelope.Baseline != nil {
		if len(envelope.Baseline.Entries) != len(envelope.Entries) ||
			len(envelope.Baseline.Evidence) != len(envelope.Evidence) {
			return false
		}
		for i, entry := range envelope.Baseline.Entries {
			if entry.EntryID != envelope.Entries[i].EntryID ||
				entry.AssertionKey != envelope.Entries[i].AssertionKey ||
				entry.Index != i {
				return false
			}
		}
		for i, evidence := range envelope.Baseline.Evidence {
			if evidence.EvidenceID != envelope.Evidence[i].EvidenceID ||
				evidence.ContradictionKey != envelope.Evidence[i].ContradictionKey {
				return false
			}
		}
	}

	return true
}
