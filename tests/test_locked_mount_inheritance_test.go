package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-sys-12"
)

func newMountGuard(maxDepth, maxLocks, maxBind int) *impl.LockedMountInheritance {
	return impl.NewLockedMountInheritance(impl.MountConfig{
		MaxDepth:         maxDepth,
		MaxLocksPerMount: maxLocks,
		MaxBindLayers:    maxBind,
	})
}

func mustNamespace(t *testing.T, g *impl.LockedMountInheritance, nsID, parentID string) {
	t.Helper()
	if err := g.CreateNamespace(nsID, parentID); err != nil {
		t.Fatalf("CreateNamespace(%q, %q) failed: %v", nsID, parentID, err)
	}
}

func mustMount(t *testing.T, g *impl.LockedMountInheritance, nsID, mountID, parentID string) {
	t.Helper()
	if err := g.Mount(nsID, mountID, parentID); err != nil {
		t.Fatalf("Mount(%q, %q, %q) failed: %v", nsID, mountID, parentID, err)
	}
}

func mustLock(t *testing.T, g *impl.LockedMountInheritance, nsID, mountID string, flags ...string) []string {
	t.Helper()
	got, err := g.Lock(nsID, mountID, flags)
	if err != nil {
		t.Fatalf("Lock(%q, %q, %v) failed: %v", nsID, mountID, flags, err)
	}
	return got
}

func mustLocks(t *testing.T, g *impl.LockedMountInheritance, nsID, mountID string) impl.MountLocks {
	t.Helper()
	locks, ok := g.Locks(nsID, mountID)
	if !ok {
		t.Fatalf("Locks(%q, %q) reported no mount", nsID, mountID)
	}
	return locks
}

func findMount(t *testing.T, g *impl.LockedMountInheritance, nsID, mountID string) impl.MountInfo {
	t.Helper()
	for _, info := range g.Mounts(nsID) {
		if info.Mount == mountID {
			return info
		}
	}
	t.Fatalf("Mounts(%q) has no entry %q", nsID, mountID)
	return impl.MountInfo{}
}

func equalFlags(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCreateNamespaceRequiresExistingParent(t *testing.T) {
	g := newMountGuard(4, 3, 2)
	if err := g.CreateNamespace("", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank namespace error = %v, want ErrInvalidRequest", err)
	}
	mustNamespace(t, g, "ns-a", "")
	if err := g.CreateNamespace("ns-a", ""); !errors.Is(err, impl.ErrNamespaceExists) {
		t.Fatalf("duplicate namespace error = %v, want ErrNamespaceExists", err)
	}
	if err := g.CreateNamespace("ns-b", "ns-missing"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrNamespaceNotFound", err)
	}
	mustNamespace(t, g, "ns-b", "ns-a")
	stats := g.Stats()
	if stats.Namespaces != 2 || stats.Mounts != 0 {
		t.Fatalf("stats = %+v, want two namespaces and no mounts", stats)
	}
}

func TestMountEnforcesParentAndDepthBudget(t *testing.T) {
	g := newMountGuard(4, 3, 2)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	if err := g.Mount("ns-a", "m0", ""); !errors.Is(err, impl.ErrMountExists) {
		t.Fatalf("duplicate mount error = %v, want ErrMountExists", err)
	}
	if err := g.Mount("ns-a", "m1", "m-missing"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("unknown parent mount error = %v, want ErrMountNotFound", err)
	}
	mustMount(t, g, "ns-a", "m1", "m0")
	mustMount(t, g, "ns-a", "m2", "m1")
	mustMount(t, g, "ns-a", "m3", "m2")
	if err := g.Mount("ns-a", "m4", "m3"); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("depth overflow error = %v, want ErrDepthBudget", err)
	}
	if info := findMount(t, g, "ns-a", "m3"); info.Depth != 4 || info.Parent != "m2" {
		t.Fatalf("m3 info = %+v, want depth 4 below m2", info)
	}
	stats := g.Stats()
	if stats.Mounts != 4 || stats.MaxDepth != 4 {
		t.Fatalf("stats = %+v, want four mounts at maximum depth 4", stats)
	}
}

func TestLockNormalizesAndIsIdempotent(t *testing.T) {
	g := newMountGuard(4, 3, 2)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	flags := mustLock(t, g, "ns-a", "m0", "nosuid", "noexec")
	if !equalFlags(flags, []string{"noexec", "nosuid"}) {
		t.Fatalf("Lock returned %v, want sorted [noexec nosuid]", flags)
	}
	again := mustLock(t, g, "ns-a", "m0", "noexec")
	if !equalFlags(again, []string{"noexec", "nosuid"}) {
		t.Fatalf("second Lock returned %v, want the same two flags", again)
	}
	locks := mustLocks(t, g, "ns-a", "m0")
	if locks.Namespace != "ns-a" || locks.Mount != "m0" || !equalFlags(locks.Flags, []string{"noexec", "nosuid"}) {
		t.Fatalf("Locks = %+v, want ns-a/m0 with two flags", locks)
	}
	if _, ok := g.Locks("ns-a", "m-missing"); ok {
		t.Fatal("Locks reported a mount that was never created")
	}
	stats := g.Stats()
	if stats.LockedMounts != 1 || stats.LockFlags != 2 {
		t.Fatalf("stats = %+v, want one locked mount and two flags", stats)
	}
}

func TestUnlockAlwaysRejectsRemoval(t *testing.T) {
	g := newMountGuard(4, 3, 2)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	mustMount(t, g, "ns-a", "m1", "")
	mustLock(t, g, "ns-a", "m0", "ro", "noexec")
	if err := g.Unlock("ns-a", "m0", []string{"ro"}); !errors.Is(err, impl.ErrLockIrremovable) {
		t.Fatalf("unlock error = %v, want ErrLockIrremovable", err)
	}
	if locks := mustLocks(t, g, "ns-a", "m0"); len(locks.Flags) != 2 {
		t.Fatalf("flags after rejected unlock = %v, want two flags", locks.Flags)
	}
	if err := g.Unlock("ns-a", "m0", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty unlock error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Unlock("ns-a", "m1", []string{"ro"}); !errors.Is(err, impl.ErrNotLocked) {
		t.Fatalf("unlock of unlocked mount error = %v, want ErrNotLocked", err)
	}
	if _, err := g.Lock("ns-a", "m0", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty lock error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Lock("ns-a", "m0", []string{" "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank flag error = %v, want ErrInvalidRequest", err)
	}
	deduped := mustLock(t, g, "ns-a", "m1", "ro", "ro")
	if !equalFlags(deduped, []string{"ro"}) {
		t.Fatalf("deduplicated lock = %v, want [ro]", deduped)
	}
}

func TestUnmountRejectsLockedMount(t *testing.T) {
	g := newMountGuard(4, 3, 2)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	mustMount(t, g, "ns-a", "m1", "")
	mustLock(t, g, "ns-a", "m0", "ro")
	if err := g.Unmount("ns-a", "m0"); !errors.Is(err, impl.ErrLockedMount) {
		t.Fatalf("unmount locked error = %v, want ErrLockedMount", err)
	}
	if _, ok := g.Locks("ns-a", "m0"); !ok {
		t.Fatal("rejected unmount removed the locked mount")
	}
	if err := g.Unmount("ns-a", "m1"); err != nil {
		t.Fatalf("unmount unlocked mount failed: %v", err)
	}
	if err := g.Unmount("ns-a", "m1"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("second unmount error = %v, want ErrMountNotFound", err)
	}
	if stats := g.Stats(); stats.Mounts != 1 {
		t.Fatalf("stats after unmount = %+v, want one mount", stats)
	}
}

func TestBindMountInheritsSourceFlags(t *testing.T) {
	g := newMountGuard(4, 3, 2)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	mustMount(t, g, "ns-a", "m1", "")
	source := mustLock(t, g, "ns-a", "m0", "ro", "nosuid")
	if err := g.BindMount("ns-a", "b1", "m0", "", false); err != nil {
		t.Fatalf("BindMount failed: %v", err)
	}
	inherited := mustLocks(t, g, "ns-a", "b1")
	if !equalFlags(inherited.Flags, source) {
		t.Fatalf("bind flags = %v, want %v", inherited.Flags, source)
	}
	mustLock(t, g, "ns-a", "b1", "noexec")
	if sourceAfter := mustLocks(t, g, "ns-a", "m0"); len(sourceAfter.Flags) != 2 {
		t.Fatalf("source flags changed to %v, want two flags", sourceAfter.Flags)
	}
	if err := g.BindMount("ns-a", "b1", "m0", "", false); !errors.Is(err, impl.ErrMountExists) {
		t.Fatalf("duplicate bind error = %v, want ErrMountExists", err)
	}
	if err := g.BindMount("ns-a", "b2", "m-missing", "", false); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("unknown source error = %v, want ErrMountNotFound", err)
	}
	stats := g.Stats()
	if stats.Mounts != 3 || stats.LockedMounts != 2 {
		t.Fatalf("stats = %+v, want three mounts and two locked", stats)
	}
}

func TestMoveRejectsLockedSubtree(t *testing.T) {
	g := newMountGuard(5, 3, 2)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	mustMount(t, g, "ns-a", "m1", "")
	mustMount(t, g, "ns-a", "m2", "m1")
	mustLock(t, g, "ns-a", "m2", "ro")
	if _, err := g.MoveMount("ns-a", "m1", "m0"); !errors.Is(err, impl.ErrLockedMount) {
		t.Fatalf("move of subtree with locked child error = %v, want ErrLockedMount", err)
	}
	if _, err := g.MoveMount("ns-a", "m2", "m0"); !errors.Is(err, impl.ErrLockedMount) {
		t.Fatalf("move of locked mount error = %v, want ErrLockedMount", err)
	}
	if _, err := g.MoveMount("ns-a", "m0", "m-missing"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("unknown target error = %v, want ErrMountNotFound", err)
	}
	if _, err := g.MoveMount("ns-a", "m-missing", "m0"); !errors.Is(err, impl.ErrMountNotFound) {
		t.Fatalf("unknown mount error = %v, want ErrMountNotFound", err)
	}
	if info := findMount(t, g, "ns-a", "m2"); info.Parent != "m1" || info.Depth != 2 {
		t.Fatalf("m2 after rejected moves = %+v, want parent m1 at depth 2", info)
	}
}

func TestMoveUnlockedMountCarriesSubtree(t *testing.T) {
	g := newMountGuard(5, 3, 2)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	mustMount(t, g, "ns-a", "m1", "")
	mustMount(t, g, "ns-a", "m2", "m1")
	depth, err := g.MoveMount("ns-a", "m1", "m0")
	if err != nil || depth != 2 {
		t.Fatalf("MoveMount = %d/%v, want depth 2", depth, err)
	}
	if info := findMount(t, g, "ns-a", "m2"); info.Parent != "m1" || info.Depth != 3 {
		t.Fatalf("child after move = %+v, want parent m1 at depth 3", info)
	}
	if _, err := g.MoveMount("ns-a", "m0", "m2"); !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("move into own subtree error = %v, want ErrCycle", err)
	}
	depth, err = g.MoveMount("ns-a", "m2", "")
	if err != nil || depth != 1 {
		t.Fatalf("move back to root = %d/%v, want depth 1", depth, err)
	}
	stats := g.Stats()
	if stats.MaxDepth != 2 || stats.Mounts != 3 {
		t.Fatalf("stats after moves = %+v, want three mounts at maximum depth 2", stats)
	}
}

func TestChildNamespaceClonesLockedTree(t *testing.T) {
	g := newMountGuard(4, 4, 3)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	mustMount(t, g, "ns-a", "m1", "m0")
	mustLock(t, g, "ns-a", "m1", "ro")
	mustNamespace(t, g, "ns-child", "ns-a")
	child := mustLocks(t, g, "ns-child", "m1")
	if !equalFlags(child.Flags, []string{"ro"}) {
		t.Fatalf("child flags = %v, want [ro]", child.Flags)
	}
	childMount := findMount(t, g, "ns-child", "m1")
	if childMount.Parent != "m0" || childMount.Depth != 2 {
		t.Fatalf("child m1 = %+v, want parent m0 at depth 2", childMount)
	}
	stats := g.Stats()
	if stats.Namespaces != 2 || stats.Mounts != 4 || stats.LockedMounts != 2 || stats.LockFlags != 2 {
		t.Fatalf("stats = %+v, want two namespaces with cloned locked tree", stats)
	}
}

func TestChildNamespaceOnlyAddsFlags(t *testing.T) {
	g := newMountGuard(4, 4, 3)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	mustLock(t, g, "ns-a", "m0", "ro")
	mustNamespace(t, g, "ns-child", "ns-a")
	mustLock(t, g, "ns-child", "m0", "nosuid")
	if parent := mustLocks(t, g, "ns-a", "m0"); len(parent.Flags) != 1 {
		t.Fatalf("parent flags = %v, want one flag", parent.Flags)
	}
	if child := mustLocks(t, g, "ns-child", "m0"); len(child.Flags) != 2 {
		t.Fatalf("child flags = %v, want two flags", child.Flags)
	}
	if err := g.Unlock("ns-child", "m0", []string{"ro"}); !errors.Is(err, impl.ErrLockIrremovable) {
		t.Fatalf("child unlock error = %v, want ErrLockIrremovable", err)
	}
	stats := g.Stats()
	if stats.LockedMounts != 2 || stats.LockFlags != 3 {
		t.Fatalf("stats = %+v, want two locked mounts and three flags", stats)
	}
}

func TestLockBudgetRejectsExtraFlags(t *testing.T) {
	g := newMountGuard(4, 2, 2)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	mustLock(t, g, "ns-a", "m0", "ro", "noexec")
	if _, err := g.Lock("ns-a", "m0", []string{"nosuid"}); !errors.Is(err, impl.ErrLockBudget) {
		t.Fatalf("lock over budget error = %v, want ErrLockBudget", err)
	}
	if locks := mustLocks(t, g, "ns-a", "m0"); len(locks.Flags) != 2 {
		t.Fatalf("flags at budget = %v, want two flags", locks.Flags)
	}
	if got := mustLock(t, g, "ns-a", "m0", "ro", "ro"); len(got) != 2 {
		t.Fatalf("duplicate flags at budget = %v, want two flags", got)
	}
}

func TestBindLayerBudgetRejectsChain(t *testing.T) {
	g := newMountGuard(4, 4, 1)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	if err := g.BindMount("ns-a", "b1", "m0", "", false); err != nil {
		t.Fatalf("first bind failed: %v", err)
	}
	if err := g.BindMount("ns-a", "b2", "b1", "", false); !errors.Is(err, impl.ErrBindBudget) {
		t.Fatalf("bind chain error = %v, want ErrBindBudget", err)
	}
	if err := g.BindMount("ns-a", "b3", "m0", "", false); err != nil {
		t.Fatalf("second independent bind failed: %v", err)
	}
	if stats := g.Stats(); stats.Mounts != 3 {
		t.Fatalf("stats = %+v, want three mounts", stats)
	}
}

func TestSnapshotRestorePreservesLocks(t *testing.T) {
	g := newMountGuard(4, 4, 3)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	mustMount(t, g, "ns-a", "m1", "m0")
	mustLock(t, g, "ns-a", "m0", "ro", "nosuid")
	mustLock(t, g, "ns-a", "m1", "noexec")
	mustNamespace(t, g, "ns-child", "ns-a")
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newMountGuard(4, 4, 3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if locks := mustLocks(t, restored, "ns-child", "m0"); len(locks.Flags) != 2 {
		t.Fatalf("restored child flags = %v, want two flags", locks.Flags)
	}
	if len(restored.Mounts("ns-a")) != 2 {
		t.Fatalf("restored ns-a mounts = %d, want 2", len(restored.Mounts("ns-a")))
	}
	if _, err := restored.Lock("ns-a", "m0", []string{"nodev"}); err != nil {
		t.Fatalf("lock after restore failed: %v", err)
	}
	if err := restored.Unlock("ns-a", "m1", []string{"noexec"}); !errors.Is(err, impl.ErrLockIrremovable) {
		t.Fatalf("unlock after restore error = %v, want ErrLockIrremovable", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newMountGuard(4, 4, 3)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	mustLock(t, g, "ns-a", "m0", "ro")
	before := g.Stats()
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if locks := mustLocks(t, g, "ns-a", "m0"); len(locks.Flags) != 1 {
		t.Fatalf("flags after bad restore = %v, want [ro]", locks.Flags)
	}
}

func TestConcurrentLockKeepsEveryFlag(t *testing.T) {
	g := newMountGuard(4, 8, 2)
	mustNamespace(t, g, "ns-a", "")
	mustMount(t, g, "ns-a", "m0", "")
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if _, err := g.Lock("ns-a", "m0", []string{fmt.Sprintf("f%d", i)}); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent lock error = %v, want nil", err)
	}
	locks := mustLocks(t, g, "ns-a", "m0")
	if len(locks.Flags) != workers {
		t.Fatalf("flags after concurrent locks = %v, want %d flags", locks.Flags, workers)
	}
	if stats := g.Stats(); stats.LockFlags != workers {
		t.Fatalf("stats after concurrent locks = %+v, want %d flags", stats, workers)
	}
}
