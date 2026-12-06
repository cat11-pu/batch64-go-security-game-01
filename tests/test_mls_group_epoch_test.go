package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-safety-auth-18"
)

func newGroup(maxMembers, maxProposals int) *impl.MlsGroupEpoch {
	return impl.NewMlsGroupEpoch(impl.MlsConfig{
		MaxMembers:   maxMembers,
		MaxProposals: maxProposals,
	})
}

func mustFoundGroup(t *testing.T, g *impl.MlsGroupEpoch, memberID string) {
	t.Helper()
	if err := g.JoinFounder(memberID); err != nil {
		t.Fatalf("JoinFounder(%q) failed: %v", memberID, err)
	}
}

func mustProposeAdd(t *testing.T, g *impl.MlsGroupEpoch, proposalID, memberID string) {
	t.Helper()
	if err := g.ProposeAdd(proposalID, memberID); err != nil {
		t.Fatalf("ProposeAdd(%q, %q) failed: %v", proposalID, memberID, err)
	}
}

func mustProposeRemove(t *testing.T, g *impl.MlsGroupEpoch, proposalID, memberID string) {
	t.Helper()
	if err := g.ProposeRemove(proposalID, memberID); err != nil {
		t.Fatalf("ProposeRemove(%q, %q) failed: %v", proposalID, memberID, err)
	}
}

func mustCommitGroup(t *testing.T, g *impl.MlsGroupEpoch, epoch int, commitID string) impl.CommitResult {
	t.Helper()
	result, err := g.Commit(epoch, commitID)
	if err != nil {
		t.Fatalf("Commit(%d, %q) failed: %v", epoch, commitID, err)
	}
	return result
}

func groupStrings(got, want []string) bool {
	if len(got) != len(want) {
		return false
	}
	for i := range got {
		if got[i] != want[i] {
			return false
		}
	}
	return true
}

func TestJoinFounderCreatesEpochZero(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	if epoch := g.Epoch(); epoch != 0 {
		t.Fatalf("epoch = %d, want 0", epoch)
	}
	if members := g.Members(); !groupStrings(members, []string{"alice"}) {
		t.Fatalf("members = %v, want [alice]", members)
	}
	state := g.State()
	if state.Epoch != 0 || !groupStrings(state.Members, []string{"alice"}) || state.Pending != 0 {
		t.Fatalf("state = %+v, want epoch zero with one member", state)
	}
	if state.KeyMaterial == "" {
		t.Fatal("state has empty key material at epoch zero")
	}
	stats := g.Stats()
	if stats.Epoch != 0 || stats.Members != 1 || stats.Pending != 0 || stats.Commits != 0 {
		t.Fatalf("stats = %+v, want one member and no commits", stats)
	}
}

func TestJoinFounderRejectsBlankAndDuplicate(t *testing.T) {
	g := newGroup(0, 0)
	if err := g.JoinFounder(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank founder error = %v, want ErrInvalidRequest", err)
	}
	mustFoundGroup(t, g, "alice")
	if err := g.JoinFounder("bob"); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("second founder error = %v, want ErrGroupExists", err)
	}
	if members := g.Members(); !groupStrings(members, []string{"alice"}) {
		t.Fatalf("members = %v, want [alice]", members)
	}
}

func TestProposalsRequireGroup(t *testing.T) {
	g := newGroup(0, 0)
	if err := g.ProposeAdd("p1", "bob"); !errors.Is(err, impl.ErrGroupNotReady) {
		t.Fatalf("proposal before founder error = %v, want ErrGroupNotReady", err)
	}
	if err := g.ProposeRemove("p1", "alice"); !errors.Is(err, impl.ErrGroupNotReady) {
		t.Fatalf("removal before founder error = %v, want ErrGroupNotReady", err)
	}
	if err := g.CancelProposal("p1"); !errors.Is(err, impl.ErrGroupNotReady) {
		t.Fatalf("cancel before founder error = %v, want ErrGroupNotReady", err)
	}
	if _, err := g.Commit(0, "c1"); !errors.Is(err, impl.ErrGroupNotReady) {
		t.Fatalf("commit before founder error = %v, want ErrGroupNotReady", err)
	}
	if _, err := g.KeyMaterialFor("alice"); !errors.Is(err, impl.ErrGroupNotReady) {
		t.Fatalf("key material before founder error = %v, want ErrGroupNotReady", err)
	}
	if members := g.Members(); len(members) != 0 {
		t.Fatalf("members = %v, want none", members)
	}
}

func TestProposeRejectsBlankAndDuplicateIdentifiers(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	if err := g.ProposeAdd("", "bob"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank proposal identifier error = %v, want ErrInvalidRequest", err)
	}
	if err := g.ProposeAdd("p1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank member error = %v, want ErrInvalidRequest", err)
	}
	if err := g.ProposeRemove("p2", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank removal target error = %v, want ErrInvalidRequest", err)
	}
	mustProposeAdd(t, g, "p1", "bob")
	if err := g.ProposeAdd("p1", "carol"); !errors.Is(err, impl.ErrProposalExists) {
		t.Fatalf("duplicate proposal error = %v, want ErrProposalExists", err)
	}
	if err := g.ProposeRemove("p1", "bob"); !errors.Is(err, impl.ErrProposalExists) {
		t.Fatalf("duplicate identifier across kinds error = %v, want ErrProposalExists", err)
	}
	if pending := g.PendingProposals(); len(pending) != 1 {
		t.Fatalf("pending proposals = %d, want 1", len(pending))
	}
	if err := g.CancelProposal("p1"); err != nil {
		t.Fatalf("CancelProposal failed: %v", err)
	}
	if err := g.CancelProposal("p1"); !errors.Is(err, impl.ErrProposalNotFound) {
		t.Fatalf("second cancel error = %v, want ErrProposalNotFound", err)
	}
}

func TestProposalBudgetCapsPending(t *testing.T) {
	g := newGroup(0, 1)
	mustFoundGroup(t, g, "alice")
	mustProposeAdd(t, g, "p1", "bob")
	if err := g.ProposeAdd("p2", "carol"); !errors.Is(err, impl.ErrProposalBudget) {
		t.Fatalf("over-budget proposal error = %v, want ErrProposalBudget", err)
	}
	if pending := g.PendingProposals(); len(pending) != 1 {
		t.Fatalf("pending proposals = %d, want 1", len(pending))
	}
}

func TestCommitRejectsStaleEpoch(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	mustProposeAdd(t, g, "p1", "bob")
	if _, err := g.Commit(1, "c1"); !errors.Is(err, impl.ErrEpochStale) {
		t.Fatalf("stale commit error = %v, want ErrEpochStale", err)
	}
	if epoch := g.Epoch(); epoch != 0 {
		t.Fatalf("epoch after stale commit = %d, want 0", epoch)
	}
	if members := g.Members(); !groupStrings(members, []string{"alice"}) {
		t.Fatalf("members after stale commit = %v, want [alice]", members)
	}
	if pending := g.PendingProposals(); len(pending) != 1 {
		t.Fatalf("pending after stale commit = %d, want 1", len(pending))
	}
	if stats := g.Stats(); stats.Commits != 0 {
		t.Fatalf("commits = %d, want 0", stats.Commits)
	}
}

func TestCommitAppliesAddAndRemove(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	mustProposeAdd(t, g, "p1", "bob")
	mustProposeAdd(t, g, "p2", "carol")
	first := mustCommitGroup(t, g, 0, "c1")
	if first.Epoch != 1 || !groupStrings(first.Applied, []string{"p1", "p2"}) {
		t.Fatalf("first commit = %+v, want epoch 1 with both proposals", first)
	}
	if !groupStrings(first.Members, []string{"alice", "bob", "carol"}) {
		t.Fatalf("first commit members = %v, want the full roster", first.Members)
	}
	if first.KeyMaterial == "" {
		t.Fatal("first commit has empty key material")
	}
	if pending := g.PendingProposals(); len(pending) != 0 {
		t.Fatalf("pending after commit = %d, want 0", len(pending))
	}
	mustProposeRemove(t, g, "p3", "bob")
	second := mustCommitGroup(t, g, 1, "c2")
	if second.Epoch != 2 || !groupStrings(second.Applied, []string{"p3"}) {
		t.Fatalf("second commit = %+v, want epoch 2 with the removal", second)
	}
	if !groupStrings(second.Members, []string{"alice", "carol"}) {
		t.Fatalf("second commit members = %v, want [alice carol]", second.Members)
	}
	stats := g.Stats()
	if stats.Epoch != 2 || stats.Members != 2 || stats.Pending != 0 || stats.Commits != 2 {
		t.Fatalf("stats = %+v, want two commits and two members", stats)
	}
}

func TestCommitRejectsEmptyProposalSet(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	if _, err := g.Commit(0, "c1"); !errors.Is(err, impl.ErrNoProposals) {
		t.Fatalf("empty commit error = %v, want ErrNoProposals", err)
	}
	if epoch := g.Epoch(); epoch != 0 {
		t.Fatalf("epoch after empty commit = %d, want 0", epoch)
	}
	if stats := g.Stats(); stats.Commits != 0 {
		t.Fatalf("commits = %d, want 0", stats.Commits)
	}
}

func TestCommitRejectsMemberLimitAtomically(t *testing.T) {
	g := newGroup(2, 0)
	mustFoundGroup(t, g, "alice")
	mustProposeAdd(t, g, "p1", "bob")
	mustProposeAdd(t, g, "p2", "carol")
	if _, err := g.Commit(0, "c1"); !errors.Is(err, impl.ErrMemberLimit) {
		t.Fatalf("over-limit commit error = %v, want ErrMemberLimit", err)
	}
	if epoch := g.Epoch(); epoch != 0 {
		t.Fatalf("epoch after rejected commit = %d, want 0", epoch)
	}
	if members := g.Members(); !groupStrings(members, []string{"alice"}) {
		t.Fatalf("members after rejected commit = %v, want [alice]", members)
	}
	if pending := g.PendingProposals(); len(pending) != 2 {
		t.Fatalf("pending after rejected commit = %d, want 2", len(pending))
	}
	if stats := g.Stats(); stats.Commits != 0 {
		t.Fatalf("commits = %d, want 0", stats.Commits)
	}
}

func TestCommitRejectsLastMemberRemoval(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	mustProposeRemove(t, g, "p1", "alice")
	if _, err := g.Commit(0, "c1"); !errors.Is(err, impl.ErrLastMember) {
		t.Fatalf("last member removal error = %v, want ErrLastMember", err)
	}
	if epoch := g.Epoch(); epoch != 0 {
		t.Fatalf("epoch = %d, want 0", epoch)
	}
	if members := g.Members(); !groupStrings(members, []string{"alice"}) {
		t.Fatalf("members = %v, want [alice]", members)
	}
	if pending := g.PendingProposals(); len(pending) != 1 {
		t.Fatalf("pending = %d, want 1", len(pending))
	}
}

func TestCancelProposalRemovesPending(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	mustProposeAdd(t, g, "p1", "bob")
	if pending := g.PendingProposals(); len(pending) != 1 {
		t.Fatalf("pending = %d, want 1", len(pending))
	}
	if err := g.CancelProposal("p1"); err != nil {
		t.Fatalf("CancelProposal failed: %v", err)
	}
	if pending := g.PendingProposals(); len(pending) != 0 {
		t.Fatalf("pending after cancel = %d, want 0", len(pending))
	}
	if _, err := g.Commit(0, "c1"); !errors.Is(err, impl.ErrNoProposals) {
		t.Fatalf("commit after cancel error = %v, want ErrNoProposals", err)
	}
}

func TestKeyMaterialSharedAmongMembers(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	initial, err := g.KeyMaterialFor("alice")
	if err != nil {
		t.Fatalf("KeyMaterialFor(alice) failed: %v", err)
	}
	if initial == "" {
		t.Fatal("initial key material is empty")
	}
	mustProposeAdd(t, g, "p1", "bob")
	mustCommitGroup(t, g, 0, "c1")
	aliceMaterial, err := g.KeyMaterialFor("alice")
	if err != nil {
		t.Fatalf("KeyMaterialFor(alice) after commit failed: %v", err)
	}
	bobMaterial, err := g.KeyMaterialFor("bob")
	if err != nil {
		t.Fatalf("KeyMaterialFor(bob) failed: %v", err)
	}
	if aliceMaterial != bobMaterial {
		t.Fatalf("member materials differ: %q vs %q", aliceMaterial, bobMaterial)
	}
	if aliceMaterial == initial {
		t.Fatal("key material did not change with the epoch")
	}
	if state := g.State(); state.KeyMaterial != aliceMaterial {
		t.Fatalf("state material = %q, want %q", state.KeyMaterial, aliceMaterial)
	}
	if _, err := g.KeyMaterialFor("ghost"); !errors.Is(err, impl.ErrMemberNotFound) {
		t.Fatalf("unknown member material error = %v, want ErrMemberNotFound", err)
	}
}

func TestStatsTracksCommits(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	mustProposeAdd(t, g, "p1", "bob")
	mustCommitGroup(t, g, 0, "c1")
	mustProposeAdd(t, g, "p2", "carol")
	mustCommitGroup(t, g, 1, "c2")
	stats := g.Stats()
	if stats.Epoch != 2 || stats.Members != 3 || stats.Pending != 0 || stats.Commits != 2 {
		t.Fatalf("stats = %+v, want epoch 2 with three members and two commits", stats)
	}
	mustProposeAdd(t, g, "p3", "dave")
	if stats := g.Stats(); stats.Pending != 1 {
		t.Fatalf("pending = %d, want 1", stats.Pending)
	}
}

func TestSnapshotRestorePreservesGroup(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	mustProposeAdd(t, g, "p1", "bob")
	mustCommitGroup(t, g, 0, "c1")
	mustProposeRemove(t, g, "p2", "bob")
	mustCommitGroup(t, g, 1, "c2")
	mustProposeAdd(t, g, "p3", "carol")
	material, err := g.KeyMaterialFor("alice")
	if err != nil {
		t.Fatalf("KeyMaterialFor failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGroup(5, 5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want receiver config", restored.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if members := restored.Members(); !groupStrings(members, []string{"alice"}) {
		t.Fatalf("restored members = %v, want [alice]", members)
	}
	restoredMaterial, err := restored.KeyMaterialFor("alice")
	if err != nil || restoredMaterial != material {
		t.Fatalf("restored material = %q/%v, want %q", restoredMaterial, err, material)
	}
	if pending := restored.PendingProposals(); len(pending) != 1 || pending[0].ID != "p3" {
		t.Fatalf("restored pending = %+v, want proposal p3", pending)
	}
	next := mustCommitGroup(t, restored, 2, "c3")
	if next.Epoch != 3 || !groupStrings(next.Members, []string{"alice", "carol"}) {
		t.Fatalf("commit after restore = %+v, want epoch 3 with carol", next)
	}
	if next.KeyMaterial == material {
		t.Fatal("key material did not advance after the restored commit")
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	g := newGroup(0, 0)
	mustFoundGroup(t, g, "alice")
	mustProposeAdd(t, g, "p1", "bob")
	mustCommitGroup(t, g, 0, "c1")
	before := g.Stats()
	if err := g.Restore([]byte("not-a-group-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if members := g.Members(); !groupStrings(members, []string{"alice", "bob"}) {
		t.Fatalf("members after rejected restore = %v, want [alice bob]", members)
	}
	if _, err := g.Commit(1, "c2"); !errors.Is(err, impl.ErrNoProposals) {
		t.Fatalf("commit after rejected restore error = %v, want ErrNoProposals", err)
	}
}
