package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors reported while filling and retiring reassembly slots.
var (
	ErrInvalidFragment      = errors.New("invalid fragment")
	ErrFirstFragmentMissing = errors.New("first fragment is missing")
	ErrSlotExists           = errors.New("reassembly slot already exists")
	ErrOverlap              = errors.New("fragment overlaps a received range")
	ErrFragmentTooLarge     = errors.New("fragment exceeds the slot limit")
	ErrByteBudget           = errors.New("reassembly byte budget exhausted")
	ErrSlotNotFound         = errors.New("reassembly slot not found")
	ErrBadSnapshot          = errors.New("malformed fragment snapshot")
)

// FragmentConfig holds the slot count bounds, the byte budgets and the slot
// idle deadline. A non-positive limit means that dimension is unlimited.
type FragmentConfig struct {
	MaxSlotsPerSource int
	MaxTotalBytes     int
	MaxSlotBytes      int
	SlotTTL           time.Duration
}

// FragmentRange is one contiguous received byte range inside a slot.
type FragmentRange struct {
	Start int
	End   int
}

// SlotInfo describes one reassembly slot.
type SlotInfo struct {
	Source        string
	FlowID        uint32
	TotalLength   int
	ReceivedBytes int
	Ranges        []FragmentRange
	CreatedAt     time.Time
	LastProgress  time.Time
	Complete      bool
}

// Delivery is the outcome of accepting one fragment.
type Delivery struct {
	Source   string
	FlowID   uint32
	Complete bool
	Data     []byte
	Bytes    int
	Evicted  int
}

// FragmentStats reports the current slot occupancy and the counters.
type FragmentStats struct {
	Slots     int
	Bytes     int
	Completed int
	Evicted   int
	Rejected  int
	Expired   int
}

const (
	snapshotMagic   = "gsb/batch64-go-safety-net-10:fragment-slot-budget"
	snapshotVersion = 1
)

// slotKey identifies one reassembly flow by its source and flow identifier.
type slotKey struct {
	source string
	flowID uint32
}

// reassemblySlot stores the merged received ranges, the contiguous payload
// buffer indexed by absolute offset and the lifecycle timestamps.
type reassemblySlot struct {
	key          slotKey
	totalLength  int // -1 until a fragment carrying the end flag declares it
	ranges       []FragmentRange
	data         []byte
	received     int
	createdAt    time.Time
	lastProgress time.Time
}

// FragmentSlotBudget owns the reassembly slots together with the per-source
// and global byte budgets. Every exported method serializes access through mu,
// so concurrent first fragments for one identifier create at most one slot.
type FragmentSlotBudget struct {
	cfg       FragmentConfig
	now       time.Time
	mu        sync.Mutex
	slots     map[slotKey]*reassemblySlot
	completed map[slotKey]struct{}

	totalBytes     int
	completedCount int
	evictedCount   int
	rejectedCount  int
	expiredCount   int
}

// NewFragmentSlotBudget builds an empty reassembly table.
func NewFragmentSlotBudget(cfg FragmentConfig) *FragmentSlotBudget {
	return &FragmentSlotBudget{
		cfg:       cfg,
		now:       time.Now(),
		slots:     make(map[slotKey]*reassemblySlot),
		completed: make(map[slotKey]struct{}),
	}
}

// Config returns the bounds the table was built with.
func (f *FragmentSlotBudget) Config() FragmentConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.cfg
}

// SetNow moves the module clock used for idle deadlines.
func (f *FragmentSlotBudget) SetNow(now time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = now
}

// Accept offers one fragment of a flow. Only an offset of zero may create a
// slot; overlapping fragments are rejected; the completed payload is
// delivered exactly once.
func (f *FragmentSlotBudget) Accept(source string, flowID uint32, offset int, more bool, payload []byte) (Delivery, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.ensureMapsLocked()
	now := f.now
	f.reapExpiredLocked(now)

	if strings.TrimSpace(source) == "" || len(payload) == 0 || offset < 0 {
		f.rejectedCount++
		return Delivery{}, ErrInvalidFragment
	}
	payloadLen := len(payload)
	if f.cfg.MaxSlotBytes > 0 && payloadLen > f.cfg.MaxSlotBytes {
		f.rejectedCount++
		return Delivery{}, ErrFragmentTooLarge
	}

	key := slotKey{source: source, flowID: flowID}

	if offset == 0 {
		if _, exists := f.slots[key]; exists {
			f.rejectedCount++
			return Delivery{}, ErrSlotExists
		}
		if _, done := f.completed[key]; done {
			f.rejectedCount++
			return Delivery{}, ErrSlotExists
		}
		return f.acceptFirstLocked(key, offset, more, payload, now)
	}

	slot, exists := f.slots[key]
	if !exists {
		f.rejectedCount++
		return Delivery{}, ErrFirstFragmentMissing
	}
	return f.acceptFragmentLocked(slot, offset, more, payload, now)
}

// Slot reports one reassembly slot.
func (f *FragmentSlotBudget) Slot(source string, flowID uint32) (SlotInfo, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()

	slot, ok := f.slots[slotKey{source: source, flowID: flowID}]
	if !ok {
		return SlotInfo{}, false
	}
	return SlotInfo{
		Source:        slot.key.source,
		FlowID:        slot.key.flowID,
		TotalLength:   slot.totalLength,
		ReceivedBytes: slot.received,
		Ranges:        append([]FragmentRange(nil), slot.ranges...),
		CreatedAt:     slot.createdAt,
		LastProgress:  slot.lastProgress,
		Complete:      false,
	}, true
}

// Drop removes one unfinished slot and frees its bytes.
func (f *FragmentSlotBudget) Drop(source string, flowID uint32) error {
	f.mu.Lock()
	defer f.mu.Unlock()

	key := slotKey{source: source, flowID: flowID}
	if f.removeSlotLocked(key) == nil {
		return ErrSlotNotFound
	}
	return nil
}

// ReapExpired removes slots that made no progress within SlotTTL and reports
// how many were removed.
func (f *FragmentSlotBudget) ReapExpired() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reapExpiredLocked(f.now)
}

// Stats reports slots, bytes, completed, evicted, rejected and expired
// counters.
func (f *FragmentSlotBudget) Stats() FragmentStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return FragmentStats{
		Slots:     len(f.slots),
		Bytes:     f.totalBytes,
		Completed: f.completedCount,
		Evicted:   f.evictedCount,
		Rejected:  f.rejectedCount,
		Expired:   f.expiredCount,
	}
}

// Snapshot exports the ranges, payloads, completed markers and counters.
func (f *FragmentSlotBudget) Snapshot() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	env := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  f.cfg,
		Now:     f.now,
		Counters: snapshotCounters{
			Completed: f.completedCount,
			Evicted:   f.evictedCount,
			Rejected:  f.rejectedCount,
			Expired:   f.expiredCount,
		},
		Completed: make([]snapshotKey, 0, len(f.completed)),
		Slots:     make([]snapshotSlot, 0, len(f.slots)),
	}

	for key := range f.completed {
		env.Completed = append(env.Completed, snapshotKey{Source: key.source, FlowID: key.flowID})
	}
	sort.Slice(env.Completed, func(i, j int) bool {
		if env.Completed[i].Source != env.Completed[j].Source {
			return env.Completed[i].Source < env.Completed[j].Source
		}
		return env.Completed[i].FlowID < env.Completed[j].FlowID
	})

	for _, slot := range f.slots {
		env.Slots = append(env.Slots, snapshotSlot{
			Source:        slot.key.source,
			FlowID:        slot.key.flowID,
			TotalLength:   slot.totalLength,
			ReceivedBytes: slot.received,
			Ranges:        append([]FragmentRange(nil), slot.ranges...),
			Data:          append([]byte(nil), slot.data...),
			CreatedAt:     slot.createdAt,
			LastProgress:  slot.lastProgress,
		})
	}
	sort.Slice(env.Slots, func(i, j int) bool {
		if env.Slots[i].Source != env.Slots[j].Source {
			return env.Slots[i].Source < env.Slots[j].Source
		}
		return env.Slots[i].FlowID < env.Slots[j].FlowID
	})

	return json.Marshal(env)
}

// Restore replaces the whole reassembly state from a snapshot. A malformed or
// unrecognized snapshot is rejected before any live state is touched.
func (f *FragmentSlotBudget) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var env snapshotEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return ErrBadSnapshot
	}
	if env.Magic != snapshotMagic || env.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if err := validateSnapshot(&env); err != nil {
		return ErrBadSnapshot
	}

	slots := make(map[slotKey]*reassemblySlot, len(env.Slots))
	var totalBytes int
	for _, saved := range env.Slots {
		key := slotKey{source: saved.Source, flowID: saved.FlowID}
		if _, duplicate := slots[key]; duplicate {
			return ErrBadSnapshot
		}
		ranges := append([]FragmentRange(nil), saved.Ranges...)
		received := 0
		for _, r := range ranges {
			received += r.End - r.Start
		}
		slots[key] = &reassemblySlot{
			key:         key,
			totalLength: saved.TotalLength,
			ranges:      ranges,
			data:        append([]byte(nil), saved.Data...),
			received:    received,
			// Restored slots resume progress at the snapshot clock instant.
			createdAt:    env.Now,
			lastProgress: env.Now,
		}
		totalBytes += received
	}

	completed := make(map[slotKey]struct{}, len(env.Completed))
	for _, saved := range env.Completed {
		completed[slotKey{source: saved.Source, flowID: saved.FlowID}] = struct{}{}
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureMapsLocked()
	f.cfg = env.Config
	f.now = env.Now
	f.slots = slots
	f.completed = completed
	f.totalBytes = totalBytes
	f.completedCount = env.Counters.Completed
	f.evictedCount = env.Counters.Evicted
	f.rejectedCount = env.Counters.Rejected
	f.expiredCount = env.Counters.Expired
	return nil
}

func (f *FragmentSlotBudget) ensureMapsLocked() {
	if f.slots == nil {
		f.slots = make(map[slotKey]*reassemblySlot)
	}
	if f.completed == nil {
		f.completed = make(map[slotKey]struct{})
	}
}

// acceptFirstLocked creates the slot for an offset-zero fragment after the
// per-source and global budget rules have made room for it.
func (f *FragmentSlotBudget) acceptFirstLocked(key slotKey, offset int, more bool, payload []byte, now time.Time) (Delivery, error) {
	need := len(payload)

	// A single slot whose initial demand already exceeds the global budget can
	// never fit; fail closed without evicting anything or leaving a slot.
	if f.cfg.MaxTotalBytes > 0 && need > f.cfg.MaxTotalBytes {
		f.rejectedCount++
		return Delivery{}, ErrByteBudget
	}

	evicted := f.enforceSourceLimitLocked(key.source)
	evicted += f.enforceGlobalBudgetLocked(need, key)

	slot := &reassemblySlot{
		key:          key,
		totalLength:  -1,
		createdAt:    now,
		lastProgress: now,
	}
	f.slots[key] = slot
	f.totalBytes += need

	f.applyFragmentLocked(slot, offset, more, payload)
	slot.lastProgress = now
	return f.deliveryForLocked(slot, need, evicted), nil
}

// acceptFragmentLocked validates and appends a fragment to an existing slot.
func (f *FragmentSlotBudget) acceptFragmentLocked(slot *reassemblySlot, offset int, more bool, payload []byte, now time.Time) (Delivery, error) {
	add := len(payload)
	end := offset + add

	if slot.totalLength >= 0 && end > slot.totalLength {
		f.rejectedCount++
		return Delivery{}, ErrInvalidFragment
	}
	if fragmentOverlaps(slot.ranges, offset, end) {
		f.rejectedCount++
		return Delivery{}, ErrOverlap
	}
	if f.cfg.MaxSlotBytes > 0 && slot.received+add > f.cfg.MaxSlotBytes {
		f.rejectedCount++
		return Delivery{}, ErrFragmentTooLarge
	}

	// The slot itself would grow beyond the global cap: no set of evictions of
	// other slots can make it fit, so fail closed and keep every slot intact.
	if f.cfg.MaxTotalBytes > 0 && slot.received+add > f.cfg.MaxTotalBytes {
		f.rejectedCount++
		return Delivery{}, ErrByteBudget
	}

	evicted := f.enforceGlobalBudgetLocked(add, slot.key)

	f.applyFragmentLocked(slot, offset, more, payload)
	f.totalBytes += add
	slot.lastProgress = now
	return f.deliveryForLocked(slot, add, evicted), nil
}

// enforceSourceLimitLocked evicts the least-progressed slot of one source
// until the per-source slot count is within the configured bound.
func (f *FragmentSlotBudget) enforceSourceLimitLocked(source string) int {
	if f.cfg.MaxSlotsPerSource <= 0 {
		return 0
	}
	evicted := 0
	for {
		count := 0
		for key := range f.slots {
			if key.source == source {
				count++
			}
		}
		if count < f.cfg.MaxSlotsPerSource {
			return evicted
		}
		victim := f.oldestSlotLocked(func(candidate *reassemblySlot) bool {
			return candidate.key.source == source
		})
		if victim == nil {
			return evicted
		}
		f.evictSlotLocked(victim.key)
		evicted++
	}
}

// enforceGlobalBudgetLocked evicts least-progressed slots across all sources
// (never the protected key) until the current bytes plus incoming bytes fit.
func (f *FragmentSlotBudget) enforceGlobalBudgetLocked(incomingBytes int, protected slotKey) int {
	if f.cfg.MaxTotalBytes <= 0 {
		return 0
	}
	evicted := 0
	for f.totalBytes+incomingBytes > f.cfg.MaxTotalBytes {
		victim := f.oldestSlotLocked(func(candidate *reassemblySlot) bool {
			return candidate.key != protected
		})
		if victim == nil {
			break
		}
		f.evictSlotLocked(victim.key)
		evicted++
	}
	return evicted
}

// oldestSlotLocked returns the slot with the oldest last progress. On equal
// progress the smaller source identifier and then the smaller flow id win, so
// selection never depends on arrival order or map iteration.
func (f *FragmentSlotBudget) oldestSlotLocked(filter func(*reassemblySlot) bool) *reassemblySlot {
	var best *reassemblySlot
	for _, slot := range f.slots {
		if filter != nil && !filter(slot) {
			continue
		}
		if best == nil || slotLess(slot, best) {
			best = slot
		}
	}
	return best
}

func slotLess(left, right *reassemblySlot) bool {
	if !left.lastProgress.Equal(right.lastProgress) {
		return left.lastProgress.Before(right.lastProgress)
	}
	if left.key.source != right.key.source {
		return left.key.source < right.key.source
	}
	return left.key.flowID < right.key.flowID
}

// removeSlotLocked deletes a slot and releases its byte accounting without
// touching any retirement counter.
func (f *FragmentSlotBudget) removeSlotLocked(key slotKey) *reassemblySlot {
	slot := f.slots[key]
	if slot == nil {
		return nil
	}
	delete(f.slots, key)
	f.totalBytes -= slot.received
	return slot
}

func (f *FragmentSlotBudget) evictSlotLocked(key slotKey) {
	if f.removeSlotLocked(key) != nil {
		f.evictedCount++
	}
}

// reapExpiredLocked removes slots whose last progress is at least SlotTTL old
// at the given clock instant.
func (f *FragmentSlotBudget) reapExpiredLocked(now time.Time) int {
	if f.cfg.SlotTTL <= 0 {
		return 0
	}
	deadline := func(slot *reassemblySlot) time.Time {
		return slot.lastProgress.Add(f.cfg.SlotTTL)
	}
	var expired []slotKey
	for key, slot := range f.slots {
		if !now.Before(deadline(slot)) {
			expired = append(expired, key)
		}
	}
	for _, key := range expired {
		if f.removeSlotLocked(key) != nil {
			f.expiredCount++
		}
	}
	return len(expired)
}

// applyFragmentLocked writes a validated fragment into its slot, grows the
// payload buffer and merges the recorded ranges.
func (f *FragmentSlotBudget) applyFragmentLocked(slot *reassemblySlot, offset int, more bool, payload []byte) {
	end := offset + len(payload)
	if !more && slot.totalLength < 0 {
		slot.totalLength = end
	}

	if len(slot.data) < end {
		grown := make([]byte, end)
		copy(grown, slot.data)
		slot.data = grown
	}
	copy(slot.data[offset:end], payload)
	slot.received += len(payload)
	slot.ranges = mergeRanges(slot.ranges, FragmentRange{Start: offset, End: end})
}

// deliveryForLocked completes and retires the slot when its stream is fully
// and contiguously covered; otherwise it reports the accepted fragment.
func (f *FragmentSlotBudget) deliveryForLocked(slot *reassemblySlot, fragmentBytes int, evicted int) Delivery {
	delivery := Delivery{
		Source:  slot.key.source,
		FlowID:  slot.key.flowID,
		Bytes:   fragmentBytes,
		Evicted: evicted,
	}

	if !streamComplete(slot) {
		delivery.Complete = false
		return delivery
	}

	total := slot.totalLength
	data := make([]byte, total)
	copy(data, slot.data[:total])

	key := slot.key
	f.removeSlotLocked(key)
	f.completed[key] = struct{}{}
	f.completedCount++

	delivery.Complete = true
	delivery.Data = data
	delivery.Bytes = total
	return delivery
}

// fragmentOverlaps reports whether [offset, end) intersects any recorded
// range; touching boundaries (adjacent ranges) are not overlaps.
func fragmentOverlaps(ranges []FragmentRange, offset, end int) bool {
	for _, r := range ranges {
		if offset < r.End && r.Start < end {
			return true
		}
	}
	return false
}

// mergeRanges inserts one range and returns the sorted union with adjacent or
// touching ranges merged.
func mergeRanges(existing []FragmentRange, added FragmentRange) []FragmentRange {
	all := make([]FragmentRange, 0, len(existing)+1)
	all = append(all, existing...)
	all = append(all, added)
	sort.Slice(all, func(i, j int) bool {
		if all[i].Start != all[j].Start {
			return all[i].Start < all[j].Start
		}
		return all[i].End < all[j].End
	})

	merged := make([]FragmentRange, 0, len(all))
	for _, r := range all {
		if len(merged) == 0 || r.Start > merged[len(merged)-1].End {
			merged = append(merged, r)
			continue
		}
		if r.End > merged[len(merged)-1].End {
			merged[len(merged)-1].End = r.End
		}
	}
	return merged
}

// streamComplete reports whether the declared total length is known and every
// byte from zero to that total is covered contiguously.
func streamComplete(slot *reassemblySlot) bool {
	if slot.totalLength < 0 || len(slot.ranges) == 0 {
		return false
	}
	covered := 0
	for _, r := range slot.ranges {
		if r.Start > covered {
			return false
		}
		if r.End > covered {
			covered = r.End
		}
	}
	return covered == slot.totalLength
}

// --- snapshot wire format ---------------------------------------------------

type snapshotKey struct {
	Source string `json:"source"`
	FlowID uint32 `json:"flow_id"`
}

type snapshotSlot struct {
	Source        string          `json:"source"`
	FlowID        uint32          `json:"flow_id"`
	TotalLength   int             `json:"total_length"`
	ReceivedBytes int             `json:"received_bytes"`
	Ranges        []FragmentRange `json:"ranges"`
	Data          []byte          `json:"data"`
	CreatedAt     time.Time       `json:"created_at"`
	LastProgress  time.Time       `json:"last_progress"`
}

type snapshotCounters struct {
	Completed int `json:"completed"`
	Evicted   int `json:"evicted"`
	Rejected  int `json:"rejected"`
	Expired   int `json:"expired"`
}

type snapshotEnvelope struct {
	Magic     string           `json:"magic"`
	Version   int              `json:"version"`
	Config    FragmentConfig   `json:"config"`
	Now       time.Time        `json:"now"`
	Counters  snapshotCounters `json:"counters"`
	Completed []snapshotKey    `json:"completed"`
	Slots     []snapshotSlot   `json:"slots"`
}

func validateSnapshot(env *snapshotEnvelope) error {
	if env.Counters.Completed < 0 || env.Counters.Evicted < 0 ||
		env.Counters.Rejected < 0 || env.Counters.Expired < 0 {
		return ErrBadSnapshot
	}
	for _, key := range env.Completed {
		if strings.TrimSpace(key.Source) == "" {
			return ErrBadSnapshot
		}
	}
	for _, saved := range env.Slots {
		if strings.TrimSpace(saved.Source) == "" || saved.TotalLength < -1 {
			return ErrBadSnapshot
		}
		previousEnd := 0
		for i, r := range saved.Ranges {
			if r.Start < 0 || r.End <= r.Start {
				return ErrBadSnapshot
			}
			if i > 0 && r.Start < saved.Ranges[i-1].End {
				return ErrBadSnapshot
			}
			previousEnd = r.End
		}
		if len(saved.Ranges) > 0 && len(saved.Data) < previousEnd {
			return ErrBadSnapshot
		}
	}
	return nil
}
