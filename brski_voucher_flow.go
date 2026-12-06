package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering registrars, requesting bootstrap, issuing
// and redeeming vouchers.
var (
	ErrInvalidRequest    = errors.New("invalid request")
	ErrRegistrarExists   = errors.New("registrar already registered")
	ErrRegistrarNotFound = errors.New("registrar not found")
	ErrRequestPending    = errors.New("bootstrap request already pending")
	ErrRequestNotFound   = errors.New("bootstrap request not found")
	ErrRequestConsumed   = errors.New("bootstrap request already consumed")
	ErrRequestBudget     = errors.New("bootstrap request budget exhausted")
	ErrVoucherExists     = errors.New("voucher already issued for request")
	ErrVoucherNotFound   = errors.New("voucher not found")
	ErrVoucherRedeemed   = errors.New("voucher already redeemed")
	ErrVoucherRevoked    = errors.New("voucher revoked")
	ErrVoucherExpired    = errors.New("voucher expired")
	ErrDeviceMismatch    = errors.New("voucher device mismatch")
	ErrNonceMismatch     = errors.New("voucher nonce mismatch")
	ErrSignatureInvalid  = errors.New("voucher signature invalid")
	ErrBadSnapshot       = errors.New("malformed voucher snapshot")
)

// VoucherConfig carries the voucher lifetime and the bound on outstanding
// bootstrap requests. A non-positive request bound means no bound.
type VoucherConfig struct {
	VoucherTTL             time.Duration
	MaxOutstandingRequests int
}

// BootstrapRequest is one device request for onboarding.
type BootstrapRequest struct {
	RequestID string
	DeviceID  string
	Nonce     string
	CreatedAt time.Time
	State     string
}

// Voucher is one registrar issued onboarding credential.
type Voucher struct {
	VoucherID   string
	RequestID   string
	DeviceID    string
	RegistrarID string
	Nonce       string
	IssuedAt    time.Time
	ExpiresAt   time.Time
	Signature   string
	State       string
}

// DeviceCertificate is the certificate produced by one successful redemption.
type DeviceCertificate struct {
	Serial      string
	DeviceID    string
	VoucherID   string
	RegistrarID string
	IssuedAt    time.Time
	Fingerprint string
}

// VoucherStats reports the onboarding flow occupancy.
type VoucherStats struct {
	Registrars      int
	Requests        int
	PendingRequests int
	Vouchers        int
	Redeemed        int
	Revoked         int
	Certificates    int
}

// BrskiVoucherFlow owns registrars, bootstrap requests, vouchers and device
// certificates.
type BrskiVoucherFlow struct {
	cfg VoucherConfig
	now time.Time
	mu  sync.Mutex
}

// NewBrskiVoucherFlow builds an empty onboarding flow with the given voucher
// lifetime and outstanding request bound.
func NewBrskiVoucherFlow(cfg VoucherConfig) *BrskiVoucherFlow {
	return &BrskiVoucherFlow{cfg: cfg}
}

// Config returns the limits the flow was built with.
func (b *BrskiVoucherFlow) Config() VoucherConfig {
	return b.cfg
}

// SetNow moves the module clock used for voucher expiry.
func (b *BrskiVoucherFlow) SetNow(now time.Time) {
	b.now = now
}

// RegisterRegistrar records one registrar and its signing material.
func (b *BrskiVoucherFlow) RegisterRegistrar(registrarID, signingKey string) error {
	return errNotImplemented
}

// RequestBootstrap creates one device bootstrap request.
func (b *BrskiVoucherFlow) RequestBootstrap(deviceID string) (BootstrapRequest, error) {
	return BootstrapRequest{}, errNotImplemented
}

// IssueVoucher issues one voucher for a pending bootstrap request.
func (b *BrskiVoucherFlow) IssueVoucher(requestID, registrarID string) (Voucher, error) {
	return Voucher{}, errNotImplemented
}

// PresentVoucher moves an issued voucher to the presented state.
func (b *BrskiVoucherFlow) PresentVoucher(voucherID string) (Voucher, error) {
	return Voucher{}, errNotImplemented
}

// RedeemVoucher exchanges one voucher for a device certificate.
func (b *BrskiVoucherFlow) RedeemVoucher(voucherID, deviceID, nonce string) (DeviceCertificate, error) {
	return DeviceCertificate{}, errNotImplemented
}

// VerifyVoucher verifies the signature of one presented voucher.
func (b *BrskiVoucherFlow) VerifyVoucher(v Voucher) error {
	return errNotImplemented
}

// RevokeVoucher revokes one voucher that has not been redeemed.
func (b *BrskiVoucherFlow) RevokeVoucher(voucherID string) error {
	return errNotImplemented
}

// VoucherState returns one voucher.
func (b *BrskiVoucherFlow) VoucherState(voucherID string) (Voucher, bool) {
	return Voucher{}, false
}

// Certificate returns the certificate issued to one device.
func (b *BrskiVoucherFlow) Certificate(deviceID string) (DeviceCertificate, bool) {
	return DeviceCertificate{}, false
}

// Stats reports registrars, requests, vouchers and certificates.
func (b *BrskiVoucherFlow) Stats() VoucherStats {
	return VoucherStats{}
}

// Snapshot exports registrars, requests, vouchers, certificates and counters.
func (b *BrskiVoucherFlow) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole onboarding state from a snapshot.
func (b *BrskiVoucherFlow) Restore(data []byte) error {
	return errNotImplemented
}
