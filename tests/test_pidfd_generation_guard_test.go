package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-sys-11"
)

func newPidGuard(cfg impl.PidfdConfig) *impl.PidfdGenerationGuard {
	return impl.NewPidfdGenerationGuard(cfg)
}

func mustSpawn(t *testing.T, g *impl.PidfdGenerationGuard, pid int) impl.ProcessInfo {
	t.Helper()
	info, err := g.Spawn(pid)
	if err != nil {
		t.Fatalf("Spawn(%d) failed: %v", pid, err)
	}
	return info
}

func mustPidHandle(t *testing.T, g *impl.PidfdGenerationGuard, pid int) impl.HandleInfo {
	t.Helper()
	info, err := g.OpenHandle(pid)
	if err != nil {
		t.Fatalf("OpenHandle(%d) failed: %v", pid, err)
	}
	return info
}

func mustPidDup(t *testing.T, g *impl.PidfdGenerationGuard, handleID uint64) impl.HandleInfo {
	t.Helper()
	info, err := g.DupHandle(handleID)
	if err != nil {
		t.Fatalf("DupHandle(%d) failed: %v", handleID, err)
	}
	return info
}

func TestSpawnValidatesAndBumpsGeneration(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	if _, err := g.Spawn(0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero pid error = %v, want ErrInvalidRequest", err)
	}
	first := mustSpawn(t, g, 100)
	if first.StartGeneration != 1 || first.Exited {
		t.Fatalf("first process = %+v, want running generation 1", first)
	}
	if _, err := g.Spawn(100); !errors.Is(err, impl.ErrProcessExists) {
		t.Fatalf("duplicate spawn error = %v, want ErrProcessExists", err)
	}
	if err := g.Exit(100, 3); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	exited, ok := g.ProcessStatus(100)
	if !ok || !exited.Exited || exited.ExitCode != 3 {
		t.Fatalf("exited process = %+v/%v, want exit code 3", exited, ok)
	}
	second := mustSpawn(t, g, 100)
	if second.StartGeneration <= first.StartGeneration {
		t.Fatalf("reused generation = %d, want above %d", second.StartGeneration, first.StartGeneration)
	}
}

func TestGenerationCapStopsSpawn(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{MaxGeneration: 2})
	first := mustSpawn(t, g, 1)
	second := mustSpawn(t, g, 2)
	if first.StartGeneration != 1 || second.StartGeneration != 2 {
		t.Fatalf("generations = %d/%d, want 1/2", first.StartGeneration, second.StartGeneration)
	}
	if _, err := g.Spawn(3); !errors.Is(err, impl.ErrGenerationExhausted) {
		t.Fatalf("generation cap error = %v, want ErrGenerationExhausted", err)
	}
	if _, ok := g.ProcessStatus(3); ok {
		t.Fatal("rejected spawn still recorded a process")
	}
}

func TestExitValidatesAndInvalidatesHandles(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	if err := g.Exit(99, 1); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown exit error = %v, want ErrProcessNotFound", err)
	}
	mustSpawn(t, g, 100)
	handle := mustPidHandle(t, g, 100)
	if err := g.Exit(100, 7); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	if err := g.Exit(100, 8); !errors.Is(err, impl.ErrAlreadyExited) {
		t.Fatalf("second exit error = %v, want ErrAlreadyExited", err)
	}
	status, ok := g.HandleStatus(handle.HandleID)
	if !ok || status.Active || !status.Exited {
		t.Fatalf("handle after exit = %+v/%v, want inactive and exited", status, ok)
	}
	stats := g.Stats()
	if stats.Processes != 1 || stats.Running != 0 || stats.Exited != 1 {
		t.Fatalf("process stats = %+v, want one exited process", stats)
	}
	if stats.Handles != 1 || stats.ActiveHandles != 0 {
		t.Fatalf("handle stats = %+v, want one inactive handle", stats)
	}
}

func TestOpenHandleBudgetPerProcess(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{MaxHandlesPerProcess: 2})
	mustSpawn(t, g, 100)
	first := mustPidHandle(t, g, 100)
	mustPidHandle(t, g, 100)
	if _, err := g.OpenHandle(100); !errors.Is(err, impl.ErrHandleBudget) {
		t.Fatalf("handle budget error = %v, want ErrHandleBudget", err)
	}
	if err := g.CloseHandle(first.HandleID); err != nil {
		t.Fatalf("CloseHandle failed: %v", err)
	}
	again := mustPidHandle(t, g, 100)
	if again.Active != true || again.PID != 100 {
		t.Fatalf("reopened handle = %+v, want active handle for pid 100", again)
	}
	stats := g.Stats()
	if stats.Handles != 2 || stats.ActiveHandles != 2 {
		t.Fatalf("handle stats = %+v, want two active handles", stats)
	}
}

func TestDupHandleSharesInvalidation(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	mustSpawn(t, g, 100)
	original := mustPidHandle(t, g, 100)
	copyOne := mustPidDup(t, g, original.HandleID)
	originalStatus, _ := g.HandleStatus(original.HandleID)
	copyStatus, _ := g.HandleStatus(copyOne.HandleID)
	if originalStatus.Copies != 2 || copyStatus.Copies != 2 {
		t.Fatalf("copy counts = %d/%d, want 2/2", originalStatus.Copies, copyStatus.Copies)
	}
	if copyStatus.StartGeneration != originalStatus.StartGeneration || copyStatus.PID != originalStatus.PID {
		t.Fatalf("copy identity = %+v, want generation %d", copyStatus, originalStatus.StartGeneration)
	}
	if err := g.CloseHandle(copyOne.HandleID); err != nil {
		t.Fatalf("CloseHandle copy failed: %v", err)
	}
	originalStatus, ok := g.HandleStatus(original.HandleID)
	if !ok || !originalStatus.Active || originalStatus.Copies != 1 {
		t.Fatalf("original after copy close = %+v/%v, want active with one copy", originalStatus, ok)
	}
	secondCopy := mustPidDup(t, g, original.HandleID)
	if err := g.Exit(100, 4); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	for _, id := range []uint64{original.HandleID, secondCopy.HandleID} {
		status, ok := g.HandleStatus(id)
		if !ok || status.Active || !status.Exited {
			t.Fatalf("handle %d after exit = %+v/%v, want exited", id, status, ok)
		}
		if _, err := g.Signal(id, 9); !errors.Is(err, impl.ErrProcessExited) {
			t.Fatalf("signal on exited handle %d error = %v, want ErrProcessExited", id, err)
		}
	}
}

func TestCloseHandleRemovesLastCopy(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	mustSpawn(t, g, 100)
	original := mustPidHandle(t, g, 100)
	copied := mustPidDup(t, g, original.HandleID)
	if err := g.CloseHandle(copied.HandleID); err != nil {
		t.Fatalf("CloseHandle copy failed: %v", err)
	}
	if err := g.CloseHandle(original.HandleID); err != nil {
		t.Fatalf("CloseHandle original failed: %v", err)
	}
	if _, ok := g.HandleStatus(original.HandleID); ok {
		t.Fatal("original handle still present after last close")
	}
	if _, ok := g.HandleStatus(copied.HandleID); ok {
		t.Fatal("copy handle still present after last close")
	}
	if stats := g.Stats(); stats.Handles != 0 || stats.ActiveHandles != 0 {
		t.Fatalf("handle stats = %+v, want no handles", stats)
	}
	if err := g.CloseHandle(original.HandleID); !errors.Is(err, impl.ErrHandleNotFound) {
		t.Fatalf("extra close error = %v, want ErrHandleNotFound", err)
	}
}

func TestSignalRequiresActiveHandle(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	if _, err := g.Signal(999, 9); !errors.Is(err, impl.ErrHandleNotFound) {
		t.Fatalf("unknown handle signal error = %v, want ErrHandleNotFound", err)
	}
	mustSpawn(t, g, 100)
	handle := mustPidHandle(t, g, 100)
	if _, err := g.Signal(handle.HandleID, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero signal error = %v, want ErrInvalidRequest", err)
	}
	result, err := g.Signal(handle.HandleID, 9)
	if err != nil || !result.Delivered || result.Exited {
		t.Fatalf("signal = %+v/%v, want delivered", result, err)
	}
	if err := g.Exit(100, 0); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	result, err = g.Signal(handle.HandleID, 9)
	if !errors.Is(err, impl.ErrProcessExited) {
		t.Fatalf("signal after exit error = %v, want ErrProcessExited", err)
	}
	if result.Delivered || !result.Exited {
		t.Fatalf("signal after exit = %+v, want exited and undelivered", result)
	}
	stats := g.Stats()
	if stats.Signals != 1 || stats.DeniedOps != 1 {
		t.Fatalf("signal stats = %+v, want one signal and one denial", stats)
	}
}

func TestSignalProcessChecksGeneration(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	first := mustSpawn(t, g, 100)
	result, err := g.SignalProcess(100, first.StartGeneration, 9)
	if err != nil || !result.Delivered {
		t.Fatalf("generation signal = %+v/%v, want delivered", result, err)
	}
	if err := g.Exit(100, 0); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	second := mustSpawn(t, g, 100)
	if second.StartGeneration <= first.StartGeneration {
		t.Fatalf("new generation = %d, want above %d", second.StartGeneration, first.StartGeneration)
	}
	if _, err := g.SignalProcess(100, first.StartGeneration, 9); !errors.Is(err, impl.ErrGenerationMismatch) {
		t.Fatalf("stale generation error = %v, want ErrGenerationMismatch", err)
	}
	if _, err := g.SignalProcess(100, second.StartGeneration, 9); err != nil {
		t.Fatalf("current generation signal failed: %v", err)
	}
	if _, err := g.SignalProcess(999, 1, 9); !errors.Is(err, impl.ErrProcessNotFound) {
		t.Fatalf("unknown process signal error = %v, want ErrProcessNotFound", err)
	}
}

func TestWaitResolvesOnExit(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	mustSpawn(t, g, 100)
	handle := mustPidHandle(t, g, 100)
	receipt, err := g.Wait(handle.HandleID)
	if err != nil || receipt.Exited || receipt.ReceiptID == 0 {
		t.Fatalf("wait receipt = %+v/%v, want unresolved receipt", receipt, err)
	}
	if stats := g.Stats(); stats.Waiters != 1 {
		t.Fatalf("waiters = %d, want 1", stats.Waiters)
	}
	if err := g.Exit(100, 7); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	if stats := g.Stats(); stats.Waiters != 0 {
		t.Fatalf("waiters after exit = %d, want 0", stats.Waiters)
	}
	polled, ok := g.PollWait(receipt.ReceiptID)
	if !ok || !polled.Exited || polled.ExitCode != 7 {
		t.Fatalf("polled receipt = %+v/%v, want exit code 7", polled, ok)
	}
	if _, ok := g.PollWait(receipt.ReceiptID); ok {
		t.Fatal("resolved receipt polled twice")
	}
}

func TestWaitBudgetCapsPendingReceipts(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{MaxWaiters: 1})
	mustSpawn(t, g, 100)
	handle := mustPidHandle(t, g, 100)
	first, err := g.Wait(handle.HandleID)
	if err != nil {
		t.Fatalf("first Wait failed: %v", err)
	}
	if _, err := g.Wait(handle.HandleID); !errors.Is(err, impl.ErrWaiterBudget) {
		t.Fatalf("waiter budget error = %v, want ErrWaiterBudget", err)
	}
	if err := g.CancelWait(first.ReceiptID); err != nil {
		t.Fatalf("CancelWait failed: %v", err)
	}
	if _, err := g.Wait(handle.HandleID); err != nil {
		t.Fatalf("Wait after cancel failed: %v", err)
	}
}

func TestCancelWaitValidates(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	if err := g.CancelWait(999); !errors.Is(err, impl.ErrReceiptNotFound) {
		t.Fatalf("unknown cancel error = %v, want ErrReceiptNotFound", err)
	}
	mustSpawn(t, g, 100)
	handle := mustPidHandle(t, g, 100)
	receipt, err := g.Wait(handle.HandleID)
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if err := g.CancelWait(receipt.ReceiptID); err != nil {
		t.Fatalf("CancelWait failed: %v", err)
	}
	if _, ok := g.PollWait(receipt.ReceiptID); ok {
		t.Fatal("cancelled receipt still pollable")
	}
	if err := g.CancelWait(receipt.ReceiptID); !errors.Is(err, impl.ErrReceiptNotFound) {
		t.Fatalf("second cancel error = %v, want ErrReceiptNotFound", err)
	}
}

func TestPIDReuseKeepsOldHandleInvalid(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	first := mustSpawn(t, g, 100)
	oldHandle := mustPidHandle(t, g, 100)
	if err := g.Exit(100, 2); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	second := mustSpawn(t, g, 100)
	if second.StartGeneration <= first.StartGeneration {
		t.Fatalf("reused generation = %d, want above %d", second.StartGeneration, first.StartGeneration)
	}
	result, err := g.Signal(oldHandle.HandleID, 9)
	if !errors.Is(err, impl.ErrProcessExited) {
		t.Fatalf("old handle signal error = %v, want ErrProcessExited", err)
	}
	if result.Delivered || !result.Exited {
		t.Fatalf("old handle signal = %+v, want undelivered and exited", result)
	}
	newHandle := mustPidHandle(t, g, 100)
	if _, err := g.Signal(newHandle.HandleID, 9); err != nil {
		t.Fatalf("new handle signal failed: %v", err)
	}
	if stats := g.Stats(); stats.Signals != 1 || stats.DeniedOps != 1 {
		t.Fatalf("stats = %+v, want one signal and one denial", stats)
	}
}

func TestConcurrentSignalAndExitIsAtomic(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	mustSpawn(t, g, 100)
	handle := mustPidHandle(t, g, 100)
	const workers = 32
	start := make(chan struct{})
	results := make(chan error, workers)
	exitResult := make(chan error, 1)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			_, err := g.Signal(handle.HandleID, 9)
			results <- err
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		exitResult <- g.Exit(100, 6)
	}()
	close(start)
	wg.Wait()
	close(results)
	close(exitResult)
	if err := <-exitResult; err != nil {
		t.Fatalf("concurrent Exit failed: %v", err)
	}
	delivered := 0
	exited := 0
	for err := range results {
		switch {
		case err == nil:
			delivered++
		case errors.Is(err, impl.ErrProcessExited):
			exited++
		default:
			t.Fatalf("unexpected signal error = %v", err)
		}
	}
	if delivered+exited != workers {
		t.Fatalf("delivered+exited = %d, want %d", delivered+exited, workers)
	}
	stats := g.Stats()
	if stats.Signals != delivered || stats.DeniedOps != exited {
		t.Fatalf("stats = %+v, want %d signals and %d denials", stats, delivered, exited)
	}
	status, ok := g.ProcessStatus(100)
	if !ok || !status.Exited || status.ExitCode != 6 {
		t.Fatalf("process after concurrent exit = %+v/%v, want exit code 6", status, ok)
	}
}

func TestSnapshotRestorePreservesHandlesAndGenerations(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	first := mustSpawn(t, g, 100)
	handle := mustPidHandle(t, g, 100)
	copied := mustPidDup(t, g, handle.HandleID)
	second := mustSpawn(t, g, 200)
	receipt, err := g.Wait(handle.HandleID)
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if err := g.Exit(100, 5); err != nil {
		t.Fatalf("Exit failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPidGuard(impl.PidfdConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	exited, ok := restored.ProcessStatus(100)
	if !ok || !exited.Exited || exited.ExitCode != 5 || exited.StartGeneration != first.StartGeneration {
		t.Fatalf("restored exited process = %+v/%v, want generation %d and exit code 5", exited, ok, first.StartGeneration)
	}
	running, ok := restored.ProcessStatus(200)
	if !ok || running.Exited || running.StartGeneration != second.StartGeneration {
		t.Fatalf("restored running process = %+v/%v, want generation %d", running, ok, second.StartGeneration)
	}
	for _, id := range []uint64{handle.HandleID, copied.HandleID} {
		status, ok := restored.HandleStatus(id)
		if !ok || status.Active || !status.Exited || status.Copies != 2 {
			t.Fatalf("restored handle %d = %+v/%v, want exited with two copies", id, status, ok)
		}
	}
	polled, ok := restored.PollWait(receipt.ReceiptID)
	if !ok || !polled.Exited || polled.ExitCode != 5 {
		t.Fatalf("restored receipt = %+v/%v, want exit code 5", polled, ok)
	}
	next := mustSpawn(t, restored, 100)
	if next.StartGeneration <= second.StartGeneration {
		t.Fatalf("generation after restore = %d, want above %d", next.StartGeneration, second.StartGeneration)
	}
	nextHandle := mustPidHandle(t, restored, 100)
	if _, err := restored.Signal(nextHandle.HandleID, 9); err != nil {
		t.Fatalf("signal on new generation failed: %v", err)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	g := newPidGuard(impl.PidfdConfig{})
	mustSpawn(t, g, 100)
	handle := mustPidHandle(t, g, 100)
	mustPidDup(t, g, handle.HandleID)
	before := g.Stats()
	if err := g.Restore([]byte("not-a-pidfd")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	status, ok := g.HandleStatus(handle.HandleID)
	if !ok || !status.Active || status.Copies != 2 {
		t.Fatalf("handle after bad restore = %+v/%v, want active with two copies", status, ok)
	}
}
