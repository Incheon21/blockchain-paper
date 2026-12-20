package attestation

// bentuknya sama kaya RegistryVerification di chaincode, sengaja ga import chaincode biar ga narik
// dependency fabric
type RegistryResult struct {
	Found            bool   `json:"found"`
	DocumentMatch    bool   `json:"documentMatch"`
	Status           string `json:"status,omitempty"`
	IssuerRegistered bool   `json:"issuerRegistered"`
	IssuerEnabled    bool   `json:"issuerEnabled"`
	ReplacedBy       string `json:"replacedBy,omitempty"`
	// 1, 2, dst. nol kalo ga ketemu
	Version int `json:"version,omitempty"`
}

// hasil registry sama akademik ditaro sebelahan. sengaja ga ada putusan gabungan, itu urusan yang
// make
type Report struct {
	// ngulang isi request biar laporannya bisa dicocokin sama file yang dikasih
	IssuerMSP      string
	DiplomaID      string
	DocumentDigest string
	// ini semua dari ledger. RegistryStatus isinya status ijazah atau "NOT_FOUND"
	Found            bool
	DocumentMatch    bool
	RegistryStatus   string
	IssuerRegistered bool
	IssuerEnabled    bool
	ReplacedBy       string
	// INCONCLUSIVE kecuali EvidenceStatus-nya VALID
	AcademicStatus AcademicStatus
	EvidenceStatus EvidenceStatus
}

// gabungin jawaban ledger sama atestasi buat request yang sama. dua hasilnya ga saling ngubah,
// kecuali payload yang ga cocok sama req jadi BINDING_MISMATCH.
//
// jawaban ledger ga bawa id ijazah, jadi pemanggil harus mastiin sendiri registry-nya buat req
// yang sama.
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
