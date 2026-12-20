// package attestation isinya atestasi status akademik yang ditandatangani plus pengecekannya.
// dipisah dari chaincode soalnya query ke siakad jalan di luar ledger.
//
// protokolnya belum ada analisis keamanan formal.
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

const Version = 2

// biar tanda tangan ini ga bisa dipake di protokol lain yang kuncinya sama (RFC 8032, Ed25519ctx)
const signatureContext = "diploma-attestation-v2"

var signOptions = &ed25519.Options{Context: signatureContext}

// status orangnya menurut sistem akademik penerbit
type AcademicStatus string

const (
	Graduated    AcademicStatus = "GRADUATED"
	NotGraduated AcademicStatus = "NOT_GRADUATED"
	NoRecord     AcademicStatus = "NO_RECORD"
	// Inconclusive ga pernah ditandatangani, cuma dipake di laporan kalo buktinya ga valid
	Inconclusive AcademicStatus = "INCONCLUSIVE"
)

func (s AcademicStatus) signable() bool {
	return s == Graduated || s == NotGraduated || s == NoRecord
}

var (
	idPattern     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// atestasi buat satu tujuan ditolak buat tujuan lain, jadi bukti pas verifikasi ga bisa dipake buat
// nerbitin
type Purpose string

const (
	// buat nerbitin atau ganti ijazah, bawa pseudonim pemegang sama digest klaim
	PurposeIssue Purpose = "ISSUE"
	// buat jawab verifikasi publik, ga bawa data pemegang
	PurposeVerify Purpose = "VERIFY"
)

func (p Purpose) valid() bool { return p == PurposeIssue || p == PurposeVerify }

// data pseudonim yang dihitung oracle buat atestasi ISSUE. registrar ga bisa ngitung atau milih
// sendiri soalnya kunci hmac-nya cuma ada di oracle. buat VERIFY harus kosong
type Binding struct {
	// hex(HMAC-SHA256(oracleHolderKey, NIM))
	HolderRef string
	// hex(HMAC-SHA256(oracleClaimsKey, canonicalClaims))
	ClaimsDigest string
}

// isi yang ditandatangani. ga ada nama, nim, prodi, atau tanggal lulus di sini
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

// KeyID di luar cuma petunjuk nyari kunci, payload-nya harus nyebut key id yang sama
type Envelope struct {
	KeyID     string `json:"keyId"`
	Payload   []byte `json:"payload"`
	Signature []byte `json:"signature"`
}

// yang ditanyain verifier ke oracle. Challenge harus baru tiap request
type Request struct {
	Purpose        Purpose
	IssuerMSP      string
	DiplomaID      string
	DocumentDigest string
	Challenge      string
}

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

// challenge acak 256 bit, bikin baru tiap request
func NewChallenge() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("generate challenge: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// bikin atestasi buat satu penerbit pake satu kunci. kunci privatnya jangan disimpen di repo
type Signer struct {
	IssuerMSP string
	KeyID     string
	key       ed25519.PrivateKey
}

func NewSigner(issuerMSP, keyID string, key ed25519.PrivateKey) (*Signer, error) {
	if !idPattern.MatchString(issuerMSP) || !idPattern.MatchString(keyID) {
		return nil, errors.New("invalid issuer MSP or key ID")
	}
	if len(key) != ed25519.PrivateKeySize {
		return nil, errors.New("invalid Ed25519 private key")
	}
	return &Signer{IssuerMSP: issuerMSP, KeyID: keyID, key: key}, nil
}

func (s *Signer) PublicKey() ed25519.PublicKey {
	return s.key.Public().(ed25519.PublicKey)
}

// ISSUE wajib ada binding, VERIFY harus kosong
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

// versi, penerbit, sama key id diisi signer sendiri jadi payload ga bisa ngaku ngaku penerbit lain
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
