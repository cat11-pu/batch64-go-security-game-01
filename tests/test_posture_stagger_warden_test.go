package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-game-dev-01"
)

func postureConfig() impl.PostureConfig {
	return impl.PostureConfig{
		BaseThreshold:   30,
		ThresholdStep:   10,
		ThresholdCap:    45,
		DecayStep:       3,
		DecayIdleFrames: 3,
		StaggerWindow:   3,
		ImmunityFrames:  5,
		MaxHitsPerFrame: 4,
		Weights: map[string]int{
			"light": 8,
			"heavy": 16,
			"blunt": 22,
		},
	}
}

func newWarden() *impl.PostureStaggerWarden {
	return impl.NewPostureStaggerWarden(postureConfig())
}

func mustRegister(t *testing.T, w *impl.PostureStaggerWarden, targetID string, health int) {
	t.Helper()
	if err := w.RegisterTarget(targetID, health); err != nil {
		t.Fatalf("RegisterTarget(%q, %d) failed: %v", targetID, health, err)
	}
}

func mustFrame(t *testing.T, w *impl.PostureStaggerWarden, targetID string, hits []impl.HitInput) impl.FrameReport {
	t.Helper()
	report, err := w.ApplyFrame(targetID, hits)
	if err != nil {
		t.Fatalf("ApplyFrame(%q) failed: %v", targetID, err)
	}
	return report
}

func lightHits(count int) []impl.HitInput {
	hits := make([]impl.HitInput, 0, count)
	for i := 0; i < count; i++ {
		hits = append(hits, impl.HitInput{Seq: i + 1, Kind: "light", Damage: 10})
	}
	return hits
}

func TestRegisterTargetValidatesAndRejectsDuplicates(t *testing.T) {
	w := newWarden()
	if err := w.RegisterTarget(" ", 100); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank target error = %v, want ErrInvalidRequest", err)
	}
	if err := w.RegisterTarget("target-a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero health error = %v, want ErrInvalidRequest", err)
	}
	mustRegister(t, w, "target-a", 100)
	if err := w.RegisterTarget("target-a", 100); !errors.Is(err, impl.ErrTargetExists) {
		t.Fatalf("duplicate target error = %v, want ErrTargetExists", err)
	}
	if _, err := w.ApplyFrame("target-missing", lightHits(1)); !errors.Is(err, impl.ErrTargetNotFound) {
		t.Fatalf("unknown target frame error = %v, want ErrTargetNotFound", err)
	}
	if _, ok := w.State("target-missing"); ok {
		t.Fatal("State reported an unregistered target")
	}
}

func TestConfigAndStatsTrackRegisteredTargets(t *testing.T) {
	w := newWarden()
	if w.Config().BaseThreshold != 30 || w.Config().StaggerWindow != 3 {
		t.Fatalf("Config = %+v, want base threshold 30 and window 3", w.Config())
	}
	mustRegister(t, w, "target-a", 100)
	mustRegister(t, w, "target-b", 100)
	ids := w.TargetIDs()
	if len(ids) != 2 || ids[0] != "target-a" || ids[1] != "target-b" {
		t.Fatalf("TargetIDs = %v, want [target-a target-b]", ids)
	}
	if stats := w.Stats(); stats.Targets != 2 || stats.StaggerWindows != 0 || stats.Executions != 0 {
		t.Fatalf("Stats = %+v, want two targets and no windows", stats)
	}
}

func TestFirstHitAccumulatesPostureAndDamagesHealth(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	report := mustFrame(t, w, "target-a", []impl.HitInput{{Seq: 1, Kind: "light", Damage: 10}})
	if len(report.Hits) != 1 {
		t.Fatalf("hit reports = %d, want 1", len(report.Hits))
	}
	if report.Hits[0].PostureGain != 8 {
		t.Fatalf("posture gain = %d, want 8", report.Hits[0].PostureGain)
	}
	if report.Posture != 8 || report.Threshold != 30 || report.Health != 90 {
		t.Fatalf("report = %+v, want posture 8, threshold 30, health 90", report)
	}
	state, ok := w.State("target-a")
	if !ok || state.Posture != 8 || state.Health != 90 || state.StaggerCount != 0 {
		t.Fatalf("state = %+v/%v, want steady posture 8 and health 90", state, ok)
	}
}

func TestHitKindWeightsDiffer(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-heavy", 100)
	mustRegister(t, w, "target-light", 100)
	heavy := mustFrame(t, w, "target-heavy", []impl.HitInput{{Seq: 1, Kind: "heavy", Damage: 10}})
	light := mustFrame(t, w, "target-light", []impl.HitInput{{Seq: 1, Kind: "light", Damage: 10}})
	if heavy.Posture != 16 || light.Posture != 8 {
		t.Fatalf("heavy posture = %d, light posture = %d, want 16 and 8", heavy.Posture, light.Posture)
	}
	if heavy.Health != 90 || light.Health != 90 {
		t.Fatalf("health = %d/%d, want 90/90", heavy.Health, light.Health)
	}
}

func TestCrossingThresholdEntersWindowOnce(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	report := mustFrame(t, w, "target-a", lightHits(4))
	if !report.Hits[3].Entered {
		t.Fatal("the fourth segment did not report entering the stagger window")
	}
	if report.Posture != 30 || report.Threshold != 30 || report.StaggerCount != 1 {
		t.Fatalf("report = %+v, want posture fixed at 30 and one window", report)
	}
	if report.Health != 60 {
		t.Fatalf("health = %d, want 60", report.Health)
	}
	second := mustFrame(t, w, "target-a", []impl.HitInput{{Seq: 1, Kind: "light", Damage: 5}})
	if second.StaggerCount != 1 || second.Posture != 30 {
		t.Fatalf("second frame = %+v, want the same single window and posture 30", second)
	}
	if second.Health != 55 {
		t.Fatalf("second frame health = %d, want 55", second.Health)
	}
}

func TestWindowHitDoesNotAccumulatePosture(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	mustFrame(t, w, "target-a", lightHits(4))
	before, ok := w.State("target-a")
	if !ok || !before.InWindow || before.Posture != 30 {
		t.Fatalf("state before window hit = %+v/%v, want an open window at posture 30", before, ok)
	}
	report := mustFrame(t, w, "target-a", []impl.HitInput{{Seq: 1, Kind: "blunt", Damage: 7}})
	if report.Hits[0].PostureGain != 0 || report.Hits[0].Entered {
		t.Fatalf("window hit report = %+v, want no posture gain and no new window", report.Hits[0])
	}
	if report.Posture != 30 {
		t.Fatalf("posture in window = %d, want 30", report.Posture)
	}
	if report.Health != 53 {
		t.Fatalf("health in window = %d, want 53", report.Health)
	}
}

func TestAdvanceIdleEndsWindowAndRaisesThreshold(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	mustFrame(t, w, "target-a", lightHits(4))
	report, err := w.AdvanceIdle("target-a", 2)
	if err != nil {
		t.Fatalf("AdvanceIdle failed: %v", err)
	}
	if !report.WindowEnded || report.Threshold != 40 || report.Posture != 0 {
		t.Fatalf("idle report = %+v, want a window end with threshold 40", report)
	}
	state, ok := w.State("target-a")
	if !ok || state.InWindow || state.Threshold != 40 || state.ImmunityLeft != 5 || state.StaggerCount != 1 {
		t.Fatalf("state after window = %+v/%v, want threshold 40 with immunity 5", state, ok)
	}
}

func TestThresholdRaiseStopsAtCap(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	mustFrame(t, w, "target-a", lightHits(4))
	if _, err := w.AdvanceIdle("target-a", 2); err != nil {
		t.Fatalf("first window end failed: %v", err)
	}
	if _, err := w.AdvanceIdle("target-a", 5); err != nil {
		t.Fatalf("first immunity failed: %v", err)
	}
	mustFrame(t, w, "target-a", lightHits(4))
	if _, err := w.AdvanceIdle("target-a", 2); err != nil {
		t.Fatalf("second window end failed: %v", err)
	}
	if _, err := w.AdvanceIdle("target-a", 5); err != nil {
		t.Fatalf("second immunity failed: %v", err)
	}
	mustFrame(t, w, "target-a", lightHits(4))
	if _, err := w.AdvanceIdle("target-a", 2); err != nil {
		t.Fatalf("third window end failed: %v", err)
	}
	state, ok := w.State("target-a")
	if !ok || state.Threshold != 45 || state.StaggerCount != 3 {
		t.Fatalf("state at cap = %+v/%v, want threshold 45 after three windows", state, ok)
	}
}

func TestIdleDecayStepsAfterIdleFrames(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	mustFrame(t, w, "target-a", []impl.HitInput{{Seq: 1, Kind: "light", Damage: 10}})
	early, err := w.AdvanceIdle("target-a", 3)
	if err != nil {
		t.Fatalf("early idle failed: %v", err)
	}
	if early.Decayed != 0 || early.Posture != 8 {
		t.Fatalf("early idle = %+v, want no decay at posture 8", early)
	}
	decayed, err := w.AdvanceIdle("target-a", 1)
	if err != nil {
		t.Fatalf("decay frame failed: %v", err)
	}
	if decayed.Decayed != 3 || decayed.Posture != 5 {
		t.Fatalf("decay frame = %+v, want 3 decayed and posture 5", decayed)
	}
	floored, err := w.AdvanceIdle("target-a", 10)
	if err != nil {
		t.Fatalf("floor idle failed: %v", err)
	}
	if floored.Posture != 0 {
		t.Fatalf("posture after long idle = %d, want 0", floored.Posture)
	}
}

func TestFrameSortsHitsBySeq(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	report := mustFrame(t, w, "target-a", []impl.HitInput{
		{Seq: 2, Kind: "light", Damage: 5},
		{Seq: 1, Kind: "heavy", Damage: 5},
	})
	if len(report.Hits) != 2 || report.Hits[0].Seq != 1 || report.Hits[1].Seq != 2 {
		t.Fatalf("hit order = %+v, want seq 1 then seq 2", report.Hits)
	}
	if report.Posture != 24 || report.Health != 90 {
		t.Fatalf("report = %+v, want posture 24 and health 90", report)
	}
}

func TestFrameBudgetDropsExcessSegments(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	report := mustFrame(t, w, "target-a", lightHits(3))
	if len(report.Hits) != 3 || !report.Hits[2].Ignored {
		t.Fatalf("hit reports = %+v, want the third segment ignored", report.Hits)
	}
	if report.Ignored != 1 {
		t.Fatalf("ignored = %d, want 1", report.Ignored)
	}
	if report.Health != 80 || report.Posture != 16 {
		t.Fatalf("report = %+v, want two settled segments", report)
	}
}

func TestDuplicateSeqSettlesOnlyFirst(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	report := mustFrame(t, w, "target-a", []impl.HitInput{
		{Seq: 1, Kind: "light", Damage: 10},
		{Seq: 1, Kind: "light", Damage: 30},
	})
	if !report.Hits[1].Ignored {
		t.Fatalf("duplicate segment report = %+v, want ignored", report.Hits[1])
	}
	if report.Health != 90 || report.Posture != 8 {
		t.Fatalf("report = %+v, want one settled segment", report)
	}
}

func TestExecuteInWindowClearsPosture(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	mustFrame(t, w, "target-a", lightHits(4))
	report, err := w.TriggerExecute("target-a", 10)
	if err != nil {
		t.Fatalf("TriggerExecute failed: %v", err)
	}
	if report.Damage != 20 {
		t.Fatalf("execute damage = %d, want 20 inside the window", report.Damage)
	}
	if report.PostureBefore != 30 || report.ThresholdAfter != 30 || !report.WindowClosed {
		t.Fatalf("execute report = %+v, want posture cleared and window closed", report)
	}
	state, ok := w.State("target-a")
	if !ok || state.Posture != 0 || state.InWindow || state.Health != 40 {
		t.Fatalf("state after execute = %+v/%v, want posture 0 and health 40", state, ok)
	}
}

func TestInvalidHitLeavesStateUntouched(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	mustFrame(t, w, "target-a", []impl.HitInput{{Seq: 1, Kind: "light", Damage: 10}})
	if _, err := w.ApplyFrame("target-a", []impl.HitInput{{Seq: 2, Kind: "light", Damage: -5}}); !errors.Is(err, impl.ErrInvalidHit) {
		t.Fatalf("negative damage error = %v, want ErrInvalidHit", err)
	}
	state, ok := w.State("target-a")
	if !ok || state.Posture != 8 || state.Health != 90 {
		t.Fatalf("state after invalid frame = %+v/%v, want posture 8 and health 90", state, ok)
	}
}

func TestSnapshotRestoreKeepsPostureState(t *testing.T) {
	w := newWarden()
	mustRegister(t, w, "target-a", 100)
	mustFrame(t, w, "target-a", lightHits(2))
	data, err := w.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newWarden()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.State("target-a")
	if !ok || state.Posture != 16 || state.Health != 80 || state.Threshold != 30 {
		t.Fatalf("restored state = %+v/%v, want posture 16, health 80, threshold 30", state, ok)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	kept, ok := restored.State("target-a")
	if !ok || kept.Posture != 16 || kept.Health != 80 {
		t.Fatalf("state after bad restore = %+v/%v, want the previous values", kept, ok)
	}
}
