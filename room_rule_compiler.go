package task

import (
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering templates and rooms, while editing the
// draft and while compiling the read-only rule snapshot.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrTemplateExists   = errors.New("rule template already registered")
	ErrTemplateNotFound = errors.New("rule template not found")
	ErrModifierUnknown  = errors.New("modifier not declared by template")
	ErrModifierAbsent   = errors.New("modifier not in draft")
	ErrGroupConflict    = errors.New("modifier group conflict")
	ErrRoomExists       = errors.New("room already exists")
	ErrRoomNotFound     = errors.New("room not found")
	ErrNoTemplate       = errors.New("room has no applied template")
	ErrDraftEmpty       = errors.New("draft has no modifiers")
	ErrDraftBudget      = errors.New("draft exceeds modifier budget")
	ErrNoSnapshot       = errors.New("room has no compiled snapshot")
	ErrRoomStarted      = errors.New("room already started")
	ErrBadDraft         = errors.New("malformed draft")
)

// RoomPhase is the stage a room occupies between template application and the
// first start.
type RoomPhase int

const (
	// PhaseEmpty means the room has no applied template.
	PhaseEmpty RoomPhase = iota
	// PhaseEditing means the room has a template applied and an editable draft.
	PhaseEditing
	// PhaseCompiled means a rule snapshot exists and further edits need a new
	// compilation.
	PhaseCompiled
	// PhaseStarted means the room already started with a locked snapshot.
	PhaseStarted
)

// String returns the phase name.
func (p RoomPhase) String() string {
	switch p {
	case PhaseEmpty:
		return "empty"
	case PhaseEditing:
		return "editing"
	case PhaseCompiled:
		return "compiled"
	case PhaseStarted:
		return "started"
	default:
		return "unknown"
	}
}

// ModifierSpec declares one rule modifier and the mutual exclusion group it
// belongs to. At most one modifier of one group may stay in a draft.
type ModifierSpec struct {
	ID    string
	Group string
}

// TemplateSpec is one room rule template: the modifiers it allows and the
// bounds on modifier and group counts.
type TemplateSpec struct {
	ID           string
	Modifiers    []ModifierSpec
	MaxModifiers int
	MaxGroups    int
}

// CompilerConfig carries the seat bound. A non-positive MaxSeats means no
// bound.
type CompilerConfig struct {
	MaxSeats int
}

// Draft is the editable view of one room before a snapshot is compiled.
type Draft struct {
	RoomID     string
	TemplateID string
	Modifiers  []string
	Seats      int
	Phase      RoomPhase
}

// RuleSnapshot is one immutable compilation result of a room draft.
type RuleSnapshot struct {
	RoomID     string
	TemplateID string
	Version    int
	Modifiers  []string
	Locked     bool
}

// CompilerStats reports the compiler occupancy.
type CompilerStats struct {
	Templates int
	Rooms     int
	Compiled  int
	Started   int
	Rollbacks int
}

// RoomRuleCompiler owns rule templates, room drafts and compiled rule
// snapshots.
type RoomRuleCompiler struct {
	cfg       CompilerConfig
	templates map[string]*templateState
	rooms     map[string]*roomState
	rollbacks int
	mu        sync.RWMutex
}

type templateState struct {
	modifiers    map[string]*templateModifier
	maxModifiers int
	maxGroups    int
}

type templateModifier struct {
	group  string
	active bool
}

type roomState struct {
	templateID  string
	modifiers   []string
	seats       int
	phase       RoomPhase
	snapshot    RuleSnapshot
	hasSnapshot bool
	version     int
}

// NewRoomRuleCompiler builds an empty compiler with the given seat bound.
func NewRoomRuleCompiler(cfg CompilerConfig) *RoomRuleCompiler {
	return &RoomRuleCompiler{
		cfg:       cfg,
		templates: make(map[string]*templateState),
		rooms:     make(map[string]*roomState),
	}
}

// Config returns the limits the compiler was built with.
func (r *RoomRuleCompiler) Config() CompilerConfig {
	return r.cfg
}

// RegisterTemplate registers one rule template and its allowed modifiers.
func (r *RoomRuleCompiler) RegisterTemplate(spec TemplateSpec) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(spec.ID) == "" {
		return ErrInvalidRequest
	}
	if _, exists := r.templates[spec.ID]; exists {
		return ErrTemplateExists
	}
	if spec.MaxModifiers < 0 || spec.MaxGroups < 0 ||
		len(spec.Modifiers) > spec.MaxModifiers {
		return ErrInvalidRequest
	}

	modifiers := make(map[string]*templateModifier, len(spec.Modifiers))
	groups := make(map[string]struct{}, len(spec.Modifiers))
	for _, modifier := range spec.Modifiers {
		if strings.TrimSpace(modifier.ID) == "" || strings.TrimSpace(modifier.Group) == "" {
			return ErrInvalidRequest
		}
		if _, exists := modifiers[modifier.ID]; exists {
			return ErrInvalidRequest
		}
		modifiers[modifier.ID] = &templateModifier{
			group:  modifier.Group,
			active: true,
		}
		groups[modifier.Group] = struct{}{}
	}
	if len(groups) > spec.MaxGroups {
		return ErrInvalidRequest
	}

	r.templates[spec.ID] = &templateState{
		modifiers:    modifiers,
		maxModifiers: spec.MaxModifiers,
		maxGroups:    spec.MaxGroups,
	}
	return nil
}

// RetireModifier removes a modifier from the allowed set of one template.
// Drafts that already contain the modifier are validated at compile time.
func (r *RoomRuleCompiler) RetireModifier(templateID, modifierID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	template, exists := r.templates[templateID]
	if !exists {
		return ErrTemplateNotFound
	}
	modifier, exists := template.modifiers[modifierID]
	if !exists || !modifier.active {
		return ErrModifierUnknown
	}
	modifier.active = false
	return nil
}

// CreateRoom registers one room with its seat count.
func (r *RoomRuleCompiler) CreateRoom(roomID string, seats int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(roomID) == "" {
		return ErrInvalidRequest
	}
	if _, exists := r.rooms[roomID]; exists {
		return ErrRoomExists
	}
	if seats < 1 || (r.cfg.MaxSeats > 0 && seats > r.cfg.MaxSeats) {
		return ErrInvalidRequest
	}

	r.rooms[roomID] = &roomState{
		seats: seats,
		phase: PhaseEmpty,
	}
	return nil
}

// ApplyTemplate applies one template to one room and starts an empty draft.
func (r *RoomRuleCompiler) ApplyTemplate(roomID, templateID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	room, exists := r.rooms[roomID]
	if !exists {
		return ErrRoomNotFound
	}
	if _, exists := r.templates[templateID]; !exists {
		return ErrTemplateNotFound
	}
	if room.phase == PhaseStarted {
		return ErrRoomStarted
	}

	room.templateID = templateID
	room.modifiers = nil
	room.phase = PhaseEditing
	return nil
}

// AddModifier applies one modifier to the room draft, replacing any modifier
// of the same mutual exclusion group.
func (r *RoomRuleCompiler) AddModifier(roomID, modifierID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	room, exists := r.rooms[roomID]
	if !exists {
		return ErrRoomNotFound
	}
	if room.templateID == "" {
		return ErrNoTemplate
	}
	template, exists := r.templates[room.templateID]
	if !exists {
		return ErrTemplateNotFound
	}
	modifier, declared := template.modifiers[modifierID]
	if !declared || !modifier.active {
		return ErrModifierUnknown
	}
	group := modifier.group

	kept := make([]string, 0, len(room.modifiers)+1)
	for _, existingID := range room.modifiers {
		if existingID == modifierID {
			continue
		}
		if existing, ok := template.modifiers[existingID]; ok && existing.group == group {
			continue
		}
		kept = append(kept, existingID)
	}
	kept = append(kept, modifierID)
	room.modifiers = kept
	if room.phase != PhaseStarted {
		room.phase = PhaseEditing
	}
	return nil
}

// RemoveModifier removes one modifier from the room draft.
func (r *RoomRuleCompiler) RemoveModifier(roomID, modifierID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	room, exists := r.rooms[roomID]
	if !exists {
		return ErrRoomNotFound
	}
	kept := make([]string, 0, len(room.modifiers))
	found := false
	for _, existingID := range room.modifiers {
		if existingID == modifierID {
			found = true
			continue
		}
		kept = append(kept, existingID)
	}
	if !found {
		return ErrModifierAbsent
	}

	room.modifiers = kept
	if room.phase != PhaseStarted {
		room.phase = PhaseEditing
	}
	return nil
}

// Draft returns the editable draft of one room.
func (r *RoomRuleCompiler) Draft(roomID string) (Draft, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	room, exists := r.rooms[roomID]
	if !exists {
		return Draft{}, false
	}
	return Draft{
		RoomID:     roomID,
		TemplateID: room.templateID,
		Modifiers:  cloneStrings(room.modifiers),
		Seats:      room.seats,
		Phase:      room.phase,
	}, true
}

// Compile freezes the current draft into a new read-only rule snapshot.
func (r *RoomRuleCompiler) Compile(roomID string) (RuleSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	room, exists := r.rooms[roomID]
	if !exists {
		return RuleSnapshot{}, ErrRoomNotFound
	}
	if room.phase == PhaseStarted {
		return RuleSnapshot{}, ErrRoomStarted
	}
	if room.templateID == "" {
		return RuleSnapshot{}, ErrNoTemplate
	}
	template, exists := r.templates[room.templateID]
	if !exists {
		return RuleSnapshot{}, ErrNoTemplate
	}
	if len(room.modifiers) == 0 {
		return RuleSnapshot{}, ErrDraftEmpty
	}

	if err := validateDraft(room.modifiers, template); err != nil {
		r.rollbackRoom(room)
		r.rollbacks++
		return RuleSnapshot{}, err
	}

	modifiers := cloneStrings(room.modifiers)
	sort.Strings(modifiers)
	room.version++
	room.snapshot = RuleSnapshot{
		RoomID:     roomID,
		TemplateID: room.templateID,
		Version:    room.version,
		Modifiers:  modifiers,
	}
	room.hasSnapshot = true
	room.phase = PhaseCompiled
	return cloneSnapshot(room.snapshot), nil
}

// Start locks the room snapshot and marks the room as started.
func (r *RoomRuleCompiler) Start(roomID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	room, exists := r.rooms[roomID]
	if !exists {
		return ErrRoomNotFound
	}
	if room.phase == PhaseStarted {
		return ErrRoomStarted
	}
	if !room.hasSnapshot {
		return ErrNoSnapshot
	}

	room.snapshot.Locked = true
	room.phase = PhaseStarted
	return nil
}

// SnapshotRules returns the last compiled snapshot of one room.
func (r *RoomRuleCompiler) SnapshotRules(roomID string) (RuleSnapshot, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	room, exists := r.rooms[roomID]
	if !exists || !room.hasSnapshot {
		return RuleSnapshot{}, false
	}
	return cloneSnapshot(room.snapshot), true
}

// RestoreDraft loads a recovered draft into an existing room without touching
// the seat count.
func (r *RoomRuleCompiler) RestoreDraft(d Draft) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if strings.TrimSpace(d.RoomID) == "" {
		return ErrInvalidRequest
	}
	room, exists := r.rooms[d.RoomID]
	if !exists {
		return ErrRoomNotFound
	}
	if _, exists := r.templates[d.TemplateID]; !exists {
		return ErrTemplateNotFound
	}

	room.templateID = d.TemplateID
	room.modifiers = cloneStrings(d.Modifiers)
	if room.phase != PhaseStarted {
		room.phase = PhaseEditing
	}
	return nil
}

// Stats reports template, room, snapshot, started and rollback counts.
func (r *RoomRuleCompiler) Stats() CompilerStats {
	r.mu.RLock()
	defer r.mu.RUnlock()

	stats := CompilerStats{
		Templates: len(r.templates),
		Rooms:     len(r.rooms),
		Rollbacks: r.rollbacks,
	}
	for _, room := range r.rooms {
		if room.hasSnapshot {
			stats.Compiled++
		}
		if room.phase == PhaseStarted {
			stats.Started++
		}
	}
	return stats
}

func validateDraft(modifiers []string, template *templateState) error {
	if len(modifiers) > template.maxModifiers {
		return ErrDraftBudget
	}

	groups := make(map[string]struct{}, len(modifiers))
	for _, modifierID := range modifiers {
		modifier, exists := template.modifiers[modifierID]
		if !exists || !modifier.active {
			return ErrModifierUnknown
		}
		if _, exists := groups[modifier.group]; exists {
			return ErrGroupConflict
		}
		groups[modifier.group] = struct{}{}
		if len(groups) > template.maxGroups {
			return ErrDraftBudget
		}
	}
	return nil
}

func (r *RoomRuleCompiler) rollbackRoom(room *roomState) {
	room.templateID = ""
	room.modifiers = nil
	room.phase = PhaseEmpty
	room.snapshot = RuleSnapshot{}
	room.hasSnapshot = false
	room.version = 0
}

func cloneStrings(values []string) []string {
	if len(values) == 0 {
		return nil
	}
	return append([]string(nil), values...)
}

func cloneSnapshot(snapshot RuleSnapshot) RuleSnapshot {
	snapshot.Modifiers = cloneStrings(snapshot.Modifiers)
	return snapshot
}
