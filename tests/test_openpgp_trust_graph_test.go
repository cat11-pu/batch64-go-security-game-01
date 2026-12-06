package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-16"
)

var trustNow = time.Date(2026, 9, 21, 9, 0, 0, 0, time.UTC)

func newTrustGraph(maxDepth, maxSignatures int) *impl.OpenpgpTrustGraph {
	g := impl.NewOpenpgpTrustGraph(impl.TrustConfig{
		MaxDepth:             maxDepth,
		MaxSignaturesPerNode: maxSignatures,
	})
	g.SetNow(trustNow)
	return g
}

func mustTrustKey(t *testing.T, g *impl.OpenpgpTrustGraph, keyID string, expiresAt time.Time) {
	t.Helper()
	if err := g.AddKey(keyID, expiresAt); err != nil {
		t.Fatalf("AddKey(%q) failed: %v", keyID, err)
	}
}

func mustTrustAnchor(t *testing.T, g *impl.OpenpgpTrustGraph, keyID string) {
	t.Helper()
	if err := g.AddTrustAnchor(keyID); err != nil {
		t.Fatalf("AddTrustAnchor(%q) failed: %v", keyID, err)
	}
}

func mustTrustSignature(t *testing.T, g *impl.OpenpgpTrustGraph, signer, target string) {
	t.Helper()
	if err := g.AddSignature(signer, target); err != nil {
		t.Fatalf("AddSignature(%q, %q) failed: %v", signer, target, err)
	}
}

func equalStrings(got, want []string) bool {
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

func TestAddKeyValidatesAndRejectsDuplicates(t *testing.T) {
	g := newTrustGraph(3, 4)
	if err := g.AddKey(" ", trustNow.Add(time.Hour)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank key error = %v, want ErrInvalidRequest", err)
	}
	if err := g.AddKey("key-a", trustNow); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("expiry equal to clock error = %v, want ErrInvalidRequest", err)
	}
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	if err := g.AddKey("key-a", trustNow.Add(2*time.Hour)); !errors.Is(err, impl.ErrKeyExists) {
		t.Fatalf("duplicate key error = %v, want ErrKeyExists", err)
	}
	if stats := g.Stats(); stats.Keys != 1 {
		t.Fatalf("keys = %d, want 1", stats.Keys)
	}
}

func TestAddTrustAnchorRequiresRegisteredKey(t *testing.T) {
	g := newTrustGraph(3, 4)
	if err := g.AddTrustAnchor("key-ghost"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown anchor error = %v, want ErrKeyNotFound", err)
	}
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	if err := g.AddTrustAnchor("key-a"); err != nil {
		t.Fatalf("AddTrustAnchor failed: %v", err)
	}
	if err := g.AddTrustAnchor("key-a"); err != nil {
		t.Fatalf("idempotent AddTrustAnchor failed: %v", err)
	}
	if stats := g.Stats(); stats.Anchors != 1 {
		t.Fatalf("anchors = %d, want 1", stats.Anchors)
	}
	if err := g.RemoveTrustAnchor("key-a"); err != nil {
		t.Fatalf("RemoveTrustAnchor failed: %v", err)
	}
	if err := g.RemoveTrustAnchor("key-a"); !errors.Is(err, impl.ErrAnchorNotFound) {
		t.Fatalf("second removal error = %v, want ErrAnchorNotFound", err)
	}
	if err := g.RemoveTrustAnchor("key-b"); !errors.Is(err, impl.ErrAnchorNotFound) {
		t.Fatalf("non-anchor removal error = %v, want ErrAnchorNotFound", err)
	}
	if stats := g.Stats(); stats.Anchors != 0 {
		t.Fatalf("anchors = %d, want 0", stats.Anchors)
	}
}

func TestAddSignatureRequiresBothRegisteredKeys(t *testing.T) {
	g := newTrustGraph(3, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	if err := g.AddSignature("key-a", "key-ghost"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown target error = %v, want ErrKeyNotFound", err)
	}
	if err := g.AddSignature("key-ghost", "key-b"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown signer error = %v, want ErrKeyNotFound", err)
	}
	if err := g.AddSignature(" ", "key-b"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank signer error = %v, want ErrInvalidRequest", err)
	}
	mustTrustSignature(t, g, "key-a", "key-b")
	edges := g.SignaturesOf("key-a")
	if len(edges) != 1 {
		t.Fatalf("signatures of key-a = %d, want 1", len(edges))
	}
	if edges[0].SignerKeyID != "key-a" || edges[0].TargetKeyID != "key-b" || edges[0].Revoked {
		t.Fatalf("edge = %+v, want an active key-a -> key-b edge", edges[0])
	}
	if edges := g.SignaturesOf("key-b"); len(edges) != 0 {
		t.Fatalf("signatures of key-b = %d, want 0", len(edges))
	}
}

func TestEvaluateRejectsUnreachableKey(t *testing.T) {
	g := newTrustGraph(4, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-c", trustNow.Add(time.Hour))
	mustTrustAnchor(t, g, "key-a")
	mustTrustSignature(t, g, "key-b", "key-c")
	result, err := g.Evaluate("key-c")
	if err != nil {
		t.Fatalf("Evaluate(key-c) error = %v, want nil", err)
	}
	if result.Valid {
		t.Fatalf("key-c result = %+v, want invalid without an anchor path", result)
	}
	if len(result.Path) != 0 {
		t.Fatalf("key-c path = %v, want empty", result.Path)
	}
	anchor, err := g.Evaluate("key-a")
	if err != nil || !anchor.Valid || anchor.Depth != 0 {
		t.Fatalf("anchor result = %+v/%v, want valid depth 0", anchor, err)
	}
	if _, err := g.Evaluate("key-ghost"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown key error = %v, want ErrKeyNotFound", err)
	}
}

func TestEvaluatePropagatesFromAnchor(t *testing.T) {
	g := newTrustGraph(4, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-c", trustNow.Add(time.Hour))
	mustTrustAnchor(t, g, "key-a")
	mustTrustSignature(t, g, "key-a", "key-b")
	mustTrustSignature(t, g, "key-b", "key-c")
	result, err := g.Evaluate("key-c")
	if err != nil {
		t.Fatalf("Evaluate(key-c) error = %v, want nil", err)
	}
	if !result.Valid || result.Depth != 2 {
		t.Fatalf("key-c result = %+v, want valid depth 2", result)
	}
	if !equalStrings(result.Path, []string{"key-a", "key-b", "key-c"}) {
		t.Fatalf("key-c path = %v, want the anchor chain", result.Path)
	}

	reordered := newTrustGraph(4, 4)
	mustTrustKey(t, reordered, "key-c", trustNow.Add(time.Hour))
	mustTrustKey(t, reordered, "key-b", trustNow.Add(time.Hour))
	mustTrustKey(t, reordered, "key-a", trustNow.Add(time.Hour))
	mustTrustAnchor(t, reordered, "key-a")
	mustTrustSignature(t, reordered, "key-b", "key-c")
	mustTrustSignature(t, reordered, "key-a", "key-b")
	again, err := reordered.Evaluate("key-c")
	if err != nil || !again.Valid {
		t.Fatalf("reordered key-c result = %+v/%v, want valid", again, err)
	}
	if !equalStrings(again.Path, result.Path) {
		t.Fatalf("reordered path = %v, want %v", again.Path, result.Path)
	}
}

func TestEvaluateRespectsDepthLimit(t *testing.T) {
	g := newTrustGraph(1, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-c", trustNow.Add(time.Hour))
	mustTrustAnchor(t, g, "key-a")
	mustTrustSignature(t, g, "key-a", "key-b")
	mustTrustSignature(t, g, "key-b", "key-c")
	near, err := g.Evaluate("key-b")
	if err != nil || !near.Valid || near.Depth != 1 {
		t.Fatalf("key-b result = %+v/%v, want valid depth 1", near, err)
	}
	far, err := g.Evaluate("key-c")
	if err != nil {
		t.Fatalf("Evaluate(key-c) error = %v, want nil", err)
	}
	if far.Valid {
		t.Fatalf("key-c result = %+v, want invalid beyond the depth bound", far)
	}
	if valid := g.ValidKeys(); !equalStrings(valid, []string{"key-a", "key-b"}) {
		t.Fatalf("ValidKeys = %v, want [key-a key-b]", valid)
	}
}

func TestSignatureBudgetCapsOutgoingSignatures(t *testing.T) {
	g := newTrustGraph(4, 1)
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-c", trustNow.Add(time.Hour))
	mustTrustAnchor(t, g, "key-a")
	mustTrustSignature(t, g, "key-a", "key-b")
	if err := g.AddSignature("key-a", "key-c"); !errors.Is(err, impl.ErrSignatureBudget) {
		t.Fatalf("second signature error = %v, want ErrSignatureBudget", err)
	}
	if stats := g.Stats(); stats.ActiveSignatures != 1 {
		t.Fatalf("active signatures = %d, want 1", stats.ActiveSignatures)
	}
	if result, err := g.Evaluate("key-c"); err != nil || result.Valid {
		t.Fatalf("key-c result = %+v/%v, want invalid", result, err)
	}
}

func TestRevokeSignatureInvalidatesDownstream(t *testing.T) {
	g := newTrustGraph(4, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-c", trustNow.Add(time.Hour))
	mustTrustAnchor(t, g, "key-a")
	mustTrustSignature(t, g, "key-a", "key-b")
	mustTrustSignature(t, g, "key-b", "key-c")
	if result, err := g.Evaluate("key-c"); err != nil || !result.Valid {
		t.Fatalf("key-c before revocation = %+v/%v, want valid", result, err)
	}
	if err := g.RevokeSignature("key-a", "key-b"); err != nil {
		t.Fatalf("RevokeSignature failed: %v", err)
	}
	direct, err := g.Evaluate("key-b")
	if err != nil {
		t.Fatalf("Evaluate(key-b) error = %v, want nil", err)
	}
	if direct.Valid {
		t.Fatalf("key-b result = %+v, want invalid after revocation", direct)
	}
	downstream, err := g.Evaluate("key-c")
	if err != nil {
		t.Fatalf("Evaluate(key-c) error = %v, want nil", err)
	}
	if downstream.Valid {
		t.Fatalf("key-c result = %+v, want invalid after revocation", downstream)
	}
	stats := g.Stats()
	if stats.ActiveSignatures != 1 || stats.RevokedSignatures != 1 {
		t.Fatalf("signature counters = %+v, want one active and one revoked", stats)
	}
}

func TestRevokeUnknownSignatureFails(t *testing.T) {
	g := newTrustGraph(4, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	mustTrustSignature(t, g, "key-a", "key-b")
	if err := g.RevokeSignature("key-ghost", "key-b"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("unknown signer error = %v, want ErrKeyNotFound", err)
	}
	if err := g.RevokeSignature("key-b", "key-a"); !errors.Is(err, impl.ErrSignatureNotFound) {
		t.Fatalf("missing edge error = %v, want ErrSignatureNotFound", err)
	}
	if err := g.RevokeSignature("key-a", "key-b"); err != nil {
		t.Fatalf("RevokeSignature failed: %v", err)
	}
	if err := g.RevokeSignature("key-a", "key-b"); !errors.Is(err, impl.ErrSignatureRevoked) {
		t.Fatalf("double revocation error = %v, want ErrSignatureRevoked", err)
	}
	if stats := g.Stats(); stats.RevokedSignatures != 1 {
		t.Fatalf("revoked signatures = %d, want 1", stats.RevokedSignatures)
	}
}

func TestEvaluateRejectsExpiredKey(t *testing.T) {
	g := newTrustGraph(4, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(2*time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	mustTrustAnchor(t, g, "key-a")
	mustTrustSignature(t, g, "key-a", "key-b")
	if result, err := g.Evaluate("key-b"); err != nil || !result.Valid {
		t.Fatalf("key-b before expiry = %+v/%v, want valid", result, err)
	}
	g.SetNow(trustNow.Add(time.Hour))
	expired, err := g.Evaluate("key-b")
	if err != nil {
		t.Fatalf("Evaluate(key-b) error = %v, want nil", err)
	}
	if expired.Valid {
		t.Fatalf("key-b result = %+v, want invalid at its expiry instant", expired)
	}
	if anchor, err := g.Evaluate("key-a"); err != nil || !anchor.Valid {
		t.Fatalf("key-a result = %+v/%v, want still valid", anchor, err)
	}
}

func TestValidKeysSortedAndFiltersExpired(t *testing.T) {
	g := newTrustGraph(4, 4)
	mustTrustKey(t, g, "key-zeta", trustNow.Add(2*time.Hour))
	mustTrustKey(t, g, "key-alpha", trustNow.Add(2*time.Hour))
	mustTrustKey(t, g, "key-mike", trustNow.Add(30*time.Minute))
	mustTrustAnchor(t, g, "key-alpha")
	mustTrustSignature(t, g, "key-alpha", "key-zeta")
	mustTrustSignature(t, g, "key-zeta", "key-mike")
	if valid := g.ValidKeys(); !equalStrings(valid, []string{"key-alpha", "key-mike", "key-zeta"}) {
		t.Fatalf("ValidKeys = %v, want ascending trusted keys", valid)
	}
	g.SetNow(trustNow.Add(time.Hour))
	if valid := g.ValidKeys(); !equalStrings(valid, []string{"key-alpha", "key-zeta"}) {
		t.Fatalf("ValidKeys after expiry = %v, want expired key removed", valid)
	}
}

func TestStatsTracksActiveAndRevoked(t *testing.T) {
	g := newTrustGraph(4, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-c", trustNow.Add(time.Hour))
	mustTrustAnchor(t, g, "key-a")
	mustTrustSignature(t, g, "key-a", "key-b")
	mustTrustSignature(t, g, "key-b", "key-c")
	if err := g.RevokeSignature("key-a", "key-b"); err != nil {
		t.Fatalf("RevokeSignature failed: %v", err)
	}
	stats := g.Stats()
	if stats.Keys != 3 || stats.Anchors != 1 {
		t.Fatalf("graph counters = %+v, want three keys and one anchor", stats)
	}
	if stats.ActiveSignatures != 1 || stats.RevokedSignatures != 1 {
		t.Fatalf("signature counters = %+v, want one active and one revoked", stats)
	}
	if stats.ValidKeys != 1 {
		t.Fatalf("valid keys = %d, want only the anchor", stats.ValidKeys)
	}
}

func TestSnapshotRestorePreservesGraph(t *testing.T) {
	g := newTrustGraph(4, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(2*time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(2*time.Hour))
	mustTrustKey(t, g, "key-c", trustNow.Add(2*time.Hour))
	mustTrustAnchor(t, g, "key-a")
	mustTrustSignature(t, g, "key-a", "key-b")
	mustTrustSignature(t, g, "key-b", "key-c")
	if err := g.RevokeSignature("key-b", "key-c"); err != nil {
		t.Fatalf("RevokeSignature failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newTrustGraph(4, 4)
	mustTrustKey(t, restored, "key-extra", trustNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if _, err := restored.Evaluate("key-extra"); !errors.Is(err, impl.ErrKeyNotFound) {
		t.Fatalf("restore kept a key outside the snapshot: %v", err)
	}
	result, err := restored.Evaluate("key-b")
	if err != nil || !result.Valid || !equalStrings(result.Path, []string{"key-a", "key-b"}) {
		t.Fatalf("restored key-b result = %+v/%v, want anchor path", result, err)
	}
	if downstream, err := restored.Evaluate("key-c"); err != nil || downstream.Valid {
		t.Fatalf("restored key-c result = %+v/%v, want invalid after revoked edge", downstream, err)
	}
	if valid := restored.ValidKeys(); !equalStrings(valid, []string{"key-a", "key-b"}) {
		t.Fatalf("restored ValidKeys = %v, want [key-a key-b]", valid)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	g := newTrustGraph(4, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	mustTrustAnchor(t, g, "key-a")
	mustTrustSignature(t, g, "key-a", "key-b")
	before := g.Stats()
	if err := g.Restore([]byte("not-a-trust-graph")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if result, err := g.Evaluate("key-b"); err != nil || !result.Valid {
		t.Fatalf("key-b after rejected restore = %+v/%v, want valid", result, err)
	}
}

func TestConcurrentRevokeAndEvaluate(t *testing.T) {
	g := newTrustGraph(4, 4)
	mustTrustKey(t, g, "key-a", trustNow.Add(time.Hour))
	mustTrustKey(t, g, "key-b", trustNow.Add(time.Hour))
	mustTrustAnchor(t, g, "key-a")
	mustTrustSignature(t, g, "key-a", "key-b")

	const workers = 24
	var wg sync.WaitGroup
	results := make(chan impl.TrustResult, workers)
	errs := make(chan error, workers+1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := g.RevokeSignature("key-a", "key-b"); err != nil {
			errs <- err
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			result, err := g.Evaluate("key-b")
			if err != nil {
				errs <- err
				return
			}
			results <- result
		}()
	}
	wg.Wait()
	close(results)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent evaluate error = %v, want nil", err)
	}
	for result := range results {
		if result.Valid && (len(result.Path) == 0 || result.Path[0] != "key-a") {
			t.Fatalf("torn result = %+v, want a complete anchor path when valid", result)
		}
		if !result.Valid && len(result.Path) != 0 {
			t.Fatalf("torn result = %+v, want no path when invalid", result)
		}
	}
	final, err := g.Evaluate("key-b")
	if err != nil {
		t.Fatalf("final Evaluate error = %v, want nil", err)
	}
	if final.Valid {
		t.Fatalf("final key-b result = %+v, want invalid after revocation", final)
	}
	if stats := g.Stats(); stats.RevokedSignatures != 1 || stats.ActiveSignatures != 0 {
		t.Fatalf("stats after concurrent revocation = %+v, want one revoked edge", stats)
	}
}
