package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-net-11"
)

func newFence(maxPrereqs, maxOps, maxDelta int) *impl.DnsUpdatePrereqFence {
	return impl.NewDnsUpdatePrereqFence(impl.FenceConfig{
		MaxPrereqs:      maxPrereqs,
		MaxOps:          maxOps,
		MaxDeltaEntries: maxDelta,
	})
}

func loadExample(t *testing.T, f *impl.DnsUpdatePrereqFence) {
	t.Helper()
	_, err := f.LoadZone("example", []impl.Record{
		{Name: "www.example.", Type: "a", Value: "192.0.2.10"},
		{Name: "mail.example", Type: "MX", Value: "10 mail.example."},
	})
	if err != nil {
		t.Fatalf("LoadZone failed: %v", err)
	}
}

func staged(t *testing.T, f *impl.DnsUpdatePrereqFence, prereqs []impl.Prereq, ops []impl.RecordOp) impl.Stage {
	t.Helper()
	stage, err := f.Stage("example", prereqs, ops)
	if err != nil {
		t.Fatalf("Stage failed: %v", err)
	}
	return stage
}

func zoneRecords(t *testing.T, f *impl.DnsUpdatePrereqFence) []impl.Record {
	t.Helper()
	records, err := f.Records("example")
	if err != nil {
		t.Fatalf("Records failed: %v", err)
	}
	return records
}

func hasRecord(records []impl.Record, name, typ, value string) bool {
	for _, record := range records {
		if record.Name == name && record.Type == typ && record.Value == value {
			return true
		}
	}
	return false
}

func TestLoadZoneNormalizesAndRejectsDuplicates(t *testing.T) {
	f := newFence(16, 32, 64)
	if _, err := f.LoadZone("", nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank zone error = %v, want ErrInvalidRequest", err)
	}
	bad := []impl.Record{{Name: "", Type: "A", Value: "192.0.2.1"}}
	if _, err := f.LoadZone("example", bad); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank record name error = %v, want ErrInvalidRequest", err)
	}
	serial, err := f.LoadZone("example", []impl.Record{
		{Name: "WWW.Example.", Type: "a", Value: "192.0.2.10"},
		{Name: "www.example", Type: "A", Value: "192.0.2.10"},
		{Name: "mail.example.", Type: "mx", Value: "10 mail.example."},
	})
	if err != nil {
		t.Fatalf("LoadZone failed: %v", err)
	}
	if serial != 1 {
		t.Fatalf("initial serial = %d, want 1", serial)
	}
	records := zoneRecords(t, f)
	if len(records) != 2 {
		t.Fatalf("records = %+v, want two records after de-duplication", records)
	}
	if records[0].Name != "mail.example" || records[0].Type != "MX" {
		t.Fatalf("first record = %+v, want normalized mail.example MX", records[0])
	}
	if records[1].Name != "www.example" || records[1].Type != "A" || records[1].Value != "192.0.2.10" {
		t.Fatalf("second record = %+v, want normalized www.example A", records[1])
	}
	if _, err := f.LoadZone("example", nil); !errors.Is(err, impl.ErrZoneExists) {
		t.Fatalf("duplicate zone error = %v, want ErrZoneExists", err)
	}
}

func TestUnknownZoneAndConfig(t *testing.T) {
	f := newFence(3, 4, 5)
	if cfg := f.Config(); cfg.MaxPrereqs != 3 || cfg.MaxOps != 4 || cfg.MaxDeltaEntries != 5 {
		t.Fatalf("Config = %+v, want 3/4/5", cfg)
	}
	if _, err := f.Records("missing"); !errors.Is(err, impl.ErrZoneNotFound) {
		t.Fatalf("unknown zone records error = %v, want ErrZoneNotFound", err)
	}
	if _, err := f.Snapshot("missing"); !errors.Is(err, impl.ErrZoneNotFound) {
		t.Fatalf("unknown zone snapshot error = %v, want ErrZoneNotFound", err)
	}
	if _, ok := f.Serial("missing"); ok {
		t.Fatal("unknown zone reported a serial")
	}
	if _, err := f.Evaluate("missing", nil); !errors.Is(err, impl.ErrZoneNotFound) {
		t.Fatalf("unknown zone evaluation error = %v, want ErrZoneNotFound", err)
	}
}

func TestEvaluatePrerequisiteKinds(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	cases := []struct {
		name     string
		prereqs  []impl.Prereq
		passed   bool
		failedAt int
	}{
		{"name exists", []impl.Prereq{{Kind: impl.PrereqNameExists, Name: "www.example"}}, true, -1},
		{"name absent", []impl.Prereq{{Kind: impl.PrereqNameExists, Name: "absent.example"}}, false, 0},
		{"name not exists", []impl.Prereq{{Kind: impl.PrereqNameNotExists, Name: "absent.example"}}, true, -1},
		{"rrset exists", []impl.Prereq{{Kind: impl.PrereqRRSetExists, Name: "www.example", Type: "A"}}, true, -1},
		{"rrset absent", []impl.Prereq{{Kind: impl.PrereqRRSetExists, Name: "www.example", Type: "AAAA"}}, false, 0},
		{"rrset not exists", []impl.Prereq{{Kind: impl.PrereqRRSetNotExists, Name: "www.example", Type: "AAAA"}}, true, -1},
		{"value exists", []impl.Prereq{{Kind: impl.PrereqValueExists, Name: "www.example", Type: "A", Value: "192.0.2.10"}}, true, -1},
		{"value absent", []impl.Prereq{{Kind: impl.PrereqValueExists, Name: "www.example", Type: "A", Value: "192.0.2.99"}}, false, 0},
		{"value not exists", []impl.Prereq{{Kind: impl.PrereqValueNotExists, Name: "www.example", Type: "A", Value: "192.0.2.99"}}, true, -1},
	}
	for _, tc := range cases {
		got, err := f.Evaluate("example", tc.prereqs)
		if err != nil {
			t.Fatalf("%s: Evaluate failed: %v", tc.name, err)
		}
		if got.Passed != tc.passed || got.Checked != 1 || got.FailedAt != tc.failedAt {
			t.Fatalf("%s: result = %+v, want passed=%v checked=1 failedAt=%d", tc.name, got, tc.passed, tc.failedAt)
		}
	}
	got, err := f.Evaluate("example", []impl.Prereq{
		{Kind: impl.PrereqNameExists, Name: "www.example"},
		{Kind: impl.PrereqNameExists, Name: "absent.example"},
		{Kind: impl.PrereqNameExists, Name: "mail.example"},
	})
	if err != nil {
		t.Fatalf("multi prerequisite Evaluate failed: %v", err)
	}
	if got.Passed || got.FailedAt != 1 || got.Checked != 3 {
		t.Fatalf("multi prerequisite result = %+v, want failed at 1 of 3", got)
	}
}

func TestStageRejectsWhenPrerequisiteFails(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	_, err := f.Stage("example", []impl.Prereq{
		{Kind: impl.PrereqNameExists, Name: "absent.example"},
	}, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "new.example", Type: "A", Value: "192.0.2.20"},
	})
	if !errors.Is(err, impl.ErrPrereqFailed) {
		t.Fatalf("failed prerequisite error = %v, want ErrPrereqFailed", err)
	}
	if serial, ok := f.Serial("example"); !ok || serial != 1 {
		t.Fatalf("serial after rejection = %d/%v, want 1", serial, ok)
	}
	if records := zoneRecords(t, f); len(records) != 2 || hasRecord(records, "new.example", "A", "192.0.2.20") {
		t.Fatalf("records after rejection = %+v, want the original two records", records)
	}
	if pending := f.PendingDeltas(); pending != 0 {
		t.Fatalf("pending deltas = %d, want 0", pending)
	}
	if stats := f.Stats(); stats.Rejected != 1 || stats.Commits != 0 {
		t.Fatalf("stats after rejection = %+v, want one rejection and no commit", stats)
	}
}

func TestStageBuildsDeltaWithoutChangingZone(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	stage := staged(t, f, []impl.Prereq{
		{Kind: impl.PrereqNameExists, Name: "www.example"},
	}, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "new.example", Type: "A", Value: "192.0.2.20"},
		{Kind: impl.OpDelete, Name: "mail.example", Type: "MX", Value: "10 mail.example."},
	})
	if stage.Zone != "example" || stage.Generation != 1 || stage.Token == "" || stage.Entries != 2 {
		t.Fatalf("stage = %+v, want zone example generation 1 with two entries", stage)
	}
	if serial, _ := f.Serial("example"); serial != 1 {
		t.Fatalf("serial after stage = %d, want 1", serial)
	}
	if records := zoneRecords(t, f); len(records) != 2 {
		t.Fatalf("records after stage = %+v, want the original two records", records)
	}
	if pending := f.PendingDeltas(); pending != 1 {
		t.Fatalf("pending deltas = %d, want 1", pending)
	}
	if stats := f.Stats(); stats.PendingStages != 1 {
		t.Fatalf("stats pending = %d, want 1", stats.PendingStages)
	}
}

func TestCommitAppliesDeltaAndAdvancesSerialOnce(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	stage := staged(t, f, nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "New.Example.", Type: "a", Value: "192.0.2.20"},
		{Kind: impl.OpDelete, Name: "mail.example", Type: "MX", Value: "10 mail.example."},
	})
	result, err := f.Commit("example", stage)
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if result.Zone != "example" || result.Serial != 2 || result.Added != 1 || result.Deleted != 1 {
		t.Fatalf("commit result = %+v, want example serial 2 with one add and one delete", result)
	}
	if serial, ok := f.Serial("example"); !ok || serial != 2 {
		t.Fatalf("serial after commit = %d/%v, want 2", serial, ok)
	}
	records := zoneRecords(t, f)
	if len(records) != 2 || !hasRecord(records, "new.example", "A", "192.0.2.20") {
		t.Fatalf("records after commit = %+v, want the new record and www.example", records)
	}
	if hasRecord(records, "mail.example", "MX", "10 mail.example.") {
		t.Fatalf("records after commit still contain the deleted mail record: %+v", records)
	}
	if pending := f.PendingDeltas(); pending != 0 {
		t.Fatalf("pending deltas after commit = %d, want 0", pending)
	}
	if stats := f.Stats(); stats.Commits != 1 || stats.PendingStages != 0 {
		t.Fatalf("stats after commit = %+v, want one commit and no pending stage", stats)
	}
}

func TestCommitRejectsUnknownConsumedAndAbortedStages(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	ghost := impl.Stage{Zone: "example", Token: "ghost", Generation: 1}
	if _, err := f.Commit("example", ghost); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("unknown stage error = %v, want ErrStageNotFound", err)
	}
	if err := f.Abort("example", "ghost"); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("unknown abort error = %v, want ErrStageNotFound", err)
	}
	stage := staged(t, f, nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "new.example", Type: "A", Value: "192.0.2.20"},
	})
	if err := f.Abort("example", stage.Token); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if _, err := f.Commit("example", stage); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("commit after abort error = %v, want ErrStageNotFound", err)
	}
	if pending := f.PendingDeltas(); pending != 0 {
		t.Fatalf("pending deltas after abort = %d, want 0", pending)
	}
	second := staged(t, f, nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "second.example", Type: "A", Value: "192.0.2.30"},
	})
	if _, err := f.Commit("example", second); err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if _, err := f.Commit("example", second); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("second commit error = %v, want ErrStageNotFound", err)
	}
	if serial, _ := f.Serial("example"); serial != 2 {
		t.Fatalf("serial after one commit = %d, want 2", serial)
	}
}

func TestCommitRejectsGenerationConflictWithoutPartialWrite(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	first := staged(t, f, nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "first.example", Type: "A", Value: "192.0.2.40"},
	})
	second := staged(t, f, nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "second.example", Type: "A", Value: "192.0.2.50"},
	})
	if _, err := f.Commit("example", second); err != nil {
		t.Fatalf("Commit of second stage failed: %v", err)
	}
	if _, err := f.Commit("example", first); !errors.Is(err, impl.ErrGenerationConflict) {
		t.Fatalf("stale stage error = %v, want ErrGenerationConflict", err)
	}
	if serial, _ := f.Serial("example"); serial != 2 {
		t.Fatalf("serial after conflict = %d, want 2", serial)
	}
	records := zoneRecords(t, f)
	if !hasRecord(records, "second.example", "A", "192.0.2.50") {
		t.Fatalf("records after conflict = %+v, want the second stage record", records)
	}
	if hasRecord(records, "first.example", "A", "192.0.2.40") {
		t.Fatalf("stale stage leaked a partial write: %+v", records)
	}
	if len(records) != 3 {
		t.Fatalf("record count after conflict = %d, want 3", len(records))
	}
}

func TestRequestLimitsRejectWithoutStaging(t *testing.T) {
	f := newFence(2, 2, 2)
	loadExample(t, f)
	tooManyPrereqs := []impl.Prereq{
		{Kind: impl.PrereqNameExists, Name: "www.example"},
		{Kind: impl.PrereqNameExists, Name: "mail.example"},
		{Kind: impl.PrereqNameExists, Name: "second.example"},
	}
	if _, err := f.Stage("example", tooManyPrereqs, nil); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("too many prerequisites error = %v, want ErrLimitExceeded", err)
	}
	tooManyOps := []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "a.example", Type: "A", Value: "192.0.2.61"},
		{Kind: impl.OpAdd, Name: "b.example", Type: "A", Value: "192.0.2.62"},
		{Kind: impl.OpAdd, Name: "c.example", Type: "A", Value: "192.0.2.63"},
	}
	if _, err := f.Stage("example", nil, tooManyOps); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("too many operations error = %v, want ErrLimitExceeded", err)
	}
	deltaBound := newFence(2, 10, 2)
	loadExample(t, deltaBound)
	if _, err := deltaBound.Stage("example", nil, tooManyOps); !errors.Is(err, impl.ErrLimitExceeded) {
		t.Fatalf("too many delta entries error = %v, want ErrLimitExceeded", err)
	}
	if pending := f.PendingDeltas(); pending != 0 {
		t.Fatalf("pending deltas after limit rejections = %d, want 0", pending)
	}
	if records := zoneRecords(t, f); len(records) != 2 {
		t.Fatalf("records after limit rejections = %+v, want two", records)
	}
}

func TestCommitAppliesDeletesBeforeAdds(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	stage := staged(t, f, nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "www.example", Type: "A", Value: "192.0.2.10"},
		{Kind: impl.OpDelete, Name: "www.example", Type: "A", Value: "192.0.2.10"},
	})
	result, err := f.Commit("example", stage)
	if err != nil {
		t.Fatalf("Commit failed: %v", err)
	}
	if result.Added != 1 || result.Deleted != 1 {
		t.Fatalf("commit result = %+v, want one add and one delete", result)
	}
	records := zoneRecords(t, f)
	if !hasRecord(records, "www.example", "A", "192.0.2.10") {
		t.Fatalf("records after delete-then-add = %+v, want www.example kept", records)
	}
	if len(records) != 2 {
		t.Fatalf("record count = %d, want 2", len(records))
	}
}

func TestSnapshotIsReadOnlyAndSorted(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	view, err := f.Snapshot("example")
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if view.Zone != "example" || view.Generation != 1 || len(view.Records) != 2 {
		t.Fatalf("view = %+v, want example generation 1 with two records", view)
	}
	if view.Records[0].Name != "mail.example" || view.Records[1].Name != "www.example" {
		t.Fatalf("view records = %+v, want sorted by name", view.Records)
	}
	view.Records[0].Value = "tampered"
	records := zoneRecords(t, f)
	if records[0].Value == "tampered" {
		t.Fatal("mutating the snapshot view changed the zone")
	}
	if stats := f.Stats(); stats.Zones != 1 || stats.Records != 2 {
		t.Fatalf("stats = %+v, want one zone and two records", stats)
	}
}

func TestConcurrentCommitSameStageOnlyOnce(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	stage := staged(t, f, nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "once.example", Type: "A", Value: "192.0.2.70"},
	})
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.Commit("example", stage)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrStageNotFound):
		default:
			t.Fatalf("concurrent commit error = %v, want nil or ErrStageNotFound", err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent commit successes = %d, want 1", successes)
	}
	if serial, _ := f.Serial("example"); serial != 2 {
		t.Fatalf("serial after concurrent commit = %d, want 2", serial)
	}
	records := zoneRecords(t, f)
	if len(records) != 3 || !hasRecord(records, "once.example", "A", "192.0.2.70") {
		t.Fatalf("records after concurrent commit = %+v, want exactly one added record", records)
	}
	if stats := f.Stats(); stats.Commits != 1 {
		t.Fatalf("commits = %d, want 1", stats.Commits)
	}
}

func TestConcurrentCommitDifferentStagesOneWins(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	first := staged(t, f, nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "first.example", Type: "A", Value: "192.0.2.80"},
	})
	second := staged(t, f, nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "second.example", Type: "A", Value: "192.0.2.81"},
	})
	type outcome struct {
		token string
		err   error
	}
	results := make(chan outcome, 2)
	go func() {
		_, err := f.Commit("example", first)
		results <- outcome{token: first.Token, err: err}
	}()
	go func() {
		_, err := f.Commit("example", second)
		results <- outcome{token: second.Token, err: err}
	}()
	successes := 0
	conflicts := 0
	for i := 0; i < 2; i++ {
		got := <-results
		switch {
		case got.err == nil:
			successes++
		case errors.Is(got.err, impl.ErrGenerationConflict):
			conflicts++
		default:
			t.Fatalf("commit %s error = %v, want nil or ErrGenerationConflict", got.token, got.err)
		}
	}
	if successes != 1 || conflicts != 1 {
		t.Fatalf("successes/conflicts = %d/%d, want 1/1", successes, conflicts)
	}
	if serial, _ := f.Serial("example"); serial != 2 {
		t.Fatalf("serial = %d, want 2", serial)
	}
	records := zoneRecords(t, f)
	added := 0
	if hasRecord(records, "first.example", "A", "192.0.2.80") {
		added++
	}
	if hasRecord(records, "second.example", "A", "192.0.2.81") {
		added++
	}
	if added != 1 || len(records) != 3 {
		t.Fatalf("records after concurrent commits = %+v, want exactly one staged record", records)
	}
}

func TestAbortReleasesPendingAndStats(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	stage := staged(t, f, nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "aborted.example", Type: "A", Value: "192.0.2.90"},
	})
	if pending := f.PendingDeltas(); pending != 1 {
		t.Fatalf("pending before abort = %d, want 1", pending)
	}
	if err := f.Abort("example", stage.Token); err != nil {
		t.Fatalf("Abort failed: %v", err)
	}
	if pending := f.PendingDeltas(); pending != 0 {
		t.Fatalf("pending after abort = %d, want 0", pending)
	}
	if _, err := f.Commit("example", stage); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("commit after abort error = %v, want ErrStageNotFound", err)
	}
	stats := f.Stats()
	if stats.Zones != 1 || stats.Records != 2 || stats.PendingStages != 0 || stats.Commits != 0 {
		t.Fatalf("stats after abort = %+v, want one zone, two records and no commit", stats)
	}
}

func TestInvalidPrereqsAndOpsAreRejected(t *testing.T) {
	f := newFence(16, 32, 64)
	loadExample(t, f)
	if _, err := f.Evaluate("example", []impl.Prereq{
		{Kind: impl.PrereqKind(99), Name: "www.example"},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown prerequisite kind error = %v, want ErrInvalidRequest", err)
	}
	if _, err := f.Stage("example", []impl.Prereq{
		{Kind: impl.PrereqValueExists, Name: "www.example", Type: "A"},
	}, nil); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("value prerequisite without value error = %v, want ErrInvalidRequest", err)
	}
	if _, err := f.Stage("example", nil, []impl.RecordOp{
		{Kind: impl.OpAdd, Name: "", Type: "A", Value: "192.0.2.1"},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("op without name error = %v, want ErrInvalidRequest", err)
	}
	if _, err := f.Stage("example", nil, []impl.RecordOp{
		{Kind: impl.OpKind(7), Name: "x.example", Type: "A", Value: "192.0.2.1"},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown op kind error = %v, want ErrInvalidRequest", err)
	}
	if pending := f.PendingDeltas(); pending != 0 {
		t.Fatalf("pending after invalid requests = %d, want 0", pending)
	}
}
