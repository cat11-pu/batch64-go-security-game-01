package task

import (
	"errors"
	"reflect"
	"testing"

	impl "gsb/batch64-go-game-av-03"
)

func baseVbvConfig() impl.VbvConfig {
	return impl.VbvConfig{
		BitRatePerSecond:       8000,
		FramesPerSecond:        10,
		BufferMillis:           1000,
		TotalFrames:            10,
		InitialCredit:          3000,
		LowWatermark:           1000,
		HighWatermark:          4000,
		DownPermille:           500,
		UpPermille:             1500,
		MaxAdjustmentBits:      1000,
		MaxConsecutiveStuffing: 3,
	}
}

func newController(t *testing.T, cfg impl.VbvConfig) *impl.VbvFullnessController {
	t.Helper()
	c, err := impl.NewVbvFullnessController(cfg)
	if err != nil {
		t.Fatalf("NewVbvFullnessController(%+v) failed: %v", cfg, err)
	}
	return c
}

func mustBeginFrame(t *testing.T, c *impl.VbvFullnessController, frameID int) impl.FramePlan {
	t.Helper()
	plan, err := c.BeginFrame(frameID)
	if err != nil {
		t.Fatalf("BeginFrame(%d) failed: %v", frameID, err)
	}
	return plan
}

func mustCommitFrame(t *testing.T, c *impl.VbvFullnessController, frameID, actualBits int) impl.FrameRecord {
	t.Helper()
	record, err := c.CommitFrame(frameID, actualBits)
	if err != nil {
		t.Fatalf("CommitFrame(%d, %d) failed: %v", frameID, actualBits, err)
	}
	return record
}

func TestNewVbvFullnessControllerValidatesConfig(t *testing.T) {
	invalid := []impl.VbvConfig{
		{BitRatePerSecond: 0, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500},
		{BitRatePerSecond: 8000, FramesPerSecond: 0, BufferMillis: 1000, TotalFrames: 10, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500},
		{BitRatePerSecond: 5, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 0, TotalFrames: 10, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 0, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, InitialCredit: -1, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, InitialCredit: 9000, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, LowWatermark: -1, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, LowWatermark: 1000, HighWatermark: 9000, DownPermille: 500, UpPermille: 1500},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, LowWatermark: 4000, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 0, UpPermille: 1500},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 500, UpPermille: 0},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500, MaxAdjustmentBits: -1},
		{BitRatePerSecond: 8000, FramesPerSecond: 10, BufferMillis: 1000, TotalFrames: 10, LowWatermark: 1000, HighWatermark: 4000, DownPermille: 500, UpPermille: 1500, MaxConsecutiveStuffing: -1},
	}
	for _, cfg := range invalid {
		if _, err := impl.NewVbvFullnessController(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("NewVbvFullnessController(%+v) error = %v, want ErrInvalidConfig", cfg, err)
		}
	}
	want := baseVbvConfig()
	c := newController(t, want)
	if got := c.Config(); got != want {
		t.Fatalf("Config() = %+v, want %+v", got, want)
	}
}

func TestBufferMaxAndInitialCredit(t *testing.T) {
	cfg := baseVbvConfig()
	cfg.InitialCredit = 1234
	c := newController(t, cfg)
	if got := c.BufferMax(); got != 8000 {
		t.Fatalf("BufferMax() = %d, want 8000", got)
	}
	if got := c.Credit(); got != 1234 {
		t.Fatalf("Credit() = %d, want 1234", got)
	}
	if got := c.Stats().Credit; got != 1234 {
		t.Fatalf("stats credit = %d, want 1234", got)
	}
	if got := c.Records(); len(got) != 0 {
		t.Fatalf("records = %+v, want none", got)
	}
}

func TestBeginFrameReportsRefillAndTarget(t *testing.T) {
	c := newController(t, baseVbvConfig())
	plan := mustBeginFrame(t, c, 1)
	if plan.FrameID != 1 || plan.Refill != 800 || plan.CreditBefore != 3000 {
		t.Fatalf("plan header = %+v, want frame 1, refill 800 and credit 3000", plan)
	}
	if plan.Provisional != 3800 {
		t.Fatalf("provisional = %d, want 3800", plan.Provisional)
	}
	if plan.TargetBits != 380 || plan.PreviousTarget != 380 {
		t.Fatalf("target = %d / previous = %d, want 380/380", plan.TargetBits, plan.PreviousTarget)
	}
	pending, ok := c.PendingFrame()
	if !ok || pending.FrameID != 1 || pending.TargetBits != 380 {
		t.Fatalf("PendingFrame = %+v/%v, want frame 1 at 380 bits", pending, ok)
	}
}

func TestFrameOrderIsStrict(t *testing.T) {
	c := newController(t, baseVbvConfig())
	mustBeginFrame(t, c, 1)
	if _, err := c.BeginFrame(2); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("begin while pending error = %v, want ErrFrameOrder", err)
	}
	mustCommitFrame(t, c, 1, 0)
	if _, err := c.BeginFrame(1); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("repeated frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := c.BeginFrame(0); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("zero frame error = %v, want ErrFrameOrder", err)
	}
	if _, err := c.BeginFrame(2); err != nil {
		t.Fatalf("next frame failed: %v", err)
	}
	if got := c.Stats().FramesBegun; got != 2 {
		t.Fatalf("frames begun = %d, want 2", got)
	}
}

func TestCommitRequiresBegunFrame(t *testing.T) {
	c := newController(t, baseVbvConfig())
	if _, err := c.CommitFrame(1, 10); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("commit before begin error = %v, want ErrFrameOrder", err)
	}
	mustBeginFrame(t, c, 1)
	if _, err := c.CommitFrame(2, 10); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("commit wrong frame error = %v, want ErrFrameOrder", err)
	}
	mustCommitFrame(t, c, 1, 10)
	if _, err := c.CommitFrame(1, 10); !errors.Is(err, impl.ErrFrameOrder) {
		t.Fatalf("commit closed frame error = %v, want ErrFrameOrder", err)
	}
}

func TestCommitRejectsActualAboveTarget(t *testing.T) {
	c := newController(t, baseVbvConfig())
	plan := mustBeginFrame(t, c, 1)
	if _, err := c.CommitFrame(1, plan.TargetBits+120); !errors.Is(err, impl.ErrFrameOverflow) {
		t.Fatalf("over-target commit error = %v, want ErrFrameOverflow", err)
	}
	if got := c.Credit(); got != 3000 {
		t.Fatalf("credit after rejected commit = %d, want 3000", got)
	}
	if got := c.Records(); len(got) != 0 {
		t.Fatalf("records after rejected commit = %+v, want none", got)
	}
	if got := c.Stats().FramesCommitted; got != 0 {
		t.Fatalf("committed frames = %d, want 0", got)
	}
	record := mustCommitFrame(t, c, 1, plan.TargetBits)
	if record.CreditAfter != 3420 {
		t.Fatalf("credit after commit = %d, want 3420", record.CreditAfter)
	}
}

func TestLowWatermarkLowersTarget(t *testing.T) {
	cfg := baseVbvConfig()
	cfg.InitialCredit = 100
	c := newController(t, cfg)
	plan := mustBeginFrame(t, c, 1)
	if plan.Provisional != 900 {
		t.Fatalf("provisional = %d, want 900", plan.Provisional)
	}
	if plan.TargetBits != 45 {
		t.Fatalf("target = %d, want 45", plan.TargetBits)
	}
	if plan.TargetBits > plan.Provisional {
		t.Fatalf("target %d above provisional %d", plan.TargetBits, plan.Provisional)
	}
}

func TestHighWatermarkRaisesTarget(t *testing.T) {
	cfg := baseVbvConfig()
	cfg.InitialCredit = 7000
	c := newController(t, cfg)
	plan := mustBeginFrame(t, c, 1)
	if plan.Provisional != 7800 {
		t.Fatalf("provisional = %d, want 7800", plan.Provisional)
	}
	if plan.TargetBits != 1170 {
		t.Fatalf("target = %d, want 1170", plan.TargetBits)
	}
}

func TestTargetNeverExceedsCreditOrBufferMax(t *testing.T) {
	cfg := baseVbvConfig()
	cfg.InitialCredit = 0
	c := newController(t, cfg)
	max := c.BufferMax()
	for frameID := 1; frameID <= 5; frameID++ {
		plan := mustBeginFrame(t, c, frameID)
		if plan.TargetBits < 0 {
			t.Fatalf("frame %d target = %d, want non-negative", frameID, plan.TargetBits)
		}
		if plan.TargetBits > plan.Provisional {
			t.Fatalf("frame %d target %d above provisional %d", frameID, plan.TargetBits, plan.Provisional)
		}
		if plan.TargetBits > max {
			t.Fatalf("frame %d target %d above buffer max %d", frameID, plan.TargetBits, max)
		}
		record := mustCommitFrame(t, c, frameID, plan.TargetBits)
		if record.CreditAfter < 0 {
			t.Fatalf("frame %d credit = %d, want non-negative", frameID, record.CreditAfter)
		}
	}
}

func TestCommitDeductsActualBits(t *testing.T) {
	c := newController(t, baseVbvConfig())
	mustBeginFrame(t, c, 1)
	record := mustCommitFrame(t, c, 1, 300)
	want := impl.FrameRecord{
		FrameID:      1,
		Refill:       800,
		TargetBits:   380,
		ActualBits:   300,
		StuffingBits: 0,
		CreditAfter:  3500,
	}
	if !reflect.DeepEqual(record, want) {
		t.Fatalf("record = %+v, want %+v", record, want)
	}
	if got := c.Credit(); got != 3500 {
		t.Fatalf("credit = %d, want 3500", got)
	}
	if got := c.Records(); len(got) != 1 || !reflect.DeepEqual(got[0], want) {
		t.Fatalf("records = %+v, want the committed record", got)
	}
}

func TestStuffingCapsCreditAtBufferMax(t *testing.T) {
	cfg := baseVbvConfig()
	cfg.InitialCredit = 7900
	c := newController(t, cfg)
	plan := mustBeginFrame(t, c, 1)
	if plan.Provisional != 8700 {
		t.Fatalf("provisional = %d, want 8700", plan.Provisional)
	}
	if plan.TargetBits != 1305 {
		t.Fatalf("target = %d, want 1305", plan.TargetBits)
	}
	record := mustCommitFrame(t, c, 1, 100)
	if !record.Stuffed || record.Truncated {
		t.Fatalf("record flags = stuffed %v / truncated %v, want stuffed only", record.Stuffed, record.Truncated)
	}
	if record.StuffingBits != 700 {
		t.Fatalf("stuffing bits = %d, want 700", record.StuffingBits)
	}
	if record.CreditAfter != 7900 || c.Credit() != 7900 {
		t.Fatalf("credit after stuffing = %d/%d, want 7900", record.CreditAfter, c.Credit())
	}
	stats := c.Stats()
	if stats.StuffingFrames != 1 || stats.TotalStuffingBits != 700 {
		t.Fatalf("stuffing stats = %+v, want one frame and 700 bits", stats)
	}
}

func TestConsecutiveStuffingCapTruncatesCredit(t *testing.T) {
	cfg := baseVbvConfig()
	cfg.InitialCredit = 7900
	cfg.MaxConsecutiveStuffing = 1
	c := newController(t, cfg)
	mustBeginFrame(t, c, 1)
	first := mustCommitFrame(t, c, 1, 100)
	if first.StuffingBits != 700 || !first.Stuffed {
		t.Fatalf("first record = %+v, want 700 stuffing bits", first)
	}
	mustBeginFrame(t, c, 2)
	second := mustCommitFrame(t, c, 2, 100)
	if !second.Truncated || second.Stuffed {
		t.Fatalf("second record flags = truncated %v / stuffed %v, want truncated only", second.Truncated, second.Stuffed)
	}
	if second.StuffingBits != 0 || second.CreditAfter != 7900 {
		t.Fatalf("second record = %+v, want zero stuffing and credit 7900", second)
	}
	stats := c.Stats()
	if stats.StuffingFrames != 1 || stats.TruncatedFrames != 1 || stats.TotalStuffingBits != 700 {
		t.Fatalf("stats = %+v, want one stuffed and one truncated frame", stats)
	}
}

func TestResizeBufferChangesMaxForLaterFrames(t *testing.T) {
	c := newController(t, baseVbvConfig())
	if got := c.BufferMax(); got != 8000 {
		t.Fatalf("initial buffer max = %d, want 8000", got)
	}
	if err := c.ResizeBuffer(500); err != nil {
		t.Fatalf("ResizeBuffer failed: %v", err)
	}
	if got := c.BufferMax(); got != 4000 {
		t.Fatalf("resized buffer max = %d, want 4000", got)
	}
	if got := c.Config().BufferMillis; got != 500 {
		t.Fatalf("config buffer duration = %d, want 500", got)
	}
	if got := c.Credit(); got != 3000 {
		t.Fatalf("credit after resize = %d, want 3000", got)
	}
	if err := c.ResizeBuffer(0); !errors.Is(err, impl.ErrInvalidConfig) {
		t.Fatalf("zero duration error = %v, want ErrInvalidConfig", err)
	}
	if got := c.BufferMax(); got != 4000 {
		t.Fatalf("buffer max after rejected resize = %d, want 4000", got)
	}
}

func TestTargetAdjustmentIsCapped(t *testing.T) {
	cfg := impl.VbvConfig{
		BitRatePerSecond:       8000,
		FramesPerSecond:        10,
		BufferMillis:           1000,
		TotalFrames:            2,
		InitialCredit:          0,
		LowWatermark:           1000,
		HighWatermark:          4000,
		DownPermille:           500,
		UpPermille:             1500,
		MaxAdjustmentBits:      200,
		MaxConsecutiveStuffing: 3,
	}
	c := newController(t, cfg)
	first := mustBeginFrame(t, c, 1)
	if first.TargetBits != 200 {
		t.Fatalf("first target = %d, want 200", first.TargetBits)
	}
	mustCommitFrame(t, c, 1, 200)
	second := mustBeginFrame(t, c, 2)
	if second.PreviousTarget != 200 {
		t.Fatalf("second previous target = %d, want 200", second.PreviousTarget)
	}
	if second.TargetBits != 400 {
		t.Fatalf("second target = %d, want 400", second.TargetBits)
	}
}

func TestFrameRecordsAndStatsAreDeterministic(t *testing.T) {
	run := func() ([]impl.FrameRecord, impl.VbvStats) {
		c := newController(t, baseVbvConfig())
		for frameID := 1; frameID <= 6; frameID++ {
			mustBeginFrame(t, c, frameID)
			mustCommitFrame(t, c, frameID, 50)
		}
		return c.Records(), c.Stats()
	}
	firstRecords, firstStats := run()
	secondRecords, secondStats := run()
	if !reflect.DeepEqual(firstRecords, secondRecords) {
		t.Fatalf("records differ: %+v vs %+v", firstRecords, secondRecords)
	}
	if firstStats != secondStats {
		t.Fatalf("stats differ: %+v vs %+v", firstStats, secondStats)
	}
	if firstStats.FramesBegun != 6 || firstStats.FramesCommitted != 6 {
		t.Fatalf("frame counts = %+v, want six begun and six committed", firstStats)
	}
	if firstStats.Credit != 3000+6*(800-50) {
		t.Fatalf("credit = %d, want %d", firstStats.Credit, 3000+6*(800-50))
	}
}
