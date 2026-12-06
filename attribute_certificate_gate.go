package task

import (
	"errors"
	"sync"
	"time"
)

var errNotImplemented = errors.New("not implemented")

// Errors reported while registering certificates and admitting holders.
var (
	ErrInvalidRequest      = errors.New("invalid request")
	ErrCertificateExists   = errors.New("certificate already registered")
	ErrCertificateNotFound = errors.New("certificate not found")
	ErrCertificateBudget   = errors.New("certificate budget exhausted")
	ErrProofMissing        = errors.New("holder proof missing")
	ErrHolderMismatch      = errors.New("holder proof does not match certificate")
	ErrProofRejected       = errors.New("holder proof verification failed")
	ErrIssuerUntrusted     = errors.New("issuer not in the trusted set")
	ErrIssuerRevoked       = errors.New("issuer revoked")
	ErrNotYetValid         = errors.New("certificate not yet valid")
	ErrExpired             = errors.New("certificate expired")
	ErrRevoked             = errors.New("certificate revoked")
	ErrBadSnapshot         = errors.New("malformed certificate gate snapshot")
)

// Attribute is one declared name/value pair.
type Attribute struct {
	Name  string
	Value string
}

// Certificate is one attribute certificate as registered by its issuer.
type Certificate struct {
	Serial     string
	HolderID   string
	HolderKey  string
	Issuer     string
	Attributes []Attribute
	NotBefore  time.Time
	NotAfter   time.Time
}

// HolderProof is the proof presented by the holder at admission time.
type HolderProof struct {
	HolderID  string
	HolderKey string
	Nonce     string
	Proof     string
}

// VerifyFunc checks a holder proof against the certificate binding.
type VerifyFunc func(proof HolderProof, cert Certificate) bool

// GateConfig carries the certificate bound, the trusted issuer set and the
// proof check. A non-positive MaxCertificates means no bound; a nil Verify
// function rejects every admission.
type GateConfig struct {
	MaxCertificates int
	TrustedIssuers  []string
	Verify          VerifyFunc
}

// GateDecision is the outcome of one admission. Attributes are copied from the
// certificate in declared order.
type GateDecision struct {
	Granted    bool
	Serial     string
	HolderID   string
	Attributes []Attribute
	Reason     string
}

// GateStats reports registered certificates and decision counters.
type GateStats struct {
	Certificates   int
	Accepted       int
	Rejected       int
	Revoked        int
	RevokedIssuers int
}

// AttributeCertificateGate owns registered certificates, revocation state and
// the issuer trust set.
type AttributeCertificateGate struct {
	cfg GateConfig
	now time.Time
	mu  sync.Mutex
}

// NewAttributeCertificateGate builds an empty gate with the given trust set.
func NewAttributeCertificateGate(cfg GateConfig) *AttributeCertificateGate {
	return &AttributeCertificateGate{cfg: cfg}
}

// Config returns the limits and trust set the gate was built with.
func (g *AttributeCertificateGate) Config() GateConfig {
	return g.cfg
}

// SetNow moves the module clock used for validity checks.
func (g *AttributeCertificateGate) SetNow(now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = now
}

// RegisterCertificate stores one certificate. The serial must be unused, the
// attributes non-empty and the validity window must end after the clock.
func (g *AttributeCertificateGate) RegisterCertificate(cert Certificate) error {
	return errNotImplemented
}

// RevokeCertificate marks one registered certificate as revoked.
func (g *AttributeCertificateGate) RevokeCertificate(serial string) error {
	return errNotImplemented
}

// RevokeIssuer marks one issuer as revoked for every certificate it signed.
func (g *AttributeCertificateGate) RevokeIssuer(issuer string) error {
	return errNotImplemented
}

// Admit checks the holder proof, issuer trust, validity window and revocation
// state, then releases the declared attributes.
func (g *AttributeCertificateGate) Admit(serial string, proof HolderProof) (GateDecision, error) {
	return GateDecision{}, errNotImplemented
}

// Lookup returns one registered certificate.
func (g *AttributeCertificateGate) Lookup(serial string) (Certificate, bool) {
	return Certificate{}, false
}

// Stats reports certificate counts, decisions and revocations.
func (g *AttributeCertificateGate) Stats() GateStats {
	return GateStats{}
}

// Snapshot exports certificates, revocation state and counters.
func (g *AttributeCertificateGate) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole gate state from a snapshot.
func (g *AttributeCertificateGate) Restore(data []byte) error {
	return errNotImplemented
}
