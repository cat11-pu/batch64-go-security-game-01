package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering lights, rebuilding the prefix table and
// drawing importance samples.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrLightNotFound  = errors.New("light not found")
	ErrRebuildBudget  = errors.New("rebuild light budget exhausted")
	ErrSequence       = errors.New("sample sequence violation")
	ErrBadSnapshot    = errors.New("malformed sampler snapshot")
)

// CdfConfig carries the weight scale, the layer count and the rebuild and per
// frame request budgets.
type CdfConfig struct {
	WeightScale         float64
	Layers              int
	MaxLightsPerRebuild int
	MaxRequestsPerFrame int
}

// CdfEntry is one positive weight light and its inclusive prefix weight.
type CdfEntry struct {
	LightID string
	Weight  int64
	Prefix  int64
}

// CdfSample is one importance sample result. An empty LightID means that no
// light could be drawn.
type CdfSample struct {
	LightID string
	Layer   int
	Seq     int64
	Offset  int64
	Weight  int64
	Prefix  int64
	Total   int64
}

// CdfStats reports the committed table, generation, sequence and rejection
// counters.
type CdfStats struct {
	Lights      int
	TotalWeight int64
	Generation  int
	Issued      int64
	Requests    int64
	Rejected    int64
	Rebuilds    int64
	Dirty       bool
}

type lightState struct {
	power  float64
	weight int64
}

// snapshotLight is the JSON-visible form of lightState.
type snapshotLight struct {
	Power  float64 `json:"power"`
	Weight int64   `json:"weight"`
}

// LightImportanceCdfSampler owns the integer light weights, the prefix table
// and the issued sample sequence.
type LightImportanceCdfSampler struct {
	mu sync.Mutex

	cfg CdfConfig

	// lights holds every registered light, including ones whose rounded
	// weight is zero. The table is only derived from positive weights.
	lights map[string]lightState

	// table is the committed prefix table, sorted by light ID. It is always
	// replaced as a whole, so readers can never observe a half-built table.
	table []CdfEntry
	total int64

	generation int
	issued     int64
	frameCount int64
	requests   int64
	rejected   int64
	rebuilds   int64
	dirty      bool
}

// NewLightImportanceCdfSampler builds an empty sampler with the given budgets.
func NewLightImportanceCdfSampler(cfg CdfConfig) *LightImportanceCdfSampler {
	return &LightImportanceCdfSampler{
		cfg:    cfg,
		lights: map[string]lightState{},
	}
}

// Config returns the configuration the sampler was built with.
func (s *LightImportanceCdfSampler) Config() CdfConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// toWeight converts a finite, non-negative power into a non-negative integer
// weight using the configured scale.
func toWeight(power, scale float64) int64 {
	scaled := power * scale
	if !math.IsInf(scaled, 1) && scaled < float64(math.MaxInt64) {
		return int64(math.Floor(scaled))
	}
	return math.MaxInt64
}

// UpsertLight registers or updates one light power and invalidates the
// committed table when the rounded weight changes.
func (s *LightImportanceCdfSampler) UpsertLight(id string, power float64) error {
	if strings.TrimSpace(id) == "" {
		return ErrInvalidRequest
	}
	if math.IsNaN(power) || math.IsInf(power, 0) || power < 0 {
		return ErrInvalidRequest
	}
	weight := toWeight(power, s.cfg.WeightScale)
	if weight < 0 {
		weight = 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	previous, ok := s.lights[id]
	s.lights[id] = lightState{power: power, weight: weight}
	if !ok || previous.weight != weight {
		s.dirty = true
	}
	return nil
}

// RemoveLight removes one light and invalidates the committed table.
func (s *LightImportanceCdfSampler) RemoveLight(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.lights[id]; !ok {
		return ErrLightNotFound
	}
	delete(s.lights, id)
	s.dirty = true
	return nil
}

// Lights returns the committed prefix entries ordered by light ID.
func (s *LightImportanceCdfSampler) Lights() []CdfEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.table) == 0 {
		return []CdfEntry{}
	}
	out := make([]CdfEntry, len(s.table))
	copy(out, s.table)
	return out
}

// TotalWeight returns the committed total integer weight.
func (s *LightImportanceCdfSampler) TotalWeight() int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.total
}

// Generation returns the number of successful rebuilds.
func (s *LightImportanceCdfSampler) Generation() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.generation
}

// Rebuild builds a fresh prefix table and replaces the committed table as a
// whole.
func (s *LightImportanceCdfSampler) Rebuild() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	ids := make([]string, 0, len(s.lights))
	for id, light := range s.lights {
		if light.weight > 0 {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)

	if s.cfg.MaxLightsPerRebuild > 0 && len(ids) > s.cfg.MaxLightsPerRebuild {
		// Keep the previous table in place but mark it unusable until a
		// later rebuild succeeds.
		s.dirty = true
		return ErrRebuildBudget
	}

	// Build the whole new table in local storage first. Only the final
	// assignment can become visible to a sampling goroutine.
	table := make([]CdfEntry, 0, len(ids))
	var total int64
	for _, id := range ids {
		weight := s.lights[id].weight
		total += weight
		table = append(table, CdfEntry{
			LightID: id,
			Weight:  weight,
			Prefix:  total,
		})
	}

	s.table = table
	s.total = total
	s.generation++
	s.rebuilds++
	s.issued = 0
	s.frameCount = 0
	s.dirty = false
	return nil
}

// Sample draws the light for one request sequence number.
func (s *LightImportanceCdfSampler) Sample(seq int64) (CdfSample, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	layerCount := s.cfg.Layers
	if layerCount <= 0 {
		layerCount = 1
	}
	layer := int(seq % int64(layerCount))

	if seq != s.issued {
		return CdfSample{}, ErrSequence
	}

	s.requests++
	frameBudget := int64(s.cfg.MaxRequestsPerFrame)
	if frameBudget > 0 {
		// The frame window is one stratified cycle of Layers requests: the
		// per-frame position rolls over implicitly at every layer boundary
		// so a contiguous deterministic stream never blocks. When the
		// configured budget is smaller than a layer cycle, the hard limit
		// binds inside the cycle and an overflowing request returns an empty
		// light, counts as a rejection and leaves the issued sequence
		// untouched. BeginFrame restarts the window explicitly.
		if s.frameCount >= frameBudget {
			s.rejected++
			return CdfSample{Seq: seq, Layer: layer}, nil
		}
	}

	if s.dirty || s.total <= 0 || len(s.table) == 0 {
		s.rejected++
		return CdfSample{Seq: seq, Layer: layer}, nil
	}

	// Stratified offset inside [0, total): each layer covers one stratum of
	// width total/layers, and the sequence-derived position inside the
	// stratum is deterministic for a given sequence.
	offset := int64((uint64(seq) * uint64(s.total)) / uint64(layerCount) % uint64(s.total))

	idx := sort.Search(len(s.table), func(i int) bool {
		return s.table[i].Prefix > offset
	})
	entry := s.table[idx]

	s.issued++
	s.frameCount++
	if s.frameCount >= int64(layerCount) {
		s.frameCount = 0
	}
	return CdfSample{
		LightID: entry.LightID,
		Layer:   layer,
		Seq:     seq,
		Offset:  offset,
		Weight:  entry.Weight,
		Prefix:  entry.Prefix,
		Total:   s.total,
	}, nil
}

// BeginFrame resets the per frame request counter.
func (s *LightImportanceCdfSampler) BeginFrame() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frameCount = 0
}

// Stats reports the committed table and the sample counters.
func (s *LightImportanceCdfSampler) Stats() CdfStats {
	s.mu.Lock()
	defer s.mu.Unlock()
	return CdfStats{
		Lights:      len(s.table),
		TotalWeight: s.total,
		Generation:  s.generation,
		Issued:      s.issued,
		Requests:    s.requests,
		Rejected:    s.rejected,
		Rebuilds:    s.rebuilds,
		Dirty:       s.dirty,
	}
}

type cdfSnapshot struct {
	Config     CdfConfig                `json:"config"`
	Lights     map[string]snapshotLight `json:"lights"`
	Table      []CdfEntry               `json:"table"`
	Total      int64                    `json:"total"`
	Generation int                      `json:"generation"`
	Issued     int64                    `json:"issued"`
	FrameCount int64                    `json:"frame_count"`
	Requests   int64                    `json:"requests"`
	Rejected   int64                    `json:"rejected"`
	Rebuilds   int64                    `json:"rebuilds"`
	Dirty      bool                     `json:"dirty"`
}

// Snapshot exports lights, the prefix table, the generation and the sample
// sequence.
func (s *LightImportanceCdfSampler) Snapshot() ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	snap := cdfSnapshot{
		Config:     s.cfg,
		Lights:     make(map[string]snapshotLight, len(s.lights)),
		Table:      make([]CdfEntry, len(s.table)),
		Total:      s.total,
		Generation: s.generation,
		Issued:     s.issued,
		FrameCount: s.frameCount,
		Requests:   s.requests,
		Rejected:   s.rejected,
		Rebuilds:   s.rebuilds,
		Dirty:      s.dirty,
	}
	for id, light := range s.lights {
		snap.Lights[id] = snapshotLight{Power: light.power, Weight: light.weight}
	}
	copy(snap.Table, s.table)

	data, err := json.Marshal(snap)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole sampler state from a snapshot.
func (s *LightImportanceCdfSampler) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snap cdfSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&snap); err != nil {
		return ErrBadSnapshot
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	lights := make(map[string]lightState, len(snap.Lights))
	for id, light := range snap.Lights {
		lights[id] = lightState{power: light.Power, weight: light.Weight}
	}
	table := make([]CdfEntry, len(snap.Table))
	copy(table, snap.Table)

	s.cfg = snap.Config
	s.lights = lights
	s.table = table
	s.total = snap.Total
	s.generation = snap.Generation
	s.issued = snap.Issued
	s.frameCount = snap.FrameCount
	s.requests = snap.Requests
	s.rejected = snap.Rejected
	s.rebuilds = snap.Rebuilds
	s.dirty = snap.Dirty
	return nil
}

func validateSnapshot(snap *cdfSnapshot) error {
	if snap.Lights == nil {
		return ErrBadSnapshot
	}
	var total int64
	prevID := ""
	for i, entry := range snap.Table {
		if entry.LightID == "" || entry.Weight <= 0 || entry.Prefix <= 0 {
			return ErrBadSnapshot
		}
		if i > 0 && entry.LightID <= prevID {
			return ErrBadSnapshot
		}
		prevID = entry.LightID
		light, ok := snap.Lights[entry.LightID]
		if !ok || light.Weight != entry.Weight {
			return ErrBadSnapshot
		}
		total += entry.Weight
		if entry.Prefix != total {
			return ErrBadSnapshot
		}
	}
	if snap.Total != total || (len(snap.Table) == 0 && snap.Total != 0) {
		return ErrBadSnapshot
	}
	if snap.Issued < 0 || snap.Requests < 0 || snap.Rejected < 0 || snap.Rebuilds < 0 || snap.Generation < 0 {
		return ErrBadSnapshot
	}
	return nil
}

// Reset clears lights, the prefix table, the generation and the counters.
func (s *LightImportanceCdfSampler) Reset() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lights = map[string]lightState{}
	s.table = nil
	s.total = 0
	s.generation = 0
	s.issued = 0
	s.frameCount = 0
	s.requests = 0
	s.rejected = 0
	s.rebuilds = 0
	return nil
}
