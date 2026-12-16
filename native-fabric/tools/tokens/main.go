// Command tokens is a THROWAWAY local OIDC stand-in for the native demo: it serves a JWKS
// document and mints short test tokens in the shape Keycloak would, so the backend's real,
// unmodified token validation can be exercised without Keycloak. Not for production.
//
//	tokens serve [-addr 127.0.0.1:8180] [-key FILE]   serve GET /jwks (the public key)
//	tokens mint  -role R [-msp ITBMSP] [-nim N] [-sub S] [-ttl 8h] [-key FILE] [-issuer URL] [-audience backend]
//
// Roles: regulator-admin, institution-registrar, institution-admin, student.
package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

const kid = "native-demo-1"

func main() {
	if len(os.Args) < 2 {
		fail("usage: tokens serve|mint [flags]")
	}
	switch os.Args[1] {
	case "serve":
		serve(os.Args[2:])
	case "mint":
		mint(os.Args[2:])
	default:
		fail("unknown command %q", os.Args[1])
	}
}

func fail(f string, a ...any) { fmt.Fprintf(os.Stderr, "tokens: "+f+"\n", a...); os.Exit(1) }

func loadKey(path string) *ecdsa.PrivateKey {
	if b, err := os.ReadFile(path); err == nil {
		blk, _ := pem.Decode(b)
		if blk == nil {
			fail("%s is not PEM", path)
		}
		k, err := x509.ParseECPrivateKey(blk.Bytes)
		if err != nil {
			fail("parse key: %v", err)
		}
		return k
	}
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		fail("generate key: %v", err)
	}
	der, _ := x509.MarshalECPrivateKey(k)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		fail("%v", err)
	}
	if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		fail("write key: %v", err)
	}
	return k
}

func serve(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:8180", "listen address")
	keyFile := fs.String("key", "tokens.key", "signing key file (created if missing)")
	_ = fs.Parse(args)
	k := loadKey(*keyFile)
	pad := func(b []byte) []byte { out := make([]byte, 32); copy(out[32-len(b):], b); return out }
	jwks := map[string]any{"keys": []map[string]string{{
		"kty": "EC", "crv": "P-256", "use": "sig", "alg": "ES256", "kid": kid,
		"x": base64.RawURLEncoding.EncodeToString(pad(k.X.Bytes())),
		"y": base64.RawURLEncoding.EncodeToString(pad(k.Y.Bytes())),
	}}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(jwks)
	})
	fmt.Fprintf(os.Stderr, "tokens: serving JWKS on http://%s/jwks\n", *addr)
	fail("%v", http.ListenAndServe(*addr, mux))
}

func mint(args []string) {
	fs := flag.NewFlagSet("mint", flag.ExitOnError)
	keyFile := fs.String("key", "tokens.key", "signing key file")
	role := fs.String("role", "", "realm role")
	msp := fs.String("msp", "", "msp claim (institution users)")
	nim := fs.String("nim", "", "nim claim (students)")
	sub := fs.String("sub", "", "subject (default: derived from role)")
	ttl := fs.Duration("ttl", 8*time.Hour, "validity")
	issuer := fs.String("issuer", "http://localhost:8180/realms/ijazah", "iss claim")
	aud := fs.String("audience", "backend", "aud claim")
	_ = fs.Parse(args)
	if *role == "" {
		fail("mint: -role is required")
	}
	if *sub == "" {
		*sub = "native-demo-" + *role
		if *msp != "" {
			*sub += "-" + *msp
		}
	}
	now := time.Now()
	c := jwt.MapClaims{
		"iss": *issuer, "aud": *aud, "sub": *sub, "iat": now.Unix(), "exp": now.Add(*ttl).Unix(),
		"realm_access": map[string]any{"roles": []string{*role}},
	}
	if *msp != "" {
		c["msp"] = *msp
	}
	if *nim != "" {
		c["nim"] = *nim
	}
	t := jwt.NewWithClaims(jwt.SigningMethodES256, c)
	t.Header["kid"] = kid
	s, err := t.SignedString(loadKey(*keyFile))
	if err != nil {
		fail("sign: %v", err)
	}
	fmt.Println(s)
}
