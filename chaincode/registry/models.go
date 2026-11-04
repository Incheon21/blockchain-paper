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
