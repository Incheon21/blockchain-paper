// Package registry implements the diploma registry's ledger records and contract.
package registry

// SchemaVersion identifies the initial diploma record format.
const SchemaVersion = 1

// DiplomaStatus represents the current lifecycle state of an issued diploma.
type DiplomaStatus string

const (
	StatusActive     DiplomaStatus = "ACTIVE"
	StatusRevoked    DiplomaStatus = "REVOKED"
	StatusSuperseded DiplomaStatus = "SUPERSEDED"
)

// ReasonCode records a non-personal lifecycle reason. Detailed explanations
// belong in restricted off-chain storage.
type ReasonCode string

const (
	ReasonAdminError       ReasonCode = "ADMIN_ERROR"
	ReasonFraudConfirmed   ReasonCode = "FRAUD_CONFIRMED"
	ReasonDocumentReissued ReasonCode = "DOCUMENT_REISSUED"
)

// Issuer tracks whether an organization may issue new diplomas.
// Timestamp strings will use UTC RFC3339 formatting.
type Issuer struct {
	MSPID        string `json:"mspId"`
	Enabled      bool   `json:"enabled"`
	RegisteredAt string `json:"registeredAt"`
	UpdatedAt    string `json:"updatedAt"`
}

// Diploma stores document integrity and lifecycle metadata, without student
// details or document storage locations. Replacement IDs refer to records
// belonging to the same issuer.
type Diploma struct {
	SchemaVersion int           `json:"schemaVersion"`
	DiplomaID     string        `json:"diplomaId"`
	IssuerMSP     string        `json:"issuerMSP"`
	DocumentHash  string        `json:"documentHash"`
	Status        DiplomaStatus `json:"status"`
	IssuedAt      string        `json:"issuedAt"`
	UpdatedAt     string        `json:"updatedAt"`
	IssuedTxID    string        `json:"issuedTxId"`
	LastTxID      string        `json:"lastTxId"`
	Replaces      string        `json:"replaces,omitempty" metadata:",optional"`
	ReplacedBy    string        `json:"replacedBy,omitempty" metadata:",optional"`
	ReasonCode    ReasonCode    `json:"reasonCode,omitempty" metadata:",optional"`
}

// RegistryVerification reports what the ledger knows about a presented file.
// Each field is a separate fact, and there is deliberately no combined "valid"
// flag. The registry cannot say whether the person graduated; that evidence
// comes from a signed academic attestation checked outside the chaincode.
type RegistryVerification struct {
	// Found is false when the issuer has no record with this ID.
	Found bool `json:"found"`
	// DocumentMatch is true when the candidate digest equals the recorded one.
	// It is false whenever Found is false.
	DocumentMatch bool `json:"documentMatch"`
	// Status is the record's lifecycle state, empty when Found is false.
	Status DiplomaStatus `json:"status,omitempty" metadata:",optional"`
	// IssuerRegistered and IssuerEnabled describe the issuer's current authority
	// to issue new diplomas. A disabled issuer's older records keep their own
	// status; this is reported next to it, not folded into it.
	IssuerRegistered bool `json:"issuerRegistered"`
	IssuerEnabled    bool `json:"issuerEnabled"`
	// ReplacedBy names the successor record when Status is SUPERSEDED.
	ReplacedBy string `json:"replacedBy,omitempty" metadata:",optional"`
}
