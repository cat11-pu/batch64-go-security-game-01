package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
)

// Errors reported while registering occluders and selecting a coverage set.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrInvalidConfig   = errors.New("invalid coverage config")
	ErrOccluderExists  = errors.New("occluder already registered")
	ErrOccluderMissing = errors.New("occluder not found")
	ErrCellOutOfRange  = errors.New("cell out of range")
	ErrBadSnapshot     = errors.New("malformed coverage snapshot")
)

// CoverageConfig carries the screen grid, raster budget, selection limits and
// the projection change threshold.
type CoverageConfig struct {
	GridWidth           int
	GridHeight          int
	MaxRasterCost       int
	MaxSelected         int
	MinNewCells         int
	ProjectionThreshold float64
}

// CoverageSelection is the outcome of one coverage selection round.
type CoverageSelection struct {
	Selected     []int
	RasterCost   int
	CoveredCells int
	Rebuilt      bool
}

// CoverageStats reports the registered candidates and the committed selection.
type CoverageStats struct {
	Candidates     int
	Selected       int
	OccupiedCells  int
	RasterCostUsed int
	Skipped        int
	Rebuilds       int
}

// OccluderCoverageSelector owns candidate screen coverage sets, the occupied
// cell mask and the greedy selection of occluders rasterized per frame.
type OccluderCoverageSelector struct {
	cfg        CoverageConfig
	candidates map[int]*occluder

	hasProjection bool
	projection    float64

	occupied  map[int]bool
	selected  []int
	costUsed  int
	committed bool

	structureDirty bool
	rebuildPending bool
	rebuilds       int
	skipped        int
}

type occluder struct {
	id    int
	cells []int
	cost  int
}

// NewOccluderCoverageSelector builds an empty selector with the given limits.
func NewOccluderCoverageSelector(cfg CoverageConfig) *OccluderCoverageSelector {
	return &OccluderCoverageSelector{cfg: cfg}
}

func (c CoverageConfig) valid() bool {
	if c.GridWidth <= 0 || c.GridHeight <= 0 {
		return false
	}
	if c.GridWidth > 0 && c.GridHeight > math.MaxInt/c.GridWidth {
		return false
	}
	return c.MaxRasterCost > 0 && c.MaxSelected > 0 && c.MinNewCells > 0 &&
		c.ProjectionThreshold >= 0
}

func (s *OccluderCoverageSelector) gridSize() int {
	return s.cfg.GridWidth * s.cfg.GridHeight
}

func normalizeCells(cells []int, gridSize int) ([]int, error) {
	if len(cells) == 0 {
		return nil, ErrInvalidRequest
	}
	unique := make(map[int]bool, len(cells))
	for _, cell := range cells {
		if cell < 0 || cell >= gridSize {
			return nil, ErrCellOutOfRange
		}
		unique[cell] = true
	}
	out := make([]int, 0, len(unique))
	for cell := range unique {
		out = append(out, cell)
	}
	sort.Ints(out)
	return out, nil
}

// Config returns the configuration the selector was built with.
func (s *OccluderCoverageSelector) Config() CoverageConfig {
	return s.cfg
}

// SetProjection records the camera projection signature and reports whether the
// change forces a rebuild of the occupied mask and the selection.
func (s *OccluderCoverageSelector) SetProjection(signature float64) (bool, error) {
	if !s.cfg.valid() {
		return false, ErrInvalidConfig
	}
	if math.IsNaN(signature) {
		return false, ErrInvalidRequest
	}
	if !s.hasProjection {
		s.hasProjection = true
		s.projection = signature
		return false, nil
	}
	delta := signature - s.projection
	if delta < 0 {
		delta = -delta
	}
	if delta > s.cfg.ProjectionThreshold {
		s.projection = signature
		s.rebuildPending = true
		return true, nil
	}
	s.projection = signature
	return false, nil
}

// RegisterOccluder adds one candidate with its covered cells and raster cost.
func (s *OccluderCoverageSelector) RegisterOccluder(id int, cells []int, cost int) error {
	if !s.cfg.valid() {
		return ErrInvalidConfig
	}
	if id <= 0 {
		return ErrInvalidRequest
	}
	if cost <= 0 {
		return ErrInvalidRequest
	}
	clean, err := normalizeCells(cells, s.gridSize())
	if err != nil {
		return err
	}
	if s.candidates == nil {
		s.candidates = make(map[int]*occluder)
	}
	if _, exists := s.candidates[id]; exists {
		return ErrOccluderExists
	}
	stored := make([]int, len(clean))
	copy(stored, clean)
	s.candidates[id] = &occluder{id: id, cells: stored, cost: cost}
	s.structureDirty = true
	return nil
}

// MoveOccluder replaces the covered cells of one registered candidate.
func (s *OccluderCoverageSelector) MoveOccluder(id int, cells []int) error {
	if !s.cfg.valid() {
		return ErrInvalidConfig
	}
	candidate, ok := s.candidates[id]
	if !ok {
		return ErrOccluderMissing
	}
	clean, err := normalizeCells(cells, s.gridSize())
	if err != nil {
		return err
	}
	stored := make([]int, len(clean))
	copy(stored, clean)
	candidate.cells = stored
	return nil
}

// RemoveOccluder drops one registered candidate.
func (s *OccluderCoverageSelector) RemoveOccluder(id int) error {
	if !s.cfg.valid() {
		return ErrInvalidConfig
	}
	if _, ok := s.candidates[id]; !ok {
		return ErrOccluderMissing
	}
	delete(s.candidates, id)
	s.structureDirty = true
	return nil
}

// Select greedily picks the candidates of the current frame.
func (s *OccluderCoverageSelector) Select() (CoverageSelection, error) {
	if !s.cfg.valid() {
		return CoverageSelection{}, ErrInvalidConfig
	}
	if s.committed && !s.rebuildPending && !s.structureDirty {
		return s.currentSelection(false), nil
	}

	ids := make([]int, 0, len(s.candidates))
	for id := range s.candidates {
		ids = append(ids, id)
	}
	sort.Ints(ids)

	workingMask := make(map[int]bool)
	workingSelected := make([]int, 0)
	workingCost := 0
	skippedThisRound := 0

	for len(workingSelected) < s.cfg.MaxSelected {
		best := -1
		var bestNewCells int
		for _, id := range ids {
			candidate := s.candidates[id]
			newCells := 0
			for _, cell := range candidate.cells {
				if !workingMask[cell] {
					newCells++
				}
			}
			if newCells == 0 {
				continue
			}
			if best == -1 {
				best = id
				bestNewCells = newCells
				continue
			}
			left := int64(newCells) * int64(s.candidates[best].cost)
			right := int64(bestNewCells) * int64(candidate.cost)
			if left > right || (left == right && id < best) {
				best = id
				bestNewCells = newCells
			}
		}
		if best == -1 {
			break
		}
		if bestNewCells < s.cfg.MinNewCells {
			break
		}
		bestCost := s.candidates[best].cost
		if workingCost+bestCost > s.cfg.MaxRasterCost {
			break
		}
		for _, cell := range s.candidates[best].cells {
			workingMask[cell] = true
		}
		workingSelected = append(workingSelected, best)
		workingCost += bestCost
	}

	for _, id := range ids {
		chosen := false
		for _, picked := range workingSelected {
			if picked == id {
				chosen = true
				break
			}
		}
		if chosen {
			continue
		}
		candidate := s.candidates[id]
		for _, cell := range candidate.cells {
			if !workingMask[cell] {
				skippedThisRound++
				break
			}
		}
	}

	rebuilt := s.rebuildPending
	if rebuilt {
		s.rebuilds++
	}
	s.rebuildPending = false
	s.structureDirty = false
	s.skipped += skippedThisRound

	s.occupied = workingMask
	s.selected = workingSelected
	s.costUsed = workingCost
	s.committed = true

	return s.currentSelection(rebuilt), nil
}
func (s *OccluderCoverageSelector) currentSelection(rebuilt bool) CoverageSelection {
	selected := make([]int, len(s.selected))
	copy(selected, s.selected)
	return CoverageSelection{
		Selected:     selected,
		RasterCost:   s.costUsed,
		CoveredCells: len(s.occupied),
		Rebuilt:      rebuilt,
	}
}

// Selected returns the committed selection in pick order.
func (s *OccluderCoverageSelector) Selected() []int {
	out := make([]int, len(s.selected))
	copy(out, s.selected)
	return out
}

// Occupied returns the committed occupied cells in ascending order.
func (s *OccluderCoverageSelector) Occupied() []int {
	out := make([]int, 0, len(s.occupied))
	for cell := range s.occupied {
		out = append(out, cell)
	}
	sort.Ints(out)
	return out
}

// IsSelected reports whether one occluder is in the committed selection.
func (s *OccluderCoverageSelector) IsSelected(id int) bool {
	for _, picked := range s.selected {
		if picked == id {
			return true
		}
	}
	return false
}

// Stats reports candidates, selection, mask and rebuild counters.
func (s *OccluderCoverageSelector) Stats() CoverageStats {
	return CoverageStats{
		Candidates:     len(s.candidates),
		Selected:       len(s.selected),
		OccupiedCells:  len(s.occupied),
		RasterCostUsed: s.costUsed,
		Skipped:        s.skipped,
		Rebuilds:       s.rebuilds,
	}
}

const occluderSnapshotFormat = "occluder-coverage-selector-v1"

type occluderSnapshot struct {
	Format        string                  `json:"format"`
	Config        CoverageConfig          `json:"config"`
	Candidates    []occluderCandidateSnap `json:"candidates"`
	Occupied      []int                   `json:"occupied"`
	Selected      []int                   `json:"selected"`
	CostUsed      int                     `json:"cost_used"`
	Projection    float64                 `json:"projection"`
	HasProjection bool                    `json:"has_projection"`
	Committed     bool                    `json:"committed"`
	Rebuilds      int                     `json:"rebuilds"`
	Skipped       int                     `json:"skipped"`
}

type occluderCandidateSnap struct {
	ID    int   `json:"id"`
	Cells []int `json:"cells"`
	Cost  int   `json:"cost"`
}

// Snapshot exports candidates, mask, selection and the projection signature.
func (s *OccluderCoverageSelector) Snapshot() ([]byte, error) {
	if !s.cfg.valid() {
		return nil, ErrInvalidConfig
	}
	snap := occluderSnapshot{
		Format:        occluderSnapshotFormat,
		Config:        s.cfg,
		Candidates:    make([]occluderCandidateSnap, 0, len(s.candidates)),
		Occupied:      s.Occupied(),
		Selected:      s.Selected(),
		CostUsed:      s.costUsed,
		Projection:    s.projection,
		HasProjection: s.hasProjection,
		Committed:     s.committed,
		Rebuilds:      s.rebuilds,
		Skipped:       s.skipped,
	}
	ids := make([]int, 0, len(s.candidates))
	for id := range s.candidates {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	for _, id := range ids {
		candidate := s.candidates[id]
		cells := make([]int, len(candidate.cells))
		copy(cells, candidate.cells)
		snap.Candidates = append(snap.Candidates, occluderCandidateSnap{
			ID:    id,
			Cells: cells,
			Cost:  candidate.cost,
		})
	}
	return json.Marshal(snap)
}

// Restore replaces the whole selector state from a snapshot.
func (s *OccluderCoverageSelector) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap occluderSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if snap.Format != occluderSnapshotFormat {
		return ErrBadSnapshot
	}
	if !snap.Config.valid() {
		return ErrBadSnapshot
	}
	gridSize := snap.Config.GridWidth * snap.Config.GridHeight
	candidates := make(map[int]*occluder, len(snap.Candidates))
	for _, entry := range snap.Candidates {
		if entry.ID <= 0 || entry.Cost <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := candidates[entry.ID]; exists {
			return ErrBadSnapshot
		}
		clean, err := normalizeCells(entry.Cells, gridSize)
		if err != nil {
			return ErrBadSnapshot
		}
		candidates[entry.ID] = &occluder{id: entry.ID, cells: clean, cost: entry.Cost}
	}

	selected := make([]int, 0, len(snap.Selected))
	selectedSet := make(map[int]bool, len(snap.Selected))
	for _, id := range snap.Selected {
		if _, ok := candidates[id]; !ok || selectedSet[id] {
			return ErrBadSnapshot
		}
		selectedSet[id] = true
		selected = append(selected, id)
	}

	occupied := make(map[int]bool, len(snap.Occupied))
	for _, cell := range snap.Occupied {
		if cell < 0 || cell >= gridSize || occupied[cell] {
			return ErrBadSnapshot
		}
		occupied[cell] = true
	}
	for _, id := range selected {
		for _, cell := range candidates[id].cells {
			if !occupied[cell] {
				return ErrBadSnapshot
			}
		}
	}

	costUsed := 0
	for _, id := range selected {
		costUsed += candidates[id].cost
	}
	if snap.CostUsed != costUsed || costUsed > snap.Config.MaxRasterCost ||
		len(selected) > snap.Config.MaxSelected {
		return ErrBadSnapshot
	}
	if snap.Rebuilds < 0 || snap.Skipped < 0 {
		return ErrBadSnapshot
	}

	s.cfg = snap.Config
	s.candidates = candidates
	s.occupied = occupied
	s.selected = selected
	s.costUsed = costUsed
	s.projection = snap.Projection
	s.hasProjection = snap.HasProjection
	s.committed = snap.Committed
	s.rebuilds = snap.Rebuilds
	s.skipped = snap.Skipped
	s.rebuildPending = false
	s.structureDirty = false
	return nil
}
