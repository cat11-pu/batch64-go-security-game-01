package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-safety-net-05"
)

func planCfg() impl.PlanConfig {
	return impl.PlanConfig{
		SearchDomains: []string{"svc.local", "zone.local"},
		Ndots:         2,
		MaxCandidates: 10,
		MaxQueries:    5,
	}
}

func newPlanner(t *testing.T, cfg impl.PlanConfig) *impl.SearchDomainPlan {
	t.Helper()
	p, err := impl.NewSearchDomainPlan(cfg)
	if err != nil {
		t.Fatalf("NewSearchDomainPlan = %v, want nil", err)
	}
	if p == nil {
		t.Fatal("NewSearchDomainPlan returned nil")
	}
	return p
}

func mustBegin(t *testing.T, p *impl.SearchDomainPlan, name string) impl.Plan {
	t.Helper()
	plan, err := p.Begin(name)
	if err != nil {
		t.Fatalf("Begin(%q) = %v, want nil", name, err)
	}
	return plan
}

func mustRecord(t *testing.T, p *impl.SearchDomainPlan, name string, outcome impl.Outcome) impl.Resolution {
	t.Helper()
	resolution, err := p.Record(name, outcome)
	if err != nil {
		t.Fatalf("Record(%q, %v) = %v, want nil", name, outcome, err)
	}
	return resolution
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	if _, err := impl.NewSearchDomainPlan(planCfg()); err != nil {
		t.Fatalf("valid config error = %v, want nil", err)
	}
	cases := []impl.PlanConfig{
		{SearchDomains: []string{"svc.local"}, Ndots: -1, MaxCandidates: 10, MaxQueries: 5},
		{SearchDomains: []string{"svc.local"}, Ndots: 2, MaxCandidates: 0, MaxQueries: 5},
		{SearchDomains: []string{"svc.local"}, Ndots: 2, MaxCandidates: 10, MaxQueries: 0},
	}
	for _, cfg := range cases {
		if _, err := impl.NewSearchDomainPlan(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestBeginRejectsInvalidName(t *testing.T) {
	p := newPlanner(t, planCfg())
	if _, err := p.Begin(""); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("empty name error = %v, want ErrInvalidName", err)
	}
	if _, err := p.Begin("   "); !errors.Is(err, impl.ErrInvalidName) {
		t.Fatalf("blank name error = %v, want ErrInvalidName", err)
	}
	if pending := p.Pending(); pending != 0 {
		t.Fatalf("pending after rejected names = %d, want 0", pending)
	}
}

func TestBeginRejectsWhileRequestInProgress(t *testing.T) {
	p := newPlanner(t, planCfg())
	mustBegin(t, p, "api")
	if _, err := p.Begin("other"); !errors.Is(err, impl.ErrRequestInProgress) {
		t.Fatalf("second begin error = %v, want ErrRequestInProgress", err)
	}
	if pending := p.Pending(); pending != 3 {
		t.Fatalf("pending = %d, want 3", pending)
	}
}

func TestThresholdPlacesAbsoluteFirst(t *testing.T) {
	cfg := planCfg()
	cfg.SearchDomains = []string{"svc.local"}
	p := newPlanner(t, cfg)
	plan := mustBegin(t, p, "a.b.c")
	if plan.Original != "a.b.c" {
		t.Fatalf("original = %q, want a.b.c", plan.Original)
	}
	if plan.Dots != 2 {
		t.Fatalf("dots = %d, want 2", plan.Dots)
	}
	want := []impl.Candidate{
		{Name: "a.b.c", Absolute: true},
		{Name: "a.b.c.svc.local", Absolute: false},
	}
	if !reflect.DeepEqual(plan.Candidates, want) {
		t.Fatalf("candidates = %+v, want %+v", plan.Candidates, want)
	}
}

func TestBelowThresholdPlacesSearchFirst(t *testing.T) {
	p := newPlanner(t, planCfg())
	plan := mustBegin(t, p, "api")
	want := []impl.Candidate{
		{Name: "api.svc.local", Absolute: false},
		{Name: "api.zone.local", Absolute: false},
		{Name: "api", Absolute: true},
	}
	if !reflect.DeepEqual(plan.Candidates, want) {
		t.Fatalf("candidates = %+v, want %+v", plan.Candidates, want)
	}
	if plan.Dots != 0 {
		t.Fatalf("dots = %d, want 0", plan.Dots)
	}
}

func TestNextFollowsCandidateOrder(t *testing.T) {
	p := newPlanner(t, planCfg())
	plan := mustBegin(t, p, "api")
	for i, want := range plan.Candidates {
		got, ok := p.Next()
		if !ok || got != want {
			t.Fatalf("Next at %d = %+v/%v, want %+v", i, got, ok, want)
		}
		if _, err := p.Record(want.Name, impl.OutcomeNegative); err != nil {
			t.Fatalf("Record(%q) = %v, want nil", want.Name, err)
		}
	}
	if _, ok := p.Next(); ok {
		t.Fatal("Next returned a candidate after the plan was exhausted")
	}
	if resolution := p.Resolution(); resolution.State != impl.ResolutionUndecided {
		t.Fatalf("resolution = %+v, want undecided", resolution)
	}
}

func TestRecordRejectsUnexpectedCandidate(t *testing.T) {
	p := newPlanner(t, planCfg())
	mustBegin(t, p, "api")
	if _, err := p.Record("api.zone.local", impl.OutcomeHit); !errors.Is(err, impl.ErrUnexpectedCandidate) {
		t.Fatalf("out of order record error = %v, want ErrUnexpectedCandidate", err)
	}
	if pending := p.Pending(); pending != 3 {
		t.Fatalf("pending = %d, want 3", pending)
	}
	if stats := p.Stats(); stats.Queries != 0 {
		t.Fatalf("queries = %d, want 0", stats.Queries)
	}
	mustRecord(t, p, "api.svc.local", impl.OutcomeHit)
	if stats := p.Stats(); stats.Queries != 1 {
		t.Fatalf("queries = %d, want 1", stats.Queries)
	}
}

func TestHitTerminatesResolution(t *testing.T) {
	p := newPlanner(t, planCfg())
	mustBegin(t, p, "api")
	resolution := mustRecord(t, p, "api.svc.local", impl.OutcomeHit)
	if resolution.State != impl.ResolutionHit || resolution.Name != "api.svc.local" || resolution.Queries != 1 {
		t.Fatalf("resolution = %+v, want a hit on api.svc.local after one query", resolution)
	}
	if _, ok := p.Next(); ok {
		t.Fatal("Next returned a candidate after a hit")
	}
	if pending := p.Pending(); pending != 2 {
		t.Fatalf("pending = %d, want 2 unqueried candidates", pending)
	}
	stats := p.Stats()
	if stats.Requests != 1 || stats.Queries != 1 || stats.Hits != 1 {
		t.Fatalf("stats = %+v, want one request, one query and one hit", stats)
	}
}

func TestNegativeContinuesToNextCandidate(t *testing.T) {
	p := newPlanner(t, planCfg())
	mustBegin(t, p, "api")
	resolution := mustRecord(t, p, "api.svc.local", impl.OutcomeNegative)
	if resolution.State != impl.ResolutionPending || resolution.Queries != 1 {
		t.Fatalf("resolution after negative = %+v, want pending after one query", resolution)
	}
	next, ok := p.Next()
	if !ok || next.Name != "api.zone.local" {
		t.Fatalf("next = %+v/%v, want api.zone.local", next, ok)
	}
	resolution = mustRecord(t, p, "api.zone.local", impl.OutcomeHit)
	if resolution.State != impl.ResolutionHit || resolution.Name != "api.zone.local" || resolution.Queries != 2 {
		t.Fatalf("final resolution = %+v, want a hit after two queries", resolution)
	}
}

func TestAuthoritativeNegativeTerminates(t *testing.T) {
	p := newPlanner(t, planCfg())
	mustBegin(t, p, "api")
	resolution := mustRecord(t, p, "api.svc.local", impl.OutcomeAuthoritativeNegative)
	if resolution.State != impl.ResolutionNotFound || resolution.Name != "api.svc.local" || resolution.Queries != 1 {
		t.Fatalf("resolution = %+v, want not found after one query", resolution)
	}
	if _, ok := p.Next(); ok {
		t.Fatal("Next returned a candidate after an authoritative negative")
	}
	stats := p.Stats()
	if stats.AuthoritativeNegatives != 1 || stats.Hits != 0 {
		t.Fatalf("stats = %+v, want one authoritative negative", stats)
	}
}

func TestTemporaryFailureDoesNotTerminate(t *testing.T) {
	p := newPlanner(t, planCfg())
	mustBegin(t, p, "api")
	resolution := mustRecord(t, p, "api.svc.local", impl.OutcomeTemporaryFailure)
	if resolution.State != impl.ResolutionPending || resolution.Queries != 1 {
		t.Fatalf("resolution after temporary failure = %+v, want pending", resolution)
	}
	next, ok := p.Next()
	if !ok || next.Name != "api.zone.local" {
		t.Fatalf("next = %+v/%v, want api.zone.local", next, ok)
	}
	resolution = mustRecord(t, p, "api.zone.local", impl.OutcomeHit)
	if resolution.State != impl.ResolutionHit {
		t.Fatalf("resolution = %+v, want a hit", resolution)
	}
	if stats := p.Stats(); stats.TemporaryFailures != 1 {
		t.Fatalf("temporary failures = %d, want 1", stats.TemporaryFailures)
	}
}

func TestQueryBudgetStopsUndecided(t *testing.T) {
	cfg := impl.PlanConfig{
		SearchDomains: []string{"a", "b", "c"},
		Ndots:         2,
		MaxCandidates: 10,
		MaxQueries:    2,
	}
	p := newPlanner(t, cfg)
	plan := mustBegin(t, p, "api")
	if len(plan.Candidates) != 4 {
		t.Fatalf("candidates = %d, want 4", len(plan.Candidates))
	}
	mustRecord(t, p, "api.a", impl.OutcomeNegative)
	resolution := mustRecord(t, p, "api.b", impl.OutcomeNegative)
	if resolution.State != impl.ResolutionUndecided || resolution.Queries != 2 {
		t.Fatalf("resolution = %+v, want undecided after two queries", resolution)
	}
	if _, ok := p.Next(); ok {
		t.Fatal("Next returned a candidate after the query budget was exhausted")
	}
	if pending := p.Pending(); pending != 2 {
		t.Fatalf("pending = %d, want 2 unqueried candidates", pending)
	}
	if stats := p.Stats(); stats.Undecided != 1 {
		t.Fatalf("undecided = %d, want 1", stats.Undecided)
	}
}

func TestStatsAccumulateAcrossRequests(t *testing.T) {
	p := newPlanner(t, planCfg())
	mustBegin(t, p, "api")
	mustRecord(t, p, "api.svc.local", impl.OutcomeNegative)
	mustRecord(t, p, "api.zone.local", impl.OutcomeHit)
	stats := p.Stats()
	if stats.Requests != 1 || stats.Queries != 2 || stats.Hits != 1 {
		t.Fatalf("stats = %+v, want one request, two queries and one hit", stats)
	}
	plan := mustBegin(t, p, "svc")
	if plan.Original != "svc" || plan.Candidates[0].Name != "svc.svc.local" {
		t.Fatalf("second plan = %+v, want a fresh svc plan", plan)
	}
	if stats := p.Stats(); stats.Requests != 2 || stats.Queries != 2 {
		t.Fatalf("stats before second query = %+v, want two requests and two queries", stats)
	}
	mustRecord(t, p, "svc.svc.local", impl.OutcomeHit)
	stats = p.Stats()
	if stats.Requests != 2 || stats.Queries != 3 || stats.Hits != 2 {
		t.Fatalf("stats = %+v, want two requests, three queries and two hits", stats)
	}
}

func TestSnapshotRestoreMidPlan(t *testing.T) {
	cfg := planCfg()
	p := newPlanner(t, cfg)
	mustBegin(t, p, "api")
	mustRecord(t, p, "api.svc.local", impl.OutcomeNegative)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot = %v, want nil", err)
	}
	restored := newPlanner(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore = %v, want nil", err)
	}
	if got, want := restored.Config(), p.Config(); !reflect.DeepEqual(got, want) {
		t.Fatalf("config = %+v, want %+v", got, want)
	}
	if pending := restored.Pending(); pending != 2 {
		t.Fatalf("restored pending = %d, want 2", pending)
	}
	if restored.Stats() != p.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), p.Stats())
	}
	next, ok := restored.Next()
	if !ok || next.Name != "api.zone.local" {
		t.Fatalf("restored next = %+v/%v, want api.zone.local", next, ok)
	}
	resolution := mustRecord(t, restored, "api.zone.local", impl.OutcomeHit)
	if resolution.State != impl.ResolutionHit || resolution.Queries != 2 {
		t.Fatalf("restored resolution = %+v, want a hit after two queries", resolution)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := newPlanner(t, planCfg())
	mustBegin(t, p, "api")
	mustRecord(t, p, "api.svc.local", impl.OutcomeNegative)
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if pending := p.Pending(); pending != 2 {
		t.Fatalf("pending after bad restore = %d, want 2", pending)
	}
	next, ok := p.Next()
	if !ok || next.Name != "api.zone.local" {
		t.Fatalf("next after bad restore = %+v/%v, want api.zone.local", next, ok)
	}
	resolution := mustRecord(t, p, "api.zone.local", impl.OutcomeHit)
	if resolution.State != impl.ResolutionHit {
		t.Fatalf("resolution after bad restore = %+v, want a hit", resolution)
	}
}
