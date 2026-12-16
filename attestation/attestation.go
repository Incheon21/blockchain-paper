// Package attestation implements signed academic-status attestations and the
// verifier-side checks around them. It is a separate module from the
// chaincode: external academic queries run outside the ledger, and the
// chaincode never fetches or trusts off-chain data.
//
// The protocol follows the specification in the paper draft. It has no formal
// security analysis and should not be described as proven secure.
package attestation

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"
)

// Version is the payload format version.
const Version = 2

// signatureContext domain-separates these signatures from any other use of the
// same key (RFC 8032, Ed25519ctx). The signed message is still the exact
// payload bytes.
const signatureContext = "diploma-attestation-v2"

var signOptions = &ed25519.Options{Context: signatureContext}

// AcademicStatus is what the issuer's academic system says about the person.
type AcademicStatus string

const (
	Graduated    AcademicStatus = "GRADUATED"
	NotGraduated AcademicStatus = "NOT_GRADUATED"
	NoRecord     AcademicStatus = "NO_RECORD"
	// Inconclusive is never signed. A report uses it when there is no valid
	// evidence to read an academic status from.
	Inconclusive AcademicStatus = "INCONCLUSIVE"
)

func (s AcademicStatus) signable() bool {
	return s == Graduated || s == NotGraduated || s == NoRecord
}

var (
	idPattern     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Purpose says what an attestation may be used for. An attestation signed for
// one purpose is rejected for the other, so evidence gathered while verifying a
// document cannot be replayed to issue one.
type Purpose string

const (
	// PurposeIssue attestations authorize creating or replacing a registry
	// record. They carry the holder pseudonym and the claims digest.
	PurposeIssue Purpose = "ISSUE"
	// PurposeVerify attestations answer a public verification request. They
	// carry no holder-related field.
	PurposeVerify Purpose = "VERIFY"
)

func (p Purpose) valid() bool { return p == PurposeIssue || p == PurposeVerify }

// Binding is the oracle-computed, pseudonymous data an ISSUE attestation
// carries. Both fields are lowercase hex SHA-256-sized HMAC outputs. The
// registrar can neither compute nor choose them: the HMAC keys stay with the
// oracle. For VERIFY attestations the binding must be empty.
type Binding struct {
	// HolderRef is hex(HMAC-SHA256(oracleHolderKey, NIM)).
	HolderRef string
	// ClaimsDigest is hex(HMAC-SHA256(oracleClaimsKey, canonicalClaims)).
	ClaimsDigest string
}

// Payload is the signed content. Every field a verifier relies on is inside it.
// It holds no name, NIM, program or graduation date; HolderRef and ClaimsDigest
// are keyed pseudonyms that cannot be reversed without the oracle's keys.
type Payload struct {
	Version        int            `json:"version"`
	Purpose        Purpose        `json:"purpose"`
	IssuerMSP      string         `json:"issuerMSP"`
	DiplomaID      string         `json:"diplomaId"`
	DocumentDigest string         `json:"documentDigest"`
	AcademicStatus AcademicStatus `json:"academicStatus"`
	HolderRef      string         `json:"holderRef"`
	ClaimsDigest   string         `json:"claimsDigest"`
	Challenge      string         `json:"challenge"`
	ObservedAt     string         `json:"observedAt"`
	ExpiresAt      string         `json:"expiresAt"`
	KeyID          string         `json:"keyId"`
}

// Envelope carries the exact signed bytes. KeyID is an unauthenticated lookup
// hint; the verifier requires the signed payload to repeat it.
type Envelope struct {
	KeyID     string `json:"keyId"`
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

// Request identifies what a verifier asks the oracle about. Challenge must be
// fresh for each request.
type Request struct {
	Purpose        Purpose
	IssuerMSP      string
	DiplomaID      string
	DocumentDigest string
	Challenge      string
}

// Validate checks request syntax.
func (r Request) Validate() error {
	switch {
	case !r.Purpose.valid():
		return errors.New("purpose must be ISSUE or VERIFY")
	case !idPattern.MatchString(r.IssuerMSP):
		return errors.New("invalid issuer MSP")
	case !idPattern.MatchString(r.DiplomaID):
		return errors.New("invalid diploma ID")
	case !digestPattern.MatchString(r.DocumentDigest):
		return errors.New("document digest must be a lowercase SHA-256 hex digest")
	case !digestPattern.MatchString(r.Challenge):
		return errors.New("challenge must be 64 lowercase hex characters")
	}
	return nil
}

// NewChallenge returns a 256-bit random challenge as 64 lowercase hex digits.
// Generate one per verification request and never reuse it.
func NewChallenge() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate challenge: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// Signer produces attestations for one issuer with one key. In a deployment the
// private key lives with the issuer's academic system, never in this repository.
type Signer struct {
	IssuerMSP string
	KeyID     string
	key       ed25519.PrivateKey
}

// NewSigner wraps an Ed25519 private key.
func NewSigner(issuerMSP, keyID string, key ed25519.PrivateKey) (*Signer, error) {
	if !idPattern.MatchString(issuerMSP) || !idPattern.MatchString(keyID) {
		return nil, errors.New("invalid issuer MSP or key ID")
	}
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid Ed25519 private key")
	}
	return &Signer{IssuerMSP: issuerMSP, KeyID: keyID, key: key}, nil
}

// PublicKey returns the verification key to register with verifiers.
func (s *Signer) PublicKey() ed25519.PublicKey {
	return s.key.Public().(ed25519.PublicKey)
}

// validate checks that the binding fits the purpose: required and well formed
// for ISSUE, empty for VERIFY.
func (b Binding) validate(p Purpose) error {
	if p == PurposeVerify {
		if b.HolderRef != "" || b.ClaimsDigest != "" {
			return errors.New("VERIFY attestations must not carry holderRef or claimsDigest")
		}
		return nil
	}
	if !digestPattern.MatchString(b.HolderRef) {
		return errors.New("ISSUE attestation requires holderRef as 64 lowercase hex characters")
	}
	if !digestPattern.MatchString(b.ClaimsDigest) {
		return errors.New("ISSUE attestation requires claimsDigest as 64 lowercase hex characters")
	}
	return nil
}

// Sign signs an attestation answering req. The signer fills in version, issuer
// and key ID itself, so a payload cannot claim another issuer's identity. b
// must be set for ISSUE and empty for VERIFY.
func (s *Signer) Sign(req Request, status AcademicStatus, observedAt, expiresAt time.Time, b Binding) ([]byte, error) {
	if err := req.Validate(); err != nil {
		return nil, err
	}
	if req.IssuerMSP != s.IssuerMSP {
		return nil, errors.New("request is for another issuer")
	}
	if err := b.validate(req.Purpose); err != nil {
		return nil, err
	}
	if !status.signable() {
		return nil, fmt.Errorf("cannot sign academic status %q", status)
	}
	if !expiresAt.After(observedAt) {
		return nil, errors.New("expiry must be after observation time")
	}
	payload, err := json.Marshal(Payload{
		Version: Version, Purpose: req.Purpose, IssuerMSP: s.IssuerMSP, DiplomaID: req.DiplomaID,
		DocumentDigest: req.DocumentDigest, AcademicStatus: status,
		HolderRef: b.HolderRef, ClaimsDigest: b.ClaimsDigest, Challenge: req.Challenge,
		ObservedAt: observedAt.UTC().Format(time.RFC3339), ExpiresAt: expiresAt.UTC().Format(time.RFC3339),
		KeyID: s.KeyID,
	})
	if err != nil {
		return nil, fmt.Errorf("encode payload: %w", err)
	}
	sig, err := s.key.Sign(nil, payload, signOptions)
	if err != nil {
		return nil, fmt.Errorf("sign payload: %w", err)
	}
	return json.Marshal(Envelope{KeyID: s.KeyID, Payload: payload, Signature: sig})
}
