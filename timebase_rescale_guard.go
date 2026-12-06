package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering tracks, rescaling timestamps and
// restoring state.
var (
	ErrInvalidConfig   = errors.New("invalid guard config")
	ErrInvalidTrack    = errors.New("invalid track id")
	ErrTrackExists     = errors.New("track already registered")
	ErrTrackNotFound   = errors.New("track not found")
	ErrInvalidTimebase = errors.New("invalid timebase")
	ErrRunBudget       = errors.New("run frame budget exhausted")
	ErrRepairBudget    = errors.New("repair budget exhausted")
	ErrBadSnapshot     = errors.New("malformed rescale snapshot")
)

// Timebase is a rational tick rate expressed as Num/Den ticks per second.
type Timebase struct {
	Num int64
	Den int64
}

// GuardConfig carries the per-call frame and repair limits, the discontinuity
// threshold and the minimum output tick.
type GuardConfig struct {
	MaxRunFrames           int
	MaxRepairsPerRun       int
	DiscontinuityThreshold int64
	MinTick                int64
}

// FrameStamp is one rescaled frame timestamp.
type FrameStamp struct {
	TrackID       string
	Src           int64
	Out           int64
	Repaired      bool
	Discontinuity bool
}

// TrackState reports the carried remainder and counters of one track.
type TrackState struct {
	TrackID         string
	Remainder       int64
	LastSrc         int64
	LastOut         int64
	Frames          int
	Repairs         int
	Discontinuities int
}

// GuardStats reports the aggregate counters of the guard.
type GuardStats struct {
	Tracks          int
	Frames          int
	Repairs         int
	Discontinuities int
	Rejected        int
}

// TimebaseRescaleGuard owns the per-track timebases, remainders and last
// emitted timestamps.
type TimebaseRescaleGuard struct {
	cfg GuardConfig
	mu  sync.Mutex
}

// NewTimebaseRescaleGuard builds a guard with the given limits.
func NewTimebaseRescaleGuard(cfg GuardConfig) (*TimebaseRescaleGuard, error) {
	return nil, errNotImplemented
}

// Config returns the limits the guard was built with.
func (g *TimebaseRescaleGuard) Config() GuardConfig {
	return GuardConfig{}
}

// RegisterTrack binds one track to its source and target timebases.
func (g *TimebaseRescaleGuard) RegisterTrack(trackID string, src, dst Timebase) error {
	return errNotImplemented
}

// Tracks returns the registered track identifiers in ascending order.
func (g *TimebaseRescaleGuard) Tracks() []string {
	return nil
}

// Rescale converts one source timestamp of one track.
func (g *TimebaseRescaleGuard) Rescale(trackID string, srcTS int64) (FrameStamp, error) {
	return FrameStamp{}, errNotImplemented
}

// RescaleFrames converts a run of source timestamps in input order.
func (g *TimebaseRescaleGuard) RescaleFrames(trackID string, srcTSs []int64) ([]FrameStamp, error) {
	return nil, errNotImplemented
}

// TrackState returns the remainder, last timestamps and counters of one track.
func (g *TimebaseRescaleGuard) TrackState(trackID string) (TrackState, bool) {
	return TrackState{}, false
}

// ResetTrack clears the conversion state of one track but keeps it
// registered.
func (g *TimebaseRescaleGuard) ResetTrack(trackID string) error {
	return errNotImplemented
}

// Stats reports tracks, frames, repairs, discontinuities and rejections.
func (g *TimebaseRescaleGuard) Stats() GuardStats {
	return GuardStats{}
}

// Snapshot exports the track timebases, remainders and last timestamps.
func (g *TimebaseRescaleGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *TimebaseRescaleGuard) Restore(data []byte) error {
	return errNotImplemented
}
