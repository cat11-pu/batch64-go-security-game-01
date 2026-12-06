package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-vuln-05"
)

func newSignalGuard(pending, nesting, deferred int) *impl.SignalHandlerReentryGuard {
	return impl.NewSignalHandlerReentryGuard(impl.SignalConfig{
		MaxPendingPerSignal: pending,
		MaxNestingDepth:     nesting,
		MaxDeferred:         deferred,
	})
}

var pendingHandler = impl.HandlerSpec{
	Signal: "sig-a",
	Ops:    []impl.HandlerOp{impl.OpSetPending, impl.OpMergePendingCount, impl.OpSetDone},
}

func TestConfigAndUnknownSignal(t *testing.T) {
	g := newSignalGuard(3, 2, 5)
	cfg := g.Config()
	if cfg.MaxPendingPerSignal != 3 || cfg.MaxNestingDepth != 2 || cfg.MaxDeferred != 5 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	if _, err := g.Deliver("sig-missing"); !errors.Is(err, impl.ErrHandlerUnknown) {
		t.Fatalf("Deliver error = %v, want ErrHandlerUnknown", err)
	}
	if err := g.Complete("sig-missing"); !errors.Is(err, impl.ErrHandlerUnknown) {
		t.Fatalf("Complete error = %v, want ErrHandlerUnknown", err)
	}
	if n, err := g.Drain("sig-missing"); !errors.Is(err, impl.ErrHandlerUnknown) || n != 0 {
		t.Fatalf("Drain = %d/%v, want 0/ErrHandlerUnknown", n, err)
	}
	if err := g.PushMask(""); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty mask error = %v, want ErrInvalidRequest", err)
	}
}

func TestRegisterValidatesSpec(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	if err := g.Register(impl.HandlerSpec{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty signal error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Register(impl.HandlerSpec{Signal: "sig-a"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty ops error = %v, want ErrInvalidRequest", err)
	}
	unsafe := impl.HandlerSpec{Signal: "sig-a", Ops: []impl.HandlerOp{impl.OpTakeLock}}
	if err := g.Register(unsafe); !errors.Is(err, impl.ErrUnsafeOperation) {
		t.Fatalf("unsafe registration error = %v, want ErrUnsafeOperation", err)
	}
	if err := g.Register(pendingHandler); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if err := g.Register(pendingHandler); !errors.Is(err, impl.ErrHandlerExists) {
		t.Fatalf("duplicate registration error = %v, want ErrHandlerExists", err)
	}
	badMask := impl.HandlerSpec{Signal: "sig-b", Ops: []impl.HandlerOp{impl.OpSetPending}, Mask: []string{""}}
	if err := g.Register(badMask); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank mask entry error = %v, want ErrInvalidRequest", err)
	}
	state, ok := g.State("sig-a")
	if !ok || !state.Registered || state.Running || state.Pending {
		t.Fatalf("state = %+v/%v, want a registered idle handler", state, ok)
	}
}

func TestDeliverEntersAndAppliesMask(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	spec := impl.HandlerSpec{
		Signal: "sig-usr1",
		Ops:    []impl.HandlerOp{impl.OpSetPending},
		Mask:   []string{"sig-term"},
	}
	if err := g.Register(spec); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	delivery, err := g.Deliver("sig-usr1")
	if err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}
	if !delivery.Entered || delivery.Deferred || delivery.Depth != 1 {
		t.Fatalf("delivery = %+v, want an entered handler at depth 1", delivery)
	}
	if !g.Masked("sig-term") {
		t.Fatal("declared mask signal was not masked")
	}
	state, ok := g.State("sig-usr1")
	if !ok || !state.Registered || !state.Running || state.Depth != 1 || state.Pending {
		t.Fatalf("state = %+v/%v, want a running handler", state, ok)
	}
	second, err := g.Deliver("sig-usr1")
	if err != nil {
		t.Fatalf("second Deliver failed: %v", err)
	}
	if second.Entered || !second.Deferred || second.Pending != 1 || second.Depth != 1 {
		t.Fatalf("second delivery = %+v, want a deferral at depth 1", second)
	}
	state, _ = g.State("sig-usr1")
	if !state.Pending || state.PendingCount != 1 {
		t.Fatalf("state after deferral = %+v, want one pending signal", state)
	}
}

func TestDeferredArrivalsMergeIntoCount(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	if err := g.Register(pendingHandler); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("first Deliver failed: %v", err)
	}
	for want := 1; want <= 2; want++ {
		delivery, err := g.Deliver("sig-a")
		if err != nil {
			t.Fatalf("deferred Deliver failed: %v", err)
		}
		if !delivery.Deferred || delivery.Entered || delivery.Pending != want {
			t.Fatalf("delivery %d = %+v, want deferred with pending %d", want, delivery, want)
		}
	}
	state, _ := g.State("sig-a")
	if !state.Pending || state.PendingCount != 2 || !state.Running {
		t.Fatalf("state = %+v, want a running handler with two pending arrivals", state)
	}
	stats := g.Stats()
	if stats.Deliveries != 3 || stats.Entered != 1 || stats.Deferred != 2 || stats.MaxDepth != 1 {
		t.Fatalf("stats = %+v, want one entry and two deferrals", stats)
	}
}

func TestPendingBlocksEntryUntilDrain(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	if err := g.Register(pendingHandler); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("first Deliver failed: %v", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("second Deliver failed: %v", err)
	}
	if err := g.Complete("sig-a"); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	blocked, err := g.Deliver("sig-a")
	if err != nil {
		t.Fatalf("Deliver after Complete failed: %v", err)
	}
	if blocked.Entered || !blocked.Deferred || blocked.Pending != 2 {
		t.Fatalf("delivery after Complete = %+v, want a deferral with pending 2", blocked)
	}
	count, err := g.Drain("sig-a")
	if err != nil || count != 2 {
		t.Fatalf("Drain = %d/%v, want 2/nil", count, err)
	}
	fresh, err := g.Deliver("sig-a")
	if err != nil {
		t.Fatalf("Deliver after Drain failed: %v", err)
	}
	if !fresh.Entered || fresh.Deferred || fresh.Depth != 1 {
		t.Fatalf("delivery after Drain = %+v, want a new entry", fresh)
	}
	stats := g.Stats()
	if stats.Deliveries != 4 || stats.Entered != 2 || stats.Deferred != 2 || stats.Drains != 1 {
		t.Fatalf("stats = %+v, want two entries, two deferrals and one drain", stats)
	}
}

func TestDrainRejectedInsideHandler(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	if err := g.Register(pendingHandler); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}
	if n, err := g.Drain("sig-a"); !errors.Is(err, impl.ErrInHandler) || n != 0 {
		t.Fatalf("Drain inside handler = %d/%v, want 0/ErrInHandler", n, err)
	}
	if err := g.Complete("sig-a"); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if n, err := g.Drain("sig-a"); err != nil || n != 0 {
		t.Fatalf("empty Drain = %d/%v, want 0/nil", n, err)
	}
}

func TestCompleteRequiresRunningHandler(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	if err := g.Register(pendingHandler); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if err := g.Complete("sig-a"); !errors.Is(err, impl.ErrNotInHandler) {
		t.Fatalf("Complete before Deliver error = %v, want ErrNotInHandler", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}
	if err := g.Complete("sig-a"); err != nil {
		t.Fatalf("first Complete failed: %v", err)
	}
	if err := g.Complete("sig-a"); !errors.Is(err, impl.ErrNotInHandler) {
		t.Fatalf("second Complete error = %v, want ErrNotInHandler", err)
	}
}

func TestMaskStackRestoresLayerByLayer(t *testing.T) {
	g := newSignalGuard(8, 8, 8)
	if err := g.PushMask("sig-a"); err != nil {
		t.Fatalf("first PushMask failed: %v", err)
	}
	if !g.Masked("sig-a") {
		t.Fatal("sig-a was not masked")
	}
	if err := g.PushMask("sig-b"); err != nil {
		t.Fatalf("second PushMask failed: %v", err)
	}
	if !g.Masked("sig-a") || !g.Masked("sig-b") {
		t.Fatal("a nested mask frame dropped an earlier layer")
	}
	if err := g.PopMask("sig-a"); !errors.Is(err, impl.ErrMaskOrder) {
		t.Fatalf("out of order PopMask error = %v, want ErrMaskOrder", err)
	}
	if err := g.PopMask("sig-b"); err != nil {
		t.Fatalf("PopMask(sig-b) failed: %v", err)
	}
	if g.Masked("sig-b") || !g.Masked("sig-a") {
		t.Fatal("popping sig-b did not restore the previous layer")
	}
	if err := g.PopMask("sig-b"); !errors.Is(err, impl.ErrMaskOrder) {
		t.Fatalf("second out of order error = %v, want ErrMaskOrder", err)
	}
	if err := g.PopMask("sig-a"); err != nil {
		t.Fatalf("PopMask(sig-a) failed: %v", err)
	}
	if g.Masked("sig-a") {
		t.Fatal("sig-a stayed masked after the last pop")
	}
	if err := g.PopMask("sig-a"); !errors.Is(err, impl.ErrMaskEmpty) {
		t.Fatalf("empty pop error = %v, want ErrMaskEmpty", err)
	}
}

func TestMaskNestingBudget(t *testing.T) {
	g := newSignalGuard(8, 2, 8)
	if err := g.PushMask("sig-a"); err != nil {
		t.Fatalf("first PushMask failed: %v", err)
	}
	if err := g.PushMask("sig-b"); err != nil {
		t.Fatalf("second PushMask failed: %v", err)
	}
	if err := g.PushMask("sig-c"); !errors.Is(err, impl.ErrNestingBudget) {
		t.Fatalf("over budget PushMask error = %v, want ErrNestingBudget", err)
	}
	if err := g.PopMask("sig-b"); err != nil {
		t.Fatalf("PopMask(sig-b) failed: %v", err)
	}
	if err := g.PushMask("sig-c"); err != nil {
		t.Fatalf("PushMask after freeing budget failed: %v", err)
	}
	if !g.Masked("sig-c") {
		t.Fatal("sig-c was not masked")
	}
	if err := g.PopMask("sig-c"); err != nil {
		t.Fatalf("PopMask(sig-c) failed: %v", err)
	}
	if err := g.PopMask("sig-a"); err != nil {
		t.Fatalf("PopMask(sig-a) failed: %v", err)
	}
	if g.Masked("sig-a") {
		t.Fatal("sig-a stayed masked after the stack was drained")
	}
}

func TestInvokeSafeDeclaredOperations(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	if err := g.Register(pendingHandler); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}
	if err := g.Invoke("sig-a", impl.OpSetPending); err != nil {
		t.Fatalf("OpSetPending failed: %v", err)
	}
	state, _ := g.State("sig-a")
	if !state.Pending {
		t.Fatal("OpSetPending did not set the pending bit")
	}
	if err := g.Invoke("sig-a", impl.OpMergePendingCount); err != nil {
		t.Fatalf("OpMergePendingCount failed: %v", err)
	}
	state, _ = g.State("sig-a")
	if state.PendingCount != 1 {
		t.Fatalf("pending count = %d, want 1", state.PendingCount)
	}
	if err := g.Invoke("sig-a", impl.OpSetDone); err != nil {
		t.Fatalf("OpSetDone failed: %v", err)
	}
	state, _ = g.State("sig-a")
	if !state.Done {
		t.Fatal("OpSetDone did not set the completion flag")
	}
	if err := g.Complete("sig-a"); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
}

func TestInvokeRejectsUnsafeOperations(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	spec := impl.HandlerSpec{Signal: "sig-a", Ops: []impl.HandlerOp{impl.OpSetPending}}
	if err := g.Register(spec); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}
	if err := g.Invoke("sig-a", impl.OpTakeLock); !errors.Is(err, impl.ErrUnsafeOperation) {
		t.Fatalf("OpTakeLock error = %v, want ErrUnsafeOperation", err)
	}
	if err := g.Invoke("sig-a", impl.OpAllocate); !errors.Is(err, impl.ErrUnsafeOperation) {
		t.Fatalf("OpAllocate error = %v, want ErrUnsafeOperation", err)
	}
	if stats := g.Stats(); stats.Violations != 2 {
		t.Fatalf("violations = %d, want 2", stats.Violations)
	}
	state, _ := g.State("sig-a")
	if state.Pending || state.Done {
		t.Fatalf("state after rejected operations = %+v, want no side effects", state)
	}
}

func TestInvokeRejectsUndeclaredOperation(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	spec := impl.HandlerSpec{Signal: "sig-a", Ops: []impl.HandlerOp{impl.OpSetPending}}
	if err := g.Register(spec); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}
	if err := g.Invoke("sig-a", impl.OpSetDone); !errors.Is(err, impl.ErrUndeclaredOperation) {
		t.Fatalf("undeclared OpSetDone error = %v, want ErrUndeclaredOperation", err)
	}
	state, _ := g.State("sig-a")
	if state.Done {
		t.Fatal("undeclared operation changed the completion flag")
	}
	if stats := g.Stats(); stats.Violations != 1 {
		t.Fatalf("violations = %d, want 1", stats.Violations)
	}
	if err := g.Invoke("sig-a", impl.OpSetPending); err != nil {
		t.Fatalf("declared operation after rejection failed: %v", err)
	}
}

func TestInvokeOutsideHandlerRejected(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	if err := g.Register(pendingHandler); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if err := g.Invoke("sig-a", impl.OpSetPending); !errors.Is(err, impl.ErrNotInHandler) {
		t.Fatalf("Invoke before Deliver error = %v, want ErrNotInHandler", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("Deliver failed: %v", err)
	}
	if err := g.Complete("sig-a"); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	if err := g.Invoke("sig-a", impl.OpSetPending); !errors.Is(err, impl.ErrNotInHandler) {
		t.Fatalf("Invoke after Complete error = %v, want ErrNotInHandler", err)
	}
}

func TestConcurrentDeliverOnlyOneEntry(t *testing.T) {
	g := newSignalGuard(64, 4, 8)
	if err := g.Register(pendingHandler); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	const workers = 32
	var wg sync.WaitGroup
	entered := make(chan bool, workers)
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			delivery, err := g.Deliver("sig-a")
			if err != nil {
				errs <- err
				return
			}
			entered <- delivery.Entered
		}()
	}
	wg.Wait()
	close(entered)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent Deliver error = %v, want nil", err)
	}
	count := 0
	for wasEntered := range entered {
		if wasEntered {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("entered deliveries = %d, want exactly 1", count)
	}
	state, _ := g.State("sig-a")
	if !state.Running || !state.Pending || state.PendingCount != workers-1 {
		t.Fatalf("state = %+v, want one running handler with %d pending arrivals", state, workers-1)
	}
	if err := g.Complete("sig-a"); err != nil {
		t.Fatalf("Complete failed: %v", err)
	}
	n, err := g.Drain("sig-a")
	if err != nil || n != workers-1 {
		t.Fatalf("Drain = %d/%v, want %d/nil", n, err, workers-1)
	}
	stats := g.Stats()
	if stats.Deliveries != workers || stats.Entered != 1 || stats.Deferred != workers-1 {
		t.Fatalf("stats = %+v, want one entry and %d deferrals", stats, workers-1)
	}
}

func TestSnapshotRestoreKeepsPendingState(t *testing.T) {
	g := newSignalGuard(8, 4, 8)
	spec := impl.HandlerSpec{
		Signal: "sig-a",
		Ops:    []impl.HandlerOp{impl.OpSetPending},
		Mask:   []string{"sig-term"},
	}
	if err := g.Register(spec); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("first Deliver failed: %v", err)
	}
	if _, err := g.Deliver("sig-a"); err != nil {
		t.Fatalf("second Deliver failed: %v", err)
	}
	before := g.Stats()
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newSignalGuard(1, 1, 1)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), g.Config())
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	if !restored.Masked("sig-term") {
		t.Fatal("restored guard lost the mask frame")
	}
	state, ok := restored.State("sig-a")
	if !ok || !state.Running || state.Depth != 1 || !state.Pending || state.PendingCount != 1 {
		t.Fatalf("restored state = %+v/%v, want a running handler with one pending signal", state, ok)
	}
	if err := restored.Complete("sig-a"); err != nil {
		t.Fatalf("Complete after restore failed: %v", err)
	}
	if _, err := restored.Deliver("sig-a"); err != nil {
		t.Fatalf("Deliver after restore failed: %v", err)
	}
	if n, err := restored.Drain("sig-a"); err != nil || n != 2 {
		t.Fatalf("Drain after restore = %d/%v, want 2/nil", n, err)
	}
	mid := restored.Stats()
	for _, payload := range [][]byte{nil, []byte("not-a-snapshot")} {
		if err := restored.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if after := restored.Stats(); after != mid {
		t.Fatalf("stats after malformed restore = %+v, want %+v", after, mid)
	}
	restored.ResetStats()
	if zero := (impl.SignalStats{}); restored.Stats() != zero {
		t.Fatalf("stats after reset = %+v, want zero", restored.Stats())
	}
}
