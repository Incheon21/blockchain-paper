// package registry isinya model data sama contract registry ijazah.
package registry

// versi 2 nambah field version sama attestationDigest
const SchemaVersion = 2

type DiplomaStatus string

const (
	StatusActive     DiplomaStatus = "ACTIVE"
	StatusRevoked    DiplomaStatus = "REVOKED"
	StatusSuperseded DiplomaStatus = "SUPERSEDED"
)

// alasan cabut/ganti, detailnya off-chain
type ReasonCode string

const (
	ReasonAdminError       ReasonCode = "ADMIN_ERROR"
	ReasonFraudConfirmed   ReasonCode = "FRAUD_CONFIRMED"
	ReasonDocumentReissued ReasonCode = "DOCUMENT_REISSUED"
)

// timestamp-nya RFC3339 utc
type Issuer struct {
	MSPID        string `json:"mspId"`
	Enabled      bool   `json:"enabled"`
	RegisteredAt string `json:"registeredAt"`
	UpdatedAt    string `json:"updatedAt"`
}

// ga ada data mahasiswa atau lokasi file. id pengganti selalu di penerbit yang sama
type Diploma struct {
	SchemaVersion int    `json:"schemaVersion"`
	DiplomaID     string `json:"diplomaId"`
	IssuerMSP     string `json:"issuerMSP"`
	DocumentHash  string `json:"documentHash"`
	// 1 buat ijazah baru, pengganti = versi lama + 1
	Version int `json:"version"`
	// sha-256 payload atestasi pas terbit, biar auditor bisa nyocokin tanpa naro buktinya di ledger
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

// yang ledger tau soal file yang dicek. sengaja ga ada field "valid" soalnya ledger ga tau orangnya
// lulus atau engga
type RegistryVerification struct {
	Found bool `json:"found"`
	// selalu false kalo Found false
	DocumentMatch bool `json:"documentMatch"`
	// kosong kalo Found false
	Status DiplomaStatus `json:"status,omitempty" metadata:",optional"`
	// kondisi penerbitnya sekarang, ga ngaruh ke status ijazah lama
	IssuerRegistered bool `json:"issuerRegistered"`
	IssuerEnabled    bool `json:"issuerEnabled"`
	// id pengganti kalo SUPERSEDED
	ReplacedBy string `json:"replacedBy,omitempty" metadata:",optional"`
	// nol kalo Found false
	Version int `json:"version,omitempty" metadata:",optional"`
}

// kunci publik oracle ditaro di ledger biar semua endorser ngecek pake kunci yang sama. kalo
// RevokedAt diisi, kuncinya ga berlaku lagi termasuk buat atestasi lama
type OracleKey struct {
	IssuerMSP    string `json:"issuerMSP"`
	KeyID        string `json:"keyId"`
	PublicKey    string `json:"publicKey"` // base64 dari kunci Ed25519 32 byte
	RegisteredAt string `json:"registeredAt"`
	RevokedAt    string `json:"revokedAt,omitempty" metadata:",optional"`
}

type HistoryEntry struct {
	TxID      string `json:"txId"`
	Timestamp string `json:"timestamp"`
	Status    string `json:"status,omitempty" metadata:",optional"`
	Version   int    `json:"version,omitempty" metadata:",optional"`
	IsDelete  bool   `json:"isDelete"`
}

// hash terakhir sama jumlah entri log audit off-chain
type AuditAnchor struct {
	Seq        int    `json:"seq"`
	HeadHash   string `json:"headHash"`
	Count      int    `json:"count"`
	AnchoredAt string `json:"anchoredAt"`
	TxID       string `json:"txId"`
}
