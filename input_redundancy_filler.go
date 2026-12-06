package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
}

// NewInputRedundancyFiller builds an empty filler with the given bounds.
func NewInputRedundancyFiller(cfg InputConfig) (*InputRedundancyFiller, error) {
	return &InputRedundancyFiller{cfg: cfg}, nil
}

// Config returns the limits the filler was built with.
func (f *InputRedundancyFiller) Config() InputConfig {
	return f.cfg
}

// Receive validates one packet and merges all of its copies.
func (f *InputRedundancyFiller) Receive(packet InputPacket) error {
	return errNotImplemented
}

// FrameAt returns the merged input of one frame.
func (f *InputRedundancyFiller) FrameAt(frame int) (FrameInput, bool) {
	return FrameInput{}, false
}

// Confirm advances the local confirmation watermark to one frame.
func (f *InputRedundancyFiller) Confirm(frame int) error {
	return errNotImplemented
}

// Consume returns the next frame of the gate and advances it.
func (f *InputRedundancyFiller) Consume() (FrameInput, error) {
	return FrameInput{}, errNotImplemented
}

// GateStatus reports the next frame and the current blocking state.
func (f *InputRedundancyFiller) GateStatus() GateStatus {
	return GateStatus{}
}

// Reports returns the recorded gap reports.
func (f *InputRedundancyFiller) Reports() []GapReport {
	return nil
}

// Stats reports the merge and gate counters.
func (f *InputRedundancyFiller) Stats() InputStats {
	return InputStats{}
}

// Snapshot exports frames, watermark, gate position and reports.
func (f *InputRedundancyFiller) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole filler state from a snapshot.
func (f *InputRedundancyFiller) Restore(data []byte) error {
	return errNotImplemented
}
