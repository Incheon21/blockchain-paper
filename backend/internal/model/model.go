// Package model holds the plain types shared by the service, store and API
// layers.
package model

import (
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Claims are the personal fields printed on the diploma and checked by the
// oracle against SIAKAD. They are stored only in off-chain tables.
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
	// IDPattern matches ledger identifiers (diploma ids, MSP ids, key ids).
	IDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	// DigestPattern matches a lowercase hex SHA-256.
	DigestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)
	mspPattern    = regexp.MustCompile(`^[A-Za-z0-9]+MSP$`)
)

// ValidMSP reports whether s looks like an MSP ID (for example ITBMSP).
func ValidMSP(s string) bool { return mspPattern.MatchString(s) && len(s) <= 64 }

// Validate checks field syntax and trims whitespace in place.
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

// Verdicts (D5).
const (
	VerdictValid        = "VALID"
	VerdictInvalid      = "INVALID"
	VerdictRevoked      = "REVOKED"
	VerdictSuperseded   = "SUPERSEDED"
	VerdictNotFound     = "NOT_FOUND"
	VerdictInconclusive = "INCONCLUSIVE"
)

// Checks is the fact breakdown shown next to the verdict.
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

// VerifyResult is the VerifyResult schema of the OpenAPI contract.
type VerifyResult struct {
	Verdict    string `json:"verdict"`
	Checks     Checks `json:"checks"`
	Message    string `json:"message"`
	VerifiedAt string `json:"verifiedAt"`
	Network    string `json:"network"`
}

// DiplomaView is the DiplomaView schema.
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

// ShareView is the ShareView schema.
type ShareView struct {
	Result    VerifyResult `json:"result"`
	ExpiresAt string       `json:"expiresAt"`
	PdfURL    string       `json:"pdfUrl"`
}

// SanitizeDiplomaID turns a printed certificate number into a ledger-safe ID: every run of characters other than
// letters and digits becomes one "-" (so "ITB/2024/IJZ/000101" gives "ITB-2024-IJZ-000101"), trimmed, at most 120
// characters (room for a "-v<version>" suffix under the 128 limit). The result is "" when nothing usable is left.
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
