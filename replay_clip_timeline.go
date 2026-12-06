package task

import (
	"errors"
	"sort"
	"sync"
)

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
	t.mu.Lock()
	defer t.mu.Unlock()

	return t.budget
}

// SetBudget replaces the export budget. Zero means no limit.
func (t *ReplayClipTimeline) SetBudget(frames int) error {
	if frames < 0 {
		return ErrInvalidBudget
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	t.budget = frames
	return nil
}

// AddClip registers one clip. A repeated clip identifier is ignored.
func (t *ReplayClipTimeline) AddClip(c Clip) error {
	if err := validateClip(c); err != nil {
		return err
	}

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.clips == nil {
		t.clips = make(map[string]Clip)
	}
	if _, exists := t.clips[c.ID]; exists {
		t.duplicates++
		return nil
	}
	t.clips[c.ID] = c
	return nil
}

// RemoveClip removes one clip by identifier.
func (t *ReplayClipTimeline) RemoveClip(id string) error {
	t.mu.Lock()
	defer t.mu.Unlock()

	if _, exists := t.clips[id]; !exists {
		return ErrClipNotFound
	}
	delete(t.clips, id)
	return nil
}

// LookupClip returns one clip by identifier.
func (t *ReplayClipTimeline) LookupClip(id string) (Clip, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	c, ok := t.clips[id]
	return c, ok
}

// Clips returns the registered clips ordered by in frame and identifier.
func (t *ReplayClipTimeline) Clips() []Clip {
	t.mu.Lock()
	defer t.mu.Unlock()

	clips := make([]Clip, 0, len(t.clips))
	for _, c := range t.clips {
		clips = append(clips, c)
	}
	sort.Slice(clips, func(i, j int) bool {
		if clips[i].InFrame != clips[j].InFrame {
			return clips[i].InFrame < clips[j].InFrame
		}
		return clips[i].ID < clips[j].ID
	})
	return clips
}

// ClipCount returns the number of registered clips.
func (t *ReplayClipTimeline) ClipCount() int {
	t.mu.Lock()
	defer t.mu.Unlock()

	return len(t.clips)
}

// Build assembles the ordered clips into one timeline.
func (t *ReplayClipTimeline) Build() (Timeline, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	timeline, err := t.buildTimeline()
	if err != nil {
		return Timeline{}, err
	}
	t.builds++
	return timeline, nil
}

// Export assembles the timeline and rejects it when it exceeds the budget.
func (t *ReplayClipTimeline) Export() (ExportResult, error) {
	t.mu.Lock()
	defer t.mu.Unlock()

	if t.budget < 0 {
		return ExportResult{}, ErrInvalidBudget
	}

	timeline, err := t.buildTimeline()
	if err != nil {
		return ExportResult{}, err
	}
	if t.budget > 0 && timeline.TotalFrames > t.budget {
		t.rejections++
		return ExportResult{}, ErrExportBudget
	}

	playFrames := 0
	for _, segment := range timeline.Segments {
		playFrames += segment.PlayFrames
	}
	t.exports++
	return ExportResult{
		Segments:    timeline.Segments,
		TotalFrames: timeline.TotalFrames,
		PlayFrames:  playFrames,
		Budget:      t.budget,
	}, nil
}

// Reset clears clips and counters but keeps the export budget.
func (t *ReplayClipTimeline) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()

	t.clips = make(map[string]Clip)
	t.duplicates = 0
	t.builds = 0
	t.exports = 0
	t.rejections = 0
}

// Stats reports clip, ignored, build, export and rejection counts.
func (t *ReplayClipTimeline) Stats() ReplayStats {
	t.mu.Lock()
	defer t.mu.Unlock()

	return ReplayStats{
		Clips:             len(t.clips),
		DuplicatesIgnored: t.duplicates,
		Builds:            t.builds,
		Exports:           t.exports,
		Rejections:        t.rejections,
	}
}

func validateClip(c Clip) error {
	if c.ID == "" || c.InFrame < 0 || c.OutFrame <= c.InFrame || c.Rate < 50 || c.Rate > 200 {
		return ErrInvalidClip
	}
	return nil
}

// buildTimeline assembles a local timeline from the current clip snapshot.
// The caller must hold t.mu.
func (t *ReplayClipTimeline) buildTimeline() (Timeline, error) {
	if len(t.clips) == 0 {
		return Timeline{}, ErrNoClips
	}

	clips := make([]Clip, 0, len(t.clips))
	for _, c := range t.clips {
		clips = append(clips, c)
	}
	sort.Slice(clips, func(i, j int) bool {
		if clips[i].InFrame != clips[j].InFrame {
			return clips[i].InFrame < clips[j].InFrame
		}
		return clips[i].ID < clips[j].ID
	})

	segments := make([]TrackSegment, 0, len(clips))
	cursor := 0
	for _, c := range clips {
		if c.OutFrame <= cursor {
			continue
		}
		if c.InFrame > cursor {
			gapFrames := c.InFrame - cursor
			segments = append(segments, TrackSegment{
				Kind:       SegmentBlank,
				StartFrame: cursor,
				EndFrame:   c.InFrame,
				Frames:     gapFrames,
				PlayFrames: gapFrames,
			})
			cursor = c.InFrame
		}

		sourceIn := c.InFrame
		if sourceIn < cursor {
			sourceIn = cursor
		}
		frames := c.OutFrame - cursor
		playFrames := frames * 100 / c.Rate
		segments = append(segments, TrackSegment{
			Kind:       SegmentClip,
			ClipID:     c.ID,
			StartFrame: cursor,
			EndFrame:   c.OutFrame,
			SourceIn:   sourceIn,
			Frames:     frames,
			PlayFrames: playFrames,
		})
		cursor = c.OutFrame
	}

	return Timeline{
		Segments:    segments,
		TotalFrames: cursor,
		Budget:      t.budget,
	}, nil
}
