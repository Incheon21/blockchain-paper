package service

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/oracle/claims"
	"github.com/Incheon21/blockchain-paper/oracle/siakad"
	"github.com/Incheon21/blockchain-paper/oracle/store"
)

const (
	apiKey    = "test-oracle-key"
	keyID     = "test-key-1"
	issuer    = "ITBMSP"
	diplomaID = "diploma-001"
)

var (
	holderKey = []byte("holder-hmac-key-for-tests")
	claimsKey = []byte("claims-hmac-key-for-tests")
	t0        = time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
)

// fakeSiakad is a controllable siakad.Client.
type fakeSiakad struct {
	mu   sync.Mutex
	recs map[string]siakad.Record
	err  error
}

func (f *fakeSiakad) Lookup(_ context.Context, nim string) (siakad.Record, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return siakad.Record{}, f.err
	}
	r, ok := f.recs[nim]
	if !ok {
		return siakad.Record{}, siakad.ErrNotFound
	}
	return r, nil
}

func (f *fakeSiakad) set(r siakad.Record) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recs[r.NIM] = r
}

func (f *fakeSiakad) fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.err = err
}

var budi = siakad.Record{NIM: "13520001", Name: "Budi Santoso", Program: "Teknik Informatika",
	Status: siakad.StatusGraduated, GraduationDate: "2024-07-20", CertificateNumber: "ITB/2024/IJZ/000101"}

type harness struct {
	t        *testing.T
	srv      *httptest.Server
	fake     *fakeSiakad
	store    *store.Store
	pub      ed25519.PublicKey
	verifier *attestation.Verifier
	logs     *bytes.Buffer
	opt      Options
}

func newHarness(t *testing.T, client siakad.Client) *harness {
	t.Helper()
	h := &harness{t: t, logs: &bytes.Buffer{}}
	if client == nil {
		h.fake = &fakeSiakad{recs: map[string]siakad.Record{}}
		h.fake.set(budi)
		client = h.fake
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	h.pub = pub
	st, err := store.Open(filepath.Join(t.TempDir(), "store.json"), holderKey)
	if err != nil {
		t.Fatal(err)
	}
	h.store = st
	h.opt = Options{APIKey: apiKey, HolderKey: holderKey, ClaimsKey: claimsKey, KeyID: keyID, PrivateKey: priv,
		Issuers: []string{"ITBMSP", "UnivBMSP"}, Default: client, Store: st, TTL: 2 * time.Minute,
		MaxBodyBytes: 4096, Now: func() time.Time { return t0 },
		Logger: slog.New(slog.NewTextHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	h.start()
	h.verifier = attestation.NewVerifier(attestation.Policy{MaxAge: 5 * time.Minute, ClockSkew: time.Minute, Now: func() time.Time { return t0 }})
	for _, msp := range h.opt.Issuers {
		if err := h.verifier.TrustKey(msp, keyID, pub); err != nil {
			t.Fatal(err)
		}
	}
	return h
}

func (h *harness) start() {
	s, err := New(h.opt)
	if err != nil {
		h.t.Fatal(err)
	}
	h.srv = httptest.NewServer(s.Handler())
	h.t.Cleanup(h.srv.Close)
}

func digest(c byte) string { return strings.Repeat(string(c), 64) }

type attestIn map[string]any

func issueBody(chal string, c claims.Claims) attestIn {
	return attestIn{"purpose": "ISSUE", "issuerMSP": issuer, "diplomaId": diplomaID, "documentDigest": digest('a'),
		"challenge": chal, "claims": c}
}

func verifyBody(chal string) attestIn {
	return attestIn{"purpose": "VERIFY", "issuerMSP": issuer, "diplomaId": diplomaID, "documentDigest": digest('a'), "challenge": chal}
}

func goodClaims() claims.Claims {
	return claims.Claims{Name: budi.Name, NIM: budi.NIM, Program: budi.Program,
		GraduationDate: budi.GraduationDate, CertificateNumber: budi.CertificateNumber}
}

func (h *harness) rawPost(auth string, body []byte) (int, []byte) {
	h.t.Helper()
	req, _ := http.NewRequest("POST", h.srv.URL+"/attest", bytes.NewReader(body))
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

type attestOut struct {
	Envelope       json.RawMessage `json:"envelope"`
	AcademicStatus string          `json:"academicStatus"`
	Reason         string          `json:"reason"`
}

func (h *harness) attest(body attestIn) (int, attestOut, []byte) {
	h.t.Helper()
	raw, _ := json.Marshal(body)
	code, out := h.rawPost("Bearer "+apiKey, raw)
	var o attestOut
	if code == 200 {
		if err := json.Unmarshal(out, &o); err != nil {
			h.t.Fatalf("bad response: %v: %s", err, out)
		}
	}
	return code, o, out
}

func reqOf(in attestIn) attestation.Request {
	return attestation.Request{Purpose: attestation.Purpose(in["purpose"].(string)), IssuerMSP: in["issuerMSP"].(string),
		DiplomaID: in["diplomaId"].(string), DocumentDigest: in["documentDigest"].(string), Challenge: in["challenge"].(string)}
}

func chal(n int) string { return strings.Repeat(hex.EncodeToString([]byte{byte(n)}), 32) }

// mustAttest posts and verifies the returned envelope with the attestation Verifier.
func (h *harness) mustAttest(in attestIn, wantStatus, wantReason string) attestation.Result {
	h.t.Helper()
	code, out, body := h.attest(in)
	if code != 200 {
		h.t.Fatalf("code %d: %s", code, body)
	}
	if out.AcademicStatus != wantStatus || out.Reason != wantReason {
		h.t.Fatalf("got %s/%s want %s/%s", out.AcademicStatus, out.Reason, wantStatus, wantReason)
	}
	res := h.verifier.Verify(out.Envelope, reqOf(in))
	if res.Status != attestation.Valid {
		h.t.Fatalf("envelope did not verify: %s", res.Status)
	}
	if string(res.AcademicStatus) != wantStatus {
		h.t.Fatalf("signed status %s differs from response %s", res.AcademicStatus, wantStatus)
	}
	return res
}

func TestIssueGraduated(t *testing.T) {
	h := newHarness(t, nil)
	in := issueBody(chal(1), goodClaims())
	res := h.mustAttest(in, "GRADUATED", "OK")
	c := claims.Normalize(goodClaims())
	if res.HolderRef != claims.HMACHex(holderKey, []byte(budi.NIM)) {
		t.Error("holderRef is not HMAC(holderKey, NIM)")
	}
	if res.ClaimsDigest != claims.HMACHex(claimsKey, claims.Canonical(c)) {
		t.Error("claimsDigest is not HMAC(claimsKey, canonical claims)")
	}
	p := res.Payload
	if p.Version != 2 || p.Purpose != attestation.PurposeIssue || p.KeyID != keyID || p.Challenge != chal(1) {
		t.Errorf("payload %+v", p)
	}
	obs, _ := time.Parse(time.RFC3339, p.ObservedAt)
	exp, _ := time.Parse(time.RFC3339, p.ExpiresAt)
	if !obs.Equal(t0) || exp.Sub(obs) != 2*time.Minute {
		t.Errorf("validity window %s .. %s", p.ObservedAt, p.ExpiresAt)
	}
}

func TestIssueClaimsComparison(t *testing.T) {
	tests := []struct {
		name       string
		mutate     func(*claims.Claims)
		wantStatus string
		wantReason string
	}{
		{"exact", func(*claims.Claims) {}, "GRADUATED", "OK"},
		{"name case-insensitive", func(c *claims.Claims) { c.Name = "BUDI santoso" }, "GRADUATED", "OK"},
		{"padded whitespace", func(c *claims.Claims) { c.Name, c.Program = "  Budi Santoso  ", "\tTeknik Informatika\n" }, "GRADUATED", "OK"},
		{"printed name altered", func(c *claims.Claims) { c.Name = "Budi Santosa" }, "NOT_GRADUATED", "CLAIMS_MISMATCH"},
		{"program altered", func(c *claims.Claims) { c.Program = "Teknik Elektro" }, "NOT_GRADUATED", "CLAIMS_MISMATCH"},
		{"date altered", func(c *claims.Claims) { c.GraduationDate = "2023-07-20" }, "NOT_GRADUATED", "CLAIMS_MISMATCH"},
		{"certificate altered", func(c *claims.Claims) { c.CertificateNumber = "ITB/2024/IJZ/999999" }, "NOT_GRADUATED", "CLAIMS_MISMATCH"},
		{"other student's nim", func(c *claims.Claims) { c.NIM = "99999999" }, "NO_RECORD", "UNKNOWN_STUDENT"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			c := goodClaims()
			tc.mutate(&c)
			res := h.mustAttest(issueBody(chal(2), c), tc.wantStatus, tc.wantReason)
			// Negative answers must never be usable as a successful graduation.
			if tc.wantStatus != "GRADUATED" && res.AcademicStatus == attestation.Graduated {
				t.Fatal("signed GRADUATED")
			}
			_, found, _ := h.store.Get(issuer, diplomaID)
			if found != (tc.wantStatus == "GRADUATED") {
				t.Fatalf("store has binding = %v", found)
			}
		})
	}
}

func TestIssueUnicodeNFC(t *testing.T) {
	h := newHarness(t, nil)
	h.fake.set(siakad.Record{NIM: "100", Name: "José Álvarez", Program: "P", Status: siakad.StatusGraduated,
		GraduationDate: "2024-01-02", CertificateNumber: "C-1"})
	c := claims.Claims{Name: "José Álvarez", NIM: "100", Program: "P", GraduationDate: "2024-01-02", CertificateNumber: "C-1"}
	h.mustAttest(issueBody(chal(3), c), "GRADUATED", "OK")
}

func TestIssueSiakadStatuses(t *testing.T) {
	tests := []struct {
		name       string
		rec        *siakad.Record
		wantStatus string
		wantReason string
	}{
		{"active student", &siakad.Record{NIM: budi.NIM, Name: budi.Name, Program: budi.Program, Status: siakad.StatusActive}, "NOT_GRADUATED", "NOT_YET_GRADUATED"},
		{"withdrawn", &siakad.Record{NIM: budi.NIM, Name: budi.Name, Program: budi.Program, Status: siakad.StatusWithdrawn}, "NOT_GRADUATED", "NOT_YET_GRADUATED"},
		{"unknown nim", nil, "NO_RECORD", "UNKNOWN_STUDENT"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, nil)
			delete(h.fake.recs, budi.NIM)
			if tc.rec != nil {
				h.fake.set(*tc.rec)
			}
			h.mustAttest(issueBody(chal(4), goodClaims()), tc.wantStatus, tc.wantReason)
		})
	}
}

func TestSiakadFailures(t *testing.T) {
	for _, purpose := range []string{"ISSUE", "VERIFY"} {
		t.Run(purpose, func(t *testing.T) {
			h := newHarness(t, nil)
			// VERIFY needs an existing binding first.
			h.mustAttest(issueBody(chal(5), goodClaims()), "GRADUATED", "OK")
			h.fake.fail(siakad.ErrUnavailable)
			in := issueBody(chal(6), goodClaims())
			if purpose == "VERIFY" {
				in = verifyBody(chal(6))
			}
			if code, _, body := h.attest(in); code != 503 {
				t.Fatalf("code %d: %s", code, body)
			}
			// A SIAKAD that answers for the wrong student is not trusted.
			h.fake.fail(nil)
			h.fake.set(siakad.Record{NIM: "somebody-else", Name: budi.Name, Program: budi.Program, Status: siakad.StatusGraduated,
				GraduationDate: budi.GraduationDate, CertificateNumber: budi.CertificateNumber})
			h.fake.recs[budi.NIM] = h.fake.recs["somebody-else"]
			if code, _, _ := h.attest(in); code != 503 {
				t.Fatalf("wrong-student answer: code %d", code)
			}
		})
	}
}

func TestVerifyAfterIssueAndStatusFlip(t *testing.T) {
	h := newHarness(t, nil)
	issue := h.mustAttest(issueBody(chal(7), goodClaims()), "GRADUATED", "OK")

	v := h.mustAttest(verifyBody(chal(8)), "GRADUATED", "OK")
	if v.HolderRef != "" || v.ClaimsDigest != "" || v.Payload.Purpose != attestation.PurposeVerify {
		t.Fatalf("VERIFY payload carries issue data: %+v", v.Payload)
	}
	_ = issue

	// SIAKAD later withdraws the student (degree annulled).
	h.fake.set(siakad.Record{NIM: budi.NIM, Name: budi.Name, Program: budi.Program, Status: siakad.StatusWithdrawn})
	h.mustAttest(verifyBody(chal(9)), "NOT_GRADUATED", "NOT_YET_GRADUATED")

	// And flips back.
	h.fake.set(budi)
	h.mustAttest(verifyBody(chal(10)), "GRADUATED", "OK")

	// Student erased from SIAKAD.
	delete(h.fake.recs, budi.NIM)
	h.mustAttest(verifyBody(chal(11)), "NO_RECORD", "UNKNOWN_STUDENT")
}

func TestVerifyUnknownDiplomaAndWrongIssuer(t *testing.T) {
	h := newHarness(t, nil)
	h.mustAttest(verifyBody(chal(12)), "NO_RECORD", "UNKNOWN_STUDENT") // never issued
	h.mustAttest(issueBody(chal(13), goodClaims()), "GRADUATED", "OK")
	in := verifyBody(chal(14))
	in["issuerMSP"] = "UnivBMSP" // issued by ITB, asked as UnivB
	h.mustAttest(in, "NO_RECORD", "UNKNOWN_STUDENT")
}

func TestPurposeSeparation(t *testing.T) {
	h := newHarness(t, nil)
	_, out, _ := h.attest(issueBody(chal(15), goodClaims()))
	// An ISSUE attestation must not verify as VERIFY evidence, and vice versa.
	r := reqOf(verifyBody(chal(15)))
	if res := h.verifier.Verify(out.Envelope, r); res.Status == attestation.Valid {
		t.Fatal("ISSUE attestation accepted for VERIFY")
	}
	_, out, _ = h.attest(verifyBody(chal(16)))
	r = reqOf(issueBody(chal(16), goodClaims()))
	if res := h.verifier.Verify(out.Envelope, r); res.Status == attestation.Valid {
		t.Fatal("VERIFY attestation accepted for ISSUE")
	}
}

func TestStorePersistsAcrossRestart(t *testing.T) {
	h := newHarness(t, nil)
	h.mustAttest(issueBody(chal(17), goodClaims()), "GRADUATED", "OK")
	h.srv.Close()
	// Fresh process: reopen the store from disk.
	st2, err := store.Open(h.storePath(), holderKey)
	if err != nil {
		t.Fatal(err)
	}
	h.opt.Store = st2
	h.start()
	h.mustAttest(verifyBody(chal(18)), "GRADUATED", "OK")
}

func (h *harness) storePath() string {
	// The store was opened in a temp dir created by newHarness.
	return h.store.Path()
}

func TestDiplomaIDConflictAndIdempotency(t *testing.T) {
	h := newHarness(t, nil)
	h.mustAttest(issueBody(chal(19), goodClaims()), "GRADUATED", "OK")
	h.mustAttest(issueBody(chal(20), goodClaims()), "GRADUATED", "OK") // same holder: idempotent

	other := siakad.Record{NIM: "13520002", Name: "Siti Rahmawati", Program: "Teknik Elektro", Status: siakad.StatusGraduated,
		GraduationDate: "2024-07-20", CertificateNumber: "ITB/2024/IJZ/000102"}
	h.fake.set(other)
	c := claims.Claims{Name: other.Name, NIM: other.NIM, Program: other.Program, GraduationDate: other.GraduationDate, CertificateNumber: other.CertificateNumber}
	if code, _, body := h.attest(issueBody(chal(21), c)); code != 409 {
		t.Fatalf("code %d: %s", code, body)
	}
	// The original binding is untouched.
	h.mustAttest(verifyBody(chal(22)), "GRADUATED", "OK")
}

func TestAuth(t *testing.T) {
	h := newHarness(t, nil)
	raw, _ := json.Marshal(issueBody(chal(23), goodClaims()))
	for name, auth := range map[string]string{
		"missing":        "",
		"wrong":          "Bearer nope",
		"empty bearer":   "Bearer ",
		"basic scheme":   "Basic " + base64.StdEncoding.EncodeToString([]byte(apiKey)),
		"bare key":       apiKey,
		"lowercase":      "bearer " + apiKey,
		"prefix of key":  "Bearer " + apiKey[:5],
		"key plus extra": "Bearer " + apiKey + "x",
	} {
		t.Run(name, func(t *testing.T) {
			if code, _ := h.rawPost(auth, raw); code != 401 {
				t.Fatalf("code %d", code)
			}
		})
	}
	if _, found, _ := h.store.Get(issuer, diplomaID); found {
		t.Fatal("unauthenticated request changed state")
	}
	// Open endpoints.
	for _, p := range []string{"/healthz", "/keys"} {
		resp, err := http.Get(h.srv.URL + p)
		if err != nil || resp.StatusCode != 200 {
			t.Fatalf("%s: %v %v", p, err, resp)
		}
		resp.Body.Close()
	}
	// Auth is checked before the body is read: garbage with no key is 401, not 400.
	if code, _ := h.rawPost("", []byte("garbage")); code != 401 {
		t.Fatalf("garbage unauth code %d", code)
	}
}

func TestKeysEndpoint(t *testing.T) {
	h := newHarness(t, nil)
	resp, err := http.Get(h.srv.URL + "/keys")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var ks []struct{ KeyID, PublicKey string }
	if err := json.NewDecoder(resp.Body).Decode(&ks); err != nil || len(ks) != 1 {
		t.Fatalf("keys: %v %v", ks, err)
	}
	pub, err := base64.StdEncoding.DecodeString(ks[0].PublicKey)
	if err != nil || ks[0].KeyID != keyID || !ed25519.PublicKey(pub).Equal(h.pub) {
		t.Fatalf("unexpected key %+v", ks[0])
	}
	// The advertised key verifies a live attestation.
	v := attestation.NewVerifier(attestation.Policy{MaxAge: 5 * time.Minute, ClockSkew: time.Minute, Now: func() time.Time { return t0 }})
	v.TrustKey(issuer, ks[0].KeyID, pub)
	h.verifier = v
	h.mustAttest(issueBody(chal(24), goodClaims()), "GRADUATED", "OK")
}

func TestRequestValidation(t *testing.T) {
	h := newHarness(t, nil)
	mut := func(f func(attestIn)) attestIn {
		in := issueBody(chal(25), goodClaims())
		f(in)
		return in
	}
	tests := []struct {
		name string
		in   attestIn
		code int
	}{
		{"bad purpose", mut(func(m attestIn) { m["purpose"] = "REVOKE" }), 400},
		{"empty purpose", mut(func(m attestIn) { m["purpose"] = "" }), 400},
		{"lowercase purpose", mut(func(m attestIn) { m["purpose"] = "issue" }), 400},
		{"unknown issuer", mut(func(m attestIn) { m["issuerMSP"] = "EvilMSP" }), 400},
		{"bad issuer chars", mut(func(m attestIn) { m["issuerMSP"] = "ITB MSP/../" }), 400},
		{"bad diploma id", mut(func(m attestIn) { m["diplomaId"] = "a b" }), 400},
		{"empty diploma id", mut(func(m attestIn) { m["diplomaId"] = "" }), 400},
		{"uppercase digest", mut(func(m attestIn) { m["documentDigest"] = strings.Repeat("A", 64) }), 400},
		{"short digest", mut(func(m attestIn) { m["documentDigest"] = "abc" }), 400},
		{"short challenge", mut(func(m attestIn) { m["challenge"] = "abcd" }), 400},
		{"missing claims", mut(func(m attestIn) { delete(m, "claims") }), 400},
		{"null claims", mut(func(m attestIn) { m["claims"] = nil }), 400},
		{"bad graduation date", mut(func(m attestIn) {
			c := goodClaims()
			c.GraduationDate = "20 July 2024"
			m["claims"] = c
		}), 400},
		{"empty claim field", mut(func(m attestIn) {
			c := goodClaims()
			c.Name = "  "
			m["claims"] = c
		}), 400},
		{"control char in claim", mut(func(m attestIn) {
			c := goodClaims()
			c.Name = "a\u0000b"
			m["claims"] = c
		}), 400},
		{"unknown field", mut(func(m attestIn) { m["admin"] = true }), 400},
		{"claims on VERIFY", mut(func(m attestIn) { m["purpose"] = "VERIFY" }), 400},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, _, body := h.attest(tc.in)
			if code != tc.code {
				t.Fatalf("code %d: %s", code, body)
			}
			if strings.Contains(string(body), budi.NIM) {
				t.Fatalf("error echoes NIM: %s", body)
			}
		})
	}
	for name, raw := range map[string]string{
		"not json":      "nope",
		"empty body":    "",
		"json array":    "[]",
		"trailing data": `{"purpose":"VERIFY"} {"x":1}`,
	} {
		t.Run(name, func(t *testing.T) {
			if code, _ := h.rawPost("Bearer "+apiKey, []byte(raw)); code != 400 {
				t.Fatalf("code %d", code)
			}
		})
	}
}

func TestBodyTooLarge(t *testing.T) {
	h := newHarness(t, nil)
	c := goodClaims()
	c.Name = strings.Repeat("x", 5000)
	raw, _ := json.Marshal(issueBody(chal(26), c))
	if code, _ := h.rawPost("Bearer "+apiKey, raw); code != 413 {
		t.Fatalf("code %d", code)
	}
}

func TestMethodNotAllowed(t *testing.T) {
	h := newHarness(t, nil)
	resp, err := http.Get(h.srv.URL + "/attest")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 405 && resp.StatusCode != 404 {
		t.Fatalf("code %d", resp.StatusCode)
	}
}

// secrets that must never appear in logs, responses' signed payloads, or errors.
var piiNeedles = []string{budi.NIM, budi.Name, "Budi", "Santoso", budi.Program, budi.CertificateNumber, budi.GraduationDate}

func TestNoPIIInLogsOrSignedPayload(t *testing.T) {
	h := newHarness(t, nil)
	// Exercise success, mismatch, unknown, SIAKAD failure, bad request, auth failure, verify.
	h.attest(issueBody(chal(30), goodClaims()))
	bad := goodClaims()
	bad.Name = "Budi Santosa"
	h.attest(issueBody(chal(31), bad))
	h.attest(verifyBody(chal(32)))
	h.fake.fail(siakad.ErrUnavailable)
	h.attest(verifyBody(chal(33)))
	h.fake.fail(nil)
	delete(h.fake.recs, budi.NIM)
	h.attest(issueBody(chal(34), goodClaims()))
	h.rawPost("Bearer wrong", []byte(`{"claims":{"nim":"13520001"}}`))
	h.rawPost("Bearer "+apiKey, []byte(`{"claims":{"nim":"13520001","name":"Budi"`))

	logs := h.logs.String()
	if !strings.Contains(logs, "attested") {
		t.Fatal("expected log lines")
	}
	for _, n := range piiNeedles {
		if strings.Contains(logs, n) {
			t.Errorf("logs contain %q", n)
		}
	}

	// Signed payloads.
	h.fake.set(budi)
	for _, in := range []attestIn{issueBody(chal(35), goodClaims()), verifyBody(chal(36))} {
		_, out, _ := h.attest(in)
		var env attestation.Envelope
		if err := json.Unmarshal(out.Envelope, &env); err != nil {
			t.Fatal(err)
		}
		for _, n := range piiNeedles {
			if bytes.Contains(env.Payload, []byte(n)) || bytes.Contains(out.Envelope, []byte(n)) {
				t.Errorf("payload contains %q: %s", n, env.Payload)
			}
		}
	}
}

func TestResponseDoesNotRevealMismatchedField(t *testing.T) {
	h := newHarness(t, nil)
	c := goodClaims()
	c.Name = "Budi Santosa"
	_, out, body := h.attest(issueBody(chal(37), c))
	if out.Reason != "CLAIMS_MISMATCH" || strings.Contains(string(body), "name") && strings.Contains(string(body), "Santoso") {
		t.Fatalf("response %s", body)
	}
}

func TestNewValidation(t *testing.T) {
	h := newHarness(t, nil)
	good := h.opt
	for name, mutate := range map[string]func(*Options){
		"no api key":   func(o *Options) { o.APIKey = "" },
		"short holder": func(o *Options) { o.HolderKey = []byte("x") },
		"short claims": func(o *Options) { o.ClaimsKey = []byte("x") },
		"bad key":      func(o *Options) { o.PrivateKey = nil },
		"no store":     func(o *Options) { o.Store = nil },
		"no issuers":   func(o *Options) { o.Issuers = nil },
		"no siakad":    func(o *Options) { o.Default = nil },
		"bad issuer":   func(o *Options) { o.Issuers = []string{"bad msp"} },
	} {
		t.Run(name, func(t *testing.T) {
			o := good
			mutate(&o)
			if _, err := New(o); err == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestSameDiplomaIDAtAnotherIssuerCannotBlockOrBeBlocked(t *testing.T) {
	h := newHarness(t, nil)
	other := siakad.Record{NIM: "13520002", Name: "Siti Rahmawati", Program: "Teknik Elektro", Status: siakad.StatusGraduated,
		GraduationDate: "2024-07-20", CertificateNumber: "ITB/2024/IJZ/000102"}
	h.fake.set(other)
	oc := claims.Claims{Name: other.Name, NIM: other.NIM, Program: other.Program,
		GraduationDate: other.GraduationDate, CertificateNumber: other.CertificateNumber}
	// UnivB binds the ID first, with a different holder.
	in := issueBody(chal(30), oc)
	in["issuerMSP"] = "UnivBMSP"
	h.mustAttest(in, "GRADUATED", "OK")
	// ITB can still bind the same ID to its own holder.
	h.mustAttest(issueBody(chal(31), goodClaims()), "GRADUATED", "OK")
	// And each issuer's VERIFY resolves its own binding.
	h.mustAttest(verifyBody(chal(32)), "GRADUATED", "OK")
	v := verifyBody(chal(33))
	v["issuerMSP"] = "UnivBMSP"
	h.mustAttest(v, "GRADUATED", "OK")
}

func (h *harness) erase(auth, issuerMSP, id string) int {
	h.t.Helper()
	req, _ := http.NewRequest("DELETE", h.srv.URL+"/holders/"+issuerMSP+"/"+id, nil)
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

func TestEraseHolder(t *testing.T) {
	h := newHarness(t, nil)
	h.mustAttest(issueBody(chal(34), goodClaims()), "GRADUATED", "OK")
	// Another issuer's binding under the same ID must survive.
	h.fake.set(siakad.Record{NIM: "13520002", Name: "Siti Rahmawati", Program: "Teknik Elektro", Status: siakad.StatusGraduated,
		GraduationDate: "2024-07-20", CertificateNumber: "ITB/2024/IJZ/000102"})
	in := issueBody(chal(35), claims.Claims{Name: "Siti Rahmawati", NIM: "13520002", Program: "Teknik Elektro",
		GraduationDate: "2024-07-20", CertificateNumber: "ITB/2024/IJZ/000102"})
	in["issuerMSP"] = "UnivBMSP"
	h.mustAttest(in, "GRADUATED", "OK")

	bearer := "Bearer " + apiKey
	if code := h.erase("", issuer, diplomaID); code != 401 {
		t.Fatalf("unauthenticated: %d", code)
	}
	if code := h.erase("Bearer nope", issuer, diplomaID); code != 401 {
		t.Fatalf("wrong key: %d", code)
	}
	if _, found, _ := h.store.Get(issuer, diplomaID); !found {
		t.Fatal("unauthenticated request erased the binding")
	}
	for _, bad := range [][2]string{{"IT%20B", diplomaID}, {issuer, "a%2Fb"}, {issuer, strings.Repeat("a", 129)}, {issuer, "d.1"}} {
		if code := h.erase(bearer, bad[0], bad[1]); code != 400 && code != 404 {
			t.Fatalf("%v: %d", bad, code)
		}
	}
	if code := h.erase(bearer, issuer, diplomaID); code != 204 {
		t.Fatalf("erase: %d", code)
	}
	if code := h.erase(bearer, issuer, diplomaID); code != 204 { // idempotent
		t.Fatalf("second erase: %d", code)
	}
	if code := h.erase(bearer, issuer, "never-issued"); code != 204 {
		t.Fatalf("erase unknown: %d", code)
	}
	if _, found, _ := h.store.Get(issuer, diplomaID); found {
		t.Fatal("binding survived")
	}
	h.mustAttest(verifyBody(chal(36)), "NO_RECORD", "UNKNOWN_STUDENT")
	v := verifyBody(chal(37))
	v["issuerMSP"] = "UnivBMSP"
	h.mustAttest(v, "GRADUATED", "OK")
	if strings.Contains(h.logs.String(), diplomaID) {
		t.Fatal("diploma id in logs")
	}
}

func TestIssueNameLookalikesAndBadNIM(t *testing.T) {
	h := newHarness(t, nil)
	ken := siakad.Record{NIM: "13520007", Name: "Kenneth Sasmito", Program: "Teknik Informatika",
		Status: siakad.StatusGraduated, GraduationDate: "2024-07-20", CertificateNumber: "ITB/2024/IJZ/000107"}
	h.fake.set(ken)
	c := claims.Claims{Name: ken.Name, NIM: ken.NIM, Program: ken.Program, GraduationDate: ken.GraduationDate, CertificateNumber: ken.CertificateNumber}
	h.mustAttest(issueBody(chal(40), c), "GRADUATED", "OK")
	for _, name := range []string{"\u212Aenneth Sasmito", "Kenneth Sa\u017Fmito"} { // Kelvin sign, long s
		c.Name = name
		h.mustAttest(issueBody(chal(41), c), "NOT_GRADUATED", "CLAIMS_MISMATCH")
	}
	for _, nim := range []string{"..", "a/b", "1?x=2"} {
		c := goodClaims()
		c.NIM = nim
		if code, _, body := h.attest(issueBody(chal(42), c)); code != 400 {
			t.Fatalf("nim %q: code %d: %s", nim, code, body)
		}
	}
}
