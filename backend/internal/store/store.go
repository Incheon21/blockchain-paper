// Package store defines the persistence boundary of the backend. The
// PostgreSQL implementation follows backend/migrations; a memory
// implementation backs unit tests and FABRIC_MOCK development.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/model"
)

var (
	ErrNotFound = errors.New("not found")
	// ErrConflict means a uniqueness rule was violated (duplicate certificate
	// number, in-flight operation).
	ErrConflict = errors.New("conflict")
	// ErrInFlight is returned by erasure when an issuance is still running.
	ErrInFlight = errors.New("issuance in flight")
)

// Outbox states.
const (
	StateDraft     = "DRAFT"
	StateAttested  = "ATTESTED"
	StateSubmitted = "SUBMITTED"
	StateCommitted = "COMMITTED"
	StateFailed    = "FAILED"
)

// Diploma off-chain statuses.
const (
	StatusPending    = "PENDING"
	StatusActive     = "ACTIVE"
	StatusRevoked    = "REVOKED"
	StatusSuperseded = "SUPERSEDED"
)

// Operations.
const (
	OpIssue   = "ISSUE"
	OpReplace = "REPLACE"
)

// DiplomaRecord is the off-chain index row, joined with holder name.
type DiplomaRecord struct {
	DiplomaID         string
	IssuerMSP         string
	NIM               string // empty after erasure
	HolderName        string // empty after erasure
	CertificateNumber string
	Version           int
	Status            string
	// OutboxState is the latest outbox state, set while Status is PENDING.
	OutboxState  string
	DocumentHash string
	IssuedTxID   string
	IssuedAt     *time.Time
	Replaces     string
	ReplacedBy   string
	Backfill     bool
	Erased       bool
	CreatedAt    time.Time
}

// OutboxRow is the issuance state machine row.
type OutboxRow struct {
	ID          int64
	DiplomaID   string
	IssuerMSP   string
	Operation   string
	ReasonCode  string
	State       string
	Challenge   string
	Attestation []byte
	TxID        string
	LastError   string
	Attempts    int
	// Replaces is the predecessor diploma for REPLACE.
	Replaces     string
	DocumentHash string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// DraftInput creates the PENDING diploma, PDF blob, graduate row and DRAFT
// outbox row in one transaction.
type DraftInput struct {
	DiplomaID    string
	IssuerMSP    string
	Version      int
	Replaces     string
	Operation    string
	ReasonCode   string
	Claims       model.Claims
	DocumentHash string
	PDF          []byte
	Backfill     bool
	Challenge    string
}

// ShareRecord is a stored share token (hash only).
type ShareRecord struct {
	TokenHash []byte
	DiplomaID string
	CreatedBy string
	CreatedAt time.Time
	ExpiresAt time.Time
	RevokedAt *time.Time
}

// AuditEntry is one verification log row.
type AuditEntry struct {
	Seq       int64
	PrevHash  []byte
	Hash      []byte
	Actor     string
	DiplomaID string
	IssuerMSP string
	Verdict   string
	At        time.Time
}

// AnchorRecord is a stored on-chain anchor.
type AnchorRecord struct {
	Seq      int64
	HeadHash []byte
	Count    int64
	TxID     string
	At       time.Time
}

// Erasure states.
const (
	ErasureRequested   = "REQUESTED"
	ErasureChainPurged = "CHAIN_PURGED"
	ErasureCompleted   = "COMPLETED"
	ErasureFailed      = "FAILED"
)

// ErasureRecord is an erasure_requests row (no personal data).
type ErasureRecord struct {
	ID        int64
	DiplomaID string
	State     string
	PurgeTxID string
}

// Store is the persistence interface.
type Store interface {
	Ping(ctx context.Context) error
	Close()

	// Issuance
	CreateDraft(ctx context.Context, in DraftInput) error
	GetOutbox(ctx context.Context, diplomaID string) (*OutboxRow, error)
	MarkAttested(ctx context.Context, diplomaID string, attestation []byte) error
	MarkSubmitted(ctx context.Context, diplomaID string) error
	MarkCommitted(ctx context.Context, diplomaID, txID string, at time.Time) error
	MarkFailed(ctx context.Context, diplomaID, reason string) error
	ListInFlight(ctx context.Context, olderThan time.Time) ([]OutboxRow, error)
	GetClaims(ctx context.Context, diplomaID string) (model.Claims, error)

	// Diplomas
	GetDiploma(ctx context.Context, diplomaID string) (*DiplomaRecord, error)
	ListByIssuer(ctx context.Context, issuerMSP string, limit, offset int) ([]DiplomaRecord, error)
	ListByNIM(ctx context.Context, nim string) ([]DiplomaRecord, error)
	GetPDF(ctx context.Context, diplomaID string) ([]byte, error)
	SetStatus(ctx context.Context, diplomaID, status string) error

	// Share tokens
	CreateShare(ctx context.Context, r ShareRecord) error
	GetShare(ctx context.Context, tokenHash []byte) (*ShareRecord, error)
	RevokeShare(ctx context.Context, tokenHash []byte, createdBy string, at time.Time) (bool, error)

	// Audit chain
	AppendAudit(ctx context.Context, actor, diplomaID, issuerMSP, verdict string, at time.Time) (AuditEntry, error)
	// ListAudit returns entries with seq > afterSeq in ascending order.
	ListAudit(ctx context.Context, afterSeq int64, limit int) ([]AuditEntry, error)
	ListAuditByDiploma(ctx context.Context, diplomaID string, limit int) ([]AuditEntry, error)
	// AuditHead returns the last entry and the number of entries (nil, 0 when empty).
	AuditHead(ctx context.Context) (*AuditEntry, int64, error)
	InsertAnchor(ctx context.Context, a AnchorRecord) error
	ListAnchors(ctx context.Context) ([]AnchorRecord, error)

	// Erasure
	CreateErasure(ctx context.Context, diplomaID, sub, role, reason string) (ErasureRecord, error)
	UpdateErasure(ctx context.Context, id int64, state, purgeTxID, lastErr string) error
	EraseHolder(ctx context.Context, diplomaID string) (int, error)
}
