package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-game-dev-07"
)

func newRumorTracker() *impl.RumorDiffusionTracker {
	return impl.NewRumorDiffusionTracker(impl.RumorConfig{
		DecayPercent:    80,
		MinCredibility:  10,
		MaxHops:         5,
		MaxRumorsPerNpc: 2,
	})
}

func mustNpc(t *testing.T, tracker *impl.RumorDiffusionTracker, npc string) {
	t.Helper()
	if err := tracker.AddNpc(npc); err != nil {
		t.Fatalf("AddNpc(%q) failed: %v", npc, err)
	}
}

func mustRelation(t *testing.T, tracker *impl.RumorDiffusionTracker, from, to string) {
	t.Helper()
	if err := tracker.AddRelation(from, to); err != nil {
		t.Fatalf("AddRelation(%q, %q) failed: %v", from, to, err)
	}
}

func mustOriginate(t *testing.T, tracker *impl.RumorDiffusionTracker, rumorID, source string, credibility int) {
	t.Helper()
	if err := tracker.Originate(rumorID, source, credibility); err != nil {
		t.Fatalf("Originate(%q, %q, %d) failed: %v", rumorID, source, credibility, err)
	}
}

func mustRetell(t *testing.T, tracker *impl.RumorDiffusionTracker, retelling impl.Retelling) impl.Hearer {
	t.Helper()
	hearer, err := tracker.Retell(retelling)
	if err != nil {
		t.Fatalf("Retell(%+v) failed: %v", retelling, err)
	}
	return hearer
}

func TestAddNpcValidation(t *testing.T) {
	tracker := newRumorTracker()
	if err := tracker.AddNpc(""); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank npc error = %v, want ErrInvalidInput", err)
	}
	if err := tracker.AddNpc(""); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("second blank npc error = %v, want ErrInvalidInput", err)
	}
	mustNpc(t, tracker, "A")
	if err := tracker.AddNpc("A"); !errors.Is(err, impl.ErrNpcExists) {
		t.Fatalf("duplicate npc error = %v, want ErrNpcExists", err)
	}
	if stats := tracker.Stats(); stats.Npcs != 1 {
		t.Fatalf("stats = %+v, want one npc", stats)
	}
}

func TestAddRelationValidation(t *testing.T) {
	tracker := newRumorTracker()
	if err := tracker.AddRelation("A", "B"); !errors.Is(err, impl.ErrNpcNotFound) {
		t.Fatalf("unknown endpoint error = %v, want ErrNpcNotFound", err)
	}
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	if err := tracker.AddRelation("A", "A"); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("self relation error = %v, want ErrInvalidInput", err)
	}
	mustRelation(t, tracker, "A", "B")
	if err := tracker.AddRelation("A", "B"); !errors.Is(err, impl.ErrRelationExists) {
		t.Fatalf("duplicate relation error = %v, want ErrRelationExists", err)
	}
	if stats := tracker.Stats(); stats.Relations != 1 {
		t.Fatalf("stats = %+v, want one relation", stats)
	}
}

func TestOriginateRegistersSource(t *testing.T) {
	tracker := newRumorTracker()
	mustNpc(t, tracker, "A")
	mustOriginate(t, tracker, "r1", "A", 100)
	hearer, ok := tracker.Hearer("r1", "A")
	if !ok {
		t.Fatal("source npc is not registered as a hearer")
	}
	if hearer.Credibility != 100 || hearer.Hops != 0 || hearer.Seq != 0 || hearer.Source != "" {
		t.Fatalf("source hearer = %+v, want credibility 100, hops 0, seq 0, blank source", hearer)
	}
	if hearers := tracker.Hearers("r1"); len(hearers) != 1 || hearers[0].Npc != "A" {
		t.Fatalf("Hearers = %+v, want only A", hearers)
	}
	if stats := tracker.Stats(); stats.Npcs != 1 || stats.Rumors != 1 || stats.Hearers != 1 {
		t.Fatalf("stats = %+v, want one npc, one rumor, one hearer", stats)
	}
}

func TestOriginateValidation(t *testing.T) {
	tracker := newRumorTracker()
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	if err := tracker.Originate("", "A", 100); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank rumor error = %v, want ErrInvalidInput", err)
	}
	if err := tracker.Originate("r1", "", 100); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank source error = %v, want ErrInvalidInput", err)
	}
	if err := tracker.Originate("r1", "ghost", 100); !errors.Is(err, impl.ErrNpcNotFound) {
		t.Fatalf("unknown source error = %v, want ErrNpcNotFound", err)
	}
	if err := tracker.Originate("r1", "A", 5); !errors.Is(err, impl.ErrCredibilityLow) {
		t.Fatalf("low initial credibility error = %v, want ErrCredibilityLow", err)
	}
	mustOriginate(t, tracker, "r1", "A", 100)
	if err := tracker.Originate("r1", "B", 100); !errors.Is(err, impl.ErrRumorExists) {
		t.Fatalf("duplicate rumor error = %v, want ErrRumorExists", err)
	}
}

func TestRetellingDecaysCredibility(t *testing.T) {
	tracker := newRumorTracker()
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	mustNpc(t, tracker, "C")
	mustRelation(t, tracker, "A", "B")
	mustRelation(t, tracker, "B", "C")
	mustOriginate(t, tracker, "r1", "A", 100)
	first := mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "A", To: "B", Seq: 1})
	if first.Credibility != 80 || first.Hops != 1 || first.Seq != 1 || first.Source != "A" {
		t.Fatalf("first retelling = %+v, want credibility 80, hops 1 from A", first)
	}
	second := mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "B", To: "C", Seq: 2})
	if second.Credibility != 64 || second.Hops != 2 || second.Seq != 2 || second.Source != "B" {
		t.Fatalf("second retelling = %+v, want credibility 64, hops 2 from B", second)
	}
	hearer, ok := tracker.Hearer("r1", "C")
	if !ok || hearer.Credibility != 64 || hearer.Hops != 2 {
		t.Fatalf("stored hearer = %+v/%v, want credibility 64 and hops 2", hearer, ok)
	}
}

func TestRetellingRequiresRelation(t *testing.T) {
	tracker := newRumorTracker()
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	mustNpc(t, tracker, "C")
	mustRelation(t, tracker, "A", "B")
	mustOriginate(t, tracker, "r1", "A", 100)
	if _, err := tracker.Retell(impl.Retelling{RumorID: "r1", From: "A", To: "C", Seq: 1}); !errors.Is(err, impl.ErrRelationNotFound) {
		t.Fatalf("missing relation error = %v, want ErrRelationNotFound", err)
	}
	if _, ok := tracker.Hearer("r1", "C"); ok {
		t.Fatal("retelling without a relation still registered a hearer")
	}
}

func TestRetellingRequiresHearer(t *testing.T) {
	tracker := newRumorTracker()
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	mustRelation(t, tracker, "A", "B")
	mustRelation(t, tracker, "B", "A")
	mustOriginate(t, tracker, "r1", "A", 100)
	if _, err := tracker.Retell(impl.Retelling{RumorID: "r1", From: "B", To: "A", Seq: 1}); !errors.Is(err, impl.ErrNotHeard) {
		t.Fatalf("sender without rumor error = %v, want ErrNotHeard", err)
	}
	if _, err := tracker.Retell(impl.Retelling{RumorID: "r1", From: "A", To: "ghost", Seq: 1}); !errors.Is(err, impl.ErrNpcNotFound) {
		t.Fatalf("unknown receiver error = %v, want ErrNpcNotFound", err)
	}
}

func TestHopBudgetStopsSpread(t *testing.T) {
	tracker := impl.NewRumorDiffusionTracker(impl.RumorConfig{
		DecayPercent:    100,
		MinCredibility:  1,
		MaxHops:         2,
		MaxRumorsPerNpc: 2,
	})
	for _, npc := range []string{"A", "B", "C", "D"} {
		mustNpc(t, tracker, npc)
	}
	mustRelation(t, tracker, "A", "B")
	mustRelation(t, tracker, "B", "C")
	mustRelation(t, tracker, "C", "D")
	mustOriginate(t, tracker, "r1", "A", 100)
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "A", To: "B", Seq: 1})
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "B", To: "C", Seq: 2})
	if _, err := tracker.Retell(impl.Retelling{RumorID: "r1", From: "C", To: "D", Seq: 3}); !errors.Is(err, impl.ErrHopBudget) {
		t.Fatalf("over-budget retelling error = %v, want ErrHopBudget", err)
	}
	if _, ok := tracker.Hearer("r1", "D"); ok {
		t.Fatal("retelling past the hop budget still registered D")
	}
}

func TestCredibilityFloorStopsSpread(t *testing.T) {
	tracker := impl.NewRumorDiffusionTracker(impl.RumorConfig{
		DecayPercent:    50,
		MinCredibility:  30,
		MaxHops:         5,
		MaxRumorsPerNpc: 2,
	})
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	mustNpc(t, tracker, "C")
	mustRelation(t, tracker, "A", "B")
	mustRelation(t, tracker, "B", "C")
	mustOriginate(t, tracker, "r1", "A", 100)
	first := mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "A", To: "B", Seq: 1})
	if first.Credibility != 50 {
		t.Fatalf("first retelling credibility = %d, want 50", first.Credibility)
	}
	if _, err := tracker.Retell(impl.Retelling{RumorID: "r1", From: "B", To: "C", Seq: 2}); !errors.Is(err, impl.ErrCredibilityLow) {
		t.Fatalf("below-floor retelling error = %v, want ErrCredibilityLow", err)
	}
	if _, ok := tracker.Hearer("r1", "C"); ok {
		t.Fatal("below-floor retelling still registered C")
	}
}

func TestFrameOrderBySeqAndLatestWins(t *testing.T) {
	tracker := newRumorTracker()
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	mustNpc(t, tracker, "C")
	mustRelation(t, tracker, "A", "B")
	mustRelation(t, tracker, "A", "C")
	mustRelation(t, tracker, "C", "B")
	mustOriginate(t, tracker, "r1", "A", 100)
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "A", To: "C", Seq: 1})
	report, err := tracker.ApplyFrame([]impl.Retelling{
		{RumorID: "r1", From: "C", To: "B", Seq: 2},
		{RumorID: "r1", From: "A", To: "B", Seq: 5},
	})
	if err != nil {
		t.Fatalf("ApplyFrame failed: %v", err)
	}
	_ = report
	hearer, ok := tracker.Hearer("r1", "B")
	if !ok {
		t.Fatal("frame did not deliver the rumor to B")
	}
	if hearer.Credibility != 80 || hearer.Seq != 5 || hearer.Hops != 1 {
		t.Fatalf("B entry = %+v, want credibility 80 from sequence 5 at one hop", hearer)
	}
}

func TestStaleSeqRejected(t *testing.T) {
	tracker := newRumorTracker()
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	mustRelation(t, tracker, "A", "B")
	mustOriginate(t, tracker, "r1", "A", 100)
	first := mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "A", To: "B", Seq: 5})
	if first.Seq != 5 {
		t.Fatalf("first sequence = %d, want 5", first.Seq)
	}
	if _, err := tracker.Retell(impl.Retelling{RumorID: "r1", From: "A", To: "B", Seq: 4}); !errors.Is(err, impl.ErrStaleRetelling) {
		t.Fatalf("stale sequence error = %v, want ErrStaleRetelling", err)
	}
	hearer, ok := tracker.Hearer("r1", "B")
	if !ok || hearer.Seq != 5 || hearer.Credibility != 80 {
		t.Fatalf("B entry after stale retelling = %+v/%v, want sequence 5 and credibility 80", hearer, ok)
	}
}

func TestNpcRumorBudget(t *testing.T) {
	tracker := impl.NewRumorDiffusionTracker(impl.RumorConfig{
		DecayPercent:    80,
		MinCredibility:  1,
		MaxHops:         5,
		MaxRumorsPerNpc: 1,
	})
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	mustNpc(t, tracker, "C")
	mustRelation(t, tracker, "A", "B")
	mustRelation(t, tracker, "C", "B")
	mustOriginate(t, tracker, "r1", "A", 100)
	mustOriginate(t, tracker, "r2", "C", 100)
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "A", To: "B", Seq: 1})
	if _, err := tracker.Retell(impl.Retelling{RumorID: "r2", From: "C", To: "B", Seq: 2}); !errors.Is(err, impl.ErrNpcRumorBudget) {
		t.Fatalf("over-budget rumor error = %v, want ErrNpcRumorBudget", err)
	}
	if _, ok := tracker.Hearer("r2", "B"); ok {
		t.Fatal("over-budget retelling still registered the second rumor")
	}
}

func TestTraceFollowsChain(t *testing.T) {
	tracker := newRumorTracker()
	for _, npc := range []string{"A", "B", "C", "D"} {
		mustNpc(t, tracker, npc)
	}
	mustRelation(t, tracker, "A", "B")
	mustRelation(t, tracker, "B", "C")
	mustRelation(t, tracker, "C", "D")
	mustOriginate(t, tracker, "r1", "A", 100)
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "A", To: "B", Seq: 1})
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "B", To: "C", Seq: 2})
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "C", To: "D", Seq: 3})
	result, err := tracker.Trace("r1", "D")
	if err != nil {
		t.Fatalf("Trace failed: %v", err)
	}
	if result.Source != "A" || result.Hops != 3 {
		t.Fatalf("trace = %+v, want source A and three hops", result)
	}
	if len(result.Path) != 4 {
		t.Fatalf("trace path length = %d, want 4", len(result.Path))
	}
	want := []string{"A", "B", "C", "D"}
	for i, npc := range want {
		if result.Path[i].Npc != npc {
			t.Fatalf("trace path[%d] = %q, want %q", i, result.Path[i].Npc, npc)
		}
	}
	if result.Path[3].Seq != 3 || result.Path[3].Credibility != 51 {
		t.Fatalf("trace tail = %+v, want sequence 3 and credibility 51", result.Path[3])
	}
	sourceTrace, err := tracker.Trace("r1", "A")
	if err != nil || sourceTrace.Hops != 0 || len(sourceTrace.Path) != 1 {
		t.Fatalf("source trace = %+v/%v, want a single-hop-free source", sourceTrace, err)
	}
	if _, err := tracker.Trace("r1", "ghost"); !errors.Is(err, impl.ErrNotHeard) {
		t.Fatalf("unknown hearer trace error = %v, want ErrNotHeard", err)
	}
}

func TestDebunkClearsHearersAndBlocks(t *testing.T) {
	tracker := newRumorTracker()
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	mustNpc(t, tracker, "C")
	mustRelation(t, tracker, "A", "B")
	mustRelation(t, tracker, "B", "C")
	mustOriginate(t, tracker, "r1", "A", 100)
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "A", To: "B", Seq: 1})
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "B", To: "C", Seq: 2})
	if err := tracker.Debunk("r1"); err != nil {
		t.Fatalf("Debunk failed: %v", err)
	}
	if _, ok := tracker.Hearer("r1", "B"); ok {
		t.Fatal("debunk left the B hearing entry in place")
	}
	if _, ok := tracker.Hearer("r1", "C"); ok {
		t.Fatal("debunk left the C hearing entry in place")
	}
	if _, err := tracker.Retell(impl.Retelling{RumorID: "r1", From: "B", To: "C", Seq: 3}); !errors.Is(err, impl.ErrRumorDebunked) {
		t.Fatalf("retelling after debunk error = %v, want ErrRumorDebunked", err)
	}
	if err := tracker.Debunk("r1"); err != nil {
		t.Fatalf("repeated debunk failed: %v", err)
	}
	if err := tracker.Debunk("ghost"); !errors.Is(err, impl.ErrRumorNotFound) {
		t.Fatalf("unknown debunk error = %v, want ErrRumorNotFound", err)
	}
}

func TestSnapshotRestorePreservesRumors(t *testing.T) {
	tracker := newRumorTracker()
	mustNpc(t, tracker, "A")
	mustNpc(t, tracker, "B")
	mustNpc(t, tracker, "C")
	mustRelation(t, tracker, "A", "B")
	mustRelation(t, tracker, "B", "C")
	mustOriginate(t, tracker, "r1", "A", 100)
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "A", To: "B", Seq: 1})
	mustRetell(t, tracker, impl.Retelling{RumorID: "r1", From: "B", To: "C", Seq: 2})
	data, err := tracker.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRumorTracker()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, npc := range []string{"A", "B", "C"} {
		want, ok := tracker.Hearer("r1", npc)
		if !ok {
			t.Fatalf("original tracker lost hearer %q", npc)
		}
		got, ok := restored.Hearer("r1", npc)
		if !ok || got != want {
			t.Fatalf("restored hearer %q = %+v/%v, want %+v", npc, got, ok, want)
		}
	}
	before := tracker.Stats()
	after := restored.Stats()
	if after.Npcs != before.Npcs || after.Relations != before.Relations || after.Rumors != before.Rumors || after.Hearers != before.Hearers {
		t.Fatalf("restored stats = %+v, want %+v", after, before)
	}
	trace, err := restored.Trace("r1", "C")
	if err != nil || trace.Source != "A" || trace.Hops != 2 {
		t.Fatalf("restored trace = %+v/%v, want source A and two hops", trace, err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if got, ok := restored.Hearer("r1", "C"); !ok || got.Hops != 2 {
		t.Fatalf("hearer after bad restore = %+v/%v, want the previous entry", got, ok)
	}
}
