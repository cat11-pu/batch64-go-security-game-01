package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-safety-vuln-04"
)

func newPathGuard(segment, depth, path int) *impl.ReservedNamePathGuard {
	return impl.NewReservedNamePathGuard(impl.PathGuardConfig{
		MaxSegmentLength: segment,
		MaxDepth:         depth,
		MaxPathLength:    path,
	})
}

func TestConfigAndEmptyPath(t *testing.T) {
	g := newPathGuard(16, 4, 120)
	cfg := g.Config()
	if cfg.MaxSegmentLength != 16 || cfg.MaxDepth != 4 || cfg.MaxPathLength != 120 {
		t.Fatalf("Config = %+v, want the constructed bounds", cfg)
	}
	for _, raw := range []string{"", "   ", "/./.", `\`} {
		if _, err := g.Check(raw); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("Check(%q) error = %v, want ErrInvalidRequest", raw, err)
		}
	}
	stats := g.Stats()
	if stats.Checked != 4 || stats.Rejected != 4 || stats.Registered != 0 {
		t.Fatalf("stats = %+v, want four rejected checks", stats)
	}
}

func TestNormalizeFoldsCaseAndSeparators(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	cases := map[string]string{
		"/Data//Docs/./File.TXT": "/data/docs/file.txt",
		`\Srv\App\..\Lib`:        "/srv/lib",
		"/tmp/a..b":              "/tmp/a..b",
		"/tmp/./x/../y":          "/tmp/y",
	}
	for raw, want := range cases {
		got, err := g.Normalize(raw)
		if err != nil {
			t.Fatalf("Normalize(%q) failed: %v", raw, err)
		}
		if got != want {
			t.Fatalf("Normalize(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestReservedDeviceNameWithExtension(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	reserved, device := g.IsReservedSegment("aux.txt")
	if !reserved || device != "AUX" {
		t.Fatalf("IsReservedSegment(aux.txt) = %v/%q, want true/AUX", reserved, device)
	}
	if reserved, _ := g.IsReservedSegment("auxiliary"); reserved {
		t.Fatal("auxiliary was treated as a reserved device name")
	}
	decision, err := g.Check("/tmp/AUX.txt")
	if !errors.Is(err, impl.ErrReservedName) {
		t.Fatalf("Check error = %v, want ErrReservedName", err)
	}
	if decision.Accepted {
		t.Fatal("rejected decision reports Accepted")
	}
	if len(decision.Segments) != 2 {
		t.Fatalf("segments = %d, want 2", len(decision.Segments))
	}
	last := decision.Segments[1]
	if !last.Reserved || last.Device != "AUX" {
		t.Fatalf("last segment = %+v, want reserved AUX", last)
	}
	if stats := g.Stats(); stats.Reserved != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one reserved rejection", stats)
	}
}

func TestTrailingSpacesAndDotsBeforeReservedMatch(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	for _, segment := range []string{"CON", "con.", "CON...", "con ."} {
		if ok, device := g.IsReservedSegment(segment); !ok || device != "CON" {
			t.Fatalf("IsReservedSegment(%q) = %v/%q, want true/CON", segment, ok, device)
		}
	}
	got, err := g.Normalize("/tmp/file. ")
	if err != nil {
		t.Fatalf("Normalize failed: %v", err)
	}
	if got != "/tmp/file" {
		t.Fatalf("Normalize(/tmp/file. ) = %q, want /tmp/file", got)
	}
	if _, err := g.Check("/tmp/CON./x"); !errors.Is(err, impl.ErrReservedName) {
		t.Fatalf("Check error = %v, want ErrReservedName", err)
	}
}

func TestAlternateDataStreamRejected(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	if _, err := g.Check("/tmp/file.txt:stream"); !errors.Is(err, impl.ErrAlternateDataStream) {
		t.Fatalf("literal colon error = %v, want ErrAlternateDataStream", err)
	}
	if _, err := g.Check("/tmp/a%3Ab"); !errors.Is(err, impl.ErrAlternateDataStream) {
		t.Fatalf("decoded colon error = %v, want ErrAlternateDataStream", err)
	}
	if _, err := g.Check("/tmp/a%3ab/c"); !errors.Is(err, impl.ErrAlternateDataStream) {
		t.Fatalf("decoded lowercase colon error = %v, want ErrAlternateDataStream", err)
	}
}

func TestControlAndInvalidEncodingRejected(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	cases := []struct {
		raw  string
		want error
	}{
		{"/tmp/a%00b", impl.ErrControlCharacter},
		{"/tmp/a%7Fb", impl.ErrControlCharacter},
		{"/tmp/%zz", impl.ErrInvalidEncoding},
		{"/tmp/a%2", impl.ErrInvalidEncoding},
		{"/tmp/%2f", impl.ErrInvalidEncoding},
		{"/tmp/%c0%80", impl.ErrInvalidEncoding},
	}
	for _, c := range cases {
		if _, err := g.Check(c.raw); !errors.Is(err, c.want) {
			t.Fatalf("Check(%q) error = %v, want %v", c.raw, err, c.want)
		}
	}
}

func TestRegisterFoldsAndRejectsSecondName(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	first, err := g.Register("/tmp/Report.", impl.KindFile)
	if err != nil {
		t.Fatalf("first Register failed: %v", err)
	}
	if !first.Accepted || !first.Registered || first.Normalized != "/tmp/report" {
		t.Fatalf("first decision = %+v, want a registered /tmp/report", first)
	}
	second, err := g.Register("/TMP/report", impl.KindFile)
	if !errors.Is(err, impl.ErrNameConflict) {
		t.Fatalf("second Register error = %v, want ErrNameConflict", err)
	}
	if second.Accepted || second.Registered {
		t.Fatalf("second decision = %+v, want a rejected decision", second)
	}
	record, ok := g.Lookup("/tmp/REPORT.")
	if !ok {
		t.Fatal("Lookup missed the registered name")
	}
	if record.Original != "/tmp/Report." || record.Kind != impl.KindFile || record.Sequence != 1 {
		t.Fatalf("record = %+v, want the original spelling with sequence 1", record)
	}
	stats := g.Stats()
	if stats.Checked != 2 || stats.Registered != 1 || stats.Rejected != 1 || stats.Conflicts != 1 {
		t.Fatalf("stats = %+v, want one registration and one conflict", stats)
	}
}

func TestWithinRootComparesWholeSegments(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	if ok, err := g.WithinRoot("/srv/app", "/srv/app/bin/tool"); err != nil || !ok {
		t.Fatalf("WithinRoot(child) = %v/%v, want true", ok, err)
	}
	if ok, err := g.WithinRoot("/srv/app", "/srv/app"); err != nil || !ok {
		t.Fatalf("WithinRoot(equal) = %v/%v, want true", ok, err)
	}
	if ok, err := g.WithinRoot("/srv/app", "/srv/appendix/file"); err != nil || ok {
		t.Fatalf("WithinRoot(prefix sibling) = %v/%v, want false", ok, err)
	}
	if ok, err := g.WithinRoot("/srv/app", "/srv"); err != nil || ok {
		t.Fatalf("WithinRoot(parent) = %v/%v, want false", ok, err)
	}
	if _, err := g.WithinRoot("/srv/app", "relative/x"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("relative candidate error = %v, want ErrInvalidRequest", err)
	}
}

func TestResolveRelativeLexicalAndEscape(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	got, err := g.ResolveRelative("/srv/app", "logs/../data/./file.txt")
	if err != nil {
		t.Fatalf("ResolveRelative failed: %v", err)
	}
	if got != "/srv/app/data/file.txt" {
		t.Fatalf("ResolveRelative = %q, want /srv/app/data/file.txt", got)
	}
	got, err = g.ResolveRelative("/srv/app", "./sub/../x")
	if err != nil {
		t.Fatalf("inner resolution failed: %v", err)
	}
	if got != "/srv/app/x" {
		t.Fatalf("inner resolution = %q, want /srv/app/x", got)
	}
	if _, err := g.ResolveRelative("/srv/app", "../../etc/passwd"); !errors.Is(err, impl.ErrEscapesRoot) {
		t.Fatalf("escaping error = %v, want ErrEscapesRoot", err)
	}
	if _, err := g.ResolveRelative("/srv/app", ".."); !errors.Is(err, impl.ErrEscapesRoot) {
		t.Fatalf("base climb error = %v, want ErrEscapesRoot", err)
	}
}

func TestPathBudgets(t *testing.T) {
	segmentGuard := newPathGuard(4, 8, 200)
	if _, err := segmentGuard.Check("/abcde"); !errors.Is(err, impl.ErrSegmentBudget) {
		t.Fatalf("segment error = %v, want ErrSegmentBudget", err)
	}
	if _, err := segmentGuard.Check("/abcd"); err != nil {
		t.Fatalf("segment at limit failed: %v", err)
	}
	depthGuard := newPathGuard(8, 2, 200)
	if _, err := depthGuard.Check("/a/b/c"); !errors.Is(err, impl.ErrDepthBudget) {
		t.Fatalf("depth error = %v, want ErrDepthBudget", err)
	}
	if _, err := depthGuard.Check("/a/b"); err != nil {
		t.Fatalf("depth at limit failed: %v", err)
	}
	pathGuard := newPathGuard(8, 8, 5)
	if _, err := pathGuard.Check("/abcdef"); !errors.Is(err, impl.ErrPathBudget) {
		t.Fatalf("path error = %v, want ErrPathBudget", err)
	}
	if _, err := pathGuard.Check("/abcd"); err != nil {
		t.Fatalf("path at limit failed: %v", err)
	}
}

func TestConcurrentRegisterSingleWinner(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	const workers = 16
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := g.Register("/tmp/Shared.TXT", impl.KindFile)
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	accepted := 0
	conflicts := 0
	for err := range errs {
		switch {
		case err == nil:
			accepted++
		case errors.Is(err, impl.ErrNameConflict):
			conflicts++
		default:
			t.Fatalf("unexpected register error = %v", err)
		}
	}
	if accepted != 1 || conflicts != workers-1 {
		t.Fatalf("accepted/conflicts = %d/%d, want 1/%d", accepted, conflicts, workers-1)
	}
	stats := g.Stats()
	if stats.Registered != 1 || stats.Conflicts != workers-1 {
		t.Fatalf("stats = %+v, want one registration and %d conflicts", stats, workers-1)
	}
}

func TestSnapshotRestoreKeepsRegistry(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	if _, err := g.Register("/tmp/one", impl.KindFile); err != nil {
		t.Fatalf("first Register failed: %v", err)
	}
	if _, err := g.Register("/srv/two.txt", impl.KindDir); err != nil {
		t.Fatalf("second Register failed: %v", err)
	}
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newPathGuard(4, 2, 20)
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config() != g.Config() {
		t.Fatalf("restored Config = %+v, want %+v", restored.Config(), g.Config())
	}
	record, ok := restored.Lookup("/TMP/ONE")
	if !ok || record.Sequence != 1 || record.Kind != impl.KindFile {
		t.Fatalf("restored record = %+v/%v, want the first file record", record, ok)
	}
	if _, err := restored.Register("/tmp/one", impl.KindDir); !errors.Is(err, impl.ErrNameConflict) {
		t.Fatalf("conflict after restore = %v, want ErrNameConflict", err)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	if _, err := g.Register("/tmp/keep.txt", impl.KindFile); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	before := g.Stats()
	for _, payload := range [][]byte{nil, {}, []byte("not-a-snapshot"), []byte("{}")} {
		if err := g.Restore(payload); !errors.Is(err, impl.ErrBadSnapshot) {
			t.Fatalf("Restore(%q) error = %v, want ErrBadSnapshot", payload, err)
		}
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after malformed restore = %+v, want %+v", after, before)
	}
	if _, ok := g.Lookup("/tmp/keep.txt"); !ok {
		t.Fatal("registration disappeared after a rejected restore")
	}
	if _, err := g.Register("/tmp/keep.txt", impl.KindFile); !errors.Is(err, impl.ErrNameConflict) {
		t.Fatalf("conflict after rejected restore = %v, want ErrNameConflict", err)
	}
}

func TestDecisionMapsOriginalSegments(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	decision, err := g.Check("/Srv/App/LOG.TXT")
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if decision.Normalized != "/srv/app/log.txt" || !decision.Accepted {
		t.Fatalf("decision = %+v, want an accepted /srv/app/log.txt", decision)
	}
	if len(decision.Segments) != 3 {
		t.Fatalf("segments = %d, want 3", len(decision.Segments))
	}
	want := []struct{ original, normalized string }{
		{"Srv", "srv"},
		{"App", "app"},
		{"LOG.TXT", "log.txt"},
	}
	for i, w := range want {
		segment := decision.Segments[i]
		if segment.Original != w.original || segment.Decoded != w.original || segment.Normalized != w.normalized {
			t.Fatalf("segment %d = %+v, want %q folded to %q", i, segment, w.original, w.normalized)
		}
	}
	rejected, err := g.Check("/tmp/AUX.txt")
	if !errors.Is(err, impl.ErrReservedName) {
		t.Fatalf("reserved check error = %v, want ErrReservedName", err)
	}
	if rejected.Accepted || len(rejected.Segments) != 2 {
		t.Fatalf("rejected decision = %+v, want two mapped segments", rejected)
	}
	if !rejected.Segments[1].Reserved || rejected.Segments[1].Device != "AUX" {
		t.Fatalf("rejected segment = %+v, want reserved AUX", rejected.Segments[1])
	}
}

func TestReservedNameBoundaries(t *testing.T) {
	g := newPathGuard(16, 8, 200)
	for _, segment := range []string{"COM1", "lpt9.txt", "PRN", "nul"} {
		if ok, _ := g.IsReservedSegment(segment); !ok {
			t.Fatalf("IsReservedSegment(%q) = false, want true", segment)
		}
	}
	for _, segment := range []string{"COM0", "COM10", "LPT", "lp10.txt", "con-artist"} {
		if ok, device := g.IsReservedSegment(segment); ok {
			t.Fatalf("IsReservedSegment(%q) = true/%q, want false", segment, device)
		}
	}
}
