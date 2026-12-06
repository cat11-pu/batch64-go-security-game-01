package task

import (
	"errors"
	"math"
	"reflect"
	"testing"

	impl "gsb/batch64-go-game-render-01"
)

func newHullBuilder(points, faces int) *impl.ConvexHullIncrementalBuilder {
	return impl.NewConvexHullIncrementalBuilder(impl.HullConfig{
		MaxPointsPerBuild: points,
		MaxFacesPerPoint:  faces,
	})
}

func mustAddHullPoint(t *testing.T, b *impl.ConvexHullIncrementalBuilder, x, y, z float64) int {
	t.Helper()
	index, err := b.AddPoint(impl.Vec3{X: x, Y: y, Z: z})
	if err != nil {
		t.Fatalf("AddPoint(%v, %v, %v) failed: %v", x, y, z, err)
	}
	return index
}

func addHullTetrahedron(t *testing.T, b *impl.ConvexHullIncrementalBuilder) {
	t.Helper()
	mustAddHullPoint(t, b, 0, 0, 0)
	mustAddHullPoint(t, b, 2, 0, 0)
	mustAddHullPoint(t, b, 0, 2, 0)
	mustAddHullPoint(t, b, 0, 0, 2)
}

func hullPositions(points []impl.HullPoint) []impl.Vec3 {
	out := make([]impl.Vec3, len(points))
	for i, p := range points {
		out[i] = p.Position
	}
	return out
}

func checkHullFaceNormals(t *testing.T, faces []impl.HullFace, positions []impl.Vec3) {
	t.Helper()
	var centroid impl.Vec3
	for _, p := range positions {
		centroid.X += p.X
		centroid.Y += p.Y
		centroid.Z += p.Z
	}
	centroid.X /= float64(len(positions))
	centroid.Y /= float64(len(positions))
	centroid.Z /= float64(len(positions))
	for _, face := range faces {
		n := face.Normal
		length := math.Sqrt(n.X*n.X + n.Y*n.Y + n.Z*n.Z)
		if math.Abs(length-1) > 1e-9 {
			t.Fatalf("face %d normal length = %v, want 1", face.ID, length)
		}
		for _, vertex := range face.Vertices {
			if vertex < 0 || vertex >= len(positions) {
				t.Fatalf("face %d has vertex %d outside 0..%d", face.ID, vertex, len(positions)-1)
			}
		}
		if face.Vertices[0] == face.Vertices[1] || face.Vertices[1] == face.Vertices[2] || face.Vertices[0] == face.Vertices[2] {
			t.Fatalf("face %d repeats a vertex: %v", face.ID, face.Vertices)
		}
		var mid impl.Vec3
		for _, vertex := range face.Vertices {
			mid.X += positions[vertex].X
			mid.Y += positions[vertex].Y
			mid.Z += positions[vertex].Z
		}
		mid.X /= 3
		mid.Y /= 3
		mid.Z /= 3
		outward := (mid.X-centroid.X)*n.X + (mid.Y-centroid.Y)*n.Y + (mid.Z-centroid.Z)*n.Z
		if outward <= 1e-9 {
			t.Fatalf("face %d normal points inward, dot = %v", face.ID, outward)
		}
	}
}

func TestNewHullBuilderConfigAndEmptyState(t *testing.T) {
	cfg := impl.HullConfig{MaxPointsPerBuild: 16, MaxFacesPerPoint: 8}
	b := impl.NewConvexHullIncrementalBuilder(cfg)
	if b.Config() != cfg {
		t.Fatalf("Config() = %+v, want %+v", b.Config(), cfg)
	}
	index, err := b.AddPoint(impl.Vec3{X: 1})
	if err != nil || index != 0 {
		t.Fatalf("first AddPoint = %d/%v, want 0/nil", index, err)
	}
	if got := len(b.Faces()); got != 0 {
		t.Fatalf("faces = %d, want 0", got)
	}
	if got := len(b.Pending()); got != 0 {
		t.Fatalf("pending = %d, want 0", got)
	}
	stats := b.Stats()
	if stats.Points != 1 || stats.Faces != 0 || stats.Built || stats.Consumed != 0 {
		t.Fatalf("stats = %+v, want one point and no build progress", stats)
	}
}

func TestAddPointAssignsSequentialIndices(t *testing.T) {
	b := newHullBuilder(16, 8)
	coords := []impl.Vec3{
		{X: 0, Y: 0, Z: 0},
		{X: 1, Y: 0, Z: 0},
		{X: 0, Y: 1, Z: 0},
		{X: 0, Y: 0, Z: 1},
		{X: 2, Y: 3, Z: 4},
	}
	for want, p := range coords {
		index, err := b.AddPoint(p)
		if err != nil {
			t.Fatalf("AddPoint(%+v) failed: %v", p, err)
		}
		if index != want {
			t.Fatalf("AddPoint index = %d, want %d", index, want)
		}
	}
	points := b.Points()
	if len(points) != len(coords) {
		t.Fatalf("points = %d, want %d", len(points), len(coords))
	}
	for i, p := range points {
		if p.Index != i || p.Position != coords[i] {
			t.Fatalf("point %d = %+v, want index %d and %+v", i, p, i, coords[i])
		}
	}
}

func TestAddPointRejectsNonFiniteCoordinates(t *testing.T) {
	b := newHullBuilder(16, 8)
	if _, err := b.AddPoint(impl.Vec3{X: math.NaN()}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("NaN point error = %v, want ErrInvalidInput", err)
	}
	if _, err := b.AddPoint(impl.Vec3{Z: math.Inf(1)}); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("infinite point error = %v, want ErrInvalidInput", err)
	}
	index, err := b.AddPoint(impl.Vec3{X: 1, Y: 2, Z: 3})
	if err != nil || index != 0 {
		t.Fatalf("valid point after rejects = %d/%v, want 0/nil", index, err)
	}
}

func TestBuildRequiresNonCoplanarSeed(t *testing.T) {
	b := newHullBuilder(16, 8)
	mustAddHullPoint(t, b, 0, 0, 0)
	mustAddHullPoint(t, b, 1, 0, 0)
	mustAddHullPoint(t, b, 0, 1, 0)
	stats, err := b.Build()
	if !errors.Is(err, impl.ErrNoSeedTetrahedron) {
		t.Fatalf("Build error = %v, want ErrNoSeedTetrahedron", err)
	}
	if stats.Built || stats.Consumed != 0 || stats.Faces != 0 {
		t.Fatalf("stats = %+v, want no build progress", stats)
	}
	if got := len(b.Pending()); got != 3 {
		t.Fatalf("pending = %d, want 3", got)
	}
}

func TestBuildCreatesOrientedTetrahedron(t *testing.T) {
	b := newHullBuilder(16, 8)
	addHullTetrahedron(t, b)
	stats, err := b.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if !stats.Built || stats.Faces != 4 || stats.Consumed != 4 {
		t.Fatalf("stats = %+v, want built tetrahedron with four consumed points", stats)
	}
	faces := b.Faces()
	if len(faces) != 4 {
		t.Fatalf("faces = %d, want 4", len(faces))
	}
	checkHullFaceNormals(t, faces, hullPositions(b.Points()))
}

func TestHorizonWeldExtendsHullToSixFaces(t *testing.T) {
	b := newHullBuilder(16, 8)
	addHullTetrahedron(t, b)
	mustAddHullPoint(t, b, 2.5, 0.25, 0.25)
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	faces := b.Faces()
	if len(faces) != 6 {
		t.Fatalf("faces = %d, want 6 after welding one visible face", len(faces))
	}
	checkHullFaceNormals(t, faces, hullPositions(b.Points()))
	if stats := b.Stats(); stats.Pending != 0 || stats.Consumed != 5 {
		t.Fatalf("stats = %+v, want no pending point and five consumed points", stats)
	}
}

func TestInteriorPointAddsNoFace(t *testing.T) {
	b := newHullBuilder(16, 8)
	addHullTetrahedron(t, b)
	mustAddHullPoint(t, b, 0.25, 0.25, 0.25)
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if got := len(b.Faces()); got != 4 {
		t.Fatalf("faces = %d, want 4 for an interior point", got)
	}
	if got := len(b.Pending()); got != 0 {
		t.Fatalf("pending = %d, want 0", got)
	}
	if stats := b.Stats(); stats.Consumed != 5 {
		t.Fatalf("consumed = %d, want 5", stats.Consumed)
	}
}

func TestStepSelectsSmallestCandidateIndex(t *testing.T) {
	b := newHullBuilder(16, 16)
	addHullTetrahedron(t, b)
	mustAddHullPoint(t, b, 2.5, 0.25, 0.25)
	mustAddHullPoint(t, b, -1, -1, -1)
	first, err := b.Step()
	if err != nil || first != 4 {
		t.Fatalf("first Step = %d/%v, want 4/nil", first, err)
	}
	second, err := b.Step()
	if err != nil || second != 5 {
		t.Fatalf("second Step = %d/%v, want 5/nil", second, err)
	}
	none, err := b.Step()
	if err != nil || none != -1 {
		t.Fatalf("third Step = %d/%v, want -1/nil", none, err)
	}
	if stats := b.Stats(); stats.Consumed != 6 || stats.Pending != 0 {
		t.Fatalf("stats = %+v, want six consumed points and no pending point", stats)
	}
}

func TestPointBudgetLeavesRemainingPointsPending(t *testing.T) {
	b := newHullBuilder(5, 16)
	addHullTetrahedron(t, b)
	mustAddHullPoint(t, b, 2.5, 0.25, 0.25)
	mustAddHullPoint(t, b, -1, -1, -1)
	mustAddHullPoint(t, b, 0.25, 0.25, 3)
	stats, err := b.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if stats.Consumed != 5 || stats.Faces != 6 {
		t.Fatalf("stats = %+v, want five consumed points and six faces", stats)
	}
	pending := b.Pending()
	if !reflect.DeepEqual(pending, []int{5, 6}) {
		t.Fatalf("pending = %v, want [5 6]", pending)
	}
}

func TestConflictFacesAreSortedAndKnown(t *testing.T) {
	b := newHullBuilder(5, 16)
	addHullTetrahedron(t, b)
	mustAddHullPoint(t, b, 2.5, 0.25, 0.25)
	mustAddHullPoint(t, b, -1, -1, -1)
	mustAddHullPoint(t, b, 0.25, 0.25, 3)
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	processed, err := b.ConflictFaces(4)
	if err != nil {
		t.Fatalf("ConflictFaces(4) failed: %v", err)
	}
	if len(processed) != 0 {
		t.Fatalf("conflicts of a welded point = %v, want empty", processed)
	}
	pending, err := b.ConflictFaces(5)
	if err != nil {
		t.Fatalf("ConflictFaces(5) failed: %v", err)
	}
	if len(pending) == 0 {
		t.Fatal("pending point has no conflict face")
	}
	for i := 1; i < len(pending); i++ {
		if pending[i-1] >= pending[i] {
			t.Fatalf("conflict faces are not ascending: %v", pending)
		}
	}
	if _, err := b.ConflictFaces(99); !errors.Is(err, impl.ErrPointNotFound) {
		t.Fatalf("unknown point error = %v, want ErrPointNotFound", err)
	}
}

func TestFaceBudgetDefersOversizedWeld(t *testing.T) {
	b := newHullBuilder(16, 2)
	addHullTetrahedron(t, b)
	mustAddHullPoint(t, b, -1, -1, -1)
	stats, err := b.Build()
	if err != nil {
		t.Fatalf("Build error = %v, want a normal budget stop", err)
	}
	if stats.Faces != 4 || stats.Deferred != 1 {
		t.Fatalf("stats = %+v, want four unchanged faces and one deferred point", stats)
	}
	if pending := b.Pending(); !reflect.DeepEqual(pending, []int{4}) {
		t.Fatalf("pending = %v, want [4]", pending)
	}
	if _, stepErr := b.Step(); !errors.Is(stepErr, impl.ErrWeldBudget) {
		t.Fatalf("Step error = %v, want ErrWeldBudget", stepErr)
	}
	if got := len(b.Faces()); got != 4 {
		t.Fatalf("faces after deferred weld = %d, want 4", got)
	}
}

func TestBuildIsDeterministicAcrossBuilders(t *testing.T) {
	build := func() *impl.ConvexHullIncrementalBuilder {
		b := newHullBuilder(16, 8)
		addHullTetrahedron(t, b)
		mustAddHullPoint(t, b, 2.5, 0.25, 0.25)
		mustAddHullPoint(t, b, -1, -1, -1)
		mustAddHullPoint(t, b, 0.25, 0.25, 3)
		if _, err := b.Build(); err != nil {
			t.Fatalf("Build failed: %v", err)
		}
		return b
	}
	first := build()
	second := build()
	if !reflect.DeepEqual(first.Faces(), second.Faces()) {
		t.Fatalf("face tables differ:\n%+v\n%+v", first.Faces(), second.Faces())
	}
	if !reflect.DeepEqual(first.Pending(), second.Pending()) {
		t.Fatalf("pending tables differ: %v vs %v", first.Pending(), second.Pending())
	}
}

func TestSnapshotRestorePreservesHullAndPending(t *testing.T) {
	b := newHullBuilder(5, 16)
	addHullTetrahedron(t, b)
	mustAddHullPoint(t, b, 2.5, 0.25, 0.25)
	mustAddHullPoint(t, b, -1, -1, -1)
	mustAddHullPoint(t, b, 0.25, 0.25, 3)
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewConvexHullIncrementalBuilder(impl.HullConfig{})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != b.Config() {
		t.Fatalf("restored config = %+v, want %+v", restored.Config(), b.Config())
	}
	if !reflect.DeepEqual(restored.Faces(), b.Faces()) {
		t.Fatalf("restored faces differ from the source faces")
	}
	if !reflect.DeepEqual(restored.Pending(), b.Pending()) {
		t.Fatalf("restored pending = %v, want %v", restored.Pending(), b.Pending())
	}
	if restored.Stats() != b.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), b.Stats())
	}
	next, err := restored.Step()
	if err != nil || next != 5 {
		t.Fatalf("Step after restore = %d/%v, want 5/nil", next, err)
	}
}

func TestRestoreRejectsMalformedPayloadAndKeepsState(t *testing.T) {
	b := newHullBuilder(16, 8)
	addHullTetrahedron(t, b)
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	beforeFaces := b.Faces()
	beforeStats := b.Stats()
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if !reflect.DeepEqual(b.Faces(), beforeFaces) || b.Stats() != beforeStats {
		t.Fatal("a rejected restore changed the current hull state")
	}
}

func TestResetClearsHullState(t *testing.T) {
	cfg := impl.HullConfig{MaxPointsPerBuild: 16, MaxFacesPerPoint: 8}
	b := impl.NewConvexHullIncrementalBuilder(cfg)
	addHullTetrahedron(t, b)
	if _, err := b.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if err := b.Reset(); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if len(b.Faces()) != 0 || len(b.Points()) != 0 || len(b.Pending()) != 0 {
		t.Fatalf("state after reset: %d faces, %d points, %d pending", len(b.Faces()), len(b.Points()), len(b.Pending()))
	}
	if stats := b.Stats(); stats != (impl.HullStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", stats)
	}
	if b.Config() != cfg {
		t.Fatalf("config after reset = %+v, want %+v", b.Config(), cfg)
	}
}
