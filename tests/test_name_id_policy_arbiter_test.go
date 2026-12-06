package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-02"
)

const (
	formatPersistent = "urn:oasis:names:tc:SAML:2.0:nameid-format:persistent"
	formatTransient  = "urn:oasis:names:tc:SAML:2.0:nameid-format:transient"
)

var nameNow = time.Date(2026, 10, 8, 14, 0, 0, 0, time.UTC)

func newNameArbiter(defaultFormat string) *impl.NameIdPolicyArbiter {
	a := impl.NewNameIdPolicyArbiter(impl.NameIdPolicyConfig{DefaultFormat: defaultFormat})
	a.SetNow(nameNow)
	return a
}

func mustService(t *testing.T, a *impl.NameIdPolicyArbiter, serviceID string, formats []string) {
	t.Helper()
	if err := a.RegisterService(serviceID, formats); err != nil {
		t.Fatalf("RegisterService(%q) failed: %v", serviceID, err)
	}
}

func mustPrincipal(t *testing.T, a *impl.NameIdPolicyArbiter, principalID string) {
	t.Helper()
	if err := a.RegisterPrincipal(principalID); err != nil {
		t.Fatalf("RegisterPrincipal(%q) failed: %v", principalID, err)
	}
}

func mustNameIdentifier(t *testing.T, a *impl.NameIdPolicyArbiter, serviceID, principalID string, policy impl.NameIdPolicy) impl.NameIdentifier {
	t.Helper()
	identifier, err := a.RequestIdentifier(serviceID, principalID, policy)
	if err != nil {
		t.Fatalf("RequestIdentifier(%q, %q) failed: %v", serviceID, principalID, err)
	}
	return identifier
}

func TestRegisterServiceValidatesAndDeduplicates(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	if err := a.RegisterService(" ", []string{formatPersistent}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank service error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterService("svc-a", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty format set error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterService("svc-a", []string{formatPersistent, " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank format error = %v, want ErrInvalidRequest", err)
	}
	mustService(t, a, "svc-a", []string{formatPersistent})
	if err := a.RegisterService("svc-a", []string{formatTransient}); !errors.Is(err, impl.ErrServiceExists) {
		t.Fatalf("duplicate service error = %v, want ErrServiceExists", err)
	}
	mustService(t, a, "svc-b", []string{formatPersistent, formatPersistent})
	if stats := a.Stats(); stats.Services != 2 {
		t.Fatalf("services = %d, want 2", stats.Services)
	}
}

func TestRegisterPrincipalValidatesAndRejectsDuplicates(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	if err := a.RegisterPrincipal(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank principal error = %v, want ErrInvalidRequest", err)
	}
	mustPrincipal(t, a, "alice")
	if err := a.RegisterPrincipal("alice"); !errors.Is(err, impl.ErrPrincipalExists) {
		t.Fatalf("duplicate principal error = %v, want ErrPrincipalExists", err)
	}
	if stats := a.Stats(); stats.Principals != 1 {
		t.Fatalf("principals = %d, want 1", stats.Principals)
	}
}

func TestRequestRequiresRegisteredParties(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	policy := impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true}
	if _, err := a.RequestIdentifier(" ", "alice", policy); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank service error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.RequestIdentifier("svc-a", " ", policy); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank principal error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.RequestIdentifier("svc-missing", "alice", policy); !errors.Is(err, impl.ErrServiceUnknown) {
		t.Fatalf("unknown service error = %v, want ErrServiceUnknown", err)
	}
	if _, err := a.RequestIdentifier("svc-a", "bob", policy); !errors.Is(err, impl.ErrPrincipalUnknown) {
		t.Fatalf("unknown principal error = %v, want ErrPrincipalUnknown", err)
	}
	if stats := a.Stats(); stats.Identifiers != 0 {
		t.Fatalf("identifiers after rejected requests = %d, want 0", stats.Identifiers)
	}
}

func TestRequestCreatesIdentifierWithExplicitFormat(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent, formatTransient})
	mustPrincipal(t, a, "alice")
	identifier := mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{
		Format:          formatTransient,
		AllowCreate:     true,
		SPNameQualifier: "sp-a",
	})
	if identifier.Value == "" {
		t.Fatal("created identifier has an empty value")
	}
	if identifier.ServiceID != "svc-a" || identifier.PrincipalID != "alice" {
		t.Fatalf("identifier identity = %+v, want svc-a/alice", identifier)
	}
	if identifier.Format != formatTransient {
		t.Fatalf("identifier format = %q, want %q", identifier.Format, formatTransient)
	}
	if identifier.SPNameQualifier != "sp-a" {
		t.Fatalf("identifier qualifier = %q, want sp-a", identifier.SPNameQualifier)
	}
	if identifier.Generation != 1 {
		t.Fatalf("identifier generation = %d, want 1", identifier.Generation)
	}
	if !identifier.IssuedAt.Equal(nameNow) {
		t.Fatalf("identifier issued at = %v, want %v", identifier.IssuedAt, nameNow)
	}
	if stats := a.Stats(); stats.Identifiers != 1 {
		t.Fatalf("identifiers = %d, want 1", stats.Identifiers)
	}
}

func TestRequestWithoutAllowCreateFails(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	policy := impl.NameIdPolicy{Format: formatPersistent, AllowCreate: false}
	if _, err := a.RequestIdentifier("svc-a", "alice", policy); !errors.Is(err, impl.ErrCreationForbidden) {
		t.Fatalf("forbidden creation error = %v, want ErrCreationForbidden", err)
	}
	if _, ok := a.Lookup("svc-a", "alice"); ok {
		t.Fatal("forbidden creation still stored an identifier")
	}
	if stats := a.Stats(); stats.Identifiers != 0 {
		t.Fatalf("identifiers after forbidden creation = %d, want 0", stats.Identifiers)
	}
}

func TestRequestRejectsUnsupportedFormat(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	policy := impl.NameIdPolicy{Format: formatTransient, AllowCreate: true}
	if _, err := a.RequestIdentifier("svc-a", "alice", policy); !errors.Is(err, impl.ErrFormatUnsupported) {
		t.Fatalf("unsupported format error = %v, want ErrFormatUnsupported", err)
	}
	if _, ok := a.Lookup("svc-a", "alice"); ok {
		t.Fatal("unsupported format still produced an identifier")
	}
	if stats := a.Stats(); stats.Identifiers != 0 {
		t.Fatalf("identifiers after unsupported format = %d, want 0", stats.Identifiers)
	}
}

func TestExistingIdentifierIsReused(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	created := mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	reused := mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: false})
	if reused.Value != created.Value {
		t.Fatalf("reused value = %q, want %q", reused.Value, created.Value)
	}
	if reused.Generation != created.Generation {
		t.Fatalf("reused generation = %d, want %d", reused.Generation, created.Generation)
	}
	if !reused.IssuedAt.Equal(created.IssuedAt) {
		t.Fatalf("reused issued at = %v, want %v", reused.IssuedAt, created.IssuedAt)
	}
	if stats := a.Stats(); stats.Identifiers != 1 {
		t.Fatalf("identifiers = %d, want 1", stats.Identifiers)
	}
}

func TestServiceFormatSetsAreIsolated(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-persistent", []string{formatPersistent})
	mustService(t, a, "svc-transient", []string{formatTransient})
	mustPrincipal(t, a, "alice")
	transientPolicy := impl.NameIdPolicy{Format: formatTransient, AllowCreate: true}
	if _, err := a.RequestIdentifier("svc-persistent", "alice", transientPolicy); !errors.Is(err, impl.ErrFormatUnsupported) {
		t.Fatalf("transient on persistent-only service error = %v, want ErrFormatUnsupported", err)
	}
	identifier := mustNameIdentifier(t, a, "svc-transient", "alice", transientPolicy)
	if identifier.Format != formatTransient {
		t.Fatalf("identifier format = %q, want %q", identifier.Format, formatTransient)
	}
	persistentPolicy := impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true}
	if _, err := a.RequestIdentifier("svc-transient", "alice", persistentPolicy); !errors.Is(err, impl.ErrFormatUnsupported) {
		t.Fatalf("persistent on transient-only service error = %v, want ErrFormatUnsupported", err)
	}
}

func TestIdentifiersAreUniqueAcrossPrincipalsAndServices(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustService(t, a, "svc-b", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	mustPrincipal(t, a, "bob")
	first := mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	second := mustNameIdentifier(t, a, "svc-a", "bob", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	third := mustNameIdentifier(t, a, "svc-b", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	values := map[string]bool{}
	for _, identifier := range []impl.NameIdentifier{first, second, third} {
		if identifier.Value == "" {
			t.Fatal("identifier with empty value")
		}
		if values[identifier.Value] {
			t.Fatalf("identifier value %q was issued twice", identifier.Value)
		}
		values[identifier.Value] = true
	}
	if stats := a.Stats(); stats.Identifiers != 3 {
		t.Fatalf("identifiers = %d, want 3", stats.Identifiers)
	}
}

func TestRevokeThenRecreateGetsFreshGeneration(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	first := mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	if err := a.RevokeIdentifier("svc-a", "alice"); err != nil {
		t.Fatalf("RevokeIdentifier failed: %v", err)
	}
	if _, ok := a.Lookup("svc-a", "alice"); ok {
		t.Fatal("revoked identifier is still visible")
	}
	stats := a.Stats()
	if stats.Revoked != 1 || stats.Identifiers != 0 {
		t.Fatalf("stats after revoke = %+v, want one revocation and no identifier", stats)
	}
	second := mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	if second.Generation != 2 {
		t.Fatalf("recreated generation = %d, want 2", second.Generation)
	}
	if second.Value == first.Value {
		t.Fatalf("recreated value %q equals the revoked value", second.Value)
	}
}

func TestRevokeRejectsUnknownIdentifier(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	if err := a.RevokeIdentifier(" ", "alice"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank service error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RevokeIdentifier("svc-missing", "alice"); !errors.Is(err, impl.ErrServiceUnknown) {
		t.Fatalf("unknown service error = %v, want ErrServiceUnknown", err)
	}
	if err := a.RevokeIdentifier("svc-a", "bob"); !errors.Is(err, impl.ErrPrincipalUnknown) {
		t.Fatalf("unknown principal error = %v, want ErrPrincipalUnknown", err)
	}
	if err := a.RevokeIdentifier("svc-a", "alice"); !errors.Is(err, impl.ErrIdentifierNotFound) {
		t.Fatalf("missing identifier error = %v, want ErrIdentifierNotFound", err)
	}
	if stats := a.Stats(); stats.Revoked != 0 || stats.Identifiers != 0 {
		t.Fatalf("stats after failed revocations = %+v, want unchanged", stats)
	}
}

func TestSnapshotRestorePreservesIdentifiersAndSequence(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	first := mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	if err := a.RevokeIdentifier("svc-a", "alice"); err != nil {
		t.Fatalf("RevokeIdentifier failed: %v", err)
	}
	second := mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newNameArbiter(formatPersistent)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	kept, ok := restored.Lookup("svc-a", "alice")
	if !ok || kept.Value != second.Value || kept.Generation != 2 {
		t.Fatalf("restored identifier = %+v/%v, want %q generation 2", kept, ok, second.Value)
	}
	same := mustNameIdentifier(t, restored, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: false})
	if same.Value != second.Value || !same.IssuedAt.Equal(second.IssuedAt) {
		t.Fatalf("reused identifier after restore = %+v, want %q", same, second.Value)
	}
	mustPrincipal(t, restored, "bob")
	fresh := mustNameIdentifier(t, restored, "svc-a", "bob", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	if fresh.Value == first.Value || fresh.Value == second.Value {
		t.Fatalf("restored arbiter reissued the historical value %q", fresh.Value)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	created := mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := a.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	kept, ok := a.Lookup("svc-a", "alice")
	if !ok || kept.Value != created.Value {
		t.Fatalf("identifier after bad restore = %+v/%v, want %q", kept, ok, created.Value)
	}
}

func TestConfigAndClock(t *testing.T) {
	a := impl.NewNameIdPolicyArbiter(impl.NameIdPolicyConfig{DefaultFormat: formatPersistent})
	if got := a.Config().DefaultFormat; got != formatPersistent {
		t.Fatalf("Config().DefaultFormat = %q, want %q", got, formatPersistent)
	}
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	mustPrincipal(t, a, "bob")
	early := time.Date(2026, 10, 8, 8, 0, 0, 0, time.UTC)
	a.SetNow(early)
	first := mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	if !first.IssuedAt.Equal(early) {
		t.Fatalf("first issued at = %v, want %v", first.IssuedAt, early)
	}
	late := early.Add(90 * time.Minute)
	a.SetNow(late)
	second := mustNameIdentifier(t, a, "svc-a", "bob", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	if !second.IssuedAt.Equal(late) {
		t.Fatalf("second issued at = %v, want %v", second.IssuedAt, late)
	}
}

func TestStatsTrackOccupancy(t *testing.T) {
	a := newNameArbiter(formatPersistent)
	mustService(t, a, "svc-a", []string{formatPersistent})
	mustService(t, a, "svc-b", []string{formatPersistent})
	mustPrincipal(t, a, "alice")
	mustPrincipal(t, a, "bob")
	mustNameIdentifier(t, a, "svc-a", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	mustNameIdentifier(t, a, "svc-b", "alice", impl.NameIdPolicy{Format: formatPersistent, AllowCreate: true})
	if err := a.RevokeIdentifier("svc-a", "alice"); err != nil {
		t.Fatalf("RevokeIdentifier failed: %v", err)
	}
	stats := a.Stats()
	if stats.Services != 2 || stats.Principals != 2 || stats.Identifiers != 1 || stats.Revoked != 1 {
		t.Fatalf("stats = %+v, want 2 services, 2 principals, 1 identifier, 1 revocation", stats)
	}
}
