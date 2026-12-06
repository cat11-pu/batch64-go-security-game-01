package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while planning candidate names and recording lookup results.
var (
	ErrInvalidConfig       = errors.New("invalid resolver configuration")
	ErrInvalidName         = errors.New("invalid name")
	ErrRequestInProgress   = errors.New("resolution already in progress")
	ErrNoRequest           = errors.New("no resolution in progress")
	ErrRequestFinished     = errors.New("resolution already finished")
	ErrUnexpectedCandidate = errors.New("candidate does not match the plan")
	ErrInvalidOutcome      = errors.New("invalid lookup outcome")
	ErrBadSnapshot         = errors.New("malformed resolver snapshot")
)

// Candidate is one name to query and whether it is an absolute name.
type Candidate struct {
	Name     string
	Absolute bool
}

// Plan is the ordered candidate list produced for one original name.
type Plan struct {
	Original   string
	Dots       int
	Candidates []Candidate
}

// Outcome is the result reported for one candidate lookup.
type Outcome int

const (
	OutcomeUnknown Outcome = iota
	OutcomeHit
	OutcomeAuthoritativeNegative
	OutcomeNegative
	OutcomeTemporaryFailure
)

// ResolutionState is the final or in-progress conclusion of one resolution.
type ResolutionState int

const (
	ResolutionPending ResolutionState = iota
	ResolutionHit
	ResolutionNotFound
	ResolutionUndecided
)

// Resolution reports the conclusion, the name that produced it and the number
// of queries spent.
type Resolution struct {
	State   ResolutionState
	Name    string
	Queries int
}

// PlanStats counts requests, queries and outcomes across all resolutions.
type PlanStats struct {
	Requests               int
	Queries                int
	Hits                   int
	AuthoritativeNegatives int
	Undecided              int
	TemporaryFailures      int
}

// PlanConfig carries the search list, the dot threshold and the two budgets.
type PlanConfig struct {
	SearchDomains []string
	Ndots         int
	MaxCandidates int
	MaxQueries    int
}

// SearchDomainPlan expands one original name into ordered candidates and
// tracks the lookups reported for them.
type SearchDomainPlan struct {
	mu         sync.Mutex
	cfg        PlanConfig
	original   string
	dots       int
	candidates []Candidate
	cursor     int
	resolution Resolution
	stats      PlanStats
	active     bool
}

// NewSearchDomainPlan validates the configuration and returns an empty planner.
func NewSearchDomainPlan(cfg PlanConfig) (*SearchDomainPlan, error) {
	return &SearchDomainPlan{cfg: cfg}, nil
}

// Config returns the search list, threshold and budgets the planner was built
// with.
func (p *SearchDomainPlan) Config() PlanConfig {
	return PlanConfig{}
}

// Begin expands an original name into an ordered candidate plan.
func (p *SearchDomainPlan) Begin(original string) (Plan, error) {
	return Plan{}, errNotImplemented
}

// Next returns the next candidate to query.
func (p *SearchDomainPlan) Next() (Candidate, bool) {
	return Candidate{}, false
}

// Record reports one lookup result for the next candidate.
func (p *SearchDomainPlan) Record(name string, outcome Outcome) (Resolution, error) {
	return Resolution{}, errNotImplemented
}

// Resolution reports the current conclusion of the active resolution.
func (p *SearchDomainPlan) Resolution() Resolution {
	return Resolution{}
}

// Pending reports how many candidates of the active plan have not been queried.
func (p *SearchDomainPlan) Pending() int {
	return 0
}

// Stats reports request, query and outcome counters.
func (p *SearchDomainPlan) Stats() PlanStats {
	return PlanStats{}
}

// Abandon ends the active resolution as undecided.
func (p *SearchDomainPlan) Abandon() error {
	return errNotImplemented
}

// Snapshot exports the configuration, the active plan, the cursor, the
// conclusion and the counters.
func (p *SearchDomainPlan) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole planner state from a snapshot.
func (p *SearchDomainPlan) Restore(data []byte) error {
	return errNotImplemented
}
