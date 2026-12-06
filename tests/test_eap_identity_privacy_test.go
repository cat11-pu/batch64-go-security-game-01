package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-09"
)

var privacyNow = time.Date(2026, 9, 14, 9, 15, 0, 0, time.UTC)

func realmConfig() impl.RealmConfig {
	return impl.RealmConfig{
		Domains:        []string{"corp.example", "partner.example"},
		DefaultDomain:  "corp.example",
		MaxTunnels:     4,
		MaxIdentityLen: 64,
	}
}

func newPrivacy(cfg impl.RealmConfig) *impl.EapIdentityPrivacy {
	p := impl.NewEapIdentityPrivacy(cfg)
	p.SetNow(privacyNow)
	return p
}

func mustOpen(t *testing.T, p *impl.EapIdentityPrivacy, outer string) impl.Session {
	t.Helper()
	session, err := p.OpenTunnel(outer)
	if err != nil {
		t.Fatalf("OpenTunnel(%q) failed: %v", outer, err)
	}
	return session
}

func mustEstablish(t *testing.T, p *impl.EapIdentityPrivacy, id string) {
	t.Helper()
	if err := p.EstablishTunnel(id); err != nil {
		t.Fatalf("EstablishTunnel(%q) failed: %v", id, err)
	}
}

func TestParseOuterIdentityRejectsRealUserID(t *testing.T) {
	p := newPrivacy(realmConfig())
	for _, bad := range []string{"alice@corp.example", "alice", "alice.smith@corp.example"} {
		if _, err := p.ParseOuterIdentity(bad); !errors.Is(err, impl.ErrOuterLeaksIdentity) {
			t.Fatalf("ParseOuterIdentity(%q) error = %v, want ErrOuterLeaksIdentity", bad, err)
		}
	}
	for _, bad := range []string{"", "   ", "https://corp.example/path"} {
		if _, err := p.ParseOuterIdentity(bad); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("ParseOuterIdentity(%q) error = %v, want ErrInvalidRequest", bad, err)
		}
	}
}

func TestParseOuterIdentityAcceptsDomainRouting(t *testing.T) {
	p := newPrivacy(realmConfig())
	outer, err := p.ParseOuterIdentity("corp.example")
	if err != nil {
		t.Fatalf("ParseOuterIdentity failed: %v", err)
	}
	if outer.Domain != "corp.example" || outer.Anon {
		t.Fatalf("outer identity = %+v, want the corp.example routing domain", outer)
	}
	normalized, err := p.ParseOuterIdentity("Corp.Example.")
	if err != nil {
		t.Fatalf("normalized ParseOuterIdentity failed: %v", err)
	}
	if normalized.Domain != "corp.example" {
		t.Fatalf("normalized domain = %q, want corp.example", normalized.Domain)
	}
}

func TestOpenTunnelRejectsUnknownDomain(t *testing.T) {
	p := newPrivacy(realmConfig())
	if _, err := p.OpenTunnel("ghost.example"); !errors.Is(err, impl.ErrUnknownDomain) {
		t.Fatalf("unknown domain error = %v, want ErrUnknownDomain", err)
	}
	if got := p.Stats().Opens; got != 0 {
		t.Fatalf("open count = %d, want 0", got)
	}
}

func TestOpenTunnelHonorsTunnelBudget(t *testing.T) {
	cfg := realmConfig()
	cfg.MaxTunnels = 1
	p := newPrivacy(cfg)
	mustOpen(t, p, "corp.example")
	if _, err := p.OpenTunnel("partner.example"); !errors.Is(err, impl.ErrTunnelBudget) {
		t.Fatalf("budget error = %v, want ErrTunnelBudget", err)
	}
	if got := p.Stats().Opens; got != 1 {
		t.Fatalf("open count = %d, want 1", got)
	}
}

func TestEstablishTunnelRequiresOpenState(t *testing.T) {
	p := newPrivacy(realmConfig())
	session := mustOpen(t, p, "corp.example")
	if err := p.EstablishTunnel(session.ID); err != nil {
		t.Fatalf("first EstablishTunnel failed: %v", err)
	}
	state, ok := p.Session(session.ID)
	if !ok || state.State != impl.TunnelEstablished {
		t.Fatalf("session = %+v/%v, want the established state", state, ok)
	}
	if err := p.EstablishTunnel(session.ID); !errors.Is(err, impl.ErrInvalidTransition) {
		t.Fatalf("second EstablishTunnel error = %v, want ErrInvalidTransition", err)
	}
	if err := p.EstablishTunnel("session-ghost"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown session error = %v, want ErrSessionNotFound", err)
	}
}

func TestRevealBeforeEstablishRejected(t *testing.T) {
	p := newPrivacy(realmConfig())
	session := mustOpen(t, p, "corp.example")
	if _, err := p.RevealInner(session.ID, "alice@corp.example"); !errors.Is(err, impl.ErrTunnelNotReady) {
		t.Fatalf("early reveal error = %v, want ErrTunnelNotReady", err)
	}
	state, ok := p.Session(session.ID)
	if !ok {
		t.Fatal("early reveal dropped the session")
	}
	if state.State != impl.TunnelOpened || state.Inner != "" {
		t.Fatalf("session after early reveal = %+v, want an opened session without an inner identity", state)
	}
	if got := p.Stats().Authenticated; got != 0 {
		t.Fatalf("authenticated count = %d, want 0", got)
	}
}

func TestRevealInnerSameDomainAuthenticates(t *testing.T) {
	p := newPrivacy(realmConfig())
	session := mustOpen(t, p, "corp.example")
	mustEstablish(t, p, session.ID)
	revealed, err := p.RevealInner(session.ID, "alice@corp.example")
	if err != nil {
		t.Fatalf("RevealInner failed: %v", err)
	}
	if revealed.State != impl.TunnelAuthenticated || revealed.Inner != "alice@corp.example" {
		t.Fatalf("revealed session = %+v, want an authenticated alice session", revealed)
	}
	if revealed.Domain != "corp.example" {
		t.Fatalf("session domain = %q, want corp.example", revealed.Domain)
	}
	if !revealed.OpenedAt.Equal(privacyNow) {
		t.Fatalf("session opened at = %v, want %v", revealed.OpenedAt, privacyNow)
	}
}

func TestRevealInnerDifferentDomainTerminates(t *testing.T) {
	p := newPrivacy(realmConfig())
	session := mustOpen(t, p, "corp.example")
	mustEstablish(t, p, session.ID)
	if _, err := p.RevealInner(session.ID, "bob@partner.example"); !errors.Is(err, impl.ErrDomainMismatch) {
		t.Fatalf("domain mismatch error = %v, want ErrDomainMismatch", err)
	}
	state, ok := p.Session(session.ID)
	if !ok {
		t.Fatal("failed reveal dropped the session")
	}
	if state.State != impl.TunnelTerminated || state.TerminatedBy != "domain_mismatch" {
		t.Fatalf("session after mismatch = %+v, want a terminated domain_mismatch session", state)
	}
	if state.Inner != "" {
		t.Fatalf("terminated session inner = %q, want it left unset", state.Inner)
	}
	if got := p.Stats().Terminated; got != 1 {
		t.Fatalf("terminated count = %d, want 1", got)
	}
}

func TestRevealMalformedInnerTerminates(t *testing.T) {
	p := newPrivacy(realmConfig())
	session := mustOpen(t, p, "corp.example")
	mustEstablish(t, p, session.ID)
	if _, err := p.RevealInner(session.ID, "no-at-sign"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("malformed inner error = %v, want ErrInvalidRequest", err)
	}
	state, ok := p.Session(session.ID)
	if !ok || state.State != impl.TunnelTerminated {
		t.Fatalf("session after malformed inner = %+v/%v, want a terminated session", state, ok)
	}
}

func TestRevealTwiceRejected(t *testing.T) {
	p := newPrivacy(realmConfig())
	session := mustOpen(t, p, "corp.example")
	mustEstablish(t, p, session.ID)
	if _, err := p.RevealInner(session.ID, "alice@corp.example"); err != nil {
		t.Fatalf("RevealInner failed: %v", err)
	}
	if _, err := p.RevealInner(session.ID, "alice@corp.example"); !errors.Is(err, impl.ErrInvalidTransition) {
		t.Fatalf("second reveal error = %v, want ErrInvalidTransition", err)
	}
}

func TestTerminateFreesBudgetAndIsIdempotent(t *testing.T) {
	cfg := realmConfig()
	cfg.MaxTunnels = 1
	p := newPrivacy(cfg)
	first := mustOpen(t, p, "corp.example")
	if err := p.Terminate(first.ID, "policy"); err != nil {
		t.Fatalf("Terminate failed: %v", err)
	}
	state, ok := p.Session(first.ID)
	if !ok || state.State != impl.TunnelTerminated || state.TerminatedBy != "policy" {
		t.Fatalf("terminated session = %+v/%v, want the policy reason", state, ok)
	}
	second := mustOpen(t, p, "partner.example")
	if second.ID == "" {
		t.Fatal("opening after termination returned an empty session ID")
	}
	if err := p.Terminate(first.ID, "again"); !errors.Is(err, impl.ErrSessionTerminated) {
		t.Fatalf("second Terminate error = %v, want ErrSessionTerminated", err)
	}
	if err := p.Terminate("session-ghost", "policy"); !errors.Is(err, impl.ErrSessionNotFound) {
		t.Fatalf("unknown Terminate error = %v, want ErrSessionNotFound", err)
	}
}

func TestSessionLookupIsDefensiveCopy(t *testing.T) {
	p := newPrivacy(realmConfig())
	session := mustOpen(t, p, "corp.example")
	session.Outer = "mutated.example"
	stored, ok := p.Session(session.ID)
	if !ok || stored.Outer != "corp.example" {
		t.Fatalf("stored session = %+v/%v, want the original outer identity", stored, ok)
	}
	active := p.ActiveTunnels()
	if len(active) != 1 {
		t.Fatalf("active tunnels = %+v, want one", active)
	}
	active[0].Domain = "mutated.example"
	stored, _ = p.Session(session.ID)
	if stored.Domain != "corp.example" {
		t.Fatalf("stored domain = %q, want corp.example", stored.Domain)
	}
}

func TestStatsCountsOutcomes(t *testing.T) {
	p := newPrivacy(realmConfig())
	first := mustOpen(t, p, "corp.example")
	mustEstablish(t, p, first.ID)
	if _, err := p.RevealInner(first.ID, "alice@corp.example"); err != nil {
		t.Fatalf("RevealInner failed: %v", err)
	}
	second := mustOpen(t, p, "partner.example")
	mustEstablish(t, p, second.ID)
	if _, err := p.RevealInner(second.ID, "bob@corp.example"); !errors.Is(err, impl.ErrDomainMismatch) {
		t.Fatalf("domain mismatch error = %v, want ErrDomainMismatch", err)
	}
	stats := p.Stats()
	if stats.Opens != 2 || stats.Established != 2 || stats.Authenticated != 1 || stats.Terminated != 1 {
		t.Fatalf("stats = %+v, want two opens, two establishments, one authentication and one termination", stats)
	}
}

func TestConcurrentTunnelsIndependent(t *testing.T) {
	p := newPrivacy(realmConfig())
	first := mustOpen(t, p, "corp.example")
	second := mustOpen(t, p, "partner.example")

	type result struct {
		session impl.Session
		err     error
	}
	results := make(chan result, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := p.EstablishTunnel(first.ID); err != nil {
			results <- result{err: err}
			return
		}
		session, err := p.RevealInner(first.ID, "alice@corp.example")
		results <- result{session: session, err: err}
	}()
	go func() {
		defer wg.Done()
		if err := p.EstablishTunnel(second.ID); err != nil {
			results <- result{err: err}
			return
		}
		session, err := p.RevealInner(second.ID, "bob@partner.example")
		results <- result{session: session, err: err}
	}()
	wg.Wait()
	close(results)
	for got := range results {
		if got.err != nil {
			t.Fatalf("concurrent tunnel error = %v, want nil", got.err)
		}
		if got.session.State != impl.TunnelAuthenticated {
			t.Fatalf("concurrent session = %+v, want authenticated", got.session)
		}
	}
	if got := p.Stats().Authenticated; got != 2 {
		t.Fatalf("authenticated count = %d, want 2", got)
	}
}

func TestSnapshotRestorePreservesSessions(t *testing.T) {
	p := newPrivacy(realmConfig())
	opened := mustOpen(t, p, "corp.example")
	established := mustOpen(t, p, "partner.example")
	mustEstablish(t, p, established.ID)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPrivacy(realmConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != p.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), p.Stats())
	}
	state, ok := restored.Session(opened.ID)
	if !ok || state.State != impl.TunnelOpened || state.Domain != "corp.example" {
		t.Fatalf("restored opened session = %+v/%v, want the opened corp session", state, ok)
	}
	revealed, err := restored.RevealInner(established.ID, "bob@partner.example")
	if err != nil {
		t.Fatalf("reveal after restore failed: %v", err)
	}
	if revealed.State != impl.TunnelAuthenticated || revealed.Inner != "bob@partner.example" {
		t.Fatalf("revealed after restore = %+v, want an authenticated session", revealed)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadState) {
		t.Fatalf("malformed restore error = %v, want ErrBadState", err)
	}
	if _, ok := restored.Session(established.ID); !ok {
		t.Fatal("malformed restore dropped the existing sessions")
	}
}
