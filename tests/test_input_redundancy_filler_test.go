package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-dev-19"
)

func inputTestConfig() impl.InputConfig {
	return impl.InputConfig{
		RedundancyWindowFrames: 4,
		MaxCopiesPerPacket:     4,
		MaxGapReports:          2,
	}
}

func newInputFiller(t *testing.T, cfg impl.InputConfig) *impl.InputRedundancyFiller {
	t.Helper()
	f, err := impl.NewInputRedundancyFiller(cfg)
	if err != nil {
		t.Fatalf("NewInputRedundancyFiller() error = %v", err)
	}
	return f
}

func mustReceiveInput(t *testing.T, f *impl.InputRedundancyFiller, packet impl.InputPacket) {
	t.Helper()
	if err := f.Receive(packet); err != nil {
		t.Fatalf("Receive(frame %d, %d copies) error = %v", packet.Frame, len(packet.Copies), err)
	}
}

func singleFramePacket(frame, seq, value int) impl.InputPacket {
	return impl.InputPacket{Frame: frame, Copies: []impl.InputCopy{{Frame: frame, Seq: seq, Value: value}}}
}

func TestInputRejectsInvalidConfig(t *testing.T) {
	bad := []impl.InputConfig{
		{RedundancyWindowFrames: 0, MaxCopiesPerPacket: 1, MaxGapReports: 1},
		{RedundancyWindowFrames: 1, MaxCopiesPerPacket: 0, MaxGapReports: 1},
		{RedundancyWindowFrames: 1, MaxCopiesPerPacket: 1, MaxGapReports: 0},
	}
	for i, cfg := range bad {
		if _, err := impl.NewInputRedundancyFiller(cfg); !errors.Is(err, impl.ErrInvalidConfig) {
			t.Fatalf("bad config %d error = %v, want ErrInvalidConfig", i, err)
		}
	}
	valid := inputTestConfig()
	f := newInputFiller(t, valid)
	if f.Config() != valid {
		t.Fatalf("Config() = %+v, want %+v", f.Config(), valid)
	}
}

func TestInputReceiveRejectsBadPackets(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	bad := []impl.InputPacket{
		{Frame: 0, Copies: []impl.InputCopy{{Frame: 0, Seq: 0}}},
		{Frame: 1, Copies: nil},
		{Frame: 1, Copies: []impl.InputCopy{
			{Frame: 1, Seq: 0}, {Frame: 1, Seq: 1}, {Frame: 1, Seq: 2},
			{Frame: 1, Seq: 3}, {Frame: 1, Seq: 4},
		}},
		{Frame: 5, Copies: []impl.InputCopy{{Frame: 1, Seq: 0}}},
		{Frame: 2, Copies: []impl.InputCopy{{Frame: 3, Seq: 0}}},
		{Frame: 2, Copies: []impl.InputCopy{{Frame: 2, Seq: -1}}},
	}
	for i, packet := range bad {
		if err := f.Receive(packet); !errors.Is(err, impl.ErrBadPacket) {
			t.Fatalf("bad packet %d error = %v, want ErrBadPacket", i, err)
		}
	}
	if stats := f.Stats(); stats != (impl.InputStats{}) {
		t.Fatalf("stats after bad packets = %+v, want zero", stats)
	}
	if _, err := f.Consume(); !errors.Is(err, impl.ErrNoInput) {
		t.Fatalf("consume after bad packets error = %v, want ErrNoInput", err)
	}
}

func TestInputReceiveSingleFrameAndConsume(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	mustReceiveInput(t, f, singleFramePacket(1, 0, 42))
	frame, ok := f.FrameAt(1)
	if !ok || !frame.Filled || frame.Value != 42 || frame.Seq != 0 || frame.Confirmed {
		t.Fatalf("FrameAt(1) = %+v/%v, want filled value 42", frame, ok)
	}
	got, err := f.Consume()
	if err != nil {
		t.Fatalf("Consume() error = %v", err)
	}
	if got.Frame != 1 || got.Value != 42 {
		t.Fatalf("Consume() = %+v, want frame 1 value 42", got)
	}
	status := f.GateStatus()
	if status.NextFrame != 2 || status.Blocked {
		t.Fatalf("gate status = %+v, want next frame 2 without blocking", status)
	}
	if _, err := f.Consume(); !errors.Is(err, impl.ErrNoInput) {
		t.Fatalf("second consume error = %v, want ErrNoInput", err)
	}
	if stats := f.Stats(); stats.Consumed != 1 || stats.NextFrame != 2 {
		t.Fatalf("stats = %+v, want one consumed frame and next frame 2", stats)
	}
}

func TestInputKeepsLargestSequence(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	mustReceiveInput(t, f, impl.InputPacket{Frame: 1, Copies: []impl.InputCopy{
		{Frame: 1, Seq: 1, Value: 10},
		{Frame: 1, Seq: 4, Value: 40},
		{Frame: 1, Seq: 2, Value: 20},
	}})
	frame, ok := f.FrameAt(1)
	if !ok || frame.Seq != 4 || frame.Value != 40 {
		t.Fatalf("FrameAt(1) = %+v/%v, want sequence 4 value 40", frame, ok)
	}
}

func TestInputHigherSequenceOverwritesBeforeConfirm(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	mustReceiveInput(t, f, singleFramePacket(1, 1, 10))
	mustReceiveInput(t, f, singleFramePacket(1, 3, 30))
	if frame, _ := f.FrameAt(1); frame.Seq != 3 || frame.Value != 30 {
		t.Fatalf("frame after higher sequence = %+v, want sequence 3 value 30", frame)
	}
	mustReceiveInput(t, f, singleFramePacket(1, 2, 20))
	if frame, _ := f.FrameAt(1); frame.Seq != 3 || frame.Value != 30 {
		t.Fatalf("frame after lower sequence = %+v, want sequence 3 value 30", frame)
	}
}

func TestInputConfirmAdvancesWatermark(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	mustReceiveInput(t, f, singleFramePacket(1, 0, 10))
	mustReceiveInput(t, f, singleFramePacket(2, 0, 20))
	mustReceiveInput(t, f, singleFramePacket(3, 0, 30))
	if err := f.Confirm(3); err != nil {
		t.Fatalf("Confirm(3) error = %v", err)
	}
	if stats := f.Stats(); stats.Watermark != 3 || stats.ConfirmedFrames != 3 {
		t.Fatalf("stats after confirm = %+v, want watermark 3", stats)
	}
	if frame, _ := f.FrameAt(2); !frame.Confirmed {
		t.Fatalf("frame 2 = %+v, want confirmed", frame)
	}
	if err := f.Confirm(2); !errors.Is(err, impl.ErrWatermarkStale) {
		t.Fatalf("backward confirm error = %v, want ErrWatermarkStale", err)
	}
	if err := f.Confirm(0); !errors.Is(err, impl.ErrWatermarkStale) {
		t.Fatalf("zero confirm error = %v, want ErrWatermarkStale", err)
	}
	if err := f.Confirm(4); !errors.Is(err, impl.ErrFrameNotReady) {
		t.Fatalf("confirm of missing frame error = %v, want ErrFrameNotReady", err)
	}
}

func TestInputConfirmRequiresContiguousFrames(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	mustReceiveInput(t, f, singleFramePacket(1, 0, 10))
	mustReceiveInput(t, f, singleFramePacket(3, 0, 30))
	if err := f.Confirm(3); !errors.Is(err, impl.ErrFrameNotReady) {
		t.Fatalf("confirm across gap error = %v, want ErrFrameNotReady", err)
	}
	if stats := f.Stats(); stats.Watermark != 0 {
		t.Fatalf("watermark after failed confirm = %d, want 0", stats.Watermark)
	}
}

func TestInputConsumeReturnsFramesInOrder(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	mustReceiveInput(t, f, singleFramePacket(1, 0, 11))
	mustReceiveInput(t, f, impl.InputPacket{Frame: 2, Copies: []impl.InputCopy{
		{Frame: 1, Seq: 0, Value: 11},
		{Frame: 2, Seq: 0, Value: 22},
	}})
	first, err := f.Consume()
	if err != nil {
		t.Fatalf("first consume error = %v", err)
	}
	if first.Frame != 1 || first.Value != 11 {
		t.Fatalf("first consume = %+v, want frame 1 value 11", first)
	}
	second, err := f.Consume()
	if err != nil {
		t.Fatalf("second consume error = %v", err)
	}
	if second.Frame != 2 || second.Value != 22 {
		t.Fatalf("second consume = %+v, want frame 2 value 22", second)
	}
	if _, err := f.Consume(); !errors.Is(err, impl.ErrNoInput) {
		t.Fatalf("third consume error = %v, want ErrNoInput", err)
	}
}

func TestInputConsumeBlocksOnGap(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	mustReceiveInput(t, f, singleFramePacket(1, 0, 10))
	if _, err := f.Consume(); err != nil {
		t.Fatalf("first consume error = %v", err)
	}
	mustReceiveInput(t, f, singleFramePacket(3, 0, 30))
	if _, err := f.Consume(); !errors.Is(err, impl.ErrGateBlocked) {
		t.Fatalf("consume across gap error = %v, want ErrGateBlocked", err)
	}
	status := f.GateStatus()
	if !status.Blocked || status.NextFrame != 2 || status.GapFrame != 2 {
		t.Fatalf("gate status = %+v, want blocked at frame 2", status)
	}
	reports := f.Reports()
	if len(reports) != 1 || reports[0].Frame != 2 {
		t.Fatalf("reports = %+v, want one report for frame 2", reports)
	}
	if _, ok := f.FrameAt(2); ok {
		t.Fatal("FrameAt(2) reported a frame that was never filled")
	}
}

func TestInputConsumeWithoutData(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	if _, err := f.Consume(); !errors.Is(err, impl.ErrNoInput) {
		t.Fatalf("empty consume error = %v, want ErrNoInput", err)
	}
	status := f.GateStatus()
	if status.NextFrame != 1 || status.Blocked || status.GapFrame != 0 || status.GapReports != 0 {
		t.Fatalf("gate status = %+v, want an idle gate at frame 1", status)
	}
	if stats := f.Stats(); stats != (impl.InputStats{}) {
		t.Fatalf("stats = %+v, want zero", stats)
	}
}

func TestInputFrameAtReportsFillState(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	if _, ok := f.FrameAt(1); ok {
		t.Fatal("FrameAt(1) reported a frame before any packet")
	}
	mustReceiveInput(t, f, impl.InputPacket{Frame: 1, Copies: []impl.InputCopy{
		{Frame: 1, Seq: 0, Value: 5},
		{Frame: 1, Seq: 2, Value: 7},
	}})
	frame, ok := f.FrameAt(1)
	if !ok || !frame.Filled || frame.Seq != 2 || frame.Value != 7 || frame.Confirmed {
		t.Fatalf("FrameAt(1) = %+v/%v, want filled sequence 2 value 7", frame, ok)
	}
	if err := f.Confirm(1); err != nil {
		t.Fatalf("Confirm(1) error = %v", err)
	}
	frame, _ = f.FrameAt(1)
	if !frame.Confirmed {
		t.Fatalf("FrameAt(1) after confirm = %+v, want confirmed", frame)
	}
}

func TestInputStats(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	mustReceiveInput(t, f, singleFramePacket(1, 0, 10))
	mustReceiveInput(t, f, singleFramePacket(2, 0, 20))
	mustReceiveInput(t, f, singleFramePacket(3, 0, 30))
	if err := f.Confirm(3); err != nil {
		t.Fatalf("Confirm(3) error = %v", err)
	}
	if _, err := f.Consume(); err != nil {
		t.Fatalf("Consume() error = %v", err)
	}
	stats := f.Stats()
	want := impl.InputStats{ReceivedFrames: 3, ConfirmedFrames: 3, Watermark: 3, NextFrame: 2, Consumed: 1}
	if stats != want {
		t.Fatalf("stats = %+v, want %+v", stats, want)
	}
}

func TestInputSnapshotRestoreRoundTrip(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	mustReceiveInput(t, f, singleFramePacket(1, 0, 10))
	mustReceiveInput(t, f, singleFramePacket(2, 0, 20))
	mustReceiveInput(t, f, singleFramePacket(3, 0, 30))
	if err := f.Confirm(2); err != nil {
		t.Fatalf("Confirm(2) error = %v", err)
	}
	if _, err := f.Consume(); err != nil {
		t.Fatalf("Consume() error = %v", err)
	}
	data, err := f.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot() error = %v", err)
	}
	restored := newInputFiller(t, inputTestConfig())
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore() error = %v", err)
	}
	if stats := restored.Stats(); stats != f.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", stats, f.Stats())
	}
	if frame, _ := restored.FrameAt(2); !frame.Confirmed {
		t.Fatalf("restored frame 2 = %+v, want confirmed", frame)
	}
	second, err := restored.Consume()
	if err != nil {
		t.Fatalf("restored Consume() error = %v", err)
	}
	if second.Frame != 2 || second.Value != 20 {
		t.Fatalf("restored consume = %+v, want frame 2 value 20", second)
	}
	beforeBad := restored.Stats()
	if err := restored.Restore([]byte("not-an-input-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := restored.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := restored.Stats(); after != beforeBad {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, beforeBad)
	}
	if frame, _ := restored.FrameAt(3); !frame.Filled {
		t.Fatal("bad restore dropped frame 3")
	}
}

func TestInputRestoreRejectsMalformed(t *testing.T) {
	f := newInputFiller(t, inputTestConfig())
	mustReceiveInput(t, f, singleFramePacket(1, 0, 10))
	before := f.Stats()
	if err := f.Restore([]byte("not-an-input-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := f.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if frame, ok := f.FrameAt(1); !ok || frame.Value != 10 {
		t.Fatalf("frame after bad restore = %+v/%v, want value 10", frame, ok)
	}
	if after := f.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
}

func TestInputConcurrentReceive(t *testing.T) {
	cfg := inputTestConfig()
	cfg.RedundancyWindowFrames = 16
	f := newInputFiller(t, cfg)
	const frames = 16
	var wg sync.WaitGroup
	errs := make(chan error, frames)
	for i := 1; i <= frames; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			errs <- f.Receive(singleFramePacket(i, 0, i*10))
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatalf("concurrent receive error = %v, want nil", err)
		}
	}
	if stats := f.Stats(); stats.ReceivedFrames != frames {
		t.Fatalf("received frames = %d, want %d", stats.ReceivedFrames, frames)
	}
	for i := 1; i <= frames; i++ {
		frame, err := f.Consume()
		if err != nil {
			t.Fatalf("consume frame %d error = %v", i, err)
		}
		if frame.Frame != i || frame.Value != i*10 {
			t.Fatalf("consume frame %d = %+v, want value %d", i, frame, i*10)
		}
	}
	if _, err := f.Consume(); !errors.Is(err, impl.ErrNoInput) {
		t.Fatalf("final consume error = %v, want ErrNoInput", err)
	}
}
