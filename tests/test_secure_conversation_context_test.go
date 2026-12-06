package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-13"
)

var conversationNow = time.Date(2026, 10, 12, 10, 0, 0, 0, time.UTC)

func newConversation(cfg impl.ConversationConfig) *impl.SecureConversationContext {
	s := impl.NewSecureConversationContext(cfg)
	s.SetNow(conversationNow)
	return s
}

func conversationConfig() impl.ConversationConfig {
	return impl.ConversationConfig{DefaultLifetime: 30 * time.Minute, MaxLifetime: 2 * time.Hour}
}

func mustEstablish(t *testing.T, s *impl.SecureConversationContext, contextID, initiator, receiver string) impl.ConversationContext {
	t.Helper()
	ctx, err := s.Establish(contextID, initiator, receiver)
	if err != nil {
		t.Fatalf("Establish(%q) failed: %v", contextID, err)
	}
	return ctx
}

func mustDerive(t *testing.T, s *impl.SecureConversationContext, contextID string, instance uint64) impl.MessageKey {
	t.Helper()
	key, err := s.Derive(contextID, instance)
	if err != nil {
		t.Fatalf("Derive(%q, %d) failed: %v", contextID, instance, err)
	}
	return key
}

func TestEstablishValidatesAndCreatesContext(t *testing.T) {
	s := newConversation(conversationConfig())
	if _, err := s.Establish(" ", "alice", "bob"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank context error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Establish("ctx-a", "", "bob"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank initiator error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Establish("ctx-a", "alice", "alice"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("same peers error = %v, want ErrInvalidRequest", err)
	}
	ctx := mustEstablish(t, s, "ctx-a", "alice", "bob")
	if ctx.ContextID != "ctx-a" || ctx.Instance != 0 || ctx.State != "active" || ctx.Messages != 0 {
		t.Fatalf("established context = %+v, want active fresh context", ctx)
	}
	if !ctx.EstablishedAt.Equal(conversationNow) || !ctx.ExpiresAt.Equal(conversationNow.Add(30*time.Minute)) {
		t.Fatalf("context times = %v/%v, want %v/%v", ctx.EstablishedAt, ctx.ExpiresAt, conversationNow, conversationNow.Add(30*time.Minute))
	}
	peers, ok := s.Peers("ctx-a")
	if !ok || peers[0] != "alice" || peers[1] != "bob" {
		t.Fatalf("Peers = %v/%v, want alice/bob", peers, ok)
	}
	expiry, ok := s.Expiry("ctx-a")
	if !ok || !expiry.Equal(ctx.ExpiresAt) {
		t.Fatalf("Expiry = %v/%v, want %v", expiry, ok, ctx.ExpiresAt)
	}
	if _, ok := s.ContextState("ctx-a"); !ok {
		t.Fatal("ContextState missed the established context")
	}
	if _, err := s.Establish("ctx-a", "alice", "bob"); !errors.Is(err, impl.ErrContextExists) {
		t.Fatalf("duplicate context error = %v, want ErrContextExists", err)
	}
	if stats := s.Stats(); stats.Contexts != 1 || stats.Active != 1 || stats.Messages != 0 {
		t.Fatalf("stats = %+v, want one active context", stats)
	}
}

func TestEstablishRejectsInvalidLifetimes(t *testing.T) {
	zero := newConversation(impl.ConversationConfig{DefaultLifetime: 0, MaxLifetime: time.Hour})
	if _, err := zero.Establish("ctx-a", "alice", "bob"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero default lifetime error = %v, want ErrInvalidConfig", err)
	}
	short := newConversation(impl.ConversationConfig{DefaultLifetime: 10 * time.Minute, MaxLifetime: 5 * time.Minute})
	if _, err := short.Establish("ctx-a", "alice", "bob"); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("max below default error = %v, want ErrInvalidConfig", err)
	}
	equal := newConversation(impl.ConversationConfig{DefaultLifetime: time.Hour, MaxLifetime: time.Hour})
	ctx := mustEstablish(t, equal, "ctx-a", "alice", "bob")
	if !ctx.ExpiresAt.Equal(conversationNow.Add(time.Hour)) {
		t.Fatalf("expiry = %v, want %v", ctx.ExpiresAt, conversationNow.Add(time.Hour))
	}
}

func TestDeriveAdvancesInstancesAndReturnsDistinctKeys(t *testing.T) {
	s := newConversation(conversationConfig())
	mustEstablish(t, s, "ctx-a", "alice", "bob")
	first := mustDerive(t, s, "ctx-a", 1)
	if first.Instance != 1 || first.Key == "" || first.ContextID != "ctx-a" {
		t.Fatalf("first key = %+v, want instance 1 with a key", first)
	}
	if !first.DerivedAt.Equal(conversationNow) {
		t.Fatalf("first derived at = %v, want %v", first.DerivedAt, conversationNow)
	}
	third := mustDerive(t, s, "ctx-a", 3)
	if third.Instance != 3 || third.Key == "" {
		t.Fatalf("third key = %+v, want instance 3 with a key", third)
	}
	if third.Key == first.Key {
		t.Fatalf("instance 1 and 3 share key %q", first.Key)
	}
	ctx, ok := s.ContextState("ctx-a")
	if !ok || ctx.Instance != 3 || ctx.Messages != 2 {
		t.Fatalf("context after derivations = %+v/%v, want instance 3 and two messages", ctx, ok)
	}
	if stats := s.Stats(); stats.Messages != 2 || stats.Active != 1 {
		t.Fatalf("stats = %+v, want two messages on one active context", stats)
	}
}

func TestDeriveRejectsInvalidAndUnknownContexts(t *testing.T) {
	s := newConversation(conversationConfig())
	if _, err := s.Derive("", 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank context error = %v, want ErrInvalidRequest", err)
	}
	if _, err := s.Derive("ctx-missing", 1); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("unknown context error = %v, want ErrContextNotFound", err)
	}
	mustEstablish(t, s, "ctx-a", "alice", "bob")
	if _, err := s.Derive("ctx-a", 0); !errors.Is(err, impl.ErrInvalidInstance) {
		t.Fatalf("zero instance error = %v, want ErrInvalidInstance", err)
	}
	if stats := s.Stats(); stats.Messages != 0 {
		t.Fatalf("messages after rejected derivations = %d, want 0", stats.Messages)
	}
}

func TestDeriveAfterExpiryFails(t *testing.T) {
	s := newConversation(conversationConfig())
	mustEstablish(t, s, "ctx-a", "alice", "bob")
	s.SetNow(conversationNow.Add(30 * time.Minute))
	if _, err := s.Derive("ctx-a", 1); !errors.Is(err, impl.ErrContextExpired) {
		t.Fatalf("expired derivation error = %v, want ErrContextExpired", err)
	}
	ctx, ok := s.ContextState("ctx-a")
	if !ok || ctx.State != "expired" {
		t.Fatalf("context after expiry = %+v/%v, want expired", ctx, ok)
	}
	if stats := s.Stats(); stats.Expired != 1 || stats.Active != 0 {
		t.Fatalf("stats = %+v, want one expired context", stats)
	}
}

func TestDeriveAfterCancelFails(t *testing.T) {
	s := newConversation(conversationConfig())
	mustEstablish(t, s, "ctx-a", "alice", "bob")
	if err := s.Cancel("ctx-a"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if _, err := s.Derive("ctx-a", 1); !errors.Is(err, impl.ErrContextCancelled) {
		t.Fatalf("cancelled derivation error = %v, want ErrContextCancelled", err)
	}
	ctx, ok := s.ContextState("ctx-a")
	if !ok || ctx.State != "cancelled" {
		t.Fatalf("context after cancel = %+v/%v, want cancelled", ctx, ok)
	}
	if stats := s.Stats(); stats.Cancelled != 1 || stats.Messages != 0 {
		t.Fatalf("stats = %+v, want one cancelled context", stats)
	}
}

func TestRenewExtendsExpiryAndKeepsInstance(t *testing.T) {
	s := newConversation(conversationConfig())
	mustEstablish(t, s, "ctx-a", "alice", "bob")
	mustDerive(t, s, "ctx-a", 2)
	until := conversationNow.Add(45 * time.Minute)
	ctx, err := s.Renew("ctx-a", until)
	if err != nil {
		t.Fatalf("Renew failed: %v", err)
	}
	if !ctx.ExpiresAt.Equal(until) {
		t.Fatalf("renewed expiry = %v, want %v", ctx.ExpiresAt, until)
	}
	if ctx.Instance != 2 || ctx.ContextID != "ctx-a" || ctx.Initiator != "alice" || ctx.Receiver != "bob" {
		t.Fatalf("renewed context = %+v, want the same context with instance 2", ctx)
	}
	key := mustDerive(t, s, "ctx-a", 3)
	if key.Instance != 3 {
		t.Fatalf("derivation after renewal = %+v, want instance 3", key)
	}
	expiry, ok := s.Expiry("ctx-a")
	if !ok || !expiry.Equal(until) {
		t.Fatalf("Expiry after renewal = %v/%v, want %v", expiry, ok, until)
	}
}

func TestRenewRejectsNonExtendingExpiry(t *testing.T) {
	s := newConversation(conversationConfig())
	mustEstablish(t, s, "ctx-a", "alice", "bob")
	if _, err := s.Renew("ctx-a", conversationNow.Add(30*time.Minute)); !errors.Is(err, impl.ErrRenewalNotExtended) {
		t.Fatalf("equal expiry error = %v, want ErrRenewalNotExtended", err)
	}
	if _, err := s.Renew("ctx-a", conversationNow.Add(10*time.Minute)); !errors.Is(err, impl.ErrRenewalNotExtended) {
		t.Fatalf("shorter expiry error = %v, want ErrRenewalNotExtended", err)
	}
	ctx, ok := s.ContextState("ctx-a")
	if !ok || !ctx.ExpiresAt.Equal(conversationNow.Add(30*time.Minute)) || ctx.Instance != 0 {
		t.Fatalf("context after rejected renewals = %+v/%v, want the original expiry", ctx, ok)
	}
}

func TestRenewRejectsCancelledAndExpiredContexts(t *testing.T) {
	s := newConversation(conversationConfig())
	mustEstablish(t, s, "ctx-cancelled", "alice", "bob")
	if err := s.Cancel("ctx-cancelled"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if _, err := s.Renew("ctx-cancelled", conversationNow.Add(45*time.Minute)); !errors.Is(err, impl.ErrContextCancelled) {
		t.Fatalf("cancelled renewal error = %v, want ErrContextCancelled", err)
	}
	mustEstablish(t, s, "ctx-expired", "alice", "bob")
	s.SetNow(conversationNow.Add(30 * time.Minute))
	if _, err := s.Renew("ctx-expired", conversationNow.Add(60*time.Minute)); !errors.Is(err, impl.ErrContextExpired) {
		t.Fatalf("expired renewal error = %v, want ErrContextExpired", err)
	}
	if stats := s.Stats(); stats.Cancelled != 1 || stats.Expired != 1 {
		t.Fatalf("stats = %+v, want one cancelled and one expired context", stats)
	}
}

func TestCancelIsIdempotentAndRequiresKnownContext(t *testing.T) {
	s := newConversation(conversationConfig())
	if err := s.Cancel("ctx-missing"); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("unknown cancel error = %v, want ErrContextNotFound", err)
	}
	mustEstablish(t, s, "ctx-a", "alice", "bob")
	if err := s.Cancel("ctx-a"); err != nil {
		t.Fatalf("first Cancel failed: %v", err)
	}
	if err := s.Cancel("ctx-a"); err != nil {
		t.Fatalf("idempotent Cancel failed: %v", err)
	}
	ctx, ok := s.ContextState("ctx-a")
	if !ok || ctx.State != "cancelled" {
		t.Fatalf("context after repeated cancel = %+v/%v, want cancelled", ctx, ok)
	}
}

func TestStatsTrackContextStatesAndMessages(t *testing.T) {
	s := newConversation(conversationConfig())
	mustEstablish(t, s, "ctx-a", "alice", "bob")
	mustEstablish(t, s, "ctx-b", "carol", "dave")
	mustDerive(t, s, "ctx-a", 1)
	if err := s.Cancel("ctx-b"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	s.SetNow(conversationNow.Add(30 * time.Minute))
	ctx, ok := s.ContextState("ctx-a")
	if !ok || ctx.State != "expired" {
		t.Fatalf("ctx-a = %+v/%v, want expired", ctx, ok)
	}
	mustEstablish(t, s, "ctx-c", "erin", "frank")
	mustDerive(t, s, "ctx-c", 1)
	stats := s.Stats()
	if stats.Contexts != 3 || stats.Active != 1 || stats.Expired != 1 || stats.Cancelled != 1 || stats.Messages != 2 {
		t.Fatalf("stats = %+v, want one active, one expired, one cancelled and two messages", stats)
	}
}

func TestSnapshotRestorePreservesInstanceAndExpiry(t *testing.T) {
	s := newConversation(conversationConfig())
	mustEstablish(t, s, "ctx-a", "alice", "bob")
	first := mustDerive(t, s, "ctx-a", 1)
	second := mustDerive(t, s, "ctx-a", 2)
	before, ok := s.ContextState("ctx-a")
	if !ok {
		t.Fatal("ContextState missed the context before snapshot")
	}
	data, err := s.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newConversation(impl.ConversationConfig{DefaultLifetime: time.Minute, MaxLifetime: time.Minute})
	restored.SetNow(conversationNow.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	after, ok := restored.ContextState("ctx-a")
	if !ok || after.ContextID != before.ContextID || after.Instance != 2 || after.Messages != 2 || after.State != "active" {
		t.Fatalf("restored context = %+v/%v, want the snapshot with instance 2", after, ok)
	}
	if !after.ExpiresAt.Equal(before.ExpiresAt) {
		t.Fatalf("restored expiry = %v, want %v", after.ExpiresAt, before.ExpiresAt)
	}
	peers, ok := restored.Peers("ctx-a")
	if !ok || peers[0] != "alice" || peers[1] != "bob" {
		t.Fatalf("restored peers = %v/%v, want alice/bob", peers, ok)
	}
	third := mustDerive(t, restored, "ctx-a", 3)
	if third.Key == first.Key || third.Key == second.Key {
		t.Fatalf("restored derivation reused an old key %q", third.Key)
	}
	if stats := restored.Stats(); stats.Messages != 3 || stats.Active != 1 {
		t.Fatalf("restored stats = %+v, want three messages on one active context", stats)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	s := newConversation(conversationConfig())
	mustEstablish(t, s, "ctx-a", "alice", "bob")
	mustDerive(t, s, "ctx-a", 1)
	before := s.Stats()
	if err := s.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := s.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object restore error = %v, want ErrBadSnapshot", err)
	}
	if after := s.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	ctx, ok := s.ContextState("ctx-a")
	if !ok || ctx.Instance != 1 || ctx.State != "active" {
		t.Fatalf("context after bad restore = %+v/%v, want active instance 1", ctx, ok)
	}
	key := mustDerive(t, s, "ctx-a", 2)
	if key.Instance != 2 {
		t.Fatalf("derivation after bad restore = %+v, want instance 2", key)
	}
}

func TestConcurrentEstablishCreatesSingleContext(t *testing.T) {
	s := newConversation(conversationConfig())
	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.Establish("ctx-a", "alice", "bob")
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	created := 0
	duplicates := 0
	for err := range errs {
		switch {
		case err == nil:
			created++
		case errors.Is(err, impl.ErrContextExists):
			duplicates++
		default:
			t.Fatalf("unexpected establish error = %v", err)
		}
	}
	if created != 1 || duplicates != workers-1 {
		t.Fatalf("created/duplicates = %d/%d, want 1/%d", created, duplicates, workers-1)
	}
	if stats := s.Stats(); stats.Contexts != 1 || stats.Active != 1 {
		t.Fatalf("stats after concurrent establish = %+v, want one active context", stats)
	}
}

func TestConcurrentDeriveOnDistinctContexts(t *testing.T) {
	s := newConversation(conversationConfig())
	const workers = 32
	for i := 0; i < workers; i++ {
		mustEstablish(t, s, fmt.Sprintf("ctx-%02d", i), "alice", "bob")
	}
	var wg sync.WaitGroup
	keys := make(chan string, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			key, err := s.Derive(fmt.Sprintf("ctx-%02d", index), 1)
			if err != nil {
				errs <- err
				return
			}
			keys <- key.Key
		}(i)
	}
	wg.Wait()
	close(errs)
	close(keys)
	for err := range errs {
		t.Fatalf("concurrent derive error = %v, want nil", err)
	}
	seen := map[string]bool{}
	for key := range keys {
		if key == "" {
			t.Fatal("concurrent derive returned an empty key")
		}
		if seen[key] {
			t.Fatalf("concurrent derive reused key %q", key)
		}
		seen[key] = true
	}
	if len(seen) != workers {
		t.Fatalf("distinct keys = %d, want %d", len(seen), workers)
	}
	if stats := s.Stats(); stats.Contexts != workers || stats.Messages != workers {
		t.Fatalf("stats = %+v, want %d contexts and messages", stats, workers)
	}
}
