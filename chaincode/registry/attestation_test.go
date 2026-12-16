package registry

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
)

// Every way an attestation can be wrong must be refused with its own stable
// code, and a refused issuance must write nothing (state, private data,
// challenge records, events).
func TestIssueAttestationRejections(t *testing.T) {
	hash := digestOf("a")
	for _, tc := range []struct {
		name string
		prep func(e *env) []byte // returns the transient attestation
		code string
	}{
		{"missing transient", func(e *env) []byte { return nil }, "E_ATTESTATION_MISSING"},
		{"garbage envelope", func(e *env) []byte { return []byte("not json") }, "E_ATTESTATION_MALFORMED"},
		{"not graduated", func(e *env) []byte {
			return e.attest(att{id: "d1", hash: hash, status: attestation.NotGraduated})
		}, "E_ATTESTATION_NOT_GRADUATED"},
		{"no record", func(e *env) []byte {
			return e.attest(att{id: "d1", hash: hash, status: attestation.NoRecord})
		}, "E_ATTESTATION_NO_RECORD"},
		{"wrong purpose (VERIFY used to issue)", func(e *env) []byte {
			return e.attest(att{purpose: attestation.PurposeVerify, id: "d1", hash: hash})
		}, "E_ATTESTATION_PURPOSE_MISMATCH"},
		{"binding: other diploma id", func(e *env) []byte {
			return e.attest(att{id: "other", hash: hash})
		}, "E_ATTESTATION_BINDING_MISMATCH"},
		{"binding: other document hash", func(e *env) []byte {
			return e.attest(att{id: "d1", hash: digestOf("b")})
		}, "E_ATTESTATION_BINDING_MISMATCH"},
		{"binding: other issuer's attestation", func(e *env) []byte {
			// UnivB's oracle (same key id, different key) attests to the same
			// diploma; ITB's registered key does not verify it.
			return e.attest(att{msp: univB, id: "d1", hash: hash})
		}, "E_ATTESTATION_BAD_SIGNATURE"},
		{"forged: attacker key under a registered key id", func(e *env) []byte {
			_, rogue, _ := ed25519.GenerateKey(rand.Reader)
			s, _ := attestation.NewSigner(itb, oracleKeyID, rogue)
			return signWith(e, s, att{id: "d1", hash: hash})
		}, "E_ATTESTATION_BAD_SIGNATURE"},
		{"unknown key id", func(e *env) []byte {
			_, rogue, _ := ed25519.GenerateKey(rand.Reader)
			s, _ := attestation.NewSigner(itb, "rogue-key", rogue)
			return signWith(e, s, att{id: "d1", hash: hash})
		}, "E_ATTESTATION_UNKNOWN_KEY"},
		{"signature under the v1 context", func(e *env) []byte {
			return v1Signed(t, e, e.attest(att{id: "d1", hash: hash}))
		}, "E_ATTESTATION_BAD_SIGNATURE"},
		{"tampered payload", func(e *env) []byte {
			raw := e.attest(att{id: "d1", hash: hash, status: attestation.NotGraduated})
			var env attestation.Envelope
			_ = json.Unmarshal(raw, &env)
			env.Payload = []byte(strings.Replace(string(env.Payload), "NOT_GRADUATED", "GRADUATED", 1))
			out, _ := json.Marshal(env)
			return out
		}, "E_ATTESTATION_BAD_SIGNATURE"},
		{"expired against tx timestamp", func(e *env) []byte {
			return e.attest(att{id: "d1", hash: hash, observed: t0.Add(-time.Hour), validity: 30 * time.Minute})
		}, "E_ATTESTATION_EXPIRED"},
		{"stale against tx timestamp", func(e *env) []byte {
			return e.attest(att{id: "d1", hash: hash, observed: t0.Add(-6 * time.Minute), validity: time.Hour})
		}, "E_ATTESTATION_STALE"},
		{"observed in the future of tx timestamp", func(e *env) []byte {
			return e.attest(att{id: "d1", hash: hash, observed: t0.Add(2 * time.Minute)})
		}, "E_ATTESTATION_NOT_YET_VALID"},
		{"empty holderRef signed by oracle", func(e *env) []byte {
			// Signer refuses this, so craft it with the raw key.
			return rawPayload(t, e, itb, func(p *attestation.Payload) { p.HolderRef = "" }, att{id: "d1", hash: hash})
		}, "E_ATTESTATION_MALFORMED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			raw := tc.prep(e)
			before := e.snapshot()
			_, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw), "d1", hash)
			wantCode(t, err, tc.code)
			if !sameState(before, e.snapshot()) {
				t.Fatal("rejected issuance wrote state")
			}
		})
	}
}

func TestFreshnessBoundaries(t *testing.T) {
	hash := digestOf("a")
	for _, tc := range []struct {
		name     string
		observed time.Time
		validity time.Duration
		ok       bool
	}{
		{"exactly max age", t0.Add(-5 * time.Minute), time.Hour, true},
		{"one second over max age", t0.Add(-5*time.Minute - time.Second), time.Hour, false},
		{"exactly clock skew ahead", t0.Add(time.Minute), time.Hour, true},
		{"one second beyond skew", t0.Add(time.Minute + time.Second), time.Hour, false},
		{"expires after tx time", t0.Add(-time.Minute), time.Minute + time.Second, true},
		{"expires at tx time", t0.Add(-time.Minute), time.Minute, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			raw := e.attest(att{id: "d1", hash: hash, observed: tc.observed, validity: tc.validity})
			_, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw), "d1", hash)
			if (err == nil) != tc.ok {
				t.Fatalf("ok=%v, err=%v", tc.ok, err)
			}
		})
	}
}

// A key revoked on the ledger never verifies, even for an attestation signed
// before the revocation; an unrelated second key keeps working.
func TestRevokedOracleKeyIsRejected(t *testing.T) {
	e := newEnv(t)
	pre := e.attest(att{id: "d1", hash: digestOf("a")})
	if _, err := e.c.RevokeOracleKey(e.ctx(RegulatorMSP, RoleGovernanceAdmin), itb, oracleKeyID); err != nil {
		t.Fatal(err)
	}
	before := e.snapshot()
	_, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, pre), "d1", digestOf("a"))
	wantCode(t, err, "E_ATTESTATION_UNKNOWN_KEY")
	if !sameState(before, e.snapshot()) {
		t.Fatal("rejected issuance wrote state")
	}
	// Rotation: register a second key, sign with it, issuance works.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	if _, err := e.c.RegisterOracleKey(e.ctx(RegulatorMSP, RoleGovernanceAdmin), itb, "key-2026-2", base64.StdEncoding.EncodeToString(pub)); err != nil {
		t.Fatal(err)
	}
	s, _ := attestation.NewSigner(itb, "key-2026-2", priv)
	raw := signWith(e, s, att{id: "d1", hash: digestOf("a")})
	if _, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw), "d1", digestOf("a")); err != nil {
		t.Fatalf("rotated key rejected: %v", err)
	}
}

func TestNoRegisteredKeysMeansNoIssuance(t *testing.T) {
	e := newEnv(t)
	raw := e.attest(att{id: "d1", hash: digestOf("a")})
	if _, err := e.c.RevokeOracleKey(e.ctx(RegulatorMSP, RoleGovernanceAdmin), itb, oracleKeyID); err != nil {
		t.Fatal(err)
	}
	_, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, raw), "d1", digestOf("a"))
	wantCode(t, err, "E_ATTESTATION_UNKNOWN_KEY")
}

// One challenge, one transaction. The oracle signs two different diplomas with
// the same challenge (the registrar chose it); the second is refused, and so is
// the same attestation again.
func TestChallengeIsSingleUse(t *testing.T) {
	e := newEnv(t)
	ch, _ := attestation.NewChallenge()
	first := e.attest(att{id: "d1", hash: digestOf("a"), nim: "NIM-1", challenge: ch})
	second := e.attest(att{id: "d2", hash: digestOf("b"), nim: "NIM-2", challenge: ch})
	if _, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, first), "d1", digestOf("a")); err != nil {
		t.Fatal(err)
	}
	before := e.snapshot()
	_, err := e.c.IssueDiploma(e.withAttestation(itb, RoleRegistrar, second), "d2", digestOf("b"))
	wantCode(t, err, "E_ATTESTATION_CHALLENGE_REUSED")
	if !sameState(before, e.snapshot()) {
		t.Fatal("rejected issuance wrote state")
	}
	// The stored challenge is the only trace of the attestation on public state
	// besides the digest in the record, and holds just the tx ID.
	key, _ := e.ctx(itb, "").GetStub().CreateCompositeKey("challenge", []string{ch})
	if got := string(e.led.state[key]); !strings.HasPrefix(got, "tx-") {
		t.Fatalf("challenge record = %q", got)
	}
	// Reusing it for a replacement is refused too.
	third := e.attest(att{id: "d3", hash: digestOf("c"), nim: "NIM-1", challenge: ch})
	_, err = e.c.ReplaceDiploma(e.withAttestation(itb, RoleIssuerAdmin, third), "d1", "d3", digestOf("c"), "ADMIN_ERROR")
	wantCode(t, err, "E_ATTESTATION_CHALLENGE_REUSED")
}

// signWith signs an attestation request with an arbitrary Signer.
func signWith(e *env, s *attestation.Signer, a att) []byte {
	e.t.Helper()
	ch, _ := attestation.NewChallenge()
	raw, err := s.Sign(attestation.Request{Purpose: attestation.PurposeIssue, IssuerMSP: itb, DiplomaID: a.id, DocumentDigest: a.hash, Challenge: ch},
		attestation.Graduated, e.now, e.now.Add(10*time.Minute),
		attestation.Binding{HolderRef: holderRefFor("NIM-1"), ClaimsDigest: digestOf("c")})
	if err != nil {
		e.t.Fatal(err)
	}
	return raw
}

// v1Signed re-signs a valid attestation's payload under the old v1 context
// string with the registered oracle key.
func v1Signed(t *testing.T, e *env, raw []byte) []byte {
	t.Helper()
	var env attestation.Envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatal(err)
	}
	sig, err := e.oracle[itb].Sign(nil, env.Payload, &ed25519.Options{Context: "diploma-attestation-v1"})
	if err != nil {
		t.Fatal(err)
	}
	env.Signature = sig
	out, _ := json.Marshal(env)
	return out
}

// rawPayload signs a hand-built payload with the registered key under the real
// v2 context, to reach verifier branches Signer would refuse.
func rawPayload(t *testing.T, e *env, msp string, mutate func(*attestation.Payload), a att) []byte {
	t.Helper()
	ch, _ := attestation.NewChallenge()
	p := attestation.Payload{Version: attestation.Version, Purpose: attestation.PurposeIssue, IssuerMSP: msp, DiplomaID: a.id,
		DocumentDigest: a.hash, AcademicStatus: attestation.Graduated, HolderRef: holderRefFor("NIM-1"), ClaimsDigest: digestOf("c"),
		Challenge: ch, ObservedAt: e.now.Format(time.RFC3339), ExpiresAt: e.now.Add(time.Minute).Format(time.RFC3339), KeyID: oracleKeyID}
	mutate(&p)
	payload, _ := json.Marshal(p)
	sig, err := e.oracle[msp].Sign(nil, payload, &ed25519.Options{Context: "diploma-attestation-v2"})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(attestation.Envelope{KeyID: oracleKeyID, Payload: payload, Signature: sig})
	return out
}
