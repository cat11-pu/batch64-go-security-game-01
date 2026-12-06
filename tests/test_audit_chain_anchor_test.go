package task

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-other-01"
)

func newTestChain(t *testing.T) *impl.AuditChainAnchor {
	t.Helper()
	return impl.NewAuditChainAnchor(impl.ChainConfig{
		SegmentSize:    2,
		MaxRecordSize:  64,
		MaxSegments:    4,
		WindowSegments: 3,
		HashKey:        "gsb-audit-chain-test",
	})
}

func newSingleRecordChain(t *testing.T, maxSegments int) *impl.AuditChainAnchor {
	t.Helper()
	return impl.NewAuditChainAnchor(impl.ChainConfig{
		SegmentSize:    1,
		MaxRecordSize:  32,
		MaxSegments:    maxSegments,
		WindowSegments: 2,
		HashKey:        "gsb-audit-chain-test",
	})
}

func mustAppend(t *testing.T, a *impl.AuditChainAnchor, kind, payload string) impl.RecordRef {
	t.Helper()
	ref, err := a.Append(impl.LogEntry{Kind: kind, Payload: []byte(payload)})
	if err != nil {
		t.Fatalf("Append(%q, %q) failed: %v", kind, payload, err)
	}
	return ref
}

func mustSeal(t *testing.T, a *impl.AuditChainAnchor, segment int) impl.SegmentInfo {
	t.Helper()
	info, err := a.Seal(segment)
	if err != nil {
		t.Fatalf("Seal(%d) failed: %v", segment, err)
	}
	return info
}

func mustAdvance(t *testing.T, a *impl.AuditChainAnchor, segment, offset int) impl.Anchor {
	t.Helper()
	anchor, err := a.AdvanceAnchor(impl.ChainPosition{Segment: segment, Offset: offset})
	if err != nil {
		t.Fatalf("AdvanceAnchor(%d, %d) failed: %v", segment, offset, err)
	}
	return anchor
}

func mustExport(t *testing.T, a *impl.AuditChainAnchor, fromSegment, fromOffset, toSegment, toOffset int) []impl.StoredRecord {
	t.Helper()
	records, err := a.ExportWindow(
		impl.ChainPosition{Segment: fromSegment, Offset: fromOffset},
		impl.ChainPosition{Segment: toSegment, Offset: toOffset},
	)
	if err != nil {
		t.Fatalf("ExportWindow((%d,%d),(%d,%d)) failed: %v", fromSegment, fromOffset, toSegment, toOffset, err)
	}
	return records
}

func seedTwoSegments(t *testing.T) (*impl.AuditChainAnchor, []impl.RecordRef) {
	t.Helper()
	a := newTestChain(t)
	refs := []impl.RecordRef{
		mustAppend(t, a, "auth", "alpha"),
		mustAppend(t, a, "auth", "bravo"),
	}
	mustSeal(t, a, 0)
	refs = append(refs,
		mustAppend(t, a, "auth", "charlie"),
		mustAppend(t, a, "auth", "delta"),
	)
	mustSeal(t, a, 1)
	return a, refs
}

func TestConfigValidation(t *testing.T) {
	cases := []impl.ChainConfig{
		{SegmentSize: 0, MaxRecordSize: 16, MaxSegments: 4, WindowSegments: 2, HashKey: "k"},
		{SegmentSize: 2, MaxRecordSize: 0, MaxSegments: 4, WindowSegments: 2, HashKey: "k"},
		{SegmentSize: 2, MaxRecordSize: 16, MaxSegments: 0, WindowSegments: 2, HashKey: "k"},
		{SegmentSize: 2, MaxRecordSize: 16, MaxSegments: 4, WindowSegments: 0, HashKey: "k"},
		{SegmentSize: 2, MaxRecordSize: 16, MaxSegments: 4, WindowSegments: 2, HashKey: ""},
	}
	for i, cfg := range cases {
		a := impl.NewAuditChainAnchor(cfg)
		if _, err := a.Append(impl.LogEntry{Kind: "auth", Payload: []byte("x")}); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("case %d: Append error = %v, want ErrInvalidRequest", i, err)
		}
	}
}

func TestAppendValidatesAndAssignsPosition(t *testing.T) {
	a := newTestChain(t)
	bad := []impl.LogEntry{
		{Kind: "", Payload: []byte("x")},
		{Kind: "auth", Payload: nil},
		{Kind: "auth", Payload: bytes.Repeat([]byte("x"), 65)},
	}
	for i, entry := range bad {
		_, err := a.Append(entry)
		if i == len(bad)-1 {
			if !errors.Is(err, impl.ErrRecordTooLarge) {
				t.Fatalf("oversize payload error = %v, want ErrRecordTooLarge", err)
			}
			continue
		}
		if !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("bad entry %d error = %v, want ErrInvalidRequest", i, err)
		}
	}
	ref := mustAppend(t, a, "auth", "alpha")
	if ref.Segment != 0 || ref.Offset != 0 || len(ref.Hash) != 64 {
		t.Fatalf("first ref = %+v, want segment 0 offset 0 and a 64 char hash", ref)
	}
	stats := a.Stats()
	if stats.Segments != 1 || stats.Records != 1 || stats.Sealed != 0 || stats.Appended != 1 || stats.Rejected != 3 {
		t.Fatalf("stats = %+v, want one record, three rejections and no seal", stats)
	}
}

func TestAppendRejectsFullSegmentUntilSealed(t *testing.T) {
	a := newTestChain(t)
	first := mustAppend(t, a, "auth", "one")
	second := mustAppend(t, a, "auth", "two")
	if _, err := a.Append(impl.LogEntry{Kind: "auth", Payload: []byte("three")}); !errors.Is(err, impl.ErrSegmentFull) {
		t.Fatalf("append on full segment error = %v, want ErrSegmentFull", err)
	}
	if stats := a.Stats(); stats.Records != 2 || stats.Rejected != 1 {
		t.Fatalf("stats after rejected append = %+v, want two records and one rejection", stats)
	}
	info := mustSeal(t, a, 0)
	if !info.Sealed || info.Records != 2 || info.HeadHash != second.Hash {
		t.Fatalf("sealed info = %+v, want two sealed records headed by %s", info, second.Hash)
	}
	if info.SegmentHash == "" || info.SegmentHash == second.Hash {
		t.Fatalf("segment digest = %q, want a distinct non-empty digest", info.SegmentHash)
	}
	third := mustAppend(t, a, "auth", "three")
	if third.Segment != 1 || third.Offset != 0 {
		t.Fatalf("third ref = %+v, want the first record of segment 1", third)
	}
	if got, ok := a.SegmentAt(0); !ok || !got.Sealed || got.HeadHash != second.Hash {
		t.Fatalf("SegmentAt(0) = %+v/%v, want a sealed segment", got, ok)
	}
	if got, ok := a.RecordAt(0, 0); !ok || got.Hash != first.Hash {
		t.Fatalf("RecordAt(0,0) = %+v/%v, want %s", got, ok, first.Hash)
	}
	if _, ok := a.RecordAt(0, 2); ok {
		t.Fatal("RecordAt found a record past the segment end")
	}
}

func TestSealRules(t *testing.T) {
	a := newTestChain(t)
	if _, err := a.Seal(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("seal without records error = %v, want ErrInvalidRequest", err)
	}
	mustAppend(t, a, "auth", "one")
	mustSeal(t, a, 0)
	if _, err := a.Seal(0); !errors.Is(err, impl.ErrSegmentSealed) {
		t.Fatalf("second seal error = %v, want ErrSegmentSealed", err)
	}
	if _, err := a.Seal(1); !errors.Is(err, impl.ErrSegmentNotFound) {
		t.Fatalf("seal missing segment error = %v, want ErrSegmentNotFound", err)
	}
}

func TestSegmentLimit(t *testing.T) {
	a := newSingleRecordChain(t, 2)
	mustAppend(t, a, "auth", "one")
	mustSeal(t, a, 0)
	mustAppend(t, a, "auth", "two")
	mustSeal(t, a, 1)
	if _, err := a.Append(impl.LogEntry{Kind: "auth", Payload: []byte("three")}); !errors.Is(err, impl.ErrSegmentLimit) {
		t.Fatalf("append past the segment cap error = %v, want ErrSegmentLimit", err)
	}
	if stats := a.Stats(); stats.Segments != 2 || stats.Records != 2 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want two segments, two records and one rejection", stats)
	}
}

func TestHashChainLinksAndDeterminism(t *testing.T) {
	a, _ := seedTwoSegments(t)
	records := mustExport(t, a, 0, 0, 1, 1)
	if len(records) != 4 {
		t.Fatalf("exported %d records, want 4", len(records))
	}
	if records[0].PrevHash != strings.Repeat("0", 64) {
		t.Fatalf("first prev hash = %q, want the all zero hash", records[0].PrevHash)
	}
	if string(records[0].Payload) != "alpha" || records[0].Kind != "auth" {
		t.Fatalf("first record = %+v, want the original payload and kind", records[0])
	}
	for i := 1; i < len(records); i++ {
		if records[i].PrevHash != records[i-1].Hash {
			t.Fatalf("record %d prev hash = %q, want %q", i, records[i].PrevHash, records[i-1].Hash)
		}
		if records[i].Hash == records[i-1].Hash {
			t.Fatalf("record %d repeated the previous hash", i)
		}
	}
	other, _ := seedTwoSegments(t)
	otherRecords := mustExport(t, other, 0, 0, 1, 1)
	if len(otherRecords) != len(records) {
		t.Fatalf("second chain exported %d records, want %d", len(otherRecords), len(records))
	}
	for i := range records {
		if records[i].Hash != otherRecords[i].Hash {
			t.Fatalf("record %d hash = %q, want deterministic %q", i, records[i].Hash, otherRecords[i].Hash)
		}
	}
}

func TestAdvanceAnchorRequiresSealedBoundary(t *testing.T) {
	a := newTestChain(t)
	mustAppend(t, a, "auth", "one")
	mustAppend(t, a, "auth", "two")
	if _, err := a.AdvanceAnchor(impl.ChainPosition{Segment: 0, Offset: 1}); !errors.Is(err, impl.ErrAnchorUnsealed) {
		t.Fatalf("advance over an open segment error = %v, want ErrAnchorUnsealed", err)
	}
	mustSeal(t, a, 0)
	if _, err := a.AdvanceAnchor(impl.ChainPosition{Segment: 0, Offset: 0}); !errors.Is(err, impl.ErrAnchorUnsealed) {
		t.Fatalf("advance to a non-tail record error = %v, want ErrAnchorUnsealed", err)
	}
	anchor := mustAdvance(t, a, 0, 1)
	if anchor.Generation != 1 || anchor.Position != (impl.ChainPosition{Segment: 0, Offset: 1}) {
		t.Fatalf("anchor = %+v, want generation 1 at segment 0 offset 1", anchor)
	}
	record, ok := a.RecordAt(0, 1)
	if !ok || anchor.ChainHash != record.Hash {
		t.Fatalf("anchor chain hash = %q, want record hash %q", anchor.ChainHash, record.Hash)
	}
}

func TestAdvanceAnchorMonotonicAndBeyondHead(t *testing.T) {
	a, _ := seedTwoSegments(t)
	first := mustAdvance(t, a, 0, 1)
	if _, err := a.AdvanceAnchor(impl.ChainPosition{Segment: 0, Offset: 1}); !errors.Is(err, impl.ErrAnchorRegress) {
		t.Fatalf("repeat advance error = %v, want ErrAnchorRegress", err)
	}
	if _, err := a.AdvanceAnchor(impl.ChainPosition{Segment: 0, Offset: 0}); !errors.Is(err, impl.ErrAnchorRegress) {
		t.Fatalf("advance backwards error = %v, want ErrAnchorRegress", err)
	}
	if _, err := a.AdvanceAnchor(impl.ChainPosition{Segment: 2, Offset: 0}); !errors.Is(err, impl.ErrTruncated) {
		t.Fatalf("advance past head error = %v, want ErrTruncated", err)
	}
	second := mustAdvance(t, a, 1, 1)
	if second.Generation != first.Generation+1 {
		t.Fatalf("second generation = %d, want %d", second.Generation, first.Generation+1)
	}
	if _, err := a.AdvanceAnchor(impl.ChainPosition{Segment: 0, Offset: 1}); !errors.Is(err, impl.ErrAnchorRegress) {
		t.Fatalf("advance back after second anchor error = %v, want ErrAnchorRegress", err)
	}
}

func TestCurrentAnchorState(t *testing.T) {
	a := newTestChain(t)
	if got, ok := a.CurrentAnchor(); ok || got.Generation != 0 || got.ChainHash != "" {
		t.Fatalf("initial anchor = %+v/%v, want an absent zero anchor", got, ok)
	}
	mustAppend(t, a, "auth", "one")
	mustSeal(t, a, 0)
	want := mustAdvance(t, a, 0, 0)
	got, ok := a.CurrentAnchor()
	if !ok || got != want {
		t.Fatalf("CurrentAnchor = %+v/%v, want %+v", got, ok, want)
	}
}

func TestExportWindowBudgetAndBounds(t *testing.T) {
	a := newSingleRecordChain(t, 4)
	mustAppend(t, a, "auth", "one")
	mustSeal(t, a, 0)
	mustAppend(t, a, "auth", "two")
	mustSeal(t, a, 1)
	mustAppend(t, a, "auth", "three")
	mustSeal(t, a, 2)
	if _, err := a.ExportWindow(
		impl.ChainPosition{Segment: 0, Offset: 0},
		impl.ChainPosition{Segment: 2, Offset: 0},
	); !errors.Is(err, impl.ErrWindowTooWide) {
		t.Fatalf("wide window error = %v, want ErrWindowTooWide", err)
	}
	if _, err := a.ExportWindow(
		impl.ChainPosition{Segment: 0, Offset: 0},
		impl.ChainPosition{Segment: 3, Offset: 0},
	); !errors.Is(err, impl.ErrTruncated) {
		t.Fatalf("window past head error = %v, want ErrTruncated", err)
	}
	if _, err := a.ExportWindow(
		impl.ChainPosition{Segment: 1, Offset: 0},
		impl.ChainPosition{Segment: 0, Offset: 0},
	); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("reversed window error = %v, want ErrInvalidRequest", err)
	}
	records := mustExport(t, a, 0, 0, 1, 0)
	if len(records) != 2 || records[1].Segment != 1 || records[1].Offset != 0 {
		t.Fatalf("window records = %+v, want two records ending at segment 1 offset 0", records)
	}
}

func TestVerifyRecordsDetectsTamper(t *testing.T) {
	a, _ := seedTwoSegments(t)
	end := mustAdvance(t, a, 1, 1)
	records := mustExport(t, a, 0, 0, 1, 1)
	before := a.Stats()
	report, err := a.VerifyRecords(records, impl.Anchor{}, end)
	if err != nil {
		t.Fatalf("VerifyRecords failed: %v", err)
	}
	if !report.Valid || report.Records != 4 {
		t.Fatalf("report = %+v, want a valid four record window", report)
	}
	tampered := append([]impl.StoredRecord(nil), records...)
	tampered[1].Payload = []byte("rewritten")
	if _, err := a.VerifyRecords(tampered, impl.Anchor{}, end); !errors.Is(err, impl.ErrChainMismatch) {
		t.Fatalf("rewritten payload error = %v, want ErrChainMismatch", err)
	}
	relinked := append([]impl.StoredRecord(nil), records...)
	relinked[2].PrevHash = strings.Repeat("f", 64)
	if _, err := a.VerifyRecords(relinked, impl.Anchor{}, end); !errors.Is(err, impl.ErrChainMismatch) {
		t.Fatalf("broken link error = %v, want ErrChainMismatch", err)
	}
	if a.Stats() != before {
		t.Fatalf("stats after verification = %+v, want unchanged %+v", a.Stats(), before)
	}
}

func TestVerifyRecordsDetectsTruncation(t *testing.T) {
	a, _ := seedTwoSegments(t)
	end := mustAdvance(t, a, 1, 1)
	records := mustExport(t, a, 0, 0, 1, 1)
	if _, err := a.VerifyRecords(records[:3], impl.Anchor{}, end); !errors.Is(err, impl.ErrTruncated) {
		t.Fatalf("short window error = %v, want ErrTruncated", err)
	}
	if _, err := a.VerifyRecords(nil, impl.Anchor{}, end); !errors.Is(err, impl.ErrTruncated) {
		t.Fatalf("empty window error = %v, want ErrTruncated", err)
	}
	if _, err := a.VerifyRecords(records, impl.Anchor{}, impl.Anchor{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("missing end anchor error = %v, want ErrInvalidRequest", err)
	}
}

func TestVerifyRecordsFromAnchor(t *testing.T) {
	a, _ := seedTwoSegments(t)
	first := mustAdvance(t, a, 0, 1)
	second := mustAdvance(t, a, 1, 1)
	records := mustExport(t, a, 1, 0, 1, 1)
	if _, err := a.VerifyRecords(records, first, second); err != nil {
		t.Fatalf("VerifyRecords from anchor failed: %v", err)
	}
	if _, err := a.VerifyRecords(records, impl.Anchor{}, second); !errors.Is(err, impl.ErrChainMismatch) {
		t.Fatalf("zero start anchor error = %v, want ErrChainMismatch", err)
	}
}

func TestConcurrentAppendAssignsUniquePositions(t *testing.T) {
	a := impl.NewAuditChainAnchor(impl.ChainConfig{
		SegmentSize:    100,
		MaxRecordSize:  64,
		MaxSegments:    2,
		WindowSegments: 2,
		HashKey:        "gsb-audit-chain-test",
	})
	const workers = 20
	var wg sync.WaitGroup
	refs := make([]impl.RecordRef, workers)
	errs := make([]error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			refs[index], errs[index] = a.Append(impl.LogEntry{
				Kind:    "auth",
				Payload: []byte(fmt.Sprintf("entry-%02d", index)),
			})
		}(i)
	}
	wg.Wait()
	positions := make(map[impl.ChainPosition]bool, workers)
	hashes := make(map[string]bool, workers)
	for i := 0; i < workers; i++ {
		if errs[i] != nil {
			t.Fatalf("concurrent append %d failed: %v", i, errs[i])
		}
		pos := impl.ChainPosition{Segment: refs[i].Segment, Offset: refs[i].Offset}
		if positions[pos] {
			t.Fatalf("duplicate position %+v", pos)
		}
		positions[pos] = true
		if refs[i].Hash == "" || hashes[refs[i].Hash] {
			t.Fatalf("append %d hash = %q, want a unique non-empty hash", i, refs[i].Hash)
		}
		hashes[refs[i].Hash] = true
	}
	stats := a.Stats()
	if stats.Segments != 1 || stats.Records != workers || stats.Appended != workers || stats.Rejected != 0 {
		t.Fatalf("stats = %+v, want one segment and %d appended records", stats, workers)
	}
}

func TestSnapshotRestoreAndBadPayload(t *testing.T) {
	a, _ := seedTwoSegments(t)
	anchor := mustAdvance(t, a, 1, 1)
	extra := mustAppend(t, a, "auth", "echo")
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	if len(data) == 0 {
		t.Fatal("Snapshot returned an empty payload")
	}
	restored := impl.NewAuditChainAnchor(impl.ChainConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != a.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), a.Config())
	}
	if restored.Stats() != a.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), a.Stats())
	}
	gotAnchor, ok := restored.CurrentAnchor()
	if !ok || gotAnchor != anchor {
		t.Fatalf("restored anchor = %+v/%v, want %+v", gotAnchor, ok, anchor)
	}
	sealed, ok := restored.SegmentAt(0)
	originalSealed, _ := a.SegmentAt(0)
	if !ok || !sealed.Sealed || sealed.SegmentHash != originalSealed.SegmentHash {
		t.Fatalf("restored segment = %+v/%v, want digest %q", sealed, ok, originalSealed.SegmentHash)
	}
	record, ok := restored.RecordAt(2, 0)
	if !ok || record.Hash != extra.Hash {
		t.Fatalf("restored extra record = %+v/%v, want %s", record, ok, extra.Hash)
	}
	before := restored.Stats()
	for _, payload := range [][]byte{nil, []byte(""), []byte("not-a-snapshot"), []byte("{}")} {
		if err := restored.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
		if restored.Stats() != before {
			t.Fatalf("stats after bad restore = %+v, want %+v", restored.Stats(), before)
		}
	}
	if got, ok := restored.CurrentAnchor(); !ok || got != anchor {
		t.Fatalf("anchor after bad restore = %+v/%v, want %+v", got, ok, anchor)
	}
}
