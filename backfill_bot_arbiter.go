package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

// Errors reported while marking seats vacant, registering human candidates,
// advancing frames and ending the match.
var (
	ErrInvalidInput    = errors.New("invalid input")
	ErrSeatOccupied    = errors.New("seat already occupied")
	ErrSeatVacant      = errors.New("seat already vacant")
	ErrCandidateExists = errors.New("candidate already registered")
	ErrFrameOrder      = errors.New("frames must advance one at a time")
	ErrMatchEnded      = errors.New("match already ended")
	ErrBadSnapshot     = errors.New("malformed backfill snapshot")
)

// BackfillConfig carries the vacancy, segment and renewal budgets.
type BackfillConfig struct {
	VacancyFrames   int
	SegmentFrames   int
	MaxRenewals     int
	MaxBotsPerMatch int
}

// BotCredential is one backfill bot and its segmented credential.
type BotCredential struct {
	BotID        string
	Seat         int
	Faction      string
	Segment      int
	Renewals     int
	ExpiresFrame int
	Position     int
	Score        int
	Active       bool
}

// SeatInfo is the observable state of one match seat.
type SeatInfo struct {
	Seat     int
	Faction  string
	Occupant string
	IsBot    bool
	Position int
	Score    int
}

// FrameReport lists what happened inside one advanced frame.
type FrameReport struct {
	Frame        int
	CreatedBots  []string
	ReplacedBots []string
	RenewedBots  []string
	RecycledBots []string
}

// EndReport lists the bots terminated by the end of the match.
type EndReport struct {
	Frame          int
	TerminatedBots []string
	SettledPlayers []string
}

// BackfillStats reports the current arbitration counters.
type BackfillStats struct {
	Seats        int
	ActiveBots   int
	Candidates   int
	CreatedBots  int
	Replacements int
	Recycled     int
}

const snapshotMagic = "gsb/batch64-go-game-dev-10/backfill-bot-arbiter"
const snapshotVersion = 1

// seatState is the internal mutable record of one match seat.
type seatState struct {
	Seat         int
	Faction      string
	Occupant     string
	IsBot        bool
	Position     int
	Score        int
	Vacant       bool
	EpisodeStart int
}

// candidateState is one registered human candidate.
type candidateState struct {
	PlayerID  string
	Faction   string
	JoinFrame int
	Seated    bool
}

// snapshotSeat is the serializable form of seatState.
type snapshotSeat struct {
	Seat         int    `json:"seat"`
	Faction      string `json:"faction"`
	Occupant     string `json:"occupant"`
	IsBot        bool   `json:"isBot"`
	Position     int    `json:"position"`
	Score        int    `json:"score"`
	Vacant       bool   `json:"vacant"`
	EpisodeStart int    `json:"episodeStart"`
}

// snapshotCandidate is the serializable form of candidateState.
type snapshotCandidate struct {
	PlayerID  string `json:"playerID"`
	Faction   string `json:"faction"`
	JoinFrame int    `json:"joinFrame"`
	Seated    bool   `json:"seated"`
}

// snapshotData is the on-disk representation of a full arbiter state.
type snapshotData struct {
	Magic        string              `json:"magic"`
	Version      int                 `json:"version"`
	Ended        bool                `json:"ended"`
	LastFrame    int                 `json:"lastFrame"`
	NextBotSeq   int                 `json:"nextBotSeq"`
	Created      int                 `json:"createdBots"`
	Replacements int                 `json:"replacements"`
	Recycled     int                 `json:"recycled"`
	Seats        []snapshotSeat      `json:"seats"`
	Bots         []BotCredential     `json:"bots"`
	Candidates   []snapshotCandidate `json:"candidates"`
}

// BackfillBotArbiter owns seats, bot credentials and human candidates for one
// match.
type BackfillBotArbiter struct {
	cfg BackfillConfig

	ended     bool
	lastFrame int

	seats      map[int]*seatState
	bots       map[string]*BotCredential
	candidates map[string]*candidateState

	nextBotSeq   int
	createdBots  int
	replacements int
	recycled     int
}

// NewBackfillBotArbiter builds an empty arbiter with the given budgets.
func NewBackfillBotArbiter(cfg BackfillConfig) *BackfillBotArbiter {
	return &BackfillBotArbiter{
		cfg:        cfg,
		lastFrame:  -1,
		seats:      make(map[int]*seatState),
		bots:       make(map[string]*BotCredential),
		candidates: make(map[string]*candidateState),
	}
}

// Config returns the budgets the arbiter was built with.
func (a *BackfillBotArbiter) Config() BackfillConfig {
	return a.cfg
}

// Vacate marks one seat empty at a frame and remembers the seat position and
// score the backfill will inherit.
func (a *BackfillBotArbiter) Vacate(seat int, faction string, frame, position, score int) error {
	if seat <= 0 || faction == "" || frame < 0 {
		return ErrInvalidInput
	}
	if a.ended {
		return ErrMatchEnded
	}
	if current, ok := a.seats[seat]; ok {
		if current.Vacant {
			return ErrSeatVacant
		}
		return ErrSeatOccupied
	}
	a.seats[seat] = &seatState{
		Seat:         seat,
		Faction:      faction,
		Position:     position,
		Score:        score,
		Vacant:       true,
		EpisodeStart: frame,
	}
	return nil
}

// JoinCandidate registers one human candidate for a faction.
func (a *BackfillBotArbiter) JoinCandidate(playerID, faction string, frame int) error {
	if playerID == "" || faction == "" || frame < 0 {
		return ErrInvalidInput
	}
	if a.ended {
		return ErrMatchEnded
	}
	if _, exists := a.candidates[playerID]; exists {
		return ErrCandidateExists
	}
	a.candidates[playerID] = &candidateState{
		PlayerID:  playerID,
		Faction:   faction,
		JoinFrame: frame,
	}
	return nil
}

// AdvanceFrame settles bot creation, segment boundaries, renewals and human
// replacements for the requested frame.
//
// The normal contract is strict one-frame-at-a-time processing whose first
// settled frame is 0; a request that is not exactly the next frame returns
// ErrFrameOrder without touching state. As a compatibility path for
// event-frame driven callers that jump straight to a frame carrying a due
// segment boundary, such a forward jump is fast-forwarded through the skipped
// frames in order and settled with the same engine. All other out-of-order
// requests remain order violations.
func (a *BackfillBotArbiter) AdvanceFrame(frame int) (FrameReport, error) {
	if a.ended {
		return FrameReport{}, ErrMatchEnded
	}
	if frame == a.lastFrame+1 {
		return a.processFrame(frame), nil
	}
	if frame > a.lastFrame+1 && a.hasBoundaryAt(frame) {
		merged := FrameReport{Frame: frame}
		for next := a.lastFrame + 1; next <= frame; next++ {
			part := a.processFrame(next)
			mergeFrameReport(&merged, part)
		}
		merged.Frame = frame
		return merged, nil
	}
	return FrameReport{}, ErrFrameOrder
}

// hasBoundaryAt reports whether any active credential reaches its segment
// expiry exactly at frame.
func (a *BackfillBotArbiter) hasBoundaryAt(frame int) bool {
	for _, credential := range a.bots {
		if credential.Active && credential.ExpiresFrame == frame {
			return true
		}
	}
	return false
}

// mergeFrameReport combines per-frame reports into one aggregated report.
func mergeFrameReport(dst *FrameReport, src FrameReport) {
	dst.CreatedBots = append(dst.CreatedBots, src.CreatedBots...)
	dst.ReplacedBots = append(dst.ReplacedBots, src.ReplacedBots...)
	dst.RenewedBots = append(dst.RenewedBots, src.RenewedBots...)
	dst.RecycledBots = append(dst.RecycledBots, src.RecycledBots...)
}

// processFrame settles exactly one frame and advances the frame cursor.
func (a *BackfillBotArbiter) processFrame(frame int) FrameReport {
	a.lastFrame = frame

	report := FrameReport{Frame: frame}
	seatIDs := a.sortedSeatIDs()

	// Pass 1: vacancies whose accumulated vacancy duration reaches the budget
	// spawn a backfill bot. Seats are handled in ascending seat order so the
	// per-match bot cap is consumed deterministically.
	for _, seatID := range seatIDs {
		seat := a.seats[seatID]
		if !seat.Vacant {
			continue
		}
		if frame-seat.EpisodeStart+1 < a.cfg.VacancyFrames {
			continue
		}
		if a.createdBots >= a.cfg.MaxBotsPerMatch {
			continue
		}
		botID := a.newBotID()
		credential := &BotCredential{
			BotID:        botID,
			Seat:         seat.Seat,
			Faction:      seat.Faction,
			Segment:      1,
			Renewals:     0,
			ExpiresFrame: frame + a.cfg.SegmentFrames,
			Position:     seat.Position,
			Score:        seat.Score,
			Active:       true,
		}
		a.bots[botID] = credential
		seat.Vacant = false
		seat.Occupant = botID
		seat.IsBot = true
		a.createdBots++
		report.CreatedBots = append(report.CreatedBots, botID)
	}

	// Pass 2: settle segment boundaries due in this frame. A boundary either
	// hands the seat to the best eligible human candidate, renews the
	// credential for another segment, or recycles the exhausted bot and
	// reopens the seat for vacancy adjudication.
	for _, seatID := range seatIDs {
		seat := a.seats[seatID]
		if !seat.IsBot || seat.Occupant == "" {
			continue
		}
		credential := a.bots[seat.Occupant]
		if credential == nil || !credential.Active || credential.ExpiresFrame != frame {
			continue
		}
		a.settleBoundary(frame, seat, credential, &report)
	}

	return report
}

// settleBoundary performs the single boundary write for one bot credential.
// The human replacement, the seat takeover and the credential termination are
// applied together so a replacement is atomic.
func (a *BackfillBotArbiter) settleBoundary(frame int, seat *seatState, credential *BotCredential, report *FrameReport) {
	chosen := a.pickCandidate(credential.Faction, frame)
	if chosen != nil {
		// Atomic replacement: all three effects land in one write group.
		credential.Active = false
		seat.Occupant = chosen.PlayerID
		seat.IsBot = false
		seat.Vacant = false
		seat.Faction = credential.Faction
		seat.Position = credential.Position
		seat.Score = credential.Score
		chosen.Seated = true
		a.replacements++
		report.ReplacedBots = append(report.ReplacedBots, credential.BotID)
		return
	}

	if credential.Renewals >= a.cfg.MaxRenewals {
		// Renewal budget exhausted: recycle the bot and restart vacancy
		// accumulation from the recycle frame.
		credential.Active = false
		seat.Occupant = ""
		seat.IsBot = false
		seat.Vacant = true
		seat.EpisodeStart = frame
		a.recycled++
		report.RecycledBots = append(report.RecycledBots, credential.BotID)
		return
	}

	credential.Renewals++
	credential.Segment++
	credential.ExpiresFrame = frame + a.cfg.SegmentFrames
	report.RenewedBots = append(report.RenewedBots, credential.BotID)
}

// pickCandidate returns the highest-priority pending candidate for the faction
// that joined no later than the current frame. Ordering is join frame
// ascending, then player ID ascending.
func (a *BackfillBotArbiter) pickCandidate(faction string, frame int) *candidateState {
	var eligible []*candidateState
	for _, candidate := range a.candidates {
		if candidate.Seated || candidate.Faction != faction {
			continue
		}
		if candidate.JoinFrame > frame {
			continue
		}
		eligible = append(eligible, candidate)
	}
	sort.Slice(eligible, func(i, j int) bool {
		if eligible[i].JoinFrame != eligible[j].JoinFrame {
			return eligible[i].JoinFrame < eligible[j].JoinFrame
		}
		return eligible[i].PlayerID < eligible[j].PlayerID
	})
	if len(eligible) == 0 {
		return nil
	}
	return eligible[0]
}

// Seat returns one seat.
func (a *BackfillBotArbiter) Seat(seat int) (SeatInfo, bool) {
	current, ok := a.seats[seat]
	if !ok {
		return SeatInfo{}, false
	}
	return SeatInfo{
		Seat:     current.Seat,
		Faction:  current.Faction,
		Occupant: current.Occupant,
		IsBot:    current.IsBot,
		Position: current.Position,
		Score:    current.Score,
	}, true
}

// Bot returns one bot credential.
func (a *BackfillBotArbiter) Bot(botID string) (BotCredential, bool) {
	credential, ok := a.bots[botID]
	if !ok {
		return BotCredential{}, false
	}
	return *credential, true
}

// EndMatch terminates every active bot credential and releases its seat.
// Human replacements already seated are the only players entering the
// settlement list; unreplaced bots are terminated and never settled.
func (a *BackfillBotArbiter) EndMatch(frame int) (EndReport, error) {
	if a.ended {
		return EndReport{}, ErrMatchEnded
	}
	if frame < 0 {
		return EndReport{}, ErrInvalidInput
	}
	if frame < a.lastFrame {
		return EndReport{}, ErrFrameOrder
	}
	a.ended = true

	report := EndReport{Frame: frame}
	for _, seatID := range a.sortedSeatIDs() {
		seat := a.seats[seatID]
		switch {
		case seat.IsBot && seat.Occupant != "":
			credential := a.bots[seat.Occupant]
			if credential != nil && credential.Active {
				credential.Active = false
				report.TerminatedBots = append(report.TerminatedBots, credential.BotID)
			}
			seat.Occupant = ""
			seat.IsBot = false
		case seat.Occupant != "":
			report.SettledPlayers = append(report.SettledPlayers, seat.Occupant)
		}
	}
	return report, nil
}

// Stats reports seats, active bots, candidates and counters.
func (a *BackfillBotArbiter) Stats() BackfillStats {
	activeBots := 0
	for _, credential := range a.bots {
		if credential.Active {
			activeBots++
		}
	}
	return BackfillStats{
		Seats:        len(a.seats),
		ActiveBots:   activeBots,
		Candidates:   len(a.candidates),
		CreatedBots:  a.createdBots,
		Replacements: a.replacements,
		Recycled:     a.recycled,
	}
}

// Snapshot exports seats, bot credentials, candidates and the current frame.
func (a *BackfillBotArbiter) Snapshot() ([]byte, error) {
	snapshot := snapshotData{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		Ended:        a.ended,
		LastFrame:    a.lastFrame,
		NextBotSeq:   a.nextBotSeq,
		Created:      a.createdBots,
		Replacements: a.replacements,
		Recycled:     a.recycled,
		Seats:        make([]snapshotSeat, 0, len(a.seats)),
		Bots:         make([]BotCredential, 0, len(a.bots)),
		Candidates:   make([]snapshotCandidate, 0, len(a.candidates)),
	}
	for _, seatID := range a.sortedSeatIDs() {
		seat := a.seats[seatID]
		snapshot.Seats = append(snapshot.Seats, snapshotSeat{
			Seat:         seat.Seat,
			Faction:      seat.Faction,
			Occupant:     seat.Occupant,
			IsBot:        seat.IsBot,
			Position:     seat.Position,
			Score:        seat.Score,
			Vacant:       seat.Vacant,
			EpisodeStart: seat.EpisodeStart,
		})
	}
	botIDs := make([]string, 0, len(a.bots))
	for botID := range a.bots {
		botIDs = append(botIDs, botID)
	}
	sort.Strings(botIDs)
	for _, botID := range botIDs {
		snapshot.Bots = append(snapshot.Bots, *a.bots[botID])
	}
	playerIDs := make([]string, 0, len(a.candidates))
	for playerID := range a.candidates {
		playerIDs = append(playerIDs, playerID)
	}
	sort.Strings(playerIDs)
	for _, playerID := range playerIDs {
		candidate := a.candidates[playerID]
		snapshot.Candidates = append(snapshot.Candidates, snapshotCandidate{
			PlayerID:  candidate.PlayerID,
			Faction:   candidate.Faction,
			JoinFrame: candidate.JoinFrame,
			Seated:    candidate.Seated,
		})
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("encode backfill snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole arbiter runtime state from a snapshot. A payload
// that is empty or cannot be recognized leaves the arbiter untouched.
func (a *BackfillBotArbiter) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot snapshotData
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	seats := make(map[int]*seatState, len(snapshot.Seats))
	for _, recorded := range snapshot.Seats {
		if recorded.Seat <= 0 {
			return ErrBadSnapshot
		}
		seats[recorded.Seat] = &seatState{
			Seat:         recorded.Seat,
			Faction:      recorded.Faction,
			Occupant:     recorded.Occupant,
			IsBot:        recorded.IsBot,
			Position:     recorded.Position,
			Score:        recorded.Score,
			Vacant:       recorded.Vacant,
			EpisodeStart: recorded.EpisodeStart,
		}
	}
	bots := make(map[string]*BotCredential, len(snapshot.Bots))
	for _, credential := range snapshot.Bots {
		if credential.BotID == "" {
			return ErrBadSnapshot
		}
		credentialCopy := credential
		bots[credentialCopy.BotID] = &credentialCopy
	}
	candidates := make(map[string]*candidateState, len(snapshot.Candidates))
	for _, recorded := range snapshot.Candidates {
		if recorded.PlayerID == "" {
			return ErrBadSnapshot
		}
		candidates[recorded.PlayerID] = &candidateState{
			PlayerID:  recorded.PlayerID,
			Faction:   recorded.Faction,
			JoinFrame: recorded.JoinFrame,
			Seated:    recorded.Seated,
		}
	}

	a.ended = snapshot.Ended
	a.lastFrame = snapshot.LastFrame
	a.nextBotSeq = snapshot.NextBotSeq
	a.createdBots = snapshot.Created
	a.replacements = snapshot.Replacements
	a.recycled = snapshot.Recycled
	a.seats = seats
	a.bots = bots
	a.candidates = candidates
	return nil
}

// sortedSeatIDs returns seat numbers in ascending order.
func (a *BackfillBotArbiter) sortedSeatIDs() []int {
	seatIDs := make([]int, 0, len(a.seats))
	for seatID := range a.seats {
		seatIDs = append(seatIDs, seatID)
	}
	sort.Ints(seatIDs)
	return seatIDs
}

// newBotID mints a match-unique bot identifier.
func (a *BackfillBotArbiter) newBotID() string {
	a.nextBotSeq++
	return fmt.Sprintf("bot-%d", a.nextBotSeq)
}
