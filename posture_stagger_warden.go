package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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

type targetState struct {
	id           string
	health       int
	posture      int
	threshold    int
	staggerCount int
	windowLeft   int
	immunityLeft int
	idleFrames   int
}

// PostureStaggerWarden owns target posture, the current stagger threshold and
// the stagger window state.
type PostureStaggerWarden struct {
	cfg        PostureConfig
	mu         sync.Mutex
	targets    map[string]*targetState
	executions int
}

// NewPostureStaggerWarden builds an empty warden with the given configuration.
func NewPostureStaggerWarden(cfg PostureConfig) *PostureStaggerWarden {
	return &PostureStaggerWarden{
		cfg:     cloneConfig(cfg),
		targets: make(map[string]*targetState),
	}
}

func cloneConfig(cfg PostureConfig) PostureConfig {
	if cfg.Weights != nil {
		weights := make(map[string]int, len(cfg.Weights))
		for kind, weight := range cfg.Weights {
			weights[kind] = weight
		}
		cfg.Weights = weights
	}
	return cfg
}

// Config returns the configuration the warden was built with.
func (w *PostureStaggerWarden) Config() PostureConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return cloneConfig(w.cfg)
}

// RegisterTarget adds a target with the given starting health.
func (w *PostureStaggerWarden) RegisterTarget(targetID string, health int) error {
	if strings.TrimSpace(targetID) == "" || health <= 0 {
		return ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.targets[targetID]; ok {
		return ErrTargetExists
	}
	w.targets[targetID] = &targetState{
		id:        targetID,
		health:    health,
		threshold: w.cfg.BaseThreshold,
	}
	return nil
}

// ApplyFrame settles one frame of hit segments against the target.
func (w *PostureStaggerWarden) ApplyFrame(targetID string, hits []HitInput) (FrameReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	target, ok := w.targets[targetID]
	if !ok {
		return FrameReport{}, ErrTargetNotFound
	}
	for _, hit := range hits {
		if hit.Damage < 0 || strings.TrimSpace(hit.Kind) == "" {
			return FrameReport{}, ErrInvalidHit
		}
	}

	ordered := make([]HitInput, len(hits))
	copy(ordered, hits)
	sort.SliceStable(ordered, func(i, j int) bool {
		return ordered[i].Seq < ordered[j].Seq
	})

	report := FrameReport{Hits: make([]HitReport, len(ordered))}
	seen := make(map[int]struct{}, len(ordered))
	settled := 0
	accumulated := false

	for i, hit := range ordered {
		hitReport := HitReport{Seq: hit.Seq, Kind: hit.Kind, Damage: hit.Damage}

		if _, duplicate := seen[hit.Seq]; duplicate {
			hitReport.Ignored = true
			report.Ignored++
			report.Hits[i] = hitReport
			continue
		}
		seen[hit.Seq] = struct{}{}

		if settled >= w.cfg.MaxHitsPerFrame {
			hitReport.Ignored = true
			report.Ignored++
			report.Hits[i] = hitReport
			continue
		}
		settled++

		target.health -= hit.Damage

		if target.windowLeft == 0 && target.immunityLeft == 0 {
			gain := w.cfg.Weights[hit.Kind]
			if gain > 0 {
				hitReport.PostureGain = gain
				target.posture += gain
				accumulated = true
				if target.posture >= target.threshold {
					target.posture = target.threshold
					hitReport.Entered = true
					target.staggerCount++
					target.windowLeft = w.cfg.StaggerWindow
				}
			}
		}

		report.Hits[i] = hitReport
	}

	report.WindowEnded = w.advanceFrame(target, accumulated)
	report.Posture = target.posture
	report.Threshold = target.threshold
	report.Health = target.health
	report.StaggerCount = target.staggerCount
	return report, nil
}

// advanceFrame advances the non-hit frame clocks after a frame has settled.
// accumulated reports whether at least one segment actually added posture.
func (w *PostureStaggerWarden) advanceFrame(target *targetState, accumulated bool) bool {
	if accumulated {
		target.idleFrames = 0
	} else {
		target.idleFrames++
	}

	// A target that is still inside its stagger window does not decay. The
	// window clock itself is advanced below.
	if target.windowLeft == 0 && target.idleFrames > w.cfg.DecayIdleFrames {
		decay := w.cfg.DecayStep
		if decay > 0 && target.posture > 0 {
			if decay > target.posture {
				decay = target.posture
			}
			target.posture -= decay
		}
	}

	windowEnded := false
	if target.windowLeft > 0 {
		target.windowLeft--
		if target.windowLeft == 0 {
			w.endWindow(target)
			windowEnded = true
		}
	}
	if !windowEnded && target.immunityLeft > 0 {
		target.immunityLeft--
	}
	return windowEnded
}

func (w *PostureStaggerWarden) endWindow(target *targetState) {
	threshold := target.threshold + w.cfg.ThresholdStep
	if w.cfg.ThresholdCap > 0 && threshold > w.cfg.ThresholdCap {
		threshold = w.cfg.ThresholdCap
	}
	target.threshold = threshold
	target.posture = 0
	target.immunityLeft = w.cfg.ImmunityFrames
}

// AdvanceIdle advances the given number of frames without any hit.
func (w *PostureStaggerWarden) AdvanceIdle(targetID string, frames int) (IdleReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	target, ok := w.targets[targetID]
	if !ok {
		return IdleReport{}, ErrTargetNotFound
	}
	if frames < 0 {
		return IdleReport{}, ErrInvalidRequest
	}

	decayed := 0
	windowEnded := false
	for i := 0; i < frames; i++ {
		before := target.posture
		windowEnded = w.advanceFrame(target, false) || windowEnded
		decayed += before - target.posture
	}

	return IdleReport{
		Frames:      frames,
		Decayed:     decayed,
		Posture:     target.posture,
		Threshold:   target.threshold,
		WindowEnded: windowEnded,
	}, nil
}

// TriggerExecute applies an execution hit to the target.
func (w *PostureStaggerWarden) TriggerExecute(targetID string, damage int) (ExecuteReport, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	target, ok := w.targets[targetID]
	if !ok {
		return ExecuteReport{}, ErrTargetNotFound
	}
	if damage < 0 {
		return ExecuteReport{}, ErrInvalidHit
	}

	inWindow := target.windowLeft > 0
	applied := damage
	if inWindow {
		applied *= 2
	}
	target.health -= applied

	report := ExecuteReport{
		Damage:          applied,
		PostureBefore:   target.posture,
		ThresholdBefore: target.threshold,
		ThresholdAfter:  w.cfg.BaseThreshold,
		WindowClosed:    inWindow,
	}
	target.posture = 0
	target.threshold = w.cfg.BaseThreshold
	target.windowLeft = 0
	w.executions++
	return report, nil
}

// State returns the current observable state of one target.
func (w *PostureStaggerWarden) State(targetID string) (WardenState, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	target, ok := w.targets[targetID]
	if !ok {
		return WardenState{}, false
	}
	return target.state(), true
}

func (t *targetState) state() WardenState {
	return WardenState{
		TargetID:     t.id,
		Posture:      t.posture,
		Threshold:    t.threshold,
		StaggerCount: t.staggerCount,
		InWindow:     t.windowLeft > 0,
		WindowLeft:   t.windowLeft,
		ImmunityLeft: t.immunityLeft,
		IdleFrames:   t.idleFrames,
		Health:       t.health,
	}
}

// TargetIDs returns the registered target identifiers in ascending order.
func (w *PostureStaggerWarden) TargetIDs() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	ids := make([]string, 0, len(w.targets))
	for id := range w.targets {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Stats reports registered targets, entered stagger windows and executions.
func (w *PostureStaggerWarden) Stats() WardenStats {
	w.mu.Lock()
	defer w.mu.Unlock()
	staggerWindows := 0
	for _, target := range w.targets {
		staggerWindows += target.staggerCount
	}
	return WardenStats{
		Targets:        len(w.targets),
		StaggerWindows: staggerWindows,
		Executions:     w.executions,
	}
}

const (
	snapshotMagic   = "posture-stagger-warden"
	snapshotVersion = 1
)

type snapshotTarget struct {
	TargetID     string `json:"target_id"`
	Health       int    `json:"health"`
	Posture      int    `json:"posture"`
	Threshold    int    `json:"threshold"`
	StaggerCount int    `json:"stagger_count"`
	WindowLeft   int    `json:"window_left"`
	ImmunityLeft int    `json:"immunity_left"`
	IdleFrames   int    `json:"idle_frames"`
}

type snapshotDocument struct {
	Magic      string           `json:"magic"`
	Version    int              `json:"version"`
	Config     PostureConfig    `json:"config"`
	Targets    []snapshotTarget `json:"targets"`
	Executions int              `json:"executions"`
}

// Snapshot exports the full warden state.
func (w *PostureStaggerWarden) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	ids := make([]string, 0, len(w.targets))
	for id := range w.targets {
		ids = append(ids, id)
	}
	sort.Strings(ids)

	doc := snapshotDocument{
		Magic:      snapshotMagic,
		Version:    snapshotVersion,
		Config:     cloneConfig(w.cfg),
		Targets:    make([]snapshotTarget, 0, len(ids)),
		Executions: w.executions,
	}
	for _, id := range ids {
		target := w.targets[id]
		doc.Targets = append(doc.Targets, snapshotTarget{
			TargetID:     target.id,
			Health:       target.health,
			Posture:      target.posture,
			Threshold:    target.threshold,
			StaggerCount: target.staggerCount,
			WindowLeft:   target.windowLeft,
			ImmunityLeft: target.immunityLeft,
			IdleFrames:   target.idleFrames,
		})
	}
	return json.Marshal(doc)
}

// Restore replaces the whole warden state from a snapshot.
func (w *PostureStaggerWarden) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var doc snapshotDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return ErrBadSnapshot
	}
	if doc.Magic != snapshotMagic || doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	cfg := cloneConfig(doc.Config)
	targets := make(map[string]*targetState, len(doc.Targets))
	for _, item := range doc.Targets {
		if strings.TrimSpace(item.TargetID) == "" {
			return ErrBadSnapshot
		}
		if _, exists := targets[item.TargetID]; exists {
			return ErrBadSnapshot
		}
		if item.Posture < 0 || item.Threshold < 0 || item.StaggerCount < 0 ||
			item.WindowLeft < 0 || item.ImmunityLeft < 0 || item.IdleFrames < 0 {
			return ErrBadSnapshot
		}
		targets[item.TargetID] = &targetState{
			id:           item.TargetID,
			health:       item.Health,
			posture:      item.Posture,
			threshold:    item.Threshold,
			staggerCount: item.StaggerCount,
			windowLeft:   item.WindowLeft,
			immunityLeft: item.ImmunityLeft,
			idleFrames:   item.IdleFrames,
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.cfg = cfg
	w.targets = targets
	w.executions = doc.Executions
	return nil
}
