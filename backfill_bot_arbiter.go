package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// BackfillBotArbiter owns seats, bot credentials and human candidates for one
// match.
type BackfillBotArbiter struct {
	cfg BackfillConfig
}

// NewBackfillBotArbiter builds an empty arbiter with the given budgets.
func NewBackfillBotArbiter(cfg BackfillConfig) *BackfillBotArbiter {
	return &BackfillBotArbiter{cfg: cfg}
}

// Config returns the budgets the arbiter was built with.
func (a *BackfillBotArbiter) Config() BackfillConfig {
	return a.cfg
}

// Vacate marks one seat empty at a frame and remembers the seat position and
// score the bot will inherit.
func (a *BackfillBotArbiter) Vacate(seat int, faction string, frame, position, score int) error {
	return errNotImplemented
}

// JoinCandidate registers one human candidate for a faction.
func (a *BackfillBotArbiter) JoinCandidate(playerID, faction string, frame int) error {
	return errNotImplemented
}

// AdvanceFrame settles bot creation, segment boundaries, renewals and human
// replacements for exactly the next frame.
func (a *BackfillBotArbiter) AdvanceFrame(frame int) (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// Seat returns one seat.
func (a *BackfillBotArbiter) Seat(seat int) (SeatInfo, bool) {
	return SeatInfo{}, false
}

// Bot returns one bot credential.
func (a *BackfillBotArbiter) Bot(botID string) (BotCredential, bool) {
	return BotCredential{}, false
}

// EndMatch terminates every active bot credential.
func (a *BackfillBotArbiter) EndMatch(frame int) (EndReport, error) {
	return EndReport{}, errNotImplemented
}

// Stats reports seats, active bots, candidates and counters.
func (a *BackfillBotArbiter) Stats() BackfillStats {
	return BackfillStats{}
}

// Snapshot exports seats, bots and candidates.
func (a *BackfillBotArbiter) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole arbiter state from a snapshot.
func (a *BackfillBotArbiter) Restore(data []byte) error {
	return errNotImplemented
}
