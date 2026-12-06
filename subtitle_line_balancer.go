package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering cues, balancing them and restoring state.
var (
	ErrInvalidConfig   = errors.New("invalid balancer config")
	ErrInvalidCue      = errors.New("invalid cue id")
	ErrInvalidText     = errors.New("invalid cue text")
	ErrInvalidDuration = errors.New("invalid cue duration")
	ErrCueExists       = errors.New("cue already registered")
	ErrCueNotFound     = errors.New("cue not found")
	ErrBadSnapshot     = errors.New("malformed balancer snapshot")
)

// BalancerConfig carries the line width, reading rate, duration and split
// limits.
type BalancerConfig struct {
	MaxLineWidth      int
	MaxLinesPerCue    int
	MaxCharsPerSecond int
	MinPartDurationMs int
	MaxParts          int
}

// SubtitlePart is one committed subtitle entry with its lines, duration and
// reading rate.
type SubtitlePart struct {
	Text       string
	Lines      []string
	DurationMs int
	Rate       int
}

// CueResult is the committed balancing result of one cue.
type CueResult struct {
	CueID     string
	Parts     []SubtitlePart
	Split     bool
	OverSpeed bool
	Overflow  bool
}

// BalancerStats reports the cue and result counters.
type BalancerStats struct {
	Cues      int
	Balanced  int
	Split     int
	OverSpeed int
}

// SubtitleLineBalancer owns the registered cues and their balancing results.
type SubtitleLineBalancer struct {
	cfg BalancerConfig
	mu  sync.Mutex
}

// NewSubtitleLineBalancer builds a balancer with the given limits.
func NewSubtitleLineBalancer(cfg BalancerConfig) (*SubtitleLineBalancer, error) {
	return nil, errNotImplemented
}

// Config returns the limits the balancer was built with.
func (b *SubtitleLineBalancer) Config() BalancerConfig {
	return BalancerConfig{}
}

// AddCue registers one subtitle cue with its display duration.
func (b *SubtitleLineBalancer) AddCue(cueID string, text string, durationMs int) error {
	return errNotImplemented
}

// Balance wraps, splits and times one registered cue.
func (b *SubtitleLineBalancer) Balance(cueID string) (CueResult, error) {
	return CueResult{}, errNotImplemented
}

// Result returns the most recent balancing result of one cue.
func (b *SubtitleLineBalancer) Result(cueID string) (CueResult, bool) {
	return CueResult{}, false
}

// Results returns the balancing results in cue registration order.
func (b *SubtitleLineBalancer) Results() []CueResult {
	return nil
}

// RemoveCue drops one cue and its result.
func (b *SubtitleLineBalancer) RemoveCue(cueID string) error {
	return errNotImplemented
}

// Stats reports cues, balanced cues, split cues and over-speed cues.
func (b *SubtitleLineBalancer) Stats() BalancerStats {
	return BalancerStats{}
}

// Snapshot exports the registered cues, their order and results.
func (b *SubtitleLineBalancer) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole balancer state from a snapshot.
func (b *SubtitleLineBalancer) Restore(data []byte) error {
	return errNotImplemented
}
