package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
// bounds.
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
	cfg          InsuranceConfig
	instances    map[string]GearInstance
	policies     map[string]*policyState
	losses       map[string]Policy
	balances     map[string]int
	retired      map[string]bool
	activePolicy map[string]string
	claimed      int
	voided       int
	payouts      int
	premiumHeld  int
	mu           sync.Mutex
}

type policyState struct {
	policy Policy
	held   bool
}

// NewGearInsuranceBook builds an empty book with the given limits.
func NewGearInsuranceBook(cfg InsuranceConfig) *GearInsuranceBook {
	return &GearInsuranceBook{
		cfg:          cfg,
		instances:    make(map[string]GearInstance),
		policies:     make(map[string]*policyState),
		losses:       make(map[string]Policy),
		balances:     make(map[string]int),
		retired:      make(map[string]bool),
		activePolicy: make(map[string]string),
	}
}

// Config returns the limits the book was built with.
func (b *GearInsuranceBook) Config() InsuranceConfig {
	return b.cfg
}

// RegisterInstance registers one gear instance.
func (b *GearInsuranceBook) RegisterInstance(inst GearInstance) error {
	return errNotImplemented
}

// Instance returns one registered gear instance.
func (b *GearInsuranceBook) Instance(instanceID string) (GearInstance, bool) {
	return GearInstance{}, false
}

// Credit adds budget to one player.
func (b *GearInsuranceBook) Credit(playerID string, amount int) error {
	return errNotImplemented
}

// Balance returns the free budget of one player.
func (b *GearInsuranceBook) Balance(playerID string) int {
	return 0
}

// Outstanding returns the premiums locked by active policies of one player.
func (b *GearInsuranceBook) Outstanding(playerID string) int {
	return 0
}

// Insure binds one policy to an instance and locks the premium.
func (b *GearInsuranceBook) Insure(req PolicyRequest) (Policy, error) {
	return Policy{}, errNotImplemented
}

// ReportLoss settles one loss event of one policy.
func (b *GearInsuranceBook) ReportLoss(policyID, lossID string, atFrame int, damagePercent int) (Policy, error) {
	return Policy{}, errNotImplemented
}

// Expire voids every active policy whose coverage ended before atFrame.
func (b *GearInsuranceBook) Expire(atFrame int) []Policy {
	return nil
}

// LookupPolicy returns one policy by identifier.
func (b *GearInsuranceBook) LookupPolicy(policyID string) (Policy, bool) {
	return Policy{}, false
}

// ActivePolicy returns the active policy of one instance.
func (b *GearInsuranceBook) ActivePolicy(instanceID string) (Policy, bool) {
	return Policy{}, false
}

// Insurable reports whether one instance may be insured.
func (b *GearInsuranceBook) Insurable(instanceID string) bool {
	return false
}

// Stats reports instance, policy, payout and premium-held counts.
func (b *GearInsuranceBook) Stats() InsuranceStats {
	return InsuranceStats{}
}
