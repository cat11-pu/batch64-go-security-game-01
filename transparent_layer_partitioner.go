package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while adding faces and partitioning transparent layers.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrInvalidConfig  = errors.New("invalid layer config")
	ErrFaceExists     = errors.New("face already registered")
	ErrFaceMissing    = errors.New("face not found")
	ErrLayerLimit     = errors.New("layer limit reached")
	ErrBadSnapshot    = errors.New("malformed layer snapshot")
)

// LayerConfig carries the per layer face cap and the total layer cap.
type LayerConfig struct {
	MaxFacesPerLayer int
	MaxLayers        int
}

// TransparentFace is one screen projected transparent face with its depth
// interval.
type TransparentFace struct {
	ID        int
	MinX      float64
	MinY      float64
	MaxX      float64
	MaxY      float64
	DepthNear float64
	DepthFar  float64
}

// LayerLayout is the committed layer table.
type LayerLayout struct {
	Layers    [][]int
	Reasons   []string
	EdgeCount int
}

// PartitionStats reports the registered faces and the committed layout.
type PartitionStats struct {
	Faces        int
	Layers       int
	Edges        int
	MergedLayers int
	Committed    bool
}

// TransparentLayerPartitioner owns transparent faces, their overlap graph and
// the committed layer layout.
type TransparentLayerPartitioner struct {
	cfg LayerConfig
}

// NewTransparentLayerPartitioner builds an empty partitioner with the caps.
func NewTransparentLayerPartitioner(cfg LayerConfig) *TransparentLayerPartitioner {
	return &TransparentLayerPartitioner{cfg: cfg}
}

// Config returns the configuration the partitioner was built with.
func (p *TransparentLayerPartitioner) Config() LayerConfig {
	return p.cfg
}

// AddFace registers one transparent face.
func (p *TransparentLayerPartitioner) AddFace(f TransparentFace) error {
	return errNotImplemented
}

// RemoveFace drops one registered face.
func (p *TransparentLayerPartitioner) RemoveFace(id int) error {
	return errNotImplemented
}

// Face returns one registered face.
func (p *TransparentLayerPartitioner) Face(id int) (TransparentFace, bool) {
	return TransparentFace{}, false
}

// FaceCount returns how many faces are registered.
func (p *TransparentLayerPartitioner) FaceCount() int {
	return 0
}

// Overlaps reports whether two faces share an overlap edge.
func (p *TransparentLayerPartitioner) Overlaps(a, b int) (bool, error) {
	return false, errNotImplemented
}

// Build computes the overlap graph, assigns layers and commits the result.
func (p *TransparentLayerPartitioner) Build() (LayerLayout, error) {
	return LayerLayout{}, errNotImplemented
}

// Layout returns the committed layer table.
func (p *TransparentLayerPartitioner) Layout() LayerLayout {
	return LayerLayout{}
}

// LayerOf returns the committed layer of one face.
func (p *TransparentLayerPartitioner) LayerOf(faceID int) (int, bool) {
	return 0, false
}

// Stats reports faces, edges and the committed layout counters.
func (p *TransparentLayerPartitioner) Stats() PartitionStats {
	return PartitionStats{}
}

// Snapshot exports faces, the committed layout and merge reasons.
func (p *TransparentLayerPartitioner) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole partitioner state from a snapshot.
func (p *TransparentLayerPartitioner) Restore(data []byte) error {
	return errNotImplemented
}
