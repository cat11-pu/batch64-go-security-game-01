package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-05"
)

var promptNow = time.Date(2026, 10, 22, 11, 0, 0, 0, time.UTC)

func newPromptArbiter(requiredConsent int) *impl.PromptSetArbiter {
	a := impl.NewPromptSetArbiter(impl.PromptConfig{RequiredConsentVersion: requiredConsent})
	a.SetNow(promptNow)
	return a
}

func mustOpenSession(t *testing.T, a *impl.PromptSetArbiter, sessionID, acr string, expiresAt time.Time) impl.SessionInfo {
	t.Helper()
	session, err := a.OpenSession(sessionID, acr, expiresAt)
	if err != nil {
		t.Fatalf("OpenSession(%q) failed: %v", sessionID, err)
	}
	return session
}

func TestParsePromptAcceptsKnownValues(t *testing.T) {
	a := newPromptArbiter(1)
	empty, err := a.ParsePrompt("")
	if err != nil {
		t.Fatalf("ParsePrompt(%q) error = %v, want nil", "", err)
	}
	if len(empty) != 0 {
		t.Fatalf("ParsePrompt(%q) = %v, want an empty set", "", empty)
	}
	single, err := a.ParsePrompt("login")
	if err != nil {
		t.Fatalf("ParsePrompt(login) error = %v, want nil", err)
	}
	if len(single) != 1 || single[0] != impl.PromptLogin {
		t.Fatalf("ParsePrompt(login) = %v, want [login]", single)
	}
	pair, err := a.ParsePrompt("login consent")
	if err != nil {
		t.Fatalf("ParsePrompt(login consent) error = %v, want nil", err)
	}
	if len(pair) != 2 || pair[0] != impl.PromptLogin || pair[1] != impl.PromptConsent {
		t.Fatalf("ParsePrompt(login consent) = %v, want [login consent]", pair)
	}
	selection, err := a.ParsePrompt("consent select_account")
	if err != nil {
		t.Fatalf("ParsePrompt(consent select_account) error = %v, want nil", err)
	}
	if len(selection) != 2 || selection[0] != impl.PromptConsent || selection[1] != impl.PromptSelectAccount {
		t.Fatalf("ParsePrompt(consent select_account) = %v, want [consent select_account]", selection)
	}
}

func TestOpenSessionValidatesAndRejectsDuplicates(t *testing.T) {
	a := newPromptArbiter(2)
	if got := a.Config().RequiredConsentVersion; got != 2 {
		t.Fatalf("Config().RequiredConsentVersion = %d, want 2", got)
	}
	if _, err := a.OpenSession(" ", "aal1", promptNow.Add(time.Hour)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank session error = %v, want ErrInvalidRequest", err)
	}
	session := mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))
	if session.SessionID != "session-1" || session.ACR != "aal1" {
		t.Fatalf("session identity = %+v, want session-1/aal1", session)
	}
	if !session.ExpiresAt.Equal(promptNow.Add(time.Hour)) {
		t.Fatalf("expires at = %v, want %v", session.ExpiresAt, promptNow.Add(time.Hour))
	}
	if !session.CreatedAt.Equal(promptNow) {
		t.Fatalf("created at = %v, want %v", session.CreatedAt, promptNow)
	}
	if _, err := a.OpenSession("session-1", "aal2", promptNow.Add(time.Hour)); !errors.Is(err, impl.ErrSessionExists) {
		t.Fatalf("duplicate session error = %v, want ErrSessionExists", err)
	}
	if _, ok := a.Session("session-ghost"); ok {
		t.Fatal("unknown session was reported as open")
	}
	if stats := a.Stats(); stats.Sessions != 1 {
		t.Fatalf("sessions = %d, want 1", stats.Sessions)
	}
}

func TestDecideEmptyPromptNeedsNothing(t *testing.T) {
	a := newPromptArbiter(1)
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))
	decision, err := a.Decide("session-1", "")
	if err != nil {
		t.Fatalf("Decide failed: %v", err)
	}
	if decision.NeedsLogin || decision.NeedsConsent || decision.NeedsAccountSelection || decision.InvalidateSession {
		t.Fatalf("decision = %+v, want no requirements", decision)
	}
	if len(decision.Prompts) != 0 {
		t.Fatalf("decision prompts = %v, want an empty set", decision.Prompts)
	}
	if _, ok := a.Session("session-1"); !ok {
		t.Fatal("empty prompt removed the session")
	}
	if stats := a.Stats(); stats.Decisions != 1 {
		t.Fatalf("decisions = %d, want 1", stats.Decisions)
	}
}

func TestDecideNoneKeepsValidSession(t *testing.T) {
	a := newPromptArbiter(1)
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))
	decision, err := a.Decide("session-1", impl.PromptNone)
	if err != nil {
		t.Fatalf("Decide(none) failed: %v", err)
	}
	if decision.NeedsLogin || decision.NeedsConsent || decision.NeedsAccountSelection || decision.InvalidateSession {
		t.Fatalf("decision = %+v, want no requirements", decision)
	}
	if len(decision.Prompts) != 1 || decision.Prompts[0] != impl.PromptNone {
		t.Fatalf("decision prompts = %v, want [none]", decision.Prompts)
	}
	if _, ok := a.Session("session-1"); !ok {
		t.Fatal("none prompt removed a valid session")
	}
}

func TestDecideRejectsNoneWithOtherPrompts(t *testing.T) {
	a := newPromptArbiter(1)
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))
	if _, err := a.Decide("session-1", "none login"); !errors.Is(err, impl.ErrPromptConflict) {
		t.Fatalf("none with login error = %v, want ErrPromptConflict", err)
	}
	if _, ok := a.Session("session-1"); !ok {
		t.Fatal("conflicting prompt set removed the session")
	}
	stats := a.Stats()
	if stats.Decisions != 0 || stats.Rejections != 1 {
		t.Fatalf("stats = %+v, want no decision and one rejection", stats)
	}
}

func TestDecideLoginInvalidatesSession(t *testing.T) {
	a := newPromptArbiter(1)
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))
	decision, err := a.Decide("session-1", impl.PromptLogin)
	if err != nil {
		t.Fatalf("Decide(login) failed: %v", err)
	}
	if !decision.NeedsLogin || !decision.InvalidateSession {
		t.Fatalf("decision = %+v, want login required and session invalidated", decision)
	}
	if len(decision.Prompts) != 1 || decision.Prompts[0] != impl.PromptLogin {
		t.Fatalf("decision prompts = %v, want [login]", decision.Prompts)
	}
	if _, ok := a.Session("session-1"); ok {
		t.Fatal("login decision left the session open")
	}
	if stats := a.Stats(); stats.Sessions != 0 {
		t.Fatalf("sessions = %d, want 0", stats.Sessions)
	}
}

func TestDecideExpiredSessionNeedsLogin(t *testing.T) {
	a := newPromptArbiter(1)
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Minute))
	a.SetNow(promptNow.Add(2 * time.Minute))
	decision, err := a.Decide("session-1", "")
	if err != nil {
		t.Fatalf("Decide on expired session failed: %v", err)
	}
	if !decision.NeedsLogin || !decision.InvalidateSession {
		t.Fatalf("decision = %+v, want login required", decision)
	}
}

func TestDecideConsentRequiresCurrentVersion(t *testing.T) {
	a := newPromptArbiter(3)
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))
	decision, err := a.Decide("session-1", impl.PromptConsent)
	if err != nil {
		t.Fatalf("Decide(consent) failed: %v", err)
	}
	if !decision.NeedsConsent {
		t.Fatalf("decision = %+v, want consent required", decision)
	}
	if err := a.GrantConsent("session-1", 3); err != nil {
		t.Fatalf("GrantConsent failed: %v", err)
	}
	decision, err = a.Decide("session-1", impl.PromptConsent)
	if err != nil {
		t.Fatalf("second Decide(consent) failed: %v", err)
	}
	if decision.NeedsConsent {
		t.Fatalf("decision after current consent = %+v, want no consent requirement", decision)
	}
}

func TestGrantConsentValidatesAndIsMonotonic(t *testing.T) {
	a := newPromptArbiter(2)
	if err := a.GrantConsent("session-ghost", 1); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown session error = %v, want ErrSessionUnknown", err)
	}
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))
	if err := a.GrantConsent("session-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero version error = %v, want ErrInvalidRequest", err)
	}
	if err := a.GrantConsent("session-1", 2); err != nil {
		t.Fatalf("GrantConsent(2) failed: %v", err)
	}
	if err := a.GrantConsent("session-1", 1); !errors.Is(err, impl.ErrConsentRegression) {
		t.Fatalf("regressing version error = %v, want ErrConsentRegression", err)
	}
	session, ok := a.Session("session-1")
	if !ok || session.ConsentVersion != 2 {
		t.Fatalf("session = %+v/%v, want consent version 2", session, ok)
	}
	if err := a.GrantConsent("session-1", 2); err != nil {
		t.Fatalf("idempotent GrantConsent failed: %v", err)
	}
}

func TestSelectAccountRequiresSessionAndNonBlankAccount(t *testing.T) {
	a := newPromptArbiter(1)
	if err := a.SelectAccount("session-ghost", "acct-1"); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown session error = %v, want ErrSessionUnknown", err)
	}
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))
	if err := a.SelectAccount("session-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank account error = %v, want ErrInvalidRequest", err)
	}
	if err := a.SelectAccount("session-1", "acct-1"); err != nil {
		t.Fatalf("SelectAccount failed: %v", err)
	}
	session, ok := a.Session("session-1")
	if !ok || !session.AccountSelected || session.AccountID != "acct-1" {
		t.Fatalf("session = %+v/%v, want acct-1 selected", session, ok)
	}
	if stats := a.Stats(); stats.AccountSelections != 1 {
		t.Fatalf("account selections = %d, want 1", stats.AccountSelections)
	}
}

func TestDecideSelectAccountIsForced(t *testing.T) {
	a := newPromptArbiter(1)
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))
	if err := a.SelectAccount("session-1", "acct-1"); err != nil {
		t.Fatalf("SelectAccount failed: %v", err)
	}
	decision, err := a.Decide("session-1", impl.PromptSelectAccount)
	if err != nil {
		t.Fatalf("Decide(select_account) failed: %v", err)
	}
	if !decision.NeedsAccountSelection {
		t.Fatalf("decision = %+v, want account selection required", decision)
	}
	if decision.NeedsLogin || decision.NeedsConsent {
		t.Fatalf("decision = %+v, want only account selection", decision)
	}
}

func TestDecideUnknownSession(t *testing.T) {
	a := newPromptArbiter(1)
	if _, err := a.Decide("session-ghost", ""); !errors.Is(err, impl.ErrSessionUnknown) {
		t.Fatalf("unknown session error = %v, want ErrSessionUnknown", err)
	}
	stats := a.Stats()
	if stats.Decisions != 0 || stats.Rejections != 1 {
		t.Fatalf("stats = %+v, want no decision and one rejection", stats)
	}
}

func TestConcurrentGrantConsentKeepsVersion(t *testing.T) {
	a := newPromptArbiter(5)
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))

	const workers = 32
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- a.GrantConsent("session-1", 5)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent GrantConsent error = %v", err)
		}
	}
	session, ok := a.Session("session-1")
	if !ok || session.ConsentVersion != 5 {
		t.Fatalf("session = %+v/%v, want consent version 5", session, ok)
	}
	if err := a.GrantConsent("session-1", 4); !errors.Is(err, impl.ErrConsentRegression) {
		t.Fatalf("regressing version error = %v, want ErrConsentRegression", err)
	}
	if stats := a.Stats(); stats.ConsentRecords != 1 || stats.Sessions != 1 {
		t.Fatalf("stats = %+v, want one session with one consent record", stats)
	}
}

func TestSnapshotRestorePreservesSessionState(t *testing.T) {
	a := newPromptArbiter(3)
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(2*time.Hour))
	mustOpenSession(t, a, "session-2", "aal2", promptNow.Add(2*time.Hour))
	if err := a.GrantConsent("session-1", 3); err != nil {
		t.Fatalf("GrantConsent failed: %v", err)
	}
	if err := a.SelectAccount("session-2", "acct-2"); err != nil {
		t.Fatalf("SelectAccount failed: %v", err)
	}
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPromptArbiter(3)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	first, ok := restored.Session("session-1")
	if !ok || first.ConsentVersion != 3 {
		t.Fatalf("restored session-1 = %+v/%v, want consent version 3", first, ok)
	}
	second, ok := restored.Session("session-2")
	if !ok || !second.AccountSelected || second.AccountID != "acct-2" {
		t.Fatalf("restored session-2 = %+v/%v, want acct-2 selected", second, ok)
	}
	decision, err := restored.Decide("session-1", impl.PromptConsent)
	if err != nil {
		t.Fatalf("Decide(consent) after restore failed: %v", err)
	}
	if decision.NeedsConsent {
		t.Fatalf("decision = %+v, want the restored consent to satisfy the requirement", decision)
	}
	decision, err = restored.Decide("session-2", impl.PromptSelectAccount)
	if err != nil {
		t.Fatalf("Decide(select_account) after restore failed: %v", err)
	}
	if !decision.NeedsAccountSelection {
		t.Fatalf("decision = %+v, want account selection required", decision)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	a := newPromptArbiter(1)
	mustOpenSession(t, a, "session-1", "aal1", promptNow.Add(time.Hour))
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
	if _, ok := a.Session("session-1"); !ok {
		t.Fatal("session missing after bad restore")
	}
}
