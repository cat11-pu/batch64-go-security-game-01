package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while collecting pause votes and resuming a match.
var (
	ErrInvalidConfig    = errors.New("invalid pause config")
	ErrInvalidRoster    = errors.New("invalid pause roster")
	ErrInvalidRequest   = errors.New("invalid pause request")
	ErrUnknownPeer      = errors.New("pause peer not online")
	ErrUnknownRequest   = errors.New("pause request not active")
	ErrFrameOrder       = errors.New("pause frame order violated")
	ErrVoteClosed       = errors.New("pause vote window closed")
	ErrMatchNotRunning  = errors.New("match is not running")
	ErrPauseBudget      = errors.New("pause budget exhausted")
	ErrResumeInProgress = errors.New("resume countdown in progress")
	ErrNotResuming      = errors.New("match is not resuming")
	ErrNotPaused        = errors.New("match is not paused")
	ErrBadSnapshot      = errors.New("malformed pause snapshot")
)

// Match states of the pause arbiter.
const (
	MatchRunning  = "running"
	MatchVoting   = "voting"
	MatchPaused   = "paused"
	MatchResuming = "resuming"
)

const pauseSnapshotVersion = 1

// PauseConfig carries the vote window, thresholds and pause budgets.
type PauseConfig struct {
	VoteWindowFrames      int
	VoteThreshold         int
	ResumeCountdownFrames int
	MaxPausesPerMatch     int
	MaxPauseFrames        int
}

// PauseRequest is one pause request and its vote tally.
type PauseRequest struct {
	RequestID     int
	Initiator     string
	StartFrame    int
	DeadlineFrame int
	YesVotes      int
	State         string
}

// PauseStatus reports the match state and the current pause counters.
type PauseStatus struct {
	State           string
	ActiveRequest   int
	YesVotes        int
	PauseFramesLeft int
	CountdownLeft   int
	PausesUsed      int
	GateOpen        bool
}

// PauseStats reports cumulative counters.
type PauseStats struct {
	Requests       int
	Merged         int
	Passed         int
	Voided         int
	Rejected       int
	InputsBuffered int
}

type pauseSnapshot struct {
	Version         int           `json:"version"`
	Config          PauseConfig   `json:"config"`
	Phase           string        `json:"phase"`
	Roster          []string      `json:"roster"`
	LastFrame       int           `json:"last_frame"`
	BudgetCursor    int           `json:"budget_cursor"`
	Request         *PauseRequest `json:"request"`
	VotePeers       []string      `json:"vote_peers"`
	ConfirmedPeers  []string      `json:"confirmed_peers"`
	PauseFramesLeft int           `json:"pause_frames_left"`
	CountdownLeft   int           `json:"countdown_left"`
	PausesUsed      int           `json:"pauses_used"`
	Inputs          []int         `json:"inputs"`
	Stats           PauseStats    `json:"stats"`
}

// PauseVoteArbiter owns the online roster, pause votes, the frame gate and the
// buffered inputs of one match.
type PauseVoteArbiter struct {
	cfg PauseConfig
	mu  sync.Mutex

	phase         string
	roster        []string
	online        map[string]struct{}
	lastFrame     int
	budgetCursor  int
	request       *PauseRequest
	votePeers     map[string]struct{}
	confirmed     map[string]struct{}
	pauseLeft     int
	countdownLeft int
	pausesUsed    int
	inputs        []int
	stats         PauseStats
}

// NewPauseVoteArbiter builds an empty arbiter with the given bounds.
func NewPauseVoteArbiter(cfg PauseConfig) (*PauseVoteArbiter, error) {
	if err := validatePauseConfig(cfg); err != nil {
		return nil, err
	}
	return &PauseVoteArbiter{
		cfg:       cfg,
		phase:     MatchRunning,
		online:    make(map[string]struct{}),
		votePeers: make(map[string]struct{}),
		confirmed: make(map[string]struct{}),
	}, nil
}

// Config returns the limits the arbiter was built with.
func (a *PauseVoteArbiter) Config() PauseConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetOnline replaces the online peer roster.
func (a *PauseVoteArbiter) SetOnline(peerIDs []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	roster, online, err := validatePauseRoster(peerIDs, a.cfg.VoteThreshold)
	if err != nil {
		return err
	}
	a.roster = roster
	a.online = online
	return nil
}

// BeginRequest starts one pause vote or merges it into the active vote.
func (a *PauseVoteArbiter) BeginRequest(requestID int, initiator string, frame int) (PauseRequest, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if requestID <= 0 {
		a.stats.Rejected++
		return PauseRequest{}, ErrInvalidRequest
	}
	if !a.isOnlineLocked(initiator) {
		a.stats.Rejected++
		return PauseRequest{}, ErrUnknownPeer
	}
	if frame < a.lastFrame {
		a.stats.Rejected++
		return PauseRequest{}, ErrFrameOrder
	}

	if a.phase == MatchVoting && a.request != nil && a.request.RequestID == requestID {
		a.stats.Merged++
		a.lastFrame = frame
		return *a.request, nil
	}

	if a.phase == MatchResuming {
		a.stats.Rejected++
		return PauseRequest{}, ErrResumeInProgress
	}
	if a.phase != MatchRunning {
		a.stats.Rejected++
		return PauseRequest{}, ErrMatchNotRunning
	}
	if a.pausesUsed >= a.cfg.MaxPausesPerMatch {
		a.stats.Rejected++
		return PauseRequest{}, ErrPauseBudget
	}

	request := PauseRequest{
		RequestID:     requestID,
		Initiator:     initiator,
		StartFrame:    frame,
		DeadlineFrame: frame + a.cfg.VoteWindowFrames,
		YesVotes:      0,
		State:         MatchVoting,
	}
	a.request = &request
	a.votePeers = make(map[string]struct{})
	a.confirmed = make(map[string]struct{})
	a.phase = MatchVoting
	a.lastFrame = frame
	a.budgetCursor = frame
	a.stats.Requests++

	return request, nil
}

// Vote records one online peer vote for the active request.
func (a *PauseVoteArbiter) Vote(requestID int, peerID string, frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.phase != MatchVoting || a.request == nil || a.request.RequestID != requestID {
		a.stats.Rejected++
		return ErrUnknownRequest
	}
	if !a.isOnlineLocked(peerID) {
		a.stats.Rejected++
		return ErrUnknownPeer
	}
	if frame > a.request.DeadlineFrame {
		a.stats.Rejected++
		return ErrVoteClosed
	}

	if frame > a.lastFrame {
		a.lastFrame = frame
	}
	if _, duplicate := a.votePeers[peerID]; duplicate {
		return nil
	}

	a.votePeers[peerID] = struct{}{}
	a.request.YesVotes = len(a.votePeers)
	if a.request.YesVotes < a.cfg.VoteThreshold {
		return nil
	}

	a.activatePauseLocked(frame)
	return nil
}

// Advance moves the match clock and resolves voting, pause and resume phases.
func (a *PauseVoteArbiter) Advance(frame int) (PauseStatus, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if frame < a.lastFrame {
		return PauseStatus{}, ErrFrameOrder
	}
	a.lastFrame = frame

	switch a.phase {
	case MatchRunning:
		// No phase timer is active.
	case MatchVoting:
		if a.request != nil && frame > a.request.DeadlineFrame {
			a.voidRequestLocked()
		}
	case MatchPaused:
		elapsed := frame - a.budgetCursor
		if elapsed < 0 {
			elapsed = 0
		}
		a.pauseLeft -= elapsed
		if a.pauseLeft <= 0 {
			a.pauseLeft = 0
			a.phase = MatchResuming
			if a.request != nil {
				a.request.State = MatchResuming
			}
			a.countdownLeft = a.cfg.ResumeCountdownFrames
			a.budgetCursor = frame
			a.confirmed = make(map[string]struct{})
		} else {
			a.budgetCursor = frame
		}
	case MatchResuming:
		elapsed := frame - a.budgetCursor
		if elapsed < 0 {
			elapsed = 0
		}
		a.countdownLeft -= elapsed
		if a.countdownLeft < 0 {
			a.countdownLeft = 0
		}
		a.budgetCursor = frame
		if a.countdownLeft == 0 && a.allCurrentPeersConfirmedLocked() {
			a.completeResumeLocked()
		}
	}

	return a.statusLocked(), nil
}

// ConfirmResume records one online peer confirmation of the resume.
func (a *PauseVoteArbiter) ConfirmResume(peerID string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.phase != MatchResuming {
		return ErrNotResuming
	}
	if !a.isOnlineLocked(peerID) {
		return ErrUnknownPeer
	}

	a.confirmed[peerID] = struct{}{}
	if a.countdownLeft == 0 && a.allCurrentPeersConfirmedLocked() {
		a.completeResumeLocked()
	}
	return nil
}

// SubmitInput buffers one input value while the frame gate is closed.
func (a *PauseVoteArbiter) SubmitInput(peerID string, value int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.phase != MatchPaused && a.phase != MatchResuming {
		return ErrNotPaused
	}
	if !a.isOnlineLocked(peerID) {
		return ErrUnknownPeer
	}

	a.inputs = append(a.inputs, value)
	a.stats.InputsBuffered++
	return nil
}

// Inputs returns the buffered input values in submission order.
func (a *PauseVoteArbiter) Inputs() []int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]int(nil), a.inputs...)
}

// Status reports the current match state and pause counters.
func (a *PauseVoteArbiter) Status() PauseStatus {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.statusLocked()
}

// Stats reports cumulative counters.
func (a *PauseVoteArbiter) Stats() PauseStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Snapshot exports the match state, votes, counters and buffered inputs.
func (a *PauseVoteArbiter) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := pauseSnapshot{
		Version:         pauseSnapshotVersion,
		Config:          a.cfg,
		Phase:           a.phase,
		Roster:          append([]string(nil), a.roster...),
		LastFrame:       a.lastFrame,
		BudgetCursor:    a.budgetCursor,
		Request:         clonePauseRequest(a.request),
		VotePeers:       sortedKeys(a.votePeers),
		ConfirmedPeers:  sortedKeys(a.confirmed),
		PauseFramesLeft: a.pauseLeft,
		CountdownLeft:   a.countdownLeft,
		PausesUsed:      a.pausesUsed,
		Inputs:          append([]int(nil), a.inputs...),
		Stats:           a.stats,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *PauseVoteArbiter) Restore(data []byte) error {
	payload, err := decodePauseSnapshot(data)
	if err != nil {
		return err
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = payload.Config
	a.phase = payload.Phase
	a.roster = append([]string(nil), payload.Roster...)
	a.online = make(map[string]struct{}, len(a.roster))
	for _, peerID := range a.roster {
		a.online[peerID] = struct{}{}
	}
	a.lastFrame = payload.LastFrame
	a.budgetCursor = payload.BudgetCursor
	a.request = clonePauseRequest(payload.Request)
	a.votePeers = make(map[string]struct{}, len(payload.VotePeers))
	for _, peerID := range payload.VotePeers {
		a.votePeers[peerID] = struct{}{}
	}
	a.confirmed = make(map[string]struct{}, len(payload.ConfirmedPeers))
	for _, peerID := range payload.ConfirmedPeers {
		a.confirmed[peerID] = struct{}{}
	}
	a.pauseLeft = payload.PauseFramesLeft
	a.countdownLeft = payload.CountdownLeft
	a.pausesUsed = payload.PausesUsed
	a.inputs = append([]int(nil), payload.Inputs...)
	a.stats = payload.Stats
	return nil
}

func validatePauseConfig(cfg PauseConfig) error {
	if cfg.VoteWindowFrames < 1 ||
		cfg.VoteThreshold < 1 ||
		cfg.ResumeCountdownFrames < 1 ||
		cfg.MaxPausesPerMatch < 1 ||
		cfg.MaxPauseFrames < 1 {
		return ErrInvalidConfig
	}
	return nil
}

func validatePauseRoster(peerIDs []string, threshold int) ([]string, map[string]struct{}, error) {
	if len(peerIDs) == 0 {
		return nil, nil, ErrInvalidRoster
	}

	roster := make([]string, 0, len(peerIDs))
	online := make(map[string]struct{}, len(peerIDs))
	for _, peerID := range peerIDs {
		if strings.TrimSpace(peerID) == "" {
			return nil, nil, ErrInvalidRoster
		}
		if _, exists := online[peerID]; exists {
			return nil, nil, ErrInvalidRoster
		}
		online[peerID] = struct{}{}
		roster = append(roster, peerID)
	}
	if threshold > len(roster) {
		return nil, nil, ErrInvalidRoster
	}
	return roster, online, nil
}

func (a *PauseVoteArbiter) isOnlineLocked(peerID string) bool {
	_, ok := a.online[peerID]
	return ok
}

func (a *PauseVoteArbiter) statusLocked() PauseStatus {
	status := PauseStatus{
		State:           a.phase,
		PauseFramesLeft: a.pauseLeft,
		CountdownLeft:   a.countdownLeft,
		PausesUsed:      a.pausesUsed,
		GateOpen:        a.phase == MatchRunning || a.phase == MatchVoting,
	}
	if a.request != nil {
		status.ActiveRequest = a.request.RequestID
		status.YesVotes = len(a.votePeers)
	}
	return status
}

func (a *PauseVoteArbiter) activatePauseLocked(frame int) {
	a.phase = MatchPaused
	if a.request != nil {
		a.request.State = MatchPaused
		a.request.YesVotes = len(a.votePeers)
	}
	a.pausesUsed++
	a.pauseLeft = a.cfg.MaxPauseFrames
	a.countdownLeft = 0
	a.budgetCursor = frame
	a.confirmed = make(map[string]struct{})
	a.stats.Passed++
}

func (a *PauseVoteArbiter) voidRequestLocked() {
	a.phase = MatchRunning
	a.request = nil
	a.votePeers = make(map[string]struct{})
	a.confirmed = make(map[string]struct{})
	a.pauseLeft = 0
	a.countdownLeft = 0
	a.stats.Voided++
}

func (a *PauseVoteArbiter) completeResumeLocked() {
	a.phase = MatchRunning
	a.request = nil
	a.votePeers = make(map[string]struct{})
	a.confirmed = make(map[string]struct{})
	a.pauseLeft = 0
	a.countdownLeft = 0
}

func (a *PauseVoteArbiter) allCurrentPeersConfirmedLocked() bool {
	for _, peerID := range a.roster {
		if _, ok := a.confirmed[peerID]; !ok {
			return false
		}
	}
	return len(a.roster) > 0
}

func clonePauseRequest(request *PauseRequest) *PauseRequest {
	if request == nil {
		return nil
	}
	cloned := *request
	return &cloned
}

func sortedKeys(values map[string]struct{}) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func decodePauseSnapshot(data []byte) (pauseSnapshot, error) {
	var payload pauseSnapshot
	if len(data) == 0 {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if payload.Version != pauseSnapshotVersion {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if err := validatePauseConfig(payload.Config); err != nil {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if err := validateSnapshotRoster(payload.Roster, payload.Config.VoteThreshold); err != nil {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if payload.LastFrame < 0 || payload.BudgetCursor < 0 || payload.PauseFramesLeft < 0 ||
		payload.CountdownLeft < 0 || payload.PausesUsed < 0 || payload.Stats.Requests < 0 ||
		payload.Stats.Merged < 0 || payload.Stats.Passed < 0 || payload.Stats.Voided < 0 ||
		payload.Stats.Rejected < 0 || payload.Stats.InputsBuffered < 0 {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if payload.PauseFramesLeft > payload.Config.MaxPauseFrames ||
		payload.CountdownLeft > payload.Config.ResumeCountdownFrames ||
		payload.PausesUsed > payload.Config.MaxPausesPerMatch {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if !validSnapshotPhase(payload.Phase) {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if err := validateSnapshotRequest(payload); err != nil {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if err := validateSnapshotPeerLists(payload); err != nil {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if payload.Stats.Passed != payload.PausesUsed {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	if payload.Stats.InputsBuffered < len(payload.Inputs) {
		return pauseSnapshot{}, ErrBadSnapshot
	}
	return payload, nil
}

func validSnapshotPhase(phase string) bool {
	switch phase {
	case MatchRunning, MatchVoting, MatchPaused, MatchResuming:
		return true
	default:
		return false
	}
}

func validateSnapshotRoster(peerIDs []string, threshold int) error {
	if len(peerIDs) == 0 {
		return nil
	}
	_, _, err := validatePauseRoster(peerIDs, threshold)
	return err
}

func validateSnapshotRequest(payload pauseSnapshot) error {
	switch payload.Phase {
	case MatchRunning:
		if payload.Request != nil || len(payload.VotePeers) != 0 || len(payload.ConfirmedPeers) != 0 ||
			payload.PauseFramesLeft != 0 || payload.CountdownLeft != 0 {
			return ErrBadSnapshot
		}
	case MatchVoting:
		request := payload.Request
		if request == nil || request.RequestID <= 0 || request.Initiator == "" ||
			request.State != MatchVoting || request.StartFrame < 0 ||
			request.DeadlineFrame != request.StartFrame+payload.Config.VoteWindowFrames ||
			request.YesVotes != len(payload.VotePeers) {
			return ErrBadSnapshot
		}
		if payload.PauseFramesLeft != 0 || payload.CountdownLeft != 0 || len(payload.ConfirmedPeers) != 0 {
			return ErrBadSnapshot
		}
	case MatchPaused:
		request := payload.Request
		if request == nil || request.RequestID <= 0 || request.Initiator == "" ||
			request.State != MatchPaused || request.StartFrame < 0 ||
			request.DeadlineFrame != request.StartFrame+payload.Config.VoteWindowFrames ||
			request.YesVotes != len(payload.VotePeers) || len(payload.VotePeers) < payload.Config.VoteThreshold {
			return ErrBadSnapshot
		}
		if payload.PauseFramesLeft <= 0 || payload.CountdownLeft != 0 || len(payload.ConfirmedPeers) != 0 ||
			payload.PausesUsed == 0 {
			return ErrBadSnapshot
		}
	case MatchResuming:
		request := payload.Request
		if request == nil || request.RequestID <= 0 || request.Initiator == "" ||
			request.State != MatchResuming || request.StartFrame < 0 ||
			request.DeadlineFrame != request.StartFrame+payload.Config.VoteWindowFrames ||
			request.YesVotes != len(payload.VotePeers) || len(payload.VotePeers) < payload.Config.VoteThreshold {
			return ErrBadSnapshot
		}
		if payload.PauseFramesLeft != 0 || payload.PausesUsed == 0 {
			return ErrBadSnapshot
		}
	}
	return nil
}

func validateSnapshotPeerLists(payload pauseSnapshot) error {
	if hasDuplicateString(payload.VotePeers) || hasDuplicateString(payload.ConfirmedPeers) {
		return ErrBadSnapshot
	}
	for _, peerID := range payload.VotePeers {
		if strings.TrimSpace(peerID) == "" {
			return ErrBadSnapshot
		}
	}
	for _, peerID := range payload.ConfirmedPeers {
		if strings.TrimSpace(peerID) == "" {
			return ErrBadSnapshot
		}
	}
	return nil
}

func hasDuplicateString(values []string) bool {
	seen := make(map[string]struct{}, len(values))
	for _, value := range values {
		if _, exists := seen[value]; exists {
			return true
		}
		seen[value] = struct{}{}
	}
	return false
}
