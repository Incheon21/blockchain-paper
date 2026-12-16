package service_test

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
	"github.com/Incheon21/blockchain-paper/oracle/service"
	"github.com/Incheon21/blockchain-paper/oracle/siakad"
	"github.com/Incheon21/blockchain-paper/oracle/store"
	"github.com/Incheon21/blockchain-paper/siakad-mock/mockserver"
)

const (
	siakadKey = "it-siakad-key"
	oracleKey = "it-oracle-key"
	seedFile  = "../../siakad-mock/data/students.json"
)

type env struct {
	t        *testing.T
	oracle   *httptest.Server
	siakadHT map[string]*httptest.Server
	verifier *attestation.Verifier
	now      time.Time
}

func newEnv(t *testing.T) *env {
	t.Helper()
	e := &env{t: t, siakadHT: map[string]*httptest.Server{}, now: time.Now()}
	clients := map[string]siakad.Client{}
	// One SIAKAD instance per institution, as the oracle supports per-issuer endpoints.
	for _, inst := range []string{"ITBMSP", "UnivBMSP"} {
		m, err := mockserver.New(mockserver.Config{APIKey: siakadKey, SeedPath: seedFile, Institution: inst})
		if err != nil {
			t.Fatal(err)
		}
		ts := httptest.NewServer(m.Handler())
		t.Cleanup(ts.Close)
		e.siakadHT[inst] = ts
		clients[inst] = siakad.NewREST(ts.URL, siakadKey, 2*time.Second)
	}
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	hk := []byte("integration-holder-key")
	st, err := store.Open(filepath.Join(t.TempDir(), "s.json"), hk)
	if err != nil {
		t.Fatal(err)
	}
	srv, err := service.New(service.Options{APIKey: oracleKey, HolderKey: hk, ClaimsKey: []byte("integration-claims-key"),
		KeyID: "it-key", PrivateKey: priv, Issuers: []string{"ITBMSP", "UnivBMSP"}, Siakad: clients, Store: st,
		TTL: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	e.oracle = httptest.NewServer(srv.Handler())
	t.Cleanup(e.oracle.Close)
	e.verifier = attestation.NewVerifier(attestation.DefaultPolicy)
	for _, msp := range []string{"ITBMSP", "UnivBMSP"} {
		if err := e.verifier.TrustKey(msp, "it-key", pub); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

type claimsIn struct {
	Name              string `json:"name"`
	NIM               string `json:"nim"`
	Program           string `json:"program"`
	GraduationDate    string `json:"graduationDate"`
	CertificateNumber string `json:"certificateNumber"`
}

type result struct {
	code   int
	status string
	reason string
	res    attestation.Result
}

func (e *env) attest(purpose, msp, diploma string, c *claimsIn) result {
	e.t.Helper()
	ch, _ := attestation.NewChallenge()
	digest := strings.Repeat("b", 64)
	body := map[string]any{"purpose": purpose, "issuerMSP": msp, "diplomaId": diploma, "documentDigest": digest, "challenge": ch}
	if c != nil {
		body["claims"] = c
	}
	raw, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", e.oracle.URL+"/attest", bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+oracleKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	out := result{code: resp.StatusCode}
	if resp.StatusCode != 200 {
		return out
	}
	var o struct {
		Envelope       json.RawMessage `json:"envelope"`
		AcademicStatus string          `json:"academicStatus"`
		Reason         string          `json:"reason"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&o); err != nil {
		e.t.Fatal(err)
	}
	out.status, out.reason = o.AcademicStatus, o.Reason
	out.res = e.verifier.Verify(o.Envelope, attestation.Request{Purpose: attestation.Purpose(purpose),
		IssuerMSP: msp, DiplomaID: diploma, DocumentDigest: digest, Challenge: ch})
	if out.res.Status != attestation.Valid {
		e.t.Fatalf("envelope not valid: %s", out.res.Status)
	}
	return out
}

func (e *env) adminPut(msp, nim, body string) {
	e.t.Helper()
	req, _ := http.NewRequest("PUT", e.siakadHT[msp].URL+"/admin/students/"+nim+"/status", strings.NewReader(body))
	req.Header.Set("X-API-Key", siakadKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		e.t.Fatalf("admin put: %v %v", err, resp)
	}
	resp.Body.Close()
}

var (
	budiClaims = &claimsIn{Name: "Budi Santoso", NIM: "13520001", Program: "Teknik Informatika",
		GraduationDate: "2024-07-20", CertificateNumber: "ITB/2024/IJZ/000101"}
	rizkyPrinted = &claimsIn{Name: "Rizki Pratama", NIM: "13518005", Program: "Teknik Sipil",
		GraduationDate: "2023-03-18", CertificateNumber: "ITB/2023/IJZ/000055"}
	mayaClaims = &claimsIn{Name: "Maya Anggraini", NIM: "22010001", Program: "Ilmu Komputer",
		GraduationDate: "2024-08-10", CertificateNumber: "UNIVB/2024/0001"}
)

func TestIntegrationSeedScenarios(t *testing.T) {
	e := newEnv(t)
	with := func(c *claimsIn, f func(*claimsIn)) *claimsIn { cp := *c; f(&cp); return &cp }
	tests := []struct {
		name           string
		msp, diploma   string
		claims         *claimsIn
		status, reason string
	}{
		{"graduate", "ITBMSP", "d-budi", budiClaims, "GRADUATED", "OK"},
		{"graduate, other casing and padding", "ITBMSP", "d-budi2", with(budiClaims, func(c *claimsIn) { c.Name = " BUDI SANTOSO " }), "GRADUATED", "OK"},
		{"altered printed name (Unnes-style)", "ITBMSP", "d-rizky", rizkyPrinted, "NOT_GRADUATED", "CLAIMS_MISMATCH"},
		{"same student with SIAKAD name", "ITBMSP", "d-rizky-ok", with(rizkyPrinted, func(c *claimsIn) { c.Name = "Rizky Pratama" }), "GRADUATED", "OK"},
		{"active student", "ITBMSP", "d-andi", &claimsIn{Name: "Andi Wijaya", NIM: "13521003", Program: "Teknik Informatika", GraduationDate: "2025-07-01", CertificateNumber: "X-1"}, "NOT_GRADUATED", "NOT_YET_GRADUATED"},
		{"withdrawn student", "ITBMSP", "d-dewi", &claimsIn{Name: "Dewi Lestari", NIM: "13519004", Program: "Teknik Kimia", GraduationDate: "2022-07-01", CertificateNumber: "X-2"}, "NOT_GRADUATED", "NOT_YET_GRADUATED"},
		{"unknown nim", "ITBMSP", "d-ghost", with(budiClaims, func(c *claimsIn) { c.NIM = "99999999" }), "NO_RECORD", "UNKNOWN_STUDENT"},
		{"UnivB graduate at UnivB", "UnivBMSP", "d-maya", mayaClaims, "GRADUATED", "OK"},
		{"UnivB student claimed by ITB", "ITBMSP", "d-maya-itb", mayaClaims, "NO_RECORD", "UNKNOWN_STUDENT"},
		{"ITB student claimed by UnivB", "UnivBMSP", "d-budi-univb", budiClaims, "NO_RECORD", "UNKNOWN_STUDENT"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := e.attest("ISSUE", tc.msp, tc.diploma, tc.claims)
			if r.code != 200 || r.status != tc.status || r.reason != tc.reason {
				t.Fatalf("got %d %s/%s want %s/%s", r.code, r.status, r.reason, tc.status, tc.reason)
			}
			if string(r.res.AcademicStatus) != tc.status {
				t.Fatalf("signed status %s", r.res.AcademicStatus)
			}
		})
	}
}

func TestIntegrationVerifyLifecycle(t *testing.T) {
	e := newEnv(t)
	if r := e.attest("ISSUE", "ITBMSP", "d-life", budiClaims); r.status != "GRADUATED" {
		t.Fatalf("issue: %+v", r)
	}
	if r := e.attest("VERIFY", "ITBMSP", "d-life", nil); r.status != "GRADUATED" || r.res.HolderRef != "" {
		t.Fatalf("verify: %+v", r)
	}
	// Registrar annuls the degree in SIAKAD: later verification must fail.
	e.adminPut("ITBMSP", "13520001", `{"status":"WITHDRAWN"}`)
	if r := e.attest("VERIFY", "ITBMSP", "d-life", nil); r.status != "NOT_GRADUATED" {
		t.Fatalf("after flip: %+v", r)
	}
	// Late graduation: an active student graduates, then can be issued a diploma.
	late := &claimsIn{Name: "Andi Wijaya", NIM: "13521003", Program: "Teknik Informatika", GraduationDate: "2026-12-01", CertificateNumber: "ITB/2026/IJZ/000900"}
	if r := e.attest("ISSUE", "ITBMSP", "d-late", late); r.status != "NOT_GRADUATED" {
		t.Fatalf("before graduation: %+v", r)
	}
	e.adminPut("ITBMSP", "13521003", `{"status":"GRADUATED","graduationDate":"2026-12-01","certificateNumber":"ITB/2026/IJZ/000900"}`)
	if r := e.attest("ISSUE", "ITBMSP", "d-late", late); r.status != "GRADUATED" {
		t.Fatalf("after graduation: %+v", r)
	}
	if r := e.attest("VERIFY", "ITBMSP", "d-never", nil); r.status != "NO_RECORD" {
		t.Fatalf("unknown diploma: %+v", r)
	}
}

func TestIntegrationSiakadDown(t *testing.T) {
	e := newEnv(t)
	if r := e.attest("ISSUE", "ITBMSP", "d-down", budiClaims); r.status != "GRADUATED" {
		t.Fatalf("issue: %+v", r)
	}
	e.siakadHT["ITBMSP"].Close()
	if r := e.attest("ISSUE", "ITBMSP", "d-down2", budiClaims); r.code != 503 {
		t.Fatalf("issue while down: %d", r.code)
	}
	if r := e.attest("VERIFY", "ITBMSP", "d-down", nil); r.code != 503 {
		t.Fatalf("verify while down: %d", r.code)
	}
	// UnivB's SIAKAD is a separate instance and keeps working.
	if r := e.attest("ISSUE", "UnivBMSP", "d-maya", mayaClaims); r.status != "GRADUATED" {
		t.Fatalf("univb: %+v", r)
	}
}

func TestIntegrationSiakadWrongAPIKey(t *testing.T) {
	// A SIAKAD that rejects the oracle's key is an outage, never "not graduated".
	m, _ := mockserver.New(mockserver.Config{APIKey: "different", SeedPath: seedFile})
	ts := httptest.NewServer(m.Handler())
	defer ts.Close()
	c := siakad.NewREST(ts.URL, siakadKey, time.Second)
	if _, err := c.Lookup(t.Context(), "13520001"); err == nil || !strings.Contains(err.Error(), "unavailable") {
		t.Fatalf("err=%v", err)
	}
}
