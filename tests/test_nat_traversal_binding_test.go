package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-net-04"
)

var (
	natLocal  = impl.AddressPair{IP: "10.0.0.5", Port: 4000}
	natRemote = impl.AddressPair{IP: "203.0.113.9", Port: 4500}
)

func newNat(t *testing.T) *impl.NatTraversalBinding {
	t.Helper()
	b, err := impl.NewNatTraversalBinding(impl.NatConfig{MinFloatingPort: 6000, MaxFloatingPort: 6050})
	if err != nil {
		t.Fatalf("NewNatTraversalBinding = %v, want nil", err)
	}
	if b == nil {
		t.Fatal("NewNatTraversalBinding returned nil")
	}
	return b
}

func mustEstablish(t *testing.T, b *impl.NatTraversalBinding, tunnelID string, local, remote impl.AddressPair) impl.TunnelBinding {
	t.Helper()
	binding, err := b.Establish(tunnelID, local, remote)
	if err != nil {
		t.Fatalf("Establish(%q) = %v, want nil", tunnelID, err)
	}
	return binding
}

func mustDigest(t *testing.T, b *impl.NatTraversalBinding, local, remote impl.AddressPair) string {
	t.Helper()
	digest, err := b.ProbeDigest(local, remote)
	if err != nil {
		t.Fatalf("ProbeDigest(%+v, %+v) = %v, want nil", local, remote, err)
	}
	if digest == "" {
		t.Fatal("ProbeDigest returned an empty digest")
	}
	return digest
}

func TestNewRejectsInvalidConfig(t *testing.T) {
	if _, err := impl.NewNatTraversalBinding(impl.NatConfig{MinFloatingPort: 6000, MaxFloatingPort: 6050}); err != nil {
		t.Fatalf("valid config error = %v, want nil", err)
	}
	cases := []impl.NatConfig{
		{MinFloatingPort: 0, MaxFloatingPort: 6050},
		{MinFloatingPort: -1, MaxFloatingPort: 6050},
		{MinFloatingPort: 6050, MaxFloatingPort: 6000},
	}
	for _, cfg := range cases {
		if _, err := impl.NewNatTraversalBinding(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
}

func TestProbeDigestCoversBothPairs(t *testing.T) {
	b := newNat(t)
	base := mustDigest(t, b, natLocal, natRemote)
	if again := mustDigest(t, b, natLocal, natRemote); again != base {
		t.Fatalf("digest is not deterministic: %q vs %q", again, base)
	}
	if got := mustDigest(t, b, impl.AddressPair{IP: "10.0.0.6", Port: 4000}, natRemote); got == base {
		t.Fatal("changing the local address did not change the digest")
	}
	if got := mustDigest(t, b, impl.AddressPair{IP: "10.0.0.5", Port: 4001}, natRemote); got == base {
		t.Fatal("changing the local port did not change the digest")
	}
	if got := mustDigest(t, b, natLocal, impl.AddressPair{IP: "203.0.113.10", Port: 4500}); got == base {
		t.Fatal("changing the remote address did not change the digest")
	}
	if got := mustDigest(t, b, natLocal, impl.AddressPair{IP: "203.0.113.9", Port: 4501}); got == base {
		t.Fatal("changing the remote port did not change the digest")
	}
}

func TestEstablishValidatesRequest(t *testing.T) {
	b := newNat(t)
	if _, err := b.Establish("", natLocal, natRemote); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank tunnel error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Establish("tunnel-1", impl.AddressPair{IP: " "}, natRemote); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank local address error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Establish("tunnel-1", natLocal, impl.AddressPair{IP: "", Port: 4500}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank remote address error = %v, want ErrInvalidRequest", err)
	}
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	if _, err := b.Establish("tunnel-1", natLocal, natRemote); !errors.Is(err, impl.ErrTunnelExists) {
		t.Fatalf("duplicate tunnel error = %v, want ErrTunnelExists", err)
	}
	if _, ok := b.Binding("tunnel-2"); ok {
		t.Fatal("unknown tunnel reported a binding")
	}
	if _, err := b.ApplyProbe("tunnel-2", natLocal, natRemote, "digest"); !errors.Is(err, impl.ErrUnknownTunnel) {
		t.Fatalf("unknown tunnel probe error = %v, want ErrUnknownTunnel", err)
	}
}

func TestEstablishRecordsNegotiatedPair(t *testing.T) {
	b := newNat(t)
	binding := mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	if binding.TunnelID != "tunnel-1" || binding.Local != natLocal || binding.Remote != natRemote {
		t.Fatalf("binding = %+v, want the negotiated pair", binding)
	}
	if binding.Translated || binding.Switched || binding.FloatingPort != 0 {
		t.Fatalf("fresh binding = %+v, want no translation and no floating port", binding)
	}
	stored, ok := b.Binding("tunnel-1")
	if !ok || stored != binding {
		t.Fatalf("Binding = %+v/%v, want %+v", stored, ok, binding)
	}
	if stats := b.Stats(); stats.Tunnels != 1 {
		t.Fatalf("tunnels = %d, want 1", stats.Tunnels)
	}
}

func TestApplyProbeRejectsForgedDigest(t *testing.T) {
	b := newNat(t)
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	if _, err := b.ApplyProbe("tunnel-1", natLocal, natRemote, "forged-digest"); !errors.Is(err, impl.ErrProbeMismatch) {
		t.Fatalf("forged digest error = %v, want ErrProbeMismatch", err)
	}
	binding, _ := b.Binding("tunnel-1")
	if binding.Translated || binding.FloatingPort != 0 {
		t.Fatalf("binding after forged probe = %+v, want no translation", binding)
	}
	stats := b.Stats()
	if stats.Probes != 0 || stats.Translated != 0 || stats.FloatingBindings != 0 {
		t.Fatalf("stats = %+v, want no probe recorded", stats)
	}
}

func TestApplyProbeSamePairNotTranslated(t *testing.T) {
	b := newNat(t)
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	digest := mustDigest(t, b, natLocal, natRemote)
	result, err := b.ApplyProbe("tunnel-1", natLocal, natRemote, digest)
	if err != nil {
		t.Fatalf("ApplyProbe = %v, want nil", err)
	}
	if result.Translated {
		t.Fatalf("result = %+v, want no translation", result)
	}
	if result.Digest != digest {
		t.Fatalf("result digest = %q, want %q", result.Digest, digest)
	}
	binding, _ := b.Binding("tunnel-1")
	if binding.Translated || binding.Switched {
		t.Fatalf("binding = %+v, want no translation", binding)
	}
	if stats := b.Stats(); stats.Probes != 1 || stats.Translated != 0 {
		t.Fatalf("stats = %+v, want one probe and no translation", stats)
	}
}

func TestApplyProbeChangedPairDetectsTranslation(t *testing.T) {
	b := newNat(t)
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	observedLocal := impl.AddressPair{IP: "10.0.0.5", Port: 4100}
	digest := mustDigest(t, b, observedLocal, natRemote)
	result, err := b.ApplyProbe("tunnel-1", observedLocal, natRemote, digest)
	if err != nil {
		t.Fatalf("ApplyProbe = %v, want nil", err)
	}
	if !result.Translated {
		t.Fatalf("result = %+v, want translation", result)
	}
	binding, _ := b.Binding("tunnel-1")
	if !binding.Translated {
		t.Fatal("binding did not record the translation")
	}
	if binding.Local != natLocal || binding.ObservedLocal != observedLocal {
		t.Fatalf("binding addresses = %+v, want negotiated %+v and observed %+v", binding, natLocal, observedLocal)
	}
	if binding.Digest != digest {
		t.Fatalf("binding digest = %q, want %q", binding.Digest, digest)
	}
	if stats := b.Stats(); stats.Translated != 1 {
		t.Fatalf("translated = %d, want 1", stats.Translated)
	}
}

func TestBindFloatingRequiresTranslation(t *testing.T) {
	b := newNat(t)
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	digest := mustDigest(t, b, natLocal, natRemote)
	if _, err := b.ApplyProbe("tunnel-1", natLocal, natRemote, digest); err != nil {
		t.Fatalf("ApplyProbe = %v, want nil", err)
	}
	if _, err := b.BindFloating("tunnel-1", 6000); !errors.Is(err, impl.ErrNoTranslation) {
		t.Fatalf("bind without translation error = %v, want ErrNoTranslation", err)
	}
	binding, _ := b.Binding("tunnel-1")
	if binding.FloatingPort != 0 || binding.Switched {
		t.Fatalf("binding = %+v, want no floating port", binding)
	}
	if stats := b.Stats(); stats.FloatingBindings != 0 {
		t.Fatalf("floating bindings = %d, want 0", stats.FloatingBindings)
	}
}

func TestBindFloatingRangeAndPortInUse(t *testing.T) {
	b := newNat(t)
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	observed := impl.AddressPair{IP: "10.0.0.5", Port: 4100}
	if _, err := b.ApplyProbe("tunnel-1", observed, natRemote, mustDigest(t, b, observed, natRemote)); err != nil {
		t.Fatalf("ApplyProbe = %v, want nil", err)
	}
	if _, err := b.BindFloating("tunnel-1", 5999); !errors.Is(err, impl.ErrPortOutOfRange) {
		t.Fatalf("low port error = %v, want ErrPortOutOfRange", err)
	}
	if _, err := b.BindFloating("tunnel-1", 6051); !errors.Is(err, impl.ErrPortOutOfRange) {
		t.Fatalf("high port error = %v, want ErrPortOutOfRange", err)
	}
	binding, err := b.BindFloating("tunnel-1", 6000)
	if err != nil {
		t.Fatalf("BindFloating = %v, want nil", err)
	}
	if binding.FloatingPort != 6000 {
		t.Fatalf("floating port = %d, want 6000", binding.FloatingPort)
	}

	secondLocal := impl.AddressPair{IP: "10.0.0.7", Port: 5000}
	secondObserved := impl.AddressPair{IP: "10.0.0.7", Port: 5100}
	mustEstablish(t, b, "tunnel-2", secondLocal, natRemote)
	if _, err := b.ApplyProbe("tunnel-2", secondObserved, natRemote, mustDigest(t, b, secondObserved, natRemote)); err != nil {
		t.Fatalf("second ApplyProbe = %v, want nil", err)
	}
	if _, err := b.BindFloating("tunnel-2", 6000); !errors.Is(err, impl.ErrPortInUse) {
		t.Fatalf("shared port error = %v, want ErrPortInUse", err)
	}
	if stats := b.Stats(); stats.FloatingBindings != 1 {
		t.Fatalf("floating bindings = %d, want 1", stats.FloatingBindings)
	}
}

func TestBindFloatingSucceeds(t *testing.T) {
	b := newNat(t)
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	observedLocal := impl.AddressPair{IP: "10.0.0.5", Port: 4100}
	digest := mustDigest(t, b, observedLocal, natRemote)
	if _, err := b.ApplyProbe("tunnel-1", observedLocal, natRemote, digest); err != nil {
		t.Fatalf("ApplyProbe = %v, want nil", err)
	}
	binding, err := b.BindFloating("tunnel-1", 6020)
	if err != nil {
		t.Fatalf("BindFloating = %v, want nil", err)
	}
	if binding.FloatingPort != 6020 || !binding.Switched || !binding.Translated {
		t.Fatalf("binding = %+v, want a switched tunnel on port 6020", binding)
	}
	if binding.ObservedLocal != observedLocal || binding.Digest != digest {
		t.Fatalf("binding probe state = %+v, want observed pair and digest", binding)
	}
	if stats := b.Stats(); stats.FloatingBindings != 1 {
		t.Fatalf("floating bindings = %d, want 1", stats.FloatingBindings)
	}
}

func TestAcceptBeforeSwitch(t *testing.T) {
	b := newNat(t)
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	if err := b.Accept("tunnel-1", 4000); err != nil {
		t.Fatalf("Accept negotiated port = %v, want nil", err)
	}
	if err := b.Accept("tunnel-1", 4001); !errors.Is(err, impl.ErrUnknownPort) {
		t.Fatalf("unknown port error = %v, want ErrUnknownPort", err)
	}
	if err := b.Accept("tunnel-ghost", 4000); !errors.Is(err, impl.ErrUnknownTunnel) {
		t.Fatalf("unknown tunnel error = %v, want ErrUnknownTunnel", err)
	}
	if stats := b.Stats(); stats.Accepted != 1 {
		t.Fatalf("accepted = %d, want 1", stats.Accepted)
	}
}

func TestAcceptFloatingPortOnlyForOwner(t *testing.T) {
	b := newNat(t)
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	observed := impl.AddressPair{IP: "10.0.0.5", Port: 4100}
	if _, err := b.ApplyProbe("tunnel-1", observed, natRemote, mustDigest(t, b, observed, natRemote)); err != nil {
		t.Fatalf("ApplyProbe = %v, want nil", err)
	}
	if _, err := b.BindFloating("tunnel-1", 6000); err != nil {
		t.Fatalf("BindFloating = %v, want nil", err)
	}
	mustEstablish(t, b, "tunnel-2", impl.AddressPair{IP: "10.0.0.7", Port: 5000}, natRemote)
	if err := b.Accept("tunnel-1", 6000); err != nil {
		t.Fatalf("owner packet error = %v, want nil", err)
	}
	if err := b.Accept("tunnel-2", 6000); !errors.Is(err, impl.ErrTunnelMismatch) {
		t.Fatalf("foreign tunnel packet error = %v, want ErrTunnelMismatch", err)
	}
	stats := b.Stats()
	if stats.Accepted != 1 || stats.FloatingBindings != 1 {
		t.Fatalf("stats = %+v, want one accepted packet and one binding", stats)
	}
}

func TestConcurrentEstablishCreatesOneTunnel(t *testing.T) {
	b := newNat(t)
	const workers = 16
	type result struct {
		binding impl.TunnelBinding
		err     error
	}
	results := make(chan result, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			binding, err := b.Establish("tunnel-1", natLocal, natRemote)
			results <- result{binding: binding, err: err}
		}()
	}
	wg.Wait()
	close(results)

	success := 0
	for res := range results {
		if res.err == nil {
			success++
			if res.binding.TunnelID != "tunnel-1" {
				t.Fatalf("successful binding = %+v, want tunnel-1", res.binding)
			}
			continue
		}
		if !errors.Is(res.err, impl.ErrTunnelExists) {
			t.Fatalf("losing establish error = %v, want ErrTunnelExists", res.err)
		}
	}
	if success != 1 {
		t.Fatalf("successful establishments = %d, want 1", success)
	}
	if stats := b.Stats(); stats.Tunnels != 1 {
		t.Fatalf("tunnels = %d, want 1", stats.Tunnels)
	}
}

func TestSnapshotRestorePreservesBindings(t *testing.T) {
	b := newNat(t)
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	observed := impl.AddressPair{IP: "10.0.0.5", Port: 4100}
	if _, err := b.ApplyProbe("tunnel-1", observed, natRemote, mustDigest(t, b, observed, natRemote)); err != nil {
		t.Fatalf("ApplyProbe = %v, want nil", err)
	}
	if _, err := b.BindFloating("tunnel-1", 6000); err != nil {
		t.Fatalf("BindFloating = %v, want nil", err)
	}
	want, _ := b.Binding("tunnel-1")
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot = %v, want nil", err)
	}
	restored := newNat(t)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore = %v, want nil", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	got, ok := restored.Binding("tunnel-1")
	if !ok || got != want {
		t.Fatalf("restored binding = %+v/%v, want %+v", got, ok, want)
	}
	if restored.Stats() != b.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), b.Stats())
	}
	if err := restored.Accept("tunnel-1", 6000); err != nil {
		t.Fatalf("Accept after restore = %v, want nil", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newNat(t)
	mustEstablish(t, b, "tunnel-1", natLocal, natRemote)
	observed := impl.AddressPair{IP: "10.0.0.5", Port: 4100}
	if _, err := b.ApplyProbe("tunnel-1", observed, natRemote, mustDigest(t, b, observed, natRemote)); err != nil {
		t.Fatalf("ApplyProbe = %v, want nil", err)
	}
	if _, err := b.BindFloating("tunnel-1", 6000); err != nil {
		t.Fatalf("BindFloating = %v, want nil", err)
	}
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	binding, ok := b.Binding("tunnel-1")
	if !ok || binding.FloatingPort != 6000 || !binding.Switched {
		t.Fatalf("binding after bad restore = %+v/%v, want the floating binding", binding, ok)
	}
	if err := b.Accept("tunnel-1", 6000); err != nil {
		t.Fatalf("Accept after bad restore = %v, want nil", err)
	}
}
