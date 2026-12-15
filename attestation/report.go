package attestation

// RegistryResult mirrors the chaincode's RegistryVerification JSON so a backend
// can decode the ledger answer directly. This module does not import the
// chaincode, which keeps it free of Fabric dependencies.
type RegistryResult struct {
	Found            bool   `json:"found"`
	DocumentMatch    bool   `json:"documentMatch"`
	Status           string `json:"status,omitempty"`
	IssuerRegistered bool   `json:"issuerRegistered"`
	IssuerEnabled    bool   `json:"issuerEnabled"`
	ReplacedBy       string `json:"replacedBy,omitempty"`
}

// Report presents the registry and academic findings side by side. There is no
// overall verdict field on purpose: how to weigh "revoked but graduated" or
// "active but evidence unavailable" is a decision for the relying party.
type Report struct {
	// Found, DocumentMatch, RegistryStatus, IssuerEnabled and ReplacedBy come
	// from the ledger. RegistryStatus is the diploma's lifecycle status, or
	// "NOT_FOUND".
	Found          bool
	DocumentMatch  bool
	RegistryStatus string
	IssuerEnabled  bool
	ReplacedBy     string
	// AcademicStatus is INCONCLUSIVE unless EvidenceStatus is VALID.
	AcademicStatus AcademicStatus
	EvidenceStatus EvidenceStatus
}

// Combine merges the ledger answer with the checked attestation. It never
// upgrades or downgrades one finding using the other.
func Combine(registry RegistryResult, evidence Result) Report {
	r := Report{
		Found: registry.Found, DocumentMatch: registry.DocumentMatch,
		RegistryStatus: registry.Status, IssuerEnabled: registry.IssuerEnabled,
		ReplacedBy: registry.ReplacedBy, AcademicStatus: Inconclusive,
		EvidenceStatus: evidence.Status,
	}
	if !registry.Found {
		r.RegistryStatus = "NOT_FOUND"
	}
	if evidence.Status == Valid {
		r.AcademicStatus = evidence.AcademicStatus
	}
	return r
}
