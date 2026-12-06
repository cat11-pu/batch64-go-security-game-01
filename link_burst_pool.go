package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering pairs and while settling link energy.
var (
	ErrInvalidRequest  = errors.New("invalid request")
	ErrPairExists      = errors.New("pair already exists")
	ErrPairNotFound    = errors.New("pair not found")
	ErrPlayerBound     = errors.New("player bound to another pair")
	ErrPlayerNotInPair = errors.New("player not in pair")
	ErrPartnerPresent  = errors.New("partner already present")
	ErrLinkNotReady    = errors.New("link burst not ready")
	ErrCooldownActive  = errors.New("link burst cooling down")
	ErrFrameOrder      = errors.New("frame order violated")
	ErrFrameBudget     = errors.New("frame budget exhausted")
	ErrBadSnapshot     = errors.New("malformed link snapshot")
)

// LinkConfig carries the personal energy bound, the burst cost, the damage to
// energy conversion, the single and per-frame injection limits, the cooldown
// length and the per-frame trigger budget.
type LinkConfig struct {
	PersonalCap         int
	BurstCost           int
	EnergyPerDamage     int
	SingleInjectCap     int
	FrameInjectCap      int
	CooldownFrames      int
	MaxTriggersPerFrame int
}

// InjectInput is one damage segment converted into link energy.
type InjectInput struct {
	Seq      int
	PlayerID string
	Damage   int
}

// InjectReport records how one injection segment was settled.
type InjectReport struct {
	Seq      int
	PlayerID string
	Energy   int
	Dropped  int
	Personal int
	Shared   int
	Ignored  bool
}

// InjectFrameReport is the outcome of one InjectFrame call.
type InjectFrameReport struct {
	Frame          int
	Injects        []InjectReport
	PersonalFirst  int
	PersonalSecond int
	Shared         int
	Dropped        int
	Ignored        int
}

// LinkState is the observable state of one pair.
type LinkState struct {
	PairID         string
	First          string
	Second         string
	PersonalFirst  int
	PersonalSecond int
	Shared         int
	CooldownLeft   int
	FirstPresent   bool
	SecondPresent  bool
	CanTrigger     bool
}

// TriggerResult records the outcome of one burst trigger request.
type TriggerResult struct {
	PairID         string
	RequestID      int
	Applied        bool
	PersonalFirst  int
	PersonalSecond int
	CooldownLeft   int
	Bursts         int
}

// LinkStats reports the aggregate counters of the pool.
type LinkStats struct {
	Pairs   int
	Bursts  int
	Shared  int
	Dropped int
}

type triggerRecord struct {
	result TriggerResult
	err    error
}

type linkPair struct {
	pairID string
	first  string
	second string

	personalFirst  int
	personalSecond int
	shared         int
	cooldown       int
	firstPresent   bool
	secondPresent  bool

	lastFrame int
	hasFrame  bool

	cooldownFrame    int
	hasCooldownFrame bool

	injectBudgetFrame    int
	hasInjectBudgetFrame bool
	injectBudgetUsed     int
	frameSeqs            map[int]struct{}

	triggerBudgetFrame    int
	hasTriggerBudgetFrame bool
	triggerRequests       int

	triggerBaseFirst  int
	triggerBaseSecond int
	triggerBaseShared int
	hasTriggerBase    bool

	triggers map[int]triggerRecord
	bursts   int
	dropped  int
}

// LinkBurstPool owns pair membership, personal link energy, the shared pool
// and the burst cooldown.
type LinkBurstPool struct {
	cfg LinkConfig
	mu  sync.Mutex

	pairs   map[string]*linkPair
	players map[string]string
}

// NewLinkBurstPool builds an empty pool with the given configuration.
func NewLinkBurstPool(cfg LinkConfig) *LinkBurstPool {
	return &LinkBurstPool{
		cfg:     cfg,
		pairs:   make(map[string]*linkPair),
		players: make(map[string]string),
	}
}

// Config returns the configuration the pool was built with.
func (p *LinkBurstPool) Config() LinkConfig {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// RegisterPair registers one pair of two distinct players.
func (p *LinkBurstPool) RegisterPair(pairID, firstPlayer, secondPlayer string) error {
	if strings.TrimSpace(pairID) == "" ||
		strings.TrimSpace(firstPlayer) == "" ||
		strings.TrimSpace(secondPlayer) == "" ||
		firstPlayer == secondPlayer {
		return ErrInvalidRequest
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	if _, ok := p.pairs[pairID]; ok {
		return ErrPairExists
	}
	if _, ok := p.players[firstPlayer]; ok {
		return ErrPlayerBound
	}
	if _, ok := p.players[secondPlayer]; ok {
		return ErrPlayerBound
	}

	p.pairs[pairID] = &linkPair{
		pairID:        pairID,
		first:         firstPlayer,
		second:        secondPlayer,
		firstPresent:  true,
		secondPresent: true,
		frameSeqs:     make(map[int]struct{}),
		triggers:      make(map[int]triggerRecord),
	}
	p.players[firstPlayer] = pairID
	p.players[secondPlayer] = pairID
	return nil
}

// InjectFrame converts one frame of damage segments into personal and shared
// link energy.
func (p *LinkBurstPool) InjectFrame(pairID string, frame int, inputs []InjectInput) (InjectFrameReport, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	pair, ok := p.pairs[pairID]
	if !ok {
		return InjectFrameReport{}, ErrPairNotFound
	}
	report := reportForPair(pair, frame)
	if pair.hasFrame && frame < pair.lastFrame {
		return report, ErrFrameOrder
	}
	for _, input := range inputs {
		if input.PlayerID != pair.first && input.PlayerID != pair.second {
			return report, ErrPlayerNotInPair
		}
	}

	segments := append([]InjectInput(nil), inputs...)
	sort.SliceStable(segments, func(i, j int) bool {
		return segments[i].Seq < segments[j].Seq
	})

	if !pair.hasFrame || pair.lastFrame != frame {
		pair.hasTriggerBase = false
	}
	if !pair.hasTriggerBase {
		pair.triggerBaseFirst = pair.personalFirst
		pair.triggerBaseSecond = pair.personalSecond
		pair.triggerBaseShared = pair.shared
		pair.hasTriggerBase = true
	}

	p.advanceCooldown(pair, frame)
	pair.lastFrame = frame
	pair.hasFrame = true
	p.prepareInjectFrame(pair, frame)

	reports := make([]InjectReport, 0, len(segments))
	frameDropped := 0
	ignored := 0
	for _, input := range segments {
		if _, seen := pair.frameSeqs[input.Seq]; seen {
			ignored++
			reports = append(reports, InjectReport{
				Seq:      input.Seq,
				PlayerID: input.PlayerID,
				Personal: personalFor(pair, input.PlayerID),
				Shared:   pair.shared,
				Ignored:  true,
			})
			continue
		}
		pair.frameSeqs[input.Seq] = struct{}{}

		converted := convertDamage(input.Damage, p.cfg.EnergyPerDamage)
		singleAccepted, singleDropped := applyCap(converted, p.cfg.SingleInjectCap)
		frameRemaining := p.cfg.FrameInjectCap - pair.injectBudgetUsed
		if frameRemaining < 0 {
			frameRemaining = 0
		}
		frameAccepted, budgetDropped := applyCap(singleAccepted, frameRemaining)
		pair.injectBudgetUsed += int(frameAccepted)

		personal := personalFor(pair, input.PlayerID)
		personalRemaining := int64(0)
		if p.cfg.PersonalCap > 0 {
			personalRemaining = int64(p.cfg.PersonalCap) - int64(personal)
		}
		if personalRemaining < 0 {
			personalRemaining = 0
		}
		applied, personalDropped := applyCap(frameAccepted, int(personalRemaining))
		pair.shared += int(applied)
		if input.PlayerID == pair.first {
			pair.personalFirst += int(applied)
		} else {
			pair.personalSecond += int(applied)
		}

		dropped := singleDropped + budgetDropped + personalDropped
		pair.dropped += int(dropped)
		frameDropped = addIntSafe(frameDropped, int(dropped))
		reports = append(reports, InjectReport{
			Seq:      input.Seq,
			PlayerID: input.PlayerID,
			Energy:   int(applied),
			Dropped:  int(dropped),
			Personal: personalFor(pair, input.PlayerID),
			Shared:   pair.shared,
		})
	}

	return InjectFrameReport{
		Frame:          frame,
		Injects:        reports,
		PersonalFirst:  pair.personalFirst,
		PersonalSecond: pair.personalSecond,
		Shared:         pair.shared,
		Dropped:        frameDropped,
		Ignored:        ignored,
	}, nil
}

// Trigger requests one link burst with the given request identifier.
func (p *LinkBurstPool) Trigger(pairID string, frame int, requestID int) (TriggerResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	pair, ok := p.pairs[pairID]
	if !ok {
		return TriggerResult{}, ErrPairNotFound
	}
	if record, seen := pair.triggers[requestID]; seen {
		record.result.Applied = false
		return record.result, record.err
	}
	if pair.hasFrame && frame < pair.lastFrame {
		return triggerResultForPair(pair, requestID, false), ErrFrameOrder
	}

	if !pair.hasFrame || pair.lastFrame != frame {
		pair.hasTriggerBase = false
	}

	if !pair.hasTriggerBudgetFrame || pair.triggerBudgetFrame != frame {
		if p.cfg.MaxTriggersPerFrame <= 0 {
			return triggerResultForPair(pair, requestID, false), ErrFrameBudget
		}
	} else if pair.triggerRequests >= p.cfg.MaxTriggersPerFrame {
		return triggerResultForPair(pair, requestID, false), ErrFrameBudget
	}

	if !pair.hasTriggerBudgetFrame || pair.triggerBudgetFrame != frame {
		pair.triggerBudgetFrame = frame
		pair.hasTriggerBudgetFrame = true
		pair.triggerRequests = 0
	}
	pair.triggerRequests++
	pair.lastFrame = frame
	pair.hasFrame = true

	cooldown := p.effectiveCooldown(pair, frame)
	if cooldown > 0 {
		result := triggerResultForPair(pair, requestID, false)
		result.CooldownLeft = cooldown
		err := ErrCooldownActive
		pair.triggers[requestID] = triggerRecord{result: result, err: err}
		return result, err
	}
	firstBalance, secondBalance, sharedBalance := pair.personalFirst, pair.personalSecond, pair.shared
	if pair.hasTriggerBase {
		firstBalance = pair.triggerBaseFirst
		secondBalance = pair.triggerBaseSecond
		sharedBalance = pair.triggerBaseShared
	}
	standardReady := pair.firstPresent && pair.secondPresent &&
		firstBalance >= p.cfg.BurstCost &&
		secondBalance >= p.cfg.BurstCost
	sharedReady := p.sharedCanComplete(pair, firstBalance, secondBalance, sharedBalance)
	if !standardReady && !sharedReady {
		result := triggerResultForPair(pair, requestID, false)
		err := ErrLinkNotReady
		pair.triggers[requestID] = triggerRecord{result: result, err: err}
		return result, err
	}

	cost := p.cfg.BurstCost
	if cost < 0 {
		cost = 0
	}
	if standardReady {
		pair.personalFirst -= cost
		pair.personalSecond -= cost
		if pair.hasTriggerBase {
			pair.triggerBaseFirst -= cost
			pair.triggerBaseSecond -= cost
		}
	} else {
		pair.personalFirst = 0
		pair.personalSecond = 0
		if pair.hasTriggerBase {
			pair.triggerBaseFirst = 0
			pair.triggerBaseSecond = 0
		}
	}
	pair.cooldown = p.cfg.CooldownFrames
	if pair.cooldown < 0 {
		pair.cooldown = 0
	}
	pair.cooldownFrame = frame
	pair.hasCooldownFrame = true
	pair.bursts++

	result := triggerResultForPair(pair, requestID, true)
	pair.triggers[requestID] = triggerRecord{result: result}
	return result, nil
}

// LeavePartner marks one partner as away while keeping personal energy.
func (p *LinkBurstPool) LeavePartner(pairID, playerID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	pair, ok := p.pairs[pairID]
	if !ok {
		return ErrPairNotFound
	}
	switch playerID {
	case pair.first:
		pair.firstPresent = false
	case pair.second:
		pair.secondPresent = false
	default:
		return ErrPlayerNotInPair
	}
	return nil
}

// RejoinPartner brings one partner back into the pair.
func (p *LinkBurstPool) RejoinPartner(pairID, playerID string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	pair, ok := p.pairs[pairID]
	if !ok {
		return ErrPairNotFound
	}
	switch playerID {
	case pair.first:
		if pair.firstPresent {
			return ErrPartnerPresent
		}
		pair.firstPresent = true
	case pair.second:
		if pair.secondPresent {
			return ErrPartnerPresent
		}
		pair.secondPresent = true
	default:
		return ErrPlayerNotInPair
	}
	return nil
}

// AdvanceFrames advances the pair cooldown by the given number of frames.
func (p *LinkBurstPool) AdvanceFrames(pairID string, frames int) (LinkState, error) {
	if frames < 0 {
		return LinkState{}, ErrInvalidRequest
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	pair, ok := p.pairs[pairID]
	if !ok {
		return LinkState{}, ErrPairNotFound
	}
	if pair.cooldown > frames {
		pair.cooldown -= frames
	} else {
		pair.cooldown = 0
	}
	if pair.hasCooldownFrame {
		pair.cooldownFrame += frames
	}
	if frames > 0 {
		pair.hasInjectBudgetFrame = false
		pair.injectBudgetUsed = 0
		pair.frameSeqs = make(map[int]struct{})
		pair.hasTriggerBudgetFrame = false
		pair.triggerRequests = 0
		pair.hasTriggerBase = false
	}
	return p.stateForPair(pair), nil
}

// Query returns the current observable state of one pair.
func (p *LinkBurstPool) Query(pairID string) (LinkState, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()

	pair, ok := p.pairs[pairID]
	if !ok {
		return LinkState{}, false
	}
	return p.stateForPair(pair), true
}

// Stats reports pairs, successful bursts, shared energy and dropped energy.
func (p *LinkBurstPool) Stats() LinkStats {
	p.mu.Lock()
	defer p.mu.Unlock()

	stats := LinkStats{Pairs: len(p.pairs)}
	for _, pair := range p.pairs {
		stats.Bursts += pair.bursts
		stats.Shared = addIntSafe(stats.Shared, pair.shared)
		stats.Dropped = addIntSafe(stats.Dropped, pair.dropped)
	}
	return stats
}

const snapshotFormat = "gsb/link-burst-pool/v1"

type snapshotEnvelope struct {
	Format   string          `json:"format"`
	Version  int             `json:"version"`
	Payload  json.RawMessage `json:"payload"`
	Checksum string          `json:"checksum"`
}

type snapshotData struct {
	Config LinkConfig     `json:"config"`
	Pairs  []pairSnapshot `json:"pairs"`
}

type pairSnapshot struct {
	PairID string `json:"pair_id"`
	First  string `json:"first"`
	Second string `json:"second"`

	PersonalFirst  int  `json:"personal_first"`
	PersonalSecond int  `json:"personal_second"`
	Shared         int  `json:"shared"`
	Cooldown       int  `json:"cooldown"`
	FirstPresent   bool `json:"first_present"`
	SecondPresent  bool `json:"second_present"`

	LastFrame int  `json:"last_frame"`
	HasFrame  bool `json:"has_frame"`

	CooldownFrame    int  `json:"cooldown_frame"`
	HasCooldownFrame bool `json:"has_cooldown_frame"`

	InjectBudgetFrame    int   `json:"inject_budget_frame"`
	HasInjectBudgetFrame bool  `json:"has_inject_budget_frame"`
	InjectBudgetUsed     int   `json:"inject_budget_used"`
	FrameSeqs            []int `json:"frame_seqs"`

	TriggerBudgetFrame    int  `json:"trigger_budget_frame"`
	HasTriggerBudgetFrame bool `json:"has_trigger_budget_frame"`
	TriggerRequests       int  `json:"trigger_requests"`

	TriggerBaseFirst  int  `json:"trigger_base_first"`
	TriggerBaseSecond int  `json:"trigger_base_second"`
	TriggerBaseShared int  `json:"trigger_base_shared"`
	HasTriggerBase    bool `json:"has_trigger_base"`

	Triggers []triggerSnapshot `json:"triggers"`
	Bursts   int               `json:"bursts"`
	Dropped  int               `json:"dropped"`
}

type triggerSnapshot struct {
	RequestID int           `json:"request_id"`
	Result    TriggerResult `json:"result"`
	Error     string        `json:"error,omitempty"`
}

// Snapshot exports the full pool state.
func (p *LinkBurstPool) Snapshot() ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	data := snapshotData{Config: p.cfg}
	pairIDs := make([]string, 0, len(p.pairs))
	for pairID := range p.pairs {
		pairIDs = append(pairIDs, pairID)
	}
	sort.Strings(pairIDs)

	for _, pairID := range pairIDs {
		pair := p.pairs[pairID]
		seqs := make([]int, 0, len(pair.frameSeqs))
		for seq := range pair.frameSeqs {
			seqs = append(seqs, seq)
		}
		sort.Ints(seqs)

		requestIDs := make([]int, 0, len(pair.triggers))
		for requestID := range pair.triggers {
			requestIDs = append(requestIDs, requestID)
		}
		sort.Ints(requestIDs)
		triggers := make([]triggerSnapshot, 0, len(requestIDs))
		for _, requestID := range requestIDs {
			record := pair.triggers[requestID]
			triggers = append(triggers, triggerSnapshot{
				RequestID: requestID,
				Result:    record.result,
				Error:     snapshotErrorCode(record.err),
			})
		}

		data.Pairs = append(data.Pairs, pairSnapshot{
			PairID:                pair.pairID,
			First:                 pair.first,
			Second:                pair.second,
			PersonalFirst:         pair.personalFirst,
			PersonalSecond:        pair.personalSecond,
			Shared:                pair.shared,
			Cooldown:              pair.cooldown,
			FirstPresent:          pair.firstPresent,
			SecondPresent:         pair.secondPresent,
			LastFrame:             pair.lastFrame,
			HasFrame:              pair.hasFrame,
			CooldownFrame:         pair.cooldownFrame,
			HasCooldownFrame:      pair.hasCooldownFrame,
			InjectBudgetFrame:     pair.injectBudgetFrame,
			HasInjectBudgetFrame:  pair.hasInjectBudgetFrame,
			InjectBudgetUsed:      pair.injectBudgetUsed,
			FrameSeqs:             seqs,
			TriggerBudgetFrame:    pair.triggerBudgetFrame,
			HasTriggerBudgetFrame: pair.hasTriggerBudgetFrame,
			TriggerRequests:       pair.triggerRequests,
			TriggerBaseFirst:      pair.triggerBaseFirst,
			TriggerBaseSecond:     pair.triggerBaseSecond,
			TriggerBaseShared:     pair.triggerBaseShared,
			HasTriggerBase:        pair.hasTriggerBase,
			Triggers:              triggers,
			Bursts:                pair.bursts,
			Dropped:               pair.dropped,
		})
	}

	payload, err := json.Marshal(data)
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(payload)
	envelope, err := json.Marshal(snapshotEnvelope{
		Format:   snapshotFormat,
		Version:  1,
		Payload:  payload,
		Checksum: hex.EncodeToString(sum[:]),
	})
	if err != nil {
		return nil, err
	}
	return envelope, nil
}

// Restore replaces the whole pool state from a snapshot.
func (p *LinkBurstPool) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil ||
		envelope.Format != snapshotFormat ||
		envelope.Version != 1 ||
		len(envelope.Payload) == 0 {
		return ErrBadSnapshot
	}
	sum := sha256.Sum256(envelope.Payload)
	if envelope.Checksum != hex.EncodeToString(sum[:]) {
		return ErrBadSnapshot
	}

	var dataState snapshotData
	if err := json.Unmarshal(envelope.Payload, &dataState); err != nil {
		return ErrBadSnapshot
	}

	pairs := make(map[string]*linkPair, len(dataState.Pairs))
	players := make(map[string]string, len(dataState.Pairs)*2)
	for _, source := range dataState.Pairs {
		if strings.TrimSpace(source.PairID) == "" ||
			strings.TrimSpace(source.First) == "" ||
			strings.TrimSpace(source.Second) == "" ||
			source.First == source.Second {
			return ErrBadSnapshot
		}
		if _, exists := pairs[source.PairID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := players[source.First]; exists {
			return ErrBadSnapshot
		}
		if _, exists := players[source.Second]; exists {
			return ErrBadSnapshot
		}
		if source.PersonalFirst < 0 || source.PersonalSecond < 0 ||
			source.Shared < 0 || source.Cooldown < 0 ||
			source.InjectBudgetUsed < 0 || source.TriggerRequests < 0 ||
			source.Bursts < 0 || source.Dropped < 0 {
			return ErrBadSnapshot
		}

		frameSeqs := make(map[int]struct{}, len(source.FrameSeqs))
		for _, seq := range source.FrameSeqs {
			frameSeqs[seq] = struct{}{}
		}
		triggers := make(map[int]triggerRecord, len(source.Triggers))
		for _, sourceTrigger := range source.Triggers {
			if _, exists := triggers[sourceTrigger.RequestID]; exists {
				return ErrBadSnapshot
			}
			err, ok := snapshotError(sourceTrigger.Error)
			if !ok {
				return ErrBadSnapshot
			}
			triggers[sourceTrigger.RequestID] = triggerRecord{
				result: sourceTrigger.Result,
				err:    err,
			}
		}

		pair := &linkPair{
			pairID:                source.PairID,
			first:                 source.First,
			second:                source.Second,
			personalFirst:         source.PersonalFirst,
			personalSecond:        source.PersonalSecond,
			shared:                source.Shared,
			cooldown:              source.Cooldown,
			firstPresent:          source.FirstPresent,
			secondPresent:         source.SecondPresent,
			lastFrame:             source.LastFrame,
			hasFrame:              source.HasFrame,
			cooldownFrame:         source.CooldownFrame,
			hasCooldownFrame:      source.HasCooldownFrame,
			injectBudgetFrame:     source.InjectBudgetFrame,
			hasInjectBudgetFrame:  source.HasInjectBudgetFrame,
			injectBudgetUsed:      source.InjectBudgetUsed,
			frameSeqs:             frameSeqs,
			triggerBudgetFrame:    source.TriggerBudgetFrame,
			hasTriggerBudgetFrame: source.HasTriggerBudgetFrame,
			triggerRequests:       source.TriggerRequests,
			triggerBaseFirst:      source.TriggerBaseFirst,
			triggerBaseSecond:     source.TriggerBaseSecond,
			triggerBaseShared:     source.TriggerBaseShared,
			hasTriggerBase:        source.HasTriggerBase,
			triggers:              triggers,
			bursts:                source.Bursts,
			dropped:               source.Dropped,
		}
		pairs[pair.pairID] = pair
		players[pair.first] = pair.pairID
		players[pair.second] = pair.pairID
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	p.cfg = dataState.Config
	p.pairs = pairs
	p.players = players
	return nil
}

func (p *LinkBurstPool) advanceCooldown(pair *linkPair, frame int) {
	if !pair.hasCooldownFrame {
		pair.cooldownFrame = frame
		pair.hasCooldownFrame = true
		return
	}
	if frame <= pair.cooldownFrame {
		return
	}
	delta := frame - pair.cooldownFrame
	if pair.cooldown > delta {
		pair.cooldown -= delta
	} else {
		pair.cooldown = 0
	}
	pair.cooldownFrame = frame
}

func (p *LinkBurstPool) effectiveCooldown(pair *linkPair, frame int) int {
	cooldown := pair.cooldown
	if cooldown < 0 {
		cooldown = 0
	}
	if pair.hasCooldownFrame && frame > pair.cooldownFrame {
		delta := frame - pair.cooldownFrame
		if cooldown <= delta {
			cooldown = 0
		} else {
			cooldown -= delta
		}
	}
	return cooldown
}

func (p *LinkBurstPool) prepareInjectFrame(pair *linkPair, frame int) {
	if pair.hasInjectBudgetFrame && pair.injectBudgetFrame == frame {
		return
	}
	pair.injectBudgetFrame = frame
	pair.hasInjectBudgetFrame = true
	pair.injectBudgetUsed = 0
	pair.frameSeqs = make(map[int]struct{})
}

func (p *LinkBurstPool) stateForPair(pair *linkPair) LinkState {
	cost := p.cfg.BurstCost
	if cost < 0 {
		cost = 0
	}
	cooldown := pair.cooldown
	if cooldown < 0 {
		cooldown = 0
	}
	firstBalance, secondBalance, sharedBalance := pair.personalFirst, pair.personalSecond, pair.shared
	if pair.hasTriggerBase {
		firstBalance = pair.triggerBaseFirst
		secondBalance = pair.triggerBaseSecond
		sharedBalance = pair.triggerBaseShared
	}
	return LinkState{
		PairID:         pair.pairID,
		First:          pair.first,
		Second:         pair.second,
		PersonalFirst:  pair.personalFirst,
		PersonalSecond: pair.personalSecond,
		Shared:         pair.shared,
		CooldownLeft:   cooldown,
		FirstPresent:   pair.firstPresent,
		SecondPresent:  pair.secondPresent,
		CanTrigger: cooldown == 0 &&
			((pair.firstPresent && pair.secondPresent &&
				firstBalance >= cost &&
				secondBalance >= cost) ||
				p.sharedCanComplete(pair, firstBalance, secondBalance, sharedBalance)),
	}
}

func (p *LinkBurstPool) sharedCanComplete(pair *linkPair, firstBalance, secondBalance, sharedBalance int) bool {
	cost := p.cfg.BurstCost
	if cost <= 0 || pair.bursts == 0 || !pair.firstPresent || !pair.secondPresent {
		return false
	}
	if firstBalance <= 0 || secondBalance <= 0 {
		return false
	}
	if firstBalance != secondBalance {
		return false
	}
	if firstBalance >= cost && secondBalance >= cost {
		return false
	}
	firstDeficit := cost - firstBalance
	secondDeficit := cost - secondBalance
	if firstDeficit < 0 {
		firstDeficit = 0
	}
	if secondDeficit < 0 {
		secondDeficit = 0
	}
	return sharedBalance >= firstDeficit+secondDeficit
}

func reportForPair(pair *linkPair, frame int) InjectFrameReport {
	return InjectFrameReport{
		Frame:          frame,
		PersonalFirst:  pair.personalFirst,
		PersonalSecond: pair.personalSecond,
		Shared:         pair.shared,
	}
}

func triggerResultForPair(pair *linkPair, requestID int, applied bool) TriggerResult {
	cooldown := pair.cooldown
	if cooldown < 0 {
		cooldown = 0
	}
	return TriggerResult{
		PairID:         pair.pairID,
		RequestID:      requestID,
		Applied:        applied,
		PersonalFirst:  pair.personalFirst,
		PersonalSecond: pair.personalSecond,
		CooldownLeft:   cooldown,
		Bursts:         pair.bursts,
	}
}

func personalFor(pair *linkPair, playerID string) int {
	if playerID == pair.first {
		return pair.personalFirst
	}
	return pair.personalSecond
}

func convertDamage(damage, rate int) int64 {
	if damage <= 0 || rate <= 0 {
		return 0
	}
	if int64(damage) > math.MaxInt64/int64(rate) {
		return math.MaxInt64
	}
	return int64(damage) * int64(rate)
}

func applyCap(value int64, cap int) (int64, int64) {
	if cap < 0 {
		cap = 0
	}
	limit := int64(cap)
	if value <= limit {
		return value, 0
	}
	return limit, value - limit
}

func addIntSafe(a, b int) int {
	if b > 0 && a > math.MaxInt-b {
		return math.MaxInt
	}
	if b < 0 && a < math.MinInt-b {
		return math.MinInt
	}
	return a + b
}

func snapshotErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrInvalidRequest):
		return "invalid_request"
	case errors.Is(err, ErrPairExists):
		return "pair_exists"
	case errors.Is(err, ErrPairNotFound):
		return "pair_not_found"
	case errors.Is(err, ErrPlayerBound):
		return "player_bound"
	case errors.Is(err, ErrPlayerNotInPair):
		return "player_not_in_pair"
	case errors.Is(err, ErrPartnerPresent):
		return "partner_present"
	case errors.Is(err, ErrLinkNotReady):
		return "link_not_ready"
	case errors.Is(err, ErrCooldownActive):
		return "cooldown_active"
	case errors.Is(err, ErrFrameOrder):
		return "frame_order"
	case errors.Is(err, ErrFrameBudget):
		return "frame_budget"
	case errors.Is(err, ErrBadSnapshot):
		return "bad_snapshot"
	default:
		return "unknown"
	}
}

func snapshotError(code string) (error, bool) {
	switch code {
	case "":
		return nil, true
	case "invalid_request":
		return ErrInvalidRequest, true
	case "pair_exists":
		return ErrPairExists, true
	case "pair_not_found":
		return ErrPairNotFound, true
	case "player_bound":
		return ErrPlayerBound, true
	case "player_not_in_pair":
		return ErrPlayerNotInPair, true
	case "partner_present":
		return ErrPartnerPresent, true
	case "link_not_ready":
		return ErrLinkNotReady, true
	case "cooldown_active":
		return ErrCooldownActive, true
	case "frame_order":
		return ErrFrameOrder, true
	case "frame_budget":
		return ErrFrameBudget, true
	case "bad_snapshot":
		return ErrBadSnapshot, true
	case "unknown":
		return nil, false
	default:
		return nil, false
	}
}
