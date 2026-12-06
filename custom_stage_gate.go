package task

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
)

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
	drafts    map[string]*draftState
	snapshots map[string][]StageSnapshot
	stats     StageGateStats
}

type draftState struct {
	StageDraft
	spawnSet bool
	goalSet  bool
}

const exportMagic = "gsb/batch64-go-game-other-02/custom-stage-gate"
const exportFormatVersion = 1

type exportPayload struct {
	Magic             string                     `json:"magic"`
	FormatVersion     int                        `json:"formatVersion"`
	Config            StageGateConfig            `json:"config"`
	Drafts            []exportDraft              `json:"drafts"`
	Snapshots         map[string][]StageSnapshot `json:"snapshots"`
	RejectedPublishes int                        `json:"rejectedPublishes"`
}

type exportDraft struct {
	StageID    string           `json:"stageID"`
	Width      int              `json:"width"`
	Height     int              `json:"height"`
	Spawn      Point            `json:"spawn"`
	Goal       Point            `json:"goal"`
	Placements []StagePlacement `json:"placements"`
	SpawnSet   bool             `json:"spawnSet"`
	GoalSet    bool             `json:"goalSet"`
}

// NewCustomStageGate builds an empty gate with the given config.
func NewCustomStageGate(cfg StageGateConfig) *CustomStageGate {
	return &CustomStageGate{
		cfg:       cloneConfig(cfg),
		drafts:    make(map[string]*draftState),
		snapshots: make(map[string][]StageSnapshot),
	}
}

// Config returns the limits the gate was built with.
func (g *CustomStageGate) Config() StageGateConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return cloneConfig(g.cfg)
}

func cloneConfig(cfg StageGateConfig) StageGateConfig {
	cloned := cfg
	if cfg.CategoryBudgets != nil {
		cloned.CategoryBudgets = make(map[string]int, len(cfg.CategoryBudgets))
		for category, budget := range cfg.CategoryBudgets {
			cloned.CategoryBudgets[category] = budget
		}
	}
	if cfg.RequiredCategories != nil {
		cloned.RequiredCategories = make([]string, len(cfg.RequiredCategories))
		copy(cloned.RequiredCategories, cfg.RequiredCategories)
	}
	return cloned
}

func clonePlacements(placements []StagePlacement) []StagePlacement {
	if placements == nil {
		return nil
	}
	return append([]StagePlacement(nil), placements...)
}

func cloneSnapshot(snapshot StageSnapshot) StageSnapshot {
	snapshot.Placements = clonePlacements(snapshot.Placements)
	return snapshot
}

func pointInside(point Point, width, height int) bool {
	return width > 0 && height > 0 &&
		point.X >= 0 && point.X < width &&
		point.Y >= 0 && point.Y < height
}

func validIdentifier(id string) bool {
	return strings.TrimSpace(id) != ""
}

func countCategory(placements []StagePlacement, category string) int {
	count := 0
	for _, placement := range placements {
		if placement.Category == category {
			count++
		}
	}
	return count
}

func buildBlockedSet(placements []StagePlacement) map[Point]struct{} {
	blocked := make(map[Point]struct{})
	for _, placement := range placements {
		if placement.Blocking {
			blocked[Point{X: placement.X, Y: placement.Y}] = struct{}{}
		}
	}
	return blocked
}

func hasReachablePath(draft *draftState) bool {
	if !draft.spawnSet || !draft.goalSet {
		return false
	}
	if !pointInside(draft.Spawn, draft.Width, draft.Height) ||
		!pointInside(draft.Goal, draft.Width, draft.Height) {
		return false
	}

	blocked := buildBlockedSet(draft.Placements)
	if _, ok := blocked[draft.Spawn]; ok {
		return false
	}
	if _, ok := blocked[draft.Goal]; ok {
		return false
	}

	visited := map[Point]struct{}{draft.Spawn: {}}
	queue := []Point{draft.Spawn}
	directions := [4]Point{{X: 1, Y: 0}, {X: -1, Y: 0}, {X: 0, Y: 1}, {X: 0, Y: -1}}

	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if current == draft.Goal {
			return true
		}

		for _, direction := range directions {
			next := Point{X: current.X + direction.X, Y: current.Y + direction.Y}
			if !pointInside(next, draft.Width, draft.Height) {
				continue
			}
			if _, seen := visited[next]; seen {
				continue
			}
			if _, isBlocked := blocked[next]; isBlocked {
				continue
			}
			visited[next] = struct{}{}
			queue = append(queue, next)
		}
	}
	return false
}

func (g *CustomStageGate) validatePublishLocked(draft *draftState) error {
	categoryCounts := make(map[string]int)
	for _, placement := range draft.Placements {
		categoryCounts[placement.Category]++
	}

	for category, budget := range g.cfg.CategoryBudgets {
		if categoryCounts[category] > budget {
			return ErrBudgetExceeded
		}
	}
	if len(draft.Placements) > g.cfg.MaxObjectsPerStage {
		return ErrBudgetExceeded
	}

	for _, category := range g.cfg.RequiredCategories {
		if categoryCounts[category] == 0 {
			return fmt.Errorf("%w: %s", ErrMissingRequired, category)
		}
	}

	if !hasReachablePath(draft) {
		return ErrNoPath
	}
	return nil
}

// CreateDraft registers one empty editable stage draft.
func (g *CustomStageGate) CreateDraft(stageID string, width, height int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validIdentifier(stageID) || width <= 0 || height <= 0 {
		return ErrInvalidStage
	}
	if _, exists := g.drafts[stageID]; exists {
		return ErrStageExists
	}

	g.drafts[stageID] = &draftState{
		StageDraft: StageDraft{
			StageID:    stageID,
			Width:      width,
			Height:     height,
			Placements: []StagePlacement{},
		},
	}
	return nil
}

// Draft returns a copy of one editable draft.
func (g *CustomStageGate) Draft(stageID string) (StageDraft, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	draft, ok := g.drafts[stageID]
	if !ok {
		return StageDraft{}, false
	}

	result := draft.StageDraft
	result.Placements = clonePlacements(draft.Placements)
	return result, true
}

// PlaceObject adds one object to a draft after checking its category budget.
func (g *CustomStageGate) PlaceObject(stageID string, placement StagePlacement) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	draft, ok := g.drafts[stageID]
	if !ok {
		return ErrStageNotFound
	}
	if !validIdentifier(placement.ID) {
		return ErrInvalidPlacement
	}

	budget, categoryKnown := g.cfg.CategoryBudgets[placement.Category]
	if !categoryKnown {
		return ErrUnknownCategory
	}
	if !pointInside(Point{X: placement.X, Y: placement.Y}, draft.Width, draft.Height) {
		return ErrInvalidPlacement
	}
	for _, existing := range draft.Placements {
		if existing.ID == placement.ID {
			return ErrDuplicatePlacement
		}
	}
	if countCategory(draft.Placements, placement.Category) >= budget {
		return ErrBudgetExceeded
	}

	draft.Placements = append(draft.Placements, placement)
	return nil
}

// RemoveObject removes one placement from a draft.
func (g *CustomStageGate) RemoveObject(stageID, placementID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	draft, ok := g.drafts[stageID]
	if !ok {
		return ErrStageNotFound
	}
	for index, placement := range draft.Placements {
		if placement.ID == placementID {
			draft.Placements = append(draft.Placements[:index], draft.Placements[index+1:]...)
			return nil
		}
	}
	return ErrPlacementNotFound
}

// SetSpawn moves the draft spawn point.
func (g *CustomStageGate) SetSpawn(stageID string, point Point) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	draft, ok := g.drafts[stageID]
	if !ok {
		return ErrStageNotFound
	}
	if !pointInside(point, draft.Width, draft.Height) {
		return ErrInvalidPlacement
	}

	draft.Spawn = point
	draft.spawnSet = true
	return nil
}

// SetGoal moves the draft goal point.
func (g *CustomStageGate) SetGoal(stageID string, point Point) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	draft, ok := g.drafts[stageID]
	if !ok {
		return ErrStageNotFound
	}
	if !pointInside(point, draft.Width, draft.Height) {
		return ErrInvalidPlacement
	}

	draft.Goal = point
	draft.goalSet = true
	return nil
}

// Publish validates a draft and freezes it into the next version snapshot.
func (g *CustomStageGate) Publish(stageID string) (StageSnapshot, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshot, err := g.publishLocked(stageID)
	if err != nil {
		g.stats.RejectedPublishes++
		return StageSnapshot{}, err
	}
	return snapshot, nil
}

func (g *CustomStageGate) publishLocked(stageID string) (StageSnapshot, error) {
	draft, ok := g.drafts[stageID]
	if !ok {
		return StageSnapshot{}, ErrStageNotFound
	}
	if err := g.validatePublishLocked(draft); err != nil {
		return StageSnapshot{}, err
	}

	existing := g.snapshots[stageID]
	if len(existing) >= g.cfg.MaxSnapshotsPerStage {
		return StageSnapshot{}, ErrSnapshotLimit
	}

	snapshot := StageSnapshot{
		StageID:    draft.StageID,
		Version:    len(existing) + 1,
		Width:      draft.Width,
		Height:     draft.Height,
		Spawn:      draft.Spawn,
		Goal:       draft.Goal,
		Placements: clonePlacements(draft.Placements),
		Visible:    true,
	}
	g.snapshots[stageID] = append(existing, snapshot)
	return cloneSnapshot(snapshot), nil
}

// Unpublish turns visibility off for every snapshot of one stage without
// deleting the snapshots.
func (g *CustomStageGate) Unpublish(stageID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	snapshots, hasSnapshots := g.snapshots[stageID]
	if !hasSnapshots || len(snapshots) == 0 {
		if _, hasDraft := g.drafts[stageID]; hasDraft {
			return ErrNoSnapshot
		}
		return ErrStageNotFound
	}

	for index := range snapshots {
		snapshots[index].Visible = false
	}
	return nil
}

// Snapshot returns one published version of one stage.
func (g *CustomStageGate) Snapshot(stageID string, version int) (StageSnapshot, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	for _, snapshot := range g.snapshots[stageID] {
		if snapshot.Version == version {
			return cloneSnapshot(snapshot), true
		}
	}
	return StageSnapshot{}, false
}

// Stats reports drafts, published stages, snapshots, visible snapshots and
// rejected publish attempts.
func (g *CustomStageGate) Stats() StageGateStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := StageGateStats{RejectedPublishes: g.stats.RejectedPublishes}
	stats.Drafts = len(g.drafts)
	for _, snapshots := range g.snapshots {
		if len(snapshots) > 0 {
			stats.PublishedStages++
		}
		for _, snapshot := range snapshots {
			stats.Snapshots++
			if snapshot.Visible {
				stats.VisibleSnapshots++
			}
		}
	}
	return stats
}

// Export serialises every draft and published snapshot.
func (g *CustomStageGate) Export() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := exportPayload{
		Magic:             exportMagic,
		FormatVersion:     exportFormatVersion,
		Config:            cloneConfig(g.cfg),
		Drafts:            make([]exportDraft, 0, len(g.drafts)),
		Snapshots:         make(map[string][]StageSnapshot, len(g.snapshots)),
		RejectedPublishes: g.stats.RejectedPublishes,
	}

	for _, draft := range g.drafts {
		payload.Drafts = append(payload.Drafts, exportDraft{
			StageID:    draft.StageID,
			Width:      draft.Width,
			Height:     draft.Height,
			Spawn:      draft.Spawn,
			Goal:       draft.Goal,
			Placements: clonePlacements(draft.Placements),
			SpawnSet:   draft.spawnSet,
			GoalSet:    draft.goalSet,
		})
	}
	for stageID, snapshots := range g.snapshots {
		payload.Snapshots[stageID] = make([]StageSnapshot, len(snapshots))
		for index, snapshot := range snapshots {
			payload.Snapshots[stageID][index] = cloneSnapshot(snapshot)
		}
	}

	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	return data, nil
}

// Import replaces the whole gate state from an exported payload.
func (g *CustomStageGate) Import(data []byte) error {
	if len(strings.TrimSpace(string(data))) == 0 {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	var payload exportPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if payload.Magic != exportMagic || payload.FormatVersion != exportFormatVersion {
		return ErrBadSnapshot
	}

	drafts := make(map[string]*draftState, len(payload.Drafts))
	for _, record := range payload.Drafts {
		if !validIdentifier(record.StageID) || record.Width <= 0 || record.Height <= 0 {
			return ErrBadSnapshot
		}
		if _, exists := drafts[record.StageID]; exists {
			return ErrBadSnapshot
		}

		placements := clonePlacements(record.Placements)
		if placements == nil {
			placements = []StagePlacement{}
		}
		drafts[record.StageID] = &draftState{
			StageDraft: StageDraft{
				StageID:    record.StageID,
				Width:      record.Width,
				Height:     record.Height,
				Spawn:      record.Spawn,
				Goal:       record.Goal,
				Placements: placements,
			},
			spawnSet: record.SpawnSet,
			goalSet:  record.GoalSet,
		}
	}

	snapshots := make(map[string][]StageSnapshot, len(payload.Snapshots))
	for stageID, records := range payload.Snapshots {
		if !validIdentifier(stageID) {
			return ErrBadSnapshot
		}

		versions := make(map[int]struct{}, len(records))
		restored := make([]StageSnapshot, 0, len(records))
		for _, record := range records {
			if record.Version <= 0 || record.Width <= 0 || record.Height <= 0 {
				return ErrBadSnapshot
			}
			if _, exists := versions[record.Version]; exists {
				return ErrBadSnapshot
			}
			versions[record.Version] = struct{}{}

			record.StageID = stageID
			record.Placements = clonePlacements(record.Placements)
			restored = append(restored, record)
		}
		snapshots[stageID] = restored
	}

	g.drafts = drafts
	g.snapshots = snapshots
	g.stats = StageGateStats{RejectedPublishes: payload.RejectedPublishes}
	return nil
}
