package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-dev-11"
)

func newRuleCompiler() *impl.RoomRuleCompiler {
	return impl.NewRoomRuleCompiler(impl.CompilerConfig{MaxSeats: 8})
}

func registerRankedTemplate(t *testing.T, r *impl.RoomRuleCompiler) {
	t.Helper()
	spec := impl.TemplateSpec{
		ID: "ranked",
		Modifiers: []impl.ModifierSpec{
			{ID: "fast", Group: "pace"},
			{ID: "slow", Group: "pace"},
			{ID: "no-heal", Group: "recovery"},
		},
		MaxModifiers: 3,
		MaxGroups:    2,
	}
	if err := r.RegisterTemplate(spec); err != nil {
		t.Fatalf("RegisterTemplate failed: %v", err)
	}
}

func mustCreateRuleRoom(t *testing.T, r *impl.RoomRuleCompiler, roomID string, seats int) {
	t.Helper()
	if err := r.CreateRoom(roomID, seats); err != nil {
		t.Fatalf("CreateRoom(%q, %d) failed: %v", roomID, seats, err)
	}
}

func mustApplyRuleTemplate(t *testing.T, r *impl.RoomRuleCompiler, roomID, templateID string) {
	t.Helper()
	if err := r.ApplyTemplate(roomID, templateID); err != nil {
		t.Fatalf("ApplyTemplate(%q, %q) failed: %v", roomID, templateID, err)
	}
}

func mustRuleDraft(t *testing.T, r *impl.RoomRuleCompiler, roomID string) impl.Draft {
	t.Helper()
	draft, ok := r.Draft(roomID)
	if !ok {
		t.Fatalf("Draft(%q) not found", roomID)
	}
	return draft
}

func draftHasModifier(draft impl.Draft, modifierID string) bool {
	for _, id := range draft.Modifiers {
		if id == modifierID {
			return true
		}
	}
	return false
}

func TestRegisterTemplateValidatesSpec(t *testing.T) {
	r := newRuleCompiler()
	if err := r.RegisterTemplate(impl.TemplateSpec{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty template error = %v, want ErrInvalidRequest", err)
	}
	badGroup := impl.TemplateSpec{
		ID:           "bad",
		Modifiers:    []impl.ModifierSpec{{ID: "lonely"}},
		MaxModifiers: 1,
		MaxGroups:    1,
	}
	if err := r.RegisterTemplate(badGroup); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank group error = %v, want ErrInvalidRequest", err)
	}
	badGroups := impl.TemplateSpec{
		ID: "bad",
		Modifiers: []impl.ModifierSpec{
			{ID: "a", Group: "g1"},
			{ID: "b", Group: "g2"},
		},
		MaxModifiers: 2,
		MaxGroups:    1,
	}
	if err := r.RegisterTemplate(badGroups); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("group overflow error = %v, want ErrInvalidRequest", err)
	}
	registerRankedTemplate(t, r)
	if err := r.RegisterTemplate(impl.TemplateSpec{
		ID:           "ranked",
		Modifiers:    []impl.ModifierSpec{{ID: "x", Group: "g"}},
		MaxModifiers: 1,
		MaxGroups:    1,
	}); !errors.Is(err, impl.ErrTemplateExists) {
		t.Fatalf("duplicate template error = %v, want ErrTemplateExists", err)
	}
	if stats := r.Stats(); stats.Templates != 1 {
		t.Fatalf("template count = %d, want 1", stats.Templates)
	}
}

func TestCreateRoomValidatesSeats(t *testing.T) {
	r := newRuleCompiler()
	if err := r.CreateRoom("", 4); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank room error = %v, want ErrInvalidRequest", err)
	}
	if err := r.CreateRoom("room-1", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero seats error = %v, want ErrInvalidRequest", err)
	}
	if err := r.CreateRoom("room-1", 9); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("seat overflow error = %v, want ErrInvalidRequest", err)
	}
	mustCreateRuleRoom(t, r, "room-1", 4)
	if err := r.CreateRoom("room-1", 4); !errors.Is(err, impl.ErrRoomExists) {
		t.Fatalf("duplicate room error = %v, want ErrRoomExists", err)
	}
	registerRankedTemplate(t, r)
	if err := r.ApplyTemplate("room-missing", "ranked"); !errors.Is(err, impl.ErrRoomNotFound) {
		t.Fatalf("unknown room error = %v, want ErrRoomNotFound", err)
	}
	if err := r.ApplyTemplate("room-1", "missing"); !errors.Is(err, impl.ErrTemplateNotFound) {
		t.Fatalf("unknown template error = %v, want ErrTemplateNotFound", err)
	}
	if stats := r.Stats(); stats.Rooms != 1 || stats.Templates != 1 {
		t.Fatalf("stats = %+v, want one room and one template", stats)
	}
}

func TestApplyTemplateStartsEmptyDraft(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-1", 4)
	mustApplyRuleTemplate(t, r, "room-1", "ranked")
	draft := mustRuleDraft(t, r, "room-1")
	if draft.RoomID != "room-1" || draft.TemplateID != "ranked" {
		t.Fatalf("draft identity = %+v, want room-1 with template ranked", draft)
	}
	if draft.Seats != 4 {
		t.Fatalf("draft seats = %d, want 4", draft.Seats)
	}
	if draft.Phase != impl.PhaseEditing {
		t.Fatalf("draft phase = %v, want editing", draft.Phase)
	}
	if len(draft.Modifiers) != 0 {
		t.Fatalf("applied template draft = %v, want no modifiers", draft.Modifiers)
	}
}

func TestAddModifierRestrictedToTemplate(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-1", 4)
	if err := r.AddModifier("room-1", "fast"); !errors.Is(err, impl.ErrNoTemplate) {
		t.Fatalf("add before apply error = %v, want ErrNoTemplate", err)
	}
	mustApplyRuleTemplate(t, r, "room-1", "ranked")
	if err := r.AddModifier("room-1", "unknown"); !errors.Is(err, impl.ErrModifierUnknown) {
		t.Fatalf("unknown modifier error = %v, want ErrModifierUnknown", err)
	}
	if len(mustRuleDraft(t, r, "room-1").Modifiers) != 0 {
		t.Fatal("rejected modifier entered the draft")
	}
	if err := r.AddModifier("room-1", "fast"); err != nil {
		t.Fatalf("AddModifier fast failed: %v", err)
	}
	if err := r.AddModifier("room-1", "fast"); err != nil {
		t.Fatalf("repeated AddModifier fast failed: %v", err)
	}
	draft := mustRuleDraft(t, r, "room-1")
	if len(draft.Modifiers) != 1 || draft.Modifiers[0] != "fast" {
		t.Fatalf("draft modifiers = %v, want [fast]", draft.Modifiers)
	}
}

func TestRemoveModifierFromDraft(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-1", 4)
	mustApplyRuleTemplate(t, r, "room-1", "ranked")
	if err := r.AddModifier("room-1", "fast"); err != nil {
		t.Fatalf("AddModifier failed: %v", err)
	}
	if err := r.RemoveModifier("room-1", "fast"); err != nil {
		t.Fatalf("RemoveModifier failed: %v", err)
	}
	if len(mustRuleDraft(t, r, "room-1").Modifiers) != 0 {
		t.Fatal("removed modifier stayed in the draft")
	}
	if err := r.RemoveModifier("room-1", "fast"); !errors.Is(err, impl.ErrModifierAbsent) {
		t.Fatalf("second remove error = %v, want ErrModifierAbsent", err)
	}
	if err := r.RemoveModifier("room-1", "no-heal"); !errors.Is(err, impl.ErrModifierAbsent) {
		t.Fatalf("absent remove error = %v, want ErrModifierAbsent", err)
	}
	if err := r.RemoveModifier("room-missing", "fast"); !errors.Is(err, impl.ErrRoomNotFound) {
		t.Fatalf("unknown room remove error = %v, want ErrRoomNotFound", err)
	}
}

func TestGroupExclusivityKeepsLastApplied(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-1", 4)
	mustApplyRuleTemplate(t, r, "room-1", "ranked")
	if err := r.AddModifier("room-1", "fast"); err != nil {
		t.Fatalf("AddModifier fast failed: %v", err)
	}
	if err := r.AddModifier("room-1", "slow"); err != nil {
		t.Fatalf("AddModifier slow failed: %v", err)
	}
	draft := mustRuleDraft(t, r, "room-1")
	if len(draft.Modifiers) != 1 || draft.Modifiers[0] != "slow" {
		t.Fatalf("same-group draft = %v, want [slow]", draft.Modifiers)
	}
	if err := r.AddModifier("room-1", "no-heal"); err != nil {
		t.Fatalf("AddModifier no-heal failed: %v", err)
	}
	if err := r.AddModifier("room-1", "fast"); err != nil {
		t.Fatalf("re-apply fast failed: %v", err)
	}
	draft = mustRuleDraft(t, r, "room-1")
	if len(draft.Modifiers) != 2 {
		t.Fatalf("draft modifiers = %v, want two entries", draft.Modifiers)
	}
	if !draftHasModifier(draft, "fast") || !draftHasModifier(draft, "no-heal") {
		t.Fatalf("draft modifiers = %v, want fast and no-heal", draft.Modifiers)
	}
	if draftHasModifier(draft, "slow") {
		t.Fatalf("draft modifiers = %v, want slow evicted", draft.Modifiers)
	}
}

func TestCompileRequiresTemplateAndDraft(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-1", 4)
	if _, err := r.Compile("room-1"); !errors.Is(err, impl.ErrNoTemplate) {
		t.Fatalf("compile without template error = %v, want ErrNoTemplate", err)
	}
	mustApplyRuleTemplate(t, r, "room-1", "ranked")
	if _, err := r.Compile("room-1"); !errors.Is(err, impl.ErrDraftEmpty) {
		t.Fatalf("compile empty draft error = %v, want ErrDraftEmpty", err)
	}
	if err := r.AddModifier("room-1", "fast"); err != nil {
		t.Fatalf("AddModifier failed: %v", err)
	}
	snapshot, err := r.Compile("room-1")
	if err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if snapshot.Version != 1 || len(snapshot.Modifiers) != 1 || snapshot.Locked {
		t.Fatalf("snapshot = %+v, want unlocked version 1 with one modifier", snapshot)
	}
	if snapshot.TemplateID != "ranked" || snapshot.RoomID != "room-1" {
		t.Fatalf("snapshot identity = %+v, want room-1 and ranked", snapshot)
	}
	if _, err := r.Compile("room-missing"); !errors.Is(err, impl.ErrRoomNotFound) {
		t.Fatalf("unknown room compile error = %v, want ErrRoomNotFound", err)
	}
}

func TestCompileFreezesModifiersByID(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-a", 2)
	mustCreateRuleRoom(t, r, "room-b", 6)
	mustApplyRuleTemplate(t, r, "room-a", "ranked")
	mustApplyRuleTemplate(t, r, "room-b", "ranked")
	if err := r.AddModifier("room-a", "fast"); err != nil {
		t.Fatalf("AddModifier fast failed: %v", err)
	}
	if err := r.AddModifier("room-a", "no-heal"); err != nil {
		t.Fatalf("AddModifier no-heal failed: %v", err)
	}
	if err := r.AddModifier("room-b", "no-heal"); err != nil {
		t.Fatalf("AddModifier no-heal failed: %v", err)
	}
	if err := r.AddModifier("room-b", "fast"); err != nil {
		t.Fatalf("AddModifier fast failed: %v", err)
	}
	first, err := r.Compile("room-a")
	if err != nil {
		t.Fatalf("Compile room-a failed: %v", err)
	}
	second, err := r.Compile("room-b")
	if err != nil {
		t.Fatalf("Compile room-b failed: %v", err)
	}
	want := []string{"fast", "no-heal"}
	if len(first.Modifiers) != len(want) || len(second.Modifiers) != len(want) {
		t.Fatalf("snapshot modifiers = %v and %v, want %v", first.Modifiers, second.Modifiers, want)
	}
	for i := range want {
		if first.Modifiers[i] != want[i] || second.Modifiers[i] != want[i] {
			t.Fatalf("snapshot modifiers = %v and %v, want %v", first.Modifiers, second.Modifiers, want)
		}
	}
}

func TestCompileTwiceKeepsOldSnapshot(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-1", 4)
	mustApplyRuleTemplate(t, r, "room-1", "ranked")
	if err := r.AddModifier("room-1", "fast"); err != nil {
		t.Fatalf("AddModifier fast failed: %v", err)
	}
	first, err := r.Compile("room-1")
	if err != nil {
		t.Fatalf("first Compile failed: %v", err)
	}
	if err := r.AddModifier("room-1", "no-heal"); err != nil {
		t.Fatalf("AddModifier no-heal failed: %v", err)
	}
	if draft := mustRuleDraft(t, r, "room-1"); draft.Phase != impl.PhaseEditing {
		t.Fatalf("draft phase after edit = %v, want editing", draft.Phase)
	}
	second, err := r.Compile("room-1")
	if err != nil {
		t.Fatalf("second Compile failed: %v", err)
	}
	if second.Version != 2 || len(second.Modifiers) != 2 {
		t.Fatalf("second snapshot = %+v, want version 2 with two modifiers", second)
	}
	if first.Version != 1 || len(first.Modifiers) != 1 {
		t.Fatalf("first snapshot changed to %+v, want version 1 with one modifier", first)
	}
	current, ok := r.SnapshotRules("room-1")
	if !ok || current.Version != 2 {
		t.Fatalf("SnapshotRules = %+v/%v, want version 2", current, ok)
	}
	if _, ok := r.SnapshotRules("room-a"); ok {
		t.Fatal("SnapshotRules found a snapshot for a room that never compiled")
	}
}

func TestStartLocksSnapshot(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-1", 4)
	mustApplyRuleTemplate(t, r, "room-1", "ranked")
	if err := r.Start("room-1"); !errors.Is(err, impl.ErrNoSnapshot) {
		t.Fatalf("start without snapshot error = %v, want ErrNoSnapshot", err)
	}
	if err := r.AddModifier("room-1", "fast"); err != nil {
		t.Fatalf("AddModifier failed: %v", err)
	}
	if _, err := r.Compile("room-1"); err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if err := r.Start("room-1"); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	snapshot, ok := r.SnapshotRules("room-1")
	if !ok || !snapshot.Locked {
		t.Fatalf("SnapshotRules = %+v/%v, want a locked snapshot", snapshot, ok)
	}
	if err := r.Start("room-1"); !errors.Is(err, impl.ErrRoomStarted) {
		t.Fatalf("second start error = %v, want ErrRoomStarted", err)
	}
	if draft := mustRuleDraft(t, r, "room-1"); draft.Phase != impl.PhaseStarted {
		t.Fatalf("draft phase = %v, want started", draft.Phase)
	}
}

func TestSeatsSurviveRuleEditing(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-a", 3)
	mustCreateRuleRoom(t, r, "room-b", 7)
	mustApplyRuleTemplate(t, r, "room-a", "ranked")
	mustApplyRuleTemplate(t, r, "room-b", "ranked")
	if err := r.AddModifier("room-a", "fast"); err != nil {
		t.Fatalf("AddModifier failed: %v", err)
	}
	if _, err := r.Compile("room-a"); err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if draft := mustRuleDraft(t, r, "room-a"); draft.Seats != 3 {
		t.Fatalf("room-a seats = %d, want 3", draft.Seats)
	}
	if draft := mustRuleDraft(t, r, "room-b"); draft.Seats != 7 {
		t.Fatalf("room-b seats = %d, want 7", draft.Seats)
	}
}

func TestRestoreDraftLoadsRecoveredDraft(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-1", 4)
	if err := r.RestoreDraft(impl.Draft{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty restore error = %v, want ErrInvalidRequest", err)
	}
	if err := r.RestoreDraft(impl.Draft{RoomID: "room-missing", TemplateID: "ranked"}); !errors.Is(err, impl.ErrRoomNotFound) {
		t.Fatalf("unknown room restore error = %v, want ErrRoomNotFound", err)
	}
	if err := r.RestoreDraft(impl.Draft{RoomID: "room-1", TemplateID: "missing"}); !errors.Is(err, impl.ErrTemplateNotFound) {
		t.Fatalf("unknown template restore error = %v, want ErrTemplateNotFound", err)
	}
	recovered := impl.Draft{
		RoomID:     "room-1",
		TemplateID: "ranked",
		Modifiers:  []string{"slow", "no-heal"},
		Seats:      99,
	}
	if err := r.RestoreDraft(recovered); err != nil {
		t.Fatalf("RestoreDraft failed: %v", err)
	}
	draft := mustRuleDraft(t, r, "room-1")
	if draft.Seats != 4 {
		t.Fatalf("restored seats = %d, want 4", draft.Seats)
	}
	if len(draft.Modifiers) != 2 || !draftHasModifier(draft, "slow") || !draftHasModifier(draft, "no-heal") {
		t.Fatalf("restored modifiers = %v, want slow and no-heal", draft.Modifiers)
	}
	if draft.TemplateID != "ranked" || draft.Phase != impl.PhaseEditing {
		t.Fatalf("restored draft = %+v, want ranked editing phase", draft)
	}
}

func TestRetireModifierBlocksLaterEdits(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	if err := r.RetireModifier("missing", "fast"); !errors.Is(err, impl.ErrTemplateNotFound) {
		t.Fatalf("unknown template retire error = %v, want ErrTemplateNotFound", err)
	}
	if err := r.RetireModifier("ranked", "ghost"); !errors.Is(err, impl.ErrModifierUnknown) {
		t.Fatalf("unknown modifier retire error = %v, want ErrModifierUnknown", err)
	}
	if err := r.RetireModifier("ranked", "slow"); err != nil {
		t.Fatalf("RetireModifier slow failed: %v", err)
	}
	mustCreateRuleRoom(t, r, "room-1", 4)
	mustApplyRuleTemplate(t, r, "room-1", "ranked")
	if err := r.AddModifier("room-1", "slow"); !errors.Is(err, impl.ErrModifierUnknown) {
		t.Fatalf("retired modifier add error = %v, want ErrModifierUnknown", err)
	}
	if err := r.AddModifier("room-1", "fast"); err != nil {
		t.Fatalf("AddModifier fast failed: %v", err)
	}
	if draft := mustRuleDraft(t, r, "room-1"); len(draft.Modifiers) != 1 || draft.Modifiers[0] != "fast" {
		t.Fatalf("draft modifiers = %v, want [fast]", draft.Modifiers)
	}
}

func TestStatsTrackSnapshotsAndStarts(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-a", 2)
	mustCreateRuleRoom(t, r, "room-b", 6)
	mustApplyRuleTemplate(t, r, "room-a", "ranked")
	mustApplyRuleTemplate(t, r, "room-b", "ranked")
	if err := r.AddModifier("room-a", "fast"); err != nil {
		t.Fatalf("AddModifier failed: %v", err)
	}
	if err := r.AddModifier("room-b", "no-heal"); err != nil {
		t.Fatalf("AddModifier failed: %v", err)
	}
	if _, err := r.Compile("room-a"); err != nil {
		t.Fatalf("Compile failed: %v", err)
	}
	if err := r.Start("room-a"); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	stats := r.Stats()
	if stats.Templates != 1 || stats.Rooms != 2 || stats.Compiled != 1 || stats.Started != 1 || stats.Rollbacks != 0 {
		t.Fatalf("stats = %+v, want 1 template, 2 rooms, 1 compiled, 1 started, 0 rollbacks", stats)
	}
}

func TestConcurrentSameGroupAddKeepsOne(t *testing.T) {
	r := newRuleCompiler()
	registerRankedTemplate(t, r)
	mustCreateRuleRoom(t, r, "room-1", 4)
	mustApplyRuleTemplate(t, r, "room-1", "ranked")

	const workers = 20
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			if index%2 == 0 {
				errs <- r.AddModifier("room-1", "fast")
				return
			}
			errs <- r.AddModifier("room-1", "slow")
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent AddModifier error = %v, want nil", err)
		}
	}
	draft := mustRuleDraft(t, r, "room-1")
	if len(draft.Modifiers) != 1 {
		t.Fatalf("concurrent draft = %v, want exactly one modifier", draft.Modifiers)
	}
	if !draftHasModifier(draft, "fast") && !draftHasModifier(draft, "slow") {
		t.Fatalf("concurrent draft = %v, want fast or slow", draft.Modifiers)
	}
}
