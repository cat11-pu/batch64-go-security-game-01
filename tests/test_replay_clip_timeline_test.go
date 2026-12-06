package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-dev-13"
)

func mustAddClip(t *testing.T, tl *impl.ReplayClipTimeline, clip impl.Clip) {
	t.Helper()
	if err := tl.AddClip(clip); err != nil {
		t.Fatalf("AddClip(%+v) failed: %v", clip, err)
	}
}

func mustBuildTimeline(t *testing.T, tl *impl.ReplayClipTimeline) impl.Timeline {
	t.Helper()
	timeline, err := tl.Build()
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	return timeline
}

func segmentFrames(segments []impl.TrackSegment) int {
	total := 0
	for _, segment := range segments {
		total += segment.Frames
	}
	return total
}

func TestAddClipValidation(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	bad := []impl.Clip{
		{ID: "", InFrame: 0, OutFrame: 10, Rate: 100},
		{ID: "clip-a", InFrame: -1, OutFrame: 10, Rate: 100},
		{ID: "clip-a", InFrame: 10, OutFrame: 10, Rate: 100},
		{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 49},
		{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 201},
	}
	for _, clip := range bad {
		if err := tl.AddClip(clip); !errors.Is(err, impl.ErrInvalidClip) {
			t.Fatalf("AddClip(%+v) error = %v, want ErrInvalidClip", clip, err)
		}
	}
	if got := tl.ClipCount(); got != 0 {
		t.Fatalf("clip count after rejected clips = %d, want 0", got)
	}
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 100})
	if got := tl.ClipCount(); got != 1 {
		t.Fatalf("clip count = %d, want 1", got)
	}
}

func TestDuplicateClipIgnored(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 100})
	if err := tl.AddClip(impl.Clip{ID: "clip-a", InFrame: 5, OutFrame: 20, Rate: 150}); err != nil {
		t.Fatalf("duplicate AddClip error = %v, want nil", err)
	}
	if got := tl.ClipCount(); got != 1 {
		t.Fatalf("clip count = %d, want 1", got)
	}
	clip, ok := tl.LookupClip("clip-a")
	if !ok || clip.InFrame != 0 || clip.OutFrame != 10 {
		t.Fatalf("stored clip = %+v/%v, want the first clip 0..10", clip, ok)
	}
	stats := tl.Stats()
	if stats.Clips != 1 || stats.DuplicatesIgnored != 1 {
		t.Fatalf("stats = %+v, want one clip and one ignored duplicate", stats)
	}
}

func TestRemoveClip(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 100})
	if err := tl.RemoveClip("clip-a"); err != nil {
		t.Fatalf("RemoveClip failed: %v", err)
	}
	if got := tl.ClipCount(); got != 0 {
		t.Fatalf("clip count = %d, want 0", got)
	}
	if len(tl.Clips()) != 0 {
		t.Fatalf("Clips = %v, want empty", tl.Clips())
	}
	if err := tl.RemoveClip("clip-a"); !errors.Is(err, impl.ErrClipNotFound) {
		t.Fatalf("second remove error = %v, want ErrClipNotFound", err)
	}
	if err := tl.RemoveClip("clip-missing"); !errors.Is(err, impl.ErrClipNotFound) {
		t.Fatalf("unknown remove error = %v, want ErrClipNotFound", err)
	}
}

func TestClipsSortedByInFrameThenID(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	mustAddClip(t, tl, impl.Clip{ID: "clip-c", InFrame: 10, OutFrame: 20, Rate: 100})
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 10, OutFrame: 15, Rate: 100})
	mustAddClip(t, tl, impl.Clip{ID: "clip-b", InFrame: 0, OutFrame: 5, Rate: 100})
	clips := tl.Clips()
	if len(clips) != 3 {
		t.Fatalf("clips = %+v, want three entries", clips)
	}
	want := []string{"clip-b", "clip-a", "clip-c"}
	for i, id := range want {
		if clips[i].ID != id {
			t.Fatalf("clips[%d] = %q, want %q", i, clips[i].ID, id)
		}
	}
}

func TestBuildRequiresClips(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	if _, err := tl.Build(); !errors.Is(err, impl.ErrNoClips) {
		t.Fatalf("empty build error = %v, want ErrNoClips", err)
	}
	if _, err := tl.Export(); !errors.Is(err, impl.ErrNoClips) {
		t.Fatalf("empty export error = %v, want ErrNoClips", err)
	}
	if stats := tl.Stats(); stats.Builds != 0 || stats.Exports != 0 || stats.Rejections != 0 {
		t.Fatalf("stats = %+v, want no builds, exports or rejections", stats)
	}
}

func TestBuildSingleClipTimeline(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 100})
	timeline := mustBuildTimeline(t, tl)
	if timeline.TotalFrames != 10 || timeline.Budget != 100 {
		t.Fatalf("timeline = %+v, want 10 frames and budget 100", timeline)
	}
	if len(timeline.Segments) != 1 {
		t.Fatalf("segments = %+v, want one segment", timeline.Segments)
	}
	segment := timeline.Segments[0]
	if segment.Kind != impl.SegmentClip || segment.ClipID != "clip-a" {
		t.Fatalf("segment = %+v, want one clip segment", segment)
	}
	if segment.StartFrame != 0 || segment.EndFrame != 10 || segment.SourceIn != 0 {
		t.Fatalf("segment bounds = %+v, want 0..10 from source 0", segment)
	}
	if segment.Frames != 10 || segment.PlayFrames != 10 {
		t.Fatalf("segment frames = %+v, want 10 timeline and 10 play frames", segment)
	}
}

func TestOverlapUnionFrames(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 100})
	mustAddClip(t, tl, impl.Clip{ID: "clip-b", InFrame: 5, OutFrame: 15, Rate: 100})
	timeline := mustBuildTimeline(t, tl)
	if timeline.TotalFrames != 15 {
		t.Fatalf("total frames = %d, want the 15 frame union", timeline.TotalFrames)
	}
	if got := segmentFrames(timeline.Segments); got != 15 {
		t.Fatalf("segment frames sum = %d, want 15", got)
	}
}

func TestContainedClipIsCovered(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 20, Rate: 100})
	mustAddClip(t, tl, impl.Clip{ID: "clip-b", InFrame: 5, OutFrame: 10, Rate: 100})
	timeline := mustBuildTimeline(t, tl)
	if timeline.TotalFrames != 20 {
		t.Fatalf("total frames = %d, want 20", timeline.TotalFrames)
	}
	if got := segmentFrames(timeline.Segments); got != 20 {
		t.Fatalf("segment frames sum = %d, want 20", got)
	}
}

func TestExportBudgetRejected(t *testing.T) {
	tl := impl.NewReplayClipTimeline(10)
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 11, Rate: 100})
	if _, err := tl.Export(); !errors.Is(err, impl.ErrExportBudget) {
		t.Fatalf("export over budget error = %v, want ErrExportBudget", err)
	}
	stats := tl.Stats()
	if stats.Rejections != 1 || stats.Exports != 0 {
		t.Fatalf("stats = %+v, want one rejection and no export", stats)
	}
	if got := tl.ClipCount(); got != 1 {
		t.Fatalf("clip count after rejection = %d, want 1", got)
	}
	if clip, ok := tl.LookupClip("clip-a"); !ok || clip.OutFrame != 11 {
		t.Fatalf("clip after rejection = %+v/%v, want it unchanged", clip, ok)
	}
}

func TestExportWithinBudget(t *testing.T) {
	tl := impl.NewReplayClipTimeline(20)
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 100})
	mustAddClip(t, tl, impl.Clip{ID: "clip-b", InFrame: 5, OutFrame: 15, Rate: 100})
	result, err := tl.Export()
	if err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	if result.TotalFrames != 15 || result.Budget != 20 {
		t.Fatalf("export = %+v, want 15 frames within budget 20", result)
	}
	if len(result.Segments) != 2 {
		t.Fatalf("export segments = %+v, want two segments", result.Segments)
	}
	if stats := tl.Stats(); stats.Exports != 1 || stats.Rejections != 0 {
		t.Fatalf("stats = %+v, want one export and no rejection", stats)
	}
}

func TestBuiltTimelineSurvivesClipRemoval(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 100})
	timeline := mustBuildTimeline(t, tl)
	if err := tl.RemoveClip("clip-a"); err != nil {
		t.Fatalf("RemoveClip failed: %v", err)
	}
	if timeline.TotalFrames != 10 || len(timeline.Segments) != 1 {
		t.Fatalf("timeline after removal = %+v, want the original 10 frame timeline", timeline)
	}
	if got := tl.ClipCount(); got != 0 {
		t.Fatalf("clip count = %d, want 0", got)
	}
}

func TestLookupClip(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	if _, ok := tl.LookupClip("clip-missing"); ok {
		t.Fatal("LookupClip found an unknown clip")
	}
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 3, OutFrame: 9, Rate: 150})
	clip, ok := tl.LookupClip("clip-a")
	if !ok {
		t.Fatal("LookupClip missed clip-a")
	}
	if clip.InFrame != 3 || clip.OutFrame != 9 || clip.Rate != 150 {
		t.Fatalf("clip = %+v, want 3..9 at rate 150", clip)
	}
}

func TestStatsCounters(t *testing.T) {
	tl := impl.NewReplayClipTimeline(50)
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 5, Rate: 100})
	mustAddClip(t, tl, impl.Clip{ID: "clip-b", InFrame: 5, OutFrame: 10, Rate: 100})
	if err := tl.AddClip(impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 5, Rate: 100}); err != nil {
		t.Fatalf("duplicate AddClip error = %v, want nil", err)
	}
	if _, err := tl.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	if _, err := tl.Export(); err != nil {
		t.Fatalf("Export failed: %v", err)
	}
	stats := tl.Stats()
	if stats.Clips != 2 || stats.DuplicatesIgnored != 1 || stats.Builds != 1 || stats.Exports != 1 || stats.Rejections != 0 {
		t.Fatalf("stats = %+v, want 2 clips, 1 ignored, 1 build, 1 export and 0 rejections", stats)
	}
}

func TestConcurrentDuplicateAdd(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	const workers = 12
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- tl.AddClip(impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 100})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent AddClip error = %v, want nil", err)
		}
	}
	if got := tl.ClipCount(); got != 1 {
		t.Fatalf("clip count = %d, want 1", got)
	}
	if stats := tl.Stats(); stats.DuplicatesIgnored != workers-1 {
		t.Fatalf("ignored duplicates = %d, want %d", stats.DuplicatesIgnored, workers-1)
	}
}

func TestBudgetAndReset(t *testing.T) {
	tl := impl.NewReplayClipTimeline(100)
	if got := tl.Budget(); got != 100 {
		t.Fatalf("budget = %d, want 100", got)
	}
	if err := tl.SetBudget(-1); !errors.Is(err, impl.ErrInvalidBudget) {
		t.Fatalf("negative budget error = %v, want ErrInvalidBudget", err)
	}
	if err := tl.SetBudget(0); err != nil {
		t.Fatalf("zero budget error = %v, want nil", err)
	}
	if err := tl.SetBudget(50); err != nil {
		t.Fatalf("SetBudget failed: %v", err)
	}
	mustAddClip(t, tl, impl.Clip{ID: "clip-a", InFrame: 0, OutFrame: 10, Rate: 100})
	if _, err := tl.Build(); err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	tl.Reset()
	if got := tl.ClipCount(); got != 0 || len(tl.Clips()) != 0 {
		t.Fatalf("after reset clips = %d/%v, want empty", got, tl.Clips())
	}
	if stats := tl.Stats(); stats != (impl.ReplayStats{}) {
		t.Fatalf("stats after reset = %+v, want zero", stats)
	}
	if got := tl.Budget(); got != 50 {
		t.Fatalf("budget after reset = %d, want 50", got)
	}
}
