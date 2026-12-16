package attestation

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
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
	// PurposeMismatch means the attestation was signed for the other purpose
	// (ISSUE versus VERIFY) than the request asks for.
	PurposeMismatch EvidenceStatus = "PURPOSE_MISMATCH"
)

// Policy is the verifier's freshness policy.
type Policy struct {
	// MaxAge is how old an observation may be.
	MaxAge time.Duration
	// ClockSkew is how far in the future an observation time may be before it
	// is rejected. Expiry is checked strictly, with no leniency.
	ClockSkew time.Duration
	// Now supplies the clock for verifiers built from this policy; nil means
	// time.Now. The chaincode passes the transaction timestamp here and never
	// reads the wall clock. Verifier.Now, when set, takes precedence.
	Now func() time.Time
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
	// HolderRef and ClaimsDigest repeat the payload's binding fields (empty for
	// VERIFY attestations). PayloadDigest is hex SHA-256 of the exact signed
	// payload bytes, which the chaincode records as attestationDigest.
	HolderRef     string
	ClaimsDigest  string
	PayloadDigest string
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
	if v.Policy.Now != nil {
		return v.Policy.Now()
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
	if p.Purpose != req.Purpose {
		return Result{Status: PurposeMismatch}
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
	sum := sha256.Sum256(env.Payload)
	return Result{Status: Valid, AcademicStatus: p.AcademicStatus, Payload: &p,
		HolderRef: p.HolderRef, ClaimsDigest: p.ClaimsDigest, PayloadDigest: hex.EncodeToString(sum[:])}
}

func parsePayload(p Payload) (observed, expires time.Time, ok bool) {
	if p.Version != Version || !p.Purpose.valid() || !p.AcademicStatus.signable() ||
		(Binding{HolderRef: p.HolderRef, ClaimsDigest: p.ClaimsDigest}).validate(p.Purpose) != nil ||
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

// PeekChallenge returns the challenge an envelope claims to answer, WITHOUT
// authenticating it. It exists for verifiers, such as the chaincode, that did
// not choose the challenge themselves: they pass the peeked value as
// Request.Challenge and rely on Verify to authenticate the payload. The value is
// worth nothing until Verify returns VALID, and Verify's challenge check is then
// trivially satisfied, so such a verifier must enforce single use on its own.
func PeekChallenge(raw []byte) (string, error) {
	var env Envelope
	if err := strictUnmarshal(raw, &env); err != nil {
		return "", err
	}
	var p struct {
		Challenge string `json:"challenge"`
	}
	if err := json.Unmarshal(env.Payload, &p); err != nil {
		return "", err
	}
	if !digestPattern.MatchString(p.Challenge) {
		return "", errors.New("payload has no well-formed challenge")
	}
	return p.Challenge, nil
}
