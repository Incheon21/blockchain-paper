package attestation

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
	"time"
)

func (f *fixture) issueRequest(t *testing.T, id, dig string) Request {
	t.Helper()
	r := f.request(t, id, dig)
	r.Purpose = PurposeIssue
	return r
}

// signRaw builds an envelope from arbitrary payload bytes, signing with the
// given context (empty means the real v2 context).
func signRaw(t *testing.T, key ed25519.PrivateKey, kid string, payload []byte, ctx string) []byte {
	t.Helper()
	sig, err := key.Sign(nil, payload, &ed25519.Options{Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(Envelope{KeyID: kid, Payload: payload, Signature: sig})
	return raw
}

func (f *fixture) payloadFor(req Request, mutate func(*Payload)) []byte {
	p := Payload{Version: Version, Purpose: req.Purpose, IssuerMSP: req.IssuerMSP, DiplomaID: req.DiplomaID,
		DocumentDigest: req.DocumentDigest, AcademicStatus: Graduated, Challenge: req.Challenge,
		ObservedAt: f.now.Format(time.RFC3339), ExpiresAt: f.now.Add(time.Minute).Format(time.RFC3339), KeyID: keyID}
	if req.Purpose == PurposeIssue {
		p.HolderRef, p.ClaimsDigest = digest("1"), digest("2")
	}
	if mutate != nil {
		mutate(&p)
	}
	b, _ := json.Marshal(p)
	return b
}

func TestIssueAttestationCarriesBinding(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	f.oracle.SetBinding("d1", Binding{HolderRef: digest("c"), ClaimsDigest: digest("d")})
	req := f.issueRequest(t, "d1", digest("a"))
	res := f.verifier.Fetch(f.oracle, req)
	if res.Status != Valid || res.HolderRef != digest("c") || res.ClaimsDigest != digest("d") ||
		res.Payload.Purpose != PurposeIssue || len(res.PayloadDigest) != 64 {
		t.Fatalf("got %+v", res)
	}
	// Default synthetic binding when none is set.
	f.oracle.SetStatus("d2", Graduated)
	res = f.verifier.Fetch(f.oracle, f.issueRequest(t, "d2", digest("a")))
	if res.Status != Valid || res.HolderRef != SyntheticBinding("d2").HolderRef {
		t.Fatalf("got %+v", res)
	}
}

func TestPayloadDigestIsHashOfSignedBytes(t *testing.T) {
	f := newFixture(t)
	req := f.request(t, "d1", digest("a"))
	raw := mustAttest(t, f.oracle, req)
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	res := f.verifier.Verify(raw, req)
	if res.PayloadDigest != sha256hex(env.Payload) {
		t.Fatalf("digest %s does not match payload bytes", res.PayloadDigest)
	}
}

func TestPurposeMismatchBothWays(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	for _, tc := range []struct{ signed, asked Purpose }{{PurposeVerify, PurposeIssue}, {PurposeIssue, PurposeVerify}} {
		req := f.request(t, "d1", digest("a"))
		req.Purpose = tc.signed
		raw := mustAttest(t, f.oracle, req)
		req.Purpose = tc.asked
		res := f.verifier.Verify(raw, req)
		if res.Status != PurposeMismatch || res.Payload != nil || res.HolderRef != "" {
			t.Errorf("signed %s used as %s: got %+v", tc.signed, tc.asked, res)
		}
	}
}

func TestInvalidPurposeRequest(t *testing.T) {
	f := newFixture(t)
	req := f.request(t, "d1", digest("a"))
	raw := mustAttest(t, f.oracle, req)
	req.Purpose = ""
	if got := f.verifier.Verify(raw, req).Status; got != Malformed {
		t.Errorf("empty purpose: got %s", got)
	}
	if _, err := f.signer.Sign(req, Graduated, t0, t0.Add(time.Minute), Binding{}); err == nil {
		t.Error("signed a request without purpose")
	}
}

// A signature made under the v1 context string over an otherwise valid v2
// payload must not verify.
func TestV1SignatureRejected(t *testing.T) {
	f := newFixture(t)
	req := f.request(t, "d1", digest("a"))
	payload := f.payloadFor(req, nil)
	if got := f.verifier.Verify(signRaw(t, f.signer.key, keyID, payload, "diploma-attestation-v2"), req).Status; got != Valid {
		t.Fatalf("control (v2 context) got %s", got)
	}
	if got := f.verifier.Verify(signRaw(t, f.signer.key, keyID, payload, "diploma-attestation-v1"), req).Status; got != BadSignature {
		t.Errorf("v1 context: got %s", got)
	}
	// A v1-shaped payload (version 1, old field name) is not accepted either,
	// even with a correct v2 signature.
	v1 := []byte(`{"version":1,"issuerMsp":"` + issuer + `","diplomaId":"d1","documentDigest":"` + digest("a") +
		`","academicStatus":"GRADUATED","challenge":"` + req.Challenge + `","observedAt":"` + f.now.Format(time.RFC3339) +
		`","expiresAt":"` + f.now.Add(time.Minute).Format(time.RFC3339) + `","keyId":"` + keyID + `"}`)
	if got := f.verifier.Verify(signRaw(t, f.signer.key, keyID, v1, "diploma-attestation-v2"), req).Status; got != Malformed {
		t.Errorf("v1 payload under v2 signature: got %s", got)
	}
	wrongVersion := f.payloadFor(req, func(p *Payload) { p.Version = 1 })
	if got := f.verifier.Verify(signRaw(t, f.signer.key, keyID, wrongVersion, "diploma-attestation-v2"), req).Status; got != Malformed {
		t.Errorf("version 1 payload: got %s", got)
	}
}

func TestIssueRequiresBinding(t *testing.T) {
	f := newFixture(t)
	req := f.issueRequest(t, "d1", digest("a"))
	exp := f.now.Add(time.Minute)
	for name, b := range map[string]Binding{
		"empty":             {},
		"missing holderRef": {ClaimsDigest: digest("2")},
		"missing claims":    {HolderRef: digest("1")},
		"bad holderRef":     {HolderRef: "NIM-2001", ClaimsDigest: digest("2")},
	} {
		if _, err := f.signer.Sign(req, Graduated, f.now, exp, b); err == nil {
			t.Errorf("signer accepted ISSUE with %s", name)
		}
	}
	// A hand-signed ISSUE payload without holderRef is rejected by the verifier
	// even though the signature is genuine.
	for name, mutate := range map[string]func(*Payload){
		"no holderRef":    func(p *Payload) { p.HolderRef = "" },
		"no claimsDigest": func(p *Payload) { p.ClaimsDigest = "" },
		"plain NIM":       func(p *Payload) { p.HolderRef = "2001" },
	} {
		raw := signRaw(t, f.signer.key, keyID, f.payloadFor(req, mutate), "diploma-attestation-v2")
		if got := f.verifier.Verify(raw, req).Status; got != Malformed {
			t.Errorf("%s: got %s", name, got)
		}
	}
}

func TestVerifyMustNotCarryBinding(t *testing.T) {
	f := newFixture(t)
	req := f.request(t, "d1", digest("a"))
	if _, err := f.signer.Sign(req, Graduated, f.now, f.now.Add(time.Minute), Binding{HolderRef: digest("1"), ClaimsDigest: digest("2")}); err == nil {
		t.Error("signer put a holderRef into a VERIFY attestation")
	}
	raw := signRaw(t, f.signer.key, keyID, f.payloadFor(req, func(p *Payload) { p.HolderRef = digest("1"); p.ClaimsDigest = digest("2") }), "diploma-attestation-v2")
	if got := f.verifier.Verify(raw, req).Status; got != Malformed {
		t.Errorf("VERIFY payload with holderRef: got %s", got)
	}
}

// The signed payload must contain nothing but the documented fields and no
// personal data, even when the oracle's inputs are personal.
func TestPayloadIsPIIFree(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	for _, purpose := range []Purpose{PurposeIssue, PurposeVerify} {
		req := f.request(t, "d1", digest("a"))
		req.Purpose = purpose
		var env Envelope
		if err := json.Unmarshal(mustAttest(t, f.oracle, req), &env); err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(env.Payload, &fields); err != nil {
			t.Fatal(err)
		}
		allowed := map[string]bool{"version": true, "purpose": true, "issuerMSP": true, "diplomaId": true,
			"documentDigest": true, "academicStatus": true, "holderRef": true, "claimsDigest": true,
			"challenge": true, "observedAt": true, "expiresAt": true, "keyId": true}
		for k := range fields {
			if !allowed[k] {
				t.Errorf("%s payload has undocumented field %q", purpose, k)
			}
		}
		for _, banned := range []string{"name", "nim", "program", "graduationDate", "certificateNumber"} {
			if _, ok := fields[banned]; ok {
				t.Errorf("%s payload carries %q", purpose, banned)
			}
		}
		if purpose == PurposeVerify && (fields["holderRef"] != "" || fields["claimsDigest"] != "") {
			t.Errorf("VERIFY payload has binding: %v", fields)
		}
	}
}

func TestCombineChecksPurpose(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))
	res := f.verifier.Fetch(f.oracle, req)
	other := req
	other.Purpose = PurposeIssue
	if got := Combine(other, RegistryResult{Found: true}, res); got.EvidenceStatus != BindingMismatch {
		t.Fatalf("got %+v", got)
	}
}

func TestPolicyNowIsInjectable(t *testing.T) {
	f := newFixture(t)
	f.oracle.SetStatus("d1", Graduated)
	req := f.request(t, "d1", digest("a"))
	raw := mustAttest(t, f.oracle, req) // observed t0
	clock := t0.Add(time.Hour)
	v := NewVerifier(Policy{MaxAge: 5 * time.Minute, ClockSkew: time.Minute, Now: func() time.Time { return clock }})
	if err := v.TrustKey(issuer, keyID, f.signer.PublicKey()); err != nil {
		t.Fatal(err)
	}
	if got := v.Verify(raw, req).Status; got != Expired {
		t.Fatalf("got %s", got)
	}
	clock = t0.Add(time.Minute)
	if got := v.Verify(raw, req).Status; got != Valid {
		t.Fatalf("got %s", got)
	}
}

func sha256hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestPeekChallenge(t *testing.T) {
	f := newFixture(t)
	req := f.issueRequest(t, "d1", digest("a"))
	raw := mustAttest(t, f.oracle, req)
	got, err := PeekChallenge(raw)
	if err != nil || got != req.Challenge {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range [][]byte{nil, []byte("x"), []byte(`{"keyId":"k","payload":"e30=","signature":""}`)} {
		if _, err := PeekChallenge(bad); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
}
