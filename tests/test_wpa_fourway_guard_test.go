package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-net-01"
)

func newGuard() *impl.WpaFourwayGuard {
	return impl.NewWpaFourwayGuard()
}

func mustStart(t *testing.T, g *impl.WpaFourwayGuard, nonce string, replay uint64) {
	t.Helper()
	if err := g.Start(nonce, replay); err != nil {
		t.Fatalf("Start(%q, %d) = %v, want nil", nonce, replay, err)
	}
}

func mustSecond(t *testing.T, g *impl.WpaFourwayGuard, nonce string, replay uint64) {
	t.Helper()
	if err := g.AcceptSupplicantNonce(nonce, replay); err != nil {
		t.Fatalf("AcceptSupplicantNonce(%q, %d) = %v, want nil", nonce, replay, err)
	}
}

func mustInstall(t *testing.T, g *impl.WpaFourwayGuard, material string, replay uint64) impl.InstallOutcome {
	t.Helper()
	outcome, err := g.InstallPairwise(material, replay)
	if err != nil {
		t.Fatalf("InstallPairwise(%q, %d) = %v, want nil", material, replay, err)
	}
	return outcome
}

func TestStartValidatesNonceAndCounter(t *testing.T) {
	g := newGuard()
	if err := g.Start("", 5); !errors.Is(err, impl.ErrInvalidMessage) {
		t.Fatalf("blank nonce error = %v, want ErrInvalidMessage", err)
	}
	if err := g.Start("   ", 5); !errors.Is(err, impl.ErrInvalidMessage) {
		t.Fatalf("space nonce error = %v, want ErrInvalidMessage", err)
	}
	if err := g.Start("anonce-1", 0); !errors.Is(err, impl.ErrReplayCounter) {
		t.Fatalf("zero counter error = %v, want ErrReplayCounter", err)
	}
	if state := g.State(); state != impl.StateIdle {
		t.Fatalf("state = %v, want StateIdle", state)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.Dropped != 3 {
		t.Fatalf("stats = %+v, want zero accepted and three dropped", stats)
	}
}

func TestStartAdvancesToFirstSecond(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 7)
	if state := g.State(); state != impl.StateFirstSecond {
		t.Fatalf("state = %v, want StateFirstSecond", state)
	}
	if got := g.LastReplay(); got != 7 {
		t.Fatalf("last replay = %d, want 7", got)
	}
	if stats := g.Stats(); stats.Accepted != 1 || stats.Dropped != 0 {
		t.Fatalf("stats = %+v, want one accepted and zero dropped", stats)
	}
}

func TestOutOfOrderStepsRejected(t *testing.T) {
	g := newGuard()
	if _, err := g.InstallPairwise("ptk", 1); !errors.Is(err, impl.ErrUnexpectedStep) {
		t.Fatalf("install before second error = %v, want ErrUnexpectedStep", err)
	}
	if err := g.Complete(2); !errors.Is(err, impl.ErrUnexpectedStep) {
		t.Fatalf("complete before install error = %v, want ErrUnexpectedStep", err)
	}
	if state := g.State(); state != impl.StateIdle {
		t.Fatalf("state = %v, want StateIdle", state)
	}
	if count := g.InstallCount(); count != 0 {
		t.Fatalf("install count = %d, want 0", count)
	}
	if got := g.Dropped(); got != 2 {
		t.Fatalf("dropped = %d, want 2", got)
	}
}

func TestSupplicantNonceValidation(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	if err := g.AcceptSupplicantNonce(" ", 6); !errors.Is(err, impl.ErrInvalidMessage) {
		t.Fatalf("blank supplicant nonce error = %v, want ErrInvalidMessage", err)
	}
	if state := g.State(); state != impl.StateFirstSecond {
		t.Fatalf("state = %v, want StateFirstSecond", state)
	}
	if got := g.LastReplay(); got != 5 {
		t.Fatalf("last replay = %d, want 5", got)
	}
	if got := g.Dropped(); got != 1 {
		t.Fatalf("dropped = %d, want 1", got)
	}
}

func TestSupplicantNonceAdvancesToThirdFourth(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	mustSecond(t, g, "snonce-1", 6)
	if state := g.State(); state != impl.StateThirdFourth {
		t.Fatalf("state = %v, want StateThirdFourth", state)
	}
	if got := g.LastReplay(); got != 6 {
		t.Fatalf("last replay = %d, want 6", got)
	}
	if stats := g.Stats(); stats.Accepted != 2 {
		t.Fatalf("accepted = %d, want 2", stats.Accepted)
	}
}

func TestReplayCounterMustIncrease(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	if err := g.AcceptSupplicantNonce("snonce-1", 5); !errors.Is(err, impl.ErrReplayCounter) {
		t.Fatalf("equal counter error = %v, want ErrReplayCounter", err)
	}
	if err := g.AcceptSupplicantNonce("snonce-1", 4); !errors.Is(err, impl.ErrReplayCounter) {
		t.Fatalf("lower counter error = %v, want ErrReplayCounter", err)
	}
	if state := g.State(); state != impl.StateFirstSecond {
		t.Fatalf("state = %v, want StateFirstSecond", state)
	}
	if got := g.LastReplay(); got != 5 {
		t.Fatalf("last replay = %d, want 5", got)
	}
	if got := g.Dropped(); got != 2 {
		t.Fatalf("dropped = %d, want 2", got)
	}
}

func TestInstallRequiresKeyMaterial(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	mustSecond(t, g, "snonce-1", 6)
	if _, err := g.InstallPairwise("  ", 7); !errors.Is(err, impl.ErrInvalidMessage) {
		t.Fatalf("blank key material error = %v, want ErrInvalidMessage", err)
	}
	if state := g.State(); state != impl.StateThirdFourth {
		t.Fatalf("state = %v, want StateThirdFourth", state)
	}
	if g.PairwiseInstalled() {
		t.Fatal("pairwise key installed without key material")
	}
	if count := g.InstallCount(); count != 0 {
		t.Fatalf("install count = %d, want 0", count)
	}
}

func TestInstallPairwiseRepliesFourth(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	mustSecond(t, g, "snonce-1", 6)
	outcome := mustInstall(t, g, "ptk-material", 7)
	if outcome.ResponseStep != 4 || !outcome.PairwiseInstalled || outcome.Repeated {
		t.Fatalf("outcome = %+v, want step 4, installed, not repeated", outcome)
	}
	if state := g.State(); state != impl.StatePairwiseInstalled {
		t.Fatalf("state = %v, want StatePairwiseInstalled", state)
	}
	if !g.PairwiseInstalled() {
		t.Fatal("pairwise key not installed")
	}
	if count := g.InstallCount(); count != 1 {
		t.Fatalf("install count = %d, want 1", count)
	}
	if got := g.LastReplay(); got != 7 {
		t.Fatalf("last replay = %d, want 7", got)
	}
	if stats := g.Stats(); stats.Installations != 1 {
		t.Fatalf("installations = %d, want 1", stats.Installations)
	}
}

func TestCompleteRequiresPairwiseKey(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	mustSecond(t, g, "snonce-1", 6)
	if err := g.Complete(7); !errors.Is(err, impl.ErrUnexpectedStep) {
		t.Fatalf("complete before install error = %v, want ErrUnexpectedStep", err)
	}
	mustInstall(t, g, "ptk-material", 7)
	if err := g.Complete(8); err != nil {
		t.Fatalf("Complete(8) = %v, want nil", err)
	}
	if state := g.State(); state != impl.StateCompleted {
		t.Fatalf("state = %v, want StateCompleted", state)
	}
	if got := g.LastReplay(); got != 8 {
		t.Fatalf("last replay = %d, want 8", got)
	}
}

func TestCompleteAdvancesAndChecksCounter(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	mustSecond(t, g, "snonce-1", 6)
	mustInstall(t, g, "ptk-material", 7)
	if err := g.Complete(7); !errors.Is(err, impl.ErrReplayCounter) {
		t.Fatalf("equal counter error = %v, want ErrReplayCounter", err)
	}
	if err := g.Complete(6); !errors.Is(err, impl.ErrReplayCounter) {
		t.Fatalf("lower counter error = %v, want ErrReplayCounter", err)
	}
	if state := g.State(); state != impl.StatePairwiseInstalled {
		t.Fatalf("state = %v, want StatePairwiseInstalled", state)
	}
	if err := g.Complete(9); err != nil {
		t.Fatalf("Complete(9) = %v, want nil", err)
	}
	if state := g.State(); state != impl.StateCompleted {
		t.Fatalf("state = %v, want StateCompleted", state)
	}
}

func TestGroupKeyRequiresPairwiseInstall(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	mustSecond(t, g, "snonce-1", 6)
	if err := g.InstallGroupKey("gtk-material"); !errors.Is(err, impl.ErrUnexpectedStep) {
		t.Fatalf("early group key error = %v, want ErrUnexpectedStep", err)
	}
	mustInstall(t, g, "ptk-material", 7)
	if err := g.InstallGroupKey("gtk-material"); err != nil {
		t.Fatalf("InstallGroupKey = %v, want nil", err)
	}
	if !g.GroupKeyInstalled() {
		t.Fatal("group key not installed")
	}
	if count := g.InstallCount(); count != 1 {
		t.Fatalf("pairwise install count = %d, want 1", count)
	}
	if stats := g.Stats(); stats.GroupInstalls != 1 || stats.Installations != 1 {
		t.Fatalf("stats = %+v, want one pairwise and one group install", stats)
	}
	if err := g.InstallGroupKey(" "); !errors.Is(err, impl.ErrGroupKeyRejected) {
		t.Fatalf("blank group key error = %v, want ErrGroupKeyRejected", err)
	}
}

func TestResetClearsHandshake(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	mustSecond(t, g, "snonce-1", 6)
	mustInstall(t, g, "ptk-material", 7)
	if err := g.InstallGroupKey("gtk-material"); err != nil {
		t.Fatalf("InstallGroupKey = %v, want nil", err)
	}
	if err := g.Complete(8); err != nil {
		t.Fatalf("Complete = %v, want nil", err)
	}
	g.Reset()
	if state := g.State(); state != impl.StateIdle {
		t.Fatalf("state after reset = %v, want StateIdle", state)
	}
	if g.PairwiseInstalled() || g.GroupKeyInstalled() {
		t.Fatal("keys survived reset")
	}
	if count := g.InstallCount(); count != 0 {
		t.Fatalf("install count after reset = %d, want 0", count)
	}
	if got := g.LastReplay(); got != 0 {
		t.Fatalf("last replay after reset = %d, want 0", got)
	}
	if stats := g.Stats(); stats != (impl.FourwayStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", stats)
	}
	mustStart(t, g, "anonce-2", 20)
	if state := g.State(); state != impl.StateFirstSecond {
		t.Fatalf("state after new start = %v, want StateFirstSecond", state)
	}
}

func TestSnapshotRestorePreservesHandshake(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	mustSecond(t, g, "snonce-1", 6)
	mustInstall(t, g, "ptk-material", 7)
	if err := g.InstallGroupKey("gtk-material"); err != nil {
		t.Fatalf("InstallGroupKey = %v, want nil", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot = %v, want nil", err)
	}
	restored := newGuard()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore = %v, want nil", err)
	}
	if state := restored.State(); state != impl.StatePairwiseInstalled {
		t.Fatalf("state = %v, want StatePairwiseInstalled", state)
	}
	if !restored.PairwiseInstalled() || !restored.GroupKeyInstalled() {
		t.Fatal("restored guard lost an installed key")
	}
	if got := restored.LastReplay(); got != 7 {
		t.Fatalf("last replay = %d, want 7", got)
	}
	if count := restored.InstallCount(); count != 1 {
		t.Fatalf("install count = %d, want 1", count)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if err := restored.Complete(8); err != nil {
		t.Fatalf("Complete after restore = %v, want nil", err)
	}
	if state := restored.State(); state != impl.StateCompleted {
		t.Fatalf("state = %v, want StateCompleted", state)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	mustSecond(t, g, "snonce-1", 6)
	mustInstall(t, g, "ptk-material", 7)
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if state := g.State(); state != impl.StatePairwiseInstalled {
		t.Fatalf("state after bad restore = %v, want StatePairwiseInstalled", state)
	}
	if !g.PairwiseInstalled() {
		t.Fatal("bad restore dropped the installed pairwise key")
	}
	if err := g.Complete(8); err != nil {
		t.Fatalf("Complete after bad restore = %v, want nil", err)
	}
}

func TestConcurrentInstallInstallsOnce(t *testing.T) {
	g := newGuard()
	mustStart(t, g, "anonce-1", 5)
	mustSecond(t, g, "snonce-1", 6)

	const workers = 32
	type result struct {
		outcome impl.InstallOutcome
		err     error
	}
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			outcome, err := g.InstallPairwise("ptk-material", 7)
			results <- result{outcome: outcome, err: err}
		}()
	}
	wg.Wait()
	close(results)

	success := 0
	for res := range results {
		if res.err == nil {
			success++
			if res.outcome.ResponseStep != 4 || !res.outcome.PairwiseInstalled {
				t.Fatalf("successful outcome = %+v, want step 4 and installed", res.outcome)
			}
			continue
		}
		if !errors.Is(res.err, impl.ErrReplayCounter) {
			t.Fatalf("losing install error = %v, want ErrReplayCounter", res.err)
		}
	}
	if success != 1 {
		t.Fatalf("successful installs = %d, want 1", success)
	}
	if count := g.InstallCount(); count != 1 {
		t.Fatalf("install count = %d, want 1", count)
	}
	stats := g.Stats()
	if stats.Installations != 1 || stats.Dropped != workers-1 {
		t.Fatalf("stats = %+v, want one install and %d dropped", stats, workers-1)
	}
}
