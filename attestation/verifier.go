package attestation

import (
	"bytes"
	"crypto/ed25519"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// EvidenceStatus is the outcome of checking one attestation. Only Valid means
// the academic status in the result can be read.
type EvidenceStatus string

const (
	Valid             EvidenceStatus = "VALID"
	Unavailable       EvidenceStatus = "UNAVAILABLE"
	Malformed         EvidenceStatus = "MALFORMED"
	UnknownKey        EvidenceStatus = "UNKNOWN_KEY"
	BadSignature      EvidenceStatus = "BAD_SIGNATURE"
	BindingMismatch   EvidenceStatus = "BINDING_MISMATCH"
	ChallengeMismatch EvidenceStatus = "CHALLENGE_MISMATCH"
	Expired           EvidenceStatus = "EXPIRED"
	Stale             EvidenceStatus = "STALE"
	NotYetValid       EvidenceStatus = "NOT_YET_VALID"
)

// Policy is the verifier's freshness policy.
type Policy struct {
	// MaxAge is how old an observation may be.
	MaxAge time.Duration
	// ClockSkew is how far in the future an observation time may be before it
	// is rejected. Expiry is checked strictly, with no leniency.
	ClockSkew time.Duration
}

// DefaultPolicy accepts observations up to five minutes old and tolerates one
// minute of clock skew. These numbers are placeholders, not tuned values.
var DefaultPolicy = Policy{MaxAge: 5 * time.Minute, ClockSkew: time.Minute}

// Result is what a verifier learns from one attestation. Payload and the
// academic status are filled in only when Status is Valid, so callers cannot
// accidentally read unauthenticated fields.
type Result struct {
	Status         EvidenceStatus
	AcademicStatus AcademicStatus
	Payload        *Payload
}

// Verifier checks attestations against trusted issuer keys.
type Verifier struct {
	Policy Policy
	// Now supplies the verifier's clock; nil means time.Now.
	Now func() time.Time

	mu   sync.RWMutex
	keys map[string]map[string]ed25519.PublicKey // issuer MSP -> key ID -> key
}

// NewVerifier returns a verifier with no trusted keys.
func NewVerifier(policy Policy) *Verifier {
	return &Verifier{Policy: policy, keys: make(map[string]map[string]ed25519.PublicKey)}
}

// TrustKey registers a verification key for an issuer. How the verifier learns
// the key (out-of-band exchange, consortium directory) is outside this package;
// a key obtained from the same channel as the attestation proves nothing.
func (v *Verifier) TrustKey(issuerMSP, keyID string, key ed25519.PublicKey) error {
	if !idPattern.MatchString(issuerMSP) || !idPattern.MatchString(keyID) {
		return errors.New("invalid issuer MSP or key ID")
	}
	if len(key) != ed25519.PublicKeySize {
		return errors.New("invalid Ed25519 public key")
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.keys[issuerMSP] == nil {
		v.keys[issuerMSP] = make(map[string]ed25519.PublicKey)
	}
	v.keys[issuerMSP][keyID] = append(ed25519.PublicKey(nil), key...)
	return nil
}

// RemoveKey stops trusting a key, for example after compromise or rotation.
// Attestations signed with it are then rejected as UNKNOWN_KEY, whatever their
// timestamps say.
func (v *Verifier) RemoveKey(issuerMSP, keyID string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.keys[issuerMSP], keyID)
}

func (v *Verifier) key(issuerMSP, keyID string) (ed25519.PublicKey, bool) {
	v.mu.RLock()
	defer v.mu.RUnlock()
	k, ok := v.keys[issuerMSP][keyID]
	return k, ok
}

func (v *Verifier) now() time.Time {
	if v.Now != nil {
		return v.Now()
	}
	return time.Now()
}

// Verify checks raw attestation bytes against the request the verifier made.
// Nil or empty evidence means the oracle gave no answer. The signature is
// checked over the exact payload bytes before any payload field is parsed.
func (v *Verifier) Verify(raw []byte, req Request) Result {
	if len(raw) == 0 {
		return Result{Status: Unavailable}
	}
	if req.Validate() != nil {
		return Result{Status: Malformed}
	}
	var env Envelope
	if err := strictUnmarshal(raw, &env); err != nil {
		return Result{Status: Malformed}
	}
	pub, ok := v.key(req.IssuerMSP, env.KeyID)
	if !ok {
		return Result{Status: UnknownKey}
	}
	if len(env.Signature) != ed25519.SignatureSize ||
		ed25519.VerifyWithOptions(pub, env.Payload, env.Signature, signOptions) != nil {
		return Result{Status: BadSignature}
	}
	// Only now is the payload content authenticated enough to parse.
	var p Payload
	if err := strictUnmarshal(env.Payload, &p); err != nil {
		return Result{Status: Malformed}
	}
	observed, expires, ok := parsePayload(p)
	if !ok {
		return Result{Status: Malformed}
	}
	if p.IssuerMSP != req.IssuerMSP || p.DiplomaID != req.DiplomaID ||
		p.DocumentDigest != req.DocumentDigest || p.KeyID != env.KeyID {
		return Result{Status: BindingMismatch}
	}
	if subtle.ConstantTimeCompare([]byte(p.Challenge), []byte(req.Challenge)) != 1 {
		return Result{Status: ChallengeMismatch}
	}
	now := v.now()
	switch {
	case observed.After(now.Add(v.Policy.ClockSkew)):
		return Result{Status: NotYetValid}
	case !now.Before(expires):
		return Result{Status: Expired}
	case now.Sub(observed) > v.Policy.MaxAge:
		return Result{Status: Stale}
	}
	return Result{Status: Valid, AcademicStatus: p.AcademicStatus, Payload: &p}
}

func parsePayload(p Payload) (observed, expires time.Time, ok bool) {
	if p.Version != Version || !p.AcademicStatus.signable() ||
		!idPattern.MatchString(p.IssuerMSP) || !idPattern.MatchString(p.DiplomaID) ||
		!idPattern.MatchString(p.KeyID) || !digestPattern.MatchString(p.DocumentDigest) ||
		!digestPattern.MatchString(p.Challenge) {
		return
	}
	var err error
	if observed, err = time.Parse(time.RFC3339, p.ObservedAt); err != nil {
		return
	}
	if expires, err = time.Parse(time.RFC3339, p.ExpiresAt); err != nil {
		return
	}
	ok = expires.After(observed)
	return
}

// strictUnmarshal rejects unknown fields and trailing data.
func strictUnmarshal(data []byte, out any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("trailing data")
	}
	return nil
}
