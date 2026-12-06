package task

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sort"
	"sync"
)

// Errors reported while writing, verifying and repairing save shards.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrSaveExists     = errors.New("save already exists")
	ErrSaveNotFound   = errors.New("save not found")
	ErrInvalidShard   = errors.New("invalid shard index")
	ErrNotVerified    = errors.New("save not verified")
	ErrUnrecoverable  = errors.New("save unrecoverable")
)

// VerifierConfig carries the shard size, redundancy count and the bound on
// consecutive damaged shards. Non-positive values fall back to 64 bytes, one
// redundant copy and one consecutive shard.
type VerifierConfig struct {
	MaxShardSize   int
	Redundancy     int
	MaxConsecutive int
}

// Shard is one ordered piece of a save together with its content digest.
type Shard struct {
	Index     int
	Data      []byte
	Digest    string
	Redundant bool
}

// SaveLayout describes how one save was cut into shards.
type SaveLayout struct {
	SaveID     string
	Shards     int
	Redundancy int
	TotalBytes int
}

// VerifyReport is the outcome of one verification pass.
type VerifyReport struct {
	SaveID      string
	Shards      int
	Damaged     []int
	Replaced    []int
	Quarantined []int
	Recoverable bool
}

// SaveStatus is the persisted state of one save.
type SaveStatus struct {
	SaveID      string
	Shards      int
	Redundancy  int
	Loadable    bool
	Quarantined int
	Repairs     int
}

// VerifierStats reports the verifier occupancy.
type VerifierStats struct {
	Saves         int
	Shards        int
	Quarantined   int
	Repairs       int
	Unrecoverable int
}

// SaveShardVerifier owns save shards, their redundant copies and the
// quarantine area.
type SaveShardVerifier struct {
	cfg  VerifierConfig
	mu   sync.Mutex
	next map[string]*saveState
}

type saveState struct {
	layout     SaveLayout
	primary    []Shard
	redundant  [][]Shard
	quarantine []Shard
	loadable   bool
	unrecover  bool
	failures   int
	repairs    int
}

// NewSaveShardVerifier builds an empty verifier with effective limits.
func NewSaveShardVerifier(cfg VerifierConfig) *SaveShardVerifier {
	if cfg.MaxShardSize <= 0 {
		cfg.MaxShardSize = 64
	}
	if cfg.Redundancy <= 0 {
		cfg.Redundancy = 1
	}
	if cfg.MaxConsecutive <= 0 {
		cfg.MaxConsecutive = 1
	}
	return &SaveShardVerifier{cfg: cfg, next: make(map[string]*saveState)}
}

// Config returns the effective limits the verifier was built with.
func (v *SaveShardVerifier) Config() VerifierConfig {
	return v.cfg
}

// DigestOf returns the content digest written with one shard.
func DigestOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// WriteSave cuts one save into ordered shards, stores them with redundant
// copies and leaves the save unverified.
func (v *SaveShardVerifier) WriteSave(saveID string, data []byte) (SaveLayout, error) {
	if saveID == "" || len(data) == 0 {
		return SaveLayout{}, ErrInvalidRequest
	}

	v.mu.Lock()
	defer v.mu.Unlock()

	if _, ok := v.next[saveID]; ok {
		return SaveLayout{}, ErrSaveExists
	}

	shardCount := (len(data) + v.cfg.MaxShardSize - 1) / v.cfg.MaxShardSize
	primary := make([]Shard, shardCount)
	redundant := make([][]Shard, shardCount)
	for i := 0; i < shardCount; i++ {
		start := i * v.cfg.MaxShardSize
		end := start + v.cfg.MaxShardSize
		if end > len(data) {
			end = len(data)
		}
		content := append([]byte(nil), data[start:end]...)
		digest := DigestOf(content)
		primary[i] = Shard{Index: i, Data: content, Digest: digest}

		redundant[i] = make([]Shard, v.cfg.Redundancy)
		for copyIndex := 0; copyIndex < v.cfg.Redundancy; copyIndex++ {
			redundant[i][copyIndex] = Shard{
				Index:     i,
				Data:      append([]byte(nil), content...),
				Digest:    digest,
				Redundant: true,
			}
		}
	}

	layout := SaveLayout{
		SaveID:     saveID,
		Shards:     shardCount,
		Redundancy: v.cfg.Redundancy,
		TotalBytes: len(data),
	}
	v.next[saveID] = &saveState{
		layout:    layout,
		primary:   primary,
		redundant: redundant,
	}
	return layout, nil
}

// ShardCount returns the number of primary shards of one save.
func (v *SaveShardVerifier) ShardCount(saveID string) (int, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.next[saveID]
	if !ok {
		return 0, ErrSaveNotFound
	}
	return len(state.primary), nil
}

// Shard returns one primary shard by index.
func (v *SaveShardVerifier) Shard(saveID string, index int) (Shard, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.next[saveID]
	if !ok || index < 0 || index >= len(state.primary) {
		return Shard{}, false
	}
	return cloneShard(state.primary[index]), true
}

// PutShard stores one shard exactly as supplied, including its digest, and
// marks the save unverified.
func (v *SaveShardVerifier) PutShard(saveID string, shard Shard) error {
	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.next[saveID]
	if !ok {
		return ErrSaveNotFound
	}
	if shard.Index < 0 || shard.Index >= len(state.primary) {
		return ErrInvalidShard
	}
	state.primary[shard.Index] = cloneShard(shard)
	state.loadable = false
	state.unrecover = false
	return nil
}

// Export returns the primary shards ordered by index.
func (v *SaveShardVerifier) Export(saveID string) ([]Shard, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.next[saveID]
	if !ok {
		return nil, ErrSaveNotFound
	}
	shards := cloneShards(state.primary)
	sort.SliceStable(shards, func(i, j int) bool {
		return shards[i].Index < shards[j].Index
	})
	return shards, nil
}

// Verify checks every shard digest and index, repairs damaged shards from
// redundant copies and re-verifies the whole save.
func (v *SaveShardVerifier) Verify(saveID string) (VerifyReport, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.next[saveID]
	if !ok {
		return VerifyReport{}, ErrSaveNotFound
	}

	report := VerifyReport{SaveID: saveID, Shards: state.layout.Shards}
	if state.unrecover {
		damaged, _ := inspectPrimary(state)
		report.Damaged = damaged
		return report, ErrUnrecoverable
	}

	damaged, _ := inspectPrimary(state)
	if len(damaged) == 0 {
		state.loadable = true
		report.Recoverable = true
		return report, nil
	}

	report.Damaged = damaged
	damagedShards := make([]Shard, 0, len(damaged))
	for _, index := range damaged {
		if index < len(state.primary) {
			damagedShards = append(damagedShards, cloneShard(state.primary[index]))
		} else {
			damagedShards = append(damagedShards, Shard{Index: index})
		}
	}

	if exceedsConsecutive(damaged, v.cfg.MaxConsecutive) {
		state.quarantine = append(state.quarantine, damagedShards...)
		state.loadable = false
		state.unrecover = true
		state.failures++
		report.Quarantined = append([]int(nil), damaged...)
		return report, ErrUnrecoverable
	}

	replacements, repairable := findReplacements(state, damaged)
	if !repairable {
		state.quarantine = append(state.quarantine, damagedShards...)
		state.loadable = false
		state.unrecover = true
		state.failures++
		report.Quarantined = append([]int(nil), damaged...)
		return report, ErrUnrecoverable
	}

	before := cloneShards(state.primary)
	for len(state.primary) < state.layout.Shards {
		state.primary = append(state.primary, Shard{Index: len(state.primary)})
	}
	for index, replacement := range replacements {
		state.primary[index] = replacement
	}

	remainingDamage, _ := inspectPrimary(state)
	if len(remainingDamage) != 0 {
		state.primary = before
		state.quarantine = append(state.quarantine, damagedShards...)
		state.loadable = false
		state.unrecover = true
		state.failures++
		report.Quarantined = append([]int(nil), damaged...)
		return report, ErrUnrecoverable
	}

	state.quarantine = append(state.quarantine, damagedShards...)
	state.repairs += len(damaged)
	state.loadable = true
	state.unrecover = false
	report.Replaced = append([]int(nil), damaged...)
	report.Quarantined = append([]int(nil), damaged...)
	report.Recoverable = true
	return report, nil
}

// LoadSave assembles the primary shards of a verified save.
func (v *SaveShardVerifier) LoadSave(saveID string) ([]byte, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.next[saveID]
	if !ok {
		return nil, ErrSaveNotFound
	}
	if state.unrecover {
		return nil, ErrUnrecoverable
	}
	if !state.loadable {
		return nil, ErrNotVerified
	}

	shards := cloneShards(state.primary)
	sort.SliceStable(shards, func(i, j int) bool {
		return shards[i].Index < shards[j].Index
	})
	var data []byte
	for _, shard := range shards {
		data = append(data, shard.Data...)
	}
	return data, nil
}

// SaveStatus reports the persisted state of one save.
func (v *SaveShardVerifier) SaveStatus(saveID string) (SaveStatus, error) {
	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.next[saveID]
	if !ok {
		return SaveStatus{}, ErrSaveNotFound
	}
	return SaveStatus{
		SaveID:      saveID,
		Shards:      len(state.primary),
		Redundancy:  state.layout.Redundancy,
		Loadable:    state.loadable && !state.unrecover,
		Quarantined: len(state.quarantine),
		Repairs:     state.repairs,
	}, nil
}

// QuarantineShards returns the quarantined shards of one save in insertion
// order.
func (v *SaveShardVerifier) QuarantineShards(saveID string) []Shard {
	v.mu.Lock()
	defer v.mu.Unlock()

	state, ok := v.next[saveID]
	if !ok || len(state.quarantine) == 0 {
		return nil
	}
	return cloneShards(state.quarantine)
}

// Stats reports save, shard, quarantine, repair and unrecoverable counts.
func (v *SaveShardVerifier) Stats() VerifierStats {
	v.mu.Lock()
	defer v.mu.Unlock()

	stats := VerifierStats{Saves: len(v.next)}
	for _, state := range v.next {
		stats.Shards += len(state.primary)
		stats.Quarantined += len(state.quarantine)
		stats.Repairs += state.repairs
		stats.Unrecoverable += state.failures
	}
	return stats
}

func cloneShard(shard Shard) Shard {
	shard.Data = append([]byte(nil), shard.Data...)
	return shard
}

func cloneShards(shards []Shard) []Shard {
	cloned := make([]Shard, len(shards))
	for i, shard := range shards {
		cloned[i] = cloneShard(shard)
	}
	return cloned
}

func inspectPrimary(state *saveState) ([]int, []Shard) {
	damaged := make([]int, 0)
	shards := make([]Shard, 0)
	for index := 0; index < state.layout.Shards; index++ {
		if index >= len(state.primary) {
			damaged = append(damaged, index)
			shards = append(shards, Shard{Index: index})
			continue
		}
		shard := state.primary[index]
		if shard.Index != index || DigestOf(shard.Data) != shard.Digest {
			damaged = append(damaged, index)
			shards = append(shards, cloneShard(shard))
		}
	}
	return damaged, shards
}

func exceedsConsecutive(damaged []int, maxConsecutive int) bool {
	run := 0
	previous := -2
	for _, index := range damaged {
		if index == previous+1 {
			run++
		} else {
			run = 1
		}
		if run > maxConsecutive {
			return true
		}
		previous = index
	}
	return false
}

func findReplacements(state *saveState, damaged []int) (map[int]Shard, bool) {
	replacements := make(map[int]Shard, len(damaged))
	for _, index := range damaged {
		if index >= len(state.redundant) {
			return nil, false
		}
		replaced := false
		for _, copy := range state.redundant[index] {
			if copy.Index != index || DigestOf(copy.Data) != copy.Digest {
				continue
			}
			replacements[index] = cloneShard(Shard{
				Index:  index,
				Data:   copy.Data,
				Digest: copy.Digest,
			})
			replaced = true
			break
		}
		if !replaced {
			return nil, false
		}
	}
	return replacements, true
}
