package task

import (
	"errors"
	"reflect"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-sys-02"
)

func newAslrGuard(maxContexts, maxExecutions int) *impl.AslrDisableGuard {
	return impl.NewAslrDisableGuard(impl.AslrConfig{
		MaxContexts:   maxContexts,
		MaxExecutions: maxExecutions,
	})
}

func mustContext(t *testing.T, g *impl.AslrDisableGuard, contextID string) impl.ContextStatus {
	t.Helper()
	status, ok := g.Status(contextID)
	if !ok {
		t.Fatalf("Status(%q) missing", contextID)
	}
	return status
}

func TestRequestDisableRequiresPrivilege(t *testing.T) {
	g := newAslrGuard(4, 4)
	if err := g.RequestDisable("root", false); !errors.Is(err, impl.ErrNotPrivileged) {
		t.Fatalf("ordinary disable error = %v, want ErrNotPrivileged", err)
	}
	status := mustContext(t, g, "root")
	if !status.Randomized || status.Generation != 1 {
		t.Fatalf("root status after rejected disable = %+v, want enabled generation 1", status)
	}
}

func TestSpawnValidatesAndRejectsDuplicates(t *testing.T) {
	g := newAslrGuard(4, 4)
	if err := g.Spawn("root", "child-1"); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if err := g.Spawn("root", "child-1"); !errors.Is(err, impl.ErrContextExists) {
		t.Fatalf("duplicate spawn error = %v, want ErrContextExists", err)
	}
	if err := g.Spawn("ghost", "child-2"); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("unknown parent error = %v, want ErrContextNotFound", err)
	}
	if err := g.Spawn("", "child-3"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank parent error = %v, want ErrInvalidRequest", err)
	}
	if err := g.Spawn("root", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank child error = %v, want ErrInvalidRequest", err)
	}
}

func TestContextBudgetCapsSpawns(t *testing.T) {
	g := newAslrGuard(2, 4)
	if err := g.Spawn("root", "child-1"); err != nil {
		t.Fatalf("first spawn failed: %v", err)
	}
	if err := g.Spawn("root", "child-2"); !errors.Is(err, impl.ErrContextBudget) {
		t.Fatalf("second spawn error = %v, want ErrContextBudget", err)
	}
	if _, ok := g.Status("child-1"); !ok {
		t.Fatal("rejected spawn removed the existing child")
	}
	if _, ok := g.Status("child-2"); ok {
		t.Fatal("rejected spawn created a context")
	}
}

func TestPrivilegedDisableAdvancesGeneration(t *testing.T) {
	g := newAslrGuard(4, 4)
	if err := g.RequestDisable(" ", true); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank context error = %v, want ErrInvalidRequest", err)
	}
	if err := g.RequestDisable("ghost", true); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("unknown context error = %v, want ErrContextNotFound", err)
	}
	if err := g.RequestDisable("root", true); err != nil {
		t.Fatalf("privileged disable failed: %v", err)
	}
	status := mustContext(t, g, "root")
	if status.Randomized || status.Generation != 2 {
		t.Fatalf("status after disable = %+v, want disabled generation 2", status)
	}
	if err := g.RequestDisable("root", true); !errors.Is(err, impl.ErrAlreadyDisabled) {
		t.Fatalf("second disable error = %v, want ErrAlreadyDisabled", err)
	}
}

func TestEnableIsIdempotentWhenAlreadyEnabled(t *testing.T) {
	g := newAslrGuard(4, 4)
	if err := g.Enable("root"); err != nil {
		t.Fatalf("enable on enabled context failed: %v", err)
	}
	if status := mustContext(t, g, "root"); status.Generation != 1 {
		t.Fatalf("generation after no-op enable = %d, want 1", status.Generation)
	}
	if err := g.RequestDisable("root", true); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if err := g.Enable("root"); err != nil {
		t.Fatalf("re-enable failed: %v", err)
	}
	status := mustContext(t, g, "root")
	if !status.Randomized || status.Generation != 3 {
		t.Fatalf("status after re-enable = %+v, want enabled generation 3", status)
	}
	if err := g.Enable("root"); err != nil {
		t.Fatalf("second no-op enable failed: %v", err)
	}
	if status := mustContext(t, g, "root"); status.Generation != 3 {
		t.Fatalf("generation after second no-op enable = %d, want 3", status.Generation)
	}
}

func TestSpawnInheritsDisabledFlag(t *testing.T) {
	g := newAslrGuard(4, 4)
	if err := g.RequestDisable("root", true); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if err := g.Spawn("root", "child-1"); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	status := mustContext(t, g, "child-1")
	if status.Randomized || status.Generation != 2 {
		t.Fatalf("child status = %+v, want inherited disabled generation 2", status)
	}
}

func TestExecuteNormalProgramPreservesDisabledFlag(t *testing.T) {
	g := newAslrGuard(4, 8)
	if err := g.RequestDisable("root", true); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	result, err := g.Execute("root", impl.ProgramSpec{Name: "tool"})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if result.Randomized || result.Generation != 2 || result.Forced {
		t.Fatalf("execution result = %+v, want disabled generation 2 without forced restore", result)
	}
	status := mustContext(t, g, "root")
	if status.Executions != 1 {
		t.Fatalf("executions = %d, want 1", status.Executions)
	}
}

func TestExecuteSetuidRestoresRandomization(t *testing.T) {
	g := newAslrGuard(4, 8)
	if err := g.RequestDisable("root", true); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	result, err := g.Execute("root", impl.ProgramSpec{Name: "su", Setuid: true})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !result.Randomized || result.Generation != 3 || !result.Forced {
		t.Fatalf("execution result = %+v, want forced restore to generation 3", result)
	}
	if stats := g.Stats(); stats.ForcedRestores != 1 {
		t.Fatalf("forced restores = %d, want 1", stats.ForcedRestores)
	}
}

func TestExecuteFileCapabilityRestoresRandomization(t *testing.T) {
	g := newAslrGuard(4, 8)
	if err := g.RequestDisable("root", true); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	result, err := g.Execute("root", impl.ProgramSpec{Name: "cap-tool", FileCap: true})
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if !result.Randomized || !result.Forced || result.Generation != 3 {
		t.Fatalf("execution result = %+v, want forced restore to generation 3", result)
	}
}

func TestExecuteRejectsBadInputAndUnknownContext(t *testing.T) {
	g := newAslrGuard(4, 8)
	if _, err := g.Execute("root", impl.ProgramSpec{Name: " "}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank program error = %v, want ErrInvalidRequest", err)
	}
	if _, err := g.Execute("ghost", impl.ProgramSpec{Name: "tool"}); !errors.Is(err, impl.ErrContextNotFound) {
		t.Fatalf("unknown context error = %v, want ErrContextNotFound", err)
	}
	if status := mustContext(t, g, "root"); status.Executions != 0 {
		t.Fatalf("executions after rejected calls = %d, want 0", status.Executions)
	}
}

func TestExecutionBudgetRejectsExtraRecords(t *testing.T) {
	g := newAslrGuard(4, 1)
	if _, err := g.Execute("root", impl.ProgramSpec{Name: "first"}); err != nil {
		t.Fatalf("first execution failed: %v", err)
	}
	if _, err := g.Execute("root", impl.ProgramSpec{Name: "second"}); !errors.Is(err, impl.ErrExecBudget) {
		t.Fatalf("second execution error = %v, want ErrExecBudget", err)
	}
	if stats := g.Stats(); stats.Executions != 1 {
		t.Fatalf("executions = %d, want 1", stats.Executions)
	}
}

func TestStatsCountsContextsAndForcedRestores(t *testing.T) {
	g := newAslrGuard(4, 8)
	if err := g.Spawn("root", "child-1"); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if err := g.RequestDisable("root", true); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if _, err := g.Execute("root", impl.ProgramSpec{Name: "tool"}); err != nil {
		t.Fatalf("normal execution failed: %v", err)
	}
	if _, err := g.Execute("child-1", impl.ProgramSpec{Name: "setgid-tool", Setgid: true}); err != nil {
		t.Fatalf("setgid execution failed: %v", err)
	}
	stats := g.Stats()
	want := impl.AslrStats{Contexts: 2, Disabled: 1, Executions: 2, ForcedRestores: 1, Generation: 2}
	if stats != want {
		t.Fatalf("stats = %+v, want %+v", stats, want)
	}
}

func TestSnapshotRestorePreservesContexts(t *testing.T) {
	g := newAslrGuard(4, 8)
	if err := g.Spawn("root", "child-1"); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if _, err := g.Execute("root", impl.ProgramSpec{Name: "tool"}); err != nil {
		t.Fatalf("root execution failed: %v", err)
	}
	if _, err := g.Execute("child-1", impl.ProgramSpec{Name: "cap-tool", FileCap: true}); err != nil {
		t.Fatalf("child execution failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newAslrGuard(4, 8)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if !reflect.DeepEqual(restored.Contexts(), g.Contexts()) {
		t.Fatalf("restored contexts = %+v, want %+v", restored.Contexts(), g.Contexts())
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if _, ok := restored.Status("root"); !ok {
		t.Fatal("restored guard lost the root context")
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	g := newAslrGuard(4, 8)
	if err := g.Spawn("root", "child-1"); err != nil {
		t.Fatalf("Spawn failed: %v", err)
	}
	if err := g.RequestDisable("root", true); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("garbage restore error = %v, want ErrBadSnapshot", err)
	}
	status := mustContext(t, g, "root")
	if status.Randomized || status.Generation != 2 {
		t.Fatalf("root status after bad restore = %+v, want disabled generation 2", status)
	}
	if _, ok := g.Status("child-1"); !ok {
		t.Fatal("bad restore dropped the child context")
	}
}

func TestConcurrentDisableAndExecute(t *testing.T) {
	g := newAslrGuard(4, 128)
	if err := g.RequestDisable("root", true); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if index%2 == 0 {
				if err := g.RequestDisable("root", true); err != nil && !errors.Is(err, impl.ErrAlreadyDisabled) {
					errs <- err
				}
				return
			}
			if _, err := g.Execute("root", impl.ProgramSpec{Name: "worker", Setgid: true}); err != nil {
				errs <- err
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent call error = %v, want nil or ErrAlreadyDisabled", err)
	}
	if _, err := g.Execute("root", impl.ProgramSpec{Name: "final", Setgid: true}); err != nil {
		t.Fatalf("final execution failed: %v", err)
	}
	if status := mustContext(t, g, "root"); !status.Randomized {
		t.Fatalf("root status after final privileged execution = %+v, want randomization enabled", status)
	}
	if stats := g.Stats(); stats.ForcedRestores < 1 {
		t.Fatalf("forced restores = %d, want at least 1", stats.ForcedRestores)
	}
}
