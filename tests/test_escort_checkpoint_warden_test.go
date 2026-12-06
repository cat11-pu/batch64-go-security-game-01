package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-game-dev-06"
)

func escortTestCheckpoints() []impl.Checkpoint {
	return []impl.Checkpoint{
		{ID: "cp1", Position: impl.Position{X: 2, Y: 0}},
		{ID: "cp2", Position: impl.Position{X: 4, Y: 0}},
		{ID: "cp3", Position: impl.Position{X: 6, Y: 0}},
	}
}

func newEscortWarden() *impl.EscortCheckpointWarden {
	return impl.NewEscortCheckpointWarden(impl.EscortConfig{
		StrayRadius:      2,
		WaitFrameBudget:  3,
		MaxCheckpoints:   4,
		ObjectMaxHP:      30,
		CheckpointRadius: 1,
	})
}

func mustStartEscort(t *testing.T, w *impl.EscortCheckpointWarden) {
	t.Helper()
	if err := w.StartEscort("escort-1", impl.Position{}, escortTestCheckpoints()); err != nil {
		t.Fatalf("StartEscort failed: %v", err)
	}
}

func mustPlaceObject(t *testing.T, w *impl.EscortCheckpointWarden, pos impl.Position) {
	t.Helper()
	if err := w.PlaceObject(pos); err != nil {
		t.Fatalf("PlaceObject(%+v) failed: %v", pos, err)
	}
}

func TestStartEscortValidatesSetup(t *testing.T) {
	w := newEscortWarden()
	if err := w.StartEscort("escort-1", impl.Position{}, nil); !errors.Is(err, impl.ErrInvalidSetup) {
		t.Fatalf("empty checkpoint list error = %v, want ErrInvalidSetup", err)
	}
	if err := w.StartEscort("", impl.Position{}, escortTestCheckpoints()); !errors.Is(err, impl.ErrInvalidSetup) {
		t.Fatalf("blank escort id error = %v, want ErrInvalidSetup", err)
	}
	duplicate := []impl.Checkpoint{{ID: "cp1"}, {ID: "cp1"}}
	if err := w.StartEscort("escort-1", impl.Position{}, duplicate); !errors.Is(err, impl.ErrInvalidSetup) {
		t.Fatalf("duplicate checkpoint error = %v, want ErrInvalidSetup", err)
	}
	blank := []impl.Checkpoint{{ID: "cp1"}, {ID: ""}}
	if err := w.StartEscort("escort-1", impl.Position{}, blank); !errors.Is(err, impl.ErrInvalidSetup) {
		t.Fatalf("blank checkpoint id error = %v, want ErrInvalidSetup", err)
	}
	tooMany := []impl.Checkpoint{
		{ID: "cp1"}, {ID: "cp2"}, {ID: "cp3"}, {ID: "cp4"}, {ID: "cp5"},
	}
	if err := w.StartEscort("escort-1", impl.Position{}, tooMany); !errors.Is(err, impl.ErrInvalidSetup) {
		t.Fatalf("over-budget checkpoint error = %v, want ErrInvalidSetup", err)
	}
	mustStartEscort(t, w)
	if err := w.StartEscort("escort-2", impl.Position{}, escortTestCheckpoints()); !errors.Is(err, impl.ErrEscortActive) {
		t.Fatalf("second start error = %v, want ErrEscortActive", err)
	}
}

func TestStartEscortInitialStatus(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	status := w.Status()
	if status.EscortID != "escort-1" || status.State != impl.EscortFollowing {
		t.Fatalf("status = %+v, want escort-1 following", status)
	}
	if status.Frame != 0 || status.Progress != 0 || status.CheckpointCount != 3 {
		t.Fatalf("status counters = %+v, want frame 0, progress 0, three checkpoints", status)
	}
	if status.NextCheckpointID != "cp1" || status.ObjectHP != 30 {
		t.Fatalf("status next/hp = %+v, want cp1 and 30 hp", status)
	}
	if status.ObjectPosition != (impl.Position{}) || status.WaitFrames != 0 || status.FailureReason != "" {
		t.Fatalf("status position/wait = %+v, want start position and no wait", status)
	}
	if w.Frame() != 0 {
		t.Fatalf("Frame = %d, want 0", w.Frame())
	}
	next, ok := w.PendingCheckpoint()
	if !ok || next.ID != "cp1" || next.Position != (impl.Position{X: 2, Y: 0}) {
		t.Fatalf("PendingCheckpoint = %+v/%v, want cp1 at (2,0)", next, ok)
	}
}

func TestActivationRequiresObjectNearCheckpoint(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	start := impl.Position{}
	_, err := w.AdvanceFrame(impl.FrameInput{Player: start, Activate: "cp1"})
	if !errors.Is(err, impl.ErrOutsideCheckpoint) {
		t.Fatalf("far activation error = %v, want ErrOutsideCheckpoint", err)
	}
	status := w.Status()
	if status.Progress != 0 || status.ObjectPosition != start {
		t.Fatalf("status after far activation = %+v, want progress 0 and object at start", status)
	}
	_, err = w.AdvanceFrame(impl.FrameInput{Player: start, Activate: "cp9"})
	if !errors.Is(err, impl.ErrCheckpointOutOfOrder) {
		t.Fatalf("unknown checkpoint error = %v, want ErrCheckpointOutOfOrder", err)
	}
}

func TestCheckpointOrderEnforced(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp2 := impl.Position{X: 4, Y: 0}
	mustPlaceObject(t, w, cp2)
	_, err := w.AdvanceFrame(impl.FrameInput{Player: cp2, Activate: "cp2"})
	if !errors.Is(err, impl.ErrCheckpointOutOfOrder) {
		t.Fatalf("skip activation error = %v, want ErrCheckpointOutOfOrder", err)
	}
	if status := w.Status(); status.Progress != 0 || status.NextCheckpointID != "cp1" {
		t.Fatalf("status after skip = %+v, want progress 0 and next cp1", status)
	}
}

func TestActivateInOrderAdvancesProgress(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp1 := impl.Position{X: 2, Y: 0}
	mustPlaceObject(t, w, cp1)
	status, err := w.AdvanceFrame(impl.FrameInput{Player: cp1, Activate: "cp1"})
	if err != nil {
		t.Fatalf("first activation failed: %v", err)
	}
	if status.Progress != 1 || status.ObjectPosition != cp1 || status.NextCheckpointID != "cp2" {
		t.Fatalf("status after first activation = %+v, want progress 1 at cp1 with next cp2", status)
	}
	cp2 := impl.Position{X: 4, Y: 0}
	mustPlaceObject(t, w, cp2)
	status, err = w.AdvanceFrame(impl.FrameInput{Player: cp2, Activate: "cp2"})
	if err != nil {
		t.Fatalf("second activation failed: %v", err)
	}
	if status.Progress != 2 || status.ObjectPosition != cp2 || status.NextCheckpointID != "cp3" {
		t.Fatalf("status after second activation = %+v, want progress 2 at cp2 with next cp3", status)
	}
	if status.Frame != 2 {
		t.Fatalf("frame = %d, want 2", status.Frame)
	}
}

func TestCompleteAfterFinalCheckpoint(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	positions := []impl.Position{{X: 2, Y: 0}, {X: 4, Y: 0}, {X: 6, Y: 0}}
	ids := []string{"cp1", "cp2", "cp3"}
	for i, pos := range positions {
		mustPlaceObject(t, w, pos)
		if _, err := w.AdvanceFrame(impl.FrameInput{Player: pos, Activate: ids[i]}); err != nil {
			t.Fatalf("activation %d failed: %v", i, err)
		}
	}
	status := w.Status()
	if status.State != impl.EscortCompleted || status.Progress != 3 || status.NextCheckpointID != "" {
		t.Fatalf("final status = %+v, want completed with progress 3", status)
	}
	if _, ok := w.PendingCheckpoint(); ok {
		t.Fatal("PendingCheckpoint still reports a checkpoint after completion")
	}
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: positions[2]}); !errors.Is(err, impl.ErrEscortFinished) {
		t.Fatalf("frame after completion error = %v, want ErrEscortFinished", err)
	}
	if err := w.StartEscort("escort-2", impl.Position{}, escortTestCheckpoints()); err != nil {
		t.Fatalf("restart after completion failed: %v", err)
	}
	if status := w.Status(); status.State != impl.EscortFollowing || status.Progress != 0 || status.Frame != 0 {
		t.Fatalf("status after restart = %+v, want a fresh following run", status)
	}
}

func TestStrayBeyondRadiusEntersWaiting(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp1 := impl.Position{X: 2, Y: 0}
	mustPlaceObject(t, w, cp1)
	status, err := w.AdvanceFrame(impl.FrameInput{Player: impl.Position{X: 0, Y: 10}})
	if err != nil {
		t.Fatalf("stray frame failed: %v", err)
	}
	if status.State != impl.EscortWaiting || status.WaitFrames != 1 {
		t.Fatalf("status = %+v, want waiting with one frame", status)
	}
	if status.ObjectPosition != cp1 || status.Progress != 0 {
		t.Fatalf("status = %+v, want object held at cp1 with progress 0", status)
	}
}

func TestWaitingBlocksActivation(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp1 := impl.Position{X: 2, Y: 0}
	mustPlaceObject(t, w, cp1)
	far := impl.Position{X: 0, Y: 10}
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: far}); err != nil {
		t.Fatalf("first stray frame failed: %v", err)
	}
	_, err := w.AdvanceFrame(impl.FrameInput{Player: far, Activate: "cp1"})
	if !errors.Is(err, impl.ErrEscortStrayed) {
		t.Fatalf("activation while strayed error = %v, want ErrEscortStrayed", err)
	}
	status := w.Status()
	if status.Progress != 0 || status.State != impl.EscortWaiting || status.WaitFrames != 2 {
		t.Fatalf("status after blocked activation = %+v, want progress 0 and two wait frames", status)
	}
}

func TestReturnWithinRadiusResetsWait(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp1 := impl.Position{X: 2, Y: 0}
	mustPlaceObject(t, w, cp1)
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: impl.Position{X: 0, Y: 10}}); err != nil {
		t.Fatalf("first stray frame failed: %v", err)
	}
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: impl.Position{X: 0, Y: 10}}); err != nil {
		t.Fatalf("second stray frame failed: %v", err)
	}
	status, err := w.AdvanceFrame(impl.FrameInput{Player: cp1})
	if err != nil {
		t.Fatalf("return frame failed: %v", err)
	}
	if status.State != impl.EscortFollowing || status.WaitFrames != 0 {
		t.Fatalf("status after return = %+v, want following with zero wait frames", status)
	}
}

func TestWaitBudgetExceededFailsEscort(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp1 := impl.Position{X: 2, Y: 0}
	mustPlaceObject(t, w, cp1)
	far := impl.Position{X: 0, Y: 10}
	for i := 0; i < 3; i++ {
		status, err := w.AdvanceFrame(impl.FrameInput{Player: far})
		if err != nil {
			t.Fatalf("stray frame %d failed: %v", i, err)
		}
		if status.State != impl.EscortWaiting {
			t.Fatalf("stray frame %d state = %q, want waiting", i, status.State)
		}
	}
	status, err := w.AdvanceFrame(impl.FrameInput{Player: far})
	if err != nil {
		t.Fatalf("over-budget frame failed: %v", err)
	}
	if status.State != impl.EscortFailed || status.FailureReason != "strayed" {
		t.Fatalf("status = %+v, want failed with reason strayed", status)
	}
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: far}); !errors.Is(err, impl.ErrEscortFinished) {
		t.Fatalf("frame after failure error = %v, want ErrEscortFinished", err)
	}
}

func TestDamageReducesHP(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp1 := impl.Position{X: 2, Y: 0}
	mustPlaceObject(t, w, cp1)
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: cp1, Damage: -1}); !errors.Is(err, impl.ErrInvalidDamage) {
		t.Fatalf("negative damage error = %v, want ErrInvalidDamage", err)
	}
	status := w.Status()
	if status.ObjectHP != 30 || status.Frame != 0 {
		t.Fatalf("status after rejected damage = %+v, want 30 hp and frame 0", status)
	}
	status, err := w.AdvanceFrame(impl.FrameInput{Player: cp1, Damage: 5})
	if err != nil {
		t.Fatalf("damage frame failed: %v", err)
	}
	if status.ObjectHP != 25 {
		t.Fatalf("hp after damage = %d, want 25", status.ObjectHP)
	}
	status, err = w.AdvanceFrame(impl.FrameInput{Player: cp1})
	if err != nil {
		t.Fatalf("idle frame failed: %v", err)
	}
	if status.ObjectHP != 25 || status.Frame != 2 {
		t.Fatalf("status after idle frame = %+v, want 25 hp and frame 2", status)
	}
}

func TestDefeatRollsBackToPreviousCheckpoint(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp1 := impl.Position{X: 2, Y: 0}
	cp2 := impl.Position{X: 4, Y: 0}
	mustPlaceObject(t, w, cp1)
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: cp1, Activate: "cp1"}); err != nil {
		t.Fatalf("first activation failed: %v", err)
	}
	mustPlaceObject(t, w, cp2)
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: cp2, Activate: "cp2"}); err != nil {
		t.Fatalf("second activation failed: %v", err)
	}
	status, err := w.AdvanceFrame(impl.FrameInput{Player: cp2, Damage: 100})
	if err != nil {
		t.Fatalf("lethal frame failed: %v", err)
	}
	if status.State != impl.EscortFailed || status.ObjectHP != 0 || status.FailureReason != "defeated" {
		t.Fatalf("status = %+v, want failed, zero hp, reason defeated", status)
	}
	if status.Progress != 1 || status.ObjectPosition != cp1 {
		t.Fatalf("rollback status = %+v, want progress 1 at cp1", status)
	}
}

func TestPlaceObjectRejectedWhenStrayed(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp1 := impl.Position{X: 2, Y: 0}
	mustPlaceObject(t, w, cp1)
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: impl.Position{X: 0, Y: 10}}); err != nil {
		t.Fatalf("stray frame failed: %v", err)
	}
	if err := w.PlaceObject(impl.Position{}); !errors.Is(err, impl.ErrEscortStrayed) {
		t.Fatalf("place while strayed error = %v, want ErrEscortStrayed", err)
	}
	if status := w.Status(); status.ObjectPosition != cp1 {
		t.Fatalf("object position = %+v, want the held checkpoint %+v", status.ObjectPosition, cp1)
	}
}

func TestSnapshotRestorePreservesEscort(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp1 := impl.Position{X: 2, Y: 0}
	mustPlaceObject(t, w, cp1)
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: cp1, Activate: "cp1"}); err != nil {
		t.Fatalf("activation failed: %v", err)
	}
	if _, err := w.AdvanceFrame(impl.FrameInput{Player: cp1, Damage: 5}); err != nil {
		t.Fatalf("damage frame failed: %v", err)
	}
	before := w.Status()
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newEscortWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Status() != before {
		t.Fatalf("restored status = %+v, want %+v", restored.Status(), before)
	}
	cp2 := impl.Position{X: 4, Y: 0}
	mustPlaceObject(t, restored, cp2)
	status, err := restored.AdvanceFrame(impl.FrameInput{Player: cp2, Activate: "cp2"})
	if err != nil {
		t.Fatalf("activation after restore failed: %v", err)
	}
	if status.Progress != 2 || status.Frame != 3 {
		t.Fatalf("status after restore = %+v, want progress 2 at frame 3", status)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	w := newEscortWarden()
	mustStartEscort(t, w)
	cp1 := impl.Position{X: 2, Y: 0}
	mustPlaceObject(t, w, cp1)
	before := w.Status()
	if err := w.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := w.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if w.Status() != before {
		t.Fatalf("status after bad restore = %+v, want %+v", w.Status(), before)
	}
}
