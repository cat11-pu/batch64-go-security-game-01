package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-net-09"
)

func newNegotiation(maxConnections int) *impl.Socks5MethodNegotiation {
	return impl.NewSocks5MethodNegotiation(impl.NegotiationConfig{
		Supported:      []byte{impl.MethodNoAuth, impl.MethodUserPass},
		Credentials:    map[string]string{"alice": "secret", "bob": "hunter2"},
		MaxConnections: maxConnections,
	})
}

func credentialPayload(username, password string) []byte {
	payload := []byte{0x01, byte(len(username))}
	payload = append(payload, username...)
	payload = append(payload, byte(len(password)))
	payload = append(payload, password...)
	return payload
}

func mustOpen(t *testing.T, n *impl.Socks5MethodNegotiation, connID string) {
	t.Helper()
	if _, err := n.Open(connID); err != nil {
		t.Fatalf("Open(%q) failed: %v", connID, err)
	}
}

func mustOffer(t *testing.T, n *impl.Socks5MethodNegotiation, connID string, methods []byte) impl.Selection {
	t.Helper()
	selection, err := n.OfferMethods(connID, methods)
	if err != nil {
		t.Fatalf("OfferMethods(%q, %v) failed: %v", connID, methods, err)
	}
	return selection
}

func TestOpenValidatesAndRejectsDuplicates(t *testing.T) {
	n := newNegotiation(4)
	if _, err := n.Open("  "); !errors.Is(err, impl.ErrInvalidConnection) {
		t.Fatalf("blank connection error = %v, want ErrInvalidConnection", err)
	}
	mustOpen(t, n, "conn-1")
	if _, err := n.Open("conn-1"); !errors.Is(err, impl.ErrConnectionExists) {
		t.Fatalf("duplicate open error = %v, want ErrConnectionExists", err)
	}
	state, ok := n.State("conn-1")
	if !ok || state.State != impl.ConnOpened || state.SelectedMethod != 0 {
		t.Fatalf("state after open = %+v/%v, want an opened connection", state, ok)
	}
	if _, ok := n.State("conn-missing"); ok {
		t.Fatal("State reported an untracked connection")
	}
}

func TestOpenBudgetCapsConnections(t *testing.T) {
	n := newNegotiation(2)
	mustOpen(t, n, "conn-1")
	mustOpen(t, n, "conn-2")
	if _, err := n.Open("conn-3"); !errors.Is(err, impl.ErrConnectionBudget) {
		t.Fatalf("third open error = %v, want ErrConnectionBudget", err)
	}
	if stats := n.Stats(); stats.Open != 2 || stats.Connections != 2 {
		t.Fatalf("stats at the connection bound = %+v, want two open connections", stats)
	}
	if err := n.Close("conn-1"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	mustOpen(t, n, "conn-3")
	if stats := n.Stats(); stats.Open != 2 || stats.Connections != 3 {
		t.Fatalf("stats after reopening = %+v, want two open and three opened", stats)
	}
}

func TestOfferSelectsFirstSupportedMethod(t *testing.T) {
	n := newNegotiation(4)
	mustOpen(t, n, "conn-1")
	selection := mustOffer(t, n, "conn-1", []byte{0x01, impl.MethodUserPass, impl.MethodNoAuth})
	if selection.Method != impl.MethodUserPass || selection.NoAuth {
		t.Fatalf("selection = %+v, want the first offered supported method 0x02", selection)
	}
	state, ok := n.State("conn-1")
	if !ok || state.State != impl.ConnMethodSelected || state.SelectedMethod != impl.MethodUserPass {
		t.Fatalf("state = %+v/%v, want method 0x02 selected", state, ok)
	}
	if _, ok := n.AuthResult("conn-1"); ok {
		t.Fatal("AuthResult reported a decision before the sub-negotiation")
	}
}

func TestOfferSelectsNoAuth(t *testing.T) {
	n := newNegotiation(4)
	mustOpen(t, n, "conn-1")
	selection := mustOffer(t, n, "conn-1", []byte{impl.MethodNoAuth, impl.MethodUserPass})
	if selection.Method != impl.MethodNoAuth || !selection.NoAuth {
		t.Fatalf("selection = %+v, want method 0x00 without authentication", selection)
	}
	state, ok := n.State("conn-1")
	if !ok || state.State != impl.ConnAuthenticated || !state.Authenticated {
		t.Fatalf("state = %+v/%v, want an authenticated connection", state, ok)
	}
	result, ok := n.AuthResult("conn-1")
	if !ok || !result.OK {
		t.Fatalf("auth result = %+v/%v, want success without credentials", result, ok)
	}
	if stats := n.Stats(); stats.Authenticated != 1 {
		t.Fatalf("stats = %+v, want one authenticated connection", stats)
	}
}

func TestOfferNoCommonMethodCloses(t *testing.T) {
	n := newNegotiation(4)
	mustOpen(t, n, "conn-1")
	if _, err := n.OfferMethods("conn-1", []byte{0x01, 0x03}); !errors.Is(err, impl.ErrNoAcceptableMethod) {
		t.Fatalf("no common method error = %v, want ErrNoAcceptableMethod", err)
	}
	state, ok := n.State("conn-1")
	if !ok || state.State != impl.ConnClosed {
		t.Fatalf("state = %+v/%v, want the connection closed", state, ok)
	}
	result, ok := n.AuthResult("conn-1")
	if !ok || result.OK {
		t.Fatalf("auth result = %+v/%v, want a recorded failure", result, ok)
	}
	stats := n.Stats()
	if stats.Failed != 1 || stats.Closed != 1 || stats.Open != 0 || stats.Authenticated != 0 {
		t.Fatalf("stats = %+v, want one failed and closed connection", stats)
	}
}

func TestOfferRejectsRepeatedCallAndWrongState(t *testing.T) {
	n := newNegotiation(4)
	if _, err := n.OfferMethods("conn-missing", []byte{impl.MethodNoAuth}); !errors.Is(err, impl.ErrConnectionUnknown) {
		t.Fatalf("offer on unknown connection error = %v, want ErrConnectionUnknown", err)
	}
	mustOpen(t, n, "conn-1")
	mustOffer(t, n, "conn-1", []byte{impl.MethodUserPass})
	if _, err := n.OfferMethods("conn-1", []byte{impl.MethodNoAuth}); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("repeated offer error = %v, want ErrInvalidState", err)
	}
	if err := n.Close("conn-1"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := n.OfferMethods("conn-1", []byte{impl.MethodNoAuth}); !errors.Is(err, impl.ErrConnectionClosed) {
		t.Fatalf("offer after close error = %v, want ErrConnectionClosed", err)
	}
}

func TestSubNegotiateRequiresUserPass(t *testing.T) {
	n := newNegotiation(4)
	mustOpen(t, n, "conn-1")
	mustOffer(t, n, "conn-1", []byte{impl.MethodNoAuth})
	if err := n.SubNegotiate("conn-1", credentialPayload("alice", "secret")); !errors.Is(err, impl.ErrMethodNotSelected) {
		t.Fatalf("sub-negotiation on no-auth error = %v, want ErrMethodNotSelected", err)
	}
	mustOpen(t, n, "conn-2")
	mustOffer(t, n, "conn-2", []byte{impl.MethodUserPass})
	if err := n.SubNegotiate("conn-2", credentialPayload("alice", "secret")); err != nil {
		t.Fatalf("sub-negotiation failed: %v", err)
	}
	state, ok := n.State("conn-2")
	if !ok || state.State != impl.ConnAuthenticated || state.SubNegotiations != 1 {
		t.Fatalf("state = %+v/%v, want one completed sub-negotiation", state, ok)
	}
	if err := n.SubNegotiate("conn-2", credentialPayload("alice", "secret")); !errors.Is(err, impl.ErrSubNegotiationUsed) {
		t.Fatalf("repeated sub-negotiation error = %v, want ErrSubNegotiationUsed", err)
	}
}

func TestSubNegotiateAcceptsValidCredentials(t *testing.T) {
	n := newNegotiation(4)
	mustOpen(t, n, "conn-1")
	mustOffer(t, n, "conn-1", []byte{impl.MethodUserPass})
	if err := n.SubNegotiate("conn-1", credentialPayload("alice", "secret")); err != nil {
		t.Fatalf("SubNegotiate failed: %v", err)
	}
	result, ok := n.AuthResult("conn-1")
	if !ok || !result.OK || result.Username != "alice" {
		t.Fatalf("auth result = %+v/%v, want alice authenticated", result, ok)
	}
	state, ok := n.State("conn-1")
	if !ok || !state.Authenticated {
		t.Fatalf("state = %+v/%v, want the authenticated marker", state, ok)
	}
	if stats := n.Stats(); stats.Authenticated != 1 || stats.Failed != 0 {
		t.Fatalf("stats = %+v, want one authenticated connection", stats)
	}
}

func TestSubNegotiateWrongPasswordRejected(t *testing.T) {
	n := newNegotiation(4)
	mustOpen(t, n, "conn-1")
	mustOffer(t, n, "conn-1", []byte{impl.MethodUserPass})
	if err := n.SubNegotiate("conn-1", credentialPayload("alice", "wrong")); !errors.Is(err, impl.ErrAuthFailed) {
		t.Fatalf("wrong password error = %v, want ErrAuthFailed", err)
	}
	result, ok := n.AuthResult("conn-1")
	if !ok || result.OK {
		t.Fatalf("auth result = %+v/%v, want a recorded credential failure", result, ok)
	}
	if result.Username != "alice" {
		t.Fatalf("auth result username = %q, want alice", result.Username)
	}
}

func TestCloseReleasesAndIsIdempotent(t *testing.T) {
	n := newNegotiation(4)
	if err := n.Close("conn-missing"); !errors.Is(err, impl.ErrConnectionUnknown) {
		t.Fatalf("close unknown error = %v, want ErrConnectionUnknown", err)
	}
	mustOpen(t, n, "conn-1")
	if err := n.Close("conn-1"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if err := n.Close("conn-1"); err != nil {
		t.Fatalf("repeated close failed: %v", err)
	}
	state, ok := n.State("conn-1")
	if !ok || state.State != impl.ConnClosed {
		t.Fatalf("state after close = %+v/%v, want the closed state kept", state, ok)
	}
	stats := n.Stats()
	if stats.Closed != 1 || stats.Open != 0 {
		t.Fatalf("stats after close = %+v, want one closed connection", stats)
	}
}

func TestAuthResultHiddenBeforeDecision(t *testing.T) {
	n := newNegotiation(4)
	mustOpen(t, n, "conn-1")
	if _, ok := n.AuthResult("conn-1"); ok {
		t.Fatal("AuthResult reported a decision on an opened connection")
	}
	mustOffer(t, n, "conn-1", []byte{impl.MethodUserPass})
	if _, ok := n.AuthResult("conn-1"); ok {
		t.Fatal("AuthResult reported a decision before the sub-negotiation")
	}
	if err := n.SubNegotiate("conn-1", credentialPayload("alice", "secret")); err != nil {
		t.Fatalf("SubNegotiate failed: %v", err)
	}
	if result, ok := n.AuthResult("conn-1"); !ok || !result.OK {
		t.Fatalf("auth result = %+v/%v, want a decision after success", result, ok)
	}
	if _, ok := n.AuthResult("conn-missing"); ok {
		t.Fatal("AuthResult reported a decision on an unknown connection")
	}
}

func TestStatsCountsConnections(t *testing.T) {
	n := newNegotiation(4)
	mustOpen(t, n, "conn-1")
	mustOpen(t, n, "conn-2")
	mustOpen(t, n, "conn-3")
	mustOffer(t, n, "conn-1", []byte{impl.MethodNoAuth})
	mustOffer(t, n, "conn-2", []byte{impl.MethodUserPass})
	if err := n.SubNegotiate("conn-2", credentialPayload("bob", "hunter2")); err != nil {
		t.Fatalf("SubNegotiate failed: %v", err)
	}
	if _, err := n.OfferMethods("conn-3", []byte{0x05}); !errors.Is(err, impl.ErrNoAcceptableMethod) {
		t.Fatalf("no common method error = %v, want ErrNoAcceptableMethod", err)
	}
	stats := n.Stats()
	if stats.Connections != 3 || stats.Open != 2 || stats.Authenticated != 2 || stats.Failed != 1 || stats.Closed != 1 {
		t.Fatalf("stats = %+v, want three opened, two open, two authenticated, one failed", stats)
	}
	if err := n.Close("conn-1"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	stats = n.Stats()
	if stats.Open != 1 || stats.Closed != 2 || stats.Authenticated != 2 {
		t.Fatalf("stats after close = %+v, want one open and two closed", stats)
	}
}

func TestSnapshotRestorePreservesNegotiation(t *testing.T) {
	n := newNegotiation(3)
	mustOpen(t, n, "conn-1")
	mustOpen(t, n, "conn-2")
	mustOpen(t, n, "conn-3")
	mustOffer(t, n, "conn-1", []byte{impl.MethodUserPass})
	if err := n.SubNegotiate("conn-1", credentialPayload("alice", "secret")); err != nil {
		t.Fatalf("SubNegotiate failed: %v", err)
	}
	mustOffer(t, n, "conn-2", []byte{impl.MethodUserPass})
	mustOffer(t, n, "conn-3", []byte{impl.MethodNoAuth})
	wantStats := n.Stats()
	data, err := n.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewSocks5MethodNegotiation(impl.NegotiationConfig{
		Supported:      []byte{impl.MethodNoAuth},
		Credentials:    map[string]string{},
		MaxConnections: 1,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Config(), n.Config()) {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), n.Config())
	}
	if got := restored.Stats(); got != wantStats {
		t.Fatalf("restored stats = %+v, want %+v", got, wantStats)
	}
	state, ok := restored.State("conn-2")
	if !ok || state.State != impl.ConnMethodSelected || state.SelectedMethod != impl.MethodUserPass {
		t.Fatalf("restored conn-2 = %+v/%v, want the pending selection", state, ok)
	}
	if err := restored.SubNegotiate("conn-2", credentialPayload("alice", "secret")); err != nil {
		t.Fatalf("sub-negotiation after restore failed: %v", err)
	}
	if result, ok := restored.AuthResult("conn-1"); !ok || !result.OK || result.Username != "alice" {
		t.Fatalf("restored conn-1 auth = %+v/%v, want alice authenticated", result, ok)
	}
	if result, ok := restored.AuthResult("conn-3"); !ok || !result.OK {
		t.Fatalf("restored conn-3 auth = %+v/%v, want the no-auth success kept", result, ok)
	}
	if _, err := restored.Open("conn-4"); !errors.Is(err, impl.ErrConnectionBudget) {
		t.Fatalf("open at the restored bound error = %v, want ErrConnectionBudget", err)
	}
	if err := restored.Close("conn-3"); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := restored.Open("conn-4"); err != nil {
		t.Fatalf("open after close failed: %v", err)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	n := newNegotiation(4)
	mustOpen(t, n, "conn-1")
	mustOffer(t, n, "conn-1", []byte{impl.MethodUserPass})
	before := n.Stats()
	if err := n.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := n.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := n.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	state, ok := n.State("conn-1")
	if !ok || state.State != impl.ConnMethodSelected {
		t.Fatalf("state after bad restore = %+v/%v, want the pending selection", state, ok)
	}
	if err := n.SubNegotiate("conn-1", credentialPayload("alice", "secret")); err != nil {
		t.Fatalf("sub-negotiation after bad restore failed: %v", err)
	}
}

func TestConcurrentOfferSelectsOnce(t *testing.T) {
	n := newNegotiation(4)
	mustOpen(t, n, "conn-1")
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := n.OfferMethods("conn-1", []byte{impl.MethodNoAuth, impl.MethodUserPass})
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	var success, invalid, other int
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrInvalidState):
			invalid++
		default:
			other++
		}
	}
	if success != 1 || invalid != workers-1 || other != 0 {
		t.Fatalf("offer results = success %d, invalid %d, other %d, want one winner", success, invalid, other)
	}
	state, ok := n.State("conn-1")
	if !ok || state.State != impl.ConnAuthenticated || state.SelectedMethod != impl.MethodNoAuth {
		t.Fatalf("state after concurrent offers = %+v/%v, want method 0x00 selected once", state, ok)
	}
	if stats := n.Stats(); stats.Authenticated != 1 {
		t.Fatalf("stats after concurrent offers = %+v, want one authenticated connection", stats)
	}
}
