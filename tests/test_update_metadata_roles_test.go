package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-20"
)

var rolesNow = time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)

func roleSigners(role string) []string {
	switch role {
	case impl.RoleRoot:
		return []string{"root-a", "root-b"}
	case impl.RoleTargets:
		return []string{"targets-a", "targets-b"}
	case impl.RoleSnapshot:
		return []string{"snapshot-a", "snapshot-b"}
	default:
		return []string{"timestamp-a", "timestamp-b"}
	}
}

func roleSpec(name string, version int, expiresAt time.Time) impl.RoleSpec {
	return impl.RoleSpec{
		Name:      name,
		Version:   version,
		ExpiresAt: expiresAt,
		Signers:   roleSigners(name),
	}
}

func newRoles(maxJump int) *impl.UpdateMetadataRoles {
	u := impl.NewUpdateMetadataRoles(impl.RolesConfig{
		Thresholds: map[string]int{
			impl.RoleRoot:      2,
			impl.RoleTargets:   2,
			impl.RoleSnapshot:  2,
			impl.RoleTimestamp: 2,
		},
		MaxVersionJump: maxJump,
	})
	u.SetNow(rolesNow)
	return u
}

func mustSeedRoles(t *testing.T, u *impl.UpdateMetadataRoles, version int, expiresAt time.Time) {
	t.Helper()
	err := u.SeedInitial(
		roleSpec(impl.RoleRoot, version, expiresAt),
		roleSpec(impl.RoleTargets, version, expiresAt),
		roleSpec(impl.RoleSnapshot, version, expiresAt),
		roleSpec(impl.RoleTimestamp, version, expiresAt),
	)
	if err != nil {
		t.Fatalf("SeedInitial failed: %v", err)
	}
}

func refreshSpecs(version int, expiresAt time.Time) []impl.RoleSpec {
	return []impl.RoleSpec{
		roleSpec(impl.RoleRoot, version, expiresAt),
		roleSpec(impl.RoleTargets, version, expiresAt),
		roleSpec(impl.RoleSnapshot, version, expiresAt),
		roleSpec(impl.RoleTimestamp, version, expiresAt),
	}
}

func mustRefreshRoles(t *testing.T, u *impl.UpdateMetadataRoles, version int, expiresAt time.Time) impl.RefreshResult {
	t.Helper()
	result, err := u.Refresh(refreshSpecs(version, expiresAt))
	if err != nil {
		t.Fatalf("Refresh(version %d) failed: %v", version, err)
	}
	return result
}

func rolesSameVersion(t *testing.T, versions map[string]int, want int) {
	t.Helper()
	for _, role := range []string{impl.RoleRoot, impl.RoleTargets, impl.RoleSnapshot, impl.RoleTimestamp} {
		if versions[role] != want {
			t.Fatalf("version of %s = %d, want %d (all versions %v)", role, versions[role], want, versions)
		}
	}
}

func TestSeedInitialCreatesFourRoles(t *testing.T) {
	u := newRoles(1)
	expiry := rolesNow.Add(2 * time.Hour)
	mustSeedRoles(t, u, 1, expiry)
	root, ok := u.Role(impl.RoleRoot)
	if !ok {
		t.Fatal("Role(root) missing after seeding")
	}
	if root.Version != 1 || root.Threshold != 2 || !root.ExpiresAt.Equal(expiry) {
		t.Fatalf("root role = %+v, want version 1 and threshold 2", root)
	}
	if len(root.Signers) != 2 || root.Signers[0] != "root-a" || root.Signers[1] != "root-b" {
		t.Fatalf("root signers = %v, want the seeded set", root.Signers)
	}
	rolesSameVersion(t, u.Versions(), 1)
	stats := u.Stats()
	if stats.Accepted != 0 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want no refreshes yet", stats)
	}
	rolesSameVersion(t, stats.Versions, 1)
}

func TestSeedInitialRejectsDuplicateAndMalformed(t *testing.T) {
	seeded := newRoles(1)
	mustSeedRoles(t, seeded, 1, rolesNow.Add(2*time.Hour))
	if err := seeded.SeedInitial(
		roleSpec(impl.RoleRoot, 2, rolesNow.Add(3*time.Hour)),
		roleSpec(impl.RoleTargets, 2, rolesNow.Add(3*time.Hour)),
		roleSpec(impl.RoleSnapshot, 2, rolesNow.Add(3*time.Hour)),
		roleSpec(impl.RoleTimestamp, 2, rolesNow.Add(3*time.Hour)),
	); !errors.Is(err, impl.ErrAlreadyInitialized) {
		t.Fatalf("second seed error = %v, want ErrAlreadyInitialized", err)
	}

	zeroVersion := newRoles(1)
	if err := zeroVersion.SeedInitial(
		roleSpec(impl.RoleRoot, 0, rolesNow.Add(2*time.Hour)),
		roleSpec(impl.RoleTargets, 1, rolesNow.Add(2*time.Hour)),
		roleSpec(impl.RoleSnapshot, 1, rolesNow.Add(2*time.Hour)),
		roleSpec(impl.RoleTimestamp, 1, rolesNow.Add(2*time.Hour)),
	); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero version seed error = %v, want ErrInvalidRequest", err)
	}

	expiredAtSeed := newRoles(1)
	if err := expiredAtSeed.SeedInitial(
		roleSpec(impl.RoleRoot, 1, rolesNow),
		roleSpec(impl.RoleTargets, 1, rolesNow.Add(2*time.Hour)),
		roleSpec(impl.RoleSnapshot, 1, rolesNow.Add(2*time.Hour)),
		roleSpec(impl.RoleTimestamp, 1, rolesNow.Add(2*time.Hour)),
	); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("expired seed error = %v, want ErrInvalidRequest", err)
	}

	shortSingerSet := impl.NewUpdateMetadataRoles(impl.RolesConfig{
		Thresholds: map[string]int{
			impl.RoleRoot:      3,
			impl.RoleTargets:   2,
			impl.RoleSnapshot:  2,
			impl.RoleTimestamp: 2,
		},
		MaxVersionJump: 1,
	})
	shortSingerSet.SetNow(rolesNow)
	if err := shortSingerSet.SeedInitial(
		roleSpec(impl.RoleRoot, 1, rolesNow.Add(2*time.Hour)),
		roleSpec(impl.RoleTargets, 1, rolesNow.Add(2*time.Hour)),
		roleSpec(impl.RoleSnapshot, 1, rolesNow.Add(2*time.Hour)),
		roleSpec(impl.RoleTimestamp, 1, rolesNow.Add(2*time.Hour)),
	); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("threshold above signer count error = %v, want ErrInvalidRequest", err)
	}
}

func TestRefreshRequiresAllFourRoles(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	expiry := rolesNow.Add(3 * time.Hour)
	if _, err := u.Refresh([]impl.RoleSpec{
		roleSpec(impl.RoleRoot, 2, expiry),
		roleSpec(impl.RoleTargets, 2, expiry),
		roleSpec(impl.RoleSnapshot, 2, expiry),
	}); !errors.Is(err, impl.ErrRoleMissing) {
		t.Fatalf("missing role error = %v, want ErrRoleMissing", err)
	}
	if _, err := u.Refresh([]impl.RoleSpec{
		roleSpec(impl.RoleRoot, 2, expiry),
		roleSpec(impl.RoleRoot, 2, expiry),
		roleSpec(impl.RoleTargets, 2, expiry),
		roleSpec(impl.RoleSnapshot, 2, expiry),
		roleSpec(impl.RoleTimestamp, 2, expiry),
	}); !errors.Is(err, impl.ErrRoleDuplicate) {
		t.Fatalf("duplicate role error = %v, want ErrRoleDuplicate", err)
	}
	if _, err := u.Refresh([]impl.RoleSpec{
		roleSpec(impl.RoleRoot, 2, expiry),
		roleSpec("config", 2, expiry),
		roleSpec(impl.RoleSnapshot, 2, expiry),
		roleSpec(impl.RoleTimestamp, 2, expiry),
	}); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("unknown role error = %v, want ErrUnknownRole", err)
	}
	rolesSameVersion(t, u.Versions(), 1)
	if stats := u.Stats(); stats.Rejected != 3 {
		t.Fatalf("rejected = %d, want 3", stats.Rejected)
	}
}

func TestRefreshRejectsUnknownSigner(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	specs := refreshSpecs(2, rolesNow.Add(3*time.Hour))
	specs[1].Signers = []string{"targets-a", "intruder"}
	if _, err := u.Refresh(specs); !errors.Is(err, impl.ErrUnknownSigner) {
		t.Fatalf("unknown signer error = %v, want ErrUnknownSigner", err)
	}
	rolesSameVersion(t, u.Versions(), 1)
}

func TestRefreshRequiresThreshold(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	specs := refreshSpecs(2, rolesNow.Add(3*time.Hour))
	specs[1].Signers = []string{"targets-a"}
	if _, err := u.Refresh(specs); !errors.Is(err, impl.ErrThresholdNotMet) {
		t.Fatalf("short signer list error = %v, want ErrThresholdNotMet", err)
	}
	rolesSameVersion(t, u.Versions(), 1)
}

func TestRefreshRejectsVersionRollback(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 2, rolesNow.Add(2*time.Hour))
	specs := refreshSpecs(3, rolesNow.Add(3*time.Hour))
	specs[1].Version = 1
	if _, err := u.Refresh(specs); !errors.Is(err, impl.ErrVersionRollback) {
		t.Fatalf("rollback error = %v, want ErrVersionRollback", err)
	}
	rolesSameVersion(t, u.Versions(), 2)
}

func TestRefreshRejectsVersionJump(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	specs := refreshSpecs(3, rolesNow.Add(3*time.Hour))
	if _, err := u.Refresh(specs); !errors.Is(err, impl.ErrVersionJump) {
		t.Fatalf("jump error = %v, want ErrVersionJump", err)
	}
	rolesSameVersion(t, u.Versions(), 1)
}

func TestRefreshRejectsExpiredRole(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	specs := refreshSpecs(2, rolesNow.Add(3*time.Hour))
	specs[3].ExpiresAt = rolesNow
	if _, err := u.Refresh(specs); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("expired role error = %v, want ErrExpired", err)
	}
	rolesSameVersion(t, u.Versions(), 1)
}

func TestRefreshIsAtomicOnFailure(t *testing.T) {
	u := newRoles(1)
	initialExpiry := rolesNow.Add(2 * time.Hour)
	mustSeedRoles(t, u, 1, initialExpiry)
	specs := refreshSpecs(2, rolesNow.Add(3*time.Hour))
	specs[1].Signers = []string{"targets-a", "intruder"}
	if _, err := u.Refresh(specs); !errors.Is(err, impl.ErrUnknownSigner) {
		t.Fatalf("refresh error = %v, want ErrUnknownSigner", err)
	}
	rolesSameVersion(t, u.Versions(), 1)
	for _, role := range []string{impl.RoleRoot, impl.RoleTargets, impl.RoleSnapshot, impl.RoleTimestamp} {
		info, ok := u.Role(role)
		if !ok {
			t.Fatalf("Role(%s) missing", role)
		}
		if !info.ExpiresAt.Equal(initialExpiry) {
			t.Fatalf("expiry of %s = %v, want the seeded %v", role, info.ExpiresAt, initialExpiry)
		}
	}
	if stats := u.Stats(); stats.Accepted != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejected refresh", stats)
	}
}

func TestRefreshAdvancesAllRoles(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	nextExpiry := rolesNow.Add(3 * time.Hour)
	result, err := u.Refresh(refreshSpecs(2, nextExpiry))
	if err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}
	if !result.Accepted || result.RotatedRoot {
		t.Fatalf("result = %+v, want an accepted refresh without root rotation", result)
	}
	rolesSameVersion(t, result.Versions, 2)
	rolesSameVersion(t, u.Versions(), 2)
	root, ok := u.Role(impl.RoleRoot)
	if !ok || !root.ExpiresAt.Equal(nextExpiry) {
		t.Fatalf("root role = %+v, want the refreshed expiry", root)
	}
	if stats := u.Stats(); stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one accepted refresh", stats)
	}
	again, err := u.Refresh(refreshSpecs(3, rolesNow.Add(4*time.Hour)))
	if err != nil {
		t.Fatalf("second Refresh failed: %v", err)
	}
	if !again.Accepted {
		t.Fatalf("second result = %+v, want accepted", again)
	}
	rolesSameVersion(t, u.Versions(), 3)
}

func TestSetTrustedSignersValidates(t *testing.T) {
	fresh := newRoles(1)
	if err := fresh.SetTrustedSigners(impl.RoleRoot, []string{"root-x", "root-y"}); !errors.Is(err, impl.ErrNotInitialized) {
		t.Fatalf("uninitialized signer set error = %v, want ErrNotInitialized", err)
	}
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	if err := u.SetTrustedSigners("config", []string{"x-a", "x-b"}); !errors.Is(err, impl.ErrUnknownRole) {
		t.Fatalf("unknown role error = %v, want ErrUnknownRole", err)
	}
	if err := u.SetTrustedSigners(impl.RoleRoot, []string{"root-x", " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank signer error = %v, want ErrInvalidRequest", err)
	}
	if err := u.SetTrustedSigners(impl.RoleRoot, []string{"root-x"}); !errors.Is(err, impl.ErrThresholdNotMet) {
		t.Fatalf("short signer set error = %v, want ErrThresholdNotMet", err)
	}
	if err := u.SetTrustedSigners(impl.RoleRoot, []string{"root-x", "root-y"}); err != nil {
		t.Fatalf("SetTrustedSigners failed: %v", err)
	}
	signers := u.TrustedSigners(impl.RoleRoot)
	if len(signers) != 2 || signers[0] != "root-x" || signers[1] != "root-y" {
		t.Fatalf("trusted signers = %v, want [root-x root-y]", signers)
	}
	signers[0] = "mutated"
	again := u.TrustedSigners(impl.RoleRoot)
	if again[0] != "root-x" {
		t.Fatalf("trusted signers were mutated through the returned slice: %v", again)
	}
	root, ok := u.Role(impl.RoleRoot)
	if !ok || len(root.Signers) != 2 || root.Signers[0] != "root-x" {
		t.Fatalf("role view = %+v, want the replaced signer set", root)
	}
}

func TestStatsCountsAcceptedAndRejected(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	mustRefreshRoles(t, u, 2, rolesNow.Add(3*time.Hour))
	if _, err := u.Refresh(refreshSpecs(3, rolesNow.Add(4*time.Hour))[:3]); !errors.Is(err, impl.ErrRoleMissing) {
		t.Fatalf("short refresh error = %v, want ErrRoleMissing", err)
	}
	stats := u.Stats()
	if stats.Accepted != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one accepted and one rejected refresh", stats)
	}
	rolesSameVersion(t, stats.Versions, 2)
}

func TestSnapshotRestorePreservesRoles(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	refreshedExpiry := rolesNow.Add(3 * time.Hour)
	mustRefreshRoles(t, u, 2, refreshedExpiry)
	data, err := u.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRoles(5)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().MaxVersionJump != 5 {
		t.Fatalf("restored jump bound = %d, want receiver bound 5", restored.Config().MaxVersionJump)
	}
	rolesSameVersion(t, restored.Versions(), 2)
	stats := restored.Stats()
	if stats.Accepted != 1 || stats.Rejected != 0 {
		t.Fatalf("restored stats = %+v, want one accepted refresh", stats)
	}
	root, ok := restored.Role(impl.RoleRoot)
	if !ok || !root.ExpiresAt.Equal(refreshedExpiry) {
		t.Fatalf("restored root = %+v, want the refreshed expiry", root)
	}
	signers := restored.TrustedSigners(impl.RoleRoot)
	if len(signers) != 2 || signers[0] != "root-a" || signers[1] != "root-b" {
		t.Fatalf("restored signers = %v, want the seeded set", signers)
	}
	if _, err := restored.Refresh(refreshSpecs(3, rolesNow.Add(4*time.Hour))); err != nil {
		t.Fatalf("refresh after restore failed: %v", err)
	}
	rolesSameVersion(t, restored.Versions(), 3)
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	mustRefreshRoles(t, u, 2, rolesNow.Add(3*time.Hour))
	before := u.Stats()
	if err := u.Restore([]byte("not-an-update-metadata-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := u.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after := u.Stats()
	if after.Accepted != before.Accepted || after.Rejected != before.Rejected {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	rolesSameVersion(t, u.Versions(), 2)
	if _, err := u.Refresh(refreshSpecs(3, rolesNow.Add(4*time.Hour))); err != nil {
		t.Fatalf("refresh after rejected restore failed: %v", err)
	}
}

func TestConcurrentRefreshAdvancesOnce(t *testing.T) {
	u := newRoles(1)
	mustSeedRoles(t, u, 1, rolesNow.Add(2*time.Hour))
	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := u.Refresh(refreshSpecs(2, rolesNow.Add(3*time.Hour))); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent refresh error = %v, want nil", err)
	}
	rolesSameVersion(t, u.Versions(), 2)
	stats := u.Stats()
	if stats.Accepted != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want %d accepted refreshes and no rejection", stats, workers)
	}
}
