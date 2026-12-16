// Package claims normalizes, canonicalizes and compares the diploma claims the
// registrar submits against the institution's SIAKAD record.
//
// Canonical form (contracts/attestation-v2.md): Unicode NFC, surrounding
// whitespace trimmed, JSON object with keys in lexical order, UTF-8, no
// whitespace between tokens.
package claims

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Claims are the five fields of a diploma claim set.
type Claims struct {
	Name              string `json:"name"`
	NIM               string `json:"nim"`
	Program           string `json:"program"`
	GraduationDate    string `json:"graduationDate"`
	CertificateNumber string `json:"certificateNumber"`
}

// MaxFieldLen bounds every field in bytes.
const MaxFieldLen = 256

var nimPattern = regexp.MustCompile(`^[A-Za-z0-9]{1,32}$`)

// ErrInvalid is returned for claims that are structurally unacceptable.
var ErrInvalid = errors.New("invalid claims")

func normString(s string) string {
	return strings.TrimSpace(norm.NFC.String(s))
}

// Normalize returns c with every field NFC-normalized and trimmed.
func Normalize(c Claims) Claims {
	return Claims{
		Name:              normString(c.Name),
		NIM:               normString(c.NIM),
		Program:           normString(c.Program),
		GraduationDate:    normString(c.GraduationDate),
		CertificateNumber: normString(c.CertificateNumber),
	}
}

// Validate checks a (normalized) claim set: all fields present, valid UTF-8,
// bounded, free of control characters, the NIM 1-32 ASCII letters or digits,
// and graduationDate a real YYYY-MM-DD.
func Validate(c Claims) error {
	for _, f := range []string{c.Name, c.NIM, c.Program, c.GraduationDate, c.CertificateNumber} {
		if f == "" || len(f) > MaxFieldLen || !utf8.ValidString(f) {
			return ErrInvalid
		}
		for _, r := range f {
			if unicode.IsControl(r) {
				return ErrInvalid
			}
		}
	}
	// The NIM becomes a SIAKAD URL path segment and a store key input, so it is
	// restricted to a safe alphabet instead of being escaped case by case.
	if !nimPattern.MatchString(c.NIM) {
		return ErrInvalid
	}
	if _, err := time.Parse("2006-01-02", c.GraduationDate); err != nil {
		return ErrInvalid
	}
	return nil
}

// Canonical returns the canonical byte form of the claims. It normalizes
// first, so callers may pass raw input.
func Canonical(c Claims) []byte {
	n := Normalize(c)
	// Keys in lexical order, written explicitly so the order cannot depend on
	// struct layout.
	var b bytes.Buffer
	b.WriteByte('{')
	pairs := [][2]string{
		{"certificateNumber", n.CertificateNumber},
		{"graduationDate", n.GraduationDate},
		{"name", n.Name},
		{"nim", n.NIM},
		{"program", n.Program},
	}
	for i, p := range pairs {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := marshalNoEscape(p[0])
		v, _ := marshalNoEscape(p[1])
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func marshalNoEscape(s string) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

// HMACHex returns hex(HMAC-SHA256(key, msg)).
func HMACHex(key, msg []byte) string {
	m := hmac.New(sha256.New, key)
	m.Write(msg)
	return hex.EncodeToString(m.Sum(nil))
}

// Record is the subset of a SIAKAD record that claims are compared against.
// GraduationDate and CertificateNumber are empty when SIAKAD has none.
type Record struct {
	NIM, Name, Program, GraduationDate, CertificateNumber string
}

// Matches compares claims with a SIAKAD record after normalizing both. All
// fields are compared exactly, except the name, which is compared
// case-insensitively. It reports whether every field matched. It does not say
// which field differed, so callers cannot leak that to a client by accident.
//
// Pass the claims as submitted, not the output of Normalize: the name
// comparison has to see the original characters (see foldName).
func Matches(c Claims, r Record) bool {
	a := Normalize(c)
	b := Normalize(Claims{Name: r.Name, NIM: r.NIM, Program: r.Program,
		GraduationDate: r.GraduationDate, CertificateNumber: r.CertificateNumber})
	return a.NIM == b.NIM &&
		foldName(c.Name) == foldName(r.Name) &&
		a.Program == b.Program &&
		a.GraduationDate == b.GraduationDate &&
		a.CertificateNumber == b.CertificateNumber
}

// foldName is the name comparison key: NFC, trimmed, lower-cased. It is case
// insensitive and nothing more. strings.EqualFold would also equate the Kelvin
// sign (U+212A) with k and the long s (U+017F) with s, and NFC maps the Kelvin
// sign to a plain K, so characters that are not ASCII but would turn into an
// ASCII letter by case mapping or normalization are first replaced by a
// private-use stand-in that matches only the same character.
func foldName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80:
			b.WriteRune(r)
		case r == 0x212A, unicode.ToLower(r) < 0x80, unicode.ToUpper(r) < 0x80:
			b.WriteRune(0xF0000 + r) // supplementary private use area
		default:
			b.WriteRune(r)
		}
	}
	return strings.ToLower(normString(b.String()))
}
