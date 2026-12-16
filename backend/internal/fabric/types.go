// Package fabric defines the ledger client interface used by the backend and
// its two implementations: a real Fabric Gateway client and an in-memory fake
// that mimics the chaincode semantics in contracts/chaincode-api.md.
package fabric

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// Role is the Fabric CA attribute "role" of an application identity.
type Role string

const (
	RoleRegistrar       Role = "registrar"
	RoleIssuerAdmin     Role = "issuerAdmin"
	RoleGovernanceAdmin Role = "governanceAdmin"
	RoleReader          Role = "reader"
)

// RegulatorMSP is the governance organization (contracts/identities.md).
const RegulatorMSP = "RegulatorMSP"

// Identity selects which Fabric application identity signs a call. The backend
// picks it from the caller's Keycloak role and msp claim, never from request
// input of an unauthenticated caller.
type Identity struct {
	Role Role
	MSP  string
}

// Diploma mirrors the chaincode record (no personal data on the ledger).
type Diploma struct {
	DiplomaID    string `json:"diplomaId"`
	IssuerMSP    string `json:"issuerMSP"`
	DocumentHash string `json:"documentHash"`
	Status       string `json:"status"`
	Version      int    `json:"version"`
	IssuedAt     string `json:"issuedAt"`
	UpdatedAt    string `json:"updatedAt"`
	Replaces     string `json:"replaces,omitempty"`
	ReplacedBy   string `json:"replacedBy,omitempty"`
	ReasonCode   string `json:"reasonCode,omitempty"`
}

// Registry is the chaincode VerifyDiploma answer (plus version).
type Registry struct {
	Found            bool   `json:"found"`
	DocumentMatch    bool   `json:"documentMatch"`
	Status           string `json:"status,omitempty"`
	IssuerRegistered bool   `json:"issuerRegistered"`
	IssuerEnabled    bool   `json:"issuerEnabled"`
	ReplacedBy       string `json:"replacedBy,omitempty"`
	Version          int    `json:"version,omitempty"`
}

// Issuer mirrors the registry entry.
type Issuer struct {
	MSPID        string `json:"mspId"`
	Enabled      bool   `json:"enabled"`
	RegisteredAt string `json:"registeredAt"`
	UpdatedAt    string `json:"updatedAt"`
}

// OracleKey mirrors the on-chain key registry entry.
type OracleKey struct {
	IssuerMSP    string `json:"issuerMSP"`
	KeyID        string `json:"keyId"`
	PublicKey    string `json:"publicKey"`
	RegisteredAt string `json:"registeredAt"`
	RevokedAt    string `json:"revokedAt,omitempty"`
}

// HistoryEntry is one GetDiplomaHistory element.
type HistoryEntry struct {
	TxID      string `json:"txId"`
	Timestamp string `json:"timestamp"`
	Status    string `json:"status"`
	Version   int    `json:"version"`
	IsDelete  bool   `json:"isDelete"`
}

// Anchor is an on-chain audit anchor.
type Anchor struct {
	Seq      int    `json:"seq"`
	HeadHash string `json:"headHash"`
	Count    int64  `json:"count"`
}

// TxResult is returned by submits after a VALID commit.
type TxResult struct {
	TxID string
}

// Client is the ledger boundary. All submits wait for VALID commit status.
// Chaincode rejections are returned as *Error; everything else (network, peer
// down, timeout) is *UnavailableError.
type Client interface {
	SubmitIssue(ctx context.Context, id Identity, diplomaID, documentHash string, attestation []byte) (TxResult, error)
	SubmitRevoke(ctx context.Context, id Identity, diplomaID, reasonCode string) (TxResult, error)
	SubmitReplace(ctx context.Context, id Identity, oldID, newID, newHash, reasonCode string, attestation []byte) (TxResult, error)

	VerifyDiploma(ctx context.Context, issuerMSP, diplomaID, candidateHash string) (Registry, error)
	ReadDiploma(ctx context.Context, issuerMSP, diplomaID string) (Diploma, error)
	GetHistory(ctx context.Context, issuerMSP, diplomaID string) ([]HistoryEntry, error)
	ReadOracleKeys(ctx context.Context, issuerMSP string) ([]OracleKey, error)
	ReadIssuer(ctx context.Context, mspID string) (Issuer, error)
	ReadAuditAnchors(ctx context.Context) ([]Anchor, error)

	RegisterIssuer(ctx context.Context, mspID string) (Issuer, error)
	SetIssuerEnabled(ctx context.Context, mspID string, enabled bool) (Issuer, error)
	RegisterOracleKey(ctx context.Context, issuerMSP, keyID, publicKeyB64 string) error
	RevokeOracleKey(ctx context.Context, issuerMSP, keyID string) error
	AnchorAuditLog(ctx context.Context, headHash string, count int64) (TxResult, error)
	// PurgeHolder asks the chaincode to purge the private holder entries tied
	// to the diploma. issuerMSP selects the identity when an issuerAdmin calls.
	PurgeHolder(ctx context.Context, id Identity, diplomaID string) (TxResult, error)

	Network() string
	Close() error
}

// Chaincode error codes (contracts/chaincode-api.md).
const (
	CodeUnauthorized  = "E_UNAUTHORIZED"
	CodeIssuerDisable = "E_ISSUER_DISABLED"
	CodeIssuerUnknown = "E_ISSUER_UNKNOWN"
	CodeBadArgument   = "E_BAD_ARGUMENT"
	CodeExists        = "E_EXISTS"
	CodeNotFound      = "E_NOT_FOUND"
	CodeInvalidState  = "E_INVALID_STATE"
	CodeHolderActive  = "E_HOLDER_HAS_ACTIVE"
	CodeAttPrefix     = "E_ATTESTATION_"
)

// Error is a chaincode rejection with a stable code.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// IsAttestation reports whether the code is an E_ATTESTATION_* code.
func (e *Error) IsAttestation() bool { return strings.HasPrefix(e.Code, CodeAttPrefix) }

// UnavailableError wraps a transport or peer failure.
type UnavailableError struct{ Err error }

func (e *UnavailableError) Error() string { return "ledger unavailable: " + e.Err.Error() }
func (e *UnavailableError) Unwrap() error { return e.Err }

// AsError extracts a chaincode error if err is or wraps one.
func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

// IsUnavailable reports whether err is a transport-level failure.
func IsUnavailable(err error) bool {
	var u *UnavailableError
	return errors.As(err, &u)
}

var codePattern = regexp.MustCompile(`\bE_[A-Z][A-Z_]+\b`)

// ParseChaincodeError converts an error message containing a stable E_* code
// into *Error. It returns nil when no code is present.
func ParseChaincodeError(msg string) *Error {
	loc := codePattern.FindStringIndex(msg)
	if loc == nil {
		return nil
	}
	code := msg[loc[0]:loc[1]]
	rest := strings.TrimLeft(strings.TrimSpace(msg[loc[1]:]), ":- ")
	return &Error{Code: code, Message: rest}
}
