package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return ""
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
	templates map[string]TemplateSpec
	rooms     map[string]*roomState
	rollbacks int
	mu        sync.Mutex
}

type roomState struct {
	templateID string
	modifiers  []string
	seats      int
	phase      RoomPhase
	snapshot   RuleSnapshot
}

// NewRoomRuleCompiler builds an empty compiler with the given seat bound.
func NewRoomRuleCompiler(cfg CompilerConfig) *RoomRuleCompiler {
	return &RoomRuleCompiler{
		cfg:       cfg,
		templates: make(map[string]TemplateSpec),
		rooms:     make(map[string]*roomState),
	}
}

// Config returns the limits the compiler was built with.
func (r *RoomRuleCompiler) Config() CompilerConfig {
	return r.cfg
}

// RegisterTemplate registers one rule template and its allowed modifiers.
func (r *RoomRuleCompiler) RegisterTemplate(spec TemplateSpec) error {
	return errNotImplemented
}

// RetireModifier removes a modifier from the allowed set of one template.
// Drafts that already contain the modifier are validated at compile time.
func (r *RoomRuleCompiler) RetireModifier(templateID, modifierID string) error {
	return errNotImplemented
}

// CreateRoom registers one room with its seat count.
func (r *RoomRuleCompiler) CreateRoom(roomID string, seats int) error {
	return errNotImplemented
}

// ApplyTemplate applies one template to one room and starts an empty draft.
func (r *RoomRuleCompiler) ApplyTemplate(roomID, templateID string) error {
	return errNotImplemented
}

// AddModifier applies one modifier to the room draft, replacing any modifier
// of the same mutual exclusion group.
func (r *RoomRuleCompiler) AddModifier(roomID, modifierID string) error {
	return errNotImplemented
}

// RemoveModifier removes one modifier from the room draft.
func (r *RoomRuleCompiler) RemoveModifier(roomID, modifierID string) error {
	return errNotImplemented
}

// Draft returns the editable draft of one room.
func (r *RoomRuleCompiler) Draft(roomID string) (Draft, bool) {
	return Draft{}, false
}

// Compile freezes the current draft into a new read-only rule snapshot.
func (r *RoomRuleCompiler) Compile(roomID string) (RuleSnapshot, error) {
	return RuleSnapshot{}, errNotImplemented
}

// Start locks the room snapshot and marks the room as started.
func (r *RoomRuleCompiler) Start(roomID string) error {
	return errNotImplemented
}

// SnapshotRules returns the last compiled snapshot of one room.
func (r *RoomRuleCompiler) SnapshotRules(roomID string) (RuleSnapshot, bool) {
	return RuleSnapshot{}, false
}

// RestoreDraft loads a recovered draft into an existing room without touching
// the seat count.
func (r *RoomRuleCompiler) RestoreDraft(d Draft) error {
	return errNotImplemented
}

// Stats reports template, room, snapshot, started and rollback counts.
func (r *RoomRuleCompiler) Stats() CompilerStats {
	return CompilerStats{}
}
