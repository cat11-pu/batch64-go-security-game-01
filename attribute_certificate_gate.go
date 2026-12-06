package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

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

type certificateRecord struct {
	certificate Certificate
	revoked     bool
}

const (
	gateSnapshotMagic   = "gsb.attribute-certificate-gate.v1"
	gateSnapshotVersion = 1
)

type gateSnapshotCertificate struct {
	Certificate Certificate `json:"certificate"`
	Revoked     bool        `json:"revoked"`
}

type gateSnapshot struct {
	Magic          string                    `json:"magic"`
	Version        int                       `json:"version"`
	Now            time.Time                 `json:"now"`
	Certificates   []gateSnapshotCertificate `json:"certificates"`
	RevokedIssuers []string                  `json:"revoked_issuers"`
	Accepted       int                       `json:"accepted"`
	Rejected       int                       `json:"rejected"`
}

// AttributeCertificateGate owns registered certificates, revocation state and
// the issuer trust set.
type AttributeCertificateGate struct {
	cfg GateConfig
	now time.Time

	mu               sync.Mutex
	certificates     map[string]*certificateRecord
	certificateOrder []string
	trustedIssuers   map[string]struct{}
	revokedIssuers   map[string]struct{}
	accepted         int
	rejected         int
}

// NewAttributeCertificateGate builds an empty gate with the given trust set.
func NewAttributeCertificateGate(cfg GateConfig) *AttributeCertificateGate {
	cfg.TrustedIssuers = append([]string(nil), cfg.TrustedIssuers...)
	trustedIssuers := make(map[string]struct{}, len(cfg.TrustedIssuers))
	for _, issuer := range cfg.TrustedIssuers {
		trustedIssuers[issuer] = struct{}{}
	}
	return &AttributeCertificateGate{
		cfg:            cfg,
		now:            time.Now(),
		certificates:   make(map[string]*certificateRecord),
		trustedIssuers: trustedIssuers,
		revokedIssuers: make(map[string]struct{}),
	}
}

// Config returns the limits and trust set the gate was built with.
func (g *AttributeCertificateGate) Config() GateConfig {
	cfg := g.cfg
	cfg.TrustedIssuers = append([]string(nil), g.cfg.TrustedIssuers...)
	return cfg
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
	g.mu.Lock()
	defer g.mu.Unlock()

	if !validCertificateFields(cert) || !cert.NotAfter.After(g.now) {
		return ErrInvalidRequest
	}
	if _, exists := g.certificates[cert.Serial]; exists {
		return ErrCertificateExists
	}
	if g.cfg.MaxCertificates > 0 && len(g.certificates) >= g.cfg.MaxCertificates {
		return ErrCertificateBudget
	}

	g.certificates[cert.Serial] = &certificateRecord{certificate: cloneCertificate(cert)}
	g.certificateOrder = append(g.certificateOrder, cert.Serial)
	return nil
}

// RevokeCertificate marks one registered certificate as revoked.
func (g *AttributeCertificateGate) RevokeCertificate(serial string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.certificates[serial]
	if !ok {
		return ErrCertificateNotFound
	}
	record.revoked = true
	return nil
}

// RevokeIssuer marks one issuer as revoked for every certificate it signed.
func (g *AttributeCertificateGate) RevokeIssuer(issuer string) error {
	if strings.TrimSpace(issuer) == "" {
		return ErrInvalidRequest
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.revokedIssuers[issuer] = struct{}{}
	return nil
}

// Admit checks the holder proof, issuer trust, validity window and revocation
// state, then releases the declared attributes.
func (g *AttributeCertificateGate) Admit(serial string, proof HolderProof) (GateDecision, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	reject := func(err error) (GateDecision, error) {
		g.rejected++
		return GateDecision{}, err
	}

	record, ok := g.certificates[serial]
	if !ok {
		return reject(ErrCertificateNotFound)
	}
	cert := cloneCertificate(record.certificate)

	if strings.TrimSpace(proof.HolderID) == "" ||
		strings.TrimSpace(proof.HolderKey) == "" ||
		strings.TrimSpace(proof.Nonce) == "" ||
		strings.TrimSpace(proof.Proof) == "" {
		return reject(ErrProofMissing)
	}
	if proof.HolderID != cert.HolderID || proof.HolderKey != cert.HolderKey {
		return reject(ErrHolderMismatch)
	}
	if g.cfg.Verify == nil || !g.cfg.Verify(proof, cloneCertificate(cert)) {
		return reject(ErrProofRejected)
	}
	if _, trusted := g.trustedIssuers[cert.Issuer]; !trusted {
		return reject(ErrIssuerUntrusted)
	}
	if _, revoked := g.revokedIssuers[cert.Issuer]; revoked {
		return reject(ErrIssuerRevoked)
	}
	if g.now.Before(cert.NotBefore) {
		return reject(ErrNotYetValid)
	}
	if !g.now.Before(cert.NotAfter) {
		return reject(ErrExpired)
	}
	if record.revoked {
		return reject(ErrRevoked)
	}

	g.accepted++
	return GateDecision{
		Granted:    true,
		Serial:     cert.Serial,
		HolderID:   cert.HolderID,
		Attributes: cloneAttributes(cert.Attributes),
	}, nil
}

// Lookup returns one registered certificate.
func (g *AttributeCertificateGate) Lookup(serial string) (Certificate, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()

	record, ok := g.certificates[serial]
	if !ok {
		return Certificate{}, false
	}
	return cloneCertificate(record.certificate), true
}

// Stats reports certificate counts, decisions and revocations.
func (g *AttributeCertificateGate) Stats() GateStats {
	g.mu.Lock()
	defer g.mu.Unlock()

	stats := GateStats{
		Certificates:   len(g.certificates),
		Accepted:       g.accepted,
		Rejected:       g.rejected,
		RevokedIssuers: len(g.revokedIssuers),
	}
	for _, record := range g.certificates {
		if record.revoked {
			stats.Revoked++
		}
	}
	return stats
}

// Snapshot exports certificates, revocation state and counters.
func (g *AttributeCertificateGate) Snapshot() ([]byte, error) {
	g.mu.Lock()
	snapshot := gateSnapshot{
		Magic:          gateSnapshotMagic,
		Version:        gateSnapshotVersion,
		Now:            g.now,
		Certificates:   make([]gateSnapshotCertificate, 0, len(g.certificateOrder)),
		RevokedIssuers: make([]string, 0, len(g.revokedIssuers)),
		Accepted:       g.accepted,
		Rejected:       g.rejected,
	}
	for _, serial := range g.certificateOrder {
		record, ok := g.certificates[serial]
		if !ok {
			continue
		}
		snapshot.Certificates = append(snapshot.Certificates, gateSnapshotCertificate{
			Certificate: cloneCertificate(record.certificate),
			Revoked:     record.revoked,
		})
	}
	for issuer := range g.revokedIssuers {
		snapshot.RevokedIssuers = append(snapshot.RevokedIssuers, issuer)
	}
	g.mu.Unlock()

	sort.Strings(snapshot.RevokedIssuers)
	return json.Marshal(snapshot)
}

// Restore replaces the whole gate state from a snapshot.
func (g *AttributeCertificateGate) Restore(data []byte) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return ErrBadSnapshot
	}

	var snapshot gateSnapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return ErrBadSnapshot
	}
	if snapshot.Magic != gateSnapshotMagic || snapshot.Version != gateSnapshotVersion {
		return ErrBadSnapshot
	}
	if snapshot.Accepted < 0 || snapshot.Rejected < 0 {
		return ErrBadSnapshot
	}

	certificates := make(map[string]*certificateRecord, len(snapshot.Certificates))
	order := make([]string, 0, len(snapshot.Certificates))
	for _, item := range snapshot.Certificates {
		if !validCertificateFields(item.Certificate) {
			return ErrBadSnapshot
		}
		if _, exists := certificates[item.Certificate.Serial]; exists {
			return ErrBadSnapshot
		}
		certificates[item.Certificate.Serial] = &certificateRecord{
			certificate: cloneCertificate(item.Certificate),
			revoked:     item.Revoked,
		}
		order = append(order, item.Certificate.Serial)
	}

	revokedIssuers := make(map[string]struct{}, len(snapshot.RevokedIssuers))
	for _, issuer := range snapshot.RevokedIssuers {
		if strings.TrimSpace(issuer) == "" {
			return ErrBadSnapshot
		}
		revokedIssuers[issuer] = struct{}{}
	}

	g.mu.Lock()
	defer g.mu.Unlock()
	g.now = snapshot.Now
	g.certificates = certificates
	g.certificateOrder = order
	g.revokedIssuers = revokedIssuers
	g.accepted = snapshot.Accepted
	g.rejected = snapshot.Rejected
	return nil
}

func validCertificateFields(cert Certificate) bool {
	if strings.TrimSpace(cert.Serial) == "" ||
		strings.TrimSpace(cert.HolderID) == "" ||
		strings.TrimSpace(cert.HolderKey) == "" ||
		strings.TrimSpace(cert.Issuer) == "" ||
		len(cert.Attributes) == 0 {
		return false
	}
	for _, attribute := range cert.Attributes {
		if strings.TrimSpace(attribute.Name) == "" || strings.TrimSpace(attribute.Value) == "" {
			return false
		}
	}
	return cert.NotAfter.After(cert.NotBefore)
}

func cloneCertificate(cert Certificate) Certificate {
	cert.Attributes = cloneAttributes(cert.Attributes)
	return cert
}

func cloneAttributes(attributes []Attribute) []Attribute {
	if attributes == nil {
		return nil
	}
	cloned := make([]Attribute, len(attributes))
	copy(cloned, attributes)
	return cloned
}
