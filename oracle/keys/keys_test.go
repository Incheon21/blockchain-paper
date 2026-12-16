package keys

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
)

func TestGenerateThenReload(t *testing.T) {
	path := filepath.Join(t.TempDir(), "d", "k.key")
	k1, created, err := Load("", path)
	if err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	fi, _ := os.Stat(path)
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	k2, created, err := Load("", path)
	if err != nil || created || !k1.Equal(k2) {
		t.Fatalf("reload mismatch created=%v err=%v", created, err)
	}
}

func TestEnvSeedWins(t *testing.T) {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = 7
	k, created, err := Load(base64.StdEncoding.EncodeToString(seed), filepath.Join(t.TempDir(), "unused"))
	if err != nil || created || !k.Equal(ed25519.NewKeyFromSeed(seed)) {
		t.Fatalf("created=%v err=%v", created, err)
	}
}

func TestBadInputs(t *testing.T) {
	if _, _, err := Load("not-base64!!", ""); err == nil {
		t.Fatal("bad seed accepted")
	}
	if _, _, err := Load(base64.StdEncoding.EncodeToString([]byte("short")), ""); err == nil {
		t.Fatal("short seed accepted")
	}
	if _, _, err := Load("", ""); err == nil {
		t.Fatal("no source accepted")
	}
	p := filepath.Join(t.TempDir(), "k")
	os.WriteFile(p, []byte("garbage"), 0o600)
	if _, _, err := Load("", p); err == nil {
		t.Fatal("garbage file accepted")
	}
}
