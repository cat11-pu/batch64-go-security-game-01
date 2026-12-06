package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-11"
)

var cascadeNow = time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)

func newCascade(cfg impl.CascadeConfig) *impl.CredentialGenerationCascade {
	c := impl.NewCredentialGenerationCascade(cfg)
	c.SetNow(cascadeNow)
	return c
}

func cascadeConfig() impl.CascadeConfig {
	return impl.CascadeConfig{OverlapWindow: 10 * time.Minute, MaxGenerations: 32}
}

func mustIssue(t *testing.T, c *impl.CredentialGenerationCascade, credentialID string) impl.Generation {
	t.Helper()
	g, err := c.IssueCredential(credentialID)
	if err != nil {
		t.Fatalf("IssueCredential(%q) failed: %v", credentialID, err)
	}
	return g
}

func mustRotate(t *testing.T, c *impl.CredentialGenerationCascade, credentialID string) impl.Generation {
	t.Helper()
	g, err := c.Rotate(credentialID)
	if err != nil {
		t.Fatalf("Rotate(%q) failed: %v", credentialID, err)
	}
	return g
}

func mustAuth(t *testing.T, c *impl.CredentialGenerationCascade, credentialID string, generation int, sessionID string) impl.SessionBinding {
	t.Helper()
	b, err := c.Authenticate(credentialID, generation, sessionID)
	if err != nil {
		t.Fatalf("Authenticate(%q, %d, %q) failed: %v", credentialID, generation, sessionID, err)
	}
	return b
}

func TestIssueCredentialValidatesAndStartsFirstGeneration(t *testing.T) {
	c := newCascade(cascadeConfig())
	if _, err := c.IssueCredential(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential error = %v, want ErrInvalidRequest", err)
	}
	first := mustIssue(t, c, "credential-a")
	if first.Number != 1 || first.State != "active" || first.CredentialID != "credential-a" {
		t.Fatalf("first generation = %+v, want active generation 1", first)
	}
	if !first.OverlapUntil.IsZero() {
		t.Fatalf("first generation overlap deadline = %v, want zero", first.OverlapUntil)
	}
	if !first.CreatedAt.Equal(cascadeNow) {
		t.Fatalf("first generation created at = %v, want %v", first.CreatedAt, cascadeNow)
	}
	if _, err := c.IssueCredential("credential-a"); !errors.Is(err, impl.ErrCredentialExists) {
		t.Fatalf("duplicate credential error = %v, want ErrCredentialExists", err)
	}
	stored, ok := c.GenerationState("credential-a", 1)
	if !ok || stored.State != "active" || stored.Number != 1 {
		t.Fatalf("GenerationState = %+v/%v, want active generation 1", stored, ok)
	}
	stats := c.Stats()
	if stats.Credentials != 1 || stats.ActiveGenerations != 1 || stats.OverlapGenerations != 0 {
		t.Fatalf("stats = %+v, want one credential and one active generation", stats)
	}
}

func TestRotateTurnsActiveGenerationIntoOverlap(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	second := mustRotate(t, c, "credential-a")
	if second.Number != 2 || second.State != "active" {
		t.Fatalf("rotated generation = %+v, want active generation 2", second)
	}
	first, ok := c.GenerationState("credential-a", 1)
	if !ok || first.State != "overlap" {
		t.Fatalf("generation 1 = %+v/%v, want overlap", first, ok)
	}
	if !first.OverlapUntil.Equal(cascadeNow.Add(10 * time.Minute)) {
		t.Fatalf("overlap deadline = %v, want %v", first.OverlapUntil, cascadeNow.Add(10*time.Minute))
	}
	stats := c.Stats()
	if stats.ActiveGenerations != 1 || stats.OverlapGenerations != 1 {
		t.Fatalf("stats = %+v, want one active and one overlap generation", stats)
	}
	c.SetNow(cascadeNow.Add(5 * time.Minute))
	if _, err := c.Rotate("credential-missing"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("rotate unknown credential error = %v, want ErrCredentialNotFound", err)
	}
}

func TestAuthenticateRejectsInvalidAndUnknownTargets(t *testing.T) {
	c := newCascade(cascadeConfig())
	if _, err := c.Authenticate("", 1, "session-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank credential error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Authenticate("credential-a", 1, " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	if _, err := c.Authenticate("credential-missing", 1, "session-a"); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	mustIssue(t, c, "credential-a")
	if _, err := c.Authenticate("credential-a", 9, "session-a"); !errors.Is(err, impl.ErrGenerationNotFound) {
		t.Fatalf("unknown generation error = %v, want ErrGenerationNotFound", err)
	}
	if stats := c.Stats(); stats.ActiveSessions != 0 || stats.RevokedSessions != 0 {
		t.Fatalf("stats after rejected authentication = %+v, want no sessions", stats)
	}
}

func TestAuthenticateBindsSessionWithStableRecord(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	first := mustAuth(t, c, "credential-a", 1, "session-a")
	if first.CredentialID != "credential-a" || first.Generation != 1 || !first.Active {
		t.Fatalf("binding = %+v, want active generation 1", first)
	}
	if !first.BoundAt.Equal(cascadeNow) {
		t.Fatalf("bound at = %v, want %v", first.BoundAt, cascadeNow)
	}
	again := mustAuth(t, c, "credential-a", 1, "session-a")
	if !again.BoundAt.Equal(first.BoundAt) {
		t.Fatalf("repeat bound at = %v, want %v", again.BoundAt, first.BoundAt)
	}
	stored, ok := c.SessionState("session-a")
	if !ok || stored.Generation != 1 || !stored.Active {
		t.Fatalf("SessionState = %+v/%v, want active generation 1", stored, ok)
	}
	stats := c.Stats()
	if stats.ActiveSessions != 1 || stats.RevokedSessions != 0 {
		t.Fatalf("stats = %+v, want one active session", stats)
	}
}

func TestOverlapGenerationServesExistingSession(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	original := mustAuth(t, c, "credential-a", 1, "session-a")
	mustRotate(t, c, "credential-a")
	refreshed := mustAuth(t, c, "credential-a", 1, "session-a")
	if refreshed.Generation != 1 || !refreshed.Active {
		t.Fatalf("refreshed binding = %+v, want active generation 1", refreshed)
	}
	if !refreshed.BoundAt.Equal(original.BoundAt) {
		t.Fatalf("refreshed bound at = %v, want %v", refreshed.BoundAt, original.BoundAt)
	}
	stats := c.Stats()
	if stats.ActiveSessions != 1 || stats.ActiveGenerations != 1 || stats.OverlapGenerations != 1 {
		t.Fatalf("stats = %+v, want one session across active and overlap generations", stats)
	}
}

func TestRetireOnlyAcceptsOverlapGeneration(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	mustRotate(t, c, "credential-a")
	if err := c.Retire("credential-a", 1); err != nil {
		t.Fatalf("Retire overlap generation failed: %v", err)
	}
	first, ok := c.GenerationState("credential-a", 1)
	if !ok || first.State != "retired" {
		t.Fatalf("retired generation = %+v/%v, want retired", first, ok)
	}
	if _, err := c.Authenticate("credential-a", 1, "session-a"); !errors.Is(err, impl.ErrGenerationExpired) {
		t.Fatalf("authenticate retired generation error = %v, want ErrGenerationExpired", err)
	}
	if err := c.Retire("credential-a", 2); !errors.Is(err, impl.ErrGenerationActive) {
		t.Fatalf("retire active generation error = %v, want ErrGenerationActive", err)
	}
	if err := c.Retire("credential-missing", 1); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("retire unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if err := c.Retire("credential-a", 7); !errors.Is(err, impl.ErrGenerationNotFound) {
		t.Fatalf("retire unknown generation error = %v, want ErrGenerationNotFound", err)
	}
}

func TestExpiredOverlapRetiresButKeepsSessions(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	mustAuth(t, c, "credential-a", 1, "session-a")
	mustRotate(t, c, "credential-a")
	c.SetNow(cascadeNow.Add(10 * time.Minute))
	first, ok := c.GenerationState("credential-a", 1)
	if !ok || first.State != "retired" {
		t.Fatalf("expired overlap = %+v/%v, want retired", first, ok)
	}
	binding, ok := c.SessionState("session-a")
	if !ok || !binding.Active || binding.Generation != 1 {
		t.Fatalf("binding after overlap expiry = %+v/%v, want active generation 1", binding, ok)
	}
	if _, err := c.Authenticate("credential-a", 1, "session-a"); !errors.Is(err, impl.ErrGenerationExpired) {
		t.Fatalf("authenticate expired overlap error = %v, want ErrGenerationExpired", err)
	}
	stats := c.Stats()
	if stats.OverlapGenerations != 0 || stats.ActiveGenerations != 1 || stats.ActiveSessions != 1 {
		t.Fatalf("stats after overlap expiry = %+v, want no overlap and one active session", stats)
	}
}

func TestRevokeCascadesOnlyBoundGeneration(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	mustAuth(t, c, "credential-a", 1, "session-old")
	mustRotate(t, c, "credential-a")
	mustAuth(t, c, "credential-a", 2, "session-new-1")
	mustAuth(t, c, "credential-a", 2, "session-new-2")
	revoked, err := c.Revoke("credential-a", 1)
	if err != nil || revoked != 1 {
		t.Fatalf("Revoke = %d/%v, want one revoked session", revoked, err)
	}
	old, ok := c.SessionState("session-old")
	if !ok || old.Active {
		t.Fatalf("old session = %+v/%v, want inactive binding", old, ok)
	}
	for _, sessionID := range []string{"session-new-1", "session-new-2"} {
		binding, ok := c.SessionState(sessionID)
		if !ok || !binding.Active || binding.Generation != 2 {
			t.Fatalf("session %q = %+v/%v, want active generation 2", sessionID, binding, ok)
		}
	}
	state, ok := c.GenerationState("credential-a", 1)
	if !ok || state.State != "revoked" {
		t.Fatalf("revoked generation = %+v/%v, want revoked", state, ok)
	}
	tombstones := c.Tombstones("credential-a")
	if len(tombstones) != 1 || tombstones[0] != 1 {
		t.Fatalf("tombstones = %v, want [1]", tombstones)
	}
	stats := c.Stats()
	if stats.ActiveSessions != 2 || stats.RevokedSessions != 1 || stats.RevokedGenerations != 1 {
		t.Fatalf("stats after revoke = %+v, want two active and one revoked session", stats)
	}
}

func TestRevokeRejectsUnknownAndRepeatedTargets(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	mustRotate(t, c, "credential-a")
	mustRotate(t, c, "credential-a")
	if _, err := c.Revoke("credential-missing", 1); !errors.Is(err, impl.ErrCredentialNotFound) {
		t.Fatalf("revoke unknown credential error = %v, want ErrCredentialNotFound", err)
	}
	if _, err := c.Revoke("credential-a", 8); !errors.Is(err, impl.ErrGenerationNotFound) {
		t.Fatalf("revoke unknown generation error = %v, want ErrGenerationNotFound", err)
	}
	if _, err := c.Revoke("credential-a", 3); err != nil {
		t.Fatalf("revoke active generation failed: %v", err)
	}
	if _, err := c.Revoke("credential-a", 1); err != nil {
		t.Fatalf("revoke overlap generation failed: %v", err)
	}
	if _, err := c.Revoke("credential-a", 3); !errors.Is(err, impl.ErrGenerationRevoked) {
		t.Fatalf("repeated revoke error = %v, want ErrGenerationRevoked", err)
	}
	tombstones := c.Tombstones("credential-a")
	if len(tombstones) != 2 || tombstones[0] != 1 || tombstones[1] != 3 {
		t.Fatalf("tombstones = %v, want [1 3]", tombstones)
	}
	if stats := c.Stats(); stats.RevokedGenerations != 2 {
		t.Fatalf("revoked generations = %d, want 2", stats.RevokedGenerations)
	}
}

func TestGenerationBudgetLimitsRotations(t *testing.T) {
	c := newCascade(impl.CascadeConfig{OverlapWindow: 10 * time.Minute, MaxGenerations: 2})
	mustIssue(t, c, "credential-a")
	mustRotate(t, c, "credential-a")
	if _, err := c.Rotate("credential-a"); !errors.Is(err, impl.ErrGenerationBudget) {
		t.Fatalf("rotation over budget error = %v, want ErrGenerationBudget", err)
	}
	second, _ := c.GenerationState("credential-a", 2)
	first, _ := c.GenerationState("credential-a", 1)
	if second.State != "active" || first.State != "overlap" {
		t.Fatalf("generations after budget rejection = %q/%q, want active/overlap", second.State, first.State)
	}
	if _, err := c.Revoke("credential-a", 1); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	third := mustRotate(t, c, "credential-a")
	if third.Number != 3 || third.State != "active" {
		t.Fatalf("rotation after freeing budget = %+v, want active generation 3", third)
	}
}

func TestGenerationNumbersNeverReuseRevokedNumbers(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	mustRotate(t, c, "credential-a")
	if _, err := c.Revoke("credential-a", 2); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	third := mustRotate(t, c, "credential-a")
	if third.Number != 3 {
		t.Fatalf("generation after revoking 2 = %d, want 3", third.Number)
	}
	state, ok := c.GenerationState("credential-a", 2)
	if !ok || state.State != "revoked" {
		t.Fatalf("generation 2 = %+v/%v, want revoked", state, ok)
	}
	tombstones := c.Tombstones("credential-a")
	if len(tombstones) != 1 || tombstones[0] != 2 {
		t.Fatalf("tombstones = %v, want [2]", tombstones)
	}
}

func TestConcurrentAuthenticateCreatesSingleBinding(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	const workers = 32
	var wg sync.WaitGroup
	bindings := make(chan impl.SessionBinding, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			binding, err := c.Authenticate("credential-a", 1, "session-a")
			if err != nil {
				t.Errorf("concurrent authenticate error = %v, want nil", err)
				return
			}
			bindings <- binding
		}()
	}
	wg.Wait()
	close(bindings)
	var boundAt time.Time
	count := 0
	for binding := range bindings {
		if binding.Generation != 1 || !binding.Active {
			t.Fatalf("binding = %+v, want active generation 1", binding)
		}
		if count == 0 {
			boundAt = binding.BoundAt
		} else if !binding.BoundAt.Equal(boundAt) {
			t.Fatalf("binding times diverged: %v vs %v", binding.BoundAt, boundAt)
		}
		count++
	}
	if count != workers {
		t.Fatalf("bindings = %d, want %d", count, workers)
	}
	if stats := c.Stats(); stats.ActiveSessions != 1 || stats.RevokedSessions != 0 {
		t.Fatalf("stats after concurrent authentication = %+v, want one active session", stats)
	}
}

func TestSnapshotRestorePreservesGenerationsAndSessions(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	mustAuth(t, c, "credential-a", 1, "session-old")
	mustRotate(t, c, "credential-a")
	mustAuth(t, c, "credential-a", 2, "session-new")
	if _, err := c.Revoke("credential-a", 1); err != nil {
		t.Fatalf("Revoke failed: %v", err)
	}
	data, err := c.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newCascade(impl.CascadeConfig{OverlapWindow: time.Minute, MaxGenerations: 4})
	restored.SetNow(cascadeNow.Add(time.Hour))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	old, ok := restored.SessionState("session-old")
	if !ok || old.Active {
		t.Fatalf("restored old session = %+v/%v, want inactive", old, ok)
	}
	current, ok := restored.SessionState("session-new")
	if !ok || !current.Active || current.Generation != 2 {
		t.Fatalf("restored current session = %+v/%v, want active generation 2", current, ok)
	}
	if tombstones := restored.Tombstones("credential-a"); len(tombstones) != 1 || tombstones[0] != 1 {
		t.Fatalf("restored tombstones = %v, want [1]", tombstones)
	}
	next := mustRotate(t, restored, "credential-a")
	if next.Number != 3 || next.State != "active" {
		t.Fatalf("rotation after restore = %+v, want active generation 3", next)
	}
	if restored.Stats().ActiveSessions != 1 || restored.Stats().RevokedSessions != 1 {
		t.Fatalf("restored stats = %+v, want one active and one revoked session", restored.Stats())
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	c := newCascade(cascadeConfig())
	mustIssue(t, c, "credential-a")
	mustAuth(t, c, "credential-a", 1, "session-a")
	mustRotate(t, c, "credential-a")
	before := c.Stats()
	if err := c.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := c.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if after := c.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	binding, ok := c.SessionState("session-a")
	if !ok || !binding.Active || binding.Generation != 1 {
		t.Fatalf("session after bad restore = %+v/%v, want active generation 1", binding, ok)
	}
	if state, ok := c.GenerationState("credential-a", 2); !ok || state.State != "active" {
		t.Fatalf("generation after bad restore = %+v/%v, want active generation 2", state, ok)
	}
}

func TestConcurrentRotateKeepsSingleActiveGeneration(t *testing.T) {
	c := newCascade(impl.CascadeConfig{OverlapWindow: 30 * time.Minute, MaxGenerations: 32})
	mustIssue(t, c, "credential-a")
	const rotations = 8
	var wg sync.WaitGroup
	errs := make(chan error, rotations)
	for i := 0; i < rotations; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := c.Rotate("credential-a"); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent rotate error = %v, want nil", err)
	}
	stats := c.Stats()
	if stats.ActiveGenerations != 1 || stats.OverlapGenerations != rotations {
		t.Fatalf("stats after concurrent rotation = %+v, want one active and %d overlap", stats, rotations)
	}
	highest := rotations + 1
	if state, ok := c.GenerationState("credential-a", highest); !ok || state.State != "active" {
		t.Fatalf("highest generation = %+v/%v, want active generation %d", state, ok, highest)
	}
}
