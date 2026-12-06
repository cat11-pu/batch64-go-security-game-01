package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported while registering instances, underwriting policies and
// settling loss events.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrInstanceExists     = errors.New("gear instance already registered")
	ErrInstanceNotFound   = errors.New("gear instance not found")
	ErrInstanceRetired    = errors.New("gear instance no longer insurable")
	ErrAlreadyInsured     = errors.New("gear instance already insured")
	ErrPolicyExists       = errors.New("policy already exists")
	ErrPolicyNotFound     = errors.New("policy not found")
	ErrPolicyClosed       = errors.New("policy already closed")
	ErrOutOfCoverage      = errors.New("loss outside coverage")
	ErrInsufficientBudget = errors.New("insufficient budget")
	ErrInsuredLimit       = errors.New("insured amount over limit")
	ErrCoverageLimit      = errors.New("coverage frames over limit")
	ErrPolicyLimit        = errors.New("active policy limit reached")
)

// Policy status values.
const (
	PolicyActive  = "active"
	PolicyClaimed = "claimed"
	PolicyVoided  = "voided"
)

// GearInstance is one insured gear instance and its current damage.
type GearInstance struct {
	InstanceID    string
	ModelID       string
	OwnerID       string
	DamagePercent int
}

// PolicyRequest is one underwriting request bound to a gear instance.
type PolicyRequest struct {
	PolicyID       string
	InstanceID     string
	Insured        int
	Premium        int
	CoverageFrames int
	StartFrame     int
}

// Policy is one insurance policy and its settlement record.
type Policy struct {
	PolicyID   string
	InstanceID string
	OwnerID    string
	Insured    int
	Premium    int
	StartFrame int
	EndFrame   int
	Status     string
	Payout     int
	LossID     string
}

// InsuranceConfig carries the insured amount, coverage and per-player policy
// bounds. A zero limit means the bound is not enforced.
type InsuranceConfig struct {
	MaxInsured           int
	MaxCoverageFrames    int
	MaxPoliciesPerPlayer int
}

// InsuranceStats reports the book occupancy.
type InsuranceStats struct {
	Instances   int
	Active      int
	Claimed     int
	Voided      int
	Payouts     int
	PremiumHeld int
}

// GearInsuranceBook owns gear instances, policies and loss records.
type GearInsuranceBook struct {
	cfg            InsuranceConfig
	instances      map[string]GearInstance
	policies       map[string]*policyState
	losses         map[string]Policy
	balances       map[string]int
	heldByPlayer   map[string]int
	activeByPlayer map[string]int
	retired        map[string]bool
	activePolicy   map[string]string
	claimed        int
	voided         int
	payouts        int
	premiumHeld    int
	mu             sync.Mutex
}

type policyState struct {
	policy Policy
	held   bool
}

// NewGearInsuranceBook builds an empty book with the given limits.
func NewGearInsuranceBook(cfg InsuranceConfig) *GearInsuranceBook {
	return &GearInsuranceBook{
		cfg:            cfg,
		instances:      make(map[string]GearInstance),
		policies:       make(map[string]*policyState),
		losses:         make(map[string]Policy),
		balances:       make(map[string]int),
		heldByPlayer:   make(map[string]int),
		activeByPlayer: make(map[string]int),
		retired:        make(map[string]bool),
		activePolicy:   make(map[string]string),
	}
}

// Config returns the limits the book was built with.
func (b *GearInsuranceBook) Config() InsuranceConfig {
	return b.cfg
}

// RegisterInstance registers one gear instance.
func (b *GearInsuranceBook) RegisterInstance(inst GearInstance) error {
	if inst.InstanceID == "" || inst.ModelID == "" || inst.OwnerID == "" ||
		inst.DamagePercent < 0 || inst.DamagePercent > 100 {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.instances[inst.InstanceID]; ok {
		return ErrInstanceExists
	}
	b.instances[inst.InstanceID] = inst
	return nil
}

// Instance returns one registered gear instance.
func (b *GearInsuranceBook) Instance(instanceID string) (GearInstance, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	inst, ok := b.instances[instanceID]
	return inst, ok
}

// Credit adds budget to one player.
func (b *GearInsuranceBook) Credit(playerID string, amount int) error {
	if playerID == "" || amount <= 0 {
		return ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.balances[playerID] += amount
	return nil
}

// Balance returns the free budget of one player.
func (b *GearInsuranceBook) Balance(playerID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.balances[playerID]
}

// Outstanding returns the premiums locked by active policies of one player.
func (b *GearInsuranceBook) Outstanding(playerID string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.heldByPlayer[playerID]
}

// Insure binds one policy to an instance and locks the premium.
func (b *GearInsuranceBook) Insure(req PolicyRequest) (Policy, error) {
	if req.PolicyID == "" || req.InstanceID == "" ||
		req.Insured <= 0 || req.Premium <= 0 || req.CoverageFrames <= 0 ||
		req.StartFrame < 0 {
		return Policy{}, ErrInvalidRequest
	}
	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.policies[req.PolicyID]; ok {
		return Policy{}, ErrPolicyExists
	}
	inst, ok := b.instances[req.InstanceID]
	if !ok {
		return Policy{}, ErrInstanceNotFound
	}
	if b.retired[req.InstanceID] {
		return Policy{}, ErrInstanceRetired
	}
	if b.cfg.MaxInsured > 0 && req.Insured > b.cfg.MaxInsured {
		return Policy{}, ErrInsuredLimit
	}
	if b.cfg.MaxCoverageFrames > 0 && req.CoverageFrames > b.cfg.MaxCoverageFrames {
		return Policy{}, ErrCoverageLimit
	}
	if _, ok := b.activePolicy[req.InstanceID]; ok {
		return Policy{}, ErrAlreadyInsured
	}
	if b.cfg.MaxPoliciesPerPlayer > 0 &&
		b.activeByPlayer[inst.OwnerID] >= b.cfg.MaxPoliciesPerPlayer {
		return Policy{}, ErrPolicyLimit
	}
	if b.balances[inst.OwnerID] < req.Premium {
		return Policy{}, ErrInsufficientBudget
	}

	policy := Policy{
		PolicyID:   req.PolicyID,
		InstanceID: req.InstanceID,
		OwnerID:    inst.OwnerID,
		Insured:    req.Insured,
		Premium:    req.Premium,
		StartFrame: req.StartFrame,
		EndFrame:   req.StartFrame + req.CoverageFrames,
		Status:     PolicyActive,
	}
	b.policies[req.PolicyID] = &policyState{policy: policy, held: true}
	b.activePolicy[req.InstanceID] = req.PolicyID
	b.balances[inst.OwnerID] -= req.Premium
	b.heldByPlayer[inst.OwnerID] += req.Premium
	b.activeByPlayer[inst.OwnerID]++
	b.premiumHeld += req.Premium
	return policy, nil
}

// ReportLoss settles one loss event of one policy.
func (b *GearInsuranceBook) ReportLoss(policyID, lossID string, atFrame int, damagePercent int) (Policy, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	ps, ok := b.policies[policyID]
	if !ok {
		return Policy{}, ErrPolicyNotFound
	}
	if ps.policy.Status != PolicyActive {
		if lossID != "" && ps.policy.LossID == lossID {
			return ps.policy, nil
		}
		return Policy{}, ErrPolicyClosed
	}
	if lossID == "" || damagePercent < 0 || damagePercent > 100 {
		return Policy{}, ErrInvalidRequest
	}
	if atFrame < ps.policy.StartFrame || atFrame > ps.policy.EndFrame {
		return Policy{}, ErrOutOfCoverage
	}

	payout := ps.policy.Insured * (100 - damagePercent) / 100
	owner := ps.policy.OwnerID

	if ps.held {
		ps.held = false
		b.heldByPlayer[owner] -= ps.policy.Premium
		b.premiumHeld -= ps.policy.Premium
	}
	b.activeByPlayer[owner]--
	delete(b.activePolicy, ps.policy.InstanceID)
	b.retired[ps.policy.InstanceID] = true
	b.balances[owner] += payout
	ps.policy.Status = PolicyClaimed
	ps.policy.Payout = payout
	ps.policy.LossID = lossID
	b.claimed++
	b.payouts++
	b.losses[lossID] = ps.policy
	return ps.policy, nil
}

// Expire voids every active policy whose coverage ended before atFrame.
func (b *GearInsuranceBook) Expire(atFrame int) []Policy {
	b.mu.Lock()
	defer b.mu.Unlock()

	var due []*policyState
	for _, ps := range b.policies {
		if ps.policy.Status == PolicyActive && ps.policy.EndFrame < atFrame {
			due = append(due, ps)
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if due[i].policy.EndFrame != due[j].policy.EndFrame {
			return due[i].policy.EndFrame < due[j].policy.EndFrame
		}
		return due[i].policy.PolicyID < due[j].policy.PolicyID
	})

	voided := make([]Policy, 0, len(due))
	for _, ps := range due {
		owner := ps.policy.OwnerID
		if ps.held {
			ps.held = false
			b.heldByPlayer[owner] -= ps.policy.Premium
			b.premiumHeld -= ps.policy.Premium
		}
		b.activeByPlayer[owner]--
		delete(b.activePolicy, ps.policy.InstanceID)
		ps.policy.Status = PolicyVoided
		b.voided++
		voided = append(voided, ps.policy)
	}
	return voided
}

// LookupPolicy returns one policy by identifier.
func (b *GearInsuranceBook) LookupPolicy(policyID string) (Policy, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	ps, ok := b.policies[policyID]
	if !ok {
		return Policy{}, false
	}
	return ps.policy, true
}

// ActivePolicy returns the active policy of one instance.
func (b *GearInsuranceBook) ActivePolicy(instanceID string) (Policy, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	policyID, ok := b.activePolicy[instanceID]
	if !ok {
		return Policy{}, false
	}
	return b.policies[policyID].policy, true
}

// Insurable reports whether one instance may be insured.
func (b *GearInsuranceBook) Insurable(instanceID string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.instances[instanceID]; !ok {
		return false
	}
	if b.retired[instanceID] {
		return false
	}
	_, hasActive := b.activePolicy[instanceID]
	return !hasActive
}

// Stats reports instance, policy, payout and premium-held counts.
func (b *GearInsuranceBook) Stats() InsuranceStats {
	b.mu.Lock()
	defer b.mu.Unlock()
	active := 0
	for _, ps := range b.policies {
		if ps.policy.Status == PolicyActive {
			active++
		}
	}
	return InsuranceStats{
		Instances:   len(b.instances),
		Active:      active,
		Claimed:     b.claimed,
		Voided:      b.voided,
		Payouts:     b.payouts,
		PremiumHeld: b.premiumHeld,
	}
}
