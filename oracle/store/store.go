// Package store keeps the diplomaId -> holder binding the oracle needs to
// re-check SIAKAD at VERIFY time. The NIM is encrypted at rest with AES-256-GCM
// under a key derived from the oracle's holder key, and bound to the diploma ID
// as associated data. The file is written atomically with mode 0600.
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// Binding is what the oracle remembers about an issued diploma.
type Binding struct {
	IssuerMSP string
	NIM       string
	HolderRef string
}

// ErrConflict means the diploma ID is already bound to a different holder or issuer.
var ErrConflict = errors.New("store: diploma id already bound to a different holder")

type record struct {
	IssuerMSP string `json:"issuerMSP"`
	SealedNIM string `json:"sealedNim"` // base64(nonce || ciphertext)
	HolderRef string `json:"holderRef"`
}

// Store is a small persistent map. It is safe for concurrent use.
type Store struct {
	mu   sync.Mutex
	path string
	aead cipher.AEAD
	recs map[string]record
}

// Open loads (or creates) the store at path. encKeyMaterial is any secret of
// at least 16 bytes; the AES key is derived from it.
func Open(path string, encKeyMaterial []byte) (*Store, error) {
	if len(encKeyMaterial) < 16 {
		return nil, errors.New("store: key material too short")
	}
	mac := hmac.New(sha256.New, encKeyMaterial)
	mac.Write([]byte("diploma-oracle/store-encryption/v1"))
	block, err := aes.NewCipher(mac.Sum(nil))
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	s := &Store{path: path, aead: aead, recs: map[string]record{}}
	raw, err := os.ReadFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(raw, &s.recs); err != nil {
			return nil, fmt.Errorf("store: corrupt file: %w", err)
		}
	}
	return s, nil
}

// Put binds diplomaID to b. Re-putting an identical binding is a no-op; a
// different holder or issuer for an existing ID returns ErrConflict.
func (s *Store) Put(diplomaID string, b Binding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.recs[diplomaID]; ok {
		cur, err := s.open(diplomaID, old)
		if err == nil && cur == b {
			return nil
		}
		return ErrConflict
	}
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	sealed := s.aead.Seal(nonce, nonce, []byte(b.NIM), []byte(diplomaID))
	s.recs[diplomaID] = record{IssuerMSP: b.IssuerMSP, SealedNIM: base64.StdEncoding.EncodeToString(sealed), HolderRef: b.HolderRef}
	if err := s.flush(); err != nil {
		delete(s.recs, diplomaID)
		return err
	}
	return nil
}

// Get returns the binding for diplomaID.
func (s *Store) Get(diplomaID string) (Binding, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.recs[diplomaID]
	if !ok {
		return Binding{}, false, nil
	}
	b, err := s.open(diplomaID, r)
	if err != nil {
		return Binding{}, false, err
	}
	return b, true, nil
}

func (s *Store) open(id string, r record) (Binding, error) {
	raw, err := base64.StdEncoding.DecodeString(r.SealedNIM)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return Binding{}, errors.New("store: corrupt record")
	}
	n := s.aead.NonceSize()
	pt, err := s.aead.Open(nil, raw[:n], raw[n:], []byte(id))
	if err != nil {
		return Binding{}, errors.New("store: cannot decrypt record (wrong key?)")
	}
	return Binding{IssuerMSP: r.IssuerMSP, NIM: string(pt), HolderRef: r.HolderRef}, nil
}

func (s *Store) flush() error {
	raw, err := json.Marshal(s.recs)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".store-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(raw); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}

// Path returns the backing file path.
func (s *Store) Path() string { return s.path }
