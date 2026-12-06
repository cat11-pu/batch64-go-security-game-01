package task

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-14"
)

var voucherNow = time.Date(2026, 10, 19, 11, 0, 0, 0, time.UTC)

func newVoucherFlow(cfg impl.VoucherConfig) *impl.BrskiVoucherFlow {
	b := impl.NewBrskiVoucherFlow(cfg)
	b.SetNow(voucherNow)
	return b
}

func voucherConfig() impl.VoucherConfig {
	return impl.VoucherConfig{VoucherTTL: 20 * time.Minute, MaxOutstandingRequests: 8}
}

func mustRegistrar(t *testing.T, b *impl.BrskiVoucherFlow, registrarID, signingKey string) {
	t.Helper()
	if err := b.RegisterRegistrar(registrarID, signingKey); err != nil {
		t.Fatalf("RegisterRegistrar(%q) failed: %v", registrarID, err)
	}
}

func mustRequest(t *testing.T, b *impl.BrskiVoucherFlow, deviceID string) impl.BootstrapRequest {
	t.Helper()
	req, err := b.RequestBootstrap(deviceID)
	if err != nil {
		t.Fatalf("RequestBootstrap(%q) failed: %v", deviceID, err)
	}
	return req
}

func mustIssueVoucher(t *testing.T, b *impl.BrskiVoucherFlow, requestID, registrarID string) impl.Voucher {
	t.Helper()
	v, err := b.IssueVoucher(requestID, registrarID)
	if err != nil {
		t.Fatalf("IssueVoucher(%q, %q) failed: %v", requestID, registrarID, err)
	}
	return v
}

func mustRedeem(t *testing.T, b *impl.BrskiVoucherFlow, voucherID, deviceID, nonce string) impl.DeviceCertificate {
	t.Helper()
	cert, err := b.RedeemVoucher(voucherID, deviceID, nonce)
	if err != nil {
		t.Fatalf("RedeemVoucher(%q) failed: %v", voucherID, err)
	}
	return cert
}

func TestRegisterRegistrarValidatesAndRejectsDuplicates(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	if err := b.RegisterRegistrar(" ", "key-a"); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank registrar error = %v, want ErrInvalidRequest", err)
	}
	if err := b.RegisterRegistrar("reg-a", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank signing key error = %v, want ErrInvalidRequest", err)
	}
	mustRegistrar(t, b, "reg-a", "key-a")
	if err := b.RegisterRegistrar("reg-a", "key-b"); !errors.Is(err, impl.ErrRegistrarExists) {
		t.Fatalf("duplicate registrar error = %v, want ErrRegistrarExists", err)
	}
	if stats := b.Stats(); stats.Registrars != 1 {
		t.Fatalf("registrars = %d, want 1", stats.Registrars)
	}
}

func TestRequestBootstrapIsDeterministicAndRejectsPending(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	if _, err := b.RequestBootstrap(" "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device error = %v, want ErrInvalidRequest", err)
	}
	first := mustRequest(t, b, "device-1")
	if first.RequestID == "" || first.Nonce == "" || first.DeviceID != "device-1" || first.State != "pending" {
		t.Fatalf("first request = %+v, want a pending request with id and nonce", first)
	}
	if !first.CreatedAt.Equal(voucherNow) {
		t.Fatalf("created at = %v, want %v", first.CreatedAt, voucherNow)
	}
	if _, err := b.RequestBootstrap("device-1"); !errors.Is(err, impl.ErrRequestPending) {
		t.Fatalf("second pending request error = %v, want ErrRequestPending", err)
	}
	second := mustRequest(t, b, "device-2")
	if second.RequestID == first.RequestID || second.Nonce == first.Nonce {
		t.Fatalf("requests share identity: %+v vs %+v", first, second)
	}
	if stats := b.Stats(); stats.Requests != 2 || stats.PendingRequests != 2 {
		t.Fatalf("stats = %+v, want two pending requests", stats)
	}
}

func TestRequestBudgetLimitsOutstandingRequests(t *testing.T) {
	b := newVoucherFlow(impl.VoucherConfig{VoucherTTL: 20 * time.Minute, MaxOutstandingRequests: 2})
	mustRegistrar(t, b, "reg-a", "key-a")
	first := mustRequest(t, b, "device-1")
	mustRequest(t, b, "device-2")
	if _, err := b.RequestBootstrap("device-3"); !errors.Is(err, impl.ErrRequestBudget) {
		t.Fatalf("over budget error = %v, want ErrRequestBudget", err)
	}
	v := mustIssueVoucher(t, b, first.RequestID, "reg-a")
	mustRedeem(t, b, v.VoucherID, "device-1", first.Nonce)
	third := mustRequest(t, b, "device-3")
	if third.RequestID == "" {
		t.Fatal("request after freeing budget returned an empty id")
	}
	if stats := b.Stats(); stats.Requests != 3 || stats.PendingRequests != 2 || stats.Redeemed != 1 {
		t.Fatalf("stats = %+v, want three requests, two outstanding and one redeemed", stats)
	}
}

func TestIssueVoucherValidatesRequestAndRegistrar(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	req := mustRequest(t, b, "device-1")
	if _, err := b.IssueVoucher("req-missing", "reg-a"); !errors.Is(err, impl.ErrRequestNotFound) {
		t.Fatalf("unknown request error = %v, want ErrRequestNotFound", err)
	}
	if _, err := b.IssueVoucher(req.RequestID, "reg-missing"); !errors.Is(err, impl.ErrRegistrarNotFound) {
		t.Fatalf("unknown registrar error = %v, want ErrRegistrarNotFound", err)
	}
	if stats := b.Stats(); stats.Vouchers != 0 {
		t.Fatalf("vouchers after rejected issues = %d, want 0", stats.Vouchers)
	}
}

func TestIssueVoucherBindsRequestFieldsAndVerifies(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	req := mustRequest(t, b, "device-1")
	v := mustIssueVoucher(t, b, req.RequestID, "reg-a")
	if v.RequestID != req.RequestID || v.DeviceID != "device-1" || v.RegistrarID != "reg-a" || v.Nonce != req.Nonce {
		t.Fatalf("voucher = %+v, want fields bound to request %+v", v, req)
	}
	if v.VoucherID == "" || v.Signature == "" || v.State != "issued" {
		t.Fatalf("voucher = %+v, want issued voucher with id and signature", v)
	}
	if !v.IssuedAt.Equal(voucherNow) || !v.ExpiresAt.Equal(voucherNow.Add(20*time.Minute)) {
		t.Fatalf("voucher times = %v/%v, want %v/%v", v.IssuedAt, v.ExpiresAt, voucherNow, voucherNow.Add(20*time.Minute))
	}
	if err := b.VerifyVoucher(v); err != nil {
		t.Fatalf("VerifyVoucher failed: %v", err)
	}
	if stats := b.Stats(); stats.Vouchers != 1 || stats.PendingRequests != 1 || stats.Redeemed != 0 {
		t.Fatalf("stats = %+v, want one outstanding voucher", stats)
	}
}

func TestIssueVoucherRejectsConsumedRequests(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	req := mustRequest(t, b, "device-1")
	v := mustIssueVoucher(t, b, req.RequestID, "reg-a")
	if _, err := b.IssueVoucher(req.RequestID, "reg-a"); !errors.Is(err, impl.ErrVoucherExists) {
		t.Fatalf("second issue error = %v, want ErrVoucherExists", err)
	}
	mustRedeem(t, b, v.VoucherID, "device-1", req.Nonce)
	if _, err := b.IssueVoucher(req.RequestID, "reg-a"); !errors.Is(err, impl.ErrRequestConsumed) {
		t.Fatalf("issue after redemption error = %v, want ErrRequestConsumed", err)
	}
	if stats := b.Stats(); stats.Vouchers != 1 || stats.Redeemed != 1 {
		t.Fatalf("stats = %+v, want one redeemed voucher", stats)
	}
}

func TestPresentVoucherMovesToPresentedAndIsIdempotent(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	req := mustRequest(t, b, "device-1")
	v := mustIssueVoucher(t, b, req.RequestID, "reg-a")
	presented, err := b.PresentVoucher(v.VoucherID)
	if err != nil {
		t.Fatalf("PresentVoucher failed: %v", err)
	}
	if presented.State != "presented" {
		t.Fatalf("presented state = %q, want presented", presented.State)
	}
	again, err := b.PresentVoucher(v.VoucherID)
	if err != nil || again.State != "presented" {
		t.Fatalf("repeat present = %+v/%v, want presented", again, err)
	}
	if _, err := b.PresentVoucher("voucher-missing"); !errors.Is(err, impl.ErrVoucherNotFound) {
		t.Fatalf("unknown present error = %v, want ErrVoucherNotFound", err)
	}
}

func TestRedeemVoucherIssuesCertificate(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	req := mustRequest(t, b, "device-1")
	v := mustIssueVoucher(t, b, req.RequestID, "reg-a")
	if _, err := b.PresentVoucher(v.VoucherID); err != nil {
		t.Fatalf("PresentVoucher failed: %v", err)
	}
	cert := mustRedeem(t, b, v.VoucherID, "device-1", req.Nonce)
	if cert.DeviceID != "device-1" || cert.VoucherID != v.VoucherID || cert.RegistrarID != "reg-a" {
		t.Fatalf("certificate = %+v, want fields bound to the voucher", cert)
	}
	if cert.Serial == "" || cert.Fingerprint == "" || !cert.IssuedAt.Equal(voucherNow) {
		t.Fatalf("certificate = %+v, want serial, fingerprint and issue time", cert)
	}
	stored, ok := b.VoucherState(v.VoucherID)
	if !ok || stored.State != "redeemed" {
		t.Fatalf("voucher state = %+v/%v, want redeemed", stored, ok)
	}
	lookup, ok := b.Certificate("device-1")
	if !ok || lookup.Serial != cert.Serial {
		t.Fatalf("certificate lookup = %+v/%v, want %q", lookup, ok, cert.Serial)
	}
	if _, ok := b.Certificate("device-missing"); ok {
		t.Fatal("Certificate reported a certificate for an unknown device")
	}
	stats := b.Stats()
	if stats.Redeemed != 1 || stats.Certificates != 1 || stats.PendingRequests != 0 {
		t.Fatalf("stats = %+v, want one redeemed voucher and no outstanding request", stats)
	}
}

func TestRedeemVoucherRejectsNonceMismatchWithoutConsuming(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	req := mustRequest(t, b, "device-1")
	v := mustIssueVoucher(t, b, req.RequestID, "reg-a")
	if _, err := b.RedeemVoucher(v.VoucherID, "device-1", "nonce-wrong"); !errors.Is(err, impl.ErrNonceMismatch) {
		t.Fatalf("wrong nonce error = %v, want ErrNonceMismatch", err)
	}
	stored, ok := b.VoucherState(v.VoucherID)
	if !ok || stored.State != "issued" {
		t.Fatalf("voucher after wrong nonce = %+v/%v, want issued", stored, ok)
	}
	mustRedeem(t, b, v.VoucherID, "device-1", req.Nonce)
	if stats := b.Stats(); stats.Redeemed != 1 || stats.Certificates != 1 {
		t.Fatalf("stats = %+v, want one redemption after retry with the correct nonce", stats)
	}
}

func TestRedeemVoucherRejectsExpiredVoucher(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	req := mustRequest(t, b, "device-1")
	v := mustIssueVoucher(t, b, req.RequestID, "reg-a")
	b.SetNow(voucherNow.Add(20 * time.Minute))
	if _, err := b.PresentVoucher(v.VoucherID); !errors.Is(err, impl.ErrVoucherExpired) {
		t.Fatalf("expired present error = %v, want ErrVoucherExpired", err)
	}
	if _, err := b.RedeemVoucher(v.VoucherID, "device-1", req.Nonce); !errors.Is(err, impl.ErrVoucherExpired) {
		t.Fatalf("expired redeem error = %v, want ErrVoucherExpired", err)
	}
	stored, ok := b.VoucherState(v.VoucherID)
	if !ok || stored.State != "expired" {
		t.Fatalf("voucher state = %+v/%v, want expired", stored, ok)
	}
	if stats := b.Stats(); stats.Redeemed != 0 || stats.Certificates != 0 {
		t.Fatalf("stats = %+v, want no redemption", stats)
	}
}

func TestRevokeVoucherBlocksRedemptionAndIsIdempotent(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	req := mustRequest(t, b, "device-1")
	v := mustIssueVoucher(t, b, req.RequestID, "reg-a")
	if err := b.RevokeVoucher(v.VoucherID); err != nil {
		t.Fatalf("RevokeVoucher failed: %v", err)
	}
	if err := b.RevokeVoucher(v.VoucherID); err != nil {
		t.Fatalf("idempotent RevokeVoucher failed: %v", err)
	}
	if _, err := b.RedeemVoucher(v.VoucherID, "device-1", req.Nonce); !errors.Is(err, impl.ErrVoucherRevoked) {
		t.Fatalf("revoked redeem error = %v, want ErrVoucherRevoked", err)
	}
	if _, err := b.PresentVoucher(v.VoucherID); !errors.Is(err, impl.ErrVoucherRevoked) {
		t.Fatalf("revoked present error = %v, want ErrVoucherRevoked", err)
	}
	next := mustRequest(t, b, "device-1")
	if next.RequestID == req.RequestID {
		t.Fatal("request after revocation reused the old request id")
	}
	if stats := b.Stats(); stats.Revoked != 1 || stats.PendingRequests != 1 {
		t.Fatalf("stats = %+v, want one revoked voucher and one pending request", stats)
	}
}

func TestRedeemVoucherRejectsInvalidInputs(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	req := mustRequest(t, b, "device-1")
	v := mustIssueVoucher(t, b, req.RequestID, "reg-a")
	if _, err := b.RedeemVoucher("voucher-missing", "device-1", req.Nonce); !errors.Is(err, impl.ErrVoucherNotFound) {
		t.Fatalf("unknown voucher error = %v, want ErrVoucherNotFound", err)
	}
	if _, err := b.RedeemVoucher("", "device-1", req.Nonce); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank voucher error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.RedeemVoucher(v.VoucherID, " ", req.Nonce); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank device error = %v, want ErrInvalidRequest", err)
	}
	if _, err := b.RedeemVoucher(v.VoucherID, "device-1", " "); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank nonce error = %v, want ErrInvalidRequest", err)
	}
	stored, ok := b.VoucherState(v.VoucherID)
	if !ok || stored.State != "issued" {
		t.Fatalf("voucher after rejected inputs = %+v/%v, want issued", stored, ok)
	}
}

func TestConcurrentRequestBudgetIsAtomic(t *testing.T) {
	const budget = 8
	const workers = 32
	b := newVoucherFlow(impl.VoucherConfig{VoucherTTL: 20 * time.Minute, MaxOutstandingRequests: budget})
	var wg sync.WaitGroup
	errs := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			_, err := b.RequestBootstrap(fmt.Sprintf("device-%02d", index))
			errs <- err
		}(i)
	}
	wg.Wait()
	close(errs)
	created := 0
	rejected := 0
	for err := range errs {
		switch {
		case err == nil:
			created++
		case errors.Is(err, impl.ErrRequestBudget):
			rejected++
		default:
			t.Fatalf("unexpected request error = %v", err)
		}
	}
	if created != budget || rejected != workers-budget {
		t.Fatalf("created/rejected = %d/%d, want %d/%d", created, rejected, budget, workers-budget)
	}
	if stats := b.Stats(); stats.Requests != budget || stats.PendingRequests != budget {
		t.Fatalf("stats after concurrent requests = %+v, want %d pending requests", stats, budget)
	}
}

func TestSnapshotRestorePreservesCountersAndStates(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	mustRegistrar(t, b, "reg-b", "key-b")
	req1 := mustRequest(t, b, "device-1")
	v1 := mustIssueVoucher(t, b, req1.RequestID, "reg-a")
	cert1 := mustRedeem(t, b, v1.VoucherID, "device-1", req1.Nonce)
	req2 := mustRequest(t, b, "device-2")
	v2 := mustIssueVoucher(t, b, req2.RequestID, "reg-b")
	if err := b.RevokeVoucher(v2.VoucherID); err != nil {
		t.Fatalf("RevokeVoucher failed: %v", err)
	}
	before := b.Stats()
	data, err := b.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newVoucherFlow(impl.VoucherConfig{VoucherTTL: time.Minute, MaxOutstandingRequests: 1})
	restored.SetNow(voucherNow.Add(time.Minute))
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if got := restored.Stats(); got != before {
		t.Fatalf("restored stats = %+v, want %+v", got, before)
	}
	cert, ok := restored.Certificate("device-1")
	if !ok || cert.Serial != cert1.Serial || cert.VoucherID != v1.VoucherID {
		t.Fatalf("restored certificate = %+v/%v, want %q", cert, ok, cert1.Serial)
	}
	if v, ok := restored.VoucherState(v2.VoucherID); !ok || v.State != "revoked" {
		t.Fatalf("restored revoked voucher = %+v/%v, want revoked", v, ok)
	}
	req3 := mustRequest(t, restored, "device-3")
	if req3.RequestID == req1.RequestID || req3.RequestID == req2.RequestID {
		t.Fatalf("request id after restore = %q, want a fresh id", req3.RequestID)
	}
	v3 := mustIssueVoucher(t, restored, req3.RequestID, "reg-a")
	if v3.VoucherID == v1.VoucherID || v3.VoucherID == v2.VoucherID {
		t.Fatalf("voucher id after restore = %q, want a fresh id", v3.VoucherID)
	}
	cert3 := mustRedeem(t, restored, v3.VoucherID, "device-3", req3.Nonce)
	if cert3.Serial == cert1.Serial {
		t.Fatalf("certificate serial after restore = %q, want a fresh serial", cert3.Serial)
	}
	if stats := restored.Stats(); stats.Certificates != 2 || stats.Redeemed != 2 {
		t.Fatalf("stats after restore work = %+v, want two certificates", stats)
	}
}

func TestRestoreRejectsMalformedAndKeepsState(t *testing.T) {
	b := newVoucherFlow(voucherConfig())
	mustRegistrar(t, b, "reg-a", "key-a")
	req := mustRequest(t, b, "device-1")
	before := b.Stats()
	if err := b.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore([]byte("not-a-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := b.Restore([]byte("{}")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("empty object restore error = %v, want ErrBadSnapshot", err)
	}
	if after := b.Stats(); after != before {
		t.Fatalf("stats after bad restore = %+v, want %+v", after, before)
	}
	if _, err := b.RequestBootstrap("device-1"); !errors.Is(err, impl.ErrRequestPending) {
		t.Fatalf("pending request after bad restore error = %v, want ErrRequestPending", err)
	}
	v := mustIssueVoucher(t, b, req.RequestID, "reg-a")
	if v.DeviceID != "device-1" {
		t.Fatalf("voucher after bad restore = %+v, want device-1", v)
	}
}
