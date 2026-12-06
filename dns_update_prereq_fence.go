package task

import "errors"

var errNotImplemented = errors.New("not implemented")

// Errors reported while loading zones, evaluating prerequisites and committing
// staged increments.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrZoneNotFound       = errors.New("zone not found")
	ErrZoneExists         = errors.New("zone already exists")
	ErrPrereqFailed       = errors.New("prerequisite not satisfied")
	ErrLimitExceeded      = errors.New("limit exceeded")
	ErrStageNotFound      = errors.New("update stage not found")
	ErrGenerationConflict = errors.New("snapshot generation conflict")
)

// PrereqKind identifies one of the six prerequisite forms an update request can
// carry.
type PrereqKind int

const (
	PrereqNameExists PrereqKind = iota
	PrereqNameNotExists
	PrereqRRSetExists
	PrereqRRSetNotExists
	PrereqValueExists
	PrereqValueNotExists
)

// Prereq is one prerequisite condition evaluated against a zone snapshot.
type Prereq struct {
	Kind  PrereqKind
	Name  string
	Type  string
	Value string
}

// OpKind tells whether a record operation adds or deletes one record.
type OpKind int

const (
	OpAdd OpKind = iota
	OpDelete
)

// RecordOp is one add or delete operation carried by an update request.
type RecordOp struct {
	Kind  OpKind
	Name  string
	Type  string
	Value string
}

// Record is one normalized zone record.
type Record struct {
	Name  string
	Type  string
	Value string
}

// FenceConfig carries the count limits applied to one update request.
type FenceConfig struct {
	MaxPrereqs      int
	MaxOps          int
	MaxDeltaEntries int
}

// ZoneView is a read-only view of one zone at one snapshot generation.
type ZoneView struct {
	Zone       string
	Generation uint32
	Records    []Record
}

// EvalResult reports the outcome of evaluating a prerequisite set.
type EvalResult struct {
	Passed   bool
	FailedAt int
	Checked  int
}

// Stage is the token returned for a staged increment.
type Stage struct {
	Zone       string
	Token      string
	Generation uint32
	Entries    int
}

// CommitResult reports the effect of a successful commit.
type CommitResult struct {
	Zone    string
	Serial  uint32
	Deleted int
	Added   int
}

// FenceStats reports current zone and staging occupancy.
type FenceStats struct {
	Zones         int
	Records       int
	PendingStages int
	Commits       int
	Rejected      int
}

// DnsUpdatePrereqFence owns zone snapshots, prerequisite evaluation and the
// staged increments committed against one snapshot generation.
type DnsUpdatePrereqFence struct {
	cfg FenceConfig
}

// NewDnsUpdatePrereqFence builds an empty fence with the given limits.
func NewDnsUpdatePrereqFence(cfg FenceConfig) *DnsUpdatePrereqFence {
	return &DnsUpdatePrereqFence{cfg: cfg}
}

// Config returns the limits the fence was built with.
func (f *DnsUpdatePrereqFence) Config() FenceConfig {
	return f.cfg
}

// LoadZone installs an initial zone snapshot and returns its serial.
func (f *DnsUpdatePrereqFence) LoadZone(zoneID string, records []Record) (uint32, error) {
	return 0, errNotImplemented
}

// Serial returns the current serial of a zone.
func (f *DnsUpdatePrereqFence) Serial(zoneID string) (uint32, bool) {
	return 0, false
}

// Snapshot returns a read-only view of the current zone snapshot.
func (f *DnsUpdatePrereqFence) Snapshot(zoneID string) (ZoneView, error) {
	return ZoneView{}, errNotImplemented
}

// Records returns the current records of a zone in sorted order.
func (f *DnsUpdatePrereqFence) Records(zoneID string) ([]Record, error) {
	return nil, errNotImplemented
}

// Evaluate checks a prerequisite set against the current snapshot without
// changing the zone.
func (f *DnsUpdatePrereqFence) Evaluate(zoneID string, prereqs []Prereq) (EvalResult, error) {
	return EvalResult{}, errNotImplemented
}

// Stage evaluates prerequisites and, when they all pass, stores an increment
// against the current snapshot generation.
func (f *DnsUpdatePrereqFence) Stage(zoneID string, prereqs []Prereq, ops []RecordOp) (Stage, error) {
	return Stage{}, errNotImplemented
}

// Commit applies a staged increment if it still belongs to the current
// generation, replacing the snapshot and advancing the serial once.
func (f *DnsUpdatePrereqFence) Commit(zoneID string, stage Stage) (CommitResult, error) {
	return CommitResult{}, errNotImplemented
}

// Abort discards one staged increment.
func (f *DnsUpdatePrereqFence) Abort(zoneID string, token string) error {
	return errNotImplemented
}

// PendingDeltas reports how many increments are staged and uncommitted.
func (f *DnsUpdatePrereqFence) PendingDeltas() int {
	return 0
}

// Stats reports zone, record, staging and commit counters.
func (f *DnsUpdatePrereqFence) Stats() FenceStats {
	return FenceStats{}
}
