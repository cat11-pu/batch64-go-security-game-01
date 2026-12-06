package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return &HomomorphicNoiseBudgetGuard{params: params}
}

// Params returns the parameters the guard was built with.
func (g *HomomorphicNoiseBudgetGuard) Params() HomomorphicParams {
	return g.params
}

// RegisterEvalKey registers one evaluation key with its remaining uses.
func (g *HomomorphicNoiseBudgetGuard) RegisterEvalKey(key EvalKey) error {
	return errNotImplemented
}

// Encrypt creates one fresh ciphertext at the maximum depth.
func (g *HomomorphicNoiseBudgetGuard) Encrypt(id string, size int) (Ciphertext, error) {
	return Ciphertext{}, errNotImplemented
}

// Add evaluates the sum of two ciphertexts.
func (g *HomomorphicNoiseBudgetGuard) Add(leftID, rightID, outID string) (Ciphertext, error) {
	return Ciphertext{}, errNotImplemented
}

// Multiply evaluates the product of two ciphertexts and consumes one depth.
func (g *HomomorphicNoiseBudgetGuard) Multiply(leftID, rightID, outID string) (Ciphertext, error) {
	return Ciphertext{}, errNotImplemented
}

// Rotate rotates one ciphertext by the requested bit count using one rotation
// key.
func (g *HomomorphicNoiseBudgetGuard) Rotate(id, outID string, bits int) (Ciphertext, error) {
	return Ciphertext{}, errNotImplemented
}

// Relinearize relinearizes one ciphertext using one relinearization key.
func (g *HomomorphicNoiseBudgetGuard) Relinearize(id, outID string) (Ciphertext, error) {
	return Ciphertext{}, errNotImplemented
}

// Bootstrap restores the maximum depth and fresh noise using one bootstrap
// key.
func (g *HomomorphicNoiseBudgetGuard) Bootstrap(id, outID string) (Ciphertext, error) {
	return Ciphertext{}, errNotImplemented
}

// Lookup returns one stored ciphertext.
func (g *HomomorphicNoiseBudgetGuard) Lookup(id string) (Ciphertext, bool) {
	return Ciphertext{}, false
}

// Stats reports stored ciphertexts, registered keys and operation outcomes.
func (g *HomomorphicNoiseBudgetGuard) Stats() NoiseStats {
	return NoiseStats{}
}

// Snapshot exports the parameters, evaluation keys, ciphertexts and counters.
func (g *HomomorphicNoiseBudgetGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *HomomorphicNoiseBudgetGuard) Restore(data []byte) error {
	return errNotImplemented
}
