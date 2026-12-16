// Package keys loads or generates the oracle's Ed25519 signing key.
package keys

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Load returns the signing key. Precedence: seedB64 (base64 of the 32-byte
// seed, from env) then the file at path. If neither exists, a dev key is
// generated and written to path with mode 0600 (created=true). The caller
// must choose a path outside git-tracked directories.
func Load(seedB64, path string) (priv ed25519.PrivateKey, created bool, err error) {
	if seedB64 != "" {
		return fromSeed(seedB64)
	}
	if path == "" {
		return nil, false, errors.New("keys: no key source configured")
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		return fromSeed(strings.TrimSpace(string(raw)))
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, false, err
	}
	seed := make([]byte, ed25519.SeedSize)
	if _, err := rand.Read(seed); err != nil {
		return nil, false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, false, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return nil, false, err
	}
	if _, err := f.WriteString(base64.StdEncoding.EncodeToString(seed) + "\n"); err != nil {
		f.Close()
		return nil, false, err
	}
	if err := f.Close(); err != nil {
		return nil, false, err
	}
	return ed25519.NewKeyFromSeed(seed), true, nil
}

func fromSeed(b64 string) (ed25519.PrivateKey, bool, error) {
	seed, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, false, fmt.Errorf("keys: seed must be base64 of %d bytes", ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(seed), false, nil
}
