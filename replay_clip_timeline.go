package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering clips and while building or exporting a
// timeline.
var (
	ErrInvalidClip   = errors.New("invalid clip")
	ErrClipNotFound  = errors.New("clip not found")
	ErrNoClips       = errors.New("timeline has no clips")
	ErrExportBudget  = errors.New("export budget exceeded")
	ErrInvalidBudget = errors.New("invalid export budget")
)

// Segment kinds recorded in a timeline.
const (
	SegmentClip  = "clip"
	SegmentBlank = "blank"
)

// Clip is one recorded fragment with its source range and playback speed in
// percent. A rate of 100 plays at normal speed.
type Clip struct {
	ID       string
	InFrame  int
	OutFrame int
	Rate     int
}

// TrackSegment is one piece of the assembled timeline.
type TrackSegment struct {
	Kind       string
	ClipID     string
	StartFrame int
	EndFrame   int
	SourceIn   int
	Frames     int
	PlayFrames int
}

// Timeline is the assembled result of one build.
type Timeline struct {
	Segments    []TrackSegment
	TotalFrames int
	Budget      int
}

// ExportResult is the outcome of one accepted export.
type ExportResult struct {
	Segments    []TrackSegment
	TotalFrames int
	PlayFrames  int
	Budget      int
}

// ReplayStats reports the timeline occupancy.
type ReplayStats struct {
	Clips             int
	DuplicatesIgnored int
	Builds            int
	Exports           int
	Rejections        int
}

// ReplayClipTimeline owns replay clips and assembles them into one timeline.
type ReplayClipTimeline struct {
	budget     int
	clips      map[string]Clip
	duplicates int
	builds     int
	exports    int
	rejections int
	mu         sync.Mutex
}

// NewReplayClipTimeline builds an empty timeline with an export budget in
// timeline frames. A budget of zero means no limit.
func NewReplayClipTimeline(budgetFrames int) *ReplayClipTimeline {
	return &ReplayClipTimeline{budget: budgetFrames, clips: make(map[string]Clip)}
}

// Budget returns the export budget in timeline frames.
func (t *ReplayClipTimeline) Budget() int {
	return t.budget
}

// SetBudget replaces the export budget. Zero means no limit.
func (t *ReplayClipTimeline) SetBudget(frames int) error {
	return errNotImplemented
}

// AddClip registers one clip. A repeated clip identifier is ignored.
func (t *ReplayClipTimeline) AddClip(c Clip) error {
	return errNotImplemented
}

// RemoveClip removes one clip by identifier.
func (t *ReplayClipTimeline) RemoveClip(id string) error {
	return errNotImplemented
}

// LookupClip returns one clip by identifier.
func (t *ReplayClipTimeline) LookupClip(id string) (Clip, bool) {
	return Clip{}, false
}

// Clips returns the registered clips ordered by in frame and identifier.
func (t *ReplayClipTimeline) Clips() []Clip {
	return nil
}

// ClipCount returns the number of registered clips.
func (t *ReplayClipTimeline) ClipCount() int {
	return 0
}

// Build assembles the ordered clips into one timeline.
func (t *ReplayClipTimeline) Build() (Timeline, error) {
	return Timeline{}, errNotImplemented
}

// Export assembles the timeline and rejects it when it exceeds the budget.
func (t *ReplayClipTimeline) Export() (ExportResult, error) {
	return ExportResult{}, errNotImplemented
}

// Reset clears clips and counters but keeps the export budget.
func (t *ReplayClipTimeline) Reset() {
}

// Stats reports clip, ignored, build, export and rejection counts.
func (t *ReplayClipTimeline) Stats() ReplayStats {
	return ReplayStats{}
}
