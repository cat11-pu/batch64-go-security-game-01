package task

import (
	"encoding/json"
	"errors"
	"strings"
)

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

	started        bool
	escortID       string
	startPosition  Position
	checkpoints    []Checkpoint
	frame          int
	progress       int
	objectHP       int
	objectPosition Position
	playerPosition Position
	waitFrames     int
	state          EscortState
	failureReason  string
	stats          EscortStats
}

const escortSnapshotMagic = "escort-checkpoint-warden.v1"

// NewEscortCheckpointWarden builds a warden with the given budgets.
func NewEscortCheckpointWarden(cfg EscortConfig) *EscortCheckpointWarden {
	return &EscortCheckpointWarden{cfg: cfg, state: EscortIdle}
}

// Config returns the budgets the warden was built with.
func (w *EscortCheckpointWarden) Config() EscortConfig {
	return w.cfg
}

// StartEscort begins a fresh escort with an ordered checkpoint sequence.
func (w *EscortCheckpointWarden) StartEscort(escortID string, start Position, checkpoints []Checkpoint) error {
	if w.isActive() {
		return ErrEscortActive
	}
	if !validEscortSetup(w.cfg, escortID, checkpoints) {
		return ErrInvalidSetup
	}

	w.started = true
	w.escortID = escortID
	w.startPosition = start
	w.checkpoints = append([]Checkpoint(nil), checkpoints...)
	w.frame = 0
	w.progress = 0
	w.objectHP = w.cfg.ObjectMaxHP
	w.objectPosition = start
	w.playerPosition = start
	w.waitFrames = 0
	w.state = EscortFollowing
	w.failureReason = ""

	return nil
}

// PlaceObject moves the escorted object to a grid position.
func (w *EscortCheckpointWarden) PlaceObject(pos Position) error {
	if !w.started {
		return ErrNoEscort
	}

	switch w.state {
	case EscortFollowing:
		w.objectPosition = pos
		return nil
	case EscortWaiting:
		return ErrEscortStrayed
	case EscortCompleted, EscortFailed:
		return ErrEscortFinished
	default:
		return ErrNoEscort
	}
}

// AdvanceFrame settles damage, stray waiting and one activation request for a
// single logical frame.
func (w *EscortCheckpointWarden) AdvanceFrame(in FrameInput) (EscortStatus, error) {
	if !w.started {
		return w.Status(), ErrNoEscort
	}
	if w.state == EscortCompleted || w.state == EscortFailed {
		return w.Status(), ErrEscortFinished
	}
	if in.Damage < 0 {
		return w.Status(), ErrInvalidDamage
	}

	w.frame++
	w.stats.Frames++
	w.playerPosition = in.Player

	beforeHP := w.objectHP
	if in.Damage >= w.objectHP {
		w.objectHP = 0
	} else {
		w.objectHP -= in.Damage
	}
	w.stats.DamageTaken += beforeHP - w.objectHP
	if w.objectHP <= 0 && (beforeHP > 0 || in.Damage > 0) {
		w.fail(escortFailureDefeated)
		return w.Status(), nil
	}

	if manhattan(w.playerPosition, w.objectPosition) > int64(w.cfg.StrayRadius) {
		w.state = EscortWaiting
		w.waitFrames++
		w.stats.WaitFramesTotal++
		if w.waitFrames > w.cfg.WaitFrameBudget {
			w.fail(escortFailureStrayed)
			return w.Status(), nil
		}
	} else {
		w.state = EscortFollowing
		w.waitFrames = 0
	}

	if in.Activate != "" {
		if w.state == EscortWaiting {
			return w.Status(), ErrEscortStrayed
		}
		if w.progress >= len(w.checkpoints) {
			return w.Status(), ErrEscortFinished
		}

		next := w.checkpoints[w.progress]
		if in.Activate != next.ID {
			return w.Status(), ErrCheckpointOutOfOrder
		}
		if manhattan(w.objectPosition, next.Position) > int64(w.cfg.CheckpointRadius) {
			return w.Status(), ErrOutsideCheckpoint
		}

		nextProgress := w.progress + 1
		w.progress = nextProgress
		w.objectPosition = next.Position
		w.stats.Activations++
		if w.progress == len(w.checkpoints) {
			w.state = EscortCompleted
			w.waitFrames = 0
		}
	}

	return w.Status(), nil
}

// PendingCheckpoint reports the next checkpoint that must be activated.
func (w *EscortCheckpointWarden) PendingCheckpoint() (Checkpoint, bool) {
	if !w.started || w.state == EscortCompleted || w.state == EscortFailed ||
		w.progress < 0 || w.progress >= len(w.checkpoints) {
		return Checkpoint{}, false
	}
	return w.checkpoints[w.progress], true
}

// Status reports the current escort state.
func (w *EscortCheckpointWarden) Status() EscortStatus {
	status := EscortStatus{
		EscortID:        w.escortID,
		State:           w.state,
		Frame:           w.frame,
		Progress:        w.progress,
		CheckpointCount: len(w.checkpoints),
		ObjectHP:        w.objectHP,
		ObjectPosition:  w.objectPosition,
		PlayerPosition:  w.playerPosition,
		WaitFrames:      w.waitFrames,
		FailureReason:   w.failureReason,
	}
	if pending, ok := w.PendingCheckpoint(); ok {
		status.NextCheckpointID = pending.ID
	}
	return status
}

// Frame reports the number of settled logical frames.
func (w *EscortCheckpointWarden) Frame() int {
	return w.frame
}

// Stats reports the counters accumulated by the warden.
func (w *EscortCheckpointWarden) Stats() EscortStats {
	return w.stats
}

// Snapshot exports the whole escort run.
func (w *EscortCheckpointWarden) Snapshot() ([]byte, error) {
	snap := escortSnapshot{
		Magic:          escortSnapshotMagic,
		Started:        w.started,
		EscortID:       w.escortID,
		StartPosition:  w.startPosition,
		Checkpoints:    append([]Checkpoint(nil), w.checkpoints...),
		Frame:          w.frame,
		Progress:       w.progress,
		ObjectHP:       w.objectHP,
		ObjectPosition: w.objectPosition,
		PlayerPosition: w.playerPosition,
		WaitFrames:     w.waitFrames,
		State:          w.state,
		FailureReason:  w.failureReason,
		Stats:          w.stats,
	}
	return json.Marshal(snap)
}

// Restore replaces the whole escort run from a snapshot.
func (w *EscortCheckpointWarden) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snap escortSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return ErrBadSnapshot
	}
	if !validEscortSnapshot(&snap) {
		return ErrBadSnapshot
	}

	w.started = snap.Started
	w.escortID = snap.EscortID
	w.startPosition = snap.StartPosition
	w.checkpoints = append([]Checkpoint(nil), snap.Checkpoints...)
	w.frame = snap.Frame
	w.progress = snap.Progress
	w.objectHP = snap.ObjectHP
	w.objectPosition = snap.ObjectPosition
	w.playerPosition = snap.PlayerPosition
	w.waitFrames = snap.WaitFrames
	w.state = snap.State
	w.failureReason = snap.FailureReason
	w.stats = snap.Stats
	return nil
}

const (
	escortFailureStrayed  = "strayed"
	escortFailureDefeated = "defeated"
)

type escortSnapshot struct {
	Magic          string       `json:"magic"`
	Started        bool         `json:"started"`
	EscortID       string       `json:"escort_id"`
	StartPosition  Position     `json:"start_position"`
	Checkpoints    []Checkpoint `json:"checkpoints"`
	Frame          int          `json:"frame"`
	Progress       int          `json:"progress"`
	ObjectHP       int          `json:"object_hp"`
	ObjectPosition Position     `json:"object_position"`
	PlayerPosition Position     `json:"player_position"`
	WaitFrames     int          `json:"wait_frames"`
	State          EscortState  `json:"state"`
	FailureReason  string       `json:"failure_reason"`
	Stats          EscortStats  `json:"stats"`
}

func (w *EscortCheckpointWarden) isActive() bool {
	return w.started && (w.state == EscortFollowing || w.state == EscortWaiting)
}

func (w *EscortCheckpointWarden) fail(reason string) {
	w.state = EscortFailed
	w.failureReason = reason
	w.stats.Failures++

	if reason != escortFailureDefeated {
		return
	}
	if w.progress > 0 {
		w.progress--
	}
	if w.progress > 0 {
		w.objectPosition = w.checkpoints[w.progress-1].Position
	} else {
		w.objectPosition = w.startPosition
	}
}

func validEscortSetup(cfg EscortConfig, escortID string, checkpoints []Checkpoint) bool {
	if strings.TrimSpace(escortID) == "" || len(checkpoints) == 0 {
		return false
	}
	if len(checkpoints) > cfg.MaxCheckpoints {
		return false
	}

	seen := make(map[string]struct{}, len(checkpoints))
	for _, checkpoint := range checkpoints {
		if strings.TrimSpace(checkpoint.ID) == "" {
			return false
		}
		if _, exists := seen[checkpoint.ID]; exists {
			return false
		}
		seen[checkpoint.ID] = struct{}{}
	}
	return true
}

func validEscortSnapshot(snap *escortSnapshot) bool {
	if snap.Magic != escortSnapshotMagic {
		return false
	}
	if !nonNegativeStats(snap.Stats) {
		return false
	}
	if !snap.Started {
		return snap.State == EscortIdle && snap.EscortID == "" &&
			len(snap.Checkpoints) == 0 && snap.Frame == 0 && snap.Progress == 0 &&
			snap.ObjectHP == 0 && snap.WaitFrames == 0 && snap.FailureReason == ""
	}
	if strings.TrimSpace(snap.EscortID) == "" || len(snap.Checkpoints) == 0 ||
		snap.Frame < 0 || snap.Progress < 0 || snap.Progress > len(snap.Checkpoints) ||
		snap.ObjectHP < 0 || snap.WaitFrames < 0 {
		return false
	}
	if !validCheckpointIDs(snap.Checkpoints) {
		return false
	}

	switch snap.State {
	case EscortFollowing:
		return snap.Progress < len(snap.Checkpoints) && snap.WaitFrames == 0 && snap.FailureReason == ""
	case EscortWaiting:
		return snap.Progress < len(snap.Checkpoints) && snap.WaitFrames > 0 && snap.FailureReason == ""
	case EscortCompleted:
		return snap.Progress == len(snap.Checkpoints) && snap.WaitFrames == 0 && snap.FailureReason == ""
	case EscortFailed:
		return snap.Progress < len(snap.Checkpoints) &&
			(snap.FailureReason == escortFailureStrayed || snap.FailureReason == escortFailureDefeated)
	default:
		return false
	}
}

func validCheckpointIDs(checkpoints []Checkpoint) bool {
	seen := make(map[string]struct{}, len(checkpoints))
	for _, checkpoint := range checkpoints {
		if strings.TrimSpace(checkpoint.ID) == "" {
			return false
		}
		if _, exists := seen[checkpoint.ID]; exists {
			return false
		}
		seen[checkpoint.ID] = struct{}{}
	}
	return true
}

func nonNegativeStats(stats EscortStats) bool {
	return stats.Frames >= 0 && stats.Activations >= 0 && stats.WaitFramesTotal >= 0 &&
		stats.DamageTaken >= 0 && stats.Failures >= 0
}

func manhattan(a, b Position) int64 {
	dx := int64(a.X) - int64(b.X)
	if dx < 0 {
		dx = -dx
	}
	dy := int64(a.Y) - int64(b.Y)
	if dy < 0 {
		dy = -dy
	}
	return dx + dy
}
