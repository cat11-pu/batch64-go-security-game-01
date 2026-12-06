package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-game-dev-03"
)

func knockConfig() impl.KnockConfig {
	return impl.KnockConfig{
		FieldLength:        20,
		MaxChainDepth:      3,
		MaxFrameDistance:   6,
		ReflectionPermille: 500,
	}
}

func newResolver() *impl.KnockbackChainResolver {
	return impl.NewKnockbackChainResolver(knockConfig())
}

func mustBody(t *testing.T, r *impl.KnockbackChainResolver, bodyID string, mass, position int) {
	t.Helper()
	if err := r.RegisterBody(bodyID, mass, position); err != nil {
		t.Fatalf("RegisterBody(%q, %d, %d) failed: %v", bodyID, mass, position, err)
	}
}

func mustResolve(t *testing.T, r *impl.KnockbackChainResolver, requests []impl.KnockRequest) impl.FrameReport {
	t.Helper()
	report, err := r.ResolveFrame(requests)
	if err != nil {
		t.Fatalf("ResolveFrame failed: %v", err)
	}
	return report
}

func bodyPosition(t *testing.T, r *impl.KnockbackChainResolver, bodyID string) int {
	t.Helper()
	body, ok := r.Body(bodyID)
	if !ok {
		t.Fatalf("Body(%q) not found", bodyID)
	}
	return body.Position
}

func TestRegisterBodyValidatesAndRejectsDuplicates(t *testing.T) {
	r := newResolver()
	if err := r.RegisterBody(" ", 10, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank body error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterBody("s", 0, 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero mass error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RegisterBody("s", 10, -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative position error = %v, want ErrInvalidRequest", err)
	}
	mustBody(t, r, "s", 10, 0)
	if err := r.RegisterBody("s", 10, 1); !errors.Is(err, impl.ErrBodyExists) {
		t.Fatalf("duplicate body error = %v, want ErrBodyExists", err)
	}
}

func TestSetPositionAndBodyLookup(t *testing.T) {
	r := newResolver()
	if r.Config().FieldLength != 20 || r.Config().MaxFrameDistance != 6 {
		t.Fatalf("Config = %+v, want field 20 and max distance 6", r.Config())
	}
	if err := r.SetPosition("ghost", 1); !errors.Is(err, impl.ErrBodyNotFound) {
		t.Fatalf("unknown body position error = %v, want ErrBodyNotFound", err)
	}
	mustBody(t, r, "a", 10, 3)
	body, ok := r.Body("a")
	if !ok || body.Mass != 10 || body.Position != 3 {
		t.Fatalf("Body = %+v/%v, want mass 10 at position 3", body, ok)
	}
	if err := r.SetPosition("a", 21); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("out of field position error = %v, want ErrInvalidRequest", err)
	}
	if err := r.SetPosition("a", 4); err != nil {
		t.Fatalf("valid SetPosition failed: %v", err)
	}
	if got := bodyPosition(t, r, "a"); got != 4 {
		t.Fatalf("position after SetPosition = %d, want 4", got)
	}
}

func TestSinglePushUsesImpulseOverMass(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 10, 3)
	report := mustResolve(t, r, []impl.KnockRequest{{SourceSeq: 1, SourceID: "s", TargetID: "a", Impulse: 20}})
	if len(report.Steps) != 1 {
		t.Fatalf("steps = %d, want 1", len(report.Steps))
	}
	step := report.Steps[0]
	if step.From != 3 || step.To != 5 || step.Impulse != 20 {
		t.Fatalf("step = %+v, want 3 -> 5 with impulse 20", step)
	}
	if report.Moved != 1 || report.Chains != 1 {
		t.Fatalf("frame report = %+v, want one moved body and one chain", report)
	}
	if got := bodyPosition(t, r, "a"); got != 5 {
		t.Fatalf("target position = %d, want 5", got)
	}
}

func TestHeavierBodyMovesLessForSameImpulse(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "light", 5, 3)
	mustBody(t, r, "heavy", 20, 10)
	report := mustResolve(t, r, []impl.KnockRequest{
		{SourceSeq: 1, SourceID: "s", TargetID: "light", Impulse: 20},
		{SourceSeq: 2, SourceID: "s", TargetID: "heavy", Impulse: 20},
	})
	if got := bodyPosition(t, r, "light"); got != 7 {
		t.Fatalf("light position = %d, want 7", got)
	}
	if got := bodyPosition(t, r, "heavy"); got != 11 {
		t.Fatalf("heavy position = %d, want 11", got)
	}
	if report.Moved != 2 {
		t.Fatalf("moved bodies = %d, want 2", report.Moved)
	}
}

func TestFrameDistanceIsCapped(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 5, 3)
	mustResolve(t, r, []impl.KnockRequest{{SourceSeq: 1, SourceID: "s", TargetID: "a", Impulse: 100}})
	if got := bodyPosition(t, r, "a"); got != 9 {
		t.Fatalf("position after clamped push = %d, want 9", got)
	}
}

func TestChainStopsAtContactAndContinues(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 10, 3)
	mustBody(t, r, "b", 10, 6)
	report := mustResolve(t, r, []impl.KnockRequest{{SourceSeq: 1, SourceID: "s", TargetID: "a", Impulse: 30}})
	if len(report.Steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(report.Steps))
	}
	if report.Steps[0].CollidedWith != "b" || report.Steps[0].To != 5 {
		t.Fatalf("first step = %+v, want contact with b at position 5", report.Steps[0])
	}
	if report.Steps[1].From != 6 || report.Steps[1].To != 7 {
		t.Fatalf("second step = %+v, want b to move 6 -> 7", report.Steps[1])
	}
	if got := bodyPosition(t, r, "b"); got != 7 {
		t.Fatalf("b position = %d, want 7", got)
	}
}

func TestChainSplitsImpulseByMass(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 10, 3)
	mustBody(t, r, "b", 5, 6)
	report := mustResolve(t, r, []impl.KnockRequest{{SourceSeq: 1, SourceID: "s", TargetID: "a", Impulse: 30}})
	if len(report.Steps) != 2 {
		t.Fatalf("steps = %d, want 2", len(report.Steps))
	}
	if report.Steps[0].Retained != 10 {
		t.Fatalf("retained impulse = %d, want 10", report.Steps[0].Retained)
	}
	if report.Steps[1].Impulse != 20 || report.Steps[1].To != 10 {
		t.Fatalf("second step = %+v, want impulse 20 and landing position 10", report.Steps[1])
	}
	if got := bodyPosition(t, r, "b"); got != 10 {
		t.Fatalf("b position = %d, want 10", got)
	}
}

func TestChainDepthLimitStopsTransfer(t *testing.T) {
	cfg := knockConfig()
	cfg.MaxChainDepth = 1
	r := impl.NewKnockbackChainResolver(cfg)
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 10, 1)
	mustBody(t, r, "b", 10, 3)
	mustBody(t, r, "c", 10, 5)
	report := mustResolve(t, r, []impl.KnockRequest{{SourceSeq: 1, SourceID: "s", TargetID: "a", Impulse: 40}})
	if report.DepthLimited == 0 {
		t.Fatalf("frame report = %+v, want a depth limited chain", report)
	}
	if got := bodyPosition(t, r, "b"); got != 3 {
		t.Fatalf("b position = %d, want 3 because the chain stopped", got)
	}
	if got := bodyPosition(t, r, "c"); got != 5 {
		t.Fatalf("c position = %d, want 5", got)
	}
}

func TestBoundaryReflectionEndsChain(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 10, 18)
	report := mustResolve(t, r, []impl.KnockRequest{{SourceSeq: 1, SourceID: "s", TargetID: "a", Impulse: 40}})
	if len(report.Steps) != 1 {
		t.Fatalf("steps = %d, want exactly one boundary step", len(report.Steps))
	}
	step := report.Steps[0]
	if !step.Boundary || !step.Reflected {
		t.Fatalf("boundary step = %+v, want boundary and reflected flags", step)
	}
	if got := bodyPosition(t, r, "a"); got != 19 {
		t.Fatalf("reflected position = %d, want 19", got)
	}
}

func TestFrameResolvesRequestsBySourceSeq(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s1", 10, 0)
	mustBody(t, r, "a", 10, 3)
	mustBody(t, r, "s2", 10, 20)
	mustBody(t, r, "b", 10, 17)
	report := mustResolve(t, r, []impl.KnockRequest{
		{SourceSeq: 5, SourceID: "s2", TargetID: "b", Impulse: 20},
		{SourceSeq: 2, SourceID: "s1", TargetID: "a", Impulse: 20},
	})
	if len(report.Steps) != 2 || report.Steps[0].BodyID != "a" || report.Steps[1].BodyID != "b" {
		t.Fatalf("step order = %+v, want a before b", report.Steps)
	}
	if got := bodyPosition(t, r, "a"); got != 5 {
		t.Fatalf("a position = %d, want 5", got)
	}
	if got := bodyPosition(t, r, "b"); got != 15 {
		t.Fatalf("b position = %d, want 15", got)
	}
}

func TestResolvedBodyIsRejectedByNextChain(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 10, 3)
	report := mustResolve(t, r, []impl.KnockRequest{
		{SourceSeq: 1, SourceID: "s", TargetID: "a", Impulse: 20},
		{SourceSeq: 2, SourceID: "s", TargetID: "a", Impulse: 20},
	})
	if report.Rejected != 1 || report.Chains != 1 {
		t.Fatalf("frame report = %+v, want one rejected chain", report)
	}
	if got := bodyPosition(t, r, "a"); got != 5 {
		t.Fatalf("a position = %d, want only the first push applied", got)
	}
}

func TestInvalidRequestLeavesPositionsUntouched(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 10, 3)
	mustBody(t, r, "b", 10, 10)
	if _, err := r.ResolveFrame([]impl.KnockRequest{
		{SourceSeq: 1, SourceID: "s", TargetID: "a", Impulse: 20},
		{SourceSeq: 2, SourceID: "s", TargetID: "ghost", Impulse: 20},
	}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("unknown target frame error = %v, want ErrInvalidRequest", err)
	}
	if got := bodyPosition(t, r, "a"); got != 3 {
		t.Fatalf("a position after invalid frame = %d, want 3", got)
	}
	if got := bodyPosition(t, r, "b"); got != 10 {
		t.Fatalf("b position after invalid frame = %d, want 10", got)
	}
}

func TestOccupiedPositionIsRejected(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 10, 3)
	if err := r.RegisterBody("b", 10, 3); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("occupied registration error = %v, want ErrInvalidRequest", err)
	}
	if err := r.SetPosition("a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("occupied position move error = %v, want ErrInvalidRequest", err)
	}
	if got := bodyPosition(t, r, "a"); got != 3 {
		t.Fatalf("a position after rejected move = %d, want 3", got)
	}
}

func TestStatsAndLastFrame(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 10, 3)
	mustBody(t, r, "b", 10, 10)
	mustResolve(t, r, []impl.KnockRequest{{SourceSeq: 1, SourceID: "s", TargetID: "a", Impulse: 20}})
	stats := r.Stats()
	if stats.Bodies != 3 || stats.Chains != 1 || stats.BoundaryBounces != 0 {
		t.Fatalf("Stats = %+v, want three bodies and one chain", stats)
	}
	report, ok := r.LastFrame()
	if !ok || report.Moved != 1 || len(report.Steps) != 1 {
		t.Fatalf("LastFrame = %+v/%v, want the single push", report, ok)
	}
	bodies := r.Bodies()
	if len(bodies) != 3 || bodies[0].BodyID != "a" || bodies[1].BodyID != "b" || bodies[2].BodyID != "s" {
		t.Fatalf("Bodies = %+v, want ascending identifiers", bodies)
	}
}

func TestSnapshotRestoreKeepsPositions(t *testing.T) {
	r := newResolver()
	mustBody(t, r, "s", 10, 0)
	mustBody(t, r, "a", 10, 3)
	mustResolve(t, r, []impl.KnockRequest{{SourceSeq: 1, SourceID: "s", TargetID: "a", Impulse: 20}})
	data, err := r.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newResolver()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := bodyPosition(t, restored, "a"); got != 5 {
		t.Fatalf("restored position = %d, want 5", got)
	}
	if stats := restored.Stats(); stats.Bodies != 2 || stats.Chains != 1 {
		t.Fatalf("restored stats = %+v, want two bodies and one chain", stats)
	}
	if err := restored.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("bad restore error = %v, want ErrBadSnapshot", err)
	}
	if got := bodyPosition(t, restored, "a"); got != 5 {
		t.Fatalf("position after bad restore = %d, want 5", got)
	}
}
