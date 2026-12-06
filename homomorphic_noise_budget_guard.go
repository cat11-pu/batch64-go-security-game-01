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
	"strconv"
	"strings"
	"sync"
)

// Errors reported while registering evaluation keys and evaluating operations
// on ciphertexts.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrCiphertextExists   = errors.New("ciphertext already exists")
	ErrCiphertextNotFound = errors.New("ciphertext not found")
	ErrParamMismatch      = errors.New("parameter digest mismatch")
	ErrDepthExhausted     = errors.New("multiplicative depth exhausted")
	ErrNoiseFloor         = errors.New("noise budget below floor")
	ErrSizeLimit          = errors.New("ciphertext size exceeded")
	ErrKeyExists          = errors.New("evaluation key already registered")
	ErrKeyNotFound        = errors.New("matching evaluation key not found")
	ErrKeyExhausted       = errors.New("evaluation key uses exhausted")
	ErrBadSnapshot        = errors.New("malformed noise snapshot")
)

// Evaluation key kinds used by EvalKey.Kind.
const (
	KeyRelinearization = "relinearization"
	KeyRotation        = "rotation"
	KeyBootstrap       = "bootstrap"
)

// HomomorphicParams carries the parameter digest and the budgets applied to
// every ciphertext.
type HomomorphicParams struct {
	ParamDigest       string
	MaxDepth          int
	FreshNoise        float64
	NoiseFloor        float64
	MaxNoise          float64
	MultiplyFactor    float64
	MaxCiphertextSize int
}

// Ciphertext records the remaining multiplicative depth and the remaining
// noise headroom of one evaluated value.
type Ciphertext struct {
	ID          string
	ParamDigest string
	Depth       int
	Noise       float64
	Size        int
}

// EvalKey is one registered evaluation key. Uses counts the remaining
// consumable evaluations.
type EvalKey struct {
	Kind        string
	Version     int
	ParamDigest string
	Bits        int
	Uses        int
}

// NoiseStats reports stored ciphertexts, registered keys and operation
// outcomes.
type NoiseStats struct {
	Ciphertexts int
	Keys        int
	Operations  int
	Rejected    int
}

// HomomorphicNoiseBudgetGuard owns the parameter digest, the registered
// evaluation keys and the ciphertext store.
type HomomorphicNoiseBudgetGuard struct {
	params      HomomorphicParams
	keys        map[string][]EvalKey
	ciphertexts map[string]Ciphertext
	stats       NoiseStats
	mu          sync.Mutex
}

// NewHomomorphicNoiseBudgetGuard builds an empty guard with the given
// parameters.
func NewHomomorphicNoiseBudgetGuard(params HomomorphicParams) *HomomorphicNoiseBudgetGuard {
	return &HomomorphicNoiseBudgetGuard{
		params:      params,
		keys:        make(map[string][]EvalKey),
		ciphertexts: make(map[string]Ciphertext),
	}
}

// Params returns the parameters the guard was built with.
func (g *HomomorphicNoiseBudgetGuard) Params() HomomorphicParams {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.params
}

// RegisterEvalKey registers one evaluation key with its remaining uses.
func (g *HomomorphicNoiseBudgetGuard) RegisterEvalKey(key EvalKey) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validParams(g.params) {
		return ErrInvalidRequest
	}
	if !validKeyKind(key.Kind) {
		return ErrInvalidRequest
	}
	if key.ParamDigest != g.params.ParamDigest {
		return ErrParamMismatch
	}
	if key.Version <= 0 || key.Uses <= 0 {
		return ErrInvalidRequest
	}
	if key.Kind == KeyRotation && key.Bits <= 0 {
		return ErrInvalidRequest
	}

	for _, existing := range g.keys[key.Kind] {
		if existing.Version == key.Version && existing.Bits == key.Bits {
			return ErrKeyExists
		}
	}

	g.keys[key.Kind] = append(g.keys[key.Kind], key)
	g.stats.Keys = g.keyCount()
	return nil
}

// Encrypt creates one fresh ciphertext at the maximum depth.
func (g *HomomorphicNoiseBudgetGuard) Encrypt(id string, size int) (Ciphertext, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validParams(g.params) {
		return Ciphertext{}, ErrInvalidRequest
	}
	if !validID(id) || size <= 0 {
		return Ciphertext{}, ErrInvalidRequest
	}
	if _, exists := g.ciphertexts[id]; exists {
		return Ciphertext{}, ErrCiphertextExists
	}
	if size > g.params.MaxCiphertextSize {
		return Ciphertext{}, ErrSizeLimit
	}

	ct := Ciphertext{
		ID:          id,
		ParamDigest: g.params.ParamDigest,
		Depth:       g.params.MaxDepth,
		Noise:       g.params.FreshNoise,
		Size:        size,
	}
	g.ciphertexts[id] = ct
	g.stats.Ciphertexts = len(g.ciphertexts)
	return ct, nil
}

// Add evaluates the sum of two ciphertexts.
func (g *HomomorphicNoiseBudgetGuard) Add(leftID, rightID, outID string) (Ciphertext, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validParams(g.params) {
		return Ciphertext{}, g.reject(ErrInvalidRequest)
	}
	if err := g.validateOutput(outID); err != nil {
		return Ciphertext{}, err
	}
	left, err := g.getCiphertext(leftID)
	if err != nil {
		return Ciphertext{}, g.reject(err)
	}
	right, err := g.getCiphertext(rightID)
	if err != nil {
		return Ciphertext{}, g.reject(err)
	}
	if left.ParamDigest != right.ParamDigest || left.ParamDigest != g.params.ParamDigest {
		return Ciphertext{}, g.reject(ErrParamMismatch)
	}
	if left.Depth <= 0 || right.Depth <= 0 {
		return Ciphertext{}, g.reject(ErrDepthExhausted)
	}
	if left.Noise < g.params.NoiseFloor || right.Noise < g.params.NoiseFloor {
		return Ciphertext{}, g.reject(ErrNoiseFloor)
	}

	out := Ciphertext{
		ID:          outID,
		ParamDigest: g.params.ParamDigest,
		Depth:       minInt(left.Depth, right.Depth),
		Noise:       math.Min(left.Noise, right.Noise),
		Size:        maxIntValue(left.Size, right.Size),
	}
	if out.Noise < g.params.NoiseFloor {
		return Ciphertext{}, g.reject(ErrNoiseFloor)
	}
	if out.Size > g.params.MaxCiphertextSize {
		return Ciphertext{}, g.reject(ErrSizeLimit)
	}

	g.storeResult(out)
	return out, nil
}

// Multiply evaluates the product of two ciphertexts and consumes one depth.
func (g *HomomorphicNoiseBudgetGuard) Multiply(leftID, rightID, outID string) (Ciphertext, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validParams(g.params) {
		return Ciphertext{}, g.reject(ErrInvalidRequest)
	}
	if err := g.validateOutput(outID); err != nil {
		return Ciphertext{}, err
	}
	left, err := g.getCiphertext(leftID)
	if err != nil {
		return Ciphertext{}, g.reject(err)
	}
	right, err := g.getCiphertext(rightID)
	if err != nil {
		return Ciphertext{}, g.reject(err)
	}
	if left.ParamDigest != right.ParamDigest || left.ParamDigest != g.params.ParamDigest {
		return Ciphertext{}, g.reject(ErrParamMismatch)
	}
	if left.Depth <= 0 || right.Depth <= 0 {
		return Ciphertext{}, g.reject(ErrDepthExhausted)
	}
	if left.Noise < g.params.NoiseFloor || right.Noise < g.params.NoiseFloor {
		return Ciphertext{}, g.reject(ErrNoiseFloor)
	}

	noise := math.Min(left.Noise, right.Noise) / g.params.MultiplyFactor
	if noise < g.params.NoiseFloor {
		return Ciphertext{}, g.reject(ErrNoiseFloor)
	}
	size, ok := checkedAddSize(left.Size, right.Size, g.params.MaxCiphertextSize)
	if !ok {
		return Ciphertext{}, g.reject(ErrSizeLimit)
	}

	out := Ciphertext{
		ID:          outID,
		ParamDigest: g.params.ParamDigest,
		Depth:       minInt(left.Depth, right.Depth) - 1,
		Noise:       noise,
		Size:        size,
	}
	g.storeResult(out)
	return out, nil
}

// Rotate rotates one ciphertext by the requested bit count using one rotation
// key.
func (g *HomomorphicNoiseBudgetGuard) Rotate(id, outID string, bits int) (Ciphertext, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validParams(g.params) {
		return Ciphertext{}, g.reject(ErrInvalidRequest)
	}
	if err := g.validateOutput(outID); err != nil {
		return Ciphertext{}, err
	}
	ct, err := g.getCiphertext(id)
	if err != nil {
		return Ciphertext{}, g.reject(err)
	}
	if ct.ParamDigest != g.params.ParamDigest {
		return Ciphertext{}, g.reject(ErrParamMismatch)
	}
	if ct.Depth <= 0 {
		return Ciphertext{}, g.reject(ErrDepthExhausted)
	}
	if ct.Noise < g.params.NoiseFloor {
		return Ciphertext{}, g.reject(ErrNoiseFloor)
	}

	keyIndex, err := g.selectKey(KeyRotation, bits, true)
	if err != nil {
		return Ciphertext{}, g.reject(err)
	}

	out := ct
	out.ID = outID
	out.Depth--
	g.keys[KeyRotation][keyIndex].Uses--
	g.storeResult(out)
	return out, nil
}

// Relinearize relinearizes one ciphertext using one relinearization key.
func (g *HomomorphicNoiseBudgetGuard) Relinearize(id, outID string) (Ciphertext, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validParams(g.params) {
		return Ciphertext{}, g.reject(ErrInvalidRequest)
	}
	if err := g.validateOutput(outID); err != nil {
		return Ciphertext{}, err
	}
	ct, err := g.getCiphertext(id)
	if err != nil {
		return Ciphertext{}, g.reject(err)
	}
	if ct.ParamDigest != g.params.ParamDigest {
		return Ciphertext{}, g.reject(ErrParamMismatch)
	}
	if ct.Depth <= 0 {
		return Ciphertext{}, g.reject(ErrDepthExhausted)
	}
	if ct.Noise < g.params.NoiseFloor {
		return Ciphertext{}, g.reject(ErrNoiseFloor)
	}

	keyIndex, err := g.selectKey(KeyRelinearization, 0, false)
	if err != nil {
		return Ciphertext{}, g.reject(err)
	}

	out := ct
	out.ID = outID
	g.keys[KeyRelinearization][keyIndex].Uses--
	g.storeResult(out)
	return out, nil
}

// Bootstrap restores the maximum depth and fresh noise using one bootstrap
// key.
func (g *HomomorphicNoiseBudgetGuard) Bootstrap(id, outID string) (Ciphertext, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validParams(g.params) {
		return Ciphertext{}, g.reject(ErrInvalidRequest)
	}
	if err := g.validateOutput(outID); err != nil {
		return Ciphertext{}, err
	}
	ct, err := g.getCiphertext(id)
	if err != nil {
		return Ciphertext{}, g.reject(err)
	}
	if ct.ParamDigest != g.params.ParamDigest {
		return Ciphertext{}, g.reject(ErrParamMismatch)
	}
	if ct.Noise <= g.params.NoiseFloor {
		return Ciphertext{}, g.reject(ErrNoiseFloor)
	}

	keyIndex, err := g.selectKey(KeyBootstrap, 0, false)
	if err != nil {
		return Ciphertext{}, g.reject(err)
	}

	out := ct
	out.ID = outID
	out.Depth = g.params.MaxDepth
	out.Noise = g.params.FreshNoise
	g.keys[KeyBootstrap][keyIndex].Uses--
	g.storeResult(out)
	return out, nil
}

// Lookup returns one stored ciphertext.
func (g *HomomorphicNoiseBudgetGuard) Lookup(id string) (Ciphertext, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	ct, ok := g.ciphertexts[id]
	return ct, ok
}

// Stats reports stored ciphertexts, registered keys and operation outcomes.
func (g *HomomorphicNoiseBudgetGuard) Stats() NoiseStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	stats := g.stats
	stats.Ciphertexts = len(g.ciphertexts)
	stats.Keys = g.keyCount()
	return stats
}

// Snapshot exports the parameters, evaluation keys, ciphertexts and counters.
func (g *HomomorphicNoiseBudgetGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validParams(g.params) {
		return nil, ErrInvalidRequest
	}

	state := snapshotState{
		Params:      g.params,
		Keys:        g.snapshotKeys(),
		Ciphertexts: g.snapshotCiphertexts(),
		Stats:       g.stats,
	}
	state.Stats.Ciphertexts = len(g.ciphertexts)
	state.Stats.Keys = g.keyCount()

	payload, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Checksum: hex.EncodeToString(sum[:]),
		Payload:  payload,
	}
	return json.Marshal(envelope)
}

// Restore replaces the whole guard state from a snapshot.
func (g *HomomorphicNoiseBudgetGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := decodeStrict(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion || len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	want, err := hex.DecodeString(envelope.Checksum)
	if err != nil || len(want) != sha256.Size {
		return ErrBadSnapshot
	}
	got := sha256.Sum256(envelope.Payload)
	if !bytes.Equal(want, got[:]) {
		return ErrBadSnapshot
	}

	var state snapshotState
	if err := decodeStrict(envelope.Payload, &state); err != nil {
		return ErrBadSnapshot
	}
	params, keys, ciphertexts, stats, ok := validateSnapshot(state)
	if !ok {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.params = params
	g.keys = keys
	g.ciphertexts = ciphertexts
	g.stats = stats
	return nil
}

const (
	snapshotMagic   = "gsb.homomorphic.noise-budget.guard.v1"
	snapshotVersion = 1
)

type snapshotState struct {
	Params      HomomorphicParams `json:"params"`
	Keys        []EvalKey         `json:"keys"`
	Ciphertexts []Ciphertext      `json:"ciphertexts"`
	Stats       NoiseStats        `json:"stats"`
}

type snapshotEnvelope struct {
	Magic    string          `json:"magic"`
	Version  int             `json:"version"`
	Checksum string          `json:"checksum"`
	Payload  json.RawMessage `json:"payload"`
}

func validParams(params HomomorphicParams) bool {
	return strings.TrimSpace(params.ParamDigest) != "" &&
		params.MaxDepth > 0 &&
		positiveFinite(params.FreshNoise) &&
		positiveFinite(params.NoiseFloor) &&
		params.FreshNoise >= params.NoiseFloor &&
		params.MultiplyFactor > 1 &&
		!math.IsNaN(params.MultiplyFactor) &&
		!math.IsInf(params.MultiplyFactor, 0) &&
		params.MaxCiphertextSize > 0
}

func positiveFinite(value float64) bool {
	return value > 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

func validKeyKind(kind string) bool {
	switch kind {
	case KeyRelinearization, KeyRotation, KeyBootstrap:
		return true
	default:
		return false
	}
}

func validID(id string) bool {
	return strings.TrimSpace(id) != ""
}

func minInt(left, right int) int {
	if left < right {
		return left
	}
	return right
}

func maxIntValue(left, right int) int {
	if left > right {
		return left
	}
	return right
}

func checkedAddSize(left, right, limit int) (int, bool) {
	if left < 0 || right < 0 || left > limit || right > limit {
		return 0, false
	}
	if left > limit-right {
		return 0, false
	}
	return left + right, true
}

func (g *HomomorphicNoiseBudgetGuard) reject(err error) error {
	if g.stats.Rejected < int(^uint(0)>>1) {
		g.stats.Rejected++
	}
	return err
}

func (g *HomomorphicNoiseBudgetGuard) validateOutput(outID string) error {
	if !validID(outID) {
		return g.reject(ErrInvalidRequest)
	}
	if _, exists := g.ciphertexts[outID]; exists {
		return g.reject(ErrCiphertextExists)
	}
	return nil
}

func (g *HomomorphicNoiseBudgetGuard) getCiphertext(id string) (Ciphertext, error) {
	ct, ok := g.ciphertexts[id]
	if !ok {
		return Ciphertext{}, ErrCiphertextNotFound
	}
	return ct, nil
}

func (g *HomomorphicNoiseBudgetGuard) storeResult(ct Ciphertext) {
	g.ciphertexts[ct.ID] = ct
	g.stats.Ciphertexts = len(g.ciphertexts)
	if g.stats.Operations < int(^uint(0)>>1) {
		g.stats.Operations++
	}
}

func (g *HomomorphicNoiseBudgetGuard) keyCount() int {
	count := 0
	for _, keys := range g.keys {
		count += len(keys)
	}
	return count
}

func (g *HomomorphicNoiseBudgetGuard) selectKey(kind string, bits int, matchBits bool) (int, error) {
	best := -1
	bestVersion := 0
	for index, key := range g.keys[kind] {
		if key.ParamDigest != g.params.ParamDigest {
			continue
		}
		if matchBits && key.Bits != bits {
			continue
		}
		if best < 0 || key.Version > bestVersion {
			best = index
			bestVersion = key.Version
		}
	}
	if best < 0 {
		return 0, ErrKeyNotFound
	}
	if g.keys[kind][best].Uses <= 0 {
		return 0, ErrKeyExhausted
	}
	return best, nil
}

func (g *HomomorphicNoiseBudgetGuard) snapshotKeys() []EvalKey {
	keys := make([]EvalKey, 0, g.keyCount())
	for _, group := range g.keys {
		keys = append(keys, group...)
	}
	sort.Slice(keys, func(left, right int) bool {
		if keys[left].Kind != keys[right].Kind {
			return keys[left].Kind < keys[right].Kind
		}
		if keys[left].Version != keys[right].Version {
			return keys[left].Version < keys[right].Version
		}
		if keys[left].Bits != keys[right].Bits {
			return keys[left].Bits < keys[right].Bits
		}
		return keys[left].Uses < keys[right].Uses
	})
	return keys
}

func (g *HomomorphicNoiseBudgetGuard) snapshotCiphertexts() []Ciphertext {
	ciphertexts := make([]Ciphertext, 0, len(g.ciphertexts))
	for _, ct := range g.ciphertexts {
		ciphertexts = append(ciphertexts, ct)
	}
	sort.Slice(ciphertexts, func(left, right int) bool {
		return ciphertexts[left].ID < ciphertexts[right].ID
	})
	return ciphertexts
}

func decodeStrict(data []byte, target any) error {
	if !json.Valid(data) {
		return errors.New("invalid json")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("trailing json value")
		}
		return err
	}
	return nil
}

func validateSnapshot(state snapshotState) (HomomorphicParams, map[string][]EvalKey, map[string]Ciphertext, NoiseStats, bool) {
	if !validParams(state.Params) {
		return HomomorphicParams{}, nil, nil, NoiseStats{}, false
	}
	if state.Stats.Ciphertexts < 0 || state.Stats.Keys < 0 || state.Stats.Operations < 0 || state.Stats.Rejected < 0 {
		return HomomorphicParams{}, nil, nil, NoiseStats{}, false
	}

	keys := make(map[string][]EvalKey)
	seenKeys := make(map[string]struct{})
	for _, key := range state.Keys {
		if !validKeyKind(key.Kind) || key.ParamDigest != state.Params.ParamDigest || key.Version <= 0 || key.Uses < 0 {
			return HomomorphicParams{}, nil, nil, NoiseStats{}, false
		}
		if key.Kind == KeyRotation && key.Bits <= 0 {
			return HomomorphicParams{}, nil, nil, NoiseStats{}, false
		}
		identity := keyIdentity(key)
		if _, exists := seenKeys[identity]; exists {
			return HomomorphicParams{}, nil, nil, NoiseStats{}, false
		}
		seenKeys[identity] = struct{}{}
		keys[key.Kind] = append(keys[key.Kind], key)
	}

	ciphertexts := make(map[string]Ciphertext, len(state.Ciphertexts))
	for _, ct := range state.Ciphertexts {
		if !validID(ct.ID) || ct.ParamDigest != state.Params.ParamDigest {
			return HomomorphicParams{}, nil, nil, NoiseStats{}, false
		}
		if _, exists := ciphertexts[ct.ID]; exists {
			return HomomorphicParams{}, nil, nil, NoiseStats{}, false
		}
		if ct.Depth < 0 || ct.Depth > state.Params.MaxDepth {
			return HomomorphicParams{}, nil, nil, NoiseStats{}, false
		}
		if ct.Size <= 0 || ct.Size > state.Params.MaxCiphertextSize {
			return HomomorphicParams{}, nil, nil, NoiseStats{}, false
		}
		if math.IsNaN(ct.Noise) || math.IsInf(ct.Noise, 0) || ct.Noise < state.Params.NoiseFloor || ct.Noise > state.Params.FreshNoise {
			return HomomorphicParams{}, nil, nil, NoiseStats{}, false
		}
		ciphertexts[ct.ID] = ct
	}

	if state.Stats.Ciphertexts != len(ciphertexts) || state.Stats.Keys != countKeys(keys) {
		return HomomorphicParams{}, nil, nil, NoiseStats{}, false
	}
	return state.Params, keys, ciphertexts, state.Stats, true
}

func keyIdentity(key EvalKey) string {
	return key.Kind + "\x00" + strconv.Itoa(key.Version) + "\x00" + strconv.Itoa(key.Bits)
}

func countKeys(keys map[string][]EvalKey) int {
	count := 0
	for _, group := range keys {
		count += len(group)
	}
	return count
}
