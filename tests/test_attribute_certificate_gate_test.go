package task

import (
	"errors"
	"sync"
	"testing"
	"time"

	impl "gsb/batch64-go-safety-auth-19"
)

var gateNow = time.Date(2026, 9, 23, 11, 0, 0, 0, time.UTC)

func acceptHolderProof(proof impl.HolderProof, cert impl.Certificate) bool {
	return proof.Proof == "proof-ok" && proof.HolderID == cert.HolderID && proof.HolderKey == cert.HolderKey
}

func newGate(maxCertificates int, issuers []string) *impl.AttributeCertificateGate {
	g := impl.NewAttributeCertificateGate(impl.GateConfig{
		MaxCertificates: maxCertificates,
		TrustedIssuers:  issuers,
		Verify:          acceptHolderProof,
	})
	g.SetNow(gateNow)
	return g
}

func sampleCertificate(serial string) impl.Certificate {
	return impl.Certificate{
		Serial:    serial,
		HolderID:  "holder-1",
		HolderKey: "holder-key-1",
		Issuer:    "issuer-1",
		Attributes: []impl.Attribute{
			{Name: "role", Value: "auditor"},
			{Name: "zone", Value: "east"},
		},
		NotBefore: gateNow.Add(-time.Hour),
		NotAfter:  gateNow.Add(2 * time.Hour),
	}
}

func validHolderProof() impl.HolderProof {
	return impl.HolderProof{
		HolderID:  "holder-1",
		HolderKey: "holder-key-1",
		Nonce:     "nonce-1",
		Proof:     "proof-ok",
	}
}

func mustRegisterCertificate(t *testing.T, g *impl.AttributeCertificateGate, cert impl.Certificate) {
	t.Helper()
	if err := g.RegisterCertificate(cert); err != nil {
		t.Fatalf("RegisterCertificate(%q) failed: %v", cert.Serial, err)
	}
}

func mustAdmitHolder(t *testing.T, g *impl.AttributeCertificateGate, serial string, proof impl.HolderProof) impl.GateDecision {
	t.Helper()
	decision, err := g.Admit(serial, proof)
	if err != nil {
		t.Fatalf("Admit(%q) failed: %v", serial, err)
	}
	return decision
}

func TestRegisterCertificateValidatesFieldsAndBudget(t *testing.T) {
	g := newGate(1, []string{"issuer-1"})
	blankSerial := sampleCertificate(" ")
	if err := g.RegisterCertificate(blankSerial); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank serial error = %v, want ErrInvalidRequest", err)
	}
	blankHolder := sampleCertificate("cert-1")
	blankHolder.HolderID = ""
	if err := g.RegisterCertificate(blankHolder); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank holder error = %v, want ErrInvalidRequest", err)
	}
	blankKey := sampleCertificate("cert-1")
	blankKey.HolderKey = ""
	if err := g.RegisterCertificate(blankKey); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank holder key error = %v, want ErrInvalidRequest", err)
	}
	blankIssuer := sampleCertificate("cert-1")
	blankIssuer.Issuer = " "
	if err := g.RegisterCertificate(blankIssuer); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank issuer error = %v, want ErrInvalidRequest", err)
	}
	noAttributes := sampleCertificate("cert-1")
	noAttributes.Attributes = nil
	if err := g.RegisterCertificate(noAttributes); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("empty attributes error = %v, want ErrInvalidRequest", err)
	}
	blankAttribute := sampleCertificate("cert-1")
	blankAttribute.Attributes = []impl.Attribute{{Name: "role", Value: " "}}
	if err := g.RegisterCertificate(blankAttribute); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("blank attribute error = %v, want ErrInvalidRequest", err)
	}
	backwards := sampleCertificate("cert-1")
	backwards.NotAfter = backwards.NotBefore
	if err := g.RegisterCertificate(backwards); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("backwards window error = %v, want ErrInvalidRequest", err)
	}
	expired := sampleCertificate("cert-1")
	expired.NotAfter = gateNow
	if err := g.RegisterCertificate(expired); !errors.Is(err, impl.ErrInvalidRequest) {
		t.Fatalf("expired-at-registration error = %v, want ErrInvalidRequest", err)
	}
	if stats := g.Stats(); stats.Certificates != 0 {
		t.Fatalf("certificates after rejected registrations = %d, want 0", stats.Certificates)
	}
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	if err := g.RegisterCertificate(sampleCertificate("cert-2")); !errors.Is(err, impl.ErrCertificateBudget) {
		t.Fatalf("over-budget registration error = %v, want ErrCertificateBudget", err)
	}
	if stats := g.Stats(); stats.Certificates != 1 {
		t.Fatalf("certificates = %d, want 1", stats.Certificates)
	}
}

func TestRegisterCertificateRejectsDuplicateSerial(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	duplicate := sampleCertificate("cert-1")
	duplicate.HolderID = "holder-2"
	duplicate.HolderKey = "holder-key-2"
	if err := g.RegisterCertificate(duplicate); !errors.Is(err, impl.ErrCertificateExists) {
		t.Fatalf("duplicate serial error = %v, want ErrCertificateExists", err)
	}
	if stats := g.Stats(); stats.Certificates != 1 {
		t.Fatalf("certificates = %d, want 1", stats.Certificates)
	}
	cert, ok := g.Lookup("cert-1")
	if !ok || cert.HolderID != "holder-1" {
		t.Fatalf("Lookup = %+v/%v, want the original certificate", cert, ok)
	}
}

func TestAdmitRejectsMissingProof(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	decision, err := g.Admit("cert-1", impl.HolderProof{})
	if !errors.Is(err, impl.ErrProofMissing) {
		t.Fatalf("missing proof error = %v, want ErrProofMissing", err)
	}
	if decision.Granted || len(decision.Attributes) != 0 {
		t.Fatalf("decision = %+v, want no attributes released", decision)
	}
	partial := impl.HolderProof{HolderID: "holder-1", HolderKey: "holder-key-1", Nonce: "nonce-1"}
	if _, err := g.Admit("cert-1", partial); !errors.Is(err, impl.ErrProofMissing) {
		t.Fatalf("partial proof error = %v, want ErrProofMissing", err)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want two rejections", stats)
	}
}

func TestAdmitRejectsHolderMismatch(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	proof := validHolderProof()
	proof.HolderID = "holder-2"
	decision, err := g.Admit("cert-1", proof)
	if !errors.Is(err, impl.ErrHolderMismatch) {
		t.Fatalf("holder mismatch error = %v, want ErrHolderMismatch", err)
	}
	if decision.Granted || len(decision.Attributes) != 0 {
		t.Fatalf("decision = %+v, want no attributes released", decision)
	}
	if stats := g.Stats(); stats.Accepted != 0 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one rejection", stats)
	}
}

func TestAdmitRejectsProofVerificationFailure(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	proof := validHolderProof()
	proof.Proof = "proof-bad"
	if _, err := g.Admit("cert-1", proof); !errors.Is(err, impl.ErrProofRejected) {
		t.Fatalf("bad proof error = %v, want ErrProofRejected", err)
	}
	noVerifier := impl.NewAttributeCertificateGate(impl.GateConfig{TrustedIssuers: []string{"issuer-1"}})
	noVerifier.SetNow(gateNow)
	mustRegisterCertificate(t, noVerifier, sampleCertificate("cert-1"))
	if _, err := noVerifier.Admit("cert-1", validHolderProof()); !errors.Is(err, impl.ErrProofRejected) {
		t.Fatalf("nil verifier error = %v, want ErrProofRejected", err)
	}
}

func TestAdmitRejectsUntrustedIssuer(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	cert := sampleCertificate("cert-1")
	cert.Issuer = "issuer-2"
	mustRegisterCertificate(t, g, cert)
	if _, err := g.Admit("cert-1", validHolderProof()); !errors.Is(err, impl.ErrIssuerUntrusted) {
		t.Fatalf("untrusted issuer error = %v, want ErrIssuerUntrusted", err)
	}
	openGate := newGate(0, nil)
	mustRegisterCertificate(t, openGate, sampleCertificate("cert-1"))
	if _, err := openGate.Admit("cert-1", validHolderProof()); !errors.Is(err, impl.ErrIssuerUntrusted) {
		t.Fatalf("empty trust set error = %v, want ErrIssuerUntrusted", err)
	}
}

func TestAdmitRejectsBeforeValidityWindow(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	cert := sampleCertificate("cert-1")
	cert.NotBefore = gateNow.Add(30 * time.Minute)
	mustRegisterCertificate(t, g, cert)
	if _, err := g.Admit("cert-1", validHolderProof()); !errors.Is(err, impl.ErrNotYetValid) {
		t.Fatalf("early admission error = %v, want ErrNotYetValid", err)
	}
	g.SetNow(gateNow.Add(30 * time.Minute))
	decision := mustAdmitHolder(t, g, "cert-1", validHolderProof())
	if !decision.Granted || len(decision.Attributes) != 2 {
		t.Fatalf("decision at window start = %+v, want granted attributes", decision)
	}
}

func TestAdmitRejectsAtExpiry(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	cert := sampleCertificate("cert-1")
	cert.NotAfter = gateNow.Add(time.Hour)
	mustRegisterCertificate(t, g, cert)
	if decision := mustAdmitHolder(t, g, "cert-1", validHolderProof()); !decision.Granted {
		t.Fatalf("decision before expiry = %+v, want granted", decision)
	}
	g.SetNow(gateNow.Add(time.Hour))
	if _, err := g.Admit("cert-1", validHolderProof()); !errors.Is(err, impl.ErrExpired) {
		t.Fatalf("expiry instant error = %v, want ErrExpired", err)
	}
}

func TestAdmitReleasesAttributesInDeclaredOrder(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	cert := sampleCertificate("cert-1")
	cert.Attributes = []impl.Attribute{
		{Name: "role", Value: "auditor"},
		{Name: "clearance", Value: "secret"},
		{Name: "zone", Value: "east"},
	}
	mustRegisterCertificate(t, g, cert)
	decision := mustAdmitHolder(t, g, "cert-1", validHolderProof())
	if !decision.Granted || decision.Serial != "cert-1" || decision.HolderID != "holder-1" {
		t.Fatalf("decision = %+v, want the certificate identity", decision)
	}
	want := []impl.Attribute{
		{Name: "role", Value: "auditor"},
		{Name: "clearance", Value: "secret"},
		{Name: "zone", Value: "east"},
	}
	if len(decision.Attributes) != len(want) {
		t.Fatalf("attributes = %+v, want %d declared values", decision.Attributes, len(want))
	}
	for i := range want {
		if decision.Attributes[i] != want[i] {
			t.Fatalf("attribute %d = %+v, want %+v", i, decision.Attributes[i], want[i])
		}
	}
}

func TestRevokeCertificateBlocksAdmission(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	mustAdmitHolder(t, g, "cert-1", validHolderProof())
	if err := g.RevokeCertificate("cert-1"); err != nil {
		t.Fatalf("RevokeCertificate failed: %v", err)
	}
	if _, err := g.Admit("cert-1", validHolderProof()); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("admission after revocation error = %v, want ErrRevoked", err)
	}
	stats := g.Stats()
	if stats.Revoked != 1 || stats.Accepted != 1 || stats.Rejected != 1 {
		t.Fatalf("stats = %+v, want one accepted and one revoked rejection", stats)
	}
}

func TestRevokeUnknownCertificateAndRepeatRevoke(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	if err := g.RevokeCertificate("cert-ghost"); !errors.Is(err, impl.ErrCertificateNotFound) {
		t.Fatalf("unknown revocation error = %v, want ErrCertificateNotFound", err)
	}
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	if err := g.RevokeCertificate("cert-1"); err != nil {
		t.Fatalf("first revocation failed: %v", err)
	}
	if err := g.RevokeCertificate("cert-1"); err != nil {
		t.Fatalf("repeat revocation failed: %v", err)
	}
	if stats := g.Stats(); stats.Revoked != 1 {
		t.Fatalf("revoked certificates = %d, want 1", stats.Revoked)
	}
	if _, ok := g.Lookup("cert-1"); !ok {
		t.Fatal("revoked certificate disappeared from Lookup")
	}
}

func TestStatsCountsDecisions(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	mustRegisterCertificate(t, g, sampleCertificate("cert-2"))
	mustAdmitHolder(t, g, "cert-1", validHolderProof())
	if _, err := g.Admit("cert-1", impl.HolderProof{}); !errors.Is(err, impl.ErrProofMissing) {
		t.Fatalf("missing proof error = %v, want ErrProofMissing", err)
	}
	badProof := validHolderProof()
	badProof.Proof = "proof-bad"
	if _, err := g.Admit("cert-2", badProof); !errors.Is(err, impl.ErrProofRejected) {
		t.Fatalf("bad proof error = %v, want ErrProofRejected", err)
	}
	stats := g.Stats()
	if stats.Certificates != 2 || stats.Accepted != 1 || stats.Rejected != 2 {
		t.Fatalf("stats = %+v, want two certificates, one acceptance and two rejections", stats)
	}
}

func TestSnapshotRestorePreservesCertificatesAndRevocations(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	mustRegisterCertificate(t, g, sampleCertificate("cert-2"))
	if err := g.RevokeCertificate("cert-2"); err != nil {
		t.Fatalf("RevokeCertificate failed: %v", err)
	}
	mustAdmitHolder(t, g, "cert-1", validHolderProof())
	data, err := g.Snapshot()
	if err != nil {
		t.Fatalf("Snapshot failed: %v", err)
	}
	restored := newGate(9, []string{"issuer-1"})
	if err := restored.Restore(data); err != nil {
		t.Fatalf("Restore failed: %v", err)
	}
	if restored.Config().MaxCertificates != 9 {
		t.Fatalf("restored bound = %d, want receiver bound 9", restored.Config().MaxCertificates)
	}
	if restored.Stats() != g.Stats() {
		t.Fatalf("restored stats = %+v, want %+v", restored.Stats(), g.Stats())
	}
	if cert, ok := restored.Lookup("cert-1"); !ok || cert.HolderID != "holder-1" || len(cert.Attributes) != 2 {
		t.Fatalf("restored certificate = %+v/%v, want the original", cert, ok)
	}
	if _, err := restored.Admit("cert-2", validHolderProof()); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("restored revoked certificate error = %v, want ErrRevoked", err)
	}
	decision := mustAdmitHolder(t, restored, "cert-1", validHolderProof())
	if !decision.Granted || len(decision.Attributes) != 2 || decision.Attributes[0].Name != "role" {
		t.Fatalf("restored admission = %+v, want granted attributes in order", decision)
	}
}

func TestRestoreRejectsMalformedPayload(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	mustAdmitHolder(t, g, "cert-1", validHolderProof())
	before := g.Stats()
	if err := g.Restore([]byte("not-a-gate-snapshot")); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("malformed restore error = %v, want ErrBadSnapshot", err)
	}
	if err := g.Restore(nil); !errors.Is(err, impl.ErrBadSnapshot) {
		t.Fatalf("nil restore error = %v, want ErrBadSnapshot", err)
	}
	if after := g.Stats(); after != before {
		t.Fatalf("stats after rejected restore = %+v, want %+v", after, before)
	}
	if _, ok := g.Lookup("cert-1"); !ok {
		t.Fatal("certificate disappeared after rejected restore")
	}
	mustAdmitHolder(t, g, "cert-1", validHolderProof())
}

func TestConcurrentAdmitAndRevoke(t *testing.T) {
	g := newGate(0, []string{"issuer-1"})
	mustRegisterCertificate(t, g, sampleCertificate("cert-1"))
	mustAdmitHolder(t, g, "cert-1", validHolderProof())

	const workers = 24
	var wg sync.WaitGroup
	granted := make(chan impl.GateDecision, workers)
	errs := make(chan error, workers+1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		if err := g.RevokeCertificate("cert-1"); err != nil {
			errs <- err
		}
	}()
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			decision, err := g.Admit("cert-1", validHolderProof())
			if err != nil {
				if !errors.Is(err, impl.ErrRevoked) {
					errs <- err
				}
				return
			}
			granted <- decision
		}()
	}
	wg.Wait()
	close(granted)
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent admission error = %v, want nil or ErrRevoked", err)
	}
	for decision := range granted {
		if !decision.Granted || len(decision.Attributes) != 2 {
			t.Fatalf("granted decision = %+v, want a complete attribute list", decision)
		}
	}
	if _, err := g.Admit("cert-1", validHolderProof()); !errors.Is(err, impl.ErrRevoked) {
		t.Fatalf("final admission error = %v, want ErrRevoked", err)
	}
	if stats := g.Stats(); stats.Revoked != 1 {
		t.Fatalf("revoked certificates = %d, want 1", stats.Revoked)
	}
}
