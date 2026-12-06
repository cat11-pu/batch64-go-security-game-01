package task

import (
	"errors"
	"testing"

	impl "gsb/batch64-go-safety-auth-15"
)

func newVACM(cfg impl.VacmConfig) *impl.VacmViewResolver {
	return impl.NewVacmViewResolver(cfg)
}

func vacmConfig() impl.VacmConfig {
	return impl.VacmConfig{MaxViews: 16, MaxSubtreesPerView: 16, MaxEntries: 16}
}

func vacmSubtree(oid, mask string, included bool) impl.ViewSubtree {
	return impl.ViewSubtree{OID: oid, Mask: mask, Included: included}
}

func mustAddView(t *testing.T, v *impl.VacmViewResolver, view impl.View) {
	t.Helper()
	if err := v.AddView(view); err != nil {
		t.Fatalf("AddView(%q) failed: %v", view.Name, err)
	}
}

func mustAddEntry(t *testing.T, v *impl.VacmViewResolver, ctx, model string, level int, viewName string) {
	t.Helper()
	if err := v.AddAccessEntry(impl.AccessEntry{Context: ctx, SecurityModel: model, SecurityLevel: level, ViewName: viewName}); err != nil {
		t.Fatalf("AddAccessEntry(%q, %q, %d, %q) failed: %v", ctx, model, level, viewName, err)
	}
}

func mustResolve(t *testing.T, v *impl.VacmViewResolver, req impl.AccessRequest) impl.Decision {
	t.Helper()
	decision, err := v.Resolve(req)
	if err != nil {
		t.Fatalf("Resolve(%+v) failed: %v", req, err)
	}
	return decision
}

func TestAddViewStoresMaskedSubtrees(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "ops", Subtrees: []impl.ViewSubtree{
		vacmSubtree("1.3.6.1", "1.0.1.1", true),
		vacmSubtree("1.3.6.9", "1.1.1.1", false),
	}})
	view, ok := v.View("ops")
	if !ok || view.Name != "ops" || len(view.Subtrees) != 2 {
		t.Fatalf("View = %+v/%v, want two subtrees", view, ok)
	}
	if view.Subtrees[0].OID != "1.3.6.1" || view.Subtrees[0].Mask != "1.0.1.1" || !view.Subtrees[0].Included {
		t.Fatalf("first subtree = %+v, want an included 1.3.6.1 prefix", view.Subtrees[0])
	}
	if view.Subtrees[1].Included {
		t.Fatalf("second subtree = %+v, want excluded", view.Subtrees[1])
	}
	if got := v.Config(); got != vacmConfig() {
		t.Fatalf("Config = %+v, want %+v", got, vacmConfig())
	}
	if stats := v.Stats(); stats.Views != 1 || stats.Subtrees != 2 || stats.Entries != 0 {
		t.Fatalf("stats = %+v, want one view with two subtrees", stats)
	}
}

func TestAddViewRejectsInvalidOIDAndMask(t *testing.T) {
	v := newVACM(vacmConfig())
	if err := v.AddView(impl.View{Name: " ", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3", "1.1", true)}}); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("blank view name error = %v, want ErrInvalidView", err)
	}
	if err := v.AddView(impl.View{Name: "empty"}); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("empty view error = %v, want ErrInvalidView", err)
	}
	for _, oid := range []string{"1..3", "1.a.3", "1.4294967296", ""} {
		if err := v.AddView(impl.View{Name: "bad", Subtrees: []impl.ViewSubtree{vacmSubtree(oid, "1.1.1", true)}}); !errors.Is(err, impl.ErrInvalidView) {
			t.Fatalf("oid %q error = %v, want ErrInvalidView", oid, err)
		}
	}
	if err := v.AddView(impl.View{Name: "short-mask", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6.1", "1.1.1", true)}}); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("short mask error = %v, want ErrInvalidView", err)
	}
	if err := v.AddView(impl.View{Name: "bad-mask", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6.1", "1.2.1.1", true)}}); !errors.Is(err, impl.ErrInvalidView) {
		t.Fatalf("bad mask segment error = %v, want ErrInvalidView", err)
	}
	if _, ok := v.View("bad"); ok {
		t.Fatal("invalid view was registered")
	}
	if stats := v.Stats(); stats.Views != 0 {
		t.Fatalf("views after rejected additions = %d, want 0", stats.Views)
	}
}

func TestAddViewRejectsDuplicateAndBudget(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "ops", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6", "1.1.1", true)}})
	if err := v.AddView(impl.View{Name: "ops", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.7", "1.1.1", true)}}); !errors.Is(err, impl.ErrViewExists) {
		t.Fatalf("duplicate view error = %v, want ErrViewExists", err)
	}
	oneView := newVACM(impl.VacmConfig{MaxViews: 1, MaxSubtreesPerView: 8, MaxEntries: 8})
	mustAddView(t, oneView, impl.View{Name: "first", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3", "1.1", true)}})
	if err := oneView.AddView(impl.View{Name: "second", Subtrees: []impl.ViewSubtree{vacmSubtree("1.4", "1.1", true)}}); !errors.Is(err, impl.ErrViewBudget) {
		t.Fatalf("view budget error = %v, want ErrViewBudget", err)
	}
	oneSubtree := newVACM(impl.VacmConfig{MaxViews: 8, MaxSubtreesPerView: 1, MaxEntries: 8})
	if err := oneSubtree.AddView(impl.View{Name: "wide", Subtrees: []impl.ViewSubtree{
		vacmSubtree("1.3", "1.1", true),
		vacmSubtree("1.4", "1.1", true),
	}}); !errors.Is(err, impl.ErrViewBudget) {
		t.Fatalf("subtree budget error = %v, want ErrViewBudget", err)
	}
	if _, ok := oneSubtree.View("wide"); ok {
		t.Fatal("over budget view was partially registered")
	}
}

func TestAddAccessEntryValidatesAndRequiresView(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "allow", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6", "1.1.1", true)}})
	if err := v.AddAccessEntry(impl.AccessEntry{SecurityModel: "v3", SecurityLevel: 2, ViewName: "allow"}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank context error = %v, want ErrInvalidEntry", err)
	}
	if err := v.AddAccessEntry(impl.AccessEntry{Context: "sys", SecurityLevel: 2, ViewName: "allow"}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("blank model error = %v, want ErrInvalidEntry", err)
	}
	if err := v.AddAccessEntry(impl.AccessEntry{Context: "sys", SecurityModel: "v3", SecurityLevel: 0, ViewName: "allow"}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("low level error = %v, want ErrInvalidEntry", err)
	}
	if err := v.AddAccessEntry(impl.AccessEntry{Context: "sys", SecurityModel: "v3", SecurityLevel: 4, ViewName: "allow"}); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("high level error = %v, want ErrInvalidEntry", err)
	}
	if err := v.AddAccessEntry(impl.AccessEntry{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, ViewName: "missing"}); !errors.Is(err, impl.ErrViewNotFound) {
		t.Fatalf("unknown view error = %v, want ErrViewNotFound", err)
	}
	mustAddEntry(t, v, "sys", "v3", 2, "allow")
	entry, ok := v.AccessEntryFor("sys", "v3", 2)
	if !ok || entry.ViewName != "allow" || entry.SecurityLevel != 2 {
		t.Fatalf("AccessEntryFor = %+v/%v, want the allow entry", entry, ok)
	}
	if _, ok := v.AccessEntryFor("sys", "v3", 1); ok {
		t.Fatal("AccessEntryFor returned an entry above the requested level")
	}
	if stats := v.Stats(); stats.Entries != 1 {
		t.Fatalf("entries = %d, want 1", stats.Entries)
	}
	oneEntry := newVACM(impl.VacmConfig{MaxViews: 4, MaxSubtreesPerView: 4, MaxEntries: 1})
	mustAddView(t, oneEntry, impl.View{Name: "allow", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3", "1.1", true)}})
	mustAddEntry(t, oneEntry, "sys", "v3", 1, "allow")
	if err := oneEntry.AddAccessEntry(impl.AccessEntry{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, ViewName: "allow"}); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("entry budget error = %v, want ErrEntryBudget", err)
	}
}

func TestAccessEntryForSelectsHighestAllowedLevel(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "low", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6", "1.1.1", true)}})
	mustAddView(t, v, impl.View{Name: "high", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6", "1.1.1", true)}})
	mustAddEntry(t, v, "sys", "v3", 1, "low")
	mustAddEntry(t, v, "sys", "v3", 3, "high")
	mustAddEntry(t, v, "sys", "v1", 3, "low")
	for level, want := range map[int]string{1: "low", 2: "low", 3: "high"} {
		entry, ok := v.AccessEntryFor("sys", "v3", level)
		if !ok || entry.ViewName != want {
			t.Fatalf("AccessEntryFor level %d = %+v/%v, want %q", level, entry, ok, want)
		}
	}
	if _, ok := v.AccessEntryFor("sys", "v1", 2); ok {
		t.Fatal("AccessEntryFor matched an entry above the requested level")
	}
	if _, ok := v.AccessEntryFor("other", "v3", 3); ok {
		t.Fatal("AccessEntryFor matched an entry from another context")
	}
	if stats := v.Stats(); stats.Entries != 3 {
		t.Fatalf("entries = %d, want 3", stats.Entries)
	}
}

func TestRemoveViewAndEntryGuardReferences(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "ops", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6", "1.1.1", true)}})
	mustAddView(t, v, impl.View{Name: "backup", Subtrees: []impl.ViewSubtree{vacmSubtree("1.4", "1.1", true)}})
	mustAddEntry(t, v, "sys", "v3", 2, "ops")
	if err := v.RemoveView("ops"); !errors.Is(err, impl.ErrViewInUse) {
		t.Fatalf("remove referenced view error = %v, want ErrViewInUse", err)
	}
	if err := v.RemoveView("missing"); !errors.Is(err, impl.ErrViewNotFound) {
		t.Fatalf("remove unknown view error = %v, want ErrViewNotFound", err)
	}
	if err := v.RemoveAccessEntry("sys", "v3", 1); !errors.Is(err, impl.ErrEntryNotFound) {
		t.Fatalf("remove unknown entry error = %v, want ErrEntryNotFound", err)
	}
	if err := v.RemoveAccessEntry("sys", "v3", 2); err != nil {
		t.Fatalf("RemoveAccessEntry failed: %v", err)
	}
	if err := v.RemoveView("ops"); err != nil {
		t.Fatalf("RemoveView after entry removal failed: %v", err)
	}
	if _, ok := v.View("ops"); ok {
		t.Fatal("removed view is still registered")
	}
	if err := v.RemoveView("ops"); !errors.Is(err, impl.ErrViewNotFound) {
		t.Fatalf("second remove error = %v, want ErrViewNotFound", err)
	}
	if stats := v.Stats(); stats.Views != 1 || stats.Subtrees != 1 || stats.Entries != 0 {
		t.Fatalf("stats after removal = %+v, want the backup view only", stats)
	}
}

func TestResolveAllowsIncludedSubtree(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "allow", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6", "1.1.1", true)}})
	mustAddEntry(t, v, "sys", "v3", 2, "allow")
	decision := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: "1.3.6.1"})
	if !decision.Allowed || decision.ViewName != "allow" || decision.MatchedSubtree != 0 || decision.Reason != "allowed" {
		t.Fatalf("decision = %+v, want an allowed 1.3.6 subtree", decision)
	}
	if stats := v.Stats(); stats.Resolutions != 1 || stats.Allowed != 1 || stats.Denied != 0 {
		t.Fatalf("stats = %+v, want one allowed resolution", stats)
	}
}

func TestResolveDeniesWhenNoSubtreeMatches(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "allow", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6", "1.1.1", true)}})
	mustAddEntry(t, v, "sys", "v3", 2, "allow")
	decision := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: "1.3.7.1"})
	if decision.Allowed || decision.Reason != "no-view-match" || decision.MatchedSubtree != -1 || decision.ViewName != "allow" {
		t.Fatalf("decision = %+v, want a no-view-match denial", decision)
	}
	if stats := v.Stats(); stats.Denied != 1 {
		t.Fatalf("denied = %d, want 1", stats.Denied)
	}
}

func TestResolveDeniesExcludedSubtree(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "block", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6.9", "1.1.1.1", false)}})
	mustAddEntry(t, v, "sys", "v3", 2, "block")
	decision := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: "1.3.6.9"})
	if decision.Allowed || decision.Reason != "excluded" || decision.MatchedSubtree != 0 {
		t.Fatalf("decision = %+v, want the excluded subtree to deny", decision)
	}
}

func TestResolveRespectsOIDSegmentBoundary(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "allow", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6", "1.1.1", true)}})
	mustAddEntry(t, v, "sys", "v3", 2, "allow")
	allowed := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: "1.3.6.1"})
	if !allowed.Allowed {
		t.Fatalf("1.3.6.1 decision = %+v, want allowed", allowed)
	}
	for _, oid := range []string{"1.3.60", "1.3.60.1"} {
		decision := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: oid})
		if decision.Allowed || decision.Reason != "no-view-match" {
			t.Fatalf("%s decision = %+v, want a segment boundary denial", oid, decision)
		}
	}
	if stats := v.Stats(); stats.Resolutions != 3 || stats.Allowed != 1 || stats.Denied != 2 {
		t.Fatalf("stats = %+v, want one allowed and two denied", stats)
	}
}

func TestResolveAppliesMaskWildcards(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "allow", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6.1", "1.0.1.1", true)}})
	mustAddEntry(t, v, "sys", "v3", 2, "allow")
	for _, oid := range []string{"1.9.6.1", "1.9.6.1.5"} {
		decision := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: oid})
		if !decision.Allowed {
			t.Fatalf("%s decision = %+v, want a wildcard match", oid, decision)
		}
	}
	decision := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: "1.9.7.1"})
	if decision.Allowed {
		t.Fatalf("1.9.7.1 decision = %+v, want a fixed segment mismatch", decision)
	}
	if stats := v.Stats(); stats.Allowed != 2 || stats.Denied != 1 {
		t.Fatalf("stats = %+v, want two allowed and one denied", stats)
	}
}

func TestResolveDeniesInsufficientSecurityLevel(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "strict", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6", "1.1.1", true)}})
	mustAddEntry(t, v, "sys", "v3", 3, "strict")
	lower := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: "1.3.6.1"})
	if lower.Allowed || lower.Reason != "no-entry" || lower.ViewName != "" || lower.MatchedSubtree != -1 {
		t.Fatalf("lower level decision = %+v, want a no-entry denial", lower)
	}
	exact := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 3, OID: "1.3.6.1"})
	if !exact.Allowed || exact.ViewName != "strict" {
		t.Fatalf("exact level decision = %+v, want allowed by strict", exact)
	}
	if stats := v.Stats(); stats.Resolutions != 2 || stats.Allowed != 1 || stats.Denied != 1 {
		t.Fatalf("stats = %+v, want one allowed and one denied", stats)
	}
}

func TestResolveRejectsInvalidRequests(t *testing.T) {
	v := newVACM(vacmConfig())
	if _, err := v.Resolve(impl.AccessRequest{SecurityModel: "v3", SecurityLevel: 2, OID: "1.3.6.1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank context error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.Resolve(impl.AccessRequest{Context: "sys", SecurityLevel: 2, OID: "1.3.6.1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank model error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.Resolve(impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 0, OID: "1.3.6.1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero level error = %v, want ErrInvalidRequest", err)
	}
	if _, err := v.Resolve(impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 4, OID: "1.3.6.1"}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("high level error = %v, want ErrInvalidRequest", err)
	}
	for _, oid := range []string{"1..3", "1.a.3", "1.4294967296"} {
		if _, err := v.Resolve(impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: oid}); !errors.Is(err, impl.ErrInvalidOID) {
			t.Fatalf("oid %q error = %v, want ErrInvalidOID", oid, err)
		}
	}
	if stats := v.Stats(); stats.Resolutions != 0 {
		t.Fatalf("resolutions after rejected requests = %d, want 0", stats.Resolutions)
	}
}

func TestSnapshotRestorePreservesViewsEntriesAndStats(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "allow", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6.1", "1.0.1.1", true)}})
	mustAddView(t, v, impl.View{Name: "block", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6.9", "1.1.1.1", false)}})
	mustAddEntry(t, v, "sys", "v3", 1, "allow")
	mustAddEntry(t, v, "sys", "v3", 3, "block")
	allowed := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 1, OID: "1.3.6.1"})
	blocked := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 3, OID: "1.3.6.9"})
	before := v.Stats()
	data, err := v.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newVACM(impl.VacmConfig{MaxViews: 1, MaxSubtreesPerView: 1, MaxEntries: 1})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Stats(); got != before {
		t.Fatalf("restored stats = %+v, want %+v", got, before)
	}
	if view, ok := restored.View("allow"); !ok || len(view.Subtrees) != 1 || view.Subtrees[0].Mask != "1.0.1.1" {
		t.Fatalf("restored view = %+v/%v, want the masked allow view", view, ok)
	}
	entry, ok := restored.AccessEntryFor("sys", "v3", 3)
	if !ok || entry.ViewName != "block" {
		t.Fatalf("restored entry = %+v/%v, want block at level 3", entry, ok)
	}
	if again := mustResolve(t, restored, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 1, OID: "1.3.6.1"}); again != allowed {
		t.Fatalf("allowed decision after restore = %+v, want %+v", again, allowed)
	}
	if again := mustResolve(t, restored, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 3, OID: "1.3.6.9"}); again != blocked {
		t.Fatalf("blocked decision after restore = %+v, want %+v", again, blocked)
	}
	if err := restored.RemoveAccessEntry("sys", "v3", 3); err != nil {
		t.Fatalf("RemoveAccessEntry after restore failed: %v", err)
	}
	if err := restored.RemoveView("block"); err != nil {
		t.Fatalf("RemoveView after restore failed: %v", err)
	}
	if _, ok := restored.View("block"); ok {
		t.Fatal("removed view survived the removal")
	}
}

func TestRestoreRejectsMalformedAndKeepsConfig(t *testing.T) {
	v := newVACM(vacmConfig())
	mustAddView(t, v, impl.View{Name: "allow", Subtrees: []impl.ViewSubtree{vacmSubtree("1.3.6", "1.1.1", true)}})
	mustAddEntry(t, v, "sys", "v3", 2, "allow")
	before := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: "1.3.6.1"})
	statsBefore := v.Stats()
	if err := v.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := v.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object restore error = %v, want ErrBadSnapshot", err)
	}
	if after := v.Stats(); after != statsBefore {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, statsBefore)
	}
	if _, ok := v.View("allow"); !ok {
		t.Fatal("view disappeared after bad restore")
	}
	if entry, ok := v.AccessEntryFor("sys", "v3", 2); !ok || entry.ViewName != "allow" {
		t.Fatalf("entry after bad restore = %+v/%v, want allow", entry, ok)
	}
	again := mustResolve(t, v, impl.AccessRequest{Context: "sys", SecurityModel: "v3", SecurityLevel: 2, OID: "1.3.6.1"})
	if again != before {
		t.Fatalf("decision after bad restore = %+v, want %+v", again, before)
	}
}
