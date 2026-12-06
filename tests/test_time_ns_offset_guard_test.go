package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-safety-sys-04"
)

func newTimeNs(maxNamespaces, maxMembers, maxDepth int, maxOffset int64) *impl.TimeNsOffsetGuard {
	return impl.NewTimeNsOffsetGuard(impl.TimeNsConfig{
		MaxNamespaces: maxNamespaces,
		MaxMembers:    maxMembers,
		MaxDepth:      maxDepth,
		MaxOffset:     maxOffset,
	})
}

func mustTimeNs(t *testing.T, g *impl.TimeNsOffsetGuard, namespaceID string) impl.NamespaceStatus {
	t.Helper()
	status, ok := g.Namespace(namespaceID)
	if !ok {
		t.Fatalf("Namespace(%q) missing", namespaceID)
	}
	return status
}

func mustProcess(t *testing.T, g *impl.TimeNsOffsetGuard, processID string) impl.ProcessStatus {
	t.Helper()
	status, ok := g.Process(processID)
	if !ok {
		t.Fatalf("Process(%q) missing", processID)
	}
	return status
}

func TestCreateNamespaceValidatesAndRejectsDuplicates(t *testing.T) {
	g := newTimeNs(4, 4, 2, 100)
	if err := g.CreateNamespace("", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank namespace error = %v, want ErrInvalidRequest", err)
	}
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.CreateNamespace("", "ns-a"); !errors.Is(err, impl.ErrNamespaceExists) {
		t.Fatalf("duplicate namespace error = %v, want ErrNamespaceExists", err)
	}
	if err := g.CreateNamespace("ghost", "ns-x"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrNamespaceNotFound", err)
	}
	if _, ok := g.Namespace("ghost"); ok {
		t.Fatal("Namespace reported an unknown namespace")
	}
}

func TestCreateNamespaceCapsCountAndDepth(t *testing.T) {
	capped := newTimeNs(2, 4, 2, 100)
	if err := capped.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("first namespace failed: %v", err)
	}
	if err := capped.CreateNamespace("", "ns-b"); err != nil {
		t.Fatalf("second namespace failed: %v", err)
	}
	if err := capped.CreateNamespace("", "ns-c"); !errors.Is(err, impl.ErrNamespaceBudget) {
		t.Fatalf("third namespace error = %v, want ErrNamespaceBudget", err)
	}

	nested := newTimeNs(4, 4, 1, 100)
	if err := nested.CreateNamespace("", "top"); err != nil {
		t.Fatalf("top namespace failed: %v", err)
	}
	if err := nested.CreateNamespace("top", "child"); err != nil {
		t.Fatalf("child namespace failed: %v", err)
	}
	if got := mustTimeNs(t, nested, "child").Depth; got != 1 {
		t.Fatalf("child depth = %d, want 1", got)
	}
	if err := nested.CreateNamespace("child", "grand"); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("grandchild error = %v, want ErrDepthBudget", err)
	}
}

func TestSetOffsetRequiresEmptyNamespace(t *testing.T) {
	g := newTimeNs(4, 4, 2, 1000)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.SetOffset("ns-a", 50); err != nil {
		t.Fatalf("SetOffset on empty namespace failed: %v", err)
	}
	if status := mustTimeNs(t, g, "ns-a"); status.Offset != 50 || status.Frozen {
		t.Fatalf("namespace after offset = %+v, want offset 50 and not frozen", status)
	}
	if err := g.Spawn("root", "p1"); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if _, err := g.Join("ns-a", "p1", 10); err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	if err := g.SetOffset("ns-a", 60); !errors.Is(err, impl.ErrNamespaceFrozen) {
		t.Fatalf("offset after join error = %v, want ErrNamespaceFrozen", err)
	}
	if err := g.SetOffset(" ", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank namespace error = %v, want ErrInvalidRequest", err)
	}
	if err := g.SetOffset("ghost", 1); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown namespace error = %v, want ErrNamespaceNotFound", err)
	}
}

func TestSetOffsetRangeCap(t *testing.T) {
	g := newTimeNs(4, 4, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.SetOffset("ns-a", 101); !errors.Is(err, impl.ErrOffsetOutOfRange) {
		t.Fatalf("large offset error = %v, want ErrOffsetOutOfRange", err)
	}
	if err := g.SetOffset("ns-a", -101); !errors.Is(err, impl.ErrOffsetOutOfRange) {
		t.Fatalf("small offset error = %v, want ErrOffsetOutOfRange", err)
	}
	if status := mustTimeNs(t, g, "ns-a"); status.Offset != 0 {
		t.Fatalf("offset after rejected writes = %d, want 0", status.Offset)
	}
	if err := g.SetOffset("ns-a", -100); err != nil {
		t.Fatalf("boundary offset failed: %v", err)
	}
	if status := mustTimeNs(t, g, "ns-a"); status.Offset != -100 {
		t.Fatalf("offset = %d, want -100", status.Offset)
	}
}

func TestJoinFreezesNamespace(t *testing.T) {
	g := newTimeNs(4, 4, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.Spawn("root", "p1"); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	reading, err := g.Join("ns-a", "p1", 10)
	if err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	if reading.NamespaceID != "ns-a" || reading.Monotonic != 10 || reading.Boot != 10 {
		t.Fatalf("join reading = %+v, want ns-a monotonic 10 boot 10", reading)
	}
	if reading.FreezeGeneration != 1 {
		t.Fatalf("freeze generation = %d, want 1", reading.FreezeGeneration)
	}
	status := mustTimeNs(t, g, "ns-a")
	if !status.Frozen || status.FreezeGeneration != 1 || status.Members != 1 {
		t.Fatalf("namespace after join = %+v, want frozen generation 1 with one member", status)
	}
}

func TestJoinReturnsConvertedReading(t *testing.T) {
	g := newTimeNs(4, 4, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.SetOffset("ns-a", 40); err != nil {
		t.Fatalf("SetOffset failed: %v", err)
	}
	if err := g.Spawn("root", "p1"); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	reading, err := g.Join("ns-a", "p1", 100)
	if err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	if reading.Monotonic != 100 || reading.Boot != 140 {
		t.Fatalf("join reading = %+v, want monotonic 100 and boot 140", reading)
	}
}

func TestSetOffsetRejectedAfterMembersLeave(t *testing.T) {
	g := newTimeNs(4, 4, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.Spawn("root", "p1"); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if _, err := g.Join("ns-a", "p1", 10); err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	if err := g.Leave("p1"); err != nil {
		t.Fatalf("Leave failed: %v", err)
	}
	if status := mustTimeNs(t, g, "ns-a"); status.Members != 0 || !status.Frozen {
		t.Fatalf("namespace after leave = %+v, want no members and still frozen", status)
	}
	if err := g.SetOffset("ns-a", 20); !errors.Is(err, impl.ErrNamespaceFrozen) {
		t.Fatalf("offset after leave error = %v, want ErrNamespaceFrozen", err)
	}
}

func TestMemberBudgetCapsJoin(t *testing.T) {
	g := newTimeNs(4, 1, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.Spawn("root", "p1"); err != nil {
		t.Fatalf("Spawn p1 failed: %v", err)
	}
	if err := g.Spawn("root", "p2"); err != nil {
		t.Fatalf("Spawn p2 failed: %v", err)
	}
	if _, err := g.Join("ns-a", "p1", 10); err != nil {
		t.Fatalf("first Join failed: %v", err)
	}
	if _, err := g.Join("ns-a", "p2", 20); !errors.Is(err, impl.ErrMemberBudget) {
		t.Fatalf("second join error = %v, want ErrMemberBudget", err)
	}
	if status := mustProcess(t, g, "p2"); status.NamespaceID != "" {
		t.Fatalf("rejected process namespace = %q, want empty", status.NamespaceID)
	}
	if stats := g.Stats(); stats.Members != 1 {
		t.Fatalf("members = %d, want 1", stats.Members)
	}
}

func TestTickAdvancesMonotonicAndBoot(t *testing.T) {
	g := newTimeNs(4, 4, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.SetOffset("ns-a", 5); err != nil {
		t.Fatalf("SetOffset failed: %v", err)
	}
	reading, err := g.Tick("ns-a", 7)
	if err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	if reading.Monotonic != 7 || reading.Boot != 12 {
		t.Fatalf("reading after tick = %+v, want monotonic 7 and boot 12", reading)
	}
	if _, err := g.Tick("ns-a", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative delta error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Tick("ghost", 1); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown namespace tick error = %v, want ErrNamespaceNotFound", err)
	}
	if status := mustTimeNs(t, g, "ns-a"); status.Monotonic != 7 {
		t.Fatalf("monotonic = %d, want 7", status.Monotonic)
	}
}

func TestReadReportsConvertedClock(t *testing.T) {
	g := newTimeNs(4, 4, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.SetOffset("ns-a", 5); err != nil {
		t.Fatalf("SetOffset failed: %v", err)
	}
	if _, err := g.Tick("ns-a", 7); err != nil {
		t.Fatalf("Tick failed: %v", err)
	}
	first, err := g.Read("ns-a")
	if err != nil {
		t.Fatalf("Read failed: %v", err)
	}
	second, err := g.Read("ns-a")
	if err != nil {
		t.Fatalf("second Read failed: %v", err)
	}
	if first != second {
		t.Fatalf("readings diverged: %+v vs %+v", first, second)
	}
	if first.Monotonic != 7 || first.Boot != 12 {
		t.Fatalf("reading = %+v, want monotonic 7 and boot 12", first)
	}
}

func TestSpawnInheritsNamespace(t *testing.T) {
	g := newTimeNs(4, 4, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.Spawn("root", "p1"); err != nil {
		t.Fatalf("Spawn p1 failed: %v", err)
	}
	if _, err := g.Join("ns-a", "p1", 50); err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	if err := g.Spawn("p1", "p2"); err != nil {
		t.Fatalf("Spawn p2 failed: %v", err)
	}
	status := mustProcess(t, g, "p2")
	if status.NamespaceID != "ns-a" || status.Reading != 50 {
		t.Fatalf("child process = %+v, want ns-a reading 50", status)
	}
	if err := g.Spawn("p1", "p2"); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate spawn error = %v, want ErrProcessExists", err)
	}
	if err := g.Spawn("ghost", "p3"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrProcessNotFound", err)
	}
	if status := mustTimeNs(t, g, "ns-a"); status.Members != 2 {
		t.Fatalf("members = %d, want 2", status.Members)
	}
}

func TestLeaveReducesMembers(t *testing.T) {
	g := newTimeNs(4, 4, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.Spawn("root", "p1"); err != nil {
		t.Fatalf("Spawn p1 failed: %v", err)
	}
	if _, err := g.Join("ns-a", "p1", 10); err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	if err := g.Spawn("p1", "p2"); err != nil {
		t.Fatalf("Spawn p2 failed: %v", err)
	}
	if err := g.Leave("p1"); err != nil {
		t.Fatalf("Leave failed: %v", err)
	}
	if status := mustProcess(t, g, "p1"); status.NamespaceID != "" {
		t.Fatalf("process namespace after leave = %q, want empty", status.NamespaceID)
	}
	if status := mustTimeNs(t, g, "ns-a"); status.Members != 1 {
		t.Fatalf("members after leave = %d, want 1", status.Members)
	}
	if err := g.Leave("p1"); err != nil {
		t.Fatalf("repeated leave failed: %v", err)
	}
	if err := g.Leave("ghost"); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown process leave error = %v, want ErrProcessNotFound", err)
	}
}

func TestStatsCountsNamespacesAndMembers(t *testing.T) {
	g := newTimeNs(4, 4, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace ns-a failed: %v", err)
	}
	if err := g.CreateNamespace("", "ns-b"); err != nil {
		t.Fatalf("CreateNamespace ns-b failed: %v", err)
	}
	if err := g.CreateNamespace("ns-a", "ns-c"); err != nil {
		t.Fatalf("CreateNamespace ns-c failed: %v", err)
	}
	if err := g.Spawn("root", "p1"); err != nil {
		t.Fatalf("Spawn p1 failed: %v", err)
	}
	if err := g.Spawn("root", "p2"); err != nil {
		t.Fatalf("Spawn p2 failed: %v", err)
	}
	if _, err := g.Join("ns-a", "p1", 10); err != nil {
		t.Fatalf("Join p1 failed: %v", err)
	}
	if _, err := g.Join("ns-b", "p2", 20); err != nil {
		t.Fatalf("Join p2 failed: %v", err)
	}
	stats := g.Stats()
	want := impl.TimeNsStats{Namespaces: 3, Frozen: 2, Members: 2, Processes: 3, MaxDepth: 1}
	if stats != want {
		t.Fatalf("stats = %+v, want %+v", stats, want)
	}
}

func TestSnapshotRestorePreservesNamespaces(t *testing.T) {
	g := newTimeNs(4, 8, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.SetOffset("ns-a", 25); err != nil {
		t.Fatalf("SetOffset failed: %v", err)
	}
	if err := g.Spawn("root", "p1"); err != nil {
		t.Fatalf("Spawn p1 failed: %v", err)
	}
	if _, err := g.Join("ns-a", "p1", 60); err != nil {
		t.Fatalf("Join failed: %v", err)
	}
	if err := g.Spawn("p1", "p2"); err != nil {
		t.Fatalf("Spawn p2 failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTimeNs(4, 8, 2, 100)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got, want := mustTimeNs(t, restored, "ns-a"), mustTimeNs(t, g, "ns-a"); got != want {
		t.Fatalf("restored namespace = %+v, want %+v", got, want)
	}
	for _, processID := range []string{"p1", "p2"} {
		if got, want := mustProcess(t, restored, processID), mustProcess(t, g, processID); got != want {
			t.Fatalf("restored process %q = %+v, want %+v", processID, got, want)
		}
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newTimeNs(4, 8, 2, 100)
	if err := g.CreateNamespace("", "ns-a"); err != nil {
		t.Fatalf("CreateNamespace failed: %v", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.Namespace("ns-a"); !ok {
		t.Fatal("bad restore dropped the existing namespace")
	}
}
