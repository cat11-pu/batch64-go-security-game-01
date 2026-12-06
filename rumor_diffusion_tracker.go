package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering the world graph, originating rumors,
// retelling them and tracing them back to the source.
var (
	ErrInvalidInput     = errors.New("invalid input")
	ErrNpcExists        = errors.New("npc already registered")
	ErrNpcNotFound      = errors.New("npc not found")
	ErrRelationExists   = errors.New("relation already registered")
	ErrRelationNotFound = errors.New("relation not found")
	ErrRumorExists      = errors.New("rumor already originated")
	ErrRumorNotFound    = errors.New("rumor not found")
	ErrRumorDebunked    = errors.New("rumor debunked")
	ErrCredibilityLow   = errors.New("credibility below floor")
	ErrHopBudget        = errors.New("hop budget exhausted")
	ErrNotHeard         = errors.New("npc has not heard the rumor")
	ErrStaleRetelling   = errors.New("retelling sequence is stale")
	ErrNpcRumorBudget   = errors.New("npc rumor budget exhausted")
	ErrBadSnapshot      = errors.New("malformed diffusion snapshot")
)

// RumorConfig carries the per-hop credibility decay and the hard budgets.
type RumorConfig struct {
	DecayPercent    int
	MinCredibility  int
	MaxHops         int
	MaxRumorsPerNpc int
}

// Rumor is one story that originated at a source NPC.
type Rumor struct {
	ID       string
	Source   string
	Debunked bool
}

// Hearer is one NPC that currently holds a rumor plus the source marker that
// points to the NPC it heard the rumor from.
type Hearer struct {
	RumorID     string
	Npc         string
	Credibility int
	Hops        int
	Source      string
	Seq         int
}

// Retelling is one directed transfer of a rumor along a relation edge.
type Retelling struct {
	RumorID string
	From    string
	To      string
	Seq     int
}

// FrameReport lists which retellings of one frame took effect and which were
// dropped entirely.
type FrameReport struct {
	Accepted []Retelling
	Rejected []Retelling
}

// TraceHop is one node on the path from a source to a hearer.
type TraceHop struct {
	Npc         string
	Seq         int
	Credibility int
}

// TraceResult is the source-to-hearer chain of one hearing.
type TraceResult struct {
	RumorID string
	Source  string
	Hops    int
	Path    []TraceHop
}

// DiffusionStats reports the current graph occupancy.
type DiffusionStats struct {
	Npcs      int
	Relations int
	Rumors    int
	Hearers   int
	Rejected  int
}

// RumorDiffusionTracker owns the NPC graph, the originated rumors and the
// per-NPC hearing entries.
type RumorDiffusionTracker struct {
	cfg RumorConfig
}

// NewRumorDiffusionTracker builds an empty tracker with the given budgets.
func NewRumorDiffusionTracker(cfg RumorConfig) *RumorDiffusionTracker {
	return &RumorDiffusionTracker{cfg: cfg}
}

// Config returns the budgets the tracker was built with.
func (t *RumorDiffusionTracker) Config() RumorConfig {
	return t.cfg
}

// AddNpc registers one NPC.
func (t *RumorDiffusionTracker) AddNpc(npc string) error {
	return errNotImplemented
}

// AddRelation registers one directed relation edge.
func (t *RumorDiffusionTracker) AddRelation(from, to string) error {
	return errNotImplemented
}

// Originate introduces a rumor at its source NPC.
func (t *RumorDiffusionTracker) Originate(rumorID, source string, credibility int) error {
	return errNotImplemented
}

// Retell applies one retelling immediately.
func (t *RumorDiffusionTracker) Retell(retelling Retelling) (Hearer, error) {
	return Hearer{}, errNotImplemented
}

// ApplyFrame settles a whole frame of retellings in sequence order.
func (t *RumorDiffusionTracker) ApplyFrame(retellings []Retelling) (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// Hearer returns one NPC's current entry for one rumor.
func (t *RumorDiffusionTracker) Hearer(rumorID, npc string) (Hearer, bool) {
	return Hearer{}, false
}

// Hearers returns every NPC that currently holds the rumor.
func (t *RumorDiffusionTracker) Hearers(rumorID string) []Hearer {
	return nil
}

// Trace walks the source markers back from one hearer to the source.
func (t *RumorDiffusionTracker) Trace(rumorID, npc string) (TraceResult, error) {
	return TraceResult{}, errNotImplemented
}

// Debunk clears every non-source hearer entry of the rumor.
func (t *RumorDiffusionTracker) Debunk(rumorID string) error {
	return errNotImplemented
}

// Stats reports NPCs, relations, rumors, hearers and rejected retellings.
func (t *RumorDiffusionTracker) Stats() DiffusionStats {
	return DiffusionStats{}
}

// Snapshot exports NPCs, relations, rumors and hearing entries.
func (t *RumorDiffusionTracker) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole tracker state from a snapshot.
func (t *RumorDiffusionTracker) Restore(data []byte) error {
	return errNotImplemented
}
