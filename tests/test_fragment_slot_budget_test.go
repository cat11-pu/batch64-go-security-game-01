package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-net-10"
)

var fragmentNow = time.Date(2026, 10, 10, 11, 0, 0, 0, time.UTC)

const fragmentSource = "10.0.0.5"

func newFragmentTable(maxSlots, maxTotal, maxSlot int, ttl time.Duration) *impl.FragmentSlotBudget {
	f := impl.NewFragmentSlotBudget(impl.FragmentConfig{
		MaxSlotsPerSource: maxSlots,
		MaxTotalBytes:     maxTotal,
		MaxSlotBytes:      maxSlot,
		SlotTTL:           ttl,
	})
	f.SetNow(fragmentNow)
	return f
}

func mustAccept(t *testing.T, f *impl.FragmentSlotBudget, source string, flowID uint32, offset int, more bool, payload string) impl.Delivery {
	t.Helper()
	delivery, err := f.Accept(source, flowID, offset, more, []byte(payload))
	if err != nil {
		t.Fatalf("Accept(%q, %d, %d, %v, %q) failed: %v", source, flowID, offset, more, payload, err)
	}
	return delivery
}

func TestAcceptValidatesInput(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 10*time.Minute)
	if _, err := f.Accept("  ", 1, 0, true, []byte("abcd")); !errors.Is(err, impl.ErrInvalidFragment) {
		t.Fatalf("blank source error = %v, want ErrInvalidFragment", err)
	}
	if _, err := f.Accept(fragmentSource, 1, 0, true, nil); !errors.Is(err, impl.ErrInvalidFragment) {
		t.Fatalf("empty payload error = %v, want ErrInvalidFragment", err)
	}
	if _, err := f.Accept(fragmentSource, 1, -1, true, []byte("abcd")); !errors.Is(err, impl.ErrInvalidFragment) {
		t.Fatalf("negative offset error = %v, want ErrInvalidFragment", err)
	}
	if _, err := f.Accept(fragmentSource, 1, 0, true, []byte("0123456789abcdefg")); !errors.Is(err, impl.ErrFragmentTooLarge) {
		t.Fatalf("oversized fragment error = %v, want ErrFragmentTooLarge", err)
	}
	stats := f.Stats()
	if stats.Slots != 0 || stats.Bytes != 0 {
		t.Fatalf("stats after rejected fragments = %+v, want an empty table", stats)
	}
}

func TestFirstFragmentCreatesSlot(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 10*time.Minute)
	delivery := mustAccept(t, f, fragmentSource, 7, 0, true, "abcd")
	if delivery.Complete || delivery.Bytes != 4 || delivery.Evicted != 0 {
		t.Fatalf("delivery = %+v, want an incomplete four byte delivery", delivery)
	}
	slot, ok := f.Slot(fragmentSource, 7)
	if !ok {
		t.Fatal("the first fragment did not create a slot")
	}
	if slot.TotalLength != -1 || slot.ReceivedBytes != 4 || slot.Complete {
		t.Fatalf("slot = %+v, want four received bytes and an unknown total", slot)
	}
	if len(slot.Ranges) != 1 || slot.Ranges[0] != (impl.FragmentRange{Start: 0, End: 4}) {
		t.Fatalf("ranges = %+v, want one range 0..4", slot.Ranges)
	}
	if !slot.CreatedAt.Equal(fragmentNow) || !slot.LastProgress.Equal(fragmentNow) {
		t.Fatalf("slot times = %v/%v, want %v", slot.CreatedAt, slot.LastProgress, fragmentNow)
	}
	if stats := f.Stats(); stats.Slots != 1 || stats.Bytes != 4 {
		t.Fatalf("stats = %+v, want one slot holding four bytes", stats)
	}
}

func TestSequentialFragmentsComplete(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 10*time.Minute)
	mustAccept(t, f, fragmentSource, 1, 0, true, "abcd")
	mustAccept(t, f, fragmentSource, 1, 4, true, "efgh")
	last := mustAccept(t, f, fragmentSource, 1, 8, false, "ijkl")
	if !last.Complete || string(last.Data) != "abcdefghijkl" || last.Bytes != 12 {
		t.Fatalf("last delivery = %+v, want the assembled payload", last)
	}
	if _, ok := f.Slot(fragmentSource, 1); ok {
		t.Fatal("a completed slot is still reported")
	}
	stats := f.Stats()
	if stats.Slots != 0 || stats.Bytes != 0 || stats.Completed != 1 {
		t.Fatalf("stats after completion = %+v, want one completed flow", stats)
	}
}

func TestOutOfOrderFragmentsComplete(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 10*time.Minute)
	mustAccept(t, f, fragmentSource, 2, 0, true, "abc")
	mustAccept(t, f, fragmentSource, 2, 6, true, "ghi")
	mustAccept(t, f, fragmentSource, 2, 3, true, "def")
	last := mustAccept(t, f, fragmentSource, 2, 9, false, "jk")
	if !last.Complete || string(last.Data) != "abcdefghijk" {
		t.Fatalf("delivery = %+v, want abcdefghijk", last)
	}
	if stats := f.Stats(); stats.Completed != 1 || stats.Slots != 0 {
		t.Fatalf("stats = %+v, want the slot delivered and removed", stats)
	}
}

func TestOverlapRejected(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 10*time.Minute)
	mustAccept(t, f, fragmentSource, 3, 0, true, "abcd")
	if _, err := f.Accept(fragmentSource, 3, 2, true, []byte("cdef")); !errors.Is(err, impl.ErrOverlap) {
		t.Fatalf("overlap error = %v, want ErrOverlap", err)
	}
	slot, ok := f.Slot(fragmentSource, 3)
	if !ok || slot.ReceivedBytes != 4 || len(slot.Ranges) != 1 || slot.Ranges[0] != (impl.FragmentRange{Start: 0, End: 4}) {
		t.Fatalf("slot after overlap = %+v/%v, want the original range 0..4", slot, ok)
	}
	if !slot.LastProgress.Equal(fragmentNow) {
		t.Fatalf("last progress = %v, want %v", slot.LastProgress, fragmentNow)
	}
	last := mustAccept(t, f, fragmentSource, 3, 4, false, "efghij")
	if !last.Complete || string(last.Data) != "abcdefghij" {
		t.Fatalf("delivery after rejected overlap = %+v, want abcdefghij", last)
	}
}

func TestDuplicateFirstFragmentRejected(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 10*time.Minute)
	mustAccept(t, f, fragmentSource, 4, 0, true, "abcd")
	if _, err := f.Accept(fragmentSource, 4, 0, true, []byte("wxyz")); !errors.Is(err, impl.ErrSlotExists) {
		t.Fatalf("duplicate first fragment error = %v, want ErrSlotExists", err)
	}
	slot, ok := f.Slot(fragmentSource, 4)
	if !ok || slot.ReceivedBytes != 4 || slot.Ranges[0] != (impl.FragmentRange{Start: 0, End: 4}) {
		t.Fatalf("slot after duplicate = %+v/%v, want the original range", slot, ok)
	}
}

func TestPerSourceSlotBudgetEvicts(t *testing.T) {
	f := newFragmentTable(1, 64, 16, 10*time.Minute)
	mustAccept(t, f, fragmentSource, 1, 0, true, "abcd")
	second := mustAccept(t, f, fragmentSource, 2, 0, true, "efgh")
	if second.Evicted != 1 {
		t.Fatalf("evicted = %d, want one slot retired", second.Evicted)
	}
	if _, ok := f.Slot(fragmentSource, 2); !ok {
		t.Fatal("the accepted flow has no slot after eviction")
	}
	stats := f.Stats()
	if stats.Slots != 1 || stats.Bytes != 4 || stats.Evicted != 1 {
		t.Fatalf("stats = %+v, want one slot of four bytes and one eviction", stats)
	}
}

func TestGlobalByteBudgetEvicts(t *testing.T) {
	f := newFragmentTable(8, 8, 8, 10*time.Minute)
	mustAccept(t, f, "10.0.0.1", 1, 0, true, "abcd")
	mustAccept(t, f, "10.0.0.2", 2, 0, true, "efgh")
	third := mustAccept(t, f, "10.0.0.3", 3, 0, true, "ijkl")
	if third.Evicted < 1 {
		t.Fatalf("evicted = %d, want at least one slot retired for the byte budget", third.Evicted)
	}
	stats := f.Stats()
	if stats.Bytes > 8 || stats.Slots != 2 {
		t.Fatalf("stats = %+v, want the byte budget respected", stats)
	}
}

func TestByteBudgetRejectsOversized(t *testing.T) {
	f := newFragmentTable(4, 8, 16, 10*time.Minute)
	if _, err := f.Accept(fragmentSource, 9, 0, true, []byte("012345678")); !errors.Is(err, impl.ErrByteBudget) {
		t.Fatalf("oversized flow error = %v, want ErrByteBudget", err)
	}
	stats := f.Stats()
	if stats.Slots != 0 || stats.Bytes != 0 {
		t.Fatalf("stats after budget rejection = %+v, want no slot", stats)
	}
}

func TestSlotExpiryReaps(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 5*time.Minute)
	mustAccept(t, f, fragmentSource, 5, 0, true, "abcd")
	f.SetNow(fragmentNow.Add(6 * time.Minute))
	if reaped := f.ReapExpired(); reaped != 1 {
		t.Fatalf("ReapExpired = %d, want 1", reaped)
	}
	if _, ok := f.Slot(fragmentSource, 5); ok {
		t.Fatal("an expired slot is still reported")
	}
	stats := f.Stats()
	if stats.Slots != 0 || stats.Bytes != 0 || stats.Expired != 1 {
		t.Fatalf("stats after expiry = %+v, want the slot retired", stats)
	}
	mustAccept(t, f, fragmentSource, 5, 0, true, "wxyz")
	if stats := f.Stats(); stats.Slots != 1 {
		t.Fatalf("stats after recreating = %+v, want a fresh slot", stats)
	}
}

func TestReapKeepsFreshSlot(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 5*time.Minute)
	mustAccept(t, f, fragmentSource, 1, 0, true, "abcd")
	f.SetNow(fragmentNow.Add(3 * time.Minute))
	mustAccept(t, f, fragmentSource, 2, 0, true, "efgh")
	f.SetNow(fragmentNow.Add(6 * time.Minute))
	if reaped := f.ReapExpired(); reaped != 1 {
		t.Fatalf("ReapExpired = %d, want 1", reaped)
	}
	if _, ok := f.Slot(fragmentSource, 1); ok {
		t.Fatal("the idle slot was not reaped")
	}
	if _, ok := f.Slot(fragmentSource, 2); !ok {
		t.Fatal("the recently progressed slot was reaped")
	}
	if stats := f.Stats(); stats.Slots != 1 || stats.Expired != 1 {
		t.Fatalf("stats = %+v, want one fresh slot", stats)
	}
}

func TestDropRemovesSlot(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 10*time.Minute)
	mustAccept(t, f, fragmentSource, 6, 0, true, "abcd")
	if err := f.Drop(fragmentSource, 6); err != nil {
		t.Fatalf("Drop failed: %v", err)
	}
	if _, ok := f.Slot(fragmentSource, 6); ok {
		t.Fatal("a dropped slot is still reported")
	}
	if stats := f.Stats(); stats.Slots != 0 || stats.Bytes != 0 {
		t.Fatalf("stats after drop = %+v, want the bytes freed", stats)
	}
	if err := f.Drop(fragmentSource, 6); !errors.Is(err, impl.ErrSlotNotFound) {
		t.Fatalf("repeated drop error = %v, want ErrSlotNotFound", err)
	}
}

func TestSnapshotRestorePreservesSlots(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 10*time.Minute)
	mustAccept(t, f, fragmentSource, 1, 0, true, "abcd")
	mustAccept(t, f, "10.0.0.6", 2, 0, true, "wxyz")
	f.SetNow(fragmentNow.Add(2 * time.Minute))
	wantStats := f.Stats()
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewFragmentSlotBudget(impl.FragmentConfig{
		MaxSlotsPerSource: 1,
		MaxTotalBytes:     1,
		MaxSlotBytes:      1,
		SlotTTL:           time.Second,
	})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != f.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), f.Config())
	}
	if got := restored.Stats(); got != wantStats {
		t.Fatalf("restored stats = %+v, want %+v", got, wantStats)
	}
	slot, ok := restored.Slot(fragmentSource, 1)
	if !ok || slot.ReceivedBytes != 4 || len(slot.Ranges) != 1 {
		t.Fatalf("restored slot = %+v/%v, want the four byte range", slot, ok)
	}
	if !slot.LastProgress.Equal(fragmentNow.Add(2 * time.Minute)) {
		t.Fatalf("restored last progress = %v, want %v", slot.LastProgress, fragmentNow.Add(2*time.Minute))
	}
	last := mustAccept(t, restored, fragmentSource, 1, 4, false, "efgh")
	if !last.Complete || string(last.Data) != "abcdefgh" {
		t.Fatalf("delivery after restore = %+v, want abcdefgh", last)
	}
	if _, ok := restored.Slot("10.0.0.6", 2); !ok {
		t.Fatal("the second restored slot disappeared")
	}
	if stats := restored.Stats(); stats.Completed != 1 || stats.Slots != 1 {
		t.Fatalf("stats after restored completion = %+v, want one completed flow", stats)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 10*time.Minute)
	mustAccept(t, f, fragmentSource, 4, 0, true, "abcd")
	before := f.Stats()
	if err := f.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := f.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := f.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, ok := f.Slot(fragmentSource, 4); !ok {
		t.Fatal("the slot disappeared after a bad restore")
	}
	last := mustAccept(t, f, fragmentSource, 4, 4, false, "efgh")
	if !last.Complete || string(last.Data) != "abcdefgh" {
		t.Fatalf("delivery = %+v, want abcdefgh", last)
	}
}

func TestConcurrentFirstFragmentCreatesOneSlot(t *testing.T) {
	f := newFragmentTable(4, 64, 16, 10*time.Minute)
	const workers = 16
	var wg sync.WaitGroup
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := f.Accept(fragmentSource, 99, 0, true, []byte("abcd"))
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	var success, exists, other int
	for err := range results {
		switch {
		case err == nil:
			success++
		case errors.Is(err, impl.ErrSlotExists):
			exists++
		default:
			other++
		}
	}
	if success != 1 || exists != workers-1 || other != 0 {
		t.Fatalf("accept results = success %d, exists %d, other %d, want one slot", success, exists, other)
	}
	slot, ok := f.Slot(fragmentSource, 99)
	if !ok || slot.ReceivedBytes != 4 {
		t.Fatalf("slot = %+v/%v, want one first fragment", slot, ok)
	}
	if stats := f.Stats(); stats.Slots != 1 || stats.Bytes != 4 {
		t.Fatalf("stats = %+v, want one slot of four bytes", stats)
	}
}
