package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-safety-sys-05"
)

func newUsernsQuota(maxPerUser, maxTotal, maxDepth int) *impl.UsernsCreationQuota {
	return impl.NewUsernsCreationQuota(impl.UsernsQuotaConfig{
		MaxPerUser: maxPerUser,
		MaxTotal:   maxTotal,
		MaxDepth:   maxDepth,
	})
}

func mustUserns(t *testing.T, c *impl.UsernsCreationQuota, namespaceID string) impl.NamespaceInfo {
	t.Helper()
	info, ok := c.Namespace(namespaceID)
	if !ok {
		t.Fatalf("Namespace(%q) missing", namespaceID)
	}
	return info
}

func mustUsage(t *testing.T, c *impl.UsernsCreationQuota, uid string) impl.QuotaUsage {
	t.Helper()
	usage, err := c.Usage(uid)
	if err != nil {
		t.Fatalf("Usage(%q) failed: %v", uid, err)
	}
	return usage
}

func TestCreateValidatesInputs(t *testing.T) {
	c := newUsernsQuota(10, 10, 5)
	if _, err := c.Create("", " ", "u1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank namespace error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Create("", "ns-a", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank creator error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Create("", "ns-a", "u1"); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, err := c.Create("", "ns-a", "u1"); !errors.Is(err, impl.ErrNamespaceExists) {
		t.Fatalf("duplicate namespace error = %v, want ErrNamespaceExists", err)
	}
	if _, err := c.Create("ghost", "ns-x", "u1"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrNamespaceNotFound", err)
	}
}

func TestCreateComputesDepthFromParent(t *testing.T) {
	c := newUsernsQuota(10, 10, 5)
	top, err := c.Create("", "ns-a", "u1")
	if err != nil {
		t.Fatalf("top Create failed: %v", err)
	}
	if top.Depth != 1 || top.ParentID != "" || top.CreatorUID != "u1" {
		t.Fatalf("top namespace = %+v, want depth 1 with no parent", top)
	}
	child, err := c.Create("ns-a", "ns-b", "u1")
	if err != nil {
		t.Fatalf("child Create failed: %v", err)
	}
	if child.Depth != 2 || child.ParentID != "ns-a" {
		t.Fatalf("child namespace = %+v, want depth 2 below ns-a", child)
	}
	if info := mustUserns(t, c, "ns-b"); info != child {
		t.Fatalf("Namespace(ns-b) = %+v, want %+v", info, child)
	}
}

func TestPerUserQuotaCapsCreation(t *testing.T) {
	c := newUsernsQuota(2, 10, 5)
	for i := 0; i < 2; i++ {
		if _, err := c.Create("", "ns-"+string(rune('a'+i)), "u1"); err != nil {
			t.Fatalf("Create %d failed: %v", i, err)
		}
	}
	if _, err := c.Create("", "ns-c", "u1"); !errors.Is(err, impl.ErrUserQuotaExceeded) {
		t.Fatalf("third create error = %v, want ErrUserQuotaExceeded", err)
	}
	if usage := mustUsage(t, c, "u1"); usage.Active != 2 {
		t.Fatalf("active = %d, want 2", usage.Active)
	}
}

func TestGlobalQuotaCapsCreation(t *testing.T) {
	c := newUsernsQuota(10, 2, 5)
	if _, err := c.Create("", "ns-a", "u1"); err != nil {
		t.Fatalf("first create failed: %v", err)
	}
	if _, err := c.Create("", "ns-b", "u2"); err != nil {
		t.Fatalf("second create failed: %v", err)
	}
	if _, err := c.Create("", "ns-c", "u3"); !errors.Is(err, impl.ErrGlobalQuotaExceeded) {
		t.Fatalf("third create error = %v, want ErrGlobalQuotaExceeded", err)
	}
	if stats := c.Stats(); stats.Active != 2 {
		t.Fatalf("global active = %d, want 2", stats.Active)
	}
}

func TestDepthCapRejectsDeepNesting(t *testing.T) {
	c := newUsernsQuota(10, 10, 2)
	if _, err := c.Create("", "ns-a", "u1"); err != nil {
		t.Fatalf("top create failed: %v", err)
	}
	if _, err := c.Create("ns-a", "ns-b", "u1"); err != nil {
		t.Fatalf("child create failed: %v", err)
	}
	if _, err := c.Create("ns-b", "ns-c", "u1"); !errors.Is(err, impl.ErrDepthExceeded) {
		t.Fatalf("grandchild create error = %v, want ErrDepthExceeded", err)
	}
	if stats := c.Stats(); stats.Namespaces != 2 {
		t.Fatalf("namespaces = %d, want 2", stats.Namespaces)
	}
}

func TestQuotaIsolationBetweenUsers(t *testing.T) {
	c := newUsernsQuota(2, 10, 5)
	for i := 0; i < 2; i++ {
		if _, err := c.Create("", "a-"+string(rune('a'+i)), "u1"); err != nil {
			t.Fatalf("u1 create %d failed: %v", i, err)
		}
		if _, err := c.Create("", "b-"+string(rune('a'+i)), "u2"); err != nil {
			t.Fatalf("u2 create %d failed: %v", i, err)
		}
	}
	if usage := mustUsage(t, c, "u1"); usage.Active != 2 {
		t.Fatalf("u1 active = %d, want 2", usage.Active)
	}
	if usage := mustUsage(t, c, "u2"); usage.Active != 2 {
		t.Fatalf("u2 active = %d, want 2", usage.Active)
	}
	if stats := c.Stats(); stats.Users != 2 {
		t.Fatalf("users = %d, want 2", stats.Users)
	}
}

func TestDestroyReleasesQuota(t *testing.T) {
	c := newUsernsQuota(2, 10, 5)
	if _, err := c.Create("", "ns-a", "u1"); err != nil {
		t.Fatalf("create ns-a failed: %v", err)
	}
	if _, err := c.Create("", "ns-b", "u1"); err != nil {
		t.Fatalf("create ns-b failed: %v", err)
	}
	if err := c.Destroy("ns-a"); err != nil {
		t.Fatalf("Destroy failed: %v", err)
	}
	if usage := mustUsage(t, c, "u1"); usage.Active != 1 {
		t.Fatalf("active after destroy = %d, want 1", usage.Active)
	}
	if _, ok := c.Namespace("ns-a"); ok {
		t.Fatal("destroyed namespace is still addressable")
	}
	if err := c.Destroy("ns-a"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("second destroy error = %v, want ErrNamespaceNotFound", err)
	}
}

func TestChangeIdentityKeepsQuotaOwner(t *testing.T) {
	c := newUsernsQuota(2, 10, 5)
	if _, err := c.Create("", "ns-a", "u1"); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := c.ChangeIdentity("ns-a", "u2"); err != nil {
		t.Fatalf("ChangeIdentity failed: %v", err)
	}
	info := mustUserns(t, c, "ns-a")
	if info.Identity != "u2" || info.CreatorUID != "u1" {
		t.Fatalf("namespace after identity change = %+v, want identity u2 and creator u1", info)
	}
	if usage := mustUsage(t, c, "u1"); usage.Active != 1 {
		t.Fatalf("creator active = %d, want 1", usage.Active)
	}
	if usage := mustUsage(t, c, "u2"); usage.Active != 0 {
		t.Fatalf("new identity active = %d, want 0", usage.Active)
	}
	if err := c.ChangeIdentity("ns-a", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank identity error = %v, want ErrInvalidRequest", err)
	}
	if err := c.ChangeIdentity("ghost", "u2"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown namespace error = %v, want ErrNamespaceNotFound", err)
	}
}

func TestUsageReportsActiveAndLimits(t *testing.T) {
	c := newUsernsQuota(3, 10, 4)
	if _, err := c.Create("", "ns-a", "u1"); err != nil {
		t.Fatalf("create ns-a failed: %v", err)
	}
	if _, err := c.Create("ns-a", "ns-b", "u1"); err != nil {
		t.Fatalf("create ns-b failed: %v", err)
	}
	usage := mustUsage(t, c, "u1")
	if usage.UID != "u1" || usage.Active != 2 || usage.Limit != 3 || usage.MaxDepth != 2 {
		t.Fatalf("usage = %+v, want active 2 limit 3 max depth 2", usage)
	}
	if _, err := c.Usage(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank usage error = %v, want ErrInvalidRequest", err)
	}
}

func TestNamespaceInfoReportsOwnerAndDepth(t *testing.T) {
	c := newUsernsQuota(3, 10, 4)
	info, err := c.Create("", "ns-a", "u1")
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if info.NamespaceID != "ns-a" || info.CreatorUID != "u1" || info.Identity != "u1" || info.Depth != 1 {
		t.Fatalf("namespace info = %+v, want ns-a owned by u1 at depth 1", info)
	}
	if _, ok := c.Namespace("ns-ghost"); ok {
		t.Fatal("Namespace reported an unknown namespace")
	}
}

func TestChildrenListsDirectChildren(t *testing.T) {
	c := newUsernsQuota(10, 10, 5)
	for _, spec := range [][2]string{{"", "ns-a"}, {"ns-a", "ns-b"}, {"ns-a", "ns-c"}, {"ns-b", "ns-d"}} {
		if _, err := c.Create(spec[0], spec[1], "u1"); err != nil {
			t.Fatalf("create %q failed: %v", spec[1], err)
		}
	}
	children, err := c.Children("ns-a")
	if err != nil {
		t.Fatalf("Children failed: %v", err)
	}
	if len(children) != 2 || children[0] != "ns-b" || children[1] != "ns-c" {
		t.Fatalf("children of ns-a = %v, want [ns-b ns-c]", children)
	}
	grandchildren, err := c.Children("ns-b")
	if err != nil {
		t.Fatalf("Children(ns-b) failed: %v", err)
	}
	if len(grandchildren) != 1 || grandchildren[0] != "ns-d" {
		t.Fatalf("children of ns-b = %v, want [ns-d]", grandchildren)
	}
	if _, err := c.Children("ns-ghost"); !errors.Is(err, impl.ErrNamespaceNotFound) {
		t.Fatalf("unknown children error = %v, want ErrNamespaceNotFound", err)
	}
}

func TestStatsCountsNamespacesUsersAndDepth(t *testing.T) {
	c := newUsernsQuota(10, 10, 5)
	for _, spec := range [][3]string{{"", "ns-a", "u1"}, {"ns-a", "ns-b", "u1"}, {"ns-b", "ns-c", "u1"}, {"", "ns-d", "u2"}} {
		if _, err := c.Create(spec[0], spec[1], spec[2]); err != nil {
			t.Fatalf("create %q failed: %v", spec[1], err)
		}
	}
	stats := c.Stats()
	want := impl.UsernsStats{Namespaces: 4, Users: 2, Active: 4, MaxDepth: 3}
	if stats != want {
		t.Fatalf("stats = %+v, want %+v", stats, want)
	}
}

func TestSnapshotRestorePreservesQuota(t *testing.T) {
	c := newUsernsQuota(10, 10, 5)
	if _, err := c.Create("", "ns-a", "u1"); err != nil {
		t.Fatalf("create ns-a failed: %v", err)
	}
	if _, err := c.Create("ns-a", "ns-b", "u1"); err != nil {
		t.Fatalf("create ns-b failed: %v", err)
	}
	if _, err := c.Create("", "ns-c", "u2"); err != nil {
		t.Fatalf("create ns-c failed: %v", err)
	}
	if err := c.Destroy("ns-c"); err != nil {
		t.Fatalf("Destroy failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newUsernsQuota(10, 10, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != c.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), c.Stats())
	}
	if got, want := mustUsage(t, restored, "u1"), mustUsage(t, c, "u1"); got != want {
		t.Fatalf("restored usage = %+v, want %+v", got, want)
	}
	if got, want := mustUserns(t, restored, "ns-b"), mustUserns(t, c, "ns-b"); got != want {
		t.Fatalf("restored namespace = %+v, want %+v", got, want)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	c := newUsernsQuota(10, 10, 5)
	if _, err := c.Create("", "ns-a", "u1"); err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := c.Namespace("ns-a"); !ok {
		t.Fatal("bad restore dropped the existing namespace")
	}
	if usage := mustUsage(t, c, "u1"); usage.Active != 1 {
		t.Fatalf("active after bad restore = %d, want 1", usage.Active)
	}
}

func TestCreateAtRestoredLimitIsRejected(t *testing.T) {
	c := newUsernsQuota(2, 10, 5)
	if _, err := c.Create("", "ns-a", "u1"); err != nil {
		t.Fatalf("create ns-a failed: %v", err)
	}
	if _, err := c.Create("", "ns-b", "u1"); err != nil {
		t.Fatalf("create ns-b failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newUsernsQuota(2, 10, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if _, err := restored.Create("", "ns-c", "u1"); !errors.Is(err, impl.ErrUserQuotaExceeded) {
		t.Fatalf("create at restored limit error = %v, want ErrUserQuotaExceeded", err)
	}
	if usage := mustUsage(t, restored, "u1"); usage.Active != 2 {
		t.Fatalf("active after rejected create = %d, want 2", usage.Active)
	}
}
