package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
)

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

// PartitionStats reports the registered faces and the committed layout counters.
type PartitionStats struct {
	Faces        int
	Layers       int
	Edges        int
	MergedLayers int
	Committed    bool
}

const (
	snapshotMagic   = "gsb/batch64-go-game-render-10/transparent-layer-partitioner"
	snapshotVersion = 1
)

type overlapGraph struct {
	ids           []int
	adj           map[int]map[int]struct{}
	components    [][]int
	oddComponents [][]int
	edgeCount     int
}

type layerBucket struct {
	ids     []int
	members map[int]struct{}
}

type partitionResult struct {
	layout       LayerLayout
	layerOf      map[int]int
	mergedLayers int
}

type snapshotFace struct {
	ID        int     `json:"id"`
	MinX      float64 `json:"min_x"`
	MinY      float64 `json:"min_y"`
	MaxX      float64 `json:"max_x"`
	MaxY      float64 `json:"max_y"`
	DepthNear float64 `json:"depth_near"`
	DepthFar  float64 `json:"depth_far"`
}

type snapshotLayout struct {
	Layers    [][]int  `json:"layers"`
	Reasons   []string `json:"reasons"`
	EdgeCount int      `json:"edge_count"`
}

type snapshotPayload struct {
	Magic        string         `json:"magic"`
	Version      int            `json:"version"`
	Faces        []snapshotFace `json:"faces"`
	Layout       snapshotLayout `json:"layout"`
	Committed    bool           `json:"committed"`
	MergedLayers int            `json:"merged_layers"`
}

// TransparentLayerPartitioner owns transparent faces, their overlap graph and
// the committed layer layout.
type TransparentLayerPartitioner struct {
	mu           sync.Mutex
	cfg          LayerConfig
	faces        map[int]TransparentFace
	committed    bool
	layout       LayerLayout
	layerOf      map[int]int
	mergedLayers int
}

// NewTransparentLayerPartitioner builds an empty partitioner with the caps.
func NewTransparentLayerPartitioner(cfg LayerConfig) *TransparentLayerPartitioner {
	return &TransparentLayerPartitioner{
		cfg:     cfg,
		faces:   make(map[int]TransparentFace),
		layerOf: make(map[int]int),
	}
}

// Config returns the configuration the partitioner was built with.
func (p *TransparentLayerPartitioner) Config() LayerConfig {
	return p.cfg
}

// AddFace registers one transparent face.
func (p *TransparentLayerPartitioner) AddFace(f TransparentFace) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !validTransparentFace(f) {
		return ErrInvalidRequest
	}
	if _, exists := p.faces[f.ID]; exists {
		return ErrFaceExists
	}
	p.faces[f.ID] = f
	return nil
}

// RemoveFace drops one registered face.
func (p *TransparentLayerPartitioner) RemoveFace(id int) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if _, exists := p.faces[id]; !exists {
		return ErrFaceMissing
	}
	delete(p.faces, id)
	return nil
}

// Face returns one registered face.
func (p *TransparentLayerPartitioner) Face(id int) (TransparentFace, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	face, ok := p.faces[id]
	return face, ok
}

// FaceCount returns how many faces are registered.
func (p *TransparentLayerPartitioner) FaceCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()

	return len(p.faces)
}

// Overlaps reports whether two faces share an overlap edge.
func (p *TransparentLayerPartitioner) Overlaps(a, b int) (bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	faceA, ok := p.faces[a]
	if !ok {
		return false, ErrFaceMissing
	}
	faceB, ok := p.faces[b]
	if !ok {
		return false, ErrFaceMissing
	}
	if a == b {
		return false, nil
	}
	return facesOverlap(faceA, faceB), nil
}

// Build computes the overlap graph, assigns layers and commits the result.
func (p *TransparentLayerPartitioner) Build() (LayerLayout, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	result, err := partitionLayers(p.cfg, p.faces)
	if err != nil {
		return LayerLayout{}, err
	}

	p.layout = cloneLayout(result.layout)
	p.layerOf = result.layerOf
	p.mergedLayers = result.mergedLayers
	p.committed = true

	return cloneLayout(result.layout), nil
}

// Layout returns the committed layer table.
func (p *TransparentLayerPartitioner) Layout() LayerLayout {
	p.mu.Lock()
	defer p.mu.Unlock()

	return cloneLayout(p.layout)
}

// LayerOf returns the committed layer of one face.
func (p *TransparentLayerPartitioner) LayerOf(faceID int) (int, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.committed {
		return 0, false
	}
	layer, ok := p.layerOf[faceID]
	return layer, ok
}

// Stats reports faces, edges and the committed layout counters.
func (p *TransparentLayerPartitioner) Stats() PartitionStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	return PartitionStats{
		Faces:        len(p.faces),
		Layers:       len(p.layout.Layers),
		Edges:        p.layout.EdgeCount,
		MergedLayers: p.mergedLayers,
		Committed:    p.committed,
	}
}

// Snapshot exports faces, the committed layout and merge reasons.
func (p *TransparentLayerPartitioner) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	ids := sortedFaceIDs(p.faces)
	faces := make([]snapshotFace, 0, len(ids))
	for _, id := range ids {
		face := p.faces[id]
		faces = append(faces, snapshotFace{
			ID:        face.ID,
			MinX:      face.MinX,
			MinY:      face.MinY,
			MaxX:      face.MaxX,
			MaxY:      face.MaxY,
			DepthNear: face.DepthNear,
			DepthFar:  face.DepthFar,
		})
	}

	layout := p.layout
	if layout.Layers == nil {
		layout.Layers = [][]int{}
	}
	if layout.Reasons == nil {
		layout.Reasons = []string{}
	}

	payload := snapshotPayload{
		Magic:        snapshotMagic,
		Version:      snapshotVersion,
		Faces:        faces,
		Committed:    p.committed,
		MergedLayers: p.mergedLayers,
		Layout: snapshotLayout{
			Layers:    layout.Layers,
			Reasons:   layout.Reasons,
			EdgeCount: layout.EdgeCount,
		},
	}
	return json.Marshal(payload)
}

// Restore replaces the whole partitioner state from a snapshot.
func (p *TransparentLayerPartitioner) Restore(data []byte) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}

	faces, layout, mergedLayers, err := validateSnapshot(payload)
	if err != nil {
		return err
	}

	layerOf := make(map[int]int)
	for layerIndex, layer := range layout.Layers {
		for _, faceID := range layer {
			layerOf[faceID] = layerIndex
		}
	}

	p.faces = faces
	p.layout = layout
	p.layerOf = layerOf
	p.mergedLayers = mergedLayers
	p.committed = payload.Committed
	return nil
}

func validTransparentFace(face TransparentFace) bool {
	return face.ID > 0 &&
		face.MinX < face.MaxX &&
		face.MinY < face.MaxY &&
		face.DepthNear < face.DepthFar
}

func (cfg LayerConfig) valid() bool {
	return cfg.MaxFacesPerLayer > 0 && cfg.MaxLayers > 0
}

func strictRectanglesOverlap(a, b TransparentFace) bool {
	return a.MinX < b.MaxX &&
		b.MinX < a.MaxX &&
		a.MinY < b.MaxY &&
		b.MinY < a.MaxY
}

func strictDepthIntervalsOverlap(a, b TransparentFace) bool {
	return a.DepthNear < b.DepthFar && b.DepthNear < a.DepthFar
}

func facesOverlap(a, b TransparentFace) bool {
	return strictRectanglesOverlap(a, b) && strictDepthIntervalsOverlap(a, b)
}

func sortedFaceIDs(faces map[int]TransparentFace) []int {
	ids := make([]int, 0, len(faces))
	for id := range faces {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids
}

func cloneLayout(layout LayerLayout) LayerLayout {
	cloned := LayerLayout{EdgeCount: layout.EdgeCount}
	if layout.Layers != nil {
		cloned.Layers = make([][]int, len(layout.Layers))
		for index, layer := range layout.Layers {
			if layer != nil {
				cloned.Layers[index] = append([]int(nil), layer...)
			}
		}
	}
	if layout.Reasons != nil {
		cloned.Reasons = append([]string(nil), layout.Reasons...)
	}
	return cloned
}

func buildOverlapGraph(ids []int, faces map[int]TransparentFace) overlapGraph {
	graph := overlapGraph{
		ids: append([]int(nil), ids...),
		adj: make(map[int]map[int]struct{}, len(ids)),
	}
	for _, id := range ids {
		graph.adj[id] = make(map[int]struct{})
	}

	for i := 0; i < len(ids); i++ {
		for j := i + 1; j < len(ids); j++ {
			a := ids[i]
			b := ids[j]
			if facesOverlap(faces[a], faces[b]) {
				graph.adj[a][b] = struct{}{}
				graph.adj[b][a] = struct{}{}
				graph.edgeCount++
			}
		}
	}

	graph.components = connectedComponents(graph)
	graph.oddComponents = findOddComponents(graph)
	return graph
}

func graphNeighbors(graph overlapGraph, id int) []int {
	neighbors := make([]int, 0, len(graph.adj[id]))
	for neighbor := range graph.adj[id] {
		neighbors = append(neighbors, neighbor)
	}
	sort.Ints(neighbors)
	return neighbors
}

func connectedComponents(graph overlapGraph) [][]int {
	visited := make(map[int]bool)
	components := make([][]int, 0)

	for _, start := range graph.ids {
		if visited[start] {
			continue
		}

		component := make([]int, 0)
		queue := []int{start}
		visited[start] = true

		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]
			component = append(component, id)

			for _, neighbor := range graphNeighbors(graph, id) {
				if !visited[neighbor] {
					visited[neighbor] = true
					queue = append(queue, neighbor)
				}
			}
		}

		sort.Ints(component)
		components = append(components, component)
	}
	return components
}

func findOddComponents(graph overlapGraph) [][]int {
	oddComponents := make([][]int, 0)

	for _, component := range graph.components {
		color := make(map[int]int, len(component))
		containsOddCycle := false
		start := component[0]
		color[start] = 0
		queue := []int{start}

		for len(queue) > 0 {
			id := queue[0]
			queue = queue[1:]

			for _, neighbor := range graphNeighbors(graph, id) {
				neighborColor, visited := color[neighbor]
				if !visited {
					color[neighbor] = color[id] ^ 1
					queue = append(queue, neighbor)
					continue
				}
				if neighborColor == color[id] {
					containsOddCycle = true
				}
			}
		}

		if containsOddCycle {
			oddComponents = append(oddComponents, append([]int(nil), component...))
		}
	}
	return oddComponents
}

func mergeReason(component []int, layer int) string {
	ids := make([]string, len(component))
	for index, id := range component {
		ids[index] = strconv.Itoa(id)
	}
	return fmt.Sprintf(
		"odd-length overlap cycle in connected component [%s]; merged %d faces into layer %d",
		strings.Join(ids, ","),
		len(component),
		layer,
	)
}

func partitionLayers(cfg LayerConfig, faces map[int]TransparentFace) (partitionResult, error) {
	if !cfg.valid() {
		return partitionResult{}, ErrInvalidConfig
	}

	ids := sortedFaceIDs(faces)
	graph := buildOverlapGraph(ids, faces)

	oddGroupByFace := make(map[int][]int)
	for _, component := range graph.oddComponents {
		group := append([]int(nil), component...)
		for _, id := range group {
			oddGroupByFace[id] = group
		}
	}

	order := append([]int(nil), ids...)
	sort.Slice(order, func(i, j int) bool {
		left := order[i]
		right := order[j]
		leftDegree := len(graph.adj[left])
		rightDegree := len(graph.adj[right])
		if leftDegree != rightDegree {
			return leftDegree > rightDegree
		}
		return left < right
	})

	buckets := make([]*layerBucket, 0)
	layerOf := make(map[int]int, len(ids))
	assigned := make(map[int]bool, len(ids))
	reasons := make([]string, 0)
	mergedLayers := make(map[int]struct{})

	addToLayer := func(layerIndex int, id int) {
		bucket := buckets[layerIndex]
		bucket.ids = append(bucket.ids, id)
		bucket.members[id] = struct{}{}
		layerOf[id] = layerIndex
		assigned[id] = true
	}

	for _, id := range order {
		if assigned[id] {
			continue
		}

		if group, isOddComponent := oddGroupByFace[id]; isOddComponent {
			if len(group) > cfg.MaxFacesPerLayer {
				return partitionResult{}, ErrLayerLimit
			}

			targetLayer := -1
			for layerIndex, bucket := range buckets {
				if len(bucket.ids)+len(group) <= cfg.MaxFacesPerLayer {
					targetLayer = layerIndex
					break
				}
			}

			if targetLayer == -1 {
				if len(buckets) >= cfg.MaxLayers {
					return partitionResult{}, ErrLayerLimit
				}
				targetLayer = len(buckets)
				buckets = append(buckets, &layerBucket{members: make(map[int]struct{})})
			}

			for _, groupID := range group {
				if _, exists := buckets[targetLayer].members[groupID]; exists {
					continue
				}
				addToLayer(targetLayer, groupID)
			}

			mergedLayers[targetLayer] = struct{}{}
			reasons = append(reasons, mergeReason(group, targetLayer))
			continue
		}

		targetLayer := -1
		for layerIndex, bucket := range buckets {
			if len(bucket.ids) >= cfg.MaxFacesPerLayer {
				continue
			}

			hasConflict := false
			for existing := range bucket.members {
				if _, connected := graph.adj[id][existing]; connected {
					hasConflict = true
					break
				}
			}
			if !hasConflict {
				targetLayer = layerIndex
				break
			}
		}

		if targetLayer == -1 {
			if len(buckets) >= cfg.MaxLayers {
				return partitionResult{}, ErrLayerLimit
			}
			targetLayer = len(buckets)
			buckets = append(buckets, &layerBucket{members: make(map[int]struct{})})
		}

		addToLayer(targetLayer, id)
	}

	layers := make([][]int, 0, len(buckets))
	for _, bucket := range buckets {
		sort.Ints(bucket.ids)
		layers = append(layers, append([]int(nil), bucket.ids...))
	}

	return partitionResult{
		layout: LayerLayout{
			Layers:    layers,
			Reasons:   reasons,
			EdgeCount: graph.edgeCount,
		},
		layerOf:      layerOf,
		mergedLayers: len(mergedLayers),
	}, nil
}

func validateSnapshot(payload snapshotPayload) (map[int]TransparentFace, LayerLayout, int, error) {
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion {
		return nil, LayerLayout{}, 0, ErrBadSnapshot
	}

	faces := make(map[int]TransparentFace, len(payload.Faces))
	for _, storedFace := range payload.Faces {
		face := TransparentFace{
			ID:        storedFace.ID,
			MinX:      storedFace.MinX,
			MinY:      storedFace.MinY,
			MaxX:      storedFace.MaxX,
			MaxY:      storedFace.MaxY,
			DepthNear: storedFace.DepthNear,
			DepthFar:  storedFace.DepthFar,
		}
		if !validTransparentFace(face) {
			return nil, LayerLayout{}, 0, ErrBadSnapshot
		}
		if _, exists := faces[face.ID]; exists {
			return nil, LayerLayout{}, 0, ErrBadSnapshot
		}
		faces[face.ID] = face
	}

	if payload.Layout.EdgeCount < 0 || payload.MergedLayers < 0 {
		return nil, LayerLayout{}, 0, ErrBadSnapshot
	}
	if payload.MergedLayers > len(payload.Layout.Layers) {
		return nil, LayerLayout{}, 0, ErrBadSnapshot
	}

	layout := LayerLayout{EdgeCount: payload.Layout.EdgeCount}
	seenInLayers := make(map[int]struct{})
	if payload.Layout.Layers != nil {
		layout.Layers = make([][]int, len(payload.Layout.Layers))
		for layerIndex, storedLayer := range payload.Layout.Layers {
			if storedLayer == nil {
				continue
			}

			layer := append([]int(nil), storedLayer...)
			for index, faceID := range layer {
				if faceID <= 0 {
					return nil, LayerLayout{}, 0, ErrBadSnapshot
				}
				if index > 0 && layer[index-1] >= faceID {
					return nil, LayerLayout{}, 0, ErrBadSnapshot
				}
				if _, duplicate := seenInLayers[faceID]; duplicate {
					return nil, LayerLayout{}, 0, ErrBadSnapshot
				}
				seenInLayers[faceID] = struct{}{}
			}
			layout.Layers[layerIndex] = layer
		}
	}

	if payload.Layout.Reasons != nil {
		layout.Reasons = append([]string(nil), payload.Layout.Reasons...)
		for _, reason := range layout.Reasons {
			if reason == "" {
				return nil, LayerLayout{}, 0, ErrBadSnapshot
			}
		}
	}

	return faces, layout, payload.MergedLayers, nil
}
