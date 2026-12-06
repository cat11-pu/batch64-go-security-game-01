package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-game-other-02"
)

func stageGateConfig(required []string, maxObjects, maxSnapshots int) impl.StageGateConfig {
	return impl.StageGateConfig{
		CategoryBudgets:      map[string]int{"terrain": 4, "hazard": 2, "prop": 2},
		RequiredCategories:   required,
		MaxObjectsPerStage:   maxObjects,
		MaxSnapshotsPerStage: maxSnapshots,
	}
}

func newStageGate(required []string, maxObjects, maxSnapshots int) *impl.CustomStageGate {
	return impl.NewCustomStageGate(stageGateConfig(required, maxObjects, maxSnapshots))
}

func mustCreateStage(t *testing.T, g *impl.CustomStageGate, stageID string, width, height int) {
	t.Helper()
	if err := g.CreateDraft(stageID, width, height); err != nil {
		t.Fatalf("CreateDraft(%q) failed: %v", stageID, err)
	}
}

func mustPlaceStageObject(t *testing.T, g *impl.CustomStageGate, stageID string, placement impl.StagePlacement) {
	t.Helper()
	if err := g.PlaceObject(stageID, placement); err != nil {
		t.Fatalf("PlaceObject(%q, %+v) failed: %v", stageID, placement, err)
	}
}

func mustStagePoints(t *testing.T, g *impl.CustomStageGate, stageID string, spawn, goal impl.Point) {
	t.Helper()
	if err := g.SetSpawn(stageID, spawn); err != nil {
		t.Fatalf("SetSpawn(%q) failed: %v", stageID, err)
	}
	if err := g.SetGoal(stageID, goal); err != nil {
		t.Fatalf("SetGoal(%q) failed: %v", stageID, err)
	}
}

func TestCreateDraftValidation(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 20, 4)
	if err := g.CreateDraft(" ", 4, 4); !errors.Is(err, impl.ErrInvalidStage) {
		t.Fatalf("blank stage error = %v, want ErrInvalidStage", err)
	}
	if err := g.CreateDraft("stage-a", 0, 4); !errors.Is(err, impl.ErrInvalidStage) {
		t.Fatalf("zero width error = %v, want ErrInvalidStage", err)
	}
	if err := g.CreateDraft("stage-a", 4, 0); !errors.Is(err, impl.ErrInvalidStage) {
		t.Fatalf("zero height error = %v, want ErrInvalidStage", err)
	}
	mustCreateStage(t, g, "stage-a", 4, 4)
	if err := g.CreateDraft("stage-a", 4, 4); !errors.Is(err, impl.ErrStageExists) {
		t.Fatalf("duplicate stage error = %v, want ErrStageExists", err)
	}
	if _, ok := g.Draft("stage-ghost"); ok {
		t.Fatal("Draft reported an unknown stage")
	}
	if err := g.SetSpawn("stage-ghost", impl.Point{X: 0, Y: 0}); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("unknown stage spawn error = %v, want ErrStageNotFound", err)
	}
	if err := g.PlaceObject("stage-ghost", impl.StagePlacement{ID: "p1", Category: "terrain"}); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("unknown stage placement error = %v, want ErrStageNotFound", err)
	}
}

func TestDraftEditingAndCopyIsolation(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 20, 4)
	mustCreateStage(t, g, "stage-a", 4, 4)
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "prop", X: 1, Y: 1})
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 3}, impl.Point{X: 3, Y: 3})
	draft, ok := g.Draft("stage-a")
	if !ok || len(draft.Placements) != 1 || draft.Placements[0].ID != "p1" {
		t.Fatalf("draft = %+v/%v, want one placement", draft, ok)
	}
	if draft.Spawn != (impl.Point{X: 0, Y: 3}) || draft.Goal != (impl.Point{X: 3, Y: 3}) {
		t.Fatalf("draft points = %+v/%+v, want spawn (0,3) and goal (3,3)", draft.Spawn, draft.Goal)
	}
	draft.Placements[0].X = 99
	again, _ := g.Draft("stage-a")
	if again.Placements[0].X != 1 {
		t.Fatalf("stored placement X = %d after mutating a copy, want 1", again.Placements[0].X)
	}
}

func TestPlaceObjectValidation(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 20, 4)
	mustCreateStage(t, g, "stage-a", 4, 4)
	if err := g.PlaceObject("stage-a", impl.StagePlacement{ID: " ", Category: "terrain"}); !errors.Is(err, impl.ErrInvalidPlacement) {
		t.Fatalf("blank placement error = %v, want ErrInvalidPlacement", err)
	}
	if err := g.PlaceObject("stage-a", impl.StagePlacement{ID: "p1", Category: "water"}); !errors.Is(err, impl.ErrUnknownCategory) {
		t.Fatalf("unknown category error = %v, want ErrUnknownCategory", err)
	}
	if err := g.PlaceObject("stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: -1}); !errors.Is(err, impl.ErrInvalidPlacement) {
		t.Fatalf("negative coordinate error = %v, want ErrInvalidPlacement", err)
	}
	if err := g.PlaceObject("stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 4}); !errors.Is(err, impl.ErrInvalidPlacement) {
		t.Fatalf("out of grid error = %v, want ErrInvalidPlacement", err)
	}
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 1, Y: 1})
	if err := g.PlaceObject("stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 2, Y: 2}); !errors.Is(err, impl.ErrDuplicatePlacement) {
		t.Fatalf("duplicate placement error = %v, want ErrDuplicatePlacement", err)
	}
}

func TestCategoryBudgetRejectsPlacement(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 20, 4)
	mustCreateStage(t, g, "stage-a", 4, 4)
	for i := 0; i < 4; i++ {
		mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "terrain-" + string(rune('a'+i)), Category: "terrain", X: i, Y: 0})
	}
	if err := g.PlaceObject("stage-a", impl.StagePlacement{ID: "terrain-e", Category: "terrain", X: 0, Y: 1}); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("category budget error = %v, want ErrBudgetExceeded", err)
	}
	if err := g.RemoveObject("stage-a", "terrain-a"); err != nil {
		t.Fatalf("RemoveObject failed: %v", err)
	}
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "terrain-e", Category: "terrain", X: 0, Y: 1})
}

func TestPublishRejectsTotalObjectBudget(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 2, 4)
	mustCreateStage(t, g, "stage-a", 4, 4)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 3}, impl.Point{X: 3, Y: 3})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 0, Y: 0})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p2", Category: "hazard", X: 1, Y: 0})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p3", Category: "prop", X: 2, Y: 0})
	if _, err := g.Publish("stage-a"); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("publish over the total budget error = %v, want ErrBudgetExceeded", err)
	}
}

func TestPublishRequiresRequiredCategory(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 10, 4)
	mustCreateStage(t, g, "stage-a", 4, 4)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 0}, impl.Point{X: 3, Y: 3})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "prop", X: 1, Y: 1})
	if _, err := g.Publish("stage-a"); !errors.Is(err, impl.ErrMissingRequired) {
		t.Fatalf("missing required category error = %v, want ErrMissingRequired", err)
	}
}

func TestPublishRejectsUnreachableGoal(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 10, 4)
	mustCreateStage(t, g, "stage-a", 4, 4)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 0}, impl.Point{X: 3, Y: 3})
	for y := 0; y < 4; y++ {
		mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "wall-" + string(rune('a'+y)), Category: "terrain", X: 1, Y: y, Blocking: true})
	}
	if _, err := g.Publish("stage-a"); !errors.Is(err, impl.ErrNoPath) {
		t.Fatalf("blocked goal error = %v, want ErrNoPath", err)
	}
}

func TestPublishSucceedsThroughGap(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 10, 4)
	mustCreateStage(t, g, "stage-a", 5, 5)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 0}, impl.Point{X: 4, Y: 4})
	for y := 0; y < 4; y++ {
		mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "wall-" + string(rune('a'+y)), Category: "terrain", X: 2, Y: y, Blocking: true})
	}
	snapshot, err := g.Publish("stage-a")
	if err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if snapshot.Version != 1 || !snapshot.Visible || len(snapshot.Placements) != 4 {
		t.Fatalf("snapshot = %+v, want version 1, visible and four placements", snapshot)
	}
	if snapshot.Spawn != (impl.Point{X: 0, Y: 0}) || snapshot.Goal != (impl.Point{X: 4, Y: 4}) {
		t.Fatalf("snapshot points = %+v/%+v, want the draft points", snapshot.Spawn, snapshot.Goal)
	}
	want := impl.StageGateStats{Drafts: 1, PublishedStages: 1, Snapshots: 1, VisibleSnapshots: 1}
	if got := g.Stats(); got != want {
		t.Fatalf("Stats = %+v, want %+v", got, want)
	}
}

func TestPublishChecksBudgetBeforeRequiredAndPath(t *testing.T) {
	g := newStageGate([]string{"hazard"}, 1, 4)
	mustCreateStage(t, g, "stage-a", 3, 3)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 0}, impl.Point{X: 2, Y: 2})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 0, Y: 0})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p2", Category: "terrain", X: 1, Y: 0})
	if _, err := g.Publish("stage-a"); !errors.Is(err, impl.ErrBudgetExceeded) {
		t.Fatalf("publish with three failures = %v, want ErrBudgetExceeded first", err)
	}
}

func TestPublishChecksRequiredBeforeReachability(t *testing.T) {
	g := newStageGate([]string{"hazard"}, 10, 4)
	mustCreateStage(t, g, "stage-a", 3, 3)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 0}, impl.Point{X: 2, Y: 2})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 0, Y: 0})
	if _, err := g.Publish("stage-a"); !errors.Is(err, impl.ErrMissingRequired) {
		t.Fatalf("publish without the required category = %v, want ErrMissingRequired", err)
	}
}

func TestPublishVersionsAndSnapshotLimit(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 10, 2)
	mustCreateStage(t, g, "stage-a", 3, 3)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 0}, impl.Point{X: 2, Y: 2})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 1, Y: 1})
	first, err := g.Publish("stage-a")
	if err != nil || first.Version != 1 {
		t.Fatalf("first publish = %+v/%v, want version 1", first, err)
	}
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p2", Category: "prop", X: 2, Y: 0})
	second, err := g.Publish("stage-a")
	if err != nil || second.Version != 2 {
		t.Fatalf("second publish = %+v/%v, want version 2", second, err)
	}
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p3", Category: "hazard", X: 0, Y: 2})
	if _, err := g.Publish("stage-a"); !errors.Is(err, impl.ErrSnapshotLimit) {
		t.Fatalf("publish over the snapshot limit error = %v, want ErrSnapshotLimit", err)
	}
	if _, ok := g.Snapshot("stage-a", 1); !ok {
		t.Fatal("version 1 disappeared from the published snapshots")
	}
	if _, ok := g.Snapshot("stage-a", 2); !ok {
		t.Fatal("version 2 disappeared from the published snapshots")
	}
}

func TestSnapshotFrozenAgainstDraftEdits(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 10, 5)
	mustCreateStage(t, g, "stage-a", 4, 4)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 0}, impl.Point{X: 3, Y: 3})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 1, Y: 0})
	if _, err := g.Publish("stage-a"); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if err := g.RemoveObject("stage-a", "p1"); err != nil {
		t.Fatalf("RemoveObject failed: %v", err)
	}
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p2", Category: "prop", X: 2, Y: 0})
	if err := g.SetGoal("stage-a", impl.Point{X: 3, Y: 2}); err != nil {
		t.Fatalf("SetGoal failed: %v", err)
	}
	snapshot, ok := g.Snapshot("stage-a", 1)
	if !ok {
		t.Fatal("version 1 snapshot is missing")
	}
	if len(snapshot.Placements) != 1 || snapshot.Placements[0].ID != "p1" {
		t.Fatalf("version 1 placements = %+v, want the original p1", snapshot.Placements)
	}
	if snapshot.Goal != (impl.Point{X: 3, Y: 3}) {
		t.Fatalf("version 1 goal = %+v, want (3,3)", snapshot.Goal)
	}
	draft, _ := g.Draft("stage-a")
	if len(draft.Placements) != 1 || draft.Placements[0].ID != "p2" {
		t.Fatalf("draft placements = %+v, want the edited p2", draft.Placements)
	}
}

func TestUnpublishChangesVisibility(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 10, 4)
	mustCreateStage(t, g, "stage-a", 3, 3)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 0}, impl.Point{X: 2, Y: 2})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 1, Y: 1})
	if _, err := g.Publish("stage-a"); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if err := g.Unpublish("stage-a"); err != nil {
		t.Fatalf("Unpublish failed: %v", err)
	}
	if stats := g.Stats(); stats.VisibleSnapshots != 0 {
		t.Fatalf("visible snapshots = %d, want 0", stats.VisibleSnapshots)
	}
	mustCreateStage(t, g, "stage-b", 3, 3)
	if err := g.Unpublish("stage-b"); !errors.Is(err, impl.ErrNoSnapshot) {
		t.Fatalf("unpublish without a snapshot error = %v, want ErrNoSnapshot", err)
	}
	if err := g.Unpublish("stage-ghost"); !errors.Is(err, impl.ErrStageNotFound) {
		t.Fatalf("unpublish unknown stage error = %v, want ErrStageNotFound", err)
	}
}

func TestExportImportRoundTrip(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 10, 4)
	mustCreateStage(t, g, "stage-a", 4, 4)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 0}, impl.Point{X: 3, Y: 3})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 1, Y: 1})
	if _, err := g.Publish("stage-a"); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	data, err := g.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	restored := newStageGate([]string{"terrain"}, 10, 4)
	if err := restored.Import(data); err != nil {
		t.Fatalf("Import failed: %v", err)
	}
	draft, ok := restored.Draft("stage-a")
	if !ok {
		t.Fatal("imported draft is missing")
	}
	wantDraft, _ := g.Draft("stage-a")
	if !reflect.DeepEqual(draft, wantDraft) {
		t.Fatalf("imported draft = %+v, want %+v", draft, wantDraft)
	}
	snapshot, ok := restored.Snapshot("stage-a", 1)
	if !ok {
		t.Fatal("imported snapshot is missing")
	}
	wantSnapshot, _ := g.Snapshot("stage-a", 1)
	if !reflect.DeepEqual(snapshot, wantSnapshot) {
		t.Fatalf("imported snapshot = %+v, want %+v", snapshot, wantSnapshot)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("imported stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
}

func TestImportRejectsMalformedAndKeepsState(t *testing.T) {
	g := newStageGate([]string{"terrain"}, 10, 4)
	mustCreateStage(t, g, "stage-a", 3, 3)
	mustStagePoints(t, g, "stage-a", impl.Point{X: 0, Y: 0}, impl.Point{X: 2, Y: 2})
	mustPlaceStageObject(t, g, "stage-a", impl.StagePlacement{ID: "p1", Category: "terrain", X: 1, Y: 1})
	if _, err := g.Publish("stage-a"); err != nil {
		t.Fatalf("Publish failed: %v", err)
	}
	if err := g.Import([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed import error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Import(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil import error = %v, want ErrBadSnapshot", err)
	}
	if _, ok := g.Draft("stage-a"); !ok {
		t.Fatal("draft vanished after a bad import")
	}
	if _, ok := g.Snapshot("stage-a", 1); !ok {
		t.Fatal("snapshot vanished after a bad import")
	}
}
