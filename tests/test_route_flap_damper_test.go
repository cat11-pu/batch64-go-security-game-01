package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-net-03"
)

var damperBase = time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)

func damperCfg() impl.DamperConfig {
	return impl.DamperConfig{
		MaxPenalty:     1000,
		SuppressAbove:  250,
		ReuseBelow:     100,
		DecayPerSecond: 1,
		PenaltyPerFlap: 100,
	}
}

func newDamper(t *testing.T) *impl.RouteFlapDamper {
	t.Helper()
	d, err := impl.NewRouteFlapDamper(damperCfg())
	if err != nil {
		t.Fatalf("NewRouteFlapDamper = %v, want nil", err)
	}
	if d == nil {
		t.Fatal("NewRouteFlapDamper returned nil")
	}
	d.SetNow(damperBase)
	return d
}

func mustObserve(t *testing.T, d *impl.RouteFlapDamper, prefix, peer string, event impl.FlapEvent) impl.RouteState {
	t.Helper()
	state, err := d.Observe(prefix, peer, event)
	if err != nil {
		t.Fatalf("Observe(%q, %q, %v) = %v, want nil", prefix, peer, event, err)
	}
	return state
}

func closeEnough(got, want float64) bool {
	diff := got - want
	if diff < 0 {
		diff = -diff
	}
	return diff < 1e-9
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	valid := damperCfg()
	cases := map[string]impl.DamperConfig{
		"zero max":            {MaxPenalty: 0, SuppressAbove: 250, ReuseBelow: 100, DecayPerSecond: 1, PenaltyPerFlap: 100},
		"reuse not below":     {MaxPenalty: 1000, SuppressAbove: 100, ReuseBelow: 100, DecayPerSecond: 1, PenaltyPerFlap: 100},
		"threshold above max": {MaxPenalty: 200, SuppressAbove: 250, ReuseBelow: 100, DecayPerSecond: 1, PenaltyPerFlap: 100},
		"zero decay":          {MaxPenalty: 1000, SuppressAbove: 250, ReuseBelow: 100, DecayPerSecond: 0, PenaltyPerFlap: 100},
		"zero reuse":          {MaxPenalty: 1000, SuppressAbove: 250, ReuseBelow: 0, DecayPerSecond: 1, PenaltyPerFlap: 100},
		"zero flap penalty":   {MaxPenalty: 1000, SuppressAbove: 250, ReuseBelow: 100, DecayPerSecond: 1, PenaltyPerFlap: 0},
	}
	if _, err := impl.NewRouteFlapDamper(valid); err != nil {
		t.Fatalf("valid config error = %v, want nil", err)
	}
	for name, cfg := range cases {
		if _, err := impl.NewRouteFlapDamper(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("%s config error = %v, want ErrInvalidConfig", name, err)
		}
	}
}

func TestObserveValidatesInput(t *testing.T) {
	d := newDamper(t)
	if _, err := d.Observe("", "peer-a", impl.EventWithdraw); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank prefix error = %v, want ErrInvalidRequest", err)
	}
	if _, err := d.Observe("10.0.0.0/8", "  ", impl.EventWithdraw); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank peer error = %v, want ErrInvalidRequest", err)
	}
	if _, err := d.Observe("10.0.0.0/8", "peer-a", impl.EventUnknown); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown event error = %v, want ErrInvalidRequest", err)
	}
	if stats := d.Stats(); stats.Routes != 0 || stats.Penalties != 0 {
		t.Fatalf("stats = %+v, want no routes", stats)
	}
}

func TestWithdrawCreatesPenalizedRoute(t *testing.T) {
	d := newDamper(t)
	state := mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	if state.Prefix != "10.0.0.0/8" || state.Peer != "peer-a" {
		t.Fatalf("state identity = %+v, want the observed route", state)
	}
	if !closeEnough(state.Penalty, 100) {
		t.Fatalf("penalty = %v, want 100", state.Penalty)
	}
	if state.Suppressed || !state.Announceable {
		t.Fatalf("state = %+v, want an announceable route", state)
	}
	if got := d.Penalty("10.0.0.0/8", "peer-a"); !closeEnough(got, 100) {
		t.Fatalf("Penalty = %v, want 100", got)
	}
	if d.Suppressed("10.0.0.0/8", "peer-a") {
		t.Fatal("first withdrawal suppressed the route")
	}
	if !d.ShouldAnnounce("10.0.0.0/8", "peer-a") {
		t.Fatal("first withdrawal stopped announcement")
	}
	routes := d.Routes()
	if len(routes) != 1 || routes[0].Prefix != "10.0.0.0/8" || routes[0].Peer != "peer-a" {
		t.Fatalf("Routes = %+v, want one route", routes)
	}
	if stats := d.Stats(); stats.Routes != 1 || stats.Penalties != 1 || stats.Coalesced != 0 {
		t.Fatalf("stats = %+v, want one route and one penalty", stats)
	}
}

func TestAnnounceDoesNotAddPenalty(t *testing.T) {
	d := newDamper(t)
	state := mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventAnnounce)
	if !closeEnough(state.Penalty, 0) {
		t.Fatalf("announce penalty = %v, want 0", state.Penalty)
	}
	if !state.Announceable || state.Suppressed {
		t.Fatalf("state = %+v, want an announceable route", state)
	}
	if stats := d.Stats(); stats.Routes != 1 || stats.Penalties != 0 {
		t.Fatalf("stats = %+v, want one route and no penalty event", stats)
	}
}

func TestPenaltyDecaysContinuously(t *testing.T) {
	d := newDamper(t)
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(10 * time.Second))
	if got := d.Penalty("10.0.0.0/8", "peer-a"); !closeEnough(got, 90) {
		t.Fatalf("penalty after 10s = %v, want 90", got)
	}
	d.SetNow(damperBase.Add(30 * time.Second))
	if got := d.Penalty("10.0.0.0/8", "peer-a"); !closeEnough(got, 70) {
		t.Fatalf("penalty after 30s = %v, want 70", got)
	}
}

func TestPenaltyFloorsAtZero(t *testing.T) {
	d := newDamper(t)
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(2 * time.Hour))
	if got := d.Penalty("10.0.0.0/8", "peer-a"); !closeEnough(got, 0) {
		t.Fatalf("penalty after two hours = %v, want 0", got)
	}
	if d.Suppressed("10.0.0.0/8", "peer-a") {
		t.Fatal("fully decayed route is still suppressed")
	}
}

func TestRepeatedFlapsTriggerSuppression(t *testing.T) {
	d := newDamper(t)
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(time.Second))
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(2 * time.Second))
	state := mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	if !closeEnough(state.Penalty, 298) {
		t.Fatalf("penalty = %v, want 298", state.Penalty)
	}
	if !state.Suppressed || state.Announceable {
		t.Fatalf("state = %+v, want a suppressed route", state)
	}
	if !d.Suppressed("10.0.0.0/8", "peer-a") {
		t.Fatal("Suppressed = false after crossing the suppression line")
	}
	if d.ShouldAnnounce("10.0.0.0/8", "peer-a") {
		t.Fatal("ShouldAnnounce = true while suppressed")
	}
	if stats := d.Stats(); stats.Suppressed != 1 {
		t.Fatalf("suppressed routes = %d, want 1", stats.Suppressed)
	}
}

func TestHysteresisKeepsSuppressionInBand(t *testing.T) {
	d := newDamper(t)
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(time.Second))
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(2 * time.Second))
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)

	d.SetNow(damperBase.Add(52 * time.Second))
	if got := d.Penalty("10.0.0.0/8", "peer-a"); !closeEnough(got, 248) {
		t.Fatalf("penalty in the hysteresis band = %v, want 248", got)
	}
	if !d.Suppressed("10.0.0.0/8", "peer-a") {
		t.Fatal("suppression cleared inside the hysteresis band")
	}
	if d.ShouldAnnounce("10.0.0.0/8", "peer-a") {
		t.Fatal("announcement resumed inside the hysteresis band")
	}
}

func TestDecayBelowReuseRestoresAnnouncement(t *testing.T) {
	d := newDamper(t)
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(time.Second))
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(2 * time.Second))
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)

	d.SetNow(damperBase.Add(302 * time.Second))
	if got := d.Penalty("10.0.0.0/8", "peer-a"); !closeEnough(got, 0) {
		t.Fatalf("penalty after long decay = %v, want 0", got)
	}
	if d.Suppressed("10.0.0.0/8", "peer-a") {
		t.Fatal("suppression survived decay below the reuse line")
	}
	if !d.ShouldAnnounce("10.0.0.0/8", "peer-a") {
		t.Fatal("announcement did not resume below the reuse line")
	}
	if stats := d.Stats(); stats.Suppressed != 0 {
		t.Fatalf("suppressed routes = %d, want 0", stats.Suppressed)
	}
}

func TestRoutesAreIsolatedAndOrdered(t *testing.T) {
	d := newDamper(t)
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(time.Second))
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(2 * time.Second))
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	mustObserve(t, d, "10.0.0.0/8", "peer-b", impl.EventWithdraw)
	mustObserve(t, d, "192.168.0.0/16", "peer-a", impl.EventAnnounce)

	if d.Suppressed("10.0.0.0/8", "peer-b") {
		t.Fatal("suppressing peer-a also suppressed peer-b")
	}
	if d.Suppressed("192.168.0.0/16", "peer-a") {
		t.Fatal("suppressing one prefix also suppressed another prefix")
	}
	if !d.ShouldAnnounce("10.0.0.0/8", "peer-b") || !d.ShouldAnnounce("192.168.0.0/16", "peer-a") {
		t.Fatal("one suppressed route blocked an unrelated route")
	}
	routes := d.Routes()
	if len(routes) != 3 {
		t.Fatalf("routes = %d, want 3", len(routes))
	}
	want := [][2]string{
		{"10.0.0.0/8", "peer-a"},
		{"10.0.0.0/8", "peer-b"},
		{"192.168.0.0/16", "peer-a"},
	}
	for i, pair := range want {
		if routes[i].Prefix != pair[0] || routes[i].Peer != pair[1] {
			t.Fatalf("route %d = %s/%s, want %s/%s", i, routes[i].Prefix, routes[i].Peer, pair[0], pair[1])
		}
	}
}

func TestSameInstantEventsCoalesce(t *testing.T) {
	d := newDamper(t)
	first := mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	second := mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	if !closeEnough(first.Penalty, 100) || !closeEnough(second.Penalty, 100) {
		t.Fatalf("penalties = %v/%v, want 100/100", first.Penalty, second.Penalty)
	}
	stats := d.Stats()
	if stats.Penalties != 1 || stats.Coalesced != 1 {
		t.Fatalf("stats = %+v, want one penalty and one coalesced event", stats)
	}
	d.SetNow(damperBase.Add(time.Second))
	third := mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	if !closeEnough(third.Penalty, 199) {
		t.Fatalf("penalty after a later event = %v, want 199", third.Penalty)
	}
}

func TestConcurrentEventsCoalesceToSinglePenalty(t *testing.T) {
	d := newDamper(t)
	const workers = 32
	type result struct {
		state impl.RouteState
		err   error
	}
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			state, err := d.Observe("10.0.0.0/8", "peer-a", impl.EventWithdraw)
			results <- result{state: state, err: err}
		}()
	}
	wg.Wait()
	close(results)

	for res := range results {
		if res.err != nil {
			t.Fatalf("concurrent observe error = %v, want nil", res.err)
		}
		if !closeEnough(res.state.Penalty, 100) {
			t.Fatalf("concurrent penalty = %v, want 100", res.state.Penalty)
		}
	}
	if got := d.Penalty("10.0.0.0/8", "peer-a"); !closeEnough(got, 100) {
		t.Fatalf("final penalty = %v, want 100", got)
	}
	stats := d.Stats()
	if stats.Penalties != 1 || stats.Coalesced != workers-1 {
		t.Fatalf("stats = %+v, want one penalty and %d coalesced", stats, workers-1)
	}
}

func TestMarkPeerResetRequiresKnownPeer(t *testing.T) {
	d := newDamper(t)
	if err := d.MarkPeerReset("peer-ghost"); !errors.Is(err, impl.ErrUnknownPeer) {
		t.Fatalf("unknown peer reset error = %v, want ErrUnknownPeer", err)
	}
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	if err := d.MarkPeerReset("peer-a"); err != nil {
		t.Fatalf("MarkPeerReset = %v, want nil", err)
	}
	if stats := d.Stats(); stats.PeerResets != 1 {
		t.Fatalf("peer resets = %d, want 1", stats.PeerResets)
	}
}

func TestSnapshotRestorePreservesDamperState(t *testing.T) {
	d := newDamper(t)
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(time.Second))
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	d.SetNow(damperBase.Add(2 * time.Second))
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	mustObserve(t, d, "10.0.0.0/8", "peer-b", impl.EventAnnounce)

	data, err := d.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot = %v, want nil", err)
	}
	restored := newDamper(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore = %v, want nil", err)
	}
	restored.SetNow(damperBase.Add(2 * time.Second))
	if got := restored.Penalty("10.0.0.0/8", "peer-a"); !closeEnough(got, 298) {
		t.Fatalf("restored penalty = %v, want 298", got)
	}
	if !restored.Suppressed("10.0.0.0/8", "peer-a") {
		t.Fatal("restored route lost its suppression")
	}
	if restored.Stats() != d.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), d.Stats())
	}
	if len(restored.Routes()) != len(d.Routes()) {
		t.Fatalf("restored routes = %d, want %d", len(restored.Routes()), len(d.Routes()))
	}
	restored.SetNow(damperBase.Add(302 * time.Second))
	if restored.Suppressed("10.0.0.0/8", "peer-a") {
		t.Fatal("restored route did not keep decaying")
	}
	if !restored.ShouldAnnounce("10.0.0.0/8", "peer-a") {
		t.Fatal("restored route did not resume announcement")
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	d := newDamper(t)
	mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	if err := d.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := d.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := d.Penalty("10.0.0.0/8", "peer-a"); !closeEnough(got, 100) {
		t.Fatalf("penalty after bad restore = %v, want 100", got)
	}
	d.SetNow(damperBase.Add(time.Second))
	state := mustObserve(t, d, "10.0.0.0/8", "peer-a", impl.EventWithdraw)
	if !closeEnough(state.Penalty, 199) {
		t.Fatalf("penalty after bad restore and decay = %v, want 199", state.Penalty)
	}
}
