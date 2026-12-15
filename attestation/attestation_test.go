package attestation

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

const (
	issuer = "UniversityMSP"
	keyID  = "key-2026-1"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

type fixture struct {
	signer   *Signer
	verifier *Verifier
	oracle   *SimulatedOracle
	now      time.Time
}

// newFixture builds a verifier that trusts one issuer key and an oracle that
// signs with it. The test clock starts at t0 and is shared by both.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := NewSigner(issuer, keyID, priv)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{signer: signer, now: t0}
	f.verifier = NewVerifier(Policy{MaxAge: 5 * time.Minute, ClockSkew: time.Minute})
	f.verifier.Now = func() time.Time { return f.now }
	if err := f.verifier.TrustKey(issuer, keyID, signer.PublicKey()); err != nil {
		t.Fatal(err)
	}
	f.oracle = NewSimulatedOracle(signer, 10*time.Minute)
	f.oracle.Now = func() time.Time { return f.now }
	return f
}

func digest(c string) string { return strings.Repeat(c, 64) }

func (f *fixture) request(t *testing.T, id, dig string) Request {
	t.Helper()
	ch, err := NewChallenge()
	if err != nil {
		t.Fatal(err)
	}
	return Request{IssuerMSP: issuer, DiplomaID: id, DocumentDigest: dig, Challenge: ch}
}

func mustAttest(t *testing.T, o Oracle, req Request) []byte {
	t.Helper()
	raw, err := o.Attest(req)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestValidAttestation(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))
	res := f.verifier.Fetch(f.oracle, req)
	if res.Status != Valid || res.AcademicStatus != Graduated || res.Payload == nil {
		t.Fatalf("unexpected result: %+v", res)
	}
	p := res.Payload
	if p.IssuerMSP != issuer || p.DiplomaID != "d1" || p.DocumentDigest != digest("a") ||
		p.Challenge != req.Challenge || p.KeyID != keyID || p.Version != Version {
		t.Fatalf("payload bindings wrong: %+v", p)
	}
}

// IV.B: unknown records. The oracle's own "no record" answer is signed evidence
// of absence at that time, which is different from an unavailable oracle.
func TestUnknownRecordIsSignedNoRecord(t *testing.T) {
	f := newFixture(t)
	res := f.verifier.Fetch(f.oracle, f.request(t, "unknown", digest("a")))
	if res.Status != Valid || res.AcademicStatus != NoRecord {
		t.Fatalf("got %+v", res)
	}
}

// IV.B: academic-status disagreement. The attestation says NOT_GRADUATED while
// the registry still holds an active, matching record; both are reported.
func TestAcademicDisagreementIsReportedNotResolved(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", NotGraduated)
	res := f.verifier.Fetch(f.oracle, f.request(t, "d1", digest("a")))
	report := Combine(RegistryResult{Found: true, DocumentMatch: true, Status: "ACTIVE", IssuerRegistered: true, IssuerEnabled: true}, res)
	want := Report{Found: true, DocumentMatch: true, RegistryStatus: "ACTIVE", IssuerEnabled: true,
		AcademicStatus: NotGraduated, EvidenceStatus: Valid}
	if report != want {
		t.Fatalf("got %+v, want %+v", report, want)
	}
}

// IV.B: revoked and superseded diplomas keep their registry status next to the
// academic one.
func TestRevokedAndSupersededAreCarriedThrough(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	res := f.verifier.Fetch(f.oracle, f.request(t, "d1", digest("a")))
	revoked := Combine(RegistryResult{Found: true, DocumentMatch: true, Status: "REVOKED", IssuerRegistered: true}, res)
	if revoked.RegistryStatus != "REVOKED" || revoked.AcademicStatus != Graduated || revoked.IssuerEnabled {
		t.Fatalf("revoked: %+v", revoked)
	}
	sup := Combine(RegistryResult{Found: true, DocumentMatch: true, Status: "SUPERSEDED", ReplacedBy: "d2"}, res)
	if sup.RegistryStatus != "SUPERSEDED" || sup.ReplacedBy != "d2" {
		t.Fatalf("superseded: %+v", sup)
	}
}

func TestCombineNotFound(t *testing.T) {
	r := Combine(RegistryResult{}, Result{Status: Unavailable})
	if r.Found || r.RegistryStatus != "NOT_FOUND" || r.AcademicStatus != Inconclusive || r.EvidenceStatus != Unavailable {
		t.Fatalf("got %+v", r)
	}
}

// IV.B: stale attestations.
func TestStaleExpiredAndFutureEvidence(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))
	raw := mustAttest(t, f.oracle, req) // observed t0, expires t0+10m, max age 5m
	for _, tc := range []struct {
		name string
		now  time.Time
		want EvidenceStatus
	}{
		{"fresh", t0.Add(4 * time.Minute), Valid},
		{"exactly max age", t0.Add(5 * time.Minute), Valid},
		{"older than max age", t0.Add(5*time.Minute + time.Second), Stale},
		{"at expiry", t0.Add(10 * time.Minute), Expired},
		{"long after expiry", t0.Add(time.Hour), Expired},
		{"within clock skew", t0.Add(-time.Minute), Valid},
		{"beyond clock skew", t0.Add(-time.Minute - time.Second), NotYetValid},
	} {
		f.now = tc.now
		if got := f.verifier.Verify(raw, req).Status; got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

// IV.B: replayed responses. An attestation captured for one request fails a
// later request, because the verifier issues a fresh challenge each time.
func TestReplayedAttestationIsRejected(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	first := f.request(t, "d1", digest("a"))
	captured := mustAttest(t, f.oracle, first)
	second := f.request(t, "d1", digest("a")) // same diploma, same file, new challenge
	if first.Challenge == second.Challenge {
		t.Fatal("challenges repeated")
	}
	if got := f.verifier.Verify(captured, second).Status; got != ChallengeMismatch {
		t.Fatalf("replay: got %s", got)
	}
	if got := f.verifier.Verify(captured, first).Status; got != Valid {
		t.Fatalf("original request: got %s", got)
	}
}

// IV.B: evidence bound to another document, diploma, or issuer.
func TestEvidenceBoundToAnotherSubject(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	f.oracle.SetStatus("d2", Graduated)
	req := f.request(t, "d1", digest("a"))
	raw := mustAttest(t, f.oracle, req)
	for _, tc := range []struct {
		name  string
		tweak func(*Request)
	}{
		{"other document", func(r *Request) { r.DocumentDigest = digest("b") }},
		{"other diploma", func(r *Request) { r.DiplomaID = "d2" }},
	} {
		other := req
		tc.tweak(&other)
		if got := f.verifier.Verify(raw, other).Status; got != BindingMismatch {
			t.Errorf("%s: got %s", tc.name, got)
		}
	}
	// Another issuer is a different trust domain: the key is not trusted there.
	other := req
	other.IssuerMSP = "OtherMSP"
	if got := f.verifier.Verify(raw, other).Status; got != UnknownKey {
		t.Errorf("other issuer: got %s", got)
	}
}

// A key that is trusted for issuer B must not vouch for issuer A's records, even
// if its signer lies about the issuer inside the payload.
func TestKeyTrustedForOtherIssuerCannotAttestForThisOne(t *testing.T) {
	f := newFixture(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	otherSigner, _ := NewSigner("OtherMSP", "other-key", priv)
	if err := f.verifier.TrustKey("OtherMSP", "other-key", otherSigner.PublicKey()); err != nil {
		t.Fatal(err)
	}
	other := NewSimulatedOracle(otherSigner, time.Hour)
	other.Now = func() time.Time { return f.now }
	req := f.request(t, "d1", digest("a"))
	if got := f.verifier.Verify(mustAttest(t, other, Request{IssuerMSP: "OtherMSP", DiplomaID: "d1", DocumentDigest: digest("a"), Challenge: req.Challenge}), req).Status; got != UnknownKey {
		t.Fatalf("got %s", got)
	}
	if _, err := otherSigner.Sign(req, Graduated, f.now, f.now.Add(time.Minute)); err == nil {
		t.Fatal("signer signed for another issuer")
	}
}

// IV.B: oracle unavailability produces an inconclusive academic result, not
// NOT_GRADUATED.
func TestOracleUnavailable(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	f.oracle.SetAvailable(false)
	res := f.verifier.Fetch(f.oracle, f.request(t, "d1", digest("a")))
	if res.Status != Unavailable || res.AcademicStatus != "" || res.Payload != nil {
		t.Fatalf("got %+v", res)
	}
	report := Combine(RegistryResult{Found: true, DocumentMatch: true, Status: "ACTIVE"}, res)
	if report.AcademicStatus != Inconclusive || report.EvidenceStatus != Unavailable {
		t.Fatalf("got %+v", report)
	}
	if got := f.verifier.Verify(nil, f.request(t, "d1", digest("a"))).Status; got != Unavailable {
		t.Fatalf("empty evidence: got %s", got)
	}
	f.oracle.SetAvailable(true)
	if got := f.verifier.Fetch(f.oracle, f.request(t, "d1", digest("a"))).Status; got != Valid {
		t.Fatalf("after recovery: got %s", got)
	}
}

// Every non-VALID outcome must yield an inconclusive academic status, whatever
// the payload said.
func TestOnlyValidEvidenceYieldsAcademicStatus(t *testing.T) {
	for _, status := range []EvidenceStatus{Unavailable, Malformed, UnknownKey, BadSignature,
		BindingMismatch, ChallengeMismatch, Expired, Stale, NotYetValid} {
		got := Combine(RegistryResult{Found: true}, Result{Status: status, AcademicStatus: Graduated})
		if got.AcademicStatus != Inconclusive {
			t.Errorf("%s leaked academic status %s", status, got.AcademicStatus)
		}
	}
}

// IV.B: signing-key rejection.
func TestSigningKeyRejection(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))

	// 1. A key the verifier never trusted.
	_, rogue, _ := ed25519.GenerateKey(rand.Reader)
	rogueSigner, _ := NewSigner(issuer, "rogue-key", rogue)
	raw, err := rogueSigner.Sign(req, Graduated, f.now, f.now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got := f.verifier.Verify(raw, req).Status; got != UnknownKey {
		t.Errorf("untrusted key: got %s", got)
	}
	// 2. A rogue key claiming a trusted key ID.
	impostor, _ := NewSigner(issuer, keyID, rogue)
	raw, _ = impostor.Sign(req, Graduated, f.now, f.now.Add(time.Minute))
	if got := f.verifier.Verify(raw, req).Status; got != BadSignature {
		t.Errorf("impostor key ID: got %s", got)
	}
	// 3. A key removed after compromise.
	good := mustAttest(t, f.oracle, req)
	if got := f.verifier.Verify(good, req).Status; got != Valid {
		t.Fatalf("before removal: got %s", got)
	}
	f.verifier.RemoveKey(issuer, keyID)
	if got := f.verifier.Verify(good, req).Status; got != UnknownKey {
		t.Errorf("after removal: got %s", got)
	}
}

func TestTamperedAndMalformedEvidence(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", NotGraduated)
	req := f.request(t, "d1", digest("a"))
	raw := mustAttest(t, f.oracle, req)

	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	reencode := func(e Envelope) []byte { b, _ := json.Marshal(e); return b }

	// Flip the academic status inside the signed bytes.
	tampered := env
	tampered.Payload = []byte(strings.Replace(string(env.Payload), "NOT_GRADUATED", "GRADUATED", 1))
	if got := f.verifier.Verify(reencode(tampered), req).Status; got != BadSignature {
		t.Errorf("tampered payload: got %s", got)
	}
	// Truncated and wrong-length signatures.
	short := env
	short.Signature = env.Signature[:10]
	if got := f.verifier.Verify(reencode(short), req).Status; got != BadSignature {
		t.Errorf("short signature: got %s", got)
	}
	for name, bad := range map[string][]byte{
		"not json":      []byte("hello"),
		"unknown field": []byte(`{"keyId":"k","payload":"","signature":"","extra":1}`),
		"trailing data": append(append([]byte{}, raw...), []byte(`{}`)...),
	} {
		if got := f.verifier.Verify(bad, req).Status; got != Malformed {
			t.Errorf("%s: got %s", name, got)
		}
	}
	// Invalid request is the caller's bug; it must not be reported as valid.
	if got := f.verifier.Verify(raw, Request{}).Status; got != Malformed {
		t.Errorf("invalid request: got %s", got)
	}
}

// The signature is checked over the raw bytes before the payload is parsed:
// garbage with a bad signature is BAD_SIGNATURE, and garbage with a good
// signature is MALFORMED, so parse errors are never reachable by an
// unauthenticated sender.
func TestSignatureCheckedBeforeParsing(t *testing.T) {
	f := newFixture(t)
	req := f.request(t, "d1", digest("a"))
	garbage := []byte(`{"version": "not even close`)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	for _, tc := range []struct {
		name string
		sig  func() []byte
		want EvidenceStatus
	}{
		{"unsigned garbage", func() []byte { return make([]byte, ed25519.SignatureSize) }, BadSignature},
		{"signed by untrusted key", func() []byte { return ed25519.Sign(priv, garbage) }, BadSignature},
		{"signed by trusted key", func() []byte {
			s, err := f.signer.key.Sign(nil, garbage, signOptions)
			if err != nil {
				t.Fatal(err)
			}
			return s
		}, Malformed},
	} {
		env, _ := json.Marshal(Envelope{KeyID: keyID, Payload: garbage, Signature: tc.sig()})
		if got := f.verifier.Verify(env, req).Status; got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
	}
}

// A signature made without the protocol's context string must not verify, so a
// signature over the same bytes from another protocol cannot be reused here.
func TestSignatureContextSeparation(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))
	var env Envelope
	if err := json.Unmarshal(mustAttest(t, f.oracle, req), &env); err != nil {
		t.Fatal(err)
	}
	if ed25519.Verify(f.signer.PublicKey(), env.Payload, env.Signature) {
		t.Fatal("plain Ed25519 accepted an Ed25519ctx signature")
	}
}

// The envelope's key ID is only a lookup hint. If the signed payload names a
// different key ID than the envelope used to find the key, the evidence is
// rejected even though the signature itself verifies.
func TestEnvelopeKeyIDMustMatchSignedKeyID(t *testing.T) {
	f := newFixture(t)
	// The same public key is trusted under a second ID, so relabeling the
	// envelope still finds a key that verifies the signature.
	if err := f.verifier.TrustKey(issuer, "key-alias", f.signer.PublicKey()); err != nil {
		t.Fatal(err)
	}
	req := f.request(t, "d1", digest("a"))
	var env Envelope
	if err := json.Unmarshal(mustAttest(t, f.oracle, req), &env); err != nil {
		t.Fatal(err)
	}
	env.KeyID = "key-alias"
	relabeled, _ := json.Marshal(env)
	if got := f.verifier.Verify(relabeled, req).Status; got != BindingMismatch {
		t.Fatalf("relabeled envelope: got %s", got)
	}
	// An unrelated trusted key cannot validate this signature at all.
	other, _, _ := ed25519.GenerateKey(rand.Reader)
	if err := f.verifier.TrustKey(issuer, "key-other", other); err != nil {
		t.Fatal(err)
	}
	env.KeyID = "key-other"
	relabeled, _ = json.Marshal(env)
	if got := f.verifier.Verify(relabeled, req).Status; got != BadSignature {
		t.Fatalf("other key: got %s", got)
	}
}

func TestSignerRejectsBadInputs(t *testing.T) {
	f := newFixture(t)
	req := f.request(t, "d1", digest("a"))
	if _, err := f.signer.Sign(req, Inconclusive, t0, t0.Add(time.Minute)); err == nil {
		t.Error("signed INCONCLUSIVE")
	}
	if _, err := f.signer.Sign(req, Graduated, t0, t0); err == nil {
		t.Error("signed empty validity window")
	}
	bad := req
	bad.Challenge = "short"
	if _, err := f.signer.Sign(bad, Graduated, t0, t0.Add(time.Minute)); err == nil {
		t.Error("signed an invalid challenge")
	}
	if _, err := NewSigner(issuer, keyID, ed25519.PrivateKey("short")); err == nil {
		t.Error("accepted a short private key")
	}
	if err := f.verifier.TrustKey(issuer, "k", ed25519.PublicKey("short")); err == nil {
		t.Error("trusted a short public key")
	}
}

func TestChallenges(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 1000; i++ {
		c, err := NewChallenge()
		if err != nil {
			t.Fatal(err)
		}
		if len(c) != 64 || !digestPattern.MatchString(c) {
			t.Fatalf("bad challenge %q", c)
		}
		if seen[c] {
			t.Fatal("repeated challenge")
		}
		seen[c] = true
	}
}

// Trust boundary. Suppose an attacker controls both the issuer's registry
// records and its academic oracle key. Everything the verifier receives is then
// produced by the same authorities it trusts, so the report for a person who
// never graduated is field-for-field the report for a genuine graduate. The
// design does not detect this case and the paper does not claim it does.
//
// The simulation is deliberately simple: the attacker's oracle is the same code
// as the honest one with a different record behind it, which is the point.
func TestBothCompromisedIsUndetectable(t *testing.T) {
	registry := RegistryResult{Found: true, DocumentMatch: true, Status: "ACTIVE", IssuerRegistered: true, IssuerEnabled: true}

	honest := newFixture(t) // academic system really holds a graduation record
	honest.oracle.SetStatus("d1", Graduated)
	genuine := Combine(registry, honest.verifier.Fetch(honest.oracle, honest.request(t, "d1", digest("a"))))

	attacker := newFixture(t) // attacker inserted a record and signs with the stolen key
	attacker.oracle.SetStatus("d1", Graduated)
	forged := Combine(registry, attacker.verifier.Fetch(attacker.oracle, attacker.request(t, "d1", digest("a"))))

	if genuine != forged {
		t.Fatal("reports differ; this test no longer demonstrates the trust boundary")
	}
	if genuine.EvidenceStatus != Valid || genuine.AcademicStatus != Graduated {
		t.Fatalf("unexpected report: %+v", genuine)
	}
}

// With only one side compromised the inconsistency can show up, which is what
// the integrated design is for. A forged registry entry with an honest oracle
// is reported as a disagreement between the two.
func TestRegistryOnlyCompromiseShowsDisagreement(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", NoRecord) // honest source: no such graduate
	forgedRegistry := RegistryResult{Found: true, DocumentMatch: true, Status: "ACTIVE", IssuerRegistered: true, IssuerEnabled: true}
	report := Combine(forgedRegistry, f.verifier.Fetch(f.oracle, f.request(t, "d1", digest("a"))))
	if report.RegistryStatus != "ACTIVE" || report.AcademicStatus != NoRecord || report.EvidenceStatus != Valid {
		t.Fatalf("got %+v", report)
	}
}
