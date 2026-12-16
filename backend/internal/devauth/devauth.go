// Package devauth is a local stand-in for Keycloak, for the native demo only (DEV_AUTH=1).
//
// It signs RS256 tokens with an in-memory RSA key generated at startup and serves the matching
// JWKS. The backend validates those tokens with the normal auth.Validator, pointed at
// GET /dev/jwks, so the authorisation path (issuer, audience, expiry, roles, msp, nim) is the
// production code. What is NOT demonstrated: any real login. There are no passwords here:
// anyone who can reach POST /dev/token becomes any persona.
//
// Nothing in this package is imported or mounted unless DEV_AUTH=1, and the backend refuses to
// start with DEV_AUTH=1 unless FABRIC_MOCK=1 (see config.Validate).
package devauth

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// DefaultIssuer is the token issuer when OIDC_ISSUER is not set under DEV_AUTH.
const DefaultIssuer = "http://localhost:8080/dev"

// TokenTTL is the lifetime of a minted token.
const TokenTTL = 8 * time.Hour

// Persona is one demo user. The set is identical to the users of infra/keycloak/realm-ijazah.demo.json
// (TestPersonasMatchDemoRealm compares them with that file).
type Persona struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Roles []string `json:"roles"`
	MSP   string   `json:"msp,omitempty"`
	NIM   string   `json:"nim,omitempty"`
}

// Personas are the demo users, in display order.
var Personas = []Persona{
	{ID: "regulator1", Name: "Regulator Admin Uji", Roles: []string{"regulator-admin"}, MSP: "RegulatorMSP"},
	{ID: "itb-registrar1", Name: "ITB Registrar Uji", Roles: []string{"institution-registrar"}, MSP: "ITBMSP"},
	{ID: "itb-admin1", Name: "ITB Admin Uji", Roles: []string{"institution-admin"}, MSP: "ITBMSP"},
	{ID: "univb-registrar1", Name: "UnivB Registrar Uji", Roles: []string{"institution-registrar"}, MSP: "UnivBMSP"},
	{ID: "univb-admin1", Name: "UnivB Admin Uji", Roles: []string{"institution-admin"}, MSP: "UnivBMSP"},
	{ID: "student-2001", Name: "Budi Santoso", Roles: []string{"student"}, NIM: "13520001"},
	{ID: "student-2002", Name: "Siti Rahmawati", Roles: []string{"student"}, NIM: "13520002"},
	{ID: "student-2003", Name: "Rizky Pratama", Roles: []string{"student"}, NIM: "13518005"},
}

// Service mints tokens and serves the JWKS.
type Service struct {
	Issuer   string
	Audience string
	// Now is injectable for tests.
	Now func() time.Time

	key *rsa.PrivateKey
	kid string
}

// New generates a fresh in-memory RSA key.
func New(issuer, audience string) (*Service, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	return &Service{Issuer: issuer, Audience: audience, key: key, kid: "dev-" + base64.RawURLEncoding.EncodeToString(b[:])}, nil
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

// ErrUnknownPersona is returned by Mint for an id that is not in Personas.
var ErrUnknownPersona = errors.New("unknown persona")

// Mint signs an RS256 token for the persona.
func (s *Service) Mint(personaID string) (token string, expires time.Time, err error) {
	var p *Persona
	for i := range Personas {
		if Personas[i].ID == personaID {
			p = &Personas[i]
			break
		}
	}
	if p == nil {
		return "", time.Time{}, ErrUnknownPersona
	}
	now := s.now()
	expires = now.Add(TokenTTL)
	claims := jwt.MapClaims{
		"sub": "dev-" + p.ID, "preferred_username": p.ID, "name": p.Name,
		"iss": s.Issuer, "aud": s.Audience, "iat": now.Unix(), "exp": expires.Unix(),
		"realm_access": map[string]any{"roles": p.Roles},
	}
	if p.MSP != "" {
		claims["msp"] = p.MSP
	}
	if p.NIM != "" {
		claims["nim"] = p.NIM
	}
	tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	tok.Header["kid"] = s.kid
	token, err = tok.SignedString(s.key)
	return token, expires, err
}

// JWKS returns the public key set.
func (s *Service) JWKS() map[string]any {
	b64 := base64.RawURLEncoding
	return map[string]any{"keys": []map[string]string{{
		"kty": "RSA", "use": "sig", "alg": "RS256", "kid": s.kid,
		"n": b64.EncodeToString(s.key.N.Bytes()), "e": b64.EncodeToString(big.NewInt(int64(s.key.E)).Bytes()),
	}}}
}

// Mount registers the dev endpoints. The backend calls it only when DEV_AUTH=1.
func (s *Service) Mount(mux *http.ServeMux) {
	mux.HandleFunc("GET /dev/jwks", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, s.JWKS()) })
	mux.HandleFunc("GET /dev/users", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, Personas) })
	mux.HandleFunc("POST /dev/token", s.token)
}

func (s *Service) token(w http.ResponseWriter, r *http.Request) {
	var body struct {
		User string `json:"user"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<10)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || strings.TrimSpace(body.User) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "E_BAD_REQUEST", "message": `body must be {"user":"<persona id>"}; see GET /dev/users`})
		return
	}
	tok, exp, err := s.Mint(body.User)
	if errors.Is(err, ErrUnknownPersona) {
		writeJSON(w, http.StatusNotFound, map[string]string{"code": "E_NOT_FOUND", "message": "unknown persona; see GET /dev/users"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "E_INTERNAL", "message": "could not sign token"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"access_token": tok, "token_type": "Bearer", "expires_in": int(TokenTTL.Seconds()), "expires_at": exp.UTC().Format(time.RFC3339)})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// Warning is the multi-line text printed at startup when DEV_AUTH=1.
func Warning(listenAddr, issuer string, realLedger bool) string {
	line := strings.Repeat("!", 78)
	reason := "!! This is only allowed because FABRIC_MOCK=1 (simulated in-memory ledger)."
	if realLedger {
		reason = "!! REAL LEDGER: allowed only by DEV_AUTH_REAL_LEDGER and a loopback LISTEN_ADDR. Anyone on THIS\n!! machine can act as any persona on a real Fabric network. Local demo use only."
	}
	return fmt.Sprintf(`%[1]s
!! DEV_AUTH=1  -  DEVELOPMENT LOGIN WITHOUT PASSWORDS. DEMO ONLY.
!!
!! POST /dev/token on %[2]s hands a signed token for ANY demo persona
!! (regulator, registrar, admin, student) to ANYONE who can reach this port.
!! Real authentication (Keycloak / OIDC) is NOT in use. Issuer: %[3]s
%[4]s
!! Never expose this process to a network and never run it in front of real data.
%[1]s`, line, listenAddr, issuer, reason)
}
