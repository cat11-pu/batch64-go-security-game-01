package task

import (
	"encoding/json"
	"errors"
	"sort"
)

// Errors reported while registering the world graph, originating rumors,
// retelling them and tracing them back to the source.
var (
	ErrInvalidInput     = errors.New("invalid input")
	ErrNpcExists        = errors.New("npc already registered")
	ErrNpcNotFound      = errors.New("npc not found")
	ErrRelationExists   = errors.New("relation already registered")
	ErrRelationNotFound = errors.New("relation not found")
	ErrRumorExists      = errors.New("rumor already originated")
	ErrRumorNotFound    = errors.New("rumor not found")
	ErrRumorDebunked    = errors.New("rumor debunked")
	ErrCredibilityLow   = errors.New("credibility below floor")
	ErrHopBudget        = errors.New("hop budget exhausted")
	ErrNotHeard         = errors.New("npc has not heard the rumor")
	ErrStaleRetelling   = errors.New("retelling sequence is stale")
	ErrNpcRumorBudget   = errors.New("npc rumor budget exhausted")
	ErrBadSnapshot      = errors.New("malformed diffusion snapshot")
)

// RumorConfig carries the per-hop credibility decay and the hard budgets.
type RumorConfig struct {
	DecayPercent    int
	MinCredibility  int
	MaxHops         int
	MaxRumorsPerNpc int
}

// Rumor is one story that originated at a source NPC.
type Rumor struct {
	ID       string
	Source   string
	Debunked bool
}

// Hearer is one NPC that currently holds a rumor plus the source marker that
// points to the NPC it heard the rumor from.
type Hearer struct {
	RumorID     string
	Npc         string
	Credibility int
	Hops        int
	Source      string
	Seq         int
}

// Retelling is one directed transfer of a rumor along a relation edge.
type Retelling struct {
	RumorID string
	From    string
	To      string
	Seq     int
}

// FrameReport lists which retellings of one frame took effect and which were
// dropped entirely.
type FrameReport struct {
	Accepted []Retelling
	Rejected []Retelling
}

// TraceHop is one node on the path from a source to a hearer.
type TraceHop struct {
	Npc         string
	Seq         int
	Credibility int
}

// TraceResult is the source-to-hearer chain of one hearing.
type TraceResult struct {
	RumorID string
	Source  string
	Hops    int
	Path    []TraceHop
}

// DiffusionStats reports the current graph occupancy.
type DiffusionStats struct {
	Npcs      int
	Relations int
	Rumors    int
	Hearers   int
	Rejected  int
}

type relationKey struct {
	From string
	To   string
}

type hearingState struct {
	entry   Hearer
	lineage []TraceHop
}

// RumorDiffusionTracker owns the NPC graph, the originated rumors and the
// per-NPC hearing entries.
type RumorDiffusionTracker struct {
	cfg       RumorConfig
	npcs      map[string]struct{}
	relations map[relationKey]struct{}
	rumors    map[string]Rumor
	hearings  map[string]map[string]hearingState
	rejected  int
}

// NewRumorDiffusionTracker builds an empty tracker with the given budgets.
func NewRumorDiffusionTracker(cfg RumorConfig) *RumorDiffusionTracker {
	return &RumorDiffusionTracker{
		cfg:       cfg,
		npcs:      make(map[string]struct{}),
		relations: make(map[relationKey]struct{}),
		rumors:    make(map[string]Rumor),
		hearings:  make(map[string]map[string]hearingState),
	}
}

// Config returns the budgets the tracker was built with.
func (t *RumorDiffusionTracker) Config() RumorConfig {
	return t.cfg
}

// AddNpc registers one NPC.
func (t *RumorDiffusionTracker) AddNpc(npc string) error {
	if npc == "" {
		return ErrInvalidInput
	}
	if _, ok := t.npcs[npc]; ok {
		return ErrNpcExists
	}
	t.npcs[npc] = struct{}{}
	return nil
}

// AddRelation registers one directed relation edge.
func (t *RumorDiffusionTracker) AddRelation(from, to string) error {
	if _, ok := t.npcs[from]; !ok {
		return ErrNpcNotFound
	}
	if _, ok := t.npcs[to]; !ok {
		return ErrNpcNotFound
	}
	if from == to {
		return ErrInvalidInput
	}
	key := relationKey{From: from, To: to}
	if _, ok := t.relations[key]; ok {
		return ErrRelationExists
	}
	t.relations[key] = struct{}{}
	return nil
}

// Originate introduces a rumor at its source NPC.
func (t *RumorDiffusionTracker) Originate(rumorID, source string, credibility int) error {
	if rumorID == "" || source == "" {
		return ErrInvalidInput
	}
	if _, ok := t.npcs[source]; !ok {
		return ErrNpcNotFound
	}
	if _, ok := t.rumors[rumorID]; ok {
		return ErrRumorExists
	}
	if credibility < t.cfg.MinCredibility {
		return ErrCredibilityLow
	}
	if t.npcRumorCount(source) >= t.cfg.MaxRumorsPerNpc {
		return ErrNpcRumorBudget
	}

	rumor := Rumor{ID: rumorID, Source: source}
	t.rumors[rumorID] = rumor
	byNpc := make(map[string]hearingState)
	t.hearings[rumorID] = byNpc
	entry := Hearer{
		RumorID:     rumorID,
		Npc:         source,
		Credibility: credibility,
		Hops:        0,
		Seq:         0,
	}
	byNpc[source] = hearingState{
		entry: entry,
		lineage: []TraceHop{{
			Npc:         source,
			Seq:         0,
			Credibility: credibility,
		}},
	}
	return nil
}

// Retell applies one retelling immediately.
func (t *RumorDiffusionTracker) Retell(retelling Retelling) (Hearer, error) {
	hearer, err := t.applyRetelling(retelling)
	if err != nil {
		t.rejected++
	}
	return hearer, err
}

// ApplyFrame settles a whole frame of retellings in sequence order.
func (t *RumorDiffusionTracker) ApplyFrame(retellings []Retelling) (FrameReport, error) {
	report := FrameReport{
		Accepted: []Retelling{},
		Rejected: []Retelling{},
	}
	if len(retellings) == 0 {
		return report, nil
	}

	ordered := make([]Retelling, len(retellings))
	copy(ordered, retellings)
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if a.Seq != b.Seq {
			return a.Seq < b.Seq
		}
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		return false
	})

	type frameKey struct {
		RumorID string
		To      string
	}
	maxSeq := make(map[frameKey]int)
	for _, retelling := range ordered {
		key := frameKey{RumorID: retelling.RumorID, To: retelling.To}
		if best, ok := maxSeq[key]; !ok || retelling.Seq > best {
			maxSeq[key] = retelling.Seq
		}
	}

	delivered := make(map[frameKey]bool)
	for _, retelling := range ordered {
		key := frameKey{RumorID: retelling.RumorID, To: retelling.To}
		if retelling.Seq < maxSeq[key] || delivered[key] {
			report.Rejected = append(report.Rejected, retelling)
			t.rejected++
			continue
		}
		if _, err := t.applyRetelling(retelling); err != nil {
			report.Rejected = append(report.Rejected, retelling)
			t.rejected++
			continue
		}
		delivered[key] = true
		report.Accepted = append(report.Accepted, retelling)
	}
	return report, nil
}

// Hearer returns one NPC's current entry for one rumor.
func (t *RumorDiffusionTracker) Hearer(rumorID, npc string) (Hearer, bool) {
	byNpc, ok := t.hearings[rumorID]
	if !ok {
		return Hearer{}, false
	}
	state, ok := byNpc[npc]
	if !ok {
		return Hearer{}, false
	}
	return state.entry, true
}

// Hearers returns every NPC that currently holds the rumor.
func (t *RumorDiffusionTracker) Hearers(rumorID string) []Hearer {
	byNpc, ok := t.hearings[rumorID]
	if !ok {
		return []Hearer{}
	}
	result := make([]Hearer, 0, len(byNpc))
	for _, state := range byNpc {
		result = append(result, state.entry)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Npc < result[j].Npc
	})
	return result
}

// Trace walks the source markers back from one hearer to the source.
func (t *RumorDiffusionTracker) Trace(rumorID, npc string) (TraceResult, error) {
	rumor, ok := t.rumors[rumorID]
	if !ok {
		return TraceResult{}, ErrRumorNotFound
	}
	if _, ok := t.Hearer(rumorID, npc); !ok {
		return TraceResult{}, ErrNotHeard
	}
	path, err := t.pathFor(rumorID, npc)
	if err != nil {
		return TraceResult{}, ErrNotHeard
	}
	return TraceResult{
		RumorID: rumorID,
		Source:  rumor.Source,
		Hops:    len(path) - 1,
		Path:    path,
	}, nil
}

// Debunk clears every non-source hearer entry of the rumor.
func (t *RumorDiffusionTracker) Debunk(rumorID string) error {
	rumor, ok := t.rumors[rumorID]
	if !ok {
		return ErrRumorNotFound
	}
	if rumor.Debunked {
		return nil
	}
	byNpc := t.hearings[rumorID]
	for npc := range byNpc {
		if npc != rumor.Source {
			delete(byNpc, npc)
		}
	}
	rumor.Debunked = true
	t.rumors[rumorID] = rumor
	return nil
}

// Stats reports NPCs, relations, rumors, hearers and rejected retellings.
func (t *RumorDiffusionTracker) Stats() DiffusionStats {
	stats := DiffusionStats{
		Npcs:      len(t.npcs),
		Relations: len(t.relations),
		Rumors:    len(t.rumors),
		Rejected:  t.rejected,
	}
	for _, byNpc := range t.hearings {
		stats.Hearers += len(byNpc)
	}
	return stats
}

const (
	snapshotKind    = "rumor-diffusion-tracker"
	snapshotVersion = 1
)

type snapshotRelation struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type snapshotHearing struct {
	RumorID     string     `json:"rumor_id"`
	Npc         string     `json:"npc"`
	Credibility int        `json:"credibility"`
	Hops        int        `json:"hops"`
	Source      string     `json:"source"`
	Seq         int        `json:"seq"`
	Path        []TraceHop `json:"path,omitempty"`
}

type trackerSnapshot struct {
	Kind      string             `json:"kind"`
	Version   int                `json:"version"`
	Npcs      []string           `json:"npcs"`
	Relations []snapshotRelation `json:"relations"`
	Rumors    []Rumor            `json:"rumors"`
	Hearings  []snapshotHearing  `json:"hearings"`
	Rejected  int                `json:"rejected"`
}

// Snapshot exports NPCs, relations, rumors and hearing entries.
func (t *RumorDiffusionTracker) Snapshot() ([]byte, error) {
	npcNames := make([]string, 0, len(t.npcs))
	for npc := range t.npcs {
		npcNames = append(npcNames, npc)
	}
	sort.Strings(npcNames)

	relations := make([]snapshotRelation, 0, len(t.relations))
	for key := range t.relations {
		relations = append(relations, snapshotRelation{From: key.From, To: key.To})
	}
	sort.Slice(relations, func(i, j int) bool {
		if relations[i].From != relations[j].From {
			return relations[i].From < relations[j].From
		}
		return relations[i].To < relations[j].To
	})

	rumors := make([]Rumor, 0, len(t.rumors))
	for _, rumor := range t.rumors {
		rumors = append(rumors, rumor)
	}
	sort.Slice(rumors, func(i, j int) bool {
		return rumors[i].ID < rumors[j].ID
	})

	hearings := make([]snapshotHearing, 0)
	for _, byNpc := range t.hearings {
		for _, state := range byNpc {
			path := make([]TraceHop, len(state.lineage))
			copy(path, state.lineage)
			hearings = append(hearings, snapshotHearing{
				RumorID:     state.entry.RumorID,
				Npc:         state.entry.Npc,
				Credibility: state.entry.Credibility,
				Hops:        state.entry.Hops,
				Source:      state.entry.Source,
				Seq:         state.entry.Seq,
				Path:        path,
			})
		}
	}
	sort.Slice(hearings, func(i, j int) bool {
		if hearings[i].RumorID != hearings[j].RumorID {
			return hearings[i].RumorID < hearings[j].RumorID
		}
		return hearings[i].Npc < hearings[j].Npc
	})

	payload := trackerSnapshot{
		Kind:      snapshotKind,
		Version:   snapshotVersion,
		Npcs:      npcNames,
		Relations: relations,
		Rumors:    rumors,
		Hearings:  hearings,
		Rejected:  t.rejected,
	}
	return json.Marshal(payload)
}

// Restore replaces the whole tracker state from a snapshot.
func (t *RumorDiffusionTracker) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	var payload trackerSnapshot
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Kind != snapshotKind || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if payload.Rejected < 0 {
		return ErrBadSnapshot
	}

	npcs := make(map[string]struct{}, len(payload.Npcs))
	for _, npc := range payload.Npcs {
		if npc == "" {
			return ErrBadSnapshot
		}
		if _, ok := npcs[npc]; ok {
			return ErrBadSnapshot
		}
		npcs[npc] = struct{}{}
	}

	relations := make(map[relationKey]struct{}, len(payload.Relations))
	for _, relation := range payload.Relations {
		if _, ok := npcs[relation.From]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := npcs[relation.To]; !ok {
			return ErrBadSnapshot
		}
		if relation.From == relation.To {
			return ErrBadSnapshot
		}
		key := relationKey{From: relation.From, To: relation.To}
		if _, ok := relations[key]; ok {
			return ErrBadSnapshot
		}
		relations[key] = struct{}{}
	}

	rumors := make(map[string]Rumor, len(payload.Rumors))
	for _, rumor := range payload.Rumors {
		if rumor.ID == "" {
			return ErrBadSnapshot
		}
		if _, ok := npcs[rumor.Source]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := rumors[rumor.ID]; ok {
			return ErrBadSnapshot
		}
		rumors[rumor.ID] = rumor
	}

	hearings := make(map[string]map[string]hearingState)
	for _, saved := range payload.Hearings {
		if _, ok := rumors[saved.RumorID]; !ok {
			return ErrBadSnapshot
		}
		if _, ok := npcs[saved.Npc]; !ok {
			return ErrBadSnapshot
		}
		byNpc, ok := hearings[saved.RumorID]
		if !ok {
			byNpc = make(map[string]hearingState)
			hearings[saved.RumorID] = byNpc
		}
		if _, ok := byNpc[saved.Npc]; ok {
			return ErrBadSnapshot
		}
		entry := Hearer{
			RumorID:     saved.RumorID,
			Npc:         saved.Npc,
			Credibility: saved.Credibility,
			Hops:        saved.Hops,
			Source:      saved.Source,
			Seq:         saved.Seq,
		}
		lineage := make([]TraceHop, len(saved.Path))
		copy(lineage, saved.Path)
		byNpc[saved.Npc] = hearingState{entry: entry, lineage: lineage}
	}

	for rumorID, rumor := range rumors {
		byNpc, ok := hearings[rumorID]
		if !ok {
			return ErrBadSnapshot
		}
		if _, ok := byNpc[rumor.Source]; !ok {
			return ErrBadSnapshot
		}
		if rumor.Debunked && len(byNpc) != 1 {
			return ErrBadSnapshot
		}
		for npc, state := range byNpc {
			if state.entry.Source == "" {
				if npc != rumor.Source {
					return ErrBadSnapshot
				}
			} else {
				if _, ok := npcs[state.entry.Source]; !ok {
					return ErrBadSnapshot
				}
				if _, ok := byNpc[state.entry.Source]; !ok && !(rumor.Debunked && npc == rumor.Source) {
					return ErrBadSnapshot
				}
				if _, ok := relations[relationKey{From: state.entry.Source, To: npc}]; !ok {
					return ErrBadSnapshot
				}
			}
			if len(state.lineage) > 0 && !lineageValid(state.lineage, rumor.Source, npc, state.entry.Hops) {
				return ErrBadSnapshot
			}
		}
	}

	candidate := &RumorDiffusionTracker{
		cfg:       t.cfg,
		npcs:      npcs,
		relations: relations,
		rumors:    rumors,
		hearings:  hearings,
		rejected:  payload.Rejected,
	}
	for rumorID, byNpc := range hearings {
		for npc, state := range byNpc {
			if len(state.lineage) > 0 {
				continue
			}
			path, err := candidate.deriveLineage(rumorID, npc)
			if err != nil {
				return ErrBadSnapshot
			}
			state.lineage = path
			byNpc[npc] = state
		}
	}

	t.npcs = candidate.npcs
	t.relations = candidate.relations
	t.rumors = candidate.rumors
	t.hearings = candidate.hearings
	t.rejected = candidate.rejected
	return nil
}

func (t *RumorDiffusionTracker) applyRetelling(retelling Retelling) (Hearer, error) {
	rumor, ok := t.rumors[retelling.RumorID]
	if !ok {
		return Hearer{}, ErrRumorNotFound
	}
	if rumor.Debunked {
		return Hearer{}, ErrRumorDebunked
	}

	byNpc, ok := t.hearings[retelling.RumorID]
	if !ok {
		return Hearer{}, ErrNotHeard
	}
	sender, ok := byNpc[retelling.From]
	if !ok {
		return Hearer{}, ErrNotHeard
	}
	if _, ok := t.npcs[retelling.To]; !ok {
		return Hearer{}, ErrNpcNotFound
	}
	if _, ok := t.relations[relationKey{From: retelling.From, To: retelling.To}]; !ok {
		return Hearer{}, ErrRelationNotFound
	}
	if receiver, ok := byNpc[retelling.To]; ok && retelling.Seq <= receiver.entry.Seq {
		return Hearer{}, ErrStaleRetelling
	}

	credibility := sender.entry.Credibility * t.cfg.DecayPercent / 100
	hops := sender.entry.Hops + 1
	if hops > t.cfg.MaxHops {
		return Hearer{}, ErrHopBudget
	}
	if credibility < t.cfg.MinCredibility {
		return Hearer{}, ErrCredibilityLow
	}
	if _, received := byNpc[retelling.To]; !received && t.npcRumorCount(retelling.To) >= t.cfg.MaxRumorsPerNpc {
		return Hearer{}, ErrNpcRumorBudget
	}

	senderPath, err := t.pathFor(retelling.RumorID, retelling.From)
	if err != nil {
		return Hearer{}, ErrNotHeard
	}
	lineage := make([]TraceHop, len(senderPath)+1)
	copy(lineage, senderPath)
	lineage[len(senderPath)] = TraceHop{
		Npc:         retelling.To,
		Seq:         retelling.Seq,
		Credibility: credibility,
	}

	entry := Hearer{
		RumorID:     retelling.RumorID,
		Npc:         retelling.To,
		Credibility: credibility,
		Hops:        hops,
		Source:      retelling.From,
		Seq:         retelling.Seq,
	}
	byNpc[retelling.To] = hearingState{entry: entry, lineage: lineage}
	return entry, nil
}

func (t *RumorDiffusionTracker) pathFor(rumorID, npc string) ([]TraceHop, error) {
	rumor, ok := t.rumors[rumorID]
	if !ok {
		return nil, ErrRumorNotFound
	}
	byNpc, ok := t.hearings[rumorID]
	if !ok {
		return nil, ErrNotHeard
	}
	state, ok := byNpc[npc]
	if !ok {
		return nil, ErrNotHeard
	}
	if lineageValid(state.lineage, rumor.Source, npc, state.entry.Hops) {
		path := make([]TraceHop, len(state.lineage))
		copy(path, state.lineage)
		return path, nil
	}
	return t.deriveLineage(rumorID, npc)
}

func (t *RumorDiffusionTracker) deriveLineage(rumorID, npc string) ([]TraceHop, error) {
	rumor, ok := t.rumors[rumorID]
	if !ok {
		return nil, ErrRumorNotFound
	}
	byNpc, ok := t.hearings[rumorID]
	if !ok {
		return nil, ErrNotHeard
	}

	var reversed []TraceHop
	seen := make(map[string]struct{})
	current := npc
	for {
		if _, duplicate := seen[current]; duplicate {
			return nil, ErrNotHeard
		}
		seen[current] = struct{}{}
		state, ok := byNpc[current]
		if !ok {
			return nil, ErrNotHeard
		}
		reversed = append(reversed, TraceHop{
			Npc:         state.entry.Npc,
			Seq:         state.entry.Seq,
			Credibility: state.entry.Credibility,
		})
		if state.entry.Source == "" {
			if current != rumor.Source {
				return nil, ErrNotHeard
			}
			break
		}
		current = state.entry.Source
	}

	path := make([]TraceHop, len(reversed))
	for i := range reversed {
		path[len(reversed)-1-i] = reversed[i]
	}
	if len(path) == 0 || path[0].Npc != rumor.Source {
		return nil, ErrNotHeard
	}
	return path, nil
}

func lineageValid(path []TraceHop, source, npc string, hops int) bool {
	return len(path) > 0 &&
		len(path) == hops+1 &&
		path[0].Npc == source &&
		path[len(path)-1].Npc == npc
}

func (t *RumorDiffusionTracker) npcRumorCount(npc string) int {
	count := 0
	for _, byNpc := range t.hearings {
		if _, ok := byNpc[npc]; ok {
			count++
		}
	}
	return count
}
