package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-safety-sys-06"
)

func newCpusetFence(maxGroups, maxTasks, maxCPUs, maxNodes, maxPerGroup, maxPages int) *impl.CpusetMigrationFence {
	return impl.NewCpusetMigrationFence(impl.CpusetConfig{
		MaxGroups:        maxGroups,
		MaxTasks:         maxTasks,
		MaxCPUs:          maxCPUs,
		MaxNodes:         maxNodes,
		MaxTasksPerGroup: maxPerGroup,
		MaxPagesPerTask:  maxPages,
	})
}

func mustGroup(t *testing.T, f *impl.CpusetMigrationFence, groupID string) impl.GroupStatus {
	t.Helper()
	status, ok := f.Group(groupID)
	if !ok {
		t.Fatalf("Group(%q) missing", groupID)
	}
	return status
}

func mustTask(t *testing.T, f *impl.CpusetMigrationFence, taskID string) impl.TaskStatus {
	t.Helper()
	status, ok := f.Task(taskID)
	if !ok {
		t.Fatalf("Task(%q) missing", taskID)
	}
	return status
}

func equalInts(a, b []int) bool {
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

func TestCreateGroupValidatesAndCaps(t *testing.T) {
	f := newCpusetFence(2, 10, 4, 2, 4, 2)
	if err := f.CreateGroup(" ", "root"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank group error = %v, want ErrInvalidRequest", err)
	}
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.CreateGroup("g1", "root"); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate group error = %v, want ErrGroupExists", err)
	}
	if err := f.CreateGroup("g2", "ghost"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrGroupNotFound", err)
	}
	if err := f.CreateGroup("g2", "root"); !errors.Is(err, impl.ErrGroupBudget) {
		t.Fatalf("group budget error = %v, want ErrGroupBudget", err)
	}
}

func TestRootEffectiveSets(t *testing.T) {
	f := newCpusetFence(4, 10, 4, 2, 4, 2)
	cpus, nodes, err := f.Effective("root")
	if err != nil {
		t.Fatalf("Effective failed: %v", err)
	}
	if !equalInts(cpus, []int{0, 1, 2, 3}) {
		t.Fatalf("root cpus = %v, want [0 1 2 3]", cpus)
	}
	if !equalInts(nodes, []int{0, 1}) {
		t.Fatalf("root nodes = %v, want [0 1]", nodes)
	}
	if _, _, err := f.Effective(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank group error = %v, want ErrInvalidRequest", err)
	}
	if _, _, err := f.Effective("ghost"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown group error = %v, want ErrGroupNotFound", err)
	}
}

func TestSetCPUsRejectsInvalidIndices(t *testing.T) {
	f := newCpusetFence(4, 10, 4, 2, 4, 2)
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.SetCPUs("g1", []int{2, 1, 1}); err != nil {
		t.Fatalf("SetCPUs failed: %v", err)
	}
	cpus, _, err := f.Effective("g1")
	if err != nil {
		t.Fatalf("Effective failed: %v", err)
	}
	if !equalInts(cpus, []int{1, 2}) {
		t.Fatalf("effective cpus = %v, want [1 2]", cpus)
	}
	if err := f.SetCPUs("g1", []int{4}); !errors.Is(err, impl.ErrInvalidCPU) {
		t.Fatalf("out of range cpu error = %v, want ErrInvalidCPU", err)
	}
	cpus, _, err = f.Effective("g1")
	if err != nil {
		t.Fatalf("Effective after rejection failed: %v", err)
	}
	if !equalInts(cpus, []int{1, 2}) {
		t.Fatalf("effective cpus after rejection = %v, want [1 2]", cpus)
	}
	if err := f.SetCPUs("ghost", nil); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown group error = %v, want ErrGroupNotFound", err)
	}
}

func TestEffectiveIntersectsAncestors(t *testing.T) {
	f := newCpusetFence(4, 10, 6, 3, 4, 2)
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup g1 failed: %v", err)
	}
	if err := f.SetCPUs("g1", []int{1, 2, 4, 5}); err != nil {
		t.Fatalf("SetCPUs g1 failed: %v", err)
	}
	if err := f.SetMemoryNodes("g1", []int{1, 2}); err != nil {
		t.Fatalf("SetMemoryNodes g1 failed: %v", err)
	}
	if err := f.CreateGroup("g2", "g1"); err != nil {
		t.Fatalf("CreateGroup g2 failed: %v", err)
	}
	if err := f.SetCPUs("g2", []int{2, 3, 5}); err != nil {
		t.Fatalf("SetCPUs g2 failed: %v", err)
	}
	if err := f.SetMemoryNodes("g2", []int{1, 2}); err != nil {
		t.Fatalf("SetMemoryNodes g2 failed: %v", err)
	}
	cpus, nodes, err := f.Effective("g2")
	if err != nil {
		t.Fatalf("Effective failed: %v", err)
	}
	if !equalInts(cpus, []int{2, 5}) {
		t.Fatalf("effective cpus = %v, want [2 5]", cpus)
	}
	if !equalInts(nodes, []int{1, 2}) {
		t.Fatalf("effective nodes = %v, want [1 2]", nodes)
	}
}

func TestSubgroupOutsideParentTrimmed(t *testing.T) {
	f := newCpusetFence(4, 10, 6, 3, 4, 2)
	if err := f.SetCPUs("root", []int{0, 1, 2}); err != nil {
		t.Fatalf("SetCPUs root failed: %v", err)
	}
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.SetCPUs("g1", []int{4, 5}); err != nil {
		t.Fatalf("SetCPUs g1 failed: %v", err)
	}
	cpus, _, err := f.Effective("g1")
	if err != nil {
		t.Fatalf("Effective failed: %v", err)
	}
	if len(cpus) != 0 {
		t.Fatalf("effective cpus = %v, want empty", cpus)
	}
	status := mustGroup(t, f, "g1")
	if len(status.EffectiveCPUs) != 0 {
		t.Fatalf("group effective cpus = %v, want empty", status.EffectiveCPUs)
	}
}

func TestAttachTaskValidatesAndCaps(t *testing.T) {
	f := newCpusetFence(4, 2, 4, 2, 1, 2)
	for _, groupID := range []string{"g1", "g2", "g3"} {
		if err := f.CreateGroup(groupID, "root"); err != nil {
			t.Fatalf("CreateGroup %q failed: %v", groupID, err)
		}
	}
	if err := f.AttachTask("t1", "g1", nil); err != nil {
		t.Fatalf("AttachTask t1 failed: %v", err)
	}
	if err := f.AttachTask("t1", "g1", nil); !errors.Is(err, impl.ErrTaskExists) {
		t.Fatalf("duplicate task error = %v, want ErrTaskExists", err)
	}
	if err := f.AttachTask("t2", "ghost", nil); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown group error = %v, want ErrGroupNotFound", err)
	}
	if err := f.AttachTask("t2", "g1", nil); !errors.Is(err, impl.ErrGroupTaskBudget) {
		t.Fatalf("group task budget error = %v, want ErrGroupTaskBudget", err)
	}
	tooManyPages := []impl.PageRef{{PageID: "p1", Node: 0}, {PageID: "p2", Node: 0}, {PageID: "p3", Node: 0}}
	if err := f.AttachTask("t2", "g2", tooManyPages); !errors.Is(err, impl.ErrPageBudget) {
		t.Fatalf("page budget error = %v, want ErrPageBudget", err)
	}
	if err := f.AttachTask("t2", "g2", []impl.PageRef{{PageID: "p1", Node: 5}}); !errors.Is(err, impl.ErrInvalidNode) {
		t.Fatalf("invalid node error = %v, want ErrInvalidNode", err)
	}
	if err := f.AttachTask("t2", "g2", []impl.PageRef{{PageID: "p1", Node: 0}}); err != nil {
		t.Fatalf("AttachTask t2 failed: %v", err)
	}
	if err := f.AttachTask("t3", "g3", nil); !errors.Is(err, impl.ErrTaskBudget) {
		t.Fatalf("global task budget error = %v, want ErrTaskBudget", err)
	}
	if err := f.AttachTask(" ", "g3", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank task error = %v, want ErrInvalidRequest", err)
	}
}

func TestAttachTaskCommitsAffinity(t *testing.T) {
	f := newCpusetFence(4, 10, 4, 2, 4, 2)
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.SetCPUs("g1", []int{1, 2}); err != nil {
		t.Fatalf("SetCPUs failed: %v", err)
	}
	if err := f.SetMemoryNodes("g1", []int{1}); err != nil {
		t.Fatalf("SetMemoryNodes failed: %v", err)
	}
	if err := f.AttachTask("t1", "g1", []impl.PageRef{{PageID: "p1", Node: 1}}); err != nil {
		t.Fatalf("AttachTask failed: %v", err)
	}
	status := mustTask(t, f, "t1")
	if status.GroupID != "g1" || !equalInts(status.CPUs, []int{1, 2}) || !equalInts(status.Nodes, []int{1}) {
		t.Fatalf("task status = %+v, want group g1 cpus [1 2] nodes [1]", status)
	}
	if len(status.Pages) != 1 || status.Pages[0].PageID != "p1" {
		t.Fatalf("task pages = %+v, want one page p1", status.Pages)
	}
}

func TestMigrateCommitsAffinityAndGroup(t *testing.T) {
	f := newCpusetFence(4, 10, 6, 3, 4, 2)
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup g1 failed: %v", err)
	}
	if err := f.CreateGroup("g2", "root"); err != nil {
		t.Fatalf("CreateGroup g2 failed: %v", err)
	}
	if err := f.SetCPUs("g1", []int{0, 1}); err != nil {
		t.Fatalf("SetCPUs g1 failed: %v", err)
	}
	if err := f.SetMemoryNodes("g1", []int{0}); err != nil {
		t.Fatalf("SetMemoryNodes g1 failed: %v", err)
	}
	if err := f.SetCPUs("g2", []int{1, 2}); err != nil {
		t.Fatalf("SetCPUs g2 failed: %v", err)
	}
	if err := f.SetMemoryNodes("g2", []int{0, 1}); err != nil {
		t.Fatalf("SetMemoryNodes g2 failed: %v", err)
	}
	if err := f.AttachTask("t1", "g1", []impl.PageRef{{PageID: "p1", Node: 0}}); err != nil {
		t.Fatalf("AttachTask failed: %v", err)
	}
	result, err := f.Migrate("t1", "g2")
	if err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	if result.FromGroup != "g1" || result.ToGroup != "g2" {
		t.Fatalf("migration result = %+v, want g1 to g2", result)
	}
	if !equalInts(result.CPUs, []int{1, 2}) || !equalInts(result.Nodes, []int{0, 1}) {
		t.Fatalf("migration affinity = cpus %v nodes %v, want [1 2] and [0 1]", result.CPUs, result.Nodes)
	}
	status := mustTask(t, f, "t1")
	if status.GroupID != "g2" || !equalInts(status.CPUs, []int{1, 2}) {
		t.Fatalf("task after migration = %+v, want group g2 cpus [1 2]", status)
	}
	if stats := f.Stats(); stats.Migrations != 1 || stats.Rejections != 0 {
		t.Fatalf("stats = %+v, want one migration and no rejection", stats)
	}
}

func TestMigrateRejectsEmptyCPUSet(t *testing.T) {
	f := newCpusetFence(4, 10, 4, 2, 4, 2)
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.SetCPUs("g1", []int{}); err != nil {
		t.Fatalf("SetCPUs failed: %v", err)
	}
	if err := f.AttachTask("t1", "root", []impl.PageRef{{PageID: "p1", Node: 0}}); err != nil {
		t.Fatalf("AttachTask failed: %v", err)
	}
	if _, err := f.Migrate("t1", "g1"); !errors.Is(err, impl.ErrEmptyCPUSet) {
		t.Fatalf("migration error = %v, want ErrEmptyCPUSet", err)
	}
	status := mustTask(t, f, "t1")
	if status.GroupID != "root" || !equalInts(status.CPUs, []int{0, 1, 2, 3}) {
		t.Fatalf("task after rejected migration = %+v, want group root with all cpus", status)
	}
	if stats := f.Stats(); stats.Rejections != 1 {
		t.Fatalf("rejections = %d, want 1", stats.Rejections)
	}
}

func TestMigrateRejectsEmptyNodeSet(t *testing.T) {
	f := newCpusetFence(4, 10, 4, 2, 4, 2)
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.SetMemoryNodes("g1", []int{}); err != nil {
		t.Fatalf("SetMemoryNodes failed: %v", err)
	}
	if err := f.AttachTask("t1", "root", []impl.PageRef{{PageID: "p1", Node: 0}}); err != nil {
		t.Fatalf("AttachTask failed: %v", err)
	}
	if _, err := f.Migrate("t1", "g1"); !errors.Is(err, impl.ErrEmptyNodeSet) {
		t.Fatalf("migration error = %v, want ErrEmptyNodeSet", err)
	}
	if status := mustTask(t, f, "t1"); status.GroupID != "root" {
		t.Fatalf("task group after rejected migration = %q, want root", status.GroupID)
	}
}

func TestMigrateRejectsPageNodeOutsideTarget(t *testing.T) {
	f := newCpusetFence(4, 10, 4, 3, 4, 2)
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.SetMemoryNodes("g1", []int{1}); err != nil {
		t.Fatalf("SetMemoryNodes failed: %v", err)
	}
	if err := f.AttachTask("t1", "root", []impl.PageRef{{PageID: "p1", Node: 0}}); err != nil {
		t.Fatalf("AttachTask failed: %v", err)
	}
	if _, err := f.Migrate("t1", "g1"); !errors.Is(err, impl.ErrPageNodeFence) {
		t.Fatalf("migration error = %v, want ErrPageNodeFence", err)
	}
	status := mustTask(t, f, "t1")
	if status.GroupID != "root" || !equalInts(status.Nodes, []int{0, 1, 2}) {
		t.Fatalf("task after rejected migration = %+v, want group root with all nodes", status)
	}
}

func TestMigrateSameGroupRechecks(t *testing.T) {
	f := newCpusetFence(4, 10, 4, 2, 4, 2)
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.SetCPUs("g1", []int{2, 3}); err != nil {
		t.Fatalf("SetCPUs failed: %v", err)
	}
	if err := f.AttachTask("t1", "g1", nil); err != nil {
		t.Fatalf("AttachTask failed: %v", err)
	}
	result, err := f.Migrate("t1", "g1")
	if err != nil {
		t.Fatalf("same-group migration failed: %v", err)
	}
	if result.FromGroup != "g1" || result.ToGroup != "g1" {
		t.Fatalf("same-group result = %+v, want g1 to g1", result)
	}
	status := mustTask(t, f, "t1")
	if !equalInts(status.CPUs, []int{2, 3}) {
		t.Fatalf("task cpus = %v, want [2 3]", status.CPUs)
	}
}

func TestCPUOfflineShrinksEffective(t *testing.T) {
	f := newCpusetFence(4, 10, 4, 2, 4, 2)
	if err := f.SetCPUOnline(3, false); err != nil {
		t.Fatalf("SetCPUOnline failed: %v", err)
	}
	cpus, _, err := f.Effective("root")
	if err != nil {
		t.Fatalf("Effective failed: %v", err)
	}
	if !equalInts(cpus, []int{0, 1, 2}) {
		t.Fatalf("root cpus = %v, want [0 1 2]", cpus)
	}
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.SetCPUs("g1", []int{2, 3}); err != nil {
		t.Fatalf("SetCPUs failed: %v", err)
	}
	cpus, _, err = f.Effective("g1")
	if err != nil {
		t.Fatalf("Effective g1 failed: %v", err)
	}
	if !equalInts(cpus, []int{2}) {
		t.Fatalf("g1 cpus = %v, want [2]", cpus)
	}
	if err := f.SetCPUOnline(4, true); !errors.Is(err, impl.ErrInvalidCPU) {
		t.Fatalf("out of range cpu error = %v, want ErrInvalidCPU", err)
	}
}

func TestSnapshotRestorePreservesGroupsAndTasks(t *testing.T) {
	f := newCpusetFence(4, 10, 4, 2, 4, 2)
	if err := f.SetCPUOnline(3, false); err != nil {
		t.Fatalf("SetCPUOnline failed: %v", err)
	}
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.SetCPUs("g1", []int{1, 2}); err != nil {
		t.Fatalf("SetCPUs failed: %v", err)
	}
	if err := f.SetMemoryNodes("g1", []int{1}); err != nil {
		t.Fatalf("SetMemoryNodes failed: %v", err)
	}
	if err := f.AttachTask("t1", "g1", []impl.PageRef{{PageID: "p1", Node: 1}}); err != nil {
		t.Fatalf("AttachTask failed: %v", err)
	}
	if _, err := f.Migrate("t1", "root"); err != nil {
		t.Fatalf("Migrate failed: %v", err)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCpusetFence(4, 10, 4, 2, 4, 2)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	group := mustGroup(t, restored, "g1")
	if !equalInts(group.CPUs, []int{1, 2}) || !equalInts(group.Nodes, []int{1}) {
		t.Fatalf("restored group = %+v, want cpus [1 2] nodes [1]", group)
	}
	status := mustTask(t, restored, "t1")
	if status.GroupID != "root" || !equalInts(status.CPUs, []int{0, 1, 2}) {
		t.Fatalf("restored task = %+v, want group root cpus [0 1 2]", status)
	}
	if restored.Stats() != f.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), f.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	f := newCpusetFence(4, 10, 4, 2, 4, 2)
	if err := f.CreateGroup("g1", "root"); err != nil {
		t.Fatalf("CreateGroup failed: %v", err)
	}
	if err := f.AttachTask("t1", "g1", nil); err != nil {
		t.Fatalf("AttachTask failed: %v", err)
	}
	if err := f.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := f.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if status := mustTask(t, f, "t1"); status.GroupID != "g1" {
		t.Fatalf("task group after bad restore = %q, want g1", status.GroupID)
	}
	if _, ok := f.Group("g1"); !ok {
		t.Fatal("bad restore dropped the existing group")
	}
}
