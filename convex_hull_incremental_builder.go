package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering points, welding faces and moving hulls
// across snapshots.
var (
	ErrInvalidInput      = errors.New("invalid input")
	ErrNoSeedTetrahedron = errors.New("no seed tetrahedron")
	ErrPointNotFound     = errors.New("point not found")
	ErrWeldBudget        = errors.New("face weld budget exhausted")
	ErrBadSnapshot       = errors.New("malformed hull snapshot")
)

// Vec3 is one point position in world space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// HullConfig carries the hard budgets of one incremental build.
type HullConfig struct {
	MaxPointsPerBuild int
	MaxFacesPerPoint  int
}

// HullPoint describes one registered point and its conflict registration.
type HullPoint struct {
	Index     int
	Position  Vec3
	Coplanar  bool
	Pending   bool
	Conflicts []int
}

// HullFace is one triangle of the hull. Vertices are counter clockwise when
// looked at from outside and Normal is the outward unit normal.
type HullFace struct {
	ID       int
	Vertices [3]int
	Normal   Vec3
}

// HullStats reports the progress of the incremental build.
type HullStats struct {
	Points    int
	Faces     int
	Pending   int
	Consumed  int
	Deferred  int
	Built     bool
	Candidate int
}

// ConvexHullIncrementalBuilder owns the point table, the face table and the
// point to face conflict table of one incremental hull build.
type ConvexHullIncrementalBuilder struct {
	cfg HullConfig
}

// NewConvexHullIncrementalBuilder builds an empty builder with the given
// point and per point weld budgets.
func NewConvexHullIncrementalBuilder(cfg HullConfig) *ConvexHullIncrementalBuilder {
	return &ConvexHullIncrementalBuilder{cfg: cfg}
}

// Config returns the budgets the builder was built with.
func (b *ConvexHullIncrementalBuilder) Config() HullConfig {
	return b.cfg
}

// AddPoint appends one point and returns its index.
func (b *ConvexHullIncrementalBuilder) AddPoint(p Vec3) (int, error) {
	return 0, errNotImplemented
}

// Build runs the incremental construction until the point budget is spent or
// no candidate is left.
func (b *ConvexHullIncrementalBuilder) Build() (HullStats, error) {
	return HullStats{}, errNotImplemented
}

// Step welds the smallest numbered candidate point and returns its index, or
// -1 when no candidate is left.
func (b *ConvexHullIncrementalBuilder) Step() (int, error) {
	return 0, errNotImplemented
}

// Faces returns the committed face table ordered by face ID.
func (b *ConvexHullIncrementalBuilder) Faces() []HullFace {
	return nil
}

// Points returns the registered point table ordered by point index.
func (b *ConvexHullIncrementalBuilder) Points() []HullPoint {
	return nil
}

// Pending returns the indices that still wait for welding.
func (b *ConvexHullIncrementalBuilder) Pending() []int {
	return nil
}

// ConflictFaces returns the conflict faces of one point in ascending order.
func (b *ConvexHullIncrementalBuilder) ConflictFaces(pointIndex int) ([]int, error) {
	return nil, errNotImplemented
}

// Stats reports point, face and pending counts.
func (b *ConvexHullIncrementalBuilder) Stats() HullStats {
	return HullStats{}
}

// Snapshot exports points, faces, conflicts, pending points and the candidate
// cursor.
func (b *ConvexHullIncrementalBuilder) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole builder state from a snapshot.
func (b *ConvexHullIncrementalBuilder) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears points, faces, conflicts and counters but keeps the budgets.
func (b *ConvexHullIncrementalBuilder) Reset() error {
	return errNotImplemented
}
