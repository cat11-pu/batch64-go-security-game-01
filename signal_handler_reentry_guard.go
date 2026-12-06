package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering handlers, delivering signals and draining
// the pending bitmap.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrHandlerUnknown      = errors.New("signal handler not registered")
	ErrHandlerExists       = errors.New("signal handler already registered")
	ErrUnsafeOperation     = errors.New("operation is not allowed inside a signal handler")
	ErrUndeclaredOperation = errors.New("operation was not declared at registration")
	ErrNotInHandler        = errors.New("signal handler is not running")
	ErrInHandler           = errors.New("operation is not allowed while a handler runs")
	ErrHandlerOrder        = errors.New("handler completion is out of order")
	ErrMaskEmpty           = errors.New("no signal mask frame to restore")
	ErrMaskOrder           = errors.New("signal mask frame is out of order")
	ErrNestingBudget       = errors.New("handler nesting budget exhausted")
	ErrPendingBudget       = errors.New("pending signal count budget exhausted")
	ErrBadSnapshot         = errors.New("malformed signal guard snapshot")
)

// SignalConfig carries the bound on one signal's pending count, the handler
// nesting depth and the number of signals carrying a pending bit. Non-positive
// values mean no bound.
type SignalConfig struct {
	MaxPendingPerSignal int
	MaxNestingDepth     int
	MaxDeferred         int
}

// HandlerOp is one operation a handler may declare and later invoke.
type HandlerOp int

// Operations a handler may declare; the last two are never signal safe.
const (
	OpSetPending HandlerOp = iota
	OpMergePendingCount
	OpSetDone
	OpTakeLock
	OpAllocate
)

// HandlerSpec is one handler registration.
type HandlerSpec struct {
	Signal string
	Ops    []HandlerOp
	Mask   []string
}

// Delivery reports what one signal delivery did.
type Delivery struct {
	Signal   string
	Entered  bool
	Deferred bool
	Depth    int
	Pending  int
}

// HandlerState is the per signal state visible to callers.
type HandlerState struct {
	Registered   bool
	Running      bool
	Depth        int
	Pending      bool
	PendingCount int
	Done         bool
	Masked       bool
}

// SignalStats reports delivery, drain and violation counters.
type SignalStats struct {
	Deliveries uint64
	Entered    uint64
	Deferred   uint64
	Violations uint64
	Drains     uint64
	MaxDepth   int
}

// SignalHandlerReentryGuard owns the handler table, the pending bitmap, the
// entry stack and the mask frame stack.
type SignalHandlerReentryGuard struct {
	cfg SignalConfig
	mu  sync.Mutex
}

// NewSignalHandlerReentryGuard builds an empty guard with the given bounds.
func NewSignalHandlerReentryGuard(cfg SignalConfig) *SignalHandlerReentryGuard {
	return &SignalHandlerReentryGuard{cfg: cfg}
}

// Config returns the bounds the guard was built with.
func (g *SignalHandlerReentryGuard) Config() SignalConfig {
	return g.cfg
}

// Register validates one handler spec and records it.
func (g *SignalHandlerReentryGuard) Register(spec HandlerSpec) error {
	return errNotImplemented
}

// Deliver delivers one signal to its registered handler.
func (g *SignalHandlerReentryGuard) Deliver(signal string) (Delivery, error) {
	return Delivery{}, errNotImplemented
}

// Complete finishes the innermost running handler for the signal.
func (g *SignalHandlerReentryGuard) Complete(signal string) error {
	return errNotImplemented
}

// Drain clears the pending bit outside of any handler and returns the merged
// pending count.
func (g *SignalHandlerReentryGuard) Drain(signal string) (int, error) {
	return 0, errNotImplemented
}

// Invoke performs one declared handler operation inside the running handler.
func (g *SignalHandlerReentryGuard) Invoke(signal string, op HandlerOp) error {
	return errNotImplemented
}

// PushMask masks one signal and remembers the previous mask layer.
func (g *SignalHandlerReentryGuard) PushMask(signal string) error {
	return errNotImplemented
}

// PopMask restores the previous mask layer for the given signal.
func (g *SignalHandlerReentryGuard) PopMask(signal string) error {
	return errNotImplemented
}

// Masked reports whether one signal is currently masked.
func (g *SignalHandlerReentryGuard) Masked(signal string) bool {
	return false
}

// State returns the per signal state and whether the signal is registered.
func (g *SignalHandlerReentryGuard) State(signal string) (HandlerState, bool) {
	return HandlerState{}, false
}

// Stats reports delivery, drain and violation counters.
func (g *SignalHandlerReentryGuard) Stats() SignalStats {
	return SignalStats{}
}

// ResetStats clears all counters.
func (g *SignalHandlerReentryGuard) ResetStats() {
}

// Snapshot exports the bounds, the handler table, the pending bitmap, the mask
// stack and the counters.
func (g *SignalHandlerReentryGuard) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole guard state from a snapshot.
func (g *SignalHandlerReentryGuard) Restore(data []byte) error {
	return errNotImplemented
}
