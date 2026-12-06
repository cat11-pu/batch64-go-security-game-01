package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sort"
	"sync"
)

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
	mu sync.RWMutex

	cfg HullConfig

	points  []HullPoint
	faces   []HullFace
	pending []int

	admitted   int
	nextFaceID int
	consumed   int
	seeded     bool
	built      bool
	attempted  bool
	deferred   int
	inside     Vec3
}

const (
	hullSnapshotVersion = 1
	hullSnapshotMagic   = "HULLSNAPSHOT1\n"
	hullGeomEps         = 1e-12
)

type hullSnapshot struct {
	Version    int         `json:"version"`
	Config     HullConfig  `json:"config"`
	Points     []HullPoint `json:"points"`
	Faces      []HullFace  `json:"faces"`
	Pending    []int       `json:"pending"`
	Admitted   int         `json:"admitted"`
	Cursor     int         `json:"cursor"`
	NextFaceID int         `json:"nextFaceId"`
	Consumed   int         `json:"consumed"`
	Seeded     bool        `json:"seeded"`
	Built      bool        `json:"built"`
	Attempted  bool        `json:"attempted"`
	Deferred   int         `json:"deferred"`
	Inside     Vec3        `json:"inside"`
}

// NewConvexHullIncrementalBuilder builds an empty builder with the given
// point and per point weld budgets.
func NewConvexHullIncrementalBuilder(cfg HullConfig) *ConvexHullIncrementalBuilder {
	return &ConvexHullIncrementalBuilder{cfg: cfg, deferred: -1}
}

// Config returns the budgets the builder was built with.
func (b *ConvexHullIncrementalBuilder) Config() HullConfig {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.cfg
}

// AddPoint appends one point and returns its index.
func (b *ConvexHullIncrementalBuilder) AddPoint(p Vec3) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !finiteVec(p) {
		return -1, ErrInvalidInput
	}
	index := len(b.points)
	b.points = append(b.points, HullPoint{
		Index:     index,
		Position:  p,
		Conflicts: []int{},
	})
	if b.seeded || b.attempted {
		b.points[index].Pending = true
		b.pending = append(b.pending, index)
		b.admitted = len(b.points)
	}
	if b.seeded {
		faceID, kind := b.classifyPointLocked(index)
		switch kind {
		case pointVisible:
			b.points[index].Conflicts = []int{faceID}
		case pointCoplanar:
			b.points[index].Coplanar = true
			b.points[index].Conflicts = []int{faceID}
		}
	}
	return index, nil
}

// Build runs the incremental construction until the point budget is spent or
// no candidate is left.
func (b *ConvexHullIncrementalBuilder) Build() (HullStats, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.ensureSeedLocked(); err != nil {
		return b.statsLocked(), err
	}
	b.preparePendingLocked()

	for {
		if b.consumed >= b.cfg.MaxPointsPerBuild {
			break
		}
		index, err := b.stepCoreLocked(true)
		if errors.Is(err, ErrWeldBudget) {
			break
		}
		if err != nil {
			return b.statsLocked(), err
		}
		if index < 0 {
			break
		}
	}
	return b.statsLocked(), nil
}

// Step welds the smallest numbered candidate point and returns its index, or
// -1 when no candidate is left.
func (b *ConvexHullIncrementalBuilder) Step() (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if err := b.ensureSeedLocked(); err != nil {
		return -1, err
	}
	b.preparePendingLocked()
	return b.stepCoreLocked(false)
}

// Faces returns the committed face table ordered by face ID.
func (b *ConvexHullIncrementalBuilder) Faces() []HullFace {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]HullFace, len(b.faces))
	copy(out, b.faces)
	return out
}

// Points returns the registered point table ordered by point index.
func (b *ConvexHullIncrementalBuilder) Points() []HullPoint {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]HullPoint, len(b.points))
	for i, point := range b.points {
		out[i] = point
		out[i].Conflicts = append([]int{}, point.Conflicts...)
	}
	return out
}

// Pending returns the indices that still wait for welding.
func (b *ConvexHullIncrementalBuilder) Pending() []int {
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]int, len(b.pending))
	copy(out, b.pending)
	return out
}

// ConflictFaces returns the conflict faces of one point in ascending order.
func (b *ConvexHullIncrementalBuilder) ConflictFaces(pointIndex int) ([]int, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if pointIndex < 0 || pointIndex >= len(b.points) {
		return nil, ErrPointNotFound
	}
	return append([]int{}, b.points[pointIndex].Conflicts...), nil
}

// Stats reports point, face and pending counts.
func (b *ConvexHullIncrementalBuilder) Stats() HullStats {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.statsLocked()
}

// Snapshot exports points, faces, conflicts, pending points and the candidate
// cursor.
func (b *ConvexHullIncrementalBuilder) Snapshot() ([]byte, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	snap := hullSnapshot{
		Version:    hullSnapshotVersion,
		Config:     b.cfg,
		Points:     make([]HullPoint, len(b.points)),
		Faces:      make([]HullFace, len(b.faces)),
		Pending:    append([]int{}, b.pending...),
		Admitted:   b.admitted,
		Cursor:     b.candidateLocked(),
		NextFaceID: b.nextFaceID,
		Consumed:   b.consumed,
		Seeded:     b.seeded,
		Built:      b.built,
		Attempted:  b.attempted,
		Deferred:   b.deferred,
		Inside:     b.inside,
	}
	for i, point := range b.points {
		snap.Points[i] = point
		snap.Points[i].Conflicts = append([]int{}, point.Conflicts...)
	}
	copy(snap.Faces, b.faces)

	payload, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	out := make([]byte, 0, len(hullSnapshotMagic)+hex.EncodedLen(len(sum))+1+len(payload))
	out = append(out, []byte(hullSnapshotMagic)...)
	out = append(out, []byte(hex.EncodeToString(sum[:])+"\n")...)
	out = append(out, payload...)
	return out, nil
}

// Restore replaces the whole builder state from a snapshot.
func (b *ConvexHullIncrementalBuilder) Restore(data []byte) error {
	if len(data) == 0 || !bytes.HasPrefix(data, []byte(hullSnapshotMagic)) {
		return ErrBadSnapshot
	}
	rest := data[len(hullSnapshotMagic):]
	if len(rest) < hex.EncodedLen(sha256.Size)+1 {
		return ErrBadSnapshot
	}
	digestText := rest[:hex.EncodedLen(sha256.Size)]
	if rest[hex.EncodedLen(sha256.Size)] != '\n' {
		return ErrBadSnapshot
	}
	payload := rest[hex.EncodedLen(sha256.Size)+1:]
	digest, err := hex.DecodeString(string(digestText))
	if err != nil || len(digest) != sha256.Size {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(payload)
	if !bytes.Equal(digest, sum[:]) {
		return ErrBadSnapshot
	}

	var snap hullSnapshot
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	var extra interface{}
	if err := decoder.Decode(&extra); err != nil {
		if !errors.Is(err, io.EOF) {
			return ErrBadSnapshot
		}
	} else {
		return ErrBadSnapshot
	}
	if err := validateHullSnapshot(snap); err != nil {
		return ErrBadSnapshot
	}

	points := make([]HullPoint, len(snap.Points))
	for i, point := range snap.Points {
		points[i] = point
		points[i].Conflicts = append([]int{}, point.Conflicts...)
	}
	faces := make([]HullFace, len(snap.Faces))
	copy(faces, snap.Faces)
	pending := append([]int{}, snap.Pending...)

	b.mu.Lock()
	defer b.mu.Unlock()
	b.cfg = snap.Config
	b.points = points
	b.faces = faces
	b.pending = pending
	b.admitted = snap.Admitted
	b.nextFaceID = snap.NextFaceID
	b.consumed = snap.Consumed
	b.seeded = snap.Seeded
	b.built = snap.Built
	b.attempted = snap.Attempted
	b.deferred = snap.Deferred
	b.inside = snap.Inside
	return nil
}

// Reset clears points, faces, conflicts and counters but keeps the budgets.
func (b *ConvexHullIncrementalBuilder) Reset() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.points = nil
	b.faces = nil
	b.pending = nil
	b.admitted = 0
	b.nextFaceID = 0
	b.consumed = 0
	b.seeded = false
	b.built = false
	b.attempted = false
	b.deferred = -1
	b.inside = Vec3{}
	return nil
}

func (b *ConvexHullIncrementalBuilder) ensureSeedLocked() error {
	if b.seeded {
		return nil
	}

	b.attempted = true
	b.faces = nil
	b.pending = nil
	b.nextFaceID = 0
	b.consumed = 0
	b.built = false
	b.deferred = -1
	b.inside = Vec3{}
	b.admitted = len(b.points)
	for i := range b.points {
		b.points[i].Pending = false
		b.points[i].Coplanar = false
		b.points[i].Conflicts = []int{}
	}

	fail := func() error {
		b.faces = nil
		b.pending = nil
		b.nextFaceID = 0
		b.consumed = 0
		b.built = false
		b.deferred = -1
		b.inside = Vec3{}
		b.pending = make([]int, 0, len(b.points))
		for i := range b.points {
			b.points[i].Pending = true
			b.pending = append(b.pending, i)
		}
		return ErrNoSeedTetrahedron
	}

	if b.cfg.MaxPointsPerBuild < 4 || len(b.points) < 4 {
		return fail()
	}
	seed, ok := b.findSeedLocked()
	if !ok {
		return fail()
	}

	var centroid Vec3
	for _, index := range seed {
		centroid.X += b.points[index].Position.X
		centroid.Y += b.points[index].Position.Y
		centroid.Z += b.points[index].Position.Z
	}
	centroid.X /= 4
	centroid.Y /= 4
	centroid.Z /= 4
	b.inside = centroid

	triangles := [4][3]int{
		{seed[0], seed[1], seed[2]},
		{seed[0], seed[1], seed[3]},
		{seed[0], seed[2], seed[3]},
		{seed[1], seed[2], seed[3]},
	}
	b.faces = make([]HullFace, 0, 4)
	b.nextFaceID = 0
	for _, triangle := range triangles {
		face, ok := b.makeOutwardFaceLocked(triangle, centroid)
		if !ok {
			return fail()
		}
		face.ID = b.nextFaceID
		b.nextFaceID++
		b.faces = append(b.faces, face)
	}

	seedSet := map[int]bool{}
	for _, index := range seed {
		seedSet[index] = true
		b.points[index].Pending = false
		b.points[index].Coplanar = false
		b.points[index].Conflicts = []int{}
	}
	b.pending = make([]int, 0, len(b.points)-4)
	for i := range b.points {
		if seedSet[i] {
			continue
		}
		b.points[i].Pending = true
		b.pending = append(b.pending, i)
	}
	b.consumed = 4
	b.seeded = true
	b.built = true
	return nil
}

func (b *ConvexHullIncrementalBuilder) findSeedLocked() ([4]int, bool) {
	var out [4]int
	n := len(b.points)
	if n < 4 {
		return out, false
	}
	if b.allPointsCoplanarLocked() {
		return out, false
	}
	for i := 0; i < n-3; i++ {
		for j := i + 1; j < n-2; j++ {
			for k := j + 1; k < n-1; k++ {
				normal := cross(sub(b.points[j].Position, b.points[i].Position), sub(b.points[k].Position, b.points[i].Position))
				if norm(normal) <= hullGeomEps {
					continue
				}
				for l := k + 1; l < n; l++ {
					if math.Abs(signedTetraVolume(b.points[i].Position, b.points[j].Position, b.points[k].Position, b.points[l].Position)) > hullGeomEps {
						out = [4]int{i, j, k, l}
						return out, true
					}
				}
			}
		}
	}
	return out, false
}

func (b *ConvexHullIncrementalBuilder) allPointsCoplanarLocked() bool {
	n := len(b.points)
	if n < 4 {
		return true
	}
	var normal Vec3
	found := false
	for i := 0; i < n && !found; i++ {
		for j := i + 1; j < n && !found; j++ {
			for k := j + 1; k < n; k++ {
				normal = cross(sub(b.points[j].Position, b.points[i].Position), sub(b.points[k].Position, b.points[i].Position))
				if norm(normal) > hullGeomEps {
					normal = unit(normal)
					found = true
					break
				}
			}
		}
	}
	if !found {
		return true
	}
	origin := b.points[0].Position
	for _, point := range b.points {
		if math.Abs(dot(normal, sub(point.Position, origin))) > hullGeomEps {
			return false
		}
	}
	return true
}

func (b *ConvexHullIncrementalBuilder) preparePendingLocked() {
	if b.admitted < len(b.points) {
		for i := b.admitted; i < len(b.points); i++ {
			b.points[i].Pending = true
			b.pending = append(b.pending, i)
		}
		b.admitted = len(b.points)
	}
	b.registerPendingLocked(false, false)
}

func (b *ConvexHullIncrementalBuilder) registerPendingLocked(consumeNoVisible, enforcePointBudget bool) {
	limit := -1
	if enforcePointBudget {
		limit = b.cfg.MaxPointsPerBuild
	}
	for _, index := range append([]int{}, b.pending...) {
		if index < 0 || index >= len(b.points) || !b.points[index].Pending {
			continue
		}
		faceID, kind := b.classifyPointLocked(index)
		switch kind {
		case pointVisible:
			b.points[index].Coplanar = false
			b.points[index].Conflicts = []int{faceID}
		case pointCoplanar:
			b.points[index].Coplanar = true
			b.points[index].Conflicts = []int{faceID}
		default:
			b.points[index].Coplanar = false
			b.points[index].Conflicts = []int{}
			if consumeNoVisible && (limit < 0 || b.consumed < limit) {
				b.consumePointLocked(index)
			}
		}
	}
}

func (b *ConvexHullIncrementalBuilder) classifyPointLocked(index int) (int, pointKind) {
	p := b.points[index].Position
	for i := range b.faces {
		face := b.faces[i]
		if signedFaceDistance(face, p, b.points) > hullGeomEps {
			return face.ID, pointVisible
		}
	}
	for i := range b.faces {
		face := b.faces[i]
		if math.Abs(signedFaceDistance(face, p, b.points)) <= hullGeomEps &&
			pointInTriangle(p, b.points[face.Vertices[0]].Position, b.points[face.Vertices[1]].Position, b.points[face.Vertices[2]].Position) {
			return face.ID, pointCoplanar
		}
	}
	return -1, pointInterior
}

func (b *ConvexHullIncrementalBuilder) stepCoreLocked(enforcePointBudget bool) (int, error) {
	if enforcePointBudget && b.consumed >= b.cfg.MaxPointsPerBuild {
		return -1, nil
	}
	if len(b.pending) == 0 {
		return -1, nil
	}

	candidate := -1
	for _, index := range b.pending {
		if len(b.points[index].Conflicts) > 0 {
			candidate = index
			break
		}
	}
	if candidate < 0 {
		candidate = b.pending[0]
	}

	visible := make([]HullFace, 0, len(b.faces))
	for i := range b.faces {
		if signedFaceDistance(b.faces[i], b.points[candidate].Position, b.points) > hullGeomEps {
			visible = append(visible, b.faces[i])
		}
	}
	edges := b.horizonEdgesLocked(visible)
	cost := len(visible) + len(edges)
	if cost > b.cfg.MaxFacesPerPoint {
		b.deferred = candidate
		return -1, ErrWeldBudget
	}

	if len(visible) > 0 {
		b.removeFacesLocked(visible)
		for _, edge := range edges {
			b.addWedgeFaceLocked(edge, candidate)
		}
	}
	b.consumePointLocked(candidate)
	b.deferred = -1

	b.registerPendingLocked(true, enforcePointBudget)
	return candidate, nil
}

func (b *ConvexHullIncrementalBuilder) horizonEdgesLocked(visible []HullFace) []hullEdge {
	type edgeAccumulator struct {
		count int
		from  int
		to    int
	}
	byKey := make(map[[2]int]edgeAccumulator, len(visible)*3)
	for _, face := range visible {
		for i := 0; i < 3; i++ {
			from := face.Vertices[i]
			to := face.Vertices[(i+1)%3]
			key := [2]int{from, to}
			if from > to {
				key[0], key[1] = to, from
			}
			accumulator := byKey[key]
			if accumulator.count == 0 {
				accumulator.from = from
				accumulator.to = to
			}
			accumulator.count++
			byKey[key] = accumulator
		}
	}

	edges := make([]hullEdge, 0, len(byKey))
	for key, accumulator := range byKey {
		if accumulator.count != 1 {
			continue
		}
		edges = append(edges, hullEdge{from: accumulator.from, to: accumulator.to, key: key})
	}
	sort.Slice(edges, func(i, j int) bool {
		if edges[i].key[0] != edges[j].key[0] {
			return edges[i].key[0] < edges[j].key[0]
		}
		return edges[i].key[1] < edges[j].key[1]
	})
	return edges
}

func (b *ConvexHullIncrementalBuilder) removeFacesLocked(remove []HullFace) {
	ids := make(map[int]bool, len(remove))
	for _, face := range remove {
		ids[face.ID] = true
	}
	kept := make([]HullFace, 0, len(b.faces)-len(remove))
	for _, face := range b.faces {
		if !ids[face.ID] {
			kept = append(kept, face)
		}
	}
	b.faces = kept
}

func (b *ConvexHullIncrementalBuilder) addWedgeFaceLocked(edge hullEdge, candidate int) {
	face, ok := b.makeOutwardFaceLocked([3]int{edge.from, edge.to, candidate}, b.inside)
	if !ok {
		return
	}
	face.ID = b.nextFaceID
	b.nextFaceID++
	b.faces = append(b.faces, face)
}

func (b *ConvexHullIncrementalBuilder) makeOutwardFaceLocked(triangle [3]int, interior Vec3) (HullFace, bool) {
	a := b.points[triangle[0]].Position
	c := b.points[triangle[1]].Position
	d := b.points[triangle[2]].Position
	normal := cross(sub(c, a), sub(d, a))
	length := norm(normal)
	if length <= hullGeomEps {
		return HullFace{}, false
	}
	normal = Vec3{X: normal.X / length, Y: normal.Y / length, Z: normal.Z / length}
	mid := Vec3{X: (a.X + c.X + d.X) / 3, Y: (a.Y + c.Y + d.Y) / 3, Z: (a.Z + c.Z + d.Z) / 3}
	if dot(normal, sub(mid, interior)) < 0 {
		triangle[1], triangle[2] = triangle[2], triangle[1]
		normal = Vec3{X: -normal.X, Y: -normal.Y, Z: -normal.Z}
	}
	return HullFace{Vertices: triangle, Normal: normal}, true
}

func (b *ConvexHullIncrementalBuilder) consumePointLocked(index int) {
	b.points[index].Pending = false
	b.points[index].Conflicts = []int{}
	position := sort.SearchInts(b.pending, index)
	if position < len(b.pending) && b.pending[position] == index {
		copy(b.pending[position:], b.pending[position+1:])
		b.pending = b.pending[:len(b.pending)-1]
	}
	b.consumed++
}

func (b *ConvexHullIncrementalBuilder) statsLocked() HullStats {
	deferred := 0
	if b.deferred >= 0 {
		deferred = 1
	}
	return HullStats{
		Points:    len(b.points),
		Faces:     len(b.faces),
		Pending:   len(b.pending),
		Consumed:  b.consumed,
		Deferred:  deferred,
		Built:     b.built,
		Candidate: b.candidateLocked(),
	}
}

func (b *ConvexHullIncrementalBuilder) candidateLocked() int {
	for _, index := range b.pending {
		if len(b.points[index].Conflicts) > 0 {
			return index
		}
	}
	if len(b.pending) > 0 {
		return b.pending[0]
	}
	return b.admitted
}

type pointKind int

const (
	pointInterior pointKind = iota
	pointVisible
	pointCoplanar
)

type hullEdge struct {
	from int
	to   int
	key  [2]int
}

func finiteVec(v Vec3) bool {
	return !math.IsNaN(v.X) && !math.IsInf(v.X, 0) &&
		!math.IsNaN(v.Y) && !math.IsInf(v.Y, 0) &&
		!math.IsNaN(v.Z) && !math.IsInf(v.Z, 0)
}

func signedFaceDistance(face HullFace, p Vec3, points []HullPoint) float64 {
	origin := points[face.Vertices[0]].Position
	return dot(face.Normal, sub(p, origin))
}

func signedTetraVolume(a, b, c, d Vec3) float64 {
	return dot(cross(sub(b, a), sub(c, a)), sub(d, a))
}

func pointInTriangle(p, a, b, c Vec3) bool {
	ap := sub(p, a)
	bp := sub(p, b)
	cp := sub(p, c)
	n := cross(sub(b, a), sub(c, a))
	nLen2 := dot(n, n)
	if nLen2 <= hullGeomEps*hullGeomEps {
		return false
	}
	tol := hullGeomEps * nLen2
	if dot(cross(ap, bp), n) < -tol {
		return false
	}
	if dot(cross(bp, cp), n) < -tol {
		return false
	}
	if dot(cross(cp, ap), n) < -tol {
		return false
	}
	return true
}

func sub(a, b Vec3) Vec3 {
	return Vec3{X: a.X - b.X, Y: a.Y - b.Y, Z: a.Z - b.Z}
}

func cross(a, b Vec3) Vec3 {
	return Vec3{
		X: a.Y*b.Z - a.Z*b.Y,
		Y: a.Z*b.X - a.X*b.Z,
		Z: a.X*b.Y - a.Y*b.X,
	}
}

func dot(a, b Vec3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func norm(v Vec3) float64 {
	return math.Sqrt(dot(v, v))
}

func unit(v Vec3) Vec3 {
	l := norm(v)
	if l == 0 {
		return Vec3{}
	}
	return Vec3{X: v.X / l, Y: v.Y / l, Z: v.Z / l}
}

func validateHullSnapshot(snap hullSnapshot) error {
	if snap.Version != hullSnapshotVersion {
		return ErrBadSnapshot
	}
	if snap.Admitted < 0 || snap.Admitted > len(snap.Points) {
		return ErrBadSnapshot
	}
	if snap.NextFaceID < 0 {
		return ErrBadSnapshot
	}
	if snap.Consumed < 0 || snap.Consumed > len(snap.Points) {
		return ErrBadSnapshot
	}
	if snap.Deferred < -1 || snap.Deferred >= len(snap.Points) {
		return ErrBadSnapshot
	}
	if !finiteVec(snap.Inside) {
		return ErrBadSnapshot
	}
	if !snap.Seeded && (snap.Built || len(snap.Faces) != 0 || snap.NextFaceID != 0 || snap.Consumed != 0) {
		return ErrBadSnapshot
	}
	if snap.Seeded && !snap.Built {
		return ErrBadSnapshot
	}

	pendingSet := make(map[int]bool, len(snap.Pending))
	for i, index := range snap.Pending {
		if index < 0 || index >= len(snap.Points) {
			return ErrBadSnapshot
		}
		if i > 0 && snap.Pending[i-1] >= index {
			return ErrBadSnapshot
		}
		pendingSet[index] = true
	}
	if snap.Cursor < 0 || snap.Cursor > len(snap.Points) {
		return ErrBadSnapshot
	}
	expectedCursor := snap.Admitted
	for _, index := range snap.Pending {
		if len(snap.Points[index].Conflicts) > 0 {
			expectedCursor = index
			break
		}
	}
	if expectedCursor == snap.Admitted && len(snap.Pending) > 0 {
		expectedCursor = snap.Pending[0]
	}
	if snap.Cursor != expectedCursor {
		return ErrBadSnapshot
	}

	faceIDs := make(map[int]bool, len(snap.Faces))
	maxFaceID := -1
	for i, face := range snap.Faces {
		if face.ID < 0 || faceIDs[face.ID] {
			return ErrBadSnapshot
		}
		if i > 0 && snap.Faces[i-1].ID >= face.ID {
			return ErrBadSnapshot
		}
		faceIDs[face.ID] = true
		if face.ID > maxFaceID {
			maxFaceID = face.ID
		}
		for j, vertex := range face.Vertices {
			if vertex < 0 || vertex >= len(snap.Points) {
				return ErrBadSnapshot
			}
			if j > 0 && vertex == face.Vertices[j-1] {
				return ErrBadSnapshot
			}
		}
		if face.Vertices[0] == face.Vertices[2] {
			return ErrBadSnapshot
		}
		if !finiteVec(face.Normal) || math.Abs(norm(face.Normal)-1) > 1e-6 {
			return ErrBadSnapshot
		}
	}
	if maxFaceID >= 0 && snap.NextFaceID <= maxFaceID {
		return ErrBadSnapshot
	}

	for i, point := range snap.Points {
		if point.Index != i || !finiteVec(point.Position) {
			return ErrBadSnapshot
		}
		if point.Pending != pendingSet[i] {
			return ErrBadSnapshot
		}
		for j, conflict := range point.Conflicts {
			if !faceIDs[conflict] {
				return ErrBadSnapshot
			}
			if j > 0 && point.Conflicts[j-1] >= conflict {
				return ErrBadSnapshot
			}
		}
		if !point.Pending && len(point.Conflicts) != 0 {
			return ErrBadSnapshot
		}
	}
	return nil
}
