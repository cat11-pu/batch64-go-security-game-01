package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Errors reported while publishing relationship snapshots, issuing
// consistency tokens and expanding relationship tuples.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrTokenStale       = errors.New("consistency token is older than the required snapshot")
	ErrTokenUnknown     = errors.New("unknown consistency token")
	ErrSnapshotNotFound = errors.New("snapshot not found")
	ErrTupleNotFound    = errors.New("relationship tuple not found")
	ErrDepthBudget      = errors.New("expansion depth budget exhausted")
	ErrTupleBudget      = errors.New("expansion tuple budget exhausted")
	ErrCycle            = errors.New("relationship cycle detected")
	ErrBadState         = errors.New("malformed relationship state")
)

// Tuple is one relationship statement: an object, a relation and a subject.
// A subject of the form "group:<name>#<relation>" is a userset reference.
type Tuple struct {
	Object   string
	Relation string
	Subject  string
}

// SnapshotConfig carries the expansion budgets. A non-positive budget means
// the corresponding limit is not enforced.
type SnapshotConfig struct {
	MaxDepth  int
	MaxTuples int
}

// Token is a consistency token bound to one subject scope and one snapshot.
type Token struct {
	Snapshot int64
	Scope    string
}

// CheckRequest asks whether a subject holds one relation on one object, using
// a consistency token that must be at least as fresh as RequiredSnapshot.
type CheckRequest struct {
	Object           string
	Relation         string
	Subject          string
	Scope            string
	Token            Token
	RequiredSnapshot int64
}

// ExpandRequest asks for every leaf subject of one object relation at the
// snapshot carried by the token.
type ExpandRequest struct {
	Object           string
	Relation         string
	Scope            string
	Token            Token
	RequiredSnapshot int64
}

// Decision is the outcome of one check together with the snapshot it used.
type Decision struct {
	Allowed  bool
	Snapshot int64
	Visited  int
	Depth    int
}

// TupleSnapshotStats reports the published snapshot and the counters kept by
// the module for auditing.
type TupleSnapshotStats struct {
	Snapshot int64
	Tuples   int
	Writes   int
	Reads    int
	Rejected int
}

type nodeKey struct {
	Object   string
	Relation string
}

type snapshotView struct {
	number int64
	tuples []Tuple
	byNode map[nodeKey][]Tuple
}

type persistedState struct {
	Version   int                 `json:"version"`
	Current   int64               `json:"current"`
	Snapshots []persistedSnapshot `json:"snapshots"`
	Tokens    []Token             `json:"tokens"`
	Stats     TupleSnapshotStats  `json:"stats"`
}

type persistedSnapshot struct {
	Number int64   `json:"number"`
	Tuples []Tuple `json:"tuples"`
}

// RelationshipTupleSnapshot owns the relationship tuple table, its immutable
// snapshots and the consistency tokens handed to readers.
type RelationshipTupleSnapshot struct {
	cfg       SnapshotConfig
	mu        sync.Mutex
	current   int64
	snapshots map[int64]*snapshotView
	tokens    map[Token]struct{}
	stats     TupleSnapshotStats
}

// NewRelationshipTupleSnapshot builds an empty table with the given budgets.
func NewRelationshipTupleSnapshot(cfg SnapshotConfig) *RelationshipTupleSnapshot {
	return &RelationshipTupleSnapshot{
		cfg:       cfg,
		snapshots: map[int64]*snapshotView{0: newSnapshotView(0, nil)},
		tokens:    make(map[Token]struct{}),
	}
}

// Config returns the budgets the module was built with.
func (r *RelationshipTupleSnapshot) Config() SnapshotConfig {
	return r.cfg
}

// CurrentSnapshot returns the newest published snapshot number.
func (r *RelationshipTupleSnapshot) CurrentSnapshot() int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.current
}

// Write publishes a new snapshot containing the given tuples. It returns the
// snapshot number the tuples landed in.
func (r *RelationshipTupleSnapshot) Write(tuples []Tuple) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(tuples) == 0 {
		return 0, ErrInvalidRequest
	}
	for _, tuple := range tuples {
		if !validTuple(tuple) {
			return 0, ErrInvalidRequest
		}
	}

	r.stats.Writes++
	current := r.snapshots[r.current]
	next := append([]Tuple(nil), current.tuples...)
	existing := make(map[Tuple]struct{}, len(next))
	for _, tuple := range next {
		existing[tuple] = struct{}{}
	}

	batchSeen := make(map[Tuple]struct{}, len(tuples))
	changed := false
	for _, tuple := range tuples {
		if _, seen := batchSeen[tuple]; seen {
			continue
		}
		batchSeen[tuple] = struct{}{}
		if _, exists := existing[tuple]; exists {
			continue
		}
		existing[tuple] = struct{}{}
		next = append(next, tuple)
		changed = true
	}

	if !changed {
		return r.current, nil
	}

	r.current++
	view := newSnapshotView(r.current, next)
	r.snapshots[r.current] = view
	r.stats.Snapshot = r.current
	r.stats.Tuples = len(view.tuples)
	return r.current, nil
}

// Delete removes tuples from the current view and publishes a new snapshot.
func (r *RelationshipTupleSnapshot) Delete(tuples []Tuple) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(tuples) == 0 {
		return 0, ErrInvalidRequest
	}
	for _, tuple := range tuples {
		if !validTuple(tuple) {
			return 0, ErrInvalidRequest
		}
	}

	current := r.snapshots[r.current]
	currentTuples := make(map[Tuple]struct{}, len(current.tuples))
	for _, tuple := range current.tuples {
		currentTuples[tuple] = struct{}{}
	}

	removing := make(map[Tuple]struct{}, len(tuples))
	for _, tuple := range tuples {
		if _, exists := currentTuples[tuple]; !exists {
			return 0, ErrTupleNotFound
		}
		removing[tuple] = struct{}{}
	}

	next := make([]Tuple, 0, len(current.tuples))
	for _, tuple := range current.tuples {
		if _, removed := removing[tuple]; removed {
			continue
		}
		next = append(next, tuple)
	}

	r.current++
	view := newSnapshotView(r.current, next)
	r.snapshots[r.current] = view
	r.stats.Snapshot = r.current
	r.stats.Tuples = len(view.tuples)
	return r.current, nil
}

// IssueToken signs a consistency token for one subject scope at the current
// snapshot.
func (r *RelationshipTupleSnapshot) IssueToken(scope string) (Token, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlank(scope) {
		return Token{}, ErrInvalidRequest
	}
	token := Token{Snapshot: r.current, Scope: scope}
	r.tokens[token] = struct{}{}
	return token, nil
}

// Check decides whether the subject holds the relation on the object using
// only the snapshot carried by the token.
func (r *RelationshipTupleSnapshot) Check(req CheckRequest) (Decision, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	decision, err := r.checkLocked(req)
	if err != nil {
		r.stats.Rejected++
		return Decision{}, err
	}
	r.stats.Reads++
	return decision, nil
}

func (r *RelationshipTupleSnapshot) checkLocked(req CheckRequest) (Decision, error) {
	if isBlank(req.Object) || isBlank(req.Relation) || isBlank(req.Subject) || isBlank(req.Scope) {
		return Decision{}, ErrInvalidRequest
	}

	view, err := r.tokenViewLocked(req.Scope, req.Token, req.RequiredSnapshot)
	if err != nil {
		return Decision{}, err
	}

	walker := newExpansionWalker(view, r.cfg)
	root := nodeKey{Object: req.Object, Relation: req.Relation}
	allowed, depth, visited, err := walker.check(root, req.Subject)
	if err != nil {
		return Decision{}, err
	}

	return Decision{
		Allowed:  allowed,
		Snapshot: view.number,
		Visited:  visited,
		Depth:    depth,
	}, nil
}

// Expand returns every leaf subject of the object relation at the token
// snapshot in lexicographic order.
func (r *RelationshipTupleSnapshot) Expand(req ExpandRequest) ([]string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if isBlank(req.Object) || isBlank(req.Relation) || isBlank(req.Scope) {
		return nil, ErrInvalidRequest
	}

	view, err := r.tokenViewLocked(req.Scope, req.Token, req.RequiredSnapshot)
	if err != nil {
		return nil, err
	}

	walker := newExpansionWalker(view, r.cfg)
	root := nodeKey{Object: req.Object, Relation: req.Relation}
	return walker.expand(root)
}

// TuplesAt returns the complete tuple set of one published snapshot.
func (r *RelationshipTupleSnapshot) TuplesAt(snapshot int64) ([]Tuple, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	view, ok := r.snapshots[snapshot]
	if !ok {
		return nil, ErrSnapshotNotFound
	}
	return append([]Tuple(nil), view.tuples...), nil
}

// Stats reports snapshots, tuple counts and counters.
func (r *RelationshipTupleSnapshot) Stats() TupleSnapshotStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

// ExportState serialises every published snapshot and issued token.
func (r *RelationshipTupleSnapshot) ExportState() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	state := persistedState{
		Version: 1,
		Current: r.current,
		Stats:   r.stats,
	}

	for number := int64(0); number <= r.current; number++ {
		view := r.snapshots[number]
		if view == nil {
			return nil, fmt.Errorf("%w: missing snapshot %d", ErrBadState, number)
		}
		state.Snapshots = append(state.Snapshots, persistedSnapshot{
			Number: number,
			Tuples: append([]Tuple(nil), view.tuples...),
		})
	}

	state.Tokens = make([]Token, 0, len(r.tokens))
	for token := range r.tokens {
		state.Tokens = append(state.Tokens, token)
	}
	sort.Slice(state.Tokens, func(i, j int) bool {
		if state.Tokens[i].Snapshot != state.Tokens[j].Snapshot {
			return state.Tokens[i].Snapshot < state.Tokens[j].Snapshot
		}
		return state.Tokens[i].Scope < state.Tokens[j].Scope
	})

	data, err := json.Marshal(state)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadState, err)
	}
	return data, nil
}

// RestoreState replaces the whole module state from a serialised state.
func (r *RelationshipTupleSnapshot) RestoreState(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	var state persistedState
	if err := json.Unmarshal(data, &state); err != nil {
		return fmt.Errorf("%w: %v", ErrBadState, err)
	}
	if state.Version != 1 || state.Current < 0 {
		return fmt.Errorf("%w: unsupported state", ErrBadState)
	}

	views := make(map[int64]*snapshotView, len(state.Snapshots))
	for _, snapshot := range state.Snapshots {
		if snapshot.Number < 0 {
			return fmt.Errorf("%w: invalid snapshot number", ErrBadState)
		}
		if _, exists := views[snapshot.Number]; exists {
			return fmt.Errorf("%w: duplicate snapshot", ErrBadState)
		}
		for _, tuple := range snapshot.Tuples {
			if !validTuple(tuple) {
				return fmt.Errorf("%w: invalid tuple", ErrBadState)
			}
		}
		views[snapshot.Number] = newSnapshotView(snapshot.Number, snapshot.Tuples)
	}

	currentView, ok := views[state.Current]
	if !ok {
		return fmt.Errorf("%w: current snapshot is missing", ErrBadState)
	}
	for number := int64(0); number <= state.Current; number++ {
		if _, ok := views[number]; !ok {
			return fmt.Errorf("%w: snapshot history has a gap", ErrBadState)
		}
	}
	for number := range views {
		if number > state.Current {
			return fmt.Errorf("%w: snapshot is newer than current", ErrBadState)
		}
	}

	tokens := make(map[Token]struct{}, len(state.Tokens))
	for _, token := range state.Tokens {
		if token.Snapshot < 0 || token.Snapshot > state.Current || isBlank(token.Scope) {
			return fmt.Errorf("%w: invalid token", ErrBadState)
		}
		tokens[token] = struct{}{}
	}

	stats := state.Stats
	stats.Snapshot = state.Current
	stats.Tuples = len(currentView.tuples)

	r.current = state.Current
	r.snapshots = views
	r.tokens = tokens
	r.stats = stats
	return nil
}

func (r *RelationshipTupleSnapshot) tokenViewLocked(scope string, token Token, requiredSnapshot int64) (*snapshotView, error) {
	if token.Snapshot < 0 || token.Snapshot > r.current {
		return nil, ErrTokenUnknown
	}
	view := r.snapshots[token.Snapshot]
	if view == nil {
		return nil, ErrTokenUnknown
	}
	if requiredSnapshot > token.Snapshot {
		return nil, ErrTokenStale
	}
	if token.Scope != scope {
		return nil, ErrInvalidRequest
	}
	return view, nil
}

func newSnapshotView(number int64, tuples []Tuple) *snapshotView {
	unique := make([]Tuple, 0, len(tuples))
	seen := make(map[Tuple]struct{}, len(tuples))
	for _, tuple := range tuples {
		if _, ok := seen[tuple]; ok {
			continue
		}
		seen[tuple] = struct{}{}
		unique = append(unique, tuple)
	}

	sort.Slice(unique, func(i, j int) bool {
		if unique[i].Object != unique[j].Object {
			return unique[i].Object < unique[j].Object
		}
		if unique[i].Relation != unique[j].Relation {
			return unique[i].Relation < unique[j].Relation
		}
		return unique[i].Subject < unique[j].Subject
	})

	view := &snapshotView{
		number: number,
		tuples: unique,
		byNode: make(map[nodeKey][]Tuple),
	}
	for _, tuple := range unique {
		node := nodeKey{Object: tuple.Object, Relation: tuple.Relation}
		view.byNode[node] = append(view.byNode[node], tuple)
	}
	return view
}

func validTuple(tuple Tuple) bool {
	return !isBlank(tuple.Object) && !isBlank(tuple.Relation) && !isBlank(tuple.Subject)
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}

type expansionWalker struct {
	view      *snapshotView
	maxDepth  int
	maxTuples int
	visited   int
	deepest   int
	active    map[nodeKey]struct{}
}

func newExpansionWalker(view *snapshotView, cfg SnapshotConfig) *expansionWalker {
	return &expansionWalker{
		view:      view,
		maxDepth:  cfg.MaxDepth,
		maxTuples: cfg.MaxTuples,
		active:    make(map[nodeKey]struct{}),
	}
}

func (w *expansionWalker) check(root nodeKey, target string) (bool, int, int, error) {
	w.active[root] = struct{}{}
	found, _, err := w.match(root, target, 0)
	return found, w.deepest, w.visited, err
}

func (w *expansionWalker) expand(root nodeKey) ([]string, error) {
	w.active[root] = struct{}{}
	leaves := make(map[string]struct{})
	if err := w.collect(root, 0, leaves); err != nil {
		return nil, err
	}

	result := make([]string, 0, len(leaves))
	for subject := range leaves {
		result = append(result, subject)
	}
	sort.Strings(result)
	return result, nil
}

func (w *expansionWalker) match(node nodeKey, target string, depth int) (bool, int, error) {
	if depth > w.deepest {
		w.deepest = depth
	}
	for _, tuple := range w.view.byNode[node] {
		if err := w.consumeTuple(); err != nil {
			return false, depth, err
		}
		if tuple.Subject == target {
			return true, depth, nil
		}

		child, ok := groupReference(tuple.Subject)
		if !ok {
			continue
		}

		childDepth := depth + 1
		if err := w.beforeDescend(child, childDepth); err != nil {
			return false, depth, err
		}
		w.active[child] = struct{}{}
		found, matchedDepth, err := w.match(child, target, childDepth)
		delete(w.active, child)
		if err != nil {
			return false, depth, err
		}
		if found {
			return true, matchedDepth, nil
		}
	}
	return false, depth, nil
}

func (w *expansionWalker) collect(node nodeKey, depth int, leaves map[string]struct{}) error {
	for _, tuple := range w.view.byNode[node] {
		if err := w.consumeTuple(); err != nil {
			return err
		}

		child, ok := groupReference(tuple.Subject)
		if !ok {
			leaves[tuple.Subject] = struct{}{}
			continue
		}

		childDepth := depth + 1
		if err := w.beforeDescend(child, childDepth); err != nil {
			return err
		}
		w.active[child] = struct{}{}
		err := w.collect(child, childDepth, leaves)
		delete(w.active, child)
		if err != nil {
			return err
		}
	}
	return nil
}

func (w *expansionWalker) consumeTuple() error {
	w.visited++
	if w.maxTuples > 0 && w.visited > w.maxTuples {
		return ErrTupleBudget
	}
	return nil
}

func (w *expansionWalker) beforeDescend(child nodeKey, depth int) error {
	if w.maxDepth > 0 && depth > w.maxDepth {
		return ErrDepthBudget
	}
	if _, cycling := w.active[child]; cycling {
		return ErrCycle
	}
	return nil
}

func groupReference(subject string) (nodeKey, bool) {
	if !strings.HasPrefix(subject, "group:") {
		return nodeKey{}, false
	}
	reference := strings.TrimPrefix(subject, "group:")
	name, relation, found := strings.Cut(reference, "#")
	if !found || name == "" || relation == "" {
		return nodeKey{}, false
	}
	return nodeKey{Object: "group:" + name, Relation: relation}, true
}
