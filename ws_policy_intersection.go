package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering assertions, parsing policy documents and
// intersecting two alternatives.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrAssertionRegistered = errors.New("assertion already registered")
	ErrDocumentExists      = errors.New("policy document already exists")
	ErrDocumentNotFound    = errors.New("policy document not found")
	ErrPolicyNotFound      = errors.New("policy document not found")
	ErrEmptyPolicy         = errors.New("policy has no alternatives")
	ErrInvalidPolicy       = errors.New("invalid policy document")
	ErrPolicyBudget        = errors.New("policy budget exhausted")
	ErrEmptyIntersection   = errors.New("no usable policy intersection")
	ErrBadSnapshot         = errors.New("malformed policy snapshot")
)

// PolicyConfig bounds the alternatives of one document and the assertions of
// one alternative. A non-positive value means no bound.
type PolicyConfig struct {
	MaxAlternatives int
	MaxAssertions   int
}

// Assertion is one policy assertion with its parameters.
type Assertion struct {
	Name       string
	Required   bool
	Parameters map[string]string
}

// Alternative is one named set of assertions offered by a policy document.
type Alternative struct {
	Name       string
	Assertions []Assertion
}

// PolicyDocument is one side of an intersection.
type PolicyDocument struct {
	Name         string
	Alternatives []Alternative
}

// IntersectionResult is one usable combination of two alternatives.
type IntersectionResult struct {
	PolicyA     string
	PolicyB     string
	IndexA      int
	IndexB      int
	Alternative Alternative
	Strength    int
	Matched     int
}

// WsPolicyStats reports the current policy documents and intersection calls.
type WsPolicyStats struct {
	Documents       int
	Alternatives    int
	Assertions      int
	KnownAssertions int
	Intersections   int
	Failures        int
}

// WsPolicyIntersection owns known assertions and both sides of a policy
// intersection.
type WsPolicyIntersection struct {
	cfg PolicyConfig
	mu  sync.Mutex
}

// NewWsPolicyIntersection builds an empty intersection engine with the given
// document and assertion bounds.
func NewWsPolicyIntersection(cfg PolicyConfig) *WsPolicyIntersection {
	return &WsPolicyIntersection{cfg: cfg}
}

// Config returns the limits the engine was built with.
func (w *WsPolicyIntersection) Config() PolicyConfig {
	return w.cfg
}

// RegisterAssertion records one known assertion and its selection strength.
func (w *WsPolicyIntersection) RegisterAssertion(name string, strength int) error {
	return errNotImplemented
}

// KnownAssertions returns the registered assertion names in ascending order.
func (w *WsPolicyIntersection) KnownAssertions() []string {
	return nil
}

// ParsePolicy validates and registers one policy document.
func (w *WsPolicyIntersection) ParsePolicy(name string, alternatives []Alternative) (*PolicyDocument, error) {
	return nil, errNotImplemented
}

// Document returns one registered policy document.
func (w *WsPolicyIntersection) Document(name string) (PolicyDocument, bool) {
	return PolicyDocument{}, false
}

// DropDocument removes one registered policy document.
func (w *WsPolicyIntersection) DropDocument(name string) error {
	return errNotImplemented
}

// Intersect returns the first usable combination of two policy documents.
func (w *WsPolicyIntersection) Intersect(policyA, policyB string) (IntersectionResult, error) {
	return IntersectionResult{}, errNotImplemented
}

// Candidates returns every usable combination ordered by selection priority.
func (w *WsPolicyIntersection) Candidates(policyA, policyB string) ([]IntersectionResult, error) {
	return nil, errNotImplemented
}

// Stats reports documents, alternatives, assertions and intersection calls.
func (w *WsPolicyIntersection) Stats() WsPolicyStats {
	return WsPolicyStats{}
}

// Snapshot exports known assertions, documents and call counters.
func (w *WsPolicyIntersection) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole engine state from a snapshot.
func (w *WsPolicyIntersection) Restore(data []byte) error {
	return errNotImplemented
}
