package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while opening rounds, registering participants, uploading
// masks and excluding dropouts.
var (
	ErrInvalidRequest       = errors.New("invalid request")
	ErrRoundExists          = errors.New("round already exists")
	ErrRoundNotFound        = errors.New("round not found")
	ErrRoundClosed          = errors.New("round is closed")
	ErrParticipantExists    = errors.New("participant already registered")
	ErrParticipantLimit     = errors.New("participant budget exhausted")
	ErrParticipantNotFound  = errors.New("participant not registered")
	ErrDimensionLimit       = errors.New("vector dimension exceeded")
	ErrInvalidVector        = errors.New("vector length does not match the round dimension")
	ErrAlreadySubmitted     = errors.New("participant already submitted")
	ErrDropoutLimit         = errors.New("dropout budget exhausted")
	ErrRoundIncomplete      = errors.New("round still has open participants")
	ErrSeedMismatch         = errors.New("pairwise seed does not match")
	ErrDropoutUnrecoverable = errors.New("dropout masks cannot be removed")
	ErrBadSnapshot          = errors.New("malformed aggregation snapshot")
)

// Round state names used by AggregationRound.State.
const (
	RoundOpen       AggregationState = "open"
	RoundMasked     AggregationState = "masked"
	RoundAggregated AggregationState = "aggregated"
	RoundAborted    AggregationState = "aborted"
)

// AggregationConfig carries the bounds applied to one round.
type AggregationConfig struct {
	MaxParticipants int
	MaxDimension    int
	MaxDropouts     int
}

// AggregationState is the state of one round.
type AggregationState string

// AggregationRound reports the public view of one round. Aggregate is only
// populated once the round has been aggregated.
type AggregationRound struct {
	ID           string
	Dimension    int
	State        AggregationState
	Participants []string
	Submitted    int
	Dropped      int
	Aggregate    []int64
}

// AggregationStats reports round and submission counts.
type AggregationStats struct {
	Rounds      int
	Open        int
	Masked      int
	Aggregated  int
	Aborted     int
	Submissions int
}

// SecureAggregationMaskRegistry owns the rounds, the registered participant
// sets, the uploaded masked vectors and the dropout seeds.
type SecureAggregationMaskRegistry struct {
	cfg    AggregationConfig
	rounds map[string]*aggregationRound
	stats  AggregationStats
	mu     sync.Mutex
}

type aggregationRound struct {
	id         string
	dimension  int
	state      AggregationState
	order      []string
	registered map[string]bool
	masked     map[string][]int64
	dropped    map[string]bool
	seeds      map[string]bool
	aggregate  []int64
}

// NewSecureAggregationMaskRegistry builds an empty registry with the given
// bounds.
func NewSecureAggregationMaskRegistry(cfg AggregationConfig) *SecureAggregationMaskRegistry {
	return &SecureAggregationMaskRegistry{cfg: cfg}
}

// Config returns the bounds the registry was built with.
func (r *SecureAggregationMaskRegistry) Config() AggregationConfig {
	return r.cfg
}

// OpenRound starts one round with a fixed vector dimension.
func (r *SecureAggregationMaskRegistry) OpenRound(roundID string, dimension int) error {
	return errNotImplemented
}

// Register adds one participant to the still open participant set.
func (r *SecureAggregationMaskRegistry) Register(roundID, participantID string) error {
	return errNotImplemented
}

// PairSeed derives the pairwise mask seed shared by two registered
// participants of one round.
func (r *SecureAggregationMaskRegistry) PairSeed(roundID, participantA, participantB string) ([]byte, error) {
	return nil, errNotImplemented
}

// MaskVector adds the outgoing pairwise masks and subtracts the incoming ones
// on top of one local vector.
func (r *SecureAggregationMaskRegistry) MaskVector(roundID, participantID string, local []int64) ([]int64, error) {
	return nil, errNotImplemented
}

// Submit stores one masked vector for the round.
func (r *SecureAggregationMaskRegistry) Submit(roundID, participantID string, masked []int64) error {
	return errNotImplemented
}

// MarkDropout records one participant as dropped before aggregation.
func (r *SecureAggregationMaskRegistry) MarkDropout(roundID, participantID string) error {
	return errNotImplemented
}

// SubmitDropoutSeed hands in the pairwise seed of one survivor and one dropped
// participant so both sides of the pair can be removed.
func (r *SecureAggregationMaskRegistry) SubmitDropoutSeed(roundID, survivorID, droppedID string, seed []byte) error {
	return errNotImplemented
}

// Aggregate sums the submitted masked vectors and removes both sides of every
// recovered dropout pair.
func (r *SecureAggregationMaskRegistry) Aggregate(roundID string) ([]int64, error) {
	return nil, errNotImplemented
}

// RoundInfo returns the public view of one round.
func (r *SecureAggregationMaskRegistry) RoundInfo(roundID string) (AggregationRound, bool) {
	return AggregationRound{}, false
}

// Stats reports round and submission counts.
func (r *SecureAggregationMaskRegistry) Stats() AggregationStats {
	return AggregationStats{}
}

// Snapshot exports the configuration, rounds and counters.
func (r *SecureAggregationMaskRegistry) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole registry state from a snapshot.
func (r *SecureAggregationMaskRegistry) Restore(data []byte) error {
	return errNotImplemented
}
