package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-game-dev-02"
)

func linkConfig() impl.LinkConfig {
	return impl.LinkConfig{
		PersonalCap:         100,
		BurstCost:           30,
		EnergyPerDamage:     1,
		SingleInjectCap:     50,
		FrameInjectCap:      100,
		CooldownFrames:      4,
		MaxTriggersPerFrame: 2,
	}
}

func newPool() *impl.LinkBurstPool {
	return impl.NewLinkBurstPool(linkConfig())
}

func mustPair(t *testing.T, p *impl.LinkBurstPool) {
	t.Helper()
	if err := p.RegisterPair("pair-a", "alpha", "bravo"); err != nil {
		t.Fatalf("RegisterPair failed: %v", err)
	}
}

func mustInject(t *testing.T, p *impl.LinkBurstPool, frame int, inputs []impl.InjectInput) impl.InjectFrameReport {
	t.Helper()
	report, err := p.InjectFrame("pair-a", frame, inputs)
	if err != nil {
		t.Fatalf("InjectFrame(%d) failed: %v", frame, err)
	}
	return report
}

func mustTrigger(t *testing.T, p *impl.LinkBurstPool, frame, requestID int) impl.TriggerResult {
	t.Helper()
	result, err := p.Trigger("pair-a", frame, requestID)
	if err != nil {
		t.Fatalf("Trigger(%d, %d) failed: %v", frame, requestID, err)
	}
	return result
}

func TestRegisterPairValidatesAndRejectsDuplicates(t *testing.T) {
	p := newPool()
	if err := p.RegisterPair(" ", "alpha", "bravo"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank pair error = %v, want ErrInvalidRequest", err)
	}
	if err := p.RegisterPair("pair-a", "alpha", "alpha"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("same player error = %v, want ErrInvalidRequest", err)
	}
	mustPair(t, p)
	if err := p.RegisterPair("pair-a", "alpha", "bravo"); !errors.Is(err, impl.ErrPairExists) {
		t.Fatalf("duplicate pair error = %v, want ErrPairExists", err)
	}
	if err := p.RegisterPair("pair-b", "alpha", "charlie"); !errors.Is(err, impl.ErrPlayerBound) {
		t.Fatalf("bound player error = %v, want ErrPlayerBound", err)
	}
}

func TestConfigAndQueryUnknownPair(t *testing.T) {
	p := newPool()
	if p.Config().BurstCost != 30 || p.Config().CooldownFrames != 4 {
		t.Fatalf("Config = %+v, want cost 30 and cooldown 4", p.Config())
	}
	if _, ok := p.Query("pair-missing"); ok {
		t.Fatal("Query reported an unregistered pair")
	}
	mustPair(t, p)
	state, ok := p.Query("pair-a")
	if !ok || state.First != "alpha" || state.Second != "bravo" {
		t.Fatalf("Query = %+v/%v, want alpha and bravo", state, ok)
	}
	if state.PersonalFirst != 0 || state.Shared != 0 || state.CooldownLeft != 0 {
		t.Fatalf("fresh state = %+v, want zero energy and zero cooldown", state)
	}
}

func TestInjectConvertsDamageIntoPersonalAndSharedEnergy(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	report := mustInject(t, p, 1, []impl.InjectInput{{Seq: 1, PlayerID: "alpha", Damage: 10}})
	if len(report.Injects) != 1 || report.Injects[0].Energy != 10 {
		t.Fatalf("inject report = %+v, want 10 energy", report.Injects)
	}
	if report.PersonalFirst != 10 || report.PersonalSecond != 0 || report.Shared != 10 {
		t.Fatalf("frame report = %+v, want alpha 10 and shared 10", report)
	}
	state, ok := p.Query("pair-a")
	if !ok || state.PersonalFirst != 10 || state.Shared != 10 {
		t.Fatalf("state = %+v/%v, want alpha 10 and shared 10", state, ok)
	}
}

func TestSingleInjectionIsCapped(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	report := mustInject(t, p, 1, []impl.InjectInput{{Seq: 1, PlayerID: "alpha", Damage: 80}})
	if report.Injects[0].Energy != 50 || report.Injects[0].Dropped != 30 {
		t.Fatalf("capped inject = %+v, want 50 energy and 30 dropped", report.Injects[0])
	}
	if report.PersonalFirst != 50 {
		t.Fatalf("personal first = %d, want 50", report.PersonalFirst)
	}
}

func TestFrameInjectionBudgetResetsPerFrame(t *testing.T) {
	cfg := linkConfig()
	cfg.FrameInjectCap = 50
	p := impl.NewLinkBurstPool(cfg)
	mustPair(t, p)
	report := mustInject(t, p, 1, []impl.InjectInput{
		{Seq: 1, PlayerID: "alpha", Damage: 40},
		{Seq: 2, PlayerID: "bravo", Damage: 20},
	})
	if report.PersonalFirst != 40 || report.PersonalSecond != 10 {
		t.Fatalf("frame report = %+v, want alpha 40 and bravo 10", report)
	}
	if report.Dropped != 10 {
		t.Fatalf("dropped = %d, want 10", report.Dropped)
	}
	next := mustInject(t, p, 2, []impl.InjectInput{{Seq: 1, PlayerID: "bravo", Damage: 10}})
	if next.PersonalSecond != 20 {
		t.Fatalf("second frame personal = %d, want 20 with a reset budget", next.PersonalSecond)
	}
}

func TestFrameOrderRejectsOlderFrames(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	mustInject(t, p, 2, []impl.InjectInput{{Seq: 1, PlayerID: "alpha", Damage: 10}})
	if _, err := p.InjectFrame("pair-a", 1, []impl.InjectInput{{Seq: 1, PlayerID: "alpha", Damage: 10}}); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("older frame error = %v, want ErrFrameOrder", err)
	}
	state, ok := p.Query("pair-a")
	if !ok || state.PersonalFirst != 10 {
		t.Fatalf("state after frame order error = %+v/%v, want energy 10", state, ok)
	}
}

func TestTriggerRejectedWhenBothSidesBelowCost(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	mustInject(t, p, 1, []impl.InjectInput{
		{Seq: 1, PlayerID: "alpha", Damage: 10},
		{Seq: 2, PlayerID: "bravo", Damage: 10},
	})
	if _, err := p.Trigger("pair-a", 2, 1); !errors.Is(err, impl.ErrLinkNotReady) {
		t.Fatalf("trigger below cost error = %v, want ErrLinkNotReady", err)
	}
	state, ok := p.Query("pair-a")
	if !ok || state.PersonalFirst != 10 || state.PersonalSecond != 10 || state.CooldownLeft != 0 {
		t.Fatalf("state after rejected trigger = %+v/%v, want energies unchanged", state, ok)
	}
}

func TestTriggerIsAtomicWhenOneSideBelowCost(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	mustInject(t, p, 1, []impl.InjectInput{
		{Seq: 1, PlayerID: "alpha", Damage: 40},
		{Seq: 2, PlayerID: "bravo", Damage: 20},
	})
	if _, err := p.Trigger("pair-a", 2, 1); !errors.Is(err, impl.ErrLinkNotReady) {
		t.Fatalf("one-sided trigger error = %v, want ErrLinkNotReady", err)
	}
	state, ok := p.Query("pair-a")
	if !ok || state.PersonalFirst != 40 || state.PersonalSecond != 20 {
		t.Fatalf("state = %+v/%v, want both balances unchanged", state, ok)
	}
}

func TestSuccessfulTriggerDeductsBothAndStartsCooldown(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	mustInject(t, p, 1, []impl.InjectInput{
		{Seq: 1, PlayerID: "alpha", Damage: 40},
		{Seq: 2, PlayerID: "bravo", Damage: 35},
	})
	result, err := p.Trigger("pair-a", 2, 1)
	if err != nil {
		t.Fatalf("Trigger failed: %v", err)
	}
	if !result.Applied || result.PersonalFirst != 10 || result.PersonalSecond != 5 {
		t.Fatalf("trigger result = %+v, want both balances reduced by the cost", result)
	}
	if result.CooldownLeft != 4 || result.Bursts != 1 {
		t.Fatalf("trigger result = %+v, want cooldown 4 and one burst", result)
	}
	state, ok := p.Query("pair-a")
	if !ok || state.CooldownLeft != 4 || state.PersonalFirst != 10 || state.PersonalSecond != 5 {
		t.Fatalf("state = %+v/%v, want the post-burst balances", state, ok)
	}
}

func TestDuplicateTriggerIDDoesNotDeductAgain(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	mustInject(t, p, 1, []impl.InjectInput{
		{Seq: 1, PlayerID: "alpha", Damage: 40},
		{Seq: 2, PlayerID: "bravo", Damage: 40},
	})
	mustTrigger(t, p, 2, 1)
	repeat, err := p.Trigger("pair-a", 3, 1)
	if err != nil {
		t.Fatalf("duplicate trigger returned error: %v", err)
	}
	if repeat.Applied {
		t.Fatalf("duplicate trigger result = %+v, want no second application", repeat)
	}
	state, ok := p.Query("pair-a")
	if !ok || state.PersonalFirst != 10 || state.PersonalSecond != 10 || state.CooldownLeft != 4 {
		t.Fatalf("state after duplicate = %+v/%v, want unchanged balances", state, ok)
	}
}

func TestTriggerRejectedWhileCooling(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	mustInject(t, p, 1, []impl.InjectInput{
		{Seq: 1, PlayerID: "alpha", Damage: 40},
		{Seq: 2, PlayerID: "bravo", Damage: 40},
	})
	mustTrigger(t, p, 2, 1)
	if _, err := p.Trigger("pair-a", 3, 2); !errors.Is(err, impl.ErrCooldownActive) {
		t.Fatalf("trigger while cooling error = %v, want ErrCooldownActive", err)
	}
}

func TestCooldownInjectionStopsAtPersonalCap(t *testing.T) {
	cfg := linkConfig()
	cfg.SingleInjectCap = 100
	p := impl.NewLinkBurstPool(cfg)
	mustPair(t, p)
	mustInject(t, p, 1, []impl.InjectInput{
		{Seq: 1, PlayerID: "alpha", Damage: 40},
		{Seq: 2, PlayerID: "bravo", Damage: 40},
	})
	mustTrigger(t, p, 2, 1)
	report := mustInject(t, p, 3, []impl.InjectInput{{Seq: 1, PlayerID: "alpha", Damage: 200}})
	if report.PersonalFirst != 100 {
		t.Fatalf("personal during cooldown = %d, want the personal cap 100", report.PersonalFirst)
	}
	if report.Dropped == 0 {
		t.Fatal("injection above the personal cap dropped nothing")
	}
}

func TestCooldownEndAllowsImmediateSecondTrigger(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	mustInject(t, p, 1, []impl.InjectInput{
		{Seq: 1, PlayerID: "alpha", Damage: 40},
		{Seq: 2, PlayerID: "bravo", Damage: 40},
	})
	mustTrigger(t, p, 2, 1)
	state, err := p.AdvanceFrames("pair-a", 4)
	if err != nil {
		t.Fatalf("AdvanceFrames failed: %v", err)
	}
	if state.CooldownLeft != 0 || !state.CanTrigger {
		t.Fatalf("state after cooldown = %+v, want a ready pair", state)
	}
	second, err := p.Trigger("pair-a", 5, 2)
	if err != nil {
		t.Fatalf("second trigger failed: %v", err)
	}
	if !second.Applied || second.Bursts != 2 {
		t.Fatalf("second trigger = %+v, want a second applied burst", second)
	}
}

func TestPartnerMembershipValidation(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	if err := p.LeavePartner("pair-missing", "alpha"); !errors.Is(err, impl.ErrPairNotFound) {
		t.Fatalf("unknown pair leave error = %v, want ErrPairNotFound", err)
	}
	if err := p.LeavePartner("pair-a", "charlie"); !errors.Is(err, impl.ErrPlayerNotInPair) {
		t.Fatalf("unknown player leave error = %v, want ErrPlayerNotInPair", err)
	}
	if err := p.RejoinPartner("pair-a", "alpha"); !errors.Is(err, impl.ErrPartnerPresent) {
		t.Fatalf("rejoin present partner error = %v, want ErrPartnerPresent", err)
	}
}

func TestSnapshotRestoreKeepsEnergyAndCooldown(t *testing.T) {
	p := newPool()
	mustPair(t, p)
	mustInject(t, p, 1, []impl.InjectInput{
		{Seq: 1, PlayerID: "alpha", Damage: 40},
		{Seq: 2, PlayerID: "bravo", Damage: 35},
	})
	mustTrigger(t, p, 2, 1)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPool()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	state, ok := restored.Query("pair-a")
	if !ok || state.PersonalFirst != 10 || state.PersonalSecond != 5 || state.CooldownLeft != 4 {
		t.Fatalf("restored state = %+v/%v, want the post-burst balances", state, ok)
	}
	if stats := restored.Stats(); stats.Pairs != 1 || stats.Bursts != 1 {
		t.Fatalf("restored stats = %+v, want one pair and one burst", stats)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
}
