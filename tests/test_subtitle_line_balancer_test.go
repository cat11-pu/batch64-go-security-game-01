package task

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	impl "gsb/batch64-go-game-av-05"
)

func baseBalancerConfig() impl.BalancerConfig {
	return impl.BalancerConfig{
		MaxLineWidth:      12,
		MaxLinesPerCue:    2,
		MaxCharsPerSecond: 8,
		MinPartDurationMs: 100,
		MaxParts:          2,
	}
}

func newBalancer(t *testing.T, cfg impl.BalancerConfig) *impl.SubtitleLineBalancer {
	t.Helper()
	b, err := impl.NewSubtitleLineBalancer(cfg)
	if err != nil {
		t.Fatalf("NewSubtitleLineBalancer(%+v) failed: %v", cfg, err)
	}
	return b
}

func mustAddCue(t *testing.T, b *impl.SubtitleLineBalancer, cueID, text string, durationMs int) {
	t.Helper()
	if err := b.AddCue(cueID, text, durationMs); err != nil {
		t.Fatalf("AddCue(%q, %d ms) failed: %v", cueID, durationMs, err)
	}
}

func mustBalance(t *testing.T, b *impl.SubtitleLineBalancer, cueID string) impl.CueResult {
	t.Helper()
	result, err := b.Balance(cueID)
	if err != nil {
		t.Fatalf("Balance(%q) failed: %v", cueID, err)
	}
	return result
}

func balancedText() string {
	return "甲甲甲甲，乙乙乙乙乙乙，丙丙丙。"
}

func tenTenText() string {
	return strings.Repeat("春", 9) + "，" + strings.Repeat("夏", 9) + "。"
}

func TestNewSubtitleLineBalancerValidatesConfig(t *testing.T) {
	invalid := []impl.BalancerConfig{
		{MaxLineWidth: 0, MaxLinesPerCue: 2, MaxCharsPerSecond: 8, MinPartDurationMs: 100, MaxParts: 2},
		{MaxLineWidth: -3, MaxLinesPerCue: 2, MaxCharsPerSecond: 8, MinPartDurationMs: 100, MaxParts: 2},
		{MaxLineWidth: 12, MaxLinesPerCue: 0, MaxCharsPerSecond: 8, MinPartDurationMs: 100, MaxParts: 2},
		{MaxLineWidth: 12, MaxLinesPerCue: 3, MaxCharsPerSecond: 8, MinPartDurationMs: 100, MaxParts: 2},
		{MaxLineWidth: 12, MaxLinesPerCue: 2, MaxCharsPerSecond: 0, MinPartDurationMs: 100, MaxParts: 2},
		{MaxLineWidth: 12, MaxLinesPerCue: 2, MaxCharsPerSecond: 8, MinPartDurationMs: 0, MaxParts: 2},
		{MaxLineWidth: 12, MaxLinesPerCue: 2, MaxCharsPerSecond: 8, MinPartDurationMs: 100, MaxParts: 0},
	}
	for _, cfg := range invalid {
		if _, err := impl.NewSubtitleLineBalancer(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("NewSubtitleLineBalancer(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	want := baseBalancerConfig()
	b := newBalancer(t, want)
	if got := b.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
}

func TestAddCueValidatesIdentifierTextAndDuration(t *testing.T) {
	b := newBalancer(t, baseBalancerConfig())
	if err := b.AddCue("  ", "春风又绿江南", 2000); !errors.Is(err, impl.ErrInvalidCue) {
		t.Fatalf("blank cue id error = %v, want ErrInvalidCue", err)
	}
	if err := b.AddCue("cue-1", "   ", 2000); !errors.Is(err, impl.ErrInvalidText) {
		t.Fatalf("blank text error = %v, want ErrInvalidText", err)
	}
	if err := b.AddCue("cue-1", "春风又绿江南", 0); !errors.Is(err, impl.ErrInvalidDuration) {
		t.Fatalf("zero duration error = %v, want ErrInvalidDuration", err)
	}
	if err := b.AddCue("cue-1", "春风又绿江南", -5); !errors.Is(err, impl.ErrInvalidDuration) {
		t.Fatalf("negative duration error = %v, want ErrInvalidDuration", err)
	}
	mustAddCue(t, b, "cue-1", "春风又绿江南", 2000)
	if err := b.AddCue("cue-1", "春风又绿江南", 2000); !errors.Is(err, impl.ErrCueExists) {
		t.Fatalf("duplicate cue error = %v, want ErrCueExists", err)
	}
	if got := b.Stats().Cues; got != 1 {
		t.Fatalf("cues = %d, want 1", got)
	}
}

func TestShortCueKeepsSingleLine(t *testing.T) {
	b := newBalancer(t, baseBalancerConfig())
	mustAddCue(t, b, "cue-1", "春风又绿江南", 2000)
	result := mustBalance(t, b, "cue-1")
	if result.Split || result.OverSpeed || result.Overflow {
		t.Fatalf("result flags = %+v, want a plain single-line cue", result)
	}
	if len(result.Parts) != 1 {
		t.Fatalf("parts = %+v, want one part", result.Parts)
	}
	part := result.Parts[0]
	if len(part.Lines) != 1 || part.Lines[0] != "春风又绿江南" {
		t.Fatalf("lines = %v, want the whole text", part.Lines)
	}
	if part.DurationMs != 2000 || part.Rate != 3 {
		t.Fatalf("part = %+v, want 2000 ms at rate 3", part)
	}
}

func TestBalancedBreakpointChosen(t *testing.T) {
	cfg := baseBalancerConfig()
	cfg.MaxLineWidth = 13
	b := newBalancer(t, cfg)
	mustAddCue(t, b, "cue-1", balancedText(), 3000)
	result := mustBalance(t, b, "cue-1")
	if len(result.Parts) != 1 || len(result.Parts[0].Lines) != 2 {
		t.Fatalf("result = %+v, want one part with two lines", result)
	}
	want := []string{"甲甲甲甲，", "乙乙乙乙乙乙，丙丙丙。"}
	if !reflect.DeepEqual(result.Parts[0].Lines, want) {
		t.Fatalf("lines = %v, want %v", result.Parts[0].Lines, want)
	}
	if result.Overflow || result.OverSpeed || result.Split {
		t.Fatalf("result flags = %+v, want a plain wrapped cue", result)
	}
}

func TestBalancedBreakpointKeepsTenAndTen(t *testing.T) {
	b := newBalancer(t, baseBalancerConfig())
	mustAddCue(t, b, "cue-1", tenTenText(), 5000)
	result := mustBalance(t, b, "cue-1")
	if len(result.Parts) != 1 || len(result.Parts[0].Lines) != 2 {
		t.Fatalf("result = %+v, want one part with two lines", result)
	}
	want := []string{strings.Repeat("春", 9) + "，", strings.Repeat("夏", 9) + "。"}
	if !reflect.DeepEqual(result.Parts[0].Lines, want) {
		t.Fatalf("lines = %v, want %v", result.Parts[0].Lines, want)
	}
	for i, line := range result.Parts[0].Lines {
		if len([]rune(line)) != 10 {
			t.Fatalf("line %d length = %d, want 10", i, len([]rune(line)))
		}
	}
}

func TestReadingRateReported(t *testing.T) {
	b := newBalancer(t, baseBalancerConfig())
	mustAddCue(t, b, "cue-1", "春风又绿江南", 1500)
	result := mustBalance(t, b, "cue-1")
	if len(result.Parts) != 1 {
		t.Fatalf("parts = %+v, want one part", result.Parts)
	}
	if got := result.Parts[0].Rate; got != 4 {
		t.Fatalf("rate = %d, want 4", got)
	}
}

func TestRateAtLimitIsAccepted(t *testing.T) {
	b := newBalancer(t, baseBalancerConfig())
	mustAddCue(t, b, "cue-1", "春风又绿江南岸上", 1000)
	result := mustBalance(t, b, "cue-1")
	if len(result.Parts) != 1 {
		t.Fatalf("parts = %+v, want one part", result.Parts)
	}
	if got := result.Parts[0].Rate; got != 8 {
		t.Fatalf("rate = %d, want 8", got)
	}
	if result.OverSpeed || result.Split {
		t.Fatalf("result flags = %+v, want no over-speed at the limit", result)
	}
}

func TestOverRateSplitsIntoTwoParts(t *testing.T) {
	b := newBalancer(t, baseBalancerConfig())
	mustAddCue(t, b, "cue-1", tenTenText(), 1000)
	result := mustBalance(t, b, "cue-1")
	if !result.Split {
		t.Fatalf("result = %+v, want a split cue", result)
	}
	if result.OverSpeed || result.Overflow {
		t.Fatalf("result flags = %+v, want a clean split", result)
	}
	if len(result.Parts) != 2 {
		t.Fatalf("parts = %+v, want two parts", result.Parts)
	}
	if result.Parts[0].Text != strings.Repeat("春", 9)+"，" || result.Parts[1].Text != strings.Repeat("夏", 9)+"。" {
		t.Fatalf("part texts = %q / %q", result.Parts[0].Text, result.Parts[1].Text)
	}
	if result.Parts[0].DurationMs != 500 || result.Parts[1].DurationMs != 500 {
		t.Fatalf("durations = %d/%d, want 500/500", result.Parts[0].DurationMs, result.Parts[1].DurationMs)
	}
}

func TestSplitDurationsFollowCharShare(t *testing.T) {
	cfg := baseBalancerConfig()
	cfg.MaxLineWidth = 13
	b := newBalancer(t, cfg)
	mustAddCue(t, b, "cue-1", balancedText(), 1000)
	result := mustBalance(t, b, "cue-1")
	if !result.Split || len(result.Parts) != 2 {
		t.Fatalf("result = %+v, want a split cue with two parts", result)
	}
	if result.Parts[0].Text != "甲甲甲甲，" || result.Parts[1].Text != "乙乙乙乙乙乙，丙丙丙。" {
		t.Fatalf("part texts = %q / %q", result.Parts[0].Text, result.Parts[1].Text)
	}
	if result.Parts[0].DurationMs != 312 || result.Parts[1].DurationMs != 688 {
		t.Fatalf("durations = %d/%d, want 312/688", result.Parts[0].DurationMs, result.Parts[1].DurationMs)
	}
}

func TestNoBreakpointOverRateMarksOverSpeed(t *testing.T) {
	b := newBalancer(t, baseBalancerConfig())
	text := strings.Repeat("秋", 15)
	mustAddCue(t, b, "cue-1", text, 1000)
	result := mustBalance(t, b, "cue-1")
	if !result.OverSpeed || result.Split {
		t.Fatalf("result flags = %+v, want over-speed without a split", result)
	}
	if !result.Overflow {
		t.Fatalf("result = %+v, want the overflow flag", result)
	}
	if len(result.Parts) != 1 || len(result.Parts[0].Lines) != 1 {
		t.Fatalf("parts = %+v, want one single-line part", result.Parts)
	}
	if result.Parts[0].DurationMs != 1000 {
		t.Fatalf("duration = %d, want 1000", result.Parts[0].DurationMs)
	}
}

func TestMaxLinesOneKeepsSingleLineAndMarksOverflow(t *testing.T) {
	cfg := baseBalancerConfig()
	cfg.MaxLinesPerCue = 1
	b := newBalancer(t, cfg)
	text := strings.Repeat("秋", 15)
	mustAddCue(t, b, "cue-1", text, 2000)
	result := mustBalance(t, b, "cue-1")
	if len(result.Parts) != 1 || len(result.Parts[0].Lines) != 1 {
		t.Fatalf("parts = %+v, want one single-line part", result.Parts)
	}
	if !result.Overflow {
		t.Fatalf("result = %+v, want the overflow flag", result)
	}
	if result.OverSpeed || result.Split {
		t.Fatalf("result flags = %+v, want no over-speed", result)
	}
	if got := result.Parts[0].Lines[0]; got != text {
		t.Fatalf("line = %q, want the whole text", got)
	}
}

func TestResultAndRemoveCue(t *testing.T) {
	b := newBalancer(t, baseBalancerConfig())
	mustAddCue(t, b, "cue-1", "春风又绿江南", 2000)
	if _, ok := b.Result("cue-1"); ok {
		t.Fatal("Result returned a value before Balance")
	}
	result := mustBalance(t, b, "cue-1")
	stored, ok := b.Result("cue-1")
	if !ok || !reflect.DeepEqual(stored, result) {
		t.Fatalf("stored result = %+v/%v, want %+v", stored, ok, result)
	}
	results := b.Results()
	if len(results) != 1 || !reflect.DeepEqual(results[0], result) {
		t.Fatalf("results = %+v, want the balanced cue", results)
	}
	if err := b.RemoveCue("cue-1"); err != nil {
		t.Fatalf("RemoveCue failed: %v", err)
	}
	if _, ok := b.Result("cue-1"); ok {
		t.Fatal("Result survived RemoveCue")
	}
	if got := len(b.Results()); got != 0 {
		t.Fatalf("results after remove = %d, want 0", got)
	}
	if got := b.Stats().Cues; got != 0 {
		t.Fatalf("cues after remove = %d, want 0", got)
	}
	if _, err := b.Balance("cue-1"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("balance removed cue error = %v, want ErrCueNotFound", err)
	}
	if err := b.RemoveCue("cue-1"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("second remove error = %v, want ErrCueNotFound", err)
	}
}

func TestSnapshotRestorePreservesCues(t *testing.T) {
	source := newBalancer(t, baseBalancerConfig())
	mustAddCue(t, source, "cue-1", tenTenText(), 5000)
	mustAddCue(t, source, "cue-2", "春风又绿江南", 2000)
	mustBalance(t, source, "cue-1")
	mustBalance(t, source, "cue-2")
	data, err := source.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newBalancer(t, baseBalancerConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Stats() != source.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), source.Stats())
	}
	if !reflect.DeepEqual(restored.Results(), source.Results()) {
		t.Fatalf("restored results = %+v, want %+v", restored.Results(), source.Results())
	}
	first, ok := restored.Result("cue-1")
	if !ok || !reflect.DeepEqual(first, source.Results()[0]) {
		t.Fatalf("restored cue-1 result = %+v/%v, want %+v", first, ok, source.Results()[0])
	}
	again := mustBalance(t, restored, "cue-2")
	if !reflect.DeepEqual(again, source.Results()[1]) {
		t.Fatalf("restored balance = %+v, want %+v", again, source.Results()[1])
	}
	if _, err := restored.Balance("cue-ghost"); !errors.Is(err, impl.ErrCueNotFound) {
		t.Fatalf("unknown cue balance error = %v, want ErrCueNotFound", err)
	}
}

func TestRestoreRejectsMalformedSnapshot(t *testing.T) {
	b := newBalancer(t, baseBalancerConfig())
	mustAddCue(t, b, "cue-1", "春风又绿江南", 2000)
	want := mustBalance(t, b, "cue-1")
	before := b.Stats()
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if b.Stats() != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", b.Stats(), before)
	}
	stored, ok := b.Result("cue-1")
	if !ok || !reflect.DeepEqual(stored, want) {
		t.Fatalf("result after bad restore = %+v/%v, want %+v", stored, ok, want)
	}
	if got := mustBalance(t, b, "cue-1"); !reflect.DeepEqual(got, want) {
		t.Fatalf("balance after bad restore = %+v, want %+v", got, want)
	}
}

func TestBalanceIsDeterministic(t *testing.T) {
	first := newBalancer(t, baseBalancerConfig())
	mustAddCue(t, first, "cue-1", tenTenText(), 1000)
	firstResult := mustBalance(t, first, "cue-1")
	secondResult := mustBalance(t, first, "cue-1")
	if !reflect.DeepEqual(firstResult, secondResult) {
		t.Fatalf("repeated balance differs: %+v vs %+v", firstResult, secondResult)
	}
	other := newBalancer(t, baseBalancerConfig())
	mustAddCue(t, other, "cue-1", tenTenText(), 1000)
	if !reflect.DeepEqual(mustBalance(t, other, "cue-1"), firstResult) {
		t.Fatalf("two balancers produced different results for the same cue")
	}
}
