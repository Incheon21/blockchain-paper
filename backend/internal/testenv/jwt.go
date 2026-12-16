package testenv

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// IDP is a local OIDC provider stand-in: it serves a JWKS and mints tokens.
type IDP struct {
	Key      *rsa.PrivateKey
	KID      string
	Issuer   string
	Audience string
	Server   *httptest.Server
	Hits     int
}

// NewIDP starts the JWKS server.
func NewIDP(t testing.TB) *IDP {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &IDP{Key: key, KID: "test-kid", Issuer: "http://localhost:8180/realms/ijazah", Audience: "backend"}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.Hits++
		b64 := base64.RawURLEncoding
		_ = json.NewEncoder(w).Encode(map[string]any{"keys": []map[string]string{{
			"kty": "RSA", "use": "sig", "alg": "RS256", "kid": p.KID,
			"n": b64.EncodeToString(key.N.Bytes()), "e": b64.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
		}}})
	}))
	t.Cleanup(p.Server.Close)
	return p
}

// JWKSURL is the key endpoint.
func (p *IDP) JWKSURL() string { return p.Server.URL }

// Claims describes a token to mint.
type Claims struct {
	Sub      string
	Roles    []string
	MSP, NIM string
	Expires  time.Time
	Issuer   string
	Audience string
	Key      *rsa.PrivateKey
	KID      string
	Method   jwt.SigningMethod
}

// Mint signs a token (defaults: valid for an hour, correct issuer/audience).
func (p *IDP) Mint(t testing.TB, now time.Time, c Claims) string {
	t.Helper()
	if c.Sub == "" {
		c.Sub = "user-1"
	}
	if c.Expires.IsZero() {
		c.Expires = now.Add(time.Hour)
	}
	if c.Issuer == "" {
		c.Issuer = p.Issuer
	}
	if c.Audience == "" {
		c.Audience = p.Audience
	}
	if c.Key == nil {
		c.Key = p.Key
	}
	if c.KID == "" {
		c.KID = p.KID
	}
	if c.Method == nil {
		c.Method = jwt.SigningMethodRS256
	}
	claims := jwt.MapClaims{
		"sub": c.Sub, "iss": c.Issuer, "aud": c.Audience, "iat": now.Unix(), "exp": c.Expires.Unix(),
		"realm_access": map[string]any{"roles": c.Roles},
	}
	if c.MSP != "" {
		claims["msp"] = c.MSP
	}
	if c.NIM != "" {
		claims["nim"] = c.NIM
	}
	tok := jwt.NewWithClaims(c.Method, claims)
	tok.Header["kid"] = c.KID
	s, err := tok.SignedString(c.Key)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
