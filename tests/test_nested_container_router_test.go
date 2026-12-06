package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-game-dev-08"
)

func newContainerRouter() *impl.NestedContainerRouter {
	return impl.NewNestedContainerRouter(impl.ContainerConfig{
		MaxDepth:         4,
		MaxDirectWeight:  20,
		MaxSubtreeWeight: 40,
	})
}

func mustAddContainer(t *testing.T, router *impl.NestedContainerRouter, parentID, containerID string) {
	t.Helper()
	if err := router.AddContainer(parentID, containerID); err != nil {
		t.Fatalf("AddContainer(%q, %q) failed: %v", parentID, containerID, err)
	}
}

func mustAddItem(t *testing.T, router *impl.NestedContainerRouter, containerID string, item impl.Item) {
	t.Helper()
	if err := router.AddItem(containerID, item); err != nil {
		t.Fatalf("AddItem(%q, %+v) failed: %v", containerID, item, err)
	}
}

func TestAddRootAndContainerValidation(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	if err := router.AddContainer("", "root2"); !errors.Is(err, impl.ErrRootExists) {
		t.Fatalf("second root error = %v, want ErrRootExists", err)
	}
	if err := router.AddContainer("ghost", "c1"); !errors.Is(err, impl.ErrContainerNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrContainerNotFound", err)
	}
	if err := router.AddContainer("root", "root"); !errors.Is(err, impl.ErrContainerExists) {
		t.Fatalf("duplicate container error = %v, want ErrContainerExists", err)
	}
	if err := router.AddContainer("root", ""); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank container id error = %v, want ErrInvalidInput", err)
	}
	mustAddContainer(t, router, "root", "child")
	if stats := router.Stats(); stats.Containers != 2 || stats.Roots != 1 {
		t.Fatalf("stats = %+v, want two containers and one root", stats)
	}
}

func TestAddItemUpdatesWeights(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "child")
	mustAddItem(t, router, "child", impl.Item{ID: "i1", Weight: 3})
	child, ok := router.Node("child")
	if !ok || child.OwnWeight != 3 || child.SubtreeWeight != 3 || child.ItemCount != 1 {
		t.Fatalf("child node = %+v/%v, want own 3 and subtree 3", child, ok)
	}
	root, ok := router.Node("root")
	if !ok || root.OwnWeight != 0 || root.SubtreeWeight != 3 || root.ChildCount != 1 {
		t.Fatalf("root node = %+v/%v, want own 0 and subtree 3", root, ok)
	}
	mustAddItem(t, router, "root", impl.Item{ID: "i2", Weight: 2})
	root, _ = router.Node("root")
	child, _ = router.Node("child")
	if root.OwnWeight != 2 || root.SubtreeWeight != 5 || child.SubtreeWeight != 3 {
		t.Fatalf("weights after root item = root %+v child %+v", root, child)
	}
	if err := router.AddItem("root", impl.Item{ID: "i2", Weight: 1}); !errors.Is(err, impl.ErrItemExists) {
		t.Fatalf("duplicate item error = %v, want ErrItemExists", err)
	}
}

func TestAddItemWeightBudget(t *testing.T) {
	router := impl.NewNestedContainerRouter(impl.ContainerConfig{
		MaxDepth:         4,
		MaxDirectWeight:  5,
		MaxSubtreeWeight: 8,
	})
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "child")
	mustAddItem(t, router, "child", impl.Item{ID: "i1", Weight: 4})
	if err := router.AddItem("child", impl.Item{ID: "i2", Weight: 2}); !errors.Is(err, impl.ErrWeightBudget) {
		t.Fatalf("direct weight error = %v, want ErrWeightBudget", err)
	}
	child, _ := router.Node("child")
	if child.OwnWeight != 4 || child.ItemCount != 1 {
		t.Fatalf("child after rejected item = %+v, want own 4 and one item", child)
	}

	subtreeRouter := impl.NewNestedContainerRouter(impl.ContainerConfig{
		MaxDepth:         4,
		MaxDirectWeight:  10,
		MaxSubtreeWeight: 8,
	})
	mustAddContainer(t, subtreeRouter, "", "root")
	mustAddContainer(t, subtreeRouter, "root", "child")
	mustAddItem(t, subtreeRouter, "child", impl.Item{ID: "i1", Weight: 4})
	mustAddItem(t, subtreeRouter, "root", impl.Item{ID: "i2", Weight: 3})
	if err := subtreeRouter.AddItem("child", impl.Item{ID: "i3", Weight: 2}); !errors.Is(err, impl.ErrWeightBudget) {
		t.Fatalf("subtree weight error = %v, want ErrWeightBudget", err)
	}
	root, _ := subtreeRouter.Node("root")
	if root.SubtreeWeight != 7 {
		t.Fatalf("root subtree weight = %d, want 7", root.SubtreeWeight)
	}
}

func TestAddItemLockedRejects(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "child")
	if err := router.SetLocked("child", true); err != nil {
		t.Fatalf("SetLocked failed: %v", err)
	}
	if err := router.AddItem("child", impl.Item{ID: "i1", Weight: 1}); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("locked add error = %v, want ErrLocked", err)
	}
	if err := router.SetLocked("ghost", true); !errors.Is(err, impl.ErrContainerNotFound) {
		t.Fatalf("unknown lock error = %v, want ErrContainerNotFound", err)
	}
}

func TestDepthBudget(t *testing.T) {
	router := impl.NewNestedContainerRouter(impl.ContainerConfig{
		MaxDepth:         1,
		MaxDirectWeight:  20,
		MaxSubtreeWeight: 40,
	})
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "child")
	if err := router.AddContainer("child", "grandchild"); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("over-depth container error = %v, want ErrDepthBudget", err)
	}
	if _, ok := router.Node("grandchild"); ok {
		t.Fatal("over-depth container was created")
	}
}

func TestTakeItemRewritesPathWeights(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "mid")
	mustAddContainer(t, router, "mid", "leaf")
	mustAddItem(t, router, "root", impl.Item{ID: "r1", Weight: 1})
	mustAddItem(t, router, "mid", impl.Item{ID: "m1", Weight: 2})
	mustAddItem(t, router, "leaf", impl.Item{ID: "l1", Weight: 5})
	result, err := router.TakeItem([]string{"root", "mid", "leaf"}, "l1")
	if err != nil {
		t.Fatalf("TakeItem failed: %v", err)
	}
	if result.Item.ID != "l1" || result.Item.Weight != 5 || len(result.Path) != 3 {
		t.Fatalf("take result = %+v, want item l1 on a three-level path", result)
	}
	for container, want := range map[string]int{"root": 3, "mid": 2, "leaf": 0} {
		if got, ok := result.SubtreeWeights[container]; !ok || got != want {
			t.Fatalf("reported weight for %q = %d/%v, want %d", container, got, ok, want)
		}
		node, ok := router.Node(container)
		if !ok || node.SubtreeWeight != want {
			t.Fatalf("node %q = %+v/%v, want subtree weight %d", container, node, ok, want)
		}
	}
	leaf, _ := router.Node("leaf")
	if leaf.OwnWeight != 0 || leaf.ItemCount != 0 {
		t.Fatalf("leaf after take = %+v, want an empty level", leaf)
	}
}

func TestTakeItemPathValidation(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "mid")
	mustAddContainer(t, router, "mid", "leaf")
	mustAddItem(t, router, "leaf", impl.Item{ID: "l1", Weight: 5})
	if _, err := router.TakeItem(nil, "l1"); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("empty path error = %v, want ErrInvalidInput", err)
	}
	if _, err := router.TakeItem([]string{"ghost"}, "l1"); !errors.Is(err, impl.ErrPathInvalid) {
		t.Fatalf("unknown root error = %v, want ErrPathInvalid", err)
	}
	if _, err := router.TakeItem([]string{"root", "leaf"}, "l1"); !errors.Is(err, impl.ErrPathInvalid) {
		t.Fatalf("skipped level error = %v, want ErrPathInvalid", err)
	}
	if _, err := router.TakeItem([]string{"root", "mid", "leaf", "extra"}, "l1"); !errors.Is(err, impl.ErrPathInvalid) {
		t.Fatalf("over-long path error = %v, want ErrPathInvalid", err)
	}
	if leaf, _ := router.Node("leaf"); leaf.ItemCount != 1 || leaf.SubtreeWeight != 5 {
		t.Fatalf("leaf after rejected paths = %+v, want the item untouched", leaf)
	}
}

func TestTakeItemMissingItem(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "mid")
	mustAddItem(t, router, "mid", impl.Item{ID: "m1", Weight: 2})
	if _, err := router.TakeItem([]string{"root", "mid"}, "ghost"); !errors.Is(err, impl.ErrItemNotFound) {
		t.Fatalf("missing item error = %v, want ErrItemNotFound", err)
	}
	mid, _ := router.Node("mid")
	root, _ := router.Node("root")
	if mid.SubtreeWeight != 2 || root.SubtreeWeight != 2 {
		t.Fatalf("weights after missing take = mid %d root %d, want 2/2", mid.SubtreeWeight, root.SubtreeWeight)
	}
}

func TestTakeItemLockedLeaf(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "mid")
	mustAddItem(t, router, "mid", impl.Item{ID: "m1", Weight: 2})
	if err := router.SetLocked("mid", true); err != nil {
		t.Fatalf("SetLocked failed: %v", err)
	}
	if _, err := router.TakeItem([]string{"root", "mid"}, "m1"); !errors.Is(err, impl.ErrLocked) {
		t.Fatalf("locked take error = %v, want ErrLocked", err)
	}
	if mid, _ := router.Node("mid"); mid.SubtreeWeight != 2 {
		t.Fatalf("locked level weight = %d, want 2", mid.SubtreeWeight)
	}
}

func TestMoveContainerUpdatesBranchWeights(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "a")
	mustAddContainer(t, router, "root", "b")
	mustAddContainer(t, router, "a", "x")
	mustAddItem(t, router, "x", impl.Item{ID: "x1", Weight: 3})
	if err := router.MoveContainer("x", "b"); err != nil {
		t.Fatalf("MoveContainer failed: %v", err)
	}
	x, _ := router.Node("x")
	a, _ := router.Node("a")
	b, _ := router.Node("b")
	root, _ := router.Node("root")
	if x.Parent != "b" {
		t.Fatalf("moved parent = %q, want b", x.Parent)
	}
	if a.SubtreeWeight != 0 || b.SubtreeWeight != 3 || root.SubtreeWeight != 3 {
		t.Fatalf("weights after move = a %d b %d root %d, want 0/3/3", a.SubtreeWeight, b.SubtreeWeight, root.SubtreeWeight)
	}
}

func TestMoveContainerRejectsCycle(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "a")
	mustAddContainer(t, router, "a", "x")
	if err := router.MoveContainer("a", "x"); !errors.Is(err, impl.ErrMoveCycle) {
		t.Fatalf("own-subtree move error = %v, want ErrMoveCycle", err)
	}
	if err := router.MoveContainer("root", "a"); !errors.Is(err, impl.ErrInvalidMove) {
		t.Fatalf("root move error = %v, want ErrInvalidMove", err)
	}
	if err := router.MoveContainer("a", "ghost"); !errors.Is(err, impl.ErrContainerNotFound) {
		t.Fatalf("unknown target error = %v, want ErrContainerNotFound", err)
	}
}

func TestMoveContainerDepthBudget(t *testing.T) {
	router := impl.NewNestedContainerRouter(impl.ContainerConfig{
		MaxDepth:         2,
		MaxDirectWeight:  20,
		MaxSubtreeWeight: 40,
	})
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "a")
	mustAddContainer(t, router, "a", "b")
	mustAddContainer(t, router, "a", "x")
	if err := router.MoveContainer("x", "b"); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("over-depth move error = %v, want ErrDepthBudget", err)
	}
	x, _ := router.Node("x")
	if x.Parent != "a" {
		t.Fatalf("rejected move changed the parent to %q, want a", x.Parent)
	}
}

func TestPathWeightAndNodeQueries(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "mid")
	mustAddContainer(t, router, "mid", "leaf")
	mustAddItem(t, router, "root", impl.Item{ID: "r1", Weight: 1})
	mustAddItem(t, router, "mid", impl.Item{ID: "m1", Weight: 2})
	mustAddItem(t, router, "leaf", impl.Item{ID: "l1", Weight: 5})
	weight, err := router.PathWeight([]string{"root", "mid", "leaf"})
	if err != nil || weight != 5 {
		t.Fatalf("leaf PathWeight = %d/%v, want 5", weight, err)
	}
	weight, err = router.PathWeight([]string{"root", "mid"})
	if err != nil || weight != 7 {
		t.Fatalf("mid PathWeight = %d/%v, want 7", weight, err)
	}
	weight, err = router.PathWeight([]string{"root"})
	if err != nil || weight != 8 {
		t.Fatalf("root PathWeight = %d/%v, want 8", weight, err)
	}
	if _, err := router.PathWeight([]string{"root", "leaf"}); !errors.Is(err, impl.ErrPathInvalid) {
		t.Fatalf("invalid PathWeight error = %v, want ErrPathInvalid", err)
	}
	leaf, ok := router.Node("leaf")
	if !ok || leaf.Parent != "mid" || leaf.Depth != 2 || leaf.ItemCount != 1 || leaf.ChildCount != 0 {
		t.Fatalf("leaf node = %+v/%v, want depth 2 under mid", leaf, ok)
	}
	if _, ok := router.Node("ghost"); ok {
		t.Fatal("Node reported an unknown container")
	}
}

func TestSnapshotRestorePreservesTree(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddContainer(t, router, "root", "a")
	mustAddContainer(t, router, "a", "x")
	mustAddItem(t, router, "root", impl.Item{ID: "r1", Weight: 1})
	mustAddItem(t, router, "x", impl.Item{ID: "x1", Weight: 3})
	if err := router.SetLocked("a", true); err != nil {
		t.Fatalf("SetLocked failed: %v", err)
	}
	data, err := router.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newContainerRouter()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, id := range []string{"root", "a", "x"} {
		want, ok := router.Node(id)
		if !ok {
			t.Fatalf("original router lost node %q", id)
		}
		got, ok := restored.Node(id)
		if !ok || got != want {
			t.Fatalf("restored node %q = %+v/%v, want %+v", id, got, ok, want)
		}
	}
	weight, err := restored.PathWeight([]string{"root", "a", "x"})
	if err != nil || weight != 3 {
		t.Fatalf("restored PathWeight = %d/%v, want 3", weight, err)
	}
	if err := restored.SetLocked("a", false); err != nil {
		t.Fatalf("unlock after restore failed: %v", err)
	}
	if _, err := restored.TakeItem([]string{"root", "a", "x"}, "x1"); err != nil {
		t.Fatalf("take after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	router := newContainerRouter()
	mustAddContainer(t, router, "", "root")
	mustAddItem(t, router, "root", impl.Item{ID: "r1", Weight: 4})
	before, _ := router.Node("root")
	if err := router.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := router.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := router.Node("root")
	if !ok || after != before {
		t.Fatalf("root after bad restore = %+v/%v, want %+v", after, ok, before)
	}
}
