package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Incheon21/blockchain-paper/backend/internal/api"
	"github.com/Incheon21/blockchain-paper/backend/internal/auth"
	"github.com/Incheon21/blockchain-paper/backend/internal/config"
	"github.com/Incheon21/blockchain-paper/backend/internal/devauth"
	"github.com/Incheon21/blockchain-paper/backend/internal/testenv"
)

// devServer builds the real API with the REAL auth.Validator pointed at the server's own /dev/jwks,
// the same wiring as the binary under DEV_AUTH=1. withDev=false leaves Server.Dev nil, as in production.
func devServer(t *testing.T, withDev bool) *httptest.Server {
	t.Helper()
	env := testenv.New(t)
	cfg := &config.Config{CORSOrigins: []string{"http://localhost:5173"}, RateLimitPerMinute: 600, MaxBodyBytes: 1 << 20}
	svc, err := devauth.New("http://localhost:8080/dev", "backend")
	if err != nil {
		t.Fatal(err)
	}
	svc.Now = env.Clock.Now
	var jwksURL string
	srv := httptest.NewUnstartedServer(nil)
	jwksURL = "http://" + srv.Listener.Addr().String() + "/dev/jwks"
	v := auth.NewValidator(svc.Issuer, svc.Audience, jwksURL)
	v.Now = env.Clock.Now
	s := &api.Server{
		Cfg: cfg, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Tokens: v, Store: env.Store,
		Verification: env.Verify, Issuance: env.Issuance, Shares: env.Shares, Erasure: env.Erasure, Admin: env.Admin,
	}
	if withDev {
		s.Dev = svc
	}
	srv.Config.Handler = s.Handler()
	srv.Start()
	t.Cleanup(srv.Close)
	return srv
}

func call(t *testing.T, base, method, path, token, body string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest(method, base+path, bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b
}

func TestDevRoutesDoNotExistWithoutDevAuth(t *testing.T) {
	srv := devServer(t, false)
	for _, c := range []struct{ method, path string }{{"GET", "/dev/jwks"}, {"GET", "/dev/users"}, {"POST", "/dev/token"}} {
		if st, _ := call(t, srv.URL, c.method, c.path, "", `{"user":"regulator1"}`); st != http.StatusNotFound {
			t.Errorf("%s %s without DEV_AUTH: %d, want 404", c.method, c.path, st)
		}
	}
}

func TestDevRoutesMountedWithDevAuth(t *testing.T) {
	srv := devServer(t, true)
	if st, b := call(t, srv.URL, "GET", "/dev/jwks", "", ""); st != 200 || !bytes.Contains(b, []byte(`"keys"`)) {
		t.Fatalf("jwks %d %s", st, b)
	}
	if st, b := call(t, srv.URL, "GET", "/dev/users", "", ""); st != 200 || !bytes.Contains(b, []byte("student-2003")) {
		t.Fatalf("users %d %s", st, b)
	}
	// CORS preflight from the Vite origin must work for the login page.
	req, _ := http.NewRequest("OPTIONS", srv.URL+"/dev/token", nil)
	req.Header.Set("Origin", "http://localhost:5173")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.Header.Get("Access-Control-Allow-Origin") != "http://localhost:5173" {
		t.Fatalf("preflight headers %v", resp.Header)
	}
}

func mintVia(t *testing.T, base, persona string) string {
	t.Helper()
	st, b := call(t, base, "POST", "/dev/token", "", `{"user":"`+persona+`"}`)
	if st != 200 {
		t.Fatalf("token %s: %d %s", persona, st, b)
	}
	var out struct {
		Token string `json:"access_token"`
	}
	_ = json.Unmarshal(b, &out)
	return out.Token
}

// Tokens minted for every persona go through the same role checks as Keycloak tokens.
func TestRoleEnforcementForDevPersonaTokens(t *testing.T) {
	srv := devServer(t, true)
	type ep struct {
		method, path string
		allowed      map[string]bool // by role
	}
	eps := []ep{
		{"GET", "/diplomas", map[string]bool{"institution-registrar": true, "institution-admin": true}},
		{"POST", "/diplomas", map[string]bool{"institution-registrar": true}},
		{"POST", "/diplomas/abc/revoke", map[string]bool{"institution-admin": true}},
		{"GET", "/me/diplomas", map[string]bool{"student": true}},
		{"GET", "/admin/issuers", map[string]bool{"regulator-admin": true}},
		{"GET", "/admin/audit", map[string]bool{"regulator-admin": true}},
		{"POST", "/admin/audit/verify-chain", map[string]bool{"regulator-admin": true}},
		{"POST", "/admin/erasure/abc12345", map[string]bool{"regulator-admin": true, "institution-admin": true}},
	}
	for _, persona := range devauth.Personas {
		tok := mintVia(t, srv.URL, persona.ID)
		for _, e := range eps {
			allowed := false
			for _, r := range persona.Roles {
				allowed = allowed || e.allowed[r]
			}
			st, body := call(t, srv.URL, e.method, p+e.path, tok, `{}`)
			denied := st == 401 || st == 403
			if allowed && denied {
				t.Errorf("%s %s as %s: denied %d %s", e.method, e.path, persona.ID, st, body)
			}
			if !allowed && st != 403 {
				t.Errorf("%s %s as %s: %d, want 403", e.method, e.path, persona.ID, st)
			}
		}
	}
	// A student token on a regulator route, and no token at all.
	st, _ := call(t, srv.URL, "GET", "/api/v1/admin/audit", mintVia(t, srv.URL, "student-2001"), "")
	if st != 403 {
		t.Fatalf("student on /admin/audit: %d", st)
	}
	if st, _ := call(t, srv.URL, "GET", "/api/v1/admin/audit", "", ""); st != 401 {
		t.Fatalf("anonymous: %d", st)
	}
}
