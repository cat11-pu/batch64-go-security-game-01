package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-auth-06"
)

func newTupleSnapshot() *impl.RelationshipTupleSnapshot {
	return impl.NewRelationshipTupleSnapshot(impl.SnapshotConfig{MaxDepth: 8, MaxTuples: 64})
}

func tuple(object, relation, subject string) impl.Tuple {
	return impl.Tuple{Object: object, Relation: relation, Subject: subject}
}

func mustWriteTuple(t *testing.T, r *impl.RelationshipTupleSnapshot, tuples ...impl.Tuple) int64 {
	t.Helper()
	snapshot, err := r.Write(tuples)
	if err != nil {
		t.Fatalf("Write failed: %v", err)
	}
	return snapshot
}

func mustIssueToken(t *testing.T, r *impl.RelationshipTupleSnapshot, scope string) impl.Token {
	t.Helper()
	token, err := r.IssueToken(scope)
	if err != nil {
		t.Fatalf("IssueToken failed: %v", err)
	}
	return token
}

func TestWritePublishesMonotonicSnapshots(t *testing.T) {
	r := newTupleSnapshot()
	if got := r.CurrentSnapshot(); got != 0 {
		t.Fatalf("initial snapshot = %d, want 0", got)
	}
	snap1 := mustWriteTuple(t, r,
		tuple("doc:1", "viewer", "user:alice"),
		tuple("doc:1", "viewer", "user:bob"),
	)
	if snap1 != 1 {
		t.Fatalf("first write snapshot = %d, want 1", snap1)
	}
	if got := r.CurrentSnapshot(); got != 1 {
		t.Fatalf("current snapshot after first write = %d, want 1", got)
	}
	snap2 := mustWriteTuple(t, r, tuple("doc:2", "viewer", "user:carol"))
	if snap2 != 2 {
		t.Fatalf("second write snapshot = %d, want 2", snap2)
	}
	first, err := r.TuplesAt(1)
	if err != nil {
		t.Fatalf("TuplesAt(1) failed: %v", err)
	}
	if len(first) != 2 {
		t.Fatalf("snapshot 1 tuples = %d, want 2", len(first))
	}
	second, err := r.TuplesAt(2)
	if err != nil {
		t.Fatalf("TuplesAt(2) failed: %v", err)
	}
	if len(second) != 3 {
		t.Fatalf("snapshot 2 tuples = %d, want 3", len(second))
	}
	stats := r.Stats()
	if stats.Snapshot != 2 || stats.Tuples != 3 || stats.Writes != 2 {
		t.Fatalf("stats = %+v, want snapshot 2, three tuples and two writes", stats)
	}
}

func TestWriteValidatesTuplesAtomically(t *testing.T) {
	r := newTupleSnapshot()
	_, err := r.Write([]impl.Tuple{
		tuple("doc:1", "viewer", "user:alice"),
		tuple("", "viewer", "user:bob"),
	})
	if !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank object error = %v, want ErrInvalidRequest", err)
	}
	if got := r.CurrentSnapshot(); got != 0 {
		t.Fatalf("snapshot after rejected write = %d, want 0", got)
	}
	if got := r.Stats().Tuples; got != 0 {
		t.Fatalf("tuple count after rejected write = %d, want 0", got)
	}
	if _, err := r.Write([]impl.Tuple{tuple("doc:1", " ", "user:alice")}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank relation error = %v, want ErrInvalidRequest", err)
	}
	if _, err := r.Write(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty write error = %v, want ErrInvalidRequest", err)
	}
	if got := r.CurrentSnapshot(); got != 0 {
		t.Fatalf("snapshot after empty write = %d, want 0", got)
	}
}

func TestDeleteKeepsEarlierSnapshotViews(t *testing.T) {
	r := newTupleSnapshot()
	first := tuple("doc:1", "viewer", "user:alice")
	second := tuple("doc:1", "editor", "user:bob")
	mustWriteTuple(t, r, first, second)
	snap, err := r.Delete([]impl.Tuple{first})
	if err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if snap != 2 {
		t.Fatalf("delete snapshot = %d, want 2", snap)
	}
	current, err := r.TuplesAt(2)
	if err != nil {
		t.Fatalf("TuplesAt(2) failed: %v", err)
	}
	if len(current) != 1 || current[0] != second {
		t.Fatalf("current tuples = %+v, want only %+v", current, second)
	}
	old, err := r.TuplesAt(1)
	if err != nil {
		t.Fatalf("TuplesAt(1) failed: %v", err)
	}
	if len(old) != 2 {
		t.Fatalf("snapshot 1 tuples = %+v, want both original tuples", old)
	}
	if _, err := r.TuplesAt(99); !errors.Is(err, impl.ErrSnapshotNotFound) {
		t.Fatalf("unknown snapshot error = %v, want ErrSnapshotNotFound", err)
	}
	if got := r.Stats().Tuples; got != 1 {
		t.Fatalf("tuple count after delete = %d, want 1", got)
	}
}

func TestDeleteRejectsMissingTupleAtomically(t *testing.T) {
	r := newTupleSnapshot()
	present := tuple("doc:1", "viewer", "user:alice")
	mustWriteTuple(t, r, present)
	_, err := r.Delete([]impl.Tuple{present, tuple("doc:9", "viewer", "user:ghost")})
	if !errors.Is(err, impl.ErrTupleNotFound) {
		t.Fatalf("missing tuple delete error = %v, want ErrTupleNotFound", err)
	}
	if got := r.CurrentSnapshot(); got != 1 {
		t.Fatalf("snapshot after rejected delete = %d, want 1", got)
	}
	tuples, err := r.TuplesAt(1)
	if err != nil || len(tuples) != 1 {
		t.Fatalf("tuples after rejected delete = %+v/%v, want the original tuple", tuples, err)
	}
	if _, err := r.Delete(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty delete error = %v, want ErrInvalidRequest", err)
	}
}

func TestIssueTokenBoundToCurrentSnapshot(t *testing.T) {
	r := newTupleSnapshot()
	mustWriteTuple(t, r, tuple("doc:1", "viewer", "user:alice"))
	token := mustIssueToken(t, r, "scope-a")
	if token.Snapshot != 1 || token.Scope != "scope-a" {
		t.Fatalf("token = %+v, want snapshot 1 and scope-a", token)
	}
	if _, err := r.IssueToken(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank scope error = %v, want ErrInvalidRequest", err)
	}
}

func TestCheckDirectTupleAllowed(t *testing.T) {
	r := newTupleSnapshot()
	mustWriteTuple(t, r, tuple("doc:1", "viewer", "user:alice"))
	token := mustIssueToken(t, r, "scope-a")
	decision, err := r.Check(impl.CheckRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Subject:          "user:alice",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 1,
	})
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !decision.Allowed || decision.Snapshot != 1 {
		t.Fatalf("decision = %+v, want allowed at snapshot 1", decision)
	}
}

func TestCheckMissIsDeniedWithoutError(t *testing.T) {
	r := newTupleSnapshot()
	mustWriteTuple(t, r, tuple("doc:1", "viewer", "user:alice"))
	token := mustIssueToken(t, r, "scope-a")
	decision, err := r.Check(impl.CheckRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Subject:          "user:carol",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 1,
	})
	if err != nil {
		t.Fatalf("Check for a missing subject failed: %v", err)
	}
	if decision.Allowed {
		t.Fatalf("decision = %+v, want a denial", decision)
	}
	if decision.Snapshot != 1 {
		t.Fatalf("denied decision snapshot = %d, want 1", decision.Snapshot)
	}
}

func TestCheckRejectsStaleAndUnknownTokens(t *testing.T) {
	r := newTupleSnapshot()
	mustWriteTuple(t, r, tuple("doc:1", "viewer", "user:alice"))
	oldToken := mustIssueToken(t, r, "scope-a")
	mustWriteTuple(t, r, tuple("doc:1", "viewer", "user:bob"))

	request := impl.CheckRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Subject:          "user:bob",
		Scope:            "scope-a",
		Token:            oldToken,
		RequiredSnapshot: 2,
	}
	if _, err := r.Check(request); !errors.Is(err, impl.ErrTokenStale) {
		t.Fatalf("stale token error = %v, want ErrTokenStale", err)
	}
	request.RequiredSnapshot = 1
	decision, err := r.Check(request)
	if err != nil {
		t.Fatalf("old snapshot check failed: %v", err)
	}
	if decision.Allowed {
		t.Fatalf("decision = %+v, want the new tuple to stay invisible at snapshot 1", decision)
	}
	if decision.Snapshot != 1 {
		t.Fatalf("decision snapshot = %d, want 1", decision.Snapshot)
	}

	unknown := request
	unknown.Token = impl.Token{Snapshot: 99, Scope: "scope-a"}
	if _, err := r.Check(unknown); !errors.Is(err, impl.ErrTokenUnknown) {
		t.Fatalf("unknown token error = %v, want ErrTokenUnknown", err)
	}

	newToken := mustIssueToken(t, r, "scope-a")
	fresh := request
	fresh.Token = newToken
	fresh.RequiredSnapshot = 2
	decision, err = r.Check(fresh)
	if err != nil {
		t.Fatalf("fresh check failed: %v", err)
	}
	if !decision.Allowed || decision.Snapshot != 2 {
		t.Fatalf("fresh decision = %+v, want allowed at snapshot 2", decision)
	}
}

func TestCheckResolvesUsersetExpansion(t *testing.T) {
	r := newTupleSnapshot()
	mustWriteTuple(t, r,
		tuple("doc:1", "viewer", "group:eng#成员"),
		tuple("group:eng", "成员", "user:alice"),
	)
	token := mustIssueToken(t, r, "scope-a")
	decision, err := r.Check(impl.CheckRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Subject:          "user:alice",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 1,
	})
	if err != nil {
		t.Fatalf("userset check failed: %v", err)
	}
	if !decision.Allowed {
		t.Fatalf("decision = %+v, want the group subject to be allowed", decision)
	}
	if decision.Depth != 1 {
		t.Fatalf("decision depth = %d, want 1 userset hop", decision.Depth)
	}
	miss, err := r.Check(impl.CheckRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Subject:          "user:carol",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 1,
	})
	if err != nil {
		t.Fatalf("userset miss check failed: %v", err)
	}
	if miss.Allowed {
		t.Fatalf("decision = %+v, want a denial for a non subject", miss)
	}
}

func TestCheckEnforcesBudgets(t *testing.T) {
	depthLimited := impl.NewRelationshipTupleSnapshot(impl.SnapshotConfig{MaxDepth: 1, MaxTuples: 64})
	mustWriteTuple(t, depthLimited,
		tuple("doc:1", "viewer", "group:g1#成员"),
		tuple("group:g1", "成员", "group:g2#成员"),
		tuple("group:g2", "成员", "user:alice"),
	)
	token := mustIssueToken(t, depthLimited, "scope-a")
	request := impl.CheckRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Subject:          "user:alice",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 1,
	}
	if _, err := depthLimited.Check(request); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("depth budget error = %v, want ErrDepthBudget", err)
	}

	tupleLimited := impl.NewRelationshipTupleSnapshot(impl.SnapshotConfig{MaxDepth: 8, MaxTuples: 1})
	mustWriteTuple(t, tupleLimited,
		tuple("doc:1", "viewer", "group:g1#成员"),
		tuple("group:g1", "成员", "user:alice"),
	)
	token = mustIssueToken(t, tupleLimited, "scope-a")
	request.Token = token
	if _, err := tupleLimited.Check(request); !errors.Is(err, impl.ErrTupleBudget) {
		t.Fatalf("tuple budget error = %v, want ErrTupleBudget", err)
	}
}

func TestCheckDetectsCycle(t *testing.T) {
	r := impl.NewRelationshipTupleSnapshot(impl.SnapshotConfig{MaxDepth: 16, MaxTuples: 128})
	mustWriteTuple(t, r,
		tuple("group:a", "成员", "group:b#成员"),
		tuple("group:b", "成员", "group:a#成员"),
	)
	token := mustIssueToken(t, r, "scope-a")
	_, err := r.Check(impl.CheckRequest{
		Object:           "group:a",
		Relation:         "成员",
		Subject:          "user:carol",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 1,
	})
	if !errors.Is(err, impl.ErrCycle) {
		t.Fatalf("cycle error = %v, want ErrCycle", err)
	}
}

func TestExpandReturnsSortedSubjects(t *testing.T) {
	r := newTupleSnapshot()
	mustWriteTuple(t, r,
		tuple("doc:1", "viewer", "user:carol"),
		tuple("doc:1", "viewer", "user:alice"),
		tuple("doc:1", "viewer", "group:eng#成员"),
		tuple("group:eng", "成员", "user:bob"),
	)
	token := mustIssueToken(t, r, "scope-a")
	subjects, err := r.Expand(impl.ExpandRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 1,
	})
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	want := []string{"user:alice", "user:bob", "user:carol"}
	if len(subjects) != len(want) {
		t.Fatalf("expanded subjects = %+v, want %+v", subjects, want)
	}
	for i := range want {
		if subjects[i] != want[i] {
			t.Fatalf("expanded subjects = %+v, want %+v", subjects, want)
		}
	}
}

func TestExportRestorePreservesSnapshots(t *testing.T) {
	r := newTupleSnapshot()
	mustWriteTuple(t, r,
		tuple("doc:1", "viewer", "user:alice"),
		tuple("doc:1", "viewer", "user:bob"),
	)
	if _, err := r.Delete([]impl.Tuple{tuple("doc:1", "viewer", "user:bob")}); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	token := mustIssueToken(t, r, "scope-a")
	data, err := r.ExportState()
	if err != nil {
		t.Fatalf("ExportState failed: %v", err)
	}
	restored := newTupleSnapshot()
	if err := restored.RestoreState(data); err != nil {
		t.Fatalf("RestoreState failed: %v", err)
	}
	if got := restored.CurrentSnapshot(); got != 2 {
		t.Fatalf("restored snapshot = %d, want 2", got)
	}
	snapshotOne, err := restored.TuplesAt(1)
	if err != nil || len(snapshotOne) != 2 {
		t.Fatalf("restored snapshot 1 = %+v/%v, want two tuples", snapshotOne, err)
	}
	snapshotTwo, err := restored.TuplesAt(2)
	if err != nil || len(snapshotTwo) != 1 {
		t.Fatalf("restored snapshot 2 = %+v/%v, want one tuple", snapshotTwo, err)
	}
	decision, err := restored.Check(impl.CheckRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Subject:          "user:alice",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 2,
	})
	if err != nil || !decision.Allowed || decision.Snapshot != 2 {
		t.Fatalf("restored check = %+v/%v, want allowed at snapshot 2", decision, err)
	}
	if restored.Stats() != r.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), r.Stats())
	}
	if err := restored.RestoreState([]byte("not-a-state")); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("malformed restore error = %v, want ErrBadState", err)
	}
	if got := restored.CurrentSnapshot(); got != 2 {
		t.Fatalf("snapshot after malformed restore = %d, want 2", got)
	}
}

func TestConcurrentChecksPinTokenSnapshot(t *testing.T) {
	r := newTupleSnapshot()
	mustWriteTuple(t, r, tuple("doc:1", "viewer", "user:alice"))
	token := mustIssueToken(t, r, "scope-a")
	mustWriteTuple(t, r, tuple("doc:1", "viewer", "user:bob"))

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	snapshots := make(chan int64, workers)
	allowed := make(chan bool, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := r.Check(impl.CheckRequest{
				Object:           "doc:1",
				Relation:         "viewer",
				Subject:          "user:bob",
				Scope:            "scope-a",
				Token:            token,
				RequiredSnapshot: 1,
			})
			errs <- err
			snapshots <- decision.Snapshot
			allowed <- decision.Allowed
		}()
	}
	wg.Wait()
	close(errs)
	close(snapshots)
	close(allowed)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent check error = %v, want nil", err)
		}
	}
	for snapshot := range snapshots {
		if snapshot != 1 {
			t.Fatalf("concurrent check snapshot = %d, want 1", snapshot)
		}
	}
	for decision := range allowed {
		if decision {
			t.Fatal("concurrent check at snapshot 1 saw a tuple published later")
		}
	}
	if got := r.Stats().Reads; got != workers {
		t.Fatalf("read count = %d, want %d", got, workers)
	}
}

func TestStatsReportsCounters(t *testing.T) {
	r := newTupleSnapshot()
	mustWriteTuple(t, r, tuple("doc:1", "viewer", "user:alice"))
	token := mustIssueToken(t, r, "scope-a")
	if _, err := r.Check(impl.CheckRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Subject:          "user:alice",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 1,
	}); err != nil {
		t.Fatalf("allowed check failed: %v", err)
	}
	if _, err := r.Check(impl.CheckRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Subject:          "user:carol",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 1,
	}); err != nil {
		t.Fatalf("denied check failed: %v", err)
	}
	if _, err := r.Check(impl.CheckRequest{
		Object:           "doc:1",
		Relation:         "viewer",
		Subject:          "user:alice",
		Scope:            "scope-a",
		Token:            token,
		RequiredSnapshot: 2,
	}); !errors.Is(err, impl.ErrTokenStale) {
		t.Fatalf("stale check error = %v, want ErrTokenStale", err)
	}
	stats := r.Stats()
	if stats.Writes != 1 || stats.Tuples != 1 || stats.Snapshot != 1 {
		t.Fatalf("stats = %+v, want one write, one tuple and snapshot 1", stats)
	}
	if stats.Reads != 2 {
		t.Fatalf("read count = %d, want 2 completed decisions", stats.Reads)
	}
	if stats.Rejected != 1 {
		t.Fatalf("rejected count = %d, want 1", stats.Rejected)
	}
}
