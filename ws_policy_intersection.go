package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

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
	cfg           PolicyConfig
	mu            sync.Mutex
	assertions    map[string]int
	documents     map[string]PolicyDocument
	intersections int
	failures      int
}

// NewWsPolicyIntersection builds an empty intersection engine with the given
// document and assertion bounds.
func NewWsPolicyIntersection(cfg PolicyConfig) *WsPolicyIntersection {
	return &WsPolicyIntersection{
		cfg:        cfg,
		assertions: make(map[string]int),
		documents:  make(map[string]PolicyDocument),
	}
}

// Config returns the limits the engine was built with.
func (w *WsPolicyIntersection) Config() PolicyConfig {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.cfg
}

// RegisterAssertion records one known assertion and its selection strength.
func (w *WsPolicyIntersection) RegisterAssertion(name string, strength int) error {
	if isBlank(name) || strength < 0 {
		return ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.assertions == nil {
		w.assertions = make(map[string]int)
	}

	if _, exists := w.assertions[name]; exists {
		return ErrAssertionRegistered
	}
	w.assertions[name] = strength
	return nil
}

// KnownAssertions returns the registered assertion names in ascending order.
func (w *WsPolicyIntersection) KnownAssertions() []string {
	w.mu.Lock()
	defer w.mu.Unlock()

	names := make([]string, 0, len(w.assertions))
	for name := range w.assertions {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ParsePolicy validates and registers one policy document.
func (w *WsPolicyIntersection) ParsePolicy(name string, alternatives []Alternative) (*PolicyDocument, error) {
	if isBlank(name) {
		return nil, ErrInvalidRequest
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.documents == nil {
		w.documents = make(map[string]PolicyDocument)
	}

	if _, exists := w.documents[name]; exists {
		return nil, ErrDocumentExists
	}
	if len(alternatives) == 0 {
		return nil, ErrEmptyPolicy
	}
	if w.cfg.MaxAlternatives > 0 && len(alternatives) > w.cfg.MaxAlternatives {
		return nil, ErrPolicyBudget
	}

	seenAlternatives := make(map[string]struct{}, len(alternatives))
	for _, alternative := range alternatives {
		if isBlank(alternative.Name) {
			return nil, ErrInvalidPolicy
		}
		if _, exists := seenAlternatives[alternative.Name]; exists {
			return nil, ErrInvalidPolicy
		}
		seenAlternatives[alternative.Name] = struct{}{}
		if w.cfg.MaxAssertions > 0 && len(alternative.Assertions) > w.cfg.MaxAssertions {
			return nil, ErrPolicyBudget
		}
		for _, assertion := range alternative.Assertions {
			if isBlank(assertion.Name) {
				return nil, ErrInvalidPolicy
			}
			for key := range assertion.Parameters {
				if isBlank(key) {
					return nil, ErrInvalidPolicy
				}
			}
		}
	}

	document := PolicyDocument{Name: name, Alternatives: cloneAlternatives(alternatives)}
	w.documents[name] = document
	stored := cloneDocument(document)
	return &stored, nil
}

// Document returns one registered policy document.
func (w *WsPolicyIntersection) Document(name string) (PolicyDocument, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()

	document, ok := w.documents[name]
	if !ok {
		return PolicyDocument{}, false
	}
	return cloneDocument(document), true
}

// DropDocument removes one registered policy document.
func (w *WsPolicyIntersection) DropDocument(name string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, ok := w.documents[name]; !ok {
		return ErrDocumentNotFound
	}
	delete(w.documents, name)
	return nil
}

// Intersect returns the first usable combination of two policy documents.
func (w *WsPolicyIntersection) Intersect(policyA, policyB string) (IntersectionResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.intersections++
	candidates, err := w.candidatesLocked(policyA, policyB)
	if err != nil {
		w.failures++
		return IntersectionResult{}, err
	}
	return candidates[0], nil
}

// Candidates returns every usable combination ordered by selection priority.
func (w *WsPolicyIntersection) Candidates(policyA, policyB string) ([]IntersectionResult, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.intersections++
	candidates, err := w.candidatesLocked(policyA, policyB)
	if err != nil {
		w.failures++
		return nil, err
	}
	return candidates, nil
}

// Stats reports documents, alternatives, assertions and intersection calls.
func (w *WsPolicyIntersection) Stats() WsPolicyStats {
	w.mu.Lock()
	defer w.mu.Unlock()

	stats := WsPolicyStats{
		Documents:       len(w.documents),
		KnownAssertions: len(w.assertions),
		Intersections:   w.intersections,
		Failures:        w.failures,
	}
	for _, document := range w.documents {
		stats.Alternatives += len(document.Alternatives)
		for _, alternative := range document.Alternatives {
			stats.Assertions += len(alternative.Assertions)
		}
	}
	return stats
}

const snapshotVersion = 1

type policySnapshot struct {
	Version         int              `json:"version"`
	KnownAssertions map[string]int   `json:"knownAssertions"`
	Documents       []PolicyDocument `json:"documents"`
	Intersections   int              `json:"intersections"`
	Failures        int              `json:"failures"`
}

// Snapshot exports known assertions, documents and call counters.
func (w *WsPolicyIntersection) Snapshot() ([]byte, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	known := make(map[string]int, len(w.assertions))
	for name, strength := range w.assertions {
		known[name] = strength
	}

	names := make([]string, 0, len(w.documents))
	for name := range w.documents {
		names = append(names, name)
	}
	sort.Strings(names)
	documents := make([]PolicyDocument, 0, len(names))
	for _, name := range names {
		documents = append(documents, cloneDocument(w.documents[name]))
	}

	data, err := json.Marshal(policySnapshot{
		Version:         snapshotVersion,
		KnownAssertions: known,
		Documents:       documents,
		Intersections:   w.intersections,
		Failures:        w.failures,
	})
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole engine state from a snapshot.
func (w *WsPolicyIntersection) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot policySnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != snapshotVersion || snapshot.KnownAssertions == nil || snapshot.Documents == nil {
		return ErrBadSnapshot
	}
	if snapshot.Intersections < 0 || snapshot.Failures < 0 {
		return ErrBadSnapshot
	}

	known := make(map[string]int, len(snapshot.KnownAssertions))
	for name, strength := range snapshot.KnownAssertions {
		if isBlank(name) || strength < 0 {
			return ErrBadSnapshot
		}
		known[name] = strength
	}

	documents := make(map[string]PolicyDocument, len(snapshot.Documents))
	for _, document := range snapshot.Documents {
		if isBlank(document.Name) {
			return ErrBadSnapshot
		}
		if _, exists := documents[document.Name]; exists {
			return ErrBadSnapshot
		}
		if len(document.Alternatives) == 0 {
			return ErrBadSnapshot
		}

		seenAlternatives := make(map[string]struct{}, len(document.Alternatives))
		for _, alternative := range document.Alternatives {
			if isBlank(alternative.Name) {
				return ErrBadSnapshot
			}
			if _, exists := seenAlternatives[alternative.Name]; exists {
				return ErrBadSnapshot
			}
			seenAlternatives[alternative.Name] = struct{}{}
			for _, assertion := range alternative.Assertions {
				if isBlank(assertion.Name) {
					return ErrBadSnapshot
				}
				for key := range assertion.Parameters {
					if isBlank(key) {
						return ErrBadSnapshot
					}
				}
			}
		}
		documents[document.Name] = cloneDocument(document)
	}

	w.mu.Lock()
	w.assertions = known
	w.documents = documents
	w.intersections = snapshot.Intersections
	w.failures = snapshot.Failures
	w.mu.Unlock()
	return nil
}

func (w *WsPolicyIntersection) candidatesLocked(policyA, policyB string) ([]IntersectionResult, error) {
	documentA, okA := w.documents[policyA]
	documentB, okB := w.documents[policyB]
	if !okA || !okB {
		return nil, ErrPolicyNotFound
	}

	candidates := make([]IntersectionResult, 0)
	for indexA, alternativeA := range documentA.Alternatives {
		if !w.alternativeUsable(alternativeA) {
			continue
		}
		for indexB, alternativeB := range documentB.Alternatives {
			if !w.alternativeUsable(alternativeB) {
				continue
			}

			shared, ok := w.intersectionOf(alternativeA, alternativeB)
			if !ok || len(shared) == 0 {
				continue
			}

			strength := 0
			seenNames := make(map[string]struct{}, len(shared))
			for _, assertion := range shared {
				if _, seen := seenNames[assertion.Name]; seen {
					continue
				}
				seenNames[assertion.Name] = struct{}{}
				strength += w.assertions[assertion.Name]
			}

			candidates = append(candidates, IntersectionResult{
				PolicyA: policyA,
				PolicyB: policyB,
				IndexA:  indexA,
				IndexB:  indexB,
				Alternative: Alternative{
					Name:       alternativeA.Name + "+" + alternativeB.Name,
					Assertions: shared,
				},
				Strength: strength,
				Matched:  len(shared),
			})
		}
	}

	if len(candidates) == 0 {
		return nil, ErrEmptyIntersection
	}

	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].Strength != candidates[j].Strength {
			return candidates[i].Strength > candidates[j].Strength
		}
		if candidates[i].Matched != candidates[j].Matched {
			return candidates[i].Matched > candidates[j].Matched
		}
		if candidates[i].IndexA != candidates[j].IndexA {
			return candidates[i].IndexA < candidates[j].IndexA
		}
		return candidates[i].IndexB < candidates[j].IndexB
	})
	return candidates, nil
}

func (w *WsPolicyIntersection) alternativeUsable(alternative Alternative) bool {
	for _, assertion := range alternative.Assertions {
		if assertion.Required {
			if _, known := w.assertions[assertion.Name]; !known {
				return false
			}
		}
	}
	return true
}

func (w *WsPolicyIntersection) intersectionOf(alternativeA, alternativeB Alternative) ([]Assertion, bool) {
	for _, assertionA := range alternativeA.Assertions {
		for _, assertionB := range alternativeB.Assertions {
			if assertionA.Name != assertionB.Name || equalParameters(assertionA.Parameters, assertionB.Parameters) {
				continue
			}
			if assertionA.Required || assertionB.Required {
				return nil, false
			}
		}
	}

	shared := make([]Assertion, 0)
	for _, assertionA := range alternativeA.Assertions {
		if _, known := w.assertions[assertionA.Name]; !known {
			continue
		}
		_, found := findEqualAssertion(alternativeB.Assertions, assertionA)
		if !found {
			continue
		}

		required := assertionA.Required || hasRequiredEqualAssertion(alternativeB.Assertions, assertionA)
		merged := false
		for index := range shared {
			if equalAssertion(shared[index], assertionA) {
				shared[index].Required = shared[index].Required || required
				merged = true
				break
			}
		}
		if merged {
			continue
		}
		assertion := cloneAssertion(assertionA)
		assertion.Required = required
		shared = append(shared, assertion)
	}
	return shared, true
}

func hasRequiredEqualAssertion(assertions []Assertion, target Assertion) bool {
	for _, assertion := range assertions {
		if assertion.Required && equalAssertion(assertion, target) {
			return true
		}
	}
	return false
}

func findEqualAssertion(assertions []Assertion, target Assertion) (Assertion, bool) {
	for _, assertion := range assertions {
		if equalAssertion(assertion, target) {
			return assertion, true
		}
	}
	return Assertion{}, false
}

func equalAssertion(a, b Assertion) bool {
	return a.Name == b.Name && equalParameters(a.Parameters, b.Parameters)
}

func equalParameters(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		other, ok := b[key]
		if !ok || other != value {
			return false
		}
	}
	return true
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

func cloneDocument(document PolicyDocument) PolicyDocument {
	return PolicyDocument{Name: document.Name, Alternatives: cloneAlternatives(document.Alternatives)}
}

func cloneAlternatives(alternatives []Alternative) []Alternative {
	if alternatives == nil {
		return nil
	}
	cloned := make([]Alternative, len(alternatives))
	for i, alternative := range alternatives {
		cloned[i] = Alternative{Name: alternative.Name}
		if alternative.Assertions != nil {
			cloned[i].Assertions = make([]Assertion, len(alternative.Assertions))
			for j, assertion := range alternative.Assertions {
				cloned[i].Assertions[j] = cloneAssertion(assertion)
			}
		}
	}
	return cloned
}

func cloneAssertion(assertion Assertion) Assertion {
	cloned := Assertion{Name: assertion.Name, Required: assertion.Required}
	if assertion.Parameters != nil {
		cloned.Parameters = make(map[string]string, len(assertion.Parameters))
		for key, value := range assertion.Parameters {
			cloned.Parameters[key] = value
		}
	}
	return cloned
}
