package task

import (
	"errors"
	"sync"
)

var errNotImplemented = errors.New("not implemented")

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
	return errNotImplemented
}

// Gear returns one registered gear.
func (e *GearRentalEscrow) Gear(gearID string) (Gear, bool) {
	return Gear{}, false
}

// Credit adds budget to one player.
func (e *GearRentalEscrow) Credit(playerID string, amount int) error {
	return errNotImplemented
}

// Balance returns the free budget of one player.
func (e *GearRentalEscrow) Balance(playerID string) int {
	return 0
}

// Outstanding returns the locked deposit budget of one player.
func (e *GearRentalEscrow) Outstanding(playerID string) int {
	return 0
}

// Rent locks the deposit, writes the due frame and transfers the gear to the
// renter.
func (e *GearRentalEscrow) Rent(req LeaseRequest) (Lease, error) {
	return Lease{}, errNotImplemented
}

// RentBatch settles several requests in ascending request identifier order and
// returns results aligned with the input order.
func (e *GearRentalEscrow) RentBatch(reqs []LeaseRequest) ([]Lease, []error) {
	return nil, nil
}

// Return settles one lease with the measured damage at the given frame.
func (e *GearRentalEscrow) Return(requestID string, damagePercent int, atFrame int) (Lease, error) {
	return Lease{}, errNotImplemented
}

// Expire settles every active lease whose due frame is not after atFrame.
func (e *GearRentalEscrow) Expire(atFrame int) []Lease {
	return nil
}

// AddDamage accumulates damage on the active lease of one gear.
func (e *GearRentalEscrow) AddDamage(gearID string, damagePercent int) error {
	return errNotImplemented
}

// Lookup returns one lease by request identifier.
func (e *GearRentalEscrow) Lookup(requestID string) (Lease, bool) {
	return Lease{}, false
}

// ActiveLease returns the active lease of one gear.
func (e *GearRentalEscrow) ActiveLease(gearID string) (Lease, bool) {
	return Lease{}, false
}

// HeldBy returns the player the gear is currently assigned to.
func (e *GearRentalEscrow) HeldBy(gearID string) (string, bool) {
	return "", false
}

// Tradable reports whether one gear may be traded.
func (e *GearRentalEscrow) Tradable(gearID string) bool {
	return false
}

// Stats reports gear, active lease, settled, buyout and rejection counts.
func (e *GearRentalEscrow) Stats() RentalStats {
	return RentalStats{}
}
