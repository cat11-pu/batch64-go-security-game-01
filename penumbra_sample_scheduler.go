package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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

// PenumbraSampleScheduler owns the shadow map, the receiver table, the frame
// cursor and the last result of every receiver.
type PenumbraSampleScheduler struct {
	cfg PenumbraConfig
}

// NewPenumbraSampleScheduler builds an empty scheduler with the given budgets.
func NewPenumbraSampleScheduler(cfg PenumbraConfig) *PenumbraSampleScheduler {
	return &PenumbraSampleScheduler{cfg: cfg}
}

// Config returns the configuration the scheduler was built with.
func (s *PenumbraSampleScheduler) Config() PenumbraConfig {
	return s.cfg
}

// SetShadowMap replaces the whole shadow map and increments its generation.
func (s *PenumbraSampleScheduler) SetShadowMap(width, height int, depth []float64) error {
	return errNotImplemented
}

// Generation returns the current shadow map generation.
func (s *PenumbraSampleScheduler) Generation() int {
	return 0
}

// AddReceiver registers one receiver and returns its identifier.
func (s *PenumbraSampleScheduler) AddReceiver(x, y int, depth float64) (int, error) {
	return 0, errNotImplemented
}

// Receiver returns a copy of one registered receiver.
func (s *PenumbraSampleScheduler) Receiver(id int) (Receiver, bool) {
	return Receiver{}, false
}

// ProcessReceiver schedules the penumbra samples of one receiver.
func (s *PenumbraSampleScheduler) ProcessReceiver(id int) (PenumbraResult, error) {
	return PenumbraResult{}, errNotImplemented
}

// ProcessFrame processes the receivers from the frame cursor within the per
// frame budget.
func (s *PenumbraSampleScheduler) ProcessFrame() ([]PenumbraResult, error) {
	return nil, errNotImplemented
}

// Result returns the last result of one receiver.
func (s *PenumbraSampleScheduler) Result(id int) (PenumbraResult, bool) {
	return PenumbraResult{}, false
}

// RotationFor returns the deterministic kernel rotation of one pixel.
func (s *PenumbraSampleScheduler) RotationFor(x, y int) float64 {
	return 0
}

// BeginFrame resets the frame cursor and the per frame counters.
func (s *PenumbraSampleScheduler) BeginFrame() {
}

// Stats reports map, receiver and sampling counters.
func (s *PenumbraSampleScheduler) Stats() PenumbraStats {
	return PenumbraStats{}
}

// Snapshot exports the shadow map, receivers, results, generation and frame
// cursor.
func (s *PenumbraSampleScheduler) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole scheduler state from a snapshot.
func (s *PenumbraSampleScheduler) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears the map, receivers, results and counters but keeps the
// configuration.
func (s *PenumbraSampleScheduler) Reset() error {
	return errNotImplemented
}
