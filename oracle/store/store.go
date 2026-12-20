// package store nyimpen (issuerMSP, diplomaId) -> pemegang, dibutuhin pas VERIFY buat nanya ulang
// ke siakad.
//
// nim-nya dienkripsi AES-256-GCM pake kunci turunan holder key. msp, id ijazah, sama holderRef
// ikut jadi associated data, jadi kalo file-nya diedit record-nya ga bisa dibuka.
package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// format file. versi 1 (key-nya cuma id ijazah) dimigrasi pas Open
const formatVersion = 2

type Binding struct {
	IssuerMSP string
	NIM       string
	HolderRef string
}

// id ijazah ini udah punya pemegang lain di penerbit yang sama
var ErrConflict = errors.New("store: diploma id already bound to a different holder")

type record struct {
	IssuerMSP string `json:"issuerMSP"`
	DiplomaID string `json:"diplomaId"`
	SealedNIM string `json:"sealedNim"` // base64(nonce || ciphertext)
	HolderRef string `json:"holderRef"`
}

type fileFormat struct {
	Version int               `json:"version"`
	Records map[string]record `json:"records"`
}

// aman dipake barengan
type Store struct {
	mu   sync.Mutex
	path string
	aead cipher.AEAD
	recs map[string]record
}

// panjang msp ditaro di depan biar dua pasangan beda ga mungkin jadi key yang sama
func recKey(issuerMSP, diplomaID string) string {
	return strconv.Itoa(len(issuerMSP)) + ":" + issuerMSP + ":" + diplomaID
}

// associated data: tag domain plus tiga field, masing masing diawali panjang 4 byte
func aad(issuerMSP, diplomaID, holderRef string) []byte {
	out := []byte("diploma-oracle/store-record/v2")
	for _, f := range []string{issuerMSP, diplomaID, holderRef} {
		out = binary.BigEndian.AppendUint32(out, uint32(len(f)))
		out = append(out, f...)
	}
	return out
}

// encKeyMaterial minimal 16 byte, kunci aes diturunin dari situ. file format lama dikonversi
// otomatis, kalo ada yang ga bisa dibuka langsung error dan file-nya ga disentuh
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
		if err := s.load(raw); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func (s *Store) load(raw []byte) error {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		return fmt.Errorf("store: corrupt file: %w", err)
	}
	if v, ok := top["version"]; ok {
		var n int
		if json.Unmarshal(v, &n) != nil {
			return errors.New("store: corrupt file: bad version")
		}
		if n != formatVersion {
			return fmt.Errorf("store: unsupported file version %d", n)
		}
		var f fileFormat
		if err := json.Unmarshal(raw, &f); err != nil {
			return fmt.Errorf("store: corrupt file: %w", err)
		}
		for k, r := range f.Records {
			if k != recKey(r.IssuerMSP, r.DiplomaID) {
				return errors.New("store: corrupt file: record key does not match its issuer and diploma id")
			}
		}
		if f.Records != nil {
			s.recs = f.Records
		}
		return nil
	}
	// versi 1: map[diplomaId]{issuerMSP, sealedNim, holderRef}, AAD = diplomaId
	type v1 struct {
		IssuerMSP string `json:"issuerMSP"`
		SealedNIM string `json:"sealedNim"`
		HolderRef string `json:"holderRef"`
	}
	var old map[string]v1
	if err := json.Unmarshal(raw, &old); err != nil {
		return fmt.Errorf("store: corrupt file: %w", err)
	}
	migrated := make(map[string]record, len(old))
	for id, r := range old {
		pt, err := s.openRaw(r.SealedNIM, []byte(id))
		if err != nil {
			return errors.New("store: file is in the old format and a record cannot be migrated; delete the store file to reset the oracle's bindings")
		}
		rec, err := s.seal(Binding{IssuerMSP: r.IssuerMSP, NIM: string(pt), HolderRef: r.HolderRef}, id)
		if err != nil {
			return err
		}
		migrated[recKey(r.IssuerMSP, id)] = rec
	}
	if len(old) == 0 {
		return nil
	}
	s.recs = migrated
	if err := s.flush(); err != nil {
		return fmt.Errorf("store: migrate old format: %w", err)
	}
	return nil
}

func (s *Store) seal(b Binding, diplomaID string) (record, error) {
	nonce := make([]byte, s.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return record{}, err
	}
	sealed := s.aead.Seal(nonce, nonce, []byte(b.NIM), aad(b.IssuerMSP, diplomaID, b.HolderRef))
	return record{IssuerMSP: b.IssuerMSP, DiplomaID: diplomaID,
		SealedNIM: base64.StdEncoding.EncodeToString(sealed), HolderRef: b.HolderRef}, nil
}

// binding yang sama persis ga masalah, pemegang beda jadi ErrConflict. id yang sama di penerbit lain
// itu entri sendiri
func (s *Store) Put(diplomaID string, b Binding) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := recKey(b.IssuerMSP, diplomaID)
	if old, ok := s.recs[key]; ok {
		cur, err := s.open(key, old)
		if err == nil && cur == b {
			return nil
		}
		return ErrConflict
	}
	rec, err := s.seal(b, diplomaID)
	if err != nil {
		return err
	}
	s.recs[key] = rec
	if err := s.flush(); err != nil {
		delete(s.recs, key)
		return err
	}
	return nil
}

// record yang diedit di file jadi error, bukan "ga ketemu"
func (s *Store) Get(issuerMSP, diplomaID string) (Binding, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := recKey(issuerMSP, diplomaID)
	r, ok := s.recs[key]
	if !ok {
		return Binding{}, false, nil
	}
	b, err := s.open(key, r)
	if err != nil {
		return Binding{}, false, err
	}
	return b, true, nil
}

// hapus yang ga ada juga dianggap berhasil
func (s *Store) Delete(issuerMSP, diplomaID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := recKey(issuerMSP, diplomaID)
	old, ok := s.recs[key]
	if !ok {
		return nil
	}
	delete(s.recs, key)
	if err := s.flush(); err != nil {
		s.recs[key] = old
		return err
	}
	return nil
}

func (s *Store) open(key string, r record) (Binding, error) {
	if recKey(r.IssuerMSP, r.DiplomaID) != key {
		return Binding{}, errors.New("store: record is filed under another issuer or diploma id")
	}
	pt, err := s.openRaw(r.SealedNIM, aad(r.IssuerMSP, r.DiplomaID, r.HolderRef))
	if err != nil {
		return Binding{}, err
	}
	return Binding{IssuerMSP: r.IssuerMSP, NIM: string(pt), HolderRef: r.HolderRef}, nil
}

func (s *Store) openRaw(sealed string, ad []byte) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(sealed)
	if err != nil || len(raw) < s.aead.NonceSize() {
		return nil, errors.New("store: corrupt record")
	}
	n := s.aead.NonceSize()
	pt, err := s.aead.Open(nil, raw[:n], raw[n:], ad)
	if err != nil {
		return nil, errors.New("store: cannot decrypt record (wrong key or edited file?)")
	}
	return pt, nil
}

func (s *Store) flush() error {
	raw, err := json.Marshal(fileFormat{Version: formatVersion, Records: s.recs})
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

func (s *Store) Path() string { return s.path }
