package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sync"
)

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

// ClipSide records which radius limit clipped a pixel.
const (
	ClipSideNear = "near"
	ClipSideFar  = "far"
)

const (
	snapshotMagic   = "gsb/batch64-go-game-render-06/depth-of-field"
	snapshotVersion = 1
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

// PixelCoC is the signed circle of confusion of one pixel. The sign is
// negative for pixels closer than the focus band and positive for pixels
// farther than it.
type PixelCoC struct {
	X        int
	Y        int
	Depth    float64
	Radius   float64
	Clipped  bool
	ClipSide string
}

// TilePlan is the aggregate radius of one screen tile and the kernel selected
// for it. A fallback tile exceeds the per-tile tap budget and must not be
// written into this frame's blur result.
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

// dofSnapshot is the versioned, JSON encoded state exchanged by Snapshot and
// Restore. It carries the frame geometry, the depth buffer, the converted
// circles of confusion, the row-major conversion cursor, the materialized
// tile plans and the budget counters so a restored planner resumes exactly
// where the snapshot left off.
type dofSnapshot struct {
	Magic           string             `json:"magic"`
	Version         int                `json:"version"`
	FrameID         int                `json:"frame_id"`
	Width           int                `json:"width"`
	Height          int                `json:"height"`
	Config          DepthOfFieldConfig `json:"config"`
	Depths          map[int]float64    `json:"depths"`
	CoCs            map[int]PixelCoC   `json:"cocs"`
	Cursor          int                `json:"cursor"`
	BudgetExhausted bool               `json:"budget_exhausted"`
	Built           bool               `json:"built"`
	Plans           []TilePlan         `json:"plans"`
	TileCursor      int                `json:"tile_cursor"`
	FallbackTiles   int                `json:"fallback_tiles"`
	CurrentInterval int                `json:"current_interval"`
	MaxTaps         int                `json:"max_taps"`
}

// DepthOfFieldPlanner converts pixel depths into signed circle of confusion
// radii, aggregates them per tile and selects the blur kernel taps.
type DepthOfFieldPlanner struct {
	cfg DepthOfFieldConfig

	mu sync.Mutex

	frameID int
	width   int
	height  int

	// depths maps a row-major linear pixel index (y*width+x) to its depth.
	depths map[int]float64
	// cocs maps the same linear index to the converted pixel radius.
	cocs map[int]PixelCoC

	// cursor is the next row-major linear index to scan during conversion.
	cursor int

	// budgetExhausted is sticky for the current frame once a conversion slice
	// has consumed the per-call pixel budget.
	budgetExhausted bool

	built           bool
	plans           []TilePlan
	tileCursor      int
	fallbackTiles   int
	currentInterval int
	maxTaps         int
}

// NewDepthOfFieldPlanner builds an idle planner with the given configuration.
func NewDepthOfFieldPlanner(cfg DepthOfFieldConfig) *DepthOfFieldPlanner {
	return &DepthOfFieldPlanner{
		cfg:    cloneConfig(cfg),
		depths: make(map[int]float64),
		cocs:   make(map[int]PixelCoC),
	}
}

// Config returns the configuration the planner was built with. The interval
// slices are copied so callers cannot mutate the planner's configuration.
func (p *DepthOfFieldPlanner) Config() DepthOfFieldConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return cloneConfig(p.cfg)
}

func cloneConfig(cfg DepthOfFieldConfig) DepthOfFieldConfig {
	cfg.RadiusBreaks = append([]float64(nil), cfg.RadiusBreaks...)
	cfg.TapCounts = append([]int(nil), cfg.TapCounts...)
	return cfg
}

func finitePositive(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value > 0
}

// validateConfig checks every configuration item required to open a frame.
func validateConfig(cfg DepthOfFieldConfig) error {
	if !finitePositive(cfg.FocusDistance) {
		return fmt.Errorf("%w: FocusDistance must be finite and positive", ErrInvalidConfig)
	}
	if math.IsNaN(cfg.FocusTolerance) || math.IsInf(cfg.FocusTolerance, 0) || cfg.FocusTolerance < 0 {
		return fmt.Errorf("%w: FocusTolerance must be finite and non-negative", ErrInvalidConfig)
	}
	if !finitePositive(cfg.Aperture) {
		return fmt.Errorf("%w: Aperture must be finite and positive", ErrInvalidConfig)
	}
	if !finitePositive(cfg.NearMaxRadius) {
		return fmt.Errorf("%w: NearMaxRadius must be finite and positive", ErrInvalidConfig)
	}
	if !finitePositive(cfg.FarMaxRadius) {
		return fmt.Errorf("%w: FarMaxRadius must be finite and positive", ErrInvalidConfig)
	}
	if cfg.TileWidth <= 0 || cfg.TileHeight <= 0 {
		return fmt.Errorf("%w: tile dimensions must be positive", ErrInvalidConfig)
	}
	if cfg.MaxPixelsPerFrame <= 0 {
		return fmt.Errorf("%w: MaxPixelsPerFrame must be positive", ErrInvalidConfig)
	}
	if cfg.MaxTapsPerTile <= 0 {
		return fmt.Errorf("%w: MaxTapsPerTile must be positive", ErrInvalidConfig)
	}
	if len(cfg.TapCounts) != len(cfg.RadiusBreaks)+1 {
		return fmt.Errorf("%w: TapCounts length %d must equal RadiusBreaks length %d plus one",
			ErrInvalidConfig, len(cfg.TapCounts), len(cfg.RadiusBreaks))
	}
	for i, breakRadius := range cfg.RadiusBreaks {
		if !finitePositive(breakRadius) {
			return fmt.Errorf("%w: RadiusBreaks[%d] must be finite and positive", ErrInvalidConfig, i)
		}
		if i > 0 && breakRadius <= cfg.RadiusBreaks[i-1] {
			return fmt.Errorf("%w: RadiusBreaks must be strictly increasing", ErrInvalidConfig)
		}
	}
	for i, taps := range cfg.TapCounts {
		if taps <= 0 {
			return fmt.Errorf("%w: TapCounts[%d] must be positive", ErrInvalidConfig, i)
		}
	}
	return nil
}

// BeginFrame validates the configuration and frame geometry and starts a new
// frame. Validation happens before any state is replaced, so a rejected frame
// leaves the previous frame state intact.
func (p *DepthOfFieldPlanner) BeginFrame(frameID, width, height int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if err := validateConfig(p.cfg); err != nil {
		return err
	}
	if width <= 0 || height <= 0 {
		return fmt.Errorf("%w: frame dimensions must be positive, got %dx%d", ErrInvalidRequest, width, height)
	}

	p.frameID = frameID
	p.width = width
	p.height = height
	p.depths = make(map[int]float64)
	p.cocs = make(map[int]PixelCoC)
	p.cursor = 0
	p.budgetExhausted = false
	p.built = false
	p.plans = nil
	p.tileCursor = 0
	p.fallbackTiles = 0
	p.currentInterval = 0
	p.maxTaps = 0
	return nil
}

// SetDepth records one pixel depth for the current frame. Coordinates and
// depth are validated before any state change.
func (p *DepthOfFieldPlanner) SetDepth(x, y int, depth float64) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.width <= 0 || p.height <= 0 {
		return fmt.Errorf("%w: no active frame", ErrInvalidRequest)
	}
	if x < 0 || x >= p.width || y < 0 || y >= p.height {
		return fmt.Errorf("%w: pixel (%d,%d) outside frame %dx%d",
			ErrPixelOutOfRange, x, y, p.width, p.height)
	}
	if math.IsNaN(depth) || math.IsInf(depth, 0) || depth <= 0 {
		return fmt.Errorf("%w: depth must be finite and positive, got %v", ErrInvalidDepth, depth)
	}

	if p.depths == nil {
		p.depths = make(map[int]float64)
	}
	p.depths[y*p.width+x] = depth
	return nil
}

// convertPixelCoC is the pure, order-independent radius conversion for one
// pixel. Inside the inclusive focus tolerance band the radius is exactly zero
// and no clip marker is set. Outside the band the signed radius follows
// Aperture*(depth-FocusDistance)/FocusDistance: negative on the near side and
// positive on the far side, each clamped to its own limit.
func convertPixelCoC(cfg DepthOfFieldConfig, x, y int, depth float64) PixelCoC {
	coc := PixelCoC{X: x, Y: y, Depth: depth}

	delta := depth - cfg.FocusDistance
	if math.Abs(delta) <= cfg.FocusTolerance {
		return coc
	}

	radius := cfg.Aperture * delta / cfg.FocusDistance
	if radius < 0 {
		if -radius > cfg.NearMaxRadius {
			coc.Radius = -cfg.NearMaxRadius
			coc.Clipped = true
			coc.ClipSide = ClipSideNear
		} else {
			coc.Radius = radius
		}
		return coc
	}

	if radius > cfg.FarMaxRadius {
		coc.Radius = cfg.FarMaxRadius
		coc.Clipped = true
		coc.ClipSide = ClipSideFar
	} else {
		coc.Radius = radius
	}
	return coc
}

// ConvertPending converts pending depths in row-major order until the per-call
// pixel budget is consumed or every recorded depth is converted. It returns
// the number of pixels converted by this call; the cursor and converted radii
// persist across calls and snapshots.
func (p *DepthOfFieldPlanner) ConvertPending() (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.width <= 0 || p.height <= 0 {
		return 0, fmt.Errorf("%w: no active frame", ErrInvalidRequest)
	}

	budget := p.cfg.MaxPixelsPerFrame
	converted := 0
	totalPixels := p.width * p.height

	for p.cursor < totalPixels && converted < budget {
		index := p.cursor
		p.cursor = index + 1

		depth, set := p.depths[index]
		if !set {
			continue
		}
		if _, already := p.cocs[index]; already {
			continue
		}

		x := index % p.width
		y := index / p.width
		p.cocs[index] = convertPixelCoC(p.cfg, x, y, depth)
		converted++
	}

	if converted >= budget {
		p.budgetExhausted = true
	}
	return converted, nil
}

// RadiusAt returns the converted circle of confusion of one pixel. A pixel
// without a recorded depth reports ErrDepthMissing; a recorded but not yet
// converted pixel reports ErrDepthNotConverted.
func (p *DepthOfFieldPlanner) RadiusAt(x, y int) (PixelCoC, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.width <= 0 || p.height <= 0 || x < 0 || x >= p.width || y < 0 || y >= p.height {
		return PixelCoC{}, fmt.Errorf("%w: pixel (%d,%d) outside frame", ErrPixelOutOfRange, x, y)
	}

	index := y*p.width + x
	if _, ok := p.depths[index]; !ok {
		return PixelCoC{}, fmt.Errorf("%w: (%d,%d)", ErrDepthMissing, x, y)
	}
	coc, ok := p.cocs[index]
	if !ok {
		return PixelCoC{}, fmt.Errorf("%w: (%d,%d)", ErrDepthNotConverted, x, y)
	}
	return coc, nil
}

// PendingDepthCount reports how many recorded depths are not converted yet.
func (p *DepthOfFieldPlanner) PendingDepthCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.depths) - len(p.cocs)
}

// FrameID returns the current frame number.
func (p *DepthOfFieldPlanner) FrameID() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.frameID
}

// intervalIndex maps a non-negative maximum radius to the radius interval:
// interval i ends at RadiusBreaks[i] and radius exactly on a break belongs to
// the smaller-radius interval. Thus the index is the number of breaks that
// are strictly smaller than the radius.
func intervalIndex(breaks []float64, radius float64) int {
	index := 0
	for index < len(breaks) && radius > breaks[index] {
		index++
	}
	return index
}

func tileGridDimensions(width, height, tileWidth, tileHeight int) (cols, rows int) {
	cols = (width + tileWidth - 1) / tileWidth
	rows = (height + tileHeight - 1) / tileHeight
	return cols, rows
}

// BuildTilePlans aggregates converted radii into one plan per tile in
// row-major tile order. It fails while any recorded depth is still pending.
func (p *DepthOfFieldPlanner) BuildTilePlans() ([]TilePlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.width <= 0 || p.height <= 0 {
		return nil, fmt.Errorf("%w: no active frame", ErrInvalidRequest)
	}
	if pending := len(p.depths) - len(p.cocs); pending > 0 {
		return nil, fmt.Errorf("%w: %d depth pixel(s) not converted", ErrPendingDepths, pending)
	}

	cols, rows := tileGridDimensions(p.width, p.height, p.cfg.TileWidth, p.cfg.TileHeight)
	tileCount := cols * rows

	type tileAccumulator struct {
		maxAbsRadius float64
		pixels       int
	}
	accumulators := make([]tileAccumulator, tileCount)

	for index, coc := range p.cocs {
		tileX := (index % p.width) / p.cfg.TileWidth
		tileY := (index / p.width) / p.cfg.TileHeight
		tileIndex := tileY*cols + tileX
		if absRadius := math.Abs(coc.Radius); absRadius > accumulators[tileIndex].maxAbsRadius {
			accumulators[tileIndex].maxAbsRadius = absRadius
		}
		accumulators[tileIndex].pixels++
	}

	plans := make([]TilePlan, 0, tileCount)
	fallbackTiles := 0
	maxTaps := 0
	lastInterval := 0

	for tileY := 0; tileY < rows; tileY++ {
		for tileX := 0; tileX < cols; tileX++ {
			tileIndex := tileY*cols + tileX
			acc := accumulators[tileIndex]

			interval := intervalIndex(p.cfg.RadiusBreaks, acc.maxAbsRadius)
			taps := p.cfg.TapCounts[interval]
			fallback := false
			if taps > p.cfg.MaxTapsPerTile {
				fallback = true
				fallbackTiles++
				if interval > 0 {
					taps = p.cfg.TapCounts[interval-1]
				}
			}
			if taps > maxTaps {
				maxTaps = taps
			}
			lastInterval = interval

			plans = append(plans, TilePlan{
				TileX:     tileX,
				TileY:     tileY,
				MaxRadius: acc.maxAbsRadius,
				Taps:      taps,
				Fallback:  fallback,
				Pixels:    acc.pixels,
			})
		}
	}

	p.plans = plans
	p.built = true
	p.tileCursor = len(plans)
	p.fallbackTiles = fallbackTiles
	p.maxTaps = maxTaps
	p.currentInterval = lastInterval

	result := make([]TilePlan, len(plans))
	copy(result, plans)
	return result, nil
}

// TilePlanAt returns one built tile plan. Plans must have been built and the
// tile coordinates must lie inside the tile grid.
func (p *DepthOfFieldPlanner) TilePlanAt(tileX, tileY int) (TilePlan, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.built || len(p.plans) == 0 {
		return TilePlan{}, ErrTileNotBuilt
	}

	cols, rows := tileGridDimensions(p.width, p.height, p.cfg.TileWidth, p.cfg.TileHeight)
	if tileX < 0 || tileY < 0 || tileX >= cols || tileY >= rows {
		return TilePlan{}, fmt.Errorf("%w: tile (%d,%d) outside %dx%d grid",
			ErrTileOutOfRange, tileX, tileY, cols, rows)
	}
	return p.plans[tileY*cols+tileX], nil
}

// Stats reports frame progress and budget consumption.
func (p *DepthOfFieldPlanner) Stats() DoFStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	tiles := 0
	if p.built {
		tiles = len(p.plans)
	}
	return DoFStats{
		FrameID:         p.frameID,
		PixelsSet:       len(p.depths),
		PixelsConverted: len(p.cocs),
		PendingDepths:   len(p.depths) - len(p.cocs),
		Tiles:           tiles,
		FallbackTiles:   p.fallbackTiles,
		MaxTaps:         p.maxTaps,
		BudgetExhausted: p.budgetExhausted,
	}
}

// Snapshot exports the frame number, geometry, depth buffer, converted radii,
// pending conversion cursor, tile plans and budget counters as a versioned
// JSON payload.
func (p *DepthOfFieldPlanner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	snapshot := dofSnapshot{
		Magic:           snapshotMagic,
		Version:         snapshotVersion,
		FrameID:         p.frameID,
		Width:           p.width,
		Height:          p.height,
		Config:          cloneConfig(p.cfg),
		Depths:          make(map[int]float64, len(p.depths)),
		CoCs:            make(map[int]PixelCoC, len(p.cocs)),
		Cursor:          p.cursor,
		BudgetExhausted: p.budgetExhausted,
		Built:           p.built,
		Plans:           append([]TilePlan(nil), p.plans...),
		TileCursor:      p.tileCursor,
		FallbackTiles:   p.fallbackTiles,
		CurrentInterval: p.currentInterval,
		MaxTaps:         p.maxTaps,
	}
	for index, depth := range p.depths {
		snapshot.Depths[index] = depth
	}
	for index, coc := range p.cocs {
		snapshot.CoCs[index] = coc
	}

	data, err := json.Marshal(snapshot)
	if err != nil {
		return nil, fmt.Errorf("%w: encode snapshot: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

func badSnapshot(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrBadSnapshot, fmt.Sprintf(format, args...))
}

// validateSnapshot decodes the structural and cross-field consistency of a
// decoded payload without touching the receiver.
func validateSnapshot(snapshot *dofSnapshot) error {
	if err := validateConfig(snapshot.Config); err != nil {
		return badSnapshot("invalid embedded config: %v", err)
	}
	if snapshot.Width <= 0 || snapshot.Height <= 0 {
		return badSnapshot("invalid frame dimensions %dx%d", snapshot.Width, snapshot.Height)
	}

	totalPixels := snapshot.Width * snapshot.Height
	if snapshot.Cursor < 0 || snapshot.Cursor > totalPixels {
		return badSnapshot("conversion cursor %d out of range", snapshot.Cursor)
	}

	if snapshot.Depths == nil {
		snapshot.Depths = make(map[int]float64)
	}
	if snapshot.CoCs == nil {
		snapshot.CoCs = make(map[int]PixelCoC)
	}

	for index, depth := range snapshot.Depths {
		if index < 0 || index >= totalPixels {
			return badSnapshot("depth index %d out of range", index)
		}
		if math.IsNaN(depth) || math.IsInf(depth, 0) || depth <= 0 {
			return badSnapshot("invalid depth at index %d", index)
		}
	}

	for index, coc := range snapshot.CoCs {
		if index < 0 || index >= totalPixels {
			return badSnapshot("radius index %d out of range", index)
		}
		if _, ok := snapshot.Depths[index]; !ok {
			return badSnapshot("radius at index %d has no depth", index)
		}
		if coc.X != index%snapshot.Width || coc.Y != index/snapshot.Width {
			return badSnapshot("radius coordinates do not match index %d", index)
		}
	}

	cols, rows := tileGridDimensions(snapshot.Width, snapshot.Height,
		snapshot.Config.TileWidth, snapshot.Config.TileHeight)
	tileCount := cols * rows
	if snapshot.Built {
		if len(snapshot.Plans) != tileCount {
			return badSnapshot("tile plan count %d want %d", len(snapshot.Plans), tileCount)
		}
		for i, plan := range snapshot.Plans {
			if plan.TileX != i%cols || plan.TileY != i/cols {
				return badSnapshot("tile plan %d has coordinates (%d,%d)", i, plan.TileX, plan.TileY)
			}
		}
	} else if len(snapshot.Plans) != 0 {
		return badSnapshot("tile plans present but build flag is unset")
	}

	if snapshot.TileCursor < 0 || snapshot.TileCursor > len(snapshot.Plans) {
		return badSnapshot("tile cursor %d out of range", snapshot.TileCursor)
	}
	if snapshot.FallbackTiles < 0 || snapshot.FallbackTiles > len(snapshot.Plans) {
		return badSnapshot("fallback tile count %d inconsistent", snapshot.FallbackTiles)
	}
	return nil
}

// Restore replaces the whole planner state from a snapshot. Empty or
// unrecognizable/inconsistent payloads are rejected with ErrBadSnapshot and
// the current state is left completely untouched because decoding and
// validation finish before the receiver is swapped.
func (p *DepthOfFieldPlanner) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(data) == 0 {
		return fmt.Errorf("%w: empty payload", ErrBadSnapshot)
	}

	var snapshot dofSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: decode snapshot: %v", ErrBadSnapshot, err)
	}
	if snapshot.Magic != snapshotMagic || snapshot.Version != snapshotVersion {
		return fmt.Errorf("%w: unrecognized snapshot header", ErrBadSnapshot)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return err
	}

	p.cfg = snapshot.Config
	p.frameID = snapshot.FrameID
	p.width = snapshot.Width
	p.height = snapshot.Height
	p.depths = snapshot.Depths
	p.cocs = snapshot.CoCs
	p.cursor = snapshot.Cursor
	p.budgetExhausted = snapshot.BudgetExhausted
	p.built = snapshot.Built
	p.plans = snapshot.Plans
	p.tileCursor = snapshot.TileCursor
	p.fallbackTiles = snapshot.FallbackTiles
	p.currentInterval = snapshot.CurrentInterval
	p.maxTaps = snapshot.MaxTaps
	return nil
}
