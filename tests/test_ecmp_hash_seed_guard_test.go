package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-net-13"
)

func guardConfig() impl.GuardConfig {
	return impl.GuardConfig{MaxNextHops: 4, MaxWeight: 10, MaxGroups: 3, SeedLen: 16}
}

func hops(addrs ...string) []impl.NextHop {
	out := make([]impl.NextHop, 0, len(addrs))
	for _, addr := range addrs {
		out = append(out, impl.NextHop{Addr: addr, Weight: 1})
	}
	return out
}

func mustCreateGroup(t *testing.T, g *impl.EcmpHashSeedGuard, groupID string, members []impl.NextHop) impl.GroupView {
	t.Helper()
	view, err := g.CreateGroup(groupID, members)
	if err != nil {
		t.Fatalf("CreateGroup(%q) failed: %v", groupID, err)
	}
	return view
}

func mustSelect(t *testing.T, g *impl.EcmpHashSeedGuard, groupID string, key impl.Key) impl.Selection {
	t.Helper()
	selection, err := g.Select(groupID, key)
	if err != nil {
		t.Fatalf("Select(%q) failed: %v", groupID, err)
	}
	return selection
}

func sampleKey(i int) impl.Key {
	return impl.Key{
		Src:     fmt.Sprintf("10.0.0.%d", i%200),
		Dst:     "service.example",
		SrcPort: 10000 + i,
		DstPort: 443,
		Proto:   "tcp",
	}
}

func TestCreateGroupValidatesAndRejectsDuplicates(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	if _, err := g.CreateGroup("", hops("192.0.2.1")); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank group error = %v, want ErrInvalidRequest", err)
	}
	view := mustCreateGroup(t, g, "g1", hops("192.0.2.1", "192.0.2.2"))
	if view.GroupID != "g1" || view.Generation != 1 || len(view.NextHops) != 2 {
		t.Fatalf("created group = %+v, want g1 generation 1 with two hops", view)
	}
	if _, err := g.CreateGroup("g1", hops("192.0.2.3")); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate group error = %v, want ErrGroupExists", err)
	}
	if _, err := g.View("missing"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown view error = %v, want ErrGroupNotFound", err)
	}
	if _, err := g.Select("missing", sampleKey(1)); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown select error = %v, want ErrGroupNotFound", err)
	}
	if err := g.RemoveGroup("missing"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown remove error = %v, want ErrGroupNotFound", err)
	}
	if _, ok := g.Generation("missing"); ok {
		t.Fatal("unknown group reported a generation")
	}
}

func TestNextHopValidation(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	if _, err := g.CreateGroup("blank-addr", []impl.NextHop{{Addr: " ", Weight: 1}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank address error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.CreateGroup("negative-weight", []impl.NextHop{{Addr: "192.0.2.1", Weight: -1}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative weight error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.CreateGroup("heavy", []impl.NextHop{{Addr: "192.0.2.1", Weight: 11}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("weight above maximum error = %v, want ErrInvalidRequest", err)
	}
	duplicate := []impl.NextHop{{Addr: "192.0.2.1", Weight: 1}, {Addr: "192.0.2.1", Weight: 2}}
	if _, err := g.CreateGroup("duplicate", duplicate); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate address error = %v, want ErrInvalidRequest", err)
	}
	if stats := g.Stats(); stats.Groups != 0 {
		t.Fatalf("groups after invalid creates = %d, want 0", stats.Groups)
	}
}

func TestNextHopAndGroupLimits(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	tooMany := hops("192.0.2.1", "192.0.2.2", "192.0.2.3", "192.0.2.4", "192.0.2.5")
	if _, err := g.CreateGroup("too-many", tooMany); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("too many hops error = %v, want ErrLimitExceeded", err)
	}
	mustCreateGroup(t, g, "g1", hops("192.0.2.1"))
	mustCreateGroup(t, g, "g2", hops("192.0.2.2"))
	mustCreateGroup(t, g, "g3", hops("192.0.2.3"))
	if _, err := g.CreateGroup("g4", hops("192.0.2.4")); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("group limit error = %v, want ErrLimitExceeded", err)
	}
}

func TestViewIsSortedAndDetached(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	mustCreateGroup(t, g, "g1", hops("192.0.2.3", "192.0.2.1", "192.0.2.2"))
	view, err := g.View("g1")
	if err != nil {
		t.Fatalf("View failed: %v", err)
	}
	want := []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"}
	if len(view.NextHops) != len(want) {
		t.Fatalf("view = %+v, want three hops", view)
	}
	for i, addr := range want {
		if view.NextHops[i].Addr != addr {
			t.Fatalf("hop %d = %q, want %q", i, view.NextHops[i].Addr, addr)
		}
	}
	view.NextHops[0].Weight = 9
	again, err := g.View("g1")
	if err != nil {
		t.Fatalf("second View failed: %v", err)
	}
	if again.NextHops[0].Weight != 1 {
		t.Fatalf("mutating the view changed the group: %+v", again.NextHops)
	}
	if generation, ok := g.Generation("g1"); !ok || generation != 1 {
		t.Fatalf("generation = %d/%v, want 1", generation, ok)
	}
}

func TestSameKeyStableWithinGeneration(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	mustCreateGroup(t, g, "g1", hops("192.0.2.1", "192.0.2.2", "192.0.2.3"))
	key := sampleKey(7)
	first := mustSelect(t, g, "g1", key)
	if first.GroupID != "g1" || first.Generation != 1 {
		t.Fatalf("selection = %+v, want group g1 generation 1", first)
	}
	for i := 0; i < 50; i++ {
		got := mustSelect(t, g, "g1", key)
		if got.NextHop.Addr != first.NextHop.Addr || got.Generation != first.Generation {
			t.Fatalf("selection %d = %+v, want stable hop %q", i, got, first.NextHop.Addr)
		}
	}
}

func TestSelectUsesOnlyGroupMembers(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	mustCreateGroup(t, g, "g1", hops("192.0.2.1", "192.0.2.2", "192.0.2.3"))
	seen := map[string]int{}
	for i := 0; i < 200; i++ {
		selection := mustSelect(t, g, "g1", sampleKey(i))
		switch selection.NextHop.Addr {
		case "192.0.2.1", "192.0.2.2", "192.0.2.3":
			seen[selection.NextHop.Addr]++
		default:
			t.Fatalf("selection %d returned non-member %q", i, selection.NextHop.Addr)
		}
	}
	for _, addr := range []string{"192.0.2.1", "192.0.2.2", "192.0.2.3"} {
		if seen[addr] == 0 {
			t.Fatalf("hop %q was never selected across 200 keys: %+v", addr, seen)
		}
	}
}

func TestEmptyGroupRejectsForwarding(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	view := mustCreateGroup(t, g, "g1", nil)
	if len(view.NextHops) != 0 || view.Generation != 1 {
		t.Fatalf("empty group = %+v, want generation 1 without hops", view)
	}
	if _, err := g.Select("g1", sampleKey(1)); !errors.Is(err, impl.ErrNoViableNextHop) {
		t.Fatalf("empty group select error = %v, want ErrNoViableNextHop", err)
	}
	if _, err := g.ReplaceGroup("g1", hops("192.0.2.1", "192.0.2.2")); err != nil {
		t.Fatalf("ReplaceGroup failed: %v", err)
	}
	if selection := mustSelect(t, g, "g1", sampleKey(1)); selection.Generation != 2 {
		t.Fatalf("selection after replace = %+v, want generation 2", selection)
	}
}

func TestAllZeroWeightsRejectForwarding(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	zero := []impl.NextHop{{Addr: "192.0.2.1", Weight: 0}, {Addr: "192.0.2.2", Weight: 0}}
	mustCreateGroup(t, g, "g1", zero)
	if _, err := g.Select("g1", sampleKey(2)); !errors.Is(err, impl.ErrNoViableNextHop) {
		t.Fatalf("zero weight select error = %v, want ErrNoViableNextHop", err)
	}
	if _, err := g.ReplaceGroup("g1", []impl.NextHop{
		{Addr: "192.0.2.2", Weight: 3},
	}); err != nil {
		t.Fatalf("ReplaceGroup failed: %v", err)
	}
	selection := mustSelect(t, g, "g1", sampleKey(2))
	if selection.NextHop.Addr != "192.0.2.2" {
		t.Fatalf("selection = %+v, want the only group member", selection)
	}
}

func TestReplaceGroupAdvancesGenerationOnce(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	first := mustCreateGroup(t, g, "g1", hops("192.0.2.1", "192.0.2.2"))
	if first.Generation != 1 {
		t.Fatalf("initial generation = %d, want 1", first.Generation)
	}
	second, err := g.ReplaceGroup("g1", hops("192.0.2.3", "192.0.2.4"))
	if err != nil {
		t.Fatalf("ReplaceGroup failed: %v", err)
	}
	if second.Generation != 2 || len(second.NextHops) != 2 || second.NextHops[0].Addr != "192.0.2.3" {
		t.Fatalf("second generation = %+v, want generation 2 with sorted new hops", second)
	}
	third, err := g.ReplaceGroup("g1", hops("192.0.2.5"))
	if err != nil {
		t.Fatalf("second ReplaceGroup failed: %v", err)
	}
	if third.Generation != 3 {
		t.Fatalf("third generation = %d, want 3", third.Generation)
	}
	if first.Generation != 1 || first.NextHops[0].Addr != "192.0.2.1" {
		t.Fatalf("old view mutated: %+v", first)
	}
	selection := mustSelect(t, g, "g1", sampleKey(3))
	if selection.Generation != 3 || selection.NextHop.Addr != "192.0.2.5" {
		t.Fatalf("selection = %+v, want generation 3 with the only hop", selection)
	}
}

func TestRemoveGroupDropsHistory(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	mustCreateGroup(t, g, "g1", hops("192.0.2.1"))
	if _, err := g.ReplaceGroup("g1", hops("192.0.2.2")); err != nil {
		t.Fatalf("ReplaceGroup failed: %v", err)
	}
	if err := g.RemoveGroup("g1"); err != nil {
		t.Fatalf("RemoveGroup failed: %v", err)
	}
	if _, err := g.Select("g1", sampleKey(4)); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("select after remove error = %v, want ErrGroupNotFound", err)
	}
	recreated := mustCreateGroup(t, g, "g1", hops("192.0.2.3"))
	if recreated.Generation != 1 {
		t.Fatalf("recreated generation = %d, want 1", recreated.Generation)
	}
}

func TestKeyPortValidation(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	mustCreateGroup(t, g, "g1", hops("192.0.2.1"))
	bad := sampleKey(1)
	bad.SrcPort = -1
	if _, err := g.Select("g1", bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative source port error = %v, want ErrInvalidRequest", err)
	}
	bad = sampleKey(1)
	bad.DstPort = 70000
	if _, err := g.Select("g1", bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("out of range destination port error = %v, want ErrInvalidRequest", err)
	}
}

func TestKeyNormalizationIsStable(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	mustCreateGroup(t, g, "g1", hops("192.0.2.1", "192.0.2.2", "192.0.2.3"))
	first := impl.Key{
		Src:     " 10.0.0.9 ",
		Dst:     "Service.Example.",
		SrcPort: 12345,
		DstPort: 443,
		Proto:   "TCP",
	}
	second := impl.Key{
		Src:     "10.0.0.9",
		Dst:     "service.example",
		SrcPort: 12345,
		DstPort: 443,
		Proto:   "tcp",
	}
	one := mustSelect(t, g, "g1", first)
	two := mustSelect(t, g, "g1", second)
	if one.NextHop.Addr != two.NextHop.Addr {
		t.Fatalf("normalized keys selected %q and %q", one.NextHop.Addr, two.NextHop.Addr)
	}
	if first.Src != " 10.0.0.9 " || first.Dst != "Service.Example." || first.Proto != "TCP" {
		t.Fatalf("Select mutated the caller key: %+v", first)
	}
}

func TestStatsCounters(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	mustCreateGroup(t, g, "g1", hops("192.0.2.1", "192.0.2.2"))
	mustCreateGroup(t, g, "g2", nil)
	if _, err := g.ReplaceGroup("g1", hops("192.0.2.3", "192.0.2.4", "192.0.2.5")); err != nil {
		t.Fatalf("ReplaceGroup failed: %v", err)
	}
	for i := 0; i < 3; i++ {
		mustSelect(t, g, "g1", sampleKey(i))
	}
	if _, err := g.Select("g2", sampleKey(9)); !errors.Is(err, impl.ErrNoViableNextHop) {
		t.Fatalf("empty group select error = %v, want ErrNoViableNextHop", err)
	}
	stats := g.Stats()
	if stats.Groups != 2 || stats.NextHops != 3 || stats.Replacements != 1 {
		t.Fatalf("stats = %+v, want two groups, three hops and one replacement", stats)
	}
	if stats.Selects != 3 || stats.Rejected != 1 {
		t.Fatalf("selection counters = %+v, want three selects and one rejection", stats)
	}
}

func TestConcurrentReplaceAndSelectUseWholeGenerations(t *testing.T) {
	g := impl.NewEcmpHashSeedGuard(guardConfig())
	mustCreateGroup(t, g, "g1", hops("192.0.2.1", "192.0.2.2"))
	oldSet := map[string]bool{"192.0.2.1": true, "192.0.2.2": true}
	newSet := map[string]bool{"192.0.2.3": true, "192.0.2.4": true}
	type result struct {
		selection impl.Selection
		err       error
	}
	const workers = 32
	results := make(chan result, workers)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if _, err := g.ReplaceGroup("g1", hops("192.0.2.3", "192.0.2.4")); err != nil {
			results <- result{err: err}
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			selection, err := g.Select("g1", sampleKey(i))
			results <- result{selection: selection, err: err}
		}(i)
	}
	wg.Wait()
	close(results)
	count := 0
	for got := range results {
		if got.err != nil {
			t.Fatalf("concurrent operation failed: %v", got.err)
		}
		if got.selection.GroupID == "" {
			continue
		}
		count++
		switch got.selection.Generation {
		case 1:
			if !oldSet[got.selection.NextHop.Addr] {
				t.Fatalf("generation 1 selected hop %q outside its set", got.selection.NextHop.Addr)
			}
		case 2:
			if !newSet[got.selection.NextHop.Addr] {
				t.Fatalf("generation 2 selected hop %q outside its set", got.selection.NextHop.Addr)
			}
		default:
			t.Fatalf("selection carried generation %d", got.selection.Generation)
		}
	}
	if count != workers {
		t.Fatalf("recorded %d selections, want %d", count, workers)
	}
	if generation, ok := g.Generation("g1"); !ok || generation != 2 {
		t.Fatalf("final generation = %d/%v, want 2", generation, ok)
	}
}

func TestSnapshotRestoreReproducesSelection(t *testing.T) {
	cfg := guardConfig()
	g := impl.NewEcmpHashSeedGuard(cfg)
	mustCreateGroup(t, g, "g1", hops("192.0.2.1", "192.0.2.2", "192.0.2.3"))
	if _, err := g.ReplaceGroup("g1", hops("192.0.2.4", "192.0.2.5")); err != nil {
		t.Fatalf("ReplaceGroup failed: %v", err)
	}
	key := sampleKey(11)
	before := mustSelect(t, g, "g1", key)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewEcmpHashSeedGuard(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after := mustSelect(t, restored, "g1", key)
	if after.Generation != before.Generation || after.NextHop.Addr != before.NextHop.Addr {
		t.Fatalf("selection after restore = %+v, want %+v", after, before)
	}
	if generation, ok := restored.Generation("g1"); !ok || generation != 2 {
		t.Fatalf("restored generation = %d/%v, want 2", generation, ok)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if generation, _ := restored.Generation("g1"); generation != 2 {
		t.Fatalf("generation after malformed restore = %d, want 2", generation)
	}
	if kept := mustSelect(t, restored, "g1", key); kept.NextHop.Addr != before.NextHop.Addr {
		t.Fatalf("selection after malformed restore = %+v, want %+v", kept, before)
	}
}
