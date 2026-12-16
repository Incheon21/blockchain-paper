package store

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var key = []byte("0123456789abcdef-key")

func TestPutGetPersist(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "d.json")
	s, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	b := Binding{IssuerMSP: "ITBMSP", NIM: "13520001", HolderRef: strings.Repeat("a", 64)}
	if err := s.Put("d1", b); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("d1", b); err != nil { // idempotent
		t.Fatalf("idempotent put: %v", err)
	}
	s2, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := s2.Get("ITBMSP", "d1")
	if err != nil || !ok || got != b {
		t.Fatalf("got %+v ok=%v err=%v", got, ok, err)
	}
	if _, ok, _ := s2.Get("ITBMSP", "nope"); ok {
		t.Fatal("unknown id found")
	}
}

func TestConflict(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "d.json"), key)
	s.Put("d1", Binding{IssuerMSP: "ITBMSP", NIM: "1", HolderRef: "h1"})
	for _, b := range []Binding{
		{IssuerMSP: "ITBMSP", NIM: "2", HolderRef: "h2"},
	} {
		if err := s.Put("d1", b); !errors.Is(err, ErrConflict) {
			t.Fatalf("want conflict, got %v", err)
		}
	}
}

func TestEncryptedAtRestAndPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.json")
	s, _ := Open(path, key)
	s.Put("d1", Binding{IssuerMSP: "ITBMSP", NIM: "13520001", HolderRef: "h"})
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "13520001") {
		t.Fatal("NIM stored in clear text")
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	// Wrong key cannot read; also a record moved to another diploma id fails (AAD).
	s3, _ := Open(path, []byte("another-secret-key-xx"))
	if _, _, err := s3.Get("ITBMSP", "d1"); err == nil {
		t.Fatal("decrypted with wrong key")
	}
	s4, _ := Open(path, key)
	moved := s4.recs[recKey("ITBMSP", "d1")]
	s4.recs[recKey("ITBMSP", "d2")] = moved
	if _, _, err := s4.Get("ITBMSP", "d2"); err == nil {
		t.Fatal("record accepted under another diploma id")
	}
}

func TestOpenErrors(t *testing.T) {
	if _, err := Open(filepath.Join(t.TempDir(), "x"), []byte("short")); err == nil {
		t.Fatal("short key accepted")
	}
	p := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(p, []byte("{nope"), 0o600)
	if _, err := Open(p, key); err == nil {
		t.Fatal("corrupt file accepted")
	}
}

func TestSameDiplomaIDUnderDifferentIssuersDoesNotCollide(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.json")
	s, _ := Open(path, key)
	a := Binding{IssuerMSP: "ITBMSP", NIM: "1", HolderRef: "h1"}
	b := Binding{IssuerMSP: "UnivBMSP", NIM: "2", HolderRef: "h2"}
	if err := s.Put("shared-id", a); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("shared-id", b); err != nil {
		t.Fatalf("another issuer's binding for the same ID was refused: %v", err)
	}
	s2, _ := Open(path, key)
	for _, want := range []Binding{a, b} {
		got, ok, err := s2.Get(want.IssuerMSP, "shared-id")
		if err != nil || !ok || got != want {
			t.Fatalf("%s: got %+v ok=%v err=%v", want.IssuerMSP, got, ok, err)
		}
	}
	// Conflicts stay per issuer.
	if err := s2.Put("shared-id", Binding{IssuerMSP: "ITBMSP", NIM: "3", HolderRef: "h3"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("want conflict, got %v", err)
	}
	// The composite key is unambiguous.
	if recKey("AB", "C") == recKey("A", "BC") || recKey("A", ":B") == recKey("A:", "B") {
		t.Fatal("ambiguous record key")
	}
}

func TestTamperingWithPlaintextFieldsIsDetected(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.json")
	s, _ := Open(path, key)
	if err := s.Put("d1", Binding{IssuerMSP: "ITBMSP", NIM: "13520001", HolderRef: "h1"}); err != nil {
		t.Fatal(err)
	}
	for name, edit := range map[string]func(*record){
		"holderRef": func(r *record) { r.HolderRef = "h-other" },
		"issuerMSP": func(r *record) { r.IssuerMSP = "UnivBMSP" },
	} {
		t.Run(name, func(t *testing.T) {
			raw, _ := os.ReadFile(path)
			var f fileFormat
			if err := json.Unmarshal(raw, &f); err != nil {
				t.Fatal(err)
			}
			k := recKey("ITBMSP", "d1")
			r := f.Records[k]
			edit(&r)
			f.Records[k] = r
			tampered := filepath.Join(t.TempDir(), "t.json")
			out, _ := json.Marshal(f)
			os.WriteFile(tampered, out, 0o600)
			s2, err := Open(tampered, key)
			if err != nil {
				return // rejected at load (key no longer matches the record): also detection
			}
			if _, _, err := s2.Get("ITBMSP", "d1"); err == nil {
				t.Fatal("tampered record accepted")
			}
		})
	}
	// Re-keying a tampered issuerMSP record consistently must fail too.
	raw, _ := os.ReadFile(path)
	var f fileFormat
	json.Unmarshal(raw, &f)
	r := f.Records[recKey("ITBMSP", "d1")]
	r.IssuerMSP = "UnivBMSP"
	f.Records = map[string]record{recKey("UnivBMSP", "d1"): r}
	p := filepath.Join(t.TempDir(), "t2.json")
	out, _ := json.Marshal(f)
	os.WriteFile(p, out, 0o600)
	s3, err := Open(p, key)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s3.Get("UnivBMSP", "d1"); err == nil {
		t.Fatal("record moved to another issuer accepted")
	}
}

func TestDelete(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d.json")
	s, _ := Open(path, key)
	s.Put("d1", Binding{IssuerMSP: "ITBMSP", NIM: "13520001", HolderRef: "h1"})
	s.Put("d1", Binding{IssuerMSP: "UnivBMSP", NIM: "2", HolderRef: "h2"})
	if err := s.Delete("ITBMSP", "d1"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("ITBMSP", "d1"); err != nil { // idempotent
		t.Fatalf("second delete: %v", err)
	}
	if err := s.Delete("ITBMSP", "never"); err != nil {
		t.Fatalf("delete of unknown: %v", err)
	}
	s2, _ := Open(path, key)
	if _, ok, _ := s2.Get("ITBMSP", "d1"); ok {
		t.Fatal("deleted binding survived a reopen")
	}
	if _, ok, _ := s2.Get("UnivBMSP", "d1"); !ok {
		t.Fatal("other issuer's binding deleted")
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), "h1") {
		t.Fatal("deleted holderRef still in the file")
	}
	// The slot can be bound again, to a different holder.
	if err := s2.Put("d1", Binding{IssuerMSP: "ITBMSP", NIM: "9", HolderRef: "h9"}); err != nil {
		t.Fatal(err)
	}
}

func TestMigratesOldFormat(t *testing.T) {
	// Build a version-1 file by hand: keyed by diplomaId, AAD = diplomaId.
	s, _ := Open(filepath.Join(t.TempDir(), "scratch.json"), key)
	nonce := make([]byte, s.aead.NonceSize())
	sealed := s.aead.Seal(nonce, nonce, []byte("13520001"), []byte("d1"))
	old := map[string]any{"d1": map[string]string{
		"issuerMSP": "ITBMSP", "sealedNim": base64.StdEncoding.EncodeToString(sealed), "holderRef": "h1"}}
	raw, _ := json.Marshal(old)
	path := filepath.Join(t.TempDir(), "old.json")
	os.WriteFile(path, raw, 0o600)
	m, err := Open(path, key)
	if err != nil {
		t.Fatal(err)
	}
	got, ok, err := m.Get("ITBMSP", "d1")
	if err != nil || !ok || got != (Binding{IssuerMSP: "ITBMSP", NIM: "13520001", HolderRef: "h1"}) {
		t.Fatalf("migrated: %+v ok=%v err=%v", got, ok, err)
	}
	rewritten, _ := os.ReadFile(path)
	if !strings.Contains(string(rewritten), `"version":2`) {
		t.Fatal("file not rewritten in the new format")
	}
	// An old file that cannot be decrypted fails with a clear error and is left alone.
	bad := filepath.Join(t.TempDir(), "bad.json")
	os.WriteFile(bad, raw, 0o600)
	if _, err := Open(bad, []byte("another-secret-key-xx")); err == nil || !strings.Contains(err.Error(), "old format") {
		t.Fatalf("want a clear old-format error, got %v", err)
	}
	if after, _ := os.ReadFile(bad); string(after) != string(raw) {
		t.Fatal("failed migration modified the file")
	}
}
