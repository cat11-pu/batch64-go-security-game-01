package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-net-07"
)

func newGuard(maxPeers int) *impl.TimestampPawsGuard {
	return impl.NewTimestampPawsGuard(impl.PawsConfig{RequireTimestamp: true, MaxPeers: maxPeers})
}

func mustOpen(t *testing.T, g *impl.TimestampPawsGuard, peerID string) {
	t.Helper()
	if err := g.OpenPeer(peerID); err != nil {
		t.Fatalf("OpenPeer(%q) failed: %v", peerID, err)
	}
}

func mustNegotiate(t *testing.T, g *impl.TimestampPawsGuard, peerID string, require bool) {
	t.Helper()
	if err := g.Negotiate(peerID, require); err != nil {
		t.Fatalf("Negotiate(%q, %v) failed: %v", peerID, require, err)
	}
}

func mustAdmit(t *testing.T, g *impl.TimestampPawsGuard, peerID string, timestamp uint32) impl.Decision {
	t.Helper()
	decision, err := g.Admit(peerID, timestamp)
	if err != nil {
		t.Fatalf("Admit(%q, %d) failed: %v", peerID, timestamp, err)
	}
	return decision
}

func TestOpenPeerValidatesAndIsIdempotent(t *testing.T) {
	g := newGuard(4)
	if err := g.OpenPeer("  "); !errors.Is(err, impl.ErrInvalidPeer) {
		t.Fatalf("blank peer error = %v, want ErrInvalidPeer", err)
	}
	mustOpen(t, g, "peer-a")
	if err := g.OpenPeer("peer-a"); err != nil {
		t.Fatalf("repeated open failed: %v", err)
	}
	state, ok := g.State("peer-a")
	if !ok || !state.Opened || state.Negotiated || state.Watermark != 0 {
		t.Fatalf("state after open = %+v/%v, want an opened, unnegotiated peer", state, ok)
	}
	if _, ok := g.State("peer-missing"); ok {
		t.Fatal("State reported an untracked peer")
	}
	if stats := g.Stats(); stats.Peers != 1 || stats.Negotiated != 0 {
		t.Fatalf("stats after open = %+v, want one peer", stats)
	}
}

func TestNegotiateRequiresKnownPeerAndOnce(t *testing.T) {
	g := newGuard(4)
	if err := g.Negotiate("peer-missing", true); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("unknown negotiate error = %v, want ErrPeerUnknown", err)
	}
	mustOpen(t, g, "peer-a")
	mustNegotiate(t, g, "peer-a", true)
	state, ok := g.State("peer-a")
	if !ok || !state.Negotiated || !state.RequireTimestamp {
		t.Fatalf("state after negotiate = %+v/%v, want timestamps required", state, ok)
	}
	if err := g.Negotiate("peer-a", false); !errors.Is(err, impl.ErrAlreadyNegotiated) {
		t.Fatalf("repeated negotiate error = %v, want ErrAlreadyNegotiated", err)
	}
	if stats := g.Stats(); stats.Negotiated != 1 {
		t.Fatalf("stats after negotiate = %+v, want one negotiated peer", stats)
	}
}

func TestAdmitBeforeNegotiationAcceptsWithoutWatermark(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	first := mustAdmit(t, g, "peer-a", 10)
	if !first.Accepted {
		t.Fatalf("first decision = %+v, want an accepted packet", first)
	}
	second := mustAdmit(t, g, "peer-a", 5)
	if !second.Accepted {
		t.Fatalf("second decision = %+v, want an accepted packet before negotiation", second)
	}
	if first.Watermark != 0 || second.Watermark != 0 {
		t.Fatalf("watermarks = %d/%d, want zero before negotiation", first.Watermark, second.Watermark)
	}
	state, ok := g.State("peer-a")
	if !ok || state.Watermark != 0 || state.Accepted != 2 {
		t.Fatalf("state = %+v/%v, want two accepted packets and no watermark", state, ok)
	}
}

func TestAdmitAdvancesWatermarkInOrder(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	mustNegotiate(t, g, "peer-a", true)
	values := []uint32{100, 200, 300}
	for _, value := range values {
		decision := mustAdmit(t, g, "peer-a", value)
		if !decision.Accepted || decision.Watermark != uint64(value) {
			t.Fatalf("decision for %d = %+v, want an accepted packet with watermark %d", value, decision, value)
		}
	}
	state, ok := g.State("peer-a")
	if !ok || state.Watermark != 300 || state.LastTimestamp != 300 || state.WrapBase != 0 {
		t.Fatalf("state = %+v/%v, want watermark 300 without a wrap", state, ok)
	}
	if stats := g.Stats(); stats.Accepted != 3 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want three accepted packets", stats)
	}
}

func TestAdmitDropsStaleTimestamp(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	mustNegotiate(t, g, "peer-a", true)
	mustAdmit(t, g, "peer-a", 300)
	decision := mustAdmit(t, g, "peer-a", 100)
	if decision.Accepted {
		t.Fatalf("decision for a stale timestamp = %+v, want a dropped packet", decision)
	}
	if decision.Reason == "" {
		t.Fatal("dropped decision carried no reason")
	}
	if decision.Watermark != 300 {
		t.Fatalf("watermark after stale packet = %d, want 300", decision.Watermark)
	}
	state, ok := g.State("peer-a")
	if !ok || state.Watermark != 300 || state.Rejected != 1 || state.Accepted != 1 {
		t.Fatalf("state = %+v/%v, want the watermark kept at 300", state, ok)
	}
	next := mustAdmit(t, g, "peer-a", 400)
	if !next.Accepted || next.Watermark != 400 {
		t.Fatalf("decision after a stale packet = %+v, want an accepted packet with watermark 400", next)
	}
}

func TestAdmitAcceptsWrapNearZero(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	mustNegotiate(t, g, "peer-a", true)
	before := mustAdmit(t, g, "peer-a", 0xFFFFFFF0)
	if !before.Accepted || before.Wrapped || before.Watermark != 0xFFFFFFF0 {
		t.Fatalf("decision before wrap = %+v, want watermark 0xFFFFFFF0", before)
	}
	wrapped := mustAdmit(t, g, "peer-a", 0x10)
	if !wrapped.Accepted || !wrapped.Wrapped {
		t.Fatalf("decision across the wrap = %+v, want an accepted wrapped packet", wrapped)
	}
	if wrapped.Watermark != 0x100000010 {
		t.Fatalf("watermark after wrap = %#x, want 0x100000010", wrapped.Watermark)
	}
	state, ok := g.State("peer-a")
	if !ok || state.WrapBase != 1 || state.LastTimestamp != 0x10 {
		t.Fatalf("state after wrap = %+v/%v, want wrap base 1 and last timestamp 0x10", state, ok)
	}
	next := mustAdmit(t, g, "peer-a", 0x20)
	if !next.Accepted || next.Wrapped || next.Watermark != 0x100000020 {
		t.Fatalf("decision after wrap = %+v, want watermark 0x100000020", next)
	}
}

func TestRejectedTimestampKeepsWrapBase(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	mustNegotiate(t, g, "peer-a", true)
	mustAdmit(t, g, "peer-a", 0xFFFFFFF0)
	decision := mustAdmit(t, g, "peer-a", 0xFFFFFF00)
	if decision.Accepted || decision.Wrapped {
		t.Fatalf("decision for an old timestamp = %+v, want a dropped packet", decision)
	}
	state, ok := g.State("peer-a")
	if !ok || state.WrapBase != 0 || state.Watermark != 0xFFFFFFF0 {
		t.Fatalf("state after rejection = %+v/%v, want the watermark and wrap base kept", state, ok)
	}
	wrapped := mustAdmit(t, g, "peer-a", 0x20)
	if !wrapped.Accepted || !wrapped.Wrapped || wrapped.Watermark != 0x100000020 {
		t.Fatalf("decision after rejection = %+v, want an accepted wrapped packet", wrapped)
	}
	state, ok = g.State("peer-a")
	if !ok || state.WrapBase != 1 {
		t.Fatalf("wrap base after acceptance = %+v/%v, want 1", state, ok)
	}
}

func TestPeerBudgetCapsOpenPeers(t *testing.T) {
	g := newGuard(2)
	mustOpen(t, g, "peer-a")
	mustOpen(t, g, "peer-b")
	if err := g.OpenPeer("peer-c"); !errors.Is(err, impl.ErrPeerBudget) {
		t.Fatalf("third open error = %v, want ErrPeerBudget", err)
	}
	if stats := g.Stats(); stats.Peers != 2 {
		t.Fatalf("stats at the peer bound = %+v, want two peers", stats)
	}
	if err := g.ClosePeer("peer-a"); err != nil {
		t.Fatalf("ClosePeer failed: %v", err)
	}
	mustOpen(t, g, "peer-c")
	if stats := g.Stats(); stats.Peers != 2 {
		t.Fatalf("stats after reopening = %+v, want two peers", stats)
	}
}

func TestClosePeerRejectsFurtherAdmit(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	mustNegotiate(t, g, "peer-a", true)
	mustAdmit(t, g, "peer-a", 42)
	if err := g.ClosePeer("peer-a"); err != nil {
		t.Fatalf("ClosePeer failed: %v", err)
	}
	if _, err := g.Admit("peer-a", 43); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("admit after close error = %v, want ErrPeerUnknown", err)
	}
	if _, ok := g.State("peer-a"); ok {
		t.Fatal("a closed peer is still reported by State")
	}
	if err := g.ClosePeer("peer-a"); !errors.Is(err, impl.ErrPeerUnknown) {
		t.Fatalf("repeated close error = %v, want ErrPeerUnknown", err)
	}
}

func TestStatsCountsAcceptedAndRejected(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	mustOpen(t, g, "peer-b")
	mustNegotiate(t, g, "peer-a", true)
	mustNegotiate(t, g, "peer-b", true)
	mustAdmit(t, g, "peer-a", 10)
	mustAdmit(t, g, "peer-a", 5)
	mustAdmit(t, g, "peer-b", 20)
	mustAdmit(t, g, "peer-b", 30)
	stats := g.Stats()
	if stats.Peers != 2 || stats.Negotiated != 2 || stats.Accepted != 3 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want two peers, three accepted and one rejected", stats)
	}
	state, ok := g.State("peer-a")
	if !ok || state.Accepted != 1 || state.Rejected != 1 || state.Watermark != 10 {
		t.Fatalf("peer-a state = %+v/%v, want one accepted, one rejected and watermark 10", state, ok)
	}
}

func TestWatermarkVisibility(t *testing.T) {
	g := newGuard(4)
	if _, ok := g.Watermark("peer-missing"); ok {
		t.Fatal("Watermark reported an untracked peer")
	}
	mustOpen(t, g, "peer-a")
	mustNegotiate(t, g, "peer-a", true)
	mustAdmit(t, g, "peer-a", 0xFFFFFFF0)
	value, ok := g.Watermark("peer-a")
	if !ok || value != 0xFFFFFFF0 {
		t.Fatalf("Watermark = %#x/%v, want 0xFFFFFFF0", value, ok)
	}
	mustAdmit(t, g, "peer-a", 0x5)
	value, ok = g.Watermark("peer-a")
	if !ok || value != 0x100000005 {
		t.Fatalf("Watermark = %#x/%v, want 0x100000005", value, ok)
	}
}

func TestSnapshotRestorePreservesWatermark(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	mustOpen(t, g, "peer-b")
	mustOpen(t, g, "peer-c")
	mustNegotiate(t, g, "peer-a", true)
	mustNegotiate(t, g, "peer-b", true)
	mustAdmit(t, g, "peer-a", 0xFFFFFFF0)
	mustAdmit(t, g, "peer-a", 0x10)
	mustAdmit(t, g, "peer-b", 9)
	mustAdmit(t, g, "peer-b", 4)
	wantStats := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewTimestampPawsGuard(impl.PawsConfig{RequireTimestamp: false, MaxPeers: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if got := restored.Stats(); got != wantStats {
		t.Fatalf("restored stats = %+v, want %+v", got, wantStats)
	}
	state, ok := restored.State("peer-a")
	if !ok || state.Watermark != 0x100000010 || state.WrapBase != 1 || !state.RequireTimestamp {
		t.Fatalf("restored peer-a = %+v/%v, want watermark 0x100000010 and wrap base 1", state, ok)
	}
	next := mustAdmit(t, restored, "peer-a", 0x20)
	if !next.Accepted || next.Wrapped || next.Watermark != 0x100000020 {
		t.Fatalf("decision after restore = %+v, want the watermark to continue", next)
	}
	before := mustAdmit(t, restored, "peer-c", 77)
	if !before.Accepted || before.Watermark != 0 {
		t.Fatalf("decision on unnegotiated peer = %+v, want acceptance without a watermark", before)
	}
	state, ok = restored.State("peer-c")
	if !ok || state.Negotiated {
		t.Fatalf("restored peer-c = %+v/%v, want an unnegotiated peer", state, ok)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	mustNegotiate(t, g, "peer-a", true)
	mustAdmit(t, g, "peer-a", 500)
	before := g.Stats()
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	state, ok := g.State("peer-a")
	if !ok || state.Watermark != 500 || !state.Negotiated {
		t.Fatalf("state after bad restore = %+v/%v, want watermark 500 kept", state, ok)
	}
}

func TestConcurrentAdmitKeepsSingleWatermark(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	mustNegotiate(t, g, "peer-a", true)
	const workers = 40
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 1; i <= workers; i++ {
		value := uint32(i)
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := g.Admit("peer-a", value); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent admit error = %v, want nil", err)
	}
	state, ok := g.State("peer-a")
	if !ok || state.Watermark != workers {
		t.Fatalf("state after concurrent admits = %+v/%v, want watermark %d", state, ok, workers)
	}
	stats := g.Stats()
	if stats.Accepted+stats.Rejected != workers || stats.Accepted < 1 || stats.Duplicates != 0 {
		t.Fatalf("stats after concurrent admits = %+v, want %d decisions without duplicates", stats, workers)
	}
}

func TestNegotiateWithoutRequirementStillTracksOrder(t *testing.T) {
	g := newGuard(4)
	mustOpen(t, g, "peer-a")
	mustNegotiate(t, g, "peer-a", false)
	accepted := mustAdmit(t, g, "peer-a", 100)
	if !accepted.Accepted || accepted.Watermark != 100 {
		t.Fatalf("first decision = %+v, want an accepted packet with watermark 100", accepted)
	}
	stale := mustAdmit(t, g, "peer-a", 50)
	if stale.Accepted || stale.Watermark != 100 {
		t.Fatalf("stale decision = %+v, want a dropped packet with watermark 100", stale)
	}
	state, ok := g.State("peer-a")
	if !ok || state.RequireTimestamp || state.Accepted != 1 || state.Rejected != 1 {
		t.Fatalf("state = %+v/%v, want the requirement off and one rejection", state, ok)
	}
}
