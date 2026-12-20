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

// hasil cek satu atestasi. status akademik cuma boleh dibaca kalo Valid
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
	// atestasinya buat tujuan lain (ISSUE vs VERIFY)
	PurposeMismatch EvidenceStatus = "PURPOSE_MISMATCH"
)

// aturan seberapa baru atestasinya
type Policy struct {
	// umur maksimal pengamatan
	MaxAge time.Duration
	// toleransi jam yang kecepetan. kalo kedaluwarsa ga ada toleransi
	ClockSkew time.Duration
	// nil = time.Now. chaincode ngisi ini pake timestamp transaksi. Verifier.Now lebih diutamain
	// kalo diset
	Now func() time.Time
}

// maksimal 5 menit, toleransi jam 1 menit. angkanya belum dituning
var DefaultPolicy = Policy{MaxAge: 5 * time.Minute, ClockSkew: time.Minute}

// Payload sama status akademik cuma diisi kalo Valid, biar ga ada yang ga sengaja baca data yang
// belum terverifikasi
type Result struct {
	Status         EvidenceStatus
	AcademicStatus AcademicStatus
	Payload        *Payload
	// HolderRef sama ClaimsDigest dari payload (kosong buat VERIFY). PayloadDigest itu sha-256
	// payload persis yang ditandatangani, disimpen chaincode jadi attestationDigest
	HolderRef     string
	ClaimsDigest  string
	PayloadDigest string
}

type Verifier struct {
	Policy Policy
	// nil = time.Now
	Now func() time.Time

	mu   sync.RWMutex
	keys map[string]map[string]ed25519.PublicKey // msp penerbit -> key id -> kunci
}

func NewVerifier(policy Policy) *Verifier {
	return &Verifier{Policy: policy, keys: make(map[string]map[string]ed25519.PublicKey)}
}

// kuncinya harus didapet dari jalur lain, kalo dari jalur yang sama kaya atestasinya ya percuma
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

// dipake kalo kunci bocor atau diganti. semua atestasi dari kunci itu jadi UNKNOWN_KEY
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

// raw kosong berarti oracle ga jawab. tanda tangan dicek dulu ke byte aslinya, baru payload di-parse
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
	// baru di sini payload-nya aman di-parse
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

// nolak field asing sama data sisa di belakang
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

// ngintip challenge di envelope TANPA verifikasi. dipake chaincode yang ga milih challenge sendiri.
// nilainya ga ada artinya sebelum Verify bilang VALID, dan yang make harus jagain sendiri biar
// sekali pake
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
