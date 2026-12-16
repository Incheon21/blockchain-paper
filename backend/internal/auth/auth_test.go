package auth_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/Incheon21/blockchain-paper/backend/internal/auth"
	"github.com/Incheon21/blockchain-paper/backend/internal/testenv"
)

func setup(t *testing.T) (*testenv.IDP, *auth.Validator, time.Time) {
	idp := testenv.NewIDP(t)
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	v := auth.NewValidator(idp.Issuer, idp.Audience, idp.JWKSURL())
	v.Now = func() time.Time { return now }
	return idp, v, now
}

func TestValidTokenYieldsRolesMSPAndNIM(t *testing.T) {
	idp, v, now := setup(t)
	tok := idp.Mint(t, now, testenv.Claims{Sub: "abc", Roles: []string{"institution-registrar", "other"}, MSP: "ITBMSP", NIM: "13521001"})
	p, err := v.Validate(context.Background(), tok)
	if err != nil {
		t.Fatal(err)
	}
	if p.Subject != "abc" || p.MSP != "ITBMSP" || p.NIM != "13521001" || !p.Roles["institution-registrar"] || p.Roles["student"] {
		t.Fatalf("principal: %+v", p)
	}
	if !p.HasAny("student", "institution-registrar") || p.HasAny("student") {
		t.Fatal("HasAny")
	}
}

func TestRejectedTokens(t *testing.T) {
	idp, v, now := setup(t)
	other, _ := rsa.GenerateKey(rand.Reader, 2048)
	cases := map[string]string{
		"expired":         idp.Mint(t, now, testenv.Claims{Expires: now.Add(-time.Minute)}),
		"wrong issuer":    idp.Mint(t, now, testenv.Claims{Issuer: "http://evil/realms/x"}),
		"wrong audience":  idp.Mint(t, now, testenv.Claims{Audience: "someone-else"}),
		"wrong signature": idp.Mint(t, now, testenv.Claims{Key: other}),
		"unknown kid":     idp.Mint(t, now, testenv.Claims{KID: "nope"}),
		"garbage":         "not.a.jwt",
		"empty":           "",
	}
	for name, tok := range cases {
		if _, err := v.Validate(context.Background(), tok); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// alg=none and HS256 confusion (signing with the public modulus as secret).
	none := jwt.NewWithClaims(jwt.SigningMethodNone, jwt.MapClaims{"sub": "x", "iss": idp.Issuer, "aud": idp.Audience, "exp": now.Add(time.Hour).Unix()})
	s, _ := none.SignedString(jwt.UnsafeAllowNoneSignatureType)
	if _, err := v.Validate(context.Background(), s); err == nil {
		t.Error("alg none accepted")
	}
	hs := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{"sub": "x", "iss": idp.Issuer, "aud": idp.Audience, "exp": now.Add(time.Hour).Unix()})
	hs.Header["kid"] = idp.KID
	s, _ = hs.SignedString([]byte(strings.Repeat("k", 32)))
	if _, err := v.Validate(context.Background(), s); err == nil {
		t.Error("HS256 accepted")
	}
	// No exp claim at all.
	noexp := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{"sub": "x", "iss": idp.Issuer, "aud": idp.Audience})
	noexp.Header["kid"] = idp.KID
	s, _ = noexp.SignedString(idp.Key)
	if _, err := v.Validate(context.Background(), s); err == nil {
		t.Error("token without exp accepted")
	}
}

func TestJWKSCachingAndRotation(t *testing.T) {
	idp, v, now := setup(t)
	tok := idp.Mint(t, now, testenv.Claims{Roles: []string{"student"}})
	for i := 0; i < 5; i++ {
		if _, err := v.Validate(context.Background(), tok); err != nil {
			t.Fatal(err)
		}
	}
	if idp.Hits != 1 {
		t.Fatalf("JWKS fetched %d times, want 1 (cached)", idp.Hits)
	}
	// Unknown kids cannot be used to hammer the JWKS endpoint.
	bad := idp.Mint(t, now, testenv.Claims{KID: "rotated"})
	for i := 0; i < 5; i++ {
		_, _ = v.Validate(context.Background(), bad)
	}
	if idp.Hits > 2 {
		t.Fatalf("unknown kid refetched JWKS %d times", idp.Hits)
	}
}

func TestLeewayIsSmall(t *testing.T) {
	idp, v, now := setup(t)
	if _, err := v.Validate(context.Background(), idp.Mint(t, now, testenv.Claims{Expires: now.Add(-10 * time.Second)})); err != nil {
		t.Fatalf("10s past expiry is inside the 30s leeway: %v", err)
	}
	if _, err := v.Validate(context.Background(), idp.Mint(t, now, testenv.Claims{Expires: now.Add(-2 * time.Minute)})); err == nil {
		t.Fatal("2 minutes past expiry accepted")
	}
}
