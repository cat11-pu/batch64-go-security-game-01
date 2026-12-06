package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotMagic   = "gsb/batch64-go-game-dev-16/surround-point-allocator"
	snapshotVersion = 1

	// releaseFrameOffset converts a departure frame F with grace G into the
	// stored release frame: the first check frame that is allowed to reclaim
	// the slot is F + G + 1 (the spec reclaims only when frame > F + G).
	releaseFrameOffset = 1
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

// waitEntry is one unit queued for a free ring point. Its sequence number
// gives the queue a total application order.
type waitEntry struct {
	Seq            int64
	UnitID         string
	X              int64
	Y              int64
	PreferredIndex int
}

// snapshotPayload is the versioned, self-contained on-disk representation.
type snapshotPayload struct {
	Magic       string         `json:"magic"`
	Version     int            `json:"version"`
	Config      SurroundConfig `json:"config"`
	HasTarget   bool           `json:"has_target"`
	Target      TargetPose     `json:"target"`
	Points      []RingPoint    `json:"points"`
	Waiters     []waitEntry    `json:"waiters"`
	WaitSeq     int64          `json:"wait_seq"`
	ClaimFrame  int            `json:"claim_frame"`
	ClaimUsed   int            `json:"claim_used"`
	ClaimWindow bool           `json:"claim_window"`
	Claims      int            `json:"claims"`
	Releases    int            `json:"releases"`
	Kills       int            `json:"kills"`
}

// SurroundPointAllocator owns the ring points, their owners and the waiting
// sequence of units that found no free point.
type SurroundPointAllocator struct {
	cfg SurroundConfig
	mu  sync.Mutex

	target    TargetPose
	hasTarget bool

	// points is the authoritative per-slot ownership/state record. World
	// coordinates are derived from target, radius, index and rotation only.
	points []RingPoint
	// owner maps a unit id to the index of the slot it currently belongs to
	// (including slots still inside their grace window).
	owner map[string]int

	waiters []waitEntry
	waitSeq int64

	// Claim frames accumulate requests across ClaimFrame calls that share the
	// same frame number; a new frame resets the counter.
	claimFrame    int
	claimUsed     int
	claimWindowOK bool

	claims   int
	releases int
	kills    int
}

// NewSurroundPointAllocator builds an empty allocator with the given bounds.
func NewSurroundPointAllocator(cfg SurroundConfig) (*SurroundPointAllocator, error) {
	if err := validateConfig(cfg); err != nil {
		return nil, err
	}
	a := &SurroundPointAllocator{
		cfg:   cfg,
		owner: make(map[string]int),
	}
	a.points = make([]RingPoint, cfg.PointCount)
	for index := range a.points {
		a.points[index] = RingPoint{Index: index, State: PointFree}
	}
	return a, nil
}

func validateConfig(cfg SurroundConfig) error {
	if cfg.PointCount < 4 || cfg.PointCount > 360 {
		return ErrInvalidConfig
	}
	if cfg.RadiusMilli <= 0 {
		return ErrInvalidConfig
	}
	if cfg.LeaveGraceFrames < 0 {
		return ErrInvalidConfig
	}
	if cfg.MaxRequestsPerFrame < 1 {
		return ErrInvalidConfig
	}
	if cfg.RotationStepMilli < 0 {
		return ErrInvalidConfig
	}
	return nil
}

// Config returns the limits the allocator was built with.
func (a *SurroundPointAllocator) Config() SurroundConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

// SetTarget moves the ring center and advances the ring rotation. The first
// accepted target starts with rotation zero; every later accepted move adds
// the configured rotation step to the accumulated angle.
func (a *SurroundPointAllocator) SetTarget(x, y int64, frame int) (TargetPose, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.hasTarget && frame <= a.target.Frame {
		return TargetPose{}, ErrFrameOrder
	}

	pose := TargetPose{X: x, Y: y, Frame: frame}
	if a.hasTarget {
		pose.RotationMilli = a.target.RotationMilli + a.cfg.RotationStepMilli
	}
	a.target = pose
	a.hasTarget = true
	return pose, nil
}

// Target returns the last accepted ring center and rotation.
func (a *SurroundPointAllocator) Target() TargetPose {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.target
}

// positionAtLocked computes the deterministic world coordinate of one slot.
// The caller must hold a.mu and the index must be in range with a target set.
func (a *SurroundPointAllocator) positionAtLocked(index int) (int64, int64) {
	angleMilli := int64(index)*360000/int64(a.cfg.PointCount) + a.target.RotationMilli
	angleMilli %= 360000
	if angleMilli < 0 {
		angleMilli += 360000
	}
	radians := float64(angleMilli) * math.Pi / 180000.0
	radius := float64(a.cfg.RadiusMilli)
	x := a.target.X + int64(math.Round(radius*math.Cos(radians)))
	y := a.target.Y + int64(math.Round(radius*math.Sin(radians)))
	return x, y
}

// PointPosition returns the world position of one ring point.
func (a *SurroundPointAllocator) PointPosition(index int) (int64, int64, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !a.hasTarget || index < 0 || index >= a.cfg.PointCount {
		return 0, 0, false
	}
	x, y := a.positionAtLocked(index)
	return x, y, true
}

// pointViewLocked returns a copy of a slot with its current world coordinates.
func (a *SurroundPointAllocator) pointViewLocked(index int) RingPoint {
	view := a.points[index]
	view.X, view.Y = a.positionAtLocked(index)
	return view
}

// PointAt returns one slot of the ring.
func (a *SurroundPointAllocator) PointAt(index int) (RingPoint, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if index < 0 || index >= len(a.points) {
		return RingPoint{}, false
	}
	return a.pointViewLocked(index), true
}

// Occupant returns the point currently held by one unit, including a slot
// that is still inside its leave grace window.
func (a *SurroundPointAllocator) Occupant(unitID string) (RingPoint, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	index, ok := a.owner[unitID]
	if !ok {
		return RingPoint{}, false
	}
	return a.pointViewLocked(index), true
}

func squaredDistance(ax, ay, bx, by int64) int64 {
	dx := ax - bx
	dy := ay - by
	return dx*dx + dy*dy
}

// roundedDistance returns the Euclidean distance rounded to whole milli units.
// Quantizing keeps ring-scale coordinates that differ only by trig rounding
// (for example 707,707 versus 1000,0) in the same distance class so the
// deterministic unit-id tie-break defines the order.
func roundedDistance(ax, ay, bx, by int64) int64 {
	dx := float64(ax - bx)
	dy := float64(ay - by)
	return int64(math.Round(math.Hypot(dx, dy)))
}

// chooseNearestFreeLocked returns the nearest free slot to (x, y); equal
// distances resolve to the smaller index. It returns -1 when no slot is free.
func (a *SurroundPointAllocator) chooseNearestFreeLocked(x, y int64) int {
	best := -1
	bestDistance := int64(0)
	for index := 0; index < len(a.points); index++ {
		if a.points[index].State != PointFree {
			continue
		}
		px, py := a.positionAtLocked(index)
		distance := squaredDistance(x, y, px, py)
		if best == -1 || distance < bestDistance || (distance == bestDistance && index < best) {
			best = index
			bestDistance = distance
		}
	}
	return best
}

// choosePointLocked applies the request preference first and falls back to the
// nearest free slot when the preferred one is unavailable.
func (a *SurroundPointAllocator) choosePointLocked(req ClaimRequest) int {
	if req.PreferredIndex >= 0 && a.points[req.PreferredIndex].State == PointFree {
		return req.PreferredIndex
	}
	return a.chooseNearestFreeLocked(req.X, req.Y)
}

// assignPointLocked writes both the slot ownership and the unit occupancy
// record together. The caller must hold a.mu.
func (a *SurroundPointAllocator) assignPointLocked(unitID string, index, frame int) {
	point := &a.points[index]
	point.OwnerID = unitID
	point.State = PointOccupied
	point.ClaimedFrame = frame
	point.ReleaseFrame = 0
	a.owner[unitID] = index
}

// clearPointLocked detaches a slot from its owner and resets it to free.
// The caller must hold a.mu.
func (a *SurroundPointAllocator) clearPointLocked(index int) {
	point := &a.points[index]
	if point.OwnerID != "" {
		delete(a.owner, point.OwnerID)
	}
	point.OwnerID = ""
	point.State = PointFree
	point.ClaimedFrame = 0
	point.ReleaseFrame = 0
}

// addWaiterLocked enqueues a unit at the tail of the waiting sequence. A unit
// already waiting keeps its original application position but refreshes its
// latest request coordinates.
func (a *SurroundPointAllocator) addWaiterLocked(req ClaimRequest) {
	for index := range a.waiters {
		if a.waiters[index].UnitID == req.UnitID {
			a.waiters[index].X = req.X
			a.waiters[index].Y = req.Y
			a.waiters[index].PreferredIndex = req.PreferredIndex
			return
		}
	}
	a.waitSeq++
	a.waiters = append(a.waiters, waitEntry{
		Seq:            a.waitSeq,
		UnitID:         req.UnitID,
		X:              req.X,
		Y:              req.Y,
		PreferredIndex: req.PreferredIndex,
	})
}

// ClaimFrame processes all requests of one frame and returns the slots that
// were granted, in processing order. Requests that find no free slot join the
// waiting sequence and contribute no slot to the result.
func (a *SurroundPointAllocator) ClaimFrame(frame int, reqs []ClaimRequest) ([]RingPoint, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if !a.hasTarget {
		return nil, ErrTargetMissing
	}

	// Validate the whole batch before touching any state so a failure leaves
	// every slot and ownership record unchanged.
	seen := make(map[string]struct{}, len(reqs))
	for index := range reqs {
		req := reqs[index]
		if strings.TrimSpace(req.UnitID) == "" {
			return nil, ErrInvalidRequest
		}
		if req.PreferredIndex < -1 || req.PreferredIndex >= a.cfg.PointCount {
			return nil, ErrInvalidRequest
		}
		if _, duplicate := seen[req.UnitID]; duplicate {
			return nil, ErrInvalidRequest
		}
		seen[req.UnitID] = struct{}{}
		if _, busy := a.owner[req.UnitID]; busy {
			return nil, ErrUnitBusy
		}
	}

	// Budget is a hard per-frame cap accumulated across calls sharing the
	// frame number. An over-budget batch is rejected without advancing the
	// frame window or its counter.
	if !a.claimWindowOK || frame != a.claimFrame {
		if len(reqs) > a.cfg.MaxRequestsPerFrame {
			return nil, ErrFrameBudget
		}
		a.claimFrame = frame
		a.claimUsed = len(reqs)
		a.claimWindowOK = true
	} else if a.claimUsed+len(reqs) > a.cfg.MaxRequestsPerFrame {
		return nil, ErrFrameBudget
	} else {
		a.claimUsed += len(reqs)
	}

	ordered := make([]ClaimRequest, len(reqs))
	copy(ordered, reqs)
	sort.Slice(ordered, func(i, j int) bool {
		distanceI := roundedDistance(ordered[i].X, ordered[i].Y, a.target.X, a.target.Y)
		distanceJ := roundedDistance(ordered[j].X, ordered[j].Y, a.target.X, a.target.Y)
		if distanceI != distanceJ {
			return distanceI < distanceJ
		}
		return ordered[i].UnitID < ordered[j].UnitID
	})

	granted := make([]RingPoint, 0, len(ordered))
	for _, req := range ordered {
		index := a.choosePointLocked(req)
		if index < 0 {
			a.addWaiterLocked(req)
			continue
		}
		a.assignPointLocked(req.UnitID, index, frame)
		a.claims++
		granted = append(granted, a.pointViewLocked(index))
	}
	return granted, nil
}

// Keep marks a leaving unit as still holding its point and clears the release
// frame. Calling it for a unit that is already occupied is a successful no-op.
func (a *SurroundPointAllocator) Keep(unitID string, _ int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	index, ok := a.owner[unitID]
	if !ok {
		return ErrUnitMissing
	}
	point := &a.points[index]
	point.State = PointOccupied
	point.ReleaseFrame = 0
	return nil
}

// Leave moves an occupied unit into the grace state and records the frame at
// which the slot becomes reclaimable: departure frame + grace frames + 1.
func (a *SurroundPointAllocator) Leave(unitID string, frame int) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	index, ok := a.owner[unitID]
	if !ok {
		return ErrUnitMissing
	}
	point := &a.points[index]
	point.State = PointLeaving
	point.ReleaseFrame = frame + a.cfg.LeaveGraceFrames + releaseFrameOffset
	return nil
}

// ReleaseExpired reclaims grace-expired slots and then fills the waiting
// sequence in application order, each waiter taking the nearest free slot.
// It returns the reclaimed indices in ascending index order and the slots
// granted to waiters in queue order.
func (a *SurroundPointAllocator) ReleaseExpired(frame int) ([]int, []RingPoint, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	released := make([]int, 0)
	for index := 0; index < len(a.points); index++ {
		point := &a.points[index]
		if point.State == PointLeaving && frame >= point.ReleaseFrame {
			a.clearPointLocked(index)
			a.releases++
			released = append(released, index)
		}
	}

	granted := make([]RingPoint, 0)
	remaining := make([]waitEntry, 0, len(a.waiters))
	for _, waiter := range a.waiters {
		if _, owned := a.owner[waiter.UnitID]; owned {
			// Defensive: a queued unit must never already hold a slot.
			continue
		}
		index := a.chooseNearestFreeLocked(waiter.X, waiter.Y)
		if index < 0 {
			remaining = append(remaining, waiter)
			continue
		}
		a.assignPointLocked(waiter.UnitID, index, frame)
		a.claims++
		granted = append(granted, a.pointViewLocked(index))
	}
	a.waiters = remaining

	return released, granted, nil
}

// Kill immediately releases the dead unit's slot without grace and returns
// its index. The freed slot participates in the next waiting refill.
func (a *SurroundPointAllocator) Kill(unitID string) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	index, ok := a.owner[unitID]
	if !ok {
		return 0, ErrUnitMissing
	}
	a.clearPointLocked(index)
	a.kills++
	return index, nil
}

// Stats reports occupancy, waiting units and cumulative counters.
func (a *SurroundPointAllocator) Stats() SurroundStats {
	a.mu.Lock()
	defer a.mu.Unlock()

	stats := SurroundStats{
		Waiting:  len(a.waiters),
		Claims:   a.claims,
		Releases: a.releases,
		Kills:    a.kills,
	}
	for index := range a.points {
		switch a.points[index].State {
		case PointOccupied:
			stats.Occupied++
		case PointLeaving:
			stats.Leaving++
		}
	}
	return stats
}

// Snapshot exports the target pose and rotation, every slot ownership and
// state, the waiting sequence, frame window and cumulative counters.
func (a *SurroundPointAllocator) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	payload := snapshotPayload{
		Magic:       snapshotMagic,
		Version:     snapshotVersion,
		Config:      a.cfg,
		HasTarget:   a.hasTarget,
		Target:      a.target,
		Points:      append([]RingPoint(nil), a.points...),
		Waiters:     append([]waitEntry(nil), a.waiters...),
		WaitSeq:     a.waitSeq,
		ClaimFrame:  a.claimFrame,
		ClaimUsed:   a.claimUsed,
		ClaimWindow: a.claimWindowOK,
		Claims:      a.claims,
		Releases:    a.releases,
		Kills:       a.kills,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore validates a snapshot into a detached payload and only then replaces
// the allocator state. Empty or unrecognized payloads return ErrBadSnapshot
// and leave the current state untouched.
func (a *SurroundPointAllocator) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateConfig(payload.Config); err != nil {
		return ErrBadSnapshot
	}
	if len(payload.Points) != payload.Config.PointCount {
		return ErrBadSnapshot
	}

	owners := make(map[string]int, len(payload.Points))
	for index := range payload.Points {
		point := payload.Points[index]
		if point.Index != index {
			return ErrBadSnapshot
		}
		switch point.State {
		case PointFree:
			if point.OwnerID != "" || point.ReleaseFrame != 0 || point.ClaimedFrame != 0 {
				return ErrBadSnapshot
			}
		case PointOccupied:
			if point.OwnerID == "" || point.ReleaseFrame != 0 {
				return ErrBadSnapshot
			}
		case PointLeaving:
			if point.OwnerID == "" || point.ReleaseFrame <= 0 {
				return ErrBadSnapshot
			}
		default:
			return ErrBadSnapshot
		}
		if point.OwnerID != "" {
			if _, exists := owners[point.OwnerID]; exists {
				return ErrBadSnapshot
			}
			owners[point.OwnerID] = index
		}
	}

	seenWaiters := make(map[string]struct{}, len(payload.Waiters))
	previousSeq := int64(0)
	for _, waiter := range payload.Waiters {
		if waiter.Seq <= 0 || strings.TrimSpace(waiter.UnitID) == "" {
			return ErrBadSnapshot
		}
		if _, duplicate := seenWaiters[waiter.UnitID]; duplicate {
			return ErrBadSnapshot
		}
		seenWaiters[waiter.UnitID] = struct{}{}
		if waiter.Seq <= previousSeq {
			return ErrBadSnapshot
		}
		previousSeq = waiter.Seq
		if _, owned := owners[waiter.UnitID]; owned {
			return ErrBadSnapshot
		}
	}
	if payload.WaitSeq < previousSeq {
		return ErrBadSnapshot
	}
	if payload.ClaimUsed < 0 || payload.Claims < 0 || payload.Releases < 0 || payload.Kills < 0 {
		return ErrBadSnapshot
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	a.cfg = payload.Config
	a.hasTarget = payload.HasTarget
	a.target = payload.Target
	a.points = append([]RingPoint(nil), payload.Points...)
	a.owner = owners
	a.waiters = append([]waitEntry(nil), payload.Waiters...)
	a.waitSeq = payload.WaitSeq
	a.claimFrame = payload.ClaimFrame
	a.claimUsed = payload.ClaimUsed
	a.claimWindowOK = payload.ClaimWindow
	a.claims = payload.Claims
	a.releases = payload.Releases
	a.kills = payload.Kills
	return nil
}
