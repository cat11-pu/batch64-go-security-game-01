package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-sys-07"
)

func newOomBudget(maxGroups int) *impl.OomProtectionBudget {
	return impl.NewOomProtectionBudget(impl.OomConfig{MaxGroups: maxGroups})
}

func mustOomGroup(t *testing.T, b *impl.OomProtectionBudget, groupID, parentID string, hardLimit int64) {
	t.Helper()
	if err := b.CreateGroup(groupID, parentID, hardLimit); err != nil {
		t.Fatalf("CreateGroup(%q, %q, %d) failed: %v", groupID, parentID, hardLimit, err)
	}
}

func mustOomProtection(t *testing.T, b *impl.OomProtectionBudget, groupID string, floor int64) {
	t.Helper()
	if err := b.GrantProtection(groupID, floor, true); err != nil {
		t.Fatalf("GrantProtection(%q, %d) failed: %v", groupID, floor, err)
	}
}

func mustOomCharge(t *testing.T, b *impl.OomProtectionBudget, groupID string, bytes int64) {
	t.Helper()
	if err := b.ChargeUsage(groupID, bytes); err != nil {
		t.Fatalf("ChargeUsage(%q, %d) failed: %v", groupID, bytes, err)
	}
}

func TestCreateGroupValidatesIdentifiersAndParent(t *testing.T) {
	b := newOomBudget(2)
	if err := b.CreateGroup(" ", "", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank group error = %v, want ErrInvalidRequest", err)
	}
	if err := b.CreateGroup("g", "missing", 100); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrGroupNotFound", err)
	}
	if err := b.CreateGroup("g", "", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero hard limit error = %v, want ErrInvalidRequest", err)
	}
	mustOomGroup(t, b, "g", "", 100)
	if err := b.CreateGroup("g", "", 100); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate group error = %v, want ErrGroupExists", err)
	}
	mustOomGroup(t, b, "other", "", 100)
	if err := b.CreateGroup("third", "", 100); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("group budget error = %v, want ErrQuotaExceeded", err)
	}
}

func TestCreateGroupHonoursParentHardQuota(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "parent", "", 1000)
	mustOomGroup(t, b, "a", "parent", 600)
	if err := b.CreateGroup("b", "parent", 500); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("over-quota child error = %v, want ErrQuotaExceeded", err)
	}
	mustOomGroup(t, b, "b", "parent", 400)
	if err := b.CreateGroup("a-1", "a", 601); !errors.Is(err, impl.ErrQuotaExceeded) {
		t.Fatalf("grandchild over parent hard limit error = %v, want ErrQuotaExceeded", err)
	}
	mustOomGroup(t, b, "a-1", "a", 600)
	status, ok := b.GroupStatus("a-1")
	if !ok || status.ParentID != "a" || status.HardLimit != 600 {
		t.Fatalf("grandchild status = %+v/%v, want parent a and hard limit 600", status, ok)
	}
}

func TestGrantProtectionRequiresPrivilegeAndBounds(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "g", "", 1000)
	if err := b.GrantProtection("g", 100, false); !errors.Is(err, impl.ErrNotPrivileged) {
		t.Fatalf("unprivileged grant error = %v, want ErrNotPrivileged", err)
	}
	if err := b.GrantProtection("g", 0, true); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero floor error = %v, want ErrInvalidRequest", err)
	}
	if err := b.GrantProtection("missing", 100, true); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown group error = %v, want ErrGroupNotFound", err)
	}
	if err := b.GrantProtection("g", 1001, true); !errors.Is(err, impl.ErrProtectionQuota) {
		t.Fatalf("floor over hard limit error = %v, want ErrProtectionQuota", err)
	}
	mustOomProtection(t, b, "g", 500)
	status, ok := b.GroupStatus("g")
	if !ok || !status.Protected || status.ProtectionFloor != 500 {
		t.Fatalf("protected status = %+v/%v, want floor 500", status, ok)
	}
}

func TestRevokeProtectionReleasesQuota(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "parent", "", 1000)
	mustOomGroup(t, b, "a", "parent", 400)
	mustOomGroup(t, b, "b", "parent", 400)
	mustOomProtection(t, b, "parent", 900)
	mustOomProtection(t, b, "a", 400)
	mustOomProtection(t, b, "b", 400)
	if err := b.GrantProtection("parent", 700, true); !errors.Is(err, impl.ErrProtectionQuota) {
		t.Fatalf("shrink below children error = %v, want ErrProtectionQuota", err)
	}
	if err := b.RevokeProtection("a"); err != nil {
		t.Fatalf("RevokeProtection(a) failed: %v", err)
	}
	if err := b.GrantProtection("parent", 700, true); err != nil {
		t.Fatalf("shrink after revoke failed: %v", err)
	}
	if err := b.RevokeProtection("a"); err != nil {
		t.Fatalf("second RevokeProtection(a) failed: %v", err)
	}
	status, ok := b.GroupStatus("a")
	if !ok || status.Protected || status.ProtectionFloor != 0 {
		t.Fatalf("revoked status = %+v/%v, want no protection", status, ok)
	}
}

func TestChargeUsageFailsAtHardLimit(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "g", "", 100)
	if err := b.ChargeUsage("g", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero charge error = %v, want ErrInvalidRequest", err)
	}
	mustOomCharge(t, b, "g", 60)
	if err := b.ChargeUsage("g", 50); !errors.Is(err, impl.ErrHardLimit) {
		t.Fatalf("over-limit charge error = %v, want ErrHardLimit", err)
	}
	status, ok := b.GroupStatus("g")
	if !ok || status.Usage != 60 || status.AllocationFailures != 1 {
		t.Fatalf("status after failed charge = %+v/%v, want usage 60 and one failure", status, ok)
	}
	mustOomCharge(t, b, "g", 40)
	if err := b.ChargeUsage("g", 1); !errors.Is(err, impl.ErrHardLimit) {
		t.Fatalf("charge at limit error = %v, want ErrHardLimit", err)
	}
	status, _ = b.GroupStatus("g")
	if status.Usage != 100 || status.AllocationFailures != 2 {
		t.Fatalf("final status = %+v, want usage 100 and two failures", status)
	}
}

func TestReleaseUsageRejectsOverRelease(t *testing.T) {
	b := newOomBudget(8)
	if err := b.ReleaseUsage("missing", 10); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown release error = %v, want ErrGroupNotFound", err)
	}
	mustOomGroup(t, b, "g", "", 100)
	mustOomCharge(t, b, "g", 50)
	if err := b.ReleaseUsage("g", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero release error = %v, want ErrInvalidRequest", err)
	}
	if err := b.ReleaseUsage("g", 51); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("over release error = %v, want ErrInvalidRequest", err)
	}
	if err := b.ReleaseUsage("g", 50); err != nil {
		t.Fatalf("exact release failed: %v", err)
	}
	status, _ := b.GroupStatus("g")
	if status.Usage != 0 {
		t.Fatalf("usage after release = %d, want 0", status.Usage)
	}
}

func TestRecordSwapReportsGroupUsage(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "g", "", 100)
	if err := b.RecordSwap("g", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative swap error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RecordSwap("missing", 10); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown swap group error = %v, want ErrGroupNotFound", err)
	}
	if err := b.RecordSwap("g", 4096); err != nil {
		t.Fatalf("RecordSwap failed: %v", err)
	}
	status, _ := b.GroupStatus("g")
	if status.SwapUsage != 4096 {
		t.Fatalf("swap usage = %d, want 4096", status.SwapUsage)
	}
}

func TestSelectVictimSubtractsProtectionFloor(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "a", "", 500)
	mustOomGroup(t, b, "b", "", 500)
	mustOomCharge(t, b, "a", 80)
	mustOomCharge(t, b, "b", 100)
	mustOomProtection(t, b, "b", 60)
	if err := b.SetPressure(1); err != nil {
		t.Fatalf("SetPressure failed: %v", err)
	}
	victim, err := b.SelectVictim()
	if err != nil {
		t.Fatalf("SelectVictim failed: %v", err)
	}
	if victim.GroupID != "a" || victim.Score != 80 || victim.Usage != 80 {
		t.Fatalf("victim = %+v, want group a with score 80", victim)
	}
	statusA, _ := b.GroupStatus("a")
	statusB, _ := b.GroupStatus("b")
	if !statusA.Terminated || statusB.Terminated {
		t.Fatalf("termination flags = a:%v b:%v, want only a terminated", statusA.Terminated, statusB.Terminated)
	}
}

func TestSelectVictimDeterministicTieBreak(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "g-b", "", 100)
	mustOomGroup(t, b, "g-a", "", 100)
	mustOomCharge(t, b, "g-b", 50)
	mustOomCharge(t, b, "g-a", 50)
	if err := b.SetPressure(1); err != nil {
		t.Fatalf("SetPressure failed: %v", err)
	}
	first, err := b.SelectVictim()
	if err != nil {
		t.Fatalf("first SelectVictim failed: %v", err)
	}
	second, err := b.SelectVictim()
	if err != nil {
		t.Fatalf("second SelectVictim failed: %v", err)
	}
	if first.GroupID != "g-a" || second.GroupID != "g-b" {
		t.Fatalf("victim order = %q then %q, want g-a then g-b", first.GroupID, second.GroupID)
	}
	if _, err := b.SelectVictim(); !errors.Is(err, impl.ErrNoVictim) {
		t.Fatalf("third SelectVictim error = %v, want ErrNoVictim", err)
	}
}

func TestSelectVictimRequiresPressureAndExcess(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "g", "", 100)
	mustOomCharge(t, b, "g", 10)
	mustOomProtection(t, b, "g", 10)
	if _, err := b.SelectVictim(); !errors.Is(err, impl.ErrNoPressure) {
		t.Fatalf("selection without pressure error = %v, want ErrNoPressure", err)
	}
	if err := b.SetPressure(1); err != nil {
		t.Fatalf("SetPressure failed: %v", err)
	}
	if _, err := b.SelectVictim(); !errors.Is(err, impl.ErrNoVictim) {
		t.Fatalf("selection without excess error = %v, want ErrNoVictim", err)
	}
	mustOomCharge(t, b, "g", 5)
	victim, err := b.SelectVictim()
	if err != nil || victim.GroupID != "g" || victim.Score != 5 {
		t.Fatalf("victim = %+v/%v, want group g with score 5", victim, err)
	}
}

func TestTerminatedGroupRejectsOperations(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "g", "", 100)
	mustOomCharge(t, b, "g", 60)
	if err := b.SetPressure(1); err != nil {
		t.Fatalf("SetPressure failed: %v", err)
	}
	if _, err := b.SelectVictim(); err != nil {
		t.Fatalf("SelectVictim failed: %v", err)
	}
	if err := b.ChargeUsage("g", 1); !errors.Is(err, impl.ErrGroupTerminated) {
		t.Fatalf("charge on terminated error = %v, want ErrGroupTerminated", err)
	}
	if err := b.ReleaseUsage("g", 1); !errors.Is(err, impl.ErrGroupTerminated) {
		t.Fatalf("release on terminated error = %v, want ErrGroupTerminated", err)
	}
	if err := b.GrantProtection("g", 10, true); !errors.Is(err, impl.ErrGroupTerminated) {
		t.Fatalf("grant on terminated error = %v, want ErrGroupTerminated", err)
	}
	if err := b.RevokeProtection("g"); !errors.Is(err, impl.ErrGroupTerminated) {
		t.Fatalf("revoke on terminated error = %v, want ErrGroupTerminated", err)
	}
	status, ok := b.GroupStatus("g")
	if !ok || !status.Terminated || status.Usage != 0 {
		t.Fatalf("terminated status = %+v/%v, want terminated with zero usage", status, ok)
	}
	stats := b.Stats()
	if stats.Terminated != 1 || stats.Kills != 1 {
		t.Fatalf("stats = %+v, want one terminated group and one kill", stats)
	}
}

func TestConcurrentChargeRespectsHardLimit(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "g", "", 1000)
	const workers = 64
	const perCharge = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- b.ChargeUsage("g", perCharge)
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	hardLimited := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrHardLimit):
			hardLimited++
		default:
			t.Fatalf("unexpected charge error = %v", err)
		}
	}
	status, _ := b.GroupStatus("g")
	if accepted == 0 || hardLimited == 0 {
		t.Fatalf("accepted = %d, hard limited = %d, want both non-zero", accepted, hardLimited)
	}
	if int64(accepted*perCharge) != status.Usage {
		t.Fatalf("usage = %d, want %d", status.Usage, accepted*perCharge)
	}
	if accepted+hardLimited != workers {
		t.Fatalf("accepted+hardLimited = %d, want %d", accepted+hardLimited, workers)
	}
	if status.AllocationFailures != hardLimited {
		t.Fatalf("failures = %d, want %d", status.AllocationFailures, hardLimited)
	}
}

func TestStatsReportsBudgetOccupancy(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "parent", "", 1000)
	mustOomGroup(t, b, "child", "parent", 500)
	mustOomProtection(t, b, "parent", 600)
	mustOomCharge(t, b, "parent", 100)
	mustOomCharge(t, b, "child", 200)
	if err := b.RecordSwap("parent", 512); err != nil {
		t.Fatalf("RecordSwap failed: %v", err)
	}
	if err := b.ChargeUsage("child", 400); !errors.Is(err, impl.ErrHardLimit) {
		t.Fatalf("over-limit charge error = %v, want ErrHardLimit", err)
	}
	stats := b.Stats()
	if stats.Groups != 2 || stats.Protected != 1 || stats.Terminated != 0 {
		t.Fatalf("group stats = %+v, want two groups and one protected", stats)
	}
	if stats.UsageBytes != 300 || stats.AllocationFailures != 1 || stats.Kills != 0 {
		t.Fatalf("usage stats = %+v, want 300 bytes, one failure and no kill", stats)
	}
}

func TestSnapshotRestorePreservesBudgetState(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "parent", "", 1000)
	mustOomGroup(t, b, "child", "parent", 500)
	mustOomProtection(t, b, "parent", 250)
	mustOomProtection(t, b, "child", 200)
	mustOomCharge(t, b, "parent", 800)
	mustOomCharge(t, b, "child", 400)
	if err := b.RecordSwap("child", 128); err != nil {
		t.Fatalf("RecordSwap failed: %v", err)
	}
	if err := b.SetPressure(2); err != nil {
		t.Fatalf("SetPressure failed: %v", err)
	}
	if victim, err := b.SelectVictim(); err != nil || victim.GroupID != "parent" {
		t.Fatalf("victim = %+v/%v, want parent", victim, err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newOomBudget(8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != b.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), b.Stats())
	}
	parent, ok := restored.GroupStatus("parent")
	if !ok || !parent.Terminated || parent.Usage != 0 {
		t.Fatalf("restored parent = %+v/%v, want terminated with zero usage", parent, ok)
	}
	child, ok := restored.GroupStatus("child")
	if !ok || child.ProtectionFloor != 200 || child.Usage != 400 || child.SwapUsage != 128 {
		t.Fatalf("restored child = %+v/%v, want floor 200, usage 400 and swap 128", child, ok)
	}
	victim, err := restored.SelectVictim()
	if err != nil || victim.GroupID != "child" || victim.Score != 200 {
		t.Fatalf("restored victim = %+v/%v, want child with score 200", victim, err)
	}
	stats := restored.Stats()
	if stats.Kills != 2 || stats.Terminated != 2 {
		t.Fatalf("restored stats after selection = %+v, want two kills and two terminated groups", stats)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	b := newOomBudget(8)
	mustOomGroup(t, b, "g", "", 100)
	mustOomCharge(t, b, "g", 40)
	before := b.Stats()
	if err := b.Restore([]byte("not-a-budget")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := b.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	status, ok := b.GroupStatus("g")
	if !ok || status.Usage != 40 {
		t.Fatalf("status after bad restore = %+v/%v, want usage 40", status, ok)
	}
}
