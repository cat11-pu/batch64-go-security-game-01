package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while driving the orbit camera and moving its state across
// snapshots.
var (
	ErrInvalidInput   = errors.New("invalid input")
	ErrInvalidProfile = errors.New("invalid obstruction profile")
	ErrBadSnapshot    = errors.New("malformed camera snapshot")
)

// Vec3 is one point or direction in world space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// CameraConfig carries the pitch range, the arm range and the occlusion
// sampling and extension parameters of one orbit camera.
type CameraConfig struct {
	MinPitch      float64
	MaxPitch      float64
	MinDistance   float64
	MaxDistance   float64
	StartDistance float64
	SampleSpacing float64
	MaxSamples    int
	MinClearance  float64
	ExtendStep    float64
	ClearFrames   int
}

// OrbitInput is one frame of accumulated camera input.
type OrbitInput struct {
	YawDelta   float64
	PitchDelta float64
	ZoomDelta  float64
}

// CameraState is the observable orbit camera state after one frame.
type CameraState struct {
	Yaw      float64
	Pitch    float64
	Desired  float64
	Actual   float64
	Frame    int
	ClearRun int
}

// ArmSample is one obstruction depth probe along the camera arm. The slice
// position defines the along arm sample distance.
type ArmSample struct {
	Distance float64
	Hit      bool
}

// CameraStats reports how many frames, retractions, extensions and samples the
// rig has produced.
type CameraStats struct {
	Frames       int
	Retractions  int
	Extensions   int
	SamplesTaken int
	BudgetStops  int
}

// OrbitCameraCollisionRig owns the orbit angles, the desired and actual arm
// lengths and the obstruction sampling table.
type OrbitCameraCollisionRig struct {
	cfg CameraConfig
}

// NewOrbitCameraCollisionRig builds an orbit camera around one target.
func NewOrbitCameraCollisionRig(cfg CameraConfig, target Vec3) *OrbitCameraCollisionRig {
	return &OrbitCameraCollisionRig{cfg: cfg}
}

// Config returns the camera limits the rig was built with.
func (r *OrbitCameraCollisionRig) Config() CameraConfig {
	return r.cfg
}

// SetTarget moves the orbit target.
func (r *OrbitCameraCollisionRig) SetTarget(target Vec3) error {
	return errNotImplemented
}

// SetObstructionProfile replaces the whole along arm obstruction table.
func (r *OrbitCameraCollisionRig) SetObstructionProfile(samples []ArmSample) error {
	return errNotImplemented
}

// ApplyInput accumulates one frame of yaw, pitch and zoom input.
func (r *OrbitCameraCollisionRig) ApplyInput(in OrbitInput) error {
	return errNotImplemented
}

// Tick advances one frame and returns the resulting camera state.
func (r *OrbitCameraCollisionRig) Tick() (CameraState, error) {
	return CameraState{}, errNotImplemented
}

// State returns the current camera state.
func (r *OrbitCameraCollisionRig) State() CameraState {
	return CameraState{}
}

// ArmDirection returns the unit direction from the target to the camera.
func (r *OrbitCameraCollisionRig) ArmDirection() Vec3 {
	return Vec3{}
}

// EyePosition returns the camera position for the current actual arm length.
func (r *OrbitCameraCollisionRig) EyePosition() Vec3 {
	return Vec3{}
}

// Stats reports frame, retraction, extension and sampling counters.
func (r *OrbitCameraCollisionRig) Stats() CameraStats {
	return CameraStats{}
}

// Snapshot exports angles, arm lengths, the clear run, the target and the
// obstruction table.
func (r *OrbitCameraCollisionRig) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole rig state from a snapshot.
func (r *OrbitCameraCollisionRig) Restore(data []byte) error {
	return errNotImplemented
}

// Reset returns the rig to its post construction state and keeps the
// obstruction table.
func (r *OrbitCameraCollisionRig) Reset() error {
	return errNotImplemented
}
