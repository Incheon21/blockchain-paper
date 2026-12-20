package attestation

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"strings"
	"sync"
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

// verifier sama oracle yang percaya satu kunci, jam tesnya barengan mulai dari t0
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
	return Request{Purpose: PurposeVerify, IssuerMSP: issuer, DiplomaID: id, DocumentDigest: dig, Challenge: ch}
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
	if p.Purpose != PurposeVerify || res.HolderRef != "" || res.ClaimsDigest != "" || len(res.PayloadDigest) != 64 {
		t.Fatalf("verify attestation carries issue data: %+v", res)
	}
	if p.IssuerMSP != issuer || p.DiplomaID != "d1" || p.DocumentDigest != digest("a") ||
		p.Challenge != req.Challenge || p.KeyID != keyID || p.Version != Version {
		t.Fatalf("payload bindings wrong: %+v", p)
	}
}

// "no record" dari oracle itu bukti yang ditandatangani, beda sama oracle mati
func TestUnknownRecordIsSignedNoRecord(t *testing.T) {
	f := newFixture(t)
	res := f.verifier.Fetch(f.oracle, f.request(t, "unknown", digest("a")))
	if res.Status != Valid || res.AcademicStatus != NoRecord {
		t.Fatalf("got %+v", res)
	}
}

// atestasinya NOT_GRADUATED tapi di registry masih aktif, dua duanya harus dilaporin
func TestAcademicDisagreementIsReportedNotResolved(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", NotGraduated)
	req := f.request(t, "d1", digest("a"))
	res := f.verifier.Fetch(f.oracle, req)
	report := Combine(req, RegistryResult{Found: true, DocumentMatch: true, Status: "ACTIVE", IssuerRegistered: true, IssuerEnabled: true}, res)
	want := Report{IssuerMSP: issuer, DiplomaID: "d1", DocumentDigest: digest("a"),
		Found: true, DocumentMatch: true, RegistryStatus: "ACTIVE", IssuerRegistered: true, IssuerEnabled: true,
		AcademicStatus: NotGraduated, EvidenceStatus: Valid}
	if report != want {
		t.Fatalf("got %+v, want %+v", report, want)
	}
}

// status dicabut/diganti tetep muncul bareng status akademik
func TestRevokedAndSupersededAreCarriedThrough(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))
	res := f.verifier.Fetch(f.oracle, req)
	revoked := Combine(req, RegistryResult{Found: true, DocumentMatch: true, Status: "REVOKED", IssuerRegistered: true}, res)
	if revoked.RegistryStatus != "REVOKED" || revoked.AcademicStatus != Graduated || revoked.IssuerEnabled {
		t.Fatalf("revoked: %+v", revoked)
	}
	sup := Combine(req, RegistryResult{Found: true, DocumentMatch: true, Status: "SUPERSEDED", ReplacedBy: "d2"}, res)
	if sup.RegistryStatus != "SUPERSEDED" || sup.ReplacedBy != "d2" {
		t.Fatalf("superseded: %+v", sup)
	}
}

func TestCombineNotFound(t *testing.T) {
	r := Combine(Request{Purpose: PurposeVerify, IssuerMSP: issuer, DiplomaID: "d1", DocumentDigest: digest("a")}, RegistryResult{}, Result{Status: Unavailable})
	if r.Found || r.RegistryStatus != "NOT_FOUND" || r.AcademicStatus != Inconclusive || r.EvidenceStatus != Unavailable {
		t.Fatalf("got %+v", r)
	}
}

// atestasi basi
func TestStaleExpiredAndFutureEvidence(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))
	raw := mustAttest(t, f.oracle, req) // diamati t0, kedaluwarsa t0+10m, umur maksimal 5m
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

// jawaban lama dipake ulang harus gagal soalnya challenge-nya selalu baru
func TestReplayedAttestationIsRejected(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	first := f.request(t, "d1", digest("a"))
	captured := mustAttest(t, f.oracle, first)
	second := f.request(t, "d1", digest("a")) // ijazah sama, file sama, challenge baru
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

// bukti punya dokumen, ijazah, atau penerbit lain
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
	// kuncinya ga dipercaya buat penerbit lain
	other := req
	other.IssuerMSP = "OtherMSP"
	if got := f.verifier.Verify(raw, other).Status; got != UnknownKey {
		t.Errorf("other issuer: got %s", got)
	}
}

// kunci penerbit B ga boleh dipake buat ijazah penerbit A. dicoba dua cara: nanya oracle B soal A,
// sama bikin payload manual pake kunci B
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
	otherReq := req
	otherReq.IssuerMSP = "OtherMSP"
	// atestasi B dipake buat request penerbit A
	if got := f.verifier.Verify(mustAttest(t, other, otherReq), req).Status; got != UnknownKey {
		t.Errorf("attestation by other issuer: got %s", got)
	}
	if _, err := otherSigner.Sign(req, Graduated, f.now, f.now.Add(time.Minute), Binding{}); err == nil {
		t.Error("signer signed for another issuer")
	}
	// kunci B tanda tangan payload yang ngaku penerbit A
	forged, _ := json.Marshal(Payload{Version: Version, Purpose: PurposeVerify, IssuerMSP: issuer, DiplomaID: "d1",
		DocumentDigest: digest("a"), AcademicStatus: Graduated, Challenge: req.Challenge,
		ObservedAt: f.now.Format(time.RFC3339), ExpiresAt: f.now.Add(time.Minute).Format(time.RFC3339), KeyID: "other-key"})
	sig, err := otherSigner.key.Sign(nil, forged, signOptions)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(Envelope{KeyID: "other-key", Payload: forged, Signature: sig})
	if got := f.verifier.Verify(raw, req).Status; got != UnknownKey {
		t.Errorf("forged claim for issuer A: got %s", got)
	}
	// kuncinya ketemu dan valid, tapi nama penerbit di payload salah
	if got := f.verifier.Verify(raw, otherReq).Status; got != BindingMismatch {
		t.Errorf("payload claiming another issuer: got %s", got)
	}
}

// oracle mati harus jadi inconclusive, bukan NOT_GRADUATED
func TestOracleUnavailable(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	f.oracle.SetAvailable(false)
	req := f.request(t, "d1", digest("a"))
	res := f.verifier.Fetch(f.oracle, req)
	if res.Status != Unavailable || res.AcademicStatus != "" || res.Payload != nil {
		t.Fatalf("got %+v", res)
	}
	report := Combine(req, RegistryResult{Found: true, DocumentMatch: true, Status: "ACTIVE"}, res)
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

// semua hasil selain VALID harus inconclusive, apapun isi payload-nya
func TestOnlyValidEvidenceYieldsAcademicStatus(t *testing.T) {
	for _, status := range []EvidenceStatus{Unavailable, Malformed, UnknownKey, BadSignature,
		BindingMismatch, PurposeMismatch, ChallengeMismatch, Expired, Stale, NotYetValid} {
		got := Combine(Request{}, RegistryResult{Found: true}, Result{Status: status, AcademicStatus: Graduated})
		if got.AcademicStatus != Inconclusive {
			t.Errorf("%s leaked academic status %s", status, got.AcademicStatus)
		}
	}
}

// kasus kunci ditolak
func TestSigningKeyRejection(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))

	// kunci yang ga pernah dipercaya
	_, rogue, _ := ed25519.GenerateKey(rand.Reader)
	rogueSigner, _ := NewSigner(issuer, "rogue-key", rogue)
	raw, err := rogueSigner.Sign(req, Graduated, f.now, f.now.Add(time.Minute), Binding{})
	if err != nil {
		t.Fatal(err)
	}
	if got := f.verifier.Verify(raw, req).Status; got != UnknownKey {
		t.Errorf("untrusted key: got %s", got)
	}
	// kunci palsu yang ngaku pake key id asli
	impostor, _ := NewSigner(issuer, keyID, rogue)
	raw, _ = impostor.Sign(req, Graduated, f.now, f.now.Add(time.Minute), Binding{})
	if got := f.verifier.Verify(raw, req).Status; got != BadSignature {
		t.Errorf("impostor key ID: got %s", got)
	}
	// kunci dihapus abis bocor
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

	// ganti status akademik di dalem byte yang udah ditandatangani
	tampered := env
	tampered.Payload = []byte(strings.Replace(string(env.Payload), "NOT_GRADUATED", "GRADUATED", 1))
	if got := f.verifier.Verify(reencode(tampered), req).Status; got != BadSignature {
		t.Errorf("tampered payload: got %s", got)
	}
	// tanda tangan kepotong atau panjangnya salah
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
	// request ngaco itu salah pemanggil, jangan sampe dilaporin valid
	if got := f.verifier.Verify(raw, Request{}).Status; got != Malformed {
		t.Errorf("invalid request: got %s", got)
	}
}

// tanda tangan dicek duluan sebelum payload di-parse. jadi sampah tanpa tanda tangan bener itu
// BAD_SIGNATURE, sampah yang tanda tangannya bener itu MALFORMED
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

// tanda tangan tanpa context string harus gagal
func TestSignatureContextSeparation(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))
	var env Envelope
	if err := json.Unmarshal(mustAttest(t, f.oracle, req), &env); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(signatureContext, "v2") {
		t.Fatal("context string is not v2")
	}
	if ed25519.Verify(f.signer.PublicKey(), env.Payload, env.Signature) {
		t.Fatal("plain Ed25519 accepted an Ed25519ctx signature")
	}
}

// key id di envelope beda sama yang di payload harus ditolak walaupun tanda tangannya bener
func TestEnvelopeKeyIDMustMatchSignedKeyID(t *testing.T) {
	f := newFixture(t)
	// kunci yang sama didaftarin pake id kedua, jadi abis envelope diganti label kuncinya tetep
	// ketemu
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
	// kunci lain yang dipercaya ga bisa validasi tanda tangan ini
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
	if _, err := f.signer.Sign(req, Inconclusive, t0, t0.Add(time.Minute), Binding{}); err == nil {
		t.Error("signed INCONCLUSIVE")
	}
	if _, err := f.signer.Sign(req, Graduated, t0, t0, Binding{}); err == nil {
		t.Error("signed empty validity window")
	}
	bad := req
	bad.Challenge = "short"
	if _, err := f.signer.Sign(bad, Graduated, t0, t0.Add(time.Minute), Binding{}); err == nil {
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

// batas kepercayaan: penyerang pegang registry sekaligus kunci oracle. orangnya ga pernah lulus tapi
// semua yang diterima verifier datang dari pihak yang dipercaya, jadi laporannya sama persis kaya
// lulusan asli. desain ini emang ga bisa deteksi kasus itu
func TestBothCompromisedIsUndetectable(t *testing.T) {
	registry := RegistryResult{Found: true, DocumentMatch: true, Status: "ACTIVE", IssuerRegistered: true, IssuerEnabled: true}

	// lulusan asli, dicek ke sistem asli
	genuineFixture := newFixture(t)
	genuineFixture.oracle.SetStatus("d1", Graduated)
	genuineReq := genuineFixture.request(t, "d1", digest("a"))
	genuine := Combine(genuineReq, registry, genuineFixture.verifier.Fetch(genuineFixture.oracle, genuineReq))

	// verifier sama, tapi orang ini bukan lulusan
	victim := newFixture(t)
	victim.oracle.SetStatus("d1", NoRecord) // data sebenernya di sistem asli
	victimReq := victim.request(t, "d1", digest("a"))
	if res := victim.verifier.Fetch(victim.oracle, victimReq); res.AcademicStatus != NoRecord {
		t.Fatalf("honest oracle should report NO_RECORD, got %+v", res)
	}
	// oracle punya penyerang: datanya beda, kuncinya hasil curian
	attackerOracle := NewSimulatedOracle(victim.signer, 10*time.Minute)
	attackerOracle.Now = func() time.Time { return victim.now }
	attackerOracle.SetStatus("d1", Graduated)
	forged := Combine(victimReq, registry, victim.verifier.Fetch(attackerOracle, victimReq))

	// yang beda antar run cuma challenge, dan itu ga masuk laporan
	if genuine != forged {
		t.Fatalf("reports differ, so something distinguishes the forgery:\ngenuine %+v\nforged  %+v", genuine, forged)
	}
	if forged.EvidenceStatus != Valid || forged.AcademicStatus != Graduated {
		t.Fatalf("unexpected report: %+v", forged)
	}
}

// kalo cuma satu sisi yang jebol masih ketauan: registry dipalsuin tapi oracle jujur bakal keliatan
// ga cocok
func TestRegistryOnlyCompromiseShowsDisagreement(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", NoRecord) // sumber jujur, lulusannya ga ada
	forgedRegistry := RegistryResult{Found: true, DocumentMatch: true, Status: "ACTIVE", IssuerRegistered: true, IssuerEnabled: true}
	req := f.request(t, "d1", digest("a"))
	report := Combine(req, forgedRegistry, f.verifier.Fetch(f.oracle, req))
	if report.RegistryStatus != "ACTIVE" || report.AcademicStatus != NoRecord || report.EvidenceStatus != Valid {
		t.Fatalf("got %+v", report)
	}
}

// Combine nolak bukti dari request yang beda
func TestCombineRejectsEvidenceForAnotherRequest(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	f.oracle.SetStatus("d2", NotGraduated)
	reqD1 := f.request(t, "d1", digest("a"))
	evidenceD2 := f.verifier.Fetch(f.oracle, f.request(t, "d2", digest("a")))
	if evidenceD2.Status != Valid {
		t.Fatal("setup failed")
	}
	got := Combine(reqD1, RegistryResult{Found: true, Status: "ACTIVE"}, evidenceD2)
	if got.EvidenceStatus != BindingMismatch || got.AcademicStatus != Inconclusive {
		t.Fatalf("mismatched evidence accepted: %+v", got)
	}
	// VALID buatan tangan tanpa payload juga ga dipercaya
	got = Combine(reqD1, RegistryResult{}, Result{Status: Valid, AcademicStatus: Graduated})
	if got.EvidenceStatus != BindingMismatch || got.AcademicStatus != Inconclusive {
		t.Fatalf("payload-less VALID accepted: %+v", got)
	}
}

// penerbit ga terdaftar beda sama penerbit nonaktif
func TestReportKeepsIssuerRegistration(t *testing.T) {
	req := Request{Purpose: PurposeVerify, IssuerMSP: issuer, DiplomaID: "d1", DocumentDigest: digest("a")}
	unregistered := Combine(req, RegistryResult{}, Result{Status: Unavailable})
	disabled := Combine(req, RegistryResult{IssuerRegistered: true}, Result{Status: Unavailable})
	if unregistered.IssuerRegistered || !disabled.IssuerRegistered || disabled.IssuerEnabled {
		t.Fatalf("unregistered %+v, disabled %+v", unregistered, disabled)
	}
}

// Verify cuma cek challenge-nya sama, ga tau challenge itu baru atau bekas. yang jaga biar sekali
// pake itu ChallengeBook
func TestVerifyAloneCannotDetectChallengeReuse(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))
	captured := mustAttest(t, f.oracle, req)
	for i := 0; i < 2; i++ {
		if got := f.verifier.Verify(captured, req).Status; got != Valid {
			t.Fatalf("attempt %d: got %s", i, got)
		}
	}
}

func TestChallengeBookIsSingleUse(t *testing.T) {
	now := t0
	book := NewChallengeBook(time.Minute)
	book.Now = func() time.Time { return now }
	c, err := book.Issue()
	if err != nil {
		t.Fatal(err)
	}
	if !book.Consume(c) {
		t.Fatal("issued challenge was not redeemable")
	}
	if book.Consume(c) {
		t.Fatal("challenge redeemed twice")
	}
	if book.Consume(strings.Repeat("0", 64)) {
		t.Fatal("never-issued challenge redeemed")
	}
	late, _ := book.Issue()
	now = now.Add(time.Minute + time.Second)
	if book.Consume(late) {
		t.Fatal("expired challenge redeemed")
	}
	// entri kedaluwarsa dibuang pas challenge berikutnya dibikin
	if _, err := book.Issue(); err != nil {
		t.Fatal(err)
	}
	if len(book.outstanding) != 1 {
		t.Fatalf("book holds %d entries", len(book.outstanding))
	}
}

// semua jalur gagal ga boleh ngeluarin status akademik atau payload
func TestFailuresLeakNothing(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))
	good := mustAttest(t, f.oracle, req)
	var env Envelope
	if err := json.Unmarshal(good, &env); err != nil {
		t.Fatal(err)
	}
	badSig := env
	badSig.Signature = append([]byte{}, env.Signature...)
	badSig.Signature[0] ^= 1
	badSigRaw, _ := json.Marshal(badSig)
	unknownKey := env
	unknownKey.KeyID = "nope"
	unknownKeyRaw, _ := json.Marshal(unknownKey)
	otherReq := req
	otherReq.DocumentDigest = digest("b")
	otherChallenge := req
	otherChallenge.Challenge = strings.Repeat("0", 64)

	for _, tc := range []struct {
		name string
		raw  []byte
		req  Request
		now  time.Time
		want EvidenceStatus
	}{
		{"unavailable", nil, req, t0, Unavailable},
		{"malformed", []byte("x"), req, t0, Malformed},
		{"unknown key", unknownKeyRaw, req, t0, UnknownKey},
		{"bad signature", badSigRaw, req, t0, BadSignature},
		{"binding", good, otherReq, t0, BindingMismatch},
		{"challenge", good, otherChallenge, t0, ChallengeMismatch},
		{"expired", good, req, t0.Add(time.Hour), Expired},
		{"stale", good, req, t0.Add(6 * time.Minute), Stale},
		{"not yet valid", good, req, t0.Add(-time.Hour), NotYetValid},
	} {
		f.now = tc.now
		res := f.verifier.Verify(tc.raw, tc.req)
		if res.Status != tc.want || res.AcademicStatus != "" || res.Payload != nil {
			t.Errorf("%s: got %+v, want status %s with no academic status or payload", tc.name, res, tc.want)
		}
	}
}

// dipanggil dari beberapa goroutine, jalanin pake -race
func TestVerifierIsSafeForConcurrentUse(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	f.verifier.Now = func() time.Time { return t0 }
	f.oracle.Now = func() time.Time { return t0 }
	req := f.request(t, "d1", digest("a"))
	raw := mustAttest(t, f.oracle, req)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(3)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				f.verifier.Verify(raw, req)
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				_ = f.verifier.TrustKey(issuer, keyID, f.signer.PublicKey())
			}
		}()
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				f.verifier.RemoveKey(issuer, "other-key")
				f.oracle.SetAvailable(true)
			}
		}()
	}
	wg.Wait()
}
