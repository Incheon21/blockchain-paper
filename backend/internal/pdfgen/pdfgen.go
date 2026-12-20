// package pdfgen bikin pdf ijazah plus qr. qr cuma isi link verifikasi, hash ga mungkin ditaro di
// situ soalnya hash dihitung dari pdf yang udah ada qr-nya.
package pdfgen

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Incheon21/blockchain-paper/backend/internal/model"
	"github.com/go-pdf/fpdf"
	"github.com/skip2/go-qrcode"
)

type Claims = model.Claims

type Spec struct {
	IssuerMSP   string
	DiplomaID   string
	Version     int
	Claims      Claims
	FrontendURL string
	IssuerLabel string
	IssuedAt    time.Time
}

// isi qr
func VerifyURL(frontendURL, issuerMSP, diplomaID string) string {
	return strings.TrimRight(frontendURL, "/") + "/v/" + issuerMSP + "/" + diplomaID
}

// balikin pdf final sama sha-256-nya
func Render(s Spec) ([]byte, string, error) {
	if s.IssuerMSP == "" || s.DiplomaID == "" || s.FrontendURL == "" {
		return nil, "", errors.New("pdfgen: issuer, diploma id and frontend url are required")
	}
	qrPNG, err := qrcode.Encode(VerifyURL(s.FrontendURL, s.IssuerMSP, s.DiplomaID), qrcode.Medium, 320)
	if err != nil {
		return nil, "", fmt.Errorf("pdfgen: qr: %w", err)
	}
	pdf := fpdf.New("L", "mm", "A4", "")
	pdf.SetCompression(false)
	pdf.SetCatalogSort(true)
	issued := s.IssuedAt
	if issued.IsZero() {
		issued = time.Now()
	}
	pdf.SetCreationDate(issued.UTC())
	pdf.SetModificationDate(issued.UTC())
	pdf.SetTitle("Ijazah / Diploma "+s.DiplomaID, false)
	pdf.SetAuthor(s.IssuerLabel, false)
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	txt := func(v string) string { return tr(sanitize(v)) }

	pdf.AddPage()
	pdf.SetDrawColor(30, 60, 120)
	pdf.SetLineWidth(1.2)
	pdf.Rect(8, 8, 281, 194, "D")
	pdf.SetLineWidth(0.3)
	pdf.Rect(11, 11, 275, 188, "D")

	pdf.SetFont("Times", "B", 34)
	pdf.SetXY(0, 28)
	pdf.CellFormat(297, 14, "IJAZAH / DIPLOMA", "", 1, "C", false, 0, "")
	pdf.SetFont("Times", "", 14)
	pdf.CellFormat(297, 8, txt(s.IssuerLabel), "", 1, "C", false, 0, "")
	pdf.Ln(8)
	pdf.SetFont("Times", "I", 13)
	pdf.CellFormat(297, 8, "Dengan ini menyatakan bahwa / This certifies that", "", 1, "C", false, 0, "")
	pdf.SetFont("Times", "B", 26)
	pdf.CellFormat(297, 16, txt(s.Claims.Name), "", 1, "C", false, 0, "")
	pdf.SetFont("Times", "", 14)
	pdf.CellFormat(297, 8, "NIM: "+txt(s.Claims.NIM), "", 1, "C", false, 0, "")
	pdf.Ln(4)
	pdf.SetFont("Times", "I", 13)
	pdf.CellFormat(297, 8, "telah menyelesaikan program studi / has completed the program", "", 1, "C", false, 0, "")
	pdf.SetFont("Times", "B", 18)
	pdf.CellFormat(297, 12, txt(s.Claims.Program), "", 1, "C", false, 0, "")
	pdf.SetFont("Times", "", 14)
	pdf.CellFormat(297, 8, "Tanggal lulus / Graduation date: "+txt(s.Claims.GraduationDate), "", 1, "C", false, 0, "")
	pdf.CellFormat(297, 8, "Nomor ijazah / Certificate no.: "+txt(s.Claims.CertificateNumber), "", 1, "C", false, 0, "")

	pdf.RegisterImageOptionsReader("qr", fpdf.ImageOptions{ImageType: "PNG"}, bytes.NewReader(qrPNG))
	pdf.ImageOptions("qr", 24, 140, 42, 42, false, fpdf.ImageOptions{ImageType: "PNG"}, 0, "")
	pdf.SetFont("Courier", "", 8)
	pdf.SetXY(70, 150)
	pdf.MultiCell(150, 4.5, "Pindai QR untuk memeriksa keaslian / Scan the QR code to check authenticity:\n"+
		VerifyURL(s.FrontendURL, s.IssuerMSP, s.DiplomaID)+"\nID: "+s.DiplomaID+fmt.Sprintf("  (v%d)", max(s.Version, 1)), "", "L", false)

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, "", fmt.Errorf("pdfgen: output: %w", err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), hex.EncodeToString(sum[:]), nil
}

// buang karakter kontrol sama utf-8 rusak. font bawaan pdf cuma bisa latin-1, sisanya jadi '?'
func sanitize(v string) string {
	if !utf8.ValidString(v) {
		v = strings.ToValidUTF8(v, "?")
	}
	return strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return ' '
		}
		return r
	}, v)
}
