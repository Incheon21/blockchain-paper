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
	// Version is the record's version (1, 2, ...); zero when not found.
	Version int `json:"version,omitempty"`
}

// Report presents the registry and academic findings side by side. There is no
// overall verdict field on purpose: how to weigh "revoked but graduated" or
// "active but evidence unavailable" is a decision for the relying party.
type Report struct {
	// IssuerMSP, DiplomaID and DocumentDigest repeat the request this report
	// answers, so a report can be checked against the file that was presented.
	IssuerMSP      string
	DiplomaID      string
	DocumentDigest string
	// Found, DocumentMatch, RegistryStatus, IssuerRegistered, IssuerEnabled and
	// ReplacedBy come from the ledger. RegistryStatus is the diploma's
	// lifecycle status, or "NOT_FOUND".
	Found            bool
	DocumentMatch    bool
	RegistryStatus   string
	IssuerRegistered bool
	IssuerEnabled    bool
	ReplacedBy       string
	// AcademicStatus is INCONCLUSIVE unless EvidenceStatus is VALID.
	AcademicStatus AcademicStatus
	EvidenceStatus EvidenceStatus
}

// Combine merges the ledger answer with the checked attestation for the request
// both were obtained for. It never upgrades or downgrades one finding using the
// other, with one exception: a VALID result whose payload does not match req is
// reported as BINDING_MISMATCH, which catches a caller pairing evidence from
// one request with a ledger answer or request for another.
//
// The ledger answer carries no diploma identifier, so the caller must make
// sure registry was fetched for the same issuer and diploma ID as req.
func Combine(req Request, registry RegistryResult, evidence Result) Report {
	if evidence.Status == Valid && (evidence.Payload == nil ||
		evidence.Payload.Purpose != req.Purpose || evidence.Payload.IssuerMSP != req.IssuerMSP || evidence.Payload.DiplomaID != req.DiplomaID ||
		evidence.Payload.DocumentDigest != req.DocumentDigest || evidence.Payload.Challenge != req.Challenge) {
		evidence = Result{Status: BindingMismatch}
	}
	r := Report{
		IssuerMSP: req.IssuerMSP, DiplomaID: req.DiplomaID, DocumentDigest: req.DocumentDigest,
		Found: registry.Found, DocumentMatch: registry.DocumentMatch,
		RegistryStatus: registry.Status, IssuerRegistered: registry.IssuerRegistered,
		IssuerEnabled: registry.IssuerEnabled, ReplacedBy: registry.ReplacedBy,
		AcademicStatus: Inconclusive, EvidenceStatus: evidence.Status,
	}
	if !registry.Found {
		r.RegistryStatus = "NOT_FOUND"
	}
	if evidence.Status == Valid {
		r.AcademicStatus = evidence.AcademicStatus
	}
	return r
}
