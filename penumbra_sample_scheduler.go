package task

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

// Errors reported while setting the shadow map, registering receivers and
// scheduling penumbra samples.
var (
	ErrInvalidShadowMap = errors.New("invalid shadow map")
	ErrNoShadowMap      = errors.New("shadow map not set")
	ErrOutOfBounds      = errors.New("receiver outside the shadow map")
	ErrInvalidInput     = errors.New("invalid input")
	ErrReceiverNotFound = errors.New("receiver not found")
	ErrBadSnapshot      = errors.New("malformed scheduler snapshot")
)

// PenumbraConfig carries the search radius, the sample bands and the per
// frame and per pixel budgets.
type PenumbraConfig struct {
	SearchRadius         int
	MaxReceiversPerFrame int
	MaxSamplesPerPixel   int
	MinSamples           int
	MaxSamples           int
	LightSize            float64
	BandWidth            float64
}

// Receiver is one shadow receiving surface point.
type Receiver struct {
	ID    int
	X     int
	Y     int
	Depth float64
}

// PenumbraResult is the scheduled penumbra result of one receiver.
type PenumbraResult struct {
	ReceiverID           int
	Occluders            int
	AverageOccluderDepth float64
	PenumbraWidth        float64
	SampleCount          int
	LitFraction          float64
	Rotation             float64
	Updated              bool
}

// PenumbraStats reports the shadow map generation, receiver counts and
// sampling counters.
type PenumbraStats struct {
	MapGeneration  int
	MapWidth       int
	MapHeight      int
	Receivers      int
	Processed      int
	FrameProcessed int
	Skipped        int
	Samples        int
}

const (
	snapshotMagic   = "gsb/batch64-go-game-render-05/penumbra-scheduler"
	snapshotVersion = 1

	// bandEpsilon keeps widths that land exactly on a BandWidth boundary
	// from being pushed one band low by floating point rounding.
	bandEpsilon = 1e-12

	twoPi = 2.0 * math.Pi
)

// snapshotDTO is the JSON encoded, versioned state of a scheduler.
type snapshotDTO struct {
	Magic          string           `json:"magic"`
	Version        int              `json:"version"`
	Config         PenumbraConfig   `json:"config"`
	MapWidth       int              `json:"map_width"`
	MapHeight      int              `json:"map_height"`
	Generation     int              `json:"generation"`
	Depth          []float64        `json:"depth"`
	Receivers      []Receiver       `json:"receivers"`
	Results        []PenumbraResult `json:"results"`
	HasResult      []bool           `json:"has_result"`
	Cursor         int              `json:"cursor"`
	FrameProcessed int              `json:"frame_processed"`
	Skipped        int              `json:"skipped"`
	ProcessedTotal int              `json:"processed_total"`
	SamplesTotal   int              `json:"samples_total"`
}

// PenumbraSampleScheduler owns the shadow map, the receiver table, the frame
// cursor and the last result of every receiver.
type PenumbraSampleScheduler struct {
	mu sync.RWMutex

	cfg PenumbraConfig

	mapWidth  int
	mapHeight int
	depth     []float64

	generation int

	receivers []Receiver
	results   []PenumbraResult
	hasResult []bool

	cursor         int
	frameProcessed int
	skipped        int

	processedTotal int
	samplesTotal   int
}

// NewPenumbraSampleScheduler builds an empty scheduler with the given budgets.
func NewPenumbraSampleScheduler(cfg PenumbraConfig) *PenumbraSampleScheduler {
	return &PenumbraSampleScheduler{cfg: cfg}
}

// Config returns the configuration the scheduler was built with.
func (s *PenumbraSampleScheduler) Config() PenumbraConfig {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// Generation returns the current shadow map generation.
func (s *PenumbraSampleScheduler) Generation() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.generation
}

// SetShadowMap validates and replaces the whole shadow map and increments its
// generation. A rejected call leaves the previous map untouched.
func (s *PenumbraSampleScheduler) SetShadowMap(width, height int, depth []float64) error {
	if width <= 0 || height <= 0 {
		return ErrInvalidShadowMap
	}
	if len(depth) != width*height {
		return ErrInvalidShadowMap
	}
	table := make([]float64, len(depth))
	for i, d := range depth {
		if math.IsNaN(d) || d <= 0 || d > 1 {
			return ErrInvalidShadowMap
		}
		table[i] = d
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.mapWidth = width
	s.mapHeight = height
	s.depth = table
	s.generation++
	return nil
}

// AddReceiver registers one receiver and returns its identifier. Receiver ids
// are assigned from zero in registration order.
func (s *PenumbraSampleScheduler) AddReceiver(x, y int, depth float64) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.depth == nil || s.mapWidth <= 0 || s.mapHeight <= 0 {
		return 0, ErrNoShadowMap
	}
	if x < 0 || y < 0 || x >= s.mapWidth || y >= s.mapHeight {
		return 0, ErrOutOfBounds
	}
	if math.IsNaN(depth) || depth <= 0 || depth > 1 {
		return 0, ErrInvalidInput
	}

	id := len(s.receivers)
	s.receivers = append(s.receivers, Receiver{ID: id, X: x, Y: y, Depth: depth})
	s.results = append(s.results, PenumbraResult{})
	s.hasResult = append(s.hasResult, false)
	return id, nil
}

// Receiver returns a copy of one registered receiver.
func (s *PenumbraSampleScheduler) Receiver(id int) (Receiver, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if id < 0 || id >= len(s.receivers) {
		return Receiver{}, false
	}
	return s.receivers[id], true
}

// ProcessReceiver schedules the penumbra samples of one receiver without
// moving the frame cursor.
func (s *PenumbraSampleScheduler) ProcessReceiver(id int) (PenumbraResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id < 0 || id >= len(s.receivers) {
		return PenumbraResult{}, ErrReceiverNotFound
	}
	return s.processLocked(id), nil
}

// ProcessFrame processes receivers from the frame cursor up to the per frame
// budget and returns the results that were freshly committed in this call.
// Receivers beyond the budget keep their previous result and are reported
// through Result with Updated set to false once they have one.
func (s *PenumbraSampleScheduler) ProcessFrame() ([]PenumbraResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	total := len(s.receivers)
	if s.cursor < 0 {
		s.cursor = 0
	}
	if s.cursor > total {
		s.cursor = total
	}

	remaining := total - s.cursor
	toProcess := remaining
	if s.cfg.MaxReceiversPerFrame <= 0 {
		toProcess = 0
	} else if toProcess > s.cfg.MaxReceiversPerFrame {
		toProcess = s.cfg.MaxReceiversPerFrame
	}

	frameResults := make([]PenumbraResult, 0, toProcess)
	for offset := 0; offset < toProcess; offset++ {
		id := s.cursor + offset
		frameResults = append(frameResults, s.processLocked(id))
	}

	s.cursor += toProcess
	s.frameProcessed = toProcess
	s.skipped = remaining - toProcess

	// Budget overflow receivers are not refreshed this frame: their committed
	// result stays in place but is flagged as carried over.
	for id := s.cursor; id < total; id++ {
		if s.hasResult[id] {
			s.results[id].Updated = false
		}
	}

	return frameResults, nil
}

// Result returns the last result of one receiver.
func (s *PenumbraSampleScheduler) Result(id int) (PenumbraResult, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if id < 0 || id >= len(s.hasResult) || !s.hasResult[id] {
		return PenumbraResult{}, false
	}
	return s.results[id], true
}

// RotationFor returns the deterministic kernel rotation of one pixel, in the
// half-open range [0, 2*pi). The angle depends only on the pixel coordinates.
func (s *PenumbraSampleScheduler) RotationFor(x, y int) float64 {
	return rotationFor(x, y)
}

// BeginFrame resets the frame cursor and the per frame counters without
// touching the shadow map, the receivers or their last results.
func (s *PenumbraSampleScheduler) BeginFrame() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursor = 0
	s.frameProcessed = 0
	s.skipped = 0
}

// Stats reports map, receiver and sampling counters.
func (s *PenumbraSampleScheduler) Stats() PenumbraStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return PenumbraStats{
		MapGeneration:  s.generation,
		MapWidth:       s.mapWidth,
		MapHeight:      s.mapHeight,
		Receivers:      len(s.receivers),
		Processed:      s.processedTotal,
		FrameProcessed: s.frameProcessed,
		Skipped:        s.skipped,
		Samples:        s.samplesTotal,
	}
}

// Snapshot exports the configuration, shadow map, generation, receivers,
// last results and frame cursor as a versioned byte payload.
func (s *PenumbraSampleScheduler) Snapshot() ([]byte, error) {
	s.mu.RLock()
	dto := snapshotDTO{
		Magic:          snapshotMagic,
		Version:        snapshotVersion,
		Config:         s.cfg,
		MapWidth:       s.mapWidth,
		MapHeight:      s.mapHeight,
		Generation:     s.generation,
		Depth:          append([]float64(nil), s.depth...),
		Receivers:      append([]Receiver(nil), s.receivers...),
		Results:        append([]PenumbraResult(nil), s.results...),
		HasResult:      append([]bool(nil), s.hasResult...),
		Cursor:         s.cursor,
		FrameProcessed: s.frameProcessed,
		Skipped:        s.skipped,
		ProcessedTotal: s.processedTotal,
		SamplesTotal:   s.samplesTotal,
	}
	s.mu.RUnlock()

	return json.Marshal(dto)
}

// Restore replaces the whole scheduler state from a snapshot. A missing or
// corrupt payload returns ErrBadSnapshot and leaves the current state intact.
func (s *PenumbraSampleScheduler) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var dto snapshotDTO
	if err := json.Unmarshal(data, &dto); err != nil {
		return ErrBadSnapshot
	}
	if dto.Magic != snapshotMagic || dto.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&dto); err != nil {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = dto.Config
	s.mapWidth = dto.MapWidth
	s.mapHeight = dto.MapHeight
	s.depth = dto.Depth
	s.generation = dto.Generation
	s.receivers = dto.Receivers
	s.results = dto.Results
	s.hasResult = dto.HasResult
	s.cursor = dto.Cursor
	s.frameProcessed = dto.FrameProcessed
	s.skipped = dto.Skipped
	s.processedTotal = dto.ProcessedTotal
	s.samplesTotal = dto.SamplesTotal
	return nil
}

// Reset clears the map, receivers, results and counters but keeps the
// configuration.
func (s *PenumbraSampleScheduler) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.mapWidth = 0
	s.mapHeight = 0
	s.depth = nil
	s.generation = 0
	s.receivers = nil
	s.results = nil
	s.hasResult = nil
	s.cursor = 0
	s.frameProcessed = 0
	s.skipped = 0
	s.processedTotal = 0
	s.samplesTotal = 0
	return nil
}

// processLocked computes and commits one receiver result. The caller holds
// the write lock.
func (s *PenumbraSampleScheduler) processLocked(id int) PenumbraResult {
	receiver := s.receivers[id]
	rotation := rotationFor(receiver.X, receiver.Y)

	occluders, averageDepth := s.searchOccludersLocked(receiver)
	if occluders == 0 {
		// No blocker in the search window: the receiver is fully lit and no
		// sample budget is consumed.
		result := PenumbraResult{
			ReceiverID:           receiver.ID,
			Occluders:            0,
			AverageOccluderDepth: 0,
			PenumbraWidth:        0,
			SampleCount:          0,
			LitFraction:          1,
			Rotation:             rotation,
			Updated:              true,
		}
		s.results[id] = result
		s.hasResult[id] = true
		s.processedTotal++
		return result
	}

	width := penumbraWidth(receiver.Depth, averageDepth, s.cfg.LightSize)
	sampleCount := sampleCountForBand(s.cfg, width)
	litFraction := s.litFractionLocked(receiver, sampleCount, rotation)

	result := PenumbraResult{
		ReceiverID:           receiver.ID,
		Occluders:            occluders,
		AverageOccluderDepth: averageDepth,
		PenumbraWidth:        width,
		SampleCount:          sampleCount,
		LitFraction:          litFraction,
		Rotation:             rotation,
		Updated:              true,
	}
	s.results[id] = result
	s.hasResult[id] = true
	s.processedTotal++
	s.samplesTotal += sampleCount
	return result
}

// searchOccludersLocked walks the Chebyshev square of radius SearchRadius
// around the receiver, excluding the receiver pixel itself, and returns the
// number and average depth of the strictly closer samples.
func (s *PenumbraSampleScheduler) searchOccludersLocked(receiver Receiver) (int, float64) {
	radius := s.cfg.SearchRadius
	if radius < 0 {
		radius = 0
	}

	occluders := 0
	depthSum := 0.0
	for dy := -radius; dy <= radius; dy++ {
		y := receiver.Y + dy
		if y < 0 || y >= s.mapHeight {
			continue
		}
		rowBase := y * s.mapWidth
		for dx := -radius; dx <= radius; dx++ {
			if dx == 0 && dy == 0 {
				continue
			}
			x := receiver.X + dx
			if x < 0 || x >= s.mapWidth {
				continue
			}
			depth := s.depth[rowBase+x]
			if depth < receiver.Depth {
				occluders++
				depthSum += depth
			}
		}
	}

	if occluders == 0 {
		return 0, 0
	}
	return occluders, depthSum / float64(occluders)
}

// litFractionLocked evaluates the rotated sample kernel against the shadow
// map. A sample texel whose depth is not smaller than the receiver depth is
// lit; otherwise it is occluded.
func (s *PenumbraSampleScheduler) litFractionLocked(receiver Receiver, sampleCount int, rotation float64) float64 {
	if sampleCount <= 0 {
		return 0
	}

	radius := s.cfg.SearchRadius
	if radius < 0 {
		radius = 0
	}

	lit := 0
	for i := 0; i < sampleCount; i++ {
		angle := rotation + float64(i)*twoPi/float64(sampleCount)
		offsetX := math.Round(math.Cos(angle) * float64(radius))
		offsetY := math.Round(math.Sin(angle) * float64(radius))

		x := clampInt(receiver.X+int(offsetX), 0, s.mapWidth-1)
		y := clampInt(receiver.Y+int(offsetY), 0, s.mapHeight-1)
		sampleDepth := s.depth[y*s.mapWidth+x]
		if sampleDepth >= receiver.Depth {
			lit++
		}
	}
	return float64(lit) / float64(sampleCount)
}

// penumbraWidth estimates the penumbra width from the receiver/blocker depth
// gap scaled by the light size and the average blocker depth. A zero or
// non-positive gap collapses to a hard edge (width zero, never negative).
func penumbraWidth(receiverDepth, averageOccluderDepth, lightSize float64) float64 {
	if averageOccluderDepth <= 0 {
		return 0
	}
	width := (receiverDepth - averageOccluderDepth) * lightSize / averageOccluderDepth
	if math.IsNaN(width) || width < 0 {
		return 0
	}
	return width
}

// sampleCountForBand starts at MinSamples and moves up one sample interval for
// every BandWidth of penumbra width, clamped to [MinSamples, MaxSamples] and
// the hard MaxSamplesPerPixel budget.
func sampleCountForBand(cfg PenumbraConfig, width float64) int {
	count := cfg.MinSamples
	if cfg.BandWidth > 0 && width > 0 {
		band := int(math.Floor(width/cfg.BandWidth + bandEpsilon))
		if band > 0 {
			count += band
		}
	}
	if count < cfg.MinSamples {
		count = cfg.MinSamples
	}
	if cfg.MaxSamples > 0 && count > cfg.MaxSamples {
		count = cfg.MaxSamples
	}
	if cfg.MaxSamplesPerPixel > 0 && count > cfg.MaxSamplesPerPixel {
		count = cfg.MaxSamplesPerPixel
	}
	return count
}

// rotationFor derives a deterministic, well dispersed angle in [0, 2*pi) from
// the pixel coordinates using a 64 bit finalizer hash.
func rotationFor(x, y int) float64 {
	hash := uint64(x)*0x9e3779b97f4a7c15 + uint64(y)*0xbf58476d1ce4e5b9
	hash ^= hash >> 33
	hash *= 0xff51afd7ed558ccd
	hash ^= hash >> 33
	hash *= 0xc4ceb9fe1a85ec53
	hash ^= hash >> 33
	return float64(hash>>11) / float64(1<<53) * twoPi
}

func clampInt(value, low, high int) int {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func validateSnapshot(dto *snapshotDTO) error {
	if dto.MapWidth < 0 || dto.MapHeight < 0 || dto.Generation < 0 {
		return errors.New("invalid snapshot dimensions")
	}
	if dto.MapWidth == 0 || dto.MapHeight == 0 {
		if len(dto.Depth) != 0 {
			return errors.New("invalid snapshot depth")
		}
	} else {
		if len(dto.Depth) != dto.MapWidth*dto.MapHeight {
			return errors.New("snapshot depth length mismatch")
		}
		for _, d := range dto.Depth {
			if math.IsNaN(d) || d <= 0 || d > 1 {
				return errors.New("invalid snapshot depth value")
			}
		}
	}

	if len(dto.Receivers) != len(dto.Results) || len(dto.Receivers) != len(dto.HasResult) {
		return errors.New("snapshot receiver table mismatch")
	}
	for i, receiver := range dto.Receivers {
		if receiver.ID != i {
			return errors.New("snapshot receiver id mismatch")
		}
		if dto.MapWidth > 0 && dto.MapHeight > 0 {
			if receiver.X < 0 || receiver.Y < 0 || receiver.X >= dto.MapWidth || receiver.Y >= dto.MapHeight {
				return errors.New("snapshot receiver out of bounds")
			}
		}
		if math.IsNaN(receiver.Depth) || receiver.Depth <= 0 || receiver.Depth > 1 {
			return errors.New("invalid snapshot receiver depth")
		}
		if dto.HasResult[i] && dto.Results[i].ReceiverID != i {
			return errors.New("snapshot result id mismatch")
		}
	}

	if dto.Cursor < 0 || dto.Cursor > len(dto.Receivers) {
		return errors.New("snapshot cursor out of range")
	}
	if dto.FrameProcessed < 0 || dto.Skipped < 0 || dto.ProcessedTotal < 0 || dto.SamplesTotal < 0 {
		return errors.New("snapshot counters negative")
	}
	return nil
}
