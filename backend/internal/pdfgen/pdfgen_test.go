package pdfgen

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"
	"time"
)

func spec() Spec {
	return Spec{
		IssuerMSP: "ITBMSP", DiplomaID: "0123456789abcdef0123456789abcdef", Version: 1,
		Claims:      Claims{Name: "Mahasiswa Uji Satu", NIM: "13521001", Program: "Teknik Informatika", GraduationDate: "2025-07-15", CertificateNumber: "ITB/IJZ/2025/000001"},
		FrontendURL: "http://localhost:5173/", IssuerLabel: "Institut Teknologi Bandung", IssuedAt: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
	}
}

func TestRenderHashesFinalBytesAndQRHasNoHash(t *testing.T) {
	pdf, digest, err := Render(spec())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(pdf, []byte("%PDF-")) {
		t.Fatal("not a PDF")
	}
	sum := sha256.Sum256(pdf)
	if digest != hex.EncodeToString(sum[:]) {
		t.Fatal("digest is not the SHA-256 of the final bytes")
	}
	// dokumen ga mungkin isi hash dirinya sendiri
	if bytes.Contains(pdf, []byte(digest)) {
		t.Fatal("the PDF must not embed its own hash")
	}
	if got := VerifyURL("http://localhost:5173/", "ITBMSP", "abc"); got != "http://localhost:5173/v/ITBMSP/abc" {
		t.Fatalf("verify url %q", got)
	}
	if !bytes.Contains(pdf, []byte("http://localhost:5173/v/ITBMSP/0123456789abcdef0123456789abcdef")) {
		t.Fatal("verification URL missing from the document text")
	}
	if !bytes.Contains(pdf, []byte("Mahasiswa Uji Satu")) {
		t.Fatal("name missing")
	}
}

func TestRenderIsDeterministicPerSpecAndSensitive(t *testing.T) {
	_, d1, _ := Render(spec())
	_, d2, _ := Render(spec())
	if d1 != d2 {
		t.Fatal("same spec must give the same bytes")
	}
	s := spec()
	s.Claims.Name = "Nama Lain"
	if _, d3, _ := Render(s); d3 == d1 {
		t.Fatal("changing the name must change the digest")
	}
	s = spec()
	s.DiplomaID = "ffffffffffffffffffffffffffffffff"
	if _, d4, _ := Render(s); d4 == d1 {
		t.Fatal("changing the id must change the digest")
	}
}

func TestRenderHandlesOddInput(t *testing.T) {
	s := spec()
	s.Claims.Name = "Ni\x00 Luh Özgür 中文 " + strings.Repeat("x", 150)
	if _, _, err := Render(s); err != nil {
		t.Fatal(err)
	}
	s.FrontendURL = ""
	if _, _, err := Render(s); err == nil {
		t.Fatal("missing frontend url must fail")
	}
}
