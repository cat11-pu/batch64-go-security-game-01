package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
)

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
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &SearchDomainPlan{cfg: cloneConfig(cfg)}, nil
}

// Config returns the search list, threshold and budgets the planner was built
// with.
func (p *SearchDomainPlan) Config() PlanConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneConfig(p.cfg)
}

// Begin expands an original name into an ordered candidate plan.
func (p *SearchDomainPlan) Begin(original string) (Plan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if strings.TrimSpace(original) == "" {
		return Plan{}, ErrInvalidName
	}
	if p.active {
		return Plan{}, ErrRequestInProgress
	}

	dots, candidates := buildCandidates(p.cfg, original)
	p.original = original
	p.dots = dots
	p.candidates = candidates
	p.cursor = 0
	p.resolution = Resolution{State: ResolutionPending}
	p.active = true
	p.stats.Requests++

	if len(candidates) == 0 {
		p.finishUndecided()
	}

	return p.plan(), nil
}

// Next returns the next candidate to query.
func (p *SearchDomainPlan) Next() (Candidate, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.canQuery() {
		return Candidate{}, false
	}
	return p.candidates[p.cursor], true
}

// Record reports one lookup result for the next candidate.
func (p *SearchDomainPlan) Record(name string, outcome Outcome) (Resolution, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.original == "" {
		return Resolution{}, ErrNoRequest
	}
	if !p.active {
		return p.resolution, ErrRequestFinished
	}
	if p.cursor >= len(p.candidates) {
		p.finishUndecided()
		return p.resolution, ErrRequestFinished
	}
	if name != p.candidates[p.cursor].Name {
		return p.resolution, ErrUnexpectedCandidate
	}
	if !validOutcome(outcome) {
		return p.resolution, ErrInvalidOutcome
	}

	p.resolution.Queries++
	p.stats.Queries++
	p.cursor++

	switch outcome {
	case OutcomeHit:
		p.resolution.State = ResolutionHit
		p.resolution.Name = name
		p.stats.Hits++
		p.active = false
	case OutcomeAuthoritativeNegative:
		p.resolution.State = ResolutionNotFound
		p.resolution.Name = name
		p.stats.AuthoritativeNegatives++
		p.active = false
	case OutcomeNegative:
		p.finishIfExhausted()
	case OutcomeTemporaryFailure:
		p.stats.TemporaryFailures++
		p.finishIfExhausted()
	}

	return p.resolution, nil
}

// Resolution reports the current conclusion of the active resolution.
func (p *SearchDomainPlan) Resolution() Resolution {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.resolution
}

// Pending reports how many candidates of the active plan have not been queried.
func (p *SearchDomainPlan) Pending() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.candidates) - p.cursor
}

// Stats reports request, query and outcome counters.
func (p *SearchDomainPlan) Stats() PlanStats {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stats
}

// Abandon ends the active resolution as undecided.
func (p *SearchDomainPlan) Abandon() error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.original == "" {
		return ErrNoRequest
	}
	if !p.active {
		return ErrRequestFinished
	}
	p.finishUndecided()
	return nil
}

// Snapshot exports the configuration, the active plan, the cursor, the
// conclusion and the counters.
func (p *SearchDomainPlan) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snapshot := planSnapshot{
		Format:     snapshotFormat,
		Config:     cloneConfig(p.cfg),
		Original:   p.original,
		Dots:       p.dots,
		Candidates: append([]Candidate(nil), p.candidates...),
		Cursor:     p.cursor,
		Resolution: p.resolution,
		Stats:      p.stats,
		Active:     p.active,
	}
	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole planner state from a snapshot.
func (p *SearchDomainPlan) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot planSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data))
	if err := decoder.Decode(&snapshot); err != nil {
		return ErrBadSnapshot
	}
	if err := ensureJSONEnd(decoder); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(snapshot); err != nil {
		return ErrBadSnapshot
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	p.cfg = cloneConfig(snapshot.Config)
	p.original = snapshot.Original
	p.dots = snapshot.Dots
	p.candidates = append([]Candidate(nil), snapshot.Candidates...)
	p.cursor = snapshot.Cursor
	p.resolution = snapshot.Resolution
	p.stats = snapshot.Stats
	p.active = snapshot.Active
	return nil
}

const snapshotFormat = "gsb/batch64-go-safety-net-05/search-domain-plan/v1"

type planSnapshot struct {
	Format     string      `json:"format"`
	Config     PlanConfig  `json:"config"`
	Original   string      `json:"original"`
	Dots       int         `json:"dots"`
	Candidates []Candidate `json:"candidates"`
	Cursor     int         `json:"cursor"`
	Resolution Resolution  `json:"resolution"`
	Stats      PlanStats   `json:"stats"`
	Active     bool        `json:"active"`
}

func validateConfig(cfg PlanConfig) error {
	if cfg.Ndots < 0 || cfg.MaxCandidates < 1 || cfg.MaxQueries < 1 {
		return ErrInvalidConfig
	}
	return nil
}

func cloneConfig(cfg PlanConfig) PlanConfig {
	clone := cfg
	if cfg.SearchDomains != nil {
		clone.SearchDomains = make([]string, len(cfg.SearchDomains))
		copy(clone.SearchDomains, cfg.SearchDomains)
	}
	return clone
}

func buildCandidates(cfg PlanConfig, original string) (int, []Candidate) {
	dots := strings.Count(original, ".")
	rootTerminated := strings.HasSuffix(original, ".")
	if rootTerminated {
		dots--
	}
	if dots < 0 {
		dots = 0
	}

	absolute := Candidate{Name: original, Absolute: true}
	if rootTerminated || len(cfg.SearchDomains) == 0 {
		return dots, []Candidate{absolute}
	}

	candidates := make([]Candidate, 0, min(cfg.MaxCandidates, len(cfg.SearchDomains)+1))
	seen := make(map[string]struct{}, cap(candidates))
	add := func(candidate Candidate) {
		if len(candidates) >= cfg.MaxCandidates {
			return
		}
		if _, exists := seen[candidate.Name]; exists {
			return
		}
		seen[candidate.Name] = struct{}{}
		candidates = append(candidates, candidate)
	}
	addSearchDomains := func() {
		for _, domain := range cfg.SearchDomains {
			if len(candidates) >= cfg.MaxCandidates {
				return
			}
			if strings.TrimSpace(domain) == "" {
				continue
			}
			add(Candidate{Name: original + "." + domain, Absolute: false})
		}
	}

	if dots >= cfg.Ndots {
		add(absolute)
		addSearchDomains()
	} else {
		addSearchDomains()
		add(absolute)
	}
	return dots, candidates
}

func validOutcome(outcome Outcome) bool {
	switch outcome {
	case OutcomeHit, OutcomeAuthoritativeNegative, OutcomeNegative, OutcomeTemporaryFailure:
		return true
	default:
		return false
	}
}

func (p *SearchDomainPlan) plan() Plan {
	candidates := make([]Candidate, len(p.candidates))
	copy(candidates, p.candidates)
	return Plan{
		Original:   p.original,
		Dots:       p.dots,
		Candidates: candidates,
	}
}

func (p *SearchDomainPlan) canQuery() bool {
	return p.active &&
		p.resolution.State == ResolutionPending &&
		p.cursor < len(p.candidates) &&
		p.resolution.Queries < p.cfg.MaxQueries
}

func (p *SearchDomainPlan) finishIfExhausted() {
	if p.cursor >= len(p.candidates) {
		p.finishUndecided()
		return
	}
	if p.resolution.Queries >= p.cfg.MaxQueries {
		p.finishUndecided()
	}
}

func (p *SearchDomainPlan) finishUndecided() {
	if !p.active {
		return
	}
	p.resolution.State = ResolutionUndecided
	p.resolution.Name = ""
	p.stats.Undecided++
	p.active = false
}

func ensureJSONEnd(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err != nil {
		return err
	}
	return errors.New("unexpected trailing data")
}

func validateSnapshot(snapshot planSnapshot) error {
	if snapshot.Format != snapshotFormat {
		return errors.New("unknown snapshot format")
	}
	if err := validateConfig(snapshot.Config); err != nil {
		return err
	}
	if snapshot.Dots < 0 || snapshot.Cursor < 0 || snapshot.Cursor > len(snapshot.Candidates) {
		return errors.New("invalid plan position")
	}
	if snapshot.Resolution.State < ResolutionPending || snapshot.Resolution.State > ResolutionUndecided {
		return errors.New("invalid resolution state")
	}
	if snapshot.Resolution.Queries < 0 ||
		snapshot.Stats.Requests < 0 ||
		snapshot.Stats.Queries < 0 ||
		snapshot.Stats.Hits < 0 ||
		snapshot.Stats.AuthoritativeNegatives < 0 ||
		snapshot.Stats.Undecided < 0 ||
		snapshot.Stats.TemporaryFailures < 0 {
		return errors.New("negative counter")
	}
	if snapshot.Resolution.Queries > snapshot.Config.MaxQueries ||
		len(snapshot.Candidates) > snapshot.Config.MaxCandidates {
		return errors.New("counter exceeds configured limit")
	}
	if snapshot.Stats.Queries < snapshot.Resolution.Queries ||
		(snapshot.Stats.Requests < 1 && snapshot.Original != "") {
		return errors.New("inconsistent counters")
	}
	if snapshot.Stats.Hits+snapshot.Stats.AuthoritativeNegatives+snapshot.Stats.Undecided > snapshot.Stats.Requests {
		return errors.New("terminal outcomes exceed requests")
	}

	if snapshot.Original == "" {
		if len(snapshot.Candidates) != 0 ||
			snapshot.Dots != 0 ||
			snapshot.Cursor != 0 ||
			snapshot.Resolution.Queries != 0 ||
			snapshot.Resolution.Name != "" ||
			snapshot.Resolution.State != ResolutionPending {
			return errors.New("invalid empty plan")
		}
	} else {
		dots, candidates := buildCandidates(snapshot.Config, snapshot.Original)
		if snapshot.Dots != dots || !sameCandidates(snapshot.Candidates, candidates) {
			return errors.New("candidate list does not match plan")
		}
	}

	if snapshot.Active {
		if snapshot.Original == "" ||
			len(snapshot.Candidates) == 0 ||
			snapshot.Cursor >= len(snapshot.Candidates) ||
			snapshot.Resolution.State != ResolutionPending ||
			snapshot.Resolution.Name != "" ||
			snapshot.Resolution.Queries != snapshot.Cursor ||
			snapshot.Resolution.Queries >= snapshot.Config.MaxQueries {
			return errors.New("invalid active plan")
		}
	} else if snapshot.Original != "" {
		if snapshot.Resolution.Queries != snapshot.Cursor {
			return errors.New("query count does not match cursor")
		}
		switch snapshot.Resolution.State {
		case ResolutionHit, ResolutionNotFound:
			if snapshot.Cursor == 0 ||
				snapshot.Resolution.Name != snapshot.Candidates[snapshot.Cursor-1].Name {
				return errors.New("terminal name does not match cursor")
			}
		case ResolutionUndecided:
			if snapshot.Resolution.Name != "" {
				return errors.New("undecided resolution has a name")
			}
		case ResolutionPending:
			return errors.New("inactive plan is still pending")
		}
	}
	return nil
}

func sameCandidates(got, want []Candidate) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range want {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}
