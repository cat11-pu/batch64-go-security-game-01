package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while starting an escort, advancing frames, moving the
// escorted object and restoring a snapshot.
var (
	ErrInvalidSetup         = errors.New("invalid escort setup")
	ErrEscortActive         = errors.New("escort already active")
	ErrEscortFinished       = errors.New("escort already finished")
	ErrNoEscort             = errors.New("no escort started")
	ErrCheckpointOutOfOrder = errors.New("checkpoint out of order")
	ErrOutsideCheckpoint    = errors.New("object outside checkpoint range")
	ErrEscortStrayed        = errors.New("escort object strayed")
	ErrInvalidDamage        = errors.New("invalid damage amount")
	ErrBadSnapshot          = errors.New("malformed escort snapshot")
)

// Position is a grid coordinate in the escor area.
type Position struct {
	X int
	Y int
}

// Checkpoint is one ordered waypoint the escorted object must reach.
type Checkpoint struct {
	ID       string
	Position Position
}

// EscortConfig carries the radii and budgets that bound one escort.
type EscortConfig struct {
	StrayRadius      int
	WaitFrameBudget  int
	MaxCheckpoints   int
	ObjectMaxHP      int
	CheckpointRadius int
}

// EscortState is the lifecycle phase of the current escort.
type EscortState string

const (
	EscortIdle      EscortState = "idle"
	EscortFollowing EscortState = "following"
	EscortWaiting   EscortState = "waiting"
	EscortCompleted EscortState = "completed"
	EscortFailed    EscortState = "failed"
)

// FrameInput carries everything the warden settles in one logical frame.
type FrameInput struct {
	Player   Position
	Damage   int
	Activate string
}

// EscortStatus is the observable state after a frame or at rest.
type EscortStatus struct {
	EscortID         string
	State            EscortState
	Frame            int
	Progress         int
	CheckpointCount  int
	NextCheckpointID string
	ObjectHP         int
	ObjectPosition   Position
	PlayerPosition   Position
	WaitFrames       int
	FailureReason    string
}

// EscortStats aggregates counters over the life of the warden.
type EscortStats struct {
	Frames          int
	Activations     int
	WaitFramesTotal int
	DamageTaken     int
	Failures        int
}

// EscortCheckpointWarden owns one escort run: its checkpoint order, the
// object position, the stray-wait counter and the failure rollback.
type EscortCheckpointWarden struct {
	cfg EscortConfig
}

// NewEscortCheckpointWarden builds a warden with the given budgets.
func NewEscortCheckpointWarden(cfg EscortConfig) *EscortCheckpointWarden {
	return &EscortCheckpointWarden{cfg: cfg}
}

// Config returns the budgets the warden was built with.
func (w *EscortCheckpointWarden) Config() EscortConfig {
	return w.cfg
}

// StartEscort begins a fresh escort with an ordered checkpoint sequence.
func (w *EscortCheckpointWarden) StartEscort(escortID string, start Position, checkpoints []Checkpoint) error {
	return errNotImplemented
}

// PlaceObject moves the escorted object to a grid position.
func (w *EscortCheckpointWarden) PlaceObject(pos Position) error {
	return errNotImplemented
}

// AdvanceFrame settles damage, stray waiting and one activation request for a
// single logical frame.
func (w *EscortCheckpointWarden) AdvanceFrame(in FrameInput) (EscortStatus, error) {
	return EscortStatus{}, errNotImplemented
}

// PendingCheckpoint reports the next checkpoint that must be activated.
func (w *EscortCheckpointWarden) PendingCheckpoint() (Checkpoint, bool) {
	return Checkpoint{}, false
}

// Status reports the current escort state.
func (w *EscortCheckpointWarden) Status() EscortStatus {
	return EscortStatus{}
}

// Frame reports the number of settled logical frames.
func (w *EscortCheckpointWarden) Frame() int {
	return 0
}

// Stats reports the counters accumulated by the warden.
func (w *EscortCheckpointWarden) Stats() EscortStats {
	return EscortStats{}
}

// Snapshot exports the whole escort run.
func (w *EscortCheckpointWarden) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole escort run from a snapshot.
func (w *EscortCheckpointWarden) Restore(data []byte) error {
	return errNotImplemented
}
