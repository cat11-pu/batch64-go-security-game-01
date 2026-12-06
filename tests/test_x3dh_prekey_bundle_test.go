package task

import (
	"errors"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-17"
)

var prekeyNow = time.Date(2026, 9, 22, 10, 0, 0, 0, time.UTC)

func acceptPrekeySignature(identityKey, signedPreKey, signature string) bool {
	return signature == "sig-ok"
}

func newPrekeyBundle(max int) *impl.X3dhPrekeyBundle {
	b := impl.NewX3dhPrekeyBundle(impl.PrekeyConfig{
		MaxOneTime: max,
		Verify:     acceptPrekeySignature,
	})
	b.SetNow(prekeyNow)
	return b
}

func mustPublishBundle(t *testing.T, b *impl.X3dhPrekeyBundle, identityKey, signedPreKey, signature string, oneTime []string) {
	t.Helper()
	if err := b.Publish(identityKey, signedPreKey, signature, oneTime); err != nil {
		t.Fatalf("Publish(%q) failed: %v", identityKey, err)
	}
}

func mustClaimBundle(t *testing.T, b *impl.X3dhPrekeyBundle, identityKey string) impl.PrekeyBundle {
	t.Helper()
	bundle, err := b.Claim(identityKey)
	if err != nil {
		t.Fatalf("Claim(%q) failed: %v", identityKey, err)
	}
	return bundle
}

func TestPublishValidatesAndRejectsDuplicates(t *testing.T) {
	b := newPrekeyBundle(4)
	if err := b.Publish(" ", "spk-1", "sig-ok", []string{"ot-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank identity error = %v, want ErrInvalidRequest", err)
	}
	if err := b.Publish("id-1", "", "sig-ok", []string{"ot-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank signed prekey error = %v, want ErrInvalidRequest", err)
	}
	if err := b.Publish("id-1", "spk-1", "", []string{"ot-1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank signature error = %v, want ErrInvalidRequest", err)
	}
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1", "ot-2"})
	if err := b.Publish("id-1", "spk-2", "sig-ok", nil); !errors.Is(err, impl.ErrBundleExists) {
		t.Fatalf("duplicate publish error = %v, want ErrBundleExists", err)
	}
	if stats := b.Stats(); stats.Bundles != 1 {
		t.Fatalf("bundles = %d, want 1", stats.Bundles)
	}
	if remaining := b.Remaining("id-1"); remaining != 2 {
		t.Fatalf("remaining = %d, want 2", remaining)
	}
}

func TestPublishRejectsBudgetExceeded(t *testing.T) {
	b := newPrekeyBundle(2)
	if err := b.Publish("id-1", "spk-1", "sig-ok", []string{"ot-1", "ot-2", "ot-3"}); !errors.Is(err, impl.ErrPrekeyBudget) {
		t.Fatalf("over-budget publish error = %v, want ErrPrekeyBudget", err)
	}
	if stats := b.Stats(); stats.Bundles != 0 {
		t.Fatalf("bundles after rejected publish = %d, want 0", stats.Bundles)
	}
	if remaining := b.Remaining("id-1"); remaining != 0 {
		t.Fatalf("remaining after rejected publish = %d, want 0", remaining)
	}
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1", "ot-2"})
	if err := b.Refill("id-1", []string{"ot-3"}); !errors.Is(err, impl.ErrPrekeyBudget) {
		t.Fatalf("over-budget refill error = %v, want ErrPrekeyBudget", err)
	}
}

func TestPublishRejectsBlankOneTimeKey(t *testing.T) {
	b := newPrekeyBundle(4)
	if err := b.Publish("id-1", "spk-1", "sig-ok", []string{"ot-1", " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank one-time key error = %v, want ErrInvalidRequest", err)
	}
	if stats := b.Stats(); stats.Bundles != 0 {
		t.Fatalf("bundles after invalid publish = %d, want 0", stats.Bundles)
	}
	if remaining := b.Remaining("id-1"); remaining != 0 {
		t.Fatalf("remaining after invalid publish = %d, want 0", remaining)
	}
}

func TestClaimRejectsUnknownBundle(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1"})
	if _, err := b.Claim("id-ghost"); !errors.Is(err, impl.ErrBundleNotFound) {
		t.Fatalf("unknown claim error = %v, want ErrBundleNotFound", err)
	}
	if err := b.Consume("id-ghost", 1); !errors.Is(err, impl.ErrBundleNotFound) {
		t.Fatalf("unknown consume error = %v, want ErrBundleNotFound", err)
	}
	if err := b.Refill("id-ghost", []string{"ot-1"}); !errors.Is(err, impl.ErrBundleNotFound) {
		t.Fatalf("unknown refill error = %v, want ErrBundleNotFound", err)
	}
	if err := b.RotateSignedPrekey("id-ghost", "spk-2", "sig-ok"); !errors.Is(err, impl.ErrBundleNotFound) {
		t.Fatalf("unknown rotation error = %v, want ErrBundleNotFound", err)
	}
	if remaining := b.Remaining("id-ghost"); remaining != 0 {
		t.Fatalf("unknown remaining = %d, want 0", remaining)
	}
}

func TestClaimRequiresSignedPrekeyVerification(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-bad", []string{"ot-1", "ot-2"})
	if _, err := b.Claim("id-1"); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("bad signature claim error = %v, want ErrBadSignature", err)
	}
	if remaining := b.Remaining("id-1"); remaining != 2 {
		t.Fatalf("remaining after rejected claim = %d, want 2", remaining)
	}
	if err := b.Consume("id-1", 1); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("bad signature consume error = %v, want ErrBadSignature", err)
	}
	if remaining := b.Remaining("id-1"); remaining != 2 {
		t.Fatalf("remaining after rejected consume = %d, want 2", remaining)
	}
	stats := b.Stats()
	if stats.Claims != 0 || stats.Consumed != 0 || stats.FailedSignature != 2 {
		t.Fatalf("stats after rejected claims = %+v, want zero claims and two failures", stats)
	}
}

func TestRotateSignedPrekeyValidatesBundle(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1"})
	if err := b.RotateSignedPrekey("id-1", "", "sig-ok"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank rotated prekey error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RotateSignedPrekey("id-1", "spk-2", ""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank rotated signature error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RotateSignedPrekey("id-1", "spk-2", "sig-ok"); err != nil {
		t.Fatalf("RotateSignedPrekey failed: %v", err)
	}
	if stats := b.Stats(); stats.Bundles != 1 {
		t.Fatalf("bundles after rotation = %d, want 1", stats.Bundles)
	}
	if remaining := b.Remaining("id-1"); remaining != 1 {
		t.Fatalf("remaining after rotation = %d, want 1", remaining)
	}
}

func TestClaimConsumesSequentialDistinctIdentifiers(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1", "ot-2", "ot-3"})
	for i, wantID := range []int{1, 2, 3} {
		bundle := mustClaimBundle(t, b, "id-1")
		if bundle.OneTimePreKeyID != wantID {
			t.Fatalf("claim %d identifier = %d, want %d", i, bundle.OneTimePreKeyID, wantID)
		}
		if bundle.OneTimePreKey != []string{"ot-1", "ot-2", "ot-3"}[i] {
			t.Fatalf("claim %d key = %q, want the published key", i, bundle.OneTimePreKey)
		}
		if bundle.Remaining != 2-i {
			t.Fatalf("claim %d remaining = %d, want %d", i, bundle.Remaining, 2-i)
		}
		if bundle.SignedPreKey != "spk-1" || bundle.Signature != "sig-ok" {
			t.Fatalf("claim %d bundle = %+v, want the signed prekey", i, bundle)
		}
		if !bundle.CreatedAt.Equal(prekeyNow) {
			t.Fatalf("claim %d created at = %v, want %v", i, bundle.CreatedAt, prekeyNow)
		}
	}
	stats := b.Stats()
	if stats.Claims != 3 || stats.Consumed != 3 || stats.Exhausted != 0 {
		t.Fatalf("claim stats = %+v, want three claims and three consumed keys", stats)
	}
}

func TestClaimWhenExhaustedOmitsOneTimeKey(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1"})
	first := mustClaimBundle(t, b, "id-1")
	if first.OneTimePreKeyID != 1 || first.Remaining != 0 {
		t.Fatalf("first claim = %+v, want the only one-time key", first)
	}
	second := mustClaimBundle(t, b, "id-1")
	if second.OneTimePreKeyID != 0 || second.OneTimePreKey != "" {
		t.Fatalf("exhausted claim = %+v, want no one-time key", second)
	}
	if second.SignedPreKey != "spk-1" || second.Remaining != 0 {
		t.Fatalf("exhausted claim = %+v, want the signed prekey and zero remaining", second)
	}
	stats := b.Stats()
	if stats.Exhausted != 1 || stats.Consumed != 1 || stats.Claims != 2 {
		t.Fatalf("stats = %+v, want one exhausted claim", stats)
	}
}

func TestConsumeMarksIdentifierAndRejectsRepeat(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1", "ot-2"})
	if err := b.Consume("id-1", 1); err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	if !b.IsConsumed("id-1", 1) {
		t.Fatal("IsConsumed missed the consumed key")
	}
	if remaining := b.Remaining("id-1"); remaining != 1 {
		t.Fatalf("remaining = %d, want 1", remaining)
	}
	if err := b.Consume("id-1", 1); !errors.Is(err, impl.ErrPrekeyConsumed) {
		t.Fatalf("repeat consume error = %v, want ErrPrekeyConsumed", err)
	}
	bundle := mustClaimBundle(t, b, "id-1")
	if bundle.OneTimePreKeyID != 2 {
		t.Fatalf("claim after explicit consume = %+v, want identifier 2", bundle)
	}
	if stats := b.Stats(); stats.Consumed != 2 || stats.Claims != 1 {
		t.Fatalf("stats = %+v, want two consumed keys", stats)
	}
}

func TestConsumeRejectsUnknownIdentifier(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1", "ot-2"})
	for _, id := range []int{0, 3, -1} {
		if err := b.Consume("id-1", id); !errors.Is(err, impl.ErrPrekeyNotFound) {
			t.Fatalf("Consume(%d) error = %v, want ErrPrekeyNotFound", id, err)
		}
	}
	if remaining := b.Remaining("id-1"); remaining != 2 {
		t.Fatalf("remaining = %d, want 2", remaining)
	}
}

func TestRefillAddsDistinctIdentifiers(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1"})
	first := mustClaimBundle(t, b, "id-1")
	if err := b.Refill("id-1", []string{"ot-2", "ot-3"}); err != nil {
		t.Fatalf("Refill failed: %v", err)
	}
	if remaining := b.Remaining("id-1"); remaining != 2 {
		t.Fatalf("remaining after refill = %d, want 2", remaining)
	}
	second := mustClaimBundle(t, b, "id-1")
	if second.OneTimePreKeyID <= first.OneTimePreKeyID {
		t.Fatalf("refilled identifier = %d, want it after %d", second.OneTimePreKeyID, first.OneTimePreKeyID)
	}
	if !b.IsConsumed("id-1", first.OneTimePreKeyID) || !b.IsConsumed("id-1", second.OneTimePreKeyID) {
		t.Fatal("refill lost consumption records")
	}
	if err := b.Refill("id-1", []string{""}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank refill error = %v, want ErrInvalidRequest", err)
	}
}

func TestIsConsumedTracksState(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1", "ot-2"})
	if b.IsConsumed("id-1", 1) {
		t.Fatal("IsConsumed reported an unconsumed key")
	}
	if b.IsConsumed("id-1", 3) {
		t.Fatal("IsConsumed reported an identifier that was never published")
	}
	if b.IsConsumed("id-ghost", 1) {
		t.Fatal("IsConsumed reported a key of an unknown bundle")
	}
	if err := b.Consume("id-1", 1); err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	if !b.IsConsumed("id-1", 1) {
		t.Fatal("IsConsumed missed the consumed key")
	}
	if b.IsConsumed("id-1", 2) {
		t.Fatal("IsConsumed reported an unconsumed neighbour")
	}
}

func TestStatsCountsClaimsAndFailures(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1", "ot-2"})
	mustPublishBundle(t, b, "id-2", "spk-2", "sig-bad", []string{"ot-3"})
	mustClaimBundle(t, b, "id-1")
	if _, err := b.Claim("id-2"); !errors.Is(err, impl.ErrBadSignature) {
		t.Fatalf("bad signature claim error = %v, want ErrBadSignature", err)
	}
	stats := b.Stats()
	if stats.Bundles != 2 || stats.Claims != 1 || stats.Consumed != 1 || stats.FailedSignature != 1 || stats.Exhausted != 0 {
		t.Fatalf("stats = %+v, want one successful claim and one signature failure", stats)
	}
}

func TestSnapshotRestorePreservesBundles(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1", "ot-2", "ot-3"})
	if err := b.Consume("id-1", 1); err != nil {
		t.Fatalf("Consume failed: %v", err)
	}
	mustPublishBundle(t, b, "id-2", "spk-2", "sig-ok", []string{"ot-4"})
	mustClaimBundle(t, b, "id-2")
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPrekeyBundle(4)
	restored.SetNow(prekeyNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().MaxOneTime != b.Config().MaxOneTime {
		t.Fatalf("restored bound = %d, want %d", restored.Config().MaxOneTime, b.Config().MaxOneTime)
	}
	if restored.Stats() != b.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), b.Stats())
	}
	if remaining := restored.Remaining("id-1"); remaining != 2 {
		t.Fatalf("restored remaining = %d, want 2", remaining)
	}
	if !restored.IsConsumed("id-1", 1) {
		t.Fatal("restore lost the consumption record")
	}
	bundle := mustClaimBundle(t, restored, "id-1")
	if bundle.OneTimePreKeyID != 2 {
		t.Fatalf("claim after restore = %+v, want identifier 2", bundle)
	}
	exhausted := mustClaimBundle(t, restored, "id-2")
	if exhausted.OneTimePreKeyID != 0 || exhausted.SignedPreKey != "spk-2" {
		t.Fatalf("exhausted bundle after restore = %+v, want the signed prekey only", exhausted)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	b := newPrekeyBundle(4)
	mustPublishBundle(t, b, "id-1", "spk-1", "sig-ok", []string{"ot-1"})
	before := b.Stats()
	if err := b.Restore([]byte("not-a-prekey-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := b.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if remaining := b.Remaining("id-1"); remaining != 1 {
		t.Fatalf("remaining after rejected restore = %d, want 1", remaining)
	}
	bundle := mustClaimBundle(t, b, "id-1")
	if bundle.OneTimePreKeyID != 1 {
		t.Fatalf("claim after rejected restore = %+v, want identifier 1", bundle)
	}
}
