package store

import (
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
	got, ok, err := s2.Get("d1")
	if err != nil || !ok || got != b {
		t.Fatalf("got %+v ok=%v err=%v", got, ok, err)
	}
	if _, ok, _ := s2.Get("nope"); ok {
		t.Fatal("unknown id found")
	}
}

func TestConflict(t *testing.T) {
	s, _ := Open(filepath.Join(t.TempDir(), "d.json"), key)
	s.Put("d1", Binding{IssuerMSP: "ITBMSP", NIM: "1", HolderRef: "h1"})
	for _, b := range []Binding{
		{IssuerMSP: "ITBMSP", NIM: "2", HolderRef: "h2"},
		{IssuerMSP: "UnivBMSP", NIM: "1", HolderRef: "h1"},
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
	if _, _, err := s3.Get("d1"); err == nil {
		t.Fatal("decrypted with wrong key")
	}
	s4, _ := Open(path, key)
	s4.recs["d2"] = s4.recs["d1"]
	if _, _, err := s4.Get("d2"); err == nil {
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
