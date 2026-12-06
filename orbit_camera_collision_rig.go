package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"sync"
)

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
	mu sync.RWMutex

	cfg           CameraConfig
	target        Vec3
	initialTarget Vec3
	profile       []ArmSample

	yaw      float64
	pitch    float64
	desired  float64
	actual   float64
	frame    int
	clearRun int
	stats    CameraStats
}

// NewOrbitCameraCollisionRig builds an orbit camera around one target.
func NewOrbitCameraCollisionRig(cfg CameraConfig, target Vec3) *OrbitCameraCollisionRig {
	start := clampDistance(cfg, cfg.StartDistance)
	return &OrbitCameraCollisionRig{
		cfg:           cfg,
		target:        target,
		initialTarget: target,
		desired:       start,
		actual:        start,
	}
}

// Config returns the camera limits the rig was built with.
func (r *OrbitCameraCollisionRig) Config() CameraConfig {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cfg
}

// SetTarget moves the orbit target.
func (r *OrbitCameraCollisionRig) SetTarget(target Vec3) error {
	if !finite(target.X) || !finite(target.Y) || !finite(target.Z) {
		return ErrInvalidInput
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.target = target
	return nil
}

// SetObstructionProfile replaces the whole along arm obstruction table.
func (r *OrbitCameraCollisionRig) SetObstructionProfile(samples []ArmSample) error {
	replacement := append([]ArmSample(nil), samples...)
	if !validProfile(replacement) {
		return ErrInvalidProfile
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.profile = replacement
	return nil
}

// ApplyInput accumulates one frame of yaw, pitch and zoom input.
func (r *OrbitCameraCollisionRig) ApplyInput(in OrbitInput) error {
	if !finite(in.YawDelta) || !finite(in.PitchDelta) || !finite(in.ZoomDelta) {
		return ErrInvalidInput
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	r.yaw += in.YawDelta
	r.pitch = clampPitch(r.cfg, r.pitch+in.PitchDelta)
	r.desired = clampDistance(r.cfg, r.desired+in.ZoomDelta)
	if r.actual > r.desired {
		r.actual = r.desired
	}
	return nil
}

// Tick advances one frame and returns the resulting camera state.
func (r *OrbitCameraCollisionRig) Tick() (CameraState, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.yaw = normalizeYaw(r.yaw)
	r.pitch = clampPitch(r.cfg, r.pitch)
	if r.actual > r.desired {
		r.actual = r.desired
	}

	r.frame++
	r.stats.Frames++
	r.retractOrExtend()
	return r.cameraState(), nil
}

// State returns the current camera state.
func (r *OrbitCameraCollisionRig) State() CameraState {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.cameraState()
}

// ArmDirection returns the unit direction from the target to the camera.
func (r *OrbitCameraCollisionRig) ArmDirection() Vec3 {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return direction(r.yaw, r.pitch)
}

// EyePosition returns the camera position for the current actual arm length.
func (r *OrbitCameraCollisionRig) EyePosition() Vec3 {
	r.mu.RLock()
	defer r.mu.RUnlock()

	dir := direction(r.yaw, r.pitch)
	return Vec3{
		X: r.target.X + dir.X*r.actual,
		Y: r.target.Y + dir.Y*r.actual,
		Z: r.target.Z + dir.Z*r.actual,
	}
}

// Stats reports frame, retraction, extension and sampling counters.
func (r *OrbitCameraCollisionRig) Stats() CameraStats {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.stats
}

// Snapshot exports angles, arm lengths, the clear run, the target and the
// obstruction table.
func (r *OrbitCameraCollisionRig) Snapshot() ([]byte, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	payload := snapshotPayload{
		Config:        r.cfg,
		Target:        r.target,
		InitialTarget: r.initialTarget,
		State:         r.cameraState(),
		Stats:         r.stats,
		Profile:       append([]ArmSample(nil), r.profile...),
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(body)
	envelope := snapshotEnvelope{
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  body,
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole rig state from a snapshot.
func (r *OrbitCameraCollisionRig) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if hex.EncodeToString(sum[:]) != envelope.Checksum {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(envelope.Payload, &payload); err != nil {
		return ErrBadSnapshot
	}
	if !validSnapshot(payload) {
		return ErrBadSnapshot
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = payload.Config
	r.target = payload.Target
	r.initialTarget = payload.InitialTarget
	r.yaw = payload.State.Yaw
	r.pitch = payload.State.Pitch
	r.desired = payload.State.Desired
	r.actual = payload.State.Actual
	r.clearRun = payload.State.ClearRun
	r.frame = payload.State.Frame
	r.stats = payload.Stats
	r.profile = append([]ArmSample(nil), payload.Profile...)
	return nil
}

// Reset returns the rig to its post construction state and keeps the
// obstruction table.
func (r *OrbitCameraCollisionRig) Reset() error {
	r.mu.Lock()
	defer r.mu.Unlock()

	start := clampDistance(r.cfg, r.cfg.StartDistance)
	r.target = r.initialTarget
	r.yaw = 0
	r.pitch = 0
	r.desired = start
	r.actual = start
	r.frame = 0
	r.clearRun = 0
	r.stats = CameraStats{}
	return nil
}

func (r *OrbitCameraCollisionRig) retractOrExtend() {
	maxSamples := r.cfg.MaxSamples
	if maxSamples < 0 {
		maxSamples = 0
	}
	spacing := r.cfg.SampleSpacing
	if !finite(spacing) || spacing <= 0 {
		spacing = 0
	}

	hit := false
	var hitDistance float64
	for i := 0; i < maxSamples; i++ {
		distance := float64(i+1) * spacing
		if distance > r.desired {
			break
		}
		r.stats.SamplesTaken++
		if i < len(r.profile) {
			sample := r.profile[i]
			if sample.Hit && sample.Distance <= distance {
				hit = true
				hitDistance = sample.Distance
				break
			}
		}
	}

	if hit {
		r.clearRun = 0
		next := retractionDistance(r.cfg, hitDistance)
		if next < r.actual {
			r.actual = next
			r.stats.Retractions++
		}
		return
	}

	r.clearRun++
	budgetIncomplete := float64(maxSamples)*spacing < r.desired
	if budgetIncomplete {
		r.stats.BudgetStops++
		return
	}
	if r.clearRun < r.cfg.ClearFrames || r.actual >= r.desired {
		return
	}
	if !finite(r.cfg.ExtendStep) || r.cfg.ExtendStep <= 0 {
		return
	}

	next := math.Min(r.desired, r.actual+r.cfg.ExtendStep)
	if next > r.actual {
		r.actual = next
		r.stats.Extensions++
	}
}

func (r *OrbitCameraCollisionRig) cameraState() CameraState {
	return CameraState{
		Yaw:      r.yaw,
		Pitch:    r.pitch,
		Desired:  r.desired,
		Actual:   r.actual,
		Frame:    r.frame,
		ClearRun: r.clearRun,
	}
}

func direction(yaw, pitch float64) Vec3 {
	yawRadians := yaw * math.Pi / 180
	pitchRadians := pitch * math.Pi / 180
	cosPitch := math.Cos(pitchRadians)
	return Vec3{
		X: cosPitch * math.Sin(yawRadians),
		Y: math.Sin(pitchRadians),
		Z: cosPitch * math.Cos(yawRadians),
	}
}

func retractionDistance(cfg CameraConfig, hitDistance float64) float64 {
	if hitDistance <= cfg.MinClearance {
		return math.Max(cfg.MinClearance, cfg.MinDistance)
	}
	distance := hitDistance - cfg.MinClearance
	if distance < 0 {
		return 0
	}
	return distance
}

func clampPitch(cfg CameraConfig, pitch float64) float64 {
	low, high := cfg.MinPitch, cfg.MaxPitch
	if low > high {
		low, high = high, low
	}
	if pitch < low {
		return low
	}
	if pitch > high {
		return high
	}
	return pitch
}

func clampDistance(cfg CameraConfig, distance float64) float64 {
	low, high := cfg.MinDistance, cfg.MaxDistance
	if low > high {
		low, high = high, low
	}
	if distance < low {
		return low
	}
	if distance > high {
		return high
	}
	return distance
}

func normalizeYaw(yaw float64) float64 {
	yaw = math.Mod(yaw, 360)
	if yaw < 0 {
		yaw += 360
	}
	if yaw == 0 {
		return 0
	}
	return yaw
}

func finite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

func validProfile(samples []ArmSample) bool {
	for _, sample := range samples {
		if !finite(sample.Distance) {
			return false
		}
		if sample.Hit && sample.Distance <= 0 {
			return false
		}
	}
	return true
}

const snapshotVersion = 1

type snapshotEnvelope struct {
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

type snapshotPayload struct {
	Config        CameraConfig `json:"config"`
	Target        Vec3         `json:"target"`
	InitialTarget Vec3         `json:"initial_target"`
	State         CameraState  `json:"state"`
	Stats         CameraStats  `json:"stats"`
	Profile       []ArmSample  `json:"profile"`
}

func validSnapshot(payload snapshotPayload) bool {
	return validConfig(payload.Config) &&
		finitePoint(payload.Target) &&
		finitePoint(payload.InitialTarget) &&
		validState(payload.State) &&
		validStats(payload.Stats) &&
		validProfile(payload.Profile)
}

func validConfig(cfg CameraConfig) bool {
	return finite(cfg.MinPitch) &&
		finite(cfg.MaxPitch) &&
		finite(cfg.MinDistance) &&
		finite(cfg.MaxDistance) &&
		finite(cfg.StartDistance) &&
		finite(cfg.SampleSpacing) &&
		finite(cfg.MinClearance) &&
		finite(cfg.ExtendStep)
}

func finitePoint(point Vec3) bool {
	return finite(point.X) && finite(point.Y) && finite(point.Z)
}

func validState(state CameraState) bool {
	return finite(state.Yaw) &&
		finite(state.Pitch) &&
		finite(state.Desired) &&
		finite(state.Actual) &&
		state.Frame >= 0 &&
		state.ClearRun >= 0
}

func validStats(stats CameraStats) bool {
	return stats.Frames >= 0 &&
		stats.Retractions >= 0 &&
		stats.Extensions >= 0 &&
		stats.SamplesTaken >= 0 &&
		stats.BudgetStops >= 0
}
