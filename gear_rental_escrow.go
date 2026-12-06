package task

import (
	"errors"
	"sort"
	"sync"
)

// Errors reported while registering gear, renting it out and settling a lease.
var (
	ErrInvalidRequest     = errors.New("invalid request")
	ErrGearExists         = errors.New("gear already registered")
	ErrGearNotFound       = errors.New("gear not found")
	ErrGearRented         = errors.New("gear already leased")
	ErrLeaseNotFound      = errors.New("lease not found")
	ErrNoActiveLease      = errors.New("gear has no active lease")
	ErrInsufficientBudget = errors.New("insufficient budget")
	ErrDepositLimit       = errors.New("deposit over limit")
	ErrDurationLimit      = errors.New("lease duration over limit")
)

// Lease status values.
const (
	LeaseActive    = "active"
	LeaseReturned  = "returned"
	LeaseExpired   = "expired"
	LeaseBoughtOut = "bought_out"
)

// Gear is one rentable item with its buyout value.
type Gear struct {
	ID    string
	Value int
}

// LeaseRequest is one rent request. Request identifiers make the request
// idempotent.
type LeaseRequest struct {
	RequestID      string
	GearID         string
	RenterID       string
	Deposit        int
	DurationFrames int
	StartFrame     int
}

// Lease is one rental contract and its settlement record.
type Lease struct {
	RequestID     string
	GearID        string
	RenterID      string
	Deposit       int
	Fee           int
	Refund        int
	StartFrame    int
	DueFrame      int
	DamagePercent int
	Status        string
}

// RentalConfig carries the deposit, duration, fee and buyout bounds.
type RentalConfig struct {
	MaxDeposit        int
	MaxDurationFrames int
	MaxFeePercent     int
	BuyoutThreshold   int
}

// RentalStats reports the escrow occupancy.
type RentalStats struct {
	Gears      int
	Active     int
	Settled    int
	BoughtOut  int
	Rejections int
}

// GearRentalEscrow owns gear, renter budgets, deposits and leases.
type GearRentalEscrow struct {
	cfg      RentalConfig
	gears    map[string]*gearState
	leases   map[string]*leaseState
	balances map[string]int
	settled  int
	bought   int
	rejected int
	mu       sync.Mutex
}

type gearState struct {
	gear          Gear
	heldBy        string
	tradable      bool
	activeRequest string
	retired       bool
}

type leaseState struct {
	lease Lease
}

// NewGearRentalEscrow builds an empty escrow with the given limits.
func NewGearRentalEscrow(cfg RentalConfig) *GearRentalEscrow {
	return &GearRentalEscrow{
		cfg:      cfg,
		gears:    make(map[string]*gearState),
		leases:   make(map[string]*leaseState),
		balances: make(map[string]int),
	}
}

// Config returns the limits the escrow was built with.
func (e *GearRentalEscrow) Config() RentalConfig {
	return e.cfg
}

// RegisterGear registers one rentable gear.
func (e *GearRentalEscrow) RegisterGear(gear Gear) error {
	if gear.ID == "" || gear.Value <= 0 {
		return ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	if _, ok := e.gears[gear.ID]; ok {
		return ErrGearExists
	}
	e.gears[gear.ID] = &gearState{gear: gear, tradable: true}
	return nil
}

// Gear returns one registered gear.
func (e *GearRentalEscrow) Gear(gearID string) (Gear, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	state, ok := e.gears[gearID]
	if !ok {
		return Gear{}, false
	}
	return state.gear, true
}

// Credit adds budget to one player.
func (e *GearRentalEscrow) Credit(playerID string, amount int) error {
	if playerID == "" || amount <= 0 {
		return ErrInvalidRequest
	}

	e.mu.Lock()
	defer e.mu.Unlock()

	e.balances[playerID] += amount
	return nil
}

// Balance returns the free budget of one player.
func (e *GearRentalEscrow) Balance(playerID string) int {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.balances[playerID]
}

// Outstanding returns the locked deposit budget of one player.
func (e *GearRentalEscrow) Outstanding(playerID string) int {
	e.mu.Lock()
	defer e.mu.Unlock()

	total := 0
	for _, state := range e.leases {
		lease := state.lease
		if lease.Status == LeaseActive && lease.RenterID == playerID {
			total += lease.Deposit
		}
	}
	return total
}

// Rent locks the deposit, writes the due frame and transfers the gear to the
// renter.
func (e *GearRentalEscrow) Rent(req LeaseRequest) (Lease, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	return e.rentLocked(req)
}

// RentBatch settles several requests in ascending request identifier order and
// returns results aligned with the input order.
func (e *GearRentalEscrow) RentBatch(reqs []LeaseRequest) ([]Lease, []error) {
	leases := make([]Lease, len(reqs))
	errs := make([]error, len(reqs))
	if len(reqs) == 0 {
		return leases, errs
	}

	order := make([]int, len(reqs))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool {
		return reqs[order[i]].RequestID < reqs[order[j]].RequestID
	})

	e.mu.Lock()
	defer e.mu.Unlock()

	for _, index := range order {
		leases[index], errs[index] = e.rentLocked(reqs[index])
	}
	return leases, errs
}

// Return settles one lease with the measured damage at the given frame.
func (e *GearRentalEscrow) Return(requestID string, damagePercent int, atFrame int) (Lease, error) {
	e.mu.Lock()
	defer e.mu.Unlock()

	state, ok := e.leases[requestID]
	if !ok {
		return Lease{}, ErrLeaseNotFound
	}
	if state.lease.Status != LeaseActive {
		return state.lease, nil
	}
	if damagePercent < 0 || damagePercent > 100 {
		return Lease{}, ErrInvalidRequest
	}

	return e.settleLocked(state, damagePercent, atFrame)
}

// Expire settles every active lease whose due frame is not after atFrame.
func (e *GearRentalEscrow) Expire(atFrame int) []Lease {
	e.mu.Lock()
	defer e.mu.Unlock()

	due := make([]*leaseState, 0)
	for _, state := range e.leases {
		if state.lease.Status == LeaseActive && state.lease.DueFrame <= atFrame {
			due = append(due, state)
		}
	}
	sort.SliceStable(due, func(i, j int) bool {
		if due[i].lease.DueFrame != due[j].lease.DueFrame {
			return due[i].lease.DueFrame < due[j].lease.DueFrame
		}
		return due[i].lease.RequestID < due[j].lease.RequestID
	})

	settled := make([]Lease, 0, len(due))
	for _, state := range due {
		if state.lease.Status != LeaseActive {
			continue
		}
		lease, err := e.settleLocked(state, state.lease.DamagePercent, atFrame)
		if err == nil {
			settled = append(settled, lease)
		}
	}
	return settled
}

// AddDamage accumulates damage on the active lease of one gear.
func (e *GearRentalEscrow) AddDamage(gearID string, damagePercent int) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	gear, ok := e.gears[gearID]
	if !ok {
		return ErrGearNotFound
	}
	if gear.activeRequest == "" {
		return ErrNoActiveLease
	}
	if damagePercent < 0 || damagePercent > 100 {
		return ErrInvalidRequest
	}

	state, ok := e.leases[gear.activeRequest]
	if !ok || state.lease.Status != LeaseActive {
		return ErrNoActiveLease
	}
	state.lease.DamagePercent += damagePercent
	if state.lease.DamagePercent > 100 {
		state.lease.DamagePercent = 100
	}
	return nil
}

// Lookup returns one lease by request identifier.
func (e *GearRentalEscrow) Lookup(requestID string) (Lease, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	state, ok := e.leases[requestID]
	if !ok {
		return Lease{}, false
	}
	return state.lease, true
}

// ActiveLease returns the active lease of one gear.
func (e *GearRentalEscrow) ActiveLease(gearID string) (Lease, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	gear, ok := e.gears[gearID]
	if !ok || gear.activeRequest == "" {
		return Lease{}, false
	}
	state, ok := e.leases[gear.activeRequest]
	if !ok || state.lease.Status != LeaseActive {
		return Lease{}, false
	}
	return state.lease, true
}

// HeldBy returns the player the gear is currently assigned to.
func (e *GearRentalEscrow) HeldBy(gearID string) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()

	gear, ok := e.gears[gearID]
	if !ok || gear.heldBy == "" {
		return "", false
	}
	return gear.heldBy, true
}

// Tradable reports whether one gear may be traded.
func (e *GearRentalEscrow) Tradable(gearID string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()

	gear, ok := e.gears[gearID]
	return ok && gear.tradable
}

// Stats reports gear, active lease, settled, buyout and rejection counts.
func (e *GearRentalEscrow) Stats() RentalStats {
	e.mu.Lock()
	defer e.mu.Unlock()

	active := 0
	for _, state := range e.leases {
		if state.lease.Status == LeaseActive {
			active++
		}
	}
	return RentalStats{
		Gears:      len(e.gears),
		Active:     active,
		Settled:    e.settled,
		BoughtOut:  e.bought,
		Rejections: e.rejected,
	}
}

func (e *GearRentalEscrow) rentLocked(req LeaseRequest) (Lease, error) {
	if state, ok := e.leases[req.RequestID]; ok {
		return state.lease, nil
	}
	if req.RequestID == "" || req.GearID == "" || req.RenterID == "" ||
		req.Deposit <= 0 || req.DurationFrames <= 0 || req.StartFrame < 0 {
		e.rejected++
		return Lease{}, ErrInvalidRequest
	}
	if req.Deposit > e.cfg.MaxDeposit {
		e.rejected++
		return Lease{}, ErrDepositLimit
	}
	if req.DurationFrames > e.cfg.MaxDurationFrames {
		e.rejected++
		return Lease{}, ErrDurationLimit
	}

	gear, ok := e.gears[req.GearID]
	if !ok {
		e.rejected++
		return Lease{}, ErrGearNotFound
	}
	if gear.retired || gear.activeRequest != "" {
		e.rejected++
		return Lease{}, ErrGearRented
	}
	if req.DurationFrames > maxInt()-req.StartFrame {
		e.rejected++
		return Lease{}, ErrInvalidRequest
	}
	if e.balances[req.RenterID] < req.Deposit {
		e.rejected++
		return Lease{}, ErrInsufficientBudget
	}

	dueFrame := req.StartFrame + req.DurationFrames
	e.balances[req.RenterID] -= req.Deposit
	gear.heldBy = req.RenterID
	gear.tradable = false
	gear.activeRequest = req.RequestID

	state := &leaseState{lease: Lease{
		RequestID:  req.RequestID,
		GearID:     req.GearID,
		RenterID:   req.RenterID,
		Deposit:    req.Deposit,
		StartFrame: req.StartFrame,
		DueFrame:   dueFrame,
		Status:     LeaseActive,
	}}
	e.leases[req.RequestID] = state
	return state.lease, nil
}

func (e *GearRentalEscrow) settleLocked(state *leaseState, damagePercent, atFrame int) (Lease, error) {
	if state.lease.Status != LeaseActive {
		return state.lease, nil
	}
	if damagePercent > 100 {
		damagePercent = 100
	}
	if damagePercent < state.lease.DamagePercent {
		damagePercent = state.lease.DamagePercent
	}

	gear, ok := e.gears[state.lease.GearID]
	if !ok {
		return state.lease, ErrGearNotFound
	}

	if damagePercent >= e.cfg.BuyoutThreshold {
		extra := gear.gear.Value - state.lease.Deposit
		if extra > 0 && e.balances[state.lease.RenterID] < extra {
			return state.lease, ErrInsufficientBudget
		}

		if extra > 0 {
			e.balances[state.lease.RenterID] -= extra
		}
		state.lease.DamagePercent = damagePercent
		state.lease.Fee = state.lease.Deposit
		state.lease.Refund = 0
		state.lease.Status = LeaseBoughtOut
		gear.heldBy = state.lease.RenterID
		gear.tradable = true
		gear.activeRequest = ""
		gear.retired = true
		e.settled++
		e.bought++
		return state.lease, nil
	}

	fee := damageFee(state.lease.Deposit, damagePercent, e.cfg.MaxFeePercent)
	refund := state.lease.Deposit - fee
	e.balances[state.lease.RenterID] += refund
	state.lease.DamagePercent = damagePercent
	state.lease.Fee = fee
	state.lease.Refund = refund
	if atFrame >= state.lease.DueFrame {
		state.lease.Status = LeaseExpired
	} else {
		state.lease.Status = LeaseReturned
	}
	gear.heldBy = ""
	gear.tradable = true
	gear.activeRequest = ""
	e.settled++
	return state.lease, nil
}

func damageFee(deposit, damagePercent, maxFeePercent int) int {
	if deposit <= 0 || damagePercent <= 0 || maxFeePercent <= 0 {
		return 0
	}
	if damagePercent > 100 {
		damagePercent = 100
	}
	if damagePercent > maxFeePercent {
		damagePercent = maxFeePercent
	}
	if damagePercent > 100 {
		damagePercent = 100
	}
	return (deposit/100)*damagePercent + (deposit%100)*damagePercent/100
}

func maxInt() int {
	return int(^uint(0) >> 1)
}
