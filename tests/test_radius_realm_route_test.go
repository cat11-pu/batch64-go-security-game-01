package task

import (
	"errors"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-auth-10"
)

func routeConfig() impl.RouteTableConfig {
	return impl.RouteTableConfig{MaxPending: 2, MaxRealmLen: 32, MaxStateLen: 64}
}

func newRouteTable(cfg impl.RouteTableConfig) *impl.RadiusRealmRoute {
	return impl.NewRadiusRealmRoute(cfg)
}

func corpRoute() impl.RealmRoute {
	return impl.RealmRoute{Realm: "corp.example", Target: "10.0.0.1:1812", MaxHops: 3}
}

func partnerRoute() impl.RealmRoute {
	return impl.RealmRoute{Realm: "partner.example", Target: "10.0.0.2:1812", MaxHops: 3}
}

func mustAddRoute(t *testing.T, r *impl.RadiusRealmRoute, route impl.RealmRoute) int {
	t.Helper()
	generation, err := r.AddRoute(route)
	if err != nil {
		t.Fatalf("AddRoute(%+v) failed: %v", route, err)
	}
	return generation
}

func mustSubmit(t *testing.T, r *impl.RadiusRealmRoute, req impl.SubmitRequest) impl.TransitState {
	t.Helper()
	state, err := r.Submit(req)
	if err != nil {
		t.Fatalf("Submit(%+v) failed: %v", req, err)
	}
	return state
}

func TestAddRouteValidatesAndIncrementsGeneration(t *testing.T) {
	r := newRouteTable(routeConfig())
	bad := []impl.RealmRoute{
		{Realm: " ", Target: "10.0.0.1:1812", MaxHops: 3},
		{Realm: "corp example", Target: "10.0.0.1:1812", MaxHops: 3},
		{Realm: "corp.example", Target: "10.0.0.1", MaxHops: 3},
		{Realm: "corp.example", Target: "10.0.0.1:1812", MaxHops: 0},
	}
	for _, route := range bad {
		if _, err := r.AddRoute(route); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("AddRoute(%+v) error = %v, want ErrInvalidRequest", route, err)
		}
	}
	if got := r.Generation(); got != 0 {
		t.Fatalf("generation after rejected routes = %d, want 0", got)
	}
	generation := mustAddRoute(t, r, corpRoute())
	if generation != 1 || r.Generation() != 1 {
		t.Fatalf("generation = %d/%d, want 1", generation, r.Generation())
	}
	route, ok := r.Lookup("corp.example")
	if !ok || route.Target != "10.0.0.1:1812" || route.Generation != 1 {
		t.Fatalf("Lookup = %+v/%v, want the corp route at generation 1", route, ok)
	}
}

func TestLookupRequiresExactRealm(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	for _, realm := range []string{"sub.corp.example", "corp.example.evil", "corp.example.", "CORP.EXAMPLE", "example"} {
		if _, ok := r.Lookup(realm); ok {
			t.Fatalf("Lookup(%q) matched a realm that is not registered", realm)
		}
	}
	mustAddRoute(t, r, impl.RealmRoute{Realm: "sub.corp.example", Target: "10.0.0.3:1812", MaxHops: 2})
	if _, ok := r.Lookup("sub.corp.example"); !ok {
		t.Fatal("Lookup missed the exact sub domain route")
	}
	if got := len(r.Routes()); got != 2 {
		t.Fatalf("routes = %d, want 2", got)
	}
}

func TestReplaceTableIsAtomic(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	generation, err := r.ReplaceTable([]impl.RealmRoute{corpRoute(), partnerRoute()})
	if err != nil {
		t.Fatalf("ReplaceTable failed: %v", err)
	}
	if generation != 2 || r.Generation() != 2 {
		t.Fatalf("generation = %d/%d, want 2", generation, r.Generation())
	}
	if got := len(r.Routes()); got != 2 {
		t.Fatalf("routes after replace = %d, want 2", got)
	}
	invalid := []impl.RealmRoute{corpRoute(), {Realm: "", Target: "10.0.0.9:1812", MaxHops: 1}}
	if _, err := r.ReplaceTable(invalid); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid replace error = %v, want ErrInvalidRequest", err)
	}
	if r.Generation() != 2 || len(r.Routes()) != 2 {
		t.Fatalf("table after invalid replace = generation %d with %d routes, want generation 2 with 2 routes", r.Generation(), len(r.Routes()))
	}
	if _, err := r.ReplaceTable(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty replace error = %v, want ErrInvalidRequest", err)
	}
}

func TestSubmitRecordsTransitState(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	state := mustSubmit(t, r, impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "opaque-1", Hops: 1})
	if state.RequestID != "req-1" || state.Realm != "corp.example" || state.Target != "10.0.0.1:1812" {
		t.Fatalf("transit state = %+v, want the corp target", state)
	}
	if state.Hops != 2 || state.Generation != 1 || state.State != "opaque-1" {
		t.Fatalf("transit state = %+v, want two hops at generation 1 with the original state", state)
	}
	pending, ok := r.Pending("req-1")
	if !ok || pending.Status != "forwarded" {
		t.Fatalf("pending = %+v/%v, want a forwarded record", pending, ok)
	}
	if pending.State != "opaque-1" || pending.Target != "10.0.0.1:1812" {
		t.Fatalf("pending record = %+v, want the recorded target and state", pending)
	}
	stats := r.Stats()
	if stats.Submitted != 1 || stats.Pending != 1 || stats.Routes != 1 || stats.Generation != 1 {
		t.Fatalf("stats = %+v, want one submitted pending request on generation 1", stats)
	}
}

func TestSubmitRejectsUnknownRealm(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	if _, err := r.Submit(impl.SubmitRequest{ID: "req-1", Realm: "ghost.example", State: "opaque-1"}); !errors.Is(err, impl.ErrNoRoute) {
		t.Fatalf("unknown realm error = %v, want ErrNoRoute", err)
	}
	if _, ok := r.Pending("req-1"); ok {
		t.Fatal("rejected request still left a pending record")
	}
	if got := r.Stats().Pending; got != 0 {
		t.Fatalf("pending count = %d, want 0", got)
	}
}

func TestSubmitRejectsDuplicateRequestID(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	mustSubmit(t, r, impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "opaque-1"})
	if _, err := r.Submit(impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "other"}); !errors.Is(err, impl.ErrDuplicateRequest) {
		t.Fatalf("duplicate request error = %v, want ErrDuplicateRequest", err)
	}
	pending, ok := r.Pending("req-1")
	if !ok || pending.State != "opaque-1" {
		t.Fatalf("pending = %+v/%v, want the first transit state untouched", pending, ok)
	}
}

func TestSubmitRejectsHopLimit(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	if _, err := r.Submit(impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "opaque-1", Hops: 4}); !errors.Is(err, impl.ErrHopLimit) {
		t.Fatalf("hop limit error = %v, want ErrHopLimit", err)
	}
	if _, ok := r.Pending("req-1"); ok {
		t.Fatal("over limit request still left a pending record")
	}
}

func TestSubmitRejectsPendingBudget(t *testing.T) {
	cfg := routeConfig()
	cfg.MaxPending = 1
	r := newRouteTable(cfg)
	mustAddRoute(t, r, corpRoute())
	mustSubmit(t, r, impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "opaque-1"})
	if _, err := r.Submit(impl.SubmitRequest{ID: "req-2", Realm: "corp.example", State: "opaque-2"}); !errors.Is(err, impl.ErrPendingBudget) {
		t.Fatalf("pending budget error = %v, want ErrPendingBudget", err)
	}
	if _, ok := r.Pending("req-2"); ok {
		t.Fatal("budget rejection still left a pending record")
	}
}

func TestSubmitRejectsOversizedRealmAndState(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	longRealm := strings.Repeat("a", 40) + ".example"
	if _, err := r.Submit(impl.SubmitRequest{ID: "req-1", Realm: longRealm, State: "opaque-1"}); !errors.Is(err, impl.ErrOversized) {
		t.Fatalf("oversized realm error = %v, want ErrOversized", err)
	}
	longState := strings.Repeat("s", 80)
	if _, err := r.Submit(impl.SubmitRequest{ID: "req-2", Realm: "corp.example", State: longState}); !errors.Is(err, impl.ErrOversized) {
		t.Fatalf("oversized state error = %v, want ErrOversized", err)
	}
	if got := r.Stats().Pending; got != 0 {
		t.Fatalf("pending count = %d, want 0", got)
	}
}

func TestAcceptReplyRequiresMatchingSource(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	mustSubmit(t, r, impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "opaque-1"})
	_, err := r.AcceptReply(impl.Reply{RequestID: "req-1", Source: "10.0.0.9:1812", State: "opaque-1"})
	if !errors.Is(err, impl.ErrReplySource) {
		t.Fatalf("reply source error = %v, want ErrReplySource", err)
	}
	pending, ok := r.Pending("req-1")
	if !ok || pending.Status != "forwarded" || pending.State != "opaque-1" || pending.Target != "10.0.0.1:1812" {
		t.Fatalf("pending after foreign reply = %+v/%v, want every field unchanged", pending, ok)
	}
}

func TestAcceptReplyRequiresVerbatimState(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	mustSubmit(t, r, impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "opaque-1"})
	_, err := r.AcceptReply(impl.Reply{RequestID: "req-1", Source: "10.0.0.1:1812", State: "opaque-1-rewritten"})
	if !errors.Is(err, impl.ErrStateMismatch) {
		t.Fatalf("transit state error = %v, want ErrStateMismatch", err)
	}
	pending, ok := r.Pending("req-1")
	if !ok || pending.Status != "forwarded" || pending.State != "opaque-1" {
		t.Fatalf("pending after rewritten state = %+v/%v, want the original forwarded record", pending, ok)
	}
}

func TestAcceptReplyCompletesOnce(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	mustSubmit(t, r, impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "opaque-1"})
	pending, err := r.AcceptReply(impl.Reply{RequestID: "req-1", Source: "10.0.0.1:1812", State: "opaque-1", Payload: "ok"})
	if err != nil {
		t.Fatalf("AcceptReply failed: %v", err)
	}
	if pending.Status != "accepted" {
		t.Fatalf("status = %q, want accepted", pending.Status)
	}
	if _, err := r.AcceptReply(impl.Reply{RequestID: "req-1", Source: "10.0.0.1:1812", State: "opaque-1"}); !errors.Is(err, impl.ErrReplyNotExpected) {
		t.Fatalf("second reply error = %v, want ErrReplyNotExpected", err)
	}
	if _, err := r.AcceptReply(impl.Reply{RequestID: "req-ghost", Source: "10.0.0.1:1812", State: "opaque-1"}); !errors.Is(err, impl.ErrUnknownRequest) {
		t.Fatalf("unknown reply error = %v, want ErrUnknownRequest", err)
	}
}

func TestCancelFreesPendingBudget(t *testing.T) {
	cfg := routeConfig()
	cfg.MaxPending = 1
	r := newRouteTable(cfg)
	mustAddRoute(t, r, corpRoute())
	mustSubmit(t, r, impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "opaque-1"})
	if err := r.Cancel("req-1"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if _, ok := r.Pending("req-1"); ok {
		t.Fatal("cancelled request is still pending")
	}
	mustSubmit(t, r, impl.SubmitRequest{ID: "req-2", Realm: "corp.example", State: "opaque-2"})
	if err := r.Cancel("req-2"); !errors.Is(err, impl.ErrUnknownRequest) {
		t.Fatalf("cancelling an already cancelled request error = %v, want ErrUnknownRequest", err)
	}
	if err := r.Cancel("req-ghost"); !errors.Is(err, impl.ErrUnknownRequest) {
		t.Fatalf("cancelling an unknown request error = %v, want ErrUnknownRequest", err)
	}
}

func TestSnapshotRestorePreservesGenerationAndPending(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	mustSubmit(t, r, impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "opaque-1", Hops: 1})
	data, err := r.ExportState()
	if err != nil {
		t.Fatalf("ExportState failed: %v", err)
	}
	restored := newRouteTable(routeConfig())
	if err := restored.RestoreState(data); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}
	if restored.Generation() != 1 {
		t.Fatalf("restored generation = %d, want 1", restored.Generation())
	}
	route, ok := restored.Lookup("corp.example")
	if !ok || route.Target != "10.0.0.1:1812" || route.Generation != 1 {
		t.Fatalf("restored route = %+v/%v, want the corp route at generation 1", route, ok)
	}
	pending, ok := restored.Pending("req-1")
	if !ok || pending.Status != "forwarded" || pending.State != "opaque-1" || pending.Hops != 2 {
		t.Fatalf("restored pending = %+v/%v, want the forwarded request", pending, ok)
	}
	if restored.Stats() != r.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
	accepted, err := restored.AcceptReply(impl.Reply{RequestID: "req-1", Source: "10.0.0.1:1812", State: "opaque-1"})
	if err != nil || accepted.Status != "accepted" {
		t.Fatalf("reply after restore = %+v/%v, want an accepted record", accepted, err)
	}
	if err := restored.RestoreState([]byte("not-a-state")); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("malformed restore error = %v, want ErrBadState", err)
	}
	if _, ok := restored.Pending("req-1"); !ok {
		t.Fatal("malformed restore dropped the existing pending request")
	}
}

func TestConcurrentRepliesAcceptOne(t *testing.T) {
	r := newRouteTable(routeConfig())
	mustAddRoute(t, r, corpRoute())
	mustSubmit(t, r, impl.SubmitRequest{ID: "req-1", Realm: "corp.example", State: "opaque-1"})

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := r.AcceptReply(impl.Reply{RequestID: "req-1", Source: "10.0.0.1:1812", State: "opaque-1"})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrReplyNotExpected):
		default:
			t.Fatalf("concurrent reply error = %v, want nil or ErrReplyNotExpected", err)
		}
	}
	if accepted != 1 {
		t.Fatalf("accepted replies = %d, want exactly 1", accepted)
	}
	pending, ok := r.Pending("req-1")
	if !ok || pending.Status != "accepted" {
		t.Fatalf("pending = %+v/%v, want an accepted record", pending, ok)
	}
	if got := r.Stats().Accepted; got != 1 {
		t.Fatalf("accepted counter = %d, want 1", got)
	}
}
