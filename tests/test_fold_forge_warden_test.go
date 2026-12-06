package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-game-dev-09"
)

func newForge() *impl.FoldForgeWarden {
	return impl.NewFoldForgeWarden(impl.ForgeConfig{
		FoldLimit:          4,
		MaxLayers:          64,
		CarbonPerFold:      10,
		CarbonFloor:        20,
		QuenchWindowFrames: 10,
		BaseGrade:          5,
	})
}

func mustForgeBillet(t *testing.T, forge *impl.FoldForgeWarden, billetID string, layers, carbon int) impl.Billet {
	t.Helper()
	billet, err := forge.Forge(billetID, layers, carbon)
	if err != nil {
		t.Fatalf("Forge(%q, %d, %d) failed: %v", billetID, layers, carbon, err)
	}
	return billet
}

func mustFoldBillet(t *testing.T, forge *impl.FoldForgeWarden, billetID string) impl.Billet {
	t.Helper()
	billet, err := forge.Fold(billetID)
	if err != nil {
		t.Fatalf("Fold(%q) failed: %v", billetID, err)
	}
	return billet
}

func mustFormBillet(t *testing.T, forge *impl.FoldForgeWarden, billetID string, frame int) impl.Billet {
	t.Helper()
	billet, err := forge.Form(billetID, frame)
	if err != nil {
		t.Fatalf("Form(%q, %d) failed: %v", billetID, frame, err)
	}
	return billet
}

func mustQuenchBillet(t *testing.T, forge *impl.FoldForgeWarden, billetID string, frame int) impl.QuenchResult {
	t.Helper()
	result, err := forge.Quench(billetID, frame)
	if err != nil {
		t.Fatalf("Quench(%q, %d) failed: %v", billetID, frame, err)
	}
	return result
}

func TestForgeCreatesBillet(t *testing.T) {
	forge := newForge()
	billet := mustForgeBillet(t, forge, "b1", 2, 60)
	if billet.State != impl.BilletFolding || billet.Layers != 2 || billet.Carbon != 60 || billet.Folds != 0 {
		t.Fatalf("billet = %+v, want folding with 2 layers, carbon 60 and no folds", billet)
	}
	if _, err := forge.Forge("b1", 2, 60); !errors.Is(err, impl.ErrBilletExists) {
		t.Fatalf("duplicate billet error = %v, want ErrBilletExists", err)
	}
	if _, err := forge.Forge("", 2, 60); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("blank billet error = %v, want ErrInvalidInput", err)
	}
	if _, ok := forge.BilletStatus("ghost"); ok {
		t.Fatal("BilletStatus reported an unknown billet")
	}
	if stats := forge.Stats(); stats.Forged != 1 {
		t.Fatalf("stats = %+v, want one forged billet", stats)
	}
}

func TestForgeValidatesParams(t *testing.T) {
	forge := newForge()
	if _, err := forge.Forge("b1", 0, 60); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("zero layers error = %v, want ErrInvalidInput", err)
	}
	if _, err := forge.Forge("b1", 65, 60); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("over-layer error = %v, want ErrInvalidInput", err)
	}
	if _, err := forge.Forge("b1", 2, 19); !errors.Is(err, impl.ErrInvalidInput) {
		t.Fatalf("under-floor carbon error = %v, want ErrInvalidInput", err)
	}
	if _, ok := forge.BilletStatus("b1"); ok {
		t.Fatal("a rejected billet was still stored")
	}
}

func TestFoldDoublesLayersAndConsumesCarbon(t *testing.T) {
	forge := newForge()
	mustForgeBillet(t, forge, "b1", 2, 60)
	first := mustFoldBillet(t, forge, "b1")
	if first.Layers != 4 || first.Carbon != 50 || first.Folds != 1 {
		t.Fatalf("first fold = %+v, want 4 layers, carbon 50 and one fold", first)
	}
	second := mustFoldBillet(t, forge, "b1")
	if second.Layers != 8 || second.Carbon != 40 || second.Folds != 2 {
		t.Fatalf("second fold = %+v, want 8 layers, carbon 40 and two folds", second)
	}
	if second.State != impl.BilletFolding {
		t.Fatalf("state after folds = %q, want folding", second.State)
	}
}

func TestFoldLimitRejects(t *testing.T) {
	forge := impl.NewFoldForgeWarden(impl.ForgeConfig{
		FoldLimit:          1,
		MaxLayers:          64,
		CarbonPerFold:      10,
		CarbonFloor:        20,
		QuenchWindowFrames: 10,
		BaseGrade:          5,
	})
	mustForgeBillet(t, forge, "b1", 2, 60)
	mustFoldBillet(t, forge, "b1")
	if _, err := forge.Fold("b1"); !errors.Is(err, impl.ErrFoldLimit) {
		t.Fatalf("over-fold error = %v, want ErrFoldLimit", err)
	}
	billet, _ := forge.BilletStatus("b1")
	if billet.Layers != 4 || billet.Folds != 1 {
		t.Fatalf("billet after rejected fold = %+v, want 4 layers and one fold", billet)
	}
}

func TestLayerLimitRejects(t *testing.T) {
	forge := impl.NewFoldForgeWarden(impl.ForgeConfig{
		FoldLimit:          4,
		MaxLayers:          4,
		CarbonPerFold:      10,
		CarbonFloor:        20,
		QuenchWindowFrames: 10,
		BaseGrade:          5,
	})
	mustForgeBillet(t, forge, "b1", 2, 60)
	mustFoldBillet(t, forge, "b1")
	if _, err := forge.Fold("b1"); !errors.Is(err, impl.ErrLayerLimit) {
		t.Fatalf("over-layer fold error = %v, want ErrLayerLimit", err)
	}
	billet, _ := forge.BilletStatus("b1")
	if billet.Layers != 4 || billet.Folds != 1 {
		t.Fatalf("billet after layer rejection = %+v, want 4 layers and one fold", billet)
	}
}

func TestCarbonExhaustionScrapsBillet(t *testing.T) {
	forge := newForge()
	mustForgeBillet(t, forge, "b1", 2, 25)
	billet := mustFoldBillet(t, forge, "b1")
	if billet.State != impl.BilletScrapped || billet.Carbon != 15 || billet.Layers != 4 || billet.Folds != 1 {
		t.Fatalf("billet after carbon loss = %+v, want scrapped at carbon 15 with one fold", billet)
	}
	if _, err := forge.Fold("b1"); !errors.Is(err, impl.ErrScrapped) {
		t.Fatalf("fold after scrap error = %v, want ErrScrapped", err)
	}
	if _, err := forge.Form("b1", 10); !errors.Is(err, impl.ErrScrapped) {
		t.Fatalf("form after scrap error = %v, want ErrScrapped", err)
	}
}

func TestFormRequiresFolds(t *testing.T) {
	forge := newForge()
	mustForgeBillet(t, forge, "b1", 2, 60)
	if _, err := forge.Form("b1", 50); !errors.Is(err, impl.ErrNoFolds) {
		t.Fatalf("form without fold error = %v, want ErrNoFolds", err)
	}
	mustFoldBillet(t, forge, "b1")
	billet := mustFormBillet(t, forge, "b1", 50)
	if billet.State != impl.BilletFormed || billet.FormedFrame != 50 || billet.Layers != 4 {
		t.Fatalf("formed billet = %+v, want formed at frame 50 with 4 layers", billet)
	}
	if _, err := forge.Form("b1", 51); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("second form error = %v, want ErrInvalidState", err)
	}
}

func TestQuenchInWindowSetsGrade(t *testing.T) {
	forge := newForge()
	mustForgeBillet(t, forge, "b1", 8, 60)
	mustFoldBillet(t, forge, "b1")
	mustFormBillet(t, forge, "b1", 100)
	result := mustQuenchBillet(t, forge, "b1", 105)
	if !result.InWindow {
		t.Fatalf("quench result = %+v, want inside the window", result)
	}
	if result.Grade <= 0 {
		t.Fatalf("grade = %d, want a positive grade", result.Grade)
	}
	if result.Layers != 16 || result.Carbon != 50 {
		t.Fatalf("quench inputs = %+v, want 16 layers and carbon 50", result)
	}
	billet, _ := forge.BilletStatus("b1")
	if billet.State != impl.BilletQuenched || billet.Grade != result.Grade {
		t.Fatalf("billet after quench = %+v, want quenched with grade %d", billet, result.Grade)
	}
}

func TestQuenchOverWindowDropsOneGrade(t *testing.T) {
	forge := newForge()
	mustForgeBillet(t, forge, "a", 8, 60)
	mustForgeBillet(t, forge, "b", 8, 60)
	mustFoldBillet(t, forge, "a")
	mustFoldBillet(t, forge, "b")
	mustFormBillet(t, forge, "a", 100)
	mustFormBillet(t, forge, "b", 100)
	inside := mustQuenchBillet(t, forge, "a", 110)
	outside := mustQuenchBillet(t, forge, "b", 111)
	if !inside.InWindow || outside.InWindow {
		t.Fatalf("window flags = %v/%v, want true/false", inside.InWindow, outside.InWindow)
	}
	if inside.Grade <= 1 {
		t.Fatalf("inside grade = %d, want room for a downgrade", inside.Grade)
	}
	if outside.Grade != inside.Grade-1 {
		t.Fatalf("outside grade = %d, want exactly one below %d", outside.Grade, inside.Grade)
	}
}

func TestQuenchOnlyOnce(t *testing.T) {
	forge := newForge()
	mustForgeBillet(t, forge, "b1", 8, 60)
	mustFoldBillet(t, forge, "b1")
	mustFormBillet(t, forge, "b1", 100)
	mustQuenchBillet(t, forge, "b1", 101)
	if _, err := forge.Quench("b1", 102); !errors.Is(err, impl.ErrAlreadyQuenched) {
		t.Fatalf("second quench error = %v, want ErrAlreadyQuenched", err)
	}
}

func TestQuenchRequiresFormed(t *testing.T) {
	forge := newForge()
	mustForgeBillet(t, forge, "b1", 8, 60)
	mustFoldBillet(t, forge, "b1")
	if _, err := forge.Quench("b1", 101); !errors.Is(err, impl.ErrNotFormed) {
		t.Fatalf("quench while folding error = %v, want ErrNotFormed", err)
	}
}

func TestCancelKeepsFoldCount(t *testing.T) {
	forge := newForge()
	mustForgeBillet(t, forge, "b1", 2, 60)
	mustFoldBillet(t, forge, "b1")
	mustFoldBillet(t, forge, "b1")
	refund, err := forge.Cancel("b1")
	if err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	if refund.BilletID != "b1" || refund.Layers != 8 || refund.Folds != 2 || refund.State != impl.BilletCancelled {
		t.Fatalf("refund = %+v, want 8 layers and two folds cancelled", refund)
	}
	billet, _ := forge.BilletStatus("b1")
	if billet.State != impl.BilletCancelled {
		t.Fatalf("billet state = %q, want cancelled", billet.State)
	}
	if _, err := forge.Fold("b1"); !errors.Is(err, impl.ErrInvalidState) {
		t.Fatalf("fold after cancel error = %v, want ErrInvalidState", err)
	}
}

func TestGradeDeterministic(t *testing.T) {
	forge := newForge()
	for _, id := range []string{"a", "b"} {
		mustForgeBillet(t, forge, id, 8, 60)
		mustFoldBillet(t, forge, id)
		mustFormBillet(t, forge, id, 100)
	}
	first := mustQuenchBillet(t, forge, "a", 105)
	second := mustQuenchBillet(t, forge, "b", 105)
	if first.Grade != second.Grade {
		t.Fatalf("equal billets produced grades %d and %d", first.Grade, second.Grade)
	}
	mustForgeBillet(t, forge, "c", 32, 60)
	mustFoldBillet(t, forge, "c")
	mustFormBillet(t, forge, "c", 100)
	thicker := mustQuenchBillet(t, forge, "c", 105)
	if thicker.Grade < first.Grade {
		t.Fatalf("thicker billet grade = %d, want at least %d", thicker.Grade, first.Grade)
	}
}

func TestSnapshotRestorePreservesBillets(t *testing.T) {
	forge := newForge()
	mustForgeBillet(t, forge, "b1", 2, 60)
	mustFoldBillet(t, forge, "b1")
	mustForgeBillet(t, forge, "b2", 4, 60)
	mustFoldBillet(t, forge, "b2")
	mustFoldBillet(t, forge, "b2")
	mustFormBillet(t, forge, "b2", 100)
	mustQuenchBillet(t, forge, "b2", 102)
	mustForgeBillet(t, forge, "b3", 2, 25)
	mustFoldBillet(t, forge, "b3")
	mustForgeBillet(t, forge, "b4", 2, 60)
	mustFoldBillet(t, forge, "b4")
	if _, err := forge.Cancel("b4"); err != nil {
		t.Fatalf("Cancel failed: %v", err)
	}
	data, err := forge.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newForge()
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	for _, id := range []string{"b1", "b2", "b3", "b4"} {
		want, ok := forge.BilletStatus(id)
		if !ok {
			t.Fatalf("original forge lost billet %q", id)
		}
		got, ok := restored.BilletStatus(id)
		if !ok || got != want {
			t.Fatalf("restored billet %q = %+v/%v, want %+v", id, got, ok, want)
		}
	}
	if _, err := restored.Fold("b1"); err != nil {
		t.Fatalf("fold after restore failed: %v", err)
	}
	if err := restored.Restore([]byte("broken")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
}

func TestRestoreRejectsMalformed(t *testing.T) {
	forge := newForge()
	mustForgeBillet(t, forge, "b1", 2, 60)
	before, _ := forge.BilletStatus("b1")
	if err := forge.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := forge.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	after, ok := forge.BilletStatus("b1")
	if !ok || after != before {
		t.Fatalf("billet after bad restore = %+v/%v, want %+v", after, ok, before)
	}
}
