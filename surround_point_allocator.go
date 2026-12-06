package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while configuring the point ring, claiming points and
// releasing them.
var (
	ErrInvalidConfig  = errors.New("invalid surround config")
	ErrInvalidRequest = errors.New("invalid surround request")
	ErrPointTaken     = errors.New("surround point already taken")
	ErrNoFreePoint    = errors.New("no free surround point")
	ErrUnitBusy       = errors.New("unit already holds a surround point")
	ErrUnitMissing    = errors.New("surround unit not found")
	ErrTargetMissing  = errors.New("surround target not set")
	ErrFrameBudget    = errors.New("surround frame request budget exceeded")
	ErrFrameOrder     = errors.New("surround frame order violated")
	ErrBadSnapshot    = errors.New("malformed surround snapshot")
)

// Point states kept for every slot of the ring.
const (
	PointFree     = "free"
	PointOccupied = "occupied"
	PointLeaving  = "leaving"
)

// SurroundConfig carries the fixed bounds of the point ring.
type SurroundConfig struct {
	PointCount          int
	RadiusMilli         int64
	LeaveGraceFrames    int
	MaxRequestsPerFrame int
	RotationStepMilli   int64
}

// TargetPose is the current ring center and angular offset.
type TargetPose struct {
	X             int64
	Y             int64
	Frame         int
	RotationMilli int64
}

// RingPoint is one slot of the surrounding ring.
type RingPoint struct {
	Index        int
	X            int64
	Y            int64
	OwnerID      string
	State        string
	ClaimedFrame int
	ReleaseFrame int
}

// ClaimRequest asks for one point for one chasing unit.
type ClaimRequest struct {
	UnitID         string
	X              int64
	Y              int64
	PreferredIndex int
}

// SurroundStats reports the current ring occupancy.
type SurroundStats struct {
	Occupied int
	Leaving  int
	Waiting  int
	Claims   int
	Releases int
	Kills    int
}

// SurroundPointAllocator owns the ring points, their owners and the waiting
// sequence of units that found no free point.
type SurroundPointAllocator struct {
	cfg SurroundConfig
	mu  sync.Mutex
}

// NewSurroundPointAllocator builds an empty allocator with the given bounds.
func NewSurroundPointAllocator(cfg SurroundConfig) (*SurroundPointAllocator, error) {
	return &SurroundPointAllocator{cfg: cfg}, nil
}

// Config returns the limits the allocator was built with.
func (a *SurroundPointAllocator) Config() SurroundConfig {
	return a.cfg
}

// SetTarget moves the ring center and advances the ring rotation.
func (a *SurroundPointAllocator) SetTarget(x, y int64, frame int) (TargetPose, error) {
	return TargetPose{}, errNotImplemented
}

// Target returns the last accepted ring center and rotation.
func (a *SurroundPointAllocator) Target() TargetPose {
	return TargetPose{}
}

// PointPosition returns the world position of one ring point.
func (a *SurroundPointAllocator) PointPosition(index int) (int64, int64, bool) {
	return 0, 0, false
}

// ClaimFrame processes all requests of one frame and returns the slots that
// were granted in processing order.
func (a *SurroundPointAllocator) ClaimFrame(frame int, reqs []ClaimRequest) ([]RingPoint, error) {
	return nil, errNotImplemented
}

// Keep marks a leaving unit as still holding its point.
func (a *SurroundPointAllocator) Keep(unitID string, frame int) error {
	return errNotImplemented
}

// Leave starts the grace countdown for one occupied point.
func (a *SurroundPointAllocator) Leave(unitID string, frame int) error {
	return errNotImplemented
}

// ReleaseExpired releases points whose grace has elapsed and fills the waiting
// sequence with the freed points.
func (a *SurroundPointAllocator) ReleaseExpired(frame int) ([]int, []RingPoint, error) {
	return nil, nil, errNotImplemented
}

// Kill releases the point of a dead unit immediately.
func (a *SurroundPointAllocator) Kill(unitID string) (int, error) {
	return 0, errNotImplemented
}

// Occupant returns the point currently held by one unit.
func (a *SurroundPointAllocator) Occupant(unitID string) (RingPoint, bool) {
	return RingPoint{}, false
}

// PointAt returns one slot of the ring.
func (a *SurroundPointAllocator) PointAt(index int) (RingPoint, bool) {
	return RingPoint{}, false
}

// Stats reports occupancy, waiting units and cumulative counters.
func (a *SurroundPointAllocator) Stats() SurroundStats {
	return SurroundStats{}
}

// Snapshot exports the ring, owners, waiting sequence and counters.
func (a *SurroundPointAllocator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole allocator state from a snapshot.
func (a *SurroundPointAllocator) Restore(data []byte) error {
	return errNotImplemented
}
