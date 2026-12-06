package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while editing drafts, publishing snapshots and changing
// visibility.
var (
	ErrInvalidConfig      = errors.New("invalid gate config")
	ErrInvalidStage       = errors.New("invalid stage")
	ErrStageExists        = errors.New("stage already exists")
	ErrStageNotFound      = errors.New("stage not found")
	ErrInvalidPlacement   = errors.New("invalid placement")
	ErrDuplicatePlacement = errors.New("placement id already used")
	ErrPlacementNotFound  = errors.New("placement not found")
	ErrUnknownCategory    = errors.New("unknown placement category")
	ErrBudgetExceeded     = errors.New("placement budget exceeded")
	ErrMissingRequired    = errors.New("required category missing")
	ErrNoPath             = errors.New("spawn cannot reach goal")
	ErrSnapshotLimit      = errors.New("snapshot limit reached")
	ErrNoSnapshot         = errors.New("no published snapshot")
	ErrBadSnapshot        = errors.New("malformed gate snapshot")
)

// Point is one grid coordinate.
type Point struct {
	X int
	Y int
}

// StagePlacement is one object placed in a custom stage draft.
type StagePlacement struct {
	ID       string
	Category string
	X        int
	Y        int
	Blocking bool
}

// StageDraft is the editable state of one custom stage.
type StageDraft struct {
	StageID    string
	Width      int
	Height     int
	Spawn      Point
	Goal       Point
	Placements []StagePlacement
}

// StageSnapshot is one frozen published version of a custom stage.
type StageSnapshot struct {
	StageID    string
	Version    int
	Width      int
	Height     int
	Spawn      Point
	Goal       Point
	Placements []StagePlacement
	Visible    bool
}

// StageGateConfig carries per-category placement budgets, the required
// categories, the total object limit and the snapshot limit.
type StageGateConfig struct {
	CategoryBudgets      map[string]int
	RequiredCategories   []string
	MaxObjectsPerStage   int
	MaxSnapshotsPerStage int
}

// StageGateStats reports draft and snapshot occupancy.
type StageGateStats struct {
	Drafts            int
	PublishedStages   int
	Snapshots         int
	VisibleSnapshots  int
	RejectedPublishes int
}

// CustomStageGate owns custom stage drafts, placement budgets and published
// snapshots.
type CustomStageGate struct {
	cfg       StageGateConfig
	mu        sync.Mutex
	drafts    map[string]*StageDraft
	snapshots map[string][]StageSnapshot
	stats     StageGateStats
}

// NewCustomStageGate builds an empty gate with the given config.
func NewCustomStageGate(cfg StageGateConfig) *CustomStageGate {
	return &CustomStageGate{
		cfg:       cfg,
		drafts:    make(map[string]*StageDraft),
		snapshots: make(map[string][]StageSnapshot),
	}
}

// Config returns the limits the gate was built with.
func (g *CustomStageGate) Config() StageGateConfig {
	return g.cfg
}

// CreateDraft registers one empty editable stage draft.
func (g *CustomStageGate) CreateDraft(stageID string, width, height int) error {
	return errNotImplemented
}

// Draft returns a copy of one editable draft.
func (g *CustomStageGate) Draft(stageID string) (StageDraft, bool) {
	return StageDraft{}, false
}

// PlaceObject adds one object to a draft after checking its category budget.
func (g *CustomStageGate) PlaceObject(stageID string, placement StagePlacement) error {
	return errNotImplemented
}

// RemoveObject removes one placement from a draft.
func (g *CustomStageGate) RemoveObject(stageID, placementID string) error {
	return errNotImplemented
}

// SetSpawn moves the draft spawn point.
func (g *CustomStageGate) SetSpawn(stageID string, point Point) error {
	return errNotImplemented
}

// SetGoal moves the draft goal point.
func (g *CustomStageGate) SetGoal(stageID string, point Point) error {
	return errNotImplemented
}

// Publish validates a draft and freezes it into the next version snapshot.
func (g *CustomStageGate) Publish(stageID string) (StageSnapshot, error) {
	return StageSnapshot{}, errNotImplemented
}

// Unpublish turns visibility off for every snapshot of one stage without
// deleting the snapshots.
func (g *CustomStageGate) Unpublish(stageID string) error {
	return errNotImplemented
}

// Snapshot returns one published version of one stage.
func (g *CustomStageGate) Snapshot(stageID string, version int) (StageSnapshot, bool) {
	return StageSnapshot{}, false
}

// Stats reports drafts, published stages, snapshots, visible snapshots and
// rejected publish attempts.
func (g *CustomStageGate) Stats() StageGateStats {
	return StageGateStats{}
}

// Export serialises every draft and published snapshot.
func (g *CustomStageGate) Export() ([]byte, error) {
	return nil, errNotImplemented
}

// Import replaces the whole gate state from an exported payload.
func (g *CustomStageGate) Import(data []byte) error {
	return errNotImplemented
}
