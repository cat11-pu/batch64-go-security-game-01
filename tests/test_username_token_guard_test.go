package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-01"
)

var tokenNow = time.Date(2026, 11, 3, 9, 15, 0, 0, time.UTC)

func newTokenGuard(skew time.Duration) *impl.UsernameTokenGuard {
	g := impl.NewUsernameTokenGuard(impl.UsernameTokenConfig{MaxSkew: skew})
	g.SetNow(tokenNow)
	return g
}

func mustRegisterSender(t *testing.T, g *impl.UsernameTokenGuard, senderID, password string) {
	t.Helper()
	if err := g.RegisterSender(senderID, password); err != nil {
		t.Fatalf("RegisterSender(%q) failed: %v", senderID, err)
	}
}

func mustIssueToken(t *testing.T, g *impl.UsernameTokenGuard, senderID, nonce string, created time.Time) impl.UsernameToken {
	t.Helper()
	token, err := g.IssueToken(senderID, nonce, created)
	if err != nil {
		t.Fatalf("IssueToken(%q, %q, %v) failed: %v", senderID, nonce, created, err)
	}
	return token
}

func mustValidateToken(t *testing.T, g *impl.UsernameTokenGuard, token impl.UsernameToken) impl.TokenDecision {
	t.Helper()
	decision, err := g.ValidateToken(token)
	if err != nil {
		t.Fatalf("ValidateToken(%q, %q) failed: %v", token.SenderID, token.Nonce, err)
	}
	return decision
}

func TestRegisterSenderValidatesAndRejectsDuplicates(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	if got := g.Config().MaxSkew; got != 5*time.Minute {
		t.Fatalf("Config().MaxSkew = %v, want 5m", got)
	}
	if err := g.RegisterSender(" ", "pw-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank sender error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RegisterSender("sender-a", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank password error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterSender(t, g, "sender-a", "pw-a")
	if err := g.RegisterSender("sender-a", "pw-b"); !errors.Is(err, impl.ErrSenderExists) {
		t.Fatalf("duplicate sender error = %v, want ErrSenderExists", err)
	}
	stats := g.Stats()
	if stats.Senders != 1 || stats.ConsumedNonces != 0 || stats.Accepted != 0 || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one sender and no decisions", stats)
	}
}

func TestIssueTokenRequiresRegisteredSenderAndNonce(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	if _, err := g.IssueToken("sender-ghost", "nonce-1", tokenNow); !errors.Is(err, impl.ErrSenderUnknown) {
		t.Fatalf("unknown sender error = %v, want ErrSenderUnknown", err)
	}
	if _, err := g.IssueToken(" ", " ", tokenNow); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank sender error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterSender(t, g, "sender-a", "pw-a")
	if _, err := g.IssueToken("sender-a", " ", tokenNow); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank nonce error = %v, want ErrInvalidRequest", err)
	}
	token := mustIssueToken(t, g, "sender-a", "nonce-1", tokenNow.Add(-time.Minute))
	if token.SenderID != "sender-a" || token.Nonce != "nonce-1" {
		t.Fatalf("token identity = %+v, want sender-a/nonce-1", token)
	}
	if !token.CreatedAt.Equal(tokenNow.Add(-time.Minute)) {
		t.Fatalf("token created at = %v, want %v", token.CreatedAt, tokenNow.Add(-time.Minute))
	}
	if token.Digest == "" {
		t.Fatal("issued token has an empty digest")
	}
}

func TestValidateAcceptsFreshToken(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	token := mustIssueToken(t, g, "sender-a", "nonce-1", tokenNow.Add(-time.Minute))
	decision := mustValidateToken(t, g, token)
	if !decision.Accepted {
		t.Fatalf("decision = %+v, want accepted", decision)
	}
	if decision.SenderID != "sender-a" || decision.Nonce != "nonce-1" {
		t.Fatalf("decision identity = %+v, want sender-a/nonce-1", decision)
	}
	if !decision.CreatedAt.Equal(token.CreatedAt) {
		t.Fatalf("decision created at = %v, want %v", decision.CreatedAt, token.CreatedAt)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != 0 || stats.ConsumedNonces != 1 {
		t.Fatalf("stats = %+v, want one accepted token and one consumed nonce", stats)
	}
}

func TestValidateRejectsUnregisteredSender(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	token := impl.UsernameToken{SenderID: "sender-ghost", Nonce: "nonce-1", CreatedAt: tokenNow, Digest: "deadbeef"}
	if _, err := g.ValidateToken(token); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("unknown sender error = %v, want ErrTokenRejected", err)
	}
	stats := g.Stats()
	if stats.Accepted != 0 || stats.Rejected != 1 || stats.ConsumedNonces != 0 {
		t.Fatalf("stats = %+v, want one rejection without consumption", stats)
	}
}

func TestValidateRejectsTokenOutsideWindow(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	early := mustIssueToken(t, g, "sender-a", "nonce-early", tokenNow.Add(-6*time.Minute))
	late := mustIssueToken(t, g, "sender-a", "nonce-late", tokenNow.Add(6*time.Minute))
	if _, err := g.ValidateToken(early); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("early token error = %v, want ErrTokenRejected", err)
	}
	if _, err := g.ValidateToken(late); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("late token error = %v, want ErrTokenRejected", err)
	}
	stats := g.Stats()
	if stats.Accepted != 0 || stats.Rejected != 2 || stats.ConsumedNonces != 0 {
		t.Fatalf("stats = %+v, want two rejections without consumption", stats)
	}
}

func TestValidateAcceptsTokenAtWindowBoundary(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	early := mustIssueToken(t, g, "sender-a", "nonce-early", tokenNow.Add(-5*time.Minute))
	late := mustIssueToken(t, g, "sender-a", "nonce-late", tokenNow.Add(5*time.Minute))
	mustValidateToken(t, g, early)
	mustValidateToken(t, g, late)
	if stats := g.Stats(); stats.Accepted != 2 || stats.ConsumedNonces != 2 {
		t.Fatalf("stats = %+v, want two accepted tokens", stats)
	}
}

func TestValidateRejectsTamperedDigest(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	token := mustIssueToken(t, g, "sender-a", "nonce-1", tokenNow)
	replacement := byte('0')
	if token.Digest[0] == '0' {
		replacement = '1'
	}
	tampered := []byte(token.Digest)
	tampered[0] = replacement
	token.Digest = string(tampered)
	if _, err := g.ValidateToken(token); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("tampered digest error = %v, want ErrTokenRejected", err)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.ConsumedNonces != 0 {
		t.Fatalf("stats = %+v, want no acceptance and no consumption", stats)
	}
}

func TestValidateRejectsReplayWithoutRefreshing(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	token := mustIssueToken(t, g, "sender-a", "nonce-1", tokenNow)
	mustValidateToken(t, g, token)
	if _, err := g.ValidateToken(token); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("replay error = %v, want ErrTokenRejected", err)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != 1 || stats.ConsumedNonces != 1 {
		t.Fatalf("stats after replay = %+v, want one accepted, one rejected, one nonce", stats)
	}
}

func TestRejectedTokenDoesNotConsumeNonce(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	expired := mustIssueToken(t, g, "sender-a", "nonce-shared", tokenNow.Add(-time.Hour))
	if _, err := g.ValidateToken(expired); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("expired token error = %v, want ErrTokenRejected", err)
	}
	fresh := mustIssueToken(t, g, "sender-a", "nonce-shared", tokenNow)
	mustValidateToken(t, g, fresh)
	if stats := g.Stats(); stats.Accepted != 1 || stats.ConsumedNonces != 1 {
		t.Fatalf("stats = %+v, want the failed attempt not to consume the nonce", stats)
	}
}

func TestValidateRejectsEmptyNonce(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	token := impl.UsernameToken{SenderID: "sender-a", Nonce: "", CreatedAt: tokenNow, Digest: "abc"}
	if _, err := g.ValidateToken(token); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("empty nonce error = %v, want ErrTokenRejected", err)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.ConsumedNonces != 0 {
		t.Fatalf("stats = %+v, want no acceptance", stats)
	}
}

func TestPruneNoncesByCreationCutoff(t *testing.T) {
	g := newTokenGuard(10 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	older := mustIssueToken(t, g, "sender-a", "nonce-old", tokenNow.Add(-8*time.Minute))
	newer := mustIssueToken(t, g, "sender-a", "nonce-new", tokenNow.Add(-time.Minute))
	mustValidateToken(t, g, older)
	mustValidateToken(t, g, newer)
	if removed := g.PruneNonces(newer.CreatedAt); removed != 1 {
		t.Fatalf("PruneNonces(%v) = %d, want 1", newer.CreatedAt, removed)
	}
	if stats := g.Stats(); stats.ConsumedNonces != 1 {
		t.Fatalf("consumed nonces after prune = %d, want 1", stats.ConsumedNonces)
	}
	if _, err := g.ValidateToken(newer); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("replay after prune error = %v, want ErrTokenRejected", err)
	}
	mustValidateToken(t, g, older)
}

func TestUnregisterSenderClearsItsRecords(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	mustRegisterSender(t, g, "sender-b", "pw-b")
	tokenA := mustIssueToken(t, g, "sender-a", "nonce-a", tokenNow)
	tokenB := mustIssueToken(t, g, "sender-b", "nonce-b", tokenNow)
	mustValidateToken(t, g, tokenA)
	mustValidateToken(t, g, tokenB)
	if err := g.UnregisterSender("sender-a"); err != nil {
		t.Fatalf("UnregisterSender failed: %v", err)
	}
	stats := g.Stats()
	if stats.Senders != 1 || stats.ConsumedNonces != 1 {
		t.Fatalf("stats after unregister = %+v, want one sender and one nonce", stats)
	}
	if _, err := g.ValidateToken(tokenA); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("token of removed sender error = %v, want ErrTokenRejected", err)
	}
	if err := g.UnregisterSender("sender-a"); !errors.Is(err, impl.ErrSenderUnknown) {
		t.Fatalf("second unregister error = %v, want ErrSenderUnknown", err)
	}
	freshB := mustIssueToken(t, g, "sender-b", "nonce-b2", tokenNow)
	mustValidateToken(t, g, freshB)
}

func TestConcurrentValidationAcceptsOnce(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	token := mustIssueToken(t, g, "sender-a", "nonce-1", tokenNow)

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.ValidateToken(token)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrTokenRejected):
			rejected++
		default:
			t.Fatalf("unexpected validation error: %v", err)
		}
	}
	if accepted != 1 || rejected != workers-1 {
		t.Fatalf("accepted/rejected = %d/%d, want 1/%d", accepted, rejected, workers-1)
	}
	stats := g.Stats()
	if stats.Accepted != 1 || stats.Rejected != workers-1 || stats.ConsumedNonces != 1 {
		t.Fatalf("stats = %+v, want one acceptance", stats)
	}
}

func TestSnapshotRestorePreservesConsumption(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	mustRegisterSender(t, g, "sender-b", "pw-b")
	token := mustIssueToken(t, g, "sender-a", "nonce-1", tokenNow)
	mustValidateToken(t, g, token)
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTokenGuard(5 * time.Minute)
	restored.SetNow(tokenNow)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if _, err := restored.ValidateToken(token); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("replay after restore error = %v, want ErrTokenRejected", err)
	}
	fresh := mustIssueToken(t, restored, "sender-b", "nonce-2", tokenNow)
	mustValidateToken(t, restored, fresh)
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newTokenGuard(5 * time.Minute)
	mustRegisterSender(t, g, "sender-a", "pw-a")
	token := mustIssueToken(t, g, "sender-a", "nonce-1", tokenNow)
	mustValidateToken(t, g, token)
	before := g.Stats()
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, err := g.ValidateToken(token); !errors.Is(err, impl.ErrTokenRejected) {
		t.Fatalf("replay after bad restore error = %v, want ErrTokenRejected", err)
	}
}
