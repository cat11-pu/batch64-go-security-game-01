package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-sys-13"
)

func auditConfig() impl.AuditConfig {
	return impl.AuditConfig{
		MaxBacklog:         10,
		HighWatermark:      3,
		EmergencyThreshold: 5,
		LowWatermark:       2,
		MaxEventBytes:      16,
		MaxSummaries:       4,
	}
}

func newAudit(cfg impl.AuditConfig) *impl.AuditBacklogEmergency {
	return impl.NewAuditBacklogEmergency(cfg)
}

func mustAdmit(t *testing.T, a *impl.AuditBacklogEmergency, severity int, payload string) impl.AuditDecision {
	t.Helper()
	decision, err := a.Submit(severity, payload)
	if err != nil {
		t.Fatalf("Submit(%d, %q) failed: %v", severity, payload, err)
	}
	if !decision.Admitted {
		t.Fatalf("Submit(%d, %q) = %+v, want an admitted decision", severity, payload, decision)
	}
	return decision
}

func mustDrop(t *testing.T, a *impl.AuditBacklogEmergency, severity int, payload string) impl.AuditDecision {
	t.Helper()
	decision, err := a.Submit(severity, payload)
	if err != nil {
		t.Fatalf("Submit(%d, %q) failed: %v", severity, payload, err)
	}
	if !decision.Dropped || decision.Admitted {
		t.Fatalf("Submit(%d, %q) = %+v, want a dropped decision", severity, payload, decision)
	}
	return decision
}

func fillBacklog(t *testing.T, a *impl.AuditBacklogEmergency, count int) {
	t.Helper()
	for i := 0; i < count; i++ {
		mustAdmit(t, a, 4, fmt.Sprintf("h%d", i+1))
	}
}

func TestInvalidConfigRejected(t *testing.T) {
	invalid := []impl.AuditConfig{
		{MaxBacklog: 0, HighWatermark: 3, EmergencyThreshold: 5, LowWatermark: 2, MaxEventBytes: 8, MaxSummaries: 2},
		{MaxBacklog: 10, HighWatermark: 5, EmergencyThreshold: 5, LowWatermark: 2, MaxEventBytes: 8, MaxSummaries: 2},
		{MaxBacklog: 10, HighWatermark: 3, EmergencyThreshold: 5, LowWatermark: 3, MaxEventBytes: 8, MaxSummaries: 2},
		{MaxBacklog: 4, HighWatermark: 3, EmergencyThreshold: 5, LowWatermark: 2, MaxEventBytes: 8, MaxSummaries: 2},
		{MaxBacklog: 10, HighWatermark: 3, EmergencyThreshold: 5, LowWatermark: 2, MaxEventBytes: 0, MaxSummaries: 2},
		{MaxBacklog: 10, HighWatermark: 3, EmergencyThreshold: 5, LowWatermark: 2, MaxEventBytes: 8, MaxSummaries: 0},
	}
	for _, cfg := range invalid {
		a := newAudit(cfg)
		if _, err := a.Submit(1, "x"); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("Submit with config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	a := newAudit(auditConfig())
	if _, err := a.Drain(1); err != nil {
		t.Fatalf("Drain on valid config failed: %v", err)
	}
}

func TestSubmitRejectsInvalidEvents(t *testing.T) {
	a := newAudit(auditConfig())
	if _, err := a.Submit(0, "x"); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("severity 0 error = %v, want ErrInvalidEvent", err)
	}
	if _, err := a.Submit(5, "x"); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("severity 5 error = %v, want ErrInvalidEvent", err)
	}
	if _, err := a.Submit(2, ""); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("empty payload error = %v, want ErrInvalidEvent", err)
	}
	if _, err := a.Submit(2, "0123456789abcdefg"); !errors.Is(err, impl.ErrInvalidEvent) {
		t.Fatalf("oversized payload error = %v, want ErrInvalidEvent", err)
	}
	stats := a.Stats()
	if stats.Backlog != 0 || stats.Admitted != 0 || stats.Dropped != 0 {
		t.Fatalf("stats after invalid events = %+v, want an empty buffer", stats)
	}
}

func TestNormalAdmissionKeepsOrder(t *testing.T) {
	a := newAudit(auditConfig())
	if got := mustAdmit(t, a, 2, "a"); got.Seq != 1 {
		t.Fatalf("first sequence = %d, want 1", got.Seq)
	}
	if got := mustAdmit(t, a, 1, "b"); got.Seq != 2 {
		t.Fatalf("second sequence = %d, want 2", got.Seq)
	}
	if got := mustAdmit(t, a, 3, "c"); got.Seq != 3 {
		t.Fatalf("third sequence = %d, want 3", got.Seq)
	}
	stats := a.Stats()
	if stats.Backlog != 3 || stats.High || stats.Emergency || stats.Admitted != 3 {
		t.Fatalf("stats = %+v, want three admitted events below watermark", stats)
	}
	events, err := a.Drain(2)
	if err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if len(events) != 2 || events[0].Payload != "a" || events[1].Payload != "b" {
		t.Fatalf("drained events = %+v, want a then b", events)
	}
	if events[0].Seq != 1 || events[1].Seq != 2 || events[0].Severity != 2 {
		t.Fatalf("drained metadata = %+v, want sequences 1 and 2", events)
	}
	if events2, err := a.Drain(5); err != nil || len(events2) != 1 || events2[0].Payload != "c" {
		t.Fatalf("second drain = %+v/%v, want event c", events2, err)
	}
	if a.Backlog() != 0 {
		t.Fatalf("backlog = %d, want 0", a.Backlog())
	}
}

func TestHighWatermarkAdmitsOnlyHighSeverity(t *testing.T) {
	a := newAudit(auditConfig())
	fillBacklog(t, a, 3)
	if stats := a.Stats(); !stats.High || stats.Emergency {
		t.Fatalf("stats at high watermark = %+v, want high mode without emergency", stats)
	}
	if _, err := a.Submit(2, "low"); !errors.Is(err, impl.ErrHighWatermark) {
		t.Fatalf("low severity at high watermark error = %v, want ErrHighWatermark", err)
	}
	if stats := a.Stats(); stats.Backlog != 3 || stats.Dropped != 0 || stats.Admitted != 3 {
		t.Fatalf("stats after rejection = %+v, want unchanged backlog and no drops", stats)
	}
	if got := mustAdmit(t, a, 3, "high"); got.Seq != 4 {
		t.Fatalf("high severity sequence = %d, want 4", got.Seq)
	}
}

func TestHighWatermarkBoundaryAdmitsFillingEvent(t *testing.T) {
	a := newAudit(auditConfig())
	fillBacklog(t, a, 2)
	if stats := a.Stats(); stats.High {
		t.Fatalf("stats below watermark = %+v, want normal mode", stats)
	}
	if got := mustAdmit(t, a, 1, "filling"); got.Seq != 3 {
		t.Fatalf("filling event sequence = %d, want 3", got.Seq)
	}
	if stats := a.Stats(); !stats.High || stats.Backlog != 3 {
		t.Fatalf("stats after filling = %+v, want high mode at backlog 3", stats)
	}
	if _, err := a.Submit(1, "next"); !errors.Is(err, impl.ErrHighWatermark) {
		t.Fatalf("next low severity error = %v, want ErrHighWatermark", err)
	}
}

func TestEmergencyDropsLowSeverity(t *testing.T) {
	a := newAudit(auditConfig())
	fillBacklog(t, a, 5)
	if stats := a.Stats(); !stats.Emergency || stats.Backlog != 5 {
		t.Fatalf("stats = %+v, want emergency at backlog 5", stats)
	}
	decision := mustDrop(t, a, 1, "low")
	if decision.Seq != 6 {
		t.Fatalf("dropped sequence = %d, want 6", decision.Seq)
	}
	if a.Dropped() != 1 {
		t.Fatalf("dropped counter = %d, want 1", a.Dropped())
	}
	if a.Backlog() != 5 {
		t.Fatalf("backlog after drop = %d, want 5", a.Backlog())
	}
	if stats := a.Stats(); stats.Admitted != 5 || stats.Dropped != 1 {
		t.Fatalf("stats after drop = %+v, want five admitted and one dropped", stats)
	}
}

func TestEmergencyAdmitsHighSeverity(t *testing.T) {
	a := newAudit(auditConfig())
	fillBacklog(t, a, 5)
	decision := mustAdmit(t, a, 4, "urgent")
	if decision.Seq != 6 {
		t.Fatalf("high severity sequence in emergency = %d, want 6", decision.Seq)
	}
	if stats := a.Stats(); stats.Admitted != 6 {
		t.Fatalf("stats = %+v, want six admitted events", stats)
	}
}

func TestBacklogFullRejectsHighSeverity(t *testing.T) {
	cfg := auditConfig()
	cfg.MaxBacklog = 5
	a := newAudit(cfg)
	fillBacklog(t, a, 5)
	if stats := a.Stats(); !stats.Emergency || stats.Backlog != 5 {
		t.Fatalf("stats = %+v, want a full emergency buffer", stats)
	}
	if _, err := a.Submit(4, "more"); !errors.Is(err, impl.ErrBacklogFull) {
		t.Fatalf("submit to full backlog error = %v, want ErrBacklogFull", err)
	}
	if stats := a.Stats(); stats.Backlog != 5 || stats.Dropped != 0 || stats.Admitted != 5 {
		t.Fatalf("stats after full rejection = %+v, want unchanged", stats)
	}
}

func TestDrainWritesSummaryAndClearsDrops(t *testing.T) {
	a := newAudit(auditConfig())
	fillBacklog(t, a, 5)
	for i := 0; i < 3; i++ {
		mustDrop(t, a, 1, fmt.Sprintf("d%d", i+1))
	}
	events, err := a.Drain(3)
	if err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	if len(events) != 3 || events[0].Payload != "h1" || events[2].Payload != "h3" {
		t.Fatalf("drained events = %+v, want h1 through h3", events)
	}
	stats := a.Stats()
	if stats.Backlog != 2 || stats.Emergency || stats.Dropped != 0 || stats.Summaries != 1 {
		t.Fatalf("stats after emergency exit = %+v, want backlog 2 and one summary", stats)
	}
	summaries := a.Summaries()
	if len(summaries) != 1 {
		t.Fatalf("summaries = %+v, want one entry", summaries)
	}
	summary := summaries[0]
	if summary.Dropped != 3 || summary.FirstSeq != 6 || summary.LastSeq != 8 || summary.BacklogAtExit != 2 {
		t.Fatalf("summary = %+v, want three drops from sequence 6 to 8 at backlog 2", summary)
	}
	if stats.Admitted != 5 {
		t.Fatalf("admitted = %d, want 5", stats.Admitted)
	}
}

func TestSummaryPrecedesNormalAdmission(t *testing.T) {
	a := newAudit(auditConfig())
	fillBacklog(t, a, 5)
	mustDrop(t, a, 1, "d1")
	mustDrop(t, a, 1, "d2")
	if _, err := a.Drain(3); err != nil {
		t.Fatalf("Drain failed: %v", err)
	}
	decision := mustAdmit(t, a, 1, "after")
	if decision.Seq != 8 {
		t.Fatalf("sequence after exit = %d, want 8", decision.Seq)
	}
	stats := a.Stats()
	if stats.Backlog != 3 || stats.Emergency || stats.Summaries != 1 || stats.Admitted != 6 {
		t.Fatalf("stats after normal admission = %+v, want backlog 3 with one summary", stats)
	}
}

func TestDrainValidatesCount(t *testing.T) {
	a := newAudit(auditConfig())
	if _, err := a.Drain(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("Drain(0) error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.Drain(-1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("Drain(-1) error = %v, want ErrInvalidRequest", err)
	}
	mustAdmit(t, a, 2, "only")
	if events, err := a.Drain(4); err != nil || len(events) != 1 {
		t.Fatalf("Drain(4) = %+v/%v, want the only event", events, err)
	}
	if events, err := a.Drain(2); err != nil || len(events) != 0 {
		t.Fatalf("Drain on empty buffer = %+v/%v, want no events", events, err)
	}
}

func TestStatsReportModeTransitions(t *testing.T) {
	cfg := auditConfig()
	cfg.MaxBacklog = 8
	a := newAudit(cfg)
	fillBacklog(t, a, 2)
	if stats := a.Stats(); stats.High || stats.Emergency || stats.Backlog != 2 {
		t.Fatalf("normal stats = %+v, want backlog 2", stats)
	}
	fillBacklog(t, a, 1)
	if stats := a.Stats(); !stats.High || stats.Emergency || stats.Backlog != 3 {
		t.Fatalf("high stats = %+v, want high mode at backlog 3", stats)
	}
	fillBacklog(t, a, 2)
	stats := a.Stats()
	if !stats.High || !stats.Emergency || stats.Backlog != 5 || stats.Admitted != 5 || stats.Summaries != 0 {
		t.Fatalf("emergency stats = %+v, want emergency at backlog 5", stats)
	}
}

func TestSnapshotRestoreKeepsBacklogAndCounters(t *testing.T) {
	a := newAudit(auditConfig())
	fillBacklog(t, a, 5)
	mustDrop(t, a, 1, "d1")
	mustDrop(t, a, 1, "d2")
	before := a.Stats()
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAudit(auditConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	if restored.Dropped() != 2 {
		t.Fatalf("restored dropped = %d, want 2", restored.Dropped())
	}
	events, err := restored.Drain(1)
	if err != nil || len(events) != 1 || events[0].Payload != "h1" {
		t.Fatalf("restored drain = %+v/%v, want h1", events, err)
	}
	after := restored.Stats()
	if after.Backlog != 4 || !after.Emergency || after.Summaries != 0 {
		t.Fatalf("stats after restored drain = %+v, want emergency at backlog 4", after)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	a := newAudit(auditConfig())
	mustAdmit(t, a, 2, "keep")
	before := a.Stats()
	if err := a.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := a.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if a.Stats() != before || a.Backlog() != 1 {
		t.Fatalf("state after bad restore = %+v, want %+v", a.Stats(), before)
	}
}

func TestConcurrentDropsCountExactly(t *testing.T) {
	cfg := auditConfig()
	cfg.MaxBacklog = 8
	a := newAudit(cfg)
	fillBacklog(t, a, 3)
	const workers = 32
	var wg sync.WaitGroup
	decisions := make(chan impl.AuditDecision, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			decision, err := a.Submit(1, fmt.Sprintf("low%d", i))
			if err != nil {
				errs <- err
				return
			}
			decisions <- decision
		}(i)
	}
	wg.Wait()
	close(decisions)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent submit error = %v, want nil", err)
	}
	count := 0
	for decision := range decisions {
		if !decision.Dropped || decision.Admitted {
			t.Fatalf("concurrent decision = %+v, want dropped", decision)
		}
		count++
	}
	if count != workers {
		t.Fatalf("dropped decisions = %d, want %d", count, workers)
	}
	if a.Dropped() != workers {
		t.Fatalf("dropped counter = %d, want %d", a.Dropped(), workers)
	}
	if a.Backlog() != 3 {
		t.Fatalf("backlog = %d, want 3", a.Backlog())
	}
}
