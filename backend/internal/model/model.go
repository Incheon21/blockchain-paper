// package model isinya tipe data yang dipake bareng sama service, store, dan api.
package model

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// data pribadi yang dicetak di ijazah dan dicek oracle ke siakad, cuma disimpen off-chain
type Claims struct {
	Name              string `json:"name"`
	NIM               string `json:"nim"`
	Program           string `json:"program"`
	GraduationDate    string `json:"graduationDate"`
	CertificateNumber string `json:"certificateNumber"`
}

var (
	nimPattern  = regexp.MustCompile(`^[0-9A-Za-z]{1,32}$`)
	certPattern = regexp.MustCompile(`^[0-9A-Za-z./_ -]{1,64}$`)
	// format id di ledger (ijazah, msp, kunci)
	IDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	// sha-256 hex huruf kecil
	DigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	mspPattern    = regexp.MustCompile(`^[A-Za-z0-9]+MSP$`)
)

func ValidMSP(s string) bool { return mspPattern.MatchString(s) && len(s) <= 64 }

// sekalian trim spasi
func (c *Claims) Validate() string {
	c.Name = strings.TrimSpace(c.Name)
	c.NIM = strings.TrimSpace(c.NIM)
	c.Program = strings.TrimSpace(c.Program)
	c.GraduationDate = strings.TrimSpace(c.GraduationDate)
	c.CertificateNumber = strings.TrimSpace(c.CertificateNumber)
	switch {
	case c.Name == "" || utf8.RuneCountInString(c.Name) > 200:
		return "name must be 1-200 characters"
	case !utf8.ValidString(c.Name) || !utf8.ValidString(c.Program):
		return "fields must be valid UTF-8"
	case !nimPattern.MatchString(c.NIM):
		return "nim must be 3-32 characters of letters, digits, '.', '_' or '-'"
	case c.Program == "" || utf8.RuneCountInString(c.Program) > 200:
		return "program must be 1-200 characters"
	case !certPattern.MatchString(c.CertificateNumber):
		return "certificateNumber must be 1-64 characters of letters, digits, '.', '/', '_', '-' or space"
	}
	if _, err := time.Parse("2006-01-02", c.GraduationDate); err != nil {
		return "graduationDate must be a date (YYYY-MM-DD)"
	}
	return ""
}

const (
	VerdictValid        = "VALID"
	VerdictInvalid      = "INVALID"
	VerdictRevoked      = "REVOKED"
	VerdictSuperseded   = "SUPERSEDED"
	VerdictNotFound     = "NOT_FOUND"
	VerdictInconclusive = "INCONCLUSIVE"
)

// rincian pengecekan yang tampil di samping putusan
type Checks struct {
	Found            bool    `json:"found"`
	DocumentMatch    bool    `json:"documentMatch"`
	RegistryStatus   *string `json:"registryStatus"`
	IssuerRegistered bool    `json:"issuerRegistered"`
	IssuerEnabled    bool    `json:"issuerEnabled"`
	AcademicEvidence string  `json:"academicEvidence"`
	AcademicStatus   string  `json:"academicStatus"`
	ReplacedBy       *string `json:"replacedBy"`
	Version          *int    `json:"version"`
}

type VerifyResult struct {
	Verdict    string `json:"verdict"`
	Checks     Checks `json:"checks"`
	Message    string `json:"message"`
	VerifiedAt string `json:"verifiedAt"`
	Network    string `json:"network"`
}

type DiplomaView struct {
	DiplomaID         string `json:"diplomaId"`
	IssuerMSP         string `json:"issuerMSP"`
	Version           int    `json:"version"`
	Status            string `json:"status"`
	DocumentHash      string `json:"documentHash"`
	IssuedAt          string `json:"issuedAt"`
	HolderName        string `json:"holderName,omitempty"`
	CertificateNumber string `json:"certificateNumber"`
}

type ShareView struct {
	Result    VerifyResult `json:"result"`
	ExpiresAt string       `json:"expiresAt"`
	PdfURL    string       `json:"pdfUrl"`
}

// ubah nomor ijazah jadi id yang aman buat ledger, "ITB/2024/IJZ/000101" jadi "ITB-2024-IJZ-000101".
// maksimal 120 karakter biar masih muat akhiran "-v<versi>"
func SanitizeDiplomaID(certificateNumber string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.TrimSpace(certificateNumber) {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	s := strings.TrimRight(b.String(), "-")
	if len(s) > 120 {
		s = strings.TrimRight(s[:120], "-")
	}
	return s
}
