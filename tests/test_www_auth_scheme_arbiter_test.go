package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-auth-08"
)

func newArbiter(maxSchemes int) *impl.WwwAuthSchemeArbiter {
	return impl.NewWwwAuthSchemeArbiter(impl.ArbiterConfig{
		RequiredScopes: []string{"profile", "email"},
		MaxSchemes:     maxSchemes,
	})
}

func dpopScheme() impl.SchemeSpec {
	return impl.SchemeSpec{
		Name:    "DPoP",
		Order:   1,
		Accepts: impl.CredentialDPoP,
		Scopes:  []string{"profile", "email", "extra"},
		Params:  map[string]string{"algs": "ES256"},
	}
}

func bearerScheme() impl.SchemeSpec {
	return impl.SchemeSpec{
		Name:    "Bearer",
		Order:   2,
		Accepts: impl.CredentialBearer,
		Scopes:  []string{"profile", "email"},
		Params:  map[string]string{"realm": "api"},
	}
}

func validDPoP() impl.Credential {
	return impl.Credential{
		Scheme: "DPoP",
		Type:   impl.CredentialDPoP,
		Value:  "proof-value",
		Scopes: []string{"profile", "email"},
		Valid:  true,
	}
}

func TestRegisterSchemeValidatesAndRejectsDuplicates(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(impl.SchemeSpec{Name: " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank scheme name error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterScheme(impl.SchemeSpec{Name: "Broken", Accepts: "unknown"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown credential type error = %v, want ErrInvalidRequest", err)
	}
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	if err := a.RegisterScheme(dpopScheme()); !errors.Is(err, impl.ErrSchemeExists) {
		t.Fatalf("duplicate scheme error = %v, want ErrSchemeExists", err)
	}
	schemes := a.Schemes()
	if len(schemes) != 1 || schemes[0].Name != "DPoP" {
		t.Fatalf("schemes = %+v, want only DPoP", schemes)
	}
}

func TestRegisterSchemeHonorsBudget(t *testing.T) {
	a := newArbiter(1)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("first RegisterScheme failed: %v", err)
	}
	if err := a.RegisterScheme(bearerScheme()); !errors.Is(err, impl.ErrSchemeBudget) {
		t.Fatalf("budget error = %v, want ErrSchemeBudget", err)
	}
	if got := len(a.Schemes()); got != 1 {
		t.Fatalf("registered schemes = %d, want 1", got)
	}
}

func TestChallengeOnlyContainsRegisteredSchemes(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	challenges := a.Challenge()
	if len(challenges) != 1 {
		t.Fatalf("challenges = %+v, want one entry", challenges)
	}
	if challenges[0].Scheme != "DPoP" || challenges[0].ErrorCode != "" {
		t.Fatalf("challenge = %+v, want a plain DPoP challenge", challenges[0])
	}
	if challenges[0].Params["algs"] != "ES256" {
		t.Fatalf("challenge params = %+v, want the registered algs parameter", challenges[0].Params)
	}
	if len(a.Challenge()) != 1 {
		t.Fatal("an unregistered scheme appeared in the challenge set")
	}
}

func TestChallengeReturnsDefensiveCopies(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	challenges := a.Challenge()
	challenges[0].Params["algs"] = "RS256"
	challenges[0].Scopes[0] = "mutated"
	fresh := a.Challenge()
	if fresh[0].Params["algs"] != "ES256" {
		t.Fatalf("challenge params = %+v, want the original algs value", fresh[0].Params)
	}
	if fresh[0].Scopes[0] != "profile" {
		t.Fatalf("challenge scopes = %+v, want the original scope order", fresh[0].Scopes)
	}
	schemes := a.Schemes()
	schemes[0].Params["algs"] = "RS256"
	if a.Schemes()[0].Params["algs"] != "ES256" {
		t.Fatal("mutating Schemes() changed the registered scheme")
	}
}

func TestAuthenticateAcceptsMatchingScheme(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	decision, err := a.Authenticate(validDPoP())
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	if !decision.Accepted || decision.Scheme != "DPoP" || decision.ErrorCode != "" {
		t.Fatalf("decision = %+v, want an accepted DPoP decision", decision)
	}
}

func TestAuthenticateRejectsSchemeMismatch(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	challenges := a.Challenge()
	credential := validDPoP()
	credential.Type = impl.CredentialBearer
	decision, err := a.Authenticate(credential)
	if !errors.Is(err, impl.ErrSchemeMismatch) {
		t.Fatalf("scheme mismatch error = %v, want ErrSchemeMismatch", err)
	}
	if decision.ErrorCode != "invalid_scheme" {
		t.Fatalf("error code = %q, want invalid_scheme", decision.ErrorCode)
	}
	if !reflect.DeepEqual(decision.Challenges, challenges) {
		t.Fatalf("challenges after mismatch = %+v, want %+v", decision.Challenges, challenges)
	}
}

func TestAuthenticateRejectsUnregisteredScheme(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	challenges := a.Challenge()
	decision, err := a.Authenticate(impl.Credential{
		Scheme: "Bearer",
		Type:   impl.CredentialBearer,
		Value:  "token",
		Scopes: []string{"profile", "email"},
		Valid:  true,
	})
	if !errors.Is(err, impl.ErrSchemeUnregistered) {
		t.Fatalf("unregistered scheme error = %v, want ErrSchemeUnregistered", err)
	}
	if !reflect.DeepEqual(decision.Challenges, challenges) {
		t.Fatalf("challenges after unregistered scheme = %+v, want %+v", decision.Challenges, challenges)
	}
	if len(decision.Challenges) != 1 || decision.Challenges[0].Scheme != "DPoP" {
		t.Fatalf("challenges = %+v, want only the registered DPoP scheme", decision.Challenges)
	}
}

func TestAuthenticateRejectsInsufficientScope(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	challenges := a.Challenge()
	credential := validDPoP()
	credential.Scopes = []string{"profile"}
	decision, err := a.Authenticate(credential)
	if !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("scope denial error = %v, want ErrScopeDenied", err)
	}
	if decision.Accepted {
		t.Fatalf("decision = %+v, want a rejection", decision)
	}
	if !reflect.DeepEqual(decision.Challenges, challenges) {
		t.Fatalf("challenges after scope denial = %+v, want %+v", decision.Challenges, challenges)
	}
}

func TestFailureKeepsChallengeSetUnchanged(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	if err := a.RegisterScheme(bearerScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	before := a.Challenge()
	mismatch := validDPoP()
	mismatch.Type = impl.CredentialBearer
	if _, err := a.Authenticate(mismatch); !errors.Is(err, impl.ErrSchemeMismatch) {
		t.Fatalf("mismatch error = %v, want ErrSchemeMismatch", err)
	}
	narrow := validDPoP()
	narrow.Scopes = []string{"profile"}
	if _, err := a.Authenticate(narrow); !errors.Is(err, impl.ErrScopeDenied) {
		t.Fatalf("scope error = %v, want ErrScopeDenied", err)
	}
	if _, err := a.Authenticate(impl.Credential{Scheme: "MutualTLS", Type: impl.CredentialCertificate, Value: "cert"}); !errors.Is(err, impl.ErrSchemeUnregistered) {
		t.Fatalf("unregistered error = %v, want ErrSchemeUnregistered", err)
	}
	after := a.Challenge()
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("challenges after failures = %+v, want %+v", after, before)
	}
}

func TestAuthenticateRejectsBlankScheme(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	credential := validDPoP()
	credential.Scheme = " "
	if _, err := a.Authenticate(credential); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank scheme error = %v, want ErrInvalidRequest", err)
	}
}

func TestStatsCountsDecisions(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	if err := a.RegisterScheme(bearerScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	a.Challenge()
	if _, err := a.Authenticate(validDPoP()); err != nil {
		t.Fatalf("accepted Authenticate failed: %v", err)
	}
	mismatch := validDPoP()
	mismatch.Type = impl.CredentialBearer
	if _, err := a.Authenticate(mismatch); !errors.Is(err, impl.ErrSchemeMismatch) {
		t.Fatalf("mismatch error = %v, want ErrSchemeMismatch", err)
	}
	if _, err := a.Authenticate(impl.Credential{Scheme: "MutualTLS", Type: impl.CredentialCertificate, Value: "cert"}); !errors.Is(err, impl.ErrSchemeUnregistered) {
		t.Fatalf("unregistered error = %v, want ErrSchemeUnregistered", err)
	}
	stats := a.Stats()
	if stats.Schemes != 2 || stats.Challenges != 1 || stats.Accepted != 1 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want 2 schemes, 1 challenge, 1 accept and 2 rejects", stats)
	}
}

func TestSnapshotRestorePreservesArbiter(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	if err := a.RegisterScheme(bearerScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	before := a.Challenge()
	if _, err := a.Authenticate(validDPoP()); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newArbiter(4)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := len(restored.Schemes()); got != 2 {
		t.Fatalf("restored schemes = %d, want 2", got)
	}
	if !reflect.DeepEqual(restored.Challenge(), before) {
		t.Fatalf("restored challenges = %+v, want %+v", restored.Challenge(), before)
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	decision, err := restored.Authenticate(validDPoP())
	if err != nil || !decision.Accepted {
		t.Fatalf("restored authenticate = %+v/%v, want an accepted decision", decision, err)
	}
}

func TestRestoreRejectsMalformedState(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	if _, err := a.Authenticate(validDPoP()); err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	before := a.Stats()
	if err := a.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("malformed restore error = %v, want ErrBadState", err)
	}
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("nil restore error = %v, want ErrBadState", err)
	}
	if got := len(a.Schemes()); got != 1 {
		t.Fatalf("schemes after malformed restore = %d, want 1", got)
	}
	if a.Stats() != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", a.Stats(), before)
	}
}

func TestConcurrentAuthenticateConsistent(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	accepted := make(chan bool, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := a.Authenticate(validDPoP())
			errs <- err
			accepted <- decision.Accepted
		}()
	}
	wg.Wait()
	close(errs)
	close(accepted)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent authenticate error = %v, want nil", err)
		}
	}
	for ok := range accepted {
		if !ok {
			t.Fatal("concurrent authenticate rejected a valid credential")
		}
	}
	if got := a.Stats().Accepted; got != workers {
		t.Fatalf("accepted count = %d, want %d", got, workers)
	}
	if got := len(a.Challenge()); got != 1 {
		t.Fatalf("challenge count = %d, want 1", got)
	}
}

func TestAuthenticateGrantedCoversRequiredScopes(t *testing.T) {
	a := newArbiter(4)
	if err := a.RegisterScheme(dpopScheme()); err != nil {
		t.Fatalf("RegisterScheme failed: %v", err)
	}
	decision, err := a.Authenticate(validDPoP())
	if err != nil {
		t.Fatalf("Authenticate failed: %v", err)
	}
	granted := map[string]bool{}
	for _, scope := range decision.Granted {
		granted[scope] = true
	}
	for _, required := range []string{"profile", "email"} {
		if !granted[required] {
			t.Fatalf("granted scopes = %+v, want %q", decision.Granted, required)
		}
	}
}
