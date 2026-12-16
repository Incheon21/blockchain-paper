// Package registry implements the diploma registry's ledger records and contract.
package registry

// SchemaVersion identifies the diploma record format. Version 2 adds the
// record version and the attestation digest.
const SchemaVersion = 2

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
	SchemaVersion int    `json:"schemaVersion"`
	DiplomaID     string `json:"diplomaId"`
	IssuerMSP     string `json:"issuerMSP"`
	DocumentHash  string `json:"documentHash"`
	// Version is 1 for a new diploma and old.Version+1 for a replacement.
	Version int `json:"version"`
	// AttestationDigest is the hex SHA-256 of the exact attestation payload
	// bytes verified at issuance. It lets an auditor match a record to the
	// oracle's evidence without putting any of that evidence on the ledger.
	AttestationDigest string        `json:"attestationDigest"`
	Status            DiplomaStatus `json:"status"`
	IssuedAt          string        `json:"issuedAt"`
	UpdatedAt         string        `json:"updatedAt"`
	IssuedTxID        string        `json:"issuedTxId"`
	LastTxID          string        `json:"lastTxId"`
	Replaces          string        `json:"replaces,omitempty" metadata:",optional"`
	ReplacedBy        string        `json:"replacedBy,omitempty" metadata:",optional"`
	ReasonCode        ReasonCode    `json:"reasonCode,omitempty" metadata:",optional"`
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
	// Version is the record's version, zero when Found is false.
	Version int `json:"version,omitempty" metadata:",optional"`
}

// OracleKey is a public key the issuer's academic oracle signs attestations
// with. Keys live on the ledger so every endorser verifies against the same
// set. A key with RevokedAt set never verifies, including for attestations it
// signed before revocation.
type OracleKey struct {
	IssuerMSP    string `json:"issuerMSP"`
	KeyID        string `json:"keyId"`
	PublicKey    string `json:"publicKey"` // base64 of the 32-byte Ed25519 key
	RegisteredAt string `json:"registeredAt"`
	RevokedAt    string `json:"revokedAt,omitempty" metadata:",optional"`
}

// HistoryEntry is one committed modification of a diploma record. It carries no
// personal data because none is on the ledger.
type HistoryEntry struct {
	TxID      string `json:"txId"`
	Timestamp string `json:"timestamp"`
	Status    string `json:"status,omitempty" metadata:",optional"`
	Version   int    `json:"version,omitempty" metadata:",optional"`
	IsDelete  bool   `json:"isDelete"`
}

// AuditAnchor is an append-only commitment to the off-chain audit log: the
// head of its hash chain and the number of entries it covers.
type AuditAnchor struct {
	Seq        int    `json:"seq"`
	HeadHash   string `json:"headHash"`
	Count      int    `json:"count"`
	AnchoredAt string `json:"anchoredAt"`
	TxID       string `json:"txId"`
}
