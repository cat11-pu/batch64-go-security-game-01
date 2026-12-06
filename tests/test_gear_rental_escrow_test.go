package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-dev-14"
)

func newRentalEscrow() *impl.GearRentalEscrow {
	return impl.NewGearRentalEscrow(impl.RentalConfig{
		MaxDeposit:        100,
		MaxDurationFrames: 50,
		MaxFeePercent:     100,
		BuyoutThreshold:   50,
	})
}

func mustRegisterGear(t *testing.T, e *impl.GearRentalEscrow, gear impl.Gear) {
	t.Helper()
	if err := e.RegisterGear(gear); err != nil {
		t.Fatalf("RegisterGear(%+v) failed: %v", gear, err)
	}
}

func mustCreditRenter(t *testing.T, e *impl.GearRentalEscrow, playerID string, amount int) {
	t.Helper()
	if err := e.Credit(playerID, amount); err != nil {
		t.Fatalf("Credit(%q, %d) failed: %v", playerID, amount, err)
	}
}

func rentRequest(requestID, gearID, renterID string, deposit, duration, start int) impl.LeaseRequest {
	return impl.LeaseRequest{
		RequestID:      requestID,
		GearID:         gearID,
		RenterID:       renterID,
		Deposit:        deposit,
		DurationFrames: duration,
		StartFrame:     start,
	}
}

func mustRentGear(t *testing.T, e *impl.GearRentalEscrow, req impl.LeaseRequest) impl.Lease {
	t.Helper()
	lease, err := e.Rent(req)
	if err != nil {
		t.Fatalf("Rent(%+v) failed: %v", req, err)
	}
	return lease
}

func TestRegisterGearValidation(t *testing.T) {
	e := newRentalEscrow()
	if err := e.RegisterGear(impl.Gear{}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty gear error = %v, want ErrInvalidRequest", err)
	}
	if err := e.RegisterGear(impl.Gear{ID: "gear-a", Value: 0}); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero value gear error = %v, want ErrInvalidRequest", err)
	}
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	if err := e.RegisterGear(impl.Gear{ID: "gear-a", Value: 120}); !errors.Is(err, impl.ErrGearExists) {
		t.Fatalf("duplicate gear error = %v, want ErrGearExists", err)
	}
	gear, ok := e.Gear("gear-a")
	if !ok || gear.Value != 120 {
		t.Fatalf("Gear = %+v/%v, want gear-a with value 120", gear, ok)
	}
	if stats := e.Stats(); stats.Gears != 1 {
		t.Fatalf("gear count = %d, want 1", stats.Gears)
	}
}

func TestCreditAndBalance(t *testing.T) {
	e := newRentalEscrow()
	if err := e.Credit("", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if err := e.Credit("player-a", 0); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("zero credit error = %v, want ErrInvalidRequest", err)
	}
	mustCreditRenter(t, e, "player-a", 100)
	if got := e.Balance("player-a"); got != 100 {
		t.Fatalf("balance = %d, want 100", got)
	}
	if got := e.Balance("player-ghost"); got != 0 {
		t.Fatalf("unknown balance = %d, want 0", got)
	}
	if got := e.Outstanding("player-ghost"); got != 0 {
		t.Fatalf("unknown outstanding = %d, want 0", got)
	}
}

func TestRentLocksDepositAndGear(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustCreditRenter(t, e, "player-a", 100)
	lease := mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 40, 20, 10))
	if lease.RequestID != "req-1" || lease.Status != impl.LeaseActive {
		t.Fatalf("lease = %+v, want req-1 active", lease)
	}
	if lease.Deposit != 40 || lease.StartFrame != 10 || lease.DueFrame != 30 {
		t.Fatalf("lease terms = %+v, want deposit 40 from frame 10 due at 30", lease)
	}
	if got := e.Balance("player-a"); got != 60 {
		t.Fatalf("balance after rent = %d, want 60", got)
	}
	if got := e.Outstanding("player-a"); got != 40 {
		t.Fatalf("outstanding after rent = %d, want 40", got)
	}
	if heldBy, ok := e.HeldBy("gear-a"); !ok || heldBy != "player-a" {
		t.Fatalf("HeldBy = %q/%v, want player-a", heldBy, ok)
	}
	if e.Tradable("gear-a") {
		t.Fatal("leased gear still reports tradable")
	}
	if active, ok := e.ActiveLease("gear-a"); !ok || active.RequestID != "req-1" {
		t.Fatalf("ActiveLease = %+v/%v, want req-1", active, ok)
	}
	if stats := e.Stats(); stats.Active != 1 {
		t.Fatalf("active leases = %d, want 1", stats.Active)
	}
}

func TestRentValidationFailsClosed(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustCreditRenter(t, e, "player-a", 10)
	if _, err := e.Rent(rentRequest("req-1", "gear-a", "player-a", 101, 10, 0)); !errors.Is(err, impl.ErrDepositLimit) {
		t.Fatalf("deposit over limit error = %v, want ErrDepositLimit", err)
	}
	if _, err := e.Rent(rentRequest("req-2", "gear-a", "player-a", 10, 51, 0)); !errors.Is(err, impl.ErrDurationLimit) {
		t.Fatalf("duration over limit error = %v, want ErrDurationLimit", err)
	}
	if _, err := e.Rent(rentRequest("", "gear-a", "player-a", 10, 10, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank request error = %v, want ErrInvalidRequest", err)
	}
	if _, err := e.Rent(rentRequest("req-3", "gear-missing", "player-a", 10, 10, 0)); !errors.Is(err, impl.ErrGearNotFound) {
		t.Fatalf("unknown gear error = %v, want ErrGearNotFound", err)
	}
	if _, err := e.Rent(rentRequest("req-4", "gear-a", "player-a", 40, 10, 0)); !errors.Is(err, impl.ErrInsufficientBudget) {
		t.Fatalf("insufficient budget error = %v, want ErrInsufficientBudget", err)
	}
	if stats := e.Stats(); stats.Active != 0 {
		t.Fatalf("active leases after rejected rents = %d, want 0", stats.Active)
	}
	if got := e.Balance("player-a"); got != 10 {
		t.Fatalf("balance after rejected rents = %d, want 10", got)
	}
	if _, ok := e.Lookup("req-4"); ok {
		t.Fatal("rejected rent left a lease record")
	}
}

func TestRentIsIdempotentByRequestID(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustCreditRenter(t, e, "player-a", 100)
	first := mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 40, 20, 0))
	second := mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 30, 5, 0))
	if first.RequestID != second.RequestID || first.Deposit != second.Deposit || first.DueFrame != second.DueFrame {
		t.Fatalf("repeat rent = %+v, want the original lease %+v", second, first)
	}
	if got := e.Balance("player-a"); got != 60 {
		t.Fatalf("balance after repeat rent = %d, want 60", got)
	}
	if got := e.Outstanding("player-a"); got != 40 {
		t.Fatalf("outstanding after repeat rent = %d, want 40", got)
	}
	if stats := e.Stats(); stats.Active != 1 {
		t.Fatalf("active leases = %d, want 1", stats.Active)
	}
}

func TestSecondRequestOnLeasedGearRejected(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustCreditRenter(t, e, "player-a", 100)
	mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 40, 20, 0))
	if _, err := e.Rent(rentRequest("req-2", "gear-a", "player-b", 50, 20, 0)); !errors.Is(err, impl.ErrGearRented) {
		t.Fatalf("second gear request error = %v, want ErrGearRented", err)
	}
	if got := e.Balance("player-a"); got != 60 {
		t.Fatalf("balance after rejected second request = %d, want 60", got)
	}
	if got := e.Outstanding("player-a"); got != 40 {
		t.Fatalf("outstanding after rejected second request = %d, want 40", got)
	}
	if stats := e.Stats(); stats.Active != 1 {
		t.Fatalf("active leases = %d, want 1", stats.Active)
	}
}

func TestReturnChargesPartialDamage(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustCreditRenter(t, e, "player-a", 100)
	mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 40, 20, 0))
	lease, err := e.Return("req-1", 25, 10)
	if err != nil {
		t.Fatalf("Return failed: %v", err)
	}
	if lease.Status != impl.LeaseReturned || lease.Fee != 10 || lease.Refund != 30 {
		t.Fatalf("settlement = %+v, want returned with fee 10 and refund 30", lease)
	}
	if lease.DamagePercent != 25 {
		t.Fatalf("settled damage = %d, want 25", lease.DamagePercent)
	}
	if got := e.Balance("player-a"); got != 90 {
		t.Fatalf("balance after return = %d, want 90", got)
	}
	if got := e.Outstanding("player-a"); got != 0 {
		t.Fatalf("outstanding after return = %d, want 0", got)
	}
	if _, ok := e.HeldBy("gear-a"); ok {
		t.Fatal("gear still held after return")
	}
	if !e.Tradable("gear-a") {
		t.Fatal("gear not tradable after return")
	}
	if stats := e.Stats(); stats.Active != 0 || stats.Settled != 1 {
		t.Fatalf("stats = %+v, want no active lease and one settled lease", stats)
	}
}

func TestReturnWithoutDamageRefundsDeposit(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustCreditRenter(t, e, "player-a", 100)
	mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 40, 20, 0))
	lease, err := e.Return("req-1", 0, 5)
	if err != nil {
		t.Fatalf("Return failed: %v", err)
	}
	if lease.Fee != 0 || lease.Refund != 40 || lease.Status != impl.LeaseReturned {
		t.Fatalf("settlement = %+v, want a full refund", lease)
	}
	if got := e.Balance("player-a"); got != 100 {
		t.Fatalf("balance after full refund = %d, want 100", got)
	}
	if _, err := e.Return("req-missing", 0, 5); !errors.Is(err, impl.ErrLeaseNotFound) {
		t.Fatalf("unknown return error = %v, want ErrLeaseNotFound", err)
	}
}

func TestReturnAtDueFrameIsExpiry(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustCreditRenter(t, e, "player-a", 100)
	mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 40, 20, 0))
	lease, err := e.Return("req-1", 25, 20)
	if err != nil {
		t.Fatalf("Return failed: %v", err)
	}
	if lease.Status != impl.LeaseExpired {
		t.Fatalf("settlement status = %q, want expired", lease.Status)
	}
	if lease.Fee != 10 || lease.Refund != 30 {
		t.Fatalf("settlement = %+v, want fee 10 and refund 30", lease)
	}
	if got := e.Balance("player-a"); got != 90 {
		t.Fatalf("balance = %d, want 90", got)
	}
}

func TestBuyoutAboveThreshold(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 100})
	mustCreditRenter(t, e, "player-a", 100)
	mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 40, 20, 0))
	lease, err := e.Return("req-1", 75, 10)
	if err != nil {
		t.Fatalf("Return failed: %v", err)
	}
	if lease.Status != impl.LeaseBoughtOut || lease.Fee != 40 || lease.Refund != 0 {
		t.Fatalf("settlement = %+v, want a buyout keeping the full deposit", lease)
	}
	if got := e.Balance("player-a"); got != 0 {
		t.Fatalf("balance after buyout = %d, want 0", got)
	}
	if heldBy, ok := e.HeldBy("gear-a"); !ok || heldBy != "player-a" {
		t.Fatalf("HeldBy after buyout = %q/%v, want player-a", heldBy, ok)
	}
	if !e.Tradable("gear-a") {
		t.Fatal("bought out gear not tradable")
	}
	if stats := e.Stats(); stats.BoughtOut != 1 || stats.Active != 0 {
		t.Fatalf("stats = %+v, want one buyout and no active lease", stats)
	}
}

func TestBuyoutWithoutBudgetKeepsLeaseActive(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 200})
	mustCreditRenter(t, e, "player-a", 100)
	mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 40, 20, 0))
	if _, err := e.Return("req-1", 75, 10); !errors.Is(err, impl.ErrInsufficientBudget) {
		t.Fatalf("buyout without budget error = %v, want ErrInsufficientBudget", err)
	}
	if got := e.Balance("player-a"); got != 60 {
		t.Fatalf("balance after failed buyout = %d, want 60", got)
	}
	lease, ok := e.Lookup("req-1")
	if !ok || lease.Status != impl.LeaseActive || lease.Fee != 0 {
		t.Fatalf("lease after failed buyout = %+v/%v, want it active and unchanged", lease, ok)
	}
	if heldBy, ok := e.HeldBy("gear-a"); !ok || heldBy != "player-a" {
		t.Fatalf("HeldBy after failed buyout = %q/%v, want player-a", heldBy, ok)
	}
	if e.Tradable("gear-a") {
		t.Fatal("gear became tradable after a failed buyout")
	}
}

func TestExpireSettlesDueLeasesInOrder(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustRegisterGear(t, e, impl.Gear{ID: "gear-b", Value: 120})
	mustCreditRenter(t, e, "player-a", 100)
	mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 20, 10, 0))
	mustRentGear(t, e, rentRequest("req-2", "gear-b", "player-a", 30, 5, 0))
	if settled := e.Expire(4); len(settled) != 0 {
		t.Fatalf("Expire before due = %+v, want none", settled)
	}
	settled := e.Expire(5)
	if len(settled) != 1 || settled[0].RequestID != "req-2" || settled[0].Status != impl.LeaseExpired {
		t.Fatalf("Expire at frame 5 = %+v, want req-2 expired", settled)
	}
	if got := e.Outstanding("player-a"); got != 20 {
		t.Fatalf("outstanding after first expiry = %d, want 20", got)
	}
	settled = e.Expire(10)
	if len(settled) != 1 || settled[0].RequestID != "req-1" {
		t.Fatalf("Expire at frame 10 = %+v, want req-1", settled)
	}
	if got := e.Balance("player-a"); got != 100 {
		t.Fatalf("balance after expiries = %d, want 100", got)
	}
	if settled := e.Expire(10); len(settled) != 0 {
		t.Fatalf("second Expire at frame 10 = %+v, want none", settled)
	}
	if stats := e.Stats(); stats.Settled != 2 || stats.Active != 0 {
		t.Fatalf("stats = %+v, want two settled and no active lease", stats)
	}
}

func TestAddDamageAccumulatesDuringLease(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustCreditRenter(t, e, "player-a", 100)
	mustRentGear(t, e, rentRequest("req-1", "gear-a", "player-a", 40, 20, 0))
	if err := e.AddDamage("gear-a", 10); err != nil {
		t.Fatalf("first AddDamage failed: %v", err)
	}
	if err := e.AddDamage("gear-a", 20); err != nil {
		t.Fatalf("second AddDamage failed: %v", err)
	}
	if lease, ok := e.Lookup("req-1"); !ok || lease.DamagePercent != 30 {
		t.Fatalf("lease damage = %+v/%v, want 30", lease, ok)
	}
	if err := e.AddDamage("gear-a", 101); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("damage over 100 error = %v, want ErrInvalidRequest", err)
	}
	if err := e.AddDamage("gear-missing", 10); !errors.Is(err, impl.ErrGearNotFound) {
		t.Fatalf("damage on unknown gear error = %v, want ErrGearNotFound", err)
	}
	lease, err := e.Return("req-1", 0, 10)
	if err != nil {
		t.Fatalf("Return failed: %v", err)
	}
	if lease.DamagePercent != 30 || lease.Fee != 12 || lease.Refund != 28 {
		t.Fatalf("settlement = %+v, want damage 30 with fee 12 and refund 28", lease)
	}
	if got := e.Balance("player-a"); got != 88 {
		t.Fatalf("balance after damage settlement = %d, want 88", got)
	}
	if err := e.AddDamage("gear-a", 10); !errors.Is(err, impl.ErrNoActiveLease) {
		t.Fatalf("damage after return error = %v, want ErrNoActiveLease", err)
	}
}

func TestRentBatchOrdersByRequestID(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustCreditRenter(t, e, "player-a", 100)
	reqs := []impl.LeaseRequest{
		rentRequest("req-b", "gear-a", "player-a", 20, 5, 0),
		rentRequest("req-a", "gear-a", "player-a", 20, 5, 0),
	}
	leases, errs := e.RentBatch(reqs)
	if len(leases) != 2 || len(errs) != 2 {
		t.Fatalf("batch result lengths = %d/%d, want 2/2", len(leases), len(errs))
	}
	if !errors.Is(errs[0], impl.ErrGearRented) {
		t.Fatalf("first input error = %v, want ErrGearRented", errs[0])
	}
	if errs[1] != nil || leases[1].RequestID != "req-a" {
		t.Fatalf("second input result = %+v/%v, want req-a accepted", leases[1], errs[1])
	}
	if got := e.Balance("player-a"); got != 80 {
		t.Fatalf("balance after batch = %d, want 80", got)
	}
	if got := e.Outstanding("player-a"); got != 20 {
		t.Fatalf("outstanding after batch = %d, want 20", got)
	}
}

func TestConcurrentRentHasSingleWinner(t *testing.T) {
	e := newRentalEscrow()
	mustRegisterGear(t, e, impl.Gear{ID: "gear-a", Value: 120})
	mustCreditRenter(t, e, "player-a", 100)

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := e.Rent(rentRequest(
				"req-"+string(rune('a'+index)),
				"gear-a",
				"player-a",
				30,
				5,
				0,
			))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	successes := 0
	rejections := 0
	for err := range errs {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, impl.ErrGearRented):
			rejections++
		default:
			t.Fatalf("concurrent rent error = %v, want ErrGearRented", err)
		}
	}
	if successes != 1 || rejections != workers-1 {
		t.Fatalf("concurrent results = %d successes and %d rejections, want 1 and %d", successes, rejections, workers-1)
	}
	if got := e.Balance("player-a"); got != 70 {
		t.Fatalf("balance after concurrent rent = %d, want 70", got)
	}
	if got := e.Outstanding("player-a"); got != 30 {
		t.Fatalf("outstanding after concurrent rent = %d, want 30", got)
	}
	if stats := e.Stats(); stats.Active != 1 {
		t.Fatalf("active leases = %d, want 1", stats.Active)
	}
}
