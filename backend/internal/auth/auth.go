// Package auth validates Keycloak access tokens (signature via JWKS, issuer,
// audience, expiry) and exposes the caller's roles, MSP and NIM claims.
package auth

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Realm roles from contracts/identities.md.
const (
	RoleRegulatorAdmin       = "regulator-admin"
	RoleInstitutionRegistrar = "institution-registrar"
	RoleInstitutionAdmin     = "institution-admin"
	RoleStudent              = "student"
)

// Principal is the authenticated caller.
type Principal struct {
	Subject string
	Roles   map[string]bool
	MSP     string
	NIM     string
}

// HasAny reports whether the caller holds at least one of the roles.
func (p *Principal) HasAny(roles ...string) bool {
	if p == nil {
		return false
	}
	for _, r := range roles {
		if p.Roles[r] {
			return true
		}
	}
	return false
}

type ctxKey struct{}

// WithPrincipal stores the principal in a context.
func WithPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, ctxKey{}, p)
}

// FromContext returns the principal or nil for anonymous callers.
func FromContext(ctx context.Context) *Principal {
	p, _ := ctx.Value(ctxKey{}).(*Principal)
	return p
}

// ErrInvalidToken is returned for every rejected token. The reason is kept
// generic toward callers and logged without the token itself.
var ErrInvalidToken = errors.New("invalid token")

// Validator checks bearer tokens against a JWKS endpoint.
type Validator struct {
	Issuer   string
	Audience string
	JWKSURL  string
	Client   *http.Client
	Leeway   time.Duration
	// MinRefresh limits how often an unknown key ID triggers a JWKS fetch.
	MinRefresh time.Duration
	Now        func() time.Time

	mu          sync.Mutex
	keys        map[string]any
	lastRefresh time.Time
}

// NewValidator builds a validator. jwksURL defaults to the Keycloak path under
// issuer.
func NewValidator(issuer, audience, jwksURL string) *Validator {
	if jwksURL == "" {
		jwksURL = issuer + "/protocol/openid-connect/certs"
	}
	return &Validator{
		Issuer: issuer, Audience: audience, JWKSURL: jwksURL,
		Client: &http.Client{Timeout: 5 * time.Second}, Leeway: 30 * time.Second, MinRefresh: 30 * time.Second,
	}
}

func (v *Validator) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

type claims struct {
	jwt.RegisteredClaims
	RealmAccess struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
	MSP string `json:"msp"`
	NIM string `json:"nim"`
}

// Validate parses and verifies a raw bearer token.
func (v *Validator) Validate(ctx context.Context, raw string) (*Principal, error) {
	var c claims
	parser := jwt.NewParser(
		jwt.WithValidMethods([]string{"RS256", "RS384", "RS512", "PS256", "ES256", "ES384"}),
		jwt.WithIssuer(v.Issuer),
		jwt.WithAudience(v.Audience),
		jwt.WithExpirationRequired(),
		jwt.WithLeeway(v.Leeway),
		jwt.WithTimeFunc(v.now),
	)
	tok, err := parser.ParseWithClaims(raw, &c, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		return v.key(ctx, kid)
	})
	if err != nil || !tok.Valid {
		return nil, fmt.Errorf("%w: %v", ErrInvalidToken, err)
	}
	if c.Subject == "" {
		return nil, fmt.Errorf("%w: missing subject", ErrInvalidToken)
	}
	p := &Principal{Subject: c.Subject, Roles: map[string]bool{}, MSP: c.MSP, NIM: c.NIM}
	for _, r := range c.RealmAccess.Roles {
		p.Roles[r] = true
	}
	return p, nil
}

func (v *Validator) key(ctx context.Context, kid string) (any, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	if v.keys != nil && v.now().Sub(v.lastRefresh) < v.MinRefresh {
		return nil, fmt.Errorf("unknown key id")
	}
	if err := v.refreshLocked(ctx); err != nil {
		return nil, err
	}
	if k, ok := v.keys[kid]; ok {
		return k, nil
	}
	return nil, fmt.Errorf("unknown key id")
}

type jwk struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Use string `json:"use"`
	N   string `json:"n"`
	E   string `json:"e"`
	Crv string `json:"crv"`
	X   string `json:"x"`
	Y   string `json:"y"`
}

func (v *Validator) refreshLocked(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.JWKSURL, nil)
	if err != nil {
		return err
	}
	resp, err := v.Client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch jwks: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fetch jwks: status %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	var set struct {
		Keys []jwk `json:"keys"`
	}
	if err := json.Unmarshal(body, &set); err != nil {
		return fmt.Errorf("parse jwks: %w", err)
	}
	keys := map[string]any{}
	for _, k := range set.Keys {
		if k.Use != "" && k.Use != "sig" {
			continue
		}
		pub, err := k.public()
		if err != nil {
			continue
		}
		keys[k.Kid] = pub
	}
	v.keys, v.lastRefresh = keys, v.now()
	return nil
}

func (k jwk) public() (any, error) {
	b64 := base64.RawURLEncoding
	switch k.Kty {
	case "RSA":
		n, err1 := b64.DecodeString(k.N)
		e, err2 := b64.DecodeString(k.E)
		if err1 != nil || err2 != nil || len(n) == 0 || len(e) == 0 {
			return nil, errors.New("bad rsa key")
		}
		return &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}, nil
	case "EC":
		var curve elliptic.Curve
		switch k.Crv {
		case "P-256":
			curve = elliptic.P256()
		case "P-384":
			curve = elliptic.P384()
		default:
			return nil, errors.New("unsupported curve")
		}
		x, err1 := b64.DecodeString(k.X)
		y, err2 := b64.DecodeString(k.Y)
		if err1 != nil || err2 != nil {
			return nil, errors.New("bad ec key")
		}
		pub := &ecdsa.PublicKey{Curve: curve, X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
		if !curve.IsOnCurve(pub.X, pub.Y) {
			return nil, errors.New("point not on curve")
		}
		return pub, nil
	}
	return nil, errors.New("unsupported key type")
}
