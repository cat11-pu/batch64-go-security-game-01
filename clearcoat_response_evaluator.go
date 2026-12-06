package task

import "errors"

var errNotImplemented = errors.New("not implemented")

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
	cfg CoatConfig
}

// NewClearcoatResponseEvaluator builds an empty evaluator with the given
// roughness floor and per frame budget.
func NewClearcoatResponseEvaluator(cfg CoatConfig) *ClearcoatResponseEvaluator {
	return &ClearcoatResponseEvaluator{cfg: cfg}
}

// Config returns the configuration the evaluator was built with.
func (e *ClearcoatResponseEvaluator) Config() CoatConfig {
	return e.cfg
}

// RegisterMaterial adds one material. Registering an existing name is
// rejected and never overwrites the stored parameters.
func (e *ClearcoatResponseEvaluator) RegisterMaterial(m CoatMaterial) error {
	return errNotImplemented
}

// RemoveMaterial removes one material and its last response.
func (e *ClearcoatResponseEvaluator) RemoveMaterial(name string) error {
	return errNotImplemented
}

// Material returns a copy of one registered material.
func (e *ClearcoatResponseEvaluator) Material(name string) (CoatMaterial, bool) {
	return CoatMaterial{}, false
}

// BlendNormal mixes the geometric normal and the clearcoat normal with the
// registered clearcoat normal strength and returns a unit vector.
func (e *ClearcoatResponseEvaluator) BlendNormal(name string, geometric, coat Vec3) (Vec3, error) {
	return Vec3{}, errNotImplemented
}

// FresnelWeight returns the clearcoat Fresnel weight for one incidence
// cosine.
func (e *ClearcoatResponseEvaluator) FresnelWeight(name string, cosTheta float64) (float64, error) {
	return 0, errNotImplemented
}

// Evaluate evaluates one shading sample for one material.
func (e *ClearcoatResponseEvaluator) Evaluate(sample CoatSample) (CoatResponse, error) {
	return CoatResponse{}, errNotImplemented
}

// EvaluateFrame evaluates up to the configured number of material entries and
// keeps the last response of skipped entries.
func (e *ClearcoatResponseEvaluator) EvaluateFrame(samples []CoatSample) ([]CoatResponse, error) {
	return nil, errNotImplemented
}

// LastResponse returns the last response of one material.
func (e *ClearcoatResponseEvaluator) LastResponse(name string) (CoatResponse, bool) {
	return CoatResponse{}, false
}

// Stats reports material and evaluation counters.
func (e *ClearcoatResponseEvaluator) Stats() CoatStats {
	return CoatStats{}
}

// Snapshot exports materials, normal weights, last responses and frame
// counters.
func (e *ClearcoatResponseEvaluator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole evaluator state from a snapshot.
func (e *ClearcoatResponseEvaluator) Restore(data []byte) error {
	return errNotImplemented
}

// Reset clears materials, last responses and counters but keeps the
// configuration.
func (e *ClearcoatResponseEvaluator) Reset() error {
	return errNotImplemented
}
