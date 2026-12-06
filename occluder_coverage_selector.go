package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	cfg CoverageConfig
}

// NewOccluderCoverageSelector builds an empty selector with the given limits.
func NewOccluderCoverageSelector(cfg CoverageConfig) *OccluderCoverageSelector {
	return &OccluderCoverageSelector{cfg: cfg}
}

// Config returns the configuration the selector was built with.
func (s *OccluderCoverageSelector) Config() CoverageConfig {
	return s.cfg
}

// SetProjection records the camera projection signature and reports whether the
// change forces a rebuild of the occupied mask and the selection.
func (s *OccluderCoverageSelector) SetProjection(signature float64) (bool, error) {
	return false, errNotImplemented
}

// RegisterOccluder adds one candidate with its covered cells and raster cost.
func (s *OccluderCoverageSelector) RegisterOccluder(id int, cells []int, cost int) error {
	return errNotImplemented
}

// MoveOccluder replaces the covered cells of one registered candidate.
func (s *OccluderCoverageSelector) MoveOccluder(id int, cells []int) error {
	return errNotImplemented
}

// RemoveOccluder drops one registered candidate.
func (s *OccluderCoverageSelector) RemoveOccluder(id int) error {
	return errNotImplemented
}

// Select greedily picks the candidates of the current frame.
func (s *OccluderCoverageSelector) Select() (CoverageSelection, error) {
	return CoverageSelection{}, errNotImplemented
}

// Selected returns the committed selection in pick order.
func (s *OccluderCoverageSelector) Selected() []int {
	return nil
}

// Occupied returns the committed occupied cells in ascending order.
func (s *OccluderCoverageSelector) Occupied() []int {
	return nil
}

// IsSelected reports whether one occluder is in the committed selection.
func (s *OccluderCoverageSelector) IsSelected(id int) bool {
	return false
}

// Stats reports candidates, selection, mask and rebuild counters.
func (s *OccluderCoverageSelector) Stats() CoverageStats {
	return CoverageStats{}
}

// Snapshot exports candidates, mask, selection and the projection signature.
func (s *OccluderCoverageSelector) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole selector state from a snapshot.
func (s *OccluderCoverageSelector) Restore(data []byte) error {
	return errNotImplemented
}
