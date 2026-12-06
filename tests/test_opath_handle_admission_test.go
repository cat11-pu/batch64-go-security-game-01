package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-sys-01"
)

func admissionConfig() impl.AdmissionConfig {
	return impl.AdmissionConfig{MaxNodes: 32, MaxDerivedOps: 16, MaxPathDepth: 8}
}

func putNode(t *testing.T, a *impl.OpathHandleAdmission, node impl.Node) {
	t.Helper()
	if err := a.PutNode(node); err != nil {
		t.Fatalf("PutNode(%q) failed: %v", node.Path, err)
	}
}

func plantTree(t *testing.T, a *impl.OpathHandleAdmission) {
	t.Helper()
	putNode(t, a, impl.Node{Path: "/a", Inode: 1, Dir: true, Perm: impl.Perm{Execute: true}, Owner: "root"})
	putNode(t, a, impl.Node{Path: "/a/b", Inode: 2, Dir: true, Perm: impl.Perm{Read: true, Write: true, Execute: true}, Owner: "alice"})
	putNode(t, a, impl.Node{Path: "/a/b/file", Inode: 10, Perm: impl.Perm{Read: true, Write: true, Execute: true}, Owner: "alice"})
	putNode(t, a, impl.Node{Path: "/a/b/secret", Inode: 15, Owner: "alice"})
	putNode(t, a, impl.Node{Path: "/a/noread", Inode: 3, Dir: true, Perm: impl.Perm{Execute: true}, Owner: "alice"})
	putNode(t, a, impl.Node{Path: "/a/noread/child", Inode: 11, Perm: impl.Perm{Read: true}, Owner: "alice"})
	putNode(t, a, impl.Node{Path: "/a/nowrite", Inode: 4, Dir: true, Perm: impl.Perm{Read: true, Execute: true}, Owner: "alice"})
	putNode(t, a, impl.Node{Path: "/a/unsearch", Inode: 5, Dir: true, Perm: impl.Perm{Read: true}, Owner: "alice"})
	putNode(t, a, impl.Node{Path: "/a/unsearch/item", Inode: 12, Perm: impl.Perm{Read: true}, Owner: "alice"})
	putNode(t, a, impl.Node{Path: "/a/noexec", Inode: 13, Perm: impl.Perm{Read: true}, Owner: "alice"})
	putNode(t, a, impl.Node{Path: "/a/exec", Inode: 14, Perm: impl.Perm{Read: true, Execute: true}, Owner: "alice"})
}

func openHandle(t *testing.T, a *impl.OpathHandleAdmission, path string) impl.Handle {
	t.Helper()
	handle, err := a.OpenPath(path)
	if err != nil {
		t.Fatalf("OpenPath(%q) failed: %v", path, err)
	}
	return handle
}

func TestPutNodeValidatesAndReplaces(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	if err := a.PutNode(impl.Node{Path: "relative", Inode: 1, Dir: true, Owner: "root"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("relative path error = %v, want ErrInvalidRequest", err)
	}
	if err := a.PutNode(impl.Node{Path: "/zero", Inode: 0, Owner: "root"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero inode error = %v, want ErrInvalidRequest", err)
	}
	if err := a.PutNode(impl.Node{Path: "/ownerless", Inode: 2}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty owner error = %v, want ErrInvalidRequest", err)
	}
	putNode(t, a, impl.Node{Path: "/a/b", Inode: 2, Dir: true, Perm: impl.Perm{Read: true}, Owner: "alice"})
	node, err := a.Resolve("/a/b")
	if err != nil || node.Inode != 2 || !node.Dir || node.Owner != "alice" {
		t.Fatalf("resolved node = %+v/%v, want inode 2 directory owned by alice", node, err)
	}
	putNode(t, a, impl.Node{Path: "/a//b/", Inode: 2, Dir: true, Perm: impl.Perm{Read: true, Write: true}, Owner: "alice"})
	node, err = a.Resolve("/a/b")
	if err != nil || !node.Perm.Write {
		t.Fatalf("node after permission update = %+v/%v, want write permission", node, err)
	}
	putNode(t, a, impl.Node{Path: "/a/b", Inode: 77, Dir: true, Perm: impl.Perm{Execute: true}, Owner: "bob"})
	node, err = a.Resolve("/a/b")
	if err != nil || node.Inode != 77 || node.Owner != "bob" {
		t.Fatalf("node after replacement = %+v/%v, want inode 77 owned by bob", node, err)
	}
	if _, err := a.Resolve("/a/missing"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("unknown resolve error = %v, want ErrPathNotFound", err)
	}
	if err := a.RemoveNode("/a/missing"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("unknown remove error = %v, want ErrPathNotFound", err)
	}
}

func TestOpenPathChecksAncestorSearchAndDepth(t *testing.T) {
	deep := impl.NewOpathHandleAdmission(impl.AdmissionConfig{MaxNodes: 32, MaxDerivedOps: 16, MaxPathDepth: 2})
	putNode(t, deep, impl.Node{Path: "/a", Inode: 1, Dir: true, Perm: impl.Perm{Execute: true}, Owner: "root"})
	putNode(t, deep, impl.Node{Path: "/a/b", Inode: 2, Dir: true, Perm: impl.Perm{Execute: true}, Owner: "alice"})
	if _, err := deep.OpenPath("/a/b/file"); !errors.Is(err, impl.ErrPathTooDeep) {
		t.Fatalf("deep path error = %v, want ErrPathTooDeep", err)
	}
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	if _, err := a.OpenPath("/a/unsearch/item"); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("ancestor without search error = %v, want ErrPermissionDenied", err)
	}
	if _, err := a.OpenPath("/a/b/file"); err != nil {
		t.Fatalf("OpenPath through searchable ancestors failed: %v", err)
	}
}

func TestOpenPathValidatesAndKeepsIdentity(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	if _, err := a.OpenPath(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank path error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.OpenPath("a/b"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("relative path error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.OpenPath("/a/../a/b"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("dot dot path error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.OpenPath("/a/ghost"); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("unknown path error = %v, want ErrPathNotFound", err)
	}
	first := openHandle(t, a, "/a/noread")
	if first.ID == "" || first.Inode != 3 || !first.Dir || first.Path != "/a/noread" {
		t.Fatalf("handle = %+v, want a non-empty directory handle for inode 3", first)
	}
	second := openHandle(t, a, "/a/noread")
	if second.ID == first.ID {
		t.Fatalf("two opens produced the same handle id %q", first.ID)
	}
}

func TestPathOnlyHandleNeverReadable(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	readable := openHandle(t, a, "/a/b/file")
	if _, err := a.Read(readable.ID); !errors.Is(err, impl.ErrNotReadable) {
		t.Fatalf("read through path-only handle error = %v, want ErrNotReadable", err)
	}
	if _, err := a.BindReadWrite(readable.ID); !errors.Is(err, impl.ErrNotReadable) {
		t.Fatalf("read/write binding error = %v, want ErrNotReadable", err)
	}
	dir := openHandle(t, a, "/a/noread")
	if _, err := a.Read(dir.ID); !errors.Is(err, impl.ErrNotReadable) {
		t.Fatalf("directory read through path-only handle error = %v, want ErrNotReadable", err)
	}
}

func TestChDirRequiresSearch(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	if err := a.ChDir(openHandle(t, a, "/a/b").ID); err != nil {
		t.Fatalf("ChDir on searchable directory failed: %v", err)
	}
	if err := a.ChDir(openHandle(t, a, "/a/unsearch").ID); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("ChDir without search error = %v, want ErrPermissionDenied", err)
	}
	if err := a.ChDir(openHandle(t, a, "/a/b/file").ID); !errors.Is(err, impl.ErrNotDirectory) {
		t.Fatalf("ChDir on file error = %v, want ErrNotDirectory", err)
	}
}

func TestOpenChildRequiresDirectoryAndSearch(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	dir := openHandle(t, a, "/a/b")
	child, err := a.OpenChild(dir.ID, "file", false)
	if err != nil {
		t.Fatalf("OpenChild failed: %v", err)
	}
	if child.ID == "" || child.Inode != 10 || child.Dir || child.Path != "/a/b/file" {
		t.Fatalf("child handle = %+v, want inode 10 file handle", child)
	}
	if _, err := a.OpenChild(openHandle(t, a, "/a/unsearch").ID, "item", false); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("OpenChild without search error = %v, want ErrPermissionDenied", err)
	}
	if _, err := a.OpenChild(dir.ID, "ghost", false); !errors.Is(err, impl.ErrPathNotFound) {
		t.Fatalf("missing child error = %v, want ErrPathNotFound", err)
	}
	if _, err := a.OpenChild(dir.ID, "x/y", false); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("multi segment child error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.OpenChild(openHandle(t, a, "/a/b/file").ID, "x", false); !errors.Is(err, impl.ErrNotDirectory) {
		t.Fatalf("OpenChild on file handle error = %v, want ErrNotDirectory", err)
	}
}

func TestOpenChildReadFlagNeedsChildRead(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	dir := openHandle(t, a, "/a/b")
	if _, err := a.OpenChild(dir.ID, "file", true); err != nil {
		t.Fatalf("OpenChild with readable child failed: %v", err)
	}
	if _, err := a.OpenChild(dir.ID, "secret", true); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("OpenChild wanting unreadable child error = %v, want ErrPermissionDenied", err)
	}
	if _, err := a.OpenChild(dir.ID, "secret", false); err != nil {
		t.Fatalf("OpenChild without read flag failed: %v", err)
	}
}

func TestExecRequiresExecuteOnRegularFile(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	if err := a.Exec(openHandle(t, a, "/a/exec").ID); err != nil {
		t.Fatalf("Exec on executable file failed: %v", err)
	}
	if err := a.Exec(openHandle(t, a, "/a/noexec").ID); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("Exec without execute permission error = %v, want ErrPermissionDenied", err)
	}
	if err := a.Exec(openHandle(t, a, "/a/b").ID); !errors.Is(err, impl.ErrNotRegular) {
		t.Fatalf("Exec on directory error = %v, want ErrNotRegular", err)
	}
}

func TestLinkRequiresOwnerTargetWriteAndFreeName(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	source := openHandle(t, a, "/a/b/file")
	target := openHandle(t, a, "/a/b")
	if err := a.Link("alice", source.ID, target.ID, "hard"); err != nil {
		t.Fatalf("Link failed: %v", err)
	}
	linked, err := a.Resolve("/a/b/hard")
	if err != nil || linked.Inode != 10 || linked.Dir {
		t.Fatalf("hard link = %+v/%v, want a regular node with inode 10", linked, err)
	}
	if err := a.Link("alice", openHandle(t, a, "/a/b").ID, target.ID, "dirlink"); !errors.Is(err, impl.ErrNotRegular) {
		t.Fatalf("directory source link error = %v, want ErrNotRegular", err)
	}
	if err := a.Link("alice", source.ID, openHandle(t, a, "/a/nowrite").ID, "nowrite"); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("unwritable target error = %v, want ErrPermissionDenied", err)
	}
	if err := a.Link("alice", source.ID, target.ID, "file"); !errors.Is(err, impl.ErrNameExists) {
		t.Fatalf("existing link name error = %v, want ErrNameExists", err)
	}
}

func TestDerivedOperationsDetectReplacedOrRemovedIdentity(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	file := openHandle(t, a, "/a/b/file")
	putNode(t, a, impl.Node{Path: "/a/b/file", Inode: 20, Perm: impl.Perm{Read: true, Execute: true}, Owner: "alice"})
	if err := a.Exec(file.ID); !errors.Is(err, impl.ErrHandleStale) {
		t.Fatalf("Exec after inode replacement error = %v, want ErrHandleStale", err)
	}
	dir := openHandle(t, a, "/a/b")
	putNode(t, a, impl.Node{Path: "/a/b", Inode: 30, Dir: true, Perm: impl.Perm{Execute: true}, Owner: "alice"})
	if err := a.ChDir(dir.ID); !errors.Is(err, impl.ErrHandleStale) {
		t.Fatalf("ChDir after directory replacement error = %v, want ErrHandleStale", err)
	}
	if _, err := a.OpenChild(dir.ID, "file", false); !errors.Is(err, impl.ErrHandleStale) {
		t.Fatalf("OpenChild after directory replacement error = %v, want ErrHandleStale", err)
	}
	removed := openHandle(t, a, "/a/noread/child")
	if err := a.RemoveNode("/a/noread/child"); err != nil {
		t.Fatalf("RemoveNode failed: %v", err)
	}
	if err := a.Exec(removed.ID); !errors.Is(err, impl.ErrHandleStale) {
		t.Fatalf("Exec after removal error = %v, want ErrHandleStale", err)
	}
}

func TestDerivedOperationBudget(t *testing.T) {
	cfg := admissionConfig()
	cfg.MaxDerivedOps = 2
	a := impl.NewOpathHandleAdmission(cfg)
	plantTree(t, a)
	handle := openHandle(t, a, "/a/exec")
	for i := 0; i < 2; i++ {
		if err := a.Exec(handle.ID); err != nil {
			t.Fatalf("Exec %d failed: %v", i, err)
		}
	}
	if err := a.Exec(handle.ID); !errors.Is(err, impl.ErrOpBudget) {
		t.Fatalf("third Exec error = %v, want ErrOpBudget", err)
	}
}

func TestNodeAndPathDepthLimits(t *testing.T) {
	cfg := admissionConfig()
	cfg.MaxNodes = 3
	a := impl.NewOpathHandleAdmission(cfg)
	putNode(t, a, impl.Node{Path: "/a", Inode: 1, Dir: true, Perm: impl.Perm{Execute: true}, Owner: "root"})
	putNode(t, a, impl.Node{Path: "/a/b", Inode: 2, Dir: true, Perm: impl.Perm{Execute: true}, Owner: "alice"})
	putNode(t, a, impl.Node{Path: "/a/b/file", Inode: 10, Perm: impl.Perm{Read: true}, Owner: "alice"})
	if err := a.PutNode(impl.Node{Path: "/a/b/secret", Inode: 15, Owner: "alice"}); !errors.Is(err, impl.ErrTableFull) {
		t.Fatalf("node table limit error = %v, want ErrTableFull", err)
	}
	deep := impl.NewOpathHandleAdmission(impl.AdmissionConfig{MaxNodes: 32, MaxDerivedOps: 16, MaxPathDepth: 2})
	putNode(t, deep, impl.Node{Path: "/a", Inode: 1, Dir: true, Perm: impl.Perm{Execute: true}, Owner: "root"})
	putNode(t, deep, impl.Node{Path: "/a/b", Inode: 2, Dir: true, Perm: impl.Perm{Execute: true}, Owner: "alice"})
	if _, err := deep.OpenPath("/a/b/file"); !errors.Is(err, impl.ErrPathTooDeep) {
		t.Fatalf("path depth error = %v, want ErrPathTooDeep", err)
	}
}

func TestStatsCounters(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	file := openHandle(t, a, "/a/b/file")
	if err := a.Exec(file.ID); err != nil {
		t.Fatalf("Exec failed: %v", err)
	}
	noSearch := openHandle(t, a, "/a/unsearch")
	if err := a.ChDir(noSearch.ID); !errors.Is(err, impl.ErrPermissionDenied) {
		t.Fatalf("ChDir error = %v, want ErrPermissionDenied", err)
	}
	putNode(t, a, impl.Node{Path: "/a/b/file", Inode: 21, Perm: impl.Perm{Read: true, Execute: true}, Owner: "alice"})
	if err := a.Exec(file.ID); !errors.Is(err, impl.ErrHandleStale) {
		t.Fatalf("stale Exec error = %v, want ErrHandleStale", err)
	}
	stats := a.Stats()
	if stats.Nodes != 11 || stats.Handles != 2 {
		t.Fatalf("stats occupancy = %+v, want eleven nodes and two handles", stats)
	}
	if stats.Allowed != 1 || stats.Denied != 1 || stats.Stale != 1 {
		t.Fatalf("stats counters = %+v, want one allowed, one denied and one stale", stats)
	}
}

func TestConcurrentReplaceAndDerivedOperation(t *testing.T) {
	a := impl.NewOpathHandleAdmission(admissionConfig())
	plantTree(t, a)
	handle := openHandle(t, a, "/a/b/file")
	const workers = 16
	results := make(chan error, workers+1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		results <- a.PutNode(impl.Node{Path: "/a/b/file", Inode: 40, Perm: impl.Perm{Read: true, Execute: true}, Owner: "alice"})
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- a.Exec(handle.ID)
		}()
	}
	wg.Wait()
	close(results)
	allowed := 0
	stale := 0
	for err := range results {
		switch {
		case err == nil:
			allowed++
		case errors.Is(err, impl.ErrHandleStale):
			stale++
		default:
			t.Fatalf("concurrent derived operation error = %v, want nil or ErrHandleStale", err)
		}
	}
	if allowed+stale != workers+1 {
		t.Fatalf("recorded %d outcomes, want %d", allowed+stale, workers+1)
	}
	stats := a.Stats()
	if stats.Allowed+stats.Stale != workers {
		t.Fatalf("allowed+stale = %d, want %d executed derivations", stats.Allowed+stats.Stale, workers)
	}
	if stats.Nodes != 11 {
		t.Fatalf("nodes = %d, want 11", stats.Nodes)
	}
}

func TestSnapshotRestorePreservesHandlesAndCounters(t *testing.T) {
	cfg := admissionConfig()
	a := impl.NewOpathHandleAdmission(cfg)
	plantTree(t, a)
	file := openHandle(t, a, "/a/b/file")
	if err := a.Exec(file.ID); err != nil {
		t.Fatalf("first Exec failed: %v", err)
	}
	if err := a.Exec(file.ID); err != nil {
		t.Fatalf("second Exec failed: %v", err)
	}
	openHandle(t, a, "/a/noread")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewOpathHandleAdmission(cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	node, err := restored.Resolve("/a/b/file")
	if err != nil || node.Inode != 10 {
		t.Fatalf("resolved node after restore = %+v/%v, want inode 10", node, err)
	}
	if err := restored.Exec(file.ID); err != nil {
		t.Fatalf("Exec on restored handle failed: %v", err)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Exec(file.ID); err != nil {
		t.Fatalf("Exec after malformed restore failed: %v", err)
	}
	stats := restored.Stats()
	if stats.Nodes != 11 || stats.Handles != 2 || stats.Allowed != 4 {
		t.Fatalf("restored stats = %+v, want eleven nodes, two handles and four allowed derivations", stats)
	}
}
