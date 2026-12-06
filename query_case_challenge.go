package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Errors reported while building queries and checking answers.
var (
	ErrInvalidQuery  = errors.New("invalid query request")
	ErrUnknownQuery  = errors.New("unknown query identifier")
	ErrPendingBudget = errors.New("pending query budget exhausted")
	ErrBadSnapshot   = errors.New("malformed challenge snapshot")
)

const (
	maxQueryNameRunes = 64
	maxMaskDraws      = 4096
	snapshotMagic     = "gsb-query-case-challenge"
	snapshotVersion   = 1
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

// serverRecord is the mutable per-server bookkeeping behind ServerState.
type serverRecord struct {
	weakened   bool
	reason     string
	mismatches int
	accepted   int
	dropped    int
}

// QueryCaseChallenge owns the query case masks, the outstanding queries and
// the per-server weakness markers.
type QueryCaseChallenge struct {
	cfg ChallengeConfig
	now time.Time

	mu          sync.Mutex
	rngState    uint64
	seq         uint64
	pending     map[string]QueryChallenge
	decided     map[string]Verdict
	servers     map[string]*serverRecord
	usedMasks   map[uint64]bool
	masksIssued int
	accepted    int
	dropped     int
}

// NewQueryCaseChallenge builds an empty challenge set.
func NewQueryCaseChallenge(cfg ChallengeConfig) *QueryCaseChallenge {
	return &QueryCaseChallenge{
		cfg:       cfg,
		rngState:  cfg.Seed,
		pending:   make(map[string]QueryChallenge),
		decided:   make(map[string]Verdict),
		servers:   make(map[string]*serverRecord),
		usedMasks: make(map[uint64]bool),
	}
}

// Config returns the limits the challenge set was built with.
func (c *QueryCaseChallenge) Config() ChallengeConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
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
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(serverID) == "" || strings.TrimSpace(queryName) == "" {
		return QueryChallenge{}, ErrInvalidQuery
	}
	if utf8.RuneCountInString(queryName) > maxQueryNameRunes {
		return QueryChallenge{}, ErrInvalidQuery
	}
	if c.cfg.MaxPending > 0 && len(c.pending) >= c.cfg.MaxPending {
		return QueryChallenge{}, ErrPendingBudget
	}

	rec, known := c.servers[serverID]
	weak := known && rec.weakened

	letters, originalCase := analyzeName(queryName)
	q := QueryChallenge{
		ServerID:       serverID,
		OriginalName:   queryName,
		RandomizedName: queryName,
		Letters:        letters,
		Weak:           weak,
		CreatedAt:      c.now,
	}
	if !weak && letters > 0 {
		letterBits := letterBitMask(letters)
		mask := letterBits
		if mask == originalCase || c.usedMasks[mask] {
			mask = c.drawMask(letterBits, originalCase)
		}
		c.usedMasks[mask] = true
		c.masksIssued++
		q.Mask = mask
		q.RandomizedName = applyMask(queryName, mask)
	}

	c.seq++
	q.QueryID = fmt.Sprintf("q-%016x", mix64(c.cfg.Seed^(c.seq*0x9E3779B97F4A7C15)))
	c.pending[q.QueryID] = q
	return q, nil
}

// VerifyReply checks one answer against the recorded mask and returns the
// verdict for that query.
func (c *QueryCaseChallenge) VerifyReply(reply Reply) (Verdict, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if verdict, ok := c.decided[reply.QueryID]; ok {
		return verdict, nil
	}
	q, ok := c.pending[reply.QueryID]
	if !ok {
		return Verdict{}, ErrUnknownQuery
	}
	delete(c.pending, reply.QueryID)

	rec := c.serverRecord(q.ServerID)
	verdict := Verdict{QueryID: q.QueryID}
	switch {
	case reply.ServerID != q.ServerID:
		verdict.Reason = "reply server does not match the query server"
	case reply.QuestionName != q.RandomizedName:
		verdict.Reason = "question name is not a verbatim echo of the randomized query name"
	default:
		verdict.Accepted = true
		verdict.Reason = "question name echoes the randomized query name verbatim"
	}

	if verdict.Accepted {
		c.accepted++
		rec.accepted++
		rec.mismatches = 0
	} else {
		c.dropped++
		rec.dropped++
		rec.mismatches++
		if c.cfg.MismatchBudget > 0 && rec.mismatches >= c.cfg.MismatchBudget && !rec.weakened {
			rec.weakened = true
			rec.reason = "consecutive mismatched echoes reached the mismatch budget"
		}
	}
	c.decided[reply.QueryID] = verdict
	return verdict, nil
}

// MarkWeak records a server that cannot echo the query name verbatim.
func (c *QueryCaseChallenge) MarkWeak(serverID, reason string) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if strings.TrimSpace(serverID) == "" {
		return ErrInvalidQuery
	}
	rec := c.serverRecord(serverID)
	if !rec.weakened {
		rec.weakened = true
		rec.reason = reason
	}
	return nil
}

// WeakState reports the weakness marker and counters of one server.
func (c *QueryCaseChallenge) WeakState(serverID string) (ServerState, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	rec, ok := c.servers[serverID]
	if !ok {
		return ServerState{}, false
	}
	return ServerState{
		ServerID:   serverID,
		Weakened:   rec.weakened,
		WeakReason: rec.reason,
		Mismatches: rec.mismatches,
		Accepted:   rec.accepted,
		Dropped:    rec.dropped,
	}, true
}

// Pending returns the outstanding challenge of one query identifier.
func (c *QueryCaseChallenge) Pending(queryID string) (QueryChallenge, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()

	q, ok := c.pending[queryID]
	return q, ok
}

// Stats reports pending, accepted and dropped queries together with the
// number of weak servers and issued masks.
func (c *QueryCaseChallenge) Stats() ChallengeStats {
	c.mu.Lock()
	defer c.mu.Unlock()

	weakServers := 0
	for _, rec := range c.servers {
		if rec.weakened {
			weakServers++
		}
	}
	return ChallengeStats{
		Pending:     len(c.pending),
		Accepted:    c.accepted,
		Dropped:     c.dropped,
		WeakServers: weakServers,
		MasksIssued: c.masksIssued,
	}
}

// decidedEntry pairs a decided query identifier with its verdict for
// serialization.
type decidedEntry struct {
	QueryID string  `json:"queryId"`
	Verdict Verdict `json:"verdict"`
}

// snapshot is the serialized form of the whole challenge state.
type snapshot struct {
	Magic       string           `json:"magic"`
	Version     int              `json:"version"`
	Config      ChallengeConfig  `json:"config"`
	Now         time.Time        `json:"now"`
	RngState    uint64           `json:"rngState"`
	Seq         uint64           `json:"seq"`
	MasksIssued int              `json:"masksIssued"`
	Accepted    int              `json:"accepted"`
	Dropped     int              `json:"dropped"`
	Pending     []QueryChallenge `json:"pending"`
	Decided     []decidedEntry   `json:"decided"`
	Servers     []ServerState    `json:"servers"`
	UsedMasks   []uint64         `json:"usedMasks"`
}

// Snapshot exports the seed, pending queries, weakness markers and counters.
func (c *QueryCaseChallenge) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	snap := snapshot{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		Config:      c.cfg,
		Now:         c.now,
		RngState:    c.rngState,
		Seq:         c.seq,
		MasksIssued: c.masksIssued,
		Accepted:    c.accepted,
		Dropped:     c.dropped,
		Pending:     make([]QueryChallenge, 0, len(c.pending)),
		Decided:     make([]decidedEntry, 0, len(c.decided)),
		Servers:     make([]ServerState, 0, len(c.servers)),
		UsedMasks:   make([]uint64, 0, len(c.usedMasks)),
	}
	for _, q := range c.pending {
		snap.Pending = append(snap.Pending, q)
	}
	sort.Slice(snap.Pending, func(i, j int) bool { return snap.Pending[i].QueryID < snap.Pending[j].QueryID })
	for id, verdict := range c.decided {
		snap.Decided = append(snap.Decided, decidedEntry{QueryID: id, Verdict: verdict})
	}
	sort.Slice(snap.Decided, func(i, j int) bool { return snap.Decided[i].QueryID < snap.Decided[j].QueryID })
	for id, rec := range c.servers {
		snap.Servers = append(snap.Servers, ServerState{
			ServerID:   id,
			Weakened:   rec.weakened,
			WeakReason: rec.reason,
			Mismatches: rec.mismatches,
			Accepted:   rec.accepted,
			Dropped:    rec.dropped,
		})
	}
	sort.Slice(snap.Servers, func(i, j int) bool { return snap.Servers[i].ServerID < snap.Servers[j].ServerID })
	for mask := range c.usedMasks {
		snap.UsedMasks = append(snap.UsedMasks, mask)
	}
	sort.Slice(snap.UsedMasks, func(i, j int) bool { return snap.UsedMasks[i] < snap.UsedMasks[j] })
	return json.Marshal(snap)
}

// Restore replaces the whole challenge state from a snapshot.
func (c *QueryCaseChallenge) Restore(data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Magic != snapshotMagic || snap.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	pending := make(map[string]QueryChallenge, len(snap.Pending))
	for _, q := range snap.Pending {
		if q.QueryID == "" {
			return ErrBadSnapshot
		}
		if _, dup := pending[q.QueryID]; dup {
			return ErrBadSnapshot
		}
		pending[q.QueryID] = q
	}
	decided := make(map[string]Verdict, len(snap.Decided))
	for _, entry := range snap.Decided {
		if entry.QueryID == "" {
			return ErrBadSnapshot
		}
		if _, dup := decided[entry.QueryID]; dup {
			return ErrBadSnapshot
		}
		decided[entry.QueryID] = entry.Verdict
	}
	servers := make(map[string]*serverRecord, len(snap.Servers))
	for _, state := range snap.Servers {
		if state.ServerID == "" {
			return ErrBadSnapshot
		}
		if _, dup := servers[state.ServerID]; dup {
			return ErrBadSnapshot
		}
		servers[state.ServerID] = &serverRecord{
			weakened:   state.Weakened,
			reason:     state.WeakReason,
			mismatches: state.Mismatches,
			accepted:   state.Accepted,
			dropped:    state.Dropped,
		}
	}
	usedMasks := make(map[uint64]bool, len(snap.UsedMasks))
	for _, mask := range snap.UsedMasks {
		usedMasks[mask] = true
	}

	c.cfg = snap.Config
	c.now = snap.Now
	c.rngState = snap.RngState
	c.seq = snap.Seq
	c.masksIssued = snap.MasksIssued
	c.accepted = snap.Accepted
	c.dropped = snap.Dropped
	c.pending = pending
	c.decided = decided
	c.servers = servers
	c.usedMasks = usedMasks
	return nil
}

// serverRecord returns the mutable record of one server, creating it on
// first use.
func (c *QueryCaseChallenge) serverRecord(serverID string) *serverRecord {
	rec, ok := c.servers[serverID]
	if !ok {
		rec = &serverRecord{}
		c.servers[serverID] = rec
	}
	return rec
}

// nextRand advances the deterministic mask stream.
func (c *QueryCaseChallenge) nextRand() uint64 {
	c.rngState += 0x9E3779B97F4A7C15
	return mix64(c.rngState)
}

// drawMask draws a fresh mask from the deterministic stream. The mask must
// be non-zero, differ from the original case pattern and not be used by any
// other query.
func (c *QueryCaseChallenge) drawMask(letterBits, originalCase uint64) uint64 {
	for i := 0; i < maxMaskDraws; i++ {
		candidate := c.nextRand() & letterBits
		if candidate != 0 && candidate != originalCase && !c.usedMasks[candidate] {
			return candidate
		}
	}
	if letterBits != originalCase {
		return letterBits
	}
	return originalCase ^ 1
}

// mix64 is the splitmix64 finalizer used for identifiers and the mask stream.
func mix64(z uint64) uint64 {
	z = (z ^ (z >> 30)) * 0xBF58476D1CE4E5B9
	z = (z ^ (z >> 27)) * 0x94D049BB133111EB
	return z ^ (z >> 31)
}

// letterBitMask returns a mask with one bit per letter.
func letterBitMask(letters int) uint64 {
	if letters >= 64 {
		return ^uint64(0)
	}
	return uint64(1)<<letters - 1
}

// analyzeName counts the case-able letters of one query name and records the
// uppercase letters of the original name as a bit mask.
func analyzeName(name string) (letters int, originalCase uint64) {
	bit := uint(0)
	for _, r := range name {
		if !isCaseable(r) {
			continue
		}
		if unicode.IsUpper(r) {
			originalCase |= 1 << bit
		}
		bit++
	}
	return int(bit), originalCase
}

// applyMask re-cases the letters of one query name according to the mask:
// a set bit uppercases the letter, a cleared bit lowercases it.
func applyMask(name string, mask uint64) string {
	runes := []rune(name)
	bit := uint(0)
	for i, r := range runes {
		if !isCaseable(r) {
			continue
		}
		if mask>>bit&1 == 1 {
			runes[i] = unicode.ToUpper(r)
		} else {
			runes[i] = unicode.ToLower(r)
		}
		bit++
	}
	return string(runes)
}

// isCaseable reports whether a rune has distinct upper and lower forms.
func isCaseable(r rune) bool {
	return unicode.ToUpper(r) != unicode.ToLower(r)
}
