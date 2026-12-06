package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-sys-03"
)

func newInodeGuard(maxInodes, maxAudit, maxGenerations int) *impl.InodeTimeMonotonicGuard {
	return impl.NewInodeTimeMonotonicGuard(impl.InodeTimeConfig{
		MaxInodes:           maxInodes,
		MaxAuditEntries:     maxAudit,
		MaxClockGenerations: maxGenerations,
	})
}

func mustInodeTimes(t *testing.T, g *impl.InodeTimeMonotonicGuard, path string) impl.InodeTimes {
	t.Helper()
	times, ok := g.Times(path)
	if !ok {
		t.Fatalf("Times(%q) missing", path)
	}
	return times
}

func TestCreateValidatesAndRejectsDuplicates(t *testing.T) {
	g := newInodeGuard(2, 8, 8)
	if err := g.Create(" ", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Create("a", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative tick error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Create("a", 10); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := g.Create("a", 11); !errors.Is(err, impl.ErrInodeExists) {
		t.Fatalf("duplicate create error = %v, want ErrInodeExists", err)
	}
	if _, ok := g.Times("missing"); ok {
		t.Fatal("Times reported an unknown inode")
	}
	if err := g.Create("b", 10); err != nil {
		t.Fatalf("second Create failed: %v", err)
	}
	if err := g.Create("c", 10); !errors.Is(err, impl.ErrInodeBudget) {
		t.Fatalf("third create error = %v, want ErrInodeBudget", err)
	}
}

func TestCreateStampsTimesAtCurrentGeneration(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if err := g.SetClock(100); err != nil {
		t.Fatalf("SetClock failed: %v", err)
	}
	if err := g.Create("a", 50); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	times := mustInodeTimes(t, g, "a")
	if times.Atime != 50 || times.Mtime != 50 || times.Ctime != 50 {
		t.Fatalf("times = %+v, want all three at 50", times)
	}
	if times.Generation != 1 || times.PreAdjustment {
		t.Fatalf("generation = %d preAdjustment = %v, want 1 and false", times.Generation, times.PreAdjustment)
	}
}

func TestReadAdvancesOnlyAtime(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if err := g.SetClock(10); err != nil {
		t.Fatalf("SetClock failed: %v", err)
	}
	if err := g.Create("a", 10); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := g.SetClock(20); err != nil {
		t.Fatalf("SetClock failed: %v", err)
	}
	times, err := g.Read("a", 15)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if times.Atime != 15 || times.Mtime != 10 || times.Ctime != 10 {
		t.Fatalf("times after read = %+v, want atime 15 and mtime/ctime 10", times)
	}
	if times.Generation != 1 {
		t.Fatalf("generation after read = %d, want 1", times.Generation)
	}
}

func TestReadNeverMovesAtimeBackward(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if err := g.Create("a", 10); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	times, err := g.Read("a", 5)
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	if times.Atime != 10 {
		t.Fatalf("atime after backward read = %d, want 10", times.Atime)
	}
	if stats := g.Stats(); stats.AuditEntries != 1 {
		t.Fatalf("audit entries after no-op read = %d, want 1", stats.AuditEntries)
	}
}

func TestSetMtimeRejectsRollback(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if err := g.Create("a", 20); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := g.SetMtime("a", 15); !errors.Is(err, impl.ErrTimeRollback) {
		t.Fatalf("rollback error = %v, want ErrTimeRollback", err)
	}
	times := mustInodeTimes(t, g, "a")
	if times.Mtime != 20 || times.Atime != 20 || times.Ctime != 20 {
		t.Fatalf("times after rejected rollback = %+v, want all at 20", times)
	}
}

func TestSetMtimeAdvancesForward(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if err := g.Create("a", 10); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	times, err := g.SetMtime("a", 30)
	if err != nil {
		t.Fatalf("SetMtime failed: %v", err)
	}
	if times.Mtime != 30 || times.Atime != 10 || times.Ctime != 10 {
		t.Fatalf("times after advance = %+v, want mtime 30 and atime/ctime 10", times)
	}
	if times.Generation != 1 {
		t.Fatalf("generation after advance = %d, want 1", times.Generation)
	}
}

func TestChmodAdvancesCtimeToClock(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if err := g.SetClock(40); err != nil {
		t.Fatalf("SetClock failed: %v", err)
	}
	if err := g.Create("a", 10); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := g.SetClock(60); err != nil {
		t.Fatalf("SetClock failed: %v", err)
	}
	times, err := g.Chmod("a")
	if err != nil {
		t.Fatalf("Chmod failed: %v", err)
	}
	if times.Ctime != 60 || times.Mtime != 10 || times.Atime != 10 {
		t.Fatalf("times after chmod = %+v, want ctime 60 and mtime/atime 10", times)
	}
}

func TestAdjustClockAdvancesGeneration(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if err := g.SetClock(100); err != nil {
		t.Fatalf("SetClock failed: %v", err)
	}
	if err := g.Create("a", 80); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	generation, err := g.AdjustClock(10)
	if err != nil {
		t.Fatalf("AdjustClock failed: %v", err)
	}
	if generation != 2 {
		t.Fatalf("generation = %d, want 2", generation)
	}
	stats := g.Stats()
	if stats.ClockGeneration != 2 || stats.Adjustments != 1 {
		t.Fatalf("stats after adjustment = %+v, want generation 2 and one adjustment", stats)
	}
}

func TestTimesMarksPreAdjustment(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if err := g.SetClock(1000); err != nil {
		t.Fatalf("SetClock failed: %v", err)
	}
	if err := g.Create("a", 900); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := g.AdjustClock(-950); err != nil {
		t.Fatalf("AdjustClock failed: %v", err)
	}
	times := mustInodeTimes(t, g, "a")
	if !times.PreAdjustment || times.Generation != 1 || times.Mtime != 900 {
		t.Fatalf("times after backward adjustment = %+v, want pre-adjustment generation 1 with mtime 900", times)
	}
	updated, err := g.Chmod("a")
	if err != nil {
		t.Fatalf("Chmod failed: %v", err)
	}
	if updated.PreAdjustment || updated.Generation != 2 || updated.Ctime != 50 {
		t.Fatalf("times after metadata operation = %+v, want generation 2 with ctime 50", updated)
	}
}

func TestOrderWithinGeneration(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if got := g.Order(impl.TimePoint{Generation: 1, Tick: 5}, impl.TimePoint{Generation: 1, Tick: 9}); got != -1 {
		t.Fatalf("Order(5, 9) = %d, want -1", got)
	}
	if got := g.Order(impl.TimePoint{Generation: 1, Tick: 9}, impl.TimePoint{Generation: 1, Tick: 5}); got != 1 {
		t.Fatalf("Order(9, 5) = %d, want 1", got)
	}
	if got := g.Order(impl.TimePoint{Generation: 1, Tick: 7}, impl.TimePoint{Generation: 1, Tick: 7}); got != 0 {
		t.Fatalf("Order(7, 7) = %d, want 0", got)
	}
}

func TestTimelineReportsTaggedEntries(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if err := g.SetClock(10); err != nil {
		t.Fatalf("SetClock failed: %v", err)
	}
	if err := g.Create("a", 10); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := g.SetMtime("a", 20); err != nil {
		t.Fatalf("SetMtime failed: %v", err)
	}
	if _, err := g.AdjustClock(0); err != nil {
		t.Fatalf("AdjustClock failed: %v", err)
	}
	if _, err := g.Chmod("a"); err != nil {
		t.Fatalf("Chmod failed: %v", err)
	}
	entries := g.Timeline("a")
	if len(entries) != 3 {
		t.Fatalf("timeline length = %d, want 3", len(entries))
	}
	wantKinds := []string{"create", "modify", "change"}
	for i, entry := range entries {
		if entry.Kind != wantKinds[i] {
			t.Fatalf("timeline entry %d = %+v, want kind %q", i, entry, wantKinds[i])
		}
	}
	if entries[0].Generation != 1 || entries[1].Generation != 1 || entries[2].Generation != 2 {
		t.Fatalf("timeline generations = %+v, want 1,1,2", entries)
	}
}

func TestInodeBudgetCapsCreation(t *testing.T) {
	g := newInodeGuard(1, 8, 8)
	if err := g.Create("a", 10); err != nil {
		t.Fatalf("first Create failed: %v", err)
	}
	if err := g.Create("b", 10); !errors.Is(err, impl.ErrInodeBudget) {
		t.Fatalf("second create error = %v, want ErrInodeBudget", err)
	}
	if stats := g.Stats(); stats.Inodes != 1 {
		t.Fatalf("inodes = %d, want 1", stats.Inodes)
	}
}

func TestSnapshotRestorePreservesInodeTimes(t *testing.T) {
	g := newInodeGuard(4, 16, 8)
	if err := g.SetClock(100); err != nil {
		t.Fatalf("SetClock failed: %v", err)
	}
	if err := g.Create("a", 90); err != nil {
		t.Fatalf("Create a failed: %v", err)
	}
	if err := g.Create("b", 80); err != nil {
		t.Fatalf("Create b failed: %v", err)
	}
	if _, err := g.SetMtime("a", 95); err != nil {
		t.Fatalf("SetMtime failed: %v", err)
	}
	if _, err := g.AdjustClock(10); err != nil {
		t.Fatalf("AdjustClock failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newInodeGuard(4, 16, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, path := range []string{"a", "b"} {
		if got, want := mustInodeTimes(t, restored, path), mustInodeTimes(t, g, path); got != want {
			t.Fatalf("restored times for %q = %+v, want %+v", path, got, want)
		}
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newInodeGuard(4, 8, 8)
	if err := g.Create("a", 10); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	times := mustInodeTimes(t, g, "a")
	if times.Mtime != 10 || times.Atime != 10 {
		t.Fatalf("times after bad restore = %+v, want unchanged", times)
	}
}

func TestConcurrentSetMtimeKeepsMonotonic(t *testing.T) {
	g := newInodeGuard(4, 64, 8)
	if err := g.SetClock(1000); err != nil {
		t.Fatalf("SetClock failed: %v", err)
	}
	if err := g.Create("a", 1000); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	const workers = 24
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(tick int64) {
			defer wg.Done()
			if _, err := g.SetMtime("a", tick); err != nil && !errors.Is(err, impl.ErrTimeRollback) {
				errs <- err
			}
		}(int64(1001 + i))
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent SetMtime error = %v, want nil or ErrTimeRollback", err)
	}
	if times := mustInodeTimes(t, g, "a"); times.Mtime != 1000+workers {
		t.Fatalf("mtime after concurrent updates = %d, want %d", times.Mtime, 1000+workers)
	}
}
