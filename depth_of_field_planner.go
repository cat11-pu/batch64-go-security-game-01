package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while planning the depth of field post process.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrInvalidConfig     = errors.New("invalid depth of field config")
	ErrPixelOutOfRange   = errors.New("pixel out of range")
	ErrInvalidDepth      = errors.New("invalid depth value")
	ErrDepthMissing      = errors.New("depth missing")
	ErrDepthNotConverted = errors.New("depth not converted")
	ErrPendingDepths     = errors.New("pending depths remain")
	ErrTileNotBuilt      = errors.New("tile plans not built")
	ErrTileOutOfRange    = errors.New("tile out of range")
	ErrBadSnapshot       = errors.New("malformed depth of field snapshot")
)

// DepthOfFieldConfig carries the focus parameters, per-side radius limits,
// tile geometry, budgets and the radius interval table.
type DepthOfFieldConfig struct {
	FocusDistance     float64
	FocusTolerance    float64
	Aperture          float64
	NearMaxRadius     float64
	FarMaxRadius      float64
	TileWidth         int
	TileHeight        int
	MaxPixelsPerFrame int
	MaxTapsPerTile    int
	RadiusBreaks      []float64
	TapCounts         []int
}

// PixelCoC is the signed circle of confusion of one pixel.
type PixelCoC struct {
	X        int
	Y        int
	Depth    float64
	Radius   float64
	Clipped  bool
	ClipSide string
}

// TilePlan is the aggregate radius of one screen tile and the kernel selected
// for it.
type TilePlan struct {
	TileX     int
	TileY     int
	MaxRadius float64
	Taps      int
	Fallback  bool
	Pixels    int
}

// DoFStats reports the frame progress of the planner.
type DoFStats struct {
	FrameID         int
	PixelsSet       int
	PixelsConverted int
	PendingDepths   int
	Tiles           int
	FallbackTiles   int
	MaxTaps         int
	BudgetExhausted bool
}

// DepthOfFieldPlanner converts pixel depths into signed circle of confusion
// radii, aggregates them per tile and selects the blur kernel taps.
type DepthOfFieldPlanner struct {
	cfg DepthOfFieldConfig
}

// NewDepthOfFieldPlanner builds an idle planner with the given configuration.
func NewDepthOfFieldPlanner(cfg DepthOfFieldConfig) *DepthOfFieldPlanner {
	return &DepthOfFieldPlanner{cfg: cfg}
}

// Config returns the configuration the planner was built with.
func (p *DepthOfFieldPlanner) Config() DepthOfFieldConfig {
	return p.cfg
}

// BeginFrame validates the configuration and starts a frame of the given size.
func (p *DepthOfFieldPlanner) BeginFrame(frameID, width, height int) error {
	return errNotImplemented
}

// SetDepth records one pixel depth for the current frame.
func (p *DepthOfFieldPlanner) SetDepth(x, y int, depth float64) error {
	return errNotImplemented
}

// RadiusAt returns the converted circle of confusion of one pixel.
func (p *DepthOfFieldPlanner) RadiusAt(x, y int) (PixelCoC, error) {
	return PixelCoC{}, errNotImplemented
}

// ConvertPending converts pending pixel depths while the frame budget lasts.
func (p *DepthOfFieldPlanner) ConvertPending() (int, error) {
	return 0, errNotImplemented
}

// BuildTilePlans aggregates converted radii into tile plans.
func (p *DepthOfFieldPlanner) BuildTilePlans() ([]TilePlan, error) {
	return nil, errNotImplemented
}

// TilePlanAt returns one built tile plan.
func (p *DepthOfFieldPlanner) TilePlanAt(tileX, tileY int) (TilePlan, error) {
	return TilePlan{}, errNotImplemented
}

// PendingDepthCount reports how many recorded depths are not converted yet.
func (p *DepthOfFieldPlanner) PendingDepthCount() int {
	return 0
}

// FrameID returns the current frame number.
func (p *DepthOfFieldPlanner) FrameID() int {
	return 0
}

// Stats reports frame progress and budget consumption.
func (p *DepthOfFieldPlanner) Stats() DoFStats {
	return DoFStats{}
}

// Snapshot exports depths, converted radii, tile plans and budget counters.
func (p *DepthOfFieldPlanner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole planner state from a snapshot.
func (p *DepthOfFieldPlanner) Restore(data []byte) error {
	return errNotImplemented
}
