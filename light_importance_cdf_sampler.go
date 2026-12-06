package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// LightImportanceCdfSampler owns the integer light weights, the prefix table
// and the issued sample sequence.
type LightImportanceCdfSampler struct {
	cfg CdfConfig
}

// NewLightImportanceCdfSampler builds an empty sampler with the given budgets.
func NewLightImportanceCdfSampler(cfg CdfConfig) *LightImportanceCdfSampler {
	return &LightImportanceCdfSampler{cfg: cfg}
}

// Config returns the configuration the sampler was built with.
func (s *LightImportanceCdfSampler) Config() CdfConfig {
	return s.cfg
}

// UpsertLight registers or updates one light power and invalidates the
// committed table when the rounded weight changes.
func (s *LightImportanceCdfSampler) UpsertLight(id string, power float64) error {
	return errNotImplemented
}

// RemoveLight removes one light and invalidates the committed table.
func (s *LightImportanceCdfSampler) RemoveLight(id string) error {
	return errNotImplemented
}

// Lights returns the committed prefix entries ordered by light ID.
func (s *LightImportanceCdfSampler) Lights() []CdfEntry {
	return nil
}

// TotalWeight returns the committed total integer weight.
func (s *LightImportanceCdfSampler) TotalWeight() int64 {
	return 0
}

// Generation returns the number of successful rebuilds.
func (s *LightImportanceCdfSampler) Generation() int {
	return 0
}

// Rebuild builds a fresh prefix table and replaces the committed table as a
// whole.
func (s *LightImportanceCdfSampler) Rebuild() error {
	return errNotImplemented
}

// Sample draws the light for one request sequence number.
func (s *LightImportanceCdfSampler) Sample(seq int64) (CdfSample, error) {
	return CdfSample{}, errNotImplemented
}

// BeginFrame resets the per frame request counter.
func (s *LightImportanceCdfSampler) BeginFrame() {
}

// Stats reports the committed table and the sample counters.
func (s *LightImportanceCdfSampler) Stats() CdfStats {
	return CdfStats{}
}

// Snapshot exports lights, the prefix table, the generation and the sample
// sequence.
func (s *LightImportanceCdfSampler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole sampler state from a snapshot.
func (s *LightImportanceCdfSampler) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears lights, the prefix table, the generation and the counters.
func (s *LightImportanceCdfSampler) Reset() error {
	return errNotImplemented
}
