// package fabric isinya interface ke ledger plus dua implementasi: client fabric gateway asli sama
// ledger palsu di memori.
package fabric

import (
	"context"
	"errors"
	"regexp"
	"strings"
)

// atribut "role" dari fabric ca
type Role string

const (
	RoleRegistrar       Role = "registrar"
	RoleIssuerAdmin     Role = "issuerAdmin"
	RoleGovernanceAdmin Role = "governanceAdmin"
	RoleReader          Role = "reader"
)

const RegulatorMSP = "RegulatorMSP"

// identitas fabric yang dipake, ditentuin dari role sama msp user, bukan dari isi request
type Identity struct {
	Role Role
	MSP  string
}

// sama kaya record di chaincode, ga ada data pribadi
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

// jawaban VerifyDiploma
type Registry struct {
	Found            bool   `json:"found"`
	DocumentMatch    bool   `json:"documentMatch"`
	Status           string `json:"status,omitempty"`
	IssuerRegistered bool   `json:"issuerRegistered"`
	IssuerEnabled    bool   `json:"issuerEnabled"`
	ReplacedBy       string `json:"replacedBy,omitempty"`
	Version          int    `json:"version,omitempty"`
}

type Issuer struct {
	MSPID        string `json:"mspId"`
	Enabled      bool   `json:"enabled"`
	RegisteredAt string `json:"registeredAt"`
	UpdatedAt    string `json:"updatedAt"`
}

type OracleKey struct {
	IssuerMSP    string `json:"issuerMSP"`
	KeyID        string `json:"keyId"`
	PublicKey    string `json:"publicKey"`
	RegisteredAt string `json:"registeredAt"`
	RevokedAt    string `json:"revokedAt,omitempty"`
}

type HistoryEntry struct {
	TxID      string `json:"txId"`
	Timestamp string `json:"timestamp"`
	Status    string `json:"status"`
	Version   int    `json:"version"`
	IsDelete  bool   `json:"isDelete"`
}

type Anchor struct {
	Seq      int    `json:"seq"`
	HeadHash string `json:"headHash"`
	Count    int64  `json:"count"`
}

// dibalikin abis commit VALID
type TxResult struct {
	TxID string
}

// semua submit nunggu commit. penolakan chaincode jadi *Error, sisanya (jaringan, timeout) jadi
// *UnavailableError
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
	// hapus data pemegang di private data. issuerMSP nentuin identitas kalo yang manggil issuerAdmin
	PurgeHolder(ctx context.Context, id Identity, diplomaID string) (TxResult, error)

	Network() string
	Close() error
}

// kode error dari chaincode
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

type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func (e *Error) IsAttestation() bool { return strings.HasPrefix(e.Code, CodeAttPrefix) }

type UnavailableError struct{ Err error }

func (e *UnavailableError) Error() string { return "ledger unavailable: " + e.Err.Error() }
func (e *UnavailableError) Unwrap() error { return e.Err }

func AsError(err error) (*Error, bool) {
	var e *Error
	if errors.As(err, &e) {
		return e, true
	}
	return nil, false
}

func IsUnavailable(err error) bool {
	var u *UnavailableError
	return errors.As(err, &u)
}

var codePattern = regexp.MustCompile(`\bE_[A-Z][A-Z_]+\b`)

// nil kalo pesannya ga ada kode E_*
func ParseChaincodeError(msg string) *Error {
	loc := codePattern.FindStringIndex(msg)
	if loc == nil {
		return nil
	}
	code := msg[loc[0]:loc[1]]
	rest := strings.TrimLeft(strings.TrimSpace(msg[loc[1]:]), ":- ")
	return &Error{Code: code, Message: rest}
}
