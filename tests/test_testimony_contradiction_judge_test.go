package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-game-dev-05"
)

func judgeConfig() impl.TestimonyConfig {
	return impl.TestimonyConfig{MistakeLimit: 3, MaxEntries: 8}
}

func newJudge() *impl.TestimonyContradictionJudge {
	return impl.NewTestimonyContradictionJudge(judgeConfig())
}

func testimonyEntries() []impl.EntrySpec {
	return []impl.EntrySpec{
		{EntryID: "e1", AssertionKey: "k1"},
		{EntryID: "e2", AssertionKey: "k2"},
		{EntryID: "e3", AssertionKey: "k3"},
	}
}

func twoEntries() []impl.EntrySpec {
	return []impl.EntrySpec{
		{EntryID: "e1", AssertionKey: "k1"},
		{EntryID: "e2", AssertionKey: "k2"},
	}
}

func mustLoad(t *testing.T, j *impl.TestimonyContradictionJudge, entries []impl.EntrySpec) {
	t.Helper()
	if err := j.LoadTestimony(entries); err != nil {
		t.Fatalf("LoadTestimony failed: %v", err)
	}
}

func mustEvidence(t *testing.T, j *impl.TestimonyContradictionJudge, evidenceID, contradictionKey string) {
	t.Helper()
	if err := j.RegisterEvidence(evidenceID, contradictionKey); err != nil {
		t.Fatalf("RegisterEvidence(%q, %q) failed: %v", evidenceID, contradictionKey, err)
	}
}

func mustBegin(t *testing.T, j *impl.TestimonyContradictionJudge) {
	t.Helper()
	if err := j.BeginSession(); err != nil {
		t.Fatalf("BeginSession failed: %v", err)
	}
}

func mustSubmit(t *testing.T, j *impl.TestimonyContradictionJudge, frame int, requests []impl.PresentRequest) impl.FrameReport {
	t.Helper()
	report, err := j.Submit(frame, requests)
	if err != nil {
		t.Fatalf("Submit(%d) failed: %v", frame, err)
	}
	return report
}

func mustEntry(t *testing.T, j *impl.TestimonyContradictionJudge, entryID string) impl.EntryState {
	t.Helper()
	entry, ok := j.Entry(entryID)
	if !ok {
		t.Fatalf("Entry(%q) not found", entryID)
	}
	return entry
}

func TestLoadTestimonyValidatesEntries(t *testing.T) {
	j := newJudge()
	if err := j.LoadTestimony(nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty testimony error = %v, want ErrInvalidRequest", err)
	}
	if err := j.LoadTestimony([]impl.EntrySpec{
		{EntryID: "e1", AssertionKey: "k1"},
		{EntryID: "e1", AssertionKey: "k2"},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate entry error = %v, want ErrInvalidRequest", err)
	}
	mustLoad(t, j, testimonyEntries())
	if j.Config().MistakeLimit != 3 {
		t.Fatalf("Config = %+v, want mistake limit 3", j.Config())
	}
	entries := j.Entries()
	if len(entries) != 3 || entries[0].EntryID != "e1" || entries[2].EntryID != "e3" {
		t.Fatalf("Entries = %+v, want e1 through e3", entries)
	}
	if !entries[0].Unlocked || entries[1].Unlocked || entries[2].Unlocked {
		t.Fatalf("unlock state = %+v, want only the first entry unlocked", entries)
	}
	first := mustEntry(t, j, "e1")
	if first.AssertionKey != "k1" || first.Index != 0 || first.Rewritten {
		t.Fatalf("first entry = %+v, want k1 at index 0", first)
	}
}

func TestRegisterEvidenceValidatesAndRejectsDuplicates(t *testing.T) {
	j := newJudge()
	if err := j.RegisterEvidence(" ", "k1"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank evidence error = %v, want ErrInvalidRequest", err)
	}
	mustEvidence(t, j, "ev1", "k1")
	if err := j.RegisterEvidence("ev1", "k1"); !errors.Is(err, impl.ErrEvidenceExists) {
		t.Fatalf("duplicate evidence error = %v, want ErrEvidenceExists", err)
	}
	if _, err := j.EvidenceAvailable("ev-missing"); !errors.Is(err, impl.ErrEvidenceNotFound) {
		t.Fatalf("unknown evidence error = %v, want ErrEvidenceNotFound", err)
	}
}

func TestBeginSessionRequiresTestimony(t *testing.T) {
	j := newJudge()
	if err := j.BeginSession(); !errors.Is(err, impl.ErrNoTestimony) {
		t.Fatalf("begin without testimony error = %v, want ErrNoTestimony", err)
	}
	mustLoad(t, j, testimonyEntries())
	mustBegin(t, j)
	if j.Status() != impl.StatusActive {
		t.Fatalf("status = %q, want active", j.Status())
	}
	if err := j.BeginSession(); !errors.Is(err, impl.ErrSessionActive) {
		t.Fatalf("second begin error = %v, want ErrSessionActive", err)
	}
}

func TestSubmitRequiresActiveSession(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	if _, err := j.Submit(1, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev1"}}); !errors.Is(err, impl.ErrNoSession) {
		t.Fatalf("submit without session error = %v, want ErrNoSession", err)
	}
	if j.Mistakes() != 0 {
		t.Fatalf("mistakes = %d, want 0", j.Mistakes())
	}
}

func TestLockedEntryCannotBePresented(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	mustEvidence(t, j, "ev1", "k1")
	mustBegin(t, j)
	report := mustSubmit(t, j, 1, []impl.PresentRequest{{RequestID: 1, EntryID: "e2", EvidenceID: "ev1"}})
	if len(report.Results) != 1 {
		t.Fatalf("results = %d, want 1", len(report.Results))
	}
	if report.Results[0].Applied {
		t.Fatalf("locked result = %+v, want no application", report.Results[0])
	}
	if report.Mistakes != 0 || j.Mistakes() != 0 {
		t.Fatalf("mistakes = %d/%d, want 0", report.Mistakes, j.Mistakes())
	}
	if entry := mustEntry(t, j, "e2"); entry.Rewritten || entry.Unlocked {
		t.Fatalf("locked entry = %+v, want no change", entry)
	}
}

func TestWrongEvidenceAddsOneMistake(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	mustEvidence(t, j, "ev1", "k1")
	mustEvidence(t, j, "ev-wrong", "zzz")
	mustBegin(t, j)
	report := mustSubmit(t, j, 1, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev-wrong"}})
	if len(report.Results) != 1 || !report.Results[0].Mistake || report.Results[0].Matched {
		t.Fatalf("wrong result = %+v, want one mistake without a match", report.Results)
	}
	if j.Mistakes() != 1 {
		t.Fatalf("mistakes = %d, want 1", j.Mistakes())
	}
	if entry := mustEntry(t, j, "e1"); entry.Rewritten {
		t.Fatalf("entry after wrong evidence = %+v, want it untouched", entry)
	}
}

func TestMistakesBelowLimitKeepSessionActive(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	mustEvidence(t, j, "ev-wrong-1", "zzz")
	mustEvidence(t, j, "ev-wrong-2", "zzz")
	mustBegin(t, j)
	mustSubmit(t, j, 1, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev-wrong-1"}})
	report := mustSubmit(t, j, 2, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev-wrong-2"}})
	if j.Mistakes() != 2 || report.Voided {
		t.Fatalf("mistakes = %d, voided = %v, want two mistakes and an active session", j.Mistakes(), report.Voided)
	}
	if j.Status() != impl.StatusActive {
		t.Fatalf("status = %q, want active", j.Status())
	}
}

func TestCorrectEvidenceRewritesAndUnlocks(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	mustEvidence(t, j, "ev1", "k1")
	mustBegin(t, j)
	report := mustSubmit(t, j, 1, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev1"}})
	if len(report.Results) != 1 {
		t.Fatalf("results = %d, want 1", len(report.Results))
	}
	result := report.Results[0]
	if !result.Applied || !result.Matched || !result.Rewritten || result.UnlockedEntry != "e2" {
		t.Fatalf("matched result = %+v, want rewrite and unlock of e2", result)
	}
	if entry := mustEntry(t, j, "e1"); !entry.Rewritten {
		t.Fatalf("entry after match = %+v, want rewritten", entry)
	}
	if entry := mustEntry(t, j, "e2"); !entry.Unlocked {
		t.Fatalf("successor = %+v, want unlocked", entry)
	}
	available, err := j.EvidenceAvailable("ev1")
	if err != nil {
		t.Fatalf("EvidenceAvailable failed: %v", err)
	}
	if available {
		t.Fatal("consumed evidence is still reported available")
	}
}

func TestConsumedEvidenceCannotBeReused(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	mustEvidence(t, j, "ev1", "k1")
	mustBegin(t, j)
	mustSubmit(t, j, 1, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev1"}})
	report := mustSubmit(t, j, 2, []impl.PresentRequest{{RequestID: 1, EntryID: "e2", EvidenceID: "ev1"}})
	if len(report.Results) != 1 || report.Results[0].Applied || report.Results[0].Mistake {
		t.Fatalf("reuse result = %+v, want a non-matching rejection", report.Results)
	}
	if entry := mustEntry(t, j, "e2"); entry.Rewritten {
		t.Fatalf("entry after reused evidence = %+v, want it untouched", entry)
	}
}

func TestRewrittenEntryCannotBePresentedAgain(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	mustEvidence(t, j, "ev1", "k1")
	mustEvidence(t, j, "ev2", "k2")
	mustBegin(t, j)
	mustSubmit(t, j, 1, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev1"}})
	report := mustSubmit(t, j, 2, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev2"}})
	if len(report.Results) != 1 || report.Results[0].Applied {
		t.Fatalf("rewritten entry result = %+v, want a rejection", report.Results)
	}
	if j.Mistakes() != 0 {
		t.Fatalf("mistakes = %d, want 0", j.Mistakes())
	}
}

func TestMistakeLimitVoidsAndRestoresSnapshot(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	mustEvidence(t, j, "ev-wrong-1", "zzz")
	mustEvidence(t, j, "ev-wrong-2", "zzz")
	mustEvidence(t, j, "ev-wrong-3", "zzz")
	mustBegin(t, j)
	mustSubmit(t, j, 1, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev-wrong-1"}})
	mustSubmit(t, j, 2, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev-wrong-2"}})
	report := mustSubmit(t, j, 3, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev-wrong-3"}})
	if !report.Voided {
		t.Fatalf("final report = %+v, want a voided session", report)
	}
	if j.Status() != impl.StatusVoided {
		t.Fatalf("status = %q, want voided", j.Status())
	}
	if j.Mistakes() != 0 {
		t.Fatalf("mistakes after void = %d, want the snapshot value 0", j.Mistakes())
	}
	entry := mustEntry(t, j, "e1")
	if entry.Rewritten || !entry.Unlocked {
		t.Fatalf("entry after void = %+v, want the entry snapshot restored", entry)
	}
	if _, err := j.Submit(4, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev-wrong-1"}}); !errors.Is(err, impl.ErrSessionVoided) {
		t.Fatalf("submit after void error = %v, want ErrSessionVoided", err)
	}
}

func TestFrameOrderRejectsOlderFrame(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	mustEvidence(t, j, "ev-wrong", "zzz")
	mustBegin(t, j)
	mustSubmit(t, j, 2, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev-wrong"}})
	if _, err := j.Submit(1, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev-wrong"}}); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame error = %v, want ErrFrameOrder", err)
	}
	if j.Mistakes() != 1 {
		t.Fatalf("mistakes after frame order error = %d, want 1", j.Mistakes())
	}
}

func TestFrameSortsRequestsByRequestID(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, twoEntries())
	mustEvidence(t, j, "ev1", "k1")
	mustEvidence(t, j, "ev2", "k2")
	mustBegin(t, j)
	report := mustSubmit(t, j, 1, []impl.PresentRequest{
		{RequestID: 2, EntryID: "e2", EvidenceID: "ev2"},
		{RequestID: 1, EntryID: "e1", EvidenceID: "ev1"},
	})
	if len(report.Results) != 2 || report.Results[0].EntryID != "e1" || report.Results[1].EntryID != "e2" {
		t.Fatalf("result order = %+v, want e1 before e2", report.Results)
	}
	if !report.Results[0].Applied || !report.Results[1].Applied {
		t.Fatalf("results = %+v, want both presentations applied", report.Results)
	}
	if !report.Completed || j.Status() != impl.StatusCompleted {
		t.Fatalf("report = %+v, status = %q, want a completed session", report, j.Status())
	}
}

func TestAllEntriesCompletedThenSubmitIsRejected(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	mustEvidence(t, j, "ev1", "k1")
	mustEvidence(t, j, "ev2", "k2")
	mustEvidence(t, j, "ev3", "k3")
	mustBegin(t, j)
	mustSubmit(t, j, 1, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev1"}})
	mustSubmit(t, j, 2, []impl.PresentRequest{{RequestID: 1, EntryID: "e2", EvidenceID: "ev2"}})
	mustSubmit(t, j, 3, []impl.PresentRequest{{RequestID: 1, EntryID: "e3", EvidenceID: "ev3"}})
	if j.Status() != impl.StatusCompleted {
		t.Fatalf("status = %q, want completed", j.Status())
	}
	if _, err := j.Submit(4, []impl.PresentRequest{{RequestID: 1, EntryID: "e3", EvidenceID: "ev3"}}); !errors.Is(err, impl.ErrSessionCompleted) {
		t.Fatalf("submit after completion error = %v, want ErrSessionCompleted", err)
	}
	stats := j.Stats()
	if stats.Entries != 3 || stats.Rewritten != 3 || stats.Evidence != 3 || stats.UsedEvidence != 3 || stats.MistakeLimit != 3 {
		t.Fatalf("Stats = %+v, want three rewritten entries and three used items", stats)
	}
}

func TestSnapshotRestoreKeepsSessionState(t *testing.T) {
	j := newJudge()
	mustLoad(t, j, testimonyEntries())
	mustEvidence(t, j, "ev1", "k1")
	mustBegin(t, j)
	mustSubmit(t, j, 1, []impl.PresentRequest{{RequestID: 1, EntryID: "e1", EvidenceID: "ev1"}})
	data, err := j.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newJudge()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Status() != impl.StatusActive {
		t.Fatalf("restored status = %q, want active", restored.Status())
	}
	if entry := mustEntry(t, restored, "e1"); !entry.Rewritten {
		t.Fatalf("restored entry = %+v, want the rewrite preserved", entry)
	}
	if entry := mustEntry(t, restored, "e2"); !entry.Unlocked {
		t.Fatalf("restored successor = %+v, want unlocked", entry)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if entry := mustEntry(t, restored, "e1"); !entry.Rewritten {
		t.Fatalf("entry after bad restore = %+v, want the rewrite preserved", entry)
	}
}
