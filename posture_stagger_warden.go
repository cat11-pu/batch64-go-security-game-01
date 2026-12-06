package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering targets and while settling posture hits.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrTargetExists   = errors.New("target already exists")
	ErrTargetNotFound = errors.New("target not found")
	ErrInvalidHit     = errors.New("invalid hit")
	ErrBadSnapshot    = errors.New("malformed posture snapshot")
)

// PostureConfig carries the threshold ladder, decay cadence, stagger window
// length, immunity length, per-frame hit budget and per-kind posture weights.
type PostureConfig struct {
	BaseThreshold   int
	ThresholdStep   int
	ThresholdCap    int
	DecayStep       int
	DecayIdleFrames int
	StaggerWindow   int
	ImmunityFrames  int
	MaxHitsPerFrame int
	Weights         map[string]int
}

// HitInput is one damage segment settled against a target in a frame.
type HitInput struct {
	Seq    int
	Kind   string
	Damage int
}

// HitReport records how one hit segment was settled.
type HitReport struct {
	Seq         int
	Kind        string
	Damage      int
	PostureGain int
	Entered     bool
	Ignored     bool
}

// FrameReport is the outcome of one ApplyFrame call.
type FrameReport struct {
	Hits         []HitReport
	Posture      int
	Threshold    int
	Health       int
	StaggerCount int
	WindowEnded  bool
	Ignored      int
}

// IdleReport is the outcome of advancing idle frames.
type IdleReport struct {
	Frames      int
	Decayed     int
	Posture     int
	Threshold   int
	WindowEnded bool
}

// ExecuteReport records the outcome of one execution hit.
type ExecuteReport struct {
	Damage          int
	PostureBefore   int
	ThresholdBefore int
	ThresholdAfter  int
	WindowClosed    bool
}

// WardenState is the observable state of one target.
type WardenState struct {
	TargetID     string
	Posture      int
	Threshold    int
	StaggerCount int
	InWindow     bool
	WindowLeft   int
	ImmunityLeft int
	IdleFrames   int
	Health       int
}

// WardenStats reports the aggregate counters of the warden.
type WardenStats struct {
	Targets        int
	StaggerWindows int
	Executions     int
}

// PostureStaggerWarden owns target posture, the current stagger threshold and
// the stagger window state.
type PostureStaggerWarden struct {
	cfg PostureConfig
	mu  sync.Mutex
}

// NewPostureStaggerWarden builds an empty warden with the given configuration.
func NewPostureStaggerWarden(cfg PostureConfig) *PostureStaggerWarden {
	return &PostureStaggerWarden{cfg: cfg}
}

// Config returns the configuration the warden was built with.
func (w *PostureStaggerWarden) Config() PostureConfig {
	return w.cfg
}

// RegisterTarget adds a target with the given starting health.
func (w *PostureStaggerWarden) RegisterTarget(targetID string, health int) error {
	return errNotImplemented
}

// ApplyFrame settles one frame of hit segments against the target.
func (w *PostureStaggerWarden) ApplyFrame(targetID string, hits []HitInput) (FrameReport, error) {
	return FrameReport{}, errNotImplemented
}

// AdvanceIdle advances the given number of frames without any hit.
func (w *PostureStaggerWarden) AdvanceIdle(targetID string, frames int) (IdleReport, error) {
	return IdleReport{}, errNotImplemented
}

// TriggerExecute applies an execution hit to the target.
func (w *PostureStaggerWarden) TriggerExecute(targetID string, damage int) (ExecuteReport, error) {
	return ExecuteReport{}, errNotImplemented
}

// State returns the current observable state of one target.
func (w *PostureStaggerWarden) State(targetID string) (WardenState, bool) {
	return WardenState{}, false
}

// TargetIDs returns the registered target identifiers in ascending order.
func (w *PostureStaggerWarden) TargetIDs() []string {
	return nil
}

// Stats reports registered targets, entered stagger windows and executions.
func (w *PostureStaggerWarden) Stats() WardenStats {
	return WardenStats{}
}

// Snapshot exports the full warden state.
func (w *PostureStaggerWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole warden state from a snapshot.
func (w *PostureStaggerWarden) Restore(data []byte) error {
	return errNotImplemented
}
