package task

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"sort"
	"strings"
	"sync"
)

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

const (
	snapshotVersion = 1
	snapshotKind    = "gsb/batch64-go-safety-other-03:secure-aggregation-mask-registry"

	pairSeedDomain = "gsb/batch64-go-safety-other-03:pair-seed:v1"
	maskDomain     = "gsb/batch64-go-safety-other-03:mask-stream:v1"

	defaultMaxParticipants = 1024
	defaultMaxDimension    = 4096
	defaultMaxDropouts     = 1024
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
	frozen     bool
	masked     map[string][]int64
	dropped    map[string]bool
	seeds      map[string][]byte
	aggregate  []int64
}

// NewSecureAggregationMaskRegistry builds an empty registry with the given
// bounds. Non-positive bounds fall back to the built-in safety budgets so a
// zero-value configuration cannot silently disable the caps.
func NewSecureAggregationMaskRegistry(cfg AggregationConfig) *SecureAggregationMaskRegistry {
	return &SecureAggregationMaskRegistry{
		cfg:    normalizeConfig(cfg),
		rounds: make(map[string]*aggregationRound),
	}
}

// Config returns the bounds the registry was built with.
func (r *SecureAggregationMaskRegistry) Config() AggregationConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

func normalizeConfig(cfg AggregationConfig) AggregationConfig {
	if cfg.MaxParticipants <= 0 {
		cfg.MaxParticipants = defaultMaxParticipants
	}
	if cfg.MaxDimension <= 0 {
		cfg.MaxDimension = defaultMaxDimension
	}
	if cfg.MaxDropouts <= 0 {
		cfg.MaxDropouts = defaultMaxDropouts
	}
	return cfg
}

func isClosedState(state AggregationState) bool {
	return state == RoundAggregated || state == RoundAborted
}

// OpenRound starts one round with a fixed vector dimension.
func (r *SecureAggregationMaskRegistry) OpenRound(roundID string, dimension int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(roundID) == "" {
		return ErrInvalidRequest
	}
	if dimension <= 0 {
		return ErrInvalidRequest
	}
	if dimension > r.cfg.MaxDimension {
		return ErrDimensionLimit
	}
	if r.rounds == nil {
		r.rounds = make(map[string]*aggregationRound)
	}
	if _, exists := r.rounds[roundID]; exists {
		return ErrRoundExists
	}

	r.rounds[roundID] = &aggregationRound{
		id:         roundID,
		dimension:  dimension,
		state:      RoundOpen,
		registered: make(map[string]bool),
		masked:     make(map[string][]int64),
		dropped:    make(map[string]bool),
		seeds:      make(map[string][]byte),
	}
	return nil
}

// Register adds one participant to the still open participant set.
func (r *SecureAggregationMaskRegistry) Register(roundID, participantID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rd, ok := r.rounds[roundID]
	if !ok {
		return ErrRoundNotFound
	}
	if strings.TrimSpace(participantID) == "" {
		return ErrInvalidRequest
	}
	if isClosedState(rd.state) || rd.frozen {
		return ErrRoundClosed
	}
	if rd.registered[participantID] {
		return ErrParticipantExists
	}
	if len(rd.order) >= r.cfg.MaxParticipants {
		return ErrParticipantLimit
	}

	rd.registered[participantID] = true
	rd.order = append(rd.order, participantID)
	return nil
}

// PairSeed derives the pairwise mask seed shared by two registered
// participants of one round.
func (r *SecureAggregationMaskRegistry) PairSeed(roundID, participantA, participantB string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rd, ok := r.rounds[roundID]
	if !ok {
		return nil, ErrRoundNotFound
	}
	if strings.TrimSpace(participantA) == "" || strings.TrimSpace(participantB) == "" {
		return nil, ErrInvalidRequest
	}
	if participantA == participantB {
		return nil, ErrInvalidRequest
	}
	if !rd.registered[participantA] || !rd.registered[participantB] {
		return nil, ErrParticipantNotFound
	}
	return pairSeedBytes(rd.id, participantA, participantB), nil
}

// MaskVector adds the outgoing pairwise masks and subtracts the incoming ones
// on top of one local vector.
func (r *SecureAggregationMaskRegistry) MaskVector(roundID, participantID string, local []int64) ([]int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rd, ok := r.rounds[roundID]
	if !ok {
		return nil, ErrRoundNotFound
	}
	if isClosedState(rd.state) {
		return nil, ErrRoundClosed
	}
	if !rd.registered[participantID] {
		return nil, ErrParticipantNotFound
	}
	if len(local) != rd.dimension {
		return nil, ErrInvalidVector
	}

	// The first mask generation binds the participant set for the round.
	rd.frozen = true
	if rd.state == RoundOpen {
		rd.state = RoundMasked
	}

	masked := make([]int64, rd.dimension)
	copy(masked, local)
	for _, peer := range rd.order {
		if peer == participantID {
			continue
		}
		pairMask := expandMask(pairSeedBytes(rd.id, participantID, peer), rd.dimension)
		if participantID < peer {
			for i := range masked {
				masked[i] += pairMask[i]
			}
		} else {
			for i := range masked {
				masked[i] -= pairMask[i]
			}
		}
	}
	return masked, nil
}

// Submit stores one masked vector for the round.
func (r *SecureAggregationMaskRegistry) Submit(roundID, participantID string, masked []int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rd, ok := r.rounds[roundID]
	if !ok {
		return ErrRoundNotFound
	}
	if isClosedState(rd.state) {
		return ErrRoundClosed
	}
	if !rd.registered[participantID] {
		return ErrParticipantNotFound
	}
	if len(masked) != rd.dimension {
		return ErrInvalidVector
	}
	if rd.dropped[participantID] {
		return ErrInvalidRequest
	}
	if _, already := rd.masked[participantID]; already {
		// Idempotent retry: the first upload stays authoritative and the
		// submission counter must not move.
		return nil
	}

	rd.frozen = true
	if rd.state == RoundOpen {
		rd.state = RoundMasked
	}
	rd.masked[participantID] = append([]int64(nil), masked...)
	return nil
}

// MarkDropout records one participant as dropped before aggregation.
func (r *SecureAggregationMaskRegistry) MarkDropout(roundID, participantID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rd, ok := r.rounds[roundID]
	if !ok {
		return ErrRoundNotFound
	}
	if isClosedState(rd.state) {
		return ErrRoundClosed
	}
	if strings.TrimSpace(participantID) == "" {
		return ErrInvalidRequest
	}
	if !rd.registered[participantID] {
		return ErrParticipantNotFound
	}
	if rd.dropped[participantID] {
		return ErrInvalidRequest
	}
	if _, submitted := rd.masked[participantID]; submitted {
		return ErrInvalidRequest
	}
	if len(rd.dropped) >= r.cfg.MaxDropouts {
		return ErrDropoutLimit
	}

	rd.dropped[participantID] = true
	return nil
}

// SubmitDropoutSeed hands in the pairwise seed of one survivor and one dropped
// participant so both sides of the pair can be removed.
func (r *SecureAggregationMaskRegistry) SubmitDropoutSeed(roundID, survivorID, droppedID string, seed []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	rd, ok := r.rounds[roundID]
	if !ok {
		return ErrRoundNotFound
	}
	if isClosedState(rd.state) {
		return ErrRoundClosed
	}
	if strings.TrimSpace(survivorID) == "" || strings.TrimSpace(droppedID) == "" {
		return ErrInvalidRequest
	}
	if !rd.registered[survivorID] || !rd.registered[droppedID] {
		return ErrParticipantNotFound
	}
	if survivorID == droppedID {
		return ErrInvalidRequest
	}
	if !rd.dropped[droppedID] || rd.dropped[survivorID] {
		return ErrInvalidRequest
	}

	expected := pairSeedBytes(rd.id, survivorID, droppedID)
	if !bytes.Equal(seed, expected) {
		return ErrSeedMismatch
	}

	rd.seeds[pairKey(survivorID, droppedID)] = append([]byte(nil), seed...)
	return nil
}

// Aggregate sums the submitted masked vectors and removes the surviving side
// of every recovered dropout pair.
func (r *SecureAggregationMaskRegistry) Aggregate(roundID string) ([]int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rd, ok := r.rounds[roundID]
	if !ok {
		return nil, ErrRoundNotFound
	}
	if isClosedState(rd.state) {
		return nil, ErrRoundClosed
	}

	// Every participant must have uploaded or been marked as dropped before
	// the dropout recovery strategy runs.
	for _, participantID := range rd.order {
		if _, uploaded := rd.masked[participantID]; uploaded {
			continue
		}
		if rd.dropped[participantID] {
			continue
		}
		return nil, ErrRoundIncomplete
	}

	dropped := make([]string, 0)
	survivors := make([]string, 0)
	for _, participantID := range rd.order {
		if rd.dropped[participantID] {
			dropped = append(dropped, participantID)
		} else {
			survivors = append(survivors, participantID)
		}
	}

	// Dropout exclusion precedes aggregation: every dropped participant needs
	// the seed from every survivor, otherwise the whole round aborts.
	for _, droppedID := range dropped {
		for _, survivorID := range survivors {
			key := pairKey(survivorID, droppedID)
			seed, present := rd.seeds[key]
			if !present {
				rd.state = RoundAborted
				rd.aggregate = nil
				r.stats = r.computeStatsLocked()
				return nil, ErrDropoutUnrecoverable
			}
			if !bytes.Equal(seed, pairSeedBytes(rd.id, survivorID, droppedID)) {
				rd.state = RoundAborted
				rd.aggregate = nil
				r.stats = r.computeStatsLocked()
				return nil, ErrSeedMismatch
			}
		}
	}

	total := make([]int64, rd.dimension)
	for _, participantID := range rd.order {
		masked, uploaded := rd.masked[participantID]
		if !uploaded {
			continue
		}
		for i := 0; i < rd.dimension; i++ {
			total[i] += masked[i]
		}
	}

	// The dropped side never uploaded, so each dropout pair leaves only the
	// survivor's signed mask contribution in the sum; apply the inverse sign
	// to remove exactly that residual.
	for _, droppedID := range dropped {
		for _, survivorID := range survivors {
			seed := rd.seeds[pairKey(survivorID, droppedID)]
			pairMask := expandMask(seed, rd.dimension)
			survivorSign := int64(1)
			if survivorID > droppedID {
				survivorSign = -1
			}
			for i := 0; i < rd.dimension; i++ {
				total[i] -= survivorSign * pairMask[i]
			}
		}
	}

	result := append([]int64(nil), total...)
	rd.aggregate = result
	rd.state = RoundAggregated
	r.stats = r.computeStatsLocked()
	return append([]int64(nil), result...), nil
}

// RoundInfo returns the public view of one round.
func (r *SecureAggregationMaskRegistry) RoundInfo(roundID string) (AggregationRound, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	rd, ok := r.rounds[roundID]
	if !ok {
		return AggregationRound{}, false
	}

	info := AggregationRound{
		ID:           rd.id,
		Dimension:    rd.dimension,
		State:        rd.state,
		Participants: append([]string(nil), rd.order...),
		Submitted:    len(rd.masked),
		Dropped:      len(rd.dropped),
	}
	if rd.aggregate != nil {
		info.Aggregate = append([]int64(nil), rd.aggregate...)
	}
	return info, true
}

// Stats reports round and submission counts.
func (r *SecureAggregationMaskRegistry) Stats() AggregationStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.computeStatsLocked()
}

func (r *SecureAggregationMaskRegistry) computeStatsLocked() AggregationStats {
	stats := AggregationStats{Rounds: len(r.rounds)}
	for _, rd := range r.rounds {
		switch rd.state {
		case RoundOpen:
			stats.Open++
		case RoundMasked:
			stats.Masked++
		case RoundAggregated:
			stats.Aggregated++
		case RoundAborted:
			stats.Aborted++
		}
		stats.Submissions += len(rd.masked)
	}
	return stats
}

// Snapshot exports the configuration, rounds and counters.
func (r *SecureAggregationMaskRegistry) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	roundIDs := make([]string, 0, len(r.rounds))
	for roundID := range r.rounds {
		roundIDs = append(roundIDs, roundID)
	}
	sort.Strings(roundIDs)

	snapshot := snapshotFile{
		Version: snapshotVersion,
		Kind:    snapshotKind,
		Config:  r.cfg,
		Stats:   r.computeStatsLocked(),
		Rounds:  make([]snapshotRound, 0, len(roundIDs)),
	}
	for _, roundID := range roundIDs {
		rd := r.rounds[roundID]
		snapshot.Rounds = append(snapshot.Rounds, snapshotRound{
			ID:        rd.id,
			Dimension: rd.dimension,
			State:     rd.state,
			Order:     append([]string(nil), rd.order...),
			Frozen:    rd.frozen,
			Masked:    rd.masked,
			Dropped:   rd.dropped,
			Seeds:     rd.seeds,
			Aggregate: rd.aggregate,
		})
	}

	data, err := json.MarshalIndent(snapshot, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal snapshot: %w", err)
	}
	return data, nil
}

// Restore replaces the whole registry state from a snapshot. Any malformed
// payload is rejected before the current state is touched.
func (r *SecureAggregationMaskRegistry) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot snapshotFile
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if err := validateSnapshot(&snapshot); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}

	rounds := make(map[string]*aggregationRound, len(snapshot.Rounds))
	for _, sr := range snapshot.Rounds {
		rd := &aggregationRound{
			id:         sr.ID,
			dimension:  sr.Dimension,
			state:      sr.State,
			order:      append([]string(nil), sr.Order...),
			registered: make(map[string]bool, len(sr.Order)),
			frozen:     sr.Frozen,
			masked:     make(map[string][]int64, len(sr.Masked)),
			dropped:    make(map[string]bool, len(sr.Dropped)),
			seeds:      make(map[string][]byte, len(sr.Seeds)),
		}
		for _, participantID := range rd.order {
			rd.registered[participantID] = true
		}
		for participantID, vector := range sr.Masked {
			rd.masked[participantID] = append([]int64(nil), vector...)
		}
		for participantID, dropped := range sr.Dropped {
			rd.dropped[participantID] = dropped
		}
		for key, seed := range sr.Seeds {
			rd.seeds[key] = append([]byte(nil), seed...)
		}
		if sr.Aggregate != nil {
			rd.aggregate = append([]int64(nil), sr.Aggregate...)
		}
		rounds[rd.id] = rd
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	r.cfg = snapshot.Config
	r.rounds = rounds
	r.stats = r.computeStatsLocked()
	return nil
}

type snapshotFile struct {
	Version int               `json:"version"`
	Kind    string            `json:"kind"`
	Config  AggregationConfig `json:"config"`
	Stats   AggregationStats  `json:"stats"`
	Rounds  []snapshotRound   `json:"rounds"`
}

type snapshotRound struct {
	ID        string             `json:"id"`
	Dimension int                `json:"dimension"`
	State     AggregationState   `json:"state"`
	Order     []string           `json:"order"`
	Frozen    bool               `json:"frozen"`
	Masked    map[string][]int64 `json:"masked"`
	Dropped   map[string]bool    `json:"dropped"`
	Seeds     map[string][]byte  `json:"seeds"`
	Aggregate []int64            `json:"aggregate"`
}

func validateSnapshot(snapshot *snapshotFile) error {
	if snapshot.Version != snapshotVersion || snapshot.Kind != snapshotKind {
		return errors.New("unsupported snapshot format")
	}
	if snapshot.Config.MaxParticipants < 0 || snapshot.Config.MaxDimension < 0 || snapshot.Config.MaxDropouts < 0 {
		return errors.New("invalid configuration bounds")
	}

	roundIDs := make(map[string]bool, len(snapshot.Rounds))
	for _, rd := range snapshot.Rounds {
		if strings.TrimSpace(rd.ID) == "" {
			return errors.New("round with empty id")
		}
		if roundIDs[rd.ID] {
			return errors.New("duplicate round id")
		}
		roundIDs[rd.ID] = true

		if rd.Dimension <= 0 {
			return errors.New("round with invalid dimension")
		}
		switch rd.State {
		case RoundOpen, RoundMasked, RoundAggregated, RoundAborted:
		default:
			return errors.New("round with unknown state")
		}

		participants := make(map[string]bool, len(rd.Order))
		for _, participantID := range rd.Order {
			if strings.TrimSpace(participantID) == "" {
				return errors.New("participant with empty id")
			}
			if participants[participantID] {
				return errors.New("duplicate participant id")
			}
			participants[participantID] = true
		}

		for participantID, vector := range rd.Masked {
			if !participants[participantID] {
				return errors.New("masked vector for unknown participant")
			}
			if len(vector) != rd.Dimension {
				return errors.New("masked vector dimension mismatch")
			}
		}
		for participantID := range rd.Dropped {
			if !participants[participantID] {
				return errors.New("dropout for unknown participant")
			}
		}
		if rd.Aggregate != nil && len(rd.Aggregate) != rd.Dimension {
			return errors.New("aggregate dimension mismatch")
		}
	}
	return nil
}

// pairSeedBytes derives the symmetric pairwise seed for a round and the two
// participant identifiers. The pair is canonicalized so swapping the two
// identifiers yields the identical seed.
func pairSeedBytes(roundID, participantA, participantB string) []byte {
	lo, hi := canonicalIDs(participantA, participantB)
	h := sha256.New()
	writeLengthPrefixed(h, pairSeedDomain)
	writeLengthPrefixed(h, roundID)
	writeLengthPrefixed(h, lo)
	writeLengthPrefixed(h, hi)
	return h.Sum(nil)
}

func pairKey(participantA, participantB string) string {
	lo, hi := canonicalIDs(participantA, participantB)
	return fmt.Sprintf("%d:%s|%d:%s", len(lo), lo, len(hi), hi)
}

func canonicalIDs(a, b string) (string, string) {
	if a <= b {
		return a, b
	}
	return b, a
}

func writeLengthPrefixed(h hash.Hash, value string) {
	var length [8]byte
	binary.BigEndian.PutUint64(length[:], uint64(len(value)))
	_, _ = h.Write(length[:])
	_, _ = h.Write([]byte(value))
}

// expandMask stretches a pairwise seed into a deterministic int64 mask vector
// of the requested dimension using SHA-256 counter-mode blocks.
func expandMask(seed []byte, dimension int) []int64 {
	mask := make([]int64, dimension)
	for block := 0; block*4 < dimension; block++ {
		h := sha256.New()
		_, _ = h.Write([]byte(maskDomain))
		_, _ = h.Write(seed)
		var counter [8]byte
		binary.BigEndian.PutUint64(counter[:], uint64(block))
		_, _ = h.Write(counter[:])
		digest := h.Sum(nil)
		for lane := 0; lane < 4; lane++ {
			index := block*4 + lane
			if index >= dimension {
				break
			}
			mask[index] = int64(binary.BigEndian.Uint64(digest[lane*8:]))
		}
	}
	return mask
}
