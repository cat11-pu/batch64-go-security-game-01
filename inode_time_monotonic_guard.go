package task

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
)

// Errors reported while stamping inode times, adjusting the module clock and
// moving state through snapshots.
var (
	ErrInvalidRequest   = errors.New("invalid request")
	ErrInodeNotFound    = errors.New("inode not found")
	ErrInodeExists      = errors.New("inode already exists")
	ErrInodeBudget      = errors.New("inode budget exhausted")
	ErrTimeRollback     = errors.New("timestamp rollback rejected")
	ErrAuditBudget      = errors.New("audit entry budget exhausted")
	ErrGenerationBudget = errors.New("clock generation budget exhausted")
	ErrBadSnapshot      = errors.New("malformed inode time snapshot")
)

// InodeTimeConfig carries the bounds used by the guard. A non-positive bound
// means no bound.
type InodeTimeConfig struct {
	MaxInodes           int
	MaxAuditEntries     int
	MaxClockGenerations int
}

// InodeTimes is the observable timestamp set of one inode.
type InodeTimes struct {
	Path          string
	Atime         int64
	Mtime         int64
	Ctime         int64
	Generation    int
	PreAdjustment bool
}

// TimePoint pairs a clock generation with a logical tick. Ordering compares the
// generation before the tick.
type TimePoint struct {
	Generation int
	Tick       int64
}

// AuditEntry is one timestamp update tagged with the generation it happened in.
type AuditEntry struct {
	Kind       string
	Tick       int64
	Generation int
}

// InodeTimeStats reports inode count, clock generation and audit occupancy.
type InodeTimeStats struct {
	Inodes          int
	ClockGeneration int
	Adjustments     int
	AuditEntries    int
}

// InodeTimeMonotonicGuard owns inode timestamps and the module clock they are
// compared against.
type InodeTimeMonotonicGuard struct {
	cfg               InodeTimeConfig
	mu                sync.Mutex
	clockTick         int64
	clockGeneration   int
	adjustments       int
	inodes            map[string]*inodeState
	inodeOrder        []string
	totalAuditEntries int
}

type inodeState struct {
	Path       string
	Atime      int64
	Mtime      int64
	Ctime      int64
	Generation int
	Audit      []AuditEntry
}

// NewInodeTimeMonotonicGuard builds an empty guard whose clock generation is 1.
func NewInodeTimeMonotonicGuard(cfg InodeTimeConfig) *InodeTimeMonotonicGuard {
	return &InodeTimeMonotonicGuard{
		cfg:             cfg,
		clockGeneration: 1,
		inodes:          make(map[string]*inodeState),
	}
}

// Config returns the bounds the guard was built with.
func (g *InodeTimeMonotonicGuard) Config() InodeTimeConfig {
	return g.cfg
}

// SetClock moves the module clock forward or backward without starting a new
// generation.
func (g *InodeTimeMonotonicGuard) SetClock(tick int64) error {
	if tick < 0 {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.clockTick = tick
	return nil
}

// AdjustClock applies a system clock adjustment, advances the clock generation
// and returns the new generation.
func (g *InodeTimeMonotonicGuard) AdjustClock(delta int64) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.cfg.MaxClockGenerations > 0 && g.clockGeneration >= g.cfg.MaxClockGenerations {
		return g.clockGeneration, ErrGenerationBudget
	}
	g.clockTick += delta
	if g.clockTick < 0 {
		g.clockTick = 0
	}
	g.clockGeneration++
	g.adjustments++
	return g.clockGeneration, nil
}

// Create registers one inode and stamps all three times with tick.
func (g *InodeTimeMonotonicGuard) Create(path string, tick int64) error {
	if strings.TrimSpace(path) == "" || tick < 0 {
		return ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if _, exists := g.inodes[path]; exists {
		return ErrInodeExists
	}
	if g.cfg.MaxInodes > 0 && len(g.inodes) >= g.cfg.MaxInodes {
		return ErrInodeBudget
	}
	if g.auditFullLocked() {
		return ErrAuditBudget
	}
	generation := g.clockGeneration
	inode := &inodeState{
		Path:       path,
		Atime:      tick,
		Mtime:      tick,
		Ctime:      tick,
		Generation: generation,
		Audit: []AuditEntry{{
			Kind:       "create",
			Tick:       tick,
			Generation: generation,
		}},
	}
	g.inodes[path] = inode
	g.inodeOrder = append(g.inodeOrder, path)
	g.totalAuditEntries++
	return nil
}

// Read returns the inode times and advances the access time when tick is later.
func (g *InodeTimeMonotonicGuard) Read(path string, tick int64) (InodeTimes, error) {
	if strings.TrimSpace(path) == "" || tick < 0 {
		return InodeTimes{}, ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	inode, ok := g.inodes[path]
	if !ok {
		return InodeTimes{}, ErrInodeNotFound
	}
	if tick > inode.Atime {
		if g.auditFullLocked() {
			return InodeTimes{}, ErrAuditBudget
		}
		inode.Atime = tick
		inode.Audit = append(inode.Audit, AuditEntry{
			Kind:       "access",
			Tick:       tick,
			Generation: g.clockGeneration,
		})
		g.totalAuditEntries++
	}
	return g.timesLocked(inode), nil
}

// SetMtime advances the modification time of one inode.
func (g *InodeTimeMonotonicGuard) SetMtime(path string, tick int64) (InodeTimes, error) {
	if strings.TrimSpace(path) == "" || tick < 0 {
		return InodeTimes{}, ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	inode, ok := g.inodes[path]
	if !ok {
		return InodeTimes{}, ErrInodeNotFound
	}
	previous := TimePoint{Generation: inode.Generation, Tick: inode.Mtime}
	incoming := TimePoint{Generation: g.clockGeneration, Tick: tick}
	if g.Order(previous, incoming) > 0 {
		return InodeTimes{}, ErrTimeRollback
	}
	if g.auditFullLocked() {
		return InodeTimes{}, ErrAuditBudget
	}
	generation := g.clockGeneration
	inode.Mtime = tick
	inode.Generation = generation
	inode.Audit = append(inode.Audit, AuditEntry{
		Kind:       "modify",
		Tick:       tick,
		Generation: generation,
	})
	g.totalAuditEntries++
	return g.timesLocked(inode), nil
}

// Chmod performs a metadata operation that advances the change time.
func (g *InodeTimeMonotonicGuard) Chmod(path string) (InodeTimes, error) {
	if strings.TrimSpace(path) == "" {
		return InodeTimes{}, ErrInvalidRequest
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	inode, ok := g.inodes[path]
	if !ok {
		return InodeTimes{}, ErrInodeNotFound
	}
	if g.auditFullLocked() {
		return InodeTimes{}, ErrAuditBudget
	}
	generation := g.clockGeneration
	tick := g.clockTick
	inode.Ctime = tick
	inode.Generation = generation
	inode.Audit = append(inode.Audit, AuditEntry{
		Kind:       "change",
		Tick:       tick,
		Generation: generation,
	})
	g.totalAuditEntries++
	return g.timesLocked(inode), nil
}

// Times returns the current timestamps of one inode.
func (g *InodeTimeMonotonicGuard) Times(path string) (InodeTimes, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	inode, ok := g.inodes[path]
	if !ok {
		return InodeTimes{}, false
	}
	return g.timesLocked(inode), true
}

// Order compares two time points, generation first and tick second.
func (g *InodeTimeMonotonicGuard) Order(a, b TimePoint) int {
	if a.Generation < b.Generation {
		return -1
	}
	if a.Generation > b.Generation {
		return 1
	}
	if a.Tick < b.Tick {
		return -1
	}
	if a.Tick > b.Tick {
		return 1
	}
	return 0
}

// Timeline returns the audit entries of one inode in update order.
func (g *InodeTimeMonotonicGuard) Timeline(path string) []AuditEntry {
	g.mu.Lock()
	defer g.mu.Unlock()
	inode, ok := g.inodes[path]
	if !ok {
		return nil
	}
	return append([]AuditEntry(nil), inode.Audit...)
}

// Stats reports inode count, clock generation, adjustments and audit entries.
func (g *InodeTimeMonotonicGuard) Stats() InodeTimeStats {
	g.mu.Lock()
	defer g.mu.Unlock()
	return InodeTimeStats{
		Inodes:          len(g.inodes),
		ClockGeneration: g.clockGeneration,
		Adjustments:     g.adjustments,
		AuditEntries:    g.totalAuditEntries,
	}
}

func (g *InodeTimeMonotonicGuard) auditFullLocked() bool {
	return g.cfg.MaxAuditEntries > 0 && g.totalAuditEntries >= g.cfg.MaxAuditEntries
}

func (g *InodeTimeMonotonicGuard) timesLocked(inode *inodeState) InodeTimes {
	return InodeTimes{
		Path:          inode.Path,
		Atime:         inode.Atime,
		Mtime:         inode.Mtime,
		Ctime:         inode.Ctime,
		Generation:    inode.Generation,
		PreAdjustment: inode.Generation < g.clockGeneration,
	}
}

const inodeSnapshotVersion = 1

type inodeSnapshot struct {
	Path       string       `json:"path"`
	Atime      int64        `json:"atime"`
	Mtime      int64        `json:"mtime"`
	Ctime      int64        `json:"ctime"`
	Generation int          `json:"generation"`
	Audit      []AuditEntry `json:"audit"`
}

type guardSnapshot struct {
	Version           int             `json:"version"`
	ClockTick         int64           `json:"clock_tick"`
	ClockGeneration   int             `json:"clock_generation"`
	Adjustments       int             `json:"adjustments"`
	TotalAuditEntries int             `json:"total_audit_entries"`
	Inodes            []inodeSnapshot `json:"inodes"`
}

// Snapshot exports inode times, inode generations, clock value and clock
// generation.
func (g *InodeTimeMonotonicGuard) Snapshot() ([]byte, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	snapshot := guardSnapshot{
		Version:           inodeSnapshotVersion,
		ClockTick:         g.clockTick,
		ClockGeneration:   g.clockGeneration,
		Adjustments:       g.adjustments,
		TotalAuditEntries: g.totalAuditEntries,
		Inodes:            make([]inodeSnapshot, 0, len(g.inodeOrder)),
	}
	for _, path := range g.inodeOrder {
		inode := g.inodes[path]
		snapshot.Inodes = append(snapshot.Inodes, inodeSnapshot{
			Path:       inode.Path,
			Atime:      inode.Atime,
			Mtime:      inode.Mtime,
			Ctime:      inode.Ctime,
			Generation: inode.Generation,
			Audit:      append([]AuditEntry(nil), inode.Audit...),
		})
	}
	return json.Marshal(snapshot)
}

// Restore replaces guard state from a snapshot without moving the clock
// generation backwards.
func (g *InodeTimeMonotonicGuard) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var snapshot guardSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Version != inodeSnapshotVersion ||
		snapshot.ClockGeneration < 1 ||
		snapshot.ClockTick < 0 ||
		snapshot.Adjustments < 0 ||
		snapshot.TotalAuditEntries < 0 ||
		snapshot.Inodes == nil {
		return ErrBadSnapshot
	}

	inodes := make(map[string]*inodeState, len(snapshot.Inodes))
	order := make([]string, 0, len(snapshot.Inodes))
	auditTotal := 0
	for _, entry := range snapshot.Inodes {
		if strings.TrimSpace(entry.Path) == "" || entry.Generation < 1 {
			return ErrBadSnapshot
		}
		if entry.Atime < 0 || entry.Mtime < 0 || entry.Ctime < 0 {
			return ErrBadSnapshot
		}
		if _, duplicate := inodes[entry.Path]; duplicate {
			return ErrBadSnapshot
		}
		if entry.Audit == nil {
			return ErrBadSnapshot
		}
		auditTotal += len(entry.Audit)
		order = append(order, entry.Path)
		inodes[entry.Path] = &inodeState{
			Path:       entry.Path,
			Atime:      entry.Atime,
			Mtime:      entry.Mtime,
			Ctime:      entry.Ctime,
			Generation: entry.Generation,
			Audit:      append([]AuditEntry(nil), entry.Audit...),
		}
	}
	if auditTotal != snapshot.TotalAuditEntries {
		return ErrBadSnapshot
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	generation := g.clockGeneration
	if snapshot.ClockGeneration > generation {
		generation = snapshot.ClockGeneration
		g.clockTick = snapshot.ClockTick
	}
	g.clockGeneration = generation
	g.adjustments = snapshot.Adjustments
	g.totalAuditEntries = snapshot.TotalAuditEntries
	g.inodes = inodes
	g.inodeOrder = order
	return nil
}
