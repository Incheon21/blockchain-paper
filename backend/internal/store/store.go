// package store ngurus penyimpanan: postgres buat beneran, memori buat tes sama FABRIC_MOCK.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/Incheon21/blockchain-paper/backend/internal/model"
)

var (
	ErrNotFound = errors.New("not found")
	// bentrok aturan unik (nomor ijazah dobel, operasi masih jalan)
	ErrConflict = errors.New("conflict")
	// hapus data ditolak soalnya masih ada penerbitan yang jalan
	ErrInFlight = errors.New("issuance in flight")
)

// status outbox
const (
	StateDraft     = "DRAFT"
	StateAttested  = "ATTESTED"
	StateSubmitted = "SUBMITTED"
	StateCommitted = "COMMITTED"
	StateFailed    = "FAILED"
)

// status ijazah off-chain
const (
	StatusPending    = "PENDING"
	StatusActive     = "ACTIVE"
	StatusRevoked    = "REVOKED"
	StatusSuperseded = "SUPERSEDED"
)

const (
	OpIssue   = "ISSUE"
	OpReplace = "REPLACE"
)

// index ijazah off-chain, digabung sama nama pemegang
type DiplomaRecord struct {
	DiplomaID         string
	IssuerMSP         string
	NIM               string // kosong abis data dihapus
	HolderName        string // kosong abis data dihapus
	CertificateNumber string
	Version           int
	Status            string
	// status outbox terakhir, diisi selama masih PENDING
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
	// ijazah yang diganti (REPLACE doang)
	Replaces     string
	DocumentHash string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// ijazah PENDING, pdf, data lulusan, sama outbox DRAFT dibikin dalam satu transaksi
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

// cuma hash token-nya
type ShareRecord struct {
	TokenHash []byte
	DiplomaID string
	CreatedBy string
	CreatedAt time.Time
	ExpiresAt time.Time
	RevokedAt *time.Time
}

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

type AnchorRecord struct {
	Seq      int64
	HeadHash []byte
	Count    int64
	TxID     string
	At       time.Time
}

// status penghapusan data
const (
	ErasureRequested   = "REQUESTED"
	ErasureChainPurged = "CHAIN_PURGED"
	ErasureCompleted   = "COMPLETED"
	ErasureFailed      = "FAILED"
)

// ga ada data pribadi
type ErasureRecord struct {
	ID        int64
	DiplomaID string
	State     string
	PurgeTxID string
}

type Store interface {
	Ping(ctx context.Context) error
	Close()

	// penerbitan
	CreateDraft(ctx context.Context, in DraftInput) error
	GetOutbox(ctx context.Context, diplomaID string) (*OutboxRow, error)
	MarkAttested(ctx context.Context, diplomaID string, attestation []byte) error
	MarkSubmitted(ctx context.Context, diplomaID string) error
	MarkCommitted(ctx context.Context, diplomaID, txID string, at time.Time) error
	MarkFailed(ctx context.Context, diplomaID, reason string) error
	ListInFlight(ctx context.Context, olderThan time.Time) ([]OutboxRow, error)
	GetClaims(ctx context.Context, diplomaID string) (model.Claims, error)

	// ijazah
	GetDiploma(ctx context.Context, diplomaID string) (*DiplomaRecord, error)
	ListByIssuer(ctx context.Context, issuerMSP string, limit, offset int) ([]DiplomaRecord, error)
	ListByNIM(ctx context.Context, nim string) ([]DiplomaRecord, error)
	GetPDF(ctx context.Context, diplomaID string) ([]byte, error)
	SetStatus(ctx context.Context, diplomaID, status string) error

	// link berbagi
	CreateShare(ctx context.Context, r ShareRecord) error
	GetShare(ctx context.Context, tokenHash []byte) (*ShareRecord, error)
	RevokeShare(ctx context.Context, tokenHash []byte, createdBy string, at time.Time) (bool, error)

	// rantai audit
	AppendAudit(ctx context.Context, actor, diplomaID, issuerMSP, verdict string, at time.Time) (AuditEntry, error)
	// entri dengan seq > afterSeq, urut naik
	ListAudit(ctx context.Context, afterSeq int64, limit int) ([]AuditEntry, error)
	ListAuditByDiploma(ctx context.Context, diplomaID string, limit int) ([]AuditEntry, error)
	// entri terakhir sama jumlahnya (nil, 0 kalo kosong)
	AuditHead(ctx context.Context) (*AuditEntry, int64, error)
	InsertAnchor(ctx context.Context, a AnchorRecord) error
	ListAnchors(ctx context.Context) ([]AnchorRecord, error)

	// penghapusan data
	CreateErasure(ctx context.Context, diplomaID, sub, role, reason string) (ErasureRecord, error)
	UpdateErasure(ctx context.Context, id int64, state, purgeTxID, lastErr string) error
	EraseHolder(ctx context.Context, diplomaID string) (int, error)
}
