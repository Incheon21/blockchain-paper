package claims

import (
	"strings"
	"testing"
)

var base = Claims{Name: "Budi Santoso", NIM: "13520001", Program: "Teknik Informatika",
	GraduationDate: "2024-07-20", CertificateNumber: "ITB/2024/IJZ/000101"}

func rec(c Claims) Record {
	return Record{NIM: c.NIM, Name: c.Name, Program: c.Program, GraduationDate: c.GraduationDate, CertificateNumber: c.CertificateNumber}
}

func TestMatches(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Claims)
		want   bool
	}{
		{"identical", func(*Claims) {}, true},
		{"name upper case", func(c *Claims) { c.Name = "BUDI SANTOSO" }, true},
		{"name lower case", func(c *Claims) { c.Name = "budi santoso" }, true},
		{"surrounding whitespace in every field", func(c *Claims) {
			c.Name, c.NIM, c.Program = "  Budi Santoso\t", " 13520001\n", " Teknik Informatika "
			c.GraduationDate, c.CertificateNumber = " 2024-07-20 ", "  ITB/2024/IJZ/000101 "
		}, true},
		{"different name spelling", func(c *Claims) { c.Name = "Budi Santosa" }, false},
		{"extra inner whitespace is not collapsed", func(c *Claims) { c.Name = "Budi  Santoso" }, false},
		{"program is case sensitive", func(c *Claims) { c.Program = "teknik informatika" }, false},
		{"different program", func(c *Claims) { c.Program = "Teknik Elektro" }, false},
		{"different date", func(c *Claims) { c.GraduationDate = "2024-07-21" }, false},
		{"different certificate", func(c *Claims) { c.CertificateNumber = "ITB/2024/IJZ/000102" }, false},
		{"certificate is case sensitive", func(c *Claims) { c.CertificateNumber = "itb/2024/ijz/000101" }, false},
		{"different nim", func(c *Claims) { c.NIM = "13520002" }, false},
		{"empty name", func(c *Claims) { c.Name = "" }, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.mutate(&c)
			if got := Matches(c, rec(base)); got != tc.want {
				t.Fatalf("Matches=%v want %v", got, tc.want)
			}
		})
	}
}

func TestMatchesUnicodeNFC(t *testing.T) {
	composed := "José Álvarez"     // NFC
	decomposed := "José Álvarez" // NFD
	a, b := base, base
	a.Name, b.Name = composed, decomposed
	if !Matches(b, rec(a)) || !Matches(a, rec(b)) {
		t.Fatal("NFC and NFD forms of the same name must match")
	}
	// Case folding still applies after normalization.
	b.Name = strings.ToLower(decomposed)
	if !Matches(b, rec(a)) {
		t.Fatal("case-insensitive name match failed on non-ASCII")
	}
	// Different letters never match.
	b.Name = "Jose Alvarez"
	if Matches(b, rec(a)) {
		t.Fatal("accent-stripped name must not match")
	}
}

func TestMatchesRecordWithoutGraduationData(t *testing.T) {
	r := rec(base)
	r.GraduationDate, r.CertificateNumber = "", ""
	if Matches(base, r) {
		t.Fatal("claims with graduation data must not match a record without it")
	}
}

func TestCanonical(t *testing.T) {
	got := string(Canonical(base))
	want := `{"certificateNumber":"ITB/2024/IJZ/000101","graduationDate":"2024-07-20","name":"Budi Santoso","nim":"13520001","program":"Teknik Informatika"}`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	// Normalization happens inside Canonical.
	c := base
	c.Name = "  Budi Santoso "
	if string(Canonical(c)) != want {
		t.Fatal("canonical form must trim")
	}
	c.Name = "José"
	d := base
	d.Name = "José"
	if string(Canonical(c)) != string(Canonical(d)) {
		t.Fatal("canonical form must be NFC")
	}
	// No HTML escaping, quotes escaped.
	c = base
	c.Program = `A & B <"x">`
	if !strings.Contains(string(Canonical(c)), `"program":"A & B <\"x\">"`) {
		t.Fatalf("unexpected escaping: %s", Canonical(c))
	}
}

func TestHMACHexDeterministicAndKeyed(t *testing.T) {
	a := HMACHex([]byte("key-one-key-one-1"), []byte("13520001"))
	if len(a) != 64 || a != HMACHex([]byte("key-one-key-one-1"), []byte("13520001")) {
		t.Fatal("not deterministic hex")
	}
	if a == HMACHex([]byte("key-two-key-two-2"), []byte("13520001")) {
		t.Fatal("key ignored")
	}
	if strings.Contains(a, "13520001") {
		t.Fatal("leaks input")
	}
}

func TestValidate(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Claims)
		ok     bool
	}{
		{"ok", func(*Claims) {}, true},
		{"empty name", func(c *Claims) { c.Name = "" }, false},
		{"empty cert", func(c *Claims) { c.CertificateNumber = "" }, false},
		{"bad date", func(c *Claims) { c.GraduationDate = "20/07/2024" }, false},
		{"impossible date", func(c *Claims) { c.GraduationDate = "2024-02-31" }, false},
		{"control char", func(c *Claims) { c.Program = "a\x00b" }, false},
		{"newline inside", func(c *Claims) { c.Name = "a\nb" }, false},
		{"too long", func(c *Claims) { c.Name = strings.Repeat("a", MaxFieldLen+1) }, false},
		{"invalid utf8", func(c *Claims) { c.Name = "a\xffb" }, false},
		{"alphanumeric nim", func(c *Claims) { c.NIM = "Ab1" }, true},
		{"32 char nim", func(c *Claims) { c.NIM = strings.Repeat("1", 32) }, true},
		{"33 char nim", func(c *Claims) { c.NIM = strings.Repeat("1", 33) }, false},
		{"nim dotdot", func(c *Claims) { c.NIM = ".." }, false},
		{"nim dot", func(c *Claims) { c.NIM = "." }, false},
		{"nim with slash", func(c *Claims) { c.NIM = "a/b" }, false},
		{"nim with query", func(c *Claims) { c.NIM = "1?x=2" }, false},
		{"nim with percent", func(c *Claims) { c.NIM = "%2e%2e" }, false},
		{"nim with hyphen", func(c *Claims) { c.NIM = "135-20001" }, false},
		{"nim with inner space", func(c *Claims) { c.NIM = "135 20001" }, false},
		{"non-ascii digit nim", func(c *Claims) { c.NIM = "１３５２" }, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c := base
			tc.mutate(&c)
			if err := Validate(Normalize(c)); (err == nil) != tc.ok {
				t.Fatalf("err=%v want ok=%v", err, tc.ok)
			}
		})
	}
}

// The name comparison is case-insensitive only: characters that merely fold or
// normalize to an ASCII letter must not match it, in either direction.
func TestMatchesNameIsCaseInsensitiveOnly(t *testing.T) {
	for _, tc := range []struct{ name, lookalike, ascii string }{
		{"Kelvin sign vs k", "Ken\u212Aeth", "Kenketh"},
		{"Kelvin sign vs K", "\u212Aenneth", "Kenneth"},
		{"long s vs s", "Sa\u017Fmito", "Sasmito"},
		{"long s vs S", "\u017Fiti", "Siti"},
		{"dotted capital I vs i", "\u0130wan", "iwan"},
		{"dotless i vs I", "\u0131wan", "Iwan"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, b := base, base
			a.Name, b.Name = tc.lookalike, tc.ascii
			if Matches(a, rec(b)) {
				t.Fatalf("claim %q matched record %q", a.Name, b.Name)
			}
			if Matches(b, rec(a)) {
				t.Fatalf("claim %q matched record %q", b.Name, a.Name)
			}
			// The same lookalike on both sides still matches itself.
			if !Matches(a, rec(a)) {
				t.Fatal("a name must match itself")
			}
		})
	}
	// Plain case differences still match, including a non-ASCII letter.
	a, b := base, base
	a.Name, b.Name = "BUDI \u00c9MILE", "budi \u00e9mile"
	if !Matches(a, rec(b)) || !Matches(b, rec(a)) {
		t.Fatal("case-insensitive match failed")
	}
}
