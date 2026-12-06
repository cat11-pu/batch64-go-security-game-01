package task

import (
	"errors"
	"sync"
	"testing"

	impl "gsb/batch64-go-game-dev-15"
)

func newInsuranceBook() *impl.GearInsuranceBook {
	return impl.NewGearInsuranceBook(impl.InsuranceConfig{
		MaxInsured:           5000,
		MaxCoverageFrames:    100,
		MaxPoliciesPerPlayer: 3,
	})
}

func mustRegisterInstance(t *testing.T, b *impl.GearInsuranceBook, inst impl.GearInstance) {
	t.Helper()
	if err := b.RegisterInstance(inst); err != nil {
		t.Fatalf("RegisterInstance(%+v) failed: %v", inst, err)
	}
}

func mustCreditOwner(t *testing.T, b *impl.GearInsuranceBook, playerID string, amount int) {
	t.Helper()
	if err := b.Credit(playerID, amount); err != nil {
		t.Fatalf("Credit(%q, %d) failed: %v", playerID, amount, err)
	}
}

func insuranceRequest(policyID, instanceID string, insured, premium, coverage, start int) impl.PolicyRequest {
	return impl.PolicyRequest{
		PolicyID:       policyID,
		InstanceID:     instanceID,
		Insured:        insured,
		Premium:        premium,
		CoverageFrames: coverage,
		StartFrame:     start,
	}
}

func mustInsure(t *testing.T, b *impl.GearInsuranceBook, req impl.PolicyRequest) impl.Policy {
	t.Helper()
	policy, err := b.Insure(req)
	if err != nil {
		t.Fatalf("Insure(%+v) failed: %v", req, err)
	}
	return policy
}

func TestRegisterInstanceValidation(t *testing.T) {
	b := newInsuranceBook()
	invalid := []impl.GearInstance{
		{},
		{InstanceID: "inst-a", ModelID: "", OwnerID: "player-a"},
		{InstanceID: "inst-a", ModelID: "model-x", OwnerID: ""},
		{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a", DamagePercent: -1},
		{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a", DamagePercent: 101},
	}
	for _, inst := range invalid {
		if err := b.RegisterInstance(inst); !errors.Is(err, impl.ErrInvalidRequest) {
			t.Fatalf("RegisterInstance(%+v) error = %v, want ErrInvalidRequest", inst, err)
		}
	}
	valid := impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a", DamagePercent: 10}
	mustRegisterInstance(t, b, valid)
	if err := b.RegisterInstance(valid); !errors.Is(err, impl.ErrInstanceExists) {
		t.Fatalf("duplicate instance error = %v, want ErrInstanceExists", err)
	}
	inst, ok := b.Instance("inst-a")
	if !ok || inst.ModelID != "model-x" || inst.DamagePercent != 10 {
		t.Fatalf("Instance = %+v/%v, want model-x with damage 10", inst, ok)
	}
	if stats := b.Stats(); stats.Instances != 1 {
		t.Fatalf("instance count = %d, want 1", stats.Instances)
	}
}

func TestCreditAndBalance(t *testing.T) {
	b := newInsuranceBook()
	if err := b.Credit("", 10); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank player error = %v, want ErrInvalidRequest", err)
	}
	if err := b.Credit("player-a", -1); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("negative credit error = %v, want ErrInvalidRequest", err)
	}
	mustCreditOwner(t, b, "player-a", 100)
	if got := b.Balance("player-a"); got != 100 {
		t.Fatalf("balance = %d, want 100", got)
	}
	if got := b.Balance("player-ghost"); got != 0 {
		t.Fatalf("unknown balance = %d, want 0", got)
	}
	if got := b.Outstanding("player-ghost"); got != 0 {
		t.Fatalf("unknown outstanding = %d, want 0", got)
	}
}

func TestInsureLocksPremiumAndCoversFrames(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 100)
	policy := mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 30, 100))
	if policy.Status != impl.PolicyActive || policy.OwnerID != "player-a" {
		t.Fatalf("policy = %+v, want an active policy of player-a", policy)
	}
	if policy.StartFrame != 100 || policy.EndFrame != 130 || policy.Premium != 20 || policy.Insured != 1000 {
		t.Fatalf("policy terms = %+v, want frames 100..130 with insured 1000 and premium 20", policy)
	}
	if got := b.Balance("player-a"); got != 80 {
		t.Fatalf("balance after insure = %d, want 80", got)
	}
	if got := b.Outstanding("player-a"); got != 20 {
		t.Fatalf("outstanding after insure = %d, want 20", got)
	}
	if active, ok := b.ActivePolicy("inst-a"); !ok || active.PolicyID != "pol-1" {
		t.Fatalf("ActivePolicy = %+v/%v, want pol-1", active, ok)
	}
	if b.Insurable("inst-a") {
		t.Fatal("instance under an active policy still reports insurable")
	}
	if stats := b.Stats(); stats.Active != 1 || stats.PremiumHeld != 20 {
		t.Fatalf("stats = %+v, want one active policy holding 20 premium", stats)
	}
}

func TestInsureValidation(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-b", ModelID: "model-y", OwnerID: "player-b"})
	mustCreditOwner(t, b, "player-a", 100)
	mustCreditOwner(t, b, "player-b", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 30, 0))
	if _, err := b.Insure(insuranceRequest("pol-2", "inst-missing", 100, 5, 10, 0)); !errors.Is(err, impl.ErrInstanceNotFound) {
		t.Fatalf("unknown instance error = %v, want ErrInstanceNotFound", err)
	}
	if _, err := b.Insure(insuranceRequest("pol-3", "inst-b", 5001, 5, 10, 0)); !errors.Is(err, impl.ErrInsuredLimit) {
		t.Fatalf("insured over limit error = %v, want ErrInsuredLimit", err)
	}
	if _, err := b.Insure(insuranceRequest("pol-4", "inst-b", 100, 5, 101, 0)); !errors.Is(err, impl.ErrCoverageLimit) {
		t.Fatalf("coverage over limit error = %v, want ErrCoverageLimit", err)
	}
	if _, err := b.Insure(insuranceRequest("", "inst-b", 100, 5, 10, 0)); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank policy error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.Insure(insuranceRequest("pol-5", "inst-b", 100, 200, 10, 0)); !errors.Is(err, impl.ErrInsufficientBudget) {
		t.Fatalf("insufficient premium error = %v, want ErrInsufficientBudget", err)
	}
	if _, err := b.Insure(insuranceRequest("pol-1", "inst-b", 100, 5, 10, 0)); !errors.Is(err, impl.ErrPolicyExists) {
		t.Fatalf("duplicate policy error = %v, want ErrPolicyExists", err)
	}
	if got := b.Balance("player-b"); got != 100 {
		t.Fatalf("balance after rejected policies = %d, want 100", got)
	}
	if stats := b.Stats(); stats.Active != 1 || stats.PremiumHeld != 20 {
		t.Fatalf("stats = %+v, want one active policy holding 20 premium", stats)
	}
}

func TestSecondPolicyOnInstanceRejected(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 30, 0))
	if _, err := b.Insure(insuranceRequest("pol-2", "inst-a", 500, 10, 10, 0)); !errors.Is(err, impl.ErrAlreadyInsured) {
		t.Fatalf("second policy error = %v, want ErrAlreadyInsured", err)
	}
	if got := b.Balance("player-a"); got != 80 {
		t.Fatalf("balance after rejected policy = %d, want 80", got)
	}
	if stats := b.Stats(); stats.Active != 1 {
		t.Fatalf("active policies = %d, want 1", stats.Active)
	}
	if _, ok := b.LookupPolicy("pol-2"); ok {
		t.Fatal("rejected policy left a record")
	}
}

func TestLossPaysPartialDamage(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 50, 100))
	policy, err := b.ReportLoss("pol-1", "loss-1", 120, 25)
	if err != nil {
		t.Fatalf("ReportLoss failed: %v", err)
	}
	if policy.Status != impl.PolicyClaimed || policy.Payout != 750 || policy.LossID != "loss-1" {
		t.Fatalf("claim = %+v, want claimed with payout 750 for loss-1", policy)
	}
	if got := b.Balance("player-a"); got != 830 {
		t.Fatalf("balance after payout = %d, want 830", got)
	}
	stats := b.Stats()
	if stats.Claimed != 1 || stats.Payouts != 1 || stats.Active != 0 || stats.PremiumHeld != 0 {
		t.Fatalf("stats = %+v, want one claim, one payout and no held premium", stats)
	}
	if _, ok := b.ActivePolicy("inst-a"); ok {
		t.Fatal("claimed instance still reports an active policy")
	}
}

func TestLossWithFullDamagePaysNothing(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 50, 100))
	policy, err := b.ReportLoss("pol-1", "loss-1", 120, 100)
	if err != nil {
		t.Fatalf("ReportLoss failed: %v", err)
	}
	if policy.Status != impl.PolicyClaimed || policy.Payout != 0 {
		t.Fatalf("claim = %+v, want claimed with zero payout", policy)
	}
	if got := b.Balance("player-a"); got != 80 {
		t.Fatalf("balance after zero payout = %d, want 80", got)
	}
}

func TestLossBeforeCoverageRejected(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 50, 100))
	if _, err := b.ReportLoss("pol-1", "loss-1", 99, 25); !errors.Is(err, impl.ErrOutOfCoverage) {
		t.Fatalf("early loss error = %v, want ErrOutOfCoverage", err)
	}
	policy, ok := b.LookupPolicy("pol-1")
	if !ok || policy.Status != impl.PolicyActive || policy.Payout != 0 {
		t.Fatalf("policy after early loss = %+v/%v, want it active and unpaid", policy, ok)
	}
	if got := b.Balance("player-a"); got != 80 {
		t.Fatalf("balance after rejected loss = %d, want 80", got)
	}
}

func TestLossAfterCoverageRejected(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 50, 100))
	if _, err := b.ReportLoss("pol-1", "loss-1", 151, 25); !errors.Is(err, impl.ErrOutOfCoverage) {
		t.Fatalf("late loss error = %v, want ErrOutOfCoverage", err)
	}
	if stats := b.Stats(); stats.Payouts != 0 || stats.Claimed != 0 {
		t.Fatalf("stats after rejected loss = %+v, want no payout", stats)
	}
	if got := b.Balance("player-a"); got != 80 {
		t.Fatalf("balance after rejected loss = %d, want 80", got)
	}
}

func TestDuplicateLossReturnsFirstResult(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 50, 100))
	first, err := b.ReportLoss("pol-1", "loss-1", 120, 25)
	if err != nil {
		t.Fatalf("first ReportLoss failed: %v", err)
	}
	second, err := b.ReportLoss("pol-1", "loss-1", 120, 25)
	if err != nil {
		t.Fatalf("repeat ReportLoss failed: %v", err)
	}
	if second.Payout != first.Payout || second.Status != impl.PolicyClaimed {
		t.Fatalf("repeat claim = %+v, want the first result %+v", second, first)
	}
	third, err := b.ReportLoss("pol-1", "loss-1", 130, 100)
	if err != nil {
		t.Fatalf("third ReportLoss failed: %v", err)
	}
	if third.Payout != 750 {
		t.Fatalf("third claim payout = %d, want the first payout 750", third.Payout)
	}
	if got := b.Balance("player-a"); got != 830 {
		t.Fatalf("balance after duplicate loss = %d, want 830", got)
	}
	if stats := b.Stats(); stats.Payouts != 1 {
		t.Fatalf("payout count = %d, want 1", stats.Payouts)
	}
}

func TestDifferentLossOnClaimedPolicyRejected(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 50, 100))
	if _, err := b.ReportLoss("pol-1", "loss-1", 120, 25); err != nil {
		t.Fatalf("first ReportLoss failed: %v", err)
	}
	if _, err := b.ReportLoss("pol-1", "loss-2", 130, 10); !errors.Is(err, impl.ErrPolicyClosed) {
		t.Fatalf("second loss error = %v, want ErrPolicyClosed", err)
	}
	if got := b.Balance("player-a"); got != 830 {
		t.Fatalf("balance after rejected second loss = %d, want 830", got)
	}
	if stats := b.Stats(); stats.Payouts != 1 {
		t.Fatalf("payout count = %d, want 1", stats.Payouts)
	}
}

func TestExpireVoidsPolicyAndReleasesPremium(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 10, 0))
	if voided := b.Expire(10); len(voided) != 0 {
		t.Fatalf("Expire on the last coverage frame = %+v, want none", voided)
	}
	voided := b.Expire(11)
	if len(voided) != 1 || voided[0].PolicyID != "pol-1" || voided[0].Status != impl.PolicyVoided {
		t.Fatalf("Expire after coverage = %+v, want pol-1 voided", voided)
	}
	if got := b.Outstanding("player-a"); got != 0 {
		t.Fatalf("outstanding after expiry = %d, want 0", got)
	}
	if got := b.Balance("player-a"); got != 80 {
		t.Fatalf("balance after expiry = %d, want 80", got)
	}
	if voided := b.Expire(20); len(voided) != 0 {
		t.Fatalf("second Expire = %+v, want none", voided)
	}
	if stats := b.Stats(); stats.Voided != 1 || stats.Active != 0 || stats.PremiumHeld != 0 {
		t.Fatalf("stats = %+v, want one voided policy and no held premium", stats)
	}
}

func TestStatsTrackClaimsAndVoidedPolicies(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-b", ModelID: "model-y", OwnerID: "player-b"})
	mustCreditOwner(t, b, "player-a", 100)
	mustCreditOwner(t, b, "player-b", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 50, 0))
	mustInsure(t, b, insuranceRequest("pol-2", "inst-b", 500, 10, 5, 0))
	if voided := b.Expire(6); len(voided) != 1 || voided[0].PolicyID != "pol-2" {
		t.Fatalf("Expire = %+v, want pol-2 voided", voided)
	}
	if _, err := b.ReportLoss("pol-1", "loss-1", 10, 50); err != nil {
		t.Fatalf("ReportLoss failed: %v", err)
	}
	stats := b.Stats()
	if stats.Instances != 2 || stats.Active != 0 || stats.Claimed != 1 || stats.Voided != 1 || stats.Payouts != 1 || stats.PremiumHeld != 0 {
		t.Fatalf("stats = %+v, want 2 instances, 1 claim, 1 void and 1 payout", stats)
	}
}

func TestConcurrentInsureKeepsOnePolicy(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 1000)

	const workers = 6
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := b.Insure(insuranceRequest(
				"pol-"+string(rune('a'+index)),
				"inst-a",
				1000,
				10,
				20,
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
		case errors.Is(err, impl.ErrAlreadyInsured):
			rejections++
		default:
			t.Fatalf("concurrent insure error = %v, want ErrAlreadyInsured", err)
		}
	}
	if successes != 1 || rejections != workers-1 {
		t.Fatalf("concurrent results = %d successes and %d rejections, want 1 and %d", successes, rejections, workers-1)
	}
	if got := b.Balance("player-a"); got != 990 {
		t.Fatalf("balance after concurrent insure = %d, want 990", got)
	}
	if got := b.Outstanding("player-a"); got != 10 {
		t.Fatalf("outstanding after concurrent insure = %d, want 10", got)
	}
	if stats := b.Stats(); stats.Active != 1 {
		t.Fatalf("active policies = %d, want 1", stats.Active)
	}
}

func TestConcurrentLossPaysOnce(t *testing.T) {
	b := newInsuranceBook()
	mustRegisterInstance(t, b, impl.GearInstance{InstanceID: "inst-a", ModelID: "model-x", OwnerID: "player-a"})
	mustCreditOwner(t, b, "player-a", 100)
	mustInsure(t, b, insuranceRequest("pol-1", "inst-a", 1000, 20, 50, 100))

	const workers = 8
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	payouts := make(chan int, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			policy, err := b.ReportLoss("pol-1", "loss-1", 120, 25)
			if err != nil {
				errs <- err
				return
			}
			payouts <- policy.Payout
		}()
	}
	wg.Wait()
	close(errs)
	close(payouts)
	for err := range errs {
		t.Fatalf("concurrent ReportLoss error = %v, want nil", err)
	}
	count := 0
	for payout := range payouts {
		count++
		if payout != 750 {
			t.Fatalf("concurrent payout = %d, want 750", payout)
		}
	}
	if count != workers {
		t.Fatalf("concurrent claims = %d, want %d", count, workers)
	}
	if got := b.Balance("player-a"); got != 830 {
		t.Fatalf("balance after concurrent loss = %d, want 830", got)
	}
	if stats := b.Stats(); stats.Payouts != 1 || stats.Claimed != 1 {
		t.Fatalf("stats = %+v, want a single claim and payout", stats)
	}
}
