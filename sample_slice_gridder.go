package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

const (
	snapshotFormat  = "gsb/batch64-go-game-av-02/sample-slice-gridder"
	snapshotVersion = 1
)

// Errors reported while loading samples, scanning windows and building the
// slice grid.
var (
	ErrInvalidConfig = errors.New("invalid gridder config")
	ErrNoSamples     = errors.New("no samples loaded")
	ErrBadSnapshot   = errors.New("malformed gridder snapshot")
)

// GridderConfig carries the window, flux and budget limits used to slice a
// sample buffer.
type GridderConfig struct {
	WindowSize      int
	FluxThreshold   int64
	MinSpacing      int
	MaxOverlap      int
	MaxSlices       int
	MaxTotalOverlap int
}

// Candidate is one window whose energy flux exceeded the threshold.
type Candidate struct {
	Peak   int
	Window int
	Energy int64
	Flux   int64
}

// Slice is one committed slice of the sample buffer.
type Slice struct {
	Start   int
	End     int
	Peak    int
	Flux    int64
	Overlap int
}

// SliceGrid is the committed slicing result.
type SliceGrid struct {
	Total   int
	Slices  []Slice
	Dropped int
}

// GridderStats reports the scan and grid counters.
type GridderStats struct {
	Windows    int
	Candidates int
	Slices     int
	Dropped    int
	Overlap    int
}

type snapshotPayload struct {
	Format        string        `json:"format"`
	Version       int           `json:"version"`
	Config        GridderConfig `json:"config"`
	Samples       []int         `json:"samples"`
	Cursor        int           `json:"cursor"`
	Energies      []int64       `json:"energies"`
	Candidates    []Candidate   `json:"candidates"`
	Grid          SliceGrid     `json:"grid"`
	GridCommitted bool          `json:"grid_committed"`
}

// SampleSliceGridder owns the sample buffer, the window cursor, the transient
// candidates and the committed slice grid.
type SampleSliceGridder struct {
	mu            sync.Mutex
	cfg           GridderConfig
	samples       []int
	cursor        int
	energies      []int64
	candidates    []Candidate
	grid          SliceGrid
	gridCommitted bool
}

// NewSampleSliceGridder builds a gridder with the given limits.
func NewSampleSliceGridder(cfg GridderConfig) (*SampleSliceGridder, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	return &SampleSliceGridder{cfg: cfg}, nil
}

// Config returns the limits the gridder was built with.
func (g *SampleSliceGridder) Config() GridderConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Load replaces the sample buffer and resets the scan state.
func (g *SampleSliceGridder) Load(samples []int) error {
	if len(samples) == 0 {
		return ErrNoSamples
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.samples = cloneInts(samples)
	g.cursor = 0
	g.energies = nil
	g.candidates = nil
	g.grid = SliceGrid{}
	g.gridCommitted = false
	return nil
}

// ScanWindow processes the next window and reports whether one was scanned.
func (g *SampleSliceGridder) ScanWindow() (bool, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.samples) == 0 {
		return false, ErrNoSamples
	}

	windowCount := countWindows(len(g.samples), g.cfg.WindowSize)
	if g.cursor >= windowCount {
		return false, nil
	}

	start := g.cursor * g.cfg.WindowSize
	end := start + g.cfg.WindowSize
	if end > len(g.samples) {
		end = len(g.samples)
	}

	energy := int64(0)
	for _, sample := range g.samples[start:end] {
		energy += absoluteInt64(int64(sample))
	}

	flux := int64(0)
	if g.cursor > 0 {
		previousEnergy := g.energies[g.cursor-1]
		if energy > previousEnergy {
			flux = energy - previousEnergy
		}
	}

	g.energies = append(g.energies, energy)
	if g.cursor > 0 && flux > g.cfg.FluxThreshold {
		g.candidates = append(g.candidates, Candidate{
			Peak:   start,
			Window: g.cursor,
			Energy: energy,
			Flux:   flux,
		})
	}

	g.cursor++
	return true, nil
}

// WindowCursor returns the number of windows scanned so far.
func (g *SampleSliceGridder) WindowCursor() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cursor
}

// Candidates returns the transient candidates ordered by flux descending and
// by sample index ascending on a tie.
func (g *SampleSliceGridder) Candidates() []Candidate {
	g.mu.Lock()
	defer g.mu.Unlock()
	return orderCandidates(g.candidates)
}

// BuildGrid prunes candidates by spacing and budget and commits the slice
// grid.
func (g *SampleSliceGridder) BuildGrid() (SliceGrid, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if len(g.samples) == 0 {
		return SliceGrid{}, ErrNoSamples
	}

	prioritized := orderCandidates(g.candidates)
	selected := make([]Candidate, 0, len(prioritized))
	selectedPeaks := make([]int, 0, len(prioritized))

	for _, candidate := range prioritized {
		tooClose := false
		for _, peak := range selectedPeaks {
			if absInt(candidate.Peak-peak) < g.cfg.MinSpacing {
				tooClose = true
				break
			}
		}
		if !tooClose {
			selected = append(selected, candidate)
			selectedPeaks = append(selectedPeaks, candidate.Peak)
		}
	}

	if len(selected) > g.cfg.MaxSlices {
		selected = selected[:g.cfg.MaxSlices]
	}

	slices := make([]Slice, 0, len(selected))
	if len(selected) == 0 {
		slices = append(slices, Slice{
			Start:   0,
			End:     len(g.samples),
			Peak:    0,
			Flux:    0,
			Overlap: 0,
		})
	} else {
		chronological := append([]Candidate(nil), selected...)
		sort.Slice(chronological, func(i, j int) bool {
			return chronological[i].Peak < chronological[j].Peak
		})

		remainingOverlapBudget := g.cfg.MaxTotalOverlap
		for index, candidate := range chronological {
			sliceEnd := len(g.samples)
			overlap := 0

			if index+1 < len(chronological) {
				nextPeak := chronological[index+1].Peak
				sliceEnd = nextPeak
				overlap = minInt(g.cfg.MaxOverlap, remainingOverlapBudget)
				if overlap < 0 {
					overlap = 0
				}
				remainingOverlapBudget -= overlap
				sliceEnd += overlap
			}

			slices = append(slices, Slice{
				Start:   candidate.Peak,
				End:     sliceEnd,
				Peak:    candidate.Peak,
				Flux:    candidate.Flux,
				Overlap: overlap,
			})
		}
	}

	grid := SliceGrid{
		Total:   len(slices),
		Slices:  slices,
		Dropped: len(g.candidates) - len(selected),
	}
	g.grid = grid
	g.gridCommitted = true
	return grid, nil
}

// Reset clears the scan state and candidates while keeping the samples.
func (g *SampleSliceGridder) Reset() error {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.cursor = 0
	g.energies = nil
	g.candidates = nil
	g.grid = SliceGrid{}
	g.gridCommitted = false
	return nil
}

// Stats reports windows, candidates, slices, dropped candidates and overlap
// samples.
func (g *SampleSliceGridder) Stats() GridderStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GridderStats{
		Windows:    g.cursor,
		Candidates: len(g.candidates),
	}
	if g.gridCommitted {
		stats.Slices = g.grid.Total
		stats.Dropped = g.grid.Dropped
		for _, slice := range g.grid.Slices {
			stats.Overlap += slice.Overlap
		}
	}
	return stats
}

// Snapshot exports the samples, cursor, candidates, energy history and the
// committed grid state.
func (g *SampleSliceGridder) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{
		Format:        snapshotFormat,
		Version:       snapshotVersion,
		Config:        g.cfg,
		Samples:       cloneInts(g.samples),
		Cursor:        g.cursor,
		Energies:      append([]int64(nil), g.energies...),
		Candidates:    append([]Candidate(nil), g.candidates...),
		Grid:          g.grid,
		GridCommitted: g.gridCommitted,
	}
	return json.Marshal(payload)
}

// Restore replaces the gridder state from a snapshot.
func (g *SampleSliceGridder) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion || validateSnapshot(payload) != nil {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	g.cfg = payload.Config
	g.samples = cloneInts(payload.Samples)
	g.cursor = payload.Cursor
	g.energies = append([]int64(nil), payload.Energies...)
	g.candidates = append([]Candidate(nil), payload.Candidates...)
	g.grid = payload.Grid
	g.gridCommitted = payload.GridCommitted
	return nil
}

func validateConfig(cfg GridderConfig) error {
	if cfg.WindowSize <= 0 ||
		cfg.FluxThreshold < 0 ||
		cfg.MinSpacing < 0 ||
		cfg.MaxOverlap < 0 ||
		cfg.MaxSlices < 1 ||
		cfg.MaxTotalOverlap < 0 {
		return ErrInvalidConfig
	}
	return nil
}

func validateSnapshot(payload snapshotPayload) error {
	if validateConfig(payload.Config) != nil {
		return ErrBadSnapshot
	}
	if payload.Cursor < 0 || len(payload.Energies) != payload.Cursor {
		return ErrBadSnapshot
	}

	windowCount := countWindows(len(payload.Samples), payload.Config.WindowSize)
	if payload.Cursor > windowCount {
		return ErrBadSnapshot
	}

	for _, energy := range payload.Energies {
		if energy < 0 {
			return ErrBadSnapshot
		}
	}

	for _, candidate := range payload.Candidates {
		if candidate.Window < 0 || candidate.Window >= payload.Cursor {
			return ErrBadSnapshot
		}
		if candidate.Peak != candidate.Window*payload.Config.WindowSize || candidate.Peak >= len(payload.Samples) {
			return ErrBadSnapshot
		}
		if candidate.Energy < 0 || candidate.Flux < 0 || candidate.Flux <= payload.Config.FluxThreshold {
			return ErrBadSnapshot
		}
	}

	if payload.GridCommitted && payload.Grid.Total != len(payload.Grid.Slices) {
		return ErrBadSnapshot
	}
	return nil
}

func orderCandidates(candidates []Candidate) []Candidate {
	ordered := append([]Candidate(nil), candidates...)
	sort.Slice(ordered, func(i, j int) bool {
		if ordered[i].Flux != ordered[j].Flux {
			return ordered[i].Flux > ordered[j].Flux
		}
		return ordered[i].Peak < ordered[j].Peak
	})
	return ordered
}

func countWindows(sampleCount, windowSize int) int {
	if sampleCount == 0 {
		return 0
	}
	return (sampleCount + windowSize - 1) / windowSize
}

func cloneInts(values []int) []int {
	if len(values) == 0 {
		return nil
	}
	return append([]int(nil), values...)
}

func absoluteInt64(value int64) int64 {
	if value < 0 {
		return -value
	}
	return value
}

func absInt(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}
