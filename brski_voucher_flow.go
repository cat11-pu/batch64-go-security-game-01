package task

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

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

const (
	requestStatePending  = "pending"
	requestStateRedeemed = "redeemed"
	requestStateRevoked  = "revoked"
	requestStateExpired  = "expired"

	voucherStateIssued    = "issued"
	voucherStatePresented = "presented"
	voucherStateRedeemed  = "redeemed"
	voucherStateRevoked   = "revoked"
	voucherStateExpired   = "expired"

	snapshotKind    = "brski-voucher-flow"
	snapshotVersion = 1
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

type issuedCertificate struct {
	certificate DeviceCertificate
	sequence    int
}

type certificateSnapshot struct {
	Certificate DeviceCertificate `json:"certificate"`
	Sequence    int               `json:"sequence"`
}

type flowSnapshot struct {
	Kind           string                `json:"kind"`
	Version        int                   `json:"version"`
	Registrars     map[string]string     `json:"registrars"`
	Requests       []BootstrapRequest    `json:"requests"`
	Vouchers       []Voucher             `json:"vouchers"`
	Certificates   []certificateSnapshot `json:"certificates"`
	RequestSeq     int                   `json:"request_seq"`
	VoucherSeq     int                   `json:"voucher_seq"`
	CertificateSeq int                   `json:"certificate_seq"`
}

// BrskiVoucherFlow owns registrars, bootstrap requests, vouchers and device
// certificates.
type BrskiVoucherFlow struct {
	cfg VoucherConfig
	now time.Time

	mu sync.RWMutex

	registrars map[string]string

	requests       map[string]*BootstrapRequest
	requestVoucher map[string]string
	deviceOpen     map[string]string

	vouchers           map[string]*Voucher
	certificates       map[string]issuedCertificate
	deviceCertificates map[string]DeviceCertificate

	requestSeq     int
	voucherSeq     int
	certificateSeq int
}

// NewBrskiVoucherFlow builds an empty onboarding flow with the given voucher
// lifetime and outstanding request bound.
func NewBrskiVoucherFlow(cfg VoucherConfig) *BrskiVoucherFlow {
	return &BrskiVoucherFlow{
		cfg:                cfg,
		now:                time.Now(),
		registrars:         make(map[string]string),
		requests:           make(map[string]*BootstrapRequest),
		requestVoucher:     make(map[string]string),
		deviceOpen:         make(map[string]string),
		vouchers:           make(map[string]*Voucher),
		certificates:       make(map[string]issuedCertificate),
		deviceCertificates: make(map[string]DeviceCertificate),
	}
}

// Config returns the limits the flow was built with.
func (b *BrskiVoucherFlow) Config() VoucherConfig {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.cfg
}

// SetNow moves the module clock used for voucher expiry.
func (b *BrskiVoucherFlow) SetNow(now time.Time) {
	b.mu.Lock()
	b.now = now
	b.mu.Unlock()
}

// RegisterRegistrar records one registrar and its signing material.
func (b *BrskiVoucherFlow) RegisterRegistrar(registrarID, signingKey string) error {
	if strings.TrimSpace(registrarID) == "" || strings.TrimSpace(signingKey) == "" {
		return ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	if _, ok := b.registrars[registrarID]; ok {
		return ErrRegistrarExists
	}
	b.registrars[registrarID] = signingKey
	return nil
}

// RequestBootstrap creates one device bootstrap request.
func (b *BrskiVoucherFlow) RequestBootstrap(deviceID string) (BootstrapRequest, error) {
	if strings.TrimSpace(deviceID) == "" {
		return BootstrapRequest{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.expireAllLocked()

	if requestID := b.deviceOpen[deviceID]; requestID != "" {
		if request, ok := b.requests[requestID]; ok && request.State == requestStatePending {
			return BootstrapRequest{}, ErrRequestPending
		}
		delete(b.deviceOpen, deviceID)
	}

	if b.cfg.MaxOutstandingRequests > 0 && b.pendingRequestCountLocked() >= b.cfg.MaxOutstandingRequests {
		return BootstrapRequest{}, ErrRequestBudget
	}

	b.requestSeq++
	request := &BootstrapRequest{
		RequestID: fmt.Sprintf("request-%d", b.requestSeq),
		DeviceID:  deviceID,
		Nonce:     fmt.Sprintf("nonce-%d", b.requestSeq),
		CreatedAt: b.now,
		State:     requestStatePending,
	}
	b.requests[request.RequestID] = request
	b.deviceOpen[deviceID] = request.RequestID

	return *request, nil
}

// IssueVoucher issues one voucher for a pending bootstrap request.
func (b *BrskiVoucherFlow) IssueVoucher(requestID, registrarID string) (Voucher, error) {
	if strings.TrimSpace(requestID) == "" || strings.TrimSpace(registrarID) == "" {
		return Voucher{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	b.expireAllLocked()

	request, ok := b.requests[requestID]
	if !ok {
		return Voucher{}, ErrRequestNotFound
	}
	if request.State == requestStateRedeemed {
		return Voucher{}, ErrRequestConsumed
	}
	if _, ok := b.requestVoucher[requestID]; ok {
		return Voucher{}, ErrVoucherExists
	}
	if request.State != requestStatePending {
		return Voucher{}, ErrRequestConsumed
	}

	signingKey, ok := b.registrars[registrarID]
	if !ok {
		return Voucher{}, ErrRegistrarNotFound
	}

	b.voucherSeq++
	voucher := &Voucher{
		VoucherID:   fmt.Sprintf("voucher-%d", b.voucherSeq),
		RequestID:   request.RequestID,
		DeviceID:    request.DeviceID,
		RegistrarID: registrarID,
		Nonce:       request.Nonce,
		IssuedAt:    b.now,
		ExpiresAt:   b.now.Add(b.cfg.VoucherTTL),
		State:       voucherStateIssued,
	}
	voucher.Signature = signVoucher(signingKey, *voucher)

	b.vouchers[voucher.VoucherID] = voucher
	b.requestVoucher[request.RequestID] = voucher.VoucherID

	return *voucher, nil
}

// PresentVoucher moves an issued voucher to the presented state.
func (b *BrskiVoucherFlow) PresentVoucher(voucherID string) (Voucher, error) {
	if strings.TrimSpace(voucherID) == "" {
		return Voucher{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	voucher, ok := b.vouchers[voucherID]
	if !ok {
		return Voucher{}, ErrVoucherNotFound
	}

	switch voucher.State {
	case voucherStateRedeemed:
		return Voucher{}, ErrVoucherRedeemed
	case voucherStateRevoked:
		return Voucher{}, ErrVoucherRevoked
	}
	if b.expireVoucherLocked(voucher) {
		return Voucher{}, ErrVoucherExpired
	}

	switch voucher.State {
	case voucherStatePresented:
		return *voucher, nil
	case voucherStateIssued:
		voucher.State = voucherStatePresented
		return *voucher, nil
	default:
		return Voucher{}, ErrVoucherNotFound
	}
}

// RedeemVoucher exchanges one voucher for a device certificate.
func (b *BrskiVoucherFlow) RedeemVoucher(voucherID, deviceID, nonce string) (DeviceCertificate, error) {
	if strings.TrimSpace(voucherID) == "" || strings.TrimSpace(deviceID) == "" || strings.TrimSpace(nonce) == "" {
		return DeviceCertificate{}, ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	voucher, ok := b.vouchers[voucherID]
	if !ok {
		return DeviceCertificate{}, ErrVoucherNotFound
	}
	if b.expireVoucherLocked(voucher) {
		return DeviceCertificate{}, ErrVoucherExpired
	}
	if voucher.State == voucherStateRevoked {
		return DeviceCertificate{}, ErrVoucherRevoked
	}
	if voucher.State == voucherStateRedeemed {
		return DeviceCertificate{}, ErrVoucherRedeemed
	}
	if voucher.DeviceID != deviceID {
		return DeviceCertificate{}, ErrDeviceMismatch
	}
	if voucher.Nonce != nonce {
		return DeviceCertificate{}, ErrNonceMismatch
	}

	b.certificateSeq++
	serial := fmt.Sprintf("certificate-%d", b.certificateSeq)
	certificate := DeviceCertificate{
		Serial:      serial,
		DeviceID:    voucher.DeviceID,
		VoucherID:   voucher.VoucherID,
		RegistrarID: voucher.RegistrarID,
		IssuedAt:    b.now,
		Fingerprint: certificateFingerprint(serial, *voucher, b.now),
	}

	voucher.State = voucherStateRedeemed
	if request, ok := b.requests[voucher.RequestID]; ok {
		request.State = requestStateRedeemed
		if b.deviceOpen[request.DeviceID] == request.RequestID {
			delete(b.deviceOpen, request.DeviceID)
		}
	}

	b.certificates[certificate.VoucherID] = issuedCertificate{
		certificate: certificate,
		sequence:    b.certificateSeq,
	}
	b.deviceCertificates[certificate.DeviceID] = certificate

	return certificate, nil
}

// VerifyVoucher verifies the signature of one presented voucher.
func (b *BrskiVoucherFlow) VerifyVoucher(v Voucher) error {
	b.mu.RLock()
	defer b.mu.RUnlock()

	signingKey, ok := b.registrars[v.RegistrarID]
	if !ok {
		return ErrRegistrarNotFound
	}

	want := signVoucher(signingKey, v)
	if subtle.ConstantTimeCompare([]byte(want), []byte(v.Signature)) != 1 {
		return ErrSignatureInvalid
	}
	return nil
}

// RevokeVoucher revokes one voucher that has not been redeemed.
func (b *BrskiVoucherFlow) RevokeVoucher(voucherID string) error {
	if strings.TrimSpace(voucherID) == "" {
		return ErrInvalidRequest
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	voucher, ok := b.vouchers[voucherID]
	if !ok {
		return ErrVoucherNotFound
	}

	switch voucher.State {
	case voucherStateRedeemed:
		return ErrVoucherRedeemed
	case voucherStateRevoked:
		return nil
	}
	if b.expireVoucherLocked(voucher) {
		return ErrVoucherExpired
	}
	if voucher.State != voucherStateIssued && voucher.State != voucherStatePresented {
		return ErrVoucherNotFound
	}

	voucher.State = voucherStateRevoked
	if request, ok := b.requests[voucher.RequestID]; ok {
		request.State = requestStateRevoked
		if b.deviceOpen[request.DeviceID] == request.RequestID {
			delete(b.deviceOpen, request.DeviceID)
		}
	}
	return nil
}

// VoucherState returns one voucher.
func (b *BrskiVoucherFlow) VoucherState(voucherID string) (Voucher, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()

	voucher, ok := b.vouchers[voucherID]
	if !ok {
		return Voucher{}, false
	}
	b.expireVoucherLocked(voucher)
	return *voucher, true
}

// Certificate returns the certificate issued to one device.
func (b *BrskiVoucherFlow) Certificate(deviceID string) (DeviceCertificate, bool) {
	b.mu.RLock()
	defer b.mu.RUnlock()

	// There is only one device identity, but a device can legitimately onboard
	// again after a previous request has been consumed. Keep its newest
	// certificate in the lookup index.
	certificate, ok := b.deviceCertificates[deviceID]
	return certificate, ok
}

// Stats reports registrars, requests, vouchers and certificates.
func (b *BrskiVoucherFlow) Stats() VoucherStats {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.expireAllLocked()

	stats := VoucherStats{
		Registrars:   len(b.registrars),
		Requests:     len(b.requests),
		Vouchers:     len(b.vouchers),
		Certificates: len(b.certificates),
	}
	for _, request := range b.requests {
		if request.State == requestStatePending {
			stats.PendingRequests++
		}
	}
	for _, voucher := range b.vouchers {
		switch voucher.State {
		case voucherStateRedeemed:
			stats.Redeemed++
		case voucherStateRevoked:
			stats.Revoked++
		}
	}
	return stats
}

// Snapshot exports registrars, requests, vouchers, certificates and counters.
func (b *BrskiVoucherFlow) Snapshot() ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.expireAllLocked()

	requests := make([]BootstrapRequest, 0, len(b.requests))
	for _, request := range b.requests {
		requests = append(requests, *request)
	}
	sort.Slice(requests, func(i, j int) bool { return requests[i].RequestID < requests[j].RequestID })

	vouchers := make([]Voucher, 0, len(b.vouchers))
	for _, voucher := range b.vouchers {
		vouchers = append(vouchers, *voucher)
	}
	sort.Slice(vouchers, func(i, j int) bool { return vouchers[i].VoucherID < vouchers[j].VoucherID })

	certificates := make([]certificateSnapshot, 0, len(b.certificates))
	for _, certificate := range b.certificates {
		certificates = append(certificates, certificateSnapshot{
			Certificate: certificate.certificate,
			Sequence:    certificate.sequence,
		})
	}
	sort.Slice(certificates, func(i, j int) bool {
		if certificates[i].Sequence != certificates[j].Sequence {
			return certificates[i].Sequence < certificates[j].Sequence
		}
		return certificates[i].Certificate.Serial < certificates[j].Certificate.Serial
	})

	registrars := make(map[string]string, len(b.registrars))
	for registrarID, signingKey := range b.registrars {
		registrars[registrarID] = signingKey
	}

	data, err := json.Marshal(flowSnapshot{
		Kind:           snapshotKind,
		Version:        snapshotVersion,
		Registrars:     registrars,
		Requests:       requests,
		Vouchers:       vouchers,
		Certificates:   certificates,
		RequestSeq:     b.requestSeq,
		VoucherSeq:     b.voucherSeq,
		CertificateSeq: b.certificateSeq,
	})
	if err != nil {
		return nil, ErrBadSnapshot
	}
	return data, nil
}

// Restore replaces the whole onboarding state from a snapshot.
func (b *BrskiVoucherFlow) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var snapshot flowSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Kind != snapshotKind || snapshot.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Registrars == nil || snapshot.Requests == nil || snapshot.Vouchers == nil || snapshot.Certificates == nil {
		return ErrBadSnapshot
	}
	if snapshot.RequestSeq < 0 || snapshot.VoucherSeq < 0 || snapshot.CertificateSeq < 0 {
		return ErrBadSnapshot
	}
	if snapshot.RequestSeq < len(snapshot.Requests) ||
		snapshot.VoucherSeq < len(snapshot.Vouchers) ||
		snapshot.CertificateSeq < len(snapshot.Certificates) {
		return ErrBadSnapshot
	}

	registrars := make(map[string]string, len(snapshot.Registrars))
	for registrarID, signingKey := range snapshot.Registrars {
		if strings.TrimSpace(registrarID) == "" || strings.TrimSpace(signingKey) == "" {
			return ErrBadSnapshot
		}
		registrars[registrarID] = signingKey
	}

	requests := make(map[string]*BootstrapRequest, len(snapshot.Requests))
	deviceOpen := make(map[string]string)
	for _, saved := range snapshot.Requests {
		request := saved
		if request.RequestID == "" || request.DeviceID == "" || request.Nonce == "" {
			return ErrBadSnapshot
		}
		if !validRequestState(request.State) {
			return ErrBadSnapshot
		}
		if _, exists := requests[request.RequestID]; exists {
			return ErrBadSnapshot
		}
		if request.State == requestStatePending {
			if otherID := deviceOpen[request.DeviceID]; otherID != "" {
				return ErrBadSnapshot
			}
			deviceOpen[request.DeviceID] = request.RequestID
		}
		requests[request.RequestID] = &request
	}

	vouchers := make(map[string]*Voucher, len(snapshot.Vouchers))
	requestVoucher := make(map[string]string)
	for _, saved := range snapshot.Vouchers {
		voucher := saved
		if voucher.VoucherID == "" || voucher.RequestID == "" || voucher.DeviceID == "" ||
			voucher.RegistrarID == "" || voucher.Nonce == "" || voucher.Signature == "" {
			return ErrBadSnapshot
		}
		if !validVoucherState(voucher.State) {
			return ErrBadSnapshot
		}
		if _, exists := vouchers[voucher.VoucherID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := requestVoucher[voucher.RequestID]; exists {
			return ErrBadSnapshot
		}
		request, ok := requests[voucher.RequestID]
		if !ok || request.DeviceID != voucher.DeviceID || request.Nonce != voucher.Nonce {
			return ErrBadSnapshot
		}
		signingKey, ok := registrars[voucher.RegistrarID]
		if !ok || signVoucher(signingKey, voucher) != voucher.Signature {
			return ErrBadSnapshot
		}
		if !requestStateMatchesVoucher(request.State, voucher.State) {
			return ErrBadSnapshot
		}

		vouchers[voucher.VoucherID] = &voucher
		requestVoucher[voucher.RequestID] = voucher.VoucherID
	}

	for _, request := range requests {
		_, hasVoucher := requestVoucher[request.RequestID]
		if !hasVoucher && request.State != requestStatePending {
			return ErrBadSnapshot
		}
	}

	certificates := make(map[string]issuedCertificate, len(snapshot.Certificates))
	deviceCertificates := make(map[string]DeviceCertificate)
	maxCertificateSequence := 0
	seenSerials := make(map[string]struct{}, len(snapshot.Certificates))
	for _, saved := range snapshot.Certificates {
		if saved.Sequence <= 0 || saved.Sequence > snapshot.CertificateSeq {
			return ErrBadSnapshot
		}
		certificate := saved.Certificate
		if certificate.Serial == "" || certificate.DeviceID == "" || certificate.VoucherID == "" ||
			certificate.RegistrarID == "" || certificate.Fingerprint == "" {
			return ErrBadSnapshot
		}
		if _, exists := certificates[certificate.VoucherID]; exists {
			return ErrBadSnapshot
		}
		if _, exists := seenSerials[certificate.Serial]; exists {
			return ErrBadSnapshot
		}
		voucher, ok := vouchers[certificate.VoucherID]
		if !ok || voucher.State != voucherStateRedeemed ||
			voucher.DeviceID != certificate.DeviceID || voucher.RegistrarID != certificate.RegistrarID {
			return ErrBadSnapshot
		}

		record := issuedCertificate{certificate: certificate, sequence: saved.Sequence}
		certificates[certificate.VoucherID] = record
		seenSerials[certificate.Serial] = struct{}{}
		if saved.Sequence > maxCertificateSequence {
			maxCertificateSequence = saved.Sequence
		}
		if current, ok := deviceCertificates[certificate.DeviceID]; !ok || saved.Sequence > certificateSequenceFor(certificates, current) {
			deviceCertificates[certificate.DeviceID] = certificate
		}
	}
	if snapshot.CertificateSeq < maxCertificateSequence {
		return ErrBadSnapshot
	}

	b.mu.Lock()
	b.registrars = registrars
	b.requests = requests
	b.requestVoucher = requestVoucher
	b.deviceOpen = deviceOpen
	b.vouchers = vouchers
	b.certificates = certificates
	b.deviceCertificates = deviceCertificates
	b.requestSeq = snapshot.RequestSeq
	b.voucherSeq = snapshot.VoucherSeq
	b.certificateSeq = snapshot.CertificateSeq
	b.mu.Unlock()

	return nil
}

func (b *BrskiVoucherFlow) pendingRequestCountLocked() int {
	count := 0
	for _, request := range b.requests {
		if request.State == requestStatePending {
			count++
		}
	}
	return count
}

func (b *BrskiVoucherFlow) expireAllLocked() {
	for _, voucher := range b.vouchers {
		b.expireVoucherLocked(voucher)
	}
}

func (b *BrskiVoucherFlow) expireVoucherLocked(voucher *Voucher) bool {
	if voucher.State == voucherStateExpired {
		return true
	}
	if voucher.State != voucherStateIssued && voucher.State != voucherStatePresented {
		return false
	}
	if b.now.Before(voucher.ExpiresAt) {
		return false
	}

	voucher.State = voucherStateExpired
	if request, ok := b.requests[voucher.RequestID]; ok {
		request.State = requestStateExpired
		if b.deviceOpen[request.DeviceID] == request.RequestID {
			delete(b.deviceOpen, request.DeviceID)
		}
	}
	return true
}

func signVoucher(signingKey string, voucher Voucher) string {
	mac := hmac.New(sha256.New, []byte(signingKey))
	fields := []string{
		"brski-voucher-v1",
		voucher.VoucherID,
		voucher.RequestID,
		voucher.DeviceID,
		voucher.RegistrarID,
		voucher.Nonce,
		voucher.IssuedAt.UTC().Format(time.RFC3339Nano),
		voucher.ExpiresAt.UTC().Format(time.RFC3339Nano),
	}
	for _, field := range fields {
		_, _ = io.WriteString(mac, field)
		_, _ = io.WriteString(mac, "\x00")
	}
	return hex.EncodeToString(mac.Sum(nil))
}

func certificateFingerprint(serial string, voucher Voucher, issuedAt time.Time) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		"brski-certificate-v1",
		serial,
		voucher.VoucherID,
		voucher.DeviceID,
		voucher.RegistrarID,
		voucher.Signature,
		issuedAt.UTC().Format(time.RFC3339Nano),
	}, "\x00")))
	return hex.EncodeToString(sum[:])
}

func validRequestState(state string) bool {
	switch state {
	case requestStatePending, requestStateRedeemed, requestStateRevoked, requestStateExpired:
		return true
	default:
		return false
	}
}

func validVoucherState(state string) bool {
	switch state {
	case voucherStateIssued, voucherStatePresented, voucherStateRedeemed, voucherStateRevoked, voucherStateExpired:
		return true
	default:
		return false
	}
}

func requestStateMatchesVoucher(requestState, voucherState string) bool {
	switch voucherState {
	case voucherStateIssued, voucherStatePresented:
		return requestState == requestStatePending
	case voucherStateRedeemed:
		return requestState == requestStateRedeemed
	case voucherStateRevoked:
		return requestState == requestStateRevoked
	case voucherStateExpired:
		return requestState == requestStateExpired
	default:
		return false
	}
}

func certificateSequenceFor(certificates map[string]issuedCertificate, certificate DeviceCertificate) int {
	if record, ok := certificates[certificate.VoucherID]; ok {
		return record.sequence
	}
	return 0
}
