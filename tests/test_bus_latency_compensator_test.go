package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-game-av-01"
)

func baseCompensatorConfig() impl.CompensatorConfig {
	return impl.CompensatorConfig{
		FramesPerBlock:         32,
		MaxHistorySamples:      1024,
		MaxCompensationSamples: 512,
	}
}

func newCompensator(t *testing.T, cfg impl.CompensatorConfig) *impl.BusLatencyCompensator {
	t.Helper()
	c, err := impl.NewBusLatencyCompensator(cfg)
	if err != nil {
		t.Fatalf("NewBusLatencyCompensator(%+v) failed: %v", cfg, err)
	}
	return c
}

func mustRegisterBus(t *testing.T, c *impl.BusLatencyCompensator, busID string, latency int) {
	t.Helper()
	if err := c.RegisterBus(busID, latency); err != nil {
		t.Fatalf("RegisterBus(%q, %d) failed: %v", busID, latency, err)
	}
}

func pushRamp(t *testing.T, c *impl.BusLatencyCompensator, busID string, count int) {
	t.Helper()
	samples := make([]int, count)
	for i := range samples {
		samples[i] = i
	}
	if err := c.Push(busID, samples); err != nil {
		t.Fatalf("Push(%q, %d samples) failed: %v", busID, count, err)
	}
}

func mustBeginBlock(t *testing.T, c *impl.BusLatencyCompensator, blockID int) impl.BlockPlan {
	t.Helper()
	plan, err := c.BeginBlock(blockID)
	if err != nil {
		t.Fatalf("BeginBlock(%d) failed: %v", blockID, err)
	}
	return plan
}

func TestNewBusLatencyCompensatorValidatesConfig(t *testing.T) {
	invalid := []impl.CompensatorConfig{
		{FramesPerBlock: 0, MaxHistorySamples: 1024, MaxCompensationSamples: 0},
		{FramesPerBlock: -4, MaxHistorySamples: 1024, MaxCompensationSamples: 0},
		{FramesPerBlock: 32, MaxHistorySamples: 0, MaxCompensationSamples: 0},
		{FramesPerBlock: 32, MaxHistorySamples: -1, MaxCompensationSamples: 0},
		{FramesPerBlock: 32, MaxHistorySamples: 1024, MaxCompensationSamples: -1},
	}
	for _, cfg := range invalid {
		if _, err := impl.NewBusLatencyCompensator(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("NewBusLatencyCompensator(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	want := baseCompensatorConfig()
	c := newCompensator(t, want)
	if got := c.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
}

func TestRegisterBusValidatesIdentifierAndLatency(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	if err := c.RegisterBus("   ", 16); !errors.Is(err, impl.ErrInvalidBus) {
		t.Fatalf("blank bus id error = %v, want ErrInvalidBus", err)
	}
	if err := c.RegisterBus("bus-a", -1); !errors.Is(err, impl.ErrInvalidLatency) {
		t.Fatalf("negative latency error = %v, want ErrInvalidLatency", err)
	}
	if err := c.RegisterBus("bus-a", 2048); !errors.Is(err, impl.ErrInvalidLatency) {
		t.Fatalf("latency above history error = %v, want ErrInvalidLatency", err)
	}
	mustRegisterBus(t, c, "bus-a", 32)
	if err := c.RegisterBus("bus-a", 64); !errors.Is(err, impl.ErrBusExists) {
		t.Fatalf("duplicate bus error = %v, want ErrBusExists", err)
	}
	stats := c.Stats()
	if stats.Buses != 1 || stats.ActiveBuses != 1 {
		t.Fatalf("stats = %+v, want one bus and one active bus", stats)
	}
}

func TestSetLatencyReportsUnknownBus(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	mustRegisterBus(t, c, "bus-a", 32)
	if err := c.SetLatency("bus-ghost", 64); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("unknown bus latency error = %v, want ErrBusNotFound", err)
	}
	if err := c.SetLatency("bus-a", -8); !errors.Is(err, impl.ErrInvalidLatency) {
		t.Fatalf("negative latency error = %v, want ErrInvalidLatency", err)
	}
	if err := c.SetLatency("bus-a", 3000); !errors.Is(err, impl.ErrInvalidLatency) {
		t.Fatalf("latency above history error = %v, want ErrInvalidLatency", err)
	}
	if err := c.SetLatency("bus-a", 64); err != nil {
		t.Fatalf("valid latency change failed: %v", err)
	}
	if stats := c.Stats(); stats.Buses != 1 || stats.ActiveBuses != 1 {
		t.Fatalf("stats after latency change = %+v, want one bus", stats)
	}
}

func TestSetActiveReportsUnknownBus(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	mustRegisterBus(t, c, "bus-a", 32)
	if err := c.SetActive("bus-ghost", false); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("unknown bus active error = %v, want ErrBusNotFound", err)
	}
	if err := c.SetActive("bus-a", false); err != nil {
		t.Fatalf("deactivation failed: %v", err)
	}
	if got := c.Stats().ActiveBuses; got != 0 {
		t.Fatalf("active buses after deactivation = %d, want 0", got)
	}
	if err := c.SetActive("bus-a", true); err != nil {
		t.Fatalf("reactivation failed: %v", err)
	}
	if got := c.Stats().ActiveBuses; got != 1 {
		t.Fatalf("active buses after reactivation = %d, want 1", got)
	}
}

func TestPushRequiresKnownBus(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	if err := c.Push("bus-ghost", []int{1, 2, 3}); !errors.Is(err, impl.ErrBusNotFound) {
		t.Fatalf("unknown bus push error = %v, want ErrBusNotFound", err)
	}
	mustRegisterBus(t, c, "bus-a", 32)
	if err := c.Push("bus-a", nil); err != nil {
		t.Fatalf("empty push failed: %v", err)
	}
	if err := c.Push("bus-a", []int{4, 5, 6}); err != nil {
		t.Fatalf("valid push failed: %v", err)
	}
}

func TestBeginBlockRequiresIncreasingBlockIDs(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	plan := mustBeginBlock(t, c, 1)
	if plan.BlockID != 1 || plan.Frames != 32 || plan.Target != 0 || len(plan.Offsets) != 0 {
		t.Fatalf("first plan = %+v, want block 1 with 32 frames and no buses", plan)
	}
	if _, err := c.BeginBlock(1); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("repeated block error = %v, want ErrBlockOrder", err)
	}
	if _, err := c.BeginBlock(0); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("zero block error = %v, want ErrBlockOrder", err)
	}
	if _, err := c.BeginBlock(-3); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("negative block error = %v, want ErrBlockOrder", err)
	}
	if _, err := c.BeginBlock(2); err != nil {
		t.Fatalf("next block failed: %v", err)
	}
	if got := c.Stats().BlocksBegun; got != 2 {
		t.Fatalf("blocks begun = %d, want 2", got)
	}
}

func TestAlignmentTargetIsMaxActiveLatency(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	mustRegisterBus(t, c, "bus-a", 32)
	mustRegisterBus(t, c, "bus-b", 128)
	mustRegisterBus(t, c, "bus-c", 64)
	plan := mustBeginBlock(t, c, 1)
	if plan.Target != 128 {
		t.Fatalf("plan target = %d, want 128", plan.Target)
	}
	if got := c.Target(); got != 128 {
		t.Fatalf("Target() = %d, want 128", got)
	}
}

func TestOffsetsAreDerivedFromTarget(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	mustRegisterBus(t, c, "bus-a", 32)
	mustRegisterBus(t, c, "bus-b", 128)
	mustRegisterBus(t, c, "bus-c", 64)
	plan := mustBeginBlock(t, c, 1)
	if len(plan.Offsets) != 3 {
		t.Fatalf("offsets = %+v, want three entries", plan.Offsets)
	}
	if got := plan.Offsets["bus-a"]; got != 96 {
		t.Fatalf("bus-a offset = %d, want 96", got)
	}
	if got := plan.Offsets["bus-b"]; got != 0 {
		t.Fatalf("bus-b offset = %d, want 0", got)
	}
	if got := plan.Offsets["bus-c"]; got != 64 {
		t.Fatalf("bus-c offset = %d, want 64", got)
	}
	if len(plan.Unaligned) != 0 {
		t.Fatalf("unaligned = %v, want none", plan.Unaligned)
	}
}

func TestMixBlockSumsCompensatedSamples(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	mustRegisterBus(t, c, "bus-a", 32)
	mustRegisterBus(t, c, "bus-b", 128)
	pushRamp(t, c, "bus-a", 256)
	pushRamp(t, c, "bus-b", 256)
	mustBeginBlock(t, c, 1)
	out, err := c.MixBlock(1)
	if err != nil {
		t.Fatalf("MixBlock(1) failed: %v", err)
	}
	if len(out) != 32 {
		t.Fatalf("mixed frames = %d, want 32", len(out))
	}
	if out[0] != 352 || out[31] != 414 {
		t.Fatalf("mixed samples = [%d ... %d], want [352 ... 414]", out[0], out[31])
	}
}

func TestMixBlockRequiresBegunBlock(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	if _, err := c.MixBlock(1); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("mix before begin error = %v, want ErrBlockOrder", err)
	}
	mustBeginBlock(t, c, 1)
	if _, err := c.MixBlock(2); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("mix wrong block error = %v, want ErrBlockOrder", err)
	}
	if _, err := c.MixBlock(1); err != nil {
		t.Fatalf("mix after wrong block failed: %v", err)
	}
}

func TestMixBlockRunsOncePerBlock(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	mustBeginBlock(t, c, 1)
	if _, err := c.MixBlock(1); err != nil {
		t.Fatalf("first mix failed: %v", err)
	}
	if _, err := c.MixBlock(1); !errors.Is(err, impl.ErrBlockOrder) {
		t.Fatalf("second mix error = %v, want ErrBlockOrder", err)
	}
	stats := c.Stats()
	if stats.BlocksMixed != 1 || stats.FramesEmitted != 32 {
		t.Fatalf("stats after mixing = %+v, want one block and 32 frames", stats)
	}
}

func TestCompensationBudgetMarksUnalignedBuses(t *testing.T) {
	cfg := impl.CompensatorConfig{
		FramesPerBlock:         16,
		MaxHistorySamples:      1024,
		MaxCompensationSamples: 32,
	}
	c := newCompensator(t, cfg)
	mustRegisterBus(t, c, "bus-a", 64)
	mustRegisterBus(t, c, "bus-b", 96)
	mustRegisterBus(t, c, "bus-c", 128)
	plan := mustBeginBlock(t, c, 1)
	if plan.Target != 128 {
		t.Fatalf("target = %d, want 128", plan.Target)
	}
	if got := plan.Offsets["bus-a"]; got != 0 {
		t.Fatalf("over-budget bus-a offset = %d, want 0", got)
	}
	if got := plan.Offsets["bus-b"]; got != 32 {
		t.Fatalf("bus-b offset = %d, want 32", got)
	}
	if got := plan.Offsets["bus-c"]; got != 0 {
		t.Fatalf("bus-c offset = %d, want 0", got)
	}
	if len(plan.Unaligned) != 1 || plan.Unaligned[0] != "bus-a" {
		t.Fatalf("unaligned = %v, want [bus-a]", plan.Unaligned)
	}
	if got := c.Stats().UnalignedBuses; got != 1 {
		t.Fatalf("unaligned bus blocks = %d, want 1", got)
	}
}

func TestLatencyChangeTakesEffectAtNextBoundary(t *testing.T) {
	c := newCompensator(t, baseCompensatorConfig())
	mustRegisterBus(t, c, "bus-a", 32)
	mustRegisterBus(t, c, "bus-b", 128)
	first := mustBeginBlock(t, c, 1)
	if got := first.Offsets["bus-a"]; got != 96 {
		t.Fatalf("first bus-a offset = %d, want 96", got)
	}
	if err := c.SetLatency("bus-a", 64); err != nil {
		t.Fatalf("SetLatency failed: %v", err)
	}
	current, ok := c.CurrentPlan()
	if !ok || current.BlockID != 1 {
		t.Fatalf("CurrentPlan = %+v/%v, want block 1", current, ok)
	}
	if got := current.Offsets["bus-a"]; got != 96 {
		t.Fatalf("current bus-a offset = %d, want 96 before the next boundary", got)
	}
	second := mustBeginBlock(t, c, 2)
	if got := second.Offsets["bus-a"]; got != 64 {
		t.Fatalf("second bus-a offset = %d, want 64", got)
	}
	if got := second.Offsets["bus-b"]; got != 0 {
		t.Fatalf("second bus-b offset = %d, want 0", got)
	}
	if second.Target != 128 {
		t.Fatalf("second target = %d, want 128", second.Target)
	}
}

func TestPlanAndMixAreDeterministic(t *testing.T) {
	run := func() (impl.BlockPlan, []int) {
		c := newCompensator(t, baseCompensatorConfig())
		mustRegisterBus(t, c, "bus-a", 32)
		mustRegisterBus(t, c, "bus-b", 128)
		pushRamp(t, c, "bus-a", 128)
		pushRamp(t, c, "bus-b", 128)
		plan := mustBeginBlock(t, c, 1)
		out, err := c.MixBlock(1)
		if err != nil {
			t.Fatalf("MixBlock failed: %v", err)
		}
		return plan, out
	}
	firstPlan, firstOut := run()
	secondPlan, secondOut := run()
	if firstPlan.Target != secondPlan.Target || firstPlan.BlockID != secondPlan.BlockID {
		t.Fatalf("plan headers differ: %+v vs %+v", firstPlan, secondPlan)
	}
	if !reflect.DeepEqual(firstPlan.Offsets, secondPlan.Offsets) {
		t.Fatalf("offsets differ: %+v vs %+v", firstPlan.Offsets, secondPlan.Offsets)
	}
	if !reflect.DeepEqual(firstOut, secondOut) {
		t.Fatalf("mixed output differs: %v vs %v", firstOut, secondOut)
	}
}

func TestStatsCountBlocksFramesAndUnaligned(t *testing.T) {
	cfg := impl.CompensatorConfig{
		FramesPerBlock:         16,
		MaxHistorySamples:      1024,
		MaxCompensationSamples: 32,
	}
	c := newCompensator(t, cfg)
	mustRegisterBus(t, c, "bus-a", 64)
	mustRegisterBus(t, c, "bus-b", 96)
	mustRegisterBus(t, c, "bus-c", 128)
	mustBeginBlock(t, c, 1)
	if _, err := c.MixBlock(1); err != nil {
		t.Fatalf("first mix failed: %v", err)
	}
	mustBeginBlock(t, c, 2)
	if _, err := c.MixBlock(2); err != nil {
		t.Fatalf("second mix failed: %v", err)
	}
	stats := c.Stats()
	if stats.Buses != 3 || stats.ActiveBuses != 3 {
		t.Fatalf("bus counts = %+v, want three buses", stats)
	}
	if stats.BlocksBegun != 2 || stats.BlocksMixed != 2 || stats.FramesEmitted != 32 {
		t.Fatalf("block counters = %+v, want two blocks and 32 frames", stats)
	}
	if stats.UnalignedBuses != 2 {
		t.Fatalf("unaligned bus blocks = %d, want 2", stats.UnalignedBuses)
	}
}
