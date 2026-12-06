package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-dev-16"
)

func surroundTestConfig() impl.SurroundConfig {
	return impl.SurroundConfig{
		PointCount:          8,
		RadiusMilli:         1000,
		LeaveGraceFrames:    3,
		MaxRequestsPerFrame: 4,
		RotationStepMilli:   45000,
	}
}

func newSurroundAllocator(t *testing.T, cfg impl.SurroundConfig) *impl.SurroundPointAllocator {
	t.Helper()
	a, err := impl.NewSurroundPointAllocator(cfg)
	if err != nil {
		t.Fatalf("NewSurroundPointAllocator() error = %v", err)
	}
	return a
}

func mustSetSurroundTarget(t *testing.T, a *impl.SurroundPointAllocator, x, y int64, frame int) impl.TargetPose {
	t.Helper()
	pose, err := a.SetTarget(x, y, frame)
	if err != nil {
		t.Fatalf("SetTarget(%d, %d, %d) error = %v", x, y, frame, err)
	}
	return pose
}

func mustClaimSurround(t *testing.T, a *impl.SurroundPointAllocator, frame int, reqs ...impl.ClaimRequest) []impl.RingPoint {
	t.Helper()
	slots, err := a.ClaimFrame(frame, reqs)
	if err != nil {
		t.Fatalf("ClaimFrame(%d, %d requests) error = %v", frame, len(reqs), err)
	}
	return slots
}

func TestSurroundRejectsInvalidConfig(t *testing.T) {
	valid := surroundTestConfig()
	bad := []impl.SurroundConfig{
		{PointCount: 3, RadiusMilli: 1000, MaxRequestsPerFrame: 1},
		{PointCount: 8, RadiusMilli: 0, MaxRequestsPerFrame: 1},
		{PointCount: 8, RadiusMilli: 1000, LeaveGraceFrames: -1, MaxRequestsPerFrame: 1},
		{PointCount: 8, RadiusMilli: 1000, MaxRequestsPerFrame: 0},
		{PointCount: 8, RadiusMilli: 1000, MaxRequestsPerFrame: 1, RotationStepMilli: -1},
	}
	for i, cfg := range bad {
		if _, err := impl.NewSurroundPointAllocator(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("bad config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	a := newSurroundAllocator(t, valid)
	if a.Config() != valid {
		t.Fatalf("Config() = %+v, want %+v", a.Config(), valid)
	}
}

func TestSurroundSetTargetRotationAndFrameOrder(t *testing.T) {
	a := newSurroundAllocator(t, surroundTestConfig())
	if _, err := a.ClaimFrame(0, []impl.ClaimRequest{{UnitID: "unit-a", X: 1000}}); !errors.Is(err, impl.ErrTargetMissing) {
		t.Fatalf("claim without target error = %v, want ErrTargetMissing", err)
	}
	pose := mustSetSurroundTarget(t, a, 0, 0, 10)
	if pose.Frame != 10 || pose.RotationMilli != 0 {
		t.Fatalf("first pose = %+v, want frame 10 and rotation 0", pose)
	}
	x, y, ok := a.PointPosition(0)
	if !ok || x != 1000 || y != 0 {
		t.Fatalf("PointPosition(0) = %d/%d/%v, want 1000/0/true", x, y, ok)
	}
	if _, err := a.SetTarget(0, 0, 9); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("stale target frame error = %v, want ErrFrameOrder", err)
	}
	pose = mustSetSurroundTarget(t, a, 500, 0, 20)
	if pose.Frame != 20 || pose.RotationMilli != 45000 {
		t.Fatalf("moved pose = %+v, want frame 20 and rotation 45000", pose)
	}
	if target := a.Target(); target.X != 500 || target.Y != 0 || target.Frame != 20 {
		t.Fatalf("Target() = %+v, want 500/0 at frame 20", target)
	}
	if _, _, ok := a.PointPosition(8); ok {
		t.Fatal("PointPosition(8) reported a point on an eight point ring")
	}
	if _, _, ok := a.PointPosition(-1); ok {
		t.Fatal("PointPosition(-1) reported a point")
	}
}

func TestSurroundRejectsBadClaims(t *testing.T) {
	a := newSurroundAllocator(t, surroundTestConfig())
	mustSetSurroundTarget(t, a, 0, 0, 0)
	if _, err := a.ClaimFrame(1, []impl.ClaimRequest{{UnitID: " "}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank unit error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.ClaimFrame(1, []impl.ClaimRequest{{UnitID: "unit-a", PreferredIndex: 8}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("out of range preference error = %v, want ErrInvalidRequest", err)
	}
	if _, err := a.ClaimFrame(1, []impl.ClaimRequest{{UnitID: "unit-a"}, {UnitID: "unit-a"}}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("duplicate unit in frame error = %v, want ErrInvalidRequest", err)
	}
	if stats := a.Stats(); stats != (impl.SurroundStats{}) {
		t.Fatalf("stats after rejected claims = %+v, want zero", stats)
	}
}

func TestSurroundClaimNearestPoint(t *testing.T) {
	a := newSurroundAllocator(t, surroundTestConfig())
	mustSetSurroundTarget(t, a, 0, 0, 0)
	slots := mustClaimSurround(t, a, 1, impl.ClaimRequest{UnitID: "unit-a", X: 1000, Y: 0, PreferredIndex: -1})
	if len(slots) != 1 {
		t.Fatalf("granted = %d slots, want 1", len(slots))
	}
	if slots[0].Index != 0 || slots[0].OwnerID != "unit-a" || slots[0].State != impl.PointOccupied {
		t.Fatalf("granted slot = %+v, want unit-a on point 0", slots[0])
	}
	point, ok := a.PointAt(0)
	if !ok || point.OwnerID != "unit-a" {
		t.Fatalf("PointAt(0) = %+v/%v, want unit-a", point, ok)
	}
	held, ok := a.Occupant("unit-a")
	if !ok || held.Index != 0 {
		t.Fatalf("Occupant(unit-a) = %+v/%v, want point 0", held, ok)
	}
	if stats := a.Stats(); stats.Occupied != 1 || stats.Claims != 1 || stats.Waiting != 0 {
		t.Fatalf("stats = %+v, want one occupied point and one claim", stats)
	}
}

func TestSurroundClaimPreferredPoint(t *testing.T) {
	a := newSurroundAllocator(t, surroundTestConfig())
	mustSetSurroundTarget(t, a, 0, 0, 0)
	slots := mustClaimSurround(t, a, 1, impl.ClaimRequest{UnitID: "unit-a", X: 0, Y: 1000, PreferredIndex: 5})
	if len(slots) != 1 || slots[0].Index != 5 {
		t.Fatalf("granted = %+v, want point 5", slots)
	}
}

func TestSurroundTwoUnitsPreferredSamePoint(t *testing.T) {
	a := newSurroundAllocator(t, surroundTestConfig())
	mustSetSurroundTarget(t, a, 0, 0, 0)
	slots := mustClaimSurround(t, a, 1,
		impl.ClaimRequest{UnitID: "unit-far", X: 2000, Y: 2000, PreferredIndex: 1},
		impl.ClaimRequest{UnitID: "unit-near", X: 700, Y: 700, PreferredIndex: 1},
	)
	if len(slots) != 2 {
		t.Fatalf("granted = %d slots, want 2", len(slots))
	}
	byOwner := map[string]impl.RingPoint{}
	for _, slot := range slots {
		byOwner[slot.OwnerID] = slot
	}
	if got := byOwner["unit-near"]; got.Index != 1 {
		t.Fatalf("near unit got point %d, want preferred point 1", got.Index)
	}
	if got := byOwner["unit-far"]; got.Index == 1 {
		t.Fatalf("far unit also got point 1: %+v", got)
	}
	if point, _ := a.PointAt(1); point.OwnerID != "unit-near" {
		t.Fatalf("point 1 owner = %q, want unit-near", point.OwnerID)
	}
}

func TestSurroundUnitCannotClaimTwice(t *testing.T) {
	a := newSurroundAllocator(t, surroundTestConfig())
	mustSetSurroundTarget(t, a, 0, 0, 0)
	mustClaimSurround(t, a, 1, impl.ClaimRequest{UnitID: "unit-a", X: 1000, Y: 0, PreferredIndex: -1})
	if _, err := a.ClaimFrame(2, []impl.ClaimRequest{{UnitID: "unit-a", X: 1000, Y: 0, PreferredIndex: -1}}); !errors.Is(err, impl.ErrUnitBusy) {
		t.Fatalf("second claim error = %v, want ErrUnitBusy", err)
	}
	if stats := a.Stats(); stats.Occupied != 1 || stats.Claims != 1 {
		t.Fatalf("stats after second claim = %+v, want unchanged", stats)
	}
}

func TestSurroundFrameBudgetRejectsWholeFrame(t *testing.T) {
	cfg := surroundTestConfig()
	cfg.MaxRequestsPerFrame = 2
	a := newSurroundAllocator(t, cfg)
	mustSetSurroundTarget(t, a, 0, 0, 0)
	if _, err := a.ClaimFrame(1, []impl.ClaimRequest{
		{UnitID: "unit-a", X: 1000, Y: 0},
		{UnitID: "unit-b", X: 707, Y: 707},
		{UnitID: "unit-c", X: 0, Y: 1000},
	}); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("over budget error = %v, want ErrFrameBudget", err)
	}
	if stats := a.Stats(); stats != (impl.SurroundStats{}) {
		t.Fatalf("stats after over budget frame = %+v, want zero", stats)
	}
	slots := mustClaimSurround(t, a, 1,
		impl.ClaimRequest{UnitID: "unit-a", X: 1000, Y: 0},
		impl.ClaimRequest{UnitID: "unit-b", X: 707, Y: 707},
	)
	if len(slots) != 2 {
		t.Fatalf("granted = %d slots, want 2", len(slots))
	}
	if _, err := a.ClaimFrame(1, []impl.ClaimRequest{{UnitID: "unit-c", X: 0, Y: 1000}}); !errors.Is(err, impl.ErrFrameBudget) {
		t.Fatalf("same frame extra claim error = %v, want ErrFrameBudget", err)
	}
	slots = mustClaimSurround(t, a, 2,
		impl.ClaimRequest{UnitID: "unit-c", X: 0, Y: 1000},
		impl.ClaimRequest{UnitID: "unit-d", X: -707, Y: 707},
	)
	if len(slots) != 2 {
		t.Fatalf("granted after frame advance = %d slots, want 2", len(slots))
	}
	if stats := a.Stats(); stats.Occupied != 4 || stats.Claims != 4 {
		t.Fatalf("stats = %+v, want four occupied points", stats)
	}
}

func TestSurroundWaitingWhenRingFull(t *testing.T) {
	cfg := surroundTestConfig()
	cfg.PointCount = 4
	cfg.MaxRequestsPerFrame = 4
	a := newSurroundAllocator(t, cfg)
	mustSetSurroundTarget(t, a, 0, 0, 0)
	slots := mustClaimSurround(t, a, 1,
		impl.ClaimRequest{UnitID: "unit-a", X: 1000, Y: 0},
		impl.ClaimRequest{UnitID: "unit-b", X: 707, Y: 707},
		impl.ClaimRequest{UnitID: "unit-c", X: 0, Y: 1000},
		impl.ClaimRequest{UnitID: "unit-d", X: -707, Y: 707},
	)
	if len(slots) != 4 {
		t.Fatalf("first frame granted = %d slots, want 4", len(slots))
	}
	waiting := mustClaimSurround(t, a, 2, impl.ClaimRequest{UnitID: "unit-e", X: 1000, Y: 0})
	if len(waiting) != 0 {
		t.Fatalf("waiting unit granted = %+v, want no slot", waiting)
	}
	if stats := a.Stats(); stats.Occupied != 4 || stats.Waiting != 1 || stats.Claims != 4 {
		t.Fatalf("stats = %+v, want four occupied and one waiting", stats)
	}
}

func TestSurroundKeepResetsLeave(t *testing.T) {
	a := newSurroundAllocator(t, surroundTestConfig())
	mustSetSurroundTarget(t, a, 0, 0, 0)
	mustClaimSurround(t, a, 1, impl.ClaimRequest{UnitID: "unit-a", X: 1000, Y: 0})
	if err := a.Leave("unit-a", 5); err != nil {
		t.Fatalf("Leave() error = %v", err)
	}
	point, _ := a.PointAt(0)
	if point.State != impl.PointLeaving || point.ReleaseFrame != 9 {
		t.Fatalf("left point = %+v, want leaving with release frame 9", point)
	}
	if err := a.Keep("unit-a", 6); err != nil {
		t.Fatalf("Keep() error = %v", err)
	}
	point, _ = a.PointAt(0)
	if point.State != impl.PointOccupied || point.ReleaseFrame != 0 {
		t.Fatalf("kept point = %+v, want occupied without release frame", point)
	}
	released, granted, err := a.ReleaseExpired(100)
	if err != nil {
		t.Fatalf("ReleaseExpired() error = %v", err)
	}
	if len(released) != 0 || len(granted) != 0 {
		t.Fatalf("release/ grant = %v/%v, want none", released, granted)
	}
	if _, ok := a.Occupant("unit-a"); !ok {
		t.Fatal("unit-a lost its point after Keep")
	}
	if err := a.Keep("unit-ghost", 7); !errors.Is(err, impl.ErrUnitMissing) {
		t.Fatalf("unknown keep error = %v, want ErrUnitMissing", err)
	}
	if err := a.Leave("unit-ghost", 7); !errors.Is(err, impl.ErrUnitMissing) {
		t.Fatalf("unknown leave error = %v, want ErrUnitMissing", err)
	}
}

func TestSurroundReleaseHonorsGrace(t *testing.T) {
	a := newSurroundAllocator(t, surroundTestConfig())
	mustSetSurroundTarget(t, a, 0, 0, 0)
	mustClaimSurround(t, a, 1, impl.ClaimRequest{UnitID: "unit-a", X: 1000, Y: 0})
	if err := a.Leave("unit-a", 10); err != nil {
		t.Fatalf("Leave() error = %v", err)
	}
	released, _, err := a.ReleaseExpired(13)
	if err != nil {
		t.Fatalf("ReleaseExpired(13) error = %v", err)
	}
	if len(released) != 0 {
		t.Fatalf("release at frame 13 = %v, want none before frame 14", released)
	}
	if point, ok := a.PointAt(0); !ok || point.State != impl.PointLeaving {
		t.Fatalf("point at frame 13 = %+v/%v, want leaving", point, ok)
	}
	released, granted, err := a.ReleaseExpired(14)
	if err != nil {
		t.Fatalf("ReleaseExpired(14) error = %v", err)
	}
	if len(released) != 1 || released[0] != 0 || len(granted) != 0 {
		t.Fatalf("release at frame 14 = %v/%v, want point 0 only", released, granted)
	}
	if _, ok := a.Occupant("unit-a"); ok {
		t.Fatal("unit-a still holds a point after grace release")
	}
	if point, _ := a.PointAt(0); point.State != impl.PointFree || point.OwnerID != "" {
		t.Fatalf("point after release = %+v, want free", point)
	}
	if stats := a.Stats(); stats.Releases != 1 || stats.Leaving != 0 {
		t.Fatalf("stats after release = %+v, want one release", stats)
	}
}

func TestSurroundReleaseFillsWaitingInOrder(t *testing.T) {
	cfg := surroundTestConfig()
	cfg.PointCount = 4
	cfg.MaxRequestsPerFrame = 4
	a := newSurroundAllocator(t, cfg)
	mustSetSurroundTarget(t, a, 0, 0, 0)
	mustClaimSurround(t, a, 1,
		impl.ClaimRequest{UnitID: "unit-a", X: 1000, Y: 0},
		impl.ClaimRequest{UnitID: "unit-b", X: 707, Y: 707},
		impl.ClaimRequest{UnitID: "unit-c", X: 0, Y: 1000},
		impl.ClaimRequest{UnitID: "unit-d", X: -707, Y: 707},
	)
	mustClaimSurround(t, a, 2, impl.ClaimRequest{UnitID: "unit-e", X: 1000, Y: 0})
	mustClaimSurround(t, a, 3, impl.ClaimRequest{UnitID: "unit-f", X: 707, Y: 707})
	if err := a.Leave("unit-a", 4); err != nil {
		t.Fatalf("Leave(unit-a) error = %v", err)
	}
	if err := a.Leave("unit-b", 4); err != nil {
		t.Fatalf("Leave(unit-b) error = %v", err)
	}
	released, granted, err := a.ReleaseExpired(8)
	if err != nil {
		t.Fatalf("ReleaseExpired(8) error = %v", err)
	}
	if len(released) != 2 || released[0] != 0 || released[1] != 1 {
		t.Fatalf("released = %v, want points 0 and 1", released)
	}
	if len(granted) != 2 {
		t.Fatalf("granted = %d slots, want 2", len(granted))
	}
	if granted[0].OwnerID != "unit-e" || granted[0].Index != 0 {
		t.Fatalf("first waiting slot = %+v, want unit-e on point 0", granted[0])
	}
	if granted[1].OwnerID != "unit-f" || granted[1].Index != 1 {
		t.Fatalf("second waiting slot = %+v, want unit-f on point 1", granted[1])
	}
	if stats := a.Stats(); stats.Waiting != 0 || stats.Occupied != 4 {
		t.Fatalf("stats after refill = %+v, want no waiting units", stats)
	}
}

func TestSurroundStatsAndPointAt(t *testing.T) {
	a := newSurroundAllocator(t, surroundTestConfig())
	mustSetSurroundTarget(t, a, 0, 0, 0)
	mustClaimSurround(t, a, 1,
		impl.ClaimRequest{UnitID: "unit-a", X: 1000, Y: 0},
		impl.ClaimRequest{UnitID: "unit-b", X: 0, Y: 1000},
	)
	if stats := a.Stats(); stats != (impl.SurroundStats{Occupied: 2, Claims: 2}) {
		t.Fatalf("stats = %+v, want two occupied points and two claims", stats)
	}
	if _, ok := a.PointAt(99); ok {
		t.Fatal("PointAt(99) reported a point on an eight point ring")
	}
	if _, ok := a.Occupant("unit-ghost"); ok {
		t.Fatal("Occupant reported a missing unit")
	}
}

func TestSurroundConcurrentClaimsKeepSingleOwner(t *testing.T) {
	cfg := surroundTestConfig()
	cfg.MaxRequestsPerFrame = 8
	a := newSurroundAllocator(t, cfg)
	mustSetSurroundTarget(t, a, 0, 0, 0)

	positions := [][2]int64{
		{1000, 0}, {707, 707}, {0, 1000}, {-707, 707},
		{-1000, 0}, {-707, -707}, {0, -1000}, {707, -707},
	}
	var wg sync.WaitGroup
	errs := make(chan error, len(positions))
	for i, pos := range positions {
		wg.Add(1)
		go func(i int, x, y int64) {
			defer wg.Done()
			unitID := "unit-" + string(rune('a'+i))
			_, err := a.ClaimFrame(1, []impl.ClaimRequest{{UnitID: unitID, X: x, Y: y, PreferredIndex: 0}})
			errs <- err
		}(i, pos[0], pos[1])
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent claim error = %v, want nil", err)
		}
	}
	stats := a.Stats()
	if stats.Occupied != 8 || stats.Claims != 8 {
		t.Fatalf("stats = %+v, want eight occupied points", stats)
	}
	seen := map[string]int{}
	owners := 0
	for i := 0; i < 8; i++ {
		point, ok := a.PointAt(i)
		if !ok {
			t.Fatalf("PointAt(%d) missing", i)
		}
		if point.OwnerID == "" {
			t.Fatalf("point %d has no owner", i)
		}
		if other, ok := seen[point.OwnerID]; ok {
			t.Fatalf("owner %q holds both point %d and %d", point.OwnerID, other, i)
		}
		seen[point.OwnerID] = i
		owners++
	}
	if owners != 8 {
		t.Fatalf("owners = %d, want 8", owners)
	}
	if point, _ := a.PointAt(0); point.OwnerID == "" {
		t.Fatal("preferred point 0 ended without an owner")
	}
}

func TestSurroundSnapshotRestoreRoundTrip(t *testing.T) {
	cfg := surroundTestConfig()
	cfg.PointCount = 4
	cfg.MaxRequestsPerFrame = 4
	a := newSurroundAllocator(t, cfg)
	mustSetSurroundTarget(t, a, 0, 0, 0)
	mustClaimSurround(t, a, 1,
		impl.ClaimRequest{UnitID: "unit-a", X: 1000, Y: 0},
		impl.ClaimRequest{UnitID: "unit-b", X: 707, Y: 707},
		impl.ClaimRequest{UnitID: "unit-c", X: 0, Y: 1000},
		impl.ClaimRequest{UnitID: "unit-d", X: -707, Y: 707},
	)
	mustClaimSurround(t, a, 2, impl.ClaimRequest{UnitID: "unit-e", X: 1000, Y: 0})
	if err := a.Leave("unit-a", 4); err != nil {
		t.Fatalf("Leave() error = %v", err)
	}
	before := a.Stats()
	data, err := a.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	restored := newSurroundAllocator(t, cfg)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if restored.Target() != a.Target() {
		t.Fatalf("restored target = %+v, want %+v", restored.Target(), a.Target())
	}
	if restored.Stats() != before {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), before)
	}
	held, ok := restored.Occupant("unit-b")
	if !ok || held.Index != 1 {
		t.Fatalf("restored unit-b = %+v/%v, want point 1", held, ok)
	}
	point, _ := restored.PointAt(0)
	if point.State != impl.PointLeaving || point.ReleaseFrame != 8 {
		t.Fatalf("restored point 0 = %+v, want leaving with release frame 8", point)
	}
	released, granted, err := restored.ReleaseExpired(8)
	if err != nil {
		t.Fatalf("restored ReleaseExpired() error = %v", err)
	}
	if len(released) != 1 || released[0] != 0 || len(granted) != 1 || granted[0].OwnerID != "unit-e" {
		t.Fatalf("restored release = %v/%+v, want point 0 granted to unit-e", released, granted)
	}
	beforeBad := restored.Stats()
	if err := restored.Restore([]byte("not-a-surround-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := restored.Stats(); after != beforeBad {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, beforeBad)
	}
	if _, ok := restored.Occupant("unit-e"); !ok {
		t.Fatal("bad restore dropped the point granted to unit-e")
	}
}
