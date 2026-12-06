package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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

// AslrDisableGuard owns execution contexts, their randomization flags and the
// generation advanced on every flag change.
type AslrDisableGuard struct {
	cfg AslrConfig
	mu  sync.Mutex
}

// NewAslrDisableGuard builds a guard whose root execution context has
// randomization enabled and generation 1.
func NewAslrDisableGuard(cfg AslrConfig) *AslrDisableGuard {
	return &AslrDisableGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *AslrDisableGuard) Config() AslrConfig {
	return g.cfg
}

// Spawn derives a child execution context from parentID. The child inherits
// the flag and generation of the parent.
func (g *AslrDisableGuard) Spawn(parentID, childID string) error {
	return errNotImplemented
}

// RequestDisable turns randomization off for one context. Only privileged
// callers may do so.
func (g *AslrDisableGuard) RequestDisable(contextID string, privileged bool) error {
	return errNotImplemented
}

// Enable turns randomization back on for one context.
func (g *AslrDisableGuard) Enable(contextID string) error {
	return errNotImplemented
}

// Execute records one execution and restores randomization first when the
// program carries setuid, setgid or file capabilities.
func (g *AslrDisableGuard) Execute(contextID string, spec ProgramSpec) (ExecResult, error) {
	return ExecResult{}, errNotImplemented
}

// Status returns one execution context.
func (g *AslrDisableGuard) Status(contextID string) (ContextStatus, bool) {
	return ContextStatus{}, false
}

// Contexts returns every execution context ordered by identifier.
func (g *AslrDisableGuard) Contexts() []ContextStatus {
	return nil
}

// Stats reports context, execution and forced-restore counters.
func (g *AslrDisableGuard) Stats() AslrStats {
	return AslrStats{}
}

// Snapshot exports contexts, flags, generations and execution records.
func (g *AslrDisableGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces guard state from a snapshot without relaxing any flag that
// is currently enabled.
func (g *AslrDisableGuard) Restore(data []byte) error {
	return errNotImplemented
}
