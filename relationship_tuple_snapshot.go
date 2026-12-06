package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
// A subject of the form "group:<name>#成员" is a userset reference.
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

// RelationshipTupleSnapshot owns the relationship tuple table, its immutable
// snapshots and the consistency tokens handed to readers.
type RelationshipTupleSnapshot struct {
	cfg SnapshotConfig
	mu  sync.Mutex
}

// NewRelationshipTupleSnapshot builds an empty table with the given budgets.
func NewRelationshipTupleSnapshot(cfg SnapshotConfig) *RelationshipTupleSnapshot {
	return &RelationshipTupleSnapshot{cfg: cfg}
}

// Config returns the budgets the module was built with.
func (r *RelationshipTupleSnapshot) Config() SnapshotConfig {
	return r.cfg
}

// CurrentSnapshot returns the newest published snapshot number.
func (r *RelationshipTupleSnapshot) CurrentSnapshot() int64 {
	return 0
}

// Write publishes a new snapshot containing the given tuples. It returns the
// snapshot number the tuples landed in.
func (r *RelationshipTupleSnapshot) Write(tuples []Tuple) (int64, error) {
	return 0, errNotImplemented
}

// Delete removes tuples from the current view and publishes a new snapshot.
func (r *RelationshipTupleSnapshot) Delete(tuples []Tuple) (int64, error) {
	return 0, errNotImplemented
}

// IssueToken signs a consistency token for one subject scope at the current
// snapshot.
func (r *RelationshipTupleSnapshot) IssueToken(scope string) (Token, error) {
	return Token{}, errNotImplemented
}

// Check decides whether the subject holds the relation on the object using
// only the snapshot carried by the token.
func (r *RelationshipTupleSnapshot) Check(req CheckRequest) (Decision, error) {
	return Decision{}, errNotImplemented
}

// Expand returns every leaf subject of the object relation at the token
// snapshot in lexicographic order.
func (r *RelationshipTupleSnapshot) Expand(req ExpandRequest) ([]string, error) {
	return nil, errNotImplemented
}

// TuplesAt returns the complete tuple set of one published snapshot.
func (r *RelationshipTupleSnapshot) TuplesAt(snapshot int64) ([]Tuple, error) {
	return nil, errNotImplemented
}

// Stats reports snapshots, tuple counts and counters.
func (r *RelationshipTupleSnapshot) Stats() TupleSnapshotStats {
	return TupleSnapshotStats{}
}

// ExportState serialises every published snapshot and issued token.
func (r *RelationshipTupleSnapshot) ExportState() ([]byte, error) {
	return nil, errNotImplemented
}

// RestoreState replaces the whole module state from a serialised state.
func (r *RelationshipTupleSnapshot) RestoreState(data []byte) error {
	return errNotImplemented
}
