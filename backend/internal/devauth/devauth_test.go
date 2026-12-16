package devauth_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/Incheon21/blockchain-paper/backend/internal/auth"
	"github.com/Incheon21/blockchain-paper/backend/internal/devauth"
)

const (
	issuer   = "http://localhost:8080/dev"
	audience = "backend"
)

// start runs the dev endpoints on a test server and returns a REAL auth.Validator pointed at its JWKS.
func start(t *testing.T) (*devauth.Service, *httptest.Server, *auth.Validator) {
	t.Helper()
	svc, err := devauth.New(issuer, audience)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	svc.Mount(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return svc, srv, auth.NewValidator(issuer, audience, srv.URL+"/dev/jwks")
}

func postToken(t *testing.T, base, user string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Post(base+"/dev/token", "application/json", strings.NewReader(`{"user":"`+user+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var m map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&m)
	return resp.StatusCode, m
}

func TestEveryPersonaTokenIsAcceptedByTheRealValidator(t *testing.T) {
	_, srv, v := start(t)
	for _, p := range devauth.Personas {
		code, m := postToken(t, srv.URL, p.ID)
		if code != 200 {
			t.Fatalf("%s: status %d", p.ID, code)
		}
		tok, _ := m["access_token"].(string)
		pr, err := v.Validate(context.Background(), tok)
		if err != nil {
			t.Fatalf("%s: %v", p.ID, err)
		}
		if pr.MSP != p.MSP || pr.NIM != p.NIM || pr.Subject != "dev-"+p.ID {
			t.Errorf("%s: principal %+v", p.ID, pr)
		}
		for _, r := range p.Roles {
			if !pr.Roles[r] {
				t.Errorf("%s: missing role %s", p.ID, r)
			}
		}
		if len(pr.Roles) != len(p.Roles) {
			t.Errorf("%s: roles %v", p.ID, pr.Roles)
		}
	}
}

func TestTokenShape(t *testing.T) {
	_, srv, _ := start(t)
	_, m := postToken(t, srv.URL, "itb-registrar1")
	raw := m["access_token"].(string)
	tok, _, err := jwt.NewParser().ParseUnverified(raw, jwt.MapClaims{})
	if err != nil {
		t.Fatal(err)
	}
	if tok.Method.Alg() != "RS256" || tok.Header["kid"] == "" || tok.Header["kid"] == nil {
		t.Fatalf("header %v", tok.Header)
	}
	c := tok.Claims.(jwt.MapClaims)
	if c["iss"] != issuer || c["aud"] != audience || c["msp"] != "ITBMSP" {
		t.Fatalf("claims %v", c)
	}
	exp, _ := c["exp"].(float64)
	iat, _ := c["iat"].(float64)
	if d := time.Duration(exp-iat) * time.Second; d != 8*time.Hour {
		t.Fatalf("ttl %v", d)
	}
	if m["token_type"] != "Bearer" {
		t.Fatalf("%v", m)
	}
}

func TestTamperedForeignAndExpiredTokensAreRejected(t *testing.T) {
	svc, srv, v := start(t)
	_, m := postToken(t, srv.URL, "student-2001")
	good := m["access_token"].(string)
	parts := strings.Split(good, ".")

	// Payload swapped to another persona's roles with the old signature.
	_, m2 := postToken(t, srv.URL, "regulator1")
	other := strings.Split(m2["access_token"].(string), ".")
	forged := parts[0] + "." + other[1] + "." + parts[2]

	// Signed by a different key but carrying the genuine kid.
	foreign, _ := rsa.GenerateKey(rand.Reader, 2048)
	hdr := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"sub": "x", "iss": issuer, "aud": audience, "exp": time.Now().Add(time.Hour).Unix(), "realm_access": map[string]any{"roles": []string{"regulator-admin"}}})
	tok, _, _ := jwt.NewParser().ParseUnverified(good, jwt.MapClaims{})
	hdr.Header["kid"] = tok.Header["kid"]
	wrongKey, _ := hdr.SignedString(foreign)

	// Expired: minted by a service whose clock is in the past, same key.
	svc.Now = func() time.Time { return time.Now().Add(-9 * time.Hour) }
	expired, _, err := svc.Mint("student-2001")
	if err != nil {
		t.Fatal(err)
	}

	for name, raw := range map[string]string{
		"payload swapped": forged, "flipped signature byte": good[:len(good)-3] + "AAA", "foreign key": wrongKey, "expired": expired, "garbage": "a.b.c",
	} {
		if raw == good {
			continue
		}
		if _, err := v.Validate(context.Background(), raw); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestEachDevServiceHasItsOwnKey(t *testing.T) {
	a, _, _ := start(t)
	_, srvB, vB := start(t)
	tok, _, _ := a.Mint("regulator1")
	if _, err := vB.Validate(context.Background(), tok); err == nil {
		t.Fatal("token of another process' key accepted")
	}
	_ = srvB
}

func TestUsersAndErrors(t *testing.T) {
	_, srv, _ := start(t)
	resp, err := http.Get(srv.URL + "/dev/users")
	if err != nil {
		t.Fatal(err)
	}
	var list []devauth.Persona
	_ = json.NewDecoder(resp.Body).Decode(&list)
	resp.Body.Close()
	if len(list) != len(devauth.Personas) || len(list) != 8 {
		t.Fatalf("%v", list)
	}
	if code, _ := postToken(t, srv.URL, "nobody"); code != 404 {
		t.Fatalf("unknown persona: %d", code)
	}
	for _, body := range []string{``, `{}`, `{"user":""}`, `not json`, `{"user":"x","extra":1}`, `{"user":"` + strings.Repeat("a", 5000) + `"}`} {
		resp, err := http.Post(srv.URL+"/dev/token", "application/json", bytes.NewReader([]byte(body)))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Errorf("body %.20q: status %d", body, resp.StatusCode)
		}
	}
	resp, _ = http.Get(srv.URL + "/dev/token")
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /dev/token: %d", resp.StatusCode)
	}
}

// The persona list must not drift from the users of the Docker demo realm.
func TestPersonasMatchDemoRealm(t *testing.T) {
	raw, err := os.ReadFile("../../../infra/keycloak/realm-ijazah.demo.json")
	if err != nil {
		t.Skipf("demo realm not found: %v", err)
	}
	var realm struct {
		Users []struct {
			Username   string              `json:"username"`
			RealmRoles []string            `json:"realmRoles"`
			Attributes map[string][]string `json:"attributes"`
		} `json:"users"`
	}
	if err := json.Unmarshal(raw, &realm); err != nil {
		t.Fatal(err)
	}
	if len(realm.Users) != len(devauth.Personas) {
		t.Fatalf("realm has %d users, personas %d", len(realm.Users), len(devauth.Personas))
	}
	byID := map[string]devauth.Persona{}
	for _, p := range devauth.Personas {
		byID[p.ID] = p
	}
	for _, u := range realm.Users {
		p, ok := byID[u.Username]
		if !ok {
			t.Errorf("realm user %s missing in personas", u.Username)
			continue
		}
		rr := append([]string(nil), u.RealmRoles...)
		pr := append([]string(nil), p.Roles...)
		sort.Strings(rr)
		sort.Strings(pr)
		if strings.Join(rr, ",") != strings.Join(pr, ",") {
			t.Errorf("%s roles: realm %v personas %v", u.Username, rr, pr)
		}
		first := func(k string) string {
			if v := u.Attributes[k]; len(v) > 0 {
				return v[0]
			}
			return ""
		}
		if first("msp") != p.MSP || first("nim") != p.NIM {
			t.Errorf("%s msp/nim: realm %q/%q personas %q/%q", u.Username, first("msp"), first("nim"), p.MSP, p.NIM)
		}
	}
}

func TestWarningNamesTheRisk(t *testing.T) {
	w := devauth.Warning("127.0.0.1:8080", issuer, false)
	if strings.Count(w, "\n") < 6 || !strings.Contains(w, "DEV_AUTH=1") || !strings.Contains(w, "FABRIC_MOCK=1") {
		t.Fatal(w)
	}
}
