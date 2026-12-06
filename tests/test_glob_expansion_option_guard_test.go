package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-safety-vuln-03"
)

func globConfig() impl.GlobConfig {
	return impl.GlobConfig{
		Root:                "root",
		MaxEntries:          8,
		MaxArgBytes:         256,
		MaxPatternBytes:     32,
		MaxDirectoryEntries: 16,
	}
}

func mustAddDir(t *testing.T, g *impl.GlobExpansionOptionGuard, path string, entries ...impl.DirEntry) {
	t.Helper()
	if err := g.AddDirectory(path, entries); err != nil {
		t.Fatalf("AddDirectory(%q) failed: %v", path, err)
	}
}

func fileEntry(name string) impl.DirEntry {
	return impl.DirEntry{Name: name}
}

func dirEntry(name string) impl.DirEntry {
	return impl.DirEntry{Name: name, Dir: true}
}

func TestConfigRejectsBadRootAndBounds(t *testing.T) {
	invalid := []impl.GlobConfig{
		{Root: "", MaxEntries: 4, MaxArgBytes: 64, MaxPatternBytes: 16, MaxDirectoryEntries: 4},
		{Root: "/root", MaxEntries: 4, MaxArgBytes: 64, MaxPatternBytes: 16, MaxDirectoryEntries: 4},
		{Root: "root/", MaxEntries: 4, MaxArgBytes: 64, MaxPatternBytes: 16, MaxDirectoryEntries: 4},
		{Root: "root//sub", MaxEntries: 4, MaxArgBytes: 64, MaxPatternBytes: 16, MaxDirectoryEntries: 4},
		{Root: "root/../x", MaxEntries: 4, MaxArgBytes: 64, MaxPatternBytes: 16, MaxDirectoryEntries: 4},
		{Root: "root", MaxEntries: 0, MaxArgBytes: 64, MaxPatternBytes: 16, MaxDirectoryEntries: 4},
		{Root: "root", MaxEntries: 4, MaxArgBytes: 0, MaxPatternBytes: 16, MaxDirectoryEntries: 4},
		{Root: "root", MaxEntries: 4, MaxArgBytes: 64, MaxPatternBytes: 0, MaxDirectoryEntries: 4},
		{Root: "root", MaxEntries: 4, MaxArgBytes: 64, MaxPatternBytes: 16, MaxDirectoryEntries: 0},
	}
	for _, cfg := range invalid {
		g := impl.NewGlobExpansionOptionGuard(cfg)
		if _, err := g.Expand("x"); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("Expand with config %+v error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	if g.Config() != globConfig() {
		t.Fatalf("Config = %+v, want %+v", g.Config(), globConfig())
	}
	mustAddDir(t, g, "root")
	if got, err := g.Expand("x"); err != nil || len(got) != 0 {
		t.Fatalf("Expand on empty root = %v/%v, want no matches", got, err)
	}
}

func TestAddDirectoryRejectsEscapesAndBadEntries(t *testing.T) {
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	for _, path := range []string{"other", "/root", "root/../x", "root//sub", "root/"} {
		if err := g.AddDirectory(path, nil); !errors.Is(err, impl.ErrInvalidPath) {
			t.Fatalf("AddDirectory(%q) error = %v, want ErrInvalidPath", path, err)
		}
	}
	badEntries := [][]impl.DirEntry{
		{{Name: ""}},
		{{Name: "a/b"}},
		{{Name: "."}},
		{{Name: ".."}},
		{{Name: "same"}, {Name: "same"}},
	}
	for _, entries := range badEntries {
		if err := g.AddDirectory("root", entries); !errors.Is(err, impl.ErrInvalidEntry) {
			t.Fatalf("AddDirectory with entries %+v error = %v, want ErrInvalidEntry", entries, err)
		}
	}
	many := make([]impl.DirEntry, 17)
	for i := range many {
		many[i] = impl.DirEntry{Name: "name"}
	}
	if err := g.AddDirectory("root", many); !errors.Is(err, impl.ErrInvalidEntry) {
		t.Fatalf("entry budget error = %v, want ErrInvalidEntry", err)
	}
	mustAddDir(t, g, "root", fileEntry("a.txt"))
	if g.Generation() != 1 {
		t.Fatalf("generation = %d, want 1", g.Generation())
	}
}

func TestAddDirectoryReplacesAndBumpsGeneration(t *testing.T) {
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	if g.Generation() != 0 {
		t.Fatalf("initial generation = %d, want 0", g.Generation())
	}
	mustAddDir(t, g, "root", fileEntry("a.txt"))
	if g.Generation() != 1 || g.Freeze() != 1 {
		t.Fatalf("generation = %d/%d, want 1", g.Generation(), g.Freeze())
	}
	mustAddDir(t, g, "root", fileEntry("b.txt"))
	if g.Generation() != 2 {
		t.Fatalf("generation after replacement = %d, want 2", g.Generation())
	}
	got, err := g.Expand("*.txt")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"root/b.txt"}) {
		t.Fatalf("expanded = %v, want the replacement entry", got)
	}
	stats := g.Stats()
	if stats.Directories != 1 || stats.Entries != 1 || stats.Generations != 2 || stats.Expansions != 1 {
		t.Fatalf("stats = %+v, want one directory replaced twice", stats)
	}
}

func TestExpandRejectsEmptyAndOverlongPatterns(t *testing.T) {
	cfg := globConfig()
	cfg.MaxPatternBytes = 8
	g := impl.NewGlobExpansionOptionGuard(cfg)
	if _, err := g.Expand(""); !errors.Is(err, impl.ErrInvalidPattern) {
		t.Fatalf("empty pattern error = %v, want ErrInvalidPattern", err)
	}
	if _, err := g.Expand("abcdefghi"); !errors.Is(err, impl.ErrPatternBudget) {
		t.Fatalf("overlong pattern error = %v, want ErrPatternBudget", err)
	}
	if stats := g.Stats(); stats.Expansions != 0 {
		t.Fatalf("expansions after rejected patterns = %d, want 0", stats.Expansions)
	}
}

func TestExpandRejectsAbsoluteAndParentPatterns(t *testing.T) {
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	for _, pattern := range []string{"/etc/passwd", "../x", "a/../b", "a//b", "a/b/"} {
		if _, err := g.Expand(pattern); !errors.Is(err, impl.ErrPatternEscape) {
			t.Fatalf("Expand(%q) error = %v, want ErrPatternEscape", pattern, err)
		}
	}
	if stats := g.Stats(); stats.Expansions != 0 || stats.Directories != 0 {
		t.Fatalf("stats after escapes = %+v, want no directory access", stats)
	}
}

func TestExpandStarMatchesOneSegment(t *testing.T) {
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	mustAddDir(t, g, "root", fileEntry("b.txt"), fileEntry("a.txt"), dirEntry("sub"))
	mustAddDir(t, g, "root/sub", fileEntry("inner.txt"))
	got, err := g.Expand("*.txt")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"root/a.txt", "root/b.txt"}) {
		t.Fatalf("expanded = %v, want the two root text files", got)
	}
	all, err := g.Expand("*")
	if err != nil {
		t.Fatalf("Expand(*) failed: %v", err)
	}
	if !reflect.DeepEqual(all, []string{"root/a.txt", "root/b.txt", "root/sub"}) {
		t.Fatalf("Expand(*) = %v, want sorted entries including the directory", all)
	}
}

func TestExpandQuestionMatchesOneCharacter(t *testing.T) {
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	mustAddDir(t, g, "root", fileEntry("a1.txt"), fileEntry("a2.txt"), fileEntry("abc.txt"))
	got, err := g.Expand("a?.txt")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"root/a1.txt", "root/a2.txt"}) {
		t.Fatalf("expanded = %v, want a1 and a2 only", got)
	}
}

func TestExpandLiteralSegments(t *testing.T) {
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	mustAddDir(t, g, "root", dirEntry("sub"), fileEntry("top.log"))
	mustAddDir(t, g, "root/sub", fileEntry("y.log"), fileEntry("x.log"))
	got, err := g.Expand("sub/*.log")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"root/sub/x.log", "root/sub/y.log"}) {
		t.Fatalf("expanded = %v, want the two logs below sub", got)
	}
	if single, err := g.Expand("sub"); err != nil || !reflect.DeepEqual(single, []string{"root/sub"}) {
		t.Fatalf("literal expand = %v/%v, want root/sub", single, err)
	}
}

func TestExpandHonoursHiddenEntries(t *testing.T) {
	entries := []impl.DirEntry{fileEntry(".secret.txt"), fileEntry("visible.txt")}
	hidden := impl.NewGlobExpansionOptionGuard(globConfig())
	mustAddDir(t, hidden, "root", entries...)
	got, err := hidden.Expand("*.txt")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if !reflect.DeepEqual(got, []string{"root/visible.txt"}) {
		t.Fatalf("expanded = %v, want the visible file only", got)
	}
	literal, err := hidden.Expand(".secret.txt")
	if err != nil || !reflect.DeepEqual(literal, []string{"root/.secret.txt"}) {
		t.Fatalf("literal hidden expand = %v/%v, want the secret file", literal, err)
	}
	cfg := globConfig()
	cfg.AllowHidden = true
	visible := impl.NewGlobExpansionOptionGuard(cfg)
	mustAddDir(t, visible, "root", entries...)
	all, err := visible.Expand("*.txt")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if !reflect.DeepEqual(all, []string{"root/.secret.txt", "root/visible.txt"}) {
		t.Fatalf("expanded with hidden = %v, want both files", all)
	}
}

func TestExpandEnforcesEntryBudget(t *testing.T) {
	cfg := globConfig()
	cfg.MaxEntries = 2
	g := impl.NewGlobExpansionOptionGuard(cfg)
	mustAddDir(t, g, "root", fileEntry("a"), fileEntry("b"), fileEntry("c"))
	if _, err := g.Expand("*"); !errors.Is(err, impl.ErrEntryBudget) {
		t.Fatalf("entry budget error = %v, want ErrEntryBudget", err)
	}
	if stats := g.Stats(); stats.Expansions != 0 {
		t.Fatalf("expansions after budget error = %d, want 0", stats.Expansions)
	}
}

func TestAssemblePlacesHyphenAfterTerminator(t *testing.T) {
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	mustAddDir(t, g, "root", fileEntry("-rf"), fileEntry("keep.txt"))
	assembly, err := g.Assemble("cmd", []string{"-v"}, []string{"*"}, g.Freeze())
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}
	want := []string{"-v", "--", "root/-rf", "root/keep.txt"}
	if !reflect.DeepEqual(assembly.Args, want) {
		t.Fatalf("args = %v, want %v", assembly.Args, want)
	}
	if !assembly.Terminated || !assembly.Sealed || assembly.Options != 1 || assembly.Binary != "cmd" {
		t.Fatalf("assembly = %+v, want a sealed terminated assembly", assembly)
	}
	if !reflect.DeepEqual(g.Args(assembly), want) {
		t.Fatalf("Args = %v, want %v", g.Args(assembly), want)
	}
	if err := g.Check(assembly); err != nil {
		t.Fatalf("Check failed: %v", err)
	}
}

func TestAssembleKeepsNamesWithSpacesWhole(t *testing.T) {
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	mustAddDir(t, g, "root", fileEntry("two words.txt"), fileEntry("plain.txt"))
	assembly, err := g.Assemble("cmd", nil, []string{"*.txt"}, g.Freeze())
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}
	want := []string{"root/plain.txt", "root/two words.txt"}
	if !reflect.DeepEqual(assembly.Args, want) {
		t.Fatalf("args = %v, want %v with the space preserved", assembly.Args, want)
	}
	if assembly.Terminated || !assembly.Sealed {
		t.Fatalf("assembly = %+v, want sealed without a terminator", assembly)
	}
}

func TestAssembleRejectsStaleGeneration(t *testing.T) {
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	mustAddDir(t, g, "root", dirEntry("sub"))
	mustAddDir(t, g, "root/sub", fileEntry("x.log"))
	generation := g.Freeze()
	assembly, err := g.Assemble("cmd", nil, []string{"*"}, generation)
	if err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}
	if err := g.Check(assembly); err != nil {
		t.Fatalf("Check before change failed: %v", err)
	}
	mustAddDir(t, g, "root", dirEntry("other"))
	if err := g.Check(assembly); !errors.Is(err, impl.ErrSnapshotChanged) {
		t.Fatalf("stale Check error = %v, want ErrSnapshotChanged", err)
	}
	if _, err := g.Assemble("cmd", nil, []string{"*"}, generation); !errors.Is(err, impl.ErrSnapshotChanged) {
		t.Fatalf("stale Assemble error = %v, want ErrSnapshotChanged", err)
	}
}

func TestAssembleEnforcesArgByteBudget(t *testing.T) {
	cfg := globConfig()
	cfg.MaxArgBytes = 12
	g := impl.NewGlobExpansionOptionGuard(cfg)
	mustAddDir(t, g, "root", fileEntry("aaaa.txt"), fileEntry("bbbb.txt"))
	if _, err := g.Assemble("cmd", nil, []string{"*.txt"}, g.Freeze()); !errors.Is(err, impl.ErrArgBudget) {
		t.Fatalf("argument byte budget error = %v, want ErrArgBudget", err)
	}
}

func TestSnapshotRestoreKeepsDirectoriesAndCounters(t *testing.T) {
	g := impl.NewGlobExpansionOptionGuard(globConfig())
	mustAddDir(t, g, "root", fileEntry("a.txt"), dirEntry("sub"))
	mustAddDir(t, g, "root/sub", fileEntry("x.log"))
	if _, err := g.Expand("*.txt"); err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	if _, err := g.Assemble("cmd", nil, []string{"*.txt"}, g.Freeze()); err != nil {
		t.Fatalf("Assemble failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := impl.NewGlobExpansionOptionGuard(globConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Generation() != g.Generation() {
		t.Fatalf("restored generation = %d, want %d", restored.Generation(), g.Generation())
	}
	before, err := g.Expand("*.txt")
	if err != nil {
		t.Fatalf("Expand failed: %v", err)
	}
	after, err := restored.Expand("*.txt")
	if err != nil {
		t.Fatalf("restored Expand failed: %v", err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Fatalf("restored expansion = %v, want %v", after, before)
	}
	if err := restored.Restore([]byte("junk")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("junk restore error = %v, want ErrBadSnapshot", err)
	}
	if restored.Generation() != g.Generation() {
		t.Fatalf("generation after bad restore = %d, want %d", restored.Generation(), g.Generation())
	}
	stats := g.Stats()
	if stats.Directories != 2 || stats.Entries != 3 || stats.Generations != 2 || stats.Expansions != 2 || stats.Assemblies != 1 || stats.Sealed != 1 {
		t.Fatalf("stats = %+v, want two directories, two expansions and one sealed assembly", stats)
	}
}
