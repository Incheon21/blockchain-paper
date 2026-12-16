package fabric

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"sync"
	"time"

	"github.com/Incheon21/blockchain-paper/attestation"
)

// Mock is an in-memory fake of the chaincode (contracts/chaincode-api.md). It
// enforces roles, the issuer registry, oracle-key checks, attestation
// verification with the real attestation module, challenge replay protection,
// holder uniqueness and the ACTIVE/REVOKED/SUPERSEDED state machine. It does
// not model endorsement, MVCC conflicts or block structure.
type Mock struct {
	// Clock is the transaction timestamp source (nil = time.Now).
	Clock func() time.Time

	mu         sync.Mutex
	issuers    map[string]*Issuer
	keys       map[string][]OracleKey
	diplomas   map[string]*Diploma // key issuerMSP/diplomaID
	holderOf   map[string]string   // diplomaID -> holderRef (byDiploma~)
	holders    map[string]string   // holderRef -> active diplomaID
	challenges map[string]string
	history    map[string][]HistoryEntry
	anchors    []Anchor
	txSeq      int
	// Down simulates an unreachable peer: every call returns UnavailableError.
	Down bool
}

// NewMock returns an empty fake ledger.
func NewMock() *Mock {
	return &Mock{
		issuers: map[string]*Issuer{}, keys: map[string][]OracleKey{}, diplomas: map[string]*Diploma{},
		holderOf: map[string]string{}, holders: map[string]string{}, challenges: map[string]string{},
		history: map[string][]HistoryEntry{},
	}
}

var (
	idRe     = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	hashRe   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	reasonOK = map[string]bool{"ADMIN_ERROR": true, "FRAUD_CONFIRMED": true, "DOCUMENT_REISSUED": true}
)

const mockMaxAge, mockSkew = 5 * time.Minute, time.Minute

func (m *Mock) now() time.Time {
	if m.Clock != nil {
		return m.Clock().UTC()
	}
	return time.Now().UTC()
}

func (m *Mock) tx() string {
	m.txSeq++
	return fmt.Sprintf("mocktx%06d", m.txSeq)
}

func rej(code, format string, a ...any) error {
	return &Error{Code: code, Message: fmt.Sprintf(format, a...)}
}

func dkey(msp, id string) string { return msp + "/" + id }

func (m *Mock) unavailable() error {
	if m.Down {
		return &UnavailableError{Err: fmt.Errorf("mock peer down")}
	}
	return nil
}

func (m *Mock) record(k, txid string, d *Diploma, del bool) {
	m.history[k] = append(m.history[k], HistoryEntry{TxID: txid, Timestamp: m.now().Format(time.RFC3339), Status: d.Status, Version: d.Version, IsDelete: del})
}

func (m *Mock) requireIssuer(id Identity, want Role) (*Issuer, error) {
	if id.Role != want {
		return nil, rej(CodeUnauthorized, "role %s required", want)
	}
	is := m.issuers[id.MSP]
	if is == nil {
		return nil, rej(CodeIssuerUnknown, "issuer %s is not registered", id.MSP)
	}
	if !is.Enabled {
		return nil, rej(CodeIssuerDisable, "issuer %s is disabled", id.MSP)
	}
	return is, nil
}

// verifyAttestation checks an attestation the way the chaincode does: keys from
// the registry (non-revoked), v2 verification with the tx timestamp, ISSUE
// purpose, GRADUATED status. It returns the verified result.
func (m *Mock) verifyAttestation(raw []byte, issuerMSP, diplomaID, hash string) (attestation.Result, error) {
	if len(raw) == 0 {
		return attestation.Result{}, rej(CodeAttPrefix+"UNAVAILABLE", "attestation missing")
	}
	var env attestation.Envelope
	var pl attestation.Payload
	if json.Unmarshal(raw, &env) != nil || json.Unmarshal(env.Payload, &pl) != nil {
		return attestation.Result{}, rej(CodeAttPrefix+"MALFORMED", "attestation is not parseable")
	}
	// The challenge is read from the unauthenticated payload only to build the
	// request; Verify re-checks it inside the signed bytes.
	req := attestation.Request{Purpose: attestation.PurposeIssue, IssuerMSP: issuerMSP, DiplomaID: diplomaID, DocumentDigest: hash, Challenge: pl.Challenge}
	v := attestation.NewVerifier(attestation.Policy{MaxAge: mockMaxAge, ClockSkew: mockSkew, Now: m.now})
	for _, k := range m.keys[issuerMSP] {
		if k.RevokedAt != "" {
			continue
		}
		pub, err := base64.StdEncoding.DecodeString(k.PublicKey)
		if err == nil {
			_ = v.TrustKey(issuerMSP, k.KeyID, ed25519.PublicKey(pub))
		}
	}
	res := v.Verify(raw, req)
	if res.Status != attestation.Valid {
		return res, rej(CodeAttPrefix+string(res.Status), "attestation rejected: %s", res.Status)
	}
	if res.AcademicStatus != attestation.Graduated {
		return res, rej(CodeAttPrefix+string(res.AcademicStatus), "academic status is %s", res.AcademicStatus)
	}
	if _, used := m.challenges[pl.Challenge]; used {
		return res, rej(CodeAttPrefix+"CHALLENGE_REUSED", "challenge already used")
	}
	return res, nil
}

func (m *Mock) SubmitIssue(_ context.Context, id Identity, diplomaID, hash string, att []byte) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return TxResult{}, err
	}
	if _, err := m.requireIssuer(id, RoleRegistrar); err != nil {
		return TxResult{}, err
	}
	if !idRe.MatchString(diplomaID) || !hashRe.MatchString(hash) {
		return TxResult{}, rej(CodeBadArgument, "diplomaId or documentHash malformed")
	}
	if _, ok := m.diplomas[dkey(id.MSP, diplomaID)]; ok {
		return TxResult{}, rej(CodeExists, "diploma already exists")
	}
	res, err := m.verifyAttestation(att, id.MSP, diplomaID, hash)
	if err != nil {
		return TxResult{}, err
	}
	if cur, ok := m.holders[res.HolderRef]; ok {
		if d := m.diplomas[dkey(id.MSP, cur)]; d != nil && d.Status == "ACTIVE" {
			return TxResult{}, rej(CodeHolderActive, "holder already has an active diploma")
		}
	}
	txid := m.tx()
	now := m.now().Format(time.RFC3339)
	d := &Diploma{DiplomaID: diplomaID, IssuerMSP: id.MSP, DocumentHash: hash, Status: "ACTIVE", Version: 1, IssuedAt: now, UpdatedAt: now}
	m.diplomas[dkey(id.MSP, diplomaID)] = d
	m.challenges[res.Payload.Challenge] = txid
	m.holders[res.HolderRef] = diplomaID
	m.holderOf[diplomaID] = res.HolderRef
	m.record(dkey(id.MSP, diplomaID), txid, d, false)
	return TxResult{TxID: txid}, nil
}

func (m *Mock) SubmitRevoke(_ context.Context, id Identity, diplomaID, reason string) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return TxResult{}, err
	}
	if _, err := m.requireIssuer(id, RoleIssuerAdmin); err != nil {
		return TxResult{}, err
	}
	if !reasonOK[reason] {
		return TxResult{}, rej(CodeBadArgument, "unknown reasonCode")
	}
	d := m.diplomas[dkey(id.MSP, diplomaID)]
	if d == nil {
		return TxResult{}, rej(CodeNotFound, "diploma not found")
	}
	if d.Status != "ACTIVE" {
		return TxResult{}, rej(CodeInvalidState, "diploma is %s", d.Status)
	}
	txid := m.tx()
	d.Status, d.ReasonCode, d.UpdatedAt = "REVOKED", reason, m.now().Format(time.RFC3339)
	if ref := m.holderOf[diplomaID]; ref != "" && m.holders[ref] == diplomaID {
		delete(m.holders, ref)
	}
	m.record(dkey(id.MSP, diplomaID), txid, d, false)
	return TxResult{TxID: txid}, nil
}

func (m *Mock) SubmitReplace(_ context.Context, id Identity, oldID, newID, newHash, reason string, att []byte) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return TxResult{}, err
	}
	if _, err := m.requireIssuer(id, RoleIssuerAdmin); err != nil {
		return TxResult{}, err
	}
	if !reasonOK[reason] || !idRe.MatchString(newID) || !hashRe.MatchString(newHash) {
		return TxResult{}, rej(CodeBadArgument, "malformed argument")
	}
	old := m.diplomas[dkey(id.MSP, oldID)]
	if old == nil {
		return TxResult{}, rej(CodeNotFound, "diploma not found")
	}
	if old.Status != "ACTIVE" {
		return TxResult{}, rej(CodeInvalidState, "diploma is %s", old.Status)
	}
	if _, ok := m.diplomas[dkey(id.MSP, newID)]; ok {
		return TxResult{}, rej(CodeExists, "replacement id already exists")
	}
	res, err := m.verifyAttestation(att, id.MSP, newID, newHash)
	if err != nil {
		return TxResult{}, err
	}
	if res.HolderRef != m.holderOf[oldID] {
		return TxResult{}, rej(CodeAttPrefix+"HOLDER_MISMATCH", "attestation holder differs from the replaced diploma")
	}
	txid := m.tx()
	now := m.now().Format(time.RFC3339)
	old.Status, old.ReplacedBy, old.ReasonCode, old.UpdatedAt = "SUPERSEDED", newID, reason, now
	nd := &Diploma{DiplomaID: newID, IssuerMSP: id.MSP, DocumentHash: newHash, Status: "ACTIVE", Version: old.Version + 1, IssuedAt: now, UpdatedAt: now, Replaces: oldID}
	m.diplomas[dkey(id.MSP, newID)] = nd
	m.challenges[res.Payload.Challenge] = txid
	m.holders[res.HolderRef] = newID
	m.holderOf[newID] = res.HolderRef
	m.record(dkey(id.MSP, oldID), txid, old, false)
	m.record(dkey(id.MSP, newID), txid, nd, false)
	return TxResult{TxID: txid}, nil
}

func (m *Mock) VerifyDiploma(_ context.Context, msp, diplomaID, candidate string) (Registry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return Registry{}, err
	}
	if !idRe.MatchString(msp) || !idRe.MatchString(diplomaID) || !hashRe.MatchString(candidate) {
		return Registry{}, rej(CodeBadArgument, "malformed argument")
	}
	is := m.issuers[msp]
	r := Registry{IssuerRegistered: is != nil, IssuerEnabled: is != nil && is.Enabled}
	if d := m.diplomas[dkey(msp, diplomaID)]; d != nil {
		r.Found, r.DocumentMatch, r.Status, r.ReplacedBy, r.Version = true, d.DocumentHash == candidate, d.Status, d.ReplacedBy, d.Version
	}
	return r, nil
}

func (m *Mock) ReadDiploma(_ context.Context, msp, diplomaID string) (Diploma, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return Diploma{}, err
	}
	d := m.diplomas[dkey(msp, diplomaID)]
	if d == nil {
		return Diploma{}, rej(CodeNotFound, "diploma not found")
	}
	return *d, nil
}

func (m *Mock) GetHistory(_ context.Context, msp, diplomaID string) ([]HistoryEntry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return nil, err
	}
	return append([]HistoryEntry(nil), m.history[dkey(msp, diplomaID)]...), nil
}

func (m *Mock) ReadOracleKeys(_ context.Context, msp string) ([]OracleKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return nil, err
	}
	return append([]OracleKey(nil), m.keys[msp]...), nil
}

func (m *Mock) ReadIssuer(_ context.Context, msp string) (Issuer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return Issuer{}, err
	}
	is := m.issuers[msp]
	if is == nil {
		return Issuer{}, rej(CodeNotFound, "issuer not found")
	}
	return *is, nil
}

func (m *Mock) ReadAuditAnchors(context.Context) ([]Anchor, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return nil, err
	}
	return append([]Anchor(nil), m.anchors...), nil
}

func (m *Mock) RegisterIssuer(_ context.Context, msp string) (Issuer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return Issuer{}, err
	}
	if !idRe.MatchString(msp) {
		return Issuer{}, rej(CodeBadArgument, "malformed mspId")
	}
	if _, ok := m.issuers[msp]; ok {
		return Issuer{}, rej(CodeExists, "issuer already registered")
	}
	now := m.now().Format(time.RFC3339)
	m.issuers[msp] = &Issuer{MSPID: msp, Enabled: true, RegisteredAt: now, UpdatedAt: now}
	return *m.issuers[msp], nil
}

func (m *Mock) SetIssuerEnabled(_ context.Context, msp string, enabled bool) (Issuer, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return Issuer{}, err
	}
	is := m.issuers[msp]
	if is == nil {
		return Issuer{}, rej(CodeIssuerUnknown, "issuer %s is not registered", msp)
	}
	is.Enabled, is.UpdatedAt = enabled, m.now().Format(time.RFC3339)
	return *is, nil
}

func (m *Mock) RegisterOracleKey(_ context.Context, msp, keyID, pubB64 string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return err
	}
	if m.issuers[msp] == nil {
		return rej(CodeIssuerUnknown, "issuer %s is not registered", msp)
	}
	pub, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil || len(pub) != ed25519.PublicKeySize || !idRe.MatchString(keyID) {
		return rej(CodeBadArgument, "publicKey must be a base64 32-byte Ed25519 key and keyId an identifier")
	}
	for _, k := range m.keys[msp] {
		if k.KeyID == keyID {
			return rej(CodeExists, "keyId already registered")
		}
	}
	m.keys[msp] = append(m.keys[msp], OracleKey{IssuerMSP: msp, KeyID: keyID, PublicKey: pubB64, RegisteredAt: m.now().Format(time.RFC3339)})
	return nil
}

func (m *Mock) RevokeOracleKey(_ context.Context, msp, keyID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return err
	}
	for i := range m.keys[msp] {
		if m.keys[msp][i].KeyID == keyID {
			if m.keys[msp][i].RevokedAt == "" {
				m.keys[msp][i].RevokedAt = m.now().Format(time.RFC3339)
			}
			return nil
		}
	}
	return rej(CodeNotFound, "key not found")
}

func (m *Mock) AnchorAuditLog(_ context.Context, headHash string, count int64) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return TxResult{}, err
	}
	if !hashRe.MatchString(headHash) || count < 1 {
		return TxResult{}, rej(CodeBadArgument, "headHash must be hex SHA-256 and count positive")
	}
	m.anchors = append(m.anchors, Anchor{Seq: len(m.anchors) + 1, HeadHash: headHash, Count: count})
	return TxResult{TxID: m.tx()}, nil
}

func (m *Mock) PurgeHolder(_ context.Context, id Identity, diplomaID string) (TxResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.unavailable(); err != nil {
		return TxResult{}, err
	}
	issuerMSP := id.MSP
	switch {
	case id.Role == RoleGovernanceAdmin && id.MSP == RegulatorMSP:
		issuerMSP = ""
		for k, d := range m.diplomas {
			if d.DiplomaID == diplomaID {
				issuerMSP = m.diplomas[k].IssuerMSP
			}
		}
	case id.Role == RoleIssuerAdmin:
	default:
		return TxResult{}, rej(CodeUnauthorized, "governanceAdmin or issuerAdmin required")
	}
	if m.diplomas[dkey(issuerMSP, diplomaID)] == nil {
		return TxResult{}, rej(CodeNotFound, "diploma not found")
	}
	if ref := m.holderOf[diplomaID]; ref != "" {
		if m.holders[ref] == diplomaID {
			delete(m.holders, ref)
		}
		delete(m.holderOf, diplomaID)
	}
	return TxResult{TxID: m.tx()}, nil
}

func (m *Mock) Network() string { return "mock-ledger (in-memory, FABRIC_MOCK=1)" }
func (m *Mock) Close() error    { return nil }

// HolderEntries is a test helper returning how many private holder entries remain.
func (m *Mock) HolderEntries() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.holders) + len(m.holderOf)
}

// Issuers lists registered issuers sorted by MSP (test/dev helper).
func (m *Mock) Issuers() []Issuer {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []Issuer
	for _, i := range m.issuers {
		out = append(out, *i)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].MSPID < out[b].MSPID })
	return out
}

var _ Client = (*Mock)(nil)
