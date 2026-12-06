package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-game-dev-04"
)

func cooldownConfig() impl.CooldownConfig {
	return impl.CooldownConfig{MaxCastsPerFrame: 2}
}

func newRegistry() *impl.CooldownGroupRegistry {
	return impl.NewCooldownGroupRegistry(cooldownConfig())
}

func mustGroup(t *testing.T, r *impl.CooldownGroupRegistry, groupID string, cooldown int) {
	t.Helper()
	if err := r.RegisterGroup(groupID, cooldown); err != nil {
		t.Fatalf("RegisterGroup(%q, %d) failed: %v", groupID, cooldown, err)
	}
}

func mustSkill(t *testing.T, r *impl.CooldownGroupRegistry, spec impl.SkillSpec) {
	t.Helper()
	if err := r.RegisterSkill(spec); err != nil {
		t.Fatalf("RegisterSkill(%+v) failed: %v", spec, err)
	}
}

func setupCooldowns(t *testing.T) *impl.CooldownGroupRegistry {
	t.Helper()
	r := newRegistry()
	mustGroup(t, r, "group-a", 20)
	mustGroup(t, r, "group-b", 8)
	mustSkill(t, r, impl.SkillSpec{SkillID: "skill-a1", GroupID: "group-a", Cooldown: 10, MinCooldown: 4})
	mustSkill(t, r, impl.SkillSpec{SkillID: "skill-a2", GroupID: "group-a", Cooldown: 6, MinCooldown: 2})
	mustSkill(t, r, impl.SkillSpec{SkillID: "skill-c", GroupID: "group-b", Cooldown: 30, MinCooldown: 4})
	return r
}

func mustCast(t *testing.T, r *impl.CooldownGroupRegistry, skillID string, frame, requestSeq int) impl.CastResult {
	t.Helper()
	result, err := r.Cast(skillID, frame, requestSeq)
	if err != nil {
		t.Fatalf("Cast(%q, %d, %d) failed: %v", skillID, frame, requestSeq, err)
	}
	return result
}

func mustRemaining(t *testing.T, r *impl.CooldownGroupRegistry, skillID string) impl.RemainingResult {
	t.Helper()
	result, err := r.Remaining(skillID)
	if err != nil {
		t.Fatalf("Remaining(%q) failed: %v", skillID, err)
	}
	return result
}

func TestRegisterGroupValidatesAndRejectsDuplicates(t *testing.T) {
	r := newRegistry()
	if err := r.RegisterGroup(" ", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank group error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterGroup("group-a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero group cooldown error = %v, want ErrInvalidRequest", err)
	}
	mustGroup(t, r, "group-a", 20)
	if err := r.RegisterGroup("group-a", 20); !errors.Is(err, impl.ErrGroupExists) {
		t.Fatalf("duplicate group error = %v, want ErrGroupExists", err)
	}
}

func TestRegisterSkillValidatesConfiguration(t *testing.T) {
	r := newRegistry()
	if err := r.RegisterSkill(impl.SkillSpec{SkillID: "skill-x", GroupID: "group-a", Cooldown: 10, MinCooldown: 2}); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown group error = %v, want ErrGroupNotFound", err)
	}
	mustGroup(t, r, "group-a", 20)
	if err := r.RegisterSkill(impl.SkillSpec{SkillID: " ", GroupID: "group-a", Cooldown: 10, MinCooldown: 2}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank skill error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterSkill(impl.SkillSpec{SkillID: "skill-x", GroupID: "group-a", Cooldown: 10, MinCooldown: 11}); !errors.Is(err, impl.ErrInvalidSkill) {
		t.Fatalf("invalid minimum error = %v, want ErrInvalidSkill", err)
	}
	mustSkill(t, r, impl.SkillSpec{SkillID: "skill-x", GroupID: "group-a", Cooldown: 10, MinCooldown: 2})
	if err := r.RegisterSkill(impl.SkillSpec{SkillID: "skill-x", GroupID: "group-a", Cooldown: 10, MinCooldown: 2}); !errors.Is(err, impl.ErrSkillExists) {
		t.Fatalf("duplicate skill error = %v, want ErrSkillExists", err)
	}
}

func TestCastOpensPersonalAndGroupCooldowns(t *testing.T) {
	r := setupCooldowns(t)
	result := mustCast(t, r, "skill-a1", 1, 1)
	if result.PersonalLeft != 10 || result.GroupLeft != 20 {
		t.Fatalf("cast result = %+v, want personal 10 and group 20", result)
	}
	remaining := mustRemaining(t, r, "skill-a1")
	if remaining.Personal != 10 || remaining.Group != 20 || remaining.Effective != 20 {
		t.Fatalf("remaining = %+v, want personal 10, group 20, effective 20", remaining)
	}
}

func TestGroupSiblingIsBlockedByGroupCooldown(t *testing.T) {
	r := setupCooldowns(t)
	mustCast(t, r, "skill-a1", 1, 1)
	ready, err := r.Ready("skill-a2")
	if err != nil {
		t.Fatalf("Ready failed: %v", err)
	}
	if ready {
		t.Fatal("group sibling reported ready while the group is cooling")
	}
	remaining := mustRemaining(t, r, "skill-a2")
	if remaining.Personal != 0 || remaining.Group != 20 || remaining.Effective != 20 {
		t.Fatalf("sibling remaining = %+v, want group cooldown 20", remaining)
	}
}

func TestCastRejectedWhilePersonalCooling(t *testing.T) {
	r := setupCooldowns(t)
	mustCast(t, r, "skill-a1", 1, 1)
	if _, err := r.Cast("skill-a1", 2, 2); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("second cast error = %v, want ErrNotReady", err)
	}
	remaining := mustRemaining(t, r, "skill-a1")
	if remaining.Personal != 10 || remaining.Group != 20 {
		t.Fatalf("remaining after rejected cast = %+v, want cooldowns unchanged", remaining)
	}
}

func TestCastRejectedWhileGroupCooling(t *testing.T) {
	r := setupCooldowns(t)
	mustCast(t, r, "skill-a1", 1, 1)
	if _, err := r.Cast("skill-a2", 2, 2); !errors.Is(err, impl.ErrNotReady) {
		t.Fatalf("sibling cast error = %v, want ErrNotReady", err)
	}
	remaining := mustRemaining(t, r, "skill-a2")
	if remaining.Personal != 0 || remaining.Group != 20 {
		t.Fatalf("sibling remaining = %+v, want personal 0 and group 20", remaining)
	}
}

func TestAdvanceFramesMakesSkillsReadyAgain(t *testing.T) {
	r := setupCooldowns(t)
	mustCast(t, r, "skill-a1", 1, 1)
	if err := r.AdvanceFrames(20); err != nil {
		t.Fatalf("AdvanceFrames failed: %v", err)
	}
	ready, err := r.Ready("skill-a1")
	if err != nil {
		t.Fatalf("Ready failed: %v", err)
	}
	if !ready {
		t.Fatal("skill still cooling after the full cooldown elapsed")
	}
	remaining := mustRemaining(t, r, "skill-a1")
	if remaining.Personal != 0 || remaining.Group != 0 || remaining.Effective != 0 {
		t.Fatalf("remaining after advance = %+v, want all zero", remaining)
	}
}

func TestGroupRemainingAndStats(t *testing.T) {
	r := setupCooldowns(t)
	mustCast(t, r, "skill-a1", 1, 1)
	left, err := r.GroupRemaining("group-a")
	if err != nil {
		t.Fatalf("GroupRemaining failed: %v", err)
	}
	if left != 20 {
		t.Fatalf("group remaining = %d, want 20", left)
	}
	if _, err := r.GroupRemaining("group-missing"); !errors.Is(err, impl.ErrGroupNotFound) {
		t.Fatalf("unknown group remaining error = %v, want ErrGroupNotFound", err)
	}
	stats := r.Stats()
	if stats.Groups != 2 || stats.Skills != 3 || stats.Ready != 1 || stats.Cooling != 2 {
		t.Fatalf("Stats = %+v, want 2 groups, 3 skills, 1 ready and 2 cooling", stats)
	}
}

func TestReductionAppliesFlatBeforePercent(t *testing.T) {
	r := setupCooldowns(t)
	mustCast(t, r, "skill-c", 1, 1)
	result, err := r.ApplyReduction("skill-c", 10, 50)
	if err != nil {
		t.Fatalf("ApplyReduction failed: %v", err)
	}
	if result.Before != 30 || result.After != 10 || result.Minimum != 4 || result.Applied != 20 {
		t.Fatalf("reduction = %+v, want 30 -> 10 with minimum 4", result)
	}
}

func TestReductionClampsAtMinimumCooldown(t *testing.T) {
	r := setupCooldowns(t)
	mustCast(t, r, "skill-c", 1, 1)
	result, err := r.ApplyReduction("skill-c", 25, 50)
	if err != nil {
		t.Fatalf("ApplyReduction failed: %v", err)
	}
	if result.After != 4 || result.Minimum != 4 {
		t.Fatalf("reduction = %+v, want the minimum cooldown 4", result)
	}
}

func TestReductionBeyondRemainingStopsAtMinimum(t *testing.T) {
	r := setupCooldowns(t)
	mustCast(t, r, "skill-c", 1, 1)
	result, err := r.ApplyReduction("skill-c", 40, 50)
	if err != nil {
		t.Fatalf("ApplyReduction failed: %v", err)
	}
	if result.After != 4 || result.Applied != 26 {
		t.Fatalf("reduction = %+v, want the minimum cooldown 4 and 26 removed", result)
	}
}

func TestFrameOrderAndCastBudget(t *testing.T) {
	r := newRegistry()
	mustGroup(t, r, "group-1", 5)
	mustGroup(t, r, "group-2", 5)
	mustGroup(t, r, "group-3", 5)
	mustSkill(t, r, impl.SkillSpec{SkillID: "skill-1", GroupID: "group-1", Cooldown: 5, MinCooldown: 0})
	mustSkill(t, r, impl.SkillSpec{SkillID: "skill-2", GroupID: "group-2", Cooldown: 5, MinCooldown: 0})
	mustSkill(t, r, impl.SkillSpec{SkillID: "skill-3", GroupID: "group-3", Cooldown: 5, MinCooldown: 0})
	mustCast(t, r, "skill-1", 1, 1)
	mustCast(t, r, "skill-2", 1, 2)
	if _, err := r.Cast("skill-3", 1, 3); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("third cast error = %v, want ErrFrameBudget", err)
	}
	if _, err := r.Cast("skill-3", 0, 4); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame cast error = %v, want ErrFrameOrder", err)
	}
	ready, err := r.Ready("skill-3")
	if err != nil {
		t.Fatalf("Ready failed: %v", err)
	}
	if !ready {
		t.Fatal("rejected cast opened a cooldown on skill-3")
	}
}

func TestRejectedCastLeavesCooldownsUntouched(t *testing.T) {
	r := setupCooldowns(t)
	if _, err := r.Cast("skill-ghost", 1, 1); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("unknown skill cast error = %v, want ErrSkillNotFound", err)
	}
	ready, err := r.Ready("skill-a1")
	if err != nil {
		t.Fatalf("Ready failed: %v", err)
	}
	if !ready {
		t.Fatal("unknown skill cast opened a cooldown on another skill")
	}
	if err := r.RegisterSkill(impl.SkillSpec{SkillID: "skill-bad", GroupID: "group-a", Cooldown: 10, MinCooldown: 50}); !errors.Is(err, impl.ErrInvalidSkill) {
		t.Fatalf("invalid skill error = %v, want ErrInvalidSkill", err)
	}
	if err := r.RegisterSkill(impl.SkillSpec{SkillID: "skill-a1", GroupID: "group-a", Cooldown: 10, MinCooldown: 2}); !errors.Is(err, impl.ErrSkillExists) {
		t.Fatalf("duplicate skill error = %v, want ErrSkillExists", err)
	}
}

func TestInvalidArgumentsAreRejected(t *testing.T) {
	r := setupCooldowns(t)
	if _, err := r.Cast(" ", 1, 1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank cast error = %v, want ErrInvalidRequest", err)
	}
	if err := r.ResetPersonal("skill-ghost"); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("unknown reset error = %v, want ErrSkillNotFound", err)
	}
	if _, err := r.ApplyReduction("skill-ghost", 1, 10); !errors.Is(err, impl.ErrSkillNotFound) {
		t.Fatalf("unknown reduction error = %v, want ErrSkillNotFound", err)
	}
	if _, err := r.ApplyReduction("skill-c", 1, 120); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("invalid percent error = %v, want ErrInvalidRequest", err)
	}
}

func TestSnapshotRestoreKeepsCooldowns(t *testing.T) {
	r := setupCooldowns(t)
	mustCast(t, r, "skill-a1", 1, 1)
	if err := r.AdvanceFrames(5); err != nil {
		t.Fatalf("AdvanceFrames failed: %v", err)
	}
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newRegistry()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	remaining := mustRemaining(t, restored, "skill-a1")
	if remaining.Personal != 5 || remaining.Group != 15 || remaining.Effective != 15 {
		t.Fatalf("restored remaining = %+v, want personal 5 and group 15", remaining)
	}
	if stats := restored.Stats(); stats.Groups != 2 || stats.Skills != 3 {
		t.Fatalf("restored stats = %+v, want two groups and three skills", stats)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	kept := mustRemaining(t, restored, "skill-a1")
	if kept.Personal != 5 || kept.Group != 15 {
		t.Fatalf("remaining after bad restore = %+v, want cooldowns preserved", kept)
	}
}
