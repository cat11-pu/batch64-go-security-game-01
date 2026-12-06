package task

import (
	"encoding/json"
	"errors"
	"sort"
	"sync"
)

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

type registeredHandler struct {
	signal       string
	ops          map[HandlerOp]bool
	mask         []string
	running      bool
	pending      bool
	pendingCount int
	done         bool
}

type entryFrame struct {
	signal   string
	maskMark int
}

type maskFrame struct {
	signal string
	prev   bool
}

// SignalHandlerReentryGuard owns the handler table, the pending bitmap, the
// entry stack and the mask frame stack.
type SignalHandlerReentryGuard struct {
	cfg SignalConfig
	mu  sync.Mutex

	handlers map[string]*registeredHandler
	entries  []entryFrame
	masks    []maskFrame
	masked   map[string]bool
	stats    SignalStats
}

// NewSignalHandlerReentryGuard builds an empty guard with the given bounds.
func NewSignalHandlerReentryGuard(cfg SignalConfig) *SignalHandlerReentryGuard {
	return &SignalHandlerReentryGuard{
		cfg:      cfg,
		handlers: make(map[string]*registeredHandler),
		masked:   make(map[string]bool),
	}
}

// Config returns the bounds the guard was built with.
func (g *SignalHandlerReentryGuard) Config() SignalConfig {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.cfg
}

// Register validates one handler spec and records it.
func (g *SignalHandlerReentryGuard) Register(spec HandlerSpec) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if spec.Signal == "" || len(spec.Ops) == 0 {
		return ErrInvalidRequest
	}
	for _, op := range spec.Ops {
		switch op {
		case OpSetPending, OpMergePendingCount, OpSetDone:
		case OpTakeLock, OpAllocate:
			return ErrUnsafeOperation
		default:
			return ErrInvalidRequest
		}
	}
	for _, signal := range spec.Mask {
		if signal == "" {
			return ErrInvalidRequest
		}
	}
	if g.handlers == nil {
		g.handlers = make(map[string]*registeredHandler)
	}
	if _, exists := g.handlers[spec.Signal]; exists {
		return ErrHandlerExists
	}

	ops := make(map[HandlerOp]bool, len(spec.Ops))
	for _, op := range spec.Ops {
		ops[op] = true
	}
	g.handlers[spec.Signal] = &registeredHandler{
		signal: spec.Signal,
		ops:    ops,
		mask:   append([]string(nil), spec.Mask...),
	}
	return nil
}

// Deliver delivers one signal to its registered handler.
func (g *SignalHandlerReentryGuard) Deliver(signal string) (Delivery, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	h, ok := g.handlers[signal]
	if !ok {
		return Delivery{}, ErrHandlerUnknown
	}

	depth := len(g.entries)

	if h.running || h.pending {
		if err := g.deferLocked(h); err != nil {
			return Delivery{
				Signal:  signal,
				Depth:   depth,
				Pending: h.pendingCount,
			}, err
		}
		g.stats.Deliveries++
		g.stats.Deferred++
		return Delivery{
			Signal:   signal,
			Deferred: true,
			Depth:    depth,
			Pending:  h.pendingCount,
		}, nil
	}

	if max := g.cfg.MaxNestingDepth; max > 0 && depth+1 > max {
		return Delivery{Signal: signal, Depth: depth, Pending: h.pendingCount}, ErrNestingBudget
	}
	if max := g.cfg.MaxNestingDepth; max > 0 && len(g.masks)+len(h.mask) > max {
		return Delivery{Signal: signal, Depth: depth, Pending: h.pendingCount}, ErrNestingBudget
	}

	mark := len(g.masks)
	for _, maskedSignal := range h.mask {
		g.pushMaskLocked(maskedSignal)
	}
	g.entries = append(g.entries, entryFrame{signal: signal, maskMark: mark})

	h.running = true
	h.done = false
	if !h.pending {
		h.pendingCount = 0
	}

	depth = len(g.entries)
	g.stats.Deliveries++
	g.stats.Entered++
	if depth > g.stats.MaxDepth {
		g.stats.MaxDepth = depth
	}
	return Delivery{
		Signal:  signal,
		Entered: true,
		Depth:   depth,
		Pending: h.pendingCount,
	}, nil
}

// Complete finishes the innermost running handler for the signal.
func (g *SignalHandlerReentryGuard) Complete(signal string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	h, ok := g.handlers[signal]
	if !ok {
		return ErrHandlerUnknown
	}
	if !h.running || len(g.entries) == 0 {
		return ErrNotInHandler
	}
	top := g.entries[len(g.entries)-1]
	if top.signal != signal {
		return ErrHandlerOrder
	}

	for len(g.masks) > top.maskMark {
		frame := g.masks[len(g.masks)-1]
		g.masks = g.masks[:len(g.masks)-1]
		g.masked[frame.signal] = frame.prev
	}

	h.running = false
	h.done = true
	g.entries = g.entries[:len(g.entries)-1]
	return nil
}

// Drain clears the pending bit outside of any handler and returns the merged
// pending count.
func (g *SignalHandlerReentryGuard) Drain(signal string) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	h, ok := g.handlers[signal]
	if !ok {
		return 0, ErrHandlerUnknown
	}
	if len(g.entries) != 0 {
		return 0, ErrInHandler
	}

	count := h.pendingCount
	h.pending = false
	h.pendingCount = 0
	g.stats.Drains++
	return count, nil
}

// Invoke performs one declared handler operation inside the running handler.
func (g *SignalHandlerReentryGuard) Invoke(signal string, op HandlerOp) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	h, ok := g.handlers[signal]
	if !ok {
		return ErrHandlerUnknown
	}
	if !h.running {
		return ErrNotInHandler
	}

	switch op {
	case OpTakeLock, OpAllocate:
		g.stats.Violations++
		return ErrUnsafeOperation
	case OpSetPending, OpMergePendingCount, OpSetDone:
		if !h.ops[op] {
			g.stats.Violations++
			return ErrUndeclaredOperation
		}
	default:
		g.stats.Violations++
		return ErrUndeclaredOperation
	}

	switch op {
	case OpSetPending:
		if !h.pending {
			if max := g.cfg.MaxDeferred; max > 0 && g.pendingSignalCountLocked() >= max {
				return ErrPendingBudget
			}
			h.pending = true
		}
	case OpMergePendingCount:
		if max := g.cfg.MaxPendingPerSignal; max > 0 && h.pendingCount >= max {
			return ErrPendingBudget
		}
		if !h.pending {
			if max := g.cfg.MaxDeferred; max > 0 && g.pendingSignalCountLocked() >= max {
				return ErrPendingBudget
			}
			h.pending = true
		}
		h.pendingCount++
	case OpSetDone:
		h.done = true
	}
	return nil
}

// PushMask masks one signal and remembers the previous mask layer.
func (g *SignalHandlerReentryGuard) PushMask(signal string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if signal == "" {
		return ErrInvalidRequest
	}
	if max := g.cfg.MaxNestingDepth; max > 0 && len(g.masks) >= max {
		return ErrNestingBudget
	}
	g.pushMaskLocked(signal)
	return nil
}

// PopMask restores the previous mask layer for the given signal.
func (g *SignalHandlerReentryGuard) PopMask(signal string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if signal == "" {
		return ErrInvalidRequest
	}
	if len(g.masks) == 0 {
		return ErrMaskEmpty
	}
	frame := g.masks[len(g.masks)-1]
	if frame.signal != signal {
		return ErrMaskOrder
	}
	g.masks = g.masks[:len(g.masks)-1]
	g.masked[frame.signal] = frame.prev
	return nil
}

// Masked reports whether one signal is currently masked.
func (g *SignalHandlerReentryGuard) Masked(signal string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.masked[signal]
}

// State returns the per signal state and whether the signal is registered.
func (g *SignalHandlerReentryGuard) State(signal string) (HandlerState, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	h, ok := g.handlers[signal]
	if !ok {
		return HandlerState{}, false
	}
	state := HandlerState{
		Registered:   true,
		Running:      h.running,
		Pending:      h.pending,
		PendingCount: h.pendingCount,
		Done:         h.done,
		Masked:       g.masked[signal],
	}
	if h.running {
		state.Depth = len(g.entries)
	}
	return state, true
}

// Stats reports delivery, drain and violation counters.
func (g *SignalHandlerReentryGuard) Stats() SignalStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.stats
}

// ResetStats clears all counters.
func (g *SignalHandlerReentryGuard) ResetStats() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.stats = SignalStats{}
}

const snapshotVersion = "signal-handler-reentry-guard/v1"

type snapshotHandler struct {
	Signal       string      `json:"signal"`
	Ops          []HandlerOp `json:"ops"`
	Mask         []string    `json:"mask,omitempty"`
	Pending      bool        `json:"pending"`
	PendingCount int         `json:"pending_count"`
	Done         bool        `json:"done"`
}

type snapshotEntry struct {
	Signal   string `json:"signal"`
	MaskMark int    `json:"mask_mark"`
}

type snapshotMask struct {
	Signal string `json:"signal"`
	Prev   bool   `json:"prev_masked"`
}

type snapshotDoc struct {
	Version  string            `json:"version"`
	Config   SignalConfig      `json:"config"`
	Handlers []snapshotHandler `json:"handlers"`
	Entries  []snapshotEntry   `json:"entries"`
	Masks    []snapshotMask    `json:"masks"`
	Stats    SignalStats       `json:"stats"`
}

// Snapshot exports the bounds, the handler table, the pending bitmap, the mask
// stack and the counters.
func (g *SignalHandlerReentryGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	names := make([]string, 0, len(g.handlers))
	for name := range g.handlers {
		names = append(names, name)
	}
	sort.Strings(names)

	doc := snapshotDoc{
		Version:  snapshotVersion,
		Config:   g.cfg,
		Handlers: make([]snapshotHandler, 0, len(names)),
		Entries:  make([]snapshotEntry, 0, len(g.entries)),
		Masks:    make([]snapshotMask, 0, len(g.masks)),
		Stats:    g.stats,
	}
	for _, name := range names {
		h := g.handlers[name]
		ops := make([]HandlerOp, 0, len(h.ops))
		for op := range h.ops {
			ops = append(ops, op)
		}
		sort.Slice(ops, func(i, j int) bool { return ops[i] < ops[j] })
		doc.Handlers = append(doc.Handlers, snapshotHandler{
			Signal:       h.signal,
			Ops:          ops,
			Mask:         append([]string(nil), h.mask...),
			Pending:      h.pending,
			PendingCount: h.pendingCount,
			Done:         h.done,
		})
	}
	for _, entry := range g.entries {
		doc.Entries = append(doc.Entries, snapshotEntry{Signal: entry.signal, MaskMark: entry.maskMark})
	}
	for _, frame := range g.masks {
		doc.Masks = append(doc.Masks, snapshotMask{Signal: frame.signal, Prev: frame.prev})
	}

	data, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole guard state from a snapshot.
func (g *SignalHandlerReentryGuard) Restore(data []byte) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	var doc snapshotDoc
	if err := json.Unmarshal(data, &doc); err != nil || doc.Version != snapshotVersion {
		return ErrBadSnapshot
	}

	handlers := make(map[string]*registeredHandler, len(doc.Handlers))
	for _, snap := range doc.Handlers {
		if snap.Signal == "" || len(snap.Ops) == 0 {
			return ErrBadSnapshot
		}
		ops := make(map[HandlerOp]bool, len(snap.Ops))
		for _, op := range snap.Ops {
			switch op {
			case OpSetPending, OpMergePendingCount, OpSetDone:
			case OpTakeLock, OpAllocate:
				return ErrBadSnapshot
			default:
				return ErrBadSnapshot
			}
			ops[op] = true
		}
		for _, signal := range snap.Mask {
			if signal == "" {
				return ErrBadSnapshot
			}
		}
		if _, exists := handlers[snap.Signal]; exists {
			return ErrBadSnapshot
		}
		if snap.PendingCount < 0 {
			return ErrBadSnapshot
		}
		if !snap.Pending && snap.PendingCount != 0 {
			return ErrBadSnapshot
		}
		if max := doc.Config.MaxPendingPerSignal; max > 0 && snap.PendingCount > max {
			return ErrBadSnapshot
		}
		handlers[snap.Signal] = &registeredHandler{
			signal:       snap.Signal,
			ops:          ops,
			mask:         append([]string(nil), snap.Mask...),
			pending:      snap.Pending,
			pendingCount: snap.PendingCount,
			done:         snap.Done,
		}
	}

	entries := make([]entryFrame, 0, len(doc.Entries))
	seenEntries := make(map[string]bool, len(doc.Entries))
	for _, snap := range doc.Entries {
		h, ok := handlers[snap.Signal]
		if !ok || seenEntries[snap.Signal] || snap.MaskMark < 0 {
			return ErrBadSnapshot
		}
		seenEntries[snap.Signal] = true
		h.running = true
		entries = append(entries, entryFrame{signal: snap.Signal, maskMark: snap.MaskMark})
	}
	if max := doc.Config.MaxNestingDepth; max > 0 && len(entries) > max {
		return ErrBadSnapshot
	}

	masks := make([]maskFrame, 0, len(doc.Masks))
	masked := make(map[string]bool, len(doc.Masks))
	for _, snap := range doc.Masks {
		if snap.Signal == "" {
			return ErrBadSnapshot
		}
		masks = append(masks, maskFrame{signal: snap.Signal, prev: snap.Prev})
		masked[snap.Signal] = true
	}
	if max := doc.Config.MaxNestingDepth; max > 0 && len(masks) > max {
		return ErrBadSnapshot
	}

	if max := doc.Config.MaxDeferred; max > 0 && pendingHandlerCount(handlers) > max {
		return ErrBadSnapshot
	}

	g.cfg = doc.Config
	g.handlers = handlers
	g.entries = entries
	g.masks = masks
	g.masked = masked
	g.stats = doc.Stats
	return nil
}

func (g *SignalHandlerReentryGuard) deferLocked(h *registeredHandler) error {
	if max := g.cfg.MaxPendingPerSignal; max > 0 && h.pendingCount >= max {
		return ErrPendingBudget
	}
	if !h.pending {
		if max := g.cfg.MaxDeferred; max > 0 && g.pendingSignalCountLocked() >= max {
			return ErrPendingBudget
		}
		h.pending = true
	}
	h.pendingCount++
	return nil
}

func (g *SignalHandlerReentryGuard) pendingSignalCountLocked() int {
	return pendingHandlerCount(g.handlers)
}

func pendingHandlerCount(handlers map[string]*registeredHandler) int {
	count := 0
	for _, h := range handlers {
		if h.pending {
			count++
		}
	}
	return count
}

func (g *SignalHandlerReentryGuard) pushMaskLocked(signal string) {
	if g.masked == nil {
		g.masked = make(map[string]bool)
	}
	frame := maskFrame{signal: signal, prev: g.masked[signal]}
	g.masks = append(g.masks, frame)
	g.masked[signal] = true
}
