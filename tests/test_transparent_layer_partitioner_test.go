package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-game-render-10"
)

func layerConfig() impl.LayerConfig {
	return impl.LayerConfig{
		MaxFacesPerLayer: 8,
		MaxLayers:        8,
	}
}

func newPartitioner(cfg impl.LayerConfig) *impl.TransparentLayerPartitioner {
	return impl.NewTransparentLayerPartitioner(cfg)
}

func quad(id int, minX, minY, maxX, maxY, near, far float64) impl.TransparentFace {
	return impl.TransparentFace{
		ID:        id,
		MinX:      minX,
		MinY:      minY,
		MaxX:      maxX,
		MaxY:      maxY,
		DepthNear: near,
		DepthFar:  far,
	}
}

func mustFace(t *testing.T, p *impl.TransparentLayerPartitioner, face impl.TransparentFace) {
	t.Helper()
	if err := p.AddFace(face); err != nil {
		t.Fatalf("AddFace(%+v) failed: %v", face, err)
	}
}

func mustBuild(t *testing.T, p *impl.TransparentLayerPartitioner) impl.LayerLayout {
	t.Helper()
	layout, err := p.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	return layout
}

func TestAddFaceValidates(t *testing.T) {
	p := newPartitioner(layerConfig())
	if err := p.AddFace(quad(0, 0, 0, 10, 10, 1, 2)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero face id error = %v, want ErrInvalidRequest", err)
	}
	if err := p.AddFace(quad(1, 5, 0, 5, 10, 1, 2)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty width error = %v, want ErrInvalidRequest", err)
	}
	if err := p.AddFace(quad(1, 0, 0, 10, 10, 2, 2)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty depth interval error = %v, want ErrInvalidRequest", err)
	}
	mustFace(t, p, quad(1, 0, 0, 10, 10, 1, 2))
	if err := p.AddFace(quad(1, 20, 20, 30, 30, 3, 4)); !errors.Is(err, impl.ErrFaceExists) {
		t.Fatalf("duplicate face error = %v, want ErrFaceExists", err)
	}
	if got := p.FaceCount(); got != 1 {
		t.Fatalf("face count = %d, want 1", got)
	}
}

func TestRemoveFace(t *testing.T) {
	p := newPartitioner(layerConfig())
	mustFace(t, p, quad(1, 0, 0, 10, 10, 1, 2))
	if _, ok := p.Face(1); !ok {
		t.Fatal("Face(1) is missing after registration")
	}
	if err := p.RemoveFace(1); err != nil {
		t.Fatalf("RemoveFace(1) failed: %v", err)
	}
	if _, ok := p.Face(1); ok {
		t.Fatal("Face(1) still exists after removal")
	}
	if got := p.FaceCount(); got != 0 {
		t.Fatalf("face count = %d, want 0", got)
	}
	if err := p.RemoveFace(1); !errors.Is(err, impl.ErrFaceMissing) {
		t.Fatalf("second removal error = %v, want ErrFaceMissing", err)
	}
}

func TestOverlapsRequiresRectAndDepth(t *testing.T) {
	p := newPartitioner(layerConfig())
	mustFace(t, p, quad(1, 0, 0, 10, 10, 1, 2))
	mustFace(t, p, quad(2, 5, 5, 15, 15, 3, 4))
	mustFace(t, p, quad(3, 20, 20, 30, 30, 1.5, 2.5))
	mustFace(t, p, quad(4, 5, 5, 8, 8, 1.5, 1.8))
	cases := []struct {
		a, b int
		want bool
	}{
		{1, 2, false},
		{1, 3, false},
		{1, 4, true},
		{2, 4, false},
	}
	for _, tc := range cases {
		got, err := p.Overlaps(tc.a, tc.b)
		if err != nil {
			t.Fatalf("Overlaps(%d, %d) failed: %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Fatalf("Overlaps(%d, %d) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestOverlapsUnknownFaceFails(t *testing.T) {
	p := newPartitioner(layerConfig())
	mustFace(t, p, quad(1, 0, 0, 10, 10, 1, 2))
	if _, err := p.Overlaps(1, 9); !errors.Is(err, impl.ErrFaceMissing) {
		t.Fatalf("unknown second face error = %v, want ErrFaceMissing", err)
	}
	if _, err := p.Overlaps(9, 1); !errors.Is(err, impl.ErrFaceMissing) {
		t.Fatalf("unknown first face error = %v, want ErrFaceMissing", err)
	}
}

func TestBuildSeparatesDepthOverlappingFaces(t *testing.T) {
	p := newPartitioner(layerConfig())
	mustFace(t, p, quad(1, 0, 0, 10, 10, 1, 3))
	mustFace(t, p, quad(2, 5, 5, 15, 15, 2, 4))
	layout := mustBuild(t, p)
	if !reflect.DeepEqual(layout.Layers, [][]int{{1}, {2}}) {
		t.Fatalf("layers = %v, want [[1] [2]]", layout.Layers)
	}
	if layout.EdgeCount != 1 {
		t.Fatalf("edge count = %d, want 1", layout.EdgeCount)
	}
	if layer, ok := p.LayerOf(2); !ok || layer != 1 {
		t.Fatalf("LayerOf(2) = %d/%v, want layer 1", layer, ok)
	}
}

func TestBuildKeepsDepthDisjointFacesTogether(t *testing.T) {
	p := newPartitioner(layerConfig())
	mustFace(t, p, quad(1, 0, 0, 10, 10, 1, 2))
	mustFace(t, p, quad(2, 5, 5, 15, 15, 3, 4))
	layout := mustBuild(t, p)
	if !reflect.DeepEqual(layout.Layers, [][]int{{1, 2}}) {
		t.Fatalf("layers = %v, want [[1 2]]", layout.Layers)
	}
	if layout.EdgeCount != 0 {
		t.Fatalf("edge count = %d, want 0", layout.EdgeCount)
	}
}

func TestBuildLayerOrderByDegreeThenID(t *testing.T) {
	p := newPartitioner(layerConfig())
	mustFace(t, p, quad(1, 0, 0, 50, 50, 1, 2))
	mustFace(t, p, quad(2, 5, 5, 10, 10, 1.5, 1.8))
	mustFace(t, p, quad(3, 20, 20, 25, 25, 1.5, 1.8))
	layout := mustBuild(t, p)
	if !reflect.DeepEqual(layout.Layers, [][]int{{1}, {2, 3}}) {
		t.Fatalf("layers = %v, want [[1] [2 3]]", layout.Layers)
	}
	if layout.EdgeCount != 2 {
		t.Fatalf("edge count = %d, want 2", layout.EdgeCount)
	}
}

func TestPerLayerCapSpillsToNewLayer(t *testing.T) {
	cfg := layerConfig()
	cfg.MaxFacesPerLayer = 1
	p := newPartitioner(cfg)
	mustFace(t, p, quad(1, 0, 0, 1, 1, 1, 2))
	mustFace(t, p, quad(2, 10, 10, 11, 11, 1, 2))
	mustFace(t, p, quad(3, 20, 20, 21, 21, 1, 2))
	layout := mustBuild(t, p)
	if !reflect.DeepEqual(layout.Layers, [][]int{{1}, {2}, {3}}) {
		t.Fatalf("layers = %v, want one face per layer", layout.Layers)
	}
}

func TestLayerLimitRollsBack(t *testing.T) {
	cfg := layerConfig()
	cfg.MaxFacesPerLayer = 1
	cfg.MaxLayers = 2
	p := newPartitioner(cfg)
	mustFace(t, p, quad(1, 0, 0, 1, 1, 1, 2))
	mustFace(t, p, quad(2, 10, 10, 11, 11, 1, 2))
	before := mustBuild(t, p)
	mustFace(t, p, quad(3, 20, 20, 21, 21, 1, 2))
	mustFace(t, p, quad(4, 30, 30, 31, 31, 1, 2))
	if _, err := p.Build(); !errors.Is(err, impl.ErrLayerLimit) {
		t.Fatalf("over layer limit error = %v, want ErrLayerLimit", err)
	}
	if got := p.Layout(); !reflect.DeepEqual(got, before) {
		t.Fatalf("layout after failed build = %v, want %v", got, before)
	}
	if _, ok := p.LayerOf(3); ok {
		t.Fatal("LayerOf reports a face from the failed build")
	}
	stats := p.Stats()
	if stats.Faces != 4 || stats.Layers != 2 || !stats.Committed {
		t.Fatalf("stats after failed build = %+v, want four faces and the two committed layers", stats)
	}
}

func TestBuildEmpty(t *testing.T) {
	p := newPartitioner(layerConfig())
	layout := mustBuild(t, p)
	if len(layout.Layers) != 0 || len(layout.Reasons) != 0 || layout.EdgeCount != 0 {
		t.Fatalf("empty layout = %+v, want no layers and no edges", layout)
	}
	stats := p.Stats()
	if stats.Faces != 0 || stats.Layers != 0 {
		t.Fatalf("stats after empty build = %+v, want an empty layout", stats)
	}
}

func TestOddCycleMergesComponent(t *testing.T) {
	p := newPartitioner(layerConfig())
	mustFace(t, p, quad(1, 0, 0, 10, 10, 1, 3))
	mustFace(t, p, quad(2, 5, 5, 15, 15, 1.5, 3.5))
	mustFace(t, p, quad(3, 8, 8, 18, 18, 1.2, 2.2))
	layout := mustBuild(t, p)
	if !reflect.DeepEqual(layout.Layers, [][]int{{1, 2, 3}}) {
		t.Fatalf("layers = %v, want one merged layer", layout.Layers)
	}
	if len(layout.Reasons) != 1 || layout.Reasons[0] == "" {
		t.Fatalf("reasons = %v, want one recorded merge reason", layout.Reasons)
	}
	if got := p.Stats().MergedLayers; got != 1 {
		t.Fatalf("merged layers = %d, want 1", got)
	}
	if layer, ok := p.LayerOf(3); !ok || layer != 0 {
		t.Fatalf("LayerOf(3) = %d/%v, want layer 0", layer, ok)
	}
}

func TestLayerOfAfterBuild(t *testing.T) {
	p := newPartitioner(layerConfig())
	if _, ok := p.LayerOf(1); ok {
		t.Fatal("LayerOf answered before the first build")
	}
	mustFace(t, p, quad(1, 0, 0, 1, 1, 1, 2))
	mustFace(t, p, quad(2, 10, 10, 11, 11, 1, 2))
	mustBuild(t, p)
	for _, id := range []int{1, 2} {
		if layer, ok := p.LayerOf(id); !ok || layer != 0 {
			t.Fatalf("LayerOf(%d) = %d/%v, want layer 0", id, layer, ok)
		}
	}
	if _, ok := p.LayerOf(99); ok {
		t.Fatal("LayerOf accepted an unknown face")
	}
}

func TestStatsReportsCounts(t *testing.T) {
	p := newPartitioner(layerConfig())
	mustFace(t, p, quad(1, 0, 0, 10, 10, 1, 2))
	mustFace(t, p, quad(2, 5, 5, 15, 15, 1.5, 2.5))
	mustFace(t, p, quad(3, 12, 0, 20, 10, 2.2, 2.8))
	mustBuild(t, p)
	stats := p.Stats()
	if stats.Faces != 3 || stats.Layers != 2 || stats.Edges != 2 {
		t.Fatalf("stats = %+v, want three faces, two layers and two edges", stats)
	}
	if stats.MergedLayers != 0 || !stats.Committed {
		t.Fatalf("stats = %+v, want no merges and a committed layout", stats)
	}
}

func TestSnapshotRestorePreservesLayout(t *testing.T) {
	p := newPartitioner(layerConfig())
	mustFace(t, p, quad(1, 0, 0, 50, 50, 1, 2))
	mustFace(t, p, quad(2, 5, 5, 10, 10, 1.5, 1.8))
	mustFace(t, p, quad(3, 20, 20, 25, 25, 1.5, 1.8))
	layoutBefore := mustBuild(t, p)
	data, err := p.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPartitioner(layerConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Layout(); !reflect.DeepEqual(got, layoutBefore) {
		t.Fatalf("restored layout = %v, want %v", got, layoutBefore)
	}
	if got := restored.FaceCount(); got != 3 {
		t.Fatalf("restored face count = %d, want 3", got)
	}
	again := mustBuild(t, restored)
	if !reflect.DeepEqual(again, layoutBefore) {
		t.Fatalf("layout rebuilt after restore = %v, want %v", again, layoutBefore)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	p := newPartitioner(layerConfig())
	mustFace(t, p, quad(1, 0, 0, 10, 10, 1, 2))
	mustFace(t, p, quad(2, 20, 20, 30, 30, 1, 2))
	before := mustBuild(t, p)
	if err := p.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := p.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if got := p.Layout(); !reflect.DeepEqual(got, before) {
		t.Fatalf("layout after bad restore = %v, want %v", got, before)
	}
	if got := p.FaceCount(); got != 2 {
		t.Fatalf("face count after bad restore = %d, want 2", got)
	}
}
