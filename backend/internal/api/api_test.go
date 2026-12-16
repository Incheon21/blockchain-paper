package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/api"
	"github.com/Incheon21/blockchain-paper/backend/internal/auth"
	"github.com/Incheon21/blockchain-paper/backend/internal/config"
	"github.com/Incheon21/blockchain-paper/backend/internal/testenv"
)

type harness struct {
	t   *testing.T
	env *testenv.Env
	idp *testenv.IDP
	srv *httptest.Server
	cfg *config.Config
}

func newHarness(t *testing.T, mutate ...func(*config.Config)) *harness {
	env := testenv.New(t)
	idp := testenv.NewIDP(t)
	cfg := &config.Config{CORSOrigins: []string{"http://localhost:5173"}, RateLimitPerMinute: 600, MaxBodyBytes: 1 << 20}
	for _, m := range mutate {
		m(cfg)
	}
	v := auth.NewValidator(idp.Issuer, idp.Audience, idp.JWKSURL())
	v.Now = env.Clock.Now
	s := &api.Server{
		Cfg: cfg, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Tokens: v, Store: env.Store,
		Verification: env.Verify, Issuance: env.Issuance, Shares: env.Shares, Erasure: env.Erasure, Admin: env.Admin,
	}
	h := &harness{t: t, env: env, idp: idp, cfg: cfg}
	h.srv = httptest.NewServer(s.Handler())
	t.Cleanup(h.srv.Close)
	return h
}

type actor struct {
	name string
	c    testenv.Claims
}

var (
	anon      = actor{name: "anonymous"}
	regulator = actor{"regulator", testenv.Claims{Sub: "reg", Roles: []string{"regulator-admin"}}}
	registrar = actor{"registrar", testenv.Claims{Sub: "rg", Roles: []string{"institution-registrar"}, MSP: "ITBMSP"}}
	instAdmin = actor{"inst-admin", testenv.Claims{Sub: "ad", Roles: []string{"institution-admin"}, MSP: "ITBMSP"}}
	student   = actor{"student", testenv.Claims{Sub: "st", Roles: []string{"student"}, NIM: "13521001"}}
)

func (h *harness) do(a actor, method, path string, body any) (int, []byte, http.Header) {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		if s, ok := body.(string); ok {
			rd = strings.NewReader(s)
		} else {
			b, _ := json.Marshal(body)
			rd = bytes.NewReader(b)
		}
	}
	req, _ := http.NewRequest(method, h.srv.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if a.name != "anonymous" {
		req.Header.Set("Authorization", "Bearer "+h.idp.Mint(h.t, h.env.Clock.Now(), a.c))
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header
}

const p = "/api/v1"

func TestRoleEnforcementForEveryEndpoint(t *testing.T) {
	h := newHarness(t)
	all := []actor{anon, regulator, registrar, instAdmin, student}
	type ep struct {
		method, path string
		body         any
		allowed      []actor // nil = public
	}
	eps := []ep{
		{"GET", "/diplomas", nil, []actor{registrar, instAdmin}},
		{"POST", "/diplomas", map[string]any{}, []actor{registrar}},
		{"GET", "/diplomas/abc/pdf", nil, []actor{registrar, instAdmin}},
		{"POST", "/diplomas/abc/revoke", map[string]any{}, []actor{instAdmin}},
		{"POST", "/diplomas/abc/replace", map[string]any{}, []actor{instAdmin}},
		{"GET", "/me/diplomas", nil, []actor{student}},
		{"POST", "/me/diplomas/abc/share", map[string]any{}, []actor{student}},
		{"DELETE", "/me/shares/sometokensometokensometoken", nil, []actor{student}},
		{"GET", "/admin/issuers", nil, []actor{regulator}},
		{"POST", "/admin/issuers", map[string]any{}, []actor{regulator}},
		{"PATCH", "/admin/issuers/ITBMSP", map[string]any{}, []actor{regulator}},
		{"GET", "/admin/oracle-keys", nil, []actor{regulator}},
		{"POST", "/admin/oracle-keys", map[string]any{}, []actor{regulator}},
		{"DELETE", "/admin/oracle-keys/ITBMSP/k1", nil, []actor{regulator}},
		{"GET", "/admin/audit", nil, []actor{regulator}},
		{"POST", "/admin/audit/verify-chain", nil, []actor{regulator}},
		{"POST", "/admin/erasure/abc12345", nil, []actor{regulator, instAdmin}},
		{"POST", "/verify", map[string]any{}, nil},
		{"GET", "/share/sometokensometokensometoken", nil, nil},
		{"GET", "/share/sometokensometokensometoken/pdf", nil, nil},
	}
	for _, e := range eps {
		for _, a := range all {
			status, body, _ := h.do(a, e.method, p+e.path, e.body)
			allowed := e.allowed == nil
			for _, x := range e.allowed {
				allowed = allowed || x.name == a.name
			}
			denied := status == 401 || status == 403
			switch {
			case allowed && denied:
				t.Errorf("%s %s as %s: denied (%d %s)", e.method, e.path, a.name, status, body)
			case !allowed && !denied:
				t.Errorf("%s %s as %s: allowed (%d) but must be denied", e.method, e.path, a.name, status)
			case !allowed && a.name == "anonymous" && status != 401:
				t.Errorf("%s %s anonymous: %d, want 401", e.method, e.path, status)
			case !allowed && a.name != "anonymous" && status != 403:
				t.Errorf("%s %s as %s: %d, want 403", e.method, e.path, a.name, status)
			}
		}
	}
}

func TestInstitutionTokenNeedsMSPClaim(t *testing.T) {
	h := newHarness(t)
	noMSP := actor{"registrar", testenv.Claims{Sub: "rg", Roles: []string{"institution-registrar"}}}
	if st, _, _ := h.do(noMSP, "GET", p+"/diplomas", nil); st != 403 {
		t.Fatalf("status %d", st)
	}
	bogus := actor{"registrar", testenv.Claims{Sub: "rg", Roles: []string{"institution-registrar"}, MSP: "../etc"}}
	if st, _, _ := h.do(bogus, "GET", p+"/diplomas", nil); st != 403 {
		t.Fatalf("status %d", st)
	}
	noNIM := actor{"student", testenv.Claims{Sub: "s", Roles: []string{"student"}}}
	if st, _, _ := h.do(noNIM, "GET", p+"/me/diplomas", nil); st != 403 {
		t.Fatalf("status %d", st)
	}
}

func TestExpiredAndForgedTokens(t *testing.T) {
	h := newHarness(t)
	exp := actor{"registrar", testenv.Claims{Roles: []string{"institution-registrar"}, MSP: "ITBMSP", Expires: h.env.Clock.Now().Add(-time.Hour)}}
	if st, _, _ := h.do(exp, "GET", p+"/diplomas", nil); st != 401 {
		t.Fatalf("expired: %d", st)
	}
	// An invalid token on the optional-auth public endpoint is rejected rather than ignored.
	req, _ := http.NewRequest("POST", h.srv.URL+p+"/verify", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer junk")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 401 {
		t.Fatalf("verify with junk token: %d", resp.StatusCode)
	}
}

func decode(t *testing.T, b []byte, v any) {
	t.Helper()
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
}

func TestEndToEndOverHTTP(t *testing.T) {
	h := newHarness(t)
	claims := map[string]any{"claims": testenv.Students[0]}
	st, body, _ := h.do(registrar, "POST", p+"/diplomas", claims)
	if st != 201 {
		t.Fatalf("issue: %d %s", st, body)
	}
	var dv struct {
		DiplomaID, IssuerMSP, Status, DocumentHash string
		Version                                    int
		HolderName                                 string
	}
	decode(t, body, &dv)
	if dv.Status != "ACTIVE" || dv.Version != 1 || dv.IssuerMSP != "ITBMSP" {
		t.Fatalf("%+v", dv)
	}

	// Public verification, anonymous.
	st, body, _ = h.do(anon, "POST", p+"/verify", map[string]string{"issuerMSP": "ITBMSP", "diplomaId": dv.DiplomaID, "documentDigest": dv.DocumentHash})
	var vr struct {
		Verdict string
		Checks  map[string]any
		Message string
	}
	decode(t, body, &vr)
	if st != 200 || vr.Verdict != "VALID" || vr.Message == "" || vr.Checks["found"] != true {
		t.Fatalf("verify: %d %s", st, body)
	}

	// Institution list + PDF (own issuer only).
	st, body, _ = h.do(instAdmin, "GET", p+"/diplomas", nil)
	var list []map[string]any
	decode(t, body, &list)
	if st != 200 || len(list) != 1 || list[0]["diplomaId"] != dv.DiplomaID {
		t.Fatalf("list: %d %s", st, body)
	}
	st, body, hdr := h.do(registrar, "GET", p+"/diplomas/"+dv.DiplomaID+"/pdf", nil)
	if st != 200 || hdr.Get("Content-Type") != "application/pdf" || !bytes.HasPrefix(body, []byte("%PDF")) {
		t.Fatalf("pdf: %d %s", st, hdr.Get("Content-Type"))
	}
	other := actor{"registrar", testenv.Claims{Sub: "o", Roles: []string{"institution-registrar"}, MSP: "UnivBMSP"}}
	if st, _, _ := h.do(other, "GET", p+"/diplomas/"+dv.DiplomaID+"/pdf", nil); st != 404 {
		t.Fatalf("other issuer pdf: %d", st)
	}
	if st, body, _ := h.do(other, "GET", p+"/diplomas", nil); st != 200 || strings.Contains(string(body), dv.DiplomaID) {
		t.Fatalf("other issuer sees diplomas: %s", body)
	}

	// Student: own diplomas, share, public share view, revoke token.
	st, body, _ = h.do(student, "GET", p+"/me/diplomas", nil)
	decode(t, body, &list)
	if st != 200 || len(list) != 1 {
		t.Fatalf("me: %d %s", st, body)
	}
	otherStudent := actor{"student", testenv.Claims{Sub: "s2", Roles: []string{"student"}, NIM: "13521002"}}
	if st, _, _ := h.do(otherStudent, "POST", p+"/me/diplomas/"+dv.DiplomaID+"/share", map[string]int{"expiresInHours": 1}); st != 404 {
		t.Fatalf("foreign share: %d", st)
	}
	st, body, _ = h.do(student, "POST", p+"/me/diplomas/"+dv.DiplomaID+"/share", map[string]int{"expiresInHours": 1})
	var sh struct{ Token, ExpiresAt string }
	decode(t, body, &sh)
	if st != 201 || sh.Token == "" || sh.ExpiresAt == "" {
		t.Fatalf("share: %d %s", st, body)
	}
	st, body, _ = h.do(anon, "GET", p+"/share/"+sh.Token, nil)
	var sv struct {
		Result    struct{ Verdict string }
		ExpiresAt string
		PdfURL    string
	}
	decode(t, body, &sv)
	if st != 200 || sv.Result.Verdict != "VALID" || sv.PdfURL == "" {
		t.Fatalf("share view: %d %s", st, body)
	}
	if st, body, hdr := h.do(anon, "GET", p+"/share/"+sh.Token+"/pdf", nil); st != 200 || hdr.Get("Content-Type") != "application/pdf" || !bytes.HasPrefix(body, []byte("%PDF")) {
		t.Fatalf("share pdf: %d", st)
	}
	if st, _, _ := h.do(otherStudent, "DELETE", p+"/me/shares/"+sh.Token, nil); st != 404 {
		t.Fatalf("foreign revoke: %d", st)
	}
	if st, _, _ := h.do(student, "DELETE", p+"/me/shares/"+sh.Token, nil); st != 204 {
		t.Fatalf("revoke: %d", st)
	}
	if st, _, _ := h.do(anon, "GET", p+"/share/"+sh.Token, nil); st != 404 {
		t.Fatalf("revoked share: %d", st)
	}

	// Revoke -> REVOKED verdict.
	if st, body, _ := h.do(instAdmin, "POST", p+"/diplomas/"+dv.DiplomaID+"/revoke", map[string]string{"reasonCode": "FRAUD_CONFIRMED"}); st != 200 {
		t.Fatalf("revoke: %d %s", st, body)
	}
	_, body, _ = h.do(anon, "POST", p+"/verify", map[string]string{"issuerMSP": "ITBMSP", "diplomaId": dv.DiplomaID, "documentDigest": dv.DocumentHash})
	decode(t, body, &vr)
	if vr.Verdict != "REVOKED" {
		t.Fatalf("after revoke: %s", body)
	}

	// Regulator views.
	st, body, _ = h.do(regulator, "GET", p+"/admin/audit?diplomaId="+dv.DiplomaID, nil)
	var au struct {
		Entries []map[string]any
		Anchors []any
		History []any
	}
	decode(t, body, &au)
	if st != 200 || len(au.Entries) != 3 || au.Anchors == nil || len(au.History) == 0 {
		t.Fatalf("audit: %d %s", st, body)
	}
	for _, e := range au.Entries {
		blob, _ := json.Marshal(e)
		if strings.Contains(string(blob), testenv.Students[0].NIM) || strings.Contains(string(blob), testenv.Students[0].Name) {
			t.Fatal("personal data in audit output")
		}
	}
	st, body, _ = h.do(regulator, "POST", p+"/admin/audit/verify-chain", nil)
	var vc struct{ OK bool }
	decode(t, body, &vc)
	if st != 200 || !vc.OK {
		t.Fatalf("verify-chain: %d %s", st, body)
	}
	st, body, _ = h.do(regulator, "GET", p+"/admin/issuers", nil)
	var iss []map[string]any
	decode(t, body, &iss)
	if st != 200 || len(iss) != 2 || iss[0]["mspId"] == nil || iss[0]["enabled"] == nil {
		t.Fatalf("issuers: %d %s", st, body)
	}
	st, body, _ = h.do(regulator, "GET", p+"/admin/oracle-keys", nil)
	var keys []map[string]any
	decode(t, body, &keys)
	if st != 200 || len(keys) != 2 || keys[0]["issuerMSP"] == nil || keys[0]["keyId"] == nil || keys[0]["revoked"] != false {
		t.Fatalf("keys: %d %s", st, body)
	}
	if st, _, _ := h.do(regulator, "DELETE", p+"/admin/oracle-keys/ITBMSP/sim-key-1", nil); st != 204 {
		t.Fatalf("revoke key: %d", st)
	}
	st, body, _ = h.do(regulator, "PATCH", p+"/admin/issuers/ITBMSP", map[string]bool{"enabled": false})
	if st != 200 {
		t.Fatalf("patch: %d %s", st, body)
	}

	// Erasure by the institution admin; student loses the data, diploma record remains.
	st, body, _ = h.do(instAdmin, "POST", p+"/admin/erasure/"+dv.DiplomaID, nil)
	if st != 200 {
		t.Fatalf("erasure: %d %s", st, body)
	}
	if _, body, _ = h.do(student, "GET", p+"/me/diplomas", nil); strings.TrimSpace(string(body)) != "[]" {
		t.Fatalf("student still sees data: %s", body)
	}
}

func TestErrorBodiesAndStatusMapping(t *testing.T) {
	h := newHarness(t)
	var eb struct{ Code, Reason, Message string }

	// Chaincode refusal on issue: 422 with E_* code and oracle reason.
	forged := testenv.Students[0]
	forged.Name = "Orang Lain"
	st, body, _ := h.do(registrar, "POST", p+"/diplomas", map[string]any{"claims": forged})
	decode(t, body, &eb)
	if st != 422 || eb.Code != "E_ATTESTATION_NOT_GRADUATED" || eb.Reason != "CLAIMS_MISMATCH" || eb.Message == "" {
		t.Fatalf("422 body: %d %s", st, body)
	}
	if !strings.Contains(string(body), `"reason"`) {
		t.Fatal("reason key must always be present")
	}
	// Bad input.
	st, body, _ = h.do(registrar, "POST", p+"/diplomas", map[string]any{"claims": map[string]string{"name": "x"}})
	decode(t, body, &eb)
	if st != 400 || eb.Code != "E_BAD_REQUEST" {
		t.Fatalf("400: %d %s", st, body)
	}
	st, _, _ = h.do(registrar, "POST", p+"/diplomas", "{not json")
	if st != 400 {
		t.Fatalf("bad json: %d", st)
	}
	st, _, _ = h.do(registrar, "POST", p+"/diplomas", `{"claims":{}} trailing`)
	if st != 400 {
		t.Fatalf("trailing data: %d", st)
	}
	// Ledger unavailable on issue: 502, outbox keeps the row.
	h.env.Ledger.Down = true
	st, body, _ = h.do(registrar, "POST", p+"/diplomas", map[string]any{"claims": testenv.Students[1]})
	decode(t, body, &eb)
	if st != 502 || eb.Code != "E_UPSTREAM_UNAVAILABLE" || !strings.Contains(string(body), "diplomaId") {
		t.Fatalf("502: %d %s", st, body)
	}
	// Ledger down on verify: 503, not a verdict.
	st, _, _ = h.do(anon, "POST", p+"/verify", map[string]string{"issuerMSP": "ITBMSP", "diplomaId": "x", "documentDigest": strings.Repeat("a", 64)})
	if st != 503 {
		t.Fatalf("verify ledger down: %d", st)
	}
	h.env.Ledger.Down = false
	// Not found / forbidden mapping on admin chaincode errors.
	st, _, _ = h.do(regulator, "PATCH", p+"/admin/issuers/NopeMSP", map[string]bool{"enabled": true})
	if st != 404 {
		t.Fatalf("unknown issuer: %d", st)
	}
	st, _, _ = h.do(regulator, "POST", p+"/admin/issuers", map[string]string{"mspId": "ITBMSP"})
	if st != 409 {
		t.Fatalf("duplicate issuer: %d", st)
	}
	st, _, _ = h.do(regulator, "POST", p+"/admin/issuers", map[string]string{"mspId": "bad"})
	if st != 400 {
		t.Fatalf("bad msp: %d", st)
	}
	// Unknown diploma on revoke.
	st, _, _ = h.do(instAdmin, "POST", p+"/diplomas/doesnotexist/revoke", map[string]string{"reasonCode": "ADMIN_ERROR"})
	if st != 404 {
		t.Fatalf("revoke unknown: %d", st)
	}
	// Verify of malformed input.
	st, _, _ = h.do(anon, "POST", p+"/verify", map[string]string{"issuerMSP": "ITBMSP", "diplomaId": "x", "documentDigest": "zz"})
	if st != 400 {
		t.Fatalf("verify bad digest: %d", st)
	}
}

func TestCORS(t *testing.T) {
	h := newHarness(t)
	req, _ := http.NewRequest("OPTIONS", h.srv.URL+p+"/verify", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	req.Header.Set("Access-Control-Request-Method", "POST")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5173" ||
		!strings.Contains(resp.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Fatalf("preflight: %d %v", resp.StatusCode, resp.Header)
	}
	req.Header.Set("Origin", "http://evil.example")
	resp, _ = http.DefaultClient.Do(req)
	if resp.Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("foreign origin must not be allowed")
	}
	req, _ = http.NewRequest("GET", h.srv.URL+"/healthz", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	resp, _ = http.DefaultClient.Do(req)
	if resp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5173" || resp.Header.Get("X-Content-Type-Options") != "nosniff" || resp.Header.Get("X-Request-Id") == "" {
		t.Fatalf("headers: %v", resp.Header)
	}
}

func TestRateLimitOnPublicEndpoints(t *testing.T) {
	h := newHarness(t, func(c *config.Config) { c.RateLimitPerMinute = 10 }) // burst 5
	body := map[string]string{"issuerMSP": "ITBMSP", "diplomaId": "x", "documentDigest": strings.Repeat("a", 64)}
	limited := 0
	for i := 0; i < 20; i++ {
		st, _, hdr := h.do(anon, "POST", p+"/verify", body)
		if st == 429 {
			limited++
			if hdr.Get("Retry-After") == "" {
				t.Fatal("429 without Retry-After")
			}
		}
	}
	if limited < 10 {
		t.Fatalf("only %d of 20 rapid requests limited", limited)
	}
	// Share endpoints share the limiter; authenticated endpoints are not limited by it.
	if st, _, _ := h.do(anon, "GET", p+"/share/"+strings.Repeat("a", 30), nil); st != 429 {
		t.Fatalf("share not limited: %d", st)
	}
	if st, _, _ := h.do(registrar, "GET", p+"/diplomas", nil); st != 200 {
		t.Fatalf("authenticated endpoint limited: %d", st)
	}
}

func TestRequestSizeLimits(t *testing.T) {
	h := newHarness(t)
	big := `{"issuerMSP":"ITBMSP","diplomaId":"x","documentDigest":"` + strings.Repeat("a", 20000) + `"}`
	if st, _, _ := h.do(anon, "POST", p+"/verify", big); st != 413 {
		t.Fatalf("public body limit: %d", st)
	}
	huge := `{"claims":{"name":"` + strings.Repeat("a", 2<<20) + `"}}`
	if st, _, _ := h.do(registrar, "POST", p+"/diplomas", huge); st != 413 {
		t.Fatalf("global body limit: %d", st)
	}
}

func TestNoEnumerationEndpoints(t *testing.T) {
	h := newHarness(t)
	for _, path := range []string{"/verify", "/share", "/share/", "/diplomas/all", "/me", "/admin", "/search"} {
		for _, m := range []string{"GET", "POST"} {
			st, _, _ := h.do(anon, m, p+path, nil)
			if st == 200 || st == 201 {
				t.Errorf("%s %s answered %d anonymously", m, path, st)
			}
		}
	}
}
