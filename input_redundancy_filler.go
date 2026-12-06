package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

// Errors reported while merging redundant frame copies and advancing the
// frame gate.
var (
	ErrInvalidConfig  = errors.New("invalid input config")
	ErrBadPacket      = errors.New("malformed input packet")
	ErrWatermarkStale = errors.New("input watermark would move backward")
	ErrFrameNotReady  = errors.New("input frame not ready")
	ErrGateBlocked    = errors.New("input gate blocked by gap")
	ErrNoInput        = errors.New("no input frame available")
	ErrBadSnapshot    = errors.New("malformed input snapshot")
)

// InputConfig carries the redundancy window and the per packet bounds.
type InputConfig struct {
	RedundancyWindowFrames int
	MaxCopiesPerPacket     int
	MaxGapReports          int
}

// InputCopy is one redundant copy of one input frame.
type InputCopy struct {
	Frame int
	Seq   int
	Value int
}

// InputPacket carries copies of the most recent input frames.
type InputPacket struct {
	Frame  int
	Copies []InputCopy
}

// FrameInput is the merged input of one frame.
type FrameInput struct {
	Frame     int
	Seq       int
	Value     int
	Filled    bool
	Confirmed bool
}

// GateStatus reports the frame gate position and blocking state.
type GateStatus struct {
	NextFrame  int
	Blocked    bool
	GapFrame   int
	GapReports int
}

// GapReport records one blocked frame gate.
type GapReport struct {
	Frame int
}

// InputStats reports the merge and gate counters.
type InputStats struct {
	ReceivedFrames  int
	ConfirmedFrames int
	Watermark       int
	NextFrame       int
	GapReports      int
	Consumed        int
}

// InputRedundancyFiller owns the merged input frames, the confirmation
// watermark and the frame gate.
type InputRedundancyFiller struct {
	cfg InputConfig
	mu  sync.Mutex

	frames    map[int]*frameState
	watermark int
	nextFrame int
	blocked   bool
	gapFrame  int
	reports   []GapReport
	consumed  int
}

// frameState is the merged content of one received frame.
type frameState struct {
	seq       int
	value     int
	confirmed bool
}

// NewInputRedundancyFiller builds an empty filler with the given bounds.
func NewInputRedundancyFiller(cfg InputConfig) (*InputRedundancyFiller, error) {
	if cfg.RedundancyWindowFrames < 1 || cfg.MaxCopiesPerPacket < 1 || cfg.MaxGapReports < 1 {
		return nil, ErrInvalidConfig
	}
	return &InputRedundancyFiller{
		cfg:       cfg,
		frames:    make(map[int]*frameState),
		nextFrame: 1,
	}, nil
}

// Config returns the limits the filler was built with.
func (f *InputRedundancyFiller) Config() InputConfig {
	return f.cfg
}

// Receive validates one packet and merges all of its copies.
func (f *InputRedundancyFiller) Receive(packet InputPacket) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if packet.Frame < 1 || len(packet.Copies) < 1 || len(packet.Copies) > f.cfg.MaxCopiesPerPacket {
		return ErrBadPacket
	}
	oldest := packet.Frame - f.cfg.RedundancyWindowFrames + 1
	if oldest < 1 {
		oldest = 1
	}
	for _, copy := range packet.Copies {
		if copy.Frame < oldest || copy.Frame > packet.Frame || copy.Seq < 0 {
			return ErrBadPacket
		}
	}

	for _, copy := range packet.Copies {
		state, ok := f.frames[copy.Frame]
		switch {
		case !ok:
			f.frames[copy.Frame] = &frameState{seq: copy.Seq, value: copy.Value}
		case state.confirmed:
			// Confirmed content is frozen at its confirmed value.
		case copy.Seq > state.seq:
			state.seq = copy.Seq
			state.value = copy.Value
		}
	}
	return nil
}

// FrameAt returns the merged input of one frame.
func (f *InputRedundancyFiller) FrameAt(frame int) (FrameInput, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	state, ok := f.frames[frame]
	if !ok {
		return FrameInput{}, false
	}
	return FrameInput{
		Frame:     frame,
		Seq:       state.seq,
		Value:     state.value,
		Filled:    true,
		Confirmed: state.confirmed,
	}, true
}

// Confirm advances the local confirmation watermark to one frame.
func (f *InputRedundancyFiller) Confirm(frame int) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	if frame <= f.watermark {
		return ErrWatermarkStale
	}
	for candidate := f.watermark + 1; candidate <= frame; candidate++ {
		if _, ok := f.frames[candidate]; !ok {
			return ErrFrameNotReady
		}
	}
	for candidate := f.watermark + 1; candidate <= frame; candidate++ {
		f.frames[candidate].confirmed = true
	}
	f.watermark = frame
	return nil
}

// Consume returns the next frame of the gate and advances it.
func (f *InputRedundancyFiller) Consume() (FrameInput, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	state, ok := f.frames[f.nextFrame]
	if ok {
		frame := FrameInput{
			Frame:     f.nextFrame,
			Seq:       state.seq,
			Value:     state.value,
			Filled:    true,
			Confirmed: state.confirmed,
		}
		f.nextFrame++
		f.consumed++
		f.blocked = false
		f.gapFrame = 0
		return frame, nil
	}

	if f.hasFrameBeyond(f.nextFrame) {
		if !f.blocked {
			f.blocked = true
			f.gapFrame = f.nextFrame
			if len(f.reports) < f.cfg.MaxGapReports {
				f.reports = append(f.reports, GapReport{Frame: f.nextFrame})
			}
		}
		return FrameInput{}, ErrGateBlocked
	}
	return FrameInput{}, ErrNoInput
}

// hasFrameBeyond reports whether any frame above the given one was received.
// Callers must hold f.mu.
func (f *InputRedundancyFiller) hasFrameBeyond(frame int) bool {
	for candidate := range f.frames {
		if candidate > frame {
			return true
		}
	}
	return false
}

// GateStatus reports the next frame and the current blocking state.
func (f *InputRedundancyFiller) GateStatus() GateStatus {
	f.mu.Lock()
	defer f.mu.Unlock()

	return GateStatus{
		NextFrame:  f.nextFrame,
		Blocked:    f.blocked,
		GapFrame:   f.gapFrame,
		GapReports: len(f.reports),
	}
}

// Reports returns the recorded gap reports.
func (f *InputRedundancyFiller) Reports() []GapReport {
	f.mu.Lock()
	defer f.mu.Unlock()

	reports := make([]GapReport, len(f.reports))
	copy(reports, f.reports)
	return reports
}

// Stats reports the merge and gate counters.
func (f *InputRedundancyFiller) Stats() InputStats {
	f.mu.Lock()
	defer f.mu.Unlock()

	nextFrame := f.nextFrame
	if f.consumed == 0 {
		nextFrame = 0
	}
	return InputStats{
		ReceivedFrames:  len(f.frames),
		ConfirmedFrames: f.watermark,
		Watermark:       f.watermark,
		NextFrame:       nextFrame,
		GapReports:      len(f.reports),
		Consumed:        f.consumed,
	}
}

// snapshotMagic identifies snapshots produced by Snapshot.
const snapshotMagic = "input-redundancy-filler/v1"

// snapshotFrame is the serialized form of one merged frame.
type snapshotFrame struct {
	Frame     int  `json:"frame"`
	Seq       int  `json:"seq"`
	Value     int  `json:"value"`
	Confirmed bool `json:"confirmed"`
}

// snapshotState is the serialized form of the whole filler.
type snapshotState struct {
	Magic     string          `json:"magic"`
	Frames    []snapshotFrame `json:"frames"`
	Watermark int             `json:"watermark"`
	NextFrame int             `json:"next_frame"`
	Blocked   bool            `json:"blocked"`
	GapFrame  int             `json:"gap_frame"`
	Reports   []GapReport     `json:"reports"`
	Consumed  int             `json:"consumed"`
}

// Snapshot exports frames, watermark, gate position and reports.
func (f *InputRedundancyFiller) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	frames := make([]snapshotFrame, 0, len(f.frames))
	for frame, state := range f.frames {
		frames = append(frames, snapshotFrame{
			Frame:     frame,
			Seq:       state.seq,
			Value:     state.value,
			Confirmed: state.confirmed,
		})
	}
	sort.Slice(frames, func(i, j int) bool { return frames[i].Frame < frames[j].Frame })

	reports := make([]GapReport, len(f.reports))
	copy(reports, f.reports)

	return json.Marshal(snapshotState{
		Magic:     snapshotMagic,
		Frames:    frames,
		Watermark: f.watermark,
		NextFrame: f.nextFrame,
		Blocked:   f.blocked,
		GapFrame:  f.gapFrame,
		Reports:   reports,
		Consumed:  f.consumed,
	})
}

// Restore replaces the whole filler state from a snapshot.
func (f *InputRedundancyFiller) Restore(data []byte) error {
	var snapshot snapshotState
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != snapshotMagic ||
		snapshot.Watermark < 0 ||
		snapshot.NextFrame < 1 ||
		snapshot.Consumed < 0 ||
		len(snapshot.Reports) > f.cfg.MaxGapReports {
		return ErrBadSnapshot
	}

	frames := make(map[int]*frameState, len(snapshot.Frames))
	for _, frame := range snapshot.Frames {
		if frame.Frame < 1 || frame.Seq < 0 {
			return ErrBadSnapshot
		}
		if _, dup := frames[frame.Frame]; dup {
			return ErrBadSnapshot
		}
		frames[frame.Frame] = &frameState{
			seq:       frame.Seq,
			value:     frame.Value,
			confirmed: frame.Confirmed,
		}
	}

	reports := make([]GapReport, len(snapshot.Reports))
	copy(reports, snapshot.Reports)

	f.mu.Lock()
	defer f.mu.Unlock()
	f.frames = frames
	f.watermark = snapshot.Watermark
	f.nextFrame = snapshot.NextFrame
	f.blocked = snapshot.Blocked
	f.gapFrame = snapshot.GapFrame
	f.reports = reports
	f.consumed = snapshot.Consumed
	return nil
}
