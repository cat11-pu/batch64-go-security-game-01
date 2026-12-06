package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"sync"
)

// Errors reported while registering materials and evaluating clearcoat
// responses.
var (
	ErrInvalidMaterial  = errors.New("invalid material")
	ErrMaterialExists   = errors.New("material already registered")
	ErrMaterialNotFound = errors.New("material not found")
	ErrInvalidSample    = errors.New("invalid shading sample")
	ErrBadSnapshot      = errors.New("malformed clearcoat snapshot")
)

// Vec3 is one direction in world space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// RGB is one linear color value.
type RGB struct {
	R float64
	G float64
	B float64
}

// CoatMaterial carries the base layer and clearcoat layer parameters of one
// material.
type CoatMaterial struct {
	Name               string
	BaseColor          RGB
	CoatColor          RGB
	BaseRoughness      float64
	CoatRoughness      float64
	CoatNormalStrength float64
	CoatF0             float64
}

// CoatSample is one shading sample for one registered material.
type CoatSample struct {
	Material        string
	GeometricNormal Vec3
	CoatNormal      Vec3
	ViewDir         Vec3
}

// CoatResponse is the two layer response of one material entry.
type CoatResponse struct {
	Material    string
	BaseReflect RGB
	CoatReflect RGB
	BaseDiffuse RGB
	BaseWidth   float64
	CoatWidth   float64
	Energy      float64
	Updated     bool
}

// CoatConfig carries the clearcoat roughness floor and the per frame material
// entry budget.
type CoatConfig struct {
	MinCoatRoughness     float64
	MaxMaterialsPerFrame int
}

// CoatStats reports registered materials, evaluations and budget skips.
type CoatStats struct {
	Materials        int
	Evaluations      int
	Frame            int
	FrameEvaluations int
	BudgetSkipped    int
}

// ClearcoatResponseEvaluator owns the registered materials, the normal blend
// weights and the last response of every material.
type ClearcoatResponseEvaluator struct {
	mu               sync.Mutex
	cfg              CoatConfig
	materials        map[string]CoatMaterial
	normalWeights    map[string]float64
	last             map[string]CoatResponse
	evaluations      int
	frame            int
	frameEvaluations int
	budgetSkipped    int
}

// NewClearcoatResponseEvaluator builds an empty evaluator with the given
// roughness floor and per frame budget.
func NewClearcoatResponseEvaluator(cfg CoatConfig) *ClearcoatResponseEvaluator {
	return &ClearcoatResponseEvaluator{
		cfg:           cfg,
		materials:     make(map[string]CoatMaterial),
		normalWeights: make(map[string]float64),
		last:          make(map[string]CoatResponse),
	}
}

// Config returns the configuration the evaluator was built with.
func (e *ClearcoatResponseEvaluator) Config() CoatConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// RegisterMaterial adds one material. Registering an existing name is
// rejected and never overwrites the stored parameters.
func (e *ClearcoatResponseEvaluator) RegisterMaterial(m CoatMaterial) error {
	if !validMaterial(m) {
		return ErrInvalidMaterial
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.materials[m.Name]; exists {
		return ErrMaterialExists
	}
	e.materials[m.Name] = m
	e.normalWeights[m.Name] = m.CoatNormalStrength
	return nil
}

// RemoveMaterial removes one material and its last response.
func (e *ClearcoatResponseEvaluator) RemoveMaterial(name string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, exists := e.materials[name]; !exists {
		return ErrMaterialNotFound
	}
	delete(e.materials, name)
	delete(e.normalWeights, name)
	delete(e.last, name)
	return nil
}

// Material returns a copy of one registered material.
func (e *ClearcoatResponseEvaluator) Material(name string) (CoatMaterial, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, ok := e.materials[name]
	return m, ok
}

// BlendNormal mixes the geometric normal and the clearcoat normal with the
// registered clearcoat normal strength and returns a unit vector.
func (e *ClearcoatResponseEvaluator) BlendNormal(name string, geometric, coat Vec3) (Vec3, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	m, ok := e.materials[name]
	if !ok {
		return Vec3{}, ErrMaterialNotFound
	}
	geometric, ok = normalizeVec(geometric)
	if !ok {
		return Vec3{}, ErrInvalidSample
	}
	coat, ok = normalizeVec(coat)
	if !ok {
		return Vec3{}, ErrInvalidSample
	}
	return blendNormal(geometric, coat, e.normalWeightLocked(name, m)), nil
}

// FresnelWeight returns the clearcoat Fresnel weight for one incidence
// cosine.
func (e *ClearcoatResponseEvaluator) FresnelWeight(name string, cosTheta float64) (float64, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, ok := e.materials[name]
	if !ok {
		return 0, ErrMaterialNotFound
	}
	return fresnelWeight(m.CoatF0, cosTheta), nil
}

// Evaluate evaluates one shading sample for one material.
func (e *ClearcoatResponseEvaluator) Evaluate(sample CoatSample) (CoatResponse, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.evaluateLocked(sample)
}

// EvaluateFrame evaluates up to the configured number of material entries and
// keeps the last response of skipped entries.
func (e *ClearcoatResponseEvaluator) EvaluateFrame(samples []CoatSample) ([]CoatResponse, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.frame++
	e.frameEvaluations = 0
	responses := make([]CoatResponse, 0, len(samples))
	for _, sample := range samples {
		if e.frameEvaluations >= e.cfg.MaxMaterialsPerFrame {
			skipped := e.skippedResponseLocked(sample.Material)
			responses = append(responses, skipped)
			e.budgetSkipped++
			continue
		}

		response, err := e.evaluateLocked(sample)
		responses = append(responses, response)
		if err != nil {
			return responses, err
		}
		e.frameEvaluations++
	}
	return responses, nil
}

// LastResponse returns the last response of one material.
func (e *ClearcoatResponseEvaluator) LastResponse(name string) (CoatResponse, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	response, ok := e.last[name]
	return response, ok
}

// Stats reports material and evaluation counters.
func (e *ClearcoatResponseEvaluator) Stats() CoatStats {
	e.mu.Lock()
	defer e.mu.Unlock()
	return CoatStats{
		Materials:        len(e.materials),
		Evaluations:      e.evaluations,
		Frame:            e.frame,
		FrameEvaluations: e.frameEvaluations,
		BudgetSkipped:    e.budgetSkipped,
	}
}

type coatSnapshot struct {
	Format           string             `json:"format"`
	Version          int                `json:"version"`
	Config           CoatConfig         `json:"config"`
	Materials        []CoatMaterial     `json:"materials"`
	NormalWeights    map[string]float64 `json:"normal_weights"`
	LastResponses    []CoatResponse     `json:"last_responses"`
	Evaluations      int                `json:"evaluations"`
	Frame            int                `json:"frame"`
	FrameEvaluations int                `json:"frame_evaluations"`
	BudgetSkipped    int                `json:"budget_skipped"`
}

const (
	coatSnapshotFormat  = "clearcoat_response_evaluator"
	coatSnapshotVersion = 1
)

// Snapshot exports materials, normal weights, last responses and frame
// counters.
func (e *ClearcoatResponseEvaluator) Snapshot() ([]byte, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	state := coatSnapshot{
		Format:           coatSnapshotFormat,
		Version:          coatSnapshotVersion,
		Config:           e.cfg,
		Materials:        make([]CoatMaterial, 0, len(e.materials)),
		NormalWeights:    make(map[string]float64, len(e.normalWeights)),
		LastResponses:    make([]CoatResponse, 0, len(e.last)),
		Evaluations:      e.evaluations,
		Frame:            e.frame,
		FrameEvaluations: e.frameEvaluations,
		BudgetSkipped:    e.budgetSkipped,
	}
	names := make([]string, 0, len(e.materials))
	for name := range e.materials {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		state.Materials = append(state.Materials, e.materials[name])
		state.NormalWeights[name] = e.normalWeights[name]
		if response, ok := e.last[name]; ok {
			state.LastResponses = append(state.LastResponses, response)
		}
	}
	return json.Marshal(state)
}

// Restore replaces the whole evaluator state from a snapshot.
func (e *ClearcoatResponseEvaluator) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var state coatSnapshot
	if err := json.Unmarshal(data, &state); err != nil {
		return ErrBadSnapshot
	}
	if state.Format != coatSnapshotFormat || state.Version != coatSnapshotVersion {
		return ErrBadSnapshot
	}
	if state.Evaluations < 0 || state.Frame < 0 || state.FrameEvaluations < 0 || state.BudgetSkipped < 0 {
		return ErrBadSnapshot
	}

	materials := make(map[string]CoatMaterial, len(state.Materials))
	for _, material := range state.Materials {
		if !validMaterial(material) {
			return ErrBadSnapshot
		}
		if _, exists := materials[material.Name]; exists {
			return ErrBadSnapshot
		}
		materials[material.Name] = material
	}
	if len(state.NormalWeights) != len(materials) {
		return ErrBadSnapshot
	}
	for name := range materials {
		weight, ok := state.NormalWeights[name]
		if !ok || !unitValue(weight) {
			return ErrBadSnapshot
		}
	}
	last := make(map[string]CoatResponse, len(state.LastResponses))
	for _, response := range state.LastResponses {
		if _, exists := materials[response.Material]; !exists {
			return ErrBadSnapshot
		}
		if _, exists := last[response.Material]; exists {
			return ErrBadSnapshot
		}
		if !validResponse(response) {
			return ErrBadSnapshot
		}
		last[response.Material] = response
	}

	e.mu.Lock()
	defer e.mu.Unlock()
	e.cfg = state.Config
	e.materials = materials
	e.normalWeights = state.NormalWeights
	e.last = last
	e.evaluations = state.Evaluations
	e.frame = state.Frame
	e.frameEvaluations = state.FrameEvaluations
	e.budgetSkipped = state.BudgetSkipped
	return nil
}

// Reset clears materials, last responses and counters but keeps the
// configuration.
func (e *ClearcoatResponseEvaluator) Reset() error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.materials = make(map[string]CoatMaterial)
	e.normalWeights = make(map[string]float64)
	e.last = make(map[string]CoatResponse)
	e.evaluations = 0
	e.frame = 0
	e.frameEvaluations = 0
	e.budgetSkipped = 0
	return nil
}

func (e *ClearcoatResponseEvaluator) evaluateLocked(sample CoatSample) (CoatResponse, error) {
	material, ok := e.materials[sample.Material]
	if !ok {
		return CoatResponse{}, ErrMaterialNotFound
	}

	view, ok := normalizeVec(sample.ViewDir)
	if !ok {
		return CoatResponse{}, ErrInvalidSample
	}
	geometric, ok := normalizeVec(sample.GeometricNormal)
	if !ok {
		return CoatResponse{}, ErrInvalidSample
	}
	coat, ok := normalizeVec(sample.CoatNormal)
	if !ok {
		return CoatResponse{}, ErrInvalidSample
	}

	coatNormal := blendNormal(geometric, coat, e.normalWeightLocked(sample.Material, material))
	weight := fresnelWeight(material.CoatF0, dot(view, coatNormal))
	baseWeight := 1 - weight

	response := CoatResponse{
		Material:    sample.Material,
		BaseReflect: scaleRGB(material.BaseColor, baseWeight),
		CoatReflect: scaleRGB(material.CoatColor, weight),
		BaseDiffuse: material.BaseColor,
		BaseWidth:   material.BaseRoughness,
		CoatWidth:   math.Max(material.CoatRoughness, e.cfg.MinCoatRoughness),
		Energy:      clamp01(weight + baseWeight),
		Updated:     true,
	}
	e.last[sample.Material] = response
	e.evaluations++
	return response, nil
}

func (e *ClearcoatResponseEvaluator) normalWeightLocked(name string, material CoatMaterial) float64 {
	if weight, ok := e.normalWeights[name]; ok {
		return weight
	}
	return material.CoatNormalStrength
}

func (e *ClearcoatResponseEvaluator) skippedResponseLocked(name string) CoatResponse {
	if response, ok := e.last[name]; ok {
		response.Updated = false
		return response
	}
	return CoatResponse{Material: name, Updated: false}
}

func validMaterial(material CoatMaterial) bool {
	if material.Name == "" {
		return false
	}
	return unitValue(material.BaseColor.R) &&
		unitValue(material.BaseColor.G) &&
		unitValue(material.BaseColor.B) &&
		unitValue(material.CoatColor.R) &&
		unitValue(material.CoatColor.G) &&
		unitValue(material.CoatColor.B) &&
		unitValue(material.BaseRoughness) &&
		unitValue(material.CoatRoughness) &&
		unitValue(material.CoatNormalStrength) &&
		unitValue(material.CoatF0)
}

func validResponse(response CoatResponse) bool {
	return response.Material != "" &&
		unitValue(response.BaseReflect.R) &&
		unitValue(response.BaseReflect.G) &&
		unitValue(response.BaseReflect.B) &&
		unitValue(response.CoatReflect.R) &&
		unitValue(response.CoatReflect.G) &&
		unitValue(response.CoatReflect.B) &&
		unitValue(response.BaseDiffuse.R) &&
		unitValue(response.BaseDiffuse.G) &&
		unitValue(response.BaseDiffuse.B) &&
		unitValue(response.Energy) &&
		!math.IsNaN(response.BaseWidth) &&
		!math.IsNaN(response.CoatWidth)
}

func unitValue(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

func normalizeVec(vector Vec3) (Vec3, bool) {
	lengthSquared := vector.X*vector.X + vector.Y*vector.Y + vector.Z*vector.Z
	if lengthSquared == 0 || math.IsNaN(lengthSquared) || math.IsInf(lengthSquared, 0) {
		return Vec3{}, false
	}
	length := math.Sqrt(lengthSquared)
	if math.IsInf(length, 0) || length == 0 {
		return Vec3{}, false
	}
	vector.X /= length
	vector.Y /= length
	vector.Z /= length
	if math.IsNaN(vector.X) || math.IsNaN(vector.Y) || math.IsNaN(vector.Z) ||
		math.IsInf(vector.X, 0) || math.IsInf(vector.Y, 0) || math.IsInf(vector.Z, 0) {
		return Vec3{}, false
	}
	return vector, true
}

// blendNormal intentionally treats the coat normal as a perturbation direction
// added to the geometric normal with the registered strength, then normalizes
// the result. The endpoints are exact so a zero strength leaves the geometric
// normal and a unit strength uses the coat normal itself.
func blendNormal(geometric, coat Vec3, strength float64) Vec3 {
	if strength <= 0 {
		return geometric
	}
	if strength >= 1 {
		return coat
	}
	blended := Vec3{
		X: geometric.X + coat.X*strength,
		Y: geometric.Y + coat.Y*strength,
		Z: geometric.Z + coat.Z*strength,
	}
	normalized, ok := normalizeVec(blended)
	if !ok {
		return geometric
	}
	return normalized
}

func fresnelWeight(coatF0, cosTheta float64) float64 {
	if math.IsNaN(cosTheta) || cosTheta <= 0 {
		return 1
	}
	if cosTheta > 1 {
		cosTheta = 1
	}
	weight := coatF0 + (1-coatF0)*math.Pow(1-cosTheta, 5)
	return clamp01(weight)
}

func dot(a, b Vec3) float64 {
	return a.X*b.X + a.Y*b.Y + a.Z*b.Z
}

func scaleRGB(color RGB, factor float64) RGB {
	return RGB{
		R: clamp01(color.R * factor),
		G: clamp01(color.G * factor),
		B: clamp01(color.B * factor),
	}
}

func clamp01(value float64) float64 {
	if math.IsNaN(value) {
		return 0
	}
	if value < 0 {
		return 0
	}
	if value > 1 {
		return 1
	}
	return value
}
