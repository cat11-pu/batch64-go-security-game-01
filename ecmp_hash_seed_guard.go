package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrGroupExists     = errors.New("group already exists")
	ErrGroupNotFound   = errors.New("group not found")
	ErrLimitExceeded   = errors.New("limit exceeded")
	ErrNoViableNextHop = errors.New("no viable next hop")
	ErrBadSnapshot     = errors.New("malformed group snapshot")
)

const (
	hardMaxNextHops = 256
	hardMaxWeight   = 1_000_000
	hardMaxGroups   = 10_000
	defaultSeedLen  = 32
	hardMaxSeedLen  = 64

	snapshotFormat  = "gsb/batch64-go-safety-net-13/ecmp-hash-seed-guard"
	snapshotVersion = 1
	keyDomain       = "ecmp-hash-seed-guard/normalized-key/v1"
	seedDomain      = "ecmp-hash-seed-guard/generation-seed/v1"
)

type NextHop struct {
	Addr   string
	Weight int
}

type GuardConfig struct {
	MaxNextHops int
	MaxWeight   int
	MaxGroups   int
	SeedLen     int
}

type GroupView struct {
	GroupID    string
	Generation int
	NextHops   []NextHop
}

type Key struct {
	Src     string
	Dst     string
	SrcPort int
	DstPort int
	Proto   string
}

type Selection struct {
	GroupID    string
	Generation int
	NextHop    NextHop
}

type GuardStats struct {
	Groups       int
	NextHops     int
	Replacements int
	Selects      int
	Rejected     int
}

type generationState struct {
	groupID     string
	generation  int
	hops        []NextHop
	totalWeight uint64
	seed        []byte
}

type normalizedKey struct {
	src     string
	dst     string
	proto   string
	srcPort int
	dstPort int
}

type snapshotEnvelope struct {
	Format  string          `json:"format"`
	Version int             `json:"version"`
	Groups  []snapshotGroup `json:"groups"`
}

type snapshotGroup struct {
	GroupID    string        `json:"group_id"`
	Generation int           `json:"generation"`
	NextHops   []snapshotHop `json:"next_hops"`
}

type snapshotHop struct {
	Addr   string `json:"addr"`
	Weight int    `json:"weight"`
}

type EcmpHashSeedGuard struct {
	cfg    GuardConfig
	mu     sync.RWMutex
	groups map[string]*generationState

	replacements atomic.Int64
	selects      atomic.Int64
	rejected     atomic.Int64
}

func NewEcmpHashSeedGuard(cfg GuardConfig) *EcmpHashSeedGuard {
	return &EcmpHashSeedGuard{
		cfg:    cfg,
		groups: make(map[string]*generationState),
	}
}

func (g *EcmpHashSeedGuard) Config() GuardConfig {
	return g.cfg
}

func (g *EcmpHashSeedGuard) CreateGroup(groupID string, hops []NextHop) (GroupView, error) {
	if isBlank(groupID) {
		return GroupView{}, ErrInvalidRequest
	}

	prepared, err := prepareHops(g.cfg, hops)
	if err != nil {
		return GroupView{}, err
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.groups[groupID]; exists {
		return GroupView{}, ErrGroupExists
	}
	if len(g.groups) >= g.groupLimit() {
		return GroupView{}, ErrLimitExceeded
	}

	state := newGenerationState(groupID, 1, prepared, g.cfg)
	g.groups[groupID] = state
	return state.view(), nil
}

func (g *EcmpHashSeedGuard) ReplaceGroup(groupID string, hops []NextHop) (GroupView, error) {
	if isBlank(groupID) {
		return GroupView{}, ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()

	current, exists := g.groups[groupID]
	if !exists {
		return GroupView{}, ErrGroupNotFound
	}

	prepared, err := prepareHops(g.cfg, hops)
	if err != nil {
		return GroupView{}, err
	}

	state := newGenerationState(groupID, current.generation+1, prepared, g.cfg)
	g.groups[groupID] = state
	g.replacements.Add(1)
	return state.view(), nil
}

func (g *EcmpHashSeedGuard) View(groupID string) (GroupView, error) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	state, exists := g.groups[groupID]
	if !exists {
		return GroupView{}, ErrGroupNotFound
	}
	return state.view(), nil
}

func (g *EcmpHashSeedGuard) Select(groupID string, key Key) (Selection, error) {
	g.mu.RLock()
	state := g.groups[groupID]
	g.mu.RUnlock()

	if state == nil {
		g.rejected.Add(1)
		return Selection{}, ErrGroupNotFound
	}

	normalized, err := normalizeKey(key)
	if err != nil {
		g.rejected.Add(1)
		return Selection{}, err
	}

	if state.totalWeight == 0 {
		g.rejected.Add(1)
		return Selection{}, ErrNoViableNextHop
	}

	hop, ok := weightedSelect(state, normalized)
	if !ok {
		g.rejected.Add(1)
		return Selection{}, ErrNoViableNextHop
	}

	g.selects.Add(1)
	return Selection{
		GroupID:    state.groupID,
		Generation: state.generation,
		NextHop:    hop,
	}, nil
}

func (g *EcmpHashSeedGuard) RemoveGroup(groupID string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	if _, exists := g.groups[groupID]; !exists {
		return ErrGroupNotFound
	}
	delete(g.groups, groupID)
	return nil
}

func (g *EcmpHashSeedGuard) Groups() []GroupView {
	g.mu.RLock()
	ids := make([]string, 0, len(g.groups))
	for groupID := range g.groups {
		ids = append(ids, groupID)
	}
	sort.Strings(ids)

	views := make([]GroupView, 0, len(ids))
	for _, groupID := range ids {
		views = append(views, g.groups[groupID].view())
	}
	g.mu.RUnlock()
	return views
}

func (g *EcmpHashSeedGuard) Generation(groupID string) (int, bool) {
	g.mu.RLock()
	defer g.mu.RUnlock()

	state, exists := g.groups[groupID]
	if !exists {
		return 0, false
	}
	return state.generation, true
}

func (g *EcmpHashSeedGuard) Stats() GuardStats {
	g.mu.RLock()
	groupCount := len(g.groups)
	nextHopCount := 0
	for _, state := range g.groups {
		nextHopCount += len(state.hops)
	}
	g.mu.RUnlock()

	return GuardStats{
		Groups:       groupCount,
		NextHops:     nextHopCount,
		Replacements: int(g.replacements.Load()),
		Selects:      int(g.selects.Load()),
		Rejected:     int(g.rejected.Load()),
	}
}

func (g *EcmpHashSeedGuard) Snapshot() ([]byte, error) {
	g.mu.RLock()
	ids := make([]string, 0, len(g.groups))
	for groupID := range g.groups {
		ids = append(ids, groupID)
	}
	sort.Strings(ids)

	envelope := snapshotEnvelope{
		Format:  snapshotFormat,
		Version: snapshotVersion,
		Groups:  make([]snapshotGroup, 0, len(ids)),
	}
	for _, groupID := range ids {
		state := g.groups[groupID]
		group := snapshotGroup{
			GroupID:    state.groupID,
			Generation: state.generation,
			NextHops:   make([]snapshotHop, 0, len(state.hops)),
		}
		for _, hop := range state.hops {
			group.NextHops = append(group.NextHops, snapshotHop{
				Addr:   hop.Addr,
				Weight: hop.Weight,
			})
		}
		envelope.Groups = append(envelope.Groups, group)
	}
	g.mu.RUnlock()

	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, fmt.Errorf("encode snapshot: %w", err)
	}
	return data, nil
}

func (g *EcmpHashSeedGuard) Restore(data []byte) error {
	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return fmt.Errorf("%w: %v", ErrBadSnapshot, err)
	}
	if envelope.Format != snapshotFormat || envelope.Version != snapshotVersion {
		return fmt.Errorf("%w: unsupported snapshot format", ErrBadSnapshot)
	}
	if len(envelope.Groups) > g.groupLimit() {
		return fmt.Errorf("%w: group count exceeds limit", ErrBadSnapshot)
	}

	restored := make(map[string]*generationState, len(envelope.Groups))
	for _, group := range envelope.Groups {
		if isBlank(group.GroupID) || group.Generation < 1 {
			return fmt.Errorf("%w: invalid group identity or generation", ErrBadSnapshot)
		}
		if _, exists := restored[group.GroupID]; exists {
			return fmt.Errorf("%w: duplicate group %q", ErrBadSnapshot, group.GroupID)
		}

		hops := make([]NextHop, 0, len(group.NextHops))
		for _, hop := range group.NextHops {
			hops = append(hops, NextHop{Addr: hop.Addr, Weight: hop.Weight})
		}
		prepared, err := prepareHops(g.cfg, hops)
		if err != nil {
			return fmt.Errorf("%w: invalid group %q: %v", ErrBadSnapshot, group.GroupID, err)
		}

		restored[group.GroupID] = newGenerationState(group.GroupID, group.Generation, prepared, g.cfg)
	}

	g.mu.Lock()
	g.groups = restored
	g.mu.Unlock()
	return nil
}

func (g *EcmpHashSeedGuard) groupLimit() int {
	return clampUpper(g.cfg.MaxGroups, hardMaxGroups)
}

func prepareHops(cfg GuardConfig, hops []NextHop) ([]NextHop, error) {
	maxHops := clampUpper(cfg.MaxNextHops, hardMaxNextHops)
	if len(hops) > maxHops {
		return nil, ErrLimitExceeded
	}

	maxWeight := clampUpper(cfg.MaxWeight, hardMaxWeight)
	prepared := make([]NextHop, 0, len(hops))
	seenAddresses := make(map[string]struct{}, len(hops))
	for _, hop := range hops {
		if isBlank(hop.Addr) {
			return nil, ErrInvalidRequest
		}
		if hop.Weight < 0 || hop.Weight > maxWeight {
			return nil, ErrInvalidRequest
		}

		identity := canonicalAddress(hop.Addr)
		if _, exists := seenAddresses[identity]; exists {
			return nil, ErrInvalidRequest
		}
		seenAddresses[identity] = struct{}{}

		prepared = append(prepared, NextHop{Addr: hop.Addr, Weight: hop.Weight})
	}

	sort.Slice(prepared, func(left, right int) bool {
		return prepared[left].Addr < prepared[right].Addr
	})
	return prepared, nil
}

func newGenerationState(groupID string, generation int, hops []NextHop, cfg GuardConfig) *generationState {
	seedLength := cfg.SeedLen
	if seedLength <= 0 {
		seedLength = defaultSeedLen
	}
	if seedLength > hardMaxSeedLen {
		seedLength = hardMaxSeedLen
	}

	state := &generationState{
		groupID:    groupID,
		generation: generation,
		hops:       hops,
		seed:       deriveSeed(groupID, generation, seedLength),
	}
	for _, hop := range hops {
		state.totalWeight += uint64(hop.Weight)
	}
	return state
}

func (s *generationState) view() GroupView {
	hops := make([]NextHop, len(s.hops))
	copy(hops, s.hops)
	return GroupView{
		GroupID:    s.groupID,
		Generation: s.generation,
		NextHops:   hops,
	}
}

func normalizeKey(key Key) (normalizedKey, error) {
	normalized := normalizedKey{
		src:     canonicalAddress(key.Src),
		dst:     canonicalAddress(key.Dst),
		proto:   strings.ToLower(strings.TrimSpace(key.Proto)),
		srcPort: key.SrcPort,
		dstPort: key.DstPort,
	}
	if normalized.src == "" || normalized.dst == "" || normalized.proto == "" {
		return normalizedKey{}, ErrInvalidRequest
	}
	if key.SrcPort < 0 || key.SrcPort > 65535 || key.DstPort < 0 || key.DstPort > 65535 {
		return normalizedKey{}, ErrInvalidRequest
	}
	return normalized, nil
}

func canonicalAddress(address string) string {
	return strings.TrimRight(strings.ToLower(strings.TrimSpace(address)), ".")
}

func weightedSelect(state *generationState, key normalizedKey) (NextHop, bool) {
	payload := encodeKey(key)
	mac := hmac.New(sha256.New, state.seed)
	_, _ = mac.Write(payload)
	digest := mac.Sum(nil)
	bucket := binary.BigEndian.Uint64(digest[:8]) % state.totalWeight

	var cumulative uint64
	for index := range state.hops {
		cumulative += uint64(state.hops[index].Weight)
		if bucket < cumulative {
			return state.hops[index], true
		}
	}
	return NextHop{}, false
}

func encodeKey(key normalizedKey) []byte {
	payload := make([]byte, 0, 128)
	payload = appendLengthString(payload, keyDomain)
	payload = appendLengthString(payload, key.src)
	payload = appendLengthString(payload, key.dst)
	payload = appendLengthString(payload, key.proto)

	var ports [4]byte
	binary.BigEndian.PutUint16(ports[0:2], uint16(key.srcPort))
	binary.BigEndian.PutUint16(ports[2:4], uint16(key.dstPort))
	payload = append(payload, ports[:]...)
	return payload
}

func appendLengthString(payload []byte, value string) []byte {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(value)))
	payload = append(payload, length[:]...)
	return append(payload, value...)
}

func deriveSeed(groupID string, generation, seedLength int) []byte {
	seed := make([]byte, 0, seedLength)
	counter := uint32(0)
	for len(seed) < seedLength {
		digest := sha256.New()
		_, _ = digest.Write([]byte(seedDomain))
		_, _ = digest.Write([]byte{0})
		_, _ = digest.Write([]byte(groupID))
		_, _ = digest.Write([]byte{0})
		var generationBytes [8]byte
		binary.BigEndian.PutUint64(generationBytes[:], uint64(generation))
		_, _ = digest.Write(generationBytes[:])
		var counterBytes [4]byte
		binary.BigEndian.PutUint32(counterBytes[:], counter)
		_, _ = digest.Write(counterBytes[:])
		seed = append(seed, digest.Sum(nil)...)
		counter++
	}
	return seed[:seedLength]
}

func clampUpper(value, hardLimit int) int {
	if value > hardLimit {
		return hardLimit
	}
	if value < 0 {
		return 0
	}
	return value
}

func isBlank(value string) bool {
	return strings.TrimSpace(value) == ""
}
