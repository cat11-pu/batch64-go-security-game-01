package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while changing the randomization flag, deriving execution
// contexts, executing programs and moving guard state through snapshots.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrContextNotFound = errors.New("execution context not found")
	ErrContextExists   = errors.New("execution context already exists")
	ErrContextBudget   = errors.New("execution context budget exhausted")
	ErrNotPrivileged   = errors.New("caller is not privileged")
	ErrAlreadyDisabled = errors.New("randomization already disabled")
	ErrExecBudget      = errors.New("execution record budget exhausted")
	ErrBadSnapshot     = errors.New("malformed aslr guard snapshot")
)

// AslrConfig carries the bounds used by the guard. A non-positive bound means
// no bound.
type AslrConfig struct {
	MaxContexts   int
	MaxExecutions int
}

// ProgramSpec describes the image an execution context is about to run.
type ProgramSpec struct {
	Name    string
	Setuid  bool
	Setgid  bool
	FileCap bool
}

// ContextStatus is the observable state of one execution context.
type ContextStatus struct {
	ContextID  string
	Randomized bool
	Generation int
	Executions int
}

// ExecResult records one completed execution.
type ExecResult struct {
	ContextID  string
	Program    string
	Randomized bool
	Generation int
	Forced     bool
}

// AslrStats reports guard occupancy and the highest flag generation.
type AslrStats struct {
	Contexts       int
	Disabled       int
	Executions     int
	ForcedRestores int
	Generation     int
}

const (
	rootContextID     = "root"
	initialGeneration = 1

	snapshotMagic   = "gsb/batch64-go-safety-sys-02/aslr-disable-guard"
	snapshotVersion = 1
)

// executionRecord is the audited outcome of one program execution.
type executionRecord struct {
	Program    string `json:"program"`
	Randomized bool   `json:"randomized"`
	Generation int    `json:"generation"`
	Forced     bool   `json:"forced"`
}

// contextState holds the mutable randomization state of one context.
type contextState struct {
	id             string
	randomized     bool
	generation     int
	records        []executionRecord
	forcedRestores int
}

func (c *contextState) status() ContextStatus {
	return ContextStatus{
		ContextID:  c.id,
		Randomized: c.randomized,
		Generation: c.generation,
		Executions: len(c.records),
	}
}

// snapshotContext is the serializable form of one execution context.
type snapshotContext struct {
	ID             string            `json:"id"`
	Randomized     bool              `json:"randomized"`
	Generation     int               `json:"generation"`
	ForcedRestores int               `json:"forcedRestores"`
	Records        []executionRecord `json:"records"`
}

// snapshotPayload is the versioned envelope written by Snapshot.
type snapshotPayload struct {
	Magic    string            `json:"magic"`
	Version  int               `json:"version"`
	Contexts []snapshotContext `json:"contexts"`
}

// AslrDisableGuard owns execution contexts, their randomization flags and the
// generation advanced on every flag change. Every transition takes mu, so the
// flag write and the privileged-program decision share one critical section.
type AslrDisableGuard struct {
	cfg      AslrConfig
	mu       sync.Mutex
	contexts map[string]*contextState
}

// NewAslrDisableGuard builds a guard whose root execution context has
// randomization enabled and generation 1.
func NewAslrDisableGuard(cfg AslrConfig) *AslrDisableGuard {
	return &AslrDisableGuard{
		cfg: cfg,
		contexts: map[string]*contextState{
			rootContextID: {
				id:         rootContextID,
				randomized: true,
				generation: initialGeneration,
			},
		},
	}
}

// Config returns the bounds the guard was built with.
func (g *AslrDisableGuard) Config() AslrConfig {
	return g.cfg
}

func blankIdentifier(value string) bool {
	return strings.TrimSpace(value) == ""
}

func (g *AslrDisableGuard) sortedContextIDsLocked() []string {
	ids := make([]string, 0, len(g.contexts))
	for id := range g.contexts {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Spawn derives a child execution context from parentID. The child inherits
// the parent flag and generation captured at spawn time.
func (g *AslrDisableGuard) Spawn(parentID, childID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(parentID) || blankIdentifier(childID) {
		return ErrInvalidRequest
	}
	parent, ok := g.contexts[parentID]
	if !ok {
		return ErrContextNotFound
	}
	if _, exists := g.contexts[childID]; exists {
		return ErrContextExists
	}
	if g.cfg.MaxContexts > 0 && len(g.contexts) >= g.cfg.MaxContexts {
		return ErrContextBudget
	}

	g.contexts[childID] = &contextState{
		id:         childID,
		randomized: parent.randomized,
		generation: parent.generation,
	}
	return nil
}

// RequestDisable turns randomization off for one context. Only privileged
// callers may do so.
func (g *AslrDisableGuard) RequestDisable(contextID string, privileged bool) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(contextID) {
		return ErrInvalidRequest
	}
	ctx, ok := g.contexts[contextID]
	if !ok {
		return ErrContextNotFound
	}
	if !privileged {
		return ErrNotPrivileged
	}
	if !ctx.randomized {
		return ErrAlreadyDisabled
	}

	ctx.randomized = false
	ctx.generation++
	return nil
}

// Enable turns randomization back on for one context. Enabling an already
// enabled context is idempotent and does not advance the generation.
func (g *AslrDisableGuard) Enable(contextID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(contextID) {
		return ErrInvalidRequest
	}
	ctx, ok := g.contexts[contextID]
	if !ok {
		return ErrContextNotFound
	}
	if ctx.randomized {
		return nil
	}

	ctx.randomized = true
	ctx.generation++
	return nil
}

// Execute records one execution and restores randomization first when the
// program carries setuid, setgid or file capabilities. The restore, generation
// advance, counter update and record append happen in the same critical
// section as the privileged-image decision.
func (g *AslrDisableGuard) Execute(contextID string, spec ProgramSpec) (ExecResult, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if blankIdentifier(contextID) {
		return ExecResult{}, ErrInvalidRequest
	}
	ctx, ok := g.contexts[contextID]
	if !ok {
		return ExecResult{}, ErrContextNotFound
	}
	if blankIdentifier(spec.Name) {
		return ExecResult{}, ErrInvalidRequest
	}
	if g.cfg.MaxExecutions > 0 && len(ctx.records) >= g.cfg.MaxExecutions {
		return ExecResult{}, ErrExecBudget
	}

	forcedRestore := spec.Setuid || spec.Setgid || spec.FileCap
	if forcedRestore {
		// Restore ASLR and stamp a generation before the image switch;
		// the three trigger bits collapse into a single restore.
		ctx.randomized = true
		ctx.generation++
		ctx.forcedRestores++
	}

	record := executionRecord{
		Program:    spec.Name,
		Randomized: ctx.randomized,
		Generation: ctx.generation,
		Forced:     forcedRestore,
	}
	ctx.records = append(ctx.records, record)

	return ExecResult{
		ContextID:  contextID,
		Program:    spec.Name,
		Randomized: ctx.randomized,
		Generation: ctx.generation,
		Forced:     forcedRestore,
	}, nil
}

// Status returns one execution context.
func (g *AslrDisableGuard) Status(contextID string) (ContextStatus, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	ctx, ok := g.contexts[contextID]
	if !ok {
		return ContextStatus{}, false
	}
	return ctx.status(), true
}

// Contexts returns every execution context ordered by identifier.
func (g *AslrDisableGuard) Contexts() []ContextStatus {
	g.mu.Lock()
	defer g.mu.Unlock()

	ids := g.sortedContextIDsLocked()
	result := make([]ContextStatus, 0, len(ids))
	for _, id := range ids {
		result = append(result, g.contexts[id].status())
	}
	return result
}

// Stats reports context, execution and forced-restore counters.
func (g *AslrDisableGuard) Stats() AslrStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := AslrStats{Contexts: len(g.contexts)}
	for _, ctx := range g.contexts {
		if !ctx.randomized {
			stats.Disabled++
		}
		stats.Executions += len(ctx.records)
		stats.ForcedRestores += ctx.forcedRestores
		if ctx.generation > stats.Generation {
			stats.Generation = ctx.generation
		}
	}
	return stats
}

// Snapshot exports contexts, flags, generations and execution records.
func (g *AslrDisableGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	payload := snapshotPayload{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Contexts: make([]snapshotContext, 0, len(g.contexts)),
	}
	for _, id := range g.sortedContextIDsLocked() {
		ctx := g.contexts[id]
		records := make([]executionRecord, len(ctx.records))
		copy(records, ctx.records)
		payload.Contexts = append(payload.Contexts, snapshotContext{
			ID:             ctx.id,
			Randomized:     ctx.randomized,
			Generation:     ctx.generation,
			ForcedRestores: ctx.forcedRestores,
			Records:        records,
		})
	}

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces guard state from a snapshot without relaxing any flag that
// is currently enabled. For a context present before the restore, the disabled
// bit is the AND of the live and snapshot values and the generation is the
// maximum of the two; generations never move backwards and ASLR can only be
// tightened.
func (g *AslrDisableGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var payload snapshotPayload
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != snapshotMagic || payload.Version != snapshotVersion || len(payload.Contexts) == 0 {
		return ErrBadSnapshot
	}

	seen := make(map[string]struct{}, len(payload.Contexts))
	for _, entry := range payload.Contexts {
		if blankIdentifier(entry.ID) {
			return ErrBadSnapshot
		}
		if _, duplicate := seen[entry.ID]; duplicate {
			return ErrBadSnapshot
		}
		seen[entry.ID] = struct{}{}
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	restored := make(map[string]*contextState, len(payload.Contexts))
	for _, entry := range payload.Contexts {
		records := make([]executionRecord, len(entry.Records))
		copy(records, entry.Records)

		ctx := &contextState{
			id:             entry.ID,
			randomized:     entry.Randomized,
			generation:     entry.Generation,
			records:        records,
			forcedRestores: entry.ForcedRestores,
		}

		if current, ok := g.contexts[entry.ID]; ok {
			// disabledFinal = disabledLive AND disabledSnapshot, hence the
			// randomized bit is the OR of the two.
			ctx.randomized = current.randomized || entry.Randomized
			if current.generation > ctx.generation {
				ctx.generation = current.generation
			}
		}

		restored[entry.ID] = ctx
	}

	g.contexts = restored
	return nil
}
