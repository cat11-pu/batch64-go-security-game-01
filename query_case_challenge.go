package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while building queries and checking answers.
var (
	ErrInvalidQuery  = errors.New("invalid query request")
	ErrUnknownQuery  = errors.New("unknown query identifier")
	ErrPendingBudget = errors.New("pending query budget exhausted")
	ErrBadSnapshot   = errors.New("malformed challenge snapshot")
)

// ChallengeConfig holds the deterministic case stream seed and the bounds of
// the outstanding query set.
type ChallengeConfig struct {
	Seed           uint64
	MaxPending     int
	MismatchBudget int
}

// QueryChallenge is one query whose name letters carry a recorded case mask.
type QueryChallenge struct {
	QueryID        string
	ServerID       string
	OriginalName   string
	RandomizedName string
	Mask           uint64
	Letters        int
	Weak           bool
	CreatedAt      time.Time
}

// Reply is one answer received for a previously built query.
type Reply struct {
	QueryID      string
	ServerID     string
	QuestionName string
	ReplyCode    int
}

// Verdict is the outcome of checking one reply.
type Verdict struct {
	QueryID  string
	Accepted bool
	Reason   string
}

// ServerState reports the per-server weakness marker and counters.
type ServerState struct {
	ServerID   string
	Weakened   bool
	WeakReason string
	Mismatches int
	Accepted   int
	Dropped    int
}

// ChallengeStats reports the current occupancy of the challenge set.
type ChallengeStats struct {
	Pending     int
	Accepted    int
	Dropped     int
	WeakServers int
	MasksIssued int
}

// QueryCaseChallenge owns the query case masks, the outstanding queries and
// the per-server weakness markers.
type QueryCaseChallenge struct {
	cfg ChallengeConfig
	now time.Time
	mu  sync.Mutex
}

// NewQueryCaseChallenge builds an empty challenge set.
func NewQueryCaseChallenge(cfg ChallengeConfig) *QueryCaseChallenge {
	return &QueryCaseChallenge{cfg: cfg}
}

// Config returns the limits the challenge set was built with.
func (c *QueryCaseChallenge) Config() ChallengeConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return ChallengeConfig{}
}

// SetNow moves the module clock used for query creation records.
func (c *QueryCaseChallenge) SetNow(now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// BuildQuery records a fresh case mask for one query name and returns the
// query that should be sent to the given server.
func (c *QueryCaseChallenge) BuildQuery(serverID, queryName string) (QueryChallenge, error) {
	return QueryChallenge{}, errNotImplemented
}

// VerifyReply checks one answer against the recorded mask and returns the
// verdict for that query.
func (c *QueryCaseChallenge) VerifyReply(reply Reply) (Verdict, error) {
	return Verdict{}, errNotImplemented
}

// MarkWeak records a server that cannot echo the query name verbatim.
func (c *QueryCaseChallenge) MarkWeak(serverID, reason string) error {
	return errNotImplemented
}

// WeakState reports the weakness marker and counters of one server.
func (c *QueryCaseChallenge) WeakState(serverID string) (ServerState, bool) {
	return ServerState{}, false
}

// Pending returns the outstanding challenge of one query identifier.
func (c *QueryCaseChallenge) Pending(queryID string) (QueryChallenge, bool) {
	return QueryChallenge{}, false
}

// Stats reports pending, accepted and dropped queries together with the
// number of weak servers and issued masks.
func (c *QueryCaseChallenge) Stats() ChallengeStats {
	return ChallengeStats{}
}

// Snapshot exports the seed, pending queries, weakness markers and counters.
func (c *QueryCaseChallenge) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole challenge state from a snapshot.
func (c *QueryCaseChallenge) Restore(data []byte) error {
	return errNotImplemented
}
